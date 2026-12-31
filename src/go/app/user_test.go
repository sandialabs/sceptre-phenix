package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/store"
	"phenix/store/storetest"
	"phenix/tmpl"
	"phenix/types"
	v1 "phenix/types/version/v1"
	"phenix/util/mm"
)

type runtimeMM struct {
	mm.MM

	hosts mm.Hosts
	vms   mm.VMs
}

func (m runtimeMM) GetClusterHosts(bool, bool) (mm.Hosts, error) {
	return m.hosts, nil
}

func (m runtimeMM) GetVMInfo(...mm.Option) mm.VMs {
	return m.vms
}

func TestPopulateRuntimeIncludesVMTapsInExperimentJSON(t *testing.T) {
	originalMM := mm.DefaultMM
	t.Cleanup(func() { mm.DefaultMM = originalMM }) //nolint:reassign // restore test double

	hosts := mm.Hosts{{Name: "compute-0"}}
	vms := mm.VMs{{
		Name: "router",
		Host: "compute-0",
		Taps: []string{"mega_tap101", "mega_tap102"},
	}}
	mm.DefaultMM = runtimeMM{hosts: hosts, vms: vms} //nolint:reassign // install test double

	exp := types.NewExperiment(store.ConfigMetadata{Name: "tap-test"})
	exp.Spec.SetExperimentName("tap-test")

	if err := PopulateRuntime(t.Context(), exp); err != nil {
		t.Fatalf("populating experiment runtime details: %v", err)
	}

	if len(exp.Hosts) != 1 || exp.Hosts[0].Name != hosts[0].Name {
		t.Fatalf("unexpected runtime hosts: %#v", exp.Hosts)
	}

	if len(exp.VMs) != 1 || exp.VMs[0].Name != vms[0].Name {
		t.Fatalf("unexpected runtime VMs: %#v", exp.VMs)
	}

	data, err := json.Marshal(exp)
	if err != nil {
		t.Fatalf("marshaling experiment: %v", err)
	}

	var payload struct {
		VMs []struct {
			Taps []string `json:"taps"`
		} `json:"vms"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshaling experiment JSON: %v", err)
	}

	if len(payload.VMs) != 1 || len(payload.VMs[0].Taps) != 2 {
		t.Fatalf("VM taps missing from experiment JSON: %s", data)
	}
}

func TestUserAppHardwareRoundTrip(t *testing.T) { //nolint:paralleltest // changes PATH and the store
	storetest.UseBolt(t)
	const name = "app-hardware"
	exp := types.NewExperiment(store.ConfigMetadata{Name: name})
	exp.Spec.SetExperimentName(name)

	const node = `"vm_type":"kvm"`
	exp.Spec.SetTopology(&v1.TopologySpec{NodesF: []*v1.Node{
		appHardwareNode("legacy"), appHardwareNode("explicit"), appHardwareNode("clear"),
		appHardwareNode("removed"), appHardwareNode("container"), appHardwareNode("no-hardware"),
	}})
	app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[
		{"general":{"hostname":"new",`+node+`},"hardware":{"memory":1024}},
		{"general":{"hostname":"legacy",`+node+`},"hardware":{"memory":1024}},
		{"general":{"hostname":"explicit",`+node+`},"hardware":{"vga":"qxl"}},
		{"general":{"hostname":"clear",`+node+`},"hardware":{"machine":null,"vga":""}},
		{"general":{"hostname":"container","vm_type":"container"},"hardware":{}},
		{"general":{"hostname":"no-hardware",`+node+`,"do_not_boot":true},"hardware":null}
	]}}}`)

	if err := app.Configure(stubAppRuntime(t), exp); err != nil {
		t.Fatalf("configuring experiment: %v", err)
	}

	if err := store.Create(&store.Config{Version: "phenix.sandia.gov/v1", Kind: "Experiment", Metadata: exp.Metadata}); err != nil {
		t.Fatalf("creating experiment record: %v", err)
	}
	if err := exp.WriteToStore(false); err != nil {
		t.Fatalf("storing experiment: %v", err)
	}
	if err := exp.Reload(); err != nil {
		t.Fatalf("reloading experiment: %v", err)
	}

	var script bytes.Buffer
	if err := tmpl.GenerateFromTemplate("minimega_script.tmpl", exp.Spec, &script); err != nil {
		t.Fatalf("generating minimega script: %v", err)
	}
	text := script.String()
	if strings.Contains(text, "## VM: removed ##") {
		t.Error("the removed node returned to the script")
	}
	for _, want := range []struct {
		name, machine, vga string
	}{
		{"legacy", "pc-q35-6.2", "virtio"},
		{"explicit", "pc-q35-6.2", "qxl"},
		{"clear", "", ""},
		{"new", "", ""},
		{"container", "", ""},
		{"no-hardware", "", ""},
	} {
		_, block, ok := strings.Cut(text, "## VM: "+want.name+" ##")
		if !ok {
			t.Errorf("node %s is missing from the script", want.name)
			continue
		}
		block, _, _ = strings.Cut(block, "## VM: ")
		for field, value := range map[string]string{"machine": want.machine, "vga": want.vga} {
			prefix := "\nvm config " + field + " "
			if (value == "" && strings.Contains(block, prefix)) ||
				(value != "" && !strings.Contains(block, prefix+value+"\n")) {
				t.Errorf("node %s: want %s %q in launch block, got %s", want.name, field, value, block)
			}
		}
		if want.name == "legacy" && !strings.Contains(block, "\nvm config memory 1024\n") {
			t.Error("the app's memory change did not reach the legacy VM's launch block")
		}
	}
}

