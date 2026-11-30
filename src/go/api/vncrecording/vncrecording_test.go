package vncrecording

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"phenix/util/mm"
)

// testDigest is the SHA-256 digest of a playback copy in the tests' listings.
const testDigest = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

// testStart is the start time of the fake cluster's clock.
var testStart = time.Date(2026, 11, 28, 9, 30, 15, 250_000_000, time.UTC) //nolint:gochecknoglobals // test value

// fakeCluster is a Cluster of one experiment, exp, whose VMs run on hosts, with the recordings and playbacks of
// activities, and the experiment files of stored, whose contents are in dir.
type fakeCluster struct {
	mu sync.Mutex

	running     bool
	unsupported bool
	states      map[string]string // the state of each VM, by name; RUNNING when not set
	hosts       map[string]string // the host of each VM, by name; the head node "head" when not set
	activities  []mm.VNCActivity
	stored      []StoredFile
	dir         string           // the head node copies of the files, by their paths
	fail        map[string]error // the error of each call, by its name
	calls       []string         // the calls that change something, in order
	now         time.Time
	startHook   func()            // runs in StartRecording, as minimega takes time to answer
	contents    map[string]string // the contents of the head node copies that Fetch gives, by path
	played      map[string][]byte // the bytes of each playback copy, by path
	source      map[string]string // the bytes of each recording on the node that recorded it, by path
	hostDigests []string          // the digests that the target host's copies have, in turn, before a right one
	deleted     []string          // the paths that Delete deleted
	hostSource  map[string]string // the bytes of a recording on one node, by "<host> <path>", over source
	hooks       map[string]func() // runs in the call of each name, after it is recorded
}

func newFakeCluster(t *testing.T) *fakeCluster {
	t.Helper()

	c := &fakeCluster{
		running: true, states: map[string]string{}, hosts: map[string]string{}, dir: t.TempDir(),
		fail: map[string]error{}, now: testStart, contents: map[string]string{}, played: map[string][]byte{},
		source: map[string]string{}, hostSource: map[string]string{}, hooks: map[string]func(){},
	}

	t.Cleanup(SetCluster(c))

	return c
}

func (c *fakeCluster) record(call string) error {
	name := strings.Fields(call)[0]

	c.mu.Lock()
	c.calls = append(c.calls, call)
	hook, err := c.hooks[name], c.fail[name]
	c.mu.Unlock()

	if hook != nil {
		hook()
	}

	return err
}

func (c *fakeCluster) Supported(context.Context) error {
	if c.unsupported {
		return ErrUnsupported
	}

	return nil
}

func (c *fakeCluster) Running(string) bool { return c.running }

func (c *fakeCluster) Activities(context.Context, string) ([]mm.VNCActivity, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.fail["Activities"]; err != nil {
		return nil, err
	}

	return slices.Clone(c.activities), nil
}

func (c *fakeCluster) Target(_ context.Context, _, vm string) (mm.VNCTarget, error) {
	if vm == "missing" {
		return mm.VNCTarget{}, &mm.VMNotFoundError{Err: errors.New("vm not found")}
	}

	state, host := c.states[vm], c.hosts[vm]
	if state == "" {
		state = "RUNNING"
	}

	if host == "" {
		host = "head"
	}

	return mm.VNCTarget{Host: host, State: state}, nil
}

func (c *fakeCluster) StartRecording(_ context.Context, _, host, vm, t, file string) error {
	if c.startHook != nil {
		c.startHook()
	}

	if err := c.record("StartRecording " + host + " " + vm + " " + t + " " + file); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.activities = append(c.activities, mm.VNCActivity{
		Host: host, VM: vm, Kind: "record " + t, Time: "0s", File: "/phenix/images/" + file,
	})

	// the next start is a millisecond later, as the real clock moves on
	c.now = c.now.Add(time.Millisecond)

	return nil
}

func (c *fakeCluster) StopRecording(_ context.Context, _, vm, t string) error {
	return c.record("StopRecording " + vm + " " + t)
}

func (c *fakeCluster) StartPlayback(_ context.Context, _, vm, file string) error {
	return c.record("StartPlayback " + vm + " " + file)
}

func (c *fakeCluster) StopPlayback(_ context.Context, _, vm string) error {
	return c.record("StopPlayback " + vm)
}

func (c *fakeCluster) Files(context.Context, string) ([]StoredFile, error) {
	if err := c.fail["Files"]; err != nil {
		return nil, err
	}

	return slices.Clone(c.stored), nil
}

// put stores the stopped recording rel with content, as a node lists it and as Fetch copies it.
func (c *fakeCluster) put(rel, content string) {
	c.stored = append(c.stored, StoredFile{Path: rel, Size: int64(len(content)), Host: "compute1"})
	c.contents[rel] = content
	c.source[rel] = content
}

