package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	gocmp "github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/api/workflow"
	"phenix/store"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// markedTestConfig returns the stored config named name, as Kind/name, that a
// workflow stored for branch, or that no workflow stored when branch is empty.
func markedTestConfig(name, branch string, includes ...string) store.Config {
	key, _ := store.NewConfig(name)
	key.Metadata.Revision = 1

	key.Spec = map[string]any{}
	if key.Kind == "Topology" {
		key.Spec = map[string]any{"includeTopologies": includes, "nodes": []any{}}
	}

	if branch != "" {
		key.Metadata.Annotations = store.Annotations{workflow.BranchAnnotation: branch}
	}

	return *key
}

// configUserExperiment returns the stored experiment name, mapped to no
// branch, made from the stored topology and scenario.
func configUserExperiment(name, topology, scenario string) store.Config {
	c := workflowTestExperiment(name, "", false)
	c.Metadata.Annotations = store.Annotations{"topology": topology, "scenario": scenario}
	c.Spec = map[string]any{"experimentName": name, "topology": map[string]any{"nodes": []any{}}}

	return c
}

// storedNames returns the sorted full names of the stored configs.
func storedNames(t *testing.T) []string {
	t.Helper()

	configs, err := store.List("Topology", "Scenario", "Image", "Experiment")
	if err != nil {
		t.Fatalf("store.List() error = %v", err)
	}

	names := make([]string, 0, len(configs))
	for _, c := range configs {
		names = append(names, c.FullName())
	}

	slices.Sort(names)

	return names
}

// useDeleteConfigs stores the experiment lab, mapped to the branch lab and made
// from the topology and the scenario lab, and configs in a new test store.
func useDeleteConfigs(t *testing.T, configs ...store.Config) {
	t.Helper()

	useBaseDirTest(t)
	useInjectsBase(t, "/phenix/injects")

	lab := workflowLabExperiment(false)
	lab.Metadata.Annotations["topology"], lab.Metadata.Annotations["scenario"] = "lab", "lab"
	createWorkflowTestConfig(t, lab)

	for _, c := range configs {
		createWorkflowTestConfig(t, c)
	}
}

// configAudit returns the outcome and the name of each config-delete event,
// and checks that each one names the branch lab.
func configAudit(t *testing.T, events []auditEvent) []string {
	t.Helper()

	var got []string

	for _, e := range events {
		if e["event.action"] != "config-delete" {
			continue
		}

		if e["phenix.workflow.branch"] != "lab" {
			t.Errorf("config-delete event = %v, want phenix.workflow.branch lab", e)
		}

		outcome, _ := e["event.outcome"].(string)
		name, _ := e["phenix.config.name"].(string)
		got = append(got, outcome+" "+name)
	}

	return got
}

