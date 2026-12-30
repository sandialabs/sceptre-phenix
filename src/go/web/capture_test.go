package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/testing/protocmp"

	expcapture "phenix/api/capture"
	"phenix/store"
	"phenix/util/mm"
	"phenix/web/proto"
	"phenix/web/rbac"
)

func TestStopVMCaptures(t *testing.T) {
	var (
		both = []mm.Capture{
			{VM: "test-vm", Interface: 0, Filepath: "/tmp/0.pcap"},
			{VM: "test-vm", Interface: 1, Filepath: "/tmp/1.pcap"},
		}
		stopper = testRole("vms/captures", "delete", "*/*")
	)

	tests := map[string]struct {
		query     string
		role      rbac.Role
		captures  []mm.Capture
		want      int
		wantStops int32
		// the audit event's outcome and phenix.vm.interface ("" for none)
		wantOutcome, wantIface string
	}{
		"every interface": {"", stopper, both, http.StatusNoContent, 1, "success", ""},
		"one interface":   {"?iface=1", stopper, both, http.StatusNoContent, 1, "success", "1"},
		// rather than stop every capture
		"interface not captured": {"?iface=0", stopper, both[1:], http.StatusNotFound, 0, "failure", "0"},
		"interface not a number": {"?iface=not-a-number", stopper, both, http.StatusBadRequest, 0, "", ""},
		"interface by name":      {"?ifaceName=if1", stopper, both, http.StatusNoContent, 1, "success", "1"},
		"unknown interface name": {"?ifaceName=IF9", stopper, both, http.StatusBadRequest, 0, "failure", ""},
		"empty interface name":   {"?ifaceName=", stopper, both, http.StatusBadRequest, 0, "", ""},
		"index and name":         {"?iface=1&ifaceName=IF1", stopper, both, http.StatusBadRequest, 0, "", ""},
		"list only": {
			"?iface=0", testRole("vms/captures", "list", "*/*"), both, http.StatusForbidden, 0, "failure", "",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			useTestExperiment(t)

			fake := useTestMM(t, &testMM{
				vms: mm.VMs{{
					Name:     "test-vm",
					Running:  true,
					Networks: []string{"EXP_1 (101)", "EXP_2 (102)"},
				}},
				captures: tt.captures,
			})

			server := serveAs(t, "alice", tt.role).URL
			events := captureAudit(t)

			path := "/api/v1/experiments/test-experiment/vms/test-vm/captures" + tt.query

			resp := do(t, http.MethodDelete, server+path, "")
			if resp.StatusCode != tt.want {
				t.Errorf("DELETE %s = %d, want %d: %s", path, resp.StatusCode, tt.want, readBody(t, resp))
			}

			if n := fake.captureStops.Load(); n != tt.wantStops {
				t.Errorf("DELETE %s stopped captures %d times, want %d", path, n, tt.wantStops)
			}

			got := events()
			if tt.wantOutcome == "" {
				if len(got) != 0 {
					t.Errorf("DELETE %s audit events = %v, want none before the RBAC check", path, got)
				}

				return
			}

			e := wantAudit(t, got, "capture-stop", tt.wantOutcome, map[string]any{
				"user.name": "alice", "phenix.experiment.name": "test-experiment", "phenix.vm.name": "test-vm",
			})
			if e == nil {
				return
			}

			iface := ""
			if v, ok := e["phenix.vm.interface"]; ok {
				iface = fmt.Sprint(v)
			}

			if iface != tt.wantIface {
				t.Errorf("DELETE %s audit phenix.vm.interface = %q, want %q", path, iface, tt.wantIface)
			}
		})
	}
}

