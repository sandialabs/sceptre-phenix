package app_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/activeshadow/structs"
	"github.com/google/go-cmp/cmp"

	"phenix/app"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	v2 "phenix/types/version/v2"
	"phenix/util/notes"
	"phenix/util/plog/plogtest"
)

// runningWait is how long a test waits for a periodic run before it fails.
const runningWait = 30 * time.Second

// funcApp is a user app whose running stage calls running.
type funcApp struct {
	stubApp

	running func(context.Context, *types.Experiment) error
}

func (a *funcApp) Running(ctx context.Context, exp *types.Experiment) error {
	return a.running(ctx, exp)
}

// registerFuncApp registers user app name, whose running stage calls running,
// until the test ends.
func registerFuncApp(t *testing.T, name string, running func(context.Context, *types.Experiment) error) {
	t.Helper()

	err := registerUserApp(t, name, func() app.App {
		return &funcApp{stubApp: stubApp{name: name}, running: running}
	})
	if err != nil {
		t.Fatalf("RegisterUserApp(%s) error = %v", name, err)
	}
}

// runningStoredExperiment stores a started experiment named running-test with
// the given scenario apps, and returns it as read back from the store.
func runningStoredExperiment(t *testing.T, apps ...map[string]any) *types.Experiment {
	t.Helper()

	err := store.Create(&store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Experiment",
		Metadata: store.ConfigMetadata{Name: "running-test"},
		Spec: map[string]any{
			"experimentName": "running-test",
			"scenario":       map[string]any{"apps": apps},
		},
		Status: map[string]any{"startTime": "2024-01-01T00:00:00Z"},
	})
	if err != nil {
		t.Fatalf("store.Create(running-test) error = %v", err)
	}

	return runningStored(t)
}

// runningStored returns experiment running-test as the store holds it.
func runningStored(t *testing.T) *types.Experiment {
	t.Helper()

	exp := types.NewExperiment(store.ConfigMetadata{Name: "running-test"})
	if err := exp.Reload(); err != nil {
		t.Fatalf("Reload() of running-test error = %v", err)
	}

	return exp
}

// runningSetFlag sets the running flag of app in the stored status, as another
// run of app does.
func runningSetFlag(t *testing.T, app string, running bool) {
	t.Helper()

	err := runningStored(t).UpdateStatus(func(s ifaces.ExperimentStatus) { s.SetAppRunning(app, running) })
	if err != nil {
		t.Fatalf("UpdateStatus(%s running %t) error = %v", app, running, err)
	}
}

// The running stage skips an app whose running flag another run set in the
// store, though the caller's copy of the experiment is older, and leaves the
// flag to that run.
func TestApplyAppsRunningStageSkipsAStoredRun(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	var ran bool

	registerFuncApp(t, "test-held", func(context.Context, *types.Experiment) error {
		ran = true

		return nil
	})

	exp := runningStoredExperiment(t, map[string]any{"name": "test-held"})
	runningSetFlag(t, "test-held", true)

	ctx := notes.Context(context.Background(), false)

	if err := app.ApplyApps(ctx, exp, app.Stage(app.ActionRunning), app.FilterApp("test-held")); err != nil {
		t.Fatalf("ApplyApps(running) error = %v", err)
	}

	if ran {
		t.Error("ApplyApps(running) ran the app that another run had flagged as running")
	}

	if !runningStored(t).Status.AppRunning()["test-held"] {
		t.Error("ApplyApps(running) cleared the running flag of the other run")
	}

	want := []string{"app test-held is currently already executing its running stage -- skipping"}
	if diff := cmp.Diff(want, notes.Info(ctx, true)); diff != "" {
		t.Errorf("ApplyApps(running) info notes mismatch (-want +got):\n%s", diff)
	}
}

// claimRaceStore sets the running flag of app in the stored status just before the first update reaches the store, as
// another process that runs app does. It writes to the store below: UpdateStatus holds its lock during the update.
type claimRaceStore struct {
	store.Store

	app     string
	claimed bool
}

