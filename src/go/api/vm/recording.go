package vm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"phenix/api/experiment"
	"phenix/util/file"
	"phenix/util/freshness"
	"phenix/util/mm"
	"phenix/util/mm/mmcli"
	"phenix/util/plog"
)

// The types of a VNC recording: the screen of a VM, or the key presses and the pointer events of its console.
const (
	RecordingTypeScreen   = "screen"
	RecordingTypeKeyboard = "keyboard"
)

// recordingStopped is the state of a recording whose file minimega closed, other than a full one.
const recordingStopped = "stopped"

// changedReadTimeout is how long changedAnyway waits for minimega's list.
const changedReadTimeout = 10 * time.Second

var (
	// ErrInvalidRecordingType is the error for a recording type that is not screen or keyboard.
	ErrInvalidRecordingType = errors.New("recording type must be screen or keyboard")

	// ErrNoScreen is the error for a recording or a replay on a VM that is not a KVM VM of minimega.
	ErrNoScreen = errors.New("the VM has no VNC screen")

	// errRecordingNamesTaken is recordingBase's error when the name and every _<n> after it are taken.
	errRecordingNamesTaken = errors.New("every recording name for this second is taken")
)

// recordingNameRegex is the file name of a recording that phenix starts: the VM, the time, and the extension.
var recordingNameRegex = regexp.MustCompile(`^(.+)-(\d{8}-\d{6})(?:_[1-9]\d?)?\.(fb|kb)$`)

// Recording is a VNC recording of an experiment: one that minimega lists, or a recording file.
type Recording struct {
	// Path is relative to the experiment's files directory, "" for a file outside it.
	Path string `json:"path"`
	Name string `json:"name"`
	// VM is "" for a file that minimega does not list and whose name does not give a VM.
	VM   string `json:"vm"`
	Type string `json:"type"`
	// State is recording, paused, full or stopped.
	State string `json:"state"`
	// Started is the RFC 3339 UTC time in the file name, "" for another name.
	Started string `json:"started"`
	// ElapsedSeconds is minimega's time of a recording that runs, else nil.
	ElapsedSeconds *int64 `json:"elapsedSeconds,omitempty"`
	// DurationSeconds is an estimate, the time from Started to Modified with the pauses, nil while the recording runs.
	DurationSeconds *int64 `json:"durationSeconds,omitempty"`
	Size            *int64 `json:"size,omitempty"`
	// Modified is when the file last changed, the time in the name for an upload with such a name (see UploadRecordings).
	Modified string `json:"modified,omitempty"`
	// Host is the host of the VM while minimega lists the recording, else "".
	Host string `json:"host"`
}

// Playback is a replay of a keyboard recording on a VM.
type Playback struct {
	VM string `json:"vm"`
	// Path is relative to the experiment's files directory, "" for a file outside it.
	Path             string `json:"path"`
	Paused           bool   `json:"paused"`
	RemainingSeconds *int64 `json:"remainingSeconds,omitempty"`
	Host             string `json:"host"`
}

// RecordingList holds recordings and replays, each sorted by VM, then by path. The lists are never nil.
type RecordingList struct {
	Recordings []Recording `json:"recordings"`
	Playbacks  []Playback  `json:"playbacks"`
}

// RecordingOptions are the limits of the recordings that a start makes or that an upload saves.
type RecordingOptions struct {
	// MaxSizeMiB is the most MiB of a screen recording, with a minimega that can limit it, and of an uploaded file; 0 sets
	// no limit.
	MaxSizeMiB int64
}

// StartedRecordings are the recordings that a start made: their types, and their files relative to the experiment's
// files directory, in the same order.
type StartedRecordings struct {
	Types []string `json:"-"`
	Paths []string `json:"paths"`
}

// recordingKind is minimega's name of the recording type typ, which is also the extension of its files.
func recordingKind(typ string) string {
	if typ == RecordingTypeScreen {
		return mm.RecordingScreen
	}

	return mm.RecordingKeyboard
}

// recordingType is the recording type of minimega's kind, "" for a kind that is not one.
func recordingType(kind string) string {
	switch kind {
	case mm.RecordingScreen:
		return RecordingTypeScreen
	case mm.RecordingKeyboard:
		return RecordingTypeKeyboard
	}

	return ""
}

