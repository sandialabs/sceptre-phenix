package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gocmp "github.com/google/go-cmp/cmp"
	"github.com/gorilla/mux"

	"phenix/api/experiment"
	"phenix/api/workflow"
	"phenix/store"
	"phenix/util/common"
	"phenix/util/mm"
	"phenix/web/cache"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// deleteWorkflowRequest builds a delete request for branch with the given raw
// query. Like the auth middleware, it puts role and the user "test-user" in
// the request context.
func deleteWorkflowRequest(role rbac.Role, branch, rawQuery string) *http.Request {
	target := "/api/v1/workflow/apply/" + url.PathEscape(branch)
	if rawQuery != "" {
		target += "?" + rawQuery
	}

	req := httptest.NewRequest(http.MethodDelete, target, nil)
	req = mux.SetURLVars(req, map[string]string{"branch": branch})

	ctx := context.WithValue(req.Context(), middleware.ContextKeyRole, role)
	ctx = context.WithValue(ctx, middleware.ContextKeyUser, "test-user")

	return req.WithContext(ctx)
}

// serveDeleteWorkflow serves req with DeleteWorkflow behind weberror's error
// handler, as the router does, and returns the recorded response.
func serveDeleteWorkflow(t *testing.T, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	weberror.ErrorHandler(DeleteWorkflow).ServeHTTP(rec, req)

	return rec
}

// decodeDeleteResult checks that rec is a 200 JSON response and returns its
// decoded body.
func decodeDeleteResult(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	if rec.Code != http.StatusOK {
		t.Fatalf("DeleteWorkflow status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if got := rec.Header().Get("Content-Type"); got != mimeJSON {
		t.Fatalf("DeleteWorkflow Content-Type = %q, want %q", got, mimeJSON)
	}

	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding body %q: %v", rec.Body.String(), err)
	}

	return got
}

// deleteResultBody is the decoded JSON body of a delete response with no
// warnings.
func deleteResultBody(branch string, dryRun bool, exp string, stopped bool, dir string, users ...any) map[string]any {
	if users == nil {
		users = []any{}
	}

	return map[string]any{
		"branch": branch, "dryRun": dryRun, "experiment": exp, "stopped": stopped,
		"configs": []any{}, "configsKept": []any{},
		"injectsDir": dir, "injectsUsedBy": users, "injectsUsedByHidden": false, "warnings": []any{},
	}
}

// useInjectsBase sets the server's injects base directory to dir until the
// test ends.
func useInjectsBase(t *testing.T, dir string) {
	t.Helper()

	original := common.InjectsBase
	t.Cleanup(func() { common.InjectsBase = original }) //nolint:reassign // restore the injects base

	common.InjectsBase = dir //nolint:reassign // a known injects base
}

// workflowInjectExperiment returns a stored experiment config named name,
// mapped to branch when branch is not empty, with one VM that injects src.
func workflowInjectExperiment(name, branch string, running bool, src string) store.Config {
	c := workflowTestExperiment(name, branch, running)
	c.Spec = map[string]any{
		"experimentName": name,
		"topology": map[string]any{"nodes": []any{map[string]any{
			"type":       "VirtualMachine",
			"general":    map[string]any{"hostname": "vm1"},
			"injections": []any{map[string]any{"src": src, "dst": "/dst"}},
		}}},
	}

	return c
}

// TestDeleteWorkflowRejectsRequest checks requests that are refused before
// experiments are listed: the store mock expects no calls.
func TestDeleteWorkflowRejectsRequest(t *testing.T) {
	tests := []struct {
		name        string
		deny        bool
		branch      string
		query       string
		wantStatus  int
		wantMessage string
	}{
		{
			name: "role without workflow delete", deny: true, branch: "main", wantStatus: http.StatusForbidden,
			wantMessage: "deleting phenix workflow deployment is not allowed for user test-user",
		},
		{
			name: "role without workflow delete, invalid branch name", deny: true, branch: ".main",
			wantStatus:  http.StatusForbidden,
			wantMessage: "deleting phenix workflow deployment is not allowed for user test-user",
		},
		{
			name: "branch name that starts with a dot", branch: ".main", wantStatus: http.StatusBadRequest,
			wantMessage: "invalid branch name",
		},
		{
			name: "branch name with a space", branch: "a b", wantStatus: http.StatusBadRequest,
			wantMessage: "invalid branch name",
		},
		{
			name: "dryRun not a boolean", branch: "main", query: "dryRun=yes", wantStatus: http.StatusBadRequest,
			wantMessage: `dryRun must be true or false, not "yes"`,
		},
		{
			name: "bare dryRun", branch: "main", query: "dryRun", wantStatus: http.StatusBadRequest,
			wantMessage: `dryRun must be true or false, not ""`,
		},
		{
			name: "force not a boolean", branch: "main", query: "force=maybe", wantStatus: http.StatusBadRequest,
			wantMessage: `force must be true or false, not "maybe"`,
		},
		{
			name: "configs not a boolean", branch: "main", query: "configs=all", wantStatus: http.StatusBadRequest,
			wantMessage: `configs must be true or false, not "all"`,
		},
		{
			name: "relative injects", branch: "main", query: "injects=injects%2Fmain", wantStatus: http.StatusBadRequest,
			wantMessage: `injects must be an absolute path, not "injects/main"`,
		},
		{
			name: "empty injects", branch: "main", query: "injects=", wantStatus: http.StatusBadRequest,
			wantMessage: `injects must be an absolute path, not ""`,
		},
		{
			name: "injects too long", branch: "main", query: "injects=" + strings.Repeat("%2Fa", 2049),
			wantStatus: http.StatusBadRequest, wantMessage: "injects must be at most 4096 bytes long",
		},
		{
			name: "injects given twice", branch: "main", query: "injects=%2Fa&injects=%2Fb",
			wantStatus: http.StatusBadRequest, wantMessage: "injects must be given at most once",
		},
		{
			name: "dryRun with a bad escape", branch: "main", query: "dryRun=%zz",
			wantStatus: http.StatusBadRequest, wantMessage: "invalid query string",
		},
		{
			name: "pairs split by a semicolon", branch: "main", query: "dryRun=true;force=true",
			wantStatus: http.StatusBadRequest, wantMessage: "invalid query string",
		},
		{
			name: "injects with a bad escape", branch: "main", query: "injects=%zz",
			wantStatus: http.StatusBadRequest, wantMessage: "invalid query string",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			installValidationTestStore(t)

			rec := serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(!tc.deny), tc.branch, tc.query))

			body := decodeWorkflowError(t, rec, tc.wantStatus)
			if body.Message != tc.wantMessage {
				t.Errorf("DeleteWorkflow message = %q, want %q", body.Message, tc.wantMessage)
			}
		})
	}
}