func (s *claimRaceStore) Update(c *store.Config) error {
	if s.claimed {
		return s.Store.Update(c) //nolint:wrapcheck // test double
	}

	s.claimed = true

	other, _ := store.NewConfig(c.FullName())
	if err := s.Get(other); err != nil {
		return err //nolint:wrapcheck // test double
	}

	exp, err := types.DecodeExperimentFromConfig(*other)
	if err != nil {
		return err //nolint:wrapcheck // test double
	}

	exp.Status.SetAppRunning(s.app, true)
	other.Status = structs.MapDefaultCase(exp.Status, structs.CASESNAKE)

	return errors.Join(s.Store.Update(other), s.Store.Update(c))
}

// The running stage skips an app that another process flags between the read and the write of the claim, and leaves the
// flag to that process.
func TestApplyAppsRunningStageRacesAnotherClaim(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	const name = "test-claim-race"

	race := &claimRaceStore{Store: storetest.NewBolt(t), app: name}
	storetest.Use(t, race)

	var ran bool

	registerFuncApp(t, name, func(context.Context, *types.Experiment) error {
		ran = true

		return nil
	})

	exp := runningStoredExperiment(t, map[string]any{"name": name})
	ctx := notes.Context(context.Background(), false)

	if err := app.ApplyApps(ctx, exp, app.Stage(app.ActionRunning), app.FilterApp(name)); err != nil {
		t.Fatalf("ApplyApps(running) error = %v", err)
	}

	if !race.claimed {
		t.Fatal("ApplyApps(running) did not write to the store")
	}

	if ran {
		t.Error("ApplyApps(running) ran the app that another process claimed first")
	}

	if !runningStored(t).Status.AppRunning()[name] {
		t.Error("ApplyApps(running) cleared the running flag of the other process")
	}
}

// An app that reports its running stage already in progress does not have its
// running flag cleared: the flag belongs to the run in progress.
func TestApplyAppsRunningStageKeepsTheFlagOfARunInProgress(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	registerFuncApp(t, "test-busy", func(context.Context, *types.Experiment) error {
		return fmt.Errorf("checks of running-test: %w", app.ErrAlreadyRunning)
	})

	exp := runningStoredExperiment(t, map[string]any{"name": "test-busy"})
	ctx := notes.Context(context.Background(), false)

	if err := app.ApplyApps(ctx, exp, app.Stage(app.ActionRunning), app.FilterApp("test-busy")); err != nil {
		t.Fatalf("ApplyApps(running) of an app already in progress error = %v, want nil", err)
	}

	if !runningStored(t).Status.AppRunning()["test-busy"] {
		t.Error("ApplyApps(running) cleared the running flag of the run in progress")
	}

	want := []string{"app test-busy is currently already executing its running stage -- skipping"}
	if diff := cmp.Diff(want, notes.Info(ctx, true)); diff != "" {
		t.Errorf("ApplyApps(running) info notes mismatch (-want +got):\n%s", diff)
	}
}

// The running stage sets the stored running flag while the app runs and clears
// it after, and keeps what other writers stored in the meantime.
func TestApplyAppsRunningStageFlagsTheRun(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	var flagged bool

	registerFuncApp(t, "test-flagged", func(_ context.Context, exp *types.Experiment) error {
		flagged = runningStored(t).Status.AppRunning()["test-flagged"]

		return exp.UpdateAppStatus("test-flagged", func(status map[string]any) { status["ran"] = true })
	})

	exp := runningStoredExperiment(t, map[string]any{"name": "test-flagged"})

	other := runningStored(t)
	other.Status.SetAppStatus("other", map[string]any{"kept": true})

	if err := other.WriteToStore(true); err != nil {
		t.Fatalf("WriteToStore(true) error = %v", err)
	}

	if err := app.ApplyApps(context.Background(), exp, app.Stage(app.ActionRunning), app.FilterApp("test-flagged")); err != nil {
		t.Fatalf("ApplyApps(running) error = %v", err)
	}

	if !flagged {
		t.Error("running flag in the store while the app ran = false, want true")
	}

	stored := runningStored(t)

	if stored.Status.AppRunning()["test-flagged"] {
		t.Error("running flag in the store after the run = true, want false")
	}

	got := map[string]any{}

	for _, name := range []string{"other", "test-flagged"} {
		var status map[string]any

		_ = stored.Status.ParseAppStatus(name, &status)
		got[name] = status
	}

	want := map[string]any{"other": map[string]any{"kept": true}, "test-flagged": map[string]any{"ran": true}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("stored app status after the run mismatch (-want +got):\n%s", diff)
	}
}

