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

// An app that doesn't know the sound settings returns the experiment without them. phenix keeps a setting that the
// output leaves out, takes one that it gives, and clears one that it gives as null or "".
func TestUserAppKeepsSound(t *testing.T) { //nolint:paralleltest // changes PATH
	const kvm = `"vm_type":"kvm"`

	exp := types.NewExperiment(store.ConfigMetadata{Name: "app-sound"})
	exp.Spec.SetExperimentName("app-sound")
	exp.Spec.SetTopology(&v1.TopologySpec{SoundF: v1.SoundHDA, NodesF: []*v1.Node{
		appSoundNode("legacy", "kvm"), appSoundNode("explicit", "kvm"), appSoundNode("empty", "kvm"),
		appSoundNode("null", "kvm"), appSoundNode("removed", "kvm"), appSoundNode("container", "container"),
	}})

	spec, ok := exp.Spec.(*v1.ExperimentSpec)
	if !ok {
		t.Fatalf("experiment spec is a %T, want *v1.ExperimentSpec", exp.Spec)
	}

	spec.SoundF = v1.SoundOn

	app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[
		{"general":{"hostname":"new",`+kvm+`},"hardware":{"memory":1024}},
		{"general":{"hostname":"legacy",`+kvm+`},"hardware":{"memory":1024}},
		{"general":{"hostname":"explicit",`+kvm+`},"hardware":{"sound":"hda"}},
		{"general":{"hostname":"empty",`+kvm+`},"hardware":{"sound":""}},
		{"general":{"hostname":"null",`+kvm+`},"hardware":{"sound":null}},
		{"general":{"hostname":"container","vm_type":"container"},"hardware":{}}
	]}}}`)

	if err := app.Configure(stubAppRuntime(t), exp); err != nil {
		t.Fatalf("Configure() error = %v", err)
	}

	after, ok := exp.Spec.(*v1.ExperimentSpec)
	if !ok {
		t.Fatalf("experiment spec after the app is a %T, want *v1.ExperimentSpec", exp.Spec)
	}

	if after.SoundF != v1.SoundOn {
		t.Errorf("experiment sound = %q, want %q", after.SoundF, v1.SoundOn)
	}

	if got := appTopologySound(t, exp); got != v1.SoundHDA {
		t.Errorf("topology sound = %q, want %q", got, v1.SoundHDA)
	}

	want := map[string]string{
		"new": "", "legacy": v1.SoundAC97, "explicit": v1.SoundHDA, "empty": "", "null": "", "container": "",
	}

	nodes := exp.Spec.Topology().Nodes()
	if len(nodes) != len(want) {
		t.Fatalf("the experiment has %d nodes, want %d: the removed node must stay removed", len(nodes), len(want))
	}

	for _, node := range nodes {
		name := node.General().Hostname()
		if got := node.Hardware().Sound(); got != want[name] {
			t.Errorf("node %s: hardware sound = %q, want %q", name, got, want[name])
		}
	}

	if got := nodes[1].Hardware().Memory(); got != 1024 {
		t.Errorf("node legacy: memory = %d, want 1024 from the app", got)
	}
}

// An app can set the experiment sound and the topology sound, and clear them with "" or null.
func TestUserAppSetsAndClearsSound(t *testing.T) { //nolint:paralleltest // changes PATH
	tests := map[string]struct {
		output             string
		experiment, device string
	}{
		"left out": {`{"spec":{"topology":{"nodes":[]}}}`, v1.SoundOn, v1.SoundHDA},
		"set":      {`{"spec":{"sound":"off","topology":{"sound":"ac97","nodes":[]}}}`, v1.SoundOff, v1.SoundAC97},
		"empty":    {`{"spec":{"sound":"","topology":{"sound":"","nodes":[]}}}`, "", ""},
		"null":     {`{"spec":{"sound":null,"topology":{"sound":null,"nodes":[]}}}`, "", ""},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			exp := types.NewExperiment(store.ConfigMetadata{Name: "app-sound-levels"})
			exp.Spec.SetTopology(&v1.TopologySpec{SoundF: v1.SoundHDA})

			spec, ok := exp.Spec.(*v1.ExperimentSpec)
			if !ok {
				t.Fatalf("experiment spec is a %T, want *v1.ExperimentSpec", exp.Spec)
			}

			spec.SoundF = v1.SoundOn

			if err := stubUserAppOutput(t, tc.output).PreStart(stubAppRuntime(t), exp); err != nil {
				t.Fatalf("PreStart() error = %v", err)
			}

			after, ok := exp.Spec.(*v1.ExperimentSpec)
			if !ok {
				t.Fatalf("experiment spec after the app is a %T, want *v1.ExperimentSpec", exp.Spec)
			}

			if after.SoundF != tc.experiment {
				t.Errorf("experiment sound = %q, want %q", after.SoundF, tc.experiment)
			}

			if got := appTopologySound(t, exp); got != tc.device {
				t.Errorf("topology sound = %q, want %q", got, tc.device)
			}
		})
	}
}

// The sound check runs on every KVM node the app returns, whether its sound was kept from the input or came from the
// app, and also on a node the app adds.
func TestUserAppRejectsSoundConflict(t *testing.T) { //nolint:paralleltest // changes PATH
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
		"kept sound":     {appSoundNode("guest", "kvm"), `"hardware":{},"advanced":{"sound":"hda"}`, v1.ErrSoundConflict},
		"returned sound": {plain, `"hardware":{"sound":"ac97"},"advanced":{"sound":"hda"}`, v1.ErrSoundConflict},
		"node that the app adds": {
			appSoundNode("other", "kvm"), `"hardware":{"sound":"ac97"},"advanced":{"sound":"hda"}`, v1.ErrSoundConflict,
		},
		"kept sound and the same advanced sound": {
			appSoundNode("guest", "kvm"), `"hardware":{},"advanced":{"sound":"ac97"}`, nil,
		},
		"advanced sound only": {plain, `"hardware":{"memory":1024},"advanced":{"sound":"hda"}`, nil},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			exp := types.NewExperiment(store.ConfigMetadata{Name: "app-sound-conflict"})
			exp.Spec.SetTopology(&v1.TopologySpec{NodesF: []*v1.Node{tc.input}})
			app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[{`+general+`,`+tc.output+`}]}}}`)

			before := exp.Spec

			if err := app.PreStart(stubAppRuntime(t), exp); !errors.Is(err, tc.want) {
				t.Errorf("PreStart() = %v, want %v", err, tc.want)
			}

			if tc.want != nil && exp.Spec != before {
				t.Error("PreStart() replaced the spec of the experiment with a rejected output")
			}
		})
	}
}

