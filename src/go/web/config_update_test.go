package web

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/experiment"
	"phenix/api/workflow"
	"phenix/app"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	bdoc "phenix/types/builder"
	ifaces "phenix/types/interfaces"
	"phenix/web/cache"
	"phenix/web/weberror"
)

// Each API route that updates an experiment config answers 409 while the stored experiment runs or starts, though
// the body has no status, and leaves the stored config as it was.
func TestAPIRefusesToUpdateABusyExperiment(t *testing.T) { //nolint:paralleltest // replaces package globals
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}

	routes := []struct {
		name    string
		handler func(http.ResponseWriter, *http.Request) error
		method  string
		target  string
		vars    map[string]string
	}{
		{
			name: "PUT /configs/experiment/lab", handler: UpdateConfig, method: http.MethodPut,
			target: "/api/v1/configs/experiment/lab", vars: map[string]string{"kind": "experiment", "name": "lab"},
		},
		{
			name: "POST /workflow/configs/main", handler: WorkflowUpsertConfig, method: http.MethodPost,
			target: "/api/v1/workflow/configs/main", vars: map[string]string{"branch": "main"},
		},
	}

	states := []struct {
		name   string
		status map[string]any
		want   string
	}{
		{name: "running", status: map[string]any{"startTime": "2026-01-01T00:00:00Z"}, want: "cannot update running experiment"},
		{
			name: "starting",
			status: map[string]any{
				"starting": map[string]any{"since": "2026-01-01T00:00:00Z", "pid": os.Getpid(), "host": host},
			},
			want: "experiment lab is already starting",
		},
	}

	for _, rt := range routes {
		for _, state := range states {
			t.Run(rt.name+", "+state.name, func(t *testing.T) {
				base, _ := useBaseDirTest(t)

				c, err := store.DecodeConfigJSON([]byte(baseDirExperimentJSON(base + "/experiments/lab")))
				if err != nil {
					t.Fatal(err)
				}

				c.Status = state.status

				if err := store.Create(c); err != nil {
					t.Fatal(err)
				}

				rec := serveBaseDirTest(rt.handler, rt.method, rt.target, rt.vars, baseDirExperimentJSON(base+"/experiments/new"))

				if rec.Code != http.StatusConflict || responseCode(rec) != weberror.CodeConflict {
					t.Errorf("%s = %d %q, want 409 %q", rt.name, rec.Code, responseCode(rec), weberror.CodeConflict)
				}

				if !strings.Contains(rec.Body.String(), state.want) {
					t.Errorf("%s body = %s, want it to contain %q", rt.name, rec.Body, state.want)
				}

				stored, err := store.NewConfig("experiment/lab")
				if err != nil {
					t.Fatal(err)
				}

				if err := store.Get(stored); err != nil {
					t.Fatal(err)
				}

				if got := stored.Spec["baseDir"]; got != base+"/experiments/lab" || len(stored.Status) == 0 {
					t.Errorf("stored baseDir = %v and status = %v after the refused update, want them unchanged", got, stored.Status)
				}
			})
		}
	}
}