func (c *fakeCluster) Fetch(_ context.Context, _, rel string, size int64, digest string) (string, error) {
	if err := c.record("Fetch " + rel + " " + digest); err != nil {
		return "", err
	}

	content := c.contents[rel]
	if int64(len(content)) != size || (digest != "" && sha256Hex([]byte(content)) != digest) {
		return "", fmt.Errorf("%w: %s", ErrStale, rel)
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

func (c *fakeCluster) WritePlayback(_ string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	rel := PlaybackDir + "/" + hex.EncodeToString(sum[:]) + ".kb"

	if err := c.record("WritePlayback " + rel); err != nil {
		return "", err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.played[rel] = slices.Clone(data)

	return rel, nil
}

func (c *fakeCluster) Digest(_ context.Context, host, full string) (string, error) {
	if err := c.record("Digest " + host + " " + full); err != nil {
		return "", err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	rel := strings.TrimPrefix(full, "exp/")
	if data, ok := c.played[rel]; ok {
		if len(c.hostDigests) > 0 {
			d := c.hostDigests[0]
			c.hostDigests = c.hostDigests[1:]

			return d, nil
		}

		return sha256Hex(data), nil
	}

	if content, ok := c.hostSource[host+" "+rel]; ok {
		return sha256Hex([]byte(content)), nil
	}

	return sha256Hex([]byte(c.source[rel])), nil
}

func (c *fakeCluster) RemoveFromHost(host, full string) error {
	return c.record("RemoveFromHost " + host + " " + full)
}

func (c *fakeCluster) Delete(_ context.Context, _, rel string) error {
	if err := c.record("Delete " + rel); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.deleted = append(c.deleted, rel)
	c.stored = slices.DeleteFunc(c.stored, func(f StoredFile) bool { return f.Path == rel })

	return nil
}

func (c *fakeCluster) CopyToHost(_ context.Context, full, host string) error {
	return c.record("CopyToHost " + full + " " + host)
}

func (c *fakeCluster) IsHeadnode(host string) bool { return host == "head" }

func (c *fakeCluster) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

// digests is the Digest calls that the fake saw.
func (c *fakeCluster) digests() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	var digests []string

	for _, call := range c.calls {
		if strings.HasPrefix(call, "Digest ") {
			digests = append(digests, call)
		}
	}

	return digests
}

func (c *fakeCluster) changes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	var changes []string

	for _, call := range c.calls {
		if !strings.HasPrefix(call, "Fetch ") && !strings.HasPrefix(call, "Digest ") {
			changes = append(changes, call)
		}
	}

	return changes
}

func TestID(t *testing.T) {
	t.Parallel()

	id := NewID(mm.VNCKeyboard, testStart.In(time.FixedZone("CST", -6*3600)))
	if want := "20261128T093015.250Z.kb"; id != want {
		t.Fatalf("NewID() = %q, want %q", id, want)
	}

	typ, start, err := ParseID(id)
	if err != nil || typ != mm.VNCKeyboard || !start.Equal(testStart) {
		t.Errorf("ParseID(%q) = %q, %v, %v, want kb, %v, nil", id, typ, start, err, testStart)
	}

	for _, bad := range []string{
		"", "20261128T093015.250Z.ss", "20261128T093015Z.kb", "../20261128T093015.250Z.kb", "20261128T093015.250Z.kb/x",
		"20261328T093015.250Z.kb", "20261128T093015.250Z.kb ", "a20261128T093015.250Z.kb", "20261128T093015.250Z.KB",
	} {
		if _, _, err := ParseID(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseID(%q) = %v, want an error wrapping ErrInvalid", bad, err)
		}
	}
}

func TestList(t *testing.T) {
	c := newFakeCluster(t)

	c.activities = []mm.VNCActivity{
		{Host: "compute1", VM: "web", Kind: mm.VNCRecordFramebuffer, Time: "2s",
			File: "/phenix/images/exp/vnc/web/20261128T100000.000Z.fb"},
		// a recording that someone started with phenix mm
		{Host: "compute1", VM: "web", Kind: mm.VNCRecordKeyboard, Time: "9s", File: "/tmp/mine.kb"},
		{Host: "compute1", VM: "web", Kind: mm.VNCPlaybackKeyboard, Time: "3s remaining",
			File: "/phenix/images/exp/vnc-playback/" + testDigest + ".kb"},
		{Host: "compute2", VM: "db", Kind: mm.VNCRecordKeyboard, Time: "1s",
			File: "/phenix/images/exp/vnc/db/20261128T110000.000Z.kb"},
	}
	c.stored = []StoredFile{
		{Path: "vnc/web/20261128T093015.250Z.kb", Size: 120, Host: "compute1"},
		// a copy made while it recorded
		{Path: "vnc/web/20261128T093015.250Z.kb", Size: 40, Host: "head"},
		{Path: "vnc/web/20261128T100000.000Z.fb", Size: 0},
		{Path: "vnc/web/20261127T080000.000Z.fb", Size: 9000},
		{Path: "vnc/web/notes.txt", Size: 3},
		{Path: "vnc/db/20261128T080000.000Z.kb", Size: 5},
		{Path: "vnc/webserver/20261128T080000.000Z.kb", Size: 5},
		{Path: "a.pcap", Size: 5},
	}

	got, err := List(context.Background(), "exp", "web")
	if err != nil {
		t.Fatalf("List() = %v", err)
	}

	want := Listing{
		Experiment: "exp", VM: "web", Running: true,
		Recordings: []Recording{
			{
				ID: "20261128T100000.000Z.fb", Type: mm.VNCFramebuffer, State: StateRecording,
				Start: "2026-11-28T10:00:00Z", Path: "vnc/web/20261128T100000.000Z.fb", Host: "compute1", Elapsed: "2s",
			},
			{Type: mm.VNCKeyboard, State: StateRecording, Host: "compute1", Elapsed: "9s"},
			{
				ID: "20261128T093015.250Z.kb", Type: mm.VNCKeyboard, State: StateStopped,
				Start: "2026-11-28T09:30:15.25Z", Path: "vnc/web/20261128T093015.250Z.kb", Size: 120,
			},
			{
				ID: "20261127T080000.000Z.fb", Type: mm.VNCFramebuffer, State: StateStopped,
				Start: "2026-11-27T08:00:00Z", Path: "vnc/web/20261127T080000.000Z.fb", Size: 9000,
			},
		},
		Playback: &Playback{
			State: PlaybackPlaying, Remaining: "3s remaining", Path: "vnc-playback/" + testDigest + ".kb",
		},
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("List() mismatch (-want +got):\n%s", diff)
	}
}

// A stopped experiment lists its stopped recordings without asking minimega, and a failed listing is an error.
func TestListStoppedAndFailed(t *testing.T) {
	c := newFakeCluster(t)
	c.running = false
	c.fail["Activities"] = errors.New("minimega was asked")
	c.stored = []StoredFile{{Path: "vnc/web/20261128T093015.250Z.kb", Size: 1}}

	got, err := List(context.Background(), "exp", "web")
	if err != nil {
		t.Fatalf("List() of a stopped experiment = %v", err)
	}

	if got.Running || len(got.Recordings) != 1 || got.Recordings[0].State != StateStopped || got.Playback != nil {
		t.Errorf("List() of a stopped experiment = %+v, want one stopped recording", got)
	}

	c.running = true

	if _, err := List(context.Background(), "exp", "web"); err == nil {
		t.Error("List() with a failed minimega listing = nil, want an error")
	}

	if _, err := List(context.Background(), "exp", "../web"); !errors.Is(err, ErrInvalid) {
		t.Errorf("List(../web) = %v, want an error wrapping ErrInvalid", err)
	}
}

func TestStart(t *testing.T) {
	c := newFakeCluster(t)
	c.hosts["web"] = "compute1"

	got, err := Start(context.Background(), "exp", "web", mm.VNCKeyboard)
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}

	want := Recording{
		ID: "20261128T093015.250Z.kb", Type: mm.VNCKeyboard, State: StateRecording, Start: "2026-11-28T09:30:15.25Z",
		Path: "vnc/web/20261128T093015.250Z.kb", Host: "compute1",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Start() mismatch (-want +got):\n%s", diff)
	}

	// the type is already recorded, the other one is not
	if _, err := Start(context.Background(), "exp", "web", mm.VNCKeyboard); !errors.Is(err, mm.ErrVNCRecordingRunning) {
		t.Errorf("Start(kb) again = %v, want an error wrapping ErrVNCRecordingRunning", err)
	}

	if _, err := Start(context.Background(), "exp", "web", mm.VNCFramebuffer); err != nil {
		t.Errorf("Start(fb) = %v", err)
	}

	wantCalls := []string{
		"StartRecording compute1 web kb exp/vnc/web/20261128T093015.250Z.kb",
		"StartRecording compute1 web fb exp/vnc/web/20261128T093015.251Z.fb",
	}
	if diff := cmp.Diff(wantCalls, c.changes()); diff != "" {
		t.Errorf("Start() calls mismatch (-want +got):\n%s", diff)
	}
}

func TestStartRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		set     func(*fakeCluster)
		vm, typ string
		want    error
	}{
		"an invalid type":               {vm: "web", typ: "ss", want: ErrInvalid},
		"a VM name that is a target":    {vm: "web[1-2]", typ: mm.VNCKeyboard, want: ErrInvalid},
		"a VM name with a parent":       {vm: "..", typ: mm.VNCKeyboard, want: ErrInvalid},
		"a stopped experiment":          {set: func(c *fakeCluster) { c.running = false }, vm: "web", typ: "kb", want: ErrNotRunning},
		"a VM that minimega lacks":      {vm: "missing", typ: mm.VNCKeyboard, want: mm.ErrVMNotFound},
		"an old minimega":               {set: func(c *fakeCluster) { c.unsupported = true }, vm: "web", typ: "kb", want: ErrUnsupported},
		"a VM that is not running":      {set: func(c *fakeCluster) { c.states["web"] = "QUIT" }, vm: "web", typ: "kb", want: ErrVMNotRunning},
		"a file that exists":            {set: func(c *fakeCluster) { c.fail["StartRecording"] = mm.ErrVNCRecordingExists }, vm: "web", typ: "fb", want: mm.ErrVNCRecordingExists},
		"a failed listing of minimega":  {set: func(c *fakeCluster) { c.fail["Activities"] = errors.New("boom") }, vm: "web", typ: "kb"},
		"minimega refusing the command": {set: func(c *fakeCluster) { c.fail["StartRecording"] = errors.New("boom") }, vm: "web", typ: "kb"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newFakeCluster(t)
			if tc.set != nil {
				tc.set(c)
			}

			_, err := Start(context.Background(), "exp", tc.vm, tc.typ)

			switch {
			case err == nil:
				t.Fatal("Start() = nil, want an error")
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("Start() = %v, want an error wrapping %v", err, tc.want)
			}
		})
	}
}