func TestUserAppCleanupKeepsSoundAndUpdatesStatus(t *testing.T) { //nolint:paralleltest // changes PATH
	exp := types.NewExperiment(store.ConfigMetadata{Name: "app-cleanup"})
	exp.Spec.SetTopology(&v1.TopologySpec{NodesF: []*v1.Node{appSoundNode("guest", "kvm")}})
	app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[
		{"general":{"hostname":"guest","vm_type":"kvm"},"hardware":{"memory":1024}}
	]}},"status":{"apps":{"hardware-test":"cleaned"}}}`)

	if err := app.Cleanup(stubAppRuntime(t), exp); err != nil {
		t.Fatalf("Cleanup() error = %v", err)
	}

	hardware := exp.Spec.Topology().Nodes()[0].Hardware()
	if hardware.Sound() != v1.SoundAC97 {
		t.Errorf("Cleanup() hardware sound = %q, want %q", hardware.Sound(), v1.SoundAC97)
	}

	if hardware.Memory() != 1024 {
		t.Errorf("Cleanup() memory = %d, want 1024 from the returned spec", hardware.Memory())
	}

	if got := exp.Status.AppStatus()[app.Name()]; got != "cleaned" {
		t.Errorf("Cleanup() app status = %v, want cleaned", got)
	}
}

// The experiment sound and the topology sound are each kept when the input sets only that one.
func TestUserAppKeepsSoundOfOneLevel(t *testing.T) { //nolint:paralleltest // changes PATH
	tests := map[string]struct {
		experiment, topology string
	}{
		"experiment only": {experiment: v1.SoundOn},
		"topology only":   {topology: v1.SoundAC97},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			exp := types.NewExperiment(store.ConfigMetadata{Name: "app-sound-one-level"})
			exp.Spec.SetTopology(&v1.TopologySpec{SoundF: tc.topology})

			spec, ok := exp.Spec.(*v1.ExperimentSpec)
			if !ok {
				t.Fatalf("experiment spec is a %T, want *v1.ExperimentSpec", exp.Spec)
			}

			spec.SoundF = tc.experiment

			app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[]}}}`)
			if err := app.PreStart(stubAppRuntime(t), exp); err != nil {
				t.Fatalf("PreStart() error = %v", err)
			}

			after, ok := exp.Spec.(*v1.ExperimentSpec)
			if !ok {
				t.Fatalf("experiment spec after the app is a %T, want *v1.ExperimentSpec", exp.Spec)
			}

			if after.SoundF != tc.experiment {
				t.Errorf("experiment sound = %q, want %q", after.SoundF, tc.experiment)
			}

			if got := appTopologySound(t, exp); got != tc.topology {
				t.Errorf("topology sound = %q, want %q", got, tc.topology)
			}
		})
	}
}

