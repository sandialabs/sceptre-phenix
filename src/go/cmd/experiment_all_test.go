package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/api/experiment"
	"phenix/api/experiment/startopts"
	"phenix/app/apptest"
	"phenix/store"
	"phenix/types"
	"phenix/util/mm/mmtest"
	"phenix/util/plog/plogtest"
	"phenix/util/polltest"
)

// startAllClaimed is the stored config of the stopped vmCmdExperiment named
// name that this process already starts, so another start of it is refused.
func startAllClaimed(t *testing.T, name string) store.Config {
	t.Helper()

	host, err := os.Hostname()
	if err != nil {
		t.Fatalf("os.Hostname() error = %v", err)
	}

	cfg := vmCmdExperiment(t, name, false)
	cfg.Status["starting"] = map[string]any{"since": "2026-01-02T03:04:05Z", "pid": os.Getpid(), "host": host}

	return cfg
}

// startAllRefused returns the names of the experiments whose start err says
// another process had claimed.
func startAllRefused(err error) []string {
	errs := []error{err}

	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		errs = joined.Unwrap()
	}

	var names []string

	for _, err := range errs {
		var starting *experiment.StartingError
		if errors.As(err, &starting) {
			names = append(names, starting.Name)
		}
	}

	return names
}

// phenix experiment start all starts every stopped experiment that it can,
// also after a start that fails, and returns the error of each failed start.
func TestExpCmdStartAllGoesOnAfterAFailure(t *testing.T) { //nolint:paralleltest // replaces the phenix store and minimega
	tests := []struct {
		name      string
		claimed   []string
		wantState map[string]string
	}{
		{
			name:      "the first start fails",
			claimed:   []string{"aaa"},
			wantState: map[string]string{"aaa": "stopped", "bbb": "dry-run", "ccc": "dry-run"},
		},
		{
			name:      "two starts fail",
			claimed:   []string{"aaa", "ccc"},
			wantState: map[string]string{"aaa": "stopped", "bbb": "dry-run", "ccc": "stopped"},
		},
		{
			name:      "every start fails",
			claimed:   []string{"aaa", "bbb", "ccc"},
			wantState: map[string]string{"aaa": "stopped", "bbb": "stopped", "ccc": "stopped"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var configs []store.Config

			for _, name := range []string{"aaa", "bbb", "ccc"} {
				if slices.Contains(tt.claimed, name) {
					configs = append(configs, startAllClaimed(t, name))
				} else {
					configs = append(configs, vmCmdExperiment(t, name, false))
				}
			}

			expCmdUseStore(t, configs...)
			mmtest.Use(t, vmCmdMinimega{}.handle)

			err := expCmdRun("start", "all", "--dry-run")

			got := startAllRefused(err)
			slices.Sort(got)

			if diff := cmp.Diff(tt.claimed, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("experiment start all error = %v, refused starts mismatch (-want +got):\n%s", err, diff)
			}

			for name, want := range tt.wantState {
				if got := expCmdState(t, name); got != want {
					t.Errorf("experiment start all left %s %s, want %s", name, got, want)
				}
			}
		})
	}
}

// phenix experiment start, stop and restart act on all the experiments at
// the same time: an app of each experiment waits for the same app of the
// others.
func TestExpCmdAllAtTheSameTime(t *testing.T) { //nolint:paralleltest // replaces the store, minimega and PATH
	const app = "meet-probe"

	names := []string{"aaa", "bbb", "ccc"}

	tests := []struct {
		name      string
		args      []string
		running   bool
		stage     string
		wantState string
	}{
		{name: "start", args: []string{"start", "all", "--dry-run"}, stage: "pre-start", wantState: "dry-run"},
		{name: "stop", args: []string{"stop", "all"}, running: true, stage: "cleanup", wantState: "stopped"},
		{
			name: "restart", args: []string{"restart", "all", "--dry-run"}, running: true, stage: "pre-start",
			wantState: "dry-run",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			met, late := apptest.Meet(t, app, tt.stage, len(names))

			configs := make([]store.Config, 0, len(names))

			for _, name := range names {
				cfg := vmCmdExperiment(t, name, tt.running)
				cfg.Spec["scenario"] = map[string]any{"apps": []any{map[string]any{"name": app}}}
				configs = append(configs, cfg)
			}

			expCmdUseStore(t, configs...)
			mmtest.Use(t, vmCmdMinimega{}.handle)

			if err := expCmdRun(tt.args...); err != nil {
				t.Errorf("experiment %q error = %v, want nil", tt.args, err)
			}

			for _, name := range names {
				if got := expCmdState(t, name); got != tt.wantState {
					t.Errorf("experiment %q left %s %s, want %s", tt.args, name, got, tt.wantState)
				}
			}

			if got := apptest.Files(t, met); got != len(names) {
				t.Errorf("experiment %q ran the %s stage of the app %d times, want %d", tt.args, tt.stage, got, len(names))
			}

			if got := apptest.Files(t, late); got != 0 {
				t.Errorf("experiment %q: the app of %d experiments waited 10s for the others, want none", tt.args, got)
			}
		})
	}
}

