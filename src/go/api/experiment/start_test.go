package experiment

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/hashicorp/go-multierror"

	"phenix/app"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	v1 "phenix/types/version/v1"
	dct "phenix/util/diskchain/diskchaintest"
	"phenix/util/mm"
	"phenix/util/notes"
)

// startMM fakes the minimega calls Start makes after launching VMs, and the head node's name, recording
// each namespace it clears. Any other mm.MM method panics.
type startMM struct {
	mm.MM

	readErr, clearErr, destroyErr error
	cleared                       []string
	destroyed                     []destroyCall
}

// destroyCall is one call of DestroyBridge.
type destroyCall struct {
	Bridge string
	Hosts  []string
}

func (m *startMM) DestroyBridge(bridge string, hosts ...string) error {
	m.destroyed = append(m.destroyed, destroyCall{Bridge: bridge, Hosts: hosts})

	return m.destroyErr
}

func (m *startMM) ReadScriptFromFile(string, string) error {
	return m.readErr
}

// Headnode names the head node, which a snapshot's name holds.
func (*startMM) Headnode() string {
	return "head"
}

func (m *startMM) ClearNamespace(ns string) error {
	m.cleared = append(m.cleared, ns)

	return m.clearErr
}

func useStartMM(t *testing.T, fake *startMM) *startMM {
	t.Helper()

	original := mm.DefaultMM
	t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore default

	mm.DefaultMM = fake //nolint:reassign // install test double

	return fake
}

// errorTexts lists the text of each error err holds.
func errorTexts(err error) []string {
	merr := &multierror.Error{}
	if !errors.As(err, &merr) {
		return []string{err.Error()}
	}

	texts := make([]string, 0, len(merr.Errors))
	for _, e := range merr.Errors {
		texts = append(texts, e.Error())
	}

	return texts
}