func TestGetExperimentCaptures(t *testing.T) {
	tests := map[string]struct {
		started      string
		role         rbac.Role
		want         *proto.CaptureList
		wantListings int32
	}{
		// a VM is named exp/vm, like every other VM resource name
		"of the VMs the role names": {
			started: "2024-01-01T00:00:00Z",
			role:    testRole("experiments/captures", "list", "test-experiment", "test-experiment/vm-a"),
			want: &proto.CaptureList{
				Captures: []*proto.Capture{{Vm: "vm-a", Filepath: "/tmp/a.pcap"}},
				Support:  &proto.CaptureSupport{Reason: "requires minimega 3.4.0 or later; minimega did not answer"},
			},
			wantListings: 1,
		},
		// asking minimega would recreate the experiment's namespace
		"none of a stopped experiment": {
			role: testRole("experiments/captures", "list", "test-experiment", "test-experiment/*"),
			want: &proto.CaptureList{
				Support: &proto.CaptureSupport{Reason: "requires minimega 3.4.0 or later; minimega did not answer"},
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			useCaptureSupport(t, false)
			useTestStore(t, testExperiment(t, tt.started))

			fake := useTestMM(t, &testMM{captures: []mm.Capture{
				{VM: "vm-a", Interface: 0, Filepath: "/tmp/a.pcap"},
				{VM: "vm-b", Interface: 0, Filepath: "/tmp/b.pcap"},
			}})

			server := serveAs(t, "alice", tt.role).URL

			resp := do(t, http.MethodGet, server+"/api/v1/experiments/test-experiment/captures", "")

			body := readBody(t, resp)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/v1/experiments/test-experiment/captures = %d, want %d: %s",
					resp.StatusCode, http.StatusOK, body)
			}

			list := new(proto.CaptureList)
			if err := protojson.Unmarshal([]byte(body), list); err != nil {
				t.Fatalf("GET /api/v1/experiments/test-experiment/captures = %s, not a capture list: %v", body, err)
			}

			if diff := cmp.Diff(tt.want, list, protocmp.Transform()); diff != "" {
				t.Errorf("GET /api/v1/experiments/test-experiment/captures mismatch (-want +got):\n%s", diff)
			}

			if n := fake.captureListings.Load(); n != tt.wantListings {
				t.Errorf("GET /api/v1/experiments/test-experiment/captures listed minimega's captures %d times, want %d",
					n, tt.wantListings)
			}
		})
	}
}

// The list gives what the server recorded of each running VM interface capture, and the completed ones, both of the
// VMs the role names only; it does so without experiment capture support, and an experiment stop drops them.
func TestGetExperimentCapturesCompleted(t *testing.T) {
	const path = "/api/v1/experiments/test-experiment/captures"

	useCaptureSupport(t, false)
	useTestStore(t, testExperiment(t, "2024-01-01T00:00:00Z"))
	useExperimentFilesDir(t, map[string]string{"a.pcap": "", "b.pcap": ""})

	running := mm.Capture{VM: "vm-a", Interface: 1, Filepath: "/phenix/images/test-experiment/files/run.pcap"}
	useTestMM(t, &testMM{captures: []mm.Capture{running}})

	var (
		start = time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)
		stop  = start.Add(time.Minute)
	)

	record := func(vm string, iface int, file, kind string) {
		expcapture.RecordVMCaptureStart("test-experiment", expcapture.VMCapture{
			Capture: mm.Capture{VM: vm, Interface: iface, Filepath: "test-experiment/files/" + file, Format: "pcap"},
			Kind:    kind, VLAN: "EXP_1", Host: "headnode", Start: start,
		})
	}

	record("vm-a", 1, "run.pcap", expcapture.KindVLAN)
	record("vm-a", 0, "a.pcap", expcapture.KindVM)
	record("vm-b", 0, "b.pcap", expcapture.KindSubnet)
	expcapture.RecordVMCaptureStop("test-experiment", "vm-a", new(int), nil, stop)
	expcapture.RecordVMCaptureStop("test-experiment", "vm-b", nil, nil, stop)

	server := serveAs(t, "alice", testRole("experiments/captures", "list", "test-experiment", "test-experiment/vm-a")).URL

	list := getCaptureList(t, server)

	wantRunning := []*proto.Capture{{
		Vm: "vm-a", Interface: 1, Filepath: running.Filepath, Kind: "vlan", Vlan: "EXP_1", Start: "2026-11-30T14:00:00Z",
		File: "run.pcap",
	}}
	if diff := cmp.Diff(wantRunning, list.GetCaptures(), protocmp.Transform()); diff != "" {
		t.Errorf("GET %s captures mismatch (-want +got):\n%s", path, diff)
	}

	wantCompleted := []*proto.Capture{{
		Vm: "vm-a", Filepath: "test-experiment/files/a.pcap", State: "stopped", Format: "pcap", Kind: "vm",
		Vlan: "EXP_1", Start: "2026-11-30T14:00:00Z", Stop: "2026-11-30T14:01:00Z", File: "a.pcap",
	}}
	if diff := cmp.Diff(wantCompleted, list.GetCompletedCaptures(), protocmp.Transform()); diff != "" {
		t.Errorf("GET %s completedCaptures mismatch (-want +got):\n%s", path, diff)
	}

	experimentCapturesStopped("stop", "test-experiment")

	if got := getCaptureList(t, server).GetCompletedCaptures(); len(got) != 0 {
		t.Errorf("GET %s after the experiment's stop hook completedCaptures = %v, want none", path, got)
	}
}

