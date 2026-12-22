package experiment

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/app"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	ifaces "phenix/types/interfaces"
)

// triggerApp is a user app whose stages, except running, call stage.
type triggerApp struct {
	app.App

	name  string
	stage func(*types.Experiment) error
}

func (a *triggerApp) Init(...app.Option) error { return nil }
func (a *triggerApp) Name() string             { return a.name }

func (a *triggerApp) Configure(_ context.Context, exp *types.Experiment) error { return a.stage(exp) }
func (a *triggerApp) PreStart(_ context.Context, exp *types.Experiment) error  { return a.stage(exp) }
func (a *triggerApp) PostStart(_ context.Context, exp *types.Experiment) error { return a.stage(exp) }
func (a *triggerApp) Cleanup(_ context.Context, exp *types.Experiment) error   { return a.stage(exp) }

func (a *triggerApp) PostLaunch(_ context.Context, exp *types.Experiment) error { return a.stage(exp) }

// storeTriggerExperiment stores experiment exp with the given status and one app, a triggerApp that calls stage. It
// returns the name of the app.
func storeTriggerExperiment(t *testing.T, status map[string]any, stage func(*types.Experiment) error) string {
	t.Helper()

	// the registry keeps each name, so each run (-count) registers a new one
	name := "test-trigger-" + strings.ToLower(rand.Text())
	if err := app.RegisterUserApp(name, func() app.App { return &triggerApp{name: name, stage: stage} }); err != nil {
		t.Fatalf("app.RegisterUserApp(%s) error = %v", name, err)
	}

	storeValidExperiment(t, "exp", status, map[string]any{
		"scenario": map[string]any{"apps": []any{map[string]any{"name": name}}},
	})

	// the hooks of a config create or update store the defaults of the spec
	exp := experimentNamed(t, "exp")
	if err := errors.Join(exp.Spec.Init(), exp.WriteToStore(false)); err != nil {
		t.Fatalf("storing the defaults of experiment exp: %v", err)
	}

	return name
}

// changeExpStatus stores a change of the status of experiment exp, as another process does.
func changeExpStatus(change func(ifaces.ExperimentStatus)) func() error {
	return func() error {
		return updateStatus("exp", func(s ifaces.ExperimentStatus) bool {
			change(s)

			return true
		})
	}
}

// deployExp stores the deploy mode mode in the spec of experiment exp, as another process does.
func deployExp(mode string) error {
	c, _ := store.NewConfig("experiment/exp")
	if err := store.Get(c); err != nil {
		return err //nolint:wrapcheck // test helper
	}

	c.Spec["deployMode"] = mode

	return store.Update(c) //nolint:wrapcheck // test helper
}

