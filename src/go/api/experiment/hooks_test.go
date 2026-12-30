package experiment

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/api/config"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	"phenix/util/common"
	"phenix/util/mm"
	"phenix/util/notes"
	"phenix/util/pubsub"
)

// appNTP is the name of a default app.
const appNTP = "ntp"

// hookConfig is a config of experiment name, as a config hook gets it.
func hookConfig(name string, spec, status map[string]any) *store.Config {
	return &store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Experiment",
		Metadata: store.ConfigMetadata{Name: name},
		Spec:     spec,
		Status:   status,
	}
}

// useBridgeSettings sets the bridge mode and the GRE mesh setting until the test ends.
func useBridgeSettings(t *testing.T, mode common.BridgingMode, gre bool) {
	t.Helper()

	originalMode, originalGRE := common.BridgeMode, common.UseGREMesh
	common.BridgeMode, common.UseGREMesh = mode, gre //nolint:reassign // test settings

	t.Cleanup(func() { common.BridgeMode, common.UseGREMesh = originalMode, originalGRE }) //nolint:reassign // restore
}

// storeBridgedExperiment stores experiment name, stopped, using default bridge bridge.
func storeBridgedExperiment(t *testing.T, name, bridge string) {
	t.Helper()

	err := store.Create(hookConfig(name, map[string]any{
		"experimentName": name, "baseDir": t.TempDir(), "defaultBridge": bridge,
	}, map[string]any{}))
	if err != nil {
		t.Fatalf("store.Create(experiment %s) error = %v", name, err)
	}
}

// hookedSpec is the part of an experiment spec the create and update hooks set.
type hookedSpec struct {
	Name, BaseDir, Bridge string
	GRE                   bool
}

func decodeHooked(t *testing.T, c *store.Config) hookedSpec {
	t.Helper()

	exp, err := types.DecodeExperimentFromConfig(*c)
	if err != nil {
		t.Fatalf("DecodeExperimentFromConfig(%s) error = %v", c.Metadata.Name, err)
	}

	return hookedSpec{
		Name:    exp.Spec.ExperimentName(),
		BaseDir: exp.Spec.BaseDir(),
		Bridge:  exp.Spec.DefaultBridge(),
		GRE:     exp.Spec.UseGREMesh(),
	}
}

