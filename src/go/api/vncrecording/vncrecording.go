// Package vncrecording records the VNC sessions of an experiment's VMs and plays keyboard recordings back, with the
// `vnc record`, `vnc play` and `vnc stop` commands of minimega (3.4.0 or later, which has the recorder and player fixes
// of minimega PR #1700).
//
// minimega writes a recording on the host that runs the VM, at <exp>/vnc/<vm>/<id> in its files directory. That
// folder is beside the experiment's files directory (<exp>/files), not in it, so only these routes, with the
// vms/vnc-recordings permissions of the VM, read, list or delete recordings: the experiment file routes, uploads and
// archives cannot. The ID is the recording's start time in UTC with milliseconds and the type as its extension, such
// as 20261128T093015.250Z.kb, so IDs sort by start time and no two recordings of a VM share one. phenix keeps no other
// state: what minimega records and plays now comes from its `vnc` listing, so a restart of phenix ui loses nothing,
// and minimega itself stops the recordings and the playback of a VM whose QEMU exits (a kill, a redeploy, a guest
// shutdown, an experiment stop). The recordings stay, as the experiment's files do, until a user deletes them.
//
// A download or a playback uses a head node copy of the recording only when it has the size of the largest copy that
// the mesh lists: minimega only appends to a recording, so a smaller copy is one made while it recorded. A playback
// reads that copy once, checks its events, and has minimega play a copy of those exact bytes, named by their SHA-256
// digest in <exp>/vnc-playback, so a change to the recording after the check cannot reach the VM.
//
// The package does no authorization: the web handlers check the role first.
package vncrecording

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"phenix/util/mm"
)

// The folders of an experiment's folder in minimega's files directory that hold the recordings, one folder for each
// VM, and the copies of the keyboard recordings that minimega plays.
const (
	Dir         = "vnc"
	PlaybackDir = "vnc-playback"
)

// MaxPlaybackBytes is the largest keyboard recording that phenix plays: 64 MiB, millions of events.
const MaxPlaybackBytes = 64 << 20

// maxEventLine is the longest line of a keyboard recording that phenix plays.
const maxEventLine = 256

// The states of a recording.
const (
	// StateRecording is a recording that minimega writes now.
	StateRecording = "recording"
	// StateStopped is a recording whose file minimega closed: a stop, a VM kill, or an experiment stop ended it.
	StateStopped = "stopped"
)

// The states of a playback.
const (
	PlaybackPlaying = "playing"
	PlaybackPaused  = "paused"
)

var (
	// ErrInvalid is wrapped by the error of a call whose type, VM name or recording ID is not valid.
	ErrInvalid = errors.New("invalid VNC recording request")

	// ErrUnsupported is wrapped by the error of a start or a stop when the head node runs a minimega older than
	// 3.4.0, whose VNC recorder and player do not work with current QEMU and noVNC.
	ErrUnsupported = errors.New("VNC recording is not supported")

	// ErrNotRunning is wrapped by the error of a recording or playback call for an experiment that is not running.
	ErrNotRunning = errors.New("experiment is not running")

	// ErrVMNotRunning is wrapped by the error of a start for a VM that QEMU does not run.
	ErrVMNotRunning = errors.New("VM is not running")

	// ErrNotFound is wrapped by the error of a call for a recording that the VM does not have.
	ErrNotFound = errors.New("VNC recording not found")

	// ErrRecording is wrapped by the error of a download or playback of a recording that minimega still writes.
	ErrRecording = errors.New("minimega is still writing the VNC recording; stop it first")

	// ErrStale is wrapped by the error of a download or playback when no head node copy of the recording has the size
	// that the listing gave, so phenix cannot tell that it has the whole recording.
	ErrStale = errors.New("no complete copy of the VNC recording reached the head node")

	// ErrNotKeyboard is wrapped by the error of a playback of a framebuffer recording: minimega plays only keyboard
	// recordings.
	ErrNotKeyboard = errors.New("only keyboard recordings can be played to a VM")

	// ErrUnsafeEvents is wrapped by the error of a playback of a file that has a line other than a key or pointer
	// event or a comment. minimega's LoadFile, WaitForIt and ClickIt events read other files on the VM's host, which a
	// recording never has.
	ErrUnsafeEvents = errors.New("the file has events that a VNC keyboard recording does not have")
)

