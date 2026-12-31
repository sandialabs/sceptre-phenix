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

// phenix keeps the omitted firecracker fields, and no machine or vga, only when the node is firecracker before and
// after the app.
func TestUserAppPreservesFirecrackerHardware(t *testing.T) { //nolint:paralleltest // changes PATH
	const (
		firecracker, kvm = "firecracker", "kvm"
		sameDrives       = `"drives":[{"image":"root.squashfs"},{"image":"data.raw"}]`
	)

	drive := func(image string, readOnly bool) *v1.Drive { return &v1.Drive{ImageF: image, ReadOnlyF: readOnly} }
	boot := func(kernel string, drives ...*v1.Drive) v1.Hardware {
		return v1.Hardware{
			KernelF: kernel, InitrdF: "initrd.img", KernelArgsF: "console=ttyS0", ScratchF: "64M", DrivesF: drives,
		}
	}
	none := v1.Hardware{DrivesF: []*v1.Drive{drive("root.squashfs", false), drive("data.raw", false)}}

	tests := map[string]struct {
		before, after string
		output        string
		want          v1.Hardware
	}{
		"omitted fields": {
			firecracker, firecracker, sameDrives,
			boot("vmlinux", drive("root.squashfs", true), drive("data.raw", false)),
		},
		"null fields": {
			firecracker, firecracker,
			`"kernel":null,"initrd":null,"kernel_args":null,"scratch":null,
			"drives":[{"image":"root.squashfs","read_only":null},{"image":"data.raw"}]`,
			none,
		},
		"empty fields": {
			firecracker, firecracker,
			`"kernel":"","initrd":"","kernel_args":"","scratch":"",
			"drives":[{"image":"root.squashfs","read_only":false},{"image":"data.raw"}]`,
			none,
		},
		"returned fields": {
			firecracker, firecracker,
			`"kernel":"vmlinux-6.6","drives":[{"image":"root.squashfs"},{"image":"data.raw","read_only":true}]`,
			boot("vmlinux-6.6", drive("root.squashfs", true), drive("data.raw", true)),
		},
		"drives in another order": {
			firecracker, firecracker, `"drives":[{"image":"data.raw"},{"image":"root.squashfs"}]`,
			boot("vmlinux", drive("data.raw", false), drive("root.squashfs", false)),
		},
		"more drives": {
			firecracker, firecracker, `"drives":[{"image":"root.squashfs"},null,{"image":"root.squashfs"}]`,
			boot("vmlinux", drive("root.squashfs", true), nil, drive("root.squashfs", false)),
		},
		"no drives":          {firecracker, firecracker, ``, boot("vmlinux")},
		"kvm before the app": {kvm, firecracker, sameDrives, none},
		"kvm after the app":  {firecracker, kvm, sameDrives, none},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			input := boot("vmlinux", drive("root.squashfs", true), drive("data.raw", false))
			input.MachineF, input.VGAF = "pc-q35-6.2", "virtio"

			exp := types.NewExperiment(store.ConfigMetadata{Name: "app-firecracker"})
			exp.Spec.SetTopology(&v1.TopologySpec{NodesF: []*v1.Node{
				{GeneralF: &v1.General{HostnameF: "guest", VMTypeF: tc.before}, HardwareF: &input},
			}})
			app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[
				{"general":{"hostname":"guest","vm_type":"`+tc.after+`"},"hardware":{`+tc.output+`}}
			]}}}`)

			if err := app.PreStart(stubAppRuntime(t), exp); err != nil {
				t.Fatalf("PreStart() error = %v", err)
			}
			if diff := cmp.Diff(&tc.want, exp.Spec.Topology().Nodes()[0].Hardware()); diff != "" {
				t.Errorf("PreStart() hardware mismatch (-want +got):\n%s", diff)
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
