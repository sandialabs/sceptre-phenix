package builder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/types/builder"
	"phenix/util/firecracker"
)

// fakePreflight is a [PreflightEnvironment] whose sources each test sets. A
// source left nil answers with nothing. An error set for it is returned.
type fakePreflight struct {
	hosts         []PreflightHost
	hostsErr      error
	images        []PreflightImage
	imagesErr     error
	apps          []string
	appsErr       error
	appsCalled    bool
	scenarios     map[string][]string
	scenarioErrs  map[string]error
	experiment    PreflightExperiment
	experimentErr error
	vlans         []PreflightVLAN
	vlansHidden   bool
	vlansErr      error
	excepted      string
	bridges       map[string][]string
	bridgesErr    error
	// block, when set, keeps ClusterHosts from answering until it is closed.
	block chan struct{}
}

func (f *fakePreflight) ClusterHosts(context.Context) ([]PreflightHost, error) {
	if f.block != nil {
		<-f.block
	}

	return f.hosts, f.hostsErr
}

func (f *fakePreflight) DiskImages(context.Context) ([]PreflightImage, error) {
	return f.images, f.imagesErr
}

func (f *fakePreflight) Apps(context.Context) ([]string, error) {
	f.appsCalled = true

	return f.apps, f.appsErr
}

func (f *fakePreflight) ScenarioApps(_ context.Context, scenario string) ([]string, error) {
	if err := f.scenarioErrs[scenario]; err != nil {
		return nil, err
	}

	apps, ok := f.scenarios[scenario]
	if !ok {
		return nil, fmt.Errorf("scenario %s: %w", scenario, ErrNotFound)
	}

	return apps, nil
}

func (f *fakePreflight) Experiment(context.Context, string) (PreflightExperiment, error) {
	return f.experiment, f.experimentErr
}

func (f *fakePreflight) VLANsInUse(_ context.Context, except string) (PreflightVLANs, error) {
	f.excepted = except

	return PreflightVLANs{InUse: f.vlans, Hidden: f.vlansHidden}, f.vlansErr
}

func (f *fakePreflight) Bridges(context.Context) (map[string][]string, error) {
	return f.bridges, f.bridgesErr
}

// preflightNode is a device node named hostname with the given spec.
func preflightNode(id, hostname string, spec map[string]any, handles ...builder.InterfaceHandle) builder.Node {
	return builder.Node{
		ID: id, Kind: builder.NodeKindDevice,
		Device: &builder.Device{Hostname: hostname, Spec: spec, Interfaces: handles},
	}
}

// runOne makes one check on doc against env.
func runOne(t *testing.T, doc *builder.Document, check PreflightCheck, experiment string, env PreflightEnvironment) PreflightResult {
	t.Helper()

	report := RunPreflight(t.Context(), doc, PreflightRequest{
		Checks: []PreflightCheck{check}, Experiment: experiment, Timeout: 0,
	}, env)

	if len(report.Checks) != 1 || report.Checks[0].Name != check {
		t.Fatalf("RunPreflight(%s) = %+v, want a report of the one check", check, report)
	}

	return report.Checks[0]
}

// issueCodes returns the code of each issue, in order.
func issueCodes(issues []builder.Issue) []builder.Code {
	codes := make([]builder.Code, len(issues))
	for i, issue := range issues {
		codes[i] = issue.Code
	}

	return codes
}

// resultDiff returns how two results differ, as cmp.Diff does, in all but
// their summaries and the text of their issues, which a test checks the parts
// of it needs on its own.
func resultDiff(want, got PreflightResult) string {
	return cmp.Diff(want, got, cmpopts.EquateEmpty(),
		cmpopts.IgnoreFields(PreflightResult{}, "Summary"), cmpopts.IgnoreFields(builder.Issue{}, "Message"))
}

// unavailableDiff returns how result differs, as cmp.Diff does, from a check
// that is unavailable for the reason summary gives, in its summary and in its
// one issue.
func unavailableDiff(result PreflightResult, summary string) string {
	want := PreflightResult{
		Name: result.Name, Status: PreflightUnavailable, Summary: summary,
		Issues: []builder.Issue{{Code: builder.CodePreflightUnavailable, Severity: builder.SeverityWarning}},
	}

	return cmp.Diff(want, result, cmpopts.IgnoreFields(builder.Issue{}, "Message"))
}

func capacityDocument() *builder.Document {
	doc := builder.NewDocument("capacity")
	doc.Nodes = []builder.Node{
		preflightNode("n-web", "web", map[string]any{"hardware": map[string]any{"vcpus": float64(2), "memory": float64(2048)}}),
		preflightNode("n-db", "db", map[string]any{}),
		preflightNode("n-ext", "ext", map[string]any{"external": true, "hardware": map[string]any{"vcpus": float64(64)}}),
		{ID: "n-note", Kind: builder.NodeKindNote, Note: &builder.Note{Text: "x"}},
	}

	return doc
}

// TestPreflightDefaultsMatchSchema checks that the vCPUs and memory that
// preflight gives a device without them are the defaults of the phenix node
// schema. The editor header uses the same defaults (resources.js), and its
// test checks them against the schema bundle.
func TestPreflightDefaultsMatchSchema(t *testing.T) {
	node, _ := builder.PhenixDefs()[builder.PhenixDefPrefix+"minimega_node"].(map[string]any)
	properties, _ := node["properties"].(map[string]any)
	hardware, _ := properties["hardware"].(map[string]any)
	fields, _ := hardware["properties"].(map[string]any)

	for name, want := range map[string]int{"vcpus": preflightDefaultVCPUs, "memory": preflightDefaultMemory} {
		field, _ := fields[name].(map[string]any)

		got, ok := specWhole(field["default"])
		if !ok {
			t.Errorf("default of hardware.%s in the phenix schema = %v, want a positive whole number", name, field["default"])

			continue
		}

		if got != want {
			t.Errorf("default of hardware.%s in the phenix schema = %d, want preflight's %d", name, got, want)
		}
	}
}

// The capacity check counts every device but an external one, with phenix's
// defaults for what a spec leaves out, against the schedulable hosts.
func TestPreflightCapacityPasses(t *testing.T) {
	env := &fakePreflight{hosts: []PreflightHost{
		{Name: "h1", CPUs: 8, CPUCommit: 4, MemTotal: 16384, MemCommit: 8192},
		{Name: "h2", CPUs: 4, CPUCommit: 2, MemTotal: 8192, MemCommit: 4096},
	}}

	result := runOne(t, capacityDocument(), PreflightCapacity, "", env)

	want := PreflightResult{
		Name: PreflightCapacity, Status: PreflightPassed,
		Summary: "Needed: 3 vCPUs and 2560 MB of memory for 2 devices. Free: 6 vCPUs and 12288 MB on 2 schedulable hosts.",
	}

	if diff := cmp.Diff(want, result, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("RunPreflight(capacity) mismatch (-want +got):\n%s", diff)
	}
}

// A device larger than every host and too little memory fail the check. Too
// few free CPUs is a warning, since VMs share CPUs.
func TestPreflightCapacityFails(t *testing.T) {
	doc := capacityDocument()
	doc.Nodes = append(doc.Nodes, preflightNode("n-big", "big", map[string]any{
		"hardware": map[string]any{"vcpus": "16", "memory": "32768"},
	}))

	env := &fakePreflight{hosts: []PreflightHost{{Name: "h1", CPUs: 8, CPUCommit: 0, MemTotal: 16384, MemCommit: 0}}}

	result := runOne(t, doc, PreflightCapacity, "", env)

	want := PreflightResult{Name: PreflightCapacity, Status: PreflightFailed, Issues: []builder.Issue{
		{
			Code: builder.CodePreflightCapacityVMTooBig, Severity: builder.SeverityError,
			Path: "nodes[4].device.spec.hardware.vcpus", NodeID: "n-big", Field: "spec.hardware.vcpus",
		},
		{
			Code: builder.CodePreflightCapacityVMTooBig, Severity: builder.SeverityError,
			Path: "nodes[4].device.spec.hardware.memory", NodeID: "n-big", Field: "spec.hardware.memory",
		},
		{Code: builder.CodePreflightCapacityMemory, Severity: builder.SeverityError},
		{Code: builder.CodePreflightCapacityCPU, Severity: builder.SeverityWarning},
	}}

	if diff := resultDiff(want, result); diff != "" {
		t.Errorf("RunPreflight(capacity) mismatch (-want +got):\n%s", diff)
	}

	if len(result.Issues) > 1 && !strings.Contains(result.Issues[1].Message, "32768 MB") {
		t.Errorf("RunPreflight(capacity) memory issue message = %q, want it about big's 32768 MB", result.Issues[1].Message)
	}
}