// id matches a recording ID: the UTC start time, with milliseconds, and the type.
var id = regexp.MustCompile(`^(\d{8}T\d{6}\.\d{3}Z)\.(kb|fb)$`)

// idTime is the layout of the time in a recording ID.
const idTime = "20060102T150405.000Z"

// NewID returns the ID of a recording of type t that starts at start.
func NewID(t string, start time.Time) string {
	return start.UTC().Format(idTime) + "." + t
}

// ParseID returns the type and the start time of the recording ID, and an error wrapping ErrInvalid for a string that
// is not one.
func ParseID(s string) (string, time.Time, error) {
	m := id.FindStringSubmatch(s)
	if m == nil {
		return "", time.Time{}, fmt.Errorf("%w: %q is not a recording ID such as 20261128T093015.250Z.kb", ErrInvalid, s)
	}

	start, err := time.Parse(idTime, m[1])
	if err != nil {
		return "", time.Time{}, fmt.Errorf("%w: %q has no valid time: %w", ErrInvalid, s, err)
	}

	return m[2], start, nil
}

// FilePath is the path of the recording ID of VM vm, relative to the experiment's folder in minimega's files directory.
func FilePath(vm, recording string) string {
	return path.Join(Dir, vm, recording)
}

// mmPath is the path of the recording ID of VM vm of experiment exp, relative to minimega's files directory.
func mmPath(exp, vm, recording string) string {
	return path.Join(exp, FilePath(vm, recording))
}

// Recording is one recording of a VM.
type Recording struct {
	// ID names the recording among those of the VM; "" for a recording that minimega writes to a file that phenix
	// did not name, as one started with `phenix mm vnc record`.
	ID string `json:"id"`
	// Type is kb or fb.
	Type string `json:"type"`
	// State is recording or stopped.
	State string `json:"state"`
	// Start is when the recording started, RFC 3339 in UTC; "" when phenix did not name the file.
	Start string `json:"start"`
	// Path is the file, relative to the experiment's folder in minimega's files directory; "" when phenix did not
	// name it.
	Path string `json:"path"`
	// Size is the size of the file in bytes, as the listing saw it; 0 while minimega writes it.
	Size int64 `json:"size"`
	// Host is the mesh node that writes the file, while it records.
	Host string `json:"host"`
	// Elapsed is how long the recording has run, as minimega says, while it records.
	Elapsed string `json:"elapsed"`
}

// Playback is the keyboard playback that minimega runs on a VM.
type Playback struct {
	// State is playing or paused.
	State string `json:"state"`
	// Remaining is how long the playback has left, as minimega says, such as "4.5s remaining"; "" when it is paused.
	Remaining string `json:"remaining"`
	// Path is the file that plays, relative to the experiment's folder in minimega's files directory: a copy in
	// vnc-playback; "" when it is not in that folder.
	Path string `json:"path"`
}

// Listing is the recordings of a VM, newest first, and its playback.
type Listing struct {
	Experiment string      `json:"experiment"`
	VM         string      `json:"vm"`
	Recordings []Recording `json:"recordings"`
	// Playback is the playback to the VM, nil for none.
	Playback *Playback `json:"playback"`
	// Running tells whether the experiment runs; a stopped experiment lists only its stopped recordings.
	Running bool `json:"running"`
}

// validVM returns an error wrapping ErrInvalid for an experiment or VM name that phenix does not write into a
// recording's path.
func validVM(exp, vm string) error {
	if err := mm.ValidateVNCName(exp); err != nil {
		return fmt.Errorf("%w: experiment: %w", ErrInvalid, err)
	}

	if err := mm.ValidateVNCName(vm); err != nil {
		return fmt.Errorf("%w: VM: %w", ErrInvalid, err)
	}

	return nil
}

// List returns the recordings of the VM vm of the experiment exp and its playback. Only a running experiment has
// recordings that minimega writes, so a stopped one is not asked about: asking would make its namespace again. ctx
// bounds the minimega commands.
func List(ctx context.Context, exp, vm string) (Listing, error) {
	if err := validVM(exp, vm); err != nil {
		return Listing{}, err
	}

	listing, _, err := list(ctx, exp, vm)

	return listing, err
}