// The startup hook gives an experiment stored before default bridges existed the phenix bridge, and keeps a bridge
// an experiment has.
func TestStartupHookSetsAMissingDefaultBridge(t *testing.T) { //nolint:paralleltest // replaces the package store
	storetest.Use(t)

	tests := []struct {
		name   string
		bridge string
		want   string
	}{
		{name: "no bridge", want: defaultBridgeName},
		{name: "a bridge of its own", bridge: "br1", want: "br1"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			spec := map[string]any{"experimentName": "exp", "baseDir": base}

			if tc.bridge != "" {
				spec["defaultBridge"] = tc.bridge
			}

			c := hookConfig("exp", spec, nil)

			if err := experimentConfigHook(t.Context(), "startup", c); err != nil {
				t.Fatalf("experimentConfigHook(startup) error = %v", err)
			}

			want := hookedSpec{Name: "exp", BaseDir: base, Bridge: tc.want}
			if diff := cmp.Diff(want, decodeHooked(t, c)); diff != "" {
				t.Errorf("experimentConfigHook(startup) spec mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// The startup hook keeps a stored experiment with a value that minimega would change, so that phenix still starts;
// creating the same experiment refuses the value.
func TestStartupHookKeepsAStoredUnsafeValue(t *testing.T) { //nolint:paralleltest // replaces the package store
	storetest.Use(t)

	base := t.TempDir()
	spec := map[string]any{"experimentName": "exp", "baseDir": base, "schedules": map[string]any{"vm": "$HOST"}}

	c := hookConfig("exp", spec, nil)
	if err := experimentConfigHook(t.Context(), "startup", c); err != nil {
		t.Fatalf("experimentConfigHook(startup) error = %v, want nil", err)
	}

	if diff := cmp.Diff(hookedSpec{Name: "exp", BaseDir: base, Bridge: defaultBridgeName}, decodeHooked(t, c)); diff != "" {
		t.Errorf("experimentConfigHook(startup) spec mismatch (-want +got):\n%s", diff)
	}

	created := hookConfig("exp", map[string]any{"experimentName": "exp", "baseDir": base, "schedules": map[string]any{"vm": "$HOST"}}, nil)
	if err := experimentConfigHook(t.Context(), "create", created); !errors.Is(err, mm.ErrUnsafeArg) {
		t.Errorf("experimentConfigHook(create) error = %v, want %v", err, mm.ErrUnsafeArg)
	}
}

// A config hook refuses a config it cannot decode, and leaves a config alone at a stage it does not handle.
func TestConfigHookDecodesAndIgnoresOtherStages(t *testing.T) { //nolint:paralleltest // replaces the package store
	storetest.Use(t)

	bad := hookConfig("exp", map[string]any{"topology": "not a topology"}, nil)
	if err := experimentConfigHook(t.Context(), "create", bad); err == nil ||
		!strings.HasPrefix(err.Error(), "decoding experiment from config: ") {
		t.Errorf("experimentConfigHook(create, bad topology) error = %v, want a decoding error", err)
	}

	spec := map[string]any{"experimentName": "exp", "baseDir": "/elsewhere"}
	c := hookConfig("new", spec, map[string]any{"startTime": stopTestStart})

	if err := experimentConfigHook(t.Context(), "rename", c); err != nil {
		t.Errorf("experimentConfigHook(rename) error = %v, want nil", err)
	}

	if diff := cmp.Diff(map[string]any{"experimentName": "exp", "baseDir": "/elsewhere"}, c.Spec); diff != "" {
		t.Errorf("experimentConfigHook(rename) spec mismatch (-want +got):\n%s", diff)
	}
}

// The create and update hooks set the bridge auto bridge mode wants and the GRE mesh phenix is set to use, and refuse
// a bridge name too long or another stopped experiment already uses.
func TestCreateAndUpdateHooksCheckTheBridge(t *testing.T) { //nolint:paralleltest // replaces package globals
	long := strings.Repeat("x", MaxBridgeNameLength+1)

	tests := []struct {
		name    string
		mode    common.BridgingMode
		gre     bool
		expName string
		bridge  string // the experiment's default bridge, "" for none
		other   string // the default bridge of another stored experiment, "" for none
		want    string // the bridge set, "" when refused
		wantErr string
	}{
		{name: "the bridge of the config", expName: "exp", bridge: "br1", want: "br1"},
		{name: "the phenix bridge by default", expName: "exp", want: defaultBridgeName},
		{name: "the experiment name in auto mode", mode: common.BridgeModeAuto, expName: "exp", bridge: "br1", want: "exp"},
		{name: "the GRE mesh phenix is set to use", gre: true, expName: "exp", bridge: "br1", want: "br1"},
		{
			name: "an experiment name too long in auto mode", mode: common.BridgeModeAuto, expName: long,
			wantErr: "experiment name must be 15 characters or less when using auto bridge mode",
		},
		{
			name: "a bridge name too long", expName: "exp", bridge: long,
			wantErr: "default bridge name must be 15 characters or less",
		},
		{
			name: "a bridge another experiment uses", expName: "exp", bridge: "br1", other: "br1",
			wantErr: "experiment other already using default bridge br1",
		},
		{name: "the phenix bridge another experiment uses", expName: "exp", other: defaultBridgeName, want: defaultBridgeName},
	}

	for _, stage := range []string{"create", config.StageValidate, "update"} {
		for _, tc := range tests {
			t.Run(stage+"/"+tc.name, func(t *testing.T) {
				storetest.Use(t)
				useBridgeSettings(t, tc.mode, tc.gre)

				if tc.other != "" {
					storeBridgedExperiment(t, "other", tc.other)
				}

				base := t.TempDir()
				spec := map[string]any{"experimentName": tc.expName, "baseDir": base}

				if tc.bridge != "" {
					spec["defaultBridge"] = tc.bridge
				}

				c := hookConfig(tc.expName, spec, map[string]any{})

				err := experimentConfigHook(t.Context(), stage, c)

				var gotErr string
				if err != nil {
					gotErr = err.Error()
				}

				if gotErr != tc.wantErr {
					t.Fatalf("experimentConfigHook(%s) error = %q, want %q", stage, gotErr, tc.wantErr)
				}

				if tc.wantErr != "" {
					return
				}

				want := hookedSpec{Name: tc.expName, BaseDir: base, Bridge: tc.want, GRE: tc.gre}
				if diff := cmp.Diff(want, decodeHooked(t, c)); diff != "" {
					t.Errorf("experimentConfigHook(%s) spec mismatch (-want +got):\n%s", stage, diff)
				}
			})
		}
	}
}

// The create and update hooks keep the scriptPrepend commands of a config, in order, and refuse a command that is not
// one line minimega runs as written, naming its index.
func TestCreateAndUpdateHooksCheckScriptPrepend(t *testing.T) { //nolint:paralleltest // replaces package globals
	for _, stage := range []string{"create", "update"} {
		for name, tc := range map[string]struct {
			commands []any
			wantErr  string // the start of the error, "" for none
		}{
			"commands":  {commands: []any{"cc auto-update true", "# note"}},
			"variable":  {commands: []any{"cc auto-update true", "shell echo $HOME"}, wantErr: "scriptPrepend[1]: "},
			"two lines": {commands: []any{"cc auto-update true\nshell id"}, wantErr: "scriptPrepend[0]: "},
		} {
			t.Run(stage+"/"+name, func(t *testing.T) {
				storetest.Use(t)
				useBridgeSettings(t, common.BridgeModeManual, false)

				spec := map[string]any{"experimentName": "exp", "baseDir": t.TempDir(), "scriptPrepend": tc.commands}
				c := hookConfig("exp", spec, map[string]any{})

				err := experimentConfigHook(t.Context(), stage, c)

				if tc.wantErr != "" {
					if !errors.Is(err, mm.ErrUnsafeArg) || !strings.Contains(err.Error(), tc.wantErr) {
						t.Errorf("experimentConfigHook(%s) error = %v, want %v holding %q", stage, err, mm.ErrUnsafeArg, tc.wantErr)
					}

					return
				}

				if err != nil {
					t.Fatalf("experimentConfigHook(%s) error = %v, want nil", stage, err)
				}

				exp, err := types.DecodeExperimentFromConfig(*c)
				if err != nil {
					t.Fatalf("DecodeExperimentFromConfig() error = %v", err)
				}

				if diff := cmp.Diff([]string{"cc auto-update true", "# note"}, exp.Spec.ScriptPrepend()); diff != "" {
					t.Errorf("ScriptPrepend() after the %s hook mismatch (-want +got):\n%s", stage, diff)
				}
			})
		}
	}
}

// advancedSpec is the spec of experiment exp with one VM, host-01, that has the advanced settings advanced.
func advancedSpec(baseDir string, advanced map[string]any) map[string]any {
	return map[string]any{
		"experimentName": "exp",
		"baseDir":        baseDir,
		"topology": map[string]any{"nodes": []any{map[string]any{
			"type":     "VirtualMachine",
			"general":  map[string]any{"hostname": "host-01"},
			"hardware": map[string]any{"os_type": "linux", "drives": []any{map[string]any{"image": "a.qc2"}}},
			"advanced": advanced,
		}}},
	}
}

// The create and update hooks keep the advanced settings of a node, and refuse a setting that phenix cannot write as
// one "vm config" line minimega runs as written, naming the node and the key.
func TestCreateAndUpdateHooksCheckAdvanced(t *testing.T) { //nolint:paralleltest // replaces package globals
	for _, stage := range []string{"create", "update"} {
		for name, tc := range map[string]struct {
			advanced map[string]any
			wantErr  string // the error holds it, "" for none
		}{
			"settings":   {advanced: map[string]any{"qemu-append": "-vga std -nographic", "cpu": "host"}},
			"line break": {advanced: map[string]any{"memory": "1024\nshell touch /tmp/x"}, wantErr: `node host-01: advanced setting "memory": `},
			"variable":   {advanced: map[string]any{"cdrom": "$HOME/a.iso"}, wantErr: `node host-01: advanced setting "cdrom": `},
			"two words":  {advanced: map[string]any{"vga std": "x"}, wantErr: `node host-01: advanced setting "vga std": `},
		} {
			t.Run(stage+"/"+name, func(t *testing.T) {
				storetest.Use(t)
				useBridgeSettings(t, common.BridgeModeManual, false)

				c := hookConfig("exp", advancedSpec(t.TempDir(), tc.advanced), map[string]any{})

				err := experimentConfigHook(t.Context(), stage, c)

				if tc.wantErr != "" {
					if !errors.Is(err, mm.ErrUnsafeArg) || !strings.Contains(err.Error(), tc.wantErr) {
						t.Errorf("experimentConfigHook(%s) error = %v, want %v holding %q", stage, err, mm.ErrUnsafeArg, tc.wantErr)
					}

					return
				}

				if err != nil {
					t.Fatalf("experimentConfigHook(%s) error = %v, want nil", stage, err)
				}

				exp, err := types.DecodeExperimentFromConfig(*c)
				if err != nil {
					t.Fatalf("DecodeExperimentFromConfig() error = %v", err)
				}

				want := map[string]string{"qemu-append": "-vga std -nographic", "cpu": "host"}
				if diff := cmp.Diff(want, exp.Spec.Topology().Nodes()[0].Advanced()); diff != "" {
					t.Errorf("Advanced() after the %s hook mismatch (-want +got):\n%s", stage, diff)
				}
			})
		}
	}
}

// The startup hook loads a stored experiment with an advanced setting that create and update refuse, and keeps the
// setting, so that an older store does not stop phenix from starting.
func TestStartupHookKeepsAStoredUnsafeAdvancedSetting(t *testing.T) { //nolint:paralleltest // replaces package globals
	storetest.Use(t)
	useBridgeSettings(t, common.BridgeModeManual, false)

	c := hookConfig("exp", advancedSpec(t.TempDir(), map[string]any{"memory": "1024\nshell id"}), map[string]any{})

	if err := experimentConfigHook(t.Context(), "startup", c); err != nil {
		t.Fatalf("experimentConfigHook(startup) error = %v, want nil", err)
	}

	exp, err := types.DecodeExperimentFromConfig(*c)
	if err != nil {
		t.Fatalf("DecodeExperimentFromConfig() error = %v", err)
	}

	if got := exp.Spec.DefaultBridge(); got != defaultBridgeName {
		t.Errorf("DefaultBridge() after the startup hook = %q, want %q", got, defaultBridgeName)
	}

	if diff := cmp.Diff(map[string]string{"memory": "1024\nshell id"}, exp.Spec.Topology().Nodes()[0].Advanced()); diff != "" {
		t.Errorf("Advanced() after the startup hook mismatch (-want +got):\n%s", diff)
	}
}

// A config create, check and update of an experiment with no deploy mode stores the deploy mode of the server, as
// Create does, keeps a mode the config gives, and refuses a mode the schema does not know.
func TestConfigCreateSetsAMissingDeployMode(t *testing.T) { //nolint:paralleltest // replaces package globals
	type modeCase struct {
		mode    any // the deployMode of the config; absent when it is the string "absent"
		want    string
		wantErr bool
	}

	cases := map[string]modeCase{
		"absent":    {mode: "absent", want: string(common.DeployModeAll)},
		"null":      {mode: nil, want: string(common.DeployModeAll)},
		"empty":     {mode: "", want: string(common.DeployModeAll)},
		"a mode":    {mode: "only-headnode", want: "only-headnode"},
		"not known": {mode: "some", wantErr: true},
	}

	spec := func(t *testing.T, tc modeCase) map[string]any {
		t.Helper()

		s := map[string]any{
			"experimentName": "exp", "baseDir": t.TempDir(),
			"topology": map[string]any{"nodes": []any{launchNode("vm1", "a.qc2", nil)}},
		}

		if tc.mode != "absent" {
			s["deployMode"] = tc.mode
		}

		return s
	}

	// Check stores nothing, so only its error shows that it accepts the config.
	actions := map[string]struct {
		run    func(t *testing.T, c *store.Config) error
		stores bool
	}{
		"create": {stores: true, run: func(_ *testing.T, c *store.Config) error {
			_, err := config.Create(config.CreateFromConfig(c), config.CreateWithValidation())

			return err
		}},
		"check": {run: func(t *testing.T, c *store.Config) error {
			t.Helper()

			_, err := config.Check(config.CreateFromConfig(c), config.CreateWithContext(t.Context()))

			return err
		}},
		"update": {stores: true, run: func(t *testing.T, c *store.Config) error {
			t.Helper()

			stored := hookConfig("exp", spec(t, modeCase{mode: "no-headnode"}), map[string]any{})
			if err := store.Create(stored); err != nil {
				t.Fatalf("store.Create(experiment exp) error = %v", err)
			}

			return config.Update("experiment/exp", c)
		}},
	}

	for action, a := range actions {
		for name, tc := range cases {
			t.Run(action+"/"+name, func(t *testing.T) {
				storetest.Use(t)
				useBridgeSettings(t, common.BridgeModeManual, false)

				mode := common.DeployMode
				common.DeployMode = common.DeployModeAll //nolint:reassign // a server mode that is not the default

				t.Cleanup(func() { common.DeployMode = mode }) //nolint:reassign // restore

				err := a.run(t, hookConfig("exp", spec(t, tc), map[string]any{}))

				if tc.wantErr {
					if !errors.Is(err, types.ErrValidationFailed) {
						t.Errorf("%s(deployMode %v) error = %v, want %v", action, tc.mode, err, types.ErrValidationFailed)
					}

					return
				}

				if err != nil {
					t.Fatalf("%s(deployMode %v) error = %v, want nil", action, tc.mode, err)
				}

				if !a.stores {
					return
				}

				got, err := config.Get("experiment/exp")
				if err != nil {
					t.Fatalf("config.Get(experiment/exp) error = %v", err)
				}

				exp, err := types.DecodeExperimentFromConfig(*got)
				if err != nil {
					t.Fatalf("DecodeExperimentFromConfig() error = %v", err)
				}

				if mode := exp.Spec.DeployMode(); mode != tc.want {
					t.Errorf("%s(deployMode %v) stored deploy mode = %q, want %q", action, tc.mode, mode, tc.want)
				}
			})
		}
	}
}

// A stored experiment config that does not decode does not stop the create and update hooks from checking the default
// bridge of the other stored experiments, and does not refuse the experiment alone.
func TestBridgeCheckSkipsAConfigThatDoesNotDecode(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name    string
		other   string // the default bridge of another stored experiment, "" for none
		wantErr string
	}{
		{name: "a bridge another experiment uses", other: "br1", wantErr: "experiment other already using default bridge br1"},
		{name: "no other experiment"},
	}

	for _, stage := range []string{"create", config.StageValidate, "update"} {
		for _, tc := range tests {
			t.Run(stage+"/"+tc.name, func(t *testing.T) {
				storetest.Use(t)
				useBridgeSettings(t, common.BridgeModeManual, false)

				broken := hookConfig("broken", map[string]any{"experimentName": "broken"}, map[string]any{})
				broken.Version = "phenix.sandia.gov/v9"

				if err := store.Create(broken); err != nil {
					t.Fatalf("store.Create(experiment broken) error = %v", err)
				}

				if tc.other != "" {
					storeBridgedExperiment(t, "other", tc.other)
				}

				c := hookConfig("exp", map[string]any{
					"experimentName": "exp", "baseDir": t.TempDir(), "defaultBridge": "br1",
				}, map[string]any{})

				var gotErr string
				if err := experimentConfigHook(t.Context(), stage, c); err != nil {
					gotErr = err.Error()
				}

				if gotErr != tc.wantErr {
					t.Errorf("experimentConfigHook(%s) error = %q, want %q", stage, gotErr, tc.wantErr)
				}
			})
		}
	}
}

// The create and update hooks refuse the experiment when the store cannot list the experiments for the bridge check.
func TestBridgeCheckRefusesWhenTheStoreCannotList(t *testing.T) { //nolint:paralleltest // replaces package globals
	errList := errors.New("list failed")

	for _, stage := range []string{"create", config.StageValidate, "update"} {
		t.Run(stage, func(t *testing.T) {
			st := store.NewMockStore(gomock.NewController(t))
			storetest.Use(t, st)
			useBridgeSettings(t, common.BridgeModeManual, false)

			st.EXPECT().Get(gomock.Any()).Return(store.ErrNotExist).AnyTimes()
			st.EXPECT().List("Experiment").Return(nil, errList)

			c := hookConfig("exp", map[string]any{
				"experimentName": "exp", "baseDir": t.TempDir(), "defaultBridge": "br1",
			}, map[string]any{})

			if err := experimentConfigHook(t.Context(), stage, c); !errors.Is(err, errList) {
				t.Errorf("experimentConfigHook(%s) error = %v, want one that wraps %v", stage, err, errList)
			}
		})
	}
}

// The replace hook refuses an update that replaces a running experiment.
func TestReplaceHookRefusesARunningExperiment(t *testing.T) { //nolint:paralleltest // replaces the package store
	storetest.Use(t)

	c := hookConfig("exp", map[string]any{"experimentName": "exp"}, map[string]any{"startTime": stopTestStart})

	if err := experimentConfigHook(t.Context(), "replace", c); err == nil || err.Error() != "cannot update running experiment" {
		t.Errorf("experimentConfigHook(replace, running) error = %v, want %q", err, "cannot update running experiment")
	}
}

// When an update renames an experiment, the update hook sets the new name and replaces the old name in the path of
// the base directory, only where a part of the path is the old name.
func TestUpdateHookRenamesTheBaseDirectory(t *testing.T) { //nolint:paralleltest // replaces the package store
	tests := []struct {
		name, oldName, newName, baseDir, want string
	}{
		{name: "the last part", oldName: "exp", newName: "lab", baseDir: "/phenix/experiments/exp", want: "/phenix/experiments/lab"},
		{name: "a middle part", oldName: "exp", newName: "lab", baseDir: "/data/exp/run", want: "/data/lab/run"},
		{name: "every part", oldName: "exp", newName: "lab", baseDir: "/exp/exp", want: "/lab/lab"},
		{name: "a name in other parts", oldName: "e", newName: "b", baseDir: "/phenix/experiments/e", want: "/phenix/experiments/b"},
		{name: "a path without the name", oldName: "exp", newName: "lab", baseDir: "/data/runs", want: "/data/runs"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storetest.Use(t)

			c := hookConfig(tc.newName, map[string]any{"experimentName": tc.oldName, "baseDir": tc.baseDir}, map[string]any{})

			if err := experimentConfigHook(t.Context(), "update", c); err != nil {
				t.Fatalf("experimentConfigHook(update, %s to %s) error = %v", tc.oldName, tc.newName, err)
			}

			want := hookedSpec{Name: tc.newName, BaseDir: tc.want, Bridge: defaultBridgeName}
			if diff := cmp.Diff(want, decodeHooked(t, c)); diff != "" {
				t.Errorf("experimentConfigHook(update, %s to %s) spec mismatch (-want +got):\n%s", tc.oldName, tc.newName, diff)
			}
		})
	}
}

// An update that renames an experiment with a bridge of its own does not find its own stored config using that bridge.
func TestRenameKeepsTheBridgeOfTheExperiment(t *testing.T) { //nolint:paralleltest // replaces the package store
	storetest.Use(t)

	base := t.TempDir() + "/old"
	if err := store.Create(hookConfig("old", map[string]any{
		"experimentName": "old", "baseDir": base, "defaultBridge": "br1", "deployMode": "all",
		"topology": map[string]any{"nodes": []any{launchNode("vm1", "a.qc2", nil)}},
	}, map[string]any{})); err != nil {
		t.Fatalf("store.Create(experiment old) error = %v", err)
	}

	c, err := config.Get("experiment/old")
	if err != nil {
		t.Fatalf("config.Get(experiment/old) error = %v", err)
	}

	c.Metadata.Name = "new"

	if err := config.Update("experiment/old", c); err != nil {
		t.Fatalf("config.Update(experiment/old renamed new) error = %v", err)
	}

	got, err := config.Get("experiment/new")
	if err != nil {
		t.Fatalf("config.Get(experiment/new) error = %v", err)
	}

	want := hookedSpec{Name: "new", BaseDir: strings.TrimSuffix(base, "/old") + "/new", Bridge: "br1"}
	if diff := cmp.Diff(want, decodeHooked(t, got)); diff != "" {
		t.Errorf("experiment new after the rename mismatch (-want +got):\n%s", diff)
	}

	if _, err := config.Get("experiment/old"); !errors.Is(err, store.ErrNotExist) {
		t.Errorf("config.Get(experiment/old) after the rename error = %v, want store.ErrNotExist", err)
	}
}

// The delete hook deletes the experiment's C2 responses, snapshots, staged startup scripts and base directory, and reports a failure to
// delete the files after it deletes the base directory.
func TestDeleteHookDeletesTheExperimentFiles(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name    string
		err     error
		wantErr []string
	}{
		{name: "files deleted"},
		{
			name: "files that cannot be deleted",
			err:  errors.New("mesh unreachable"),
			wantErr: []string{
				"deleting experiment snapshots and CC responses: deleting CC responses for experiment exp: mesh unreachable",
				"deleting staged startup scripts: mesh unreachable",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storetest.Use(t)
			useStartMM(t, &startMM{})

			files := useDeletedFiles(t)
			files.err = tc.err

			base := t.TempDir() + "/exp"
			if err := os.MkdirAll(base+"/mm_files", 0o750); err != nil {
				t.Fatalf("os.MkdirAll(%s) error = %v", base, err)
			}

			c := hookConfig("exp", map[string]any{
				"experimentName": "exp", "baseDir": base,
				"topology": map[string]any{"nodes": []any{map[string]any{"general": map[string]any{"hostname": "a"}}}},
			}, nil)

			err := experimentConfigHook(t.Context(), "delete", c)

			var gotErr []string
			if err != nil {
				gotErr = errorTexts(err)
			}

			if diff := cmp.Diff(tc.wantErr, gotErr, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("experimentConfigHook(delete) errors mismatch (-want +got):\n%s", diff)
			}

			scripts := []string{
				"exp/a-hostname.sh", "exp/a-timezone.sh", "exp/a-interfaces.sh", "exp/a-domain.sh", "exp/a-startup.txt",
				"exp/a-startup.ps1",
			}

			wantDeleted := append([]string{"exp/miniccc_responses", "head_exp_a_snapshot"}, scripts...)
			if tc.err != nil {
				wantDeleted = append([]string{"exp/miniccc_responses"}, scripts...)
			}

			if diff := cmp.Diff(wantDeleted, files.files()); diff != "" {
				t.Errorf("experimentConfigHook(delete) deleted files mismatch (-want +got):\n%s", diff)
			}

			if _, err := os.Stat(base); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("os.Stat(base directory) after experimentConfigHook(t.Context(), delete) error = %v, want it gone", err)
			}
		})
	}
}

// The create and validate hooks refuse the reserved experiment names in any
// letter case, as Create does: start and trigger take all for every
// experiment, minimega and __phenix__ are minimega namespaces, and . and ..
// name folders.
func TestCreateHookRefusesTheReservedName(t *testing.T) { //nolint:paralleltest // replaces the package store
	storetest.Use(t)

	for _, stage := range []string{"create", config.StageValidate} {
		for _, name := range []string{"all", "ALL", "All", "minimega", "MiniMega", "__phenix__", "__PHENIX__", ".", ".."} {
			c := hookConfig(name, map[string]any{"experimentName": name, "baseDir": t.TempDir()}, nil)

			if err := experimentConfigHook(t.Context(), stage, c); !errors.Is(err, ErrReservedName) {
				t.Errorf("experimentConfigHook(%s, %s) error = %v, want %v", stage, name, err, ErrReservedName)
			}
		}

		c := hookConfig("allowed", map[string]any{"experimentName": "allowed", "baseDir": t.TempDir()}, nil)
		if err := experimentConfigHook(t.Context(), stage, c); err != nil {
			t.Errorf("experimentConfigHook(%s, allowed) error = %v, want nil", stage, err)
		}
	}
}

// The validate hook checks and initializes an experiment as the create hook
// does, and keeps the scenario warnings in the notes of its context. Unlike
// the create hook, it runs no app and records no VM defaults.
func TestValidateHookRunsNoApp(t *testing.T) { //nolint:paralleltest // replaces the package store
	// A scenario that names a default app, which the create hook runs only
	// once, as a default app.
	spec := func(t *testing.T) map[string]any {
		t.Helper()

		return map[string]any{
			"baseDir":  t.TempDir(),
			"topology": map[string]any{"nodes": []any{launchNode("vm1", "a.qc2", nil)}},
			"scenario": map[string]any{"apps": []any{
				map[string]any{"name": appNTP, "hosts": []any{map[string]any{"hostname": "missing"}}},
			}},
		}
	}

	tests := []struct {
		stage                 string
		wantApps, wantDefault bool
	}{
		{stage: config.StageValidate},
		{stage: "create", wantApps: true, wantDefault: true},
	}

	for _, tc := range tests {
		t.Run(tc.stage, func(t *testing.T) {
			storetest.Use(t)
			useBridgeSettings(t, common.BridgeModeManual, false)

			ch := pubsub.Subscribe("trigger-app")

			var (
				apps       int
				stop, done = make(chan struct{}), make(chan struct{})
			)

			go func() {
				defer close(done)

				for {
					select {
					case <-stop:
						return
					case <-ch:
						apps++
					}
				}
			}()

			c := hookConfig("exp", spec(t), map[string]any{})
			ctx := notes.Context(t.Context(), false)

			err := experimentConfigHook(ctx, tc.stage, c)

			pubsub.Unsubscribe("trigger-app", ch)
			close(stop)
			<-done

			if err != nil {
				t.Fatalf("experimentConfigHook(%s) error = %v", tc.stage, err)
			}

			if ran := apps > 0; ran != tc.wantApps {
				t.Errorf("experimentConfigHook(%s) ran apps = %t (%d app events), want %t", tc.stage, ran, apps, tc.wantApps)
			}

			if _, ok := c.Metadata.Annotations[VMDefaultsAnnotation]; ok != tc.wantDefault {
				t.Errorf("experimentConfigHook(%s) recorded VM defaults = %t, want %t", tc.stage, ok, tc.wantDefault)
			}

			if got := decodeHooked(t, c); got.Name != "exp" || got.Bridge != defaultBridgeName {
				t.Errorf("experimentConfigHook(%s) spec = %+v, want the name exp and the bridge %s", tc.stage, got, defaultBridgeName)
			}

			got := notes.Warnings(ctx, true)

			warnings := make([]string, 0, len(got))
			for _, w := range got {
				warnings = append(warnings, w.Error())
			}

			want := []string{"host missing in app " + appNTP + " not in topology"}
			if diff := cmp.Diff(want, warnings); diff != "" {
				t.Errorf("experimentConfigHook(%s) warnings mismatch (-want +got):\n%s", tc.stage, diff)
			}
		})
	}
}
