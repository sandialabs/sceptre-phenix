package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/api/job"
	"phenix/api/workflow"
	"phenix/store"
	"phenix/types"
	v1 "phenix/types/version/v1"
	dct "phenix/util/diskchain/diskchaintest"
	"phenix/util/mm"
	"phenix/web/weberror"
)

// loopImage writes a qcow2 image backed by itself, which qemu cannot open, and returns its path.
func loopImage(t *testing.T) string {
	t.Helper()

	image := t.TempDir() + "/loop.qc2"
	dct.WriteQcow2(t, image, dct.Qcow2{Backing: "loop.qc2"})

	return image
}

// snapshotVM is a topology node of VM name booting from a snapshot of image.
func snapshotVM(name, image string) map[string]any {
	return map[string]any{
		"type":     "VirtualMachine",
		"general":  map[string]any{"hostname": name, "snapshot": true},
		"hardware": map[string]any{"os_type": "linux", "drives": []any{map[string]any{"image": image}}},
	}
}

// unsafeVM is a topology node of VM name with a command that would leave its line of the minimega script.
func unsafeVM(name string) map[string]any {
	return map[string]any{
		"type":     "VirtualMachine",
		"general":  map[string]any{"hostname": name, "do_not_boot": true},
		"hardware": map[string]any{"os_type": "linux", "drives": []any{map[string]any{"image": "a.qc2"}}},
		"commands": []any{"exec df\nvm"},
	}
}

// externalNode is a topology node that minimega does not launch, with an interface on vlan.
func externalNode(vlan string) map[string]any {
	return map[string]any{
		"type":     "VirtualMachine",
		"external": true,
		"general":  map[string]any{"hostname": "plc"},
		"network":  map[string]any{"interfaces": []any{map[string]any{"name": "eth0", "vlan": vlan}}},
	}
}

// brokenDisksBody is a broken_disks Error body as a client reads it.
type brokenDisksBody struct {
	Message string          `json:"message"`
	Code    weberror.Code   `json:"code"`
	Details json.RawMessage `json:"details"`
}

// wantBrokenDisk checks that body is a broken_disks error with message, listing only VM vm booting from image.
func wantBrokenDisk(t *testing.T, raw, message, vm, image string) {
	t.Helper()

	var body brokenDisksBody
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatalf("decoding the error body %s: %v", raw, err)
	}

	if body.Message != message || body.Code != weberror.CodeBrokenDisks {
		t.Errorf("error message, code = %q, %q, want %q, %q", body.Message, body.Code, message, weberror.CodeBrokenDisks)
	}

	want := `{"disks":[{"vm":"` + vm + `","drive":"disk","image":"` + image + `","path":"` + image +
		`","missing":"","problem":"backing chain loops back to ` + image + `"}]}`
	if string(body.Details) != want {
		t.Errorf("error details =\n%s\nwant\n%s", body.Details, want)
	}
}

// A start refused for a broken disk answers 400 with the code broken_disks and the list of disks, as openapi.yml
// documents.
func TestStartAnswersBrokenDisks(t *testing.T) {
	image := loopImage(t)

	useTestStore(t, namedExperiment(t, "stopped", "", snapshotVM("vm1", image)))

	original := mm.DefaultMM
	t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore the default

	mm.DefaultMM = launchMM{testMM: &testMM{vms: mm.VMs{}}} //nolint:reassign // install test double

	start := serveAs(t, "alice", testRole("experiments/start", "update", "stopped")).URL +
		"/api/v1/experiments/stopped/start"

	resp := do(t, http.MethodPost, start, "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST start = %d, want %d: %s", resp.StatusCode, http.StatusBadRequest, readBody(t, resp))
	}

	wantDocumentedBody(t, http.MethodPost, "/api/v1/experiments/stopped/start", resp)
	wantBrokenDisk(t, readBody(t, resp), "unable to start experiment stopped", "vm1", image)
}