// list is List, also returning the node copies of the experiment's recording files that it read.
func list(ctx context.Context, exp, vm string) (Listing, []StoredFile, error) {
	c := currentCluster()
	listing := Listing{Experiment: exp, VM: vm, Recordings: []Recording{}, Playback: nil, Running: c.Running(exp)}

	var activities []mm.VNCActivity

	if listing.Running {
		var err error

		if activities, err = c.Activities(ctx, exp); err != nil {
			return Listing{}, nil, fmt.Errorf("listing the VNC recordings of VM %s: %w", vm, err)
		}
	}

	stored, err := c.Files(ctx, exp)
	if err != nil {
		return Listing{}, nil, fmt.Errorf("listing the VNC recording files of VM %s: %w", vm, err)
	}

	listing.Recordings = merge(exp, vm, activities, stored)
	listing.Playback = playback(exp, vm, activities)

	return listing, stored, nil
}

// StoredFile is one copy of a recording file that a mesh node or the head node lists: its path relative to the
// experiment's folder in minimega's files directory, its size, and the node.
type StoredFile struct {
	Path string
	Size int64
	Host string
}

// merge returns the recordings of VM vm: those that minimega writes, from activities, and the files of stored in the
// VM's recording folder whose names are recording IDs, newest first.
func merge(exp, vm string, activities []mm.VNCActivity, stored []StoredFile) []Recording {
	var (
		recordings = []Recording{}
		active     = map[string]bool{}
	)

	for _, a := range activities {
		t, ok := a.Recording()
		if !ok || a.VM != vm {
			continue
		}

		r := Recording{ID: "", Type: t, State: StateRecording, Start: "", Path: "", Size: 0, Host: a.Host, Elapsed: a.Time}

		if rel, ok := experimentFile(exp, a.File); ok {
			if dir, name := path.Split(rel); dir == Dir+"/"+vm+"/" {
				if rt, start, err := ParseID(name); err == nil && rt == t {
					r.ID, r.Start, r.Path = name, start.Format(time.RFC3339Nano), rel
					active[name] = true
				}
			}
		}

		recordings = append(recordings, r)
	}

	var (
		prefix  = Dir + "/" + vm + "/"
		stopped = map[string]int{} // the index in recordings of each stopped recording, by ID
	)

	for _, f := range stored {
		name, ok := strings.CutPrefix(f.Path, prefix)
		if !ok || active[name] {
			continue
		}

		t, start, err := ParseID(name)
		if err != nil {
			continue
		}

		// several nodes may list a copy: the recording is the largest, as minimega only appends to it
		if i, ok := stopped[name]; ok {
			recordings[i].Size = max(recordings[i].Size, f.Size)

			continue
		}

		stopped[name] = len(recordings)

		recordings = append(recordings, Recording{
			ID: name, Type: t, State: StateStopped, Start: start.Format(time.RFC3339Nano), Path: f.Path, Size: f.Size,
			Host: "", Elapsed: "",
		})
	}

	// the recordings that minimega writes first, then newest first: IDs sort by start time
	slices.SortStableFunc(recordings, func(a, b Recording) int {
		if a.State != b.State {
			if a.State == StateRecording {
				return -1
			}

			return 1
		}

		return strings.Compare(b.ID, a.ID)
	})

	return recordings
}

// playback is the playback of VM vm among activities, nil for none.
func playback(exp, vm string, activities []mm.VNCActivity) *Playback {
	for _, a := range activities {
		if !a.Playback() || a.VM != vm {
			continue
		}

		p := &Playback{State: PlaybackPlaying, Remaining: a.Time, Path: ""}
		if a.Paused() {
			p.State, p.Remaining = PlaybackPaused, ""
		}

		if rel, ok := experimentFile(exp, a.File); ok {
			p.Path = rel
		}

		return p
	}

	return nil
}

// experimentFile returns the path, relative to the experiment's folder in minimega's files directory, of a file in its
// vnc or vnc-playback folder that minimega names with its full path, and false for a file anywhere else.
func experimentFile(exp, full string) (string, bool) {
	full = path.Clean(full)

	for _, dir := range []string{Dir, PlaybackDir} {
		if _, rel, ok := strings.Cut(full, "/"+exp+"/"+dir+"/"); ok && rel != "" {
			return dir + "/" + rel, true
		}
	}

	return "", false
}