// Trigger stores the changes of the stage and keeps what another process stores while the stage runs.
func TestTriggerKeepsAChangeDuringTheStage(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name   string
		status map[string]any
		change func() error
		kept   func(*types.Experiment) bool
	}{
		{
			name:   "a start marker",
			status: map[string]any{"startTime": ""},
			change: startExp,
			kept:   func(exp *types.Experiment) bool { return StartMarkerLive(exp.Status.Starting()) },
		},
		{
			name:   "a start time",
			status: map[string]any{"startTime": ""},
			change: setExpStarted,
			kept:   func(exp *types.Experiment) bool { return exp.Status.StartTime() == stopTestStart },
		},
		{
			name:   "a stop",
			status: map[string]any{"startTime": stopTestStart},
			change: changeExpStatus(func(s ifaces.ExperimentStatus) { s.SetStartTime("") }),
			kept:   func(exp *types.Experiment) bool { return exp.Status.StartTime() == "" },
		},
		{
			name:   "the status of another app",
			status: map[string]any{"startTime": stopTestStart, "apps": map[string]any{"other": map[string]any{"run": 1}}},
			change: changeExpStatus(func(s ifaces.ExperimentStatus) { s.SetAppStatus("other", map[string]any{"run": 2}) }),
			kept: func(exp *types.Experiment) bool {
				return cmp.Equal(map[string]any{"run": 2.0}, exp.Status.AppStatus()["other"])
			},
		},
		{
			name:   "the first running flag of another app",
			status: map[string]any{"startTime": stopTestStart},
			change: changeExpStatus(func(s ifaces.ExperimentStatus) { s.SetAppRunning("other", true) }),
			kept:   func(exp *types.Experiment) bool { return exp.Status.AppRunning()["other"] },
		},
		{
			name:   "an annotation",
			status: map[string]any{"startTime": ""},
			change: annotateExp,
			kept:   func(exp *types.Experiment) bool { return exp.Metadata.Annotations["changed"] == "yes" },
		},
	}

	for _, stage := range []app.Action{
		app.ActionConfigure, app.ActionPreStart, app.ActionPostLaunch, app.ActionPostStart, app.ActionCleanup,
	} {
		for _, tt := range tests {
			t.Run(string(stage)+" keeps "+tt.name, func(t *testing.T) {
				storetest.Use(t)
				useMarkerShell(t)

				var name string

				name = storeTriggerExperiment(t, tt.status, func(exp *types.Experiment) error {
					exp.Spec.SetBaseDir("/data/exp")
					exp.Status.SetAppStatus(name, map[string]any{"ran": true})

					return tt.change()
				})

				if err := Trigger(t.Context(), "exp", stage, name); err != nil {
					t.Fatalf("Trigger(exp, %s) error = %v", stage, err)
				}

				exp := experimentNamed(t, "exp")
				if !tt.kept(exp) {
					t.Errorf("experiment exp after Trigger = %+v with annotations %v, want it to keep %s",
						exp.Status, exp.Metadata.Annotations, tt.name)
				}

				if got := exp.Spec.BaseDir(); got != "/data/exp" {
					t.Errorf("stored base directory after Trigger = %q, want the one of the stage", got)
				}

				if diff := cmp.Diff(map[string]any{"ran": true}, exp.Status.AppStatus()[name]); diff != "" {
					t.Errorf("stored status of the triggered app mismatch (-want +got):\n%s", diff)
				}

				wantCleanup := stage != app.ActionCleanup
				if exp.Status.AppRunning()[name] || exp.Status.AppCleanup()[name] != wantCleanup {
					t.Errorf("stored running and cleanup flags of the triggered app = %t, %t, want false, %t",
						exp.Status.AppRunning()[name], exp.Status.AppCleanup()[name], wantCleanup)
				}
			})
		}
	}
}