// RecordingTypes returns types without repeats, the screen first, or both types for none. Its error wraps
// ErrInvalidRecordingType.
func RecordingTypes(types []string) ([]string, error) {
	all := []string{RecordingTypeScreen, RecordingTypeKeyboard}

	for _, typ := range types {
		if !slices.Contains(all, typ) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidRecordingType, typ)
		}
	}

	if len(types) == 0 {
		return all, nil
	}

	return slices.DeleteFunc(all, func(typ string) bool { return !slices.Contains(types, typ) }), nil
}

// ParseRecordingName returns the VM, the UTC start time and the type that name, the base name of a recording file,
// gives. ok is false for a name that phenix does not give to a recording. typ comes from the extension then too, and is
// "" for another extension.
//
//nolint:nonamedreturns // four values
func ParseRecordingName(name string) (vm string, started time.Time, typ string, ok bool) {
	typ = recordingType(strings.TrimPrefix(path.Ext(name), "."))

	match := recordingNameRegex.FindStringSubmatch(name)
	if match == nil {
		return "", time.Time{}, typ, false
	}

	started, err := time.Parse(screenshotTimeLayout, match[2])
	if err != nil {
		return "", time.Time{}, typ, false
	}

	return match[1], started, typ, true
}

// recordingBase is the file name, without the extension, of the recordings of the VM vmName started at now:
// <vm>-<YYYYMMDD-HHMMSS> in UTC, or, when that name is taken, with the first _<n> up to _99 after it that is not.
// minimega truncates a recording file that exists, so a check that fails is an error.
func recordingBase(vmName string, now time.Time, taken func(base string) (bool, error)) (string, error) {
	base := vmName + "-" + now.UTC().Format(screenshotTimeLayout)

	for n := range maxCaptureSuffix + 1 {
		name := base
		if n > 0 {
			name = fmt.Sprintf("%s_%d", base, n)
		}

		exists, err := taken(name)
		if err != nil {
			return "", fmt.Errorf("checking for a recording file: %w", err)
		}

		if !exists {
			return name, nil
		}
	}

	return "", fmt.Errorf("%w: %s", errRecordingNamesTaken, base)
}

// recordingTaken reports whether the experiment expName has a screen or a keyboard recording with a base name.
func recordingTaken(expName string) func(base string) (bool, error) {
	dir := expName + "/files/" + file.RecordingsDir + "/"

	return func(base string) (bool, error) {
		return file.AnyFileExists([]string{
			dir + base + "." + mm.RecordingScreen, dir + base + "." + mm.RecordingKeyboard,
		})
	}
}

// checkConsoleVM checks that the experiment expName runs and has the VM vmName, as CheckTarget does. It also refuses "",
// for which CheckTarget checks no VM and mm.GetVNCRecordings lists every VM.
func checkConsoleVM(expName, vmName string) error {
	if vmName == "" {
		return &mm.VMNotFoundError{Err: errors.New("no VM name provided")}
	}

	_, err := CheckTarget(expName, vmName, true)

	return err
}

// screenHost returns the host of the VM when phenix can start a recording or a replay on it: the experiment and the VM
// run, minimega can record, and the VM has a VNC screen.
func screenHost(ctx context.Context, expName, vmName string) (string, error) {
	if err := checkConsoleVM(expName, vmName); err != nil {
		return "", err
	}

	if err := mm.QueryRecordingSupport(ctx).Err(); err != nil {
		return "", err
	}

	info, err := mm.GetVNCInfo(mm.NS(expName), mm.VMName(vmName), mm.Context(ctx))

	switch {
	case errors.Is(err, mm.ErrVMNotFound):
		// the topology has the VM, so this is not a VM that does not exist
		return "", fmt.Errorf("%w: %s", ErrNoScreen, vmName)
	case err != nil:
		return "", err
	case info.State != vmStateRunning:
		return "", fmt.Errorf("%w: %s", ErrVMNotRunning, vmName)
	}

	return info.Host, nil
}

// endedRecordings returns the types of types that minimega still lists as full or ended for the VM. minimega starts no
// recording of such a type before a stop. Its error wraps mm.ErrRecordingExists when minimega still writes one of types.
func endedRecordings(ctx context.Context, expName, vmName string, types []string) ([]string, error) {
	listed, err := mm.GetVNCRecordings(mm.NS(expName), mm.VMName(vmName), mm.Context(ctx))
	if err != nil {
		return nil, err
	}

	var ended []string

	for _, r := range listed.Recordings {
		typ := recordingType(r.Kind)

		switch {
		case !slices.Contains(types, typ):
			continue
		case r.Writing():
			return nil, fmt.Errorf("%w: %s recording of VM %s", mm.ErrRecordingExists, typ, vmName)
		}

		ended = append(ended, typ)
	}

	return ended, nil
}

