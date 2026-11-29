package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"phenix/api/vncrecording"
	"phenix/util/mm"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// The recordings of the tests: a stopped keyboard recording of test-vm and of other-vm, and a stopped framebuffer
// recording of test-vm.
const (
	testKeyboardRecording = "20261128T093015.250Z.kb"
	testScreenRecording   = "20261128T080000.000Z.fb"
	testRecordingEvents   = "178759303:PointerEvent,0,606,44\n578412037:KeyEvent,true,f\n8141459:KeyEvent,false,f\n"
	vncRecordingsPath     = "/api/v1/experiments/test-experiment/vms/test-vm/vnc/recordings"
	vncPlaybackPath       = "/api/v1/experiments/test-experiment/vms/test-vm/vnc/playback"
)

// fakeVNCCluster is the cluster of the VNC recording tests: test-experiment runs, its VMs run on the head node, and
// minimega records and plays as the routes ask. dir holds the head node copies of the files.
type fakeVNCCluster struct {
	mu sync.Mutex

	running     bool
	unsupported bool
	activities  []mm.VNCActivity
	stored      []vncrecording.StoredFile
	dir         string
	now         time.Time
	calls       []string
}

// useVNCRecordingCluster makes the VNC recording routes use a fake cluster until the test ends: test-experiment runs,
// and test-vm and other-vm have the stopped recordings of the tests.
func useVNCRecordingCluster(t *testing.T) *fakeVNCCluster {
	t.Helper()

	c := &fakeVNCCluster{
		running: true, dir: t.TempDir(), now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC),
		stored: []vncrecording.StoredFile{
			{Path: "vnc/test-vm/" + testKeyboardRecording, Size: int64(len(testRecordingEvents))},
			{Path: "vnc/test-vm/" + testScreenRecording, Size: int64(len(testScreenEvents))},
			{Path: "vnc/other-vm/" + testKeyboardRecording, Size: int64(len(testRecordingEvents))},
		},
	}

	t.Cleanup(vncrecording.SetCluster(c))

	return c
}

// madeCalls lists the calls that changed something, in order.
func (c *fakeVNCCluster) madeCalls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.calls)
}

func (c *fakeVNCCluster) call(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.calls = append(c.calls, s)
}

func (c *fakeVNCCluster) Supported(context.Context) error {
	if c.unsupported {
		return vncrecording.ErrUnsupported
	}

	return nil
}

func (c *fakeVNCCluster) Running(string) bool { return c.running }

func (c *fakeVNCCluster) Activities(context.Context, string) ([]mm.VNCActivity, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.activities), nil
}

func (c *fakeVNCCluster) Target(context.Context, string, string) (mm.VNCTarget, error) {
	return mm.VNCTarget{Host: "head", State: "RUNNING"}, nil
}

func (c *fakeVNCCluster) StartRecording(_ context.Context, exp, host, vm, t, file string) error {
	c.call("record " + t + " " + vm)

	c.mu.Lock()
	defer c.mu.Unlock()

	c.activities = append(c.activities, mm.VNCActivity{
		Host: host, VM: vm, Kind: "record " + t, Time: "1s", File: "/phenix/images/" + file,
	})
	c.stored = append(c.stored, vncrecording.StoredFile{Path: strings.TrimPrefix(file, exp+"/files/"), Size: 0})

	return nil
}

func (c *fakeVNCCluster) StopRecording(_ context.Context, _, vm, t string) error {
	c.call("stop " + t + " " + vm)

	c.mu.Lock()
	defer c.mu.Unlock()

	c.activities = slices.DeleteFunc(c.activities, func(a mm.VNCActivity) bool {
		kind, ok := a.Recording()

		return ok && a.VM == vm && kind == t
	})

	return nil
}

func (c *fakeVNCCluster) StartPlayback(_ context.Context, _, vm, file string) error {
	c.call("play " + vm + " " + file)

	c.mu.Lock()
	defer c.mu.Unlock()

	for _, a := range c.activities {
		if a.Playback() && a.VM == vm {
			return mm.ErrVNCPlaybackRunning
		}
	}

	c.activities = append(c.activities, mm.VNCActivity{VM: vm, Kind: mm.VNCPlaybackKeyboard, Time: "2s remaining"})

	return nil
}

