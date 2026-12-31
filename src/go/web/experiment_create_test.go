package web

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/api/experiment"
	"phenix/store"
	"phenix/types"
	"phenix/web/rbac"
)

// testTopology is the stored config of topology test-topology, with one VM.
func testTopology() store.Config {
	return store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Topology",
		Metadata: store.ConfigMetadata{Name: "test-topology"},
		Spec: map[string]any{
			"nodes": []any{map[string]any{
				"type":    "VirtualMachine",
				"general": map[string]any{"hostname": "test-vm"},
				"hardware": map[string]any{
					"os_type": "linux",
					"drives":  []any{map[string]any{"image": "test.qc2"}},
				},
				"network": map[string]any{
					"interfaces": []any{
						map[string]any{"name": "IF0", "type": "ethernet", "vlan": "EXP_1", "proto": "dhcp"},
					},
				},
			}},
		},
	}
}

// Creating an experiment stores the annotations the request gives it: its
// workflow branch as an experiment annotation, and each node annotation, with
// its JSON type, on every VM. The branch may be given only once.
func TestCreateExperimentAnnotations(t *testing.T) {
	tests := map[string]struct {
		body     string
		status   int
		message  string // in the response
		wantExp  store.Annotations
		wantNode map[string]any
	}{
		"workflow branch and typed node annotations": {
			body: `{
				"name": "test-experiment",
				"topology": "test-topology",
				"workflow_branch": "main",
				"annotations": {"phenix.workflow/tags": "run=1"},
				"node_annotations": {
					"phenix/default-apps": false,
					"phenix/startup-autotunnel": ["8080:80"],
					"vrouter/enable-ssh": "IF0"
				}
			}`,
			status: http.StatusNoContent,
			wantExp: store.Annotations{
				"topology":               "test-topology",
				"phenix.workflow/tags":   "run=1",
				"phenix.workflow/branch": "main",
			},
			wantNode: map[string]any{
				"phenix/default-apps":       false,
				"phenix/startup-autotunnel": []any{"8080:80"},
				"vrouter/enable-ssh":        "IF0",
			},
		},
		"node annotations of other JSON types": {
			body: `{
				"name": "test-experiment",
				"topology": "test-topology",
				"node_annotations": {"x/count": 3, "x/settings": {"a": [1, null]}}
			}`,
			status:  http.StatusNoContent,
			wantExp: store.Annotations{"topology": "test-topology"},
			wantNode: map[string]any{
				"x/count": float64(3), "x/settings": map[string]any{"a": []any{float64(1), nil}},
			},
		},
		"a node annotation with no value": {
			body: `{
				"name": "test-experiment",
				"topology": "test-topology",
				"node_annotations": {"x/count": 3, "x/none": null}
			}`,
			status:  http.StatusBadRequest,
			message: `node annotation "x/none" has no value`,
		},
		"none": {
			body:    `{"name": "test-experiment", "topology": "test-topology"}`,
			status:  http.StatusNoContent,
			wantExp: store.Annotations{"topology": "test-topology"},
		},
		"branch given twice": {
			body: `{
				"name": "test-experiment",
				"topology": "test-topology",
				"workflow_branch": "main",
				"annotations": {"phenix.workflow/branch": "other"}
			}`,
			status:  http.StatusBadRequest,
			message: `"phenix.workflow/branch"`,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, testTopology())
			useExperimentFilesDir(t, nil)

			role := combinedRole(
				testRole("experiments", "create"),
				testRole("vms/forwards", "create", "test-experiment/*"),
			)
			server := serveAs(t, "alice", role).URL

			resp := do(t, http.MethodPost, server+"/api/v1/experiments", tc.body)

			body := readBody(t, resp)
			if resp.StatusCode != tc.status {
				t.Fatalf("POST /api/v1/experiments = %d, want %d: %s", resp.StatusCode, tc.status, body)
			}

			if resp.StatusCode >= http.StatusBadRequest {
				body = errorMessage(t, resp.StatusCode, body)
			}

			if !strings.Contains(body, tc.message) {
				t.Errorf("POST /api/v1/experiments body = %q, want it to contain %q", body, tc.message)
			}

			c, _ := store.NewConfig("experiment/test-experiment")

			err := store.Get(c)
			if tc.status != http.StatusNoContent {
				if !errors.Is(err, store.ErrNotExist) {
					t.Errorf("store.Get(experiment/test-experiment) after a refused create error = %v, want %v",
						err, store.ErrNotExist)
				}

				return
			}

			if err != nil {
				t.Fatalf("store.Get(experiment/test-experiment) error = %v", err)
			}

			// the saved VM settings have tests of their own
			if diff := cmp.Diff(tc.wantExp, c.Metadata.Annotations,
				cmpopts.IgnoreMapEntries(func(k, _ string) bool { return k == experiment.VMDefaultsAnnotation })); diff != "" {
				t.Errorf("POST /api/v1/experiments experiment annotations mismatch (-want +got):\n%s", diff)
			}

			exp, err := types.DecodeExperimentFromConfig(*c)
			if err != nil {
				t.Fatalf("types.DecodeExperimentFromConfig(experiment/test-experiment) error = %v", err)
			}

			nodes := exp.Spec.Topology().Nodes()
			if len(nodes) != 1 {
				t.Fatalf("POST /api/v1/experiments stored %d nodes, want the topology's 1", len(nodes))
			}

			if diff := cmp.Diff(tc.wantNode, nodes[0].Annotations(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("POST /api/v1/experiments node annotations mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// Creating an experiment stores the request's sound choice. A request with no sound or an empty one stores none, and
// any other value but on or off is refused.
func TestCreateExperimentSound(t *testing.T) {
	tests := map[string]struct {
		sound  string // the request's sound member
		status int
		want   any // the stored value, nil for none
	}{
		"no sound": {sound: "", status: http.StatusNoContent, want: nil},
		"empty":    {sound: `, "sound": ""`, status: http.StatusNoContent, want: nil},
		"on":       {sound: `, "sound": "on"`, status: http.StatusNoContent, want: "on"},
		"off":      {sound: `, "sound": "off"`, status: http.StatusNoContent, want: "off"},
		"Off":      {sound: `, "sound": "Off"`, status: http.StatusBadRequest, want: nil},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, testTopology())
			useExperimentFilesDir(t, nil)

			server := serveAs(t, "alice", testRole("experiments", "create")).URL

			resp := do(t, http.MethodPost, server+"/api/v1/experiments",
				`{"name": "test-experiment", "topology": "test-topology"`+tc.sound+`}`)
			if body := readBody(t, resp); resp.StatusCode != tc.status {
				t.Fatalf("POST /api/v1/experiments = %d, want %d: %s", resp.StatusCode, tc.status, body)
			}

			c, _ := store.NewConfig("experiment/test-experiment")

			err := store.Get(c)
			if tc.status != http.StatusNoContent {
				if !errors.Is(err, store.ErrNotExist) {
					t.Errorf("store.Get(experiment/test-experiment) after a refused create error = %v, want %v",
						err, store.ErrNotExist)
				}

				return
			}

			if err != nil {
				t.Fatalf("store.Get(experiment/test-experiment) error = %v", err)
			}

			if got, ok := c.Spec["sound"]; got != tc.want || ok != (tc.want != nil) {
				t.Errorf("stored spec sound = %v (present %t), want %v", got, ok, tc.want)
			}
		})
	}
}

// Creating an experiment keeps the sound devices its topology sets, both topology-wide and on a node.
func TestCreateExperimentSoundOfTopology(t *testing.T) {
	topology := testTopology()
	topology.Spec["sound"] = "ac97"

	nodes, _ := topology.Spec["nodes"].([]any)
	node, _ := nodes[0].(map[string]any)
	hardware, _ := node["hardware"].(map[string]any)
	hardware["sound"] = "hda"

	useTestStore(t, topology)
	useExperimentFilesDir(t, nil)

	server := serveAs(t, "alice", testRole("experiments", "create")).URL

	resp := do(t, http.MethodPost, server+"/api/v1/experiments",
		`{"name": "test-experiment", "topology": "test-topology"}`)
	if body := readBody(t, resp); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /api/v1/experiments = %d, want %d: %s", resp.StatusCode, http.StatusNoContent, body)
	}

	c, _ := store.NewConfig("experiment/test-experiment")
	if err := store.Get(c); err != nil {
		t.Fatalf("store.Get(experiment/test-experiment) error = %v", err)
	}

	stored, _ := c.Spec["topology"].(map[string]any)
	if got := stored["sound"]; got != "ac97" {
		t.Errorf("stored spec topology sound = %v, want ac97", got)
	}

	nodes, _ = stored["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("stored spec topology has %d nodes, want 1", len(nodes))
	}

	node, _ = nodes[0].(map[string]any)
	hardware, _ = node["hardware"].(map[string]any)

	if got := hardware["sound"]; got != "hda" {
		t.Errorf("stored spec topology node hardware sound = %v, want hda", got)
	}
}

// Request-supplied autotunnel annotations create port forwards when the
// experiment starts, so they require permission to create forwards to its VMs.
func TestCreateExperimentAutotunnelRequiresForwards(t *testing.T) {
	const (
		autotunnel = `{"name": "test-experiment", "topology": "test-topology",
			"node_annotations": {"phenix/startup-autotunnel": ["9000:127.0.0.1:8080"]}}`
		other = `{"name": "test-experiment", "topology": "test-topology",
			"node_annotations": {"vrouter/enable-ssh": "IF0"}}`
	)

	create := testRole("experiments", "create")

	tests := map[string]struct {
		role   rbac.Role
		body   string
		status int
	}{
		"with forward permission": {
			role:   combinedRole(create, testRole("vms/forwards", "create", "test-experiment/test-vm")),
			body:   autotunnel,
			status: http.StatusNoContent,
		},
		"without forward permission": {
			role:   create,
			body:   autotunnel,
			status: http.StatusForbidden,
		},
		"forward permission for another VM": {
			role:   combinedRole(create, testRole("vms/forwards", "create", "test-experiment/other-vm")),
			body:   autotunnel,
			status: http.StatusForbidden,
		},
		"no autotunnel annotation": {
			role:   create,
			body:   other,
			status: http.StatusNoContent,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, testTopology())
			useExperimentFilesDir(t, nil)

			server := serveAs(t, "alice", tc.role).URL

			resp := do(t, http.MethodPost, server+"/api/v1/experiments", tc.body)
			if body := readBody(t, resp); resp.StatusCode != tc.status {
				t.Fatalf("POST /api/v1/experiments = %d, want %d: %s", resp.StatusCode, tc.status, body)
			}

			c, _ := store.NewConfig("experiment/test-experiment")

			err := store.Get(c)
			if tc.status == http.StatusNoContent && err != nil {
				t.Errorf("store.Get(experiment/test-experiment) after a create error = %v, want nil", err)
			}

			if tc.status != http.StatusNoContent && !errors.Is(err, store.ErrNotExist) {
				t.Errorf("store.Get(experiment/test-experiment) after a refused create error = %v, want %v",
					err, store.ErrNotExist)
			}
		})
	}
}