func TestMMStepFailed(t *testing.T) { //nolint:paralleltest // replaces package globals
	failed := errors.New("vm launch failed")

	tests := []struct {
		name         string
		asWarn       bool
		err          error
		wantErr      string   // empty for none
		wantWarnings []string // the warnings recorded on the context
	}{
		{
			name: "does nothing for a step that worked",
		},
		{
			name:    "returns the step's error",
			err:     failed,
			wantErr: "launching experiment VMs: vm launch failed",
		},
		{
			name:         "records the error as a warning instead",
			asWarn:       true,
			err:          failed,
			wantWarnings: []string{"vm launch failed"},
		},
		{
			name:         "records each error of a multierror as a warning",
			asWarn:       true,
			err:          multierror.Append(nil, errors.New("vm a failed"), errors.New("vm b failed")),
			wantWarnings: []string{"vm a failed", "vm b failed"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := notes.Context(context.Background(), false)

			err := mmStepFailed(ctx, test.asWarn, "launching experiment VMs", test.err)

			var gotErr string
			if err != nil {
				gotErr = err.Error()
			}

			if gotErr != test.wantErr {
				t.Errorf("mmStepFailed error = %q, want %q", gotErr, test.wantErr)
			}

			if test.err != nil && test.wantErr != "" && !errors.Is(err, test.err) {
				t.Errorf("mmStepFailed error = %v, want it to wrap %v", err, test.err)
			}

			got := notes.Warnings(ctx, true)
			warnings := make([]string, 0, len(got))

			for _, w := range got {
				warnings = append(warnings, w.Error())
			}

			if diff := cmp.Diff(test.wantWarnings, warnings, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mmStepFailed warnings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAfterLaunchStopsAtTheCCScript(t *testing.T) { //nolint:paralleltest // replaces package globals
	readErr := errors.New("bad cc script")
	useStartMM(t, &startMM{readErr: readErr})

	exp := types.NewExperiment(store.ConfigMetadata{Name: "exp"})
	exp.Spec.SetExperimentName("exp")
	exp.Spec.SetTopology(&v1.TopologySpec{
		NodesF: []*v1.Node{{GeneralF: &v1.General{HostnameF: "vm1"}, CommandsF: []string{"cc exec ls"}}},
	})

	step, err := afterLaunch(
		context.Background(),
		exp,
		false,
		pendingSteps{ccScript: "exp-cc.mm", postStart: true},
		nil,
		nil,
		ownedWhileStarting,
	)

	if step != stepC2Script {
		t.Errorf("afterLaunch step = %d, want %d (the cc script)", step, stepC2Script)
	}

	if !errors.Is(err, readErr) || err.Error() != "reading minimega cc script: bad cc script" {
		t.Errorf("afterLaunch error = %v, want the wrapped cc script error", err)
	}
}

// storeDiskExperiment stores experiment exp, stopped, with VM a booting from a snapshot of image and a scenario of
// apps, and returns its base directory.
func storeDiskExperiment(t *testing.T, image string, apps ...string) string {
	t.Helper()

	storetest.Use(t)

	base := t.TempDir()

	scenario := make([]any, 0, len(apps))
	for _, name := range apps {
		scenario = append(scenario, map[string]any{"name": name})
	}

	err := store.Create(&store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Experiment",
		Metadata: store.ConfigMetadata{Name: "exp"},
		Spec: map[string]any{
			"experimentName": "exp",
			"baseDir":        base,
			"topology": map[string]any{"nodes": []any{map[string]any{
				"general":  map[string]any{"hostname": "a", "snapshot": true},
				"hardware": map[string]any{"drives": []any{map[string]any{"image": image}}},
			}}},
			"scenario": map[string]any{"apps": scenario},
		},
		Status: map[string]any{},
	})
	if err != nil {
		t.Fatalf("store.Create(experiment exp) error = %v", err)
	}

	return base
}

// Start refuses an experiment with a broken disk before it tells minimega anything: it runs the apps' cleanup
// after their pre-start, writes no minimega script, reads none, clears no namespace, and the experiment stays stopped.
func TestStartRefusesBrokenDisks(t *testing.T) { //nolint:paralleltest // replaces package globals
	image := t.TempDir() + "/a.qc2"
	dct.WriteQcow2(t, image, dct.Qcow2{Backing: "a.qc2"})

	name, cleanups := registerCleanupApp(t, nil)
	base := storeDiskExperiment(t, image, name)
	fake := useStartMM(t, &startMM{readErr: errors.New("minimega got the script")})

	err := Start(notes.Context(t.Context(), false), StartWithName("exp"))

	want := "qemu cannot open 1 disk on 1 VM: 1 error occurred:\n\t* VM a: disk " + image +
		": backing chain loops back to " + image
	if err == nil || err.Error() != want || !errors.Is(err, ErrBrokenDisks) {
		t.Fatalf("Start error = %v, want %q matching ErrBrokenDisks", err, want)
	}

	if *cleanups != 1 {
		t.Errorf("Start ran the cleanup stage %d times, want 1", *cleanups)
	}

	if len(fake.cleared) != 0 {
		t.Errorf("Start cleared namespaces %q, want none", fake.cleared)
	}

	if _, err := os.Stat(base + "/mm_files/exp.mm"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("os.Stat(minimega script) error = %v, want no script", err)
	}

	if experimentNamed(t, "exp").Running() {
		t.Error("experiment is running, want it stopped")
	}
}

// Start checks the scriptPrepend commands again before it writes the minimega script, because a command can reach the
// spec without the config check, from an app or an older store: it refuses an unsafe one, writes no script, reads
// none, and the experiment stays stopped.
func TestStartRefusesAnUnsafeScriptPrepend(t *testing.T) { //nolint:paralleltest // replaces package globals
	image := t.TempDir() + "/a.qc2"
	dct.WriteQcow2(t, image, dct.Qcow2{})

	base := storeDiskExperiment(t, image)
	fake := useStartMM(t, &startMM{readErr: errors.New("minimega got the script")})

	c, _ := store.NewConfig("experiment/exp")
	if err := store.Get(c); err != nil {
		t.Fatalf("store.Get(experiment exp) error = %v", err)
	}

	c.Spec["scriptPrepend"] = []any{"cc auto-update true", "shell echo $HOME"}

	if err := store.Update(c); err != nil {
		t.Fatalf("store.Update(experiment exp) error = %v", err)
	}

	err := Start(notes.Context(t.Context(), false), StartWithName("exp"))
	if !errors.Is(err, mm.ErrUnsafeArg) || !strings.Contains(err.Error(), "scriptPrepend[1]: ") {
		t.Fatalf("Start error = %v, want %v naming scriptPrepend[1]", err, mm.ErrUnsafeArg)
	}

	if len(fake.cleared) != 0 {
		t.Errorf("Start cleared namespaces %q, want none", fake.cleared)
	}

	if _, err := os.Stat(base + "/mm_files/exp.mm"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("os.Stat(minimega script) error = %v, want no script", err)
	}

	if experimentNamed(t, "exp").Running() {
		t.Error("experiment is running, want it stopped")
	}
}

// Start checks the advanced settings of each VM again before it writes the minimega script, because a setting can
// reach the spec without the config check, from an app or an older store: it refuses a setting with a line break,
// writes no script, and the experiment stays stopped.
func TestStartRefusesAnUnsafeAdvancedSetting(t *testing.T) { //nolint:paralleltest // replaces package globals
	image := t.TempDir() + "/a.qc2"
	dct.WriteQcow2(t, image, dct.Qcow2{})

	base := storeDiskExperiment(t, image)
	fake := useStartMM(t, &startMM{readErr: errors.New("minimega got the script")})

	c, _ := store.NewConfig("experiment/exp")
	if err := store.Get(c); err != nil {
		t.Fatalf("store.Get(experiment exp) error = %v", err)
	}

	nodes, _ := c.Spec["topology"].(map[string]any)["nodes"].([]any)
	nodes[0].(map[string]any)["advanced"] = map[string]any{"memory": "1024\nshell touch /tmp/x"}

	if err := store.Update(c); err != nil {
		t.Fatalf("store.Update(experiment exp) error = %v", err)
	}

	err := Start(notes.Context(t.Context(), false), StartWithName("exp"))
	if !errors.Is(err, mm.ErrUnsafeArg) ||
		!strings.Contains(err.Error(), `generating minimega script: node a: advanced setting "memory": `) {
		t.Fatalf("Start error = %v, want %v naming node a and the memory setting", err, mm.ErrUnsafeArg)
	}

	if len(fake.cleared) != 0 {
		t.Errorf("Start cleared namespaces %q, want none", fake.cleared)
	}

	if _, err := os.Stat(base + "/mm_files/exp.mm"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("os.Stat(minimega script) error = %v, want no script", err)
	}

	if experimentNamed(t, "exp").Running() {
		t.Error("experiment is running, want it stopped")
	}
}

// A dry run starts an experiment with a broken disk and reports the problem as a warning, also for a VM the startup
// app marks do not boot because its first disk image is missing.
func TestStartDryRunWarnsOfBrokenDisks(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name  string
		setup func(t *testing.T, image string)
		want  func(image string) string // the start of the warning
		exact bool                      // whether it is the only warning, all of it
	}{
		{
			name: "a backing chain that loops",
			setup: func(t *testing.T, image string) {
				t.Helper()
				dct.WriteQcow2(t, image, dct.Qcow2{Backing: "a.qc2"})
			},
			want:  func(image string) string { return "VM a: disk " + image + ": backing chain loops back to " + image },
			exact: true,
		},
		{
			name:  "a missing image the startup app stops the VM for",
			setup: func(*testing.T, string) {},
			want:  func(image string) string { return "VM a: disk " + image + ": disk image " + image + " is missing" },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			image := t.TempDir() + "/a.qc2"
			tc.setup(t, image)

			storeDiskExperiment(t, image)
			useStartMM(t, &startMM{})

			ctx := notes.Context(t.Context(), false)

			if err := Start(ctx, StartWithName("exp"), StartWithDryRun(true)); err != nil {
				t.Fatalf("Start(dry run) error = %v, want none", err)
			}

			got := notes.Warnings(ctx, true)
			warnings := make([]string, 0, len(got))

			for _, w := range got {
				warnings = append(warnings, w.Error())
			}

			want := tc.want(image)

			if tc.exact {
				if diff := cmp.Diff([]string{want}, warnings); diff != "" {
					t.Errorf("Start(dry run) warnings mismatch (-want +got):\n%s", diff)
				}

				return
			}

			if !slices.ContainsFunc(warnings, func(w string) bool { return strings.HasPrefix(w, want) }) {
				t.Errorf("Start(dry run) warnings = %q, want one starting with %q", warnings, want)
			}
		})
	}
}

// Start refuses an experiment it cannot find or that is already running before it runs an app or tells minimega
// anything.
func TestStartRefusesBeforeTheApps(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name  string
		exp   string
		start string
		want  string
	}{
		{name: "an experiment not in the store", exp: "missing", want: "getting experiment missing from store"},
		{
			name: "a running experiment", exp: "exp", start: stopTestStart,
			want: "experiment already running (started at: " + stopTestStart + ")",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storetest.Use(t)
			storeExperiment(t, "exp", map[string]any{"startTime": tc.start})

			fake := useStartMM(t, &startMM{readErr: errors.New("minimega got the script")})

			err := Start(notes.Context(t.Context(), false), StartWithName(tc.exp))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Start(%s) error = %v, want one containing %q", tc.exp, err, tc.want)
			}

			if len(fake.cleared) != 0 {
				t.Errorf("Start(%s) cleared namespaces %q, want none", tc.exp, fake.cleared)
			}

			if got := experimentNamed(t, "exp").Status.StartTime(); got != tc.start {
				t.Errorf("stored start time after Start(%s) = %q, want %q", tc.exp, got, tc.start)
			}
		})
	}
}

