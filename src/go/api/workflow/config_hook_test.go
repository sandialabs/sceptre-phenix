package workflow_test

import (
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"phenix/api/config"
	"phenix/api/workflow"
	"phenix/store"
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