// listingMM is a test minimega that calls during while it lists the VM interface captures of an experiment.
type listingMM struct {
	*testMM

	during func()
}

func (m *listingMM) GetExperimentCapturesChecked(opts ...mm.Option) ([]mm.Capture, error) {
	m.during()

	return m.testMM.GetExperimentCapturesChecked(opts...)
}

// A capture that starts while minimega lists the captures runs, though the listing lacks it.
func TestGetExperimentCapturesStartedDuringListing(t *testing.T) {
	const path = "/api/v1/experiments/test-experiment/captures"

	useCaptureSupport(t, false)
	useTestStore(t, testExperiment(t, "2024-01-01T00:00:00Z"))
	useExperimentFilesDir(t, map[string]string{"a.pcap": ""})
	t.Cleanup(func() { expcapture.Forget("test-experiment") })

	mm.DefaultMM = &listingMM{testMM: useTestMM(t, &testMM{}), during: func() { //nolint:reassign // useTestMM restores it
		expcapture.RecordVMCaptureStart("test-experiment", expcapture.VMCapture{
			Capture: mm.Capture{VM: "vm-a", Filepath: "test-experiment/files/a.pcap"},
			Kind:    expcapture.KindVM, Host: "headnode", Start: time.Now(),
		})
	}}

	server := serveAs(t, "alice", testRole("experiments/captures", "list", "test-experiment", "test-experiment/vm-a")).URL
	list := getCaptureList(t, server)

	if diff := cmp.Diff([]string{"a.pcap"}, captureFiles(list.GetCaptures())); diff != "" {
		t.Errorf("GET %s captures mismatch (-want +got):\n%s", path, diff)
	}

	if diff := cmp.Diff([]string{}, captureFiles(list.GetCompletedCaptures())); diff != "" {
		t.Errorf("GET %s completedCaptures mismatch (-want +got):\n%s", path, diff)
	}
}

// getCaptureList gets the capture list of test-experiment.
func getCaptureList(t *testing.T, server string) *proto.CaptureList {
	t.Helper()

	const path = "/api/v1/experiments/test-experiment/captures"

	resp := do(t, http.MethodGet, server+path, "")
	wantDocumentedBody(t, http.MethodGet, path, resp)

	body := readBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d, want %d: %s", path, resp.StatusCode, http.StatusOK, body)
	}

	list := new(proto.CaptureList)
	if err := protojson.Unmarshal([]byte(body), list); err != nil {
		t.Fatalf("GET %s = %s, not a capture list: %v", path, body, err)
	}

	return list
}

// captureFiles are the files of captures, in order.
func captureFiles(captures []*proto.Capture) []string {
	files := make([]string, 0, len(captures))
	for _, c := range captures {
		files = append(files, c.GetFile())
	}

	return files
}

// A failed listing of the VM interface captures is logged. The recorded captures that it leaves out still run, beside
// those of the hosts that answered.
func TestGetExperimentCapturesFailedListing(t *testing.T) {
	const path = "/api/v1/experiments/test-experiment/captures"

	useCaptureSupport(t, false)
	useTestStore(t, testExperiment(t, "2024-01-01T00:00:00Z"))
	useExperimentFilesDir(t, map[string]string{"a.pcap": ""})
	useTestMM(t, &testMM{
		listErr:  errors.New("compute2: no answer"),
		captures: []mm.Capture{{VM: "vm-a", Interface: 1, Filepath: "/phenix/images/test-experiment/files/b.pcap"}},
	})
	t.Cleanup(func() { expcapture.Forget("test-experiment") })

	warnings := captureWarnings(t)

	expcapture.RecordVMCaptureStart("test-experiment", expcapture.VMCapture{
		Capture: mm.Capture{VM: "vm-a", Filepath: "test-experiment/files/a.pcap"},
		Kind:    expcapture.KindVM, Host: "headnode", Start: time.Now(),
	})

	server := serveAs(t, "alice", testRole("experiments/captures", "list", "test-experiment", "test-experiment/vm-a")).URL

	list := getCaptureList(t, server)

	if diff := cmp.Diff([]string{"a.pcap", "b.pcap"}, captureFiles(list.GetCaptures())); diff != "" {
		t.Errorf("GET %s after a failed listing captures mismatch (-want +got):\n%s", path, diff)
	}

	if got := list.GetCompletedCaptures(); len(got) != 0 {
		t.Errorf("GET %s after a failed listing completedCaptures = %v, want none", path, got)
	}

	logged := false

	for _, w := range warnings() {
		if w["msg"] == "listing VM captures" {
			logged = true
		}
	}

	if !logged {
		t.Errorf("GET %s after a failed listing logged %v, want the warning \"listing VM captures\"", path, warnings())
	}
}