// Concurrent starts of one type of one VM start one recording; the others find it running.
func TestStartConcurrent(t *testing.T) {
	c := newFakeCluster(t)
	c.startHook = func() { time.Sleep(time.Millisecond) }

	const starts = 8

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		started int
		running int
	)

	for range starts {
		wg.Add(1)

		go func() {
			defer wg.Done()

			_, err := Start(context.Background(), "exp", "web", mm.VNCFramebuffer)

			mu.Lock()
			defer mu.Unlock()

			switch {
			case err == nil:
				started++
			case errors.Is(err, mm.ErrVNCRecordingRunning):
				running++
			default:
				t.Errorf("Start() = %v", err)
			}
		}()
	}

	wg.Wait()

	if started != 1 || running != starts-1 {
		t.Errorf("%d concurrent starts started %d and found %d running, want 1 and %d", starts, started, running,
			starts-1)
	}

	locks.mu.Lock()
	defer locks.mu.Unlock()

	if len(locks.m) != 0 {
		t.Errorf("the VM locks hold %d entries after the starts, want none", len(locks.m))
	}
}

func TestStop(t *testing.T) {
	c := newFakeCluster(t)
	c.activities = []mm.VNCActivity{
		{VM: "web", Kind: mm.VNCRecordKeyboard}, {VM: "web", Kind: mm.VNCRecordFramebuffer},
		{VM: "db", Kind: mm.VNCRecordKeyboard}, {VM: "web", Kind: mm.VNCPlaybackKeyboard},
	}

	stopped, err := Stop(context.Background(), "exp", "web", "")
	if err != nil || !slices.Equal(stopped, []string{mm.VNCFramebuffer, mm.VNCKeyboard}) {
		t.Errorf("Stop(every type) = %q, %v, want [fb kb], nil", stopped, err)
	}

	stopped, err = Stop(context.Background(), "exp", "db", mm.VNCKeyboard)
	if err != nil || !slices.Equal(stopped, []string{mm.VNCKeyboard}) {
		t.Errorf("Stop(db, kb) = %q, %v, want [kb], nil", stopped, err)
	}

	// a stop of what does not run, such as a second stop, stops nothing
	if _, err := Stop(context.Background(), "exp", "db", mm.VNCFramebuffer); !errors.Is(err, mm.ErrVNCRecordingNotRunning) {
		t.Errorf("Stop(db, fb) = %v, want an error wrapping ErrVNCRecordingNotRunning", err)
	}

	if _, err := Stop(context.Background(), "exp", "web", "ss"); !errors.Is(err, ErrInvalid) {
		t.Errorf("Stop(ss) = %v, want an error wrapping ErrInvalid", err)
	}

	want := []string{"StopRecording web fb", "StopRecording web kb", "StopRecording db kb"}
	if diff := cmp.Diff(want, c.changes()); diff != "" {
		t.Errorf("Stop() calls mismatch (-want +got):\n%s", diff)
	}

	// one failed stop leaves the other one done
	c.fail["StopRecording"] = errors.New("boom")

	if stopped, err := Stop(context.Background(), "exp", "web", ""); err == nil || len(stopped) != 0 {
		t.Errorf("Stop() with failing stops = %q, %v, want none and an error", stopped, err)
	}
}

