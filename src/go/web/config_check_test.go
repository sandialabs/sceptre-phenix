package web

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/api/config"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/util/polltest"
	"phenix/web/broker"
	bt "phenix/web/broker/brokertypes"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// createConfigAs sends body to CreateConfig at target as role, and returns
// its recorder and the handler's error.
func createConfigAs(target, body string, role rbac.Role) (*httptest.ResponseRecorder, error) {
	rec := httptest.NewRecorder()

	return rec, CreateConfig(rec, roleRequest(http.MethodPost, target, body, nil, role))
}

// POST /configs?dryRun=true answers 200 with what the create would do: a new
// config is created, a stored one updated. It sets no Location and no ETag,
// and stores nothing.
//
//nolint:paralleltest // replaces the store
func TestCreateConfigDryRun(t *testing.T) {
	yamlTopology := "apiVersion: phenix.sandia.gov/v1\nkind: Topology\nmetadata:\n  name: plant-yaml\n" +
		"spec:\n  nodes:\n  - type: VirtualMachine\n    general:\n      hostname: host-00\n" +
		"    hardware:\n      os_type: linux\n      drives:\n      - image: ubuntu.qc2\n"

	tests := []struct {
		name, body, contentType string
		want                    config.CheckResult
	}{
		{
			name: "a new config", body: renamedTopology("plant"), contentType: mimeJSON,
			want: config.CheckResult{
				Kind: "Topology", Name: "plant", Action: config.CheckCreate, Notes: []string{}, Warnings: []string{},
			},
		},
		{
			name: "a new YAML config", body: yamlTopology, contentType: mimeYAML,
			want: config.CheckResult{
				Kind: "Topology", Name: "plant-yaml", Action: config.CheckCreate, Notes: []string{}, Warnings: []string{},
			},
		},
		{
			name: "a stored config", body: revisionTestTopology, contentType: mimeJSON,
			want: config.CheckResult{
				Kind: "Topology", Name: "demo", Action: config.CheckUpdate,
				Notes: []string{"would update topology/demo"}, Warnings: []string{},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			revision := useRevisionTestStore(t)

			req := roleRequest(http.MethodPost, "/api/v1/configs?dryRun=true", tc.body, nil, adminRole())
			req.Header.Set("Content-Type", tc.contentType)

			got, rec := serveHandler(CreateConfig, req)
			if got.Status != http.StatusOK {
				t.Fatalf("POST /configs?dryRun=true (%s) = %+v, want 200: %s", tc.name, got, rec.Body)
			}

			var body config.CheckResult
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("POST /configs?dryRun=true (%s) body is not JSON: %v", tc.name, err)
			}

			if diff := cmp.Diff(tc.want, body); diff != "" {
				t.Errorf("POST /configs?dryRun=true (%s) body mismatch (-want +got):\n%s", tc.name, diff)
			}

			for header, want := range map[string]string{"Location": "", "ETag": "", "Content-Type": mimeJSON} {
				if value := rec.Header().Get(header); value != want {
					t.Errorf("POST /configs?dryRun=true (%s) %s = %q, want %q", tc.name, header, value, want)
				}
			}

			configs, err := store.List(config.AllKinds...)
			if err != nil {
				t.Fatalf("store.List() error = %v", err)
			}

			if len(configs) != 1 || configs[0].FullName() != "Topology/demo" || configs[0].Metadata.Revision != revision {
				t.Errorf("store after POST /configs?dryRun=true (%s) = %v, want only Topology/demo at revision %d",
					tc.name, fullConfigNames(configs), revision)
			}
		})
	}
}

// fullConfigNames returns the Kind/name of each config.
func fullConfigNames(configs store.Configs) []string {
	names := make([]string, 0, len(configs))
	for _, c := range configs {
		names = append(names, c.FullName())
	}

	return names
}

