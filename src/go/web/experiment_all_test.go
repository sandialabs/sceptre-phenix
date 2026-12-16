package web

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/api/job"
	"phenix/app/apptest"
	"phenix/store"
	ifaces "phenix/types/interfaces"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
	"phenix/web/rbac"
)

// useAllExperiments stores the running experiments up and other, and the
// stopped experiments down and spare.
func useAllExperiments(t *testing.T) {
	t.Helper()

	const started = "2024-01-01T00:00:00Z"

	useTestStore(t,
		namedExperiment(t, "up", started), namedExperiment(t, "other", started),
		namedExperiment(t, "down", ""), namedExperiment(t, "spare", ""),
	)
}

// itemNames are the names of the job's items, in order.
func itemNames(j job.Job) []string {
	names := make([]string, 0, len(j.Items))
	for _, item := range j.Items {
		names = append(names, item.Name)
	}

	return names
}

// postAllJob posts body, if one is given, to the URL as alice with role, wants
// status, and for 202 returns the job of the answer.
func postAllJob(t *testing.T, role rbac.Role, path string, status int, body ...string) job.Job {
	t.Helper()

	resp := do(t, http.MethodPost, serveAs(t, "alice", role).URL+path, strings.Join(body, ""))
	wantDocumentedBody(t, http.MethodPost, path, resp)

	answer := readBody(t, resp)

	if resp.StatusCode != status {
		t.Fatalf("POST %s = %d, want %d: %s", path, resp.StatusCode, status, answer)
	}

	var j job.Job

	if status == http.StatusAccepted {
		if err := json.Unmarshal([]byte(answer), &j); err != nil {
			t.Fatalf("POST %s = %s, not a job: %v", path, answer, err)
		}
	}

	return j
}

// POST /experiments/all/start starts a job for the stopped experiments that
// the role may start, and refuses a role that may start none.
func TestStartAllExperiments(t *testing.T) {
	tests := map[string]struct {
		role   rbac.Role
		status int
		items  []string
	}{
		"every stopped experiment": {
			role: testRole("experiments/start", "update", "*"), status: http.StatusAccepted, items: []string{"down", "spare"},
		},
		"only those the role may start": {
			role: testRole("experiments/start", "update", "down", "up"), status: http.StatusAccepted, items: []string{"down"},
		},
		"none the role may start": {
			role: testRole("experiments/start", "update", "up"), status: http.StatusAccepted, items: []string{},
		},
		"no start permission": {role: testRole("experiments", "list", "*"), status: http.StatusForbidden},
		"only for other experiments": {
			role: testRole("experiments/start", "update", "elsewhere"), status: http.StatusForbidden,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			useAllExperiments(t)

			// the job waits in the queue, so no experiment starts
			useJobsIn(t, t.TempDir(), job.WithLimits(0, 0))

			j := postAllJob(t, tt.role, "/api/v1/experiments/all/start", tt.status)
			if tt.status != http.StatusAccepted {
				return
			}

			if j.Kind != job.KindExperimentsStart || j.Experiment != "" {
				t.Errorf("start all job kind %q, experiment %q; want %q and none", j.Kind, j.Experiment, job.KindExperimentsStart)
			}

			if diff := cmp.Diff(tt.items, itemNames(j)); diff != "" {
				t.Errorf("start all job items mismatch (-want +got):\n%s", diff)
			}

			// all the starts begin at once, so a cancel has nothing to stop
			if j.Cancelable {
				t.Error("start all job is cancelable, want not cancelable")
			}
		})
	}
}

// meetMM is a minimega that holds the VM launch of each namespace until count
// namespaces launch at the same time. A launch that waits 10 seconds for the
// others fails.
type meetMM struct {
	count int
	// busy names a namespace that minimega cannot clear
	busy string

	mu        sync.Mutex
	launching map[string]bool
	met       chan struct{}
}

func newMeetMM(count int) *meetMM {
	return &meetMM{count: count, launching: map[string]bool{}, met: make(chan struct{})}
}