// changedAnyway reports whether the recording kind of the VM is in state, "" for one that minimega does not list, after a
// change to that state failed with err: minimega can make the change and then answer an error, such as one of a write to
// the file. It reads minimega's list for up to changedReadTimeout, also when ctx is done, and is false when that fails.
func changedAnyway(ctx context.Context, expName, vmName, kind, state string, err error) bool {
	// minimega did not get the command
	if errors.Is(err, mmcli.ErrNotSent) {
		return false
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), changedReadTimeout)
	defer cancel()

	listed, err := mm.GetVNCRecordings(mm.NS(expName), mm.VMName(vmName), mm.Context(ctx))
	if err != nil {
		return false
	}

	i := slices.IndexFunc(listed.Recordings, func(r mm.VNCRecording) bool { return r.Kind == kind })
	if i < 0 {
		return state == ""
	}

	return listed.Recordings[i].State == state
}

// stopRecording stops the recording typ of the VM. It reports whether the recording stopped, which can be true beside an
// error (see changedAnyway).
func stopRecording(ctx context.Context, expName, vmName, typ string) (bool, error) {
	kind := recordingKind(typ)

	err := mm.StopVNCRecording(mm.NS(expName), mm.VMName(vmName), mm.RecordingKind(kind), mm.Context(ctx))
	if err != nil {
		return changedAnyway(ctx, expName, vmName, kind, "", err), err
	}

	return true, nil
}

// clearRecordings removes the full and ended recordings of the VM with the types ended from minimega's list. ctx is
// checked only until the first stop.
func clearRecordings(ctx context.Context, expName, vmName string, ended []string) error {
	for i, typ := range ended {
		run := ctx
		if i > 0 {
			run = context.WithoutCancel(ctx)
		}

		stopped, err := stopRecording(run, expName, vmName, typ)
		if !stopped {
			return fmt.Errorf("recording the %s of VM %s: %w", typ, vmName, err)
		}

		if err != nil {
			plog.Warn(plog.TypeSystem, "removing an old recording from the list of minimega",
				"exp", expName, "vm", vmName, "type", typ, "err", err)
		}
	}

	return nil
}

// recordingStarts holds a lock, a channel with room for one start, for each VM that phenix recorded.
var recordingStarts sync.Map //nolint:gochecknoglobals // per-VM locks

// lockRecordingStart waits until no other start of recordings runs on the VM, and returns the function that lets the next
// one run. A start stops the old recordings that it listed, and another start could have replaced them since. Its error
// wraps that of ctx when ctx is done first.
func lockRecordingStart(ctx context.Context, expName, vmName string) (func(), error) {
	stored, _ := recordingStarts.LoadOrStore(expName+"/"+vmName, make(chan struct{}, 1))
	lock, _ := stored.(chan struct{})

	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for another start of recordings on VM %s: %w", vmName, ctx.Err())
	}
}