// TestDeleteWorkflowBranchNameError checks that the error of an invalid branch
// name wraps workflow.ErrInvalidName.
func TestDeleteWorkflowBranchNameError(t *testing.T) {
	installValidationTestStore(t)

	err := DeleteWorkflow(httptest.NewRecorder(), deleteWorkflowRequest(workflowTestRole(true), ".main", ""))
	if !errors.Is(err, workflow.ErrInvalidName) {
		t.Errorf("DeleteWorkflow() error = %v, want %v", err, workflow.ErrInvalidName)
	}
}

// TestDeleteWorkflowPlanErrors checks the refusals that depend on the stored
// experiments. A dry run is refused the same way. Nothing is written.
func TestDeleteWorkflowPlanErrors(t *testing.T) {
	const msg = "unable to delete phenix workflow deployment"

	tests := []struct {
		name       string
		query      string
		configs    []store.Config
		listErr    error
		wantStatus int
		wantMsg    string
		wantIs     error
	}{
		{
			name: "two experiments mapped",
			configs: []store.Config{
				workflowTestExperiment("b", "main", false), workflowTestExperiment("a", "main", true),
			},
			query: "force=true", wantStatus: http.StatusConflict, wantMsg: msg, wantIs: workflow.ErrConflict,
		},
		{
			name: "two experiments mapped, dry run",
			configs: []store.Config{
				workflowTestExperiment("b", "main", false), workflowTestExperiment("a", "main", false),
			},
			query: "dryRun=true", wantStatus: http.StatusConflict, wantMsg: msg, wantIs: workflow.ErrConflict,
		},
		{
			name:    "running without force",
			configs: []store.Config{workflowTestExperiment("foo", "main", true)},
			query:   "force=false", wantStatus: http.StatusConflict, wantMsg: msg, wantIs: workflow.ErrRunning,
		},
		{
			name:    "running without force, dry run",
			configs: []store.Config{workflowTestExperiment("foo", "main", true)},
			query:   "dryRun=true", wantStatus: http.StatusConflict, wantMsg: msg, wantIs: workflow.ErrRunning,
		},
		{
			name: "list fails", listErr: errors.New("disk full"),
			wantStatus: http.StatusInternalServerError, wantMsg: "unable to get list of experiments",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := installValidationTestStore(t)
			if tc.listErr != nil {
				m.EXPECT().List("Experiment").Return(nil, tc.listErr)
			} else {
				expectWorkflowList(m, tc.configs...)
			}

			req := deleteWorkflowRequest(workflowTestRole(true), "main", tc.query)

			body := decodeWorkflowError(t, serveDeleteWorkflow(t, req), tc.wantStatus)
			if body.Message != tc.wantMsg {
				t.Errorf("DeleteWorkflow message = %q, want %q", body.Message, tc.wantMsg)
			}

			if tc.wantIs == nil {
				return
			}

			req = deleteWorkflowRequest(workflowTestRole(true), "main", tc.query)
			expectWorkflowList(m, tc.configs...)

			if err := DeleteWorkflow(httptest.NewRecorder(), req); !errors.Is(err, tc.wantIs) {
				t.Errorf("DeleteWorkflow() error = %v, want %v", err, tc.wantIs)
			}
		})
	}
}

