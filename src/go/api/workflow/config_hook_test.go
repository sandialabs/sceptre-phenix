package workflow_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/google/go-cmp/cmp"

	"phenix/api/config"
	"phenix/api/workflow"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	"phenix/util/mm"
)

// config.Check refuses a topology that no experiment could use with the
// error of CheckConfig, and accepts a topology that CheckConfig accepts.
func TestConfigCheckRunsTheNodeChecks(t *testing.T) { //nolint:paralleltest // replaces the store
	// node is a node that the schema takes.
	node := func(hostname string) map[string]any {
		n := vmNode(hostname)
		n["hardware"] = map[string]any{"os_type": "linux", "drives": []any{map[string]any{"image": "a.qc2"}}}

		return n
	}

	tests := []struct {
		name    string
		cfg     store.Config
		wantErr bool
	}{
		{name: "usable nodes", cfg: prepareTopologyWithNodes("foo", node("host-a"))},
		{name: "a node named all", cfg: prepareTopologyWithNodes("foo", node("all")), wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := installPrepareStore(t)
			if !tc.wantErr {
				m.EXPECT().Get(gomock.Any()).Return(store.ErrNotExist)
			}

			want := workflow.CheckConfig(tc.cfg)
			if (want != nil) != tc.wantErr {
				t.Fatalf("CheckConfig() error = %v, want error = %t", want, tc.wantErr)
			}

			cfg := tc.cfg

			_, err := config.Check(config.CreateFromConfig(&cfg))

			if !tc.wantErr {
				if err != nil {
					t.Errorf("config.Check() error = %v, want nil", err)
				}

				return
			}

			if err == nil || err.Error() != "calling config hook: "+want.Error() {
				t.Errorf("config.Check() error = %v, want the error of CheckConfig %q", err, want)
			}

			if errors.Is(err, workflow.ErrUnresolved) {
				t.Errorf("config.Check() error = %v, want it not to wrap %v", err, workflow.ErrUnresolved)
			}
		})
	}
}

// advancedTopology returns a Topology config named name with one VM, host-a,
// that has the advanced settings advanced.
func advancedTopology(name string, advanced map[string]any) store.Config {
	n := vmNode("host-a")
	n["hardware"] = map[string]any{"os_type": "linux", "drives": []any{map[string]any{"image": "a.qc2"}}}
	n["advanced"] = advanced

	return prepareTopologyWithNodes(name, n)
}

// config.Create and config.Update refuse a topology with an advanced setting
// that config.Check refuses, name the node and the key, and store nothing.
// They store a topology with valid settings.
func TestConfigCreateAndUpdateCheckAdvanced(t *testing.T) { //nolint:paralleltest // replaces the store
	tests := []struct {
		name     string
		advanced map[string]any
		wantErr  string // the error holds it, "" for none
	}{
		{name: "settings", advanced: map[string]any{"qemu-append": "-vga std -nographic", "cpu": "host"}},
		{
			name:     "line break",
			advanced: map[string]any{"memory": "1024\nshell touch /tmp/x"},
			wantErr:  `topology "foo": node host-a: advanced setting "memory": `,
		},
		{
			name:     "variable",
			advanced: map[string]any{"cdrom": "$HOME/a.iso"},
			wantErr:  `topology "foo": node host-a: advanced setting "cdrom": `,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			check := func(op string, err error) {
				t.Helper()

				if tc.wantErr == "" {
					if err != nil {
						t.Fatalf("%s error = %v, want nil", op, err)
					}

					return
				}

				if !errors.Is(err, mm.ErrUnsafeArg) || !errors.Is(err, types.ErrValidationFailed) ||
					!strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("%s error = %v, want %v and %v holding %q",
						op, err, mm.ErrUnsafeArg, types.ErrValidationFailed, tc.wantErr)
				}
			}

			storetest.Use(t)

			cfg := advancedTopology("foo", tc.advanced)
			_, err := config.Create(config.CreateFromConfig(&cfg), config.CreateWithValidation())
			check("config.Create()", err)

			stored, _ := store.NewConfig("topology/foo")
			if err := store.Get(stored); (err == nil) != (tc.wantErr == "") {
				t.Errorf("store.Get() after config.Create() error = %v, want stored = %t", err, tc.wantErr == "")
			}

			storetest.Use(t)

			valid := advancedTopology("foo", map[string]any{"cpu": "host"})
			if _, err := config.Create(config.CreateFromConfig(&valid)); err != nil {
				t.Fatalf("config.Create(valid topology) error = %v", err)
			}

			update := advancedTopology("foo", tc.advanced)
			check("config.Update()", config.Update("topology/foo", &update))

			stored, _ = store.NewConfig("topology/foo")
			if err := store.Get(stored); err != nil {
				t.Fatalf("store.Get() after config.Update() error = %v", err)
			}

			want := map[string]any{"cpu": "host"}
			if tc.wantErr == "" {
				want = tc.advanced
			}

			nodes, _ := stored.Spec["nodes"].([]any)
			node, _ := nodes[0].(map[string]any)

			if diff := cmp.Diff(want, node["advanced"]); diff != "" {
				t.Errorf("stored advanced after config.Update() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A topology with an empty node entry, which only a write without schema
// validation can store, does not stop the advanced check of config.Create.
func TestConfigCreateSkipsAnEmptyNodeEntry(t *testing.T) { //nolint:paralleltest // replaces the store
	storetest.Use(t)

	cfg := prepareTopologyWithNodes("foo", nil)

	if _, err := config.Create(config.CreateFromConfig(&cfg)); err != nil {
		t.Fatalf("config.Create() error = %v, want nil", err)
	}
}