// TestDeleteWorkflowConfigs checks that configs=true deletes the configs that
// a workflow stored for the branch, and keeps the ones of other branches,
// those without a mark, and those that another experiment uses. A dry run
// answers the same and changes nothing.
func TestDeleteWorkflowConfigs(t *testing.T) { //nolint:paralleltest // replaces package globals
	stored := []store.Config{
		markedTestConfig("Topology/lab", "lab", "site"),
		markedTestConfig("Topology/site", "lab"),
		markedTestConfig("Scenario/lab", "lab"),
		markedTestConfig("Image/lab", "lab"),
		markedTestConfig("Topology/shared", "lab", "nested"),
		markedTestConfig("Topology/nested", "lab"),
		markedTestConfig("Scenario/shared", "lab"),
		markedTestConfig("Topology/dev", "dev"),
		markedTestConfig("Topology/plain", ""),
		configUserExperiment("other", "shared", "shared"),
		configUserExperiment("second", "nested", ""),
	}

	all := []string{
		"Experiment/lab", "Experiment/other", "Experiment/second", "Image/lab", "Scenario/lab", "Scenario/shared",
		"Topology/dev", "Topology/lab", "Topology/nested", "Topology/plain", "Topology/shared", "Topology/site",
	}
	removed := []string{"Image/lab", "Scenario/lab", "Topology/lab", "Topology/site"}

	kept := func(config string, users ...any) map[string]any {
		return map[string]any{"config": config, "usedBy": users, "usedByHidden": false}
	}

	tests := []struct {
		name, query  string
		dryRun       bool
		noExperiment bool
		wantConfigs  bool
	}{
		{name: "configs", query: "configs=true", wantConfigs: true},
		{name: "configs, dry run", query: "configs=true&dryRun=true", dryRun: true, wantConfigs: true},
		{name: "configs, no experiment mapped", query: "configs=true", noExperiment: true, wantConfigs: true},
		{name: "configs, no experiment mapped, dry run", query: "configs=1&dryRun=1", dryRun: true, noExperiment: true, wantConfigs: true},
		{name: "no configs", query: ""},
		{name: "configs false", query: "configs=false"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useDeleteConfigs(t, stored...)

			before, exp := slices.Clone(all), "lab"

			if tt.noExperiment {
				before, exp = before[1:], ""

				key, _ := store.NewConfig("experiment/lab")
				if err := store.Delete(key); err != nil {
					t.Fatalf("store.Delete(experiment/lab) error = %v", err)
				}
			}

			broadcasts := brokerBroadcasts(t, "config")
			events := captureAudit(t)
			rec := serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "lab", tt.query))

			want := deleteResultBody("lab", tt.dryRun, exp, false, "/phenix/injects/lab")
			if tt.wantConfigs {
				want["configs"] = []any{"Image/lab", "Scenario/lab", "Topology/lab", "Topology/site"}
				want["configsKept"] = []any{
					kept("Scenario/shared", "other"), kept("Topology/nested", "other", "second"), kept("Topology/shared", "other"),
				}
			}

			if diff := gocmp.Diff(want, decodeDeleteResult(t, rec)); diff != "" {
				t.Errorf("DeleteWorkflow body mismatch (-want +got):\n%s", diff)
			}

			var wantAudits, wantBroadcasts []string

			wantStored := slices.DeleteFunc(slices.Clone(before), func(name string) bool {
				return !tt.dryRun && (name == "Experiment/lab" || tt.wantConfigs && slices.Contains(removed, name))
			})

			if tt.wantConfigs && !tt.dryRun {
				for _, name := range removed {
					wantAudits = append(wantAudits, "success "+name)
					wantBroadcasts = append(wantBroadcasts, "config "+name+" delete")
				}
			}

			if diff := gocmp.Diff(wantStored, storedNames(t)); diff != "" {
				t.Errorf("stored configs mismatch (-want +got):\n%s", diff)
			}

			if diff := gocmp.Diff(wantAudits, configAudit(t, events())); diff != "" {
				t.Errorf("config-delete audit events mismatch (-want +got):\n%s", diff)
			}

			waitBroadcasts(t, broadcasts, wantBroadcasts)
		})
	}
}

// TestDeleteWorkflowNeedsTheConfigPermissions checks that the role must be
// allowed to delete each config stored for the branch, also one that the
// delete keeps, before anything changes and on a dry run too. The refusal
// names no config; the audit record does.
func TestDeleteWorkflowNeedsTheConfigPermissions(t *testing.T) { //nolint:paralleltest // replaces package globals
	base := combinedRole(testRole("workflow", "delete"), testRole("experiments", "delete", "lab"))
	remove := func(names ...string) rbac.Role { return combinedRole(base, testRole("configs", "delete", names...)) }

	tests := []struct {
		name    string
		role    rbac.Role
		refused string // the config in the audit record; "" when the role may delete
	}{
		{name: "no config permission", role: base, refused: "Scenario/secret"},
		{name: "one of two", role: remove("Scenario/secret"), refused: "Topology/used"},
		{name: "each one", role: remove("Scenario/secret", "Topology/used")},
	}

	for _, tt := range tests {
		for _, query := range []string{"configs=true", "configs=true&dryRun=true"} {
			t.Run(tt.name+", "+query, func(t *testing.T) {
				useDeleteConfigs(t,
					markedTestConfig("Scenario/secret", "lab"), markedTestConfig("Topology/used", "lab"),
					markedTestConfig("Topology/dev", "dev"), configUserExperiment("other", "used", ""),
				)

				before := storedNames(t)
				events := captureAudit(t)
				rec := serveDeleteWorkflow(t, deleteWorkflowRequest(tt.role, "lab", query))

				if tt.refused == "" {
					want := []any{map[string]any{"config": "Topology/used", "usedBy": []any{}, "usedByHidden": true}}
					if diff := gocmp.Diff(want, decodeDeleteResult(t, rec)["configsKept"]); diff != "" {
						t.Errorf("DeleteWorkflow configsKept mismatch (-want +got):\n%s", diff)
					}

					return
				}

				if body := rec.Body.String(); strings.Contains(body, "secret") || strings.Contains(body, "used") {
					t.Errorf("DeleteWorkflow body = %s, want no config name", body)
				}

				decodeWorkflowError(t, rec, http.StatusForbidden)

				got := wantAudit(t, events(), "workflow-delete", "failure", map[string]any{
					"event.reason": "forbidden", "phenix.workflow.branch": "lab", "phenix.config.name": tt.refused,
				})
				if exp, ok := got["phenix.experiment.name"]; ok {
					t.Errorf("workflow-delete event names the experiment %v, want only the refused config", exp)
				}

				if diff := gocmp.Diff(before, storedNames(t)); diff != "" {
					t.Errorf("a refused delete changed the store (-before +after):\n%s", diff)
				}
			})
		}
	}
}