// TestDeleteWorkflowChangesNothing checks each request that answers 200 with
// no change: a dry run, or no mapped experiment. The store mock allows only
// the listing of experiments.
func TestDeleteWorkflowChangesNothing(t *testing.T) {
	const base = "/phenix/injects"

	var (
		stopped = workflowTestExperiment("foo", "main", false)
		running = workflowTestExperiment("foo", "main", true)
		user    = workflowInjectExperiment("user", "", false, base+"/main/a.txt")
		prefix  = workflowInjectExperiment("prefix", "", false, base+"/main-a/a.txt")
		self    = workflowInjectExperiment("foo", "main", false, base+"/main/b.txt")
		custom  = workflowInjectExperiment("custom", "dev", false, "/srv/files/x")
	)

	tests := []struct {
		name    string
		query   string
		configs []store.Config
		want    map[string]any
	}{
		{
			name: "no experiment mapped", configs: []store.Config{workflowTestExperiment("bar", "dev", true)},
			want: deleteResultBody("main", false, "", false, base+"/main"),
		},
		{
			name: "no experiment mapped, dry run", query: "dryRun=true",
			want: deleteResultBody("main", true, "", false, base+"/main"),
		},
		{
			name: "no experiment mapped, injects users", query: "force=true", configs: []store.Config{user, prefix},
			want: deleteResultBody("main", false, "", false, base+"/main", "user"),
		},
		{
			name: "stopped, dry run", query: "dryRun=true", configs: []store.Config{stopped},
			want: deleteResultBody("main", true, "foo", false, base+"/main"),
		},
		{
			name: "stopped, force, dry run", query: "dryRun=true&force=true", configs: []store.Config{stopped},
			want: deleteResultBody("main", true, "foo", false, base+"/main"),
		},
		{
			name: "running, force, dry run", query: "dryRun=true&force=true", configs: []store.Config{running},
			want: deleteResultBody("main", true, "foo", true, base+"/main"),
		},
		{
			name: "injects users leave out the mapped experiment", query: "dryRun=true",
			configs: []store.Config{self, prefix, user},
			want:    deleteResultBody("main", true, "foo", false, base+"/main", "user"),
		},
		{
			name: "injects query", query: "dryRun=true&injects=%2Fsrv%2F%2Ffiles%2F",
			configs: []store.Config{stopped, custom, user},
			want:    deleteResultBody("main", true, "foo", false, "/srv/files", "custom"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useInjectsBase(t, base)
			expectWorkflowList(installValidationTestStore(t), tc.configs...)

			got := decodeDeleteResult(t, serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "main", tc.query)))
			if diff := gocmp.Diff(tc.want, got); diff != "" {
				t.Errorf("DeleteWorkflow body mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDeleteWorkflowNeedsTheExperimentPermissions checks that workflow delete
// alone does not let a role delete or stop the experiment mapped to the
// branch, on a dry run too. The refusal names no experiment, the audit record
// names the one that was refused, and the store mock allows no change.
func TestDeleteWorkflowNeedsTheExperimentPermissions(t *testing.T) {
	var (
		only    = testRole("workflow", "delete")
		remove  = func(names ...string) rbac.Role { return testRole("experiments", "delete", names...) }
		stop    = func(names ...string) rbac.Role { return testRole("experiments/stop", "update", names...) }
		stopped = workflowTestExperiment("secret", "main", false)
		running = workflowTestExperiment("secret", "main", true)
		second  = workflowTestExperiment("visible", "main", false)
	)

	tests := []struct {
		name    string
		role    rbac.Role
		query   string
		configs []store.Config
	}{
		{name: "no experiment permission", role: only, configs: []store.Config{stopped}},
		{name: "no experiment permission, dry run", role: only, query: "dryRun=true", configs: []store.Config{stopped}},
		{name: "running, without force", role: only, configs: []store.Config{running}},
		{
			name: "delete permission for another experiment", role: combinedRole(only, remove("visible")),
			configs: []store.Config{stopped},
		},
		{
			name: "two experiments mapped, one not allowed", role: combinedRole(only, remove("visible")),
			configs: []store.Config{second, stopped},
		},
		{
			name: "force, no stop permission", role: combinedRole(only, remove("secret")),
			query: "force=true", configs: []store.Config{running},
		},
		{
			name: "force, no stop permission, dry run", role: combinedRole(only, remove("secret")),
			query: "force=true&dryRun=true", configs: []store.Config{running},
		},
		{
			name: "force, no delete permission", role: combinedRole(only, stop("secret")),
			query: "force=true", configs: []store.Config{running},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			expectWorkflowList(installValidationTestStore(t), tc.configs...)

			events := captureAudit(t)
			rec := serveDeleteWorkflow(t, deleteWorkflowRequest(tc.role, "main", tc.query))

			if strings.Contains(rec.Body.String(), "secret") {
				t.Errorf("DeleteWorkflow body = %s, want no experiment name", rec.Body.String())
			}

			body := decodeWorkflowError(t, rec, http.StatusForbidden)
			if want := "deleting phenix workflow deployment is not allowed for user test-user"; body.Message != want {
				t.Errorf("DeleteWorkflow message = %q, want %q", body.Message, want)
			}

			wantAudit(t, events(), "workflow-delete", "failure", map[string]any{
				"event.reason": "forbidden", "phenix.workflow.branch": "main", "phenix.experiment.name": "secret",
			})

			if n := len(events()); n != 1 {
				t.Errorf("DeleteWorkflow logged %d audit events, want 1", n)
			}
		})
	}
}

// TestDeleteWorkflowWithScopedRole checks that a role with only the
// permissions that the request needs, for only the mapped experiment, gets
// its answer: the stop permission only when force stops the experiment, and
// no experiment permission when none is mapped.
func TestDeleteWorkflowWithScopedRole(t *testing.T) {
	const base = "/phenix/injects"

	var (
		only   = testRole("workflow", "delete")
		remove = testRole("experiments", "delete", "foo")
		stop   = testRole("experiments/stop", "update", "foo")
	)

	tests := []struct {
		name    string
		role    rbac.Role
		query   string
		configs []store.Config
		want    map[string]any
	}{
		{
			name: "no experiment mapped", role: only, query: "force=true",
			configs: []store.Config{workflowTestExperiment("foo", "dev", true)},
			want:    deleteResultBody("main", false, "", false, base+"/main"),
		},
		{
			name: "stopped, force", role: combinedRole(only, remove), query: "dryRun=true&force=true",
			configs: []store.Config{workflowTestExperiment("foo", "main", false)},
			want:    deleteResultBody("main", true, "foo", false, base+"/main"),
		},
		{
			name: "running, force", role: combinedRole(only, remove, stop), query: "dryRun=true&force=true",
			configs: []store.Config{workflowTestExperiment("foo", "main", true)},
			want:    deleteResultBody("main", true, "foo", true, base+"/main"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useInjectsBase(t, base)
			expectWorkflowList(installValidationTestStore(t), tc.configs...)

			got := decodeDeleteResult(t, serveDeleteWorkflow(t, deleteWorkflowRequest(tc.role, "main", tc.query)))
			if diff := gocmp.Diff(tc.want, got); diff != "" {
				t.Errorf("DeleteWorkflow body mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDeleteWorkflowHidesInjectsUsers checks that a dry run and a real delete
// name only the injects users that the role may list, and say when there are
// others, so that the client keeps the directory.
func TestDeleteWorkflowHidesInjectsUsers(t *testing.T) { //nolint:paralleltest // replaces package globals
	const dir = "/phenix/injects/lab"

	base := combinedRole(testRole("workflow", "delete"), testRole("experiments", "delete", "lab"))
	list := func(names ...string) rbac.Role { return combinedRole(base, testRole("experiments", "list", names...)) }

	tests := []struct {
		name   string
		role   rbac.Role
		listed []any
		hidden bool
	}{
		{name: "lists none", role: base, hidden: true},
		{name: "lists one", role: list("visible"), listed: []any{"visible"}, hidden: true},
		{name: "lists each", role: list("visible", "secret"), listed: []any{"secret", "visible"}},
	}

	for _, tt := range tests {
		for _, dryRun := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, dry run %t", tt.name, dryRun), func(t *testing.T) {
				useBaseDirTest(t)
				useInjectsBase(t, "/phenix/injects")
				createWorkflowTestConfig(t, workflowLabExperiment(false))
				createWorkflowTestConfig(t, workflowInjectExperiment("secret", "", false, dir+"/a.txt"))
				createWorkflowTestConfig(t, workflowInjectExperiment("visible", "", false, dir+"/b.txt"))

				req := deleteWorkflowRequest(tt.role, "lab", fmt.Sprintf("dryRun=%t", dryRun))

				want := deleteResultBody("lab", dryRun, "lab", false, dir, tt.listed...)
				want["injectsUsedByHidden"] = tt.hidden

				if diff := gocmp.Diff(want, decodeDeleteResult(t, serveDeleteWorkflow(t, req))); diff != "" {
					t.Errorf("DeleteWorkflow body mismatch (-want +got):\n%s", diff)
				}
			})
		}
	}
}

// TestDeleteWorkflowDeletesExperiment checks that a real delete removes the
// stopped experiment mapped to the branch, keeps the others, names those that
// inject files from the branch's injects directory, and tells the websocket
// clients of the delete.
func TestDeleteWorkflowDeletesExperiment(t *testing.T) { //nolint:paralleltest // replaces package globals
	useBaseDirTest(t)
	useInjectsBase(t, "/phenix/injects")

	for _, c := range []store.Config{
		workflowTestExperiment("lab", "lab", false),
		workflowInjectExperiment("other", "", true, "/phenix/injects/lab/a.txt"),
	} {
		if err := store.Create(&c); err != nil {
			t.Fatalf("store.Create(%s) error = %v", c.Metadata.Name, err)
		}
	}

	broadcasts := brokerBroadcasts(t, "experiment")

	got := decodeDeleteResult(t, serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "lab", "")))

	if diff := gocmp.Diff(deleteResultBody("lab", false, "lab", false, "/phenix/injects/lab", "other"), got); diff != "" {
		t.Errorf("DeleteWorkflow body mismatch (-want +got):\n%s", diff)
	}

	waitBroadcasts(t, broadcasts, []string{"experiment lab delete"})

	deleted, _ := store.NewConfig("experiment/lab")
	if err := store.Get(deleted); !errors.Is(err, store.ErrNotExist) {
		t.Errorf("store.Get(experiment/lab) error = %v, want %v", err, store.ErrNotExist)
	}

	kept, _ := store.NewConfig("experiment/other")
	if err := store.Get(kept); err != nil {
		t.Errorf("store.Get(experiment/other) error = %v, want nil", err)
	}
}

// TestDeleteWorkflowLockedExperiment checks that a real delete answers 409,
// and deletes nothing, when another request holds the experiment's lock.
func TestDeleteWorkflowLockedExperiment(t *testing.T) {
	expectWorkflowList(installValidationTestStore(t), workflowTestExperiment("foo", "main", false))

	if err := cache.LockExperimentForUpdate("foo"); err != nil {
		t.Fatalf("locking foo: %v", err)
	}

	t.Cleanup(func() { cache.UnlockExperiment("foo") })

	rec := serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "main", ""))

	body := decodeWorkflowError(t, rec, http.StatusConflict)
	if want := "unable to lock experiment foo for deletion"; body.Message != want {
		t.Errorf("DeleteWorkflow message = %q, want %q", body.Message, want)
	}
}

// TestDeleteWorkflowDryRunOfABusyExperiment checks that a dry run answers the
// 409 of a real delete while another request holds the experiment's lock, or
// another process starts the experiment.
func TestDeleteWorkflowDryRunOfABusyExperiment(t *testing.T) { //nolint:paralleltest // replaces package globals
	starting := map[string]any{"starting": map[string]any{
		"since": time.Now().UTC().Format(time.RFC3339), "pid": 7, "host": "elsewhere",
	}}

	tests := []struct {
		name   string
		status map[string]any
		lock   bool
		want   string
	}{
		{name: "locked", lock: true, want: "unable to lock experiment lab for deletion"},
		{name: "starting", status: starting, want: "cannot delete experiment lab while it starts"},
	}

	for _, tt := range tests {
		for _, query := range []string{"dryRun=true", ""} {
			t.Run(tt.name+", query "+query, func(t *testing.T) {
				useBaseDirTest(t)
				useInjectsBase(t, "/phenix/injects")

				c := workflowLabExperiment(false)
				c.Status = tt.status
				createWorkflowTestConfig(t, c)

				if tt.lock {
					if err := cache.LockExperimentForUpdate("lab"); err != nil {
						t.Fatalf("locking lab: %v", err)
					}

					t.Cleanup(func() { cache.UnlockExperiment("lab") })
				}

				req := deleteWorkflowRequest(workflowTestRole(true), "lab", query)

				body := decodeWorkflowError(t, serveDeleteWorkflow(t, req), http.StatusConflict)
				if body.Message != tt.want {
					t.Errorf("DeleteWorkflow message = %q, want %q", body.Message, tt.want)
				}
			})
		}
	}
}

// TestDeleteWorkflowKeepsAReplacedExperiment checks that a delete answers 409,
// and neither stops nor deletes the experiment, when another request gives the
// name to an experiment of another branch after the delete found the mapped
// one. It answers 500 when the store fails to give it the new experiment one
// time.
func TestDeleteWorkflowKeepsAReplacedExperiment(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name    string
		running bool
		failGet bool
		status  int
		want    string
	}{
		{name: "replaced", status: http.StatusConflict, want: "experiment lab is no longer mapped to branch lab"},
		{
			name: "replaced, the store fails once", failGet: true,
			status: http.StatusInternalServerError, want: "unable to delete experiment lab",
		},
		{
			name: "running, replaced", running: true,
			status: http.StatusConflict, want: "experiment lab is no longer mapped to branch lab",
		},
		{
			name: "running, replaced, the store fails once", running: true, failGet: true,
			status: http.StatusInternalServerError, want: "unable to delete experiment lab",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useBaseDirTest(t)
			useInjectsBase(t, "/phenix/injects")
			experimentStopClearCancelers(t, "lab")

			original := mm.DefaultMM
			t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore the default

			mm.DefaultMM = &snapshotMM{teardownMM: &teardownMM{testMM: &testMM{vms: mm.VMs{}}}} //nolint:reassign // install test double

			createWorkflowTestConfig(t, workflowLabExperiment(tt.running))

			var canceled atomic.Bool

			addCanceler("lab", func() { canceled.Store(true) })

			started := storedStartTime(t, "lab")

			afterExperimentLists(t, func() {
				c := workflowLabExperiment(tt.running)
				if err := store.Delete(&c); err != nil {
					t.Errorf("store.Delete(lab) error = %v", err)
				}

				c = workflowLabExperiment(tt.running)
				c.Metadata.Annotations = store.Annotations{workflow.BranchAnnotation: "other"}
				createWorkflowTestConfig(t, c)

				if tt.failGet {
					failTestStoreOnce(t, "get", "Experiment", errors.New("database busy"))
				}
			})

			rec := serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "lab", "force=true"))

			body := decodeWorkflowError(t, rec, tt.status)
			if body.Message != tt.want {
				t.Errorf("DeleteWorkflow message = %q, want %q", body.Message, tt.want)
			}

			if canceled.Load() {
				t.Error("DeleteWorkflow canceled the work of the new experiment lab")
			}

			// fails the test when the experiment is gone
			if got := storedStartTime(t, "lab"); got != started {
				t.Errorf("start time of experiment lab = %q, want %q", got, started)
			}
		})
	}
}