// Trigger does not replace a spec that another process changed while the stage changed it too: it reports the
// conflict, and stores the status of the app. The same change by both is no conflict.
func TestTriggerWhenTheSpecChangesDuringTheStage(t *testing.T) { //nolint:paralleltest // replaces package globals
	for _, tt := range []struct {
		name, theirs string
		want         error
	}{
		{name: "another change", theirs: "no-headnode", want: store.ErrConflict},
		{name: "the same change", theirs: "only-headnode"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			storetest.Use(t)

			var name string

			name = storeTriggerExperiment(t, map[string]any{"startTime": ""}, func(exp *types.Experiment) error {
				exp.Spec.SetDeployMode("only-headnode")
				exp.Status.SetAppStatus(name, map[string]any{"ran": true})

				return deployExp(tt.theirs)
			})

			if err := Trigger(t.Context(), "exp", app.ActionConfigure, name); !errors.Is(err, tt.want) {
				t.Errorf("Trigger(exp, configure) error = %v, want %v", err, tt.want)
			}

			exp := experimentNamed(t, "exp")
			if got := exp.Spec.DeployMode(); got != tt.theirs {
				t.Errorf("stored deploy mode after Trigger = %q, want %q of the other process", got, tt.theirs)
			}

			if diff := cmp.Diff(map[string]any{"ran": true}, exp.Status.AppStatus()[name]); diff != "" {
				t.Errorf("stored status of the triggered app mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A stage that changes nothing leaves the experiment as another process stored it, except for the flags of the app. An
// external app returns the spec as JSON also when it did not change it.
func TestTriggerOfAStageThatChangesNothing(t *testing.T) { //nolint:paralleltest // replaces package globals
	storetest.Use(t)

	var want *types.Experiment

	name := storeTriggerExperiment(t, map[string]any{"startTime": ""}, func(exp *types.Experiment) error {
		body, err := json.Marshal(exp)
		if err != nil {
			return err //nolint:wrapcheck // test double
		}

		result := types.NewExperiment(exp.Metadata)
		if err := json.Unmarshal(body, result); err != nil {
			return err //nolint:wrapcheck // test double
		}

		exp.SetSpec(result.Spec)

		err = errors.Join(deployExp("no-headnode"), setExpStarted(), annotateExp())
		want = experimentNamed(t, "exp")

		return err
	})

	// {} becomes null in the JSON of an external app
	c, _ := store.NewConfig("experiment/exp")
	if err := store.Get(c); err != nil {
		t.Fatalf("store.Get(experiment exp) error = %v", err)
	}

	c.Spec["scenario"] = map[string]any{"apps": []any{map[string]any{"name": name, "metadata": map[string]any{}}}}

	if err := store.Update(c); err != nil {
		t.Fatalf("store.Update(experiment exp) error = %v", err)
	}

	if err := Trigger(t.Context(), "exp", app.ActionConfigure, name); err != nil {
		t.Fatalf("Trigger(exp, configure) error = %v", err)
	}

	want.Status.SetAppRunning(name, false)
	want.Status.SetAppCleanup(name, true)

	got := experimentNamed(t, "exp")
	got.Metadata.Updated, got.Metadata.Revision = want.Metadata.Updated, want.Metadata.Revision

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("experiment exp after Trigger mismatch (-want +got):\n%s", diff)
	}
}

// A triggered cleanup stores the changes and the cleared cleanup of each app that cleaned up, also when a later app
// fails, and keeps a start that another process stores during the stage.
func TestTriggerCleanupWhenALaterAppFails(t *testing.T) { //nolint:paralleltest // replaces package globals
	storetest.Use(t)

	names := []string{"test-cleanup-" + strings.ToLower(rand.Text()), "test-cleanup-" + strings.ToLower(rand.Text())}
	errStage := errors.New("stage failed")

	for i, stage := range []func(*types.Experiment) error{
		func(exp *types.Experiment) error {
			exp.Spec.SetBaseDir("/data/exp")

			return nil
		},
		func(*types.Experiment) error { return errors.Join(setExpStarted(), errStage) },
	} {
		if err := app.RegisterUserApp(names[i], func() app.App { return &triggerApp{name: names[i], stage: stage} }); err != nil {
			t.Fatalf("app.RegisterUserApp(%s) error = %v", names[i], err)
		}
	}

	storeValidExperiment(t, "exp",
		map[string]any{"appCleanupStagePending": map[string]any{names[0]: true, names[1]: true}},
		map[string]any{"scenario": map[string]any{"apps": []any{
			map[string]any{"name": names[0]}, map[string]any{"name": names[1]},
		}}})

	if err := Trigger(t.Context(), "exp", app.ActionCleanup, names...); !errors.Is(err, errStage) {
		t.Fatalf("Trigger(exp, cleanup) error = %v, want %v", err, errStage)
	}

	exp := experimentNamed(t, "exp")

	want := map[string]bool{names[1]: true}
	if diff := cmp.Diff(want, exp.Status.AppCleanup()); diff != "" {
		t.Errorf("stored cleanup after Trigger mismatch (-want +got):\n%s", diff)
	}

	if got := exp.Status.StartTime(); got != stopTestStart {
		t.Errorf("stored start time after Trigger = %q, want %q of the other process", got, stopTestStart)
	}

	if got := exp.Spec.BaseDir(); got != "/data/exp" {
		t.Errorf("stored base directory after Trigger = %q, want the one of the app that cleaned up", got)
	}
}
