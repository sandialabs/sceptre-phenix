package soh

import (
	"fmt"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"pgregory.net/rapid"
)

// reachFrom is a reachability result of a check from src to dst.
func reachFrom(src, dst, outcome string) State {
	return State{Metadata: map[string]any{hostKey: src, targetKey: dst}, Success: outcome}
}

// The results of a run of some hosts replace, on each host, the reachability
// results of a source in scope and every other result of a host in scope, and
// keep the rest.
func TestMergeScoped(t *testing.T) {
	t.Parallel()

	previous := map[string]HostState{
		"a": {
			Hostname: "a", CPULoad: "0.1", Files: []State{{Success: "old file"}},
			Reachability: []State{reachFrom("a", "b", "old a-b"), reachFrom("c", "a", "c-a")},
		},
		"b": {
			Hostname: "b", CPULoad: "0.2", Services: []State{{Success: "b service"}},
			Reachability: []State{reachFrom("a", "b", "old a-b"), reachFrom("b", "c", "b-c")},
		},
		"c": {Hostname: "c", Reachability: []State{reachFrom("c", "a", "c-a"), reachFrom("b", "c", "b-c")}},
		"d": {Hostname: "d", Reachability: []State{reachFrom("a", "d", "old a-d")}},
	}

	fresh := map[string]HostState{
		"a": {
			Hostname: "a", CPULoad: "0.9", Processes: []State{{Success: "new process"}},
			Reachability: []State{reachFrom("a", "b", "new a-b")},
		},
		"b": {Hostname: "b", Reachability: []State{reachFrom("a", "b", "new a-b")}},
	}

	want := map[string]HostState{
		"a": {
			Hostname: "a", CPULoad: "0.9", Processes: []State{{Success: "new process"}},
			Reachability: []State{reachFrom("c", "a", "c-a"), reachFrom("a", "b", "new a-b")},
		},
		"b": {
			Hostname: "b", CPULoad: "0.2", Services: []State{{Success: "b service"}},
			Reachability: []State{reachFrom("b", "c", "b-c"), reachFrom("a", "b", "new a-b")},
		},
		"c": {Hostname: "c", Reachability: []State{reachFrom("c", "a", "c-a"), reachFrom("b", "c", "b-c")}},
	}

	got := mergeScoped(previous, fresh, map[string]struct{}{"a": {}}, nil, nil)

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mergeScoped(scope a) mismatch (-want +got):\n%s", diff)
	}
}

// A stored reachability result from a source in scope stays when the run did
// not know the address of its target, unless the run did the same check. One to
// no address stays only when the run skipped that check.
func TestMergeScopedKeepsUntestedAddresses(t *testing.T) {
	t.Parallel()

	reach := func(src, dst, ip string, port any, outcome string) State {
		md := map[string]any{hostKey: src, targetKey: dst, "ip": ip}
		if port != nil {
			md["port"], md[protoKey] = port, "tcp"
		}

		return State{Metadata: md, Success: outcome}
	}

	previous := map[string]HostState{
		// b had no address in the run before either, and c, which now has one, had none
		"a": {Hostname: "a", Reachability: []State{
			reach("a", "", "", 22.0, "old connection to no address of b"),
			reach("a", "", "", 80.0, "old connection to no address of c"),
		}},
		"b": {Hostname: "b", Reachability: []State{
			reach("a", "b", "10.0.0.2", nil, "old ping"),
			reach("a", "b", "10.0.0.7", nil, "old DHCP ping"),
			reach("a", "b", "10.0.0.7", 22.0, "old DHCP connection"), // a number as the store gives it
			reach("d", "b", "10.0.0.7", 22.0, "old DHCP connection from d"),
		}},
		"c": {Hostname: "c", Reachability: []State{reach("a", "c", "10.0.0.3", nil, "old ping")}},
	}

	fresh := map[string]HostState{
		"a": {Hostname: "a", Reachability: []State{reach("a", "10.0.0.7", "10.0.0.7", 22, "new DHCP connection")}},
		"b": {Hostname: "b", Reachability: []State{reach("a", "b", "10.0.0.2", nil, "new ping")}},
	}

	want := map[string]HostState{
		"a": {Hostname: "a", Reachability: []State{
			reach("a", "", "", 22.0, "old connection to no address of b"),
			reach("a", "10.0.0.7", "10.0.0.7", 22, "new DHCP connection"),
		}},
		"b": {Hostname: "b", Reachability: []State{
			reach("a", "b", "10.0.0.7", nil, "old DHCP ping"),
			reach("d", "b", "10.0.0.7", 22.0, "old DHCP connection from d"),
			reach("a", "b", "10.0.0.2", nil, "new ping"),
		}},
	}

	got := mergeScoped(previous, fresh, map[string]struct{}{"a": {}, "d": {}}, map[string]struct{}{"b": {}},
		map[string]int{reachabilityKey(reach("a", "", "", 22, "")): 1})

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mergeScoped(scope a and d, no address of b) mismatch (-want +got):\n%s", diff)
	}
}