// overlayStore is a store that, while held, answers each Get with the running
// flag of app set, as when a manual trigger of app runs. It counts the Gets.
type overlayStore struct {
	store.Store

	app string

	mu      sync.Mutex
	held    bool
	gets    int
	waiters map[int][]chan struct{}
}

func (s *overlayStore) Get(c *store.Config) error {
	err := s.Store.Get(c)

	s.mu.Lock()
	defer s.mu.Unlock()

	if err == nil && s.held {
		running, _ := c.Status["appRunningStageStatus"].(map[string]any)
		running = maps.Clone(running)

		if running == nil {
			running = map[string]any{}
		}

		running[s.app] = true
		c.Status["appRunningStageStatus"] = running
	}

	s.gets++

	for _, ch := range s.waiters[s.gets] {
		close(ch)
	}

	delete(s.waiters, s.gets)

	return err //nolint:wrapcheck // test double
}

// hold starts or ends the manual trigger.
func (s *overlayStore) hold(held bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.held = held
}

// isHeld tells if the manual trigger runs.
func (s *overlayStore) isHeld() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.held
}

// afterGets returns a channel that closes once n more Gets have been answered.
func (s *overlayStore) afterGets(n int) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()

	ch := make(chan struct{})

	if s.waiters == nil {
		s.waiters = map[int][]chan struct{}{}
	}

	s.waiters[s.gets+n] = append(s.waiters[s.gets+n], ch)

	return ch
}

// waitFor fails the test unless ch closes within runningWait.
func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(runningWait):
		t.Fatalf("waited %v for %s", runningWait, what)
	}
}

// startPeriodic runs the periodic apps of exp until the test ends, and stops
// them when the returned function is called.
func startPeriodic(t *testing.T, exp *types.Experiment) func() {
	t.Helper()

	var (
		wg          sync.WaitGroup
		ctx, cancel = context.WithCancel(context.Background())
		stopped     = make(chan struct{})
	)

	app.PeriodicallyRunApps(ctx, &wg, exp)

	stop := sync.OnceFunc(func() {
		cancel()

		go func() {
			wg.Wait()
			close(stopped)
		}()

		waitFor(t, stopped, "the periodic workers to stop")
	})

	t.Cleanup(stop)

	return stop
}

// A periodic tick that finds the app run by a manual trigger, which the store
// knows of but the worker's copy does not, is skipped, and the next ticks
// still come: the app runs again once the manual run ends.
func TestPeriodicallyRunAppsSkipsATickAndRunsAgain(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	st := &overlayStore{Store: storetest.NewBolt(t), app: "test-periodic"}
	storetest.Use(t, st)

	var (
		mu        sync.Mutex
		runs      int
		overlap   bool
		ranAgain  = make(chan struct{})
		firstDone = make(chan struct{})
	)

	registerFuncApp(t, "test-periodic", func(context.Context, *types.Experiment) error {
		mu.Lock()
		defer mu.Unlock()

		runs++

		switch {
		case st.isHeld():
			overlap = true
		case runs == 1:
			// a manual trigger starts as this run ends
			st.hold(true)
			close(firstDone)
		case runs == 2:
			close(ranAgain)
		}

		return nil
	})

	exp := runningStoredExperiment(t, map[string]any{"name": "test-periodic", "runPeriodically": "1ms"})
	stop := startPeriodic(t, exp)

	waitFor(t, firstDone, "the first periodic run")

	// The release of the first run, then two ticks: the second tick shows that
	// the skipped tick re-armed the timer.
	waitFor(t, st.afterGets(3), "two periodic ticks during the manual run")

	st.hold(false)
	runningSetFlag(t, "test-periodic", false)

	waitFor(t, ranAgain, "a periodic run after the manual run")
	stop()

	mu.Lock()
	defer mu.Unlock()

	if overlap {
		t.Error("PeriodicallyRunApps() ran the app while a manual trigger ran it")
	}
}