// TestDeleteWorkflowConfigsChangedMeanwhile checks a delete whose configs or
// experiments another request changes after the plan. Each hook runs once the
// request has its first list of the kind.
func TestDeleteWorkflowConfigsChangedMeanwhile(t *testing.T) { //nolint:paralleltest // replaces package globals
	update := func(t *testing.T, c store.Config) {
		t.Helper()

		if err := store.Update(&c); err != nil {
			t.Errorf("store.Update(%s) error = %v", c.FullName(), err)
		}
	}

	tests := []struct {
		name    string
		kind    string // the kind whose list runs the hook
		skip    int    // the lists of kind before that one
		hook    func(t *testing.T)
		configs []any
		kept    []any
		stored  []string
	}{
		{
			name: "a new experiment uses the topology", kind: "Experiment",
			hook:    func(t *testing.T) { t.Helper(); createWorkflowTestConfig(t, configUserExperiment("new", "lab", "")) },
			configs: []any{"Scenario/lab"},
			kept:    []any{map[string]any{"config": "Topology/lab", "usedBy": []any{"new"}, "usedByHidden": false}},
			stored:  []string{"Experiment/new", "Topology/lab"},
		},
		{
			name: "another branch stored the topology", kind: "Topology",
			hook:    func(t *testing.T) { t.Helper(); update(t, markedTestConfig("Topology/lab", "dev")) },
			configs: []any{"Scenario/lab"}, stored: []string{"Topology/lab"},
		},
		{
			name: "a config stored since then", kind: "Topology",
			hook:    func(t *testing.T) { t.Helper(); createWorkflowTestConfig(t, markedTestConfig("Topology/new", "lab")) },
			configs: []any{"Scenario/lab", "Topology/lab"}, stored: []string{"Topology/new"},
		},
		{
			name: "another request deleted the topology", kind: "Topology", skip: 1,
			hook: func(t *testing.T) {
				t.Helper()

				key, _ := store.NewConfig("topology/lab")
				if err := store.Delete(key); err != nil {
					t.Errorf("store.Delete(topology/lab) error = %v", err)
				}
			},
			configs: []any{"Scenario/lab"}, stored: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useDeleteConfigs(t, markedTestConfig("Scenario/lab", "lab"), markedTestConfig("Topology/lab", "lab"))
			afterStoreLists(t, tt.kind, append(make([]func(), tt.skip), func() { tt.hook(t) })...)

			rec := serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "lab", "configs=true"))
			got := decodeDeleteResult(t, rec)

			if diff := gocmp.Diff(tt.configs, got["configs"]); diff != "" {
				t.Errorf("DeleteWorkflow configs mismatch (-want +got):\n%s", diff)
			}

			if diff := gocmp.Diff(tt.kept, got["configsKept"], cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("DeleteWorkflow configsKept mismatch (-want +got):\n%s", diff)
			}

			if diff := gocmp.Diff(tt.stored, storedNames(t)); diff != "" {
				t.Errorf("stored configs mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDeleteWorkflowConfigsFail checks that a delete that fails at the configs
// answers 500, which the client reads as a delete that can have changed
// something, and says what it deleted.
func TestDeleteWorkflowConfigsFail(t *testing.T) { //nolint:paralleltest // replaces package globals
	disk := errors.New("disk busy")

	tests := []struct {
		name         string
		fail         func(t *testing.T)
		noExperiment bool
		want         string
		audits       []string
		stored       []string
	}{
		{
			name: "first list of the configs",
			fail: func(t *testing.T) { t.Helper(); failTestStore(t, "list", "Topology", disk) },
			want: "unable to get list of configs", stored: []string{"Experiment/lab", "Scenario/lab", "Topology/lab"},
		},
		{
			name: "list after the delete of the experiment",
			fail: func(t *testing.T) {
				t.Helper()
				afterStoreLists(t, "Topology", func() { failTestStoreOnce(t, "list", "Topology", disk) })
			},
			want: "phenix deleted experiment lab, but it cannot tell which experiments use the configs; " +
				"send the delete again",
			stored: []string{"Scenario/lab", "Topology/lab"},
		},
		{
			name: "delete of the topology",
			fail: func(t *testing.T) { t.Helper(); failTestStore(t, "delete", "Topology", disk) },
			want: "phenix deleted experiment lab, config Scenario/lab, but it could not delete config Topology/lab; " +
				"send the delete again",
			audits: []string{"success Scenario/lab", "failure Topology/lab"}, stored: []string{"Topology/lab"},
		},
		{
			name: "delete of the scenario",
			fail: func(t *testing.T) { t.Helper(); failTestStore(t, "delete", "Scenario", disk) },
			want: "phenix deleted experiment lab, config Topology/lab, but it could not delete config Scenario/lab; " +
				"send the delete again",
			audits: []string{"failure Scenario/lab", "success Topology/lab"}, stored: []string{"Scenario/lab"},
		},
		{
			name: "another request changed the topology", noExperiment: true,
			fail: func(t *testing.T) {
				t.Helper()
				afterStoreLists(t, "Topology", nil, func() {
					c := markedTestConfig("Topology/lab", "lab")
					c.Metadata.Revision = 2

					if err := store.Update(&c); err != nil {
						t.Errorf("store.Update(Topology/lab) error = %v", err)
					}
				})
			},
			want:   "phenix deleted config Scenario/lab, but it could not delete config Topology/lab; send the delete again",
			audits: []string{"success Scenario/lab", "failure Topology/lab"}, stored: []string{"Topology/lab"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useDeleteConfigs(t, markedTestConfig("Scenario/lab", "lab"), markedTestConfig("Topology/lab", "lab"))

			if tt.noExperiment {
				key, _ := store.NewConfig("experiment/lab")
				if err := store.Delete(key); err != nil {
					t.Fatalf("store.Delete(experiment/lab) error = %v", err)
				}
			}

			tt.fail(t)

			events := captureAudit(t)
			rec := serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "lab", "configs=true"))

			if got := decodeWorkflowError(t, rec, http.StatusInternalServerError).Message; got != tt.want {
				t.Errorf("DeleteWorkflow message = %q, want %q", got, tt.want)
			}

			if diff := gocmp.Diff(tt.audits, configAudit(t, events())); diff != "" {
				t.Errorf("config-delete audit events mismatch (-want +got):\n%s", diff)
			}

			wantAudit(t, events(), "workflow-delete", "failure", map[string]any{"phenix.workflow.branch": "lab"})

			s, _ := store.DefaultStore.(*testStore)
			s.mu.Lock()
			s.fail = nil
			s.mu.Unlock()

			if diff := gocmp.Diff(tt.stored, storedNames(t)); diff != "" {
				t.Errorf("stored configs mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDeleteWorkflowConfigsUnknownUsers checks that a delete keeps each config
// when the store cannot read a topology of another experiment, whose includes
// are then unknown. The answer names no config.
func TestDeleteWorkflowConfigsUnknownUsers(t *testing.T) { //nolint:paralleltest // replaces package globals
	all := []string{"Experiment/lab", "Experiment/other", "Topology/lab", "Topology/nested", "Topology/shared"}

	tests := []struct {
		query, want string
		stored      []string
	}{
		{query: "configs=true&dryRun=true", want: "phenix deleted nothing", stored: all},
		{query: "configs=true", want: "phenix deleted experiment lab", stored: all[1:]},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			useDeleteConfigs(t,
				markedTestConfig("Topology/lab", "lab"), markedTestConfig("Topology/nested", "lab"),
				markedTestConfig("Topology/shared", "", "nested"), configUserExperiment("other", "shared", ""),
			)
			failTestStoreOnce(t, "get", "Topology", errors.New("shared: disk busy"))

			rec := serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "lab", tt.query))
			if body := rec.Body.String(); strings.Contains(body, "shared") {
				t.Errorf("DeleteWorkflow body = %s, want no config name", body)
			}

			want := tt.want + ", but it cannot tell which experiments use the configs; send the delete again"
			if got := decodeWorkflowError(t, rec, http.StatusInternalServerError).Message; got != want {
				t.Errorf("DeleteWorkflow message = %q, want %q", got, want)
			}

			if diff := gocmp.Diff(tt.stored, storedNames(t)); diff != "" {
				t.Errorf("stored configs mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDeleteWorkflowConfigsWaitsForBuilderPublishing checks that a delete with
// configs waits for the publish lock, as DELETE /configs/{kind}/{name} does,
// and then sees an experiment that the publication made in the meantime.
func TestDeleteWorkflowConfigsWaitsForBuilderPublishing(t *testing.T) { //nolint:paralleltest // replaces package globals
	const src = "/phenix/injects/lab/a.txt"

	tests := []struct {
		name         string
		noExperiment bool // no experiment is mapped to the branch
		publish      []store.Config
		configs      []any
		kept         []any
		users        []any
	}{
		{name: "nothing new", configs: []any{"Scenario/lab", "Topology/lab"}},
		{
			name: "an experiment that uses the configs", publish: []store.Config{configUserExperiment("new", "lab", "lab")},
			kept: []any{
				map[string]any{"config": "Scenario/lab", "usedBy": []any{"new"}, "usedByHidden": false},
				map[string]any{"config": "Topology/lab", "usedBy": []any{"new"}, "usedByHidden": false},
			},
		},
		{
			name: "an experiment that injects, none mapped", noExperiment: true,
			publish: []store.Config{workflowInjectExperiment("new", "", false, src)},
			configs: []any{"Scenario/lab", "Topology/lab"}, users: []any{"new"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useDeleteConfigs(t, markedTestConfig("Scenario/lab", "lab"), markedTestConfig("Topology/lab", "lab"))

			if tt.noExperiment {
				key, _ := store.NewConfig("experiment/lab")
				if err := store.Delete(key); err != nil {
					t.Fatalf("store.Delete(experiment/lab) error = %v", err)
				}
			}

			answered := make(chan *httptest.ResponseRecorder, 1)

			builderPublishLock.Lock()

			go func() {
				answered <- serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "lab", "configs=true"))
			}()

			select {
			case rec := <-answered:
				builderPublishLock.Unlock()
				t.Fatalf("DeleteWorkflow answered %d while a publication held the lock", rec.Code)
			case <-time.After(builderLockPatience):
			}

			for _, c := range tt.publish {
				if err := store.Create(&c); err != nil {
					t.Errorf("store.Create(%s) error = %v", c.FullName(), err)
				}
			}

			builderPublishLock.Unlock()

			got := decodeDeleteResult(t, <-answered)

			for key, want := range map[string][]any{
				"configs": tt.configs, "configsKept": tt.kept, "injectsUsedBy": tt.users,
			} {
				if diff := gocmp.Diff(want, got[key], cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("DeleteWorkflow %s mismatch (-want +got):\n%s", key, diff)
				}
			}
		})
	}
}

// TestWorkflowConfigsRoundTrip stores a topology for the branch main through
// the workflow configs route, first new and then again over a config that no
// workflow stored, and deletes it with the deployment. A dry run stores no
// mark.
func TestWorkflowConfigsRoundTrip(t *testing.T) { //nolint:paralleltest // replaces package globals
	upsert := func(t *testing.T, query string, status int) {
		t.Helper()

		rec := httptest.NewRecorder()
		weberror.ErrorHandler(WorkflowUpsertConfig).ServeHTTP(rec, upsertTestRequest(t, query, upsertTestTopology))

		if rec.Code != status {
			t.Fatalf("WorkflowUpsertConfig(%q) status = %d, want %d: %s", query, rec.Code, status, rec.Body)
		}
	}

	for _, exists := range []bool{false, true} {
		t.Run("exists "+map[bool]string{false: "no", true: "yes"}[exists], func(t *testing.T) {
			useBaseDirTest(t)

			var before []string

			if exists {
				before = []string{"Topology/main-topo"}

				createWorkflowTestConfig(t, markedTestConfig("Topology/main-topo", ""))
			}

			upsert(t, "?dryRun=true", http.StatusOK)

			serve := func() any {
				rec := serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "main", "configs=true"))

				return decodeDeleteResult(t, rec)["configs"]
			}

			if got := serve(); !gocmp.Equal([]any{}, got) {
				t.Errorf("configs deleted after a dry run of the apply = %v, want none", got)
			}

			if diff := gocmp.Diff(before, storedNames(t), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("stored configs after a dry run of the apply mismatch (-want +got):\n%s", diff)
			}

			upsert(t, "", http.StatusCreated)

			if got := serve(); !gocmp.Equal([]any{"Topology/main-topo"}, got) {
				t.Errorf("configs deleted after the apply = %v, want Topology/main-topo", got)
			}

			if got := storedNames(t); len(got) != 0 {
				t.Errorf("stored configs after the delete = %q, want none", got)
			}
		})
	}
}