// workflowLoopTopology is the stored topology topo with VM vm1 booting from image.
func workflowLoopTopology(image string) store.Config {
	return store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Topology",
		Metadata: store.ConfigMetadata{Name: "topo"},
		Spec:     map[string]any{"nodes": []any{snapshotVM("vm1", image)}},
	}
}

// A dry run of a restart lists what the disk check of its start would find.
func TestApplyWorkflowDryRunWarnsOfBrokenDisks(t *testing.T) {
	image := loopImage(t)

	m := installValidationTestStore(t)
	expectWorkflowList(m, workflowTestExperiment("foo", "main", true))
	expectWorkflowRead(m, "topology/topo", workflowLoopTopology(image))

	req := applyWorkflowRequest(workflowTestRole(true), "dryRun=true", mimeYAML,
		strings.NewReader(workflowTestYAML("  topology: topo\n")))

	rec := serveApplyWorkflow(t, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dry run = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body)
	}

	var result workflow.Result
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decoding the result %s: %v", rec.Body, err)
	}

	want := workflow.Result{
		Plan:   workflow.Plan{Action: workflow.ActionRestart, Experiment: "foo", Reason: ""},
		DryRun: true,
		Warnings: []string{
			"the start would fail: VM vm1: disk " + image + ": backing chain loops back to " + image,
		},
	}

	if diff := cmp.Diff(want, result); diff != "" {
		t.Errorf("dry run result mismatch (-want +got):\n%s", diff)
	}
}