// locks serializes the starts and stops of the recordings and the playbacks of each VM in this process, so that two
// requests do not both find a type free and both start it.
//
//nolint:gochecknoglobals // one table for the process
var locks = struct {
	mu sync.Mutex
	m  map[string]*keyLock
}{mu: sync.Mutex{}, m: map[string]*keyLock{}}

type keyLock struct {
	mu    sync.RWMutex
	users int
}

// lockKey locks the lock of key in the table, shared when shared, and returns the unlock.
func lockKey(key string, shared bool) func() {
	locks.mu.Lock()

	l := locks.m[key]
	if l == nil {
		l = &keyLock{mu: sync.RWMutex{}, users: 0}
		locks.m[key] = l
	}

	l.users++
	locks.mu.Unlock()

	if shared {
		l.mu.RLock()
	} else {
		l.mu.Lock()
	}

	return func() {
		if shared {
			l.mu.RUnlock()
		} else {
			l.mu.Unlock()
		}

		locks.mu.Lock()
		defer locks.mu.Unlock()

		if l.users--; l.users == 0 {
			delete(locks.m, key)
		}
	}
}

// lockVM locks the VM vm of experiment exp, for the starts and stops of its recordings and of the playback to it, and
// returns the unlock.
func lockVM(exp, vm string) func() {
	return lockKey("vm "+exp+"/"+vm, false)
}

// lockFiles locks the recording files of the VM vm of experiment exp, and returns the unlock: shared to read one onto
// the head node (a download, a view, the source of a playback), alone to delete one, so that a read never brings back
// a deleted recording's copy and a playback never plays one. The locks are taken in the order files, VM, playback
// copies.
func lockFiles(exp, vm string, shared bool) func() {
	return lockKey("files "+exp+"/"+vm, shared)
}

// playbackCopies is held shared from the write of a playback copy until minimega plays it, and alone while Delete
// checks that no playback uses a copy and deletes it: two recordings with the same bytes share their copy.
//
//nolint:gochecknoglobals // one lock for the process
var playbackCopies sync.RWMutex

// liveTarget returns the VM vm of the running experiment exp, an error wrapping ErrNotRunning, ErrVMNotRunning or
// mm.ErrVMNotFound otherwise.
func liveTarget(ctx context.Context, c Cluster, exp, vm string) (mm.VNCTarget, error) {
	if !c.Running(exp) {
		return mm.VNCTarget{}, fmt.Errorf("%w: %s", ErrNotRunning, exp)
	}

	target, err := c.Target(ctx, exp, vm)
	if err != nil {
		return mm.VNCTarget{}, fmt.Errorf("finding VM %s: %w", vm, err)
	}

	if !target.Live() {
		return mm.VNCTarget{}, fmt.Errorf("%w: VM %s is %s", ErrVMNotRunning, vm, strings.ToLower(target.State))
	}

	return target, nil
}