func TestLocal(t *testing.T) {
	c := newFakeCluster(t)
	c.activities = []mm.VNCActivity{
		{VM: "web", Kind: mm.VNCRecordFramebuffer, File: "/phenix/images/exp/vnc/web/20261128T100000.000Z.fb"},
	}
	c.put("vnc/web/20261128T093015.250Z.kb", "1:KeyEvent,true,a\n")
	c.put("vnc/web/20261128T100000.000Z.fb", "")
	c.put("vnc/db/20261128T080000.000Z.kb", "1:KeyEvent,true,b\n")

	local, r, err := Local(context.Background(), "exp", "web", "20261128T093015.250Z.kb")
	if err != nil {
		t.Fatalf("Local() = %v", err)
	}

	if data, err := os.ReadFile(local); err != nil || string(data) != "1:KeyEvent,true,a\n" || r.Size != 18 {
		t.Errorf("Local() = %q (%q, %v), %+v, want the recording's copy", local, data, err, r)
	}

	// the copy is checked against the digest of the recorder's file, not only its size
	if diff := cmp.Diff([]string{"Digest compute1 exp/vnc/web/20261128T093015.250Z.kb"}, c.digests()); diff != "" {
		t.Errorf("Local() digests mismatch (-want +got):\n%s", diff)
	}

	// the head node gets a copy of the right size with other bytes
	c.contents["vnc/web/20261128T093015.250Z.kb"] = "1:KeyEvent,true,b\n"

	if _, _, err := Local(context.Background(), "exp", "web", "20261128T093015.250Z.kb"); !errors.Is(err, ErrStale) {
		t.Errorf("Local() of a copy that differs = %v, want an error wrapping ErrStale", err)
	}

	// the head node cannot get a complete copy
	c.contents["vnc/web/20261128T093015.250Z.kb"] = "1:KeyEvent"

	for recording, want := range map[string]error{
		"20261128T093015.250Z.kb": ErrStale,
		"20261128T100000.000Z.fb": ErrRecording,
		"20261128T080000.000Z.kb": ErrNotFound, // a recording of another VM
		"20261128T080000.000Z.fb": ErrNotFound,
		"../../a.pcap":            ErrInvalid,
	} {
		if _, _, err := Local(context.Background(), "exp", "web", recording); !errors.Is(err, want) {
			t.Errorf("Local(%q) = %v, want an error wrapping %v", recording, err, want)
		}
	}
}