// phenix experiment start all and restart all log the notes of each start
// with the experiment, so the notes of starts at the same time can be told
// apart.
func TestExpCmdAllNotesNameTheirExperiment(t *testing.T) { //nolint:paralleltest // replaces the phenix store and minimega
	tests := []struct {
		name    string
		args    []string
		running bool
	}{
		{name: "start", args: []string{"start", "all", "--dry-run"}},
		{name: "restart", args: []string{"restart", "all", "--dry-run"}, running: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expCmdUseStore(t, vmCmdExperiment(t, "aaa", tt.running), vmCmdExperiment(t, "bbb", tt.running))
			mmtest.Use(t, vmCmdMinimega{}.handle)
			logs := plogtest.Capture(t)

			if err := expCmdRun(tt.args...); err != nil {
				t.Fatalf("experiment %q error = %v", tt.args, err)
			}

			// the startup app notes that the disk image of the VM web is missing
			records := logs.Records(t, func(record map[string]any) bool {
				msg, _ := record["msg"].(string)

				return strings.HasPrefix(msg, `node "web" will not boot`)
			})

			exps := make([]string, 0, len(records))
			for _, record := range records {
				exps = append(exps, fmt.Sprint(record["exp"]))
			}

			slices.Sort(exps)

			if diff := cmp.Diff([]string{"aaa", "bbb"}, exps); diff != "" {
				t.Errorf("experiment %q note experiments mismatch (-want +got):\n%s", tt.args, diff)
			}
		})
	}
}

// With --honor-run-periodically, start all and restart all return only once
// ctx is done and the apps that run on their schedule have stopped.
func TestExpCmdAllWaitForTheScheduledApps(t *testing.T) { //nolint:paralleltest // replaces the store, minimega and PATH
	var (
		names = []string{"aaa", "bbb"}
		yes   = true
		opts  = startopts.Options{DryRun: true, HonorRunPeriodically: &yes}
	)

	tests := []struct {
		name    string
		running bool
		run     func(ctx context.Context, experiments []types.Experiment) error
	}{
		{
			name: "start",
			run: func(ctx context.Context, experiments []types.Experiment) error {
				return startExperiments(ctx, experiments, opts)
			},
		},
		{
			name: "restart", running: true,
			run: func(ctx context.Context, experiments []types.Experiment) error {
				return restartExperiments(ctx, experiments, opts, nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ran := map[string]string{}
			configs := make([]store.Config, 0, len(names))

			for _, name := range names {
				// each run of the running stage of the app of name leaves a file in ran[name]
				ran[name], _ = apptest.Meet(t, "tick-"+name, "running", 1)

				cfg := vmCmdExperiment(t, name, tt.running)
				cfg.Spec["scenario"] = map[string]any{
					"apps": []any{map[string]any{"name": "tick-" + name, "runPeriodically": "50ms"}},
				}
				configs = append(configs, cfg)
			}

			expCmdUseStore(t, configs...)
			mmtest.Use(t, vmCmdMinimega{}.handle)

			experiments, err := experiment.List()
			if err != nil {
				t.Fatalf("experiment.List() error = %v", err)
			}

			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)

			type result struct{ err, ctxErr error }

			returned := make(chan result, 1)

			go func() {
				err := tt.run(ctx, experiments)
				returned <- result{err: err, ctxErr: ctx.Err()}
			}()

			// a scheduled run of an app comes after the start of its experiment ends
			for name, dir := range ran {
				polltest.Until(t, "the app of "+name+" runs on its schedule", func() bool { return apptest.Files(t, dir) > 0 })
			}

			cancel()

			var got result

			polltest.Within(t, tt.name+" all after ctx is done", func() { got = <-returned })

			if got.err != nil || !errors.Is(got.ctxErr, context.Canceled) {
				t.Errorf("%s all = %v, with ctx error %v at its return; want nil, after ctx is canceled",
					tt.name, got.err, got.ctxErr)
			}

			for _, name := range names {
				exp, err := experiment.Get(name)
				if err != nil {
					t.Fatalf("experiment.Get(%s) error = %v", name, err)
				}

				if f := exp.Status.AppFrequency()["tick-"+name]; f != "" {
					t.Errorf("after %s all the app of %s still runs every %s, want it stopped", tt.name, name, f)
				}
			}
		})
	}
}