// Start starts a recording of type t (kb or fb) of the VM vm of the running experiment exp, and returns it. Its error
// wraps mm.ErrVNCRecordingRunning when minimega already records the VM with that type, and mm.ErrVNCRecordingExists
// when its file exists. ctx bounds the minimega commands until the recording starts.
func Start(ctx context.Context, exp, vm, t string) (Recording, error) {
	if err := validVM(exp, vm); err != nil {
		return Recording{}, err
	}

	if err := mm.ValidateVNCType(t); err != nil {
		return Recording{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}

	c := currentCluster()

	if err := c.Supported(ctx); err != nil {
		return Recording{}, err //nolint:wrapcheck // the error says why
	}

	unlock := lockVM(exp, vm)
	defer unlock()

	target, err := liveTarget(ctx, c, exp, vm)
	if err != nil {
		return Recording{}, err
	}

	activities, err := c.Activities(ctx, exp)
	if err != nil {
		return Recording{}, fmt.Errorf("listing the VNC recordings of VM %s: %w", vm, err)
	}

	for _, a := range activities {
		if running, ok := a.Recording(); ok && a.VM == vm && running == t {
			return Recording{}, fmt.Errorf("%w: %s recording of VM %s", mm.ErrVNCRecordingRunning, t, vm)
		}
	}

	start := c.Now()
	name := NewID(t, start)

	if err := c.StartRecording(ctx, exp, target.Host, vm, t, mmPath(exp, vm, name)); err != nil {
		return Recording{}, err //nolint:wrapcheck // the error names the VM and the type
	}

	return Recording{
		ID: name, Type: t, State: StateRecording, Start: start.UTC().Truncate(time.Millisecond).Format(time.RFC3339Nano),
		Path: FilePath(vm, name), Size: 0, Host: target.Host, Elapsed: "",
	}, nil
}

// Stop stops the recordings of the VM vm of experiment exp: the one of type t, or each one when t is "". It returns
// the types that it stopped. Its error wraps mm.ErrVNCRecordingNotRunning when there is nothing to stop.
func Stop(ctx context.Context, exp, vm, t string) ([]string, error) {
	if err := validVM(exp, vm); err != nil {
		return nil, err
	}

	types := []string{mm.VNCKeyboard, mm.VNCFramebuffer}

	if t != "" {
		if err := mm.ValidateVNCType(t); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
		}

		types = []string{t}
	}

	c := currentCluster()

	if err := c.Supported(ctx); err != nil {
		return nil, err //nolint:wrapcheck // the error says why
	}

	if !c.Running(exp) {
		return nil, fmt.Errorf("%w: %s", ErrNotRunning, exp)
	}

	unlock := lockVM(exp, vm)
	defer unlock()

	activities, err := c.Activities(ctx, exp)
	if err != nil {
		return nil, fmt.Errorf("listing the VNC recordings of VM %s: %w", vm, err)
	}

	var stop []string

	for _, a := range activities {
		if running, ok := a.Recording(); ok && a.VM == vm && slices.Contains(types, running) &&
			!slices.Contains(stop, running) {
			stop = append(stop, running)
		}
	}

	if len(stop) == 0 {
		return nil, fmt.Errorf("%w: VM %s", mm.ErrVNCRecordingNotRunning, vm)
	}

	slices.Sort(stop)

	var (
		stopped []string
		errs    []error
	)

	// the first stop is the first change: the others run whatever ctx says
	change := ctx

	for _, running := range stop {
		if err := c.StopRecording(change, exp, vm, running); err != nil {
			errs = append(errs, err)

			continue
		}

		stopped = append(stopped, running)
		change = context.WithoutCancel(ctx)
	}

	return stopped, errors.Join(errs...)
}

// stoppedRecording returns the stopped recording ID of VM vm of experiment exp, by its listed file: an error wrapping
// ErrRecording while minimega writes it, and ErrNotFound when the VM has no such file.
func stoppedRecording(ctx context.Context, exp, vm, recording string) (Recording, error) {
	r, _, err := stoppedRecordingCopies(ctx, exp, vm, recording)

	return r, err
}

// stoppedRecordingCopies is stoppedRecording, also returning the nodes that list a copy of the recording of its size.
func stoppedRecordingCopies(ctx context.Context, exp, vm, recording string) (Recording, []string, error) {
	if _, _, err := ParseID(recording); err != nil {
		return Recording{}, nil, err
	}

	listing, stored, err := list(ctx, exp, vm)
	if err != nil {
		return Recording{}, nil, err
	}

	for _, r := range listing.Recordings {
		if r.ID != recording {
			continue
		}

		if r.State == StateRecording {
			return Recording{}, nil, fmt.Errorf("%w: %s", ErrRecording, r.Path)
		}

		var hosts []string

		for _, f := range stored {
			if f.Path == r.Path && f.Size == r.Size && !slices.Contains(hosts, f.Host) {
				hosts = append(hosts, f.Host)
			}
		}

		return r, hosts, nil
	}

	return Recording{}, nil, fmt.Errorf("%w: %s of VM %s", ErrNotFound, recording, vm)
}

// sourceDigest returns the SHA-256 digest, as hex, of the recording file at full (relative to minimega's files
// directory) on the nodes of hosts other than the head node. minimega writes a recording only on the host of its VM,
// and phenix copies it only to the head node, so a copy on another node is the recording; the head node holds either
// copies or, for a VM that it ran, the recording itself. It returns "" when only the head node lists the file, which
// is then the recording. Copies on several other nodes, as a VM that moved could leave under one name only by a
// copy made outside phenix, must agree, or its error wraps ErrStale.
func sourceDigest(ctx context.Context, c Cluster, hosts []string, full string) (string, error) {
	var digest, from string

	for _, host := range hosts {
		if c.IsHeadnode(host) {
			continue
		}

		got, err := c.Digest(ctx, host, full)
		if err != nil {
			return "", fmt.Errorf("hashing %s on %s: %w", full, host, err)
		}

		if digest != "" && got != digest {
			return "", fmt.Errorf("%w: the copies of %s on %s and %s differ", ErrStale, path.Base(full), from, host)
		}

		digest, from = got, host
	}

	return digest, nil
}

