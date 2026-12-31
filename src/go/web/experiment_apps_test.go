package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/mitchellh/mapstructure"

	"phenix/api/experiment"
	"phenix/api/soh"
	"phenix/app"
	"phenix/store"
	putil "phenix/util"
	"phenix/util/pubsub"
)

// The stage query parameter picks the lifecycle stage that a trigger runs, running when it is absent, and each
// trigger publication names it.
//
//nolint:paralleltest // replaces the store and subscribes to the trigger topic
func TestTriggerExperimentAppsStage(t *testing.T) {
	tests := []struct {
		name    string
		started string
		query   string
		want    []app.TriggerPublication // the trigger's start and end, around those of the app's run
	}{
		{
			name: "running without a stage", query: "?apps=soh",
			want: []app.TriggerPublication{
				{Experiment: "exp", App: "soh", Stage: "running", State: "start"},
				{Experiment: "exp", App: "soh", Stage: "running", State: "error"},
			},
		},
		{
			name: "a stage other than running of a running experiment", started: "2024-01-01T00:00:00Z",
			query: "?apps=ntp&stage=configure", want: stagePublications("configure"),
		},
		{name: "cleanup of a stopped experiment", query: "?apps=ntp&stage=cleanup", want: stagePublications("cleanup")},
		{name: "a stage by its shorthand", query: "?apps=ntp&stage=clean", want: stagePublications("cleanup")},
		{name: "a stage in another letter case", query: "?apps=ntp&stage=%20Config", want: stagePublications("configure")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useTestStore(t, namedExperiment(t, "exp", tc.started))

			ch := pubsub.Subscribe("trigger-app")
			t.Cleanup(func() { pubsub.Unsubscribe("trigger-app", ch) })

			req := roleRequest(http.MethodPost, "/"+tc.query, "", map[string]string{"name": "exp"},
				testRole("experiments/trigger", "create", "exp"))

			if got, rec := serveHandler(TriggerExperimentApps, req); got.Status != http.StatusNoContent {
				t.Fatalf("POST trigger%s = %+v, want 204: %s", tc.query, got, rec.Body)
			}

			got := make([]app.TriggerPublication, 0, len(tc.want))

			for range tc.want {
				pub, _ := receiveTrigger(t, ch).(app.TriggerPublication)
				got = append(got, pub)
			}

			ignoreError := cmpopts.IgnoreFields(app.TriggerPublication{}, "Error")
			if diff := cmp.Diff(tc.want, got, ignoreError); diff != "" {
				t.Errorf("POST trigger%s publications mismatch (-want +got):\n%s", tc.query, diff)
			}
		})
	}
}

// A trigger whose changes conflict with another change of the experiment publishes the cause. Each other error is
// published as a reference to the error log.
//
//nolint:paralleltest // replaces the store and subscribes to the trigger topic
func TestTriggerExperimentAppsPublishesAConflict(t *testing.T) {
	for _, tc := range []struct {
		name          string
		err           error
		wantHumanized bool
	}{
		{name: "a conflict", err: store.ErrConflict},
		{name: "another error", err: errors.New("store offline"), wantHumanized: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useTestStore(t, namedExperiment(t, "exp", ""))
			failTestStore(t, "update", "Experiment", tc.err)

			ch := pubsub.Subscribe("trigger-app")
			t.Cleanup(func() { pubsub.Unsubscribe("trigger-app", ch) })

			req := roleRequest(http.MethodPost, "/?apps=ntp&stage=configure", "", map[string]string{"name": "exp"},
				testRole("experiments/trigger", "create", "exp"))

			if got, rec := serveHandler(TriggerExperimentApps, req); got.Status != http.StatusNoContent {
				t.Fatalf("POST trigger = %+v, want 204: %s", got, rec.Body)
			}

			var pub app.TriggerPublication
			for pub.Error == nil { // only the publication of the failure has an error
				pub, _ = receiveTrigger(t, ch).(app.TriggerPublication)
			}

			if !errors.Is(pub.Error, tc.err) {
				t.Errorf("published error = %v, want it to wrap %v", pub.Error, tc.err)
			}

			// the broker sends the description of a humanized error, and the text of each other error
			var humanized *putil.HumanizedError
			if got := errors.As(pub.Error, &humanized); got != tc.wantHumanized {
				t.Errorf("published error %v is humanized = %t, want %t", pub.Error, got, tc.wantHumanized)
			}
		})
	}
}