// A stopped recording is deleted from every node; one that minimega writes, or another VM's, is not.
func TestDelete(t *testing.T) {
	c := newFakeCluster(t)
	c.activities = []mm.VNCActivity{
		{VM: "web", Kind: mm.VNCRecordFramebuffer, File: "/phenix/images/exp/vnc/web/20261128T100000.000Z.fb"},
	}
	c.put("vnc/web/20261128T093015.250Z.kb", "1:KeyEvent,true,a\n")
	c.put("vnc/web/20261128T100000.000Z.fb", "")
	c.put("vnc/db/20261128T080000.000Z.kb", "")

	if _, err := Delete(context.Background(), "exp", "web", "20261128T093015.250Z.kb"); err != nil {
		t.Fatalf("Delete() = %v", err)
	}

	for recording, want := range map[string]error{
		"20261128T093015.250Z.kb": ErrNotFound, // deleted
		"20261128T100000.000Z.fb": ErrRecording,
		"20261128T080000.000Z.kb": ErrNotFound,
	} {
		if _, err := Delete(context.Background(), "exp", "web", recording); !errors.Is(err, want) {
			t.Errorf("Delete(%q) = %v, want an error wrapping %v", recording, err, want)
		}
	}

	// a keyboard recording takes its playback copy along
	copyOf := func(content string) string { return PlaybackDir + "/" + sha256Hex([]byte(content)) + ".kb" }

	want := []string{"vnc/web/20261128T093015.250Z.kb", copyOf("1:KeyEvent,true,a\n")}
	if diff := cmp.Diff(want, c.deleted); diff != "" {
		t.Errorf("Delete() deleted mismatch (-want +got):\n%s", diff)
	}

	// a copy that minimega plays now stays
	c.put("vnc/web/20261126T093015.250Z.kb", "1:KeyEvent,true,c\n")
	c.activities = append(c.activities, mm.VNCActivity{
		VM: "db", Kind: mm.VNCPlaybackKeyboard, File: "/phenix/images/exp/" + copyOf("1:KeyEvent,true,c\n"),
	})
	c.deleted = nil

	if _, err := Delete(context.Background(), "exp", "web", "20261126T093015.250Z.kb"); err != nil {
		t.Fatalf("Delete() = %v", err)
	}

	if diff := cmp.Diff([]string{"vnc/web/20261126T093015.250Z.kb"}, c.deleted); diff != "" {
		t.Errorf("Delete() of a recording whose copy plays: deleted mismatch (-want +got):\n%s", diff)
	}

	// the experiment does not have to run
	c.running = false
	c.put("vnc/web/20261127T093015.250Z.kb", "")

	if _, err := Delete(context.Background(), "exp", "web", "20261127T093015.250Z.kb"); err != nil {
		t.Errorf("Delete() in a stopped experiment = %v", err)
	}
}

