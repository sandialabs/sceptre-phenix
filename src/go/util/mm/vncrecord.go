package mm

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-multierror"

	"phenix/util/mm/mmcli"
	"phenix/util/plog"
)

// The kinds of a VNC recording, as minimega names them.
const (
	RecordingScreen   = "fb"
	RecordingKeyboard = "kb"
)

// The states of a VNC recording. An ended recording stopped by itself: minimega closed its file and still lists it.
const (
	RecordingRuns   = "recording"
	RecordingPaused = "paused"
	RecordingFull   = "full"
	RecordingEnded  = "ended"
)

const (
	vncCmd = "vnc"
	// vncPaused is the time that minimega lists for a paused recording or playback.
	vncPaused = "PAUSED"
)

// PastePrefix starts the base name of the file that minimega plays for a paste in the console.
const PastePrefix = "mm_vnc_"

// IsPasteFile reports whether the file at path has the name of a paste, whose playback GetVNCRecordings leaves out.
func IsPasteFile(path string) bool {
	return strings.HasPrefix(filepath.Base(path), PastePrefix)
}

// The errors of the VNC recording and playback calls.
var (
	ErrRecordingUnsupported      = errors.New("VNC recordings are not supported")
	ErrRecordingPauseUnsupported = errors.New("pausing a VNC recording is not supported")
	ErrInvalidRecordingOption    = errors.New("invalid recording option")
	ErrRecordingExists           = errors.New("the VM already has a recording of this kind")
	ErrRecordingNotSent          = errors.New("the recording did not start")
	ErrNoRecording               = errors.New("the VM has no recording")
	ErrPlaybackExists            = errors.New("a replay already runs on the VM")
	ErrNoPlayback                = errors.New("no replay runs on the VM")
)

// The errors of minimega that vncError tells apart.
var (
	recordingExistsRegex = regexp.MustCompile(`^(kb|fb) recording for .* already running$`)
	noRecordingRegex     = regexp.MustCompile(`^(kb|fb) recording .* not found$`)
	playbackExistsRegex  = regexp.MustCompile(`^kb playback .* already playing$`)
	noPlaybackRegex      = regexp.MustCompile(`^kb playback not found for `)
)

// VNCRecording is a VNC recording of a VM that minimega lists.
type VNCRecording struct {
	// VM is the name of the VM.
	VM string
	// Kind is RecordingScreen or RecordingKeyboard.
	Kind string
	// State is RecordingRuns, RecordingPaused, RecordingFull or RecordingEnded.
	State string
	// Filepath is minimega's full path of the file, on Host.
	Filepath string
	// Host is the minimega node that runs the VM.
	Host string
	// Elapsed is the recorded time, nil when minimega gives none.
	Elapsed *time.Duration
}

// Writing reports whether minimega still writes the file of the recording, a paused one included.
func (r VNCRecording) Writing() bool {
	return r.State != RecordingFull && r.State != RecordingEnded
}

// VNCPlayback is a replay of a keyboard recording on a VM that minimega lists.
type VNCPlayback struct {
	// VM is the name of the VM.
	VM string
	// Filepath is minimega's full path of the file, on Host.
	Filepath string
	// Host is the minimega node that runs the VM.
	Host string
	// Paused is true for a paused playback.
	Paused bool
	// Remaining is the time until the playback ends, nil when minimega gives none.
	Remaining *time.Duration
}

// VNCRecordings are the VNC recordings and playbacks of a namespace.
type VNCRecordings struct {
	// Recordings are sorted by VM, then by Kind.
	Recordings []VNCRecording
	// Playbacks are sorted by VM.
	Playbacks []VNCPlayback
}

// checkVNCFile returns an error for a file of a recording or playback that is not a relative path, or that minimega
// would not take as one argument.
func checkVNCFile(file string) error {
	if file == "" || filepath.IsAbs(file) {
		return fmt.Errorf("%w: the recording file %q must be a relative path", ErrInvalidRecordingOption, file)
	}

	if err := ValidateArg(file); err != nil {
		return fmt.Errorf("recording file: %w", err)
	}

	return nil
}

func checkVNCName(vm string) error {
	if err := ValidateArg(vm); err != nil {
		return fmt.Errorf("VM name: %w", err)
	}

	return nil
}

func checkRecordingKind(kind string) error {
	if kind != RecordingScreen && kind != RecordingKeyboard {
		return fmt.Errorf("%w: recording kind %q is not fb or kb", ErrInvalidRecordingOption, kind)
	}

	return nil
}

// vncRecordCommand is the vnc record command for o, or an error for an option that minimega would not take as written.
// Without limit it leaves out the size limit, an argument that an older minimega refuses.
func vncRecordCommand(o options, limit bool) (string, error) {
	if err := checkRecordingKind(o.recordingKind); err != nil {
		return "", err
	}

	if err := checkVNCFile(o.recordingFile); err != nil {
		return "", err
	}

	if err := checkVNCName(o.vm); err != nil {
		return "", err
	}

	command := vncCmd + " record " + o.recordingKind + " " + o.vm + " " + o.recordingFile

	if limit && o.recordingKind == RecordingScreen {
		command += captureMaxSizeArg(o.recordingMaxSize)
	}

	return command, nil
}

