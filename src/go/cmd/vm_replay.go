package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"phenix/api/vm"
	"phenix/util"
	"phenix/util/file"
	"phenix/util/plog"
)

// replayStartArgs is the least number of arguments of replay start: an experiment, a recording and a VM.
const replayStartArgs = 3

func newVMReplayCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "replay",
		Short: "Replay a keyboard recording on VMs",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	cmd.AddCommand(newVMReplayStartCmd(), newVMReplayPauseCmd(), newVMReplayResumeCmd(), newVMReplayStopCmd())

	return cmd
}

// completeKeyboardRecordings completes the keyboard recordings of the experiment in the first argument.
func completeKeyboardRecordings(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	files, directive := completeExperimentFiles(cmd, args, toComplete)

	return slices.DeleteFunc(files, func(path string) bool {
		return !strings.HasPrefix(path, file.RecordingsDir+"/") || !strings.HasSuffix(path, ".kb")
	}), directive
}

// replayArgsCompletion completes <experiment name> <vm name>... of a running experiment.
func replayArgsCompletion(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return completePositional(completeVMs, completeExperiments(expRunning, false))(cmd, args, toComplete)
}

// replayOnVMs calls change for each VM of vmNames one time, in order, and goes on after an error. It logs done for each
// VM that change reports as changed. It joins the errors, which say that phenix is unable to do action, such as "stop
// the replay on", on the VM.
func replayOnVMs(expName string, vmNames []string, action, done string, change func(vmName string) (bool, error)) error {
	var errs []error

	for _, vmName := range util.Unique(vmNames) {
		changed, err := change(vmName)
		if err != nil {
			errs = append(errs, fmt.Errorf("unable to %s the %s VM: %w", action, vmName, err))

			continue
		}

		if changed {
			plog.Info(plog.TypeSystem, done, "exp", expName, "vm", vmName)
		}
	}

	return errors.Join(errs...)
}

func newVMReplayStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "start <experiment name> <recording> <vm name>...",
		Short: "Replay a keyboard recording on one or more VMs",
		Long: `Replay a keyboard recording on one or more VMs

  The recording is the path of a .kb file that phenix vm record list prints,
  such as recordings/web-20260929-153012.kb. The VMs must run. Recording and
  replay work on Linux and Windows guests. A replay needs a US keyboard layout
  and the screen layout of the recording on the VM. phenix does not check what
  the file holds.`,
		Example: `
  phenix vm replay start my-exp recordings/web-20260929-153012.kb web
  phenix vm replay start my-exp recordings/web-20260929-153012.kb web db`,
		Args: argsWithUsage(cobra.MinimumNArgs(replayStartArgs)),
		ValidArgsFunction: completePositional(
			completeVMs, completeExperiments(expRunning, false), completeKeyboardRecordings,
		),
		RunE: func(cmd *cobra.Command, args []string) error {
			expName, recording := args[0], args[1]

			return replayOnVMs(expName, args[2:], "replay on", "vm replay started", func(vmName string) (bool, error) {
				err := vm.StartPlayback(commandContext(cmd), expName, vmName, recording)

				return err == nil, err
			})
		},
	}
}

// runReplayChange is the RunE of a command that changes the replay on each VM with change, such as to pause it; done is
// the log message for a replay that it changed.
func runReplayChange(
	verb, done string, change func(ctx context.Context, expName, vmName string) (bool, error),
) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		return replayOnVMs(args[0], args[1:], verb+" the replay on", done, func(vmName string) (bool, error) {
			return change(commandContext(cmd), args[0], vmName)
		})
	}
}

func newVMReplayPauseCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "pause <experiment name> <vm name>...",
		Short:             "Pause the replay on one or more VMs",
		Example:           "  phenix vm replay pause my-exp web\n  phenix vm replay pause my-exp web db",
		Args:              argsWithUsage(cobra.MinimumNArgs(vmArgs)),
		ValidArgsFunction: replayArgsCompletion,
		RunE:              runReplayChange("pause", "vm replay paused", vm.PausePlayback),
	}
}

func newVMReplayResumeCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "resume <experiment name> <vm name>...",
		Short:             "Continue the paused replay on one or more VMs",
		Example:           "  phenix vm replay resume my-exp web\n  phenix vm replay resume my-exp web db",
		Args:              argsWithUsage(cobra.MinimumNArgs(vmArgs)),
		ValidArgsFunction: replayArgsCompletion,
		RunE:              runReplayChange("resume", "vm replay resumed", vm.ResumePlayback),
	}
}

func newVMReplayStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "stop <experiment name> <vm name>...",
		Short:             "Stop the replay on one or more VMs",
		Example:           "  phenix vm replay stop my-exp web\n  phenix vm replay stop my-exp web db",
		Args:              argsWithUsage(cobra.MinimumNArgs(vmArgs)),
		ValidArgsFunction: replayArgsCompletion,
		RunE: runReplayChange("stop", "vm replay stopped", func(ctx context.Context, expName, vmName string) (bool, error) {
			err := vm.StopPlayback(ctx, expName, vmName)

			return err == nil, err
		}),
	}
}

func init() { //nolint:gochecknoinits // cobra command
	subcommandOf("vm").AddCommand(newVMReplayCmd())
}
