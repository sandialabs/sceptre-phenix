package web

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/experiment"
	"phenix/util/common"
	"phenix/util/plog"
	"phenix/web/routing"
)

func TestRouterServesTheUI(t *testing.T) {
	server := serveAs(t, "alice", testRole("options", "list")).URL

	tests := map[string]struct {
		path         string
		wantStatus   int
		wantEncoding string
		wantCache    string
		wantBody     string
	}{
		"hashed asset": {
			path: "/assets/index-abc123.js", wantStatus: http.StatusOK,
			wantEncoding: "gzip", wantCache: immutableCacheControl, wantBody: "console.log('phenix');",
		},
		"docs": {
			path: "/docs/", wantStatus: http.StatusOK, wantEncoding: "gzip", wantBody: "phenix docs",
		},
		// index.html names the build's hashed assets, so it is revalidated; it is compressed as "/" is
		"page of the UI": {
			path: "/experiments/test-experiment", wantStatus: http.StatusOK, wantEncoding: "gzip",
			wantCache: "no-cache", wantBody: "<title>phenix</title>",
		},
		// not the UI, which would load itself in WebShark's frame
		"WebShark not installed": {
			path: "/webshark/embed", wantStatus: http.StatusNotFound,
			wantBody: "WebShark is not installed",
		},
		// not the UI's page, which an API client would take for data
		"unknown API route": {
			path: "/api/v1/no-such-route", wantStatus: http.StatusNotFound, wantBody: "no API route matches this request",
		},
		// API data is revalidated: the freshness middleware marks it
		"API": {
			path: "/api/v1/options", wantStatus: http.StatusOK,
			wantEncoding: "gzip", wantCache: "no-cache, private", wantBody: `"deploy-mode"`,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			resp := do(t, http.MethodGet, server+tt.path, "", "Accept-Encoding", "gzip")

			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("GET %s = %d, want %d", tt.path, resp.StatusCode, tt.wantStatus)
			}

			if got := resp.Header.Get("Content-Encoding"); got != tt.wantEncoding {
				t.Errorf("GET %s Content-Encoding = %q, want %q", tt.path, got, tt.wantEncoding)
			}

			if got := resp.Header.Get("Cache-Control"); got != tt.wantCache {
				t.Errorf("GET %s Cache-Control = %q, want %q", tt.path, got, tt.wantCache)
			}

			// a route's responses, not the router's own 404
			if strings.HasPrefix(tt.path, "/api/") && tt.wantStatus == http.StatusOK &&
				resp.Header.Get("X-Phenix-Seq") == "" {
				t.Errorf("GET %s has no X-Phenix-Seq header, want one", tt.path)
			}

			if body := readBody(t, resp); !strings.Contains(body, tt.wantBody) {
				t.Errorf("GET %s = %q, want it to contain %q", tt.path, body, tt.wantBody)
			}
		})
	}
}

// A root path with a trailing "/" that no route has gets the UI page, not a
// redirect to the route without the "/". The path of a health probe gets a 404,
// because a probe takes the 200 of the page for a healthy server.
func TestRouterAnswersATrailingSlash(t *testing.T) {
	server := serveRouter(t, testPublic(), testJWTKey)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	const (
		html     = "text/html; charset=utf-8"
		page     = "<!DOCTYPE html><title>phenix</title>"
		notFound = "no route matches this request"
	)

	tests := []struct {
		method, path       string
		wantStatus         int
		wantType, wantBody string
	}{
		{http.MethodGet, "/version/", http.StatusOK, html, page},
		{http.MethodGet, "/healthz/x", http.StatusOK, html, page},
		{http.MethodGet, "/healthz/", http.StatusNotFound, mimeJSON, notFound},
		{http.MethodHead, "/healthz/", http.StatusNotFound, mimeJSON, ""},
		{http.MethodGet, "/readyz/", http.StatusNotFound, mimeJSON, notFound},
		{http.MethodHead, "/readyz/", http.StatusNotFound, mimeJSON, ""},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), tt.method, server.URL+tt.path, nil)
			if err != nil {
				t.Fatalf("http.NewRequestWithContext(%s %s) error = %v", tt.method, tt.path, err)
			}

			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("%s %s error = %v", tt.method, tt.path, err)
			}

			t.Cleanup(func() { resp.Body.Close() })

			got := []any{resp.StatusCode, resp.Header.Get("Location"), resp.Header.Get("Content-Type")}
			if diff := cmp.Diff([]any{tt.wantStatus, "", tt.wantType}, got); diff != "" {
				t.Errorf("%s %s status, Location and Content-Type mismatch (-want +got):\n%s", tt.method, tt.path, diff)
			}

			if body := readBody(t, resp); !strings.Contains(body, tt.wantBody) {
				t.Errorf("%s %s = %q, want it to contain %q", tt.method, tt.path, body, tt.wantBody)
			}
		})
	}
}

