package web

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/gorilla/mux"

	"phenix/util/common"
	"phenix/util/mm/mmtest"
	"phenix/util/plog/plogtest"
	"phenix/util/polltest"
	"phenix/web/lifecycle"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// formFile is a part of a multipart body: its form name, its file name, and its content.
type formFile struct{ part, name, contents string }

// recordingForm is the body and the content type of an upload of files.
func recordingForm(t *testing.T, files ...formFile) (string, string) {
	t.Helper()

	var body strings.Builder

	form := multipart.NewWriter(&body)

	for _, f := range files {
		part, err := form.CreateFormFile(f.part, f.name)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := io.WriteString(part, f.contents); err != nil {
			t.Fatal(err)
		}
	}

	if err := form.Close(); err != nil {
		t.Fatal(err)
	}

	return body.String(), form.FormDataContentType()
}

// savedFiles are the contents of the files under the phenix base, by their path in the files of test-experiment.
func savedFiles(t *testing.T) map[string]string {
	t.Helper()

	got := map[string]string{}
	dir := filepath.Join(common.PhenixBase, "images", "test-experiment", "files")

	err := filepath.WalkDir(common.PhenixBase, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		data, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		got[rel] = string(data)

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return got
}

// uploadRole may only upload files to test-experiment.
func uploadRole() rbac.Role { return testRole("experiments/files", "create", "test-experiment") }

// An upload answers 201 with the path of each file, in the order of the request, and is audited one time for each. The
// experiment can be stopped.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsRoute(t *testing.T) {
	const screen = "\x1f\x8bscreen"

	for name, tt := range map[string]struct {
		started string
		files   []formFile
		paths   []string
	}{
		"one file": {
			started: recordingStart, files: []formFile{{"files", "demo.kb", "keys"}}, paths: []string{"recordings/demo.kb"},
		},
		"two files": {
			started: recordingStart, files: []formFile{{"files", "demo.kb", "keys"}, {"files", "a.fb", screen}},
			paths: []string{"recordings/demo.kb", "recordings/a.fb"},
		},
		"a stopped experiment": {files: []formFile{{"files", "a.fb", screen}}, paths: []string{"recordings/a.fb"}},
	} {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, testExperiment(t, tt.started, vncNode("test-vm")))
			useExperimentFilesDir(t, nil)

			received := useVNC(t, recordingFake())
			events, audits := recordVMEvents(t), captureAudit(t)
			server := serveAs(t, "alice", uploadRole()).URL

			body, contentType := recordingForm(t, tt.files...)

			resp := do(t, http.MethodPost, server+expRecordingsPath, body, "Content-Type", contentType)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("POST %s = %d, want %d: %s", expRecordingsPath, resp.StatusCode, http.StatusCreated, readBody(t, resp))
			}

			wantDocumentedBody(t, http.MethodPost, expRecordingsPath, resp)

			var got struct {
				Paths []string `json:"paths"`
			}
			if err := json.Unmarshal([]byte(readBody(t, resp)), &got); err != nil {
				t.Fatalf("decoding POST %s: %v", expRecordingsPath, err)
			}

			if diff := cmp.Diff(tt.paths, got.Paths); diff != "" {
				t.Errorf("POST %s paths mismatch (-want +got):\n%s", expRecordingsPath, diff)
			}

			want := map[string]string{}
			for i, f := range tt.files {
				want[tt.paths[i]] = f.contents

				wantAudit(t, audits(), "file-upload", "success", map[string]any{
					"user.name": "alice", "phenix.experiment.name": "test-experiment", "phenix.file.target_path": tt.paths[i],
					"file.size": len(f.contents), "event.category": "file",
				})
			}

			if diff := cmp.Diff(want, savedFiles(t)); diff != "" {
				t.Errorf("files after POST %s mismatch (-want +got):\n%s", expRecordingsPath, diff)
			}

			if len(audits()) != len(tt.files) {
				t.Errorf("POST %s logged %d audit events, want %d", expRecordingsPath, len(audits()), len(tt.files))
			}

			if changes := vncChanges(received()); len(changes) != 0 || len(events()) != 0 {
				t.Errorf("POST %s sent the commands %q and the events %v, want none", expRecordingsPath, changes, events())
			}
		})
	}
}

