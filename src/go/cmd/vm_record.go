package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"phenix/api/vm"
	"phenix/util/plog"
	"phenix/util/sigterm"
)

const (
	// recordTypeArgs is the number of arguments of a record command that names a type.
	recordTypeArgs = 3

	// uploadArgs is the least number of arguments of an upload: the experiment and one file.
	uploadArgs = 2
)

func newVMRecordCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "record",
		Short: "Record the VNC console of a VM",
		Long: `Record the VNC console of a VM

  A screen recording (.fb) holds the screen. A keyboard recording (.kb) holds
  the key presses and the pointer events. minimega writes both to the
  recordings folder of the experiment's files. Recording needs minimega 3.4.0
  or later. Pause, and the size limit of ui.recordings.max-size on a screen
  recording, need minimega 3.6.0 or later.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	cmd.AddCommand(
		newVMRecordStartCmd(), newVMRecordPauseCmd(), newVMRecordResumeCmd(), newVMRecordStopCmd(), newVMRecordListCmd(),
		newVMRecordUploadCmd(),
	)

	return cmd
}

// recordArgsCompletion completes <experiment name> <vm name> <type> of a running experiment.
func recordArgsCompletion(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return completeArgs(
		completeExperiments(expRunning, false), completeVMs, completeValues(vm.RecordingTypeScreen, vm.RecordingTypeKeyboard),
	)(cmd, args, toComplete)
}

func newVMRecordStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "start <experiment name> <vm name> [screen|keyboard]",
		Short: "Start recording the console of a VM",
		Long: `Start recording the console of a VM

  With no type, starts both recordings, or none when one of them fails. Prints
  the path of each file, relative to the experiment's files directory. The VM
  must run.`,
		Example: `
  phenix vm record start my-exp web
  phenix vm record start my-exp web screen`,
		Args:              argsWithUsage(cobra.RangeArgs(vmArgs, recordTypeArgs)),
		ValidArgsFunction: recordArgsCompletion,
		RunE: func(cmd *cobra.Command, args []string) error {
			maxSize, err := recordingMaxSize(viper.GetViper())
			if err != nil {
				return err
			}

			started, err := vm.StartRecording(
				commandContext(cmd), args[0], args[1], args[vmArgs:], time.Now(), vm.RecordingOptions{MaxSizeMiB: maxSize},
			)
			if err != nil {
				return fmt.Errorf("unable to record the %s VM: %w", args[1], err)
			}

			for _, path := range started.Paths {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), path)
			}

			return nil
		},
	}
}

// runRecordChange is the RunE of a command that changes the recordings of a VM with change, such as to pause them;
// done is the log message for the recordings that it changed.
func runRecordChange(
	verb, done string, change func(ctx context.Context, expName, vmName string, types []string) ([]string, error),
) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		expName, vmName := args[0], args[1]

		types, err := change(commandContext(cmd), expName, vmName, args[vmArgs:])
		if len(types) > 0 {
			plog.Info(plog.TypeSystem, done, "exp", expName, "vm", vmName, "types", types)
		}

		if err != nil {
			return fmt.Errorf("unable to %s the recordings of the %s VM: %w", verb, vmName, err)
		}

		return nil
	}
}

func newVMRecordPauseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "pause <experiment name> <vm name> [screen|keyboard]",
		Short: "Pause the recordings of a VM",
		Long: `Pause the recordings of a VM

  The paused time is not in the file. With no type, pauses each recording of
  the VM.`,
		Example: `
  phenix vm record pause my-exp web
  phenix vm record pause my-exp web keyboard`,
		Args:              argsWithUsage(cobra.RangeArgs(vmArgs, recordTypeArgs)),
		ValidArgsFunction: recordArgsCompletion,
		RunE:              runRecordChange("pause", "vm recording paused", vm.PauseRecording),
	}
}

func newVMRecordResumeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "resume <experiment name> <vm name> [screen|keyboard]",
		Short: "Continue the paused recordings of a VM in the same files",
		Example: `
  phenix vm record resume my-exp web
  phenix vm record resume my-exp web keyboard`,
		Args:              argsWithUsage(cobra.RangeArgs(vmArgs, recordTypeArgs)),
		ValidArgsFunction: recordArgsCompletion,
		RunE:              runRecordChange("resume", "vm recording resumed", vm.ResumeRecording),
	}
}

func newVMRecordStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop <experiment name> <vm name> [screen|keyboard]",
		Short: "Stop the recordings of a VM",
		Long: `Stop the recordings of a VM

  With no type, stops each recording of the VM. The files stay in the
  experiment's files directory.`,
		Example: `
  phenix vm record stop my-exp web
  phenix vm record stop my-exp web screen`,
		Args:              argsWithUsage(cobra.RangeArgs(vmArgs, recordTypeArgs)),
		ValidArgsFunction: recordArgsCompletion,
		RunE:              runRecordChange("stop", "vm recording stopped", vm.StopRecording),
	}
}

// listRecordings returns the recordings and the replays of the experiment expName: those of the VM vmName, or all of
// them when vmName is empty.
func listRecordings(ctx context.Context, expName, vmName string) (vm.RecordingList, error) {
	if _, err := vm.CheckTarget(expName, vmName, false); err != nil {
		return vm.RecordingList{}, err
	}

	list, _, err := vm.ExperimentRecordings(ctx, expName)
	if err != nil || vmName == "" {
		return list, err
	}

	list.Recordings = slices.DeleteFunc(list.Recordings, func(r vm.Recording) bool { return r.VM != vmName })
	list.Playbacks = slices.DeleteFunc(list.Playbacks, func(p vm.Playback) bool { return p.VM != vmName })

	return list, nil
}