// stagePublications are the publications of a trigger of the ntp app's stage that succeeds.
func stagePublications(stage string) []app.TriggerPublication {
	return []app.TriggerPublication{
		{Experiment: "exp", App: "ntp", Stage: stage, State: "start"},
		{Experiment: "exp", App: "ntp", Stage: stage, State: "start"},
		{Experiment: "exp", App: "ntp", Stage: stage, State: "success"},
		{Experiment: "exp", App: "ntp", Stage: stage, State: "success"},
	}
}

// A trigger with a stage refuses, before it runs, a stage that is not valid or that the experiment or an app cannot
// run.
//
//nolint:paralleltest // replaces the store
func TestTriggerExperimentAppsStageErrors(t *testing.T) {
	tests := []struct {
		name    string
		started string
		query   string
		want    int
	}{
		{name: "invalid stage", query: "?apps=ntp&stage=bogus", want: http.StatusBadRequest},
		{name: "invalid stage without apps", query: "?stage=start", want: http.StatusBadRequest},
		{name: "running stage of a stopped experiment", query: "?apps=soh&stage=running", want: http.StatusConflict},
		{
			name: "running stage of a default app", started: "2024-01-01T00:00:00Z",
			query: "?apps=ntp&stage=running", want: http.StatusBadRequest,
		},
		{name: "app the experiment does not have", query: "?apps=soh&stage=configure", want: http.StatusBadRequest},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useTestStore(t, namedExperiment(t, "exp", tc.started))

			req := roleRequest(http.MethodPost, "/"+tc.query, "", map[string]string{"name": "exp"},
				testRole("experiments/trigger", "create", "exp"))

			got, rec := serveHandler(TriggerExperimentApps, req)
			if got.Status != tc.want {
				t.Errorf("POST trigger%s = %+v, want %d: %s", tc.query, got, tc.want, rec.Body)
			}

			if got.Message == "" {
				t.Errorf("POST trigger%s = %+v, want a message", tc.query, got)
			}
		})
	}
}

// sohExperiment is the stored config of the experiment exp, running since started unless that is empty, with the
// VMs web, db and old and the soh app, which skips old, in its scenario. Its soh app status is sohStatus, and the
// running flag of the soh app is set when sohRunning is set.
func sohExperiment(t *testing.T, started string, sohStatus map[string]any, sohRunning bool) store.Config {
	t.Helper()

	node := func(name string) map[string]any {
		return map[string]any{
			"type":     "VirtualMachine",
			"general":  map[string]any{"hostname": name},
			"hardware": map[string]any{"os_type": "linux"},
			"network":  map[string]any{"interfaces": []map[string]any{{"name": "eth0", "vlan": "A"}}},
		}
	}

	c := namedExperiment(t, "exp", started, node("web"), node("db"), node("old"))
	c.Spec["scenario"] = map[string]any{"apps": []any{
		map[string]any{"name": "soh", "metadata": map[string]any{"skipHosts": []any{"old"}}},
	}}

	if c.Status == nil {
		c.Status = map[string]any{}
	}

	c.Status["apps"] = map[string]any{"soh": sohStatus}
	c.Status["appRunningStageStatus"] = map[string]any{"soh": sohRunning}

	return c
}