// vncPlayCommand is the vnc play command for o, or an error for an option that minimega would not take as written.
func vncPlayCommand(o options) (string, error) {
	if err := checkVNCFile(o.recordingFile); err != nil {
		return "", err
	}

	if strings.Contains(o.recordingFile, "?") {
		return "", fmt.Errorf("recording file: %w: minimega cuts the URL of %q at the '?'", ErrUnsafeArg, o.recordingFile)
	}

	if err := checkVNCName(o.vm); err != nil {
		return "", err
	}

	// the only file: that phenix sends on purpose: each host of the namespace then fetches the file through the mesh
	return vncCmd + " play " + o.vm + " file:" + o.recordingFile, nil
}

// vncError is err, the answer to a vnc command, also wrapping the sentinel of the first error text that phenix knows.
func vncError(err error) error {
	err = vmNotFound(err)

	var answered *multierror.Error
	if !errors.As(err, &answered) {
		return err
	}

	for _, e := range answered.Errors {
		switch text := e.Error(); {
		case recordingExistsRegex.MatchString(text):
			return fmt.Errorf("%w: %w", ErrRecordingExists, err)
		case noRecordingRegex.MatchString(text):
			return fmt.Errorf("%w: %w", ErrNoRecording, err)
		case playbackExistsRegex.MatchString(text):
			return fmt.Errorf("%w: %w", ErrPlaybackExists, err)
		case noPlaybackRegex.MatchString(text):
			return fmt.Errorf("%w: %w", ErrNoPlayback, err)
		}
	}

	return err
}

// runVNC sends command in o's namespace.
func (o options) runVNC(command string) error {
	cmd := mmcli.NewNamespacedCommand(o.ns)
	cmd.Command = command

	return vncError(mmcli.ErrorResponse(o.run(cmd)))
}

// changeRecording sends the vnc command verb for the recording of RecordingKind of the VM; doing is verb in an error.
func (o options) changeRecording(verb, doing string) error {
	if err := checkRecordingKind(o.recordingKind); err != nil {
		return err
	}

	if err := checkVNCName(o.vm); err != nil {
		return err
	}

	if err := o.runVNC(vncCmd + " " + verb + " " + o.recordingKind + " " + o.vm); err != nil {
		return fmt.Errorf("%s the %s recording of VM %s in namespace %s: %w", doing, o.recordingKind, o.vm, o.ns, err)
	}

	return nil
}

// changePlayback sends the vnc command verb for the playback of the VM; doing is verb in an error.
func (o options) changePlayback(verb, doing string) error {
	if err := checkVNCName(o.vm); err != nil {
		return err
	}

	if err := o.runVNC(vncCmd + " " + verb + " " + o.vm); err != nil {
		return fmt.Errorf("%s the playback on VM %s in namespace %s: %w", doing, o.vm, o.ns, err)
	}

	return nil
}

// StartVNCRecording starts a recording of RecordingKind of the VM into RecordingFile, on the host of the VM. minimega
// truncates a file that exists, and does not make the folder: with RecordingHost, phenix makes it first. A screen
// recording gets RecordingMaxSize when minimega can limit it. An error wraps ErrRecordingExists when minimega lists a
// recording of this kind for the VM, a full or an ended one included. An error of the folder wraps ErrRecordingNotSent,
// because minimega did not get the record command.
func (Minimega) StartVNCRecording(opts ...Option) error {
	o := NewOptions(opts...)

	support := QueryRecordingSupport(o.ctx)
	if err := support.Err(); err != nil {
		return err
	}

	command, err := vncRecordCommand(o, support.Pause)
	if err != nil {
		return err
	}

	if o.recordingHost != "" {
		if !mirrorHostRegex.MatchString(o.recordingHost) {
			return fmt.Errorf("%w: host %q is not a node name", ErrInvalidRecordingOption, o.recordingHost)
		}

		if err := makeFilesDir(o, o.recordingHost, o.recordingFile); err != nil {
			return fmt.Errorf("%w: %w", ErrRecordingNotSent, err)
		}
	}

	if err := o.runVNC(command); err != nil {
		return fmt.Errorf("starting the %s recording of VM %s in namespace %s: %w", o.recordingKind, o.vm, o.ns, err)
	}

	return nil
}

// StopVNCRecording stops the recording of RecordingKind of the VM, or removes a full or an ended one from the list. An
// error wraps ErrNoRecording when there is none.
func (Minimega) StopVNCRecording(opts ...Option) error {
	return NewOptions(opts...).changeRecording("stop", "stopping")
}

// PauseVNCRecording pauses the recording of RecordingKind of the VM.
func (Minimega) PauseVNCRecording(opts ...Option) error {
	o := NewOptions(opts...)

	if err := QueryRecordingSupport(o.ctx).PauseErr(); err != nil {
		return err
	}

	return o.changeRecording("pause", "pausing")
}