// A device must fit on one host: 16 vCPUs and 8 GB fit neither 16 CPUs with
// 4 GB nor 4 CPUs with 16 GB.
func TestPreflightCapacityNeedsOneHostForBoth(t *testing.T) {
	doc := capacityDocument()
	doc.Nodes = append(doc.Nodes, preflightNode("n-big", "big", map[string]any{
		"hardware": map[string]any{"vcpus": float64(16), "memory": float64(8192)},
	}))

	env := &fakePreflight{hosts: []PreflightHost{
		{Name: "wide", CPUs: 16, CPUCommit: 0, MemTotal: 4096, MemCommit: 0},
		{Name: "deep", CPUs: 4, CPUCommit: 0, MemTotal: 16384, MemCommit: 0},
	}}

	result := runOne(t, doc, PreflightCapacity, "", env)

	want := PreflightResult{Name: PreflightCapacity, Status: PreflightFailed, Issues: []builder.Issue{{
		Code: builder.CodePreflightCapacityVMTooBig, Severity: builder.SeverityError,
		Path: "nodes[4].device.spec.hardware.vcpus", NodeID: "n-big", Field: "spec.hardware.vcpus",
	}}}

	if diff := resultDiff(want, result); diff != "" {
		t.Errorf("RunPreflight(capacity) mismatch (-want +got):\n%s", diff)
	}

	if len(result.Issues) > 0 && !strings.Contains(result.Issues[0].Message, "no single schedulable host") {
		t.Errorf("RunPreflight(capacity) issue message = %q, want big fitting no single host", result.Issues[0].Message)
	}

	env.hosts = append(env.hosts, PreflightHost{Name: "both", CPUs: 16, CPUCommit: 0, MemTotal: 8192, MemCommit: 0})

	result = runOne(t, doc, PreflightCapacity, "", env)

	want = PreflightResult{Name: PreflightCapacity, Status: PreflightPassed}
	if diff := resultDiff(want, result); diff != "" {
		t.Errorf("RunPreflight(capacity) with a host that holds big mismatch (-want +got):\n%s", diff)
	}
}