// TestDeleteWorkflowUnknownInjectsUsers checks that a delete answers 500, and
// deletes nothing, when the server cannot list the directory that holds the
// injects directory. A file in its place gives such an error also for root.
func TestDeleteWorkflowUnknownInjectsUsers(t *testing.T) { //nolint:paralleltest // replaces package globals
	base := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(base, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, query := range []string{"dryRun=true", ""} {
		t.Run("query "+query, func(t *testing.T) {
			useBaseDirTest(t)
			useInjectsBase(t, base)
			createWorkflowTestConfig(t, workflowLabExperiment(false))

			rec := serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "lab", query))

			body := decodeWorkflowError(t, rec, http.StatusInternalServerError)
			if want := "phenix cannot tell which experiments use the injects directory " + base + "/lab"; body.Message != want {
				t.Errorf("DeleteWorkflow message = %q, want %q", body.Message, want)
			}

			kept, _ := store.NewConfig("experiment/lab")
			if err := store.Get(kept); err != nil {
				t.Errorf("store.Get(experiment/lab) error = %v, want nil", err)
			}
		})
	}
}

// afterExperimentLists makes the test store run hooks[i] after its listing i
// of experiments, counted from 0, as another request would between the steps
// of a delete. A nil hook does nothing.
func afterExperimentLists(t *testing.T, hooks ...func()) {
	t.Helper()

	afterStoreLists(t, "Experiment", hooks...)
}