// The hardware check runs on each KVM node that the app returns: with a value that phenix keeps from the input, with
// a value that the app returns, and when no node of the input has a machine or a vga.
func TestUserAppRejectsHardwareConflict(t *testing.T) { //nolint:paralleltest // changes PATH
	const general = `"general":{"hostname":"guest","vm_type":"kvm"}`

	plain := &v1.Node{
		GeneralF:  &v1.General{HostnameF: "guest", VMTypeF: "kvm"},
		HardwareF: &v1.Hardware{MemoryF: 512},
	}

	tests := map[string]struct {
		input  *v1.Node
		output string
		want   error
	}{
		"kept vga": {appHardwareNode("guest"), `"hardware":{},"advanced":{"vga":"std"}`, v1.ErrHardwareConflict},
		"returned vga": {
			appHardwareNode("guest"),
			`"hardware":{"machine":"pc-q35-6.2","vga":"virtio"},"advanced":{"vga":"std"}`,
			v1.ErrHardwareConflict,
		},
		"returned machine": {
			appHardwareNode("guest"),
			`"hardware":{"machine":"pc-q35-6.2","vga":"virtio"},"advanced":{"qemu-append":"-machine pc"}`,
			v1.ErrHardwareConflict,
		},
		"input with no machine or vga": {
			plain, `"hardware":{"vga":"virtio"},"advanced":{"vga":"std"}`, v1.ErrHardwareConflict,
		},
		"node that the app adds": {
			appHardwareNode("other"), `"hardware":{"vga":"virtio"},"advanced":{"vga":"std"}`, v1.ErrHardwareConflict,
		},
		"returned vga and the same advanced vga": {
			appHardwareNode("guest"), `"hardware":{"machine":"pc-q35-6.2","vga":"virtio"},"advanced":{"vga":"virtio"}`, nil,
		},
		"advanced vga only": {plain, `"hardware":{"memory":1024},"advanced":{"vga":"std"}`, nil},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			exp := types.NewExperiment(store.ConfigMetadata{Name: "app-conflict"})
			exp.Spec.SetTopology(&v1.TopologySpec{NodesF: []*v1.Node{tc.input}})
			app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[{`+general+`,`+tc.output+`}]}}}`)

			if err := app.PreStart(stubAppRuntime(t), exp); !errors.Is(err, tc.want) {
				t.Errorf("PreStart() = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestUserAppCleanupPreservesHardwareAndUpdatesStatus(t *testing.T) { //nolint:paralleltest // changes PATH
	exp := types.NewExperiment(store.ConfigMetadata{Name: "app-cleanup"})
	exp.Spec.SetTopology(&v1.TopologySpec{NodesF: []*v1.Node{appHardwareNode("guest")}})
	app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[
		{"general":{"hostname":"guest","vm_type":"kvm"},"hardware":{"memory":1024}}
	]}},"status":{"apps":{"hardware-test":"cleaned"}}}`)

	if err := app.Cleanup(stubAppRuntime(t), exp); err != nil {
		t.Fatalf("Cleanup() error = %v", err)
	}
	hardware := exp.Spec.Topology().Nodes()[0].Hardware()
	if hardware.Machine() != "pc-q35-6.2" || hardware.VGA() != "virtio" {
		t.Errorf("Cleanup() hardware = %q, %q; want pc-q35-6.2, virtio", hardware.Machine(), hardware.VGA())
	}
	if hardware.Memory() != 1024 {
		t.Errorf("Cleanup() memory = %d, want 1024 from the returned spec", hardware.Memory())
	}
	if got := exp.Status.AppStatus()[app.Name()]; got != "cleaned" {
		t.Errorf("Cleanup() app status = %v, want cleaned", got)
	}
}