// The capacity check is unavailable when the role may not list the hosts or
// minimega cannot be reached, and says why.
func TestPreflightCapacityUnavailable(t *testing.T) {
	for _, test := range []struct {
		name    string
		err     error
		summary string
	}{
		{
			name:    "no permission",
			err:     NewPreflightUnavailable("your role cannot list the cluster hosts"),
			summary: "Your role cannot list the cluster hosts.",
		},
		{
			name:    "an error",
			err:     errors.New("no cluster hosts found"),
			summary: "The server could not read the cluster hosts: no cluster hosts found.",
		},
		{name: "no hosts", err: nil, summary: "The server lists no schedulable cluster host."},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := runOne(t, capacityDocument(), PreflightCapacity, "", &fakePreflight{hostsErr: test.err})
			if diff := unavailableDiff(result, test.summary); diff != "" {
				t.Errorf("RunPreflight(capacity) mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// networkDocument has networks EXP (101) and MGMT (300). Device a uses both, on
// bridge lab, and the external device b is left out.
func networkDocument() *builder.Document {
	alias := func(n int) *int { return &n }

	doc := builder.NewDocument("network")
	doc.Networks = []builder.Network{
		{ID: "net-exp", Name: "EXP", Alias: alias(101)},
		{ID: "net-mgmt", Name: "MGMT", Alias: alias(300)},
	}
	doc.Nodes = []builder.Node{
		preflightNode("n-a", "a", map[string]any{"network": map[string]any{"interfaces": []any{
			map[string]any{"name": "eth0", "vlan": ""},
			map[string]any{"name": "eth1", "vlan": "MGMT", "bridge": "lab"},
		}}}, builder.InterfaceHandle{ID: "h-eth0", Name: "ETH0", Index: 0}),
		{ID: "n-sw", Kind: builder.NodeKindSwitch, Switch: &builder.Switch{NetworkID: "net-exp"}},
		preflightNode("n-b", "b", map[string]any{"external": true, "network": map[string]any{"interfaces": []any{
			map[string]any{"name": "eth0", "vlan": "OTHER", "bridge": "elsewhere"},
		}}}),
	}
	doc.Edges = []builder.Edge{{
		ID: "e1", SourceNodeID: "n-a", SourceHandleID: "h-eth0", TargetNodeID: "n-sw", NetworkID: "net-exp",
	}}

	return doc
}

// labBridgeIssue is the warning that bridge lab, on a's eth1, is missing.
func labBridgeIssue() builder.Issue {
	return builder.Issue{
		Code: builder.CodePreflightNetworkBridge, Severity: builder.SeverityWarning,
		Path: "nodes[0].device.spec.network.interfaces[1].bridge", NodeID: "n-a", Field: "spec.network.interfaces.1.bridge",
	}
}

// The network check compares VLANs, aliases and bridges with the range, the
// running experiments and the hosts. A missing bridge is a warning.
func TestPreflightNetworkFindsEveryProblem(t *testing.T) {
	env := &fakePreflight{
		experiment: PreflightExperiment{VLANMin: 100, VLANMax: 200, DefaultBridge: ""},
		vlans:      []PreflightVLAN{{ID: 101, Alias: "X", Experiment: "other"}, {ID: 102, Alias: "Y", Experiment: "third"}},
		bridges:    map[string][]string{"h1": {"phenix"}, "h2": {"lab", "phenix"}},
	}

	result := runOne(t, networkDocument(), PreflightNetwork, "exp", env)

	want := PreflightResult{Name: PreflightNetwork, Status: PreflightFailed, Issues: []builder.Issue{
		{
			Code: builder.CodePreflightNetworkVLANRange, Severity: builder.SeverityError,
			Path: "networks[1].alias", NetworkID: "net-mgmt",
		},
		{
			Code: builder.CodePreflightNetworkAliasInUse, Severity: builder.SeverityError,
			Path: "networks[0].alias", NetworkID: "net-exp",
		},
		labBridgeIssue(),
	}}

	if diff := resultDiff(want, result); diff != "" {
		t.Errorf("RunPreflight(network) mismatch (-want +got):\n%s", diff)
	}

	if len(result.Issues) == len(want.Issues) {
		if message := result.Issues[1].Message; !strings.Contains(message, `running experiment other uses for VLAN "X"`) {
			t.Errorf("RunPreflight(network) alias issue message = %q, want EXP's alias in use by other", message)
		}

		if message := result.Issues[2].Message; !strings.Contains(message, "host h1") {
			t.Errorf("RunPreflight(network) bridge issue message = %q, want lab missing on h1", message)
		}
	}

	if env.excepted != "exp" {
		t.Errorf("VLANsInUse left out %q, want exp", env.excepted)
	}

	if want := "The diagram's devices use 2 VLANs. " +
		"The VLAN range of experiment exp is 100 to 200"; !strings.HasPrefix(result.Summary, want) {
		t.Errorf("RunPreflight(network) summary = %q, want it to start with %q", result.Summary, want)
	}

	if strings.Contains(result.Summary, "cannot list") {
		t.Errorf("RunPreflight(network) summary = %q, want no note of running experiments left out, since none was",
			result.Summary)
	}
}

// A running experiment the caller may not see is left out, and the summary
// says so without naming it.
func TestPreflightNetworkNotesHiddenExperiments(t *testing.T) {
	env := &fakePreflight{
		vlans:       []PreflightVLAN{{ID: 300, Alias: "M", Experiment: "seen"}},
		vlansHidden: true,
		bridges:     map[string][]string{"h1": {"lab", "phenix"}},
	}

	result := runOne(t, networkDocument(), PreflightNetwork, "", env)

	// Only MGMT's alias, which seen uses, fails the check.
	want := PreflightResult{Name: PreflightNetwork, Status: PreflightFailed, Issues: []builder.Issue{{
		Code: builder.CodePreflightNetworkAliasInUse, Severity: builder.SeverityError,
		Path: "networks[1].alias", NetworkID: "net-mgmt",
	}}}

	if diff := resultDiff(want, result); diff != "" {
		t.Errorf("RunPreflight(network) mismatch (-want +got):\n%s", diff)
	}

	note := "The check compared 2 VLAN aliases with running experiments. " +
		"The check did not compare running experiments that your role cannot list"
	if !strings.Contains(result.Summary, note) {
		t.Errorf("RunPreflight(network) summary = %q, want it to contain %q", result.Summary, note)
	}

	env.vlans = nil

	result = runOne(t, networkDocument(), PreflightNetwork, "", env)

	want = PreflightResult{Name: PreflightNetwork, Status: PreflightPassed}
	if diff := resultDiff(want, result); diff != "" {
		t.Errorf("RunPreflight(network) with no VLAN in use mismatch (-want +got):\n%s", diff)
	}

	if !strings.Contains(result.Summary, note) {
		t.Errorf("RunPreflight(network) with no VLAN in use summary = %q, want it to contain %q", result.Summary, note)
	}
}

// A range smaller than the VLANs the devices use fails the check. Without
// an experiment no range applies, and the default bridge is phenix.
func TestPreflightNetworkRange(t *testing.T) {
	doc := networkDocument()

	env := &fakePreflight{
		experiment: PreflightExperiment{VLANMin: 101, VLANMax: 101, DefaultBridge: "mine"},
		bridges:    map[string][]string{"h1": {"lab", "phenix"}},
	}

	result := runOne(t, doc, PreflightNetwork, "exp", env)

	// The range is too small for 2 VLANs, and the experiment's default bridge
	// mine is missing.
	want := PreflightResult{Name: PreflightNetwork, Status: PreflightFailed, Issues: []builder.Issue{
		{Code: builder.CodePreflightNetworkVLANRange, Severity: builder.SeverityError},
		{
			Code: builder.CodePreflightNetworkVLANRange, Severity: builder.SeverityError,
			Path: "networks[1].alias", NetworkID: "net-mgmt",
		},
		{Code: builder.CodePreflightNetworkBridge, Severity: builder.SeverityWarning},
	}}

	if diff := resultDiff(want, result); diff != "" {
		t.Errorf("RunPreflight(network) mismatch (-want +got):\n%s", diff)
	}

	if len(result.Issues) == len(want.Issues) {
		if message := result.Issues[0].Message; !strings.Contains(message, "has 1 VLAN") {
			t.Errorf("RunPreflight(network) range issue message = %q, want the range too small for 2 VLANs", message)
		}

		if message := result.Issues[2].Message; !strings.Contains(message, `"mine"`) {
			t.Errorf("RunPreflight(network) bridge issue message = %q, want the default bridge mine missing", message)
		}
	}

	result = runOne(t, doc, PreflightNetwork, "", env)

	want = PreflightResult{Name: PreflightNetwork, Status: PreflightPassed}
	if diff := resultDiff(want, result); diff != "" {
		t.Errorf("RunPreflight(network) without an experiment mismatch (-want +got):\n%s", diff)
	}

	if note := "No VLAN range applies, because the check has no experiment"; !strings.Contains(result.Summary, note) {
		t.Errorf("RunPreflight(network) without an experiment summary = %q, want it to contain %q", result.Summary, note)
	}
}

// The issue of a missing default bridge is located at the interface that names
// it, if one does, whatever other interfaces use it without its name.
func TestPreflightNetworkNamedDefaultBridge(t *testing.T) {
	doc := builder.NewDocument("bridges")
	doc.Nodes = []builder.Node{preflightNode("n-a", "a", map[string]any{"network": map[string]any{"interfaces": []any{
		map[string]any{"name": "eth0"}, map[string]any{"name": "eth1", "bridge": "mine"},
	}}})}

	env := &fakePreflight{
		experiment: PreflightExperiment{DefaultBridge: "mine"}, bridges: map[string][]string{"h1": {"phenix"}},
	}

	want := PreflightResult{Name: PreflightNetwork, Status: PreflightPassed, Issues: []builder.Issue{labBridgeIssue()}}
	if diff := resultDiff(want, runOne(t, doc, PreflightNetwork, "exp", env)); diff != "" {
		t.Errorf("RunPreflight(network) mismatch (-want +got):\n%s", diff)
	}
}

// A part of the network check that cannot be read leaves the check unavailable.
// The other parts are still checked.
func TestPreflightNetworkPartlyUnavailable(t *testing.T) {
	env := &fakePreflight{
		experimentErr: NewPreflightUnavailable("experiment exp does not exist, or your role cannot read it"),
		vlansErr:      NewPreflightUnavailable("your role cannot list experiments"),
		bridges:       map[string][]string{"h1": {"other"}},
	}

	result := runOne(t, networkDocument(), PreflightNetwork, "exp", env)

	// The bridge lab is still checked. The default bridge, unknown, is not.
	unavailable := builder.Issue{Code: builder.CodePreflightUnavailable, Severity: builder.SeverityWarning}
	want := PreflightResult{
		Name: PreflightNetwork, Status: PreflightUnavailable,
		Issues: []builder.Issue{labBridgeIssue(), unavailable, unavailable},
	}

	if diff := resultDiff(want, result); diff != "" {
		t.Errorf("RunPreflight(network) mismatch (-want +got):\n%s", diff)
	}

	if note := "Experiment exp does not exist"; !strings.Contains(result.Summary, note) {
		t.Errorf("RunPreflight(network) summary = %q, want it to contain %q", result.Summary, note)
	}

	env = &fakePreflight{bridgesErr: errors.New("unable to dial"), vlans: nil}

	result = runOne(t, networkDocument(), PreflightNetwork, "", env)

	if result.Status != PreflightUnavailable {
		t.Errorf("RunPreflight(network) when minimega fails status = %s, want %s", result.Status, PreflightUnavailable)
	}

	if note := "The server could not read the bridges of the cluster hosts: unable to dial"; !strings.Contains(result.Summary, note) {
		t.Errorf("RunPreflight(network) when minimega fails summary = %q, want it to contain %q", result.Summary, note)
	}
}

func disksDocument() *builder.Document {
	drives := func(images ...string) []any {
		list := make([]any, len(images))
		for i, image := range images {
			list[i] = map[string]any{"image": image}
		}

		return list
	}

	hardware := func(images ...string) map[string]any { return map[string]any{"drives": drives(images...)} }
	container := map[string]any{"vm_type": "container"}

	doc := builder.NewDocument("disks")
	doc.Nodes = []builder.Node{
		preflightNode("n-vm1", "vm1", map[string]any{"hardware": hardware("/phenix/images/base.qc2", "tools.iso")}),
		preflightNode("n-vm2", "vm2", map[string]any{"hardware": hardware("missing.qc2")}),
		preflightNode("n-ct1", "ct1", map[string]any{"general": container, "hardware": hardware("base.qc2")}),
		preflightNode("n-ct2", "ct2", map[string]any{"general": container, "hardware": hardware("alpine_rootfs.tgz")}),
		preflightNode("n-vm3", "vm3", map[string]any{
			"general": map[string]any{"vm_type": "kvm"}, "hardware": hardware("", "alpine_rootfs.tgz"),
		}),
		preflightNode("n-ext", "ext", map[string]any{"external": true, "hardware": hardware("gone.qc2")}),
	}

	return doc
}

// The disks check looks each drive image up by file name and checks its kind
// against the device's. External devices are left out.
func TestPreflightDisks(t *testing.T) {
	env := &fakePreflight{images: []PreflightImage{
		{Name: "base.qc2", Kind: PreflightImageVM},
		{Name: "alpine_rootfs.tgz", Kind: PreflightImageContainer},
		{Name: "tools.iso", Kind: PreflightImageISO},
	}}

	result := runOne(t, disksDocument(), PreflightDisks, "", env)

	want := PreflightResult{
		Name: PreflightDisks, Status: PreflightFailed,
		Summary: "Found: 3 of 6 drive images, among the server's 3 disk images.",
		Issues: []builder.Issue{
			{
				Code: builder.CodePreflightDiskMissing, Severity: builder.SeverityError,
				Path: "nodes[1].device.spec.hardware.drives[0].image", NodeID: "n-vm2", Field: "spec.hardware.drives.0.image",
			},
			{
				Code: builder.CodePreflightDiskKind, Severity: builder.SeverityError,
				Path: "nodes[2].device.spec.hardware.drives[0].image", NodeID: "n-ct1", Field: "spec.hardware.drives.0.image",
			},
			{
				Code: builder.CodePreflightDiskKind, Severity: builder.SeverityError,
				Path: "nodes[4].device.spec.hardware.drives[1].image", NodeID: "n-vm3", Field: "spec.hardware.drives.1.image",
			},
		},
	}

	if diff := cmp.Diff(want, result, cmpopts.IgnoreFields(builder.Issue{}, "Message")); diff != "" {
		t.Errorf("RunPreflight(disks) mismatch (-want +got):\n%s", diff)
	}

	if len(result.Issues) == len(want.Issues) {
		if message := result.Issues[1].Message; !strings.Contains(message, "is a container") {
			t.Errorf("RunPreflight(disks) ct1 issue message = %q, want the container ct1 with a VM image", message)
		}

		if message := result.Issues[2].Message; !strings.Contains(message, "a container image") {
			t.Errorf("RunPreflight(disks) vm3 issue message = %q, want the kvm VM vm3 with a container image", message)
		}
	}
}

// A diagram whose devices name no drive image passes the disks check.
func TestPreflightDisksWithoutDrives(t *testing.T) {
	doc := builder.NewDocument("diskless")
	doc.Nodes = []builder.Node{preflightNode("n-a", "a", map[string]any{})}

	env := &fakePreflight{images: []PreflightImage{{Name: "base.qc2", Kind: PreflightImageVM}}}

	want := PreflightResult{Name: PreflightDisks, Status: PreflightPassed, Summary: "No device names a drive image."}
	if diff := cmp.Diff(want, runOne(t, doc, PreflightDisks, "", env), cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("RunPreflight(disks) mismatch (-want +got):\n%s", diff)
	}
}

// The disks check is unavailable without the permission, when the images cannot
// be read, and when the server lists none.
func TestPreflightDisksUnavailable(t *testing.T) {
	for _, test := range []struct {
		name    string
		env     *fakePreflight
		summary string
	}{
		{
			name:    "no permission",
			env:     &fakePreflight{imagesErr: NewPreflightUnavailable("your role cannot list the disk images")},
			summary: "Your role cannot list the disk images.",
		},
		{
			name:    "no images",
			env:     &fakePreflight{images: []PreflightImage{}},
			summary: "The server listed no disk images, as it does when it cannot reach minimega.",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if diff := unavailableDiff(runOne(t, disksDocument(), PreflightDisks, "", test.env), test.summary); diff != "" {
				t.Errorf("RunPreflight(disks) mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// The apps check fails on a missing app or scenario. A scenario the role may not
// read leaves it unavailable.
func TestPreflightApps(t *testing.T) {
	doc := builder.NewDocument("apps")
	doc.Scenarios = []string{"s1", "s2", "s3", "hidden"}

	env := &fakePreflight{
		apps:         []string{"ntp", "serial", "startup", "vrouter", "scorch"},
		scenarios:    map[string][]string{"s1": {"scorch", "vrouter"}, "s2": {"nope"}},
		scenarioErrs: map[string]error{"hidden": NewPreflightUnavailable("your role cannot read scenario hidden")},
	}

	result := runOne(t, doc, PreflightApps, "", env)

	want := PreflightResult{
		Name: PreflightApps, Status: PreflightFailed,
		Summary: "Found: 2 of 3 apps in 2 scenarios. The server could not read 2 scenarios.",
		Issues: []builder.Issue{
			{Code: builder.CodePreflightAppMissing, Severity: builder.SeverityError, Path: "scenarios[1]"},
			{Code: builder.CodePreflightScenarioMissing, Severity: builder.SeverityError, Path: "scenarios[2]"},
			{Code: builder.CodePreflightScenarioUnread, Severity: builder.SeverityWarning, Path: "scenarios[3]"},
		},
	}

	if diff := cmp.Diff(want, result, cmpopts.IgnoreFields(builder.Issue{}, "Message")); diff != "" {
		t.Errorf("RunPreflight(apps) mismatch (-want +got):\n%s", diff)
	}

	if len(result.Issues) == len(want.Issues) {
		if message := result.Issues[0].Message; !strings.Contains(message, `app "nope"`) {
			t.Errorf("RunPreflight(apps) app issue message = %q, want s2's app nope", message)
		}

		if message := result.Issues[1].Message; !strings.Contains(message, "does not exist") {
			t.Errorf("RunPreflight(apps) scenario issue message = %q, want s3 missing", message)
		}

		if message, want := result.Issues[2].Message, "your role cannot read scenario hidden"; message != want {
			t.Errorf("RunPreflight(apps) unread scenario issue message = %q, want %q", message, want)
		}
	}

	doc.Scenarios = []string{"s1"}

	want = PreflightResult{Name: PreflightApps, Status: PreflightPassed, Summary: "Found: 2 of 2 apps in 1 scenario."}
	if diff := cmp.Diff(want, runOne(t, doc, PreflightApps, "", env), cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("RunPreflight(apps) with every app found mismatch (-want +got):\n%s", diff)
	}

	doc.Scenarios = []string{"s1", "hidden"}

	if result := runOne(t, doc, PreflightApps, "", env); result.Status != PreflightUnavailable {
		t.Errorf("RunPreflight(apps) with only a scenario it may not read status = %s, want %s",
			result.Status, PreflightUnavailable)
	}
}

// Without scenarios no app is needed, and nothing is read. Without the
// permission to list apps the check is unavailable.
func TestPreflightAppsWithoutScenariosOrPermission(t *testing.T) {
	doc := builder.NewDocument("apps")
	env := &fakePreflight{appsErr: NewPreflightUnavailable("your role cannot list the apps")}

	if result := runOne(t, doc, PreflightApps, "", env); result.Status != PreflightPassed {
		t.Errorf("RunPreflight(apps) without scenarios status = %s, want %s", result.Status, PreflightPassed)
	}

	if env.appsCalled {
		t.Error("RunPreflight(apps) without scenarios read the apps, want them not read")
	}

	doc.Scenarios = []string{"s1"}

	if diff := unavailableDiff(runOne(t, doc, PreflightApps, "", env), "Your role cannot list the apps."); diff != "" {
		t.Errorf("RunPreflight(apps) without the permission mismatch (-want +got):\n%s", diff)
	}
}

// The report keeps the order asked. With no hosts the capacity check is
// unavailable.
func TestRunPreflightOrder(t *testing.T) {
	doc := disksDocument()
	env := &fakePreflight{images: []PreflightImage{{Name: "base.qc2", Kind: PreflightImageVM}}}

	report := RunPreflight(t.Context(), doc, PreflightRequest{
		Checks:     []PreflightCheck{PreflightApps, PreflightCapacity, PreflightDisks},
		Experiment: "",
		Timeout:    time.Minute,
	}, env)

	names := make([]PreflightCheck, len(report.Checks))
	for i, result := range report.Checks {
		names[i] = result.Name
	}

	if want := []PreflightCheck{PreflightApps, PreflightCapacity, PreflightDisks}; !slices.Equal(names, want) {
		t.Fatalf("RunPreflight checks = %v, want %v", names, want)
	}

	want := PreflightReport{
		Passed:      []PreflightCheck{PreflightApps},
		Failed:      []PreflightCheck{PreflightDisks},
		Unavailable: []PreflightCheck{PreflightCapacity},
	}

	if diff := cmp.Diff(want, report, cmpopts.IgnoreFields(PreflightReport{}, "Checks")); diff != "" {
		t.Errorf("RunPreflight mismatch (-want +got):\n%s", diff)
	}
}

// A check that times out is unavailable. Only the blocked check runs, so
// machine load does not matter.
func TestRunPreflightTimeout(t *testing.T) {
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })

	report := RunPreflight(t.Context(), disksDocument(), PreflightRequest{
		Checks:     []PreflightCheck{PreflightCapacity},
		Experiment: "",
		Timeout:    20 * time.Millisecond,
	}, &fakePreflight{block: block})

	if len(report.Checks) != 1 {
		t.Fatalf("RunPreflight checks = %v, want the capacity check", report.Checks)
	}

	if diff := unavailableDiff(report.Checks[0], "The check did not finish within 20ms."); diff != "" {
		t.Errorf("RunPreflight capacity check that timed out mismatch (-want +got):\n%s", diff)
	}
}

func TestParsePreflightCheck(t *testing.T) {
	for _, check := range PreflightChecks() {
		if got, ok := ParsePreflightCheck(string(check)); !ok || got != check {
			t.Errorf("ParsePreflightCheck(%q) = %q, %t; want %q, true", check, got, ok, check)
		}
	}

	for _, name := range []string{"", "Capacity", "network ", "everything"} {
		if got, ok := ParsePreflightCheck(name); ok {
			t.Errorf("ParsePreflightCheck(%q) = %q, true; want false", name, got)
		}
	}
}

func TestPreflightUnavailableErrorMessage(t *testing.T) {
	const reason = "your role cannot list the cluster hosts"

	err := NewPreflightUnavailable(reason)

	var unavailable *PreflightUnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatalf("NewPreflightUnavailable(%q) = %T, want a *PreflightUnavailableError", reason, err)
	}

	if got := err.Error(); got != reason {
		t.Errorf("NewPreflightUnavailable(%q).Error() = %q, want the reason", reason, got)
	}
}

// A check that RunPreflight does not know is unavailable, and the other
// checks still run.
func TestRunPreflightUnknownCheck(t *testing.T) {
	report := RunPreflight(t.Context(), disksDocument(), PreflightRequest{
		Checks: []PreflightCheck{"everything", PreflightApps}, Experiment: "", Timeout: 0,
	}, &fakePreflight{})

	want := PreflightReport{
		Passed: []PreflightCheck{PreflightApps}, Failed: []PreflightCheck{}, Unavailable: []PreflightCheck{"everything"},
	}

	if diff := cmp.Diff(want, report, cmpopts.IgnoreFields(PreflightReport{}, "Checks")); diff != "" {
		t.Errorf("RunPreflight(everything, apps) mismatch (-want +got):\n%s", diff)
	}

	if len(report.Checks) == 2 {
		if diff := unavailableDiff(report.Checks[0], "There is no such check."); diff != "" {
			t.Errorf("RunPreflight(everything) result mismatch (-want +got):\n%s", diff)
		}
	}
}

func TestPreflightSpecWhole(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value any
		want  int
		ok    bool
	}{
		{name: "number", value: float64(4), want: 4, ok: true},
		{name: "largest number", value: float64(math.MaxInt32), want: math.MaxInt32, ok: true},
		{name: "number past the largest", value: float64(math.MaxInt32) + 1},
		{name: "zero", value: float64(0)},
		{name: "negative number", value: float64(-2)},
		{name: "fraction", value: 1.5},
		{name: "int", value: 3, want: 3, ok: true},
		{name: "int zero", value: 0},
		{name: "JSON number", value: json.Number("8"), want: 8, ok: true},
		{name: "JSON number with a fraction", value: json.Number("8.5")},
		{name: "text", value: " 16 ", want: 16, ok: true},
		{name: "text zero", value: "0"},
		{name: "negative text", value: "-1"},
		{name: "text that is not a number", value: "four"},
		{name: "text with an exponent", value: "1e3"},
		{name: "full-width digits", value: "１６"},
		{name: "empty text", value: ""},
		{name: "true", value: true},
		{name: "nothing", value: nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := specWhole(tt.value); got != tt.want || ok != tt.ok {
				t.Errorf("specWhole(%#v) = %d, %t; want %d, %t", tt.value, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestPreflightMessageWords(t *testing.T) {
	for _, tt := range []struct {
		text, want string
	}{
		{text: "", want: ""},
		{text: "x", want: "X."},
		{text: "the check passed.", want: "The check passed."},
		{text: "élan", want: "Élan."},
		{text: "42 hosts", want: "42 hosts."},
	} {
		t.Run("sentence "+tt.text, func(t *testing.T) {
			if got := sentence(tt.text); got != tt.want {
				t.Errorf("sentence(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}

	for _, tt := range []struct {
		names []string
		want  string
	}{
		{names: nil, want: ""},
		{names: []string{"h1"}, want: "h1"},
		{names: []string{"h1", "h2", "h3"}, want: "h1, h2, h3"},
		{names: []string{"h1", "h2", "h3", "h4", "h5"}, want: "h1, h2, h3 and 2 more"},
	} {
		t.Run(fmt.Sprintf("listed %d names", len(tt.names)), func(t *testing.T) {
			if got := listed(tt.names); got != tt.want {
				t.Errorf("listed(%q) = %q, want %q", tt.names, got, tt.want)
			}
		})
	}

	for n, want := range map[int]string{0: "0 hosts", 1: "1 host", 2: "2 hosts"} {
		t.Run("plural "+want, func(t *testing.T) {
			if got := plural(n, "host", "hosts"); got != want {
				t.Errorf("plural(%d, host, hosts) = %q, want %q", n, got, want)
			}
		})
	}
}

func TestPreflightImageKinds(t *testing.T) {
	for _, tt := range []struct {
		kind                                   string
		fitsVM, fitsContainer, fitsFirecracker bool
		words                                  string
	}{
		{kind: PreflightImageVM, fitsVM: true, fitsFirecracker: true, words: "a VM image"},
		{kind: PreflightImageISO, fitsVM: true, words: "an ISO image"},
		{kind: PreflightImageContainer, fitsContainer: true, words: "a container image"},
		{kind: "", fitsVM: true, fitsContainer: true, fitsFirecracker: true, words: "an image of unknown kind"},
		{kind: "vm", fitsVM: true, fitsContainer: true, fitsFirecracker: true, words: "an image of unknown kind"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			if got := imageFits(tt.kind, preflightKVMType); got != tt.fitsVM {
				t.Errorf("imageFits(%q, kvm) = %t, want %t", tt.kind, got, tt.fitsVM)
			}

			if got := imageFits(tt.kind, preflightContainerType); got != tt.fitsContainer {
				t.Errorf("imageFits(%q, container) = %t, want %t", tt.kind, got, tt.fitsContainer)
			}

			if got := imageFits(tt.kind, firecracker.VMType); got != tt.fitsFirecracker {
				t.Errorf("imageFits(%q, firecracker) = %t, want %t", tt.kind, got, tt.fitsFirecracker)
			}

			if got := imageKind(tt.kind); got != tt.words {
				t.Errorf("imageKind(%q) = %q, want %q", tt.kind, got, tt.words)
			}
		})
	}

	got := []string{deviceKind(preflightContainerType), deviceKind(preflightKVMType), deviceKind(firecracker.VMType)}
	if diff := cmp.Diff([]string{"a container", "a kvm VM", "a firecracker VM"}, got); diff != "" {
		t.Errorf("deviceKind(container, kvm, firecracker) mismatch (-want +got):\n%s", diff)
	}
}

// firecrackerSpec is the spec of a firecracker device with a kernel, one
// drive and nics interfaces on VLAN EXP.
func firecrackerSpec(nics int) map[string]any {
	interfaces := make([]any, nics)
	for i := range interfaces {
		interfaces[i] = map[string]any{"name": fmt.Sprintf("eth%d", i), "vlan": "EXP"}
	}

	return map[string]any{
		"general": map[string]any{"vm_type": "firecracker"},
		"hardware": map[string]any{
			"os_type": "linux", "kernel": "vmlinux", "drives": []any{map[string]any{"image": "base.qc2"}},
		},
		"network": map[string]any{"interfaces": interfaces},
	}
}

// The capacity check counts each firecracker device's disks, NICs, vsock and
// entropy device against the limit of 17, or 31 with firecracker-pci, even
// when the hosts cannot be read.
func TestPreflightCapacityFirecrackerDevices(t *testing.T) {
	hosts := []PreflightHost{{Name: "h1", CPUs: 64, CPUCommit: 0, MemTotal: 65536, MemCommit: 0}}

	devicesIssue := builder.Issue{
		Code: builder.CodePreflightCapacityFirecrackerDevices, Severity: builder.SeverityError,
		Path: "nodes[0].device.spec.network.interfaces", NodeID: "n-fc", Field: "spec.network.interfaces",
	}

	for _, tt := range []struct {
		name     string
		nics     int
		advanced map[string]any
		want     []builder.Issue
		message  string
	}{
		{name: "17 devices fit", nics: 14},
		{
			name: "18 devices do not fit", nics: 15, want: []builder.Issue{devicesIssue},
			message: `device "fc" needs 18 Firecracker devices (1 disk, 15 NICs, vsock, entropy); ` +
				"the limit is 17 without firecracker-pci",
		},
		{name: "no entropy device", nics: 15, advanced: map[string]any{"firecracker-entropy": "false"}},
		{name: "31 devices fit with pci", nics: 28, advanced: map[string]any{"firecracker-pci": "true"}},
		{
			name: "32 devices do not fit with pci", nics: 29, advanced: map[string]any{"firecracker-pci": "true"},
			want: []builder.Issue{devicesIssue},
			message: `device "fc" needs 32 Firecracker devices (1 disk, 29 NICs, vsock, entropy); ` +
				"the limit is 31 with firecracker-pci",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec := firecrackerSpec(tt.nics)
			if tt.advanced != nil {
				spec["advanced"] = tt.advanced
			}

			doc := builder.NewDocument("firecracker")
			doc.Nodes = []builder.Node{preflightNode("n-fc", "fc", spec)}

			result := runOne(t, doc, PreflightCapacity, "", &fakePreflight{hosts: hosts})

			status := PreflightPassed
			if len(tt.want) > 0 {
				status = PreflightFailed
			}

			want := PreflightResult{Name: PreflightCapacity, Status: status, Issues: tt.want}
			if diff := resultDiff(want, result); diff != "" {
				t.Fatalf("RunPreflight(capacity) mismatch (-want +got):\n%s", diff)
			}

			if tt.message != "" && result.Issues[0].Message != tt.message {
				t.Errorf("RunPreflight(capacity) issue message = %q, want %q", result.Issues[0].Message, tt.message)
			}
		})
	}

	t.Run("hosts unavailable", func(t *testing.T) {
		doc := builder.NewDocument("firecracker")
		doc.Nodes = []builder.Node{preflightNode("n-fc", "fc", firecrackerSpec(15))}

		result := runOne(t, doc, PreflightCapacity, "", &fakePreflight{hostsErr: errors.New("down")})

		want := PreflightResult{Name: PreflightCapacity, Status: PreflightFailed, Issues: []builder.Issue{
			devicesIssue,
			{Code: builder.CodePreflightUnavailable, Severity: builder.SeverityWarning},
		}}
		if diff := resultDiff(want, result); diff != "" {
			t.Errorf("RunPreflight(capacity) mismatch (-want +got):\n%s", diff)
		}
	})
}

// The capacity check finds each other firecracker rule that topology
// validation applies, and warns about what Firecracker ignores. A kvm device
// with the same settings has no such issue.
func TestPreflightCapacityFirecrackerRules(t *testing.T) {
	spec := firecrackerSpec(0)
	spec["general"] = map[string]any{"vm_type": "Firecracker", "snapshot": false}
	spec["hardware"] = map[string]any{
		"os_type": "windows", "vcpus": float64(33), "machine": "q35", "vga": "virtio",
		"drives": []any{map[string]any{"image": "base.qcow2", "interface": "ide"}},
	}
	spec["network"] = map[string]any{"interfaces": []any{
		map[string]any{"name": "s0", "type": "serial"},
		map[string]any{"name": "eth1", "type": "ethernet", "qinq": true},
	}}
	spec["overrides"] = map[string]any{"a": "b"}

	kvm := map[string]any{"general": map[string]any{"vm_type": "kvm"}, "hardware": spec["hardware"]}

	doc := builder.NewDocument("firecracker")
	doc.Nodes = []builder.Node{preflightNode("n-fc", "fc", spec), preflightNode("n-kvm", "kvm", kvm)}

	result := runOne(t, doc, PreflightCapacity, "", &fakePreflight{hosts: []PreflightHost{
		{Name: "h1", CPUs: 128, CPUCommit: 0, MemTotal: 65536, MemCommit: 0},
	}})

	issue := func(code builder.Code, path, field string) builder.Issue {
		return builder.Issue{
			Code: code, Severity: code.DefaultSeverity(),
			Path: "nodes[0].device.spec." + path, NodeID: "n-fc", Field: "spec." + field,
		}
	}

	want := PreflightResult{Name: PreflightCapacity, Status: PreflightFailed, Issues: []builder.Issue{
		issue(builder.CodePreflightCapacityFirecracker, "hardware.os_type", "hardware.os_type"),
		issue(builder.CodePreflightCapacityFirecracker, "hardware.kernel", "hardware.kernel"),
		issue(builder.CodePreflightCapacityFirecracker, "hardware.vcpus", "hardware.vcpus"),
		issue(builder.CodePreflightCapacityFirecracker, "hardware.drives[0].image", "hardware.drives.0.image"),
		issue(builder.CodePreflightCapacityFirecrackerIgnored, "hardware.drives[0].interface", "hardware.drives.0.interface"),
		issue(builder.CodePreflightCapacityFirecracker, "network.interfaces[0].type", "network.interfaces.0.type"),
		issue(builder.CodePreflightCapacityFirecracker, "network.interfaces[1].qinq", "network.interfaces.1.qinq"),
		issue(builder.CodePreflightCapacityFirecrackerIgnored, "hardware.machine", "hardware.machine"),
		issue(builder.CodePreflightCapacityFirecrackerIgnored, "hardware.vga", "hardware.vga"),
		issue(builder.CodePreflightCapacityFirecrackerIgnored, "overrides", "overrides"),
	}}

	if diff := resultDiff(want, result); diff != "" {
		t.Errorf("RunPreflight(capacity) mismatch (-want +got):\n%s", diff)
	}
}

// The capacity check applies the rules of read-only and scratch drives: a
// read-only qcow2 drive needs no snapshot, a scratch drive counts as a
// device, an invalid scratch size and file injections into a read-only first
// drive are errors, and a kvm device may set neither field.
func TestPreflightCapacityFirecrackerDrives(t *testing.T) {
	env := &fakePreflight{hosts: []PreflightHost{{Name: "h1", CPUs: 64, CPUCommit: 0, MemTotal: 65536, MemCommit: 0}}}

	issue := func(code builder.Code, path, field string) builder.Issue {
		return builder.Issue{
			Code: code, Severity: code.DefaultSeverity(),
			Path: "nodes[0].device.spec." + path, NodeID: "n-fc", Field: "spec." + field,
		}
	}

	for _, tt := range []struct {
		name    string
		nics    int
		edit    func(spec, hardware map[string]any)
		want    []builder.Issue
		message string
	}{
		{
			name: "a read-only qcow2 drive needs no snapshot", nics: 1,
			edit: func(spec, hardware map[string]any) {
				spec["general"] = map[string]any{"vm_type": "firecracker", "snapshot": false}
				hardware["drives"] = []any{map[string]any{"image": "base.qc2", "read_only": true}}
			},
		},
		{
			name: "17 devices with a scratch drive fit", nics: 13,
			edit: func(_, hardware map[string]any) { hardware["scratch"] = "64M" },
		},
		{
			name: "18 devices with a scratch drive do not fit", nics: 14,
			edit: func(_, hardware map[string]any) { hardware["scratch"] = "64M" },
			want: []builder.Issue{issue(builder.CodePreflightCapacityFirecrackerDevices, "network.interfaces", "network.interfaces")},
			message: `device "fc" needs 18 Firecracker devices (1 disk, scratch, 14 NICs, vsock, entropy); ` +
				"the limit is 17 without firecracker-pci",
		},
		{
			name: "a scratch size that is not a multiple of 512", nics: 1,
			edit: func(_, hardware map[string]any) { hardware["scratch"] = "1000" },
			want: []builder.Issue{issue(builder.CodePreflightCapacityFirecracker, "hardware.scratch", "hardware.scratch")},
			message: `device "fc" is a firecracker VM, but minimega refuses its scratch drive size: ` +
				`invalid size "1000": the size must be a multiple of 512 bytes`,
		},
		{
			name: "file injections into a read-only first drive", nics: 1,
			edit: func(spec, hardware map[string]any) {
				hardware["drives"] = []any{map[string]any{"image": "root.squashfs", "read_only": true}}
				spec["injections"] = []any{map[string]any{"src": "a.sh", "dst": "/etc/a.sh"}}
			},
			want: []builder.Issue{
				issue(builder.CodePreflightCapacityFirecracker, "hardware.drives[0].read_only", "hardware.drives.0.read_only"),
			},
		},
		{
			name: "file deletions from a read-only first drive", nics: 1,
			edit: func(spec, hardware map[string]any) {
				hardware["drives"] = []any{map[string]any{"image": "root.squashfs", "read_only": true}}
				spec["deletions"] = []any{map[string]any{"path": "/etc/old"}}
			},
			want: []builder.Issue{
				issue(builder.CodePreflightCapacityFirecracker, "hardware.drives[0].read_only", "hardware.drives.0.read_only"),
			},
		},
		{
			name: "file deletions with inject partition 0", nics: 1,
			edit: func(spec, hardware map[string]any) {
				hardware["drives"] = []any{
					map[string]any{"image": "root.squashfs", "read_only": true, "inject_partition": float64(0)},
				}
				spec["deletions"] = []any{map[string]any{"path": "/etc/old"}}
			},
		},
		{
			// A decoded document holds a whole number as an int.
			name: "file injections with inject partition 0 of a decoded document", nics: 1,
			edit: func(spec, hardware map[string]any) {
				hardware["drives"] = []any{map[string]any{"image": "root.squashfs", "read_only": true, "inject_partition": 0}}
				spec["injections"] = []any{map[string]any{"src": "a.sh", "dst": "/etc/a.sh"}}
			},
		},
		{
			name: "a kvm device with a read-only drive and a scratch drive", nics: 1,
			edit: func(spec, hardware map[string]any) {
				spec["general"] = map[string]any{"vm_type": "kvm"}
				hardware["drives"] = []any{
					map[string]any{"image": "base.qc2"}, map[string]any{"image": "tools.img", "read_only": true},
				}
				hardware["scratch"] = "64M"
			},
			want: []builder.Issue{
				issue(builder.CodePreflightCapacityFirecracker, "hardware.drives[1].read_only", "hardware.drives.1.read_only"),
				issue(builder.CodePreflightCapacityFirecracker, "hardware.scratch", "hardware.scratch"),
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec := firecrackerSpec(tt.nics)
			hardware, _ := spec["hardware"].(map[string]any)
			tt.edit(spec, hardware)

			doc := builder.NewDocument("firecracker")
			doc.Nodes = []builder.Node{preflightNode("n-fc", "fc", spec)}

			result := runOne(t, doc, PreflightCapacity, "", env)

			status := PreflightPassed
			if len(tt.want) > 0 {
				status = PreflightFailed
			}

			want := PreflightResult{Name: PreflightCapacity, Status: status, Issues: tt.want}
			if diff := resultDiff(want, result); diff != "" {
				t.Fatalf("RunPreflight(capacity) mismatch (-want +got):\n%s", diff)
			}

			if tt.message != "" && result.Issues[0].Message != tt.message {
				t.Errorf("RunPreflight(capacity) issue message = %q, want %q", result.Issues[0].Message, tt.message)
			}
		})
	}
}

// TestPreflightFirecrackerCorpus checks the boot files, vCPUs, QEMU settings,
// kernel arguments, advanced settings, and file injections of the firecracker
// devices of the corpus, which the editor
// (firecracker-checks.contract.test.js) and topology validation
// (TestNodeFirecrackerCorpus) also check.
func TestPreflightFirecrackerCorpus(t *testing.T) {
	data, err := os.ReadFile("../../types/builder/testdata/firecracker-corpus.json")
	if err != nil {
		t.Fatalf("reading corpus: %v", err)
	}

	type corpusIssue struct {
		Code    builder.Code `json:"code"`
		Field   string       `json:"field"`
		Message string       `json:"message"`
	}

	var corpus struct {
		Spec  json.RawMessage `json:"spec"`
		Cases []struct {
			Name       string         `json:"name"`
			General    map[string]any `json:"general"`
			Hardware   map[string]any `json:"hardware"`
			Advanced   map[string]any `json:"advanced"`
			Injections []any          `json:"injections"`
			Deletions  []any          `json:"deletions"`
			Pad        int            `json:"pad"`
			Tail       string         `json:"tail"`
			Issues     []corpusIssue  `json:"issues"`
		} `json:"cases"`
	}

	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatalf("decoding corpus: %v", err)
	}

	env := &fakePreflight{hosts: []PreflightHost{{Name: "h1", CPUs: 64, CPUCommit: 0, MemTotal: 65536, MemCommit: 0}}}
	index := regexp.MustCompile(`\.(\d+)\b`)

	for _, tt := range corpus.Cases {
		t.Run(tt.Name, func(t *testing.T) {
			var spec map[string]any
			if err := json.Unmarshal(corpus.Spec, &spec); err != nil {
				t.Fatalf("decoding spec: %v", err)
			}

			hardware := specMap(spec["hardware"])
			maps.Copy(hardware, tt.Hardware)
			maps.Copy(specMap(spec["general"]), tt.General)
			hardware["kernel_args"] = specText(hardware["kernel_args"]) + strings.Repeat("a", tt.Pad) + tt.Tail
			spec["advanced"], spec["injections"], spec["deletions"] = tt.Advanced, tt.Injections, tt.Deletions

			doc := builder.NewDocument("firecracker")
			doc.Nodes = []builder.Node{preflightNode("n-fc", "alpha", spec)}

			for i := range tt.Issues {
				if tt.Issues[i].Code == "" {
					tt.Issues[i].Code = builder.CodePreflightCapacityFirecracker
				}
			}

			got := make([]corpusIssue, 0, len(tt.Issues))

			for _, issue := range runOne(t, doc, PreflightCapacity, "", env).Issues {
				if want := "nodes[0].device." + index.ReplaceAllString(issue.Field, "[$1]"); issue.Path != want {
					t.Errorf("RunPreflight(capacity) issue = %+v, want path %s", issue, want)
				}

				got = append(got, corpusIssue{Code: issue.Code, Field: issue.Field, Message: issue.Message})
			}

			if diff := cmp.Diff(tt.Issues, got); diff != "" {
				t.Errorf("RunPreflight(capacity) issues mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// The phenix schema takes the vCPUs as a number or as text, and a decoded
// document holds a number as an int. The corpus has the numbers of JSON.
func TestPreflightFirecrackerVCPUs(t *testing.T) {
	env := &fakePreflight{hosts: []PreflightHost{{Name: "h1", CPUs: 64, CPUCommit: 0, MemTotal: 65536, MemCommit: 0}}}

	for _, tt := range []struct {
		vcpus   any
		refused bool
	}{
		{vcpus: nil},
		{vcpus: 0},
		{vcpus: "0"},
		{vcpus: 32},
		{vcpus: 33, refused: true},
		{vcpus: -1, refused: true},
		{vcpus: " -1 ", refused: true},
		{vcpus: json.Number("-1"), refused: true},
	} {
		t.Run(fmt.Sprintf("%T %v", tt.vcpus, tt.vcpus), func(t *testing.T) {
			spec := firecrackerSpec(1)
			specMap(spec["hardware"])["vcpus"] = tt.vcpus

			doc := builder.NewDocument("firecracker")
			doc.Nodes = []builder.Node{preflightNode("n-fc", "fc", spec)}

			issues := runOne(t, doc, PreflightCapacity, "", env).Issues

			if !tt.refused {
				if len(issues) > 0 {
					t.Errorf("RunPreflight(capacity) issues = %+v, want none", issues)
				}

				return
			}

			if len(issues) != 1 || issues[0].Field != "spec.hardware.vcpus" {
				t.Errorf("RunPreflight(capacity) issues = %+v, want one at spec.hardware.vcpus", issues)
			}
		})
	}
}

// The disks check describes a firecracker device as one, and refuses an ISO
// image for it, since it has no CD-ROM.
func TestPreflightDisksFirecracker(t *testing.T) {
	spec := firecrackerSpec(0)
	spec["hardware"] = map[string]any{"kernel": "vmlinux", "drives": []any{
		map[string]any{"image": "base.qc2"}, map[string]any{"image": "tools.iso"},
	}}

	doc := builder.NewDocument("firecracker")
	doc.Nodes = []builder.Node{preflightNode("n-fc", "fc", spec)}

	result := runOne(t, doc, PreflightDisks, "", &fakePreflight{images: []PreflightImage{
		{Name: "base.qc2", Kind: PreflightImageVM}, {Name: "tools.iso", Kind: PreflightImageISO},
	}})

	want := PreflightResult{Name: PreflightDisks, Status: PreflightFailed, Issues: []builder.Issue{{
		Code: builder.CodePreflightDiskKind, Severity: builder.SeverityError,
		Path: "nodes[0].device.spec.hardware.drives[1].image", NodeID: "n-fc", Field: "spec.hardware.drives.1.image",
	}}}

	if diff := resultDiff(want, result); diff != "" {
		t.Fatalf("RunPreflight(disks) mismatch (-want +got):\n%s", diff)
	}

	if message := result.Issues[0].Message; !strings.Contains(message, "is a firecracker VM") {
		t.Errorf("RunPreflight(disks) issue message = %q, want the firecracker VM fc with an ISO image", message)
	}
}

// TestPreflightNetworkNeeds reads the VLANs and bridges of interfaces that are
// connected, connected under a name in another case, and not connected. The
// document has a device node without a device, which no valid document has.
func TestPreflightNetworkNeeds(t *testing.T) {
	doc := builder.NewDocument("needs")
	doc.Networks = []builder.Network{{ID: "net-a", Name: "A"}, {ID: "net-b", Name: "B"}}
	doc.Nodes = []builder.Node{
		{ID: "n-sw", Kind: builder.NodeKindSwitch, Switch: &builder.Switch{NetworkID: "net-a"}},
		preflightNode("n-1", "one", map[string]any{"network": map[string]any{"interfaces": []any{
			"not an interface",
			map[string]any{"name": "ETH0", "vlan": "X", "bridge": "phenix"},
			map[string]any{"name": "Eth0", "vlan": "Y", "bridge": " lab "},
			map[string]any{"name": "eth9", "vlan": " Z "},
			map[string]any{"name": "eth10"},
		}}},
			builder.InterfaceHandle{ID: "h-1", Name: "eth0", Index: 0},
			builder.InterfaceHandle{ID: "h-2", Name: "ETH0", Index: 1},
			builder.InterfaceHandle{ID: "", Name: "eth9", Index: 2},
		),
		{ID: "n-bare", Kind: builder.NodeKindDevice, Device: nil},
	}
	doc.Edges = []builder.Edge{
		{ID: "e1", SourceNodeID: "n-1", SourceHandleID: "h-1", TargetNodeID: "n-sw", NetworkID: "net-a"},
		// The device is the target of this edge.
		{ID: "e2", SourceNodeID: "n-sw", TargetNodeID: "n-1", TargetHandleID: "h-2", NetworkID: "net-b"},
		{ID: "e3", SourceNodeID: "n-1", SourceHandleID: "h-1", TargetNodeID: "n-sw", NetworkID: "net-gone"},
		// An edge that names no connection point connects none.
		{ID: "e4", SourceNodeID: "n-1", TargetNodeID: "n-sw", NetworkID: "net-a"},
		{ID: "e5", SourceNodeID: "n-sw", TargetNodeID: "n-1", NetworkID: "net-b"},
	}

	needs := networkNeeds(doc)

	// ETH0 is on B through the handle of its exact name. Eth0 is on A through
	// the first handle of its name in another case. eth9 and eth10 are not
	// connected, and eth10 names no VLAN.
	if diff := cmp.Diff([]string{"A", "B", "Z"}, needs.vlans); diff != "" {
		t.Errorf("networkNeeds VLANs mismatch (-want +got):\n%s", diff)
	}

	positions := make(map[string]int, len(needs.bridges))
	for name, use := range needs.bridges {
		positions[name] = use.position
	}

	if diff := cmp.Diff(map[string]int{"": 1, "lab": 2}, positions); diff != "" {
		t.Errorf("networkNeeds bridge first uses mismatch (-want +got):\n%s", diff)
	}
}

// TestPreflightNetworkEdgeCases runs the network check where a part has
// nothing to compare, or a source has nothing to give.
func TestPreflightNetworkEdgeCases(t *testing.T) {
	plain := builder.NewDocument("plain")
	plain.Nodes = []builder.Node{preflightNode("n-a", "a", map[string]any{})}

	unaliased := networkDocument()
	unaliased.Networks = append(unaliased.Networks, builder.Network{ID: "net-plain", Name: "PLAIN"})

	unreachable := errors.New("unable to dial")

	for _, tt := range []struct {
		name       string
		doc        *builder.Document
		experiment string
		env        *fakePreflight
		status     PreflightStatus
		issues     []builder.Code
		text       string
	}{
		{
			name: "nothing to compare reads nothing", doc: plain,
			env:    &fakePreflight{vlansErr: unreachable, bridgesErr: unreachable},
			status: PreflightPassed,
			text:   "The diagram's devices use 0 VLANs. No VLAN range applies, because the check has no experiment.",
		},
		{
			name: "an experiment with no VLAN range", doc: networkDocument(), experiment: "exp",
			env:    &fakePreflight{bridges: map[string][]string{"h1": {"lab", "phenix"}}},
			status: PreflightPassed, text: "Experiment exp sets no VLAN range",
		},
		{
			name: "no host lists its bridges", doc: networkDocument(),
			env:    &fakePreflight{bridges: map[string][]string{}},
			status: PreflightUnavailable, issues: []builder.Code{builder.CodePreflightUnavailable},
			text: "No cluster host listed its bridges. The check did not compare bridges.",
		},
		{
			name: "a network without an alias", doc: unaliased,
			env: &fakePreflight{
				vlans:   []PreflightVLAN{{ID: 300, Alias: "M", Experiment: "seen"}},
				bridges: map[string][]string{"h1": {"lab", "phenix"}},
			},
			status: PreflightFailed, issues: []builder.Code{builder.CodePreflightNetworkAliasInUse},
			text: "The check compared 2 VLAN aliases with running experiments",
		},
		{
			name: "a VLAN that two experiments use", doc: networkDocument(),
			env: &fakePreflight{
				vlans:   []PreflightVLAN{{ID: 300, Alias: "M", Experiment: "first"}, {ID: 300, Alias: "N", Experiment: "second"}},
				bridges: map[string][]string{"h1": {"lab", "phenix"}},
			},
			status: PreflightFailed, issues: []builder.Code{builder.CodePreflightNetworkAliasInUse},
			text: `which running experiment first uses for VLAN "M"`,
		},
		{
			// The check said that the experiment sets no VLAN range.
			name: "an experiment with only a lowest VLAN ID", doc: networkDocument(), experiment: "exp",
			env: &fakePreflight{
				experiment: PreflightExperiment{VLANMin: 200, VLANMax: 0},
				bridges:    map[string][]string{"h1": {"lab", "phenix"}},
			},
			status: PreflightFailed, issues: []builder.Code{builder.CodePreflightNetworkVLANRange},
			text: `network "EXP" has VLAN alias 101, outside experiment exp's VLAN range 200 to 4094`,
		},
		{
			name: "an experiment with only a highest VLAN ID", doc: networkDocument(), experiment: "exp",
			env: &fakePreflight{
				experiment: PreflightExperiment{VLANMin: 0, VLANMax: 200},
				bridges:    map[string][]string{"h1": {"lab", "phenix"}},
			},
			status: PreflightFailed, issues: []builder.Code{builder.CodePreflightNetworkVLANRange},
			text: `network "MGMT" has VLAN alias 300, outside experiment exp's VLAN range 1 to 200`,
		},
		{
			name: "aliases below, in and without the VLAN range", doc: unaliased, experiment: "exp",
			env: &fakePreflight{
				experiment: PreflightExperiment{VLANMin: 200, VLANMax: 300},
				bridges:    map[string][]string{"h1": {"lab", "phenix"}},
			},
			status: PreflightFailed, issues: []builder.Code{builder.CodePreflightNetworkVLANRange},
			text: `network "EXP" has VLAN alias 101, outside experiment exp's VLAN range 200 to 300`,
		},
		{
			name: "a bridge missing on many hosts", doc: networkDocument(),
			env: &fakePreflight{bridges: map[string][]string{
				"h1": {"phenix"}, "h2": {"phenix"}, "h3": {"phenix"}, "h4": {"phenix"}, "h5": {"phenix"},
			}},
			status: PreflightPassed, issues: []builder.Code{builder.CodePreflightNetworkBridge},
			text: `bridge "lab" does not exist on hosts h1, h2, h3 and 2 more`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := runOne(t, tt.doc, PreflightNetwork, tt.experiment, tt.env)

			if result.Status != tt.status {
				t.Errorf("RunPreflight(network) status = %s, want %s", result.Status, tt.status)
			}

			if diff := cmp.Diff(tt.issues, issueCodes(result.Issues), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("RunPreflight(network) issue codes mismatch (-want +got):\n%s", diff)
			}

			lines := make([]string, 0, len(result.Issues)+1)
			lines = append(lines, result.Summary)

			for _, issue := range result.Issues {
				lines = append(lines, issue.Message)
			}

			text := strings.Join(lines, "\n")

			if !strings.Contains(text, tt.text) {
				t.Errorf("RunPreflight(network) summary and messages = %q, want them to contain %q", text, tt.text)
			}
		})
	}
}