// The router refuses the removed legacy Builder route, which only matches
// /experiments/{name}, with 405, and an unknown experiment path with the JSON 404.
func TestRouterRefusesRemovedAndUnknownExperimentRoutes(t *testing.T) {
	server := serveAs(t, "alice", adminRole()).URL

	type answer struct {
		Status  int
		Message string
	}

	tests := map[string]struct {
		method string
		path   string
		want   answer
	}{
		"removed legacy Builder route": {
			method: http.MethodPost, path: "/api/v1/experiments/builder",
			want: answer{Status: http.StatusMethodNotAllowed, Message: "method not allowed"},
		},
		"unknown experiment path": {
			method: http.MethodGet, path: "/api/v1/experiments/e2e/no/such/route",
			want: answer{Status: http.StatusNotFound, Message: "no API route matches this request"},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			resp := do(t, tt.method, server+tt.path, "")
			body := readBody(t, resp)

			got := answer{Status: resp.StatusCode, Message: errorMessage(t, resp.StatusCode, body)}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("%s %s mismatch (-want +got):\n%s", tt.method, tt.path, diff)
			}
		})
	}
}

// OPTIONS is answered with 204, before authentication, without running the
// route's handler, including on the routes the Unix socket also serves.
func TestRouterAnswersOptions(t *testing.T) {
	registry := useJobs(t)
	j := waitJob(t, registry, startTestJob(t, registry, "alice", "", nil, "").ID)

	servers := map[string]string{
		"as alice":      serveAs(t, "alice", testRole("options", "list")).URL,
		"without token": serveRouter(t, testPublic(), testJWTKey).URL,
	}

	for name, server := range servers {
		for _, path := range []string{"/api/v1/jobs/" + j.ID, "/api/v1/jobs"} {
			if resp := do(t, http.MethodOptions, server+path, ""); resp.StatusCode != http.StatusNoContent {
				t.Errorf("OPTIONS %s %s = %d, want %d", path, name, resp.StatusCode, http.StatusNoContent)
			}
		}
	}

	if _, ok := registry.Get(j.ID); !ok {
		t.Errorf("Registry.Get(%s) after OPTIONS /api/v1/jobs/%s found no job, want it kept", j.ID, j.ID)
	}
}

// A request for an unknown route, of the UI or the API, is logged without the
// session token its URL may carry.
func TestUnknownRoutesLogNoToken(t *testing.T) {
	server := serveAs(t, "alice", testRole("options", "list")).URL

	var (
		mu   sync.Mutex
		logs strings.Builder
	)

	plog.AddHandler(t.Name(), slog.NewJSONHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()

		return logs.Write(p)
	}), &slog.HandlerOptions{Level: slog.LevelDebug}))
	t.Cleanup(func() { plog.RemoveHandler(t.Name()) })

	for _, path := range []string{
		"/api/v1/experiments/e/vms/v/files/download?path=/a&token=SECRET-JWT",
		"/no-such-page?token=SECRET-JWT",
	} {
		_ = readBody(t, do(t, http.MethodGet, server+path, ""))
	}

	mu.Lock()
	defer mu.Unlock()

	got := logs.String()

	for _, msg := range []string{"Unknown API route", "Unknown route"} {
		if !strings.Contains(got, msg) {
			t.Errorf("log after GET of unknown routes = %s, want %q", got, msg)
		}
	}

	if strings.Contains(got, "SECRET-JWT") {
		t.Errorf("log after GET of unknown routes = %s, want no token", got)
	}
}