// A restart whose start would fail on a broken disk is refused before the stop, so the experiment stays running:
// the mock store allows no read the stop would make.
func TestApplyWorkflowRestartChecksDisksBeforeStopping(t *testing.T) {
	image := loopImage(t)

	m := installValidationTestStore(t)
	expectWorkflowList(m, workflowTestExperiment("foo", "main", true))
	expectWorkflowRead(m, "topology/topo", workflowLoopTopology(image))

	req := applyWorkflowRequest(workflowTestRole(true), "", mimeYAML, strings.NewReader(workflowTestYAML("  topology: topo\n")))

	rec := serveApplyWorkflow(t, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("restart = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body)
	}

	wantBrokenDisk(t, rec.Body.String(), "unable to restart experiment foo, which is still running", "vm1", image)
}

// A restart whose start would refuse a value of the minimega script is refused before the stop, as for a broken disk:
// a value of the topology, the base directory that the experiment keeps, or a VLAN alias of the workflow.
func TestApplyWorkflowRestartChecksValuesBeforeStopping(t *testing.T) {
	safe := unsafeVM("vm1")
	delete(safe, "commands")

	tests := []struct {
		name    string
		node    map[string]any
		baseDir string
		vlans   string // of the workflow, as YAML
		want    string // in the cause
	}{
		{name: "command", node: unsafeVM("vm1"), want: "node vm1: command 1: "},
		{name: "base directory", node: safe, baseDir: "/phenix/my exp", want: "base directory: "},
		{
			name: "VLAN alias of an external node", node: externalNode("field net"),
			vlans: "  vlans:\n    field net: 100\n", want: "VLAN alias: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			foo := workflowTestExperiment("foo", "main", true)
			foo.Spec = map[string]any{"baseDir": tt.baseDir}

			topo := workflowLoopTopology("")
			topo.Spec = map[string]any{"nodes": []any{tt.node}}

			m := installValidationTestStore(t)
			expectWorkflowList(m, foo)
			expectWorkflowRead(m, "topology/topo", topo)

			req := applyWorkflowRequest(
				workflowTestRole(true), "", mimeYAML, strings.NewReader(workflowTestYAML("  topology: topo\n"+tt.vlans)),
			)

			rec := serveApplyWorkflow(t, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("restart = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body)
			}

			var body struct {
				Message string `json:"message"`
				Cause   string `json:"cause"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decoding the error body %s: %v", rec.Body, err)
			}

			message := "unable to restart experiment foo, which is still running"
			if body.Message != message || !strings.Contains(body.Cause, tt.want) {
				t.Errorf("restart error = %q, cause %q, want %q and a cause with %q", body.Message, body.Cause, message, tt.want)
			}
		})
	}
}

// An update of a stopped experiment to a spec that phenix refuses changes nothing: the mock store allows no read or
// write of the experiment. A user app does not change that, as phenix also refuses to create such an experiment. The
// dry run of the update gives the same error.
func TestApplyWorkflowUpdateChecksValuesBeforeWriting(t *testing.T) {
	const update = "  auto:\n    restart: false\n"

	userApp := map[string]any{"scenario": map[string]any{"apps": []any{map[string]any{"name": "custom"}}}}

	tests := []struct {
		name     string
		node     map[string]any
		stored   map[string]any // the spec of the experiment
		workflow string         // YAML of the workflow spec, after the topology
		want     string         // in the cause
	}{
		{name: "update", node: unsafeVM("vm1"), workflow: update, want: "node vm1: command 1: "},
		{name: "updateAndStart", node: unsafeVM("vm1"), want: "node vm1: command 1: "},
		{name: "user app", node: unsafeVM("vm1"), stored: userApp, workflow: update, want: "node vm1: command 1: "},
		{
			name: "VLAN alias of an external node", node: externalNode("field net"),
			workflow: update + "  vlans:\n    field net: 100\n", want: "VLAN alias: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, query := range []string{"", "dryRun=true"} {
				foo := workflowTestExperiment("foo", "main", false)
				foo.Spec = tt.stored

				topo := workflowLoopTopology("")
				topo.Spec = map[string]any{"nodes": []any{tt.node}}

				m := installValidationTestStore(t)
				expectWorkflowList(m, foo)
				expectWorkflowRead(m, "topology/topo", topo)

				req := applyWorkflowRequest(
					workflowTestRole(true), query, mimeYAML, strings.NewReader(workflowTestYAML("  topology: topo\n"+tt.workflow)),
				)

				assertWorkflowError(
					t, serveApplyWorkflow(t, req), http.StatusBadRequest, "unable to update experiment foo", tt.want,
				)
			}
		})
	}
}

// An update keeps only the VLAN aliases that the topology uses, so its check does not refuse another alias of the
// workflow.
func TestApplyWorkflowUpdateIgnoresUnusedVLANAliases(t *testing.T) {
	topo := workflowLoopTopology("")
	topo.Spec = map[string]any{"nodes": []any{externalNode("field")}}

	m := installValidationTestStore(t)
	expectWorkflowList(m, workflowTestExperiment("foo", "main", false))
	expectWorkflowRead(m, "topology/topo", topo)

	body := workflowTestYAML("  topology: topo\n  vlans:\n    field net: 100\n  auto:\n    restart: false\n")
	req := applyWorkflowRequest(workflowTestRole(true), "dryRun=true", mimeYAML, strings.NewReader(body))

	if rec := serveApplyWorkflow(t, req); rec.Code != http.StatusOK {
		t.Errorf("dry run = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body)
	}
}

// A dry run of a plan that starts the experiment lists each value of the minimega script that its start would refuse,
// one warning for each VM.
func TestApplyWorkflowDryRunWarnsOfValues(t *testing.T) {
	const command = `command 1: minimega cannot take this value as one argument: "exec df\nvm" has a line break or a control character`

	topo := workflowLoopTopology("")
	topo.Spec = map[string]any{"nodes": []any{unsafeVM("vm1"), unsafeVM("vm2"), externalNode("field net")}}

	want := []string{
		`the start would fail: VLAN alias: minimega cannot take this value as one argument: "field net" contains ' '`,
		"the start would fail: validating node vm1: " + command,
		"the start would fail: validating node vm2: " + command,
	}

	tests := []struct {
		name        string
		experiments []store.Config
		auto        string // YAML of the auto section
		action      workflow.Action
	}{
		{
			name: "restart", experiments: []store.Config{workflowTestExperiment("foo", "main", true)},
			action: workflow.ActionRestart,
		},
		{name: "createAndStart", auto: "  auto:\n    create: foo\n", action: workflow.ActionCreateAndStart},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := installValidationTestStore(t)
			expectWorkflowList(m, tt.experiments...)
			expectWorkflowRead(m, "topology/topo", topo)

			body := workflowTestYAML("  topology: topo\n  vlans:\n    field net: 100\n" + tt.auto)
			req := applyWorkflowRequest(workflowTestRole(true), "dryRun=true", mimeYAML, strings.NewReader(body))

			rec := serveApplyWorkflow(t, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("dry run = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body)
			}

			var result workflow.Result
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatalf("decoding the result %s: %v", rec.Body, err)
			}

			wantResult := workflow.Result{
				Plan: workflow.Plan{Action: tt.action, Experiment: "foo", Reason: ""}, DryRun: true, Warnings: want,
			}

			if diff := cmp.Diff(wantResult, result); diff != "" {
				t.Errorf("dry run result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// The warnings of a dry run also name a schedule that the start would refuse. A workflow config with such a schedule
// is refused before.
func TestWorkflowDiskWarningsOfASchedule(t *testing.T) {
	t.Parallel()

	doNotBoot := true
	prep := workflow.Prepared{TopologyName: "topo", Topology: &v1.TopologySpec{NodesF: []*v1.Node{{
		GeneralF:  &v1.General{HostnameF: "vm1", DoNotBootF: &doNotBoot},
		HardwareF: &v1.Hardware{DrivesF: []*v1.Drive{{ImageF: "a.qc2"}}},
	}}}}
	spec := workflow.Spec{Schedules: map[string]string{"vm1": "a b"}}

	got := workflowDiskWarnings(t.Context(), spec, workflow.Plan{Action: workflow.ActionCreateAndStart}, prep, nil)

	want := []string{
		`the start would fail: checking the experiment's schedules: schedule of node "vm1": host: ` +
			`minimega cannot take this value as one argument: "a b" contains ' '`,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("workflowDiskWarnings() mismatch (-want +got):\n%s", diff)
	}
}

// The check before the stop of a restart uses the default bridge of the workflow, which an interface without a bridge
// takes. The mock store allows no read or write that a stop makes. The Workflow schema refuses this bridge before.
func TestUpdateFromWorkflowChecksTheDefaultBridgeBeforeStopping(t *testing.T) {
	installValidationTestStore(t)

	exp, err := types.DecodeExperimentFromConfig(workflowTestExperiment("foo", "main", true))
	if err != nil {
		t.Fatalf("DecodeExperimentFromConfig(foo) error = %v", err)
	}

	prep := workflow.Prepared{TopologyName: "topo", Topology: &v1.TopologySpec{NodesF: []*v1.Node{{
		GeneralF:  &v1.General{HostnameF: "vm1"},
		HardwareF: &v1.Hardware{DrivesF: []*v1.Drive{{ImageF: "a.qc2"}}},
		NetworkF:  &v1.Network{InterfacesF: []*v1.Interface{{NameF: "eth0", VLANF: "A"}}},
	}}}}

	err = updateFromWorkflow(t.Context(), exp, workflow.Spec{DefaultBridge: "a b"}, "", prep, workflow.ActionRestart)

	var werr *weberror.WebError
	if !errors.As(err, &werr) || werr.Status != http.StatusBadRequest ||
		werr.Message != "unable to restart experiment foo, which is still running" {
		t.Fatalf("updateFromWorkflow(restart) error = %v, want a refusal with status %d", err, http.StatusBadRequest)
	}

	if want := `node vm1: interface "eth0" bridge: `; !strings.Contains(werr.Cause, want) {
		t.Errorf("updateFromWorkflow(restart) cause = %q, want it to name %q", werr.Cause, want)
	}
}

// With a user app, which can change the disks before the start checks them again, the check before the stop only
// warns, and the restart goes on to stop the experiment.
func TestApplyWorkflowRestartWithUserAppStops(t *testing.T) {
	image := loopImage(t)

	foo := workflowTestExperiment("foo", "main", true)
	foo.Spec = map[string]any{"scenario": map[string]any{"apps": []any{map[string]any{"name": "soh"}}}}

	m := installValidationTestStore(t)
	expectWorkflowList(m, foo)
	expectWorkflowRead(m, "topology/topo", workflowLoopTopology(image))
	m.EXPECT().Get(gomock.Eq(workflowTestKey("experiment/foo"))).Return(errors.New("store is down"))

	req := applyWorkflowRequest(workflowTestRole(true), "", mimeYAML, strings.NewReader(workflowTestYAML("  topology: topo\n")))

	rec := serveApplyWorkflow(t, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unable to stop experiment foo") {
		t.Fatalf("restart = %d %s, want %d from the stop", rec.Code, rec.Body, http.StatusBadRequest)
	}
}

// A bulk start fails each VM with a broken disk at once, starts the others, and skips those the role may not start
// without checking them.
func TestRunVMActionsChecksDisks(t *testing.T) {
	image := loopImage(t)

	useTestStore(t, namedExperiment(t, "exp", "2024-01-01T00:00:00Z",
		snapshotVM("a", image), diskVM("b", "b.img"), snapshotVM("c", image)))
	useTestMM(t, new(testMM))

	var (
		registry = useJobs(t)
		acted    = fakeVMAction(t, "start", nil, nil)
		server   = serveAs(t, "alice", testRole("vms/start", "update", "exp/a", "exp/b")).URL
	)

	vmActionsNoScreenshot(t)

	j := vmActionsJob(t, registry, server, "exp", "start", "a", "b", "c")

	wantItems := []job.Item{
		{
			Name: "a", Status: job.ItemFailed,
			Error: "broken VM disk images: VM a: disk " + image + ": backing chain loops back to " + image,
		},
		{Name: "b", Status: job.ItemSucceeded},
		{Name: "c", Status: job.ItemSkipped, Error: job.ErrForbidden.Error()},
	}

	if diff := cmp.Diff(wantItems, j.Items, cmpopts.IgnoreFields(job.Item{}, "Result")); diff != "" {
		t.Errorf("job items mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]string{"b"}, *acted); diff != "" {
		t.Errorf("started VMs mismatch (-want +got):\n%s", diff)
	}
}

// A bulk start checks only the VMs minimega launches again: one that is paused only resumes, with its images open.
func TestRunVMActionsChecksOnlyRelaunchedVMs(t *testing.T) {
	image := loopImage(t)

	useTestStore(t, namedExperiment(t, "exp", "2024-01-01T00:00:00Z", snapshotVM("a", image), snapshotVM("b", image)))
	useTestMM(t, &testMM{states: map[string]string{"a": "PAUSED", "b": "QUIT"}})

	var (
		registry = useJobs(t)
		acted    = fakeVMAction(t, "start", nil, nil)
		server   = serveAs(t, "alice", testRole("vms/start", "update", "exp/a", "exp/b")).URL
	)

	vmActionsNoScreenshot(t)

	j := vmActionsJob(t, registry, server, "exp", "start", "a", "b")

	wantItems := []job.Item{
		{Name: "a", Status: job.ItemSucceeded},
		{
			Name: "b", Status: job.ItemFailed,
			Error: "broken VM disk images: VM b: disk " + image + ": backing chain loops back to " + image,
		},
	}

	if diff := cmp.Diff(wantItems, j.Items, cmpopts.IgnoreFields(job.Item{}, "Result")); diff != "" {
		t.Errorf("job items mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]string{"a"}, *acted); diff != "" {
		t.Errorf("started VMs mismatch (-want +got):\n%s", diff)
	}
}

// Only a VM that quit, failed or has no known state is launched again by a start or restart.
func TestRelaunched(t *testing.T) {
	t.Parallel()

	for state, want := range map[string]bool{
		"BUILDING": false, "RUNNING": false, "PAUSED": false, "QUIT": true, "ERROR": true, "": true,
	} {
		if got := relaunched(state); got != want {
			t.Errorf("relaunched(%q) = %t, want %t", state, got, want)
		}
	}
}