// cleanupApp is a scenario app whose cleanup stage fails with err and counts its calls; its other stages do nothing.
type cleanupApp struct {
	name     string
	err      error
	cleanups *int
}

func (a *cleanupApp) Init(...app.Option) error                            { return nil }
func (a *cleanupApp) Name() string                                        { return a.name }
func (a *cleanupApp) Configure(context.Context, *types.Experiment) error  { return nil }
func (a *cleanupApp) PreStart(context.Context, *types.Experiment) error   { return nil }
func (a *cleanupApp) PostLaunch(context.Context, *types.Experiment) error { return nil }
func (a *cleanupApp) PostStart(context.Context, *types.Experiment) error  { return nil }
func (a *cleanupApp) Running(context.Context, *types.Experiment) error    { return nil }

func (a *cleanupApp) Cleanup(context.Context, *types.Experiment) error {
	*a.cleanups++

	return a.err
}

// registerCleanupApp registers a cleanupApp whose cleanup stage fails with err, and returns its name and its count of
// cleanup calls.
func registerCleanupApp(t *testing.T, err error) (string, *int) {
	t.Helper()

	// the registry keeps each name, so each run (-count) registers a new one
	name := "test-abort-cleanup-" + strings.ToLower(rand.Text())
	cleanups := new(int)

	if err := app.RegisterUserApp(name, func() app.App {
		return &cleanupApp{name: name, err: err, cleanups: cleanups}
	}); err != nil {
		t.Fatalf("app.RegisterUserApp(%s) error = %v", name, err)
	}

	return name, cleanups
}