// A refused upload gets the status that openapi.yml documents for the reason, saves nothing, and is audited as a
// failure. The message does not name a folder of the server.
//
//nolint:paralleltest // replaces the store, minimega, the files directory and the server options
func TestUploadRecordingsRouteRefuses(t *testing.T) {
	const other = "/api/v1/experiments/other-experiment/recordings"

	good := formFile{"files", "good.kb", "keys"}

	for name, tt := range map[string]struct {
		path        string // "" for the route of test-experiment
		files       []formFile
		body        func(body string) string // changes the body
		contentType string                   // "" for the one of the form
		listed      []string                 // the files that minimega lists
		taken       map[string]string        // the files of test-experiment
		fail        map[string]string
		want        int
		message     string // a part of the error message
		logged      bool   // the server logs an error
	}{
		"a body that is not multipart": {
			files: []formFile{good}, contentType: "application/json", want: http.StatusBadRequest,
			message: "unable to read the upload: ",
		},
		"no file": {want: http.StatusBadRequest, message: "no files to upload"},
		"an empty body": {
			body: func(string) string { return "" }, want: http.StatusBadRequest, message: "unable to read the upload: ",
		},
		"a part with another name": {
			files: []formFile{good, {"file", "a.kb", "keys"}}, want: http.StatusBadRequest,
			message: `unexpected part "file": send each file in a part named files`,
		},
		"a file name with another extension": {
			files: []formFile{good, {"files", "a.txt", "keys"}}, want: http.StatusBadRequest, message: `.kb or .fb: "a.txt"`,
		},
		"a part with no file name": {
			files: []formFile{good, {"files", "", "keys"}}, want: http.StatusBadRequest, message: `.kb or .fb: ""`,
		},
		"a file name of a paste": {
			files: []formFile{good, {"files", "mm_vnc_a.kb", "keys"}}, want: http.StatusBadRequest,
			message: `"mm_vnc_a.kb": the prefix mm_vnc_ is reserved for console pastes`,
		},
		"a screen recording that is text": {
			files: []formFile{good, {"files", "a.fb", "text"}}, want: http.StatusBadRequest,
			message: "not a screen recording: the file is not gzip data: a.fb",
		},
		"a body that ends in a file": {
			files: []formFile{good, {"files", "a.kb", "the end of the keys"}}, want: http.StatusBadRequest,
			body: func(body string) string {
				start, _, _ := strings.Cut(body, "end of the keys")

				return start
			},
			message: "unable to read the upload: ",
		},
		"a body without its last boundary": {
			files: []formFile{good}, want: http.StatusBadRequest,
			body:    func(body string) string { return strings.TrimSuffix(body, "--\r\n") },
			message: "unable to read the upload: ",
		},
		"an unknown experiment": {
			path: other, files: []formFile{good}, want: http.StatusNotFound, message: "experiment other-experiment not found",
		},
		"a file that a cluster node lists": {
			files: []formFile{good, {"files", "a.kb", "new"}}, listed: []string{recordingsDir + "a.kb"},
			want: http.StatusConflict, message: "file exists: recordings/a.kb",
		},
		"a file that the head node has": {
			files: []formFile{good, {"files", "a.kb", "new"}}, taken: map[string]string{"recordings/a.kb": "old"},
			want: http.StatusConflict, message: "file exists: recordings/a.kb",
		},
		"a file over the limit": {
			files: []formFile{good, {"files", "a.kb", strings.Repeat("x", 1<<20+1)}}, want: http.StatusRequestEntityTooLarge,
			message: "file too large: recordings/a.kb is larger than 1 MiB (ui.recordings.max-size)",
		},
		"a node that cannot list": {
			files: []formFile{good}, fail: map[string]string{"mesh send all file list": "no such node"},
			want: http.StatusInternalServerError, message: "checking for recordings/good.kb: ", logged: true,
		},
		"a folder that cannot be made": {
			files: []formFile{good}, taken: map[string]string{"recordings": "a file, not a folder"},
			want: http.StatusInternalServerError, message: "making the folder of recordings/good.kb: not a directory", logged: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, testExperiment(t, "", vncNode("test-vm")))
			useExperimentFilesDir(t, tt.taken)
			useRecordingLimit(t, 1)

			fake := recordingFake()
			fake.Files, fake.Fail = tt.listed, tt.fail
			useVNC(t, fake)

			audits, logs := captureAudit(t), plogtest.Capture(t)
			server := serveAs(t, "alice", adminRole()).URL

			path := expRecordingsPath
			if tt.path != "" {
				path = tt.path
			}

			body, contentType := recordingForm(t, tt.files...)
			if tt.body != nil {
				body = tt.body(body)
			}

			if tt.contentType != "" {
				contentType = tt.contentType
			}

			resp := do(t, http.MethodPost, server+path, body, "Content-Type", contentType)
			if resp.StatusCode != tt.want {
				t.Fatalf("POST %s = %d, want %d: %s", path, resp.StatusCode, tt.want, readBody(t, resp))
			}

			wantDocumentedBody(t, http.MethodPost, path, resp)

			if spec := loadOpenAPI(t); !spec.documents(http.MethodPost, path, tt.want) {
				t.Errorf("openapi.yml documents %d for POST %s = false, want true", tt.want, path)
			}

			got := errorMessage(t, resp.StatusCode, readBody(t, resp))
			if !strings.Contains(got, tt.message) || strings.Contains(got, common.PhenixBase) {
				t.Errorf("POST %s message = %q, want one with %q and without %s", path, got, tt.message, common.PhenixBase)
			}

			want := tt.taken
			if want == nil {
				want = map[string]string{}
			}

			if diff := cmp.Diff(want, savedFiles(t)); diff != "" {
				t.Errorf("files after a refused POST %s mismatch (-want +got):\n%s", path, diff)
			}

			if n := countAudit(audits(), "file-upload", "failure", map[string]any{"user.name": "alice"}); n != 1 || len(audits()) != 1 {
				t.Errorf("a refused POST %s has %d audited failures in %v, want 1 alone", path, n, audits())
			}

			if logged := len(logs.Records(t, plogtest.Message("uploading recordings"))) > 0; logged != tt.logged {
				t.Errorf("a refused POST %s with status %d logged an error: %t, want %t", path, tt.want, logged, tt.logged)
			}
		})
	}
}

