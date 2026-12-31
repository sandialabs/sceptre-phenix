package config_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/google/go-cmp/cmp"

	"phenix/api/config"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	"phenix/util/notes"
)

var (
	registerCheckHook sync.Once //nolint:gochecknoglobals // hooks are global; register it once

	// checkHookStages holds each stage at which the check hook ran.
	checkHookStages []string //nolint:gochecknoglobals // written by the check hook

	// checkHookWarnings returns the warnings of the context of the last validate stage of the check hook.
	checkHookWarnings func() []error //nolint:gochecknoglobals // written by the check hook

	errCheckHook = errors.New("injected validate hook failure")
)

// useCheckHook registers a Topology hook for configs whose name starts with
// "check-". It records its stage. At the validate stage it changes the config
// it gets and adds a warning. For check-fails it fails after the warning, and for
// check-invalid it leaves a spec that the schema refuses.
func useCheckHook(t *testing.T) {
	t.Helper()

	registerCheckHook.Do(func() {
		config.RegisterConfigHook("Topology", func(ctx context.Context, stage string, c *store.Config) error {
			if !strings.HasPrefix(c.Metadata.Name, "check-") {
				return nil
			}

			checkHookStages = append(checkHookStages, stage)

			if stage != config.StageValidate {
				return nil
			}

			checkHookWarnings = func() []error { return notes.Warnings(ctx, true) }

			notes.AddWarnings(ctx, false, errors.New("check hook warning"))

			if c.Metadata.Name == "check-fails" {
				return errCheckHook
			}

			c.Metadata.Annotations["check-hook"] = "changed"
			node, _ := c.Spec["nodes"].([]any)[0].(map[string]any)

			if c.Metadata.Name == "check-invalid" {
				node["general"] = "changed"

				return nil
			}

			node["general"].(map[string]any)["hostname"] = "changed" //nolint:forcetypeassert // the test topology has it

			return nil
		})
	})

	checkHookStages = nil
	checkHookWarnings = nil
}

// checkTestConfigs are a valid config of each kind, by kind.
var checkTestConfigs = map[string]string{ //nolint:gochecknoglobals // test data
	"Topology": applyTopology,
	"Scenario": "apiVersion: phenix.sandia.gov/v2\nkind: Scenario\nmetadata:\n  name: demo\n" +
		"  annotations:\n    topology: demo\nspec:\n  apps: []\n",
	"Experiment": "apiVersion: phenix.sandia.gov/v1\nkind: Experiment\nmetadata:\n  name: demo\n" +
		"spec:\n  topology:\n    nodes: []\n",
	"Image": "apiVersion: phenix.sandia.gov/v1\nkind: Image\nmetadata:\n  name: demo\n" +
		"spec:\n  format: qcow2\n  mirror: http://ftp.us.debian.org/debian\n  release: bookworm\n" +
		"  size: 10G\n  variant: minbase\n",
	"User": "apiVersion: phenix.sandia.gov/v1\nkind: User\nmetadata:\n  name: demo\n" +
		"spec:\n  username: demo\n  first_name: Demo\n  last_name: User\n",
	"Role": "apiVersion: phenix.sandia.gov/v1\nkind: Role\nmetadata:\n  name: demo\n" +
		"spec:\n  roleName: Demo\n  policies: []\n",
}

// Check accepts a valid config of each kind, as a new config, and stores
// nothing.
func TestCheckEachKind(t *testing.T) { //nolint:paralleltest // replaces the store
	for kind, doc := range checkTestConfigs {
		t.Run(kind, func(t *testing.T) {
			storetest.UseBolt(t)

			got, err := config.Check(config.CreateFromConfig(decodeYAML(t, doc)))
			if err != nil {
				t.Fatalf("Check(%s) error = %v", kind, err)
			}

			want := &config.CheckResult{
				Kind: kind, Name: "demo", Action: config.CheckCreate, Notes: []string{}, Warnings: []string{},
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("Check(%s) mismatch (-want +got):\n%s", kind, diff)
			}

			stored, err := store.List(config.AllKinds...)
			if err != nil {
				t.Fatalf("store.List() error = %v", err)
			}

			if len(stored) != 0 {
				t.Errorf("store.List() after Check(%s) = %v, want no config", kind, fullNames(stored))
			}
		})
	}
}