// A trigger that names the VMs to check refuses, before it runs, apps other than the soh app alone, a stage other
// than running, an experiment that does not run, VMs that the soh app cannot check, an experiment whose checks have
// not run for every VM, and a run already in progress.
//
//nolint:paralleltest // replaces the store
func TestTriggerExperimentAppsHostsErrors(t *testing.T) {
	const started = "2024-01-01T00:00:00Z"

	initialized := map[string]any{"initialized": true}

	tests := []struct {
		name       string
		started    string
		status     map[string]any
		sohRunning bool
		query      string
		want       int
		wantMsg    string
	}{
		{
			name: "another app", started: started, status: initialized, query: "?apps=soh,ntp&hosts=web",
			want: http.StatusBadRequest, wantMsg: "hosts works only with apps=soh",
		},
		{
			name: "another stage", started: started, status: initialized, query: "?apps=soh&stage=configure&hosts=web",
			want: http.StatusBadRequest, wantMsg: "hosts works only with the running stage",
		},
		{
			name: "a stopped experiment", status: initialized, query: "?apps=soh&hosts=web",
			want: http.StatusConflict, wantMsg: "the running stage needs a running experiment",
		},
		{
			name: "no VM", started: started, status: initialized, query: "?apps=soh&hosts=",
			want: http.StatusBadRequest, wantMsg: "name one or more VMs",
		},
		{
			name: "a name with $", started: started, status: initialized, query: "?apps=soh&hosts=%24web",
			want: http.StatusBadRequest, wantMsg: `VM name "$web" is not valid`,
		},
		{
			name: "an unknown VM", started: started, status: initialized, query: "?apps=soh&hosts=nope",
			want: http.StatusBadRequest, wantMsg: "VM nope is not in experiment exp",
		},
		{
			name: "a VM the soh app skips", started: started, status: initialized, query: "?apps=soh&hosts=web,old",
			want: http.StatusBadRequest, wantMsg: "the soh app does not check VM old: listed in skipHosts",
		},
		{
			name: "no run of every VM yet", started: started, status: map[string]any{}, query: "?apps=soh&hosts=web",
			want: http.StatusConflict, wantMsg: "run the State of Health checks of the whole experiment first",
		},
		{
			name: "a run in progress", started: started, status: initialized, sohRunning: true, query: "?apps=soh&hosts=web",
			want: http.StatusConflict, wantMsg: "a State of Health run is already in progress",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useTestStore(t, sohExperiment(t, tc.started, tc.status, tc.sohRunning))

			req := roleRequest(http.MethodPost, "/"+tc.query, "", map[string]string{"name": "exp"},
				testRole("experiments/trigger", "create", "exp"))

			got, rec := serveHandler(TriggerExperimentApps, req)
			if got.Status != tc.want || got.Message != tc.wantMsg {
				t.Errorf("POST trigger%s = %+v, want %d %q: %s", tc.query, got, tc.want, tc.wantMsg, rec.Body)
			}
		})
	}
}

// A trigger that names the VMs to check publishes the start of the run with those VMs, sorted and each once, gives
// them to the soh app, which runs the checks of those VMs only, and audits them.
//
//nolint:paralleltest // replaces the store and subscribes to the trigger topic
func TestTriggerExperimentAppsHostsRunsTheChecksOfTheVMs(t *testing.T) {
	useTestStore(t, sohExperiment(t, "2024-01-01T00:00:00Z", map[string]any{"initialized": true}, false))

	ch := pubsub.Subscribe("trigger-app")
	t.Cleanup(func() { pubsub.Unsubscribe("trigger-app", ch) })

	events := captureAudit(t)

	// with only the file checks, of which the VMs have none, the run sends no command to minimega
	query := "?apps=soh&hosts=web,db&hosts=web&checks=files"
	req := roleRequest(http.MethodPost, "/"+query, "", map[string]string{"name": "exp"},
		testRole("experiments/trigger", "create", "exp"))

	if got, rec := serveHandler(TriggerExperimentApps, req); got.Status != http.StatusNoContent {
		t.Fatalf("POST trigger%s = %+v, want 204: %s", query, got, rec.Body)
	}

	wantAudit(t, events(), "app-trigger", "success", map[string]any{
		"phenix.experiment.name": "exp", "phenix.app.names": "soh", "phenix.soh.hosts": "db,web",
	})

	var pubs []app.TriggerPublication

	// the trigger's success follows that of the app's run
	for successes := 0; successes < 2; {
		pub, _ := receiveTrigger(t, ch).(app.TriggerPublication)
		pubs = append(pubs, pub)

		if pub.State == app.TriggerStateError {
			t.Fatalf("POST trigger%s publications = %+v, want no error", query, pubs)
		}

		if pub.State == "success" {
			successes++
		}
	}

	want := app.TriggerPublication{
		Experiment: "exp", App: "soh", Stage: "running", State: "start",
		Progress: &app.RunProgress{Operation: "soh", Hosts: []string{"db", "web"}},
	}
	if diff := cmp.Diff(want, pubs[0]); diff != "" {
		t.Errorf("POST trigger%s first publication mismatch (-want +got):\n%s", query, diff)
	}

	exp, err := experiment.Get("exp")
	if err != nil {
		t.Fatalf("experiment.Get(exp) error = %v", err)
	}

	status, _ := exp.Status.AppStatus()["soh"].(map[string]any)

	var history []soh.RunSummary
	if err := mapstructure.Decode(status["history"], &history); err != nil || len(history) != 1 {
		t.Fatalf("soh run history after POST trigger%s = %v (%v), want one run", query, status["history"], err)
	}

	if diff := cmp.Diff([]string{"db", "web"}, history[0].Scope); diff != "" {
		t.Errorf("soh run history entry scope mismatch (-want +got):\n%s", diff)
	}
}