func appHardwareNode(name string) *v1.Node {
	return &v1.Node{
		GeneralF:  &v1.General{HostnameF: name, VMTypeF: "kvm"},
		HardwareF: &v1.Hardware{MachineF: "pc-q35-6.2", VGAF: "virtio", MemoryF: 512},
	}
}

func stubUserAppOutput(t *testing.T, output string) UserApp {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncat >/dev/null\nprintf '%s' '" + output + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "phenix-app-hardware-test"), []byte(script), 0o700); err != nil {
		t.Fatalf("writing test app: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return UserApp{options: NewOptions(Name("hardware-test"))}
}

func stubAppRuntime(t *testing.T) context.Context {
	t.Helper()
	return context.WithValue(t.Context(), stageRuntimeKey{}, &stageRuntime{read: true})
}

// A user app that returns a spec without the scriptPrepend field, as one built with an older phenix does, does not
// remove the commands of the experiment. An app changes them with a list of its own, and removes them with an empty one.
func TestUserAppKeepsScriptPrepend(t *testing.T) {
	originalMM := mm.DefaultMM
	t.Cleanup(func() { mm.DefaultMM = originalMM }) //nolint:reassign // restore test double

	mm.DefaultMM = runtimeMM{} //nolint:reassign // install test double

	const name = "test-old-phenix"

	bin := t.TempDir()
	script := "#!/bin/sh\ncat > /dev/null\necho \"$PHENIX_TEST_OUTPUT\"\n"

	if err := os.WriteFile(filepath.Join(bin, UserAppPrefix+name), []byte(script), 0o755); err != nil {
		t.Fatalf("os.WriteFile(%s%s) error = %v", UserAppPrefix, name, err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	stored := []string{"cc auto-update true"}

	stages := []struct {
		stage Action
		run   func(UserApp, context.Context, *types.Experiment) error
	}{
		{ActionConfigure, UserApp.Configure}, {ActionPreStart, UserApp.PreStart}, {ActionCleanup, UserApp.Cleanup},
	}

	tests := []struct {
		name, field string
		want        []string
	}{
		{name: "no field", want: stored},
		{name: "another list", field: `, "scriptPrepend": ["cc auto-update false"]`, want: []string{"cc auto-update false"}},
		{name: "an empty list", field: `, "scriptPrepend": []`, want: []string{}},
	}

	for _, s := range stages {
		for _, tc := range tests {
			t.Run(string(s.stage)+" with "+tc.name, func(t *testing.T) {
				t.Setenv("PHENIX_TEST_OUTPUT", `{"spec": {"experimentName": "old", "baseDir": "/from/app"`+tc.field+`}}`)

				exp := types.NewExperiment(store.ConfigMetadata{Name: "old"})
				exp.Spec.SetExperimentName("old")
				exp.Spec.SetScriptPrepend(stored)

				a := UserApp{options: NewOptions(Name(name))}
				if err := s.run(a, t.Context(), exp); err != nil {
					t.Fatalf("%s of the user app error = %v", s.stage, err)
				}

				if got := exp.Spec.BaseDir(); got != "/from/app" {
					t.Errorf("BaseDir() after %s = %q, want the one of the app, /from/app", s.stage, got)
				}

				if diff := cmp.Diff(tc.want, exp.Spec.ScriptPrepend()); diff != "" {
					t.Errorf("ScriptPrepend() after %s mismatch (-want +got):\n%s", s.stage, diff)
				}
			})
		}
	}
}