// A periodic run that the app refuses as already in progress leaves the
// running flag to the run in progress, and the next ticks still come.
func TestPeriodicallyRunAppsSkipsARunInProgress(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	st := &overlayStore{Store: storetest.NewBolt(t), app: "test-periodic"}
	storetest.Use(t, st)

	var (
		mu          sync.Mutex
		runs        int
		released    bool
		early       bool
		refused     = make(chan struct{})
		ranAgain    = make(chan struct{})
		flagRefused bool
	)

	registerFuncApp(t, "test-periodic", func(context.Context, *types.Experiment) error {
		mu.Lock()
		defer mu.Unlock()

		runs++

		if runs == 1 {
			close(refused)

			return fmt.Errorf("checks: %w", app.ErrAlreadyRunning)
		}

		if !released {
			early = true
		}

		if runs == 2 {
			close(ranAgain)
		}

		return nil
	})

	exp := runningStoredExperiment(t, map[string]any{"name": "test-periodic", "runPeriodically": "1ms"})
	stop := startPeriodic(t, exp)

	waitFor(t, refused, "the refused periodic run")
	waitFor(t, st.afterGets(2), "two periodic ticks after the refused run")

	mu.Lock()
	flagRefused = runningStored(t).Status.AppRunning()["test-periodic"]
	released = true
	mu.Unlock()

	runningSetFlag(t, "test-periodic", false)

	waitFor(t, ranAgain, "a periodic run after the run in progress")
	stop()

	mu.Lock()
	defer mu.Unlock()

	if !flagRefused {
		t.Error("running flag after a refused periodic run = false, want the flag of the run in progress kept")
	}

	if early {
		t.Error("PeriodicallyRunApps() ran the app again before the run in progress ended")
	}
}

// Each periodic worker runs the app with its own copy of the experiment, and a
// stopped worker clears the frequency and running flag of its app.
func TestPeriodicallyRunAppsGivesEachWorkerItsOwnCopy(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	var (
		mu     sync.Mutex
		copies = map[string]*types.Experiment{}
		done   = map[string]chan struct{}{"test-a": make(chan struct{}), "test-b": make(chan struct{})}
	)

	for name := range done {
		registerFuncApp(t, name, func(_ context.Context, exp *types.Experiment) error {
			mu.Lock()
			defer mu.Unlock()

			if _, ok := copies[name]; !ok {
				copies[name] = exp
				close(done[name])
			}

			return nil
		})
	}

	exp := runningStoredExperiment(t,
		map[string]any{"name": "test-a", "runPeriodically": "1ms"},
		map[string]any{"name": "test-b", "runPeriodically": "1ms"},
	)
	stop := startPeriodic(t, exp)

	for name, ch := range done {
		waitFor(t, ch, "a periodic run of "+name)
	}

	stop()

	mu.Lock()
	defer mu.Unlock()

	if copies["test-a"] == copies["test-b"] || copies["test-a"] == exp || copies["test-b"] == exp {
		t.Errorf("PeriodicallyRunApps() experiments of test-a, test-b and the caller = %p, %p, %p; want three copies",
			copies["test-a"], copies["test-b"], exp)
	}

	stored := runningStored(t)

	for name := range done {
		if f, r := stored.Status.AppFrequency()[name], stored.Status.AppRunning()[name]; f != "" || r {
			t.Errorf("stored frequency, running of %s after the stop = %q, %t; want empty, false", name, f, r)
		}
	}
}

// initApp is a user app that calls init on each Init and running on each run.
type initApp struct {
	funcApp

	init func(app.Options)
}

func (a *initApp) Init(opts ...app.Option) error {
	a.init(app.NewOptions(opts...))

	return nil
}