// Local returns the path on the head node of a copy of the stopped recording ID of the VM vm of experiment exp, and
// the recording. The copy has the size that the nodes list and the SHA-256 digest of the file on the node that
// recorded it: minimega's file transfers check neither, and keep a head node file of the same name. Its error wraps
// ErrRecording while minimega still writes the file, ErrNotFound when the VM has no such recording, and ErrStale when
// no such copy reaches the head node.
func Local(ctx context.Context, exp, vm, recording string) (string, Recording, error) {
	if err := validVM(exp, vm); err != nil {
		return "", Recording{}, err
	}

	unlock := lockFiles(exp, vm, true)
	defer unlock()

	local, r, _, err := localCopy(ctx, exp, vm, recording)

	return local, r, err
}

// localCopy is Local without the lock, which the caller holds shared, also returning the digest that the copy has,
// "" when the head node holds the only copy.
func localCopy(ctx context.Context, exp, vm, recording string) (string, Recording, string, error) {
	if err := validVM(exp, vm); err != nil {
		return "", Recording{}, "", err
	}

	r, hosts, err := stoppedRecordingCopies(ctx, exp, vm, recording)
	if err != nil {
		return "", Recording{}, "", err
	}

	c := currentCluster()

	digest, err := sourceDigest(ctx, c, hosts, path.Join(exp, r.Path))
	if err != nil {
		return "", Recording{}, "", err
	}

	local, err := c.Fetch(ctx, exp, r.Path, r.Size, digest)
	if err != nil {
		return "", Recording{}, "", fmt.Errorf("getting %s: %w", r.Path, err)
	}

	return local, r, digest, nil
}

// sha256Hex is the SHA-256 digest of data, as hex.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

// Delete deletes the stopped recording ID of the VM vm of experiment exp from every node, and, for a keyboard recording,
// its playback copy unless minimega plays that now. Its error wraps
// ErrRecording while minimega still writes it, and ErrNotFound when the VM has no such recording. The experiment
// does not have to run.
func Delete(ctx context.Context, exp, vm, recording string) (Recording, error) {
	if err := validVM(exp, vm); err != nil {
		return Recording{}, err
	}

	unlock := lockFiles(exp, vm, false)
	defer unlock()

	r, hosts, err := stoppedRecordingCopies(ctx, exp, vm, recording)
	if err != nil {
		return Recording{}, err
	}

	c := currentCluster()

	// the playback copy of the recording, if one was played: its name is the digest, which only a node can tell
	var copyPath string

	if len(hosts) > 0 {
		if digest, err := c.Digest(ctx, hosts[0], path.Join(exp, r.Path)); err == nil {
			copyPath = PlaybackDir + "/" + digest + "." + mm.VNCKeyboard
		}
	}

	if err := c.Delete(ctx, exp, r.Path); err != nil {
		return Recording{}, fmt.Errorf("deleting %s: %w", r.Path, err)
	}

	if r.Type != mm.VNCKeyboard || copyPath == "" {
		return r, nil
	}

	playbackCopies.Lock()
	defer playbackCopies.Unlock()

	if playing, err := playsCopy(ctx, c, exp, copyPath); err != nil || playing {
		return r, err
	}

	if err := c.Delete(ctx, exp, copyPath); err != nil {
		return r, fmt.Errorf("deleting the playback copy of %s: %w", r.Path, err)
	}

	return r, nil
}

// playsCopy reports whether minimega plays the playback copy rel (relative to the experiment's folder) to a VM of
// the experiment exp now.
func playsCopy(ctx context.Context, c Cluster, exp, rel string) (bool, error) {
	if !c.Running(exp) {
		return false, nil
	}

	activities, err := c.Activities(ctx, exp)
	if err != nil {
		return false, fmt.Errorf("listing the VNC playbacks of experiment %s: %w", exp, err)
	}

	for _, a := range activities {
		if got, ok := experimentFile(exp, a.File); ok && a.Playback() && got == rel {
			return true, nil
		}
	}

	return false, nil
}