func TestPlay(t *testing.T) {
	const (
		recording = "20261128T093015.250Z.kb"
		events    = "# typed by the test\n178759303:PointerEvent,0,606,44\n578412037:KeyEvent,true,f\n" +
			"8141459:KeyEvent,false,f\n5ms:KeyEvent,true,U+20AC\n"
	)

	played := PlaybackDir + "/" + sha256Hex([]byte(events)) + ".kb"

	for name, tc := range map[string]struct {
		set       func(*fakeCluster)
		target    string
		recording string
		want      []string
		wantErr   error
	}{
		"to the VM on the head node": {
			target: "web", recording: recording,
			want: []string{"WritePlayback " + played, "StartPlayback web exp/" + played},
		},
		"to a VM on a compute node, copying the checked copy there first": {
			set:    func(c *fakeCluster) { c.hosts["web"] = "compute1" },
			target: "web", recording: recording,
			want: []string{
				"WritePlayback " + played, "CopyToHost exp/" + played + " compute1", "StartPlayback web exp/" + played,
			},
		},
		"a framebuffer recording": {
			target: "web", recording: "20261128T093015.250Z.fb", wantErr: ErrNotKeyboard,
		},
		"a file with a LoadFile event": {
			set: func(c *fakeCluster) {
				c.stored, c.contents = nil, map[string]string{}
				c.put("vnc/db/"+recording, "1:KeyEvent,true,a\n1:LoadFile,/etc/shadow\n")
			},
			target: "web", recording: recording, wantErr: ErrUnsafeEvents,
		},
		"to a compute node whose old copy differs, removed and copied again": {
			set: func(c *fakeCluster) {
				c.hosts["web"] = "compute1"
				c.hostDigests = []string{strings.Repeat("0", 64)}
			},
			target: "web", recording: recording,
			want: []string{
				"WritePlayback " + played, "CopyToHost exp/" + played + " compute1",
				"RemoveFromHost compute1 exp/" + played, "CopyToHost exp/" + played + " compute1",
				"StartPlayback web exp/" + played,
			},
		},
		"to a compute node that keeps a copy that differs": {
			set: func(c *fakeCluster) {
				c.hosts["web"] = "compute1"
				c.hostDigests = []string{strings.Repeat("0", 64), strings.Repeat("1", 64)}
			},
			target: "web", recording: recording,
			want: []string{
				"WritePlayback " + played, "CopyToHost exp/" + played + " compute1",
				"RemoveFromHost compute1 exp/" + played, "CopyToHost exp/" + played + " compute1",
				"RemoveFromHost compute1 exp/" + played,
			},
			wantErr: ErrStale,
		},
		"a head node copy of the right size with other bytes": {
			set:    func(c *fakeCluster) { c.contents["vnc/db/"+recording] = strings.Replace(events, "f", "g", 1) },
			target: "web", recording: recording, wantErr: ErrStale,
		},
		"a head node copy that is not the whole recording": {
			set:    func(c *fakeCluster) { c.contents["vnc/db/"+recording] = events[:20] },
			target: "web", recording: recording, wantErr: ErrStale,
		},
		"a recording over the limit": {
			set: func(c *fakeCluster) {
				c.stored = []StoredFile{{Path: "vnc/db/" + recording, Size: MaxPlaybackBytes + 1}}
				c.contents["vnc/db/"+recording] = strings.Repeat("#", MaxPlaybackBytes+1)
				c.source["vnc/db/"+recording] = c.contents["vnc/db/"+recording]
			},
			target: "web", recording: recording, wantErr: ErrUnsafeEvents,
		},
		"a VM that is not running": {
			set: func(c *fakeCluster) { c.states["web"] = "QUIT" }, target: "web", recording: recording,
			wantErr: ErrVMNotRunning,
		},
		"a VM that already plays": {
			set: func(c *fakeCluster) { c.fail["StartPlayback"] = mm.ErrVNCPlaybackRunning }, target: "web",
			recording: recording, want: []string{"WritePlayback " + played, "StartPlayback web exp/" + played},
			wantErr: mm.ErrVNCPlaybackRunning,
		},
		"a recording that does not exist": {
			target: "web", recording: "20201128T093015.250Z.kb", wantErr: ErrNotFound,
		},
		"a VM name that names every VM": {target: "all", recording: recording, wantErr: ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			c := newFakeCluster(t)
			c.put("vnc/db/"+recording, events)
			c.put("vnc/db/20261128T093015.250Z.fb", "")

			if tc.set != nil {
				tc.set(c)
			}

			_, err := Play(context.Background(), "exp", tc.target, "db", tc.recording)

			switch {
			case tc.wantErr == nil && err != nil:
				t.Fatalf("Play() = %v", err)
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
				t.Fatalf("Play() = %v, want an error wrapping %v", err, tc.wantErr)
			}

			if diff := cmp.Diff(tc.want, c.changes()); diff != "" {
				t.Errorf("Play() calls mismatch (-want +got):\n%s", diff)
			}

			// minimega plays exactly the bytes that were checked
			if got, ok := c.played[played]; ok && string(got) != events {
				t.Errorf("Play() wrote the playback copy %q, want the checked events", got)
			}
		})
	}
}