// A periodic worker runs the app of an experiment started as a dry run as a
// dry run.
func TestPeriodicallyRunAppsPassesTheDryRun(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	for _, tc := range []struct {
		startTime string
		want      bool
	}{
		{startTime: "2024-01-01T00:00:00Z", want: false},
		{startTime: "2024-01-01T00:00:00Z-DRYRUN", want: true},
	} {
		t.Run(tc.startTime, func(t *testing.T) {
			storetest.UseBolt(t)

			var (
				mu      sync.Mutex
				dryRuns []bool
				ran     = make(chan struct{})
				once    sync.Once
			)

			err := registerUserApp(t, "test-dry-run", func() app.App {
				return &initApp{
					funcApp: funcApp{
						stubApp: stubApp{name: "test-dry-run"},
						running: func(context.Context, *types.Experiment) error {
							once.Do(func() { close(ran) })

							return nil
						},
					},
					init: func(o app.Options) {
						mu.Lock()
						defer mu.Unlock()

						dryRuns = append(dryRuns, o.DryRun)
					},
				}
			})
			if err != nil {
				t.Fatalf("RegisterUserApp(test-dry-run) error = %v", err)
			}

			err = store.Create(&store.Config{
				Version:  "phenix.sandia.gov/v1",
				Kind:     "Experiment",
				Metadata: store.ConfigMetadata{Name: "running-test"},
				Spec: map[string]any{
					"experimentName": "running-test",
					"scenario": map[string]any{"apps": []map[string]any{
						{"name": "test-dry-run", "runPeriodically": "1ms"},
					}},
				},
				Status: map[string]any{"startTime": tc.startTime},
			})
			if err != nil {
				t.Fatalf("store.Create(running-test) error = %v", err)
			}

			stop := startPeriodic(t, runningStored(t))

			waitFor(t, ran, "a periodic run of test-dry-run")
			stop()

			mu.Lock()
			defer mu.Unlock()

			if len(dryRuns) == 0 {
				t.Error("PeriodicallyRunApps() ran test-dry-run without an Init")
			}

			for _, got := range dryRuns {
				if got != tc.want {
					t.Errorf("PeriodicallyRunApps() ran test-dry-run with dry run %t, want %t", got, tc.want)

					break
				}
			}
		})
	}
}

// A periodic worker whose store fails logs each failed write and keeps the
// running flag in its own copy, so the app still runs on each tick.
func TestPeriodicallyRunAppsWithoutTheStore(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	logs := plogtest.Capture(t)

	var (
		mu    sync.Mutex
		runs  int
		twice = make(chan struct{})
	)

	registerFuncApp(t, "test-unstored", func(_ context.Context, exp *types.Experiment) error {
		mu.Lock()
		defer mu.Unlock()

		if !exp.Status.AppRunning()["test-unstored"] {
			t.Error("running flag in the worker's copy while the app runs = false, want true")
		}

		if runs++; runs == 2 {
			close(twice)
		}

		return nil
	})

	exp := types.NewExperiment(store.ConfigMetadata{Name: "unstored"})
	exp.Spec.SetScenario(&v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{{NameF: "test-unstored", RunPeriodicallyF: "1ms"}}})

	stop := startPeriodic(t, exp)

	waitFor(t, twice, "two periodic runs without the store")
	stop()

	if got := logs.Records(t, plogtest.Message("[✗] error updating store with experiment")); len(got) < 4 {
		t.Errorf("logged %d store errors for the start, two runs and the stop, want 4 or more", len(got))
	}
}

// A progress report of a periodic run goes out as a publication with the state progress and the stage running.
func TestPeriodicallyRunAppsPublishesProgress(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	var (
		once     sync.Once
		reported = make(chan struct{})
		report   = app.RunProgress{Operation: "soh", Percent: 0.25, Phase: "reachability", Total: 4}
	)

	registerFuncApp(t, "test-periodic-progress", func(ctx context.Context, _ *types.Experiment) error {
		app.ContextProgress(ctx)(report)
		once.Do(func() { close(reported) })

		return nil
	})

	exp := runningStoredExperiment(t, map[string]any{"name": "test-periodic-progress", "runPeriodically": "1ms"})

	got := collectTriggers(t, "running-test", func() {
		stop := startPeriodic(t, exp)

		waitFor(t, reported, "a periodic progress report")
		stop()
	})

	var progress []app.TriggerPublication

	for _, p := range got {
		if p.State == "progress" {
			progress = append(progress, p)
		}
	}

	if len(progress) == 0 {
		t.Fatalf("PeriodicallyRunApps() publications = %+v, want one with the state progress", got)
	}

	want := app.TriggerPublication{
		Experiment: "running-test", App: "test-periodic-progress", Stage: "running", State: "progress", Progress: &report,
	}
	if diff := cmp.Diff(want, progress[0]); diff != "" {
		t.Errorf("PeriodicallyRunApps() progress publication mismatch (-want +got):\n%s", diff)
	}
}