// StartRecording records the VNC console of the running VM into new files in the experiment's recordings folder, named
// after the VM and now. types are the recordings to start, both for none (see RecordingTypes). It starts all of them or
// none: when one fails, it stops those that minimega started or can still start, and deletes their files. When a stop
// fails too, it returns the recordings that can still run beside the error. ctx is checked only until the first change.
// One start runs at a time on a VM.
func StartRecording(
	ctx context.Context, expName, vmName string, types []string, now time.Time, opts RecordingOptions,
) (StartedRecordings, error) {
	types, err := RecordingTypes(types)
	if err != nil {
		return StartedRecordings{}, err
	}

	host, err := screenHost(ctx, expName, vmName)
	if err != nil {
		return StartedRecordings{}, err
	}

	unlock, err := lockRecordingStart(ctx, expName, vmName)
	if err != nil {
		return StartedRecordings{}, err
	}
	defer unlock()

	ended, err := endedRecordings(ctx, expName, vmName, types)
	if err != nil {
		return StartedRecordings{}, err
	}

	base, err := recordingBase(vmName, now, recordingTaken(expName))
	if err != nil {
		return StartedRecordings{}, err
	}

	defer experiment.InvalidateFiles(expName)

	var (
		started   StartedRecordings
		committed = context.WithoutCancel(ctx)
	)

	if err := clearRecordings(ctx, expName, vmName, ended); err != nil {
		return StartedRecordings{}, err
	}

	for _, typ := range types {
		run := ctx
		if len(ended)+len(started.Types) > 0 {
			run = committed
		}

		saved := file.RecordingsDir + "/" + base + "." + recordingKind(typ)
		startOpts := []mm.Option{
			mm.NS(expName), mm.VMName(vmName), mm.RecordingKind(recordingKind(typ)), mm.RecordingFile(expName + "/files/" + saved),
			mm.RecordingMaxSize(opts.MaxSizeMiB), mm.Context(run),
		}

		// the first start makes the folder
		if len(started.Types) == 0 {
			startOpts = append(startOpts, mm.RecordingHost(host))
		}

		err := mm.StartVNCRecording(startOpts...)

		notSent := errors.Is(err, mmcli.ErrNotSent) || errors.Is(err, mm.ErrRecordingNotSent)

		// minimega still finishes a record command that it got before the timeout
		if err == nil || errors.Is(err, mmcli.ErrTimeout) && !notSent {
			started.Types, started.Paths = append(started.Types, typ), append(started.Paths, saved)
		}

		if err != nil {
			return undoStart(
				committed, expName, vmName, started, fmt.Errorf("recording the %s of VM %s: %w", typ, vmName, err),
			)
		}
	}

	return started, nil
}

// undoStart ends a start of recordings that failed with err: it stops the recordings of started, one that minimega can
// still start included, and deletes their files. It returns err, joined with the error of each stop, and beside it the
// recordings that can still run. A file that it cannot delete stays.
func undoStart(
	ctx context.Context, expName, vmName string, started StartedRecordings, err error,
) (StartedRecordings, error) {
	var running StartedRecordings

	for i, typ := range started.Types {
		saved := started.Paths[i]

		stopped, stopErr := stopRecording(ctx, expName, vmName, typ)
		if stopErr != nil && (!stopped || !errors.Is(stopErr, mm.ErrNoRecording)) {
			err = errors.Join(err, fmt.Errorf("stopping the %s recording of VM %s: %w", typ, vmName, stopErr))
		}

		if !stopped {
			running.Types, running.Paths = append(running.Types, typ), append(running.Paths, saved)

			continue
		}

		experiment.InvalidateFiles(expName)

		// a recording that minimega did not start has no file
		deleteErr := experiment.DeleteFile(ctx, expName, saved)
		if deleteErr != nil && !errors.Is(deleteErr, experiment.ErrFileNotFound) {
			plog.Warn(plog.TypeSystem, "deleting the file of a recording that did not start in full",
				"exp", expName, "vm", vmName, "path", saved, "err", deleteErr)
		}
	}

	return running, err
}

// recordingChange is what changeRecordings does to each recording of a VM.
type recordingChange struct {
	doing string                   // names the change in an error
	send  func(...mm.Option) error // sends the command
	done  string                   // the state after the change, "" for a stop, which also takes a full or an ended one
}

// StopRecording stops the recordings of the VM with the types types, or all of them for none, and removes a full one
// from minimega's list. The files stay. It returns the types that it stopped, also beside an error, even one that minimega
// gave for the stop of one of them (see changedAnyway). An error wraps mm.ErrNoRecording when the VM has no such
// recording. ctx is checked only until the first change.
func StopRecording(ctx context.Context, expName, vmName string, types []string) ([]string, error) {
	return changeRecordings(ctx, expName, vmName, types, recordingChange{
		doing: "stopping", send: mm.StopVNCRecording, done: "",
	})
}

// PauseRecording pauses the recordings of the VM, as StopRecording stops them. It leaves out one that is paused.
func PauseRecording(ctx context.Context, expName, vmName string, types []string) ([]string, error) {
	return changeRecordings(ctx, expName, vmName, types, recordingChange{
		doing: "pausing", send: mm.PauseVNCRecording, done: mm.RecordingPaused,
	})
}

// ResumeRecording continues the paused recordings of the VM in the same files, as StopRecording stops them. It leaves
// out one that is not paused.
func ResumeRecording(ctx context.Context, expName, vmName string, types []string) ([]string, error) {
	return changeRecordings(ctx, expName, vmName, types, recordingChange{
		doing: "resuming", send: mm.ContinueVNCRecording, done: mm.RecordingRuns,
	})
}