// abortStart runs the apps' cleanup stage and adds a cleanup failure to the errors; it clears the namespace only once
// minimega has the experiment, and adds a failure to clear it.
func TestAbortStart(t *testing.T) { //nolint:paralleltest // replaces package globals
	failed := errors.New("applying apps to experiment: app failed")
	name, cleanups := registerCleanupApp(t, errors.New("cleanup failed"))
	cleanupErr := "cleaning up app experiments: applying user app " + name + " for action cleanup: cleanup failed"

	exp, err := types.DecodeExperimentFromConfig(store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Experiment",
		Metadata: store.ConfigMetadata{Name: "exp"},
		Spec: map[string]any{
			"experimentName": "exp",
			"scenario":       map[string]any{"apps": []any{map[string]any{"name": name}}},
		},
	})
	if err != nil {
		t.Fatalf("DecodeExperimentFromConfig(exp) error = %v", err)
	}

	tests := []struct {
		name        string
		launched    bool
		clearErr    error
		want        []string
		wantCleared []string
	}{
		{name: "before minimega has the experiment", want: []string{failed.Error(), cleanupErr}},
		{
			name: "after minimega has the experiment", launched: true,
			want: []string{failed.Error(), cleanupErr}, wantCleared: []string{"exp"},
		},
		{
			name: "a failure clearing the namespace", launched: true, clearErr: errors.New("namespace busy"),
			want:        []string{failed.Error(), cleanupErr, "killing experiment VMs: namespace busy"},
			wantCleared: []string{"exp"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			*cleanups = 0
			fake := useStartMM(t, &startMM{clearErr: tc.clearErr})

			got := errorTexts(abortStart(exp, false, tc.launched, failed))
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("abortStart errors mismatch (-want +got):\n%s", diff)
			}

			if *cleanups != 1 {
				t.Errorf("abortStart ran the cleanup stage %d times, want 1", *cleanups)
			}

			if diff := cmp.Diff(tc.wantCleared, fake.cleared, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("abortStart cleared namespaces mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
