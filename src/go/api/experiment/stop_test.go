package experiment

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/app"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/util/mm/mmtest"
)

const stopTestStart = "2024-01-01T00:00:00Z"

// storeRunningExperiment stores experiment exp, started at stopTestStart, with no nodes or apps of its own.
func storeRunningExperiment(t *testing.T) {
	t.Helper()

	storetest.Use(t)
	storeExperiment(t, "exp", map[string]any{"startTime": stopTestStart})
}

// countStopHooks counts the stop hooks run while the test runs.
func countStopHooks(t *testing.T) *int {
	t.Helper()

	original := hooks["stop"]
	t.Cleanup(func() { hooks["stop"] = original })

	count := new(int)
	hooks["stop"] = []Hook{func(string, string) { *count++ }}

	return count
}

func TestStopKeepsTheExperimentRunningWhenItsVMsSurvive(t *testing.T) { //nolint:paralleltest // replaces package globals
	unreachable := errors.New("minimega unreachable")

	tests := []struct {
		name          string
		clearErr      error
		force         bool
		wantErr       []string // empty for none
		wantTeardown  bool     // whether the error wraps ErrTeardownFailed
		wantStartTime string
		wantHooks     int
	}{
		{
			name:      "stops an experiment whose VMs were killed",
			wantHooks: 1,
		},
		{
			name:          "keeps an experiment whose VMs could not be killed running",
			clearErr:      unreachable,
			wantErr:       []string{"killing experiment VMs: minimega unreachable"},
			wantTeardown:  true,
			wantStartTime: stopTestStart,
		},
		{
			name:      "marks the experiment stopped anyway when forced",
			clearErr:  unreachable,
			force:     true,
			wantHooks: 1,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			storeRunningExperiment(t)
			fake := useStartMM(t, &startMM{clearErr: test.clearErr})
			hooksRun := countStopHooks(t)

			err := Stop(t.Context(), "exp", StopWithKeepInjectionSnapshots(true), StopWithForce(test.force))

			var gotErr []string
			if err != nil {
				gotErr = errorTexts(err)
			}

			if diff := cmp.Diff(test.wantErr, gotErr, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Stop(force %t) errors mismatch (-want +got):\n%s", test.force, diff)
			}

			if got := errors.Is(err, ErrTeardownFailed); got != test.wantTeardown {
				t.Errorf("errors.Is(Stop(force %t), ErrTeardownFailed) = %t, want %t", test.force, got, test.wantTeardown)
			}

			if diff := cmp.Diff([]string{"exp"}, fake.cleared); diff != "" {
				t.Errorf("Stop(force %t) cleared namespaces mismatch (-want +got):\n%s", test.force, diff)
			}

			if got := experimentNamed(t, "exp").Status.StartTime(); got != test.wantStartTime {
				t.Errorf("stored start time after Stop(force %t) = %q, want %q", test.force, got, test.wantStartTime)
			}

			if *hooksRun != test.wantHooks {
				t.Errorf("Stop(force %t) ran %d stop hooks, want %d", test.force, *hooksRun, test.wantHooks)
			}
		})
	}
}

// Each clear of an experiment's namespace, which ends its VMs with their captures and recordings, makes phenix list the
// experiment's files again.
func TestClearedNamespaceRenewsTheFiles(t *testing.T) { //nolint:paralleltest // replaces package globals
	failed := errors.New("the start failed")

	for name, tt := range map[string]struct {
		end     func(ctx context.Context) error
		wantErr bool
	}{
		"stop": {end: func(ctx context.Context) error {
			return Stop(ctx, "exp", StopWithKeepInjectionSnapshots(true))
		}},
		"failed start": {wantErr: true, end: func(context.Context) error {
			return abortStart(experimentNamed(t, "exp"), false, true, failed)
		}},
		"failed start of a delayed VM": {wantErr: true, end: func(ctx context.Context) error {
			delays := map[string]time.Duration{"late": 0}

			return handleDelayedVMs(ctx, "exp", delays, nil, testC2Check, nil, ownedWhileStarting)
		}},
		"delete": {end: func(ctx context.Context) error { return clearDeletedNamespace(ctx, "exp") }},
	} {
		t.Run(name, func(t *testing.T) {
			storeRunningExperiment(t)

			InvalidateFiles("exp")
			t.Cleanup(func() { InvalidateFiles("exp") })

			received := useLaunchMM(t, launchReplies{"vm start late": {mmtest.Error("head", "boom")}})

			list := func() {
				if _, _, err := FilesObserved(t.Context(), "exp", ""); err != nil {
					t.Fatalf("FilesObserved(exp) error = %v", err)
				}
			}

			list()

			if err := tt.end(t.Context()); (err != nil) != tt.wantErr {
				t.Errorf("%s error = %v, want one: %t", name, err, tt.wantErr)
			}

			list()

			if got := mmtest.Count(received(), "clear namespace exp"); got != 1 {
				t.Errorf("a %s cleared namespace exp %d times, want once", name, got)
			}

			if got := mmtest.Count(received(), "file list exp/files/ recursive"); got != 2 {
				t.Errorf("a listing of the files before and after a %s asked minimega %d times, want 2", name, got)
			}
		})
	}
}