// changeRecordings does change to each recording of the VM with one of types, and goes on after an error. It returns
// the types of the recordings that it changed.
func changeRecordings(
	ctx context.Context, expName, vmName string, types []string, change recordingChange,
) ([]string, error) {
	types, err := RecordingTypes(types)
	if err != nil {
		return nil, err
	}

	if err := checkConsoleVM(expName, vmName); err != nil {
		return nil, err
	}

	if change.done != "" {
		if err := mm.QueryRecordingSupport(ctx).PauseErr(); err != nil {
			return nil, err
		}
	}

	listed, err := mm.GetVNCRecordings(mm.NS(expName), mm.VMName(vmName), mm.Context(ctx))
	if err != nil {
		return nil, err
	}

	recordings := slices.DeleteFunc(listed.Recordings, func(r mm.VNCRecording) bool {
		return !slices.Contains(types, recordingType(r.Kind)) || change.done != "" && !r.Writing()
	})
	if len(recordings) == 0 {
		return nil, fmt.Errorf("%w: %s", mm.ErrNoRecording, vmName)
	}

	defer experiment.InvalidateFiles(expName)

	var (
		changed   = []string{}
		errs      []error
		committed = context.WithoutCancel(ctx)
	)

	for _, r := range recordings {
		if r.State == change.done {
			continue
		}

		// once one is changed, change the rest
		run := ctx
		if len(changed) > 0 {
			run = committed
		}

		typ := recordingType(r.Kind)

		err := change.send(mm.NS(expName), mm.VMName(vmName), mm.RecordingKind(r.Kind), mm.Context(run))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s the %s recording of VM %s: %w", change.doing, typ, vmName, err))

			// another caller or the VM can end a recording first
			if errors.Is(err, mm.ErrNoRecording) || !changedAnyway(ctx, expName, vmName, r.Kind, change.done, err) {
				continue
			}
		}

		changed = append(changed, typ)
	}

	return changed, errors.Join(errs...)
}

// Recordings returns the recordings and the replay that minimega lists for the VM vmName of the experiment expName,
// without what only the files give: the sizes, the modification times and the durations. A stopped experiment has none,
// and minimega is not asked, as ExperimentCaptures says. Once ctx is done, the minimega command gives up (see
// mm.Context).
func Recordings(ctx context.Context, expName, vmName string) (RecordingList, error) {
	if !experiment.Running(expName) {
		return recordingList(expName, mm.VNCRecordings{Recordings: nil, Playbacks: nil}, nil), nil
	}

	listed, err := mm.GetVNCRecordings(mm.NS(expName), mm.VMName(vmName), mm.Context(ctx))
	if err != nil {
		return RecordingList{}, err
	}

	return recordingList(expName, listed, nil), nil
}

// ExperimentRecordings returns the recording files of the experiment expName, with the recordings and the replays that
// minimega lists when the experiment runs, and when the files were listed. It leaves out a full or an ended recording
// whose file is gone. Its error wraps the store's error when the experiment cannot be read. Once ctx is done, minimega
// commands not yet sent give up.
func ExperimentRecordings(ctx context.Context, expName string) (RecordingList, freshness.Observation, error) {
	exp, err := CheckTarget(expName, "", false)
	if err != nil {
		return RecordingList{}, freshness.Observation{}, err
	}

	files, observed, err := experiment.FilesObserved(ctx, expName, "")
	if err != nil {
		return RecordingList{}, freshness.Observation{}, fmt.Errorf("listing the files of experiment %s: %w", expName, err)
	}

	exists := make(map[string]bool, len(files))
	for _, f := range files {
		exists[f.Path] = true
	}

	files = slices.DeleteFunc(files, func(f file.File) bool {
		return !slices.Contains(f.Categories, file.CategoryScreenRecording) &&
			!slices.Contains(f.Categories, file.CategoryKeyboardRecording)
	})

	var listed mm.VNCRecordings

	// read after the files, so a recording that starts between the two reads does not show as stopped
	if exp.Running() {
		listed, err = mm.GetVNCRecordings(mm.NS(expName), mm.Context(ctx))
		if err != nil {
			return RecordingList{}, freshness.Observation{}, err
		}
	}

	listed.Recordings = slices.DeleteFunc(listed.Recordings, func(r mm.VNCRecording) bool {
		saved, _ := experiment.CaptureFile(expName, r.Filepath)

		return !r.Writing() && strings.HasPrefix(saved, file.RecordingsDir+"/") && !exists[saved]
	})

	return recordingList(expName, listed, files), observed, nil
}