// Play plays the stopped keyboard recording ID of the VM source to the VM target, both of the running experiment exp.
// It reads a complete head node copy of the recording once, checks that it has only key and pointer events and
// comments, and has minimega play a copy of exactly those bytes, named by their digest and copied to the host of
// target. Its error wraps ErrNotKeyboard for a framebuffer recording, ErrUnsafeEvents for a file with other events or
// over MaxPlaybackBytes, and mm.ErrVNCPlaybackRunning when minimega already plays to target. A playback never leaves
// the experiment: minimega runs it in the experiment's namespace.
func Play(ctx context.Context, exp, target, source, recording string) (Recording, error) {
	if err := validVM(exp, target); err != nil {
		return Recording{}, err
	}

	if err := validVM(exp, source); err != nil {
		return Recording{}, err
	}

	t, _, err := ParseID(recording)
	if err != nil {
		return Recording{}, err
	}

	if t != mm.VNCKeyboard {
		return Recording{}, fmt.Errorf("%w: %s", ErrNotKeyboard, recording)
	}

	c := currentCluster()

	if err := c.Supported(ctx); err != nil {
		return Recording{}, err //nolint:wrapcheck // the error says why
	}

	if !c.Running(exp) {
		return Recording{}, fmt.Errorf("%w: %s", ErrNotRunning, exp)
	}

	unlockFiles := lockFiles(exp, source, true)
	defer unlockFiles()

	local, r, digest, err := localCopy(ctx, exp, source, recording)
	if err != nil {
		return Recording{}, err
	}

	events, err := readEvents(local, r.Size)
	if err != nil {
		return Recording{}, err
	}

	// the bytes checked are the recorder's file, not a copy changed after the fetch checked it
	sum := sha256Hex(events)
	if digest != "" && sum != digest {
		return Recording{}, fmt.Errorf("%w: the head node copy of %s changed after it was checked", ErrStale, r.Path)
	}

	unlock := lockVM(exp, target)
	defer unlock()

	host, err := liveTarget(ctx, c, exp, target)
	if err != nil {
		return Recording{}, err
	}

	playbackCopies.RLock()
	defer playbackCopies.RUnlock()

	played, err := c.WritePlayback(exp, events)
	if err != nil {
		return Recording{}, fmt.Errorf("writing the playback copy of %s: %w", r.Path, err)
	}

	full := path.Join(exp, played)

	if !c.IsHeadnode(host.Host) {
		if err := copyChecked(ctx, c, full, host.Host, sum); err != nil {
			return Recording{}, err
		}
	}

	if err := c.StartPlayback(ctx, exp, target, full); err != nil {
		return Recording{}, err //nolint:wrapcheck // the error names the VM
	}

	return r, nil
}

// copyChecked has host get the playback copy at full (relative to minimega's files directory), whose SHA-256 digest
// is sum, and checks the digest of host's copy. minimega's file get keeps a file of the name that host already has, so
// a copy that differs, as one that a failed transfer left, is removed and fetched once more. Its error wraps ErrStale
// when host's copy still differs.
func copyChecked(ctx context.Context, c Cluster, full, host, sum string) error {
	for attempt := 0; ; attempt++ {
		if err := c.CopyToHost(full, host); err != nil {
			return fmt.Errorf("copying %s to host %s: %w", path.Base(full), host, err)
		}

		got, err := c.Digest(ctx, host, full)
		if err != nil {
			return fmt.Errorf("hashing %s on host %s: %w", path.Base(full), host, err)
		}

		if got == sum {
			return nil
		}

		if err := c.RemoveFromHost(host, full); err != nil {
			return fmt.Errorf("removing the copy of %s on host %s that differs: %w", path.Base(full), host, err)
		}

		if attempt > 0 {
			return fmt.Errorf("%w: the copy of %s on host %s has the digest %s", ErrStale, path.Base(full), host, got)
		}
	}
}