func TestStopCanBeRetriedAfterTheVMsSurvived(t *testing.T) { //nolint:paralleltest // replaces package globals
	storeRunningExperiment(t)
	fake := useStartMM(t, &startMM{clearErr: errors.New("minimega unreachable")})

	if err := Stop(t.Context(), "exp", StopWithKeepInjectionSnapshots(true)); !errors.Is(err, ErrTeardownFailed) {
		t.Fatalf("first Stop() error = %v, want it to wrap ErrTeardownFailed", err)
	}

	fake.clearErr = nil

	if err := Stop(t.Context(), "exp", StopWithKeepInjectionSnapshots(true)); err != nil {
		t.Fatalf("second Stop() once minimega answers error = %v, want nil", err)
	}

	if diff := cmp.Diff([]string{"exp", "exp"}, fake.cleared); diff != "" {
		t.Errorf("cleared namespaces mismatch (-want +got):\n%s", diff)
	}

	if experimentNamed(t, "exp").Running() {
		t.Error("experiment still running after the second Stop(), want it stopped")
	}
}

// Stop refuses an experiment it cannot find or that is not running, telling minimega nothing; a dry run stops
// without minimega; a store that cannot record the stop is reported after the VMs are killed.
func TestStopRefusesAndReports(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name        string
		exp         string
		start       string
		updateErr   error
		wantErr     string // part of the error, "" for none
		wantCleared []string
		wantHooks   int
		wantRunning bool
	}{
		{
			name: "an experiment not in the store", exp: "missing", start: stopTestStart,
			wantErr: "getting experiment missing from store", wantRunning: true,
		},
		{name: "a stopped experiment", exp: "exp", wantErr: "experiment isn't running"},
		{name: "a dry run", exp: "exp", start: stopTestStart + "-DRYRUN", wantHooks: 1},
		{
			name: "a store that cannot record the stop", exp: "exp", start: stopTestStart,
			updateErr: errors.New("store is read-only"), wantErr: "updating experiment config: store is read-only",
			wantCleared: []string{"exp"}, wantHooks: 1, wantRunning: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := useRecoverStore(t)
			storeExperiment(t, "exp", map[string]any{"startTime": tc.start})

			s.updateErr = tc.updateErr
			fake := useStartMM(t, &startMM{})
			hooksRun := countStopHooks(t)

			err := Stop(t.Context(), tc.exp, StopWithKeepInjectionSnapshots(true))

			switch {
			case tc.wantErr == "" && err != nil:
				t.Errorf("Stop(%s) error = %v, want nil", tc.exp, err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("Stop(%s) error = %v, want one containing %q", tc.exp, err, tc.wantErr)
			}

			if errors.Is(err, ErrTeardownFailed) {
				t.Errorf("Stop(%s) error = %v, want it not to wrap ErrTeardownFailed", tc.exp, err)
			}

			if diff := cmp.Diff(tc.wantCleared, fake.cleared, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Stop(%s) cleared namespaces mismatch (-want +got):\n%s", tc.exp, diff)
			}

			if *hooksRun != tc.wantHooks {
				t.Errorf("Stop(%s) ran %d stop hooks, want %d", tc.exp, *hooksRun, tc.wantHooks)
			}

			if got := experimentNamed(t, "exp").Running(); got != (tc.wantRunning && tc.start != "") {
				t.Errorf("stored experiment running after Stop(%s) = %t, want %t", tc.exp, got, tc.wantRunning && tc.start != "")
			}
		})
	}
}