// A publish whose experiment update is refused, because the experiment runs, starts or changed meanwhile, answers 409.
func TestBuilderPublishRefusedByTheConfigHook(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bdoc.Issue
	}{
		{
			name: "running", err: experiment.ErrUpdateRunning,
			want: bdoc.NewIssue(bdoc.CodePublishExperimentRunning, "",
				"experiment publication failed: phenix cannot update a running experiment"),
		},
		{
			name: "starting", err: &experiment.StartingError{Name: "exp"},
			want: bdoc.NewIssue(bdoc.CodePublishStageFailed, "", "experiment publication failed: experiment already starting"),
		},
		{
			name: "changed meanwhile", err: store.ErrConflict,
			want: bdoc.NewIssue(bdoc.CodePublishStageFailed, "", "experiment publication failed"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			harness := newBuilderHarness(t, labExperimentFixture(t)...)
			document := generateBuilderDocument(t, harness, "Experiment/exp")
			draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document, "Experiment/exp"), document, "bb")

			harness.reroute(func(api *builderAPI) {
				update := api.publish.updateConfig
				api.publish.updateConfig = func(name string, c *store.Config) error {
					if c.Kind == kindExperiment {
						return fmt.Errorf("calling config hook: %w", tt.err)
					}

					return update(name, c)
				}
			})

			got, _ := publishBuilderDraft(t, harness, draft,
				`{"mode":"topology-experiment","topology":{"name":"lab","action":"update"},`+
					`"experiment":{"name":"exp","action":"update"}}`, http.StatusConflict)

			if diff := cmp.Diff([]bdoc.Issue{tt.want}, got.Errors); diff != "" {
				t.Errorf("publishing to exp: errors mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A publish that updates an experiment while this server starts it answers 409 and names the lock.
func TestBuilderPublishToALockedExperiment(t *testing.T) { //nolint:paralleltest // holds the lock of the experiment
	harness := newBuilderHarness(t, labExperimentFixture(t)...)
	document := generateBuilderDocument(t, harness, "Experiment/exp")
	draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document, "Experiment/exp"), document, "bb")

	harness.reroute(func(api *builderAPI) { api.publish.lockExperiment = newBuilderPublishOps().lockExperiment })

	if err := cache.LockExperimentForStarting("exp"); err != nil {
		t.Fatalf("cache.LockExperimentForStarting(exp) error = %v", err)
	}

	t.Cleanup(func() { cache.UnlockExperiment("exp") })

	got, _ := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology-experiment","topology":{"name":"lab","action":"update"},`+
			`"experiment":{"name":"exp","action":"update"}}`, http.StatusConflict)

	want := []bdoc.Issue{bdoc.NewIssue(bdoc.CodePublishStageFailed, "",
		"experiment publication failed: experiment exp is locked with status starting")}
	if diff := cmp.Diff(want, got.Errors); diff != "" {
		t.Errorf("publishing to exp: errors mismatch (-want +got):\n%s", diff)
	}
}

// configureApp is a user app whose configure stage calls configure.
type configureApp struct {
	app.App

	name      string
	configure func() error
}

func (a *configureApp) Init(...app.Option) error                           { return nil }
func (a *configureApp) Name() string                                       { return a.name }
func (a *configureApp) Configure(context.Context, *types.Experiment) error { return a.configure() }

// startStored stores a start time in the status of experiment lab, as a start by another process does.
func startStored() error {
	exp := types.NewExperiment(store.ConfigMetadata{Name: "lab"})

	return exp.UpdateStatus(func(s ifaces.ExperimentStatus) { s.SetStartTime("2026-01-01T00:00:00Z") }) //nolint:wrapcheck // test helper
}

// useStartingApp registers a user app whose configure stage starts experiment lab, and returns its name.
func useStartingApp(t *testing.T) string {
	t.Helper()

	// the registry keeps each name, so each run (-count) registers a new one
	name := "test-configure-start-" + strings.ToLower(rand.Text())
	if err := app.RegisterUserApp(name, func() app.App { return &configureApp{name: name, configure: startStored} }); err != nil {
		t.Fatalf("app.RegisterUserApp(%s) error = %v", name, err)
	}

	return name
}

// storedLab returns the stored experiment lab.
func storedLab(t *testing.T) *store.Config {
	t.Helper()

	c, _ := store.NewConfig("experiment/lab")
	if err := store.Get(c); err != nil {
		t.Fatalf("store.Get(experiment/lab) error = %v", err)
	}

	return c
}

// A config update answers 409 when another process starts the experiment while its apps are configured.
func TestUpdateConfigStartedWhileReconfigured(t *testing.T) { //nolint:paralleltest // replaces package globals
	base, _ := useBaseDirTest(t)

	body := baseDirExperimentJSON(base + "/experiments/lab")
	useTestStore(t, *mustDecodeConfig(t, body))

	body = strings.Replace(body, `"spec":{`, `"spec":{"scenario":{"apps":[{"name":"`+useStartingApp(t)+`"}]},`, 1)
	rec := serveBaseDirTest(UpdateConfig, http.MethodPut, "/api/v1/configs/experiment/lab",
		map[string]string{"kind": "experiment", "name": "lab"}, body)

	if rec.Code != http.StatusConflict || responseCode(rec) != weberror.CodeConflict {
		t.Errorf("PUT /configs/experiment/lab = %d %s, want 409 %q", rec.Code, rec.Body, weberror.CodeConflict)
	}

	if got := storedLab(t).Status["startTime"]; got != "2026-01-01T00:00:00Z" {
		t.Errorf("stored start time after the update = %v, want it kept", got)
	}
}