func (c *fakeVNCCluster) StopPlayback(_ context.Context, _, vm string) error {
	c.call("stop playback " + vm)

	c.mu.Lock()
	defer c.mu.Unlock()

	n := len(c.activities)
	c.activities = slices.DeleteFunc(c.activities, func(a mm.VNCActivity) bool { return a.Playback() && a.VM == vm })

	if len(c.activities) == n {
		return mm.ErrVNCPlaybackNotRunning
	}

	return nil
}

func (c *fakeVNCCluster) Files(context.Context, string) ([]vncrecording.StoredFile, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.stored), nil
}

// testScreenEvents are the bytes of the framebuffer recordings of the tests.
const testScreenEvents = "not really gzip data"

// testContent is the bytes of the recording file at rel.
func testContent(rel string) string {
	if strings.HasSuffix(rel, ".fb") {
		return testScreenEvents
	}

	return testRecordingEvents
}

func (c *fakeVNCCluster) Fetch(_ context.Context, _, rel string, size int64, digest string) (string, error) {
	content := testContent(rel)

	if int64(len(content)) != size || (digest != "" && digest != testDigest(content)) {
		return "", fmt.Errorf("%w: %s", vncrecording.ErrStale, rel)
	}

	local := filepath.Join(c.dir, filepath.FromSlash(rel))

	if err := os.MkdirAll(filepath.Dir(local), 0o750); err != nil {
		return "", err
	}

	if err := os.WriteFile(local, []byte(content), 0o600); err != nil {
		return "", err
	}

	return local, nil
}

// testDigest is the SHA-256 digest of content, as hex.
func testDigest(content string) string {
	sum := sha256.Sum256([]byte(content))

	return hex.EncodeToString(sum[:])
}

func (c *fakeVNCCluster) Digest(_ context.Context, _, full string) (string, error) {
	return testDigest(testContent(full)), nil
}

func (c *fakeVNCCluster) RemoveFromHost(host, full string) error {
	c.call("remove " + host + " " + full)

	return nil
}

func (c *fakeVNCCluster) WritePlayback(_ string, data []byte) (string, error) {
	return testPlaybackPath(string(data)), nil
}

// testPlaybackPath is the playback copy of the events, relative to the experiment's folder.
func testPlaybackPath(events string) string {
	return vncrecording.PlaybackDir + "/" + testDigest(events) + ".kb"
}

func (c *fakeVNCCluster) Delete(_ context.Context, _, rel string) error {
	c.call("delete " + rel)

	c.mu.Lock()
	defer c.mu.Unlock()

	c.stored = slices.DeleteFunc(c.stored, func(f vncrecording.StoredFile) bool { return f.Path == rel })

	return nil
}

func (c *fakeVNCCluster) CopyToHost(full, host string) error {
	c.call("copy " + full + " " + host)

	return nil
}

func (c *fakeVNCCluster) IsHeadnode(host string) bool { return host == "head" }

func (c *fakeVNCCluster) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(time.Second)

	return c.now
}

// useVNCRecordingExperiment stores test-experiment, running, with test-vm and other-vm.
func useVNCRecordingExperiment(t *testing.T, started string) {
	t.Helper()

	useTestStore(t, testExperiment(t, started, vncNode("test-vm"), vncNode("other-vm")))
}

// vncRecordingRole may do everything with the recordings and playback of the VMs names of test-experiment.
func vncRecordingRole(names ...string) rbac.Role {
	role := testRole("vms/vnc-recordings", "*", names...)
	role.Spec.Policies = append(role.Spec.Policies, testRole("vms/vnc-playback", "*", names...).Spec.Policies...)

	return role
}