// A node the app returns without a vm_type counts as KVM: it keeps its sound and gets the sound check.
func TestUserAppTreatsNodeWithoutVMTypeAsKVM(t *testing.T) { //nolint:paralleltest // changes PATH
	tests := map[string]struct {
		output, sound string
		want          error
	}{
		"kept sound": {`"hardware":{"memory":1024}`, v1.SoundAC97, nil},
		"conflict":   {`"hardware":{},"advanced":{"sound":"hda"}`, "", v1.ErrSoundConflict},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			exp := types.NewExperiment(store.ConfigMetadata{Name: "app-sound-vm-type"})
			exp.Spec.SetTopology(&v1.TopologySpec{NodesF: []*v1.Node{appSoundNode("guest", "kvm")}})
			app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[{"general":{"hostname":"guest"},`+tc.output+`}]}}}`)

			err := app.PreStart(stubAppRuntime(t), exp)
			if !errors.Is(err, tc.want) {
				t.Fatalf("PreStart() = %v, want %v", err, tc.want)
			}

			if tc.want != nil {
				return
			}

			if got := exp.Spec.Topology().Nodes()[0].Hardware().Sound(); got != tc.sound {
				t.Errorf("hardware sound = %q, want %q", got, tc.sound)
			}
		})
	}
}

// A node may have no hardware in the app's output or in its input.
func TestUserAppAcceptsNodeWithoutHardware(t *testing.T) { //nolint:paralleltest // changes PATH
	exp := types.NewExperiment(store.ConfigMetadata{Name: "app-sound-no-hardware"})
	exp.Spec.SetTopology(&v1.TopologySpec{NodesF: []*v1.Node{
		appSoundNode("output-bare", "kvm"),
		{GeneralF: &v1.General{HostnameF: "input-bare", VMTypeF: "kvm"}},
	}})
	app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[
		{"general":{"hostname":"output-bare","vm_type":"kvm"},"hardware":null},
		{"general":{"hostname":"input-bare","vm_type":"kvm"},"hardware":{"memory":1024}}
	]}}}`)

	if err := app.Configure(stubAppRuntime(t), exp); err != nil {
		t.Fatalf("Configure() error = %v", err)
	}

	nodes := exp.Spec.Topology().Nodes()
	if len(nodes) != 2 {
		t.Fatalf("the experiment has %d nodes, want 2", len(nodes))
	}

	for _, node := range nodes {
		if got := node.Hardware().Sound(); got != "" {
			t.Errorf("node %s: hardware sound = %q, want none", node.General().Hostname(), got)
		}
	}
}

func appTopologySound(t *testing.T, exp *types.Experiment) string {
	t.Helper()

	topo, ok := exp.Spec.Topology().(*v1.TopologySpec)
	if !ok {
		t.Fatalf("topology is a %T, want *v1.TopologySpec", exp.Spec.Topology())
	}

	return topo.SoundF
}

func appSoundNode(name, vmType string) *v1.Node {
	return &v1.Node{
		GeneralF:  &v1.General{HostnameF: name, VMTypeF: vmType},
		HardwareF: &v1.Hardware{SoundF: v1.SoundAC97, MemoryF: 512},
	}
}

// An app that returns one hardware setting of a node keeps each one that it leaves out: the machine, the vga and the
// sound are kept apart.
func TestUserAppKeepsHardwareAndSoundApart(t *testing.T) { //nolint:paralleltest // changes PATH
	tests := map[string]struct {
		hardware            string
		machine, vga, sound string
	}{
		"only machine": {`{"machine":"q35"}`, "q35", "virtio", "ac97"},
		"only vga":     {`{"vga":"qxl"}`, "pc-q35-6.2", "qxl", "ac97"},
		"only sound":   {`{"sound":"hda"}`, "pc-q35-6.2", "virtio", "hda"},
		"none":         {`{}`, "pc-q35-6.2", "virtio", "ac97"},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			node := appHardwareNode("guest")
			node.HardwareF.SoundF = "ac97"

			exp := types.NewExperiment(store.ConfigMetadata{Name: "app-apart"})
			exp.Spec.SetTopology(&v1.TopologySpec{NodesF: []*v1.Node{node}})
			app := stubUserAppOutput(t, `{"spec":{"topology":{"nodes":[`+
				`{"general":{"hostname":"guest","vm_type":"kvm"},"hardware":`+tc.hardware+`}]}}}`)

			if err := app.PreStart(stubAppRuntime(t), exp); err != nil {
				t.Fatalf("PreStart() = %v", err)
			}

			got := exp.Spec.Topology().Nodes()[0].Hardware()
			if got.Machine() != tc.machine || got.VGA() != tc.vga || got.Sound() != tc.sound {
				t.Errorf("hardware = machine %q, vga %q, sound %q, want %q, %q, %q",
					got.Machine(), got.VGA(), got.Sound(), tc.machine, tc.vga, tc.sound)
			}
		})
	}
}
