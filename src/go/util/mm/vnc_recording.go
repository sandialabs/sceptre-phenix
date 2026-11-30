package mm

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"phenix/util/mm/mmcli"
)

// The types of VNC recording that minimega makes (`vnc record kb|fb`): the keyboard and mouse events that VNC clients
// send through minimega's VNC shim, and the framebuffer (the screen) of the VM.
const (
	VNCKeyboard    = "kb"
	VNCFramebuffer = "fb"
)

// The kinds of activity in minimega's `vnc` listing.
const (
	VNCRecordKeyboard    = "record kb"
	VNCRecordFramebuffer = "record fb"
	VNCPlaybackKeyboard  = "playback kb"
)

// vncPaused is the time column of a paused playback in minimega's `vnc` listing, and minimega's state of a paused VM.
const vncPaused = "PAUSED"

var (
	// ErrVNCRecordingRunning is wrapped by the error of a recording start for a VM that minimega already records with
	// that type.
	ErrVNCRecordingRunning = errors.New("a VNC recording of this type is already running for the VM")

	// ErrVNCRecordingNotRunning is wrapped by the error of a recording stop for a VM that minimega does not record with
	// that type.
	ErrVNCRecordingNotRunning = errors.New("no VNC recording of this type is running for the VM")

	// ErrVNCRecordingExists is wrapped by the error of a recording start whose file already exists on the VM's host.
	// phenix never lets minimega replace a file.
	ErrVNCRecordingExists = errors.New("the VNC recording file already exists")

	// ErrVNCPlaybackRunning is wrapped by the error of a playback start for a VM that minimega already plays to, or
	// types text on.
	ErrVNCPlaybackRunning = errors.New("a VNC playback is already running for the VM")

	// ErrVNCPlaybackNotRunning is wrapped by the error of a playback stop for a VM that has no playback.
	ErrVNCPlaybackNotRunning = errors.New("no VNC playback is running for the VM")

	// ErrInvalidVNCRecording is wrapped by the error of a call whose type, VM name or file phenix does not give
	// minimega.
	ErrInvalidVNCRecording = errors.New("invalid VNC recording")
)

// vncName is a VM name or file name part that phenix writes, bare, into the vnc commands and into a recording's path:
// it starts with a letter or digit, and has only letters, digits and "._-". It never names more than one VM in
// minimega's target syntax (no ",", "[" or "]"), and never names a parent folder.
var vncName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidateVNCName returns an error wrapping ErrInvalidVNCRecording unless s is a VM name, or a file name, that phenix
// writes bare into minimega's vnc commands and into a recording's path. "all" is minimega's target for every VM.
func ValidateVNCName(s string) error {
	if !vncName.MatchString(s) || s == "all" {
		return fmt.Errorf("%w: %q is not a name of letters, digits and \"._-\" that starts with a letter or digit",
			ErrInvalidVNCRecording, s)
	}

	return nil
}

// ValidateVNCType returns an error wrapping ErrInvalidVNCRecording for a recording type that is not kb or fb.
func ValidateVNCType(t string) error {
	if t != VNCKeyboard && t != VNCFramebuffer {
		return fmt.Errorf("%w: type %q is not %s or %s", ErrInvalidVNCRecording, t, VNCKeyboard, VNCFramebuffer)
	}

	return nil
}

// validateVNCFile returns an error wrapping ErrInvalidVNCRecording unless file is a clean relative path, of names
// that ValidateVNCName accepts, that phenix gives minimega as a recording or playback file. minimega joins a relative
// path onto its -filepath directory.
func validateVNCFile(file string) error {
	if file == "" || path.IsAbs(file) || path.Clean(file) != file {
		return fmt.Errorf("%w: file %q is not a clean relative path", ErrInvalidVNCRecording, file)
	}

	for part := range strings.SplitSeq(file, "/") {
		if err := ValidateVNCName(part); err != nil {
			return fmt.Errorf("file %q: %w", file, err)
		}
	}

	return nil
}

// VNCActivity is one row of minimega's `vnc` listing: a recording or a playback of a VM.
type VNCActivity struct {
	// Host is the mesh node that answered the row: the VM's host.
	Host string
	// VM is the VM's name.
	VM string
	// Kind is minimega's type column, such as VNCRecordKeyboard or VNCPlaybackKeyboard.
	Kind string
	// Time is minimega's time column: how long a recording has run, such as "1m2.5s", or how long a playback has
	// left, such as "4s remaining", or "PAUSED".
	Time string
	// File is the file's path on Host, as minimega opened it.
	File string
}