// Stop refuses an experiment whose stored config does not decode, before it tells minimega anything.
func TestStopRefusesAConfigThatDoesNotDecode(t *testing.T) { //nolint:paralleltest // replaces package globals
	storetest.Use(t)

	broken := hookConfig("broken", map[string]any{"experimentName": "broken"}, map[string]any{"startTime": stopTestStart})
	broken.Version = "phenix.sandia.gov/v9"

	if err := store.Create(broken); err != nil {
		t.Fatalf("store.Create(experiment broken) error = %v", err)
	}

	fake := useStartMM(t, &startMM{})
	hooksRun := countStopHooks(t)

	err := Stop(t.Context(), "broken", StopWithKeepInjectionSnapshots(true))
	if err == nil || !strings.HasPrefix(err.Error(), "decoding experiment from config: ") {
		t.Errorf("Stop(broken) error = %v, want one that starts with %q", err, "decoding experiment from config: ")
	}

	if len(fake.cleared) != 0 {
		t.Errorf("Stop(broken) cleared namespaces %q, want none", fake.cleared)
	}

	if *hooksRun != 0 {
		t.Errorf("Stop(broken) ran %d stop hooks, want 0", *hooksRun)
	}
}

// Stop reports a scenario app whose cleanup stage fails, and still kills the VMs and marks the experiment stopped.
func TestStopReportsAFailedAppCleanup(t *testing.T) { //nolint:paralleltest // replaces package globals
	// the registry keeps each name, so each run (-count) registers a new one
	name := "test-stop-cleanup-" + strings.ToLower(rand.Text())
	cleanups := new(int)

	if err := app.RegisterUserApp(name, func() app.App {
		return &cleanupApp{name: name, err: errors.New("cleanup failed"), cleanups: cleanups}
	}); err != nil {
		t.Fatalf("app.RegisterUserApp(%s) error = %v", name, err)
	}

	storetest.Use(t)

	exp := hookConfig("exp", map[string]any{
		"experimentName": "exp", "baseDir": t.TempDir(),
		"scenario": map[string]any{"apps": []any{map[string]any{"name": name}}},
	}, map[string]any{"startTime": stopTestStart})

	if err := store.Create(exp); err != nil {
		t.Fatalf("store.Create(experiment exp) error = %v", err)
	}

	fake := useStartMM(t, &startMM{})
	hooksRun := countStopHooks(t)

	err := Stop(t.Context(), "exp", StopWithKeepInjectionSnapshots(true))

	var gotErr []string
	if err != nil {
		gotErr = errorTexts(err)
	}

	want := []string{"cleaning up app experiments: applying user app " + name + " for action cleanup: cleanup failed"}
	if diff := cmp.Diff(want, gotErr); diff != "" {
		t.Errorf("Stop(exp) errors mismatch (-want +got):\n%s", diff)
	}

	if errors.Is(err, ErrTeardownFailed) {
		t.Errorf("Stop(exp) error = %v, want it not to wrap ErrTeardownFailed", err)
	}

	if *cleanups != 1 {
		t.Errorf("Stop(exp) ran the cleanup stage of %s %d times, want 1", name, *cleanups)
	}

	if diff := cmp.Diff([]string{"exp"}, fake.cleared); diff != "" {
		t.Errorf("Stop(exp) cleared namespaces mismatch (-want +got):\n%s", diff)
	}

	if experimentNamed(t, "exp").Running() {
		t.Error("experiment running after Stop(exp), want it stopped")
	}

	if *hooksRun != 1 {
		t.Errorf("Stop(exp) ran %d stop hooks, want 1", *hooksRun)
	}
}

// cancelingCleanupApp is an app whose cleanup stage cancels the context of the stop and then finishes.
type cancelingCleanupApp struct {
	cleanupApp

	cancel context.CancelFunc
}

func (a *cancelingCleanupApp) Cleanup(ctx context.Context, exp *types.Experiment) error {
	a.cancel()

	return a.cleanupApp.Cleanup(ctx, exp)
}

