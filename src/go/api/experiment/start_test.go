package experiment

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/activeshadow/structs"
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

// Start refuses an experiment stored with a schedule that minimega would not take, also in a dry run, and names the
// VM. It writes no minimega script and clears no namespace.
func TestStartRefusesAnUnsafeSchedule(t *testing.T) { //nolint:paralleltest // replaces package globals
	for name, dryRun := range map[string]bool{"start": false, "dry run": true} {
		t.Run(name, func(t *testing.T) {
			app, cleanups := registerCleanupApp(t, nil)
			base := storeDiskExperiment(t, "a.qc2", app)
			fake := useStartMM(t, &startMM{readErr: errors.New("minimega got the script")})

			exp := experimentNamed(t, "exp")
			exp.Spec.SetSchedule(map[string]string{"a": "compute1\nvm start all"})

			if err := exp.WriteToStore(false); err != nil {
				t.Fatalf("WriteToStore() error = %v", err)
			}

			err := Start(notes.Context(t.Context(), false), StartWithName("exp"), StartWithDryRun(dryRun))
			if !errors.Is(err, mm.ErrUnsafeArg) || !strings.Contains(err.Error(), `schedule of node "a": host: `) {
				t.Errorf("Start error = %v, want %v naming the host of a", err, mm.ErrUnsafeArg)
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
		})
	}
}

// Start does not check a stored schedule that its minimega script does not hold: the VM is not in the topology, or it is
// external. The stored schedule stays.
func TestStartIgnoresTheScheduleOfAnAbsentVM(t *testing.T) { //nolint:paralleltest // replaces package globals
	storetest.Use(t)

	schedules := map[string]string{"a": "node1", "old vm": "node1", "gone": "node1 x", "out": "node1 x"}
	base := storeLaunchExperiment(t, map[string]any{"schedules": schedules},
		launchNode("a", launchImage(t), nil),
		map[string]any{"type": "VirtualMachine", "general": map[string]any{"hostname": "out"}, "external": true},
	)

	useDeletedFiles(t)
	useLaunchMM(t, defaultLaunchReplies())

	if err := Start(notes.Context(t.Context(), false), StartWithName("exp")); err != nil {
		t.Fatalf("Start(exp) error = %v", err)
	}

	script, err := os.ReadFile(base + "/mm_files/exp.mm")
	if err != nil {
		t.Fatalf("os.ReadFile(minimega script) error = %v", err)
	}

	if got := strings.Count(string(script), "vm config schedule "); got != 1 {
		t.Errorf("the minimega script schedules %d VMs, want 1:\n%s", got, script)
	}

	if diff := cmp.Diff(schedules, experimentNamed(t, "exp").Spec.Schedules()); diff != "" {
		t.Errorf("stored schedules after Start(exp) mismatch (-want +got):\n%s", diff)
	}
}

// specApp changes the spec at pre-start, as a user app that returns a changed experiment does.
type specApp struct {
	cleanupApp

	change func(*types.Experiment)
}

func (a *specApp) PreStart(_ context.Context, exp *types.Experiment) error {
	a.change(exp)

	return nil
}

// Start refuses a value that would leave its place in the minimega script, whether the store holds it or a pre-start
// app sets it: it writes no script and minimega gets nothing. The experiment can still be listed, and corrected.
func TestStartRefusesAValueThatLeavesTheScript(t *testing.T) { //nolint:paralleltest // replaces package globals
	const value = "virtio\nvm"

	name := "test-spec-" + strings.ToLower(rand.Text())
	if err := app.RegisterUserApp(name, func() app.App {
		return &specApp{
			cleanupApp: cleanupApp{name: name, cleanups: new(int)},
			change: func(exp *types.Experiment) {
				exp.Spec.Topology().FindNodeByName("a").AddAdvanced("vga", value)
			},
		}
	}); err != nil {
		t.Fatalf("app.RegisterUserApp(%s) error = %v", name, err)
	}

	for _, stored := range []bool{true, false} {
		t.Run(fmt.Sprintf("stored %t", stored), func(t *testing.T) {
			image := t.TempDir() + "/a.qc2"
			dct.WriteQcow2(t, image, dct.Qcow2{})

			var apps []string
			if !stored {
				apps = []string{name}
			}

			base := storeDiskExperiment(t, image, apps...)
			fake := useStartMM(t, &startMM{readErr: errors.New("minimega got the script")})

			if stored {
				exp := experimentNamed(t, "exp")
				exp.Spec.Topology().FindNodeByName("a").AddAdvanced("vga", value)

				if err := Save(SaveWithName("exp"), SaveWithSpec(exp.Spec)); err != nil {
					t.Fatalf("Save(exp) error = %v", err)
				}
			}

			err := Start(notes.Context(t.Context(), false), StartWithName("exp"))
			if !errors.Is(err, mm.ErrUnsafeArg) || !strings.Contains(err.Error(), `node a: advanced setting "vga"`) {
				t.Errorf("Start error = %v, want an ErrUnsafeArg that names the VM and the setting", err)
			}

			if len(fake.cleared) != 0 {
				t.Errorf("Start cleared namespaces %q, want none", fake.cleared)
			}

			if _, err := os.Stat(base + "/mm_files/exp.mm"); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("os.Stat(minimega script) error = %v, want no script", err)
			}

			exps, err := List()
			if err != nil || len(exps) != 1 {
				t.Fatalf("List() = %d experiments, error %v, want 1 and no error", len(exps), err)
			}

			exps[0].Spec.Topology().FindNodeByName("a").AddAdvanced("vga", "virtio")

			c := hookConfig("exp", structs.MapDefaultCase(exps[0].Spec, structs.CASESNAKE), nil)
			if err := experimentConfigHook(t.Context(), "update", c); err != nil {
				t.Errorf("experimentConfigHook(update, corrected) error = %v, want nil", err)
			}
		})
	}
}

// Start injects a copy with the permissions of the injection, and the host file keeps its mode.
func TestStartStagesInjections(t *testing.T) { //nolint:paralleltest // replaces package globals
	image := t.TempDir() + "/a.qc2"
	dct.WriteQcow2(t, image, dct.Qcow2{})

	base := storeDiskExperiment(t, image)
	useStartMM(t, &startMM{})

	src := t.TempDir() + "/run.sh"
	if err := os.WriteFile(src, []byte("run"), 0o600); err != nil {
		t.Fatal(err)
	}

	exp := experimentNamed(t, "exp")
	exp.Spec.Topology().FindNodeByName("a").AddInject(src, "/etc/run.sh", "0755", "")

	if err := Save(SaveWithName("exp"), SaveWithSpec(exp.Spec)); err != nil {
		t.Fatalf("Save(exp) error = %v", err)
	}

	err := Start(notes.Context(t.Context(), false), StartWithName("exp"), StartWithDryRun(true))
	if err != nil {
		t.Fatalf("Start(dry run) error = %v", err)
	}

	script, err := os.ReadFile(base + "/mm_files/exp.mm")
	if err != nil {
		t.Fatalf("os.ReadFile(minimega script) error = %v", err)
	}

	before, _, ok := strings.Cut(string(script), `":"/etc/run.sh"`)
	injected := before[strings.LastIndex(before, `"`)+1:]

	if !ok || !strings.HasPrefix(injected, base+"/mm_files/injects/exp/") {
		t.Fatalf("minimega script injects %q, want a copy in the base directory:\n%s", injected, script)
	}

	for path, want := range map[string]fs.FileMode{injected: 0o755, src: 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode() != want {
			t.Errorf("os.Stat(%s) = %v, error %v, want mode %o", path, info, err, want)
		}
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