func (m *meetMM) handle(cmd mmtest.Command) []*minicli.Response {
	if m.busy != "" && cmd.Base == "clear namespace "+m.busy {
		return []*minicli.Response{mmtest.Error("head", "busy")}
	}

	if !strings.HasPrefix(cmd.Base, "vm launch") {
		return nil
	}

	m.mu.Lock()

	if !m.launching[cmd.Namespace] {
		m.launching[cmd.Namespace] = true

		if len(m.launching) == m.count {
			close(m.met)
		}
	}

	m.mu.Unlock()

	select {
	case <-m.met:
		return nil
	case <-time.After(10 * time.Second):
		return []*minicli.Response{mmtest.Error("head", "the other experiments did not launch at the same time")}
	}
}

// The job of POST /experiments/all/start starts its experiments at the same
// time: the VM launch of each one waits for the launches of the others. A
// start that fails does not stop the others. The items are in the order of
// the names, also when the store lists the experiments in another order.
func TestStartAllExperimentsAtTheSameTime(t *testing.T) {
	names := []string{"down", "spare", "third"}

	host, err := os.Hostname()
	if err != nil {
		t.Fatalf("os.Hostname() error = %v", err)
	}

	tests := map[string]struct {
		// claimed is an experiment that this process already starts, so the job cannot start it
		claimed string
		status  job.Status
	}{
		"every start succeeds": {status: job.StatusSucceeded},
		"one start fails":      {claimed: "claimed", status: job.StatusPartial},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// the broker takes the progress messages of the starts
			useBroker(t)

			received := mmtest.Use(t, newMeetMM(len(names)).handle)

			// the note logger of each start ends up to a second after its start (see followStart)
			t.Cleanup(func() { waitGone(t, "phenix/web.followStart.func") })

			configs := make([]store.Config, 0, 2+len(names))
			configs = append(configs, namedExperiment(t, "up", "2024-01-01T00:00:00Z"))
			want := map[string]job.ItemStatus{}

			if tt.claimed != "" {
				marker := ifaces.StartMarker{Since: "2026-01-02T03:04:05Z", PID: os.Getpid(), Host: host}
				configs = append(configs, markedExperiment(t, tt.claimed, marker))
				want[tt.claimed] = job.ItemFailed
			}

			// stored last name first
			for _, name := range slices.Backward(names) {
				configs = append(configs, namedExperiment(t, name, ""))
				want[name] = job.ItemSucceeded

				experimentStopClearCancelers(t, name)
				t.Cleanup(func() { cancelPeriodicJob(name) })
			}

			useTestStore(t, configs...)

			registry := useJobs(t)

			role := testRole("experiments/start", "update", "*")
			j := postAllJob(t, role, "/api/v1/experiments/all/start", http.StatusAccepted)

			done := waitJob(t, registry, j.ID)

			// a start goes on with its post-start work after its item ends: wait for it before the checks
			waitGone(t, "phenix/api/experiment.finishStart")

			if done.Status != tt.status {
				t.Errorf("start all job status = %s (%s), want %s", done.Status, done.Error, tt.status)
			}

			for _, name := range names {
				if now := storedStartTime(t, name); now == "" {
					t.Errorf("after the start all job, %s has no start time, want it running", name)
				}
			}

			got := map[string]job.ItemStatus{}
			for _, item := range done.Items {
				got[item.Name] = item.Status
			}

			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("start all job item statuses mismatch (-want +got):\n%s", diff)
			}

			if order := itemNames(done); !slices.IsSorted(order) {
				t.Errorf("start all job items = %v, want them in the order of the names", order)
			}

			if got := mmtest.Count(received(), "vm launch"); got != len(names) {
				t.Errorf("start all job sent %d vm launch commands, want %d", got, len(names))
			}
		})
	}
}