// afterStoreLists is [afterExperimentLists] for the listings of kind.
func afterStoreLists(t *testing.T, kind string, hooks ...func()) {
	t.Helper()

	s, ok := store.DefaultStore.(*testStore)
	if !ok {
		t.Fatal("afterStoreLists: the store is not a testStore; call useTestStore first")
	}

	var count atomic.Int32

	s.mu.Lock()
	s.listed = func(kinds []string) {
		if !slices.ContainsFunc(kinds, func(k string) bool { return strings.EqualFold(k, kind) }) {
			return
		}

		if i := int(count.Add(1)) - 1; i < len(hooks) && hooks[i] != nil {
			hooks[i]()
		}
	}
	s.mu.Unlock()

	t.Cleanup(func() {
		s.mu.Lock()
		s.listed = nil
		s.mu.Unlock()
	})
}

// afterExperimentDelete makes the test store run hook after it deletes an
// experiment config, as another request would once the delete is done.
func afterExperimentDelete(t *testing.T, hook func(c store.Config)) {
	t.Helper()

	s, ok := store.DefaultStore.(*testStore)
	if !ok {
		t.Fatal("afterExperimentDelete: the store is not a testStore; call useTestStore first")
	}

	s.mu.Lock()
	s.deleted = func(c store.Config) {
		if strings.EqualFold(c.Kind, "Experiment") {
			hook(c)
		}
	}
	s.mu.Unlock()

	t.Cleanup(func() {
		s.mu.Lock()
		s.deleted = nil
		s.mu.Unlock()
	})
}