// A delete of the experiment drops what the server recorded of its VM interface captures: the experiment that runs
// again under the name with the same start time has none.
func TestDeleteExperimentForgetsVMCaptures(t *testing.T) { //nolint:paralleltest // replaces package globals
	const started = "2026-11-30T14:00:00Z"

	useBaseDirTest(t)
	t.Cleanup(func() { expcapture.Forget("lab") })

	running := func() *store.Config {
		t.Helper()

		c, err := store.DecodeConfigJSON([]byte(baseDirExperimentJSON("")))
		if err != nil {
			t.Fatal(err)
		}

		c.Status = map[string]any{"startTime": started}

		return c
	}

	exp := running()
	if err := store.Create(exp); err != nil {
		t.Fatal(err)
	}

	listed := []mm.Capture{{VM: "vm-a", Interface: 0, Filepath: "lab/files/a.pcap"}}
	expcapture.RecordVMCaptureStop("lab", "vm-a", nil, listed, time.Now())

	if _, completed := expcapture.VMCaptures("lab", nil, time.Now(), nil); len(completed) != 1 {
		t.Fatalf("VMCaptures(lab) before the delete completed = %v, want the stopped capture", completed)
	}

	exp.Status = nil
	if err := store.Update(exp); err != nil {
		t.Fatal(err)
	}

	rec := serveBaseDirTest(DeleteExperiment, http.MethodDelete, "/api/v1/experiments/lab", map[string]string{"name": "lab"}, "")
	if rec.Code >= http.StatusBadRequest {
		t.Fatalf("DELETE /experiments/lab = %d, want success: %s", rec.Code, rec.Body)
	}

	if err := store.Create(running()); err != nil {
		t.Fatal(err)
	}

	if _, completed := expcapture.VMCaptures("lab", nil, time.Now(), nil); len(completed) != 0 {
		t.Errorf("VMCaptures(lab) after the delete completed = %v, want none", completed)
	}
}

func TestStopCaptureSubnetNeedsDelete(t *testing.T) {
	tests := map[string]struct {
		role     rbac.Role
		wantCode int
	}{
		// the handler reads the (invalid) body only once the role check passes
		"delete allowed": {
			role:     testRole("exp/captureSubnet", "delete", "test-experiment"),
			wantCode: http.StatusBadRequest,
		},
		"create only": {
			role:     testRole("exp/captureSubnet", "create", "test-experiment"),
			wantCode: http.StatusForbidden,
		},
		"other experiment": {
			role:     testRole("exp/captureSubnet", "delete", "other-experiment"),
			wantCode: http.StatusForbidden,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			server := serveAs(t, "alice", tc.role).URL
			events := captureAudit(t)

			const path = "/api/v1/experiments/test-experiment/stopCaptureSubnet"

			resp := do(t, http.MethodPost, server+path, "not json")
			if resp.StatusCode != tc.wantCode {
				t.Errorf("POST %s = %d, want %d: %s", path, resp.StatusCode, tc.wantCode, readBody(t, resp))
			}

			// a body refused after the RBAC check is not audited
			denied := countAudit(events(), "capture-stop", "failure", nil)
			if forbidden := tc.wantCode == http.StatusForbidden; forbidden && denied == 0 {
				t.Errorf("POST %s refused by RBAC audited no capture-stop failure, want one", path)
			} else if !forbidden && denied != 0 {
				t.Errorf("POST %s audited %d capture-stop failures, want none after the RBAC check", path, denied)
			}
		})
	}
}

// startCaptureMM is a test minimega that counts the captures it starts.
type startCaptureMM struct {
	*testMM

	starts atomic.Int32
}

func (m *startCaptureMM) StartVMCapture(...mm.Option) error {
	m.starts.Add(1)

	return nil
}