// POST /experiments/all/stop and POST /experiments/all/restart start a job
// for the running experiments that the role may stop, or stop and start,
// with the items in the order of the names. They refuse a role that may act
// on none. The jobs cannot be canceled.
func TestStopAndRestartAllExperiments(t *testing.T) {
	var (
		stop    = func(names ...string) rbac.Role { return testRole("experiments/stop", "update", names...) }
		start   = func(names ...string) rbac.Role { return testRole("experiments/start", "update", names...) }
		stopURL = "/api/v1/experiments/all/stop"
		restart = "/api/v1/experiments/all/restart"
	)

	tests := map[string]struct {
		path   string
		role   rbac.Role
		body   string
		status int
		kind   string
		items  []string
		params map[string]string
	}{
		"stop every running experiment": {
			path: stopURL, role: stop("*"), status: http.StatusAccepted, kind: job.KindExperimentsStop,
			items: []string{"other", "up"},
		},
		"stop only those the role may stop": {
			path: stopURL, role: stop("up", "down"), status: http.StatusAccepted, kind: job.KindExperimentsStop,
			items: []string{"up"},
		},
		"stop none the role may stop": {
			path: stopURL, role: stop("down"), status: http.StatusAccepted, kind: job.KindExperimentsStop, items: []string{},
		},
		"stop with its options": {
			path: stopURL + "?force=true&keepInjectionSnapshots=true", role: stop("up"), status: http.StatusAccepted,
			kind: job.KindExperimentsStop, items: []string{"up"},
			params: map[string]string{"force": "true", "keepInjectionSnapshots": "true"},
		},
		"stop with a force that is not a boolean": {path: stopURL + "?force=maybe", role: stop("*"), status: http.StatusBadRequest},
		// the permission on the experiments is checked before the options are read
		"stop only for other experiments, with a force that is not a boolean": {
			path: stopURL + "?force=maybe", role: stop("elsewhere"), status: http.StatusForbidden,
		},
		"restart only for other experiments, with a dry run": {
			path: restart, role: combinedRole(stop("elsewhere"), start("elsewhere")), body: `{"dryRun": true}`,
			status: http.StatusForbidden,
		},
		"start only for other experiments, with options that conflict": {
			path: "/api/v1/experiments/all/start", role: start("elsewhere"),
			body: `{"dryRun": true, "honorRunPeriodically": true}`, status: http.StatusForbidden,
		},
		"restart with its options": {
			path: restart, role: combinedRole(stop("up"), start("up")), body: `{"force": true, "vlanMin": 200}`,
			status: http.StatusAccepted, kind: job.KindExperimentsRestart, items: []string{"up"},
			params: map[string]string{"force": "true", "vlanMin": "200"},
		},
		"stop without the permission":     {path: stopURL, role: start("*"), status: http.StatusForbidden},
		"stop only for other experiments": {path: stopURL, role: stop("elsewhere"), status: http.StatusForbidden},
		"restart every running experiment": {
			path: restart, role: combinedRole(stop("*"), start("*")), status: http.StatusAccepted,
			kind: job.KindExperimentsRestart, items: []string{"other", "up"},
		},
		"restart only those the role may stop and start": {
			path: restart, role: combinedRole(stop("*"), start("up")), status: http.StatusAccepted,
			kind: job.KindExperimentsRestart, items: []string{"up"},
		},
		"restart with a dry run": {
			path: restart, role: combinedRole(stop("*"), start("*")), body: `{"dryRun": true}`, status: http.StatusBadRequest,
		},
		"restart with only the stop permission":  {path: restart, role: stop("*"), status: http.StatusForbidden},
		"restart with only the start permission": {path: restart, role: start("*"), status: http.StatusForbidden},
		"restart only for other experiments": {
			path: restart, role: combinedRole(stop("elsewhere"), start("elsewhere")), status: http.StatusForbidden,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			useAllExperiments(t)

			// the job waits in the queue, so no experiment stops
			useJobsIn(t, t.TempDir(), job.WithLimits(0, 0))

			j := postAllJob(t, tt.role, tt.path, tt.status, tt.body)
			if tt.status != http.StatusAccepted {
				return
			}

			want := job.Job{Kind: tt.kind, Params: tt.params}
			got := job.Job{Kind: j.Kind, Experiment: j.Experiment, Cancelable: j.Cancelable, Params: j.Params}

			if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("POST %s job mismatch (-want +got):\n%s", tt.path, diff)
			}

			if diff := cmp.Diff(tt.items, itemNames(j)); diff != "" {
				t.Errorf("POST %s job items mismatch (-want +got):\n%s", tt.path, diff)
			}
		})
	}
}