// StopPlayback stops the playback to the VM vm of the running experiment exp. Its error wraps
// mm.ErrVNCPlaybackNotRunning when the VM has none.
func StopPlayback(ctx context.Context, exp, vm string) error {
	if err := validVM(exp, vm); err != nil {
		return err
	}

	c := currentCluster()

	if err := c.Supported(ctx); err != nil {
		return err //nolint:wrapcheck // the error says why
	}

	if !c.Running(exp) {
		return fmt.Errorf("%w: %s", ErrNotRunning, exp)
	}

	unlock := lockVM(exp, vm)
	defer unlock()

	return c.StopPlayback(ctx, exp, vm) //nolint:wrapcheck // the error names the VM
}

// keyboardEvent matches a line of a keyboard recording as minimega's recorder writes it: the time delta in
// nanoseconds, or a Go duration as a hand-written file has it, then a key event (a keysym name, or U+ and the hex
// code of a keysym that minimega has no name for) or a pointer event.
var keyboardEvent = regexp.MustCompile(
	`^(?:\d{1,19}|[0-9.]+(?:ns|us|µs|ms|s|m|h)(?:[0-9.]+(?:ns|us|µs|ms|s|m|h))*):` +
		`(?:KeyEvent,(?:true|false),[A-Za-z0-9_+]{1,64}|PointerEvent,\d{1,3},\d{1,5},\d{1,5})$`,
)

// readEvents reads the keyboard recording local, which must be a regular file of size bytes, and returns its bytes
// when each line is a key or pointer event, a comment or empty. Its error wraps ErrUnsafeEvents for other lines or a
// file over MaxPlaybackBytes, and ErrStale for a file whose size is not size.
func readEvents(local string, size int64) ([]byte, error) {
	if size > MaxPlaybackBytes {
		return nil, fmt.Errorf("%w: the file has %d bytes, the limit is %d", ErrUnsafeEvents, size, MaxPlaybackBytes)
	}

	f, err := openRegular(local)
	if err != nil {
		return nil, fmt.Errorf("reading the events of %s: %w", path.Base(local), err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("reading the events of %s: %w", path.Base(local), err)
	}

	if !info.Mode().IsRegular() || info.Size() != size {
		return nil, fmt.Errorf("%w: %s changed after the listing", ErrStale, path.Base(local))
	}

	data, err := io.ReadAll(io.LimitReader(f, size+1))
	if err != nil {
		return nil, fmt.Errorf("reading the events of %s: %w", path.Base(local), err)
	}

	if int64(len(data)) != size {
		return nil, fmt.Errorf("%w: %s changed while it was read", ErrStale, path.Base(local))
	}

	if err := checkEventsOf(bytes.NewReader(data), MaxPlaybackBytes); err != nil {
		return nil, err
	}

	return data, nil
}

// checkEventsOf is checkEvents of the content r, of at most limit bytes.
func checkEventsOf(r io.Reader, limit int64) error {
	scanner := bufio.NewScanner(io.LimitReader(r, limit+1))
	scanner.Buffer(make([]byte, 0, maxEventLine), maxEventLine)

	var (
		line int
		read int64
	)

	for scanner.Scan() {
		line++
		read += int64(len(scanner.Bytes())) + 1

		// ScanLines drops the "\r" of a "\r\n" line end, as minimega's reader does
		text := scanner.Text()
		if text == "" || strings.HasPrefix(text, "#") || keyboardEvent.MatchString(text) {
			continue
		}

		// never the line itself: a recording holds what a user typed
		return fmt.Errorf("%w: line %d", ErrUnsafeEvents, line)
	}

	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return fmt.Errorf("%w: line %d is longer than %d bytes", ErrUnsafeEvents, line+1, maxEventLine)
		}

		return fmt.Errorf("reading the events: %w", err)
	}

	if read > limit {
		return fmt.Errorf("%w: the file is larger than %d bytes", ErrUnsafeEvents, limit)
	}

	return nil
}

// openRegular opens the regular file at local for reading, refusing a symlink: it checks that the file it opened is
// the one that Lstat found, so a symlink put in its place in between is refused too.
func openRegular(local string) (*os.File, error) {
	info, err := os.Lstat(local)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", path.Base(local), err)
	}

	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrStale, path.Base(local))
	}

	f, err := os.Open(local) //nolint:gosec // a head node copy in minimega's files directory, checked below
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", path.Base(local), err)
	}

	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		_ = f.Close()

		return nil, fmt.Errorf("%w: %s changed while it was opened", ErrStale, path.Base(local))
	}

	return f, nil
}