// The API middleware runs in order: the Builder headers and compression first,
// then Auth, then the sequence number, the version and the request log.
func TestAPIMiddlewareOrder(t *testing.T) {
	saved := o
	t.Cleanup(func() { o = saved })

	server := serveRouter(t, testPublic(), testJWTKey).URL
	refused := do(t, http.MethodGet, server+"/api/v1/options", "")

	got := []string{
		refused.Status, refused.Header.Get("X-Phenix-Seq"), refused.Header.Get("X-Phenix-Version"), refused.Header.Get("Vary"),
	}
	if diff := cmp.Diff([]string{"403 Forbidden", "", "", "Accept-Encoding"}, got); diff != "" {
		t.Errorf("GET /api/v1/options without a token: status, X-Phenix-Seq, X-Phenix-Version and Vary mismatch (-want +got):\n%s", diff)
	}

	refused = do(t, http.MethodGet, server+"/api/v1/builder/icons/x", "")

	got = []string{refused.Status, refused.Header.Get("Cache-Control"), refused.Header.Get("Content-Security-Policy")}
	if diff := cmp.Diff([]string{"403 Forbidden", builderNoStore, builderIconCSP}, got); diff != "" {
		t.Errorf("GET /api/v1/builder/icons/x without a token: status, Cache-Control and CSP mismatch (-want +got):\n%s", diff)
	}

	// the log record of each mode shows where its logger runs
	tests := map[string]func(record map[string]any) bool{
		// the request log runs after Auth, which names the user
		"requests": func(record map[string]any) bool {
			return record["msg"] == "HTTP request" && record["user"] == "alice"
		},
		// the full log runs inside compression, so it logs the response uncompressed
		"full": func(record map[string]any) bool {
			response, _ := record["response"].(string)

			return strings.Contains(response, `"deploy-mode"`) && !strings.Contains(response, "Content-Encoding")
		},
	}

	for mode, logged := range tests {
		t.Run(mode, func(t *testing.T) {
			lines := captureRecords(t)

			o.logMiddleware = mode
			resp := do(t, http.MethodGet, serveAs(t, "alice", testRole("options", "list")).URL+"/api/v1/options", "",
				"Accept-Encoding", "gzip")
			_ = readBody(t, resp)

			got := []string{resp.Header.Get("Content-Encoding"), strconv.FormatBool(resp.Header.Get("X-Phenix-Version") != "")}
			if diff := cmp.Diff([]string{"gzip", "true"}, got); diff != "" {
				t.Errorf("GET /api/v1/options Content-Encoding and has X-Phenix-Version mismatch (-want +got):\n%s", diff)
			}

			written := lines()
			records := make([]map[string]any, 0, len(written))

			for _, line := range written {
				var record map[string]any
				if err := json.Unmarshal([]byte(line), &record); err != nil {
					t.Fatalf("log line %q is not JSON: %v", line, err)
				}

				records = append(records, record)
			}

			if !slices.ContainsFunc(records, logged) {
				t.Errorf("logs of GET /api/v1/options as alice with %s logging = %v, want the record in order", mode, records)
			}
		})
	}
}

// spaIndexBody stands in for the SPA index the root group's NotFound serves in production.
const spaIndexBody = "<!doctype html><title>phenix</title>"

// newNotFoundRouter returns a router wired as [Start] wires it: the SPA index
// at the root and [apiNotFoundHandler] under "/api/v1", with one API route.
func newNotFoundRouter(t *testing.T) *routing.Mux {
	t.Helper()

	spa := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)

		_, _ = w.Write([]byte(spaIndexBody))
	})

	known := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	router, err := routing.NewMux(
		routing.Group{Prefix: "", Routes: nil, Middleware: nil, Options: nil, NotFound: spa, MethodNotAllowed: nil},
		routing.Group{
			Prefix: "/api/v1", Routes: []routing.Route{routing.Row(http.MethodGet, "/known", known)},
			Middleware: nil, Options: nil, NotFound: apiNotFoundHandler(), MethodNotAllowed: nil,
		},
	)
	if err != nil {
		t.Fatalf("routing.NewMux() error = %v", err)
	}

	return router
}