// POST /experiments/all/stop and /experiments/all/restart take an experiment
// that is starting, as phenix experiment stop all does, so its item fails
// instead of the experiment being left out.
func TestStopAndRestartAllFailAnExperimentThatIsStarting(t *testing.T) {
	starting := namedExperiment(t, "starting", "")
	starting.Status = map[string]any{"starting": map[string]any{
		"since": time.Now().UTC().Format(time.RFC3339), "pid": 1, "host": "another-host",
	}}

	role := combinedRole(
		testRole("experiments/stop", "update", "*"), testRole("experiments/start", "update", "*"),
	)

	for _, path := range []string{"/api/v1/experiments/all/stop", "/api/v1/experiments/all/restart"} {
		t.Run(path, func(t *testing.T) {
			useBroker(t)
			useTestStore(t, starting)

			registry := useJobsIn(t, t.TempDir())
			done := waitJob(t, registry, postAllJob(t, role, path, http.StatusAccepted).ID)

			if len(done.Items) != 1 || done.Items[0].Status != job.ItemFailed ||
				!strings.Contains(done.Items[0].Error, "already starting") {
				t.Errorf("POST %s job items = %+v, want starting failed as already starting", path, done.Items)
			}
		})
	}
}

// launchPanicMM is a test minimega whose VM launch panics.
type launchPanicMM struct {
	mm.MM
}

func (launchPanicMM) LaunchVMs(string) error { panic("launch boom") }

// A start that panics in the job of POST /experiments/all/start or POST
// /experiments/all/restart fails its item, and the server goes on.
func TestStartAndRestartAllFailAStartThatPanics(t *testing.T) {
	both := combinedRole(testRole("experiments/stop", "update", "*"), testRole("experiments/start", "update", "*"))

	tests := map[string]struct {
		path  string
		items []string
	}{
		"start":   {path: "/api/v1/experiments/all/start", items: []string{"down", "spare"}},
		"restart": {path: "/api/v1/experiments/all/restart", items: []string{"other", "up"}},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// the broker takes the progress messages of the stops and the starts
			useBroker(t)
			useAllExperiments(t)

			mmtest.Use(t, func(mmtest.Command) []*minicli.Response { return nil })

			original := mm.DefaultMM
			t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore the default

			mm.DefaultMM = launchPanicMM{MM: original} //nolint:reassign // install test double

			for _, exp := range tt.items {
				experimentStopClearCancelers(t, exp)
			}

			registry := useJobs(t)
			done := waitJob(t, registry, postAllJob(t, both, tt.path, http.StatusAccepted).ID)

			want := map[string]job.ItemStatus{}
			got := map[string]job.ItemStatus{}

			for _, exp := range tt.items {
				want[exp] = job.ItemFailed
			}

			for _, item := range done.Items {
				got[item.Name] = item.Status

				if !strings.Contains(item.Error, "the start failed unexpectedly: launch boom") {
					t.Errorf("POST %s item %s error = %q, want the panic of its start", tt.path, item.Name, item.Error)
				}
			}

			commonMu.Lock()
			left := maps.Clone(cancelers)
			commonMu.Unlock()

			for _, exp := range tt.items {
				if len(left[exp]) != 0 {
					t.Errorf("POST %s left %d cancelers of %s, want none after its start panicked", tt.path, len(left[exp]), exp)
				}
			}

			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("POST %s job item statuses mismatch (-want +got):\n%s", tt.path, diff)
			}
		})
	}
}