// changeBeforeUpdateStore annotates experiment lab just before an update of it reaches the store, once skip updates of
// it did. That is a change by another process that is not a start.
type changeBeforeUpdateStore struct {
	store.Store

	skip    int
	changed bool
}

func (s *changeBeforeUpdateStore) Update(c *store.Config) error {
	if s.changed || c.FullName() != "Experiment/lab" {
		return s.Store.Update(c) //nolint:wrapcheck // test double
	}

	if s.skip > 0 {
		s.skip--

		return s.Store.Update(c) //nolint:wrapcheck // test double
	}

	s.changed = true

	other, _ := store.NewConfig("experiment/lab")
	if err := s.Get(other); err != nil {
		return err //nolint:wrapcheck // test double
	}

	if other.Metadata.Annotations == nil {
		other.Metadata.Annotations = store.Annotations{}
	}

	other.Metadata.Annotations["note"] = "other"

	return errors.Join(s.Store.Update(other), s.Store.Update(c))
}

// A config update answers 412 with the current revision when another process changes the experiment as the reconfigured
// experiment is stored.
func TestUpdateConfigChangedWhileReconfigured(t *testing.T) { //nolint:paralleltest // replaces package globals
	base, _ := useBaseDirTest(t)
	storetest.Use(t, &changeBeforeUpdateStore{Store: storetest.NewBolt(t), skip: 1})

	body := baseDirExperimentJSON(base + "/experiments/lab")
	if err := store.Create(mustDecodeConfig(t, body)); err != nil {
		t.Fatalf("store.Create(experiment/lab) error = %v", err)
	}

	rec := serveBaseDirTest(UpdateConfig, http.MethodPut, "/api/v1/configs/experiment/lab",
		map[string]string{"kind": "experiment", "name": "lab"}, body)

	got := decodeWorkflowError(t, rec, http.StatusPreconditionFailed)
	stored := storedLab(t)

	if want := strconv.FormatUint(stored.Metadata.Revision, 10); got.Metadata["revision"] != want {
		t.Errorf("PUT /configs/experiment/lab revision = %q, want %q", got.Metadata["revision"], want)
	}

	if stored.Metadata.Annotations["note"] != "other" {
		t.Errorf("annotations of the stored experiment = %v, want the change of the other process kept", stored.Metadata.Annotations)
	}
}

func mustDecodeConfig(t *testing.T, body string) *store.Config {
	t.Helper()

	c, err := store.DecodeConfigJSON([]byte(body))
	if err != nil {
		t.Fatalf("store.DecodeConfigJSON(%s) error = %v", body, err)
	}

	return c
}

// A PUT that renames a config, or changes its kind, to that of another stored config answers 409 and changes neither.
func TestUpdateConfigRefusesATakenName(t *testing.T) { //nolint:paralleltest // replaces the store
	useRevisionTestStore(t)

	taken := mustDecodeConfig(t, renamedTopology("other"))
	taken.Metadata.Annotations = store.Annotations{"note": "other"}

	if err := store.Create(taken); err != nil {
		t.Fatalf("store.Create(topology/other) error = %v", err)
	}

	rec := serveBaseDirTest(UpdateConfig, http.MethodPut, "/api/v1/configs/topology/demo",
		map[string]string{"kind": "topology", "name": "demo"}, renamedTopology("other"))

	if rec.Code != http.StatusConflict || responseCode(rec) != weberror.CodeConflict ||
		!strings.Contains(rec.Body.String(), "Topology/demo to Topology/other") {
		t.Errorf("PUT topology/demo renamed other = %d %s, want 409 %q naming both", rec.Code, rec.Body, weberror.CodeConflict)
	}

	got, _ := store.NewConfig("topology/other")
	if err := store.Get(got); err != nil || got.Metadata.Annotations["note"] != "other" || !isStored("topology/demo") {
		t.Errorf("topology/other after the update = %+v, error %v, want it and topology/demo unchanged", got.Metadata, err)
	}
}

// startAfterListStore changes the status of experiment lab after the first list of the configs, which plans an apply.
type startAfterListStore struct {
	store.Store

	start func() error
}

func (s *startAfterListStore) List(kinds ...string) (store.Configs, error) {
	configs, err := s.Store.List(kinds...)
	if start := s.start; err == nil && start != nil {
		s.start = nil
		err = start()
	}

	return configs, err //nolint:wrapcheck // test double
}