// stillRunning ends the error of a stop that left the VMs of the experiment.
const stillRunning = " (it is still running: try again, or pass --force to mark it stopped anyway)"

// phenix experiment stop all and restart all act on every running experiment
// that they can, also after a stop that fails, and return the error of each
// experiment that failed. Each stop takes the flags of the command.
func TestExpCmdStopAndRestartAllGoOnAfterAFailure(t *testing.T) { //nolint:paralleltest // replaces the phenix store and minimega
	tests := []struct {
		name string
		args []string
		// fail names the experiments whose VMs minimega cannot kill
		fail      []string
		humanized string
		wantState map[string]string
	}{
		{
			name:      "stop",
			args:      []string{"stop", "all"},
			fail:      []string{"aaa"},
			humanized: "Problem encountered while stopping the aaa experiment" + stillRunning,
			wantState: map[string]string{"aaa": "running", "bbb": "stopped", "ccc": "stopped"},
		},
		{
			name:      "restart",
			args:      []string{"restart", "all", "--dry-run"},
			fail:      []string{"aaa"},
			humanized: "Unable to stop the aaa experiment" + stillRunning,
			wantState: map[string]string{"aaa": "running", "bbb": "dry-run", "ccc": "dry-run"},
		},
		{
			name:      "stop with force",
			args:      []string{"stop", "all", "--force"},
			fail:      []string{"aaa", "bbb", "ccc"},
			wantState: map[string]string{"aaa": "stopped", "bbb": "stopped", "ccc": "stopped"},
		},
		{
			name:      "restart with force",
			args:      []string{"restart", "all", "--force", "--dry-run"},
			fail:      []string{"aaa", "bbb", "ccc"},
			wantState: map[string]string{"aaa": "dry-run", "bbb": "dry-run", "ccc": "dry-run"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expCmdUseStore(t, vmCmdExperiment(t, "aaa", true), vmCmdExperiment(t, "bbb", true), vmCmdExperiment(t, "ccc", true))
			fail := map[string]string{}
			for _, name := range tt.fail {
				fail["clear namespace "+name] = "busy"
			}

			mmtest.Use(t, vmCmdMinimega{fail: fail}.handle)

			err := expCmdRun(tt.args...)

			failed := []error{err}

			var joined interface{ Unwrap() []error }
			if errors.As(err, &joined) {
				failed = joined.Unwrap()
			}

			switch {
			case tt.humanized == "":
				if err != nil {
					t.Errorf("experiment %q error = %v, want nil", tt.args, err)
				}
			case len(failed) != 1 || !vmCmdHumanized(failed[0], tt.humanized):
				t.Errorf("experiment %q error = %v, want one error %q", tt.args, err, tt.humanized)
			}

			for name, want := range tt.wantState {
				if got := expCmdState(t, name); got != want {
					t.Errorf("experiment %q left %s %s, want %s", tt.args, name, got, want)
				}
			}
		})
	}
}

// eachAtOnceError is the error of the call of eachAtOnce for the experiment
// that it names.
type eachAtOnceError string

func (e eachAtOnceError) Error() string { return "no " + string(e) }

// eachAtOnce takes the experiments in the order of their names, whatever
// order it gets them in: it sorts the list, and the errors of the calls come
// back in that order.
func TestEachAtOnceSortsByName(t *testing.T) {
	names := []string{"ccc", "aaa", "skipped", "bbb"}
	experiments := make([]types.Experiment, 0, len(names))

	for _, name := range names {
		experiments = append(experiments, *types.NewExperiment(store.ConfigMetadata{Name: name}))
	}

	skip := func(exp *types.Experiment) string {
		if exp.Metadata.Name == "skipped" {
			return "not doing skipped"
		}

		return ""
	}

	err := eachAtOnce(experiments, skip, "not done", func(exp *types.Experiment) error {
		return eachAtOnceError(exp.Metadata.Name)
	})

	var (
		joined interface{ Unwrap() []error }
		failed []string
	)

	if errors.As(err, &joined) {
		for _, err := range joined.Unwrap() {
			var named eachAtOnceError
			if errors.As(err, &named) {
				failed = append(failed, string(named))
			}
		}
	}

	if diff := cmp.Diff([]string{"aaa", "bbb", "ccc"}, failed); diff != "" {
		t.Errorf("eachAtOnce() error = %v, failed experiments mismatch (-want +got):\n%s", err, diff)
	}

	sorted := make([]string, 0, len(experiments))
	for _, exp := range experiments {
		sorted = append(sorted, exp.Metadata.Name)
	}

	if diff := cmp.Diff([]string{"aaa", "bbb", "ccc", "skipped"}, sorted); diff != "" {
		t.Errorf("eachAtOnce() left the experiments in another order (-want +got):\n%s", diff)
	}
}