// A keyboard recording starts, lists, stops, downloads and plays back, and a framebuffer recording starts and
// stops, each step audited; a second start of a running type and a second stop are conflicts.
func TestVNCRecordingLifecycle(t *testing.T) {
	useVNCRecordingExperiment(t, "2026-11-28T00:00:00Z")
	c := useVNCRecordingCluster(t)
	events := captureAudit(t)

	server := serveAs(t, "alice", vncRecordingRole("test-experiment/test-vm"))

	resp := do(t, http.MethodPost, server.URL+vncRecordingsPath, `{"type":"kb"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST recordings = %d, want 201: %s", resp.StatusCode, readBody(t, resp))
	}

	wantDocumentedBody(t, http.MethodPost, vncRecordingsPath, resp)

	var started vncrecording.Recording
	if err := json.Unmarshal([]byte(readBody(t, resp)), &started); err != nil {
		t.Fatalf("POST recordings body: %v", err)
	}

	if started.ID != "20261128T120001.000Z.kb" || started.State != vncrecording.StateRecording ||
		started.Path != "vnc/test-vm/"+started.ID {
		t.Errorf("POST recordings = %+v, want the kb recording that starts at 12:00:01", started)
	}

	if resp := do(t, http.MethodPost, server.URL+vncRecordingsPath, `{"type":"kb"}`); resp.StatusCode != http.StatusConflict {
		t.Errorf("POST recordings of a type that records = %d, want 409", resp.StatusCode)
	}

	resp = do(t, http.MethodGet, server.URL+vncRecordingsPath, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET recordings = %d, want 200: %s", resp.StatusCode, readBody(t, resp))
	}

	wantDocumentedBody(t, http.MethodGet, vncRecordingsPath, resp)

	var listing vncrecording.Listing
	if err := json.Unmarshal([]byte(readBody(t, resp)), &listing); err != nil {
		t.Fatalf("GET recordings body: %v", err)
	}

	ids := make([]string, 0, len(listing.Recordings))
	for _, r := range listing.Recordings {
		ids = append(ids, r.ID+" "+r.State)
	}

	wantIDs := []string{started.ID + " recording", testKeyboardRecording + " stopped", testScreenRecording + " stopped"}
	if diff := cmp.Diff(wantIDs, ids); diff != "" {
		t.Errorf("GET recordings mismatch (-want +got):\n%s", diff)
	}

	// minimega still writes it
	if resp := do(t, http.MethodGet, server.URL+vncRecordingsPath+"/"+started.ID, ""); resp.StatusCode != http.StatusConflict {
		t.Errorf("GET of a recording that records = %d, want 409", resp.StatusCode)
	}

	resp = do(t, http.MethodDelete, server.URL+vncRecordingsPath+"?type=kb", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE recordings = %d, want 200: %s", resp.StatusCode, readBody(t, resp))
	}

	wantDocumentedBody(t, http.MethodDelete, vncRecordingsPath, resp)

	if body := readBody(t, resp); !strings.Contains(body, `"stopped":["kb"]`) {
		t.Errorf("DELETE recordings body = %s, want kb stopped", body)
	}

	if resp := do(t, http.MethodDelete, server.URL+vncRecordingsPath+"?type=kb", ""); resp.StatusCode != http.StatusConflict {
		t.Errorf("a second DELETE recordings = %d, want 409", resp.StatusCode)
	}

	resp = do(t, http.MethodGet, server.URL+vncRecordingsPath+"/"+testKeyboardRecording, "")
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK || body != testRecordingEvents {
		t.Errorf("GET recording = %d %q, want 200 and the events", resp.StatusCode, body)
	}

	if got, want := resp.Header.Get("Content-Disposition"), "test-vm_"+testKeyboardRecording; !strings.Contains(got, want) {
		t.Errorf("GET recording Content-Disposition = %q, want the name %s", got, want)
	}

	if resp := do(t, http.MethodPost, server.URL+vncPlaybackPath, `{"recording":"`+testKeyboardRecording+`"}`); resp.StatusCode != http.StatusNoContent {
		t.Errorf("POST playback = %d, want 204: %s", resp.StatusCode, readBody(t, resp))
	}

	if resp := do(t, http.MethodPost, server.URL+vncPlaybackPath, `{"recording":"`+testKeyboardRecording+`"}`); resp.StatusCode != http.StatusConflict {
		t.Errorf("POST playback while one plays = %d, want 409", resp.StatusCode)
	}

	if resp := do(t, http.MethodDelete, server.URL+vncPlaybackPath, ""); resp.StatusCode != http.StatusNoContent {
		t.Errorf("DELETE playback = %d, want 204: %s", resp.StatusCode, readBody(t, resp))
	}

	if resp := do(t, http.MethodDelete, server.URL+vncPlaybackPath, ""); resp.StatusCode != http.StatusConflict {
		t.Errorf("a second DELETE playback = %d, want 409", resp.StatusCode)
	}

	resp = do(t, http.MethodDelete, server.URL+vncRecordingsPath+"/"+testKeyboardRecording, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("DELETE recording = %d, want 204: %s", resp.StatusCode, readBody(t, resp))
	}

	wantDocumentedBody(t, http.MethodDelete, vncRecordingsPath+"/"+testKeyboardRecording, resp)

	if resp := do(t, http.MethodGet, server.URL+vncRecordingsPath+"/"+testKeyboardRecording, ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET of a deleted recording = %d, want 404", resp.StatusCode)
	}

	wantCalls := []string{
		"record kb test-vm", "stop kb test-vm",
		"play test-vm test-experiment/" + testPlaybackPath(testRecordingEvents),
		"play test-vm test-experiment/" + testPlaybackPath(testRecordingEvents),
		"stop playback test-vm", "stop playback test-vm",
		"delete vnc/test-vm/" + testKeyboardRecording,
		"delete " + testPlaybackPath(testRecordingEvents),
	}
	if diff := cmp.Diff(wantCalls, c.madeCalls()); diff != "" {
		t.Errorf("minimega calls mismatch (-want +got):\n%s", diff)
	}

	got := events()
	wantAudit(t, got, "vnc-record-start", "success", map[string]any{
		"phenix.vm.name": "test-vm", "phenix.vnc.recording_type": "kb", "file.path": "vnc/test-vm/" + started.ID,
	})
	wantAudit(t, got, "vnc-record-start", "failure", map[string]any{"phenix.vnc.recording_type": "kb"})
	wantAudit(t, got, "vnc-record-stop", "success", map[string]any{"phenix.vnc.recording_type": "kb"})
	wantAudit(t, got, "vnc-record-download", "success", map[string]any{"file.path": "vnc/test-vm/" + testKeyboardRecording})
	wantAudit(t, got, "vnc-record-download", "failure", map[string]any{"file.path": "vnc/test-vm/" + started.ID})
	wantAudit(t, got, "vnc-record-delete", "success", map[string]any{"file.path": "vnc/test-vm/" + testKeyboardRecording})
	wantAudit(t, got, "vnc-playback-start", "success", map[string]any{"file.path": "vnc/test-vm/" + testKeyboardRecording})
	wantAudit(t, got, "vnc-playback-stop", "success", map[string]any{"phenix.vm.name": "test-vm"})

	// the audit never holds what the recording says
	for _, e := range got {
		if data, _ := json.Marshal(e); strings.Contains(string(data), "KeyEvent") {
			t.Errorf("audit event %s holds the recording's events", data)
		}
	}
}

// Each route refuses a role without its permission on the VM, as one on the same VM name of another experiment, and
// audits the refusal; a playback also needs to read the recording of the VM that it is of.
func TestVNCRecordingRBAC(t *testing.T) {
	useVNCRecordingExperiment(t, "2026-11-28T00:00:00Z")
	useVNCRecordingCluster(t)

	var (
		recordings = func(verb string, names ...string) rbac.Role { return testRole("vms/vnc-recordings", verb, names...) }
		playback   = testRole("vms/vnc-playback", "create", "test-experiment/test-vm")
		mine       = "test-experiment/test-vm"
		elsewhere  = "other-experiment/test-vm"
	)

	// playback of other-vm's recording, with the right to read only test-vm's
	playbackOnly := testRole("vms/vnc-playback", "create", mine)
	playbackOnly.Spec.Policies = append(playbackOnly.Spec.Policies, recordings("get", mine).Spec.Policies...)

	for name, tc := range map[string]struct {
		method, path, body string
		role               rbac.Role
		audit              string // the refused action, "" for a refusal that is not audited
	}{
		"listing elsewhere":        {method: "GET", path: vncRecordingsPath, role: recordings("list", elsewhere)},
		"starting with list":       {method: "POST", path: vncRecordingsPath, body: `{"type":"fb"}`, role: recordings("list", mine), audit: "vnc-record-start"},
		"starting elsewhere":       {method: "POST", path: vncRecordingsPath, body: `{"type":"fb"}`, role: recordings("create", elsewhere), audit: "vnc-record-start"},
		"stopping with create":     {method: "DELETE", path: vncRecordingsPath, role: recordings("create", mine), audit: "vnc-record-stop"},
		"stopping with delete":     {method: "DELETE", path: vncRecordingsPath, role: recordings("delete", mine), audit: "vnc-record-stop"},
		"deleting with update":     {method: "DELETE", path: vncRecordingsPath + "/" + testKeyboardRecording, role: recordings("update", mine), audit: "vnc-record-delete"},
		"deleting another VM's":    {method: "DELETE", path: vncRecordingsPath + "/" + testKeyboardRecording, role: recordings("delete", "test-experiment/other-vm"), audit: "vnc-record-delete"},
		"downloading with list":    {method: "GET", path: vncRecordingsPath + "/" + testKeyboardRecording, role: recordings("list", mine), audit: "vnc-record-download"},
		"downloading another VM":   {method: "GET", path: vncRecordingsPath + "/" + testKeyboardRecording, role: recordings("get", "test-experiment/other-vm"), audit: "vnc-record-download"},
		"playing without playback": {method: "POST", path: vncPlaybackPath, body: `{"recording":"` + testKeyboardRecording + `"}`, role: recordings("get", mine), audit: "vnc-playback-start"},
		"playing another VM's recording": {
			method: "POST", path: vncPlaybackPath, body: `{"recording":"` + testKeyboardRecording + `","vm":"other-vm"}`,
			role: playbackOnly, audit: "vnc-playback-start",
		},
		"stopping playback with create": {method: "DELETE", path: vncPlaybackPath, role: playback, audit: "vnc-playback-stop"},
	} {
		t.Run(name, func(t *testing.T) {
			events := captureAudit(t)
			server := serveAs(t, "alice", tc.role)

			resp := do(t, tc.method, server.URL+tc.path, tc.body)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("%s %s = %d, want 403: %s", tc.method, tc.path, resp.StatusCode, readBody(t, resp))
			}

			if tc.audit != "" {
				wantDenied(t, events(), tc.audit)
			}
		})
	}
}

func TestVNCRecordingErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		set                func(*fakeVNCCluster)
		started            string // the experiment's start time, "" for a stopped experiment
		method, path, body string
		want               int
	}{
		"a type that is not kb or fb":    {method: "POST", path: vncRecordingsPath, body: `{"type":"ss"}`, want: 400},
		"a body that is not JSON":        {method: "POST", path: vncRecordingsPath, body: `{`, want: 400},
		"a stop of a type that is wrong": {method: "DELETE", path: vncRecordingsPath + "?type=ss", want: 400},
		"a recording that is not an ID":  {method: "GET", path: vncRecordingsPath + "/a.pcap", want: 400},
		"a recording that is missing":    {method: "GET", path: vncRecordingsPath + "/20201128T093015.250Z.kb", want: 404},
		"a VM that is not in the topology": {
			method: "GET", path: "/api/v1/experiments/test-experiment/vms/missing/vnc/recordings", want: 404,
		},
		"a start in a stopped experiment":   {started: "-", method: "POST", path: vncRecordingsPath, body: `{"type":"kb"}`, want: 409},
		"a stop with nothing recording":     {method: "DELETE", path: vncRecordingsPath, want: 409},
		"a delete of a missing recording":   {method: "DELETE", path: vncRecordingsPath + "/20201128T093015.250Z.kb", want: 404},
		"a delete of an ID that is not one": {method: "DELETE", path: vncRecordingsPath + "/a.pcap", want: 400},
		"a download of a copy that is not the whole recording": {
			set: func(c *fakeVNCCluster) { c.stored[0].Size++ }, method: "GET",
			path: vncRecordingsPath + "/" + testKeyboardRecording, want: 409,
		},
		"the playback of a copy that is not the whole recording": {
			set: func(c *fakeVNCCluster) { c.stored[0].Size++ }, method: "POST", path: vncPlaybackPath,
			body: `{"recording":"` + testKeyboardRecording + `"}`, want: 409,
		},
		"the playback of a framebuffer recording": {
			method: "POST", path: vncPlaybackPath, body: `{"recording":"` + testScreenRecording + `"}`, want: 400,
		},
		"the playback of a recording of a VM name that names every VM": {
			method: "POST", path: vncPlaybackPath, body: `{"recording":"` + testKeyboardRecording + `","vm":"all"}`, want: 400,
		},
		"a start with an old minimega": {
			set: func(c *fakeVNCCluster) { c.unsupported = true }, method: "POST", path: vncRecordingsPath,
			body: `{"type":"kb"}`, want: 501,
		},
		"a stopped experiment lists its recordings": {
			started: "-", set: func(c *fakeVNCCluster) { c.running = false }, method: "GET", path: vncRecordingsPath, want: 200,
		},
	} {
		t.Run(name, func(t *testing.T) {
			started := "2026-11-28T00:00:00Z"
			if tc.started == "-" {
				started = ""
			}

			useVNCRecordingExperiment(t, started)

			c := useVNCRecordingCluster(t)
			if tc.set != nil {
				tc.set(c)
			}

			server := serveAs(t, "alice", vncRecordingRole("test-experiment/*"))

			resp := do(t, tc.method, server.URL+tc.path, tc.body)
			if resp.StatusCode != tc.want {
				t.Fatalf("%s %s = %d, want %d: %s", tc.method, tc.path, resp.StatusCode, tc.want, readBody(t, resp))
			}

			path := tc.path
			if i := strings.IndexByte(path, '?'); i >= 0 {
				path = path[:i]
			}

			wantDocumentedBody(t, tc.method, path, resp)
		})
	}
}

// The error of a call that is not about the request or the VM's state is a 500, and its cause is not lost.
func TestVNCRecordingErrorStatus(t *testing.T) {
	for err, want := range map[error]int{
		vncrecording.ErrInvalid:                        http.StatusBadRequest,
		vncrecording.ErrUnsafeEvents:                   http.StatusBadRequest,
		vncrecording.ErrUnsupported:                    http.StatusNotImplemented,
		vncrecording.ErrNotFound:                       http.StatusNotFound,
		vncrecording.ErrStale:                          http.StatusConflict,
		mm.ErrVMNotFound:                               http.StatusNotFound,
		vncrecording.ErrRecording:                      http.StatusConflict,
		mm.ErrVNCRecordingExists:                       http.StatusConflict,
		mm.ErrVNCPlaybackNotRunning:                    http.StatusConflict,
		errors.New("minimega went away"):               http.StatusInternalServerError,
		vncrecording.ErrVMNotRunning:                   http.StatusConflict,
		vncrecording.ErrNotKeyboard:                    http.StatusBadRequest,
		mm.ErrVNCRecordingRunning:                      http.StatusConflict,
		mm.ErrInvalidVNCRecording:                      http.StatusBadRequest,
		vncrecording.ErrNotRunning:                     http.StatusConflict,
		mm.ErrVNCRecordingNotRunning:                   http.StatusConflict,
		mm.ErrVNCPlaybackRunning:                       http.StatusConflict,
		context.DeadlineExceeded:                       http.StatusInternalServerError,
		errors.Join(errors.New("a"), mm.ErrVMNotFound): http.StatusNotFound,
	} {
		r, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, vncRecordingsPath, nil)

		got := vncRecordingError(r, "test-experiment", "test-vm", err)

		var werr *weberror.WebError
		if !errors.As(got, &werr) {
			t.Fatalf("vncRecordingError(%v) = %v, want a web error", err, got)
		}

		if werr.Status != want {
			t.Errorf("vncRecordingError(%v) status = %d, want %d", err, werr.Status, want)
		}
	}
}

// contractScreenRecording is the framebuffer recording of test-vm that minimega writes in the contract fixture.
const contractScreenRecording = "20261128T110000.000Z.fb"

// useContractVNCRecordings gives the contract fixture its VNC recordings: those of useVNCRecordingCluster, and
// minimega records test-vm's screen into contractScreenRecording and plays a keyboard recording to it.
func useContractVNCRecordings(t *testing.T) {
	t.Helper()

	c := useVNCRecordingCluster(t)
	c.activities = []mm.VNCActivity{
		{
			Host: "head", VM: contractVM, Kind: mm.VNCRecordFramebuffer, Time: "5s",
			File: "/phenix/images/" + contractExp + "/vnc/" + contractVM + "/" + contractScreenRecording,
		},
		{Host: "head", VM: contractVM, Kind: mm.VNCPlaybackKeyboard, Time: "PAUSED"},
	}
	c.stored = append(c.stored, vncrecording.StoredFile{Path: "vnc/" + contractVM + "/" + contractScreenRecording})
}

// vncRecordings is the role of the vms/vnc-recordings verb on test-vm of the contract fixture.
func vncRecordings(verb string) rbac.Role {
	return testRole("vms/vnc-recordings", verb, contractExp+"/"+contractVM)
}

// vncPlayback is the role of the vms/vnc-playback verb on test-vm of the contract fixture.
func vncPlayback(verb string) rbac.Role {
	return testRole("vms/vnc-playback", verb, contractExp+"/"+contractVM)
}