// applyTopoToLab applies a workflow that gives the experiment of branch main the topology topo.
func applyTopoToLab(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()

	body := workflowTestYAML("  auto:\n    restart: false\n  topology: topo\n")

	return serveApplyWorkflow(t, applyWorkflowRequest(workflowTestRole(true), "", mimeYAML, strings.NewReader(body)))
}

// A workflow apply answers 409 when another process changes the experiment, but does not start it, as phenix stores the
// new settings, which are then not stored, or the reconfigured experiment.
func TestApplyWorkflowConflictsWithAnotherChange(t *testing.T) { //nolint:paralleltest // replaces package globals
	for _, tt := range []struct {
		name         string
		skip         int
		message      string
		wantTopology string
	}{
		{name: "as the settings are stored", message: "unable to write updated experiment lab"},
		{
			name: "as the reconfigured experiment is stored", skip: 1,
			message: "unable to reconfigure updated experiment lab", wantTopology: "topo",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			storetest.Use(t, &changeBeforeUpdateStore{Store: storetest.NewBolt(t), skip: tt.skip})

			lab := mustDecodeConfig(t, baseDirExperimentJSON(t.TempDir()+"/lab"))
			lab.Metadata.Annotations = store.Annotations{workflow.BranchAnnotation: "main"}

			for _, c := range []*store.Config{mustDecodeConfig(t, renamedTopology("topo")), lab} {
				if err := store.Create(c); err != nil {
					t.Fatalf("store.Create(%s) error = %v", c.FullName(), err)
				}
			}

			assertWorkflowError(t, applyTopoToLab(t), http.StatusConflict, tt.message, store.ErrConflict.Error())

			got := storedLab(t).Metadata.Annotations
			if got["topology"] != tt.wantTopology || got["note"] != "other" {
				t.Errorf("annotations of the stored experiment = %v, want topology %q and the note of the other process",
					got, tt.wantTopology)
			}
		})
	}
}

// A workflow apply answers 409 for an experiment that starts, or that another process starts after the plan, and does
// not change it. A start while the apps are configured is a 409 too, and is kept.
func TestApplyWorkflowRefusesABusyExperiment(t *testing.T) { //nolint:paralleltest // replaces package globals
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}

	marker := map[string]any{"since": "2026-01-01T00:00:00Z", "pid": float64(os.Getpid()), "host": host}

	const write, reconfigure = "unable to write updated experiment lab", "unable to reconfigure updated experiment lab"

	tests := []struct {
		name          string
		status        map[string]any
		start         func() error
		app           bool
		message       string
		cause         string
		wantTopology  string
		wantStatusKey string
	}{
		{
			name: "starting", status: map[string]any{"startTime": "", "starting": marker},
			message: write, cause: "experiment lab is already starting", wantStatusKey: "starting",
		},
		{
			name: "started after the plan", status: map[string]any{"startTime": ""}, start: startStored,
			message: write, cause: "cannot update running experiment", wantStatusKey: "startTime",
		},
		{
			name: "started while the apps are configured", status: map[string]any{"startTime": ""}, app: true,
			message: reconfigure, cause: "cannot update running experiment", wantTopology: "topo", wantStatusKey: "startTime",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storetest.Use(t, &startAfterListStore{Store: storetest.NewBolt(t), start: tt.start})

			lab := mustDecodeConfig(t, baseDirExperimentJSON(t.TempDir()+"/lab"))
			lab.Metadata.Annotations = store.Annotations{workflow.BranchAnnotation: "main"}
			lab.Status = maps.Clone(tt.status)

			if tt.app {
				lab.Spec["scenario"] = map[string]any{"apps": []any{map[string]any{"name": useStartingApp(t)}}}
			}

			for _, c := range []*store.Config{mustDecodeConfig(t, renamedTopology("topo")), lab} {
				if err := store.Create(c); err != nil {
					t.Fatalf("store.Create(%s) error = %v", c.FullName(), err)
				}
			}

			assertWorkflowError(t, applyTopoToLab(t), http.StatusConflict, tt.message, tt.cause)

			stored := storedLab(t)

			if got := stored.Metadata.Annotations["topology"]; got != tt.wantTopology {
				t.Errorf("topology annotation of the stored experiment = %q, want %q", got, tt.wantTopology)
			}

			if v := stored.Status[tt.wantStatusKey]; v == nil || v == "" {
				t.Errorf("stored status after the apply = %v, want it to keep %s", stored.Status, tt.wantStatusKey)
			}
		})
	}
}