// The jobs of POST /experiments/all/stop and POST /experiments/all/restart
// act on their experiments at the same time. For a stop, the cleanup stage of
// an app of each experiment waits for the same stage of the others. For a
// restart, the VM launch of each experiment waits for the launches of the
// others. An experiment that fails does not stop the others. The item of a
// forced stop that minimega could not finish has the warnings as its result.
func TestStopAndRestartAllExperimentsAtTheSameTime(t *testing.T) {
	const (
		app     = "meet-probe"
		started = "2024-01-01T00:00:00Z"
	)

	names := []string{"blue", "green", "red"}
	both := combinedRole(testRole("experiments/stop", "update", "*"), testRole("experiments/start", "update", "*"))

	tests := map[string]struct {
		path string
		body string
		// busy is an experiment whose VMs minimega cannot kill, so its stop fails, or warns with force
		busy   string
		forced bool
		status job.Status
		// restarted tells that the experiments that do not fail run again, with a new start time
		restarted bool
	}{
		"stop":               {path: "/api/v1/experiments/all/stop", status: job.StatusSucceeded},
		"stop, one fails":    {path: "/api/v1/experiments/all/stop", busy: "amber", status: job.StatusPartial},
		"restart":            {path: "/api/v1/experiments/all/restart", status: job.StatusSucceeded, restarted: true},
		"restart, one fails": {path: "/api/v1/experiments/all/restart", busy: "amber", status: job.StatusPartial, restarted: true},
		"stop with force, one warns": {
			path: "/api/v1/experiments/all/stop?force=true", busy: "amber", forced: true, status: job.StatusSucceeded,
		},
		"restart with force, one warns": {
			path: "/api/v1/experiments/all/restart", body: `{"force": true}`, busy: "amber", forced: true,
			status: job.StatusSucceeded, restarted: true,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			running := slices.Clone(names)
			if tt.busy != "" {
				running = append(running, tt.busy)
			}

			// the broker takes the progress messages of the stops and the starts
			useBroker(t)

			// each stop runs the cleanup stage, also the stop that then fails
			met, late := apptest.Meet(t, app, "cleanup", len(running))

			launches := len(names)
			if tt.forced && tt.restarted {
				launches = len(running)
			}

			fake := newMeetMM(launches)
			fake.busy = tt.busy
			mmtest.Use(t, fake.handle)

			// the note logger of each start ends up to a second after its start (see followStart)
			t.Cleanup(func() { waitGone(t, "phenix/web.followStart.func") })

			configs := make([]store.Config, 0, len(running))
			want := map[string]job.ItemStatus{}

			// stored last name first
			for _, name := range slices.Backward(running) {
				cfg := namedExperiment(t, name, started)
				cfg.Spec["scenario"] = map[string]any{"apps": []any{map[string]any{"name": app}}}
				configs = append(configs, cfg)

				want[name] = job.ItemSucceeded
				if name == tt.busy && !tt.forced {
					want[name] = job.ItemFailed
				}

				experimentStopClearCancelers(t, name)
				t.Cleanup(func() { cancelPeriodicJob(name) })
			}

			useTestStore(t, configs...)

			registry := useJobs(t)

			done := waitJob(t, registry, postAllJob(t, both, tt.path, http.StatusAccepted, tt.body).ID)

			// a start goes on with its post-start apps after its item ends: wait for them before the checks
			waitGone(t, "phenix/api/experiment.finishStart")

			if done.Status != tt.status {
				t.Errorf("POST %s job status = %s (%s), want %s", tt.path, done.Status, done.Error, tt.status)
			}

			got := map[string]job.ItemStatus{}
			for _, item := range done.Items {
				got[item.Name] = item.Status
			}

			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("POST %s job item statuses mismatch (-want +got):\n%s", tt.path, diff)
			}

			if order := itemNames(done); !slices.IsSorted(order) {
				t.Errorf("POST %s job items = %v, want them in the order of the names", tt.path, order)
			}

			if got := apptest.Files(t, met); got != len(running) {
				t.Errorf("POST %s ran the cleanup stage of the app %d times, want %d", tt.path, got, len(running))
			}

			if got := apptest.Files(t, late); got != 0 {
				t.Errorf("POST %s: the app of %d experiments waited 10s for the others, want none", tt.path, got)
			}

			for _, name := range names {
				now := storedStartTime(t, name)
				if runs := now != ""; runs != tt.restarted || now == started {
					t.Errorf("after POST %s the start time of %s = %q, want a new one %t and not %s",
						tt.path, name, now, tt.restarted, started)
				}
			}

			if tt.forced {
				for _, item := range done.Items {
					var result allStartResult
					if item.Name == tt.busy && (json.Unmarshal(item.Result, &result) != nil || len(result.Warnings) == 0) {
						t.Errorf("POST %s item %s result = %s, want the warnings of its forced stop", tt.path, item.Name, item.Result)
					}
				}
			}

			if tt.busy != "" && !tt.forced {
				if now := storedStartTime(t, tt.busy); now != started {
					t.Errorf("after POST %s the start time of %s = %q, want %s: its stop failed", tt.path, tt.busy, now, started)
				}
			}
		})
	}
}

