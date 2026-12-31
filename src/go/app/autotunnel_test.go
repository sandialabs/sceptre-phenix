package app

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/store"
	"phenix/types"
	v1 "phenix/types/version/v1"
	"phenix/util/plog/plogtest"
	"phenix/util/pubsub"
)

// autotunnelExperiment is experiment exp1 with one VM for each of the annotations, by hostname, and one external
// node with the annotation.
func autotunnelExperiment(t *testing.T, annotations map[string]any) *types.Experiment {
	t.Helper()

	var nodes []*v1.Node

	for _, host := range []string{"a", "b", "c", "d"} {
		value, ok := annotations[host]
		if !ok {
			continue
		}

		nodes = append(nodes, &v1.Node{
			TypeF:        "VirtualMachine",
			GeneralF:     &v1.General{HostnameF: host},
			AnnotationsF: map[string]any{AutotunnelAnnotation: value},
		})
	}

	nodes = append(nodes, &v1.Node{
		TypeF:        "VirtualMachine",
		ExternalF:    boolPtr(true),
		GeneralF:     &v1.General{HostnameF: "external"},
		AnnotationsF: map[string]any{AutotunnelAnnotation: []any{"22"}},
	})

	spec := &v1.ExperimentSpec{ExperimentNameF: "exp1", TopologyF: &v1.TopologySpec{NodesF: nodes}}

	return &types.Experiment{Metadata: store.ConfigMetadata{Name: "exp1"}, Spec: spec}
}

// Each entry of the annotation is a port forward from the source port to the destination host (127.0.0.1 unless the
// entry names one) and port, or VNC in any letter case; an entry or annotation phenix cannot use is a problem that
// names the experiment, the VM and the value. An external node has no forwards.
func TestAutotunnels(t *testing.T) {
	t.Parallel()

	tunnel := func(vm, sport, dhost, dport string) CreateTunnel {
		return CreateTunnel{Experiment: "exp1", VM: vm, Sport: sport, Dhost: dhost, Dport: dport, User: "bot", Auto: true}
	}

	tests := map[string]struct {
		annotations map[string]any
		want        []CreateTunnel
		problems    []any
	}{
		"source port only": {annotations: map[string]any{"a": []any{"22"}}, want: []CreateTunnel{tunnel("a", "22", "127.0.0.1", "22")}},
		"source and dest port": {
			annotations: map[string]any{"a": []string{"2222:22"}},
			want:        []CreateTunnel{tunnel("a", "2222", "127.0.0.1", "22")},
		},
		"host": {
			annotations: map[string]any{"a": []any{"8080:10.0.0.5:80"}},
			want:        []CreateTunnel{tunnel("a", "8080", "10.0.0.5", "80")},
		},
		"VNC in any case": {
			annotations: map[string]any{"a": []any{"5901:vnc"}},
			want:        []CreateTunnel{tunnel("a", "5901", "127.0.0.1", "VNC")},
		},
		"leading zeros dropped": {
			annotations: map[string]any{"a": []any{"08080:0080", "00022"}},
			want:        []CreateTunnel{tunnel("a", "8080", "127.0.0.1", "80"), tunnel("a", "22", "127.0.0.1", "22")},
		},
		"empty host": {
			annotations: map[string]any{"a": []any{"8080::VNC", "2222::22"}},
			want:        []CreateTunnel{tunnel("a", "8080", "127.0.0.1", "VNC"), tunnel("a", "2222", "127.0.0.1", "22")},
		},
		"in topology order": {
			annotations: map[string]any{"a": []any{"22", "80"}, "b": []any{"443"}},
			want: []CreateTunnel{
				tunnel("a", "22", "127.0.0.1", "22"),
				tunnel("a", "80", "127.0.0.1", "80"),
				tunnel("b", "443", "127.0.0.1", "443"),
			},
		},
		"bad entries skipped": {
			annotations: map[string]any{
				"a": []any{"1:2:3:4", "x:22", "2222:ssh", "0", "70000", "+22", "000022", "", "22"},
			},
			want:     []CreateTunnel{tunnel("a", "22", "127.0.0.1", "22")},
			problems: []any{"1:2:3:4", "x:22", "2222:ssh", "0", "70000", "+22", "000022", ""},
		},
		"not a list": {
			annotations: map[string]any{"a": "22", "b": []any{"22"}},
			want:        []CreateTunnel{tunnel("b", "22", "127.0.0.1", "22")},
			problems:    []any{"22"},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, problems := Autotunnels(autotunnelExperiment(t, tc.annotations))

			if diff := cmp.Diff(tc.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Autotunnels(%v) mismatch (-want +got):\n%s", tc.annotations, diff)
			}

			values := make([]any, 0, len(problems))

			for _, problem := range problems {
				if problem.Experiment != "exp1" || problem.VM == "" || problem.Reason == "" ||
					!errors.Is(problem, ErrInvalidAutotunnel) {
					t.Errorf("Autotunnels(%v) problem %+v, want one naming exp1, the VM and a reason", tc.annotations, problem)
				}

				values = append(values, problem.Value)
			}

			if diff := cmp.Diff(tc.problems, values, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Autotunnels(%v) problem values mismatch (-want +got):\n%s", tc.annotations, diff)
			}
		})
	}
}

// PostStart publishes each forward of the annotations at once, without waiting for a VM, and logs each entry it
// cannot use with the experiment and the VM.
//
//nolint:paralleltest // subscribes to a shared topic and replaces the logger
func TestPostStartHandsOverAutotunnels(t *testing.T) {
	logs := plogtest.Capture(t)

	published := pubsub.Subscribe("create-tunnel")
	t.Cleanup(func() { pubsub.Unsubscribe("create-tunnel", published) })

	var got []CreateTunnel

	done := make(chan struct{})

	go func() {
		defer close(done)

		for range 2 {
			select {
			case msg := <-published:
				tunnel, _ := msg.(CreateTunnel)
				got = append(got, tunnel)
			case <-time.After(5 * time.Second):
				return
			}
		}
	}()

	exp := autotunnelExperiment(t, map[string]any{"a": []any{"22", "bad:22"}, "b": []any{"5901:VNC"}})

	if err := (&Startup{}).PostStart(t.Context(), exp); err != nil {
		t.Fatalf("PostStart(exp1) = %v, want nil", err)
	}

	<-done

	want := []CreateTunnel{
		{Experiment: "exp1", VM: "a", Sport: "22", Dhost: "127.0.0.1", Dport: "22", User: "bot", Auto: true},
		{Experiment: "exp1", VM: "b", Sport: "5901", Dhost: "127.0.0.1", Dport: "VNC", User: "bot", Auto: true},
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("PostStart(exp1) published mismatch (-want +got):\n%s", diff)
	}

	records := logs.Records(t, plogtest.Message("invalid phenix/startup-autotunnel annotation"))
	if len(records) != 1 || records[0]["exp"] != "exp1" || records[0]["vm"] != "a" || records[0]["value"] != "bad:22" {
		t.Errorf("PostStart(exp1) logged %v, want one record for exp1, vm a, value bad:22", records)
	}
}