func TestStopPlayback(t *testing.T) {
	c := newFakeCluster(t)

	if err := StopPlayback(context.Background(), "exp", "web"); err != nil {
		t.Errorf("StopPlayback() = %v", err)
	}

	c.fail["StopPlayback"] = mm.ErrVNCPlaybackNotRunning

	if err := StopPlayback(context.Background(), "exp", "web"); !errors.Is(err, mm.ErrVNCPlaybackNotRunning) {
		t.Errorf("StopPlayback() again = %v, want an error wrapping ErrVNCPlaybackNotRunning", err)
	}

	c.running = false

	if err := StopPlayback(context.Background(), "exp", "web"); !errors.Is(err, ErrNotRunning) {
		t.Errorf("StopPlayback() of a stopped experiment = %v, want an error wrapping ErrNotRunning", err)
	}
}

func TestCheckEvents(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		content string
		ok      bool
	}{
		"a recording":        {content: "10:KeyEvent,true,a\r\n11:KeyEvent,false,a\n\n#: comment\n12:PointerEvent,511,65535,0\n", ok: true},
		"an empty file":      {content: "", ok: true},
		"durations":          {content: "5m3s:KeyEvent,true,Return\n1.5s:KeyEvent,false,Return\n", ok: true},
		"a LoadFile":         {content: "1:LoadFile,foo.kb\n"},
		"a WaitForIt":        {content: "1:WaitForIt,10s,/etc/passwd\n"},
		"a ClickIt":          {content: "1:ClickIt,10s,a.png\n"},
		"a key with a comma": {content: "1:KeyEvent,true,a,b\n"},
		"no time":            {content: "KeyEvent,true,a\n"},
		"a huge mask":        {content: "1:PointerEvent,1024,1,1\n"},
		"a long line":        {content: "1:KeyEvent,true," + strings.Repeat("a", 300) + "\n"},
		"an injected event":  {content: "PointerEvent,0,465,245\n"},
	} {
		err := checkEventsOf(strings.NewReader(tc.content), MaxPlaybackBytes)

		switch {
		case tc.ok && err != nil:
			t.Errorf("%s: checkEventsOf() = %v, want nil", name, err)
		case !tc.ok && !errors.Is(err, ErrUnsafeEvents):
			t.Errorf("%s: checkEventsOf() = %v, want an error wrapping ErrUnsafeEvents", name, err)
		}

		// the error never holds what the file says
		if err != nil && strings.Contains(err.Error(), "LoadFile") {
			t.Errorf("%s: checkEventsOf() = %v, which quotes the file", name, err)
		}
	}

	const limit = 64

	if err := checkEventsOf(strings.NewReader(strings.Repeat("1:KeyEvent,true,a\n", 3)), limit); err != nil {
		t.Errorf("checkEventsOf() of 54 bytes with a limit of %d = %v, want nil", limit, err)
	}

	if err := checkEventsOf(strings.NewReader(strings.Repeat("1:KeyEvent,true,a\n", 4)), limit); !errors.Is(err,
		ErrUnsafeEvents) {
		t.Errorf("checkEventsOf() of 72 bytes with a limit of %d = %v, want an error wrapping ErrUnsafeEvents", limit, err)
	}
}

// The digest that a copy is checked against comes from the nodes other than the head node, which hold the recording;
// a recording that only the head node lists, as one of a VM that it ran, is checked against nothing; copies on other
// nodes that differ are refused.
func TestSourceDigest(t *testing.T) {
	const rel = "vnc/web/20261128T093015.250Z.kb"

	for name, tc := range map[string]struct {
		hosts    []string
		override map[string]string
		want     string
		wantErr  error
	}{
		"a recording of a VM that the head node ran":    {hosts: []string{"head"}, want: ""},
		"a recording of a compute node":                 {hosts: []string{"compute1"}, want: sha256Hex([]byte("rec"))},
		"a recording of a compute node, copied to head": {hosts: []string{"head", "compute1"}, want: sha256Hex([]byte("rec"))},
		"copies on two compute nodes that agree":        {hosts: []string{"compute1", "compute2"}, want: sha256Hex([]byte("rec"))},
		"copies on two compute nodes that differ": {
			hosts: []string{"compute1", "compute2"}, override: map[string]string{"compute2 " + rel: "other"},
			wantErr: ErrStale,
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newFakeCluster(t)
			c.source[rel] = "rec"
			maps.Copy(c.hostSource, tc.override)

			got, err := sourceDigest(context.Background(), c, tc.hosts, "exp/"+rel)
			if !errors.Is(err, tc.wantErr) || got != tc.want {
				t.Fatalf("sourceDigest() = %q, %v, want %q, %v", got, err, tc.want, tc.wantErr)
			}

			for _, call := range c.digests() {
				if strings.HasPrefix(call, "Digest head ") {
					t.Errorf("sourceDigest() hashed the head node's copy: %s", call)
				}
			}
		})
	}
}

// A recording that only the head node lists is fetched without a digest to check, and played.
func TestPlayRecordingOfTheHeadNode(t *testing.T) {
	const recording = "20261128T093015.250Z.kb"

	c := newFakeCluster(t)
	c.put("vnc/db/"+recording, "1:KeyEvent,true,a\n")
	c.stored[0].Host = "head"

	if _, err := Play(context.Background(), "exp", "web", "db", recording); err != nil {
		t.Fatalf("Play() = %v", err)
	}

	if digests := c.digests(); len(digests) != 0 {
		t.Errorf("Play() hashed %v, want no node asked", digests)
	}
}