// failingChecks is a running experiment whose soh app has one ports check, which fails with no command to minimega: its
// listener has no valid port.
func failingChecks(t *testing.T) store.Config {
	t.Helper()

	c := sohExperiment(t, "2024-01-01T00:00:00Z", map[string]any{}, false)
	c.Spec["scenario"] = map[string]any{"apps": []any{map[string]any{
		"name": "soh", "metadata": map[string]any{"hostListeners": map[string]any{"web": []any{"1:2:3"}}},
	}}}

	return c
}

// A triggered run of the soh app whose checks completed, with one that failed, ends with a success from the app and one
// from the trigger, and the next app runs. The trigger still returns the error, which fails the experiment in a trigger
// of all experiments.
//
//nolint:paralleltest // replaces the store and subscribes to the trigger topic
func TestRunTriggeredAppsPublishesASuccessForFailedChecks(t *testing.T) {
	useTestStore(t, failingChecks(t))

	ch := pubsub.Subscribe("trigger-app")
	t.Cleanup(func() { pubsub.Unsubscribe("trigger-app", ch) })

	done := make(chan error, 1)

	go func() {
		done <- runTriggeredApps(t.Context(), "exp", app.ActionRunning, []string{"soh", "soh"}, url.Values{"checks": {"ports"}})
	}()

	var (
		got []app.TriggerPublication
		err error
	)

	for running := true; running; {
		select {
		case msg := <-ch:
			if pub, _ := msg.(app.TriggerPublication); pub.State != "progress" {
				got = append(got, pub)
			}
		case err = <-done:
			running = false
		}
	}

	if !errors.Is(err, app.ErrChecksFailed) {
		t.Errorf("runTriggeredApps(soh with a failed check) error = %v, want %v", err, app.ErrChecksFailed)
	}

	want := []app.TriggerPublication{
		{Experiment: "exp", App: "soh", Stage: "running", State: "start"},
		{Experiment: "exp", App: "soh", Stage: "running", State: "start"},
		{Experiment: "exp", App: "soh", Stage: "running", State: "success"},
		{Experiment: "exp", App: "soh", Stage: "running", State: "success"},
	}
	want = append(want, want...)

	if diff := cmp.Diff(want, got, cmpopts.EquateErrors()); diff != "" {
		t.Errorf("runTriggeredApps(soh with a failed check) publications mismatch (-want +got):\n%s", diff)
	}
}

// A cancel that comes as a run of the soh app ends keeps the next app from starting, whether its checks passed or not.
//
//nolint:paralleltest // replaces the store and subscribes to the trigger topic
func TestRunTriggeredAppsStopsWhenCanceledAsAnAppEnds(t *testing.T) {
	tests := map[string]struct {
		checks string
		want   error
	}{
		"a check failed":    {checks: "ports", want: app.ErrChecksFailed},
		"the checks passed": {checks: "files", want: context.Canceled}, // the VMs have none
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, failingChecks(t))

			// a publication goes to first, then to second, so the run waits between them
			first, second := pubsub.Subscribe("trigger-app"), pubsub.Subscribe("trigger-app")
			t.Cleanup(func() {
				pubsub.Unsubscribe("trigger-app", first)
				pubsub.Unsubscribe("trigger-app", second)
			})

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			done := make(chan error, 1)

			go func() {
				done <- runTriggeredApps(ctx, "exp", app.ActionRunning, []string{"soh", "soh"}, url.Values{"checks": {tc.checks}})
			}()

			var states []string

			for running := true; running; {
				select {
				case msg := <-first:
					pub, _ := msg.(app.TriggerPublication)
					if pub.State == app.TriggerStateSuccess {
						cancel()
					}

					if pub.State != "progress" {
						states = append(states, pub.State)
					}

					<-second
				case err := <-done:
					if !errors.Is(err, tc.want) {
						t.Errorf("runTriggeredApps(canceled soh) error = %v, want %v", err, tc.want)
					}

					running = false
				}
			}

			// the start and the end of the trigger, around those of the app's run
			if diff := cmp.Diff([]string{"start", "start", "success", "success"}, states); diff != "" {
				t.Errorf("runTriggeredApps(canceled soh) publications mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