// Recording reports whether the activity is a recording, and of which type.
func (a VNCActivity) Recording() (string, bool) {
	switch a.Kind {
	case VNCRecordKeyboard:
		return VNCKeyboard, true
	case VNCRecordFramebuffer:
		return VNCFramebuffer, true
	}

	return "", false
}

// Playback reports whether the activity is a keyboard playback.
func (a VNCActivity) Playback() bool {
	return a.Kind == VNCPlaybackKeyboard
}

// Paused reports whether the activity is a paused playback.
func (a VNCActivity) Paused() bool {
	return a.Playback() && a.Time == vncPaused
}

// vncListCmd is minimega's listing of the namespace's VNC recordings and playbacks.
const vncListCmd = "vnc"

// GetVNCActivities lists the VNC recordings and playbacks that minimega runs in the namespace ns, on every host. ctx
// bounds the command. A listing that fails is an error, never an empty success. `vnc` changes nothing that phenix or
// a user sees: minimega only drops the playbacks that have ended from its own table before it answers.
func GetVNCActivities(ctx context.Context, ns string) ([]VNCActivity, error) {
	if err := mmcli.SafeArg(ns); err != nil {
		return nil, fmt.Errorf("listing VNC recordings of namespace %s: %w", ns, err)
	}

	cmd := mmcli.NewNamespacedCommand(ns)
	cmd.Command = vncListCmd

	rows, err := mmcli.RunTabularReadOnlyChecked(ctx, nsLine(ns), cmd, nil)
	if err != nil {
		return nil, fmt.Errorf("listing VNC recordings of namespace %s: %w", ns, err)
	}

	return parseVNCActivities(rows), nil
}

// parseVNCActivities reads the rows of a `vnc` listing, dropping a row with no VM name.
func parseVNCActivities(rows []map[string]string) []VNCActivity {
	activities := make([]VNCActivity, 0, len(rows))

	for _, row := range rows {
		name := strings.TrimSpace(row["name"])
		if name == "" {
			continue
		}

		activities = append(activities, VNCActivity{
			Host: row[hostColumn],
			VM:   name,
			Kind: strings.TrimSpace(row["type"]),
			Time: strings.TrimSpace(row["time"]),
			File: strings.TrimSpace(row["filename"]),
		})
	}

	return activities
}

// VNCTarget is a VM that phenix records or plays to: the mesh node that runs it, and its minimega state.
type VNCTarget struct {
	Host  string
	State string
}

// Live reports whether QEMU runs the VM, so that its VNC server answers: minimega's RUNNING or PAUSED state.
func (t VNCTarget) Live() bool {
	return t.State == stateRunning || t.State == vncPaused
}

// GetVNCTarget returns the host and the state of the KVM VM vm of the namespace ns. The error wraps ErrVMNotFound
// when minimega has no such VM.
func GetVNCTarget(ctx context.Context, ns, vm string) (VNCTarget, error) {
	if err := ValidateVNCName(vm); err != nil {
		return VNCTarget{}, err
	}

	cmd := mmcli.NewNamespacedCommand(ns)
	cmd.Command = vmInfoCmd
	cmd.Columns = []string{hostColumn, "name", stateColumn}
	cmd.Filters = []string{"type=kvm", "name=" + vm}

	rows, err := mmcli.RunTabularReadOnlyChecked(ctx, nsLine(ns), cmd, nil)

	switch {
	case len(rows) == 0 && err != nil:
		return VNCTarget{}, fmt.Errorf("getting VM %s in namespace %s: %w", vm, ns, err)
	case len(rows) == 0:
		if err := ended(ctx); err != nil {
			return VNCTarget{}, err
		}

		return VNCTarget{}, &VMNotFoundError{Err: fmt.Errorf("vm %s not found in namespace %s", vm, ns)}
	}

	row := rows[len(rows)-1]

	return VNCTarget{Host: row[hostColumn], State: row[stateColumn]}, nil
}

// vncRecordCommand is the `vnc record` command of a recording of type t of VM vm into file, relative to minimega's
// files directory.
func vncRecordCommand(t, vm, file string) (string, error) {
	if err := ValidateVNCType(t); err != nil {
		return "", err
	}

	if err := ValidateVNCName(vm); err != nil {
		return "", err
	}

	if err := validateVNCFile(file); err != nil {
		return "", err
	}

	return fmt.Sprintf("vnc record %s %s %s", t, vm, file), nil
}