// workflowLabExperiment returns the stored experiment config lab, mapped to
// the branch lab, running when running is true, with a topology of no nodes.
// Its base directory is in the experiments directory of the phenix base.
func workflowLabExperiment(running bool) store.Config {
	c := workflowTestExperiment("lab", "lab", running)
	c.Spec = map[string]any{
		"experimentName": "lab",
		"baseDir":        filepath.Join(experiment.BaseDirRoot(), "lab"),
		"topology":       map[string]any{"nodes": []any{}},
	}

	return c
}

// createWorkflowTestConfig stores c, or fails the test.
func createWorkflowTestConfig(t *testing.T, c store.Config) {
	t.Helper()

	if err := store.Create(&c); err != nil {
		t.Fatalf("store.Create(%s) error = %v", c.Metadata.Name, err)
	}
}

// TestDeleteWorkflowStopsAndDeletes checks a real delete against the fake
// minimega: a forced stop of the running experiment, the changes another
// request makes between the plan and the delete, a stop that cannot kill the
// VMs, a delete that fails, and a client that left. Each request logs one
// audit record.
func TestDeleteWorkflowStopsAndDeletes(t *testing.T) { //nolint:paralleltest // replaces package globals
	const dir = "/phenix/injects/lab"

	stopWarning := "phenix marked experiment lab stopped, but minimega could not kill its VMs: " +
		"clear the VMs of namespace lab in minimega by hand: killing experiment VMs: "

	noMinimega := errors.New("unable to dial: dial unix /tmp/minimega/minimega: connect: no such file or directory")

	tests := []struct {
		name    string
		running bool
		// others are stored before the request; hook runs after the first listing of experiments
		others     []store.Config
		hook       func(t *testing.T)
		failDelete bool
		clearErr   error // of each clear of the minimega namespace
		clientLeft bool
		want       map[string]any // the body of a 200
		wantStatus int
		wantMsg    string
		wantGone   bool
		outcome    string
		audit      map[string]any
	}{
		{
			name: "running, force", running: true,
			want:     deleteResultBody("lab", false, "lab", true, dir),
			wantGone: true, outcome: "success",
			audit: map[string]any{"phenix.workflow.force": true, "phenix.workflow.stopped": true},
		},
		{
			name: "stopped by another request", running: true,
			hook: func(t *testing.T) {
				t.Helper()

				c := workflowLabExperiment(false)
				if err := store.Update(&c); err != nil {
					t.Errorf("store.Update(lab) error = %v", err)
				}
			},
			want:     deleteResultBody("lab", false, "lab", false, dir),
			wantGone: true, outcome: "success",
			audit: map[string]any{"phenix.workflow.force": true, "phenix.workflow.stopped": nil},
		},
		{
			name: "running, deleted by another request before the stop", running: true,
			hook: func(t *testing.T) {
				t.Helper()

				c := workflowLabExperiment(true)
				if err := store.Delete(&c); err != nil {
					t.Errorf("store.Delete(lab) error = %v", err)
				}
			},
			want:     deleteResultBody("lab", false, "lab", false, dir),
			wantGone: true, outcome: "success",
			audit: map[string]any{"phenix.workflow.force": true, "phenix.workflow.stopped": nil},
		},
		{
			name: "deleted by another request",
			hook: func(t *testing.T) {
				t.Helper()

				c := workflowLabExperiment(false)
				if err := store.Delete(&c); err != nil {
					t.Errorf("store.Delete(lab) error = %v", err)
				}
			},
			want:     deleteResultBody("lab", false, "lab", false, dir),
			wantGone: true, outcome: "success",
			audit: map[string]any{"phenix.workflow.force": true, "phenix.workflow.stopped": nil},
		},
		{
			name: "injects users from after the delete",
			others: []store.Config{
				workflowInjectExperiment("early", "", false, dir+"/a.txt"),
			},
			hook: func(t *testing.T) {
				t.Helper()

				createWorkflowTestConfig(t, workflowInjectExperiment("late", "", false, dir+"/b.txt"))

				early, _ := store.NewConfig("experiment/early")
				if err := store.Delete(early); err != nil {
					t.Errorf("store.Delete(early) error = %v", err)
				}
			},
			want:     deleteResultBody("lab", false, "lab", false, dir, "late"),
			wantGone: true, outcome: "success",
			audit: map[string]any{"phenix.workflow.stopped": nil},
		},
		{
			name: "stopped, then the delete fails", running: true, failDelete: true,
			wantStatus: http.StatusInternalServerError,
			wantMsg:    "experiment lab was stopped; unable to delete experiment lab",
			outcome:    "failure",
			audit:      map[string]any{"phenix.workflow.force": true, "phenix.workflow.stopped": true},
		},
		{
			name: "running, minimega does not run", running: true, clearErr: noMinimega,
			want: map[string]any{
				"branch": "lab", "dryRun": false, "experiment": "lab", "stopped": true, "injectsDir": dir,
				"configs": []any{}, "configsKept": []any{},
				"injectsUsedBy": []any{}, "injectsUsedByHidden": false, "warnings": []any{stopWarning + noMinimega.Error()},
			},
			wantGone: true, outcome: "success",
			audit: map[string]any{"phenix.workflow.force": true, "phenix.workflow.stopped": true},
		},
		{
			// the stop goes on without the VMs, and the delete then fails
			name: "running, minimega cannot clear the namespace", running: true,
			clearErr:   errors.New("scheduler still running"),
			wantStatus: http.StatusInternalServerError,
			wantMsg:    "experiment lab was stopped; unable to delete experiment lab",
			outcome:    "failure",
			audit:      map[string]any{"phenix.workflow.force": true, "phenix.workflow.stopped": true},
		},
		{
			name: "the client left before the delete", clientLeft: true,
			wantStatus: http.StatusInternalServerError, wantMsg: "unable to delete experiment lab",
			outcome: "failure",
			audit:   map[string]any{"phenix.workflow.force": true, "phenix.workflow.stopped": nil},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useBaseDirTest(t)
			useInjectsBase(t, "/phenix/injects")
			experimentStopClearCancelers(t, "lab")

			fake := &snapshotMM{teardownMM: &teardownMM{testMM: &testMM{vms: mm.VMs{}}, err: tt.clearErr}}
			fake.failing.Store(tt.clearErr != nil)

			original := mm.DefaultMM
			t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore the default

			mm.DefaultMM = fake //nolint:reassign // install test double

			createWorkflowTestConfig(t, workflowLabExperiment(tt.running))

			for _, c := range tt.others {
				createWorkflowTestConfig(t, c)
			}

			if tt.hook != nil {
				afterExperimentLists(t, func() { tt.hook(t) })
			}

			if tt.failDelete {
				failTestStore(t, "delete", "Experiment", errors.New("disk full"))
			}

			events := captureAudit(t)

			req := deleteWorkflowRequest(workflowTestRole(true), "lab", "force=true")

			if tt.clientLeft {
				ctx, cancel := context.WithCancel(req.Context())
				cancel()

				req = req.WithContext(ctx)
			}

			rec := serveDeleteWorkflow(t, req)

			wantDocumentedBody(t, http.MethodDelete, req.URL.Path, rec.Result())

			if tt.want != nil {
				if diff := gocmp.Diff(tt.want, decodeDeleteResult(t, rec)); diff != "" {
					t.Errorf("DeleteWorkflow body mismatch (-want +got):\n%s", diff)
				}
			} else if body := decodeWorkflowError(t, rec, tt.wantStatus); body.Message != tt.wantMsg {
				t.Errorf("DeleteWorkflow message = %q, want %q", body.Message, tt.wantMsg)
			}

			c, _ := store.NewConfig("experiment/lab")
			if gone := errors.Is(store.Get(c), store.ErrNotExist); gone != tt.wantGone {
				t.Errorf("experiment lab deleted = %t, want %t", gone, tt.wantGone)
			}

			if !tt.wantGone {
				if started := storedStartTime(t, "lab"); started != "" {
					t.Errorf("start time of the kept experiment = %q, want it stopped", started)
				}
			}

			fields := map[string]any{"phenix.workflow.branch": "lab", "phenix.experiment.name": "lab"}
			maps.Copy(fields, tt.audit)

			wantAudit(t, events(), "workflow-delete", tt.outcome, fields)

			if n := len(events()); n != 1 {
				t.Errorf("DELETE /workflow/apply/lab logged %d audit events, want 1", n)
			}
		})
	}
}