// ScheduledApps names the apps that PeriodicallyRunApps runs: not a default
// app, and not one without a schedule or with one that is not a duration.
func TestScheduledApps(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		scenario *v2.ScenarioSpec
		want     []string
	}{
		{name: "no scenario", want: nil},
		{
			name: "apps with and without schedules",
			scenario: &v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{
				{NameF: "soh", RunPeriodicallyF: "5m"},
				{NameF: "scorch"},
				{NameF: "ntp", RunPeriodicallyF: "1m"},
				{NameF: "broken", RunPeriodicallyF: "often"},
				{NameF: "other", RunPeriodicallyF: "30s"},
			}},
			want: []string{"soh", "other"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			exp := types.NewExperiment(store.ConfigMetadata{Name: "scheduled"})
			if tt.scenario != nil {
				exp.Spec.SetScenario(tt.scenario)
			}

			if diff := cmp.Diff(tt.want, app.ScheduledApps(exp)); diff != "" {
				t.Errorf("ScheduledApps(%s) mismatch (-want +got):\n%s", tt.name, diff)
			}
		})
	}
}

// postStartApp is a user app whose post-start stage calls postStart.
type postStartApp struct {
	stubApp

	postStart func(context.Context, *types.Experiment) error
}

func (a *postStartApp) PostStart(ctx context.Context, exp *types.Experiment) error {
	return a.postStart(ctx, exp)
}

// A stop in another process while a post-start app runs stays stored: the post-start stage writes only the running
// flag and status of the app.
func TestApplyAppsPostStartKeepsAStop(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	err := registerUserApp(t, "test-post", func() app.App {
		return &postStartApp{stubApp: stubApp{name: "test-post"}, postStart: func(_ context.Context, exp *types.Experiment) error {
			stop := runningStored(t).UpdateStatus(func(s ifaces.ExperimentStatus) { s.SetStartTime("") })
			exp.Status.SetAppStatus("test-post", map[string]any{"ran": true})

			return stop
		}}
	})
	if err != nil {
		t.Fatalf("RegisterUserApp(test-post) error = %v", err)
	}

	exp := runningStoredExperiment(t, map[string]any{"name": "test-post"})
	ctx := notes.Context(context.Background(), false)

	if err := app.ApplyApps(ctx, exp, app.Stage(app.ActionPostStart), app.FilterApp("test-post")); err != nil {
		t.Fatalf("ApplyApps(post-start) error = %v", err)
	}

	stored := runningStored(t).Status
	if stored.StartTime() != "" {
		t.Errorf("stored start time = %q after a stop during the post-start app, want empty", stored.StartTime())
	}

	if stored.AppRunning()["test-post"] {
		t.Error("stored running flag of test-post = true after its post-start stage, want false")
	}

	if diff := cmp.Diff(map[string]any{"ran": true}, stored.AppStatus()["test-post"]); diff != "" {
		t.Errorf("stored status of test-post mismatch (-want +got):\n%s", diff)
	}
}

// A triggered post-start app that clears its status and fails leaves its cleanup queued and no status in the store.
func TestApplyAppsPostStartStoresCleanupAndClearedStatus(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	err := registerUserApp(t, "test-post", func() app.App {
		return &postStartApp{stubApp: stubApp{name: "test-post"}, postStart: func(_ context.Context, exp *types.Experiment) error {
			exp.Status.SetAppStatus("test-post", nil)

			return errors.New("post-start failed")
		}}
	})
	if err != nil {
		t.Fatalf("RegisterUserApp(test-post) error = %v", err)
	}

	exp := runningStoredExperiment(t, map[string]any{"name": "test-post"})

	err = exp.UpdateStatus(func(s ifaces.ExperimentStatus) { s.SetAppStatus("test-post", map[string]any{"old": true}) })
	if err != nil {
		t.Fatalf("UpdateStatus(test-post status) error = %v", err)
	}

	ctx := notes.Context(context.Background(), false)

	err = app.ApplyApps(ctx, runningStored(t), app.Stage(app.ActionPostStart), app.FilterApp("test-post"), app.Trigger())
	if err == nil {
		t.Fatal("ApplyApps(post-start) error = nil, want the app's error")
	}

	stored := runningStored(t).Status
	if !stored.AppCleanup()["test-post"] {
		t.Error("stored cleanup of test-post = false after a triggered post-start stage, want true")
	}

	if status, ok := stored.AppStatus()["test-post"]; ok {
		t.Errorf("stored status of test-post = %v after the app cleared it, want none", status)
	}
}