// printRecordings writes a table of the recordings of list to w, and one of its replays when it has any.
func printRecordings(w io.Writer, list vm.RecordingList) {
	table := tablewriter.NewWriter(w)
	table.SetHeader([]string{"VM", "Type", "State", "Started", "Size (bytes)", "Path"})

	for _, r := range list.Recordings {
		size := ""
		if r.Size != nil {
			size = strconv.FormatInt(*r.Size, 10)
		}

		table.Append([]string{r.VM, r.Type, r.State, r.Started, size, r.Path})
	}

	table.Render()

	if len(list.Playbacks) == 0 {
		return
	}

	replays := tablewriter.NewWriter(w)
	replays.SetHeader([]string{"VM", "Replay", "Remaining", "Path"})

	for _, p := range list.Playbacks {
		state, remaining := "playing", ""
		if p.Paused {
			state = "paused"
		}

		if p.RemainingSeconds != nil {
			remaining = (time.Duration(*p.RemainingSeconds) * time.Second).String()
		}

		replays.Append([]string{p.VM, state, remaining, p.Path})
	}

	replays.Render()
}

func newVMRecordListCmd() *cobra.Command {
	var out *outputFlag

	cmd := &cobra.Command{
		Use:   "list <experiment name> [<vm name>]",
		Short: "List the recordings and the running replays of an experiment or a VM",
		Long: `List the recordings and the running replays of an experiment or a VM

  Prints the VM, type, state, start time, size and path of each recording. A
  stopped experiment lists its recording files too. With a VM name, lists only
  the recordings of that VM. -o json and -o yaml print the lists with the
  fields of GET /experiments/{exp}/recordings.`,
		Example: `
  phenix vm record list my-exp
  phenix vm record list my-exp web -o json`,
		Args:              argsWithUsage(cobra.RangeArgs(1, vmArgs)),
		ValidArgsFunction: vmArgsCompletion,
		RunE: func(cmd *cobra.Command, args []string) error {
			vmName := ""
			if len(args) == vmArgs {
				vmName = args[1]
			}

			list, err := listRecordings(commandContext(cmd), args[0], vmName)
			if err != nil {
				return fmt.Errorf("unable to list the recordings of the %s experiment: %w", args[0], err)
			}

			return out.printAPI(cmd, list, outputViews{
				formatTable: func(w io.Writer) error {
					printRecordings(w, list)

					return nil
				},
			})
		},
	}

	out = addOutputFlag(cmd, formatTable, tableJSONYAML())

	return cmd
}

// localRecordings gives the local files at paths to vm.UploadRecordings, with one of them open at a time, until ctx is
// done.
type localRecordings struct {
	ctx   context.Context //nolint:containedctx // bounds one upload
	paths []string
	open  *os.File
}

// next closes the file before and opens the next one. It returns [io.EOF] after the last file, and the error of ctx once
// ctx is done.
func (l *localRecordings) next() (vm.RecordingFile, error) {
	l.close()

	if err := l.ctx.Err(); err != nil {
		return vm.RecordingFile{}, err //nolint:wrapcheck // the caller names the upload
	}

	if len(l.paths) == 0 {
		return vm.RecordingFile{}, io.EOF
	}

	f, err := os.Open(l.paths[0])
	if err != nil {
		return vm.RecordingFile{}, err //nolint:wrapcheck // the error names the file
	}

	l.paths, l.open = l.paths[1:], f

	return vm.RecordingFile{Name: filepath.Base(f.Name()), Data: l}, nil
}

// Read reads the open file until ctx is done.
func (l *localRecordings) Read(p []byte) (int, error) {
	if err := l.ctx.Err(); err != nil {
		return 0, err //nolint:wrapcheck // the caller names the file
	}

	return l.open.Read(p) //nolint:wrapcheck // the error names the file, and io.EOF is as is
}

func (l *localRecordings) close() {
	if l.open != nil {
		_ = l.open.Close()
		l.open = nil
	}
}

// completeRecordingFiles completes local recording files.
func completeRecordingFiles(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return []string{"kb", "fb"}, cobra.ShellCompDirectiveFilterFileExt
}

func newVMRecordUploadCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "upload <experiment name> <file>...",
		Short: "Upload recording files to an experiment",
		Long: `Upload recording files to an experiment

  Copies .kb and .fb files to the recordings folder of the experiment's files,
  on the head node. The experiment can be stopped. It never replaces a file.
  ui.recordings.max-size limits the size of each file. When one file fails,
  none is saved. phenix does not check what a keyboard recording holds.`,
		Example: `
  phenix vm record upload my-exp login.kb demo.fb`,
		Args:              argsWithUsage(cobra.MinimumNArgs(uploadArgs)),
		ValidArgsFunction: completePositional(completeRecordingFiles, completeExperiments(expAny, false)),
		RunE: func(cmd *cobra.Command, args []string) error {
			maxSize, err := recordingMaxSize(viper.GetViper())
			if err != nil {
				return err
			}

			// phenix removes the files of an upload that a signal ends
			local := &localRecordings{ctx: sigterm.CancelContext(commandContext(cmd)), paths: args[1:], open: nil}
			defer local.close()

			uploaded, err := vm.UploadRecordings(args[0], vm.RecordingOptions{MaxSizeMiB: maxSize}, local.next)
			if err != nil {
				return fmt.Errorf("unable to upload recordings to the %s experiment: %w", args[0], err)
			}

			for _, recording := range uploaded {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), recording.Path)
			}

			return nil
		},
	}
}

func init() { //nolint:gochecknoinits // cobra command
	subcommandOf("vm").AddCommand(newVMRecordCmd())
}