// vncReserveSteps are the sh commands that make the folder of the recording file full and create the file, empty,
// only if it does not exist (noclobber), so minimega never replaces a file: step 0 makes the folder and step 1 the
// file.
func vncReserveSteps(full string) []ShellStep {
	return []ShellStep{
		{Action: "making the folder of the VNC recording", Command: "mkdir -p " + path.Dir(full)},
		{Action: "creating the VNC recording file", Command: "set -C && : > " + full},
	}
}

// vncReserveFileStep is the step of vncReserveSteps that creates the file.
const vncReserveFileStep = 1

// vncReserveFailed maps the error of the reserve script to ErrVNCRecordingExists when the file was there.
func vncReserveFailed(full string, err error) error {
	if i, ok := failedStep(err, len(vncReserveSteps(full))); ok && i == vncReserveFileStep {
		return fmt.Errorf("%w: %s: %w", ErrVNCRecordingExists, full, err)
	}

	return fmt.Errorf("reserving the VNC recording file %s: %w", full, err)
}

// StartVNCRecording starts a recording of type t of the VM vm, run by host, in the namespace ns, into file: a path
// relative to minimega's files directory, of names that ValidateVNCName accepts. It first makes the file's folder on
// host and creates the file there, failing with ErrVNCRecordingExists when it exists, and removes that empty file
// again when minimega refuses the recording. ctx bounds the commands until the first change.
func StartVNCRecording(ctx context.Context, ns, host, vm, t, file string) error {
	command, err := vncRecordCommand(t, vm, file)
	if err != nil {
		return err
	}

	if err := mmcli.SafeArg(ns); err != nil {
		return fmt.Errorf("starting VNC recording of VM %s: %w", vm, err)
	}

	if err := ValidateShellWord(host); host != "" && err != nil {
		return fmt.Errorf("starting VNC recording of VM %s: host: %w", vm, err)
	}

	full := GetMMFullPath(file)
	if err := ValidateShellWord(full); err != nil {
		return fmt.Errorf("starting VNC recording of VM %s: %w", vm, err)
	}

	if err := ended(ctx); err != nil {
		return err
	}

	if err := runShellSteps(ctx, host, vncReserveSteps(full)); err != nil {
		return vncReserveFailed(full, err)
	}

	cmd := mmcli.NewNamespacedCommand(ns)
	cmd.Command = command

	// the file is made: the command runs whatever ctx says, so phenix knows how it went
	if err := mmcli.ErrorResponse(mmcli.RunContext(context.WithoutCancel(ctx), cmd)); err != nil {
		// only the empty file that phenix made, never a file that minimega wrote to
		if rmErr := removeEmptyFile(host, full); rmErr != nil {
			err = errors.Join(err, fmt.Errorf("removing the empty VNC recording file %s: %w", full, rmErr))
		}

		return vncRecordError(t, vm, ns, err)
	}

	return nil
}

// removeEmptyFile removes the file full on host when it is empty.
func removeEmptyFile(host, full string) error {
	script, err := shellScript([]string{"[ -s " + full + " ] || rm -f " + full})
	if err != nil {
		return err
	}

	return DefaultMM.MeshShell(host, script) //nolint:wrapcheck // the caller words it
}

// runShellSteps runs steps on host as MeshShellSteps does, keeping minimega's error so that failedStep can read its
// exit status.
func runShellSteps(ctx context.Context, host string, steps []ShellStep) error {
	parts := make([]string, len(steps))
	for i, s := range steps {
		parts[i] = fmt.Sprintf("%s || exit %d", s.Command, firstStepStatus+i)
	}

	script, err := shellScript(parts)
	if err != nil {
		return err
	}

	cmd := mmcli.NewCommand()
	if host == "" || IsHeadnode(host) {
		cmd.Command = "shell " + script
	} else {
		cmd.Command = fmt.Sprintf("mesh send %s shell %s", host, script)
	}

	return mmcli.ErrorResponse(mmcli.RunMutationContext(ctx, cmd)) //nolint:wrapcheck // caller adds context
}