// configureApp is a user app whose configure stage calls configure.
type configureApp struct {
	stubApp

	configure func(*types.Experiment) error
}

func (a *configureApp) Configure(_ context.Context, exp *types.Experiment) error {
	return a.configure(exp)
}

// ApplyApps with the configure stage writes only the running flag of the app, and the cleanup a trigger queued, to the
// stored status. So it keeps a start that another process stores while the app runs, and leaves the start time in memory
// as it was. experiment.Trigger stores only what the stage changed in memory after it.
func TestApplyAppsConfigureKeepsTheStoredStatus(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	const start = "2025-05-05T00:00:00Z"

	var flagged bool

	err := registerUserApp(t, "test-configure", func() app.App {
		return &configureApp{stubApp: stubApp{name: "test-configure"}, configure: func(*types.Experiment) error {
			other := runningStored(t)
			flagged = other.Status.AppRunning()["test-configure"]

			if err := other.UpdateStatus(func(s ifaces.ExperimentStatus) { s.SetStartTime(start) }); err != nil {
				return err //nolint:wrapcheck // test double
			}

			return errors.New("configure failed")
		}}
	})
	if err != nil {
		t.Fatalf("RegisterUserApp(test-configure) error = %v", err)
	}

	exp := runningStoredExperiment(t, map[string]any{"name": "test-configure"})
	ctx := notes.Context(context.Background(), false)

	err = app.ApplyApps(ctx, exp, app.Stage(app.ActionConfigure), app.FilterApp("test-configure"), app.Trigger())
	if err == nil {
		t.Fatal("ApplyApps(configure) error = nil, want the app's error")
	}

	if !flagged {
		t.Error("stored running flag of test-configure = false during its configure stage, want true")
	}

	stored := runningStored(t).Status
	if stored.StartTime() != start {
		t.Errorf("stored start time = %q after the configure stage, want %q", stored.StartTime(), start)
	}

	if got, want := exp.Status.StartTime(), "2024-01-01T00:00:00Z"; got != want {
		t.Errorf("start time in memory = %q after the configure stage, want %q", got, want)
	}

	if stored.AppRunning()["test-configure"] {
		t.Error("stored running flag of test-configure = true after its configure stage, want false")
	}

	if !stored.AppCleanup()["test-configure"] || !exp.Status.AppCleanup()["test-configure"] {
		t.Errorf("cleanup of test-configure after a triggered stage = %t in the store and %t in memory, want true",
			stored.AppCleanup()["test-configure"], exp.Status.AppCleanup()["test-configure"])
	}
}

// The configure stage flags the app in memory when the store has no experiment, as during config create.
func TestApplyAppsConfigureFlagsAnUnstoredExperiment(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	name := "test-configure-create"

	var during bool

	if err := registerUserApp(t, name, func() app.App {
		return &configureApp{stubApp: stubApp{name: name}, configure: func(exp *types.Experiment) error {
			during = exp.Status.AppRunning()[name]

			return nil
		}}
	}); err != nil {
		t.Fatalf("RegisterUserApp(%s) error = %v", name, err)
	}

	exp := runningStageExperiment(t, name)

	if err := app.ApplyApps(t.Context(), exp, app.Stage(app.ActionConfigure), app.FilterApp(name)); err != nil {
		t.Fatalf("ApplyApps(configure) error = %v", err)
	}

	if after := exp.Status.AppRunning()[name]; !during || after {
		t.Errorf("running flag of %s = %t during and %t after its configure stage, want true and false", name, during, after)
	}
}

// stageApp is a user app whose pre-start, post-launch and cleanup stages call stage.
type stageApp struct {
	stubApp

	stage func(*types.Experiment) error
}

func (a *stageApp) PreStart(_ context.Context, exp *types.Experiment) error   { return a.stage(exp) }
func (a *stageApp) PostLaunch(_ context.Context, exp *types.Experiment) error { return a.stage(exp) }
func (a *stageApp) Cleanup(_ context.Context, exp *types.Experiment) error    { return a.stage(exp) }