// unreadBody is the body of a request whose handler must not read it.
type unreadBody struct{ t *testing.T }

func (b unreadBody) Read([]byte) (int, error) {
	b.t.Error("the handler read the body of a refused upload")

	return 0, io.EOF
}

// A role that cannot create files of the experiment gets 403 and one audited refusal before phenix reads the body.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsRouteNeedsPermission(t *testing.T) {
	_, contentType := recordingForm(t)

	for name, role := range map[string]rbac.Role{
		"get of the files":               testRole("experiments/files", "get", "test-experiment"),
		"create in another experiment":   testRole("experiments/files", "create", "other-experiment"),
		"create recordings of its VMs":   testRole("vms/recordings", "create", "test-experiment/*"),
		"every verb on its other things": combinedRole(testRole("experiments", "*", "test-experiment"), testRole("vms/*", "*", "*/*")),
	} {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, testExperiment(t, "", vncNode("test-vm")))
			useExperimentFilesDir(t, nil)

			received, audits := useVNC(t, recordingFake()), captureAudit(t)

			req := httptest.NewRequestWithContext(
				context.WithValue(t.Context(), middleware.ContextKeyRole, role), http.MethodPost, expRecordingsPath, unreadBody{t: t},
			)
			req.Header.Set("Content-Type", contentType)

			rec := httptest.NewRecorder()
			weberror.ErrorHandler(UploadRecordings).ServeHTTP(rec, mux.SetURLVars(req, map[string]string{"exp": "test-experiment"}))

			if rec.Code != http.StatusForbidden {
				t.Errorf("POST %s = %d, want %d: %s", expRecordingsPath, rec.Code, http.StatusForbidden, rec.Body)
			}

			wantDenied(t, audits(), "file-upload")

			if len(audits()) != 1 {
				t.Errorf("a refused POST %s logged %d audit events, want 1", expRecordingsPath, len(audits()))
			}

			if cmds := mmtest.Bases(received()); len(cmds) != 0 {
				t.Errorf("a refused POST %s sent %q, want nothing", expRecordingsPath, cmds)
			}
		})
	}
}