// genMergeStates draws results of hosts a to d, with reachability results
// from and to those hosts.
func genMergeStates(t *rapid.T, label string) map[string]HostState {
	hosts := []string{"a", "b", "c", "d"}
	states := make(map[string]HostState)

	for _, host := range rapid.SliceOfDistinct(rapid.SampledFrom(hosts), rapid.ID[string]).Draw(t, label+" hosts") {
		h := HostState{Hostname: host, CPULoad: rapid.SampledFrom([]string{"", "0.5"}).Draw(t, label+" load "+host)}

		for i := range rapid.IntRange(0, 2).Draw(t, label+" files "+host) {
			h.Files = append(h.Files, State{Success: fmt.Sprintf("%s %s file %d", label, host, i)})
		}

		for i := range rapid.IntRange(0, 3).Draw(t, label+" reach "+host) {
			src := rapid.SampledFrom(hosts).Draw(t, label+" source")
			h.Reachability = append(h.Reachability, reachFrom(src, host, fmt.Sprintf("%s %s reach %d", label, host, i)))
		}

		states[host] = h
	}

	return states
}

// No result of a source out of scope changes, each fresh result of a source in
// scope is kept once, and the other results of a host out of scope are kept.
func TestMergeScopedProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		previous, fresh := genMergeStates(t, "previous"), genMergeStates(t, "fresh")

		scope := make(map[string]struct{})
		for _, host := range rapid.SliceOfDistinct(rapid.SampledFrom([]string{"a", "b", "c", "d"}), rapid.ID[string]).
			Draw(t, "scope") {
			scope[host] = struct{}{}
		}

		merged := mergeScoped(previous, fresh, scope, nil, nil)

		sources := func(states []State, inScope bool) []string {
			var outcomes []string

			for _, st := range states {
				src, _ := st.Metadata[hostKey].(string)
				if _, ok := scope[src]; ok == inScope {
					outcomes = append(outcomes, st.Success)
				}
			}

			return outcomes
		}

		for _, host := range []string{"a", "b", "c", "d"} {
			got := merged[host]

			if diff := cmp.Diff(sources(previous[host].Reachability, false), sources(got.Reachability, false),
				cmpopts.EquateEmpty()); diff != "" {
				t.Fatalf("host %s reachability from sources out of scope mismatch (-want +got):\n%s", host, diff)
			}

			if diff := cmp.Diff(sources(fresh[host].Reachability, true), sources(got.Reachability, true),
				cmpopts.EquateEmpty()); diff != "" {
				t.Fatalf("host %s reachability from sources in scope mismatch (-want +got):\n%s", host, diff)
			}

			if _, ok := scope[host]; ok {
				continue
			}

			if got.CPULoad != previous[host].CPULoad ||
				!slices.EqualFunc(got.Files, previous[host].Files, func(a, b State) bool { return a.Success == b.Success }) {
				t.Fatalf("host %s out of scope = %+v, want the other results of %+v", host, got, previous[host])
			}
		}
	})
}