// While a scenario app runs its pre-start, post-launch or cleanup stage, a normal run writes the whole status of the
// experiment that it has, and a triggered run writes only the running flag, the queued cleanup and the changed status of
// the app. So only the triggered run keeps a stop, and a status of the app, that another process stores. Both store the
// status that an app changed before it failed.
func TestApplyAppsStoresTheStatusOfAStage(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	const (
		started = "2024-01-01T00:00:00Z" // of runningStoredExperiment
		name    = "test-stage"
	)

	errStage := errors.New("stage failed")

	for _, stage := range []app.Action{app.ActionPreStart, app.ActionPostLaunch, app.ActionCleanup} {
		for _, tt := range []struct {
			name      string
			trigger   bool
			changes   bool // the app changes its own status
			deletes   bool // the app deletes its own status
			wantStart string
			wantApp   any
			wantVLANs map[string]int // the change in memory before the stage
		}{
			{name: "normal", changes: true, wantStart: started, wantApp: "mine", wantVLANs: map[string]int{"EXP": 5}},
			{
				name: "normal without a change", wantStart: started, wantApp: "old",
				wantVLANs: map[string]int{"EXP": 5},
			},
			{name: "triggered", trigger: true, changes: true, wantApp: "mine", wantVLANs: map[string]int{}},
			{name: "triggered with a delete", trigger: true, deletes: true, wantVLANs: map[string]int{}},
			{name: "triggered without a change", trigger: true, wantApp: "theirs", wantVLANs: map[string]int{}},
		} {
			t.Run(string(stage)+" "+tt.name, func(t *testing.T) {
				storetest.UseBolt(t)

				var flagged bool

				err := registerUserApp(t, name, func() app.App {
					return &stageApp{stubApp: stubApp{name: name}, stage: func(exp *types.Experiment) error {
						other := runningStored(t)
						flagged = other.Status.AppRunning()[name]

						if err := other.UpdateStatus(func(s ifaces.ExperimentStatus) {
							s.SetStartTime("")
							s.SetAppStatus(name, "theirs")
						}); err != nil {
							return err //nolint:wrapcheck // test double
						}

						if tt.changes {
							exp.Status.SetAppStatus(name, "mine")
						}

						if tt.deletes {
							exp.Status.SetAppStatus(name, nil)
						}

						exp.Status.SetAppStatus("other", "mine")

						return errStage
					}}
				})
				if err != nil {
					t.Fatalf("RegisterUserApp(%s) error = %v", name, err)
				}

				exp := runningStoredExperiment(t, map[string]any{"name": name})
				if err := exp.UpdateStatus(func(s ifaces.ExperimentStatus) { s.SetAppStatus(name, "old") }); err != nil {
					t.Fatalf("UpdateStatus() error = %v", err)
				}

				exp.Status.SetVLANs(map[string]int{"EXP": 5})

				opts := []app.Option{app.Stage(stage), app.FilterApp(name)}
				if tt.trigger {
					opts = append(opts, app.Trigger())
				}

				if stage == app.ActionPreStart && !tt.trigger && !tt.changes {
					tt.wantApp = nil // a normal pre-start stage resets the status of the apps first
				}

				if err := app.ApplyApps(t.Context(), exp, opts...); !errors.Is(err, errStage) {
					t.Fatalf("ApplyApps(%s) error = %v, want %v", stage, err, errStage)
				}

				if got := exp.Status.AppStatus()["other"]; got != "mine" {
					t.Errorf("status of another app in memory after the %s stage = %v, want mine", stage, got)
				}

				stored := runningStored(t).Status

				if got := stored.StartTime(); got != tt.wantStart {
					t.Errorf("stored start time after the %s stage = %q, want %q", stage, got, tt.wantStart)
				}

				if diff := cmp.Diff(tt.wantApp, stored.AppStatus()[name]); diff != "" {
					t.Errorf("stored status of the app mismatch (-want +got):\n%s", diff)
				}

				if diff := cmp.Diff(tt.wantVLANs, stored.VLANs()); diff != "" {
					t.Errorf("stored VLANs mismatch (-want +got):\n%s", diff)
				}

				if running := stored.AppRunning()[name]; !flagged || running {
					t.Errorf("stored running flag = %t during and %t after the %s stage, want true and false", flagged, running, stage)
				}

				if got, want := stored.AppCleanup()[name], tt.trigger && stage != app.ActionCleanup; got != want {
					t.Errorf("stored cleanup after the %s stage = %t, want %t", stage, got, want)
				}
			})
		}
	}
}