// A file is saved under the base name that the request gives, and never outside the recordings folder.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsRouteTraversal(t *testing.T) {
	for name, tt := range map[string]struct {
		status int
		files  map[string]string
	}{
		"../../../escape.kb":    {status: http.StatusCreated, files: map[string]string{"recordings/escape.kb": "x"}},
		"/etc/escape.kb":        {status: http.StatusCreated, files: map[string]string{"recordings/escape.kb": "x"}},
		`..\..\x.kb`:            {status: http.StatusBadRequest, files: map[string]string{}},
		"..":                    {status: http.StatusBadRequest, files: map[string]string{}},
		"../recordings/..":      {status: http.StatusBadRequest, files: map[string]string{}},
		"escape.kb/":            {status: http.StatusCreated, files: map[string]string{"recordings/escape.kb": "x"}},
		"%2e%2e%2fescape.kb":    {status: http.StatusBadRequest, files: map[string]string{}},
		"../../../$HOME/$x.kb":  {status: http.StatusBadRequest, files: map[string]string{}},
		"recordings/../../a.kb": {status: http.StatusCreated, files: map[string]string{"recordings/a.kb": "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, testExperiment(t, "", vncNode("test-vm")))
			useExperimentFilesDir(t, nil)
			useVNC(t, recordingFake())

			server := serveAs(t, "alice", uploadRole()).URL

			// as a client that does not escape the name sends it
			body := "--x\r\nContent-Disposition: form-data; name=files; filename=\"" + name + "\"\r\n\r\nx\r\n--x--\r\n"

			resp := do(t, http.MethodPost, server+expRecordingsPath, body, "Content-Type", "multipart/form-data; boundary=x")
			if resp.StatusCode != tt.status {
				t.Errorf("POST %s of %q = %d, want %d: %s", expRecordingsPath, name, resp.StatusCode, tt.status, readBody(t, resp))
			}

			if diff := cmp.Diff(tt.files, savedFiles(t)); diff != "" {
				t.Errorf("files after POST %s of %q mismatch (-want +got):\n%s", expRecordingsPath, name, diff)
			}
		})
	}
}

