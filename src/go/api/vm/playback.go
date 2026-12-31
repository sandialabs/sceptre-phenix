package vm

import (
	"context"
	"fmt"
	"path"
	"strings"

	"phenix/api/experiment"
	"phenix/util/file"
	"phenix/util/mm"
)

// ValidateReplayPath returns an error wrapping experiment.ErrInvalidFilePath unless p is a clean path of a .kb file in the
// recordings folder, relative to the experiment's files directory, that minimega takes as written and that does not have
// the name of a paste (see mm.IsPasteFile).
func ValidateReplayPath(p string) error {
	switch {
	case path.Clean(p) != p || !strings.HasPrefix(p, file.RecordingsDir+"/") || !file.CommandSafe(p) || mm.ValidateArg(p) != nil:
		return fmt.Errorf("%w: %q is not a file in %s/", experiment.ErrInvalidFilePath, p, file.RecordingsDir)
	case path.Ext(p) != "."+mm.RecordingKeyboard:
		return fmt.Errorf("%w: not a keyboard recording: %s does not end in .kb", experiment.ErrInvalidFilePath, p)
	case mm.IsPasteFile(p):
		return fmt.Errorf("%w: %s: the name prefix %s is reserved for console pastes", experiment.ErrInvalidFilePath, p, mm.PastePrefix)
	}

	return nil
}

// StartPlayback replays the experiment's file at path (see ValidateReplayPath) on the running VM. Its error wraps
// mm.ErrPlaybackExists when a replay runs on the VM, experiment.ErrFileNotFound for a file that the experiment does not
// have, and experiment.ErrRecordingWriting for a file that minimega still writes. Once ctx is done, minimega commands
// not yet sent give up.
func StartPlayback(ctx context.Context, expName, vmName, path string) error {
	if err := ValidateReplayPath(path); err != nil {
		return err
	}

	if _, err := screenHost(ctx, expName, vmName); err != nil {
		return err
	}

	listed, err := mm.GetVNCRecordings(mm.NS(expName), mm.VMName(vmName), mm.Context(ctx))
	if err != nil {
		return err
	}

	if len(listed.Playbacks) > 0 {
		return fmt.Errorf("%w: %s", mm.ErrPlaybackExists, vmName)
	}

	if err := experiment.CheckListedFile(ctx, expName, path); err != nil {
		return err
	}

	return mm.StartVNCPlayback(
		mm.NS(expName), mm.VMName(vmName), mm.RecordingFile(expName+"/files/"+path), mm.Context(ctx),
	)
}

// PausePlayback pauses the replay on the VM, and reports whether it changed: false for one that is paused. Its error
// wraps mm.ErrNoPlayback when no replay runs on the VM.
func PausePlayback(ctx context.Context, expName, vmName string) (bool, error) {
	return setPlaybackPaused(ctx, expName, vmName, true, mm.PauseVNCPlayback)
}

// ResumePlayback continues the paused replay on the VM, as PausePlayback pauses it.
func ResumePlayback(ctx context.Context, expName, vmName string) (bool, error) {
	return setPlaybackPaused(ctx, expName, vmName, false, mm.ContinueVNCPlayback)
}

// StopPlayback ends the replay on the VM. Its error wraps mm.ErrNoPlayback when no replay runs on the VM.
func StopPlayback(ctx context.Context, expName, vmName string) error {
	if _, err := runningPlayback(ctx, expName, vmName); err != nil {
		return err
	}

	return mm.StopVNCPlayback(mm.NS(expName), mm.VMName(vmName), mm.Context(ctx))
}

// setPlaybackPaused sends, through send, the command after which the replay on the VM is paused or not, unless it is so.
func setPlaybackPaused(
	ctx context.Context, expName, vmName string, paused bool, send func(...mm.Option) error,
) (bool, error) {
	playback, err := runningPlayback(ctx, expName, vmName)
	if err != nil {
		return false, err
	}

	if playback.Paused == paused {
		return false, nil
	}

	if err := send(mm.NS(expName), mm.VMName(vmName), mm.Context(ctx)); err != nil {
		return false, err
	}

	return true, nil
}

// runningPlayback returns the replay on the VM. minimega would also pause or stop a paste in the console, which the
// list leaves out, so each change of a replay reads the list first.
func runningPlayback(ctx context.Context, expName, vmName string) (mm.VNCPlayback, error) {
	if err := checkConsoleVM(expName, vmName); err != nil {
		return mm.VNCPlayback{}, err
	}

	listed, err := mm.GetVNCRecordings(mm.NS(expName), mm.VMName(vmName), mm.Context(ctx))
	if err != nil {
		return mm.VNCPlayback{}, err
	}

	if len(listed.Playbacks) == 0 {
		return mm.VNCPlayback{}, fmt.Errorf("%w: %s", mm.ErrNoPlayback, vmName)
	}

	return listed.Playbacks[0], nil
}