// waitForCall blocks the next call of name of c until release is closed, and returns a channel closed when the call
// is reached.
func waitForCall(c *fakeCluster, name string, release <-chan struct{}) <-chan struct{} {
	reached := make(chan struct{})

	var once sync.Once

	c.hooks[name] = func() {
		once.Do(func() { close(reached) })
		<-release
	}

	return reached
}

// called reports whether c saw a call that starts with prefix.
func (c *fakeCluster) called(prefix string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.ContainsFunc(c.calls, func(call string) bool { return strings.HasPrefix(call, prefix) })
}

// A deletion of a recording waits for a playback of it that has started, to another VM, so that the playback plays
// the recording and its copy is not deleted under it; once minimega plays the copy, the deletion keeps it.
func TestDeleteWaitsForPlayback(t *testing.T) {
	const recording = "20261128T093015.250Z.kb"

	c := newFakeCluster(t)
	c.put("vnc/db/"+recording, "1:KeyEvent,true,a\n")

	release := make(chan struct{})
	reached := waitForCall(c, "StartPlayback", release)

	played := make(chan error, 1)

	go func() {
		_, err := Play(context.Background(), "exp", "web", "db", recording)
		played <- err
	}()

	<-reached

	deleted := make(chan error, 1)

	go func() {
		_, err := Delete(context.Background(), "exp", "db", recording)
		deleted <- err
	}()

	select {
	case err := <-deleted:
		t.Fatalf("Delete() = %v while a playback of the recording starts, want it to wait", err)
	case <-time.After(50 * time.Millisecond):
	}

	if c.called("Delete ") {
		t.Fatal("Delete() deleted while a playback of the recording starts")
	}

	// minimega plays the copy once the start returns
	copyPath := PlaybackDir + "/" + sha256Hex([]byte("1:KeyEvent,true,a\n")) + ".kb"

	c.mu.Lock()
	c.activities = append(c.activities, mm.VNCActivity{
		VM: "web", Kind: mm.VNCPlaybackKeyboard, File: "/phenix/images/exp/" + copyPath,
	})
	c.mu.Unlock()
	close(release)

	if err := <-played; err != nil {
		t.Fatalf("Play() = %v", err)
	}

	if err := <-deleted; err != nil {
		t.Fatalf("Delete() = %v", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if diff := cmp.Diff([]string{"vnc/db/" + recording}, c.deleted); diff != "" {
		t.Errorf("Delete() deleted mismatch, want the copy that plays kept (-want +got):\n%s", diff)
	}
}

// A deletion waits for a download that copies the recording to the head node, so that the download does not leave a
// copy of a deleted recording behind; a download after the deletion finds no recording.
func TestDeleteWaitsForDownload(t *testing.T) {
	const recording = "20261128T093015.250Z.fb"

	c := newFakeCluster(t)
	c.put("vnc/web/"+recording, "screen")

	release := make(chan struct{})
	reached := waitForCall(c, "Fetch", release)

	fetched := make(chan error, 1)

	go func() {
		_, _, err := Local(context.Background(), "exp", "web", recording)
		fetched <- err
	}()

	<-reached

	deleted := make(chan error, 1)

	go func() {
		_, err := Delete(context.Background(), "exp", "web", recording)
		deleted <- err
	}()

	select {
	case err := <-deleted:
		t.Fatalf("Delete() = %v while a download copies the recording, want it to wait", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)

	if err := <-fetched; err != nil {
		t.Fatalf("Local() = %v", err)
	}

	if err := <-deleted; err != nil {
		t.Fatalf("Delete() = %v", err)
	}

	delete(c.hooks, "Fetch")

	if _, _, err := Local(context.Background(), "exp", "web", recording); !errors.Is(err, ErrNotFound) {
		t.Errorf("Local() after Delete() = %v, want an error wrapping ErrNotFound", err)
	}
}

// A playback from a VM to itself and a deletion of its recordings take their locks in the same order, so neither
// waits on the other forever.
func TestPlaybackToItselfAndDeleteDoNotDeadlock(t *testing.T) {
	const recording = "20261128T093015.250Z.kb"

	c := newFakeCluster(t)
	c.put("vnc/web/"+recording, "1:KeyEvent,true,a\n")
	c.put("vnc/web/20261128T093016.250Z.kb", "1:KeyEvent,true,b\n")

	var wg sync.WaitGroup

	for i := range 20 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			if i%2 == 0 {
				_, _ = Play(context.Background(), "exp", "web", "web", recording)
			} else {
				_, _ = Delete(context.Background(), "exp", "web", "20261128T093016.250Z.kb")
			}
		}()
	}

	done := make(chan struct{})

	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Play() and Delete() of one VM deadlock")
	}
}