// recordingList merges what minimega lists with the recording files of the experiment expName.
func recordingList(expName string, listed mm.VNCRecordings, files file.Files) RecordingList {
	var (
		list = RecordingList{
			Recordings: make([]Recording, 0, len(files)), Playbacks: make([]Playback, 0, len(listed.Playbacks)),
		}
		unlisted = make(map[string]file.File, len(files)) // the files with no recording in minimega, by path
	)

	for _, f := range files {
		unlisted[f.Path] = f
	}

	for _, r := range listed.Recordings {
		saved, _ := experiment.CaptureFile(expName, r.Filepath)

		recording := newRecording(saved, path.Base(r.Filepath))
		recording.VM, recording.Type, recording.Host = r.VM, recordingType(r.Kind), r.Host
		recording.ElapsedSeconds = wholeSeconds(r.Elapsed)

		if r.State != mm.RecordingEnded {
			recording.State = r.State
		}

		if f, ok := unlisted[saved]; ok {
			recording.addFile(f)
			delete(unlisted, saved)
		}

		list.Recordings = append(list.Recordings, recording)
	}

	for _, f := range unlisted {
		recording := newRecording(f.Path, f.Name)
		recording.addFile(f)

		list.Recordings = append(list.Recordings, recording)
	}

	for _, p := range listed.Playbacks {
		played, _ := experiment.CaptureFile(expName, p.Filepath)

		list.Playbacks = append(list.Playbacks, Playback{
			VM: p.VM, Path: played, Paused: p.Paused, RemainingSeconds: wholeSeconds(p.Remaining), Host: p.Host,
		})
	}

	slices.SortStableFunc(list.Recordings, func(a, b Recording) int {
		return cmp.Or(cmp.Compare(a.VM, b.VM), cmp.Compare(a.Path, b.Path))
	})
	slices.SortStableFunc(list.Playbacks, func(a, b Playback) int {
		return cmp.Or(cmp.Compare(a.VM, b.VM), cmp.Compare(a.Path, b.Path))
	})

	return list
}

// newRecording is the stopped recording of the file name at saved, with what the name gives.
func newRecording(saved, name string) Recording {
	vm, started, typ, ok := ParseRecordingName(name)

	r := Recording{
		Path: saved, Name: name, VM: vm, Type: typ, State: recordingStopped, Started: "",
		ElapsedSeconds: nil, DurationSeconds: nil, Size: nil, Modified: "", Host: "",
	}

	if ok {
		r.Started = started.Format(time.RFC3339)
	}

	return r
}

// addFile sets what the listing of the experiment's files gives for the file f of r, whose state is set.
func (r *Recording) addFile(f file.File) {
	r.Size, r.Modified = &f.Size, f.Date
	r.DurationSeconds = r.duration()
}

// duration is the whole seconds from the start of r to the last change of its file, nil when minimega still records, when
// one of the two times is missing or bad, for a start that no file time can hold, and for less than one second.
func (r *Recording) duration() *int64 {
	if r.State == mm.RecordingRuns {
		return nil
	}

	started, err := time.Parse(time.RFC3339, r.Started)
	if err != nil || !fileTimeHolds(started) {
		return nil
	}

	modified, err := time.Parse(time.RFC3339, r.Modified)
	if err != nil {
		return nil
	}

	d := modified.Sub(started)
	if d < time.Second {
		return nil
	}

	return wholeSeconds(&d)
}

// fileTimeHolds reports whether the modification time of a file can hold t on each file system: from 1970, to the end
// of the nanoseconds of 64 bits in 2262. Some file systems change an earlier time and report no error.
func fileTimeHolds(t time.Time) bool {
	return t.Unix() >= 0 && !t.After(time.Unix(0, math.MaxInt64))
}

// wholeSeconds is d cut to whole seconds, nil for no duration.
func wholeSeconds(d *time.Duration) *int64 {
	if d == nil {
		return nil
	}

	seconds := int64(*d / time.Second)

	return &seconds
}