// vncRecordError words the error of a `vnc record` command, wrapping ErrVNCRecordingRunning or ErrVMNotFound when
// minimega says so.
func vncRecordError(t, vm, ns string, err error) error {
	switch {
	case strings.Contains(err.Error(), "already running"):
		return fmt.Errorf("starting %s recording of VM %s in namespace %s: %w: %w", t, vm, ns, ErrVNCRecordingRunning, err)
	case isVMNotFoundText(err.Error()):
		return fmt.Errorf("starting %s recording of VM %s in namespace %s: %w: %w", t, vm, ns, ErrVMNotFound, err)
	}

	return fmt.Errorf("starting %s recording of VM %s in namespace %s: %w", t, vm, ns, err)
}

// isVMNotFoundText reports whether minimega's error text says that it has no such VM.
func isVMNotFoundText(text string) bool {
	return strings.Contains(text, "vm not found") || strings.Contains(text, "not found in namespace") ||
		strings.Contains(text, "not a kvm vm")
}

// StopVNCRecording stops the recording of type t of the VM vm in the namespace ns, which closes its file. The error
// wraps ErrVNCRecordingNotRunning when minimega has no such recording.
func StopVNCRecording(ctx context.Context, ns, vm, t string) error {
	if err := ValidateVNCType(t); err != nil {
		return err
	}

	if err := ValidateVNCName(vm); err != nil {
		return err
	}

	if err := mmcli.SafeArg(ns); err != nil {
		return fmt.Errorf("stopping VNC recording of VM %s: %w", vm, err)
	}

	cmd := mmcli.NewNamespacedCommand(ns)
	cmd.Command = fmt.Sprintf("vnc stop %s %s", t, vm)

	if err := mmcli.ErrorResponse(mmcli.RunContext(ctx, cmd)); err != nil {
		if strings.Contains(err.Error(), "recording") && strings.Contains(err.Error(), "not found") {
			return fmt.Errorf("stopping %s recording of VM %s in namespace %s: %w: %w",
				t, vm, ns, ErrVNCRecordingNotRunning, err)
		}

		return fmt.Errorf("stopping %s recording of VM %s in namespace %s: %w", t, vm, ns, err)
	}

	return nil
}

// StartVNCPlayback plays the keyboard recording file (a path relative to minimega's files directory, which must be on
// the host of the VM) to the VM vm of the namespace ns. The error wraps ErrVNCPlaybackRunning when minimega already
// plays to the VM or types text on it.
func StartVNCPlayback(ctx context.Context, ns, vm, file string) error {
	if err := ValidateVNCName(vm); err != nil {
		return err
	}

	if err := validateVNCFile(file); err != nil {
		return err
	}

	if err := mmcli.SafeArg(ns); err != nil {
		return fmt.Errorf("starting VNC playback to VM %s: %w", vm, err)
	}

	cmd := mmcli.NewNamespacedCommand(ns)
	cmd.Command = fmt.Sprintf("vnc play %s %s", vm, file)

	if err := mmcli.ErrorResponse(mmcli.RunContext(ctx, cmd)); err != nil {
		switch text := err.Error(); {
		case strings.Contains(text, "already playing"), strings.Contains(text, "paste"):
			return fmt.Errorf("starting VNC playback to VM %s in namespace %s: %w: %w", vm, ns, ErrVNCPlaybackRunning, err)
		case isVMNotFoundText(text):
			return fmt.Errorf("starting VNC playback to VM %s in namespace %s: %w: %w", vm, ns, ErrVMNotFound, err)
		}

		return fmt.Errorf("starting VNC playback to VM %s in namespace %s: %w", vm, ns, err)
	}

	return nil
}

// StopVNCPlayback stops the keyboard playback to the VM vm of the namespace ns, and the text that minimega types on
// it. The error wraps ErrVNCPlaybackNotRunning when the VM has neither.
func StopVNCPlayback(ctx context.Context, ns, vm string) error {
	if err := ValidateVNCName(vm); err != nil {
		return err
	}

	if err := mmcli.SafeArg(ns); err != nil {
		return fmt.Errorf("stopping VNC playback to VM %s: %w", vm, err)
	}

	cmd := mmcli.NewNamespacedCommand(ns)
	cmd.Command = "vnc stop " + vm

	if err := mmcli.ErrorResponse(mmcli.RunContext(ctx, cmd)); err != nil {
		if strings.Contains(err.Error(), "kb playback not found") {
			return fmt.Errorf("stopping VNC playback to VM %s in namespace %s: %w: %w",
				vm, ns, ErrVNCPlaybackNotRunning, err)
		}

		return fmt.Errorf("stopping VNC playback to VM %s in namespace %s: %w", vm, ns, err)
	}

	return nil
}

