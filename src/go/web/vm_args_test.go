package web

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/experiment"
	"phenix/util/common"
)

// A tag minimega would not take as one quoted argument is refused, in its key or its value; a newline or tab,
// which it takes, is not.
func TestUpdateVMRejectsUnsafeTags(t *testing.T) {
	for name, tc := range map[string]struct {
		tags string
		want int
	}{
		"a quote in the value":        {`{"zone": "a\" \"b"}`, http.StatusBadRequest},
		"a quote in the key":          {`{"zo\"ne": "a"}`, http.StatusBadRequest},
		"a backslash":                 {`{"zone": "a\\b"}`, http.StatusBadRequest},
		"a dollar sign":               {`{"zone": "$HOME"}`, http.StatusBadRequest},
		"a control character":         {`{"zone": "a\u0007b"}`, http.StatusBadRequest},
		"a scheme minimega fetches":   {`{"zone": "https://example.com/a"}`, http.StatusBadRequest},
		"a newline and a tab":         {`{"zone": "a\nb\tc"}`, http.StatusOK},
		"spaces in the key and value": {`{"my zone": "a b"}`, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			useAnnotatedVMExperiment(t)

			resp := patchVM(t, vmRole("get", "patch"), `{"tags": `+tc.tags+`, "tag_update_mode": "SET"}`)

			if body := readBody(t, resp); resp.StatusCode != tc.want {
				t.Errorf("PATCH vms/test-vm with tags %s = %d, want %d: %s", tc.tags, resp.StatusCode, tc.want, body)
			}
		})
	}
}

// A request updating several VMs, one of them onto a VLAN minimega would
// split, is refused whole: no VM changes, even those listed before it.
func TestUpdateVMsRefusesAnUnsafeVLANWhole(t *testing.T) {
	useTestStore(t, testExperiment(t, "", diskVM("vm1", "a.qc2"), diskVM("vm2", "b.qc2")))

	server := serveAs(t, "alice", testRole("vms", "patch", "test-experiment/*")).URL

	const path = "/api/v1/experiments/test-experiment/vms"

	resp := do(t, http.MethodPatch, server+path,
		`{"vms": [{"name": "vm1", "cpus": 4}, {"name": "vm2", "interface": {"index": 0, "vlan": "EXP_1 #"}}]}`)

	body := readBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("PATCH %s with vm2 on VLAN %q = %d, want %d: %s", path, "EXP_1 #", resp.StatusCode, http.StatusBadRequest, body)
	}

	if !strings.Contains(body, "vm2") {
		t.Errorf("PATCH %s with vm2 on VLAN %q = %q, want it to name vm2", path, "EXP_1 #", body)
	}

	exp, err := experiment.Get("test-experiment")
	if err != nil {
		t.Fatalf("experiment.Get(test-experiment) error = %v", err)
	}

	if got := exp.Spec.Topology().FindNodeByName("vm1").Hardware().VCPU(); got != 1 {
		t.Errorf("after the refused PATCH %s, vm1 has %d CPUs, want 1", path, got)
	}
}