// startUpload sends the start of a file to the upload route until ctx is done, which must be before the cleanup of the
// test, and returns the answer once the server has saved a part of that file and called has returned.
func startUpload(ctx context.Context, t *testing.T, called func()) (*http.Response, error) {
	t.Helper()

	useTestStore(t, testExperiment(t, "", vncNode("test-vm")))
	useExperimentFilesDir(t, nil)
	useVNC(t, recordingFake())

	server := serveAs(t, "alice", uploadRole()).URL
	partial := filepath.Join(common.PhenixBase, "images", recordingsDir, "a.kb")

	// the http client waits for a read of the body to end, also after ctx is done
	body, client := io.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	context.AfterFunc(ctx, func() { _ = client.CloseWithError(context.Cause(ctx)) })

	form := multipart.NewWriter(client)
	sent := make(chan struct{})

	// ctx is done by now, which ends the goroutine
	t.Cleanup(func() { <-sent })

	go func() {
		defer close(sent)

		if part, err := form.CreateFormFile("files", "a.kb"); err == nil {
			_, _ = io.WriteString(part, strings.Repeat("x", 64<<10))
		}

		for ctx.Err() == nil {
			if info, err := os.Stat(partial); err == nil && info.Size() > 0 {
				break
			}

			time.Sleep(time.Millisecond)
		}

		if ctx.Err() == nil {
			called()
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+expRecordingsPath, body)
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Content-Type", form.FormDataContentType())

	return http.DefaultClient.Do(req)
}

// A stop of the server ends an upload that waits for its client with 503, and no part of its file stays.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsRouteAtShutdown(t *testing.T) {
	lifecycle.Start()
	t.Cleanup(lifecycle.Start)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	audits := captureAudit(t)

	resp, err := startUpload(ctx, t, lifecycle.Stop)
	if err != nil {
		t.Fatalf("POST %s at shutdown error = %v", expRecordingsPath, err)
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != lifecycle.RetryAfter {
		t.Errorf("POST %s at shutdown = %d with Retry-After %q, want %d with %q", expRecordingsPath, resp.StatusCode,
			resp.Header.Get("Retry-After"), http.StatusServiceUnavailable, lifecycle.RetryAfter)
	}

	wantDocumentedBody(t, http.MethodPost, expRecordingsPath, resp)

	if diff := cmp.Diff(map[string]string{}, savedFiles(t)); diff != "" {
		t.Errorf("files after POST %s at shutdown mismatch (-want +got):\n%s", expRecordingsPath, diff)
	}

	wantAudit(t, audits(), "file-upload", "failure", map[string]any{"phenix.experiment.name": "test-experiment"})
}

// stoppedUpload calls the upload handler with w after a stop of the server, with a body of contentType.
func stoppedUpload(t *testing.T, w http.ResponseWriter, contentType string, body io.Reader) error {
	t.Helper()

	req := httptest.NewRequestWithContext(
		context.WithValue(t.Context(), middleware.ContextKeyRole, uploadRole()), http.MethodPost, expRecordingsPath, body,
	)
	req.Header.Set("Content-Type", contentType)

	return UploadRecordings(w, mux.SetURLVars(req, map[string]string{"exp": "test-experiment"}))
}

// heldWriter is the writer of a request whose SetReadDeadline closes entered and then waits for release.
type heldWriter struct {
	*httptest.ResponseRecorder

	entered, release chan struct{}
}

func (w heldWriter) SetReadDeadline(time.Time) error { //nolint:unparam // as net/http calls it
	close(w.entered)
	<-w.release

	return nil
}

// failsAfter is a body that fails once the channel is closed.
type failsAfter chan struct{}

func (f failsAfter) Read([]byte) (int, error) {
	<-f

	return 0, os.ErrDeadlineExceeded
}

// countingWriter is the writer of a request that counts the calls of SetReadDeadline after its handler returned.
type countingWriter struct {
	*httptest.ResponseRecorder

	returned atomic.Bool
	late     *atomic.Int32
}

func (w *countingWriter) SetReadDeadline(time.Time) error { //nolint:unparam // as net/http calls it
	if w.returned.Load() {
		w.late.Add(1)
	}

	return nil
}

// A stop of the server uses the writer of an upload only until the handler returns: net/http can panic after that.
//
//nolint:paralleltest // replaces the store, minimega, the files directory and the lifecycle
func TestUploadRecordingsStopUsesTheWriter(t *testing.T) {
	useTestStore(t, testExperiment(t, "", vncNode("test-vm")))
	useExperimentFilesDir(t, nil)
	useVNC(t, recordingFake())

	lifecycle.Start()
	t.Cleanup(lifecycle.Start)
	lifecycle.Stop()

	t.Run("the handler waits for it", func(t *testing.T) {
		w := heldWriter{
			ResponseRecorder: httptest.NewRecorder(), entered: make(chan struct{}), release: make(chan struct{}),
		}
		done := make(chan error, 1)

		go func() { done <- stoppedUpload(t, w, "multipart/form-data; boundary=x", failsAfter(w.entered)) }()

		select {
		case <-w.entered:
		case <-time.After(10 * time.Second):
			t.Fatal("the stop did not use the writer in 10 s")
		}

		select {
		case <-done:
			t.Error("the handler returned while the stop used its writer")
			close(w.release)

			return
		case <-time.After(100 * time.Millisecond):
		}

		close(w.release)

		if err := <-done; err != nil {
			t.Errorf("UploadRecordings() at shutdown error = %v, want nil after its answer", err)
		}
	})

	t.Run("not after the handler", func(t *testing.T) {
		var late atomic.Int32

		// each handler fails at once, so many of them return before the stop runs
		for range 200 {
			w := &countingWriter{ResponseRecorder: httptest.NewRecorder(), late: &late}

			_ = stoppedUpload(t, w, "text/plain", http.NoBody)

			w.returned.Store(true)
		}

		time.Sleep(20 * time.Millisecond)

		if n := late.Load(); n > 0 {
			t.Errorf("the stop used the writer of %d of 200 uploads after their handlers returned, want none", n)
		}
	})
}

// When the client leaves during an upload, no part of its file stays, and the audit log has the failure.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsRouteClientLeaves(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	audits, logs := captureAudit(t), plogtest.Capture(t)

	resp, err := startUpload(ctx, t, cancel)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("POST %s of a client that left = %d, want no answer", expRecordingsPath, resp.StatusCode)
	}

	polltest.Until(t, "the server audits the upload", func() bool {
		return countAudit(audits(), "file-upload", "failure", map[string]any{"user.name": "alice"}) == 1
	})

	if diff := cmp.Diff(map[string]string{}, savedFiles(t)); diff != "" {
		t.Errorf("files after POST %s of a client that left mismatch (-want +got):\n%s", expRecordingsPath, diff)
	}

	if records := logs.Records(t, plogtest.Message("uploading recordings")); len(records) != 0 {
		t.Errorf("POST %s of a client that left logged %v, want no error", expRecordingsPath, records)
	}
}

// An upload whose client left has no error to answer.
func TestUploadFailedClientLeft(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	req := httptest.NewRequestWithContext(ctx, http.MethodPost, expRecordingsPath, nil)

	if err := uploadFailed(httptest.NewRecorder(), req, "test-experiment", errUploadBody); err != nil {
		t.Errorf("uploadFailed() of a client that left = %v, want nil", err)
	}
}