// The job of POST /experiments/all/stop or POST /experiments/all/restart
// skips an experiment that stopped after the job listed it.
func TestStopAndRestartAllSkipAnExperimentThatStopped(t *testing.T) {
	both := combinedRole(testRole("experiments/stop", "update", "*"), testRole("experiments/start", "update", "*"))
	paths := map[string]string{"stop": "/api/v1/experiments/all/stop", "restart": "/api/v1/experiments/all/restart"}

	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			// the broker takes the progress messages of the stops
			useBroker(t)
			useAllExperiments(t)

			for _, exp := range []string{"other", "up"} {
				experimentStopClearCancelers(t, exp)
			}

			// the job of bob holds the only place, so the job waits in the queue until release closes
			registry := useJobsIn(t, t.TempDir(), job.WithLimits(1, 1))
			release := make(chan struct{})
			startTestJob(t, registry, "bob", "", release, "")

			j := postAllJob(t, both, path, http.StatusAccepted)
			if len(j.Items) == 0 {
				t.Fatalf("POST %s job has no items, want the running experiments", path)
			}

			want := map[string]job.ItemStatus{}

			for _, exp := range itemNames(j) {
				stopped := namedExperiment(t, exp, "")
				if err := store.Update(&stopped); err != nil {
					t.Fatalf("store.Update(experiment %s, stopped) error = %v", exp, err)
				}

				want[exp] = job.ItemSkipped
			}

			close(release)

			got := map[string]job.ItemStatus{}
			for _, item := range waitJob(t, registry, j.ID).Items {
				got[item.Name] = item.Status
			}

			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("POST %s job item statuses mismatch (-want +got):\n%s", path, diff)
			}
		})
	}
}