// A host minimega would not take as one argument is refused with the VM and the field, and the schedule stays.
func TestUpdateVMRefusesAnUnsafeHost(t *testing.T) {
	for name, host := range map[string]string{
		"a line break": `compute1\nvm start all`,
		"a space":      "compute1 x",
		"a quote":      `\"compute1\"`,
		"a variable":   "$HOST",
	} {
		t.Run(name, func(t *testing.T) {
			useAnnotatedVMExperiment(t)

			resp := patchVM(t, vmRole("get", "patch"), `{"host": "`+host+`"}`)

			body := readBody(t, resp)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("PATCH vms/test-vm with host %s = %d, want %d: %s", host, resp.StatusCode, http.StatusBadRequest, body)
			}

			if !strings.Contains(body, "test-vm") || !strings.Contains(body, "host: ") {
				t.Errorf("PATCH vms/test-vm with host %s = %q, want it to name the VM and the host field", host, body)
			}

			if diff := cmp.Diff(map[string]string{}, storedSchedules(t)); diff != "" {
				t.Errorf("schedules after the refused PATCH mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// An experiment stored with a host minimega would not take can be read, and a PATCH with an empty host corrects it.
func TestUpdateVMClearsAStoredUnsafeHost(t *testing.T) {
	c := testExperiment(t, "", diskVM("test-vm", "a.qc2"))
	c.Spec["schedules"] = map[string]any{"test-vm": "compute1\nvm start all"}
	useTestStore(t, c)

	server := serveAs(t, "alice", testRole("experiments", "list", "*")).URL

	resp := do(t, http.MethodGet, server+"/api/v1/experiments", "")
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, "test-experiment") {
		t.Errorf("GET experiments = %d %s, want %d with test-experiment", resp.StatusCode, body, http.StatusOK)
	}

	resp = patchVM(t, vmRole("get", "patch"), `{"host": ""}`)
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK {
		t.Errorf("PATCH vms/test-vm with an empty host = %d, want %d: %s", resp.StatusCode, http.StatusOK, body)
	}

	if diff := cmp.Diff(map[string]string{}, storedSchedules(t)); diff != "" {
		t.Errorf("schedules after the PATCH mismatch (-want +got):\n%s", diff)
	}
}

// A request updating several VMs, one of them on a host minimega would not take, is refused whole.
func TestUpdateVMsRefusesAnUnsafeHostWhole(t *testing.T) {
	useTestStore(t, testExperiment(t, "", diskVM("vm1", "a.qc2"), diskVM("vm2", "b.qc2")))

	server := serveAs(t, "alice", testRole("vms", "patch", "test-experiment/*")).URL

	const path = "/api/v1/experiments/test-experiment/vms"

	resp := do(t, http.MethodPatch, server+path,
		`{"vms": [{"name": "vm1", "host": "compute1"}, {"name": "vm2", "host": "compute1\nvm start all"}]}`)

	body := readBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "vm2") || !strings.Contains(body, "host: ") {
		t.Errorf("PATCH %s with an unsafe host of vm2 = %d %s, want %d naming vm2 and the host field",
			path, resp.StatusCode, body, http.StatusBadRequest)
	}

	if diff := cmp.Diff(map[string]string{}, storedSchedules(t)); diff != "" {
		t.Errorf("schedules after the refused PATCH mismatch (-want +got):\n%s", diff)
	}
}

// storedSchedules are the schedules of the stored test-experiment.
func storedSchedules(t *testing.T) map[string]string {
	t.Helper()

	exp, err := experiment.Get("test-experiment")
	if err != nil {
		t.Fatalf("experiment.Get(test-experiment) error = %v", err)
	}

	return exp.Spec.Schedules()
}

// A new or changed Experiment config with a host minimega would not take is refused with the VM and the field.
func TestExperimentConfigRefusesAnUnsafeHost(t *testing.T) {
	c := testExperiment(t, "", diskVM("vm1", "a.qc2"))
	useTestStore(t, c)

	server := serveAs(t, "alice", testRole("configs", "*", "*/*")).URL

	for _, tc := range []struct{ method, path, name string }{
		{method: http.MethodPost, path: "/api/v1/configs", name: "new-experiment"},
		{method: http.MethodPut, path: "/api/v1/configs/experiment/test-experiment", name: "test-experiment"},
	} {
		sent := c
		sent.Metadata.Name = tc.name
		sent.Spec = maps.Clone(c.Spec)
		delete(sent.Spec, "baseDir") // the default passes the check of the base directory
		sent.Spec["deployMode"] = string(common.DeployModeAll)
		sent.Spec["schedules"] = map[string]any{"vm1": "compute1\nvm start all"}

		raw, err := json.Marshal(sent)
		if err != nil {
			t.Fatalf("json.Marshal(experiment config) error = %v", err)
		}

		resp := do(t, tc.method, server+tc.path, string(raw))

		body := readBody(t, resp)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "vm1") || !strings.Contains(body, "host: ") {
			t.Errorf("%s %s with an unsafe host = %d %s, want %d naming vm1 and the host field",
				tc.method, tc.path, resp.StatusCode, body, http.StatusBadRequest)
		}
	}
}