// ContinueVNCRecording continues the paused recording of RecordingKind of the VM in the same file, which leaves the
// paused time out.
func (Minimega) ContinueVNCRecording(opts ...Option) error {
	o := NewOptions(opts...)

	if err := QueryRecordingSupport(o.ctx).PauseErr(); err != nil {
		return err
	}

	return o.changeRecording("continue", "continuing")
}

// GetVNCRecordings lists the VNC recordings and playbacks of the namespace, or of VMName only. A paste in the console
// is not a playback. A failed read is an error, also when some hosts answered.
func (Minimega) GetVNCRecordings(opts ...Option) (VNCRecordings, error) {
	o := NewOptions(opts...)

	cmd := mmcli.NewNamespacedCommand(o.ns)
	cmd.Command = vncCmd

	var list VNCRecordings

	rows, err := mmcli.RunTabularReadOnlyChecked(o.ctx, nsLine(o.ns), cmd, nil)
	if err != nil {
		return list, fmt.Errorf("listing the VNC recordings of namespace %s: %w", o.ns, err)
	}

	for _, row := range rows {
		if o.vm == "" || o.vm == row["name"] {
			vncRow(row, &list)
		}
	}

	slices.SortStableFunc(list.Recordings, func(a, b VNCRecording) int {
		if c := strings.Compare(a.VM, b.VM); c != 0 {
			return c
		}

		return strings.Compare(a.Kind, b.Kind)
	})
	slices.SortStableFunc(list.Playbacks, func(a, b VNCPlayback) int { return strings.Compare(a.VM, b.VM) })

	return list, nil
}

// StartVNCPlayback plays RecordingFile on the VM. Each host of the namespace that does not have the file fetches it
// through the mesh. An error wraps ErrPlaybackExists when a playback or a paste runs on the VM.
func (Minimega) StartVNCPlayback(opts ...Option) error {
	o := NewOptions(opts...)

	if err := QueryRecordingSupport(o.ctx).Err(); err != nil {
		return err
	}

	command, err := vncPlayCommand(o)
	if err != nil {
		return err
	}

	if err := o.runVNC(command); err != nil {
		return fmt.Errorf("starting the playback on VM %s in namespace %s: %w", o.vm, o.ns, err)
	}

	return nil
}

// PauseVNCPlayback pauses the playback on the VM. An error wraps ErrNoPlayback when there is none.
func (Minimega) PauseVNCPlayback(opts ...Option) error {
	return NewOptions(opts...).changePlayback("pause", "pausing")
}

// ContinueVNCPlayback continues the paused playback on the VM. An error wraps ErrNoPlayback when there is none.
func (Minimega) ContinueVNCPlayback(opts ...Option) error {
	return NewOptions(opts...).changePlayback("continue", "continuing")
}

// StopVNCPlayback stops the playback on the VM. An error wraps ErrNoPlayback when there is none.
func (Minimega) StopVNCPlayback(opts ...Option) error {
	return NewOptions(opts...).changePlayback("stop", "stopping")
}

// vncRow adds a row of minimega's vnc listing to list. It leaves out a paste, and logs a type that it does not know.
func vncRow(row map[string]string, list *VNCRecordings) {
	vm, file, listed := row["name"], row["filename"], row["time"]

	switch row["type"] {
	case "record " + RecordingScreen:
		list.Recordings = append(list.Recordings, vncRecording(vm, RecordingScreen, file, row[hostColumn], listed))
	case "record " + RecordingKeyboard:
		list.Recordings = append(list.Recordings, vncRecording(vm, RecordingKeyboard, file, row[hostColumn], listed))
	case "playback " + RecordingKeyboard:
		if IsPasteFile(file) {
			return
		}

		p := VNCPlayback{VM: vm, Filepath: file, Host: row[hostColumn], Paused: listed == vncPaused, Remaining: nil}

		if remaining, ok := strings.CutSuffix(listed, " remaining"); ok {
			p.Remaining = optionalDuration(remaining)
		}

		list.Playbacks = append(list.Playbacks, p)
	default:
		plog.Warn(plog.TypeSystem, "unexpected vnc row", "type", row["type"], "vm", vm)
	}
}

// vncRecording is the recording of a listed row. A time that phenix does not know gives a running recording, so its
// file still counts as written.
func vncRecording(vm, kind, file, host, listed string) VNCRecording {
	r := VNCRecording{VM: vm, Kind: kind, State: RecordingRuns, Filepath: file, Host: host, Elapsed: nil}

	switch listed {
	case vncPaused:
		r.State = RecordingPaused
	case "FULL":
		r.State = RecordingFull
	case "ENDED":
		r.State = RecordingEnded
	default:
		r.Elapsed = optionalDuration(listed)
	}

	return r
}

// optionalDuration is s as a duration, nil when it is not one.
func optionalDuration(s string) *time.Duration {
	d, err := time.ParseDuration(s)
	if err != nil {
		return nil
	}

	return &d
}