// TestDeleteWorkflowNameTakenAfterTheDelete checks that a new experiment that
// takes the name of the deleted one before the second listing, and injects
// files from the injects directory, is named as a user of it.
func TestDeleteWorkflowNameTakenAfterTheDelete(t *testing.T) { //nolint:paralleltest // replaces package globals
	const dir = "/phenix/injects/lab"

	useBaseDirTest(t)
	useInjectsBase(t, "/phenix/injects")

	createWorkflowTestConfig(t, workflowLabExperiment(false))

	var created atomic.Bool

	afterExperimentDelete(t, func(c store.Config) {
		if c.Metadata.Name == "lab" && created.CompareAndSwap(false, true) {
			createWorkflowTestConfig(t, workflowInjectExperiment("lab", "", false, dir+"/a.txt"))
		}
	})

	got := decodeDeleteResult(t, serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "lab", "")))

	if !created.Load() {
		t.Fatal("the experiment lab was not deleted")
	}

	if diff := gocmp.Diff(deleteResultBody("lab", false, "lab", false, dir, "lab"), got); diff != "" {
		t.Errorf("DeleteWorkflow body mismatch (-want +got):\n%s", diff)
	}
}

// TestDeleteWorkflowFailsWhenTheListAfterTheDeleteFails checks that a delete
// whose second listing of experiments, or of the injects base, fails answers
// 500, so that the client keeps the injects directory, and says that the
// experiment is deleted.
func TestDeleteWorkflowFailsWhenTheListAfterTheDeleteFails(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name string
		// fail runs after the first listing of experiments, which finds no user of the directory in base
		fail func(t *testing.T, base string)
	}{
		{name: "experiments", fail: func(t *testing.T, _ string) {
			t.Helper()
			failTestStore(t, "list", "Experiment", errors.New("disk busy"))
		}},
		{name: "injects base", fail: func(t *testing.T, base string) {
			t.Helper()
			afterExperimentDelete(t, func(store.Config) {
				if err := os.WriteFile(base, nil, 0o600); err != nil {
					t.Error(err)
				}
			})
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := filepath.Join(t.TempDir(), "injects")

			useBaseDirTest(t)
			useInjectsBase(t, base)
			createWorkflowTestConfig(t, workflowLabExperiment(false))
			afterExperimentLists(t, func() { tt.fail(t, base) })

			rec := serveDeleteWorkflow(t, deleteWorkflowRequest(workflowTestRole(true), "lab", ""))

			body := decodeWorkflowError(t, rec, http.StatusInternalServerError)

			want := "phenix deleted experiment lab, but it cannot tell which experiments use the injects directory " +
				base + "/lab; keep the directory and send the delete again"
			if body.Message != want {
				t.Errorf("DeleteWorkflow message = %q, want %q", body.Message, want)
			}

			deleted, _ := store.NewConfig("experiment/lab")
			if err := store.Get(deleted); !errors.Is(err, store.ErrNotExist) {
				t.Errorf("store.Get(experiment/lab) error = %v, want %v", err, store.ErrNotExist)
			}
		})
	}
}