// VNCFile is one file that a node lists in an experiment's recording folder.
type VNCFile struct {
	// Host is the node that has the file.
	Host string
	// Path is the file, relative to minimega's files directory.
	Path string
	// Size is the size of the file in bytes.
	Size int64
}

// GetVNCRecordingFiles lists the files of the folder dir of the experiment exp's folder in minimega's files
// directory, on the mesh nodes and the head node, each copy with its node. A node that fails to answer is an error,
// never a partial listing; a folder that does not exist lists as empty.
func GetVNCRecordingFiles(ctx context.Context, exp, dir string) ([]VNCFile, error) {
	if err := ValidateVNCName(exp); err != nil {
		return nil, err
	}

	if err := ValidateVNCName(dir); err != nil {
		return nil, err
	}

	root := exp + "/" + dir + "/"

	commands := []struct {
		line    mmcli.ReadLine
		command string
	}{
		{mmcli.MeshRead, "mesh send all file list " + root + " recursive"},
		{mmcli.HeadRead, "file list " + root + " recursive"},
	}

	var files []VNCFile

	for _, c := range commands {
		cmd := mmcli.NewCommand()
		cmd.Command = c.command

		rows, err := mmcli.RunTabularReadOnlyChecked(ctx, c.line, cmd, nil)
		if err != nil {
			return nil, fmt.Errorf("listing the VNC recordings of experiment %s: %w", exp, err)
		}

		files = append(files, parseVNCFiles(root, rows)...)
	}

	return files, nil
}

// parseVNCFiles reads the rows of a `file list` of root, keeping the files in it: a row of a folder (minimega's dir
// column is "<dir>") or of a name outside root is dropped.
func parseVNCFiles(root string, rows []map[string]string) []VNCFile {
	files := make([]VNCFile, 0, len(rows))

	for _, row := range rows {
		name := strings.TrimSpace(row["name"])
		if !strings.HasPrefix(name, root) || path.Clean(name) != name || strings.TrimSpace(row["dir"]) != "" {
			continue
		}

		size, err := strconv.ParseInt(strings.TrimSpace(row["size"]), 10, 64)
		if err != nil || size < 0 {
			continue
		}

		files = append(files, VNCFile{Host: row[hostColumn], Path: name, Size: size})
	}

	return files
}

// vncDigest is the SHA-256 digest that sha256sum prints first, as hex.
var vncDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// VNCFileDigest returns the SHA-256 digest, as lowercase hex, of the recording file file (a path relative to
// minimega's files directory, as validateVNCFile accepts) on host, with sha256sum. It reads the file where the head
// node's minimega keeps its files: every node of a phenix cluster has the same -filepath. ctx bounds the command.
func VNCFileDigest(ctx context.Context, host, file string) (string, error) {
	full, err := vncHostPath(file)
	if err != nil {
		return "", err
	}

	out, err := DefaultMM.MeshShellRead(ctx, host, "sha256sum -b -- "+full)
	if err != nil {
		return "", fmt.Errorf("hashing %s on %s: %w", file, host, err)
	}

	digest, _, _ := strings.Cut(strings.TrimSpace(out), " ")
	if !vncDigest.MatchString(digest) {
		return "", fmt.Errorf("hashing %s on %s: sha256sum printed %q", file, host, out)
	}

	return digest, nil
}

// RemoveVNCFile removes the file file (a path relative to minimega's files directory, as validateVNCFile accepts) from
// host only, and is done when host has no such file.
func RemoveVNCFile(host, file string) error {
	full, err := vncHostPath(file)
	if err != nil {
		return err
	}

	if err := DefaultMM.MeshShell(host, "rm -f -- "+full); err != nil {
		return fmt.Errorf("removing %s on %s: %w", file, host, err)
	}

	return nil
}

// vncHostPath is the absolute path of the recording file file in minimega's files directory, for a shell command.
func vncHostPath(file string) (string, error) {
	if err := validateVNCFile(file); err != nil {
		return "", err
	}

	full := GetMMFullPath(file)
	if err := ValidateShellWord(full); err != nil {
		return "", fmt.Errorf("the path of %s: %w", file, err)
	}

	return full, nil
}