// Check refuses a config that fails a check, with the error of that check.
func TestCheckRefuses(t *testing.T) { //nolint:paralleltest // replaces the store
	useCheckHook(t)

	errRefused := errors.New("refused by the check option")

	tests := []struct {
		name string
		doc  string
		opts []config.CreateOption
		want error
	}{
		{
			name: "the schema",
			doc:  strings.Replace(applyTopology, "os_type: linux", "os_type: [linux]", 1),
			want: types.ErrValidationFailed,
		},
		{
			name: "the name",
			doc:  strings.Replace(applyTopology, "name: demo", "name: has space", 1),
			want: types.ErrValidationFailed,
		},
		{
			name: "the API group",
			doc:  strings.Replace(applyTopology, "phenix.sandia.gov/v1", "example.com/v1", 1),
			want: types.ErrValidationFailed,
		},
		{
			name: "the check option",
			doc:  applyTopology,
			opts: []config.CreateOption{config.CreateWithCheck(func(*store.Config) error { return errRefused })},
			want: errRefused,
		},
		{
			name: "a config hook",
			doc:  strings.Replace(applyTopology, "name: demo", "name: check-fails", 1),
			want: errCheckHook,
		},
		{
			name: "the schema, after a config hook",
			doc:  strings.Replace(applyTopology, "name: demo", "name: check-invalid\n  annotations:\n    keep: me", 1),
			want: types.ErrValidationFailed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storetest.UseBolt(t)

			opts := append([]config.CreateOption{config.CreateFromConfig(decodeYAML(t, tc.doc))}, tc.opts...)

			got, err := config.Check(opts...)
			if !errors.Is(err, tc.want) {
				t.Errorf("Check() = %+v, %v, want an error that wraps %v", got, err, tc.want)
			}
		})
	}

	if _, err := config.Check(); err == nil {
		t.Error("Check() with no config error = nil, want an error")
	}
}

// Check of a config that the store holds notes the update, and changes
// nothing in the store.
func TestCheckNotesAStoredConfig(t *testing.T) { //nolint:paralleltest // replaces the store
	storetest.UseBolt(t)

	stored := storeConfig(t, applyTopology)

	changed := strings.Replace(applyTopology, "ubuntu.qc2", "kali.qc2", 1)

	got, err := config.Check(config.CreateFromConfig(decodeYAML(t, changed)))
	if err != nil {
		t.Fatalf("Check(stored topology) error = %v", err)
	}

	want := &config.CheckResult{
		Kind: "Topology", Name: "demo", Action: config.CheckUpdate,
		Notes: []string{"would update topology/demo"}, Warnings: []string{},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Check(stored topology) mismatch (-want +got):\n%s", diff)
	}

	after, err := config.Get("topology/demo")
	if err != nil {
		t.Fatalf("config.Get(topology/demo) error = %v", err)
	}

	if after.Metadata.Revision != stored.Metadata.Revision {
		t.Errorf("topology/demo revision after Check = %d, want %d", after.Metadata.Revision, stored.Metadata.Revision)
	}

	if cmp, err := config.Compare(decodeYAML(t, applyTopology)); err != nil || cmp.Changed() {
		t.Errorf("Compare(stored file) after Check = changed %t, %v, want unchanged", cmp != nil && cmp.Changed(), err)
	}
}

// Check runs the validate stage of the hooks, not the create stage, on a copy:
// the config given to it stays as it was. It returns the warnings that the
// hooks add.
func TestCheckRunsTheValidateStageOnACopy(t *testing.T) { //nolint:paralleltest // replaces the store
	storetest.UseBolt(t)
	useCheckHook(t)

	doc := strings.Replace(applyTopology, "name: demo", "name: check-copy\n  annotations:\n    keep: me", 1)
	c := decodeYAML(t, doc)

	got, err := config.Check(config.CreateFromConfig(c))
	if err != nil {
		t.Fatalf("Check(check-copy) error = %v", err)
	}

	if diff := cmp.Diff([]string{"check hook warning"}, got.Warnings); diff != "" {
		t.Errorf("Check(check-copy) warnings mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]string{config.StageValidate}, checkHookStages); diff != "" {
		t.Errorf("hook stages of Check mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(decodeYAML(t, doc), c); diff != "" {
		t.Errorf("config given to Check changed (-want +got):\n%s", diff)
	}

	if _, err := config.Get("topology/check-copy"); !errors.Is(err, store.ErrNotExist) {
		t.Errorf("config.Get(topology/check-copy) after Check error = %v, want %v", err, store.ErrNotExist)
	}
}

// Check forgets the notes of its hooks when it returns, when the config is
// valid and when a hook fails, so repeated checks keep no notes in memory.
func TestCheckReleasesTheNotes(t *testing.T) { //nolint:paralleltest // replaces the store
	for _, name := range []string{"check-valid", "check-fails"} {
		t.Run(name, func(t *testing.T) {
			storetest.UseBolt(t)
			useCheckHook(t)

			doc := strings.Replace(applyTopology, "name: demo", "name: "+name+"\n  annotations:\n    keep: me", 1)
			_, _ = config.Check(config.CreateFromConfig(decodeYAML(t, doc)))

			if checkHookWarnings == nil {
				t.Fatalf("Check(%s) did not run the validate stage of the hook", name)
			}

			if got := checkHookWarnings(); len(got) != 0 {
				t.Errorf("notes.Warnings of the hook context after Check(%s) = %v, want none", name, got)
			}
		})
	}
}

// Check fails with ErrStoreFailed when the store cannot say whether it holds
// the config.
func TestCheckStoreFailure(t *testing.T) { //nolint:paralleltest // replaces the store
	m := installValidateTestStore(t)
	m.EXPECT().Get(gomock.Any()).Return(errors.New("bolt is closed"))

	if _, err := config.Check(config.CreateFromConfig(decodeYAML(t, applyTopology))); !errors.Is(err, config.ErrStoreFailed) {
		t.Errorf("Check() with a failing store error = %v, want one that wraps %v", err, config.ErrStoreFailed)
	}
}