// A dry run that fails answers as the create fails: the same status, message
// and metadata. It also refuses a topology that no experiment could use, and a
// dryRun that is not a boolean. It stores nothing.
//
//nolint:paralleltest // replaces the store
func TestCreateConfigDryRunErrors(t *testing.T) {
	plant := renamedTopology("plant")

	tests := []struct {
		name, query, body string
		// sameAsCreate is whether a create of body fails the same way.
		sameAsCreate bool
	}{
		{
			name: "a schema failure", query: "?dryRun=true", sameAsCreate: true,
			body: strings.Replace(plant, `"os_type":"linux"`, `"os_type":"dos"`, 1),
		},
		{name: "a body that does not parse", query: "?dryRun=true", body: "{", sameAsCreate: true},
		{
			name: "an unknown kind", query: "?dryRun=true", sameAsCreate: true,
			body: strings.Replace(plant, `"kind":"Topology"`, `"kind":"Bogus"`, 1),
		},
		{
			name: "a node that no experiment can use", query: "?dryRun=true",
			body: strings.Replace(plant, `"hostname":"host-00"`, `"hostname":"all"`, 1),
		},
		{name: "a bare dryRun", query: "?dryRun", body: plant},
		{name: "a dryRun that is not a boolean", query: "?dryRun=maybe", body: plant},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storetest.Use(t)

			_, err := createConfigAs("/api/v1/configs"+tc.query, tc.body, adminRole())

			status, dry := webErrorStatus(t, err)
			if status != http.StatusBadRequest {
				t.Fatalf("POST /configs%s (%s) status = %d (%v), want %d", tc.query, tc.name, status, err, http.StatusBadRequest)
			}

			if isStored("topology/plant") {
				t.Errorf("POST /configs%s (%s) stored topology/plant, want nothing stored", tc.query, tc.name)
			}

			if !tc.sameAsCreate {
				return
			}

			_, err = createConfigAs("/api/v1/configs", tc.body, adminRole())

			_, created := webErrorStatus(t, err)
			if created == nil {
				t.Fatalf("POST /configs (%s) error = nil, want the error of the dry run", tc.name)
			}

			if diff := cmp.Diff(created, dry, cmpopts.IgnoreUnexported(weberror.WebError{})); diff != "" {
				t.Errorf("POST /configs?dryRun=true (%s) error mismatch with the create's (-want +got):\n%s", tc.name, diff)
			}
		})
	}
}

// A dry run needs configs create on the config the body names, as a create
// does.
//
//nolint:paralleltest // replaces the store
func TestCreateConfigDryRunChecksPermissions(t *testing.T) {
	tests := []struct {
		name, body string
		role       rbac.Role
		want       int
	}{
		{name: "no configs create", body: renamedTopology("plant"), role: topologyConfigs("get", "update"), want: http.StatusForbidden},
		{name: "a User config", body: configJSON("User", "intruder"), role: topologyConfigs("create"), want: http.StatusForbidden},
		{name: "a topology", body: renamedTopology("plant"), role: topologyConfigs("create"), want: http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storetest.Use(t)

			rec, err := createConfigAs("/api/v1/configs?dryRun=true", tc.body, tc.role)

			if got := handlerStatus(t, rec, err); got != tc.want {
				t.Errorf("POST /configs?dryRun=true of %s = %d, want %d", tc.name, got, tc.want)
			}

			for _, name := range []string{"topology/plant", "user/intruder"} {
				if isStored(name) {
					t.Errorf("POST /configs?dryRun=true of %s stored %s", tc.name, name)
				}
			}
		})
	}
}