// A context canceled after the last cleanup app finished does not stop Stop: it kills the VMs and marks the
// experiment stopped. TestCancelStopsTheUserApp covers a cancel while a cleanup app runs.
func TestStopFinishesWhenCanceledAfterTheCleanupApps(t *testing.T) { //nolint:paralleltest // replaces package globals
	// the registry keeps each name, so each run (-count) registers a new one
	name := "test-stop-canceled-" + strings.ToLower(rand.Text())
	cleanups := new(int)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	if err := app.RegisterUserApp(name, func() app.App {
		return &cancelingCleanupApp{cleanupApp: cleanupApp{name: name, cleanups: cleanups}, cancel: cancel}
	}); err != nil {
		t.Fatalf("app.RegisterUserApp(%s) error = %v", name, err)
	}

	storetest.Use(t)

	exp := hookConfig("exp", map[string]any{
		"experimentName": "exp", "baseDir": t.TempDir(),
		"scenario": map[string]any{"apps": []any{map[string]any{"name": name}}},
	}, map[string]any{"startTime": stopTestStart})

	if err := store.Create(exp); err != nil {
		t.Fatalf("store.Create(experiment exp) error = %v", err)
	}

	fake := useStartMM(t, &startMM{})

	if err := Stop(ctx, "exp", StopWithKeepInjectionSnapshots(true)); err != nil {
		t.Errorf("Stop(exp) error = %v, want nil", err)
	}

	if ctx.Err() == nil {
		t.Fatal("context not canceled after Stop(exp), want the cleanup app to cancel it")
	}

	if *cleanups != 1 {
		t.Errorf("Stop(exp) ran the cleanup stage of %s %d times, want 1", name, *cleanups)
	}

	if diff := cmp.Diff([]string{"exp"}, fake.cleared); diff != "" {
		t.Errorf("Stop(exp) cleared namespaces mismatch (-want +got):\n%s", diff)
	}

	if experimentNamed(t, "exp").Running() {
		t.Error("experiment running after Stop(exp), want it stopped")
	}
}

// TestStopRunsPreStopHooksWhileTheNamespaceExists checks that pre-stop hooks
// run before the stop clears the namespace, and stop hooks after: a minimega
// command a stop hook sent to the namespace would create it again.
func TestStopRunsPreStopHooksWhileTheNamespaceExists(t *testing.T) { //nolint:paralleltest // replaces package globals
	storeRunningExperiment(t)
	fake := useStartMM(t, &startMM{})

	var calls []string

	for _, stage := range []string{"pre-stop", "stop"} {
		original := hooks[stage]
		t.Cleanup(func() { hooks[stage] = original })

		hooks[stage] = []Hook{func(stage, name string) {
			calls = append(calls, fmt.Sprintf("%s %s, %d namespaces cleared", stage, name, len(fake.cleared)))
		}}
	}

	if err := Stop(t.Context(), "exp", StopWithKeepInjectionSnapshots(true)); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}

	want := []string{"pre-stop exp, 0 namespaces cleared", "stop exp, 1 namespaces cleared"}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("Stop() hooks mismatch (-want +got):\n%s", diff)
	}
}

// Stop refuses an experiment that another live process is starting, and leaves its start marker, instead of
// reporting it as not running: its start time is stored only when the start ends.
func TestStopRefusesAnExperimentThatIsStarting(t *testing.T) { //nolint:paralleltest // replaces package globals
	useMarkerShell(t, 4242)
	useRecoverStore(t)

	marker := ifaces.StartMarker{Since: time.Now().UTC().Format(time.RFC3339), PID: 4242, Host: thisHost(t)}
	storeExperiment(t, "exp", markerStatus(marker))

	fake := useStartMM(t, &startMM{})

	err := Stop(t.Context(), "exp")

	var starting *StartingError
	if !errors.As(err, &starting) || errors.Is(err, ErrStopNotRunning) {
		t.Fatalf("Stop(exp) error = %v, want a StartingError", err)
	}

	if len(fake.cleared) != 0 {
		t.Errorf("Stop(exp) cleared namespaces %q, want none", fake.cleared)
	}

	if diff := cmp.Diff(marker, experimentNamed(t, "exp").Status.Starting()); diff != "" {
		t.Errorf("stored start marker after a refused Stop mismatch (-want +got):\n%s", diff)
	}
}