// eachItemAtOnce fails the item of a call that panics and lets the others
// end. For a job whose ctx is done, it calls nothing and fails, and the job
// ends each item as not finished.
func TestEachItemAtOnce(t *testing.T) {
	names := []string{"calm", "panics"}

	tests := map[string]struct {
		done      bool
		wantErr   error
		wantCalls int32
		// the status and the error of each item
		want map[string]string
	}{
		"an item panics": {
			wantCalls: 2,
			want:      map[string]string{"calm": "succeeded: ", "panics": "failed: the item failed unexpectedly: boom"},
		},
		"the ctx is done": {
			done: true, wantErr: context.Canceled,
			want: map[string]string{"calm": "failed: the item did not finish", "panics": "failed: the item did not finish"},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			registry := useJobs(t)

			ctx, cancel := context.WithCancel(t.Context())
			if tt.done {
				cancel()
			}

			t.Cleanup(cancel)

			var (
				calls atomic.Int32
				errs  = make(chan error, 1)
			)

			j, err := registry.Start(job.Spec{
				Kind: "test", Owner: "alice", Items: names,
				Run: func(_ context.Context, run *job.Run) error {
					errs <- eachItemAtOnce(ctx, run, names, func(name string) {
						calls.Add(1)

						if name == "panics" {
							panic("boom")
						}

						run.ItemSucceeded(name, nil)
					})

					return nil
				},
			})
			if err != nil {
				t.Fatalf("Registry.Start(test job) error = %v", err)
			}

			done := waitJob(t, registry, j.ID)

			if err := <-errs; !errors.Is(err, tt.wantErr) {
				t.Errorf("eachItemAtOnce() error = %v, want %v", err, tt.wantErr)
			}

			if got := calls.Load(); got != tt.wantCalls {
				t.Errorf("eachItemAtOnce() made %d calls, want %d", got, tt.wantCalls)
			}

			got := map[string]string{}
			for _, item := range done.Items {
				got[item.Name] = string(item.Status) + ": " + item.Error
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("eachItemAtOnce() items mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// The item of a stop or a restart of a job on all experiments has as its
// result the warnings and the job of the scheduled runs, if any.
func TestAllStopAndRestartItemResults(t *testing.T) {
	periodic := &job.Job{ID: "p1"}

	tests := map[string]struct {
		got  any
		want any
	}{
		"a stop that warned":         {got: newAllWarnings([]string{"w"}), want: allStartResult{Warnings: []string{"w"}}},
		"a stop with nothing to say": {got: newAllWarnings([]string{}), want: nil},
		"a restart that warned": {
			got: newAllRestartResult(startOutcome{warnings: []string{"w"}}), want: allStartResult{Warnings: []string{"w"}},
		},
		"a restart with scheduled runs": {
			got:  newAllRestartResult(startOutcome{warnings: []string{}, periodic: periodic}),
			want: allStartResult{PeriodicJob: "p1"},
		},
		"a restart with nothing to say": {got: newAllRestartResult(startOutcome{warnings: []string{}}), want: nil},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, tt.got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("item result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// POST /experiments/all/trigger runs the stage in each experiment that the
// role may trigger, the running stage only in running ones, and skips an
// experiment that does not have the app.
func TestTriggerAllExperiments(t *testing.T) {
	tests := map[string]struct {
		role   rbac.Role
		query  string
		status int
		items  []string
	}{
		"the running stage in running experiments": {
			role: testRole("experiments/trigger", "create", "*"), query: "?apps=nosuch", status: http.StatusAccepted,
			items: []string{"up", "other"},
		},
		"another stage in every experiment": {
			role: testRole("experiments/trigger", "create", "*"), query: "?apps=nosuch&stage=configure",
			status: http.StatusAccepted, items: []string{"up", "other", "down", "spare"},
		},
		"another stage by its shorthand": {
			role: testRole("experiments/trigger", "create", "*"), query: "?apps=nosuch&stage=CONFIG",
			status: http.StatusAccepted, items: []string{"up", "other", "down", "spare"},
		},
		"only those the role may trigger": {
			role: testRole("experiments/trigger", "create", "up", "down"), query: "?apps=nosuch",
			status: http.StatusAccepted, items: []string{"up"},
		},
		"no apps": {role: testRole("experiments/trigger", "create", "*"), query: "", status: http.StatusBadRequest},
		"an unknown stage": {
			role: testRole("experiments/trigger", "create", "*"), query: "?apps=a&stage=fly", status: http.StatusBadRequest,
		},
		"no trigger permission": {role: testRole("experiments", "list", "*"), query: "?apps=a", status: http.StatusForbidden},
		"only for other experiments": {
			role: testRole("experiments/trigger", "create", "elsewhere"), query: "?apps=a", status: http.StatusForbidden,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			useAllExperiments(t)

			registry := useJobs(t)

			j := postAllJob(t, tt.role, "/api/v1/experiments/all/trigger"+tt.query, tt.status)
			if tt.status != http.StatusAccepted {
				return
			}

			if j.Kind != job.KindExperimentsTrigger {
				t.Errorf("trigger all job kind %q, want %q", j.Kind, job.KindExperimentsTrigger)
			}

			done := waitJob(t, registry, j.ID)

			if diff := cmp.Diff(tt.items, itemNames(done)); diff != "" {
				t.Errorf("trigger all job items mismatch (-want +got):\n%s", diff)
			}

			for _, item := range done.Items {
				if item.Status != job.ItemSkipped {
					t.Errorf("trigger all item %s = %s, want skipped: the experiment has no app nosuch", item.Name, item.Status)
				}
			}
		})
	}
}

// A finished start all, stop all, restart all or trigger all job audits each
// experiment it acted on or failed to act on, as the user who asked for it.
func TestAuditExperimentsJob(t *testing.T) {
	events := captureAudit(t)

	auditExperimentsJob(job.Job{
		ID: "j1", Kind: job.KindExperimentsStart, Owner: "alice",
		Params: map[string]string{"treatMinimegaErrorsAsWarnings": "true", "honorRunPeriodically": "false"},
		Items: []job.Item{
			{Name: "a", Status: job.ItemSucceeded},
			{Name: "b", Status: job.ItemFailed, Error: "boom"},
			{Name: "c", Status: job.ItemSkipped},
		},
	})

	auditExperimentsJob(job.Job{
		ID: "j2", Kind: job.KindExperimentsTrigger, Owner: "alice", Params: map[string]string{"stage": "running", "apps": "x"},
		Items: []job.Item{{Name: "a", Status: job.ItemCanceled}},
	})

	// a start, a stop or a restart is audited with the options of its job
	auditExperimentsJob(job.Job{
		ID: "j3", Kind: job.KindExperimentsStop, Owner: "alice",
		Params: map[string]string{"force": "true", "keepInjectionSnapshots": "true"},
		Items:  []job.Item{{Name: "a", Status: job.ItemSucceeded}, {Name: "b", Status: job.ItemFailed, Error: "boom"}},
	})

	auditExperimentsJob(job.Job{
		ID: "j4", Kind: job.KindExperimentsRestart, Owner: "alice",
		Params: map[string]string{
			"force": "true", "treatMinimegaErrorsAsWarnings": "true", "vlanMin": "200", "vlanMax": "300",
		},
		Items: []job.Item{{Name: "a", Status: job.ItemSucceeded}, {Name: "b", Status: job.ItemFailed, Error: "boom"}},
	})

	got := events()

	for _, outcome := range []string{"success", "failure"} {
		name := map[string]string{"success": "a", "failure": "b"}[outcome]

		wantAudit(t, got, "experiment-stop", outcome, map[string]any{
			"user.name": "alice", "phenix.experiment.name": name, "phenix.job.id": "j3",
			"phenix.experiment.force": true, "phenix.experiment.keep_injection_snapshots": true,
		})
		wantAudit(t, got, "experiment-restart", outcome, map[string]any{
			"user.name": "alice", "phenix.experiment.name": name, "phenix.job.id": "j4",
			"phenix.experiment.force": true, "phenix.start.mm_errors_as_warnings": true,
			"phenix.start.vlan_min": 200, "phenix.start.vlan_max": 300,
		})
	}

	wantAudit(t, got, "experiment-start", "success", map[string]any{
		"user.name": "alice", "phenix.experiment.name": "a", "phenix.job.id": "j1",
		"phenix.start.mm_errors_as_warnings": true, "phenix.start.honor_run_periodically": false,
	})
	wantAudit(t, got, "experiment-start", "failure", map[string]any{"phenix.experiment.name": "b"})
	wantAudit(t, got, "app-trigger", "failure", map[string]any{
		"phenix.experiment.name": "a", "phenix.app.stage": "running", "phenix.job.id": "j2",
	})

	skipped := map[string]any{"phenix.experiment.name": "c"}
	if n := countAudit(got, "experiment-start", "success", skipped) + countAudit(got, "experiment-start", "failure", skipped); n != 0 {
		t.Errorf("start all job audited the skipped experiment c %d times, want none", n)
	}
}