// A dry run is audited as a config create that was only checked, never as a
// change: on success and on failure.
//
//nolint:paralleltest // replaces the store
func TestCreateConfigDryRunIsAudited(t *testing.T) {
	tests := []struct {
		name, body, outcome string
		want                map[string]any
	}{
		{name: "checked", body: renamedTopology("plant"), outcome: "success", want: map[string]any{"msg": "checked config"}},
		{
			name: "failed", body: strings.Replace(renamedTopology("plant"), `"os_type":"linux"`, `"os_type":"dos"`, 1),
			outcome: "failure",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storetest.Use(t)

			events := captureAudit(t)

			_, _ = createConfigAs("/api/v1/configs?dryRun=true", tc.body, adminRole())

			fields := map[string]any{
				"phenix.dry_run": true, "event.type": []string{"info"}, "phenix.config.name": "Topology/plant",
			}
			maps.Copy(fields, tc.want)

			wantAudit(t, events(), "config-create", tc.outcome, fields)

			if n := len(events()); n != 1 {
				t.Errorf("POST /configs?dryRun=true (%s) logged %d audit events, want 1", tc.name, n)
			}
		})
	}
}

// A refused dry run is audited as a refused check, not as a refused create:
// both when the role may create no config and when it may not create the one
// the body names.
//
//nolint:paralleltest // replaces the store
func TestCreateConfigDryRunDenialIsAudited(t *testing.T) {
	tests := []struct {
		name, target, body string
		role               rbac.Role
		want               map[string]any
	}{
		{
			name: "no configs create", target: "/api/v1/configs?dryRun=true", body: renamedTopology("plant"),
			role: topologyConfigs("get", "update"),
			want: map[string]any{"phenix.dry_run": true, "event.type": []string{"info", "denied"}},
		},
		{
			name: "a User config", target: "/api/v1/configs?dryRun=true", body: configJSON("User", "intruder"),
			role: topologyConfigs("create"),
			want: map[string]any{
				"phenix.dry_run": true, "event.type": []string{"info", "denied"}, "phenix.config.name": "User/intruder",
			},
		},
		{
			name: "a create", target: "/api/v1/configs", body: configJSON("User", "intruder"),
			role: topologyConfigs("create"),
			want: map[string]any{"phenix.dry_run": nil, "event.type": []string{"creation", "denied"}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storetest.Use(t)

			events := captureAudit(t)

			_, _ = createConfigAs(tc.target, tc.body, tc.role)

			wantAudit(t, events(), "config-create", "failure", tc.want)

			if n := len(events()); n != 1 {
				t.Errorf("POST %s (%s) logged %d audit events, want 1", tc.target, tc.name, n)
			}
		})
	}
}

// A dry run broadcasts nothing. The broker keeps the order of its messages,
// so the create of another config that follows it sends the first config
// message.
//
//nolint:paralleltest // replaces the store and runs the broker
func TestCreateConfigDryRunBroadcastsNothing(t *testing.T) {
	storetest.Use(t)

	dial := useBroker(t)
	conn := dial("alice")

	polltest.Until(t, "the broker has the client", func() bool { return broker.CurrentStats().Clients == 1 })

	var (
		mu  sync.Mutex
		got []bt.Resource
	)

	go func() {
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}

			var msg bt.Publish
			if json.Unmarshal(data, &msg) == nil && msg.Resource != nil && msg.Resource.Type == "config" {
				mu.Lock()
				got = append(got, *msg.Resource)
				mu.Unlock()
			}
		}
	}()

	received := func() []bt.Resource {
		mu.Lock()
		defer mu.Unlock()

		return slices.Clone(got)
	}

	if _, err := createConfigAs("/api/v1/configs?dryRun=true", renamedTopology("plant"), adminRole()); err != nil {
		t.Fatalf("POST /configs?dryRun=true error = %v", err)
	}

	if _, err := createConfigAs("/api/v1/configs", renamedTopology("control"), adminRole()); err != nil {
		t.Fatalf("POST /configs error = %v", err)
	}

	polltest.Until(t, "the create's broadcast", func() bool { return len(received()) > 0 })

	want := []bt.Resource{{Type: "config", Name: "Topology/control", Action: "create"}}
	if diff := cmp.Diff(want, received()); diff != "" {
		t.Errorf("config broadcasts of a dry run, then a create, mismatch (-want +got):\n%s", diff)
	}
}