// TestUnknownAPIRoutesAnswerJSON asserts an unmatched request under /api/v1
// is answered by [apiNotFoundHandler] with a JSON 404, never by the SPA index.
func TestUnknownAPIRoutesAnswerJSON(t *testing.T) {
	tests := []struct {
		method string
		path   string
	}{
		{method: http.MethodGet, path: "/api/v1/no-such-route"},
		{method: http.MethodPost, path: "/api/v1/no-such-route"},
		{method: http.MethodGet, path: "/api/v1/known/no-such-route"},
		{method: http.MethodDelete, path: "/api/v1/experiments/exp/no-such-route"},
	}

	router := newNotFoundRouter(t)

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(tt.method, tt.path, nil))

			if recorder.Code != http.StatusNotFound {
				t.Errorf("status = %d, want %d", recorder.Code, http.StatusNotFound)
			}

			if contentType := recorder.Header().Get("Content-Type"); contentType != mimeJSON {
				t.Errorf("Content-Type = %q, want %q", contentType, mimeJSON)
			}

			if strings.Contains(recorder.Body.String(), spaIndexBody) {
				t.Errorf("the SPA index answered an API request")
			}

			var body struct {
				Message string `json:"message"`
			}

			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decoding the body %q: %v", recorder.Body, err)
			}

			if want := "no API route matches this request"; body.Message != want {
				t.Errorf("message = %q, want %q", body.Message, want)
			}
		})
	}
}

// TestNonAPIRoutesStillServeTheSPA asserts the SPA index still answers every
// path outside /api/v1, and a known API route is still served by its handler.
func TestNonAPIRoutesStillServeTheSPA(t *testing.T) {
	router := newNotFoundRouter(t)

	for _, path := range []string{"/", "/experiments", "/configs/topology/foo", "/api", "/api/v2/experiments"} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))

		if recorder.Code != http.StatusOK || recorder.Body.String() != spaIndexBody {
			t.Errorf("GET %s = %d %q, want %d and the SPA index", path, recorder.Code, recorder.Body, http.StatusOK)
		}
	}

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/known", nil))

	if recorder.Code != http.StatusNoContent {
		t.Errorf("GET /api/v1/known: status = %d, want %d", recorder.Code, http.StatusNoContent)
	}
}

// A second phenix ui whose port is in use stops before it changes shared
// state: it leaves the app running flags of a running experiment and the Unix
// socket of the phenix ui that runs on that port.
//
//nolint:paralleltest // sets the server options, the store and the Unix socket path
func TestStartStopsBeforeItChangesStateWhenItsPortIsInUse(t *testing.T) {
	saved := o
	t.Cleanup(func() { o = saved })

	running := namedExperiment(t, "running", "2024-01-01T00:00:00Z")
	running.Status["appRunningStageStatus"] = map[string]any{"soh": true}
	useTestStore(t, running)

	socket := filepath.Join(t.TempDir(), "phenix.sock")
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatalf("os.WriteFile(%s) error = %v", socket, err)
	}

	originalSocket := common.UnixSocket
	common.UnixSocket = socket                               //nolint:reassign // the socket of the phenix ui that runs
	t.Cleanup(func() { common.UnixSocket = originalSocket }) //nolint:reassign // restore

	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listening on 127.0.0.1: %v", err)
	}

	t.Cleanup(func() { _ = taken.Close() })

	addr := taken.Addr().String()

	err = Start(t.Context(), ServeOnEndpoint(addr), ServeUnbundled())
	if err == nil || !strings.Contains(err.Error(), "listening on "+addr) {
		t.Fatalf("Start(endpoint in use) = %v, want an error that it cannot listen on %s", err, addr)
	}

	exp, err := experiment.Get("running")
	if err != nil {
		t.Fatalf("experiment.Get(running) error = %v", err)
	}

	if diff := cmp.Diff(map[string]bool{"soh": true}, exp.Status.AppRunning()); diff != "" {
		t.Errorf("app running flags after Start(endpoint in use) mismatch (-want +got):\n%s", diff)
	}

	if _, err := os.Lstat(socket); err != nil {
		t.Errorf("os.Lstat(Unix socket) after Start(endpoint in use) error = %v, want the socket kept", err)
	}
}