// A capture starts on the interface the body names by index or by name, and
// a body that names both, or neither, is refused.
func TestStartVMCaptureInterface(t *testing.T) {
	tests := map[string]struct {
		body      string
		want      int
		wantIface string // the audited phenix.vm.interface, "" for none
	}{
		"by index":         {`{"interface":1,"filename":"a.pcap"}`, http.StatusNoContent, "1"},
		"index 0":          {`{"interface":0,"filename":"a.pcap"}`, http.StatusNoContent, "0"},
		"by name":          {`{"interfaceName":"IF1","filename":"a.pcap"}`, http.StatusNoContent, "1"},
		"name in any case": {`{"interfaceName":"if0","filename":"a.pcap"}`, http.StatusNoContent, "0"},
		"unknown name":     {`{"interfaceName":"IF9","filename":"a.pcap"}`, http.StatusBadRequest, ""},
		"index and name":   {`{"interface":1,"interfaceName":"IF1","filename":"a.pcap"}`, http.StatusBadRequest, ""},
		"neither":          {`{"filename":"a.pcap"}`, http.StatusBadRequest, ""},
		"name, no file":    {`{"interfaceName":"IF1"}`, http.StatusBadRequest, ""},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			useTestExperiment(t)

			fake := &startCaptureMM{testMM: &testMM{vms: mm.VMs{{
				Name: "test-vm", Running: true, Networks: []string{"EXP_1 (101)", "EXP_2 (102)"},
			}}}}

			original := mm.DefaultMM
			t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore the default

			mm.DefaultMM = fake //nolint:reassign // install test double

			var (
				server = serveAs(t, "alice", testRole("vms/captures", "create", "*/*")).URL
				events = captureAudit(t)
				path   = "/api/v1/experiments/test-experiment/vms/test-vm/captures"
			)

			resp := do(t, http.MethodPost, server+path, tt.body)
			if resp.StatusCode != tt.want {
				t.Fatalf("POST %s %s = %d, want %d: %s", path, tt.body, resp.StatusCode, tt.want, readBody(t, resp))
			}

			wantStarts := int32(0)
			if tt.want == http.StatusNoContent {
				wantStarts = 1
			}

			if n := fake.starts.Load(); n != wantStarts {
				t.Errorf("POST %s %s started %d captures, want %d", path, tt.body, n, wantStarts)
			}

			if tt.wantIface == "" {
				return
			}

			e := wantAudit(t, events(), "capture-start", "success", map[string]any{"phenix.vm.name": "test-vm"})
			if got := fmt.Sprint(e["phenix.vm.interface"]); got != tt.wantIface {
				t.Errorf("POST %s %s audit phenix.vm.interface = %q, want %q", path, tt.body, got, tt.wantIface)
			}
		})
	}
}

// A subnet capture starts on each VM interface with an address in the subnet, and answers those captures.
func TestStartCaptureSubnet(t *testing.T) {
	fake := useVLANCaptureVMs(t, false)
	fake.vms[0].IPv4 = []string{"10.0.1.1", "10.0.2.1"}
	fake.vms[1].IPv4 = []string{"10.0.1.2", "10.0.3.1"}

	server := serveAs(t, "alice", testRole("exp/captureSubnet", "create", "test-experiment")).URL
	events := captureAudit(t)

	const path = "/api/v1/experiments/test-experiment/captureSubnet"

	resp := do(t, http.MethodPost, server+path, `{"subnet":"10.0.2.0/24"}`)
	body := readBody(t, resp)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST %s = %d, want %d: %s", path, resp.StatusCode, http.StatusOK, body)
	}

	if n := fake.captureStarts.Load(); n != 1 {
		t.Errorf("POST %s started %d captures, want 1", path, n)
	}

	var got vlanCaptureBody
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("POST %s = %s, not JSON: %v", path, body, err)
	}

	want := vlanCaptureBody{Captures: []struct {
		VM        string `json:"vm"`
		Interface int    `json:"interface"`
		Filepath  string `json:"filepath"`
	}{{VM: "a", Interface: 1, Filepath: "/files/a1.pcap"}}}

	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("POST %s body mismatch (-want +got):\n%s", path, diff)
	}

	wantAudit(t, events(), "capture-start", "success", map[string]any{
		"phenix.experiment.name": "test-experiment", "file.path": "/files/a1.pcap",
	})
}

// A subnet capture start or stop on a stopped experiment answers 409, saying
// that the experiment is not running.
func TestCaptureSubnetOfAStoppedExperiment(t *testing.T) {
	useVLANCaptureVMs(t, true)

	role := testRole("exp/captureSubnet", "create", "test-experiment")
	role.Spec.Policies[0].Verbs = []string{"create", "delete"}

	server := serveAs(t, "alice", role).URL

	for _, path := range []string{
		"/api/v1/experiments/test-experiment/captureSubnet",
		"/api/v1/experiments/test-experiment/stopCaptureSubnet",
	} {
		resp := do(t, http.MethodPost, server+path, `{"subnet":"10.0.2.0/24"}`)
		body := readBody(t, resp)

		if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "experiment is not running") {
			t.Errorf("POST %s = %d %s, want 409 saying the experiment is not running", path, resp.StatusCode, body)
		}
	}
}
