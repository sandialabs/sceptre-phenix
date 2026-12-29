package cmd

import (
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"

	"phenix/api/experiment"
	"phenix/api/vm"
	"phenix/util/common"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
	"phenix/util/plog/plogtest"
)

// vmRecordFiles is the recordings folder of the experiment exp, relative to minimega's files directory.
const vmRecordFiles = "exp/files/recordings/"

// vmRecordUse runs the experiment exp of vmCmdExperiment, with web on compute1 and db on head, on a minimega that can
// pause recordings and lists rows, and keeps the experiment stopped. It returns the commands that the minimega gets.
func vmRecordUse(t *testing.T, fake *mmtest.VNC) func() []mmtest.Command {
	t.Helper()

	vmCmdUseStore(t, vmCmdExperiment(t, "exp", true), vmCmdExperiment(t, "stopped", false))

	forget := func() {
		experiment.InvalidateFiles("exp")
		experiment.InvalidateFiles("stopped")
	}

	forget()
	t.Cleanup(forget)

	fake.Version = mmtest.VersionWithRecordingPause
	fake.VMs = []mmtest.VNCVM{
		{Name: "web", Host: "compute1", State: "RUNNING"}, {Name: "db", Host: "head", State: "RUNNING"},
	}

	return mmtest.Use(t, fake.Handle)
}

// vmRecordRow is the row of the vnc listing of the VM name on host, with the file in vmRecordFiles.
func vmRecordRow(host, name, typ, state, file string) mmtest.VNCRow {
	return mmtest.VNCRow{Host: host, Name: name, Type: typ, Time: state, File: common.PhenixBase + "/images/" + vmRecordFiles + file}
}

// vmRecordTime is the time in the name of a recording.
var vmRecordTime = regexp.MustCompile(`-\d{8}-\d{6}\.`)

// vmRecordChanges returns the commands of cmds that change a recording or a replay, with TIME for the time in a name.
func vmRecordChanges(cmds []mmtest.Command) []string {
	var changes []string

	for _, base := range mmtest.Bases(cmds) {
		if strings.HasPrefix(base, "vnc ") {
			changes = append(changes, vmRecordTime.ReplaceAllString(base, "-TIME."))
		}
	}

	return changes
}

// phenix vm record start prints the files, and gives minimega ui.recordings.max-size. The other changes print nothing
// and log the types that they changed.
func TestVMCmdRecord(t *testing.T) { //nolint:paralleltest // replaces the phenix store and minimega
	const (
		screen   = "vnc record fb web " + vmRecordFiles + "web-TIME.fb"
		keyboard = "vnc record kb web " + vmRecordFiles + "web-TIME.kb"
	)

	var (
		running = []mmtest.VNCRow{
			vmRecordRow("compute1", "web", "record fb", "5s", "a.fb"), vmRecordRow("compute1", "web", "record kb", "PAUSED", "a.kb"),
		}
		both = []any{"screen", "keyboard"}
	)

	for name, tt := range map[string]struct {
		args     []string
		maxSize  string // ui.recordings.max-size, "" for the default
		rows     []mmtest.VNCRow
		fail     map[string]string
		output   string
		commands []string
		logged   string // the log message
		types    []any  // the types in it
		wantErr  string // the start of the error
		is       error  // the error that it wraps
	}{
		"start both": {
			args: []string{"start", "exp", "web"}, output: "recordings/web-TIME.fb\nrecordings/web-TIME.kb\n",
			commands: []string{screen + " maxsize=10240M", keyboard},
		},
		"start the screen with a limit": {
			args: []string{"start", "exp", "web", "screen"}, maxSize: "64", output: "recordings/web-TIME.fb\n",
			commands: []string{screen + " maxsize=64M"},
		},
		"start the keyboard with no limit": {
			args: []string{"start", "exp", "web", "keyboard"}, maxSize: "0", output: "recordings/web-TIME.kb\n",
			commands: []string{keyboard},
		},
		"start with a negative limit": {
			args: []string{"start", "exp", "web"}, maxSize: "-1",
			wantErr: `invalid ui.recordings.max-size "-1": it must not be negative`,
		},
		"start again": {
			args: []string{"start", "exp", "web"}, rows: running, wantErr: "unable to record the web VM: ", is: mm.ErrRecordingExists,
		},
		"start in a stopped experiment": {
			args: []string{"start", "stopped", "web"}, wantErr: "unable to record the web VM: ", is: vm.ErrExperimentNotRunning,
		},
		"start of an unknown type": {
			args: []string{"start", "exp", "web", "fb"}, wantErr: "unable to record the web VM: ", is: vm.ErrInvalidRecordingType,
		},
		"pause": {
			args: []string{"pause", "exp", "web"}, rows: running, commands: []string{"vnc pause fb web"},
			logged: "vm recording paused", types: both[:1],
		},
		"pause a paused one": {args: []string{"pause", "exp", "web", "keyboard"}, rows: running},
		"resume": {
			args: []string{"resume", "exp", "web"}, rows: running, commands: []string{"vnc continue kb web"},
			logged: "vm recording resumed", types: both[1:],
		},
		"stop": {
			args: []string{"stop", "exp", "web"}, rows: running, commands: []string{"vnc stop fb web", "vnc stop kb web"},
			logged: "vm recording stopped", types: both,
		},
		"stop one of two": {
			args: []string{"stop", "exp", "web"}, rows: running, fail: map[string]string{"vnc stop fb": "boom"},
			commands: []string{"vnc stop fb web", "vnc stop kb web"}, logged: "vm recording stopped", types: both[1:],
			wantErr: "unable to stop the recordings of the web VM: ",
		},
		"pause none": {
			args: []string{"pause", "exp", "db"}, rows: running, wantErr: "unable to pause the recordings of the db VM: ",
			is: mm.ErrNoRecording,
		},
		"resume of an unknown VM": {
			args: []string{"resume", "exp", "nope"}, wantErr: "unable to resume the recordings of the nope VM: ", is: mm.ErrVMNotFound,
		},
		"stop of an unknown type": {
			args: []string{"stop", "exp", "web", "both"}, wantErr: "unable to stop the recordings of the web VM: ",
			is: vm.ErrInvalidRecordingType,
		},
		"start, too few arguments":  {args: []string{"start", "exp"}, wantErr: "accepts between 2 and 3 arg(s), received 1"},
		"start, too many arguments": {args: []string{"start", "exp", "web", "screen", "x"}, wantErr: "accepts between 2 and 3 arg(s)"},
		"pause, too few arguments":  {args: []string{"pause", "exp"}, wantErr: "accepts between 2 and 3 arg(s), received 1"},
		"resume, too few arguments": {args: []string{"resume"}, wantErr: "accepts between 2 and 3 arg(s), received 0"},
		"stop, too many arguments":  {args: []string{"stop", "exp", "web", "screen", "x"}, wantErr: "accepts between 2 and 3 arg(s)"},
		"list, too many arguments":  {args: []string{"list", "exp", "web", "x"}, wantErr: "accepts between 1 and 2 arg(s), received 3"},
	} {
		t.Run(name, func(t *testing.T) {
			if tt.maxSize != "" {
				t.Setenv("PHENIX_UI_RECORDINGS_MAX_SIZE", tt.maxSize)
			}

			fake := &mmtest.VNC{Fail: tt.fail}
			fake.SetRows(tt.rows...)

			received := vmRecordUse(t, fake)
			logs := plogtest.Capture(t)

			output, err := vmCmdOutput(append([]string{"record"}, tt.args...)...)

			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("phenix vm record %q error = %v", tt.args, err)
			case tt.wantErr != "" && (err == nil || !strings.HasPrefix(err.Error(), tt.wantErr)):
				t.Errorf("phenix vm record %q error = %v, want one that starts with %q", tt.args, err, tt.wantErr)
			case !errorIsOrNil(err, tt.is):
				t.Errorf("phenix vm record %q error = %v, want %v", tt.args, err, tt.is)
			}

			if got := vmRecordTime.ReplaceAllString(output, "-TIME."); got != tt.output {
				t.Errorf("phenix vm record %q = %q, want %q", tt.args, got, tt.output)
			}

			if diff := cmp.Diff(tt.commands, vmRecordChanges(received())); diff != "" {
				t.Errorf("phenix vm record %q minimega commands mismatch (-want +got):\n%s", tt.args, diff)
			}

			var types []any
			for _, record := range logs.Records(t, plogtest.Message(tt.logged)) {
				types, _ = record["types"].([]any)
			}

			if diff := cmp.Diff(tt.types, types); diff != "" {
				t.Errorf("phenix vm record %q logged types mismatch (-want +got):\n%s", tt.args, diff)
			}

			if tt.logged == "" && strings.Contains(logs.String(), "vm recording ") {
				t.Errorf("phenix vm record %q logged %s, want no change of a recording", tt.args, logs)
			}
		})
	}

	t.Run("a negative limit is refused before minimega is asked", func(t *testing.T) {
		t.Setenv("PHENIX_UI_RECORDINGS_MAX_SIZE", "-1")

		received := vmRecordUse(t, new(mmtest.VNC))

		if _, err := vmCmdOutput("record", "start", "exp", "web"); err == nil {
			t.Error("phenix vm record start with the limit -1 error = nil, want one")
		}

		if got := mmtest.Bases(received()); len(got) > 0 {
			t.Errorf("phenix vm record start with the limit -1 sent %q, want no command", got)
		}
	})
}

// phenix vm record list prints the recordings and the replays of an experiment or of one VM, also of a stopped
// experiment, as tables and with the fields of the API.
func TestVMCmdRecordList(t *testing.T) { //nolint:paralleltest // replaces the phenix store and minimega
	const modified = "2026-09-29T15:31:12Z"

	n := func(v int64) *int64 { return &v }

	webScreen := vm.Recording{
		Path: "recordings/web-20260929-153012.fb", Name: "web-20260929-153012.fb", VM: "web", Type: "screen", State: "recording",
		Started: "2026-09-29T15:30:12Z", ElapsedSeconds: n(5), Size: n(2048), Modified: modified, Host: "compute1",
	}
	dbKeys := vm.Recording{
		Path: "recordings/db-20260929-153012.kb", Name: "db-20260929-153012.kb", VM: "db", Type: "keyboard", State: "stopped",
		Started: "2026-09-29T15:30:12Z", Size: n(2048), Modified: modified,
	}
	demo := vm.Recording{
		Path: "recordings/demo.kb", Name: "demo.kb", Type: "keyboard", State: "stopped", Size: n(2048), Modified: modified,
	}
	dbReplay := vm.Playback{VM: "db", Path: demo.Path, RemainingSeconds: n(70), Host: "head"}
	webReplay := vm.Playback{VM: "web", Path: demo.Path, Paused: true, Host: "compute1"}

	for name, tt := range map[string]struct {
		args  []string
		want  vm.RecordingList
		table [][]string // the rows of both tables, with their headers
	}{
		"an experiment": {
			args: []string{"exp"},
			want: vm.RecordingList{Recordings: []vm.Recording{demo, dbKeys, webScreen}, Playbacks: []vm.Playback{dbReplay, webReplay}},
			table: [][]string{
				{"VM", "TYPE", "STATE", "STARTED", "SIZE (BYTES)", "PATH"},
				{"", "keyboard", "stopped", "", "2048", demo.Path},
				{"db", "keyboard", "stopped", "2026-09-29T15:30:12Z", "2048", dbKeys.Path},
				{"web", "screen", "recording", "2026-09-29T15:30:12Z", "2048", webScreen.Path},
				{"VM", "REPLAY", "REMAINING", "PATH"},
				{"db", "playing", "1m10s", demo.Path},
				{"web", "paused", "", demo.Path},
			},
		},
		"a VM": {
			args: []string{"exp", "web"},
			want: vm.RecordingList{Recordings: []vm.Recording{webScreen}, Playbacks: []vm.Playback{webReplay}},
			table: [][]string{
				{"VM", "TYPE", "STATE", "STARTED", "SIZE (BYTES)", "PATH"},
				{"web", "screen", "recording", "2026-09-29T15:30:12Z", "2048", webScreen.Path},
				{"VM", "REPLAY", "REMAINING", "PATH"},
				{"web", "paused", "", demo.Path},
			},
		},
		"a stopped experiment": {
			args: []string{"stopped"},
			want: vm.RecordingList{
				Recordings: []vm.Recording{{
					Path: "recordings/web-20260928-100000.kb", Name: "web-20260928-100000.kb", VM: "web", Type: "keyboard",
					State: "stopped", Started: "2026-09-28T10:00:00Z", Size: n(2048), Modified: modified,
				}},
				Playbacks: []vm.Playback{},
			},
			table: [][]string{
				{"VM", "TYPE", "STATE", "STARTED", "SIZE (BYTES)", "PATH"},
				{"web", "keyboard", "stopped", "2026-09-28T10:00:00Z", "2048", "recordings/web-20260928-100000.kb"},
			},
		},
		"a VM with none": {
			args: []string{"stopped", "db"}, want: vm.RecordingList{Recordings: []vm.Recording{}, Playbacks: []vm.Playback{}},
			table: [][]string{{"VM", "TYPE", "STATE", "STARTED", "SIZE (BYTES)", "PATH"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &mmtest.VNC{Files: []string{
				vmRecordFiles + webScreen.Name, vmRecordFiles + dbKeys.Name, vmRecordFiles + demo.Name,
				"stopped/files/recordings/web-20260928-100000.kb",
			}}
			fake.SetRows(
				vmRecordRow("compute1", "web", "record fb", "5s", webScreen.Name),
				vmRecordRow("compute1", "web", "playback kb", "PAUSED", demo.Name),
				vmRecordRow("head", "db", "playback kb", "1m10s remaining", demo.Name),
			)
			vmRecordUse(t, fake)

			run := func(args ...string) (string, error) {
				return vmCmdOutput(append(append([]string{"record", "list"}, tt.args...), args...)...)
			}

			table := checkOutputFormats(t, "phenix vm record list "+strings.Join(tt.args, " "), run, tt.want)

			if diff := cmp.Diff(tt.table, vmRecordTable(table)); diff != "" {
				t.Errorf("phenix vm record list %q table mismatch (-want +got):\n%s", tt.args, diff)
			}
		})
	}

	for name, args := range map[string][]string{"an unknown experiment": {"missing"}, "an unknown VM": {"exp", "nope"}} {
		t.Run(name, func(t *testing.T) {
			vmRecordUse(t, new(mmtest.VNC))

			want := "unable to list the recordings of the " + args[0] + " experiment: "

			_, err := vmCmdOutput(append([]string{"record", "list"}, args...)...)
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("phenix vm record list %q error = %v, want one that starts with %q", args, err, want)
			}
		})
	}
}

// vmRecordTable returns the cells of each row of the tables in output.
func vmRecordTable(output string) [][]string {
	var rows [][]string

	for line := range strings.Lines(output) {
		cells := strings.Split(strings.TrimSpace(line), "|")
		if len(cells) < 3 {
			continue
		}

		row := cells[1 : len(cells)-1]
		for i := range row {
			row[i] = strings.TrimSpace(row[i])
		}

		rows = append(rows, row)
	}

	return rows
}

// The record commands complete a running experiment, its VMs and the types, and record list each experiment. The replay
// commands complete the keyboard recordings of the experiment, then any number of VMs.
func TestCompleteRecordings(t *testing.T) { //nolint:paralleltest // replaces the phenix store and minimega
	const noFile = cobra.ShellCompDirectiveNoFileComp

	fake := &mmtest.VNC{Files: []string{
		vmRecordFiles + "web-20260929-153012.kb", vmRecordFiles + "web-20260929-153012.fb", vmRecordFiles + "demo.kb",
		"exp/files/other.kb",
	}}
	vmRecordUse(t, fake)

	start := newVMReplayStartCmd().ValidArgsFunction
	recordings := []string{"recordings/demo.kb", "recordings/web-20260929-153012.kb"}

	runCompletionTests(t, []completionTestCase{
		{name: "record experiments", fn: recordArgsCompletion, want: []string{"exp"}, directive: noFile},
		{name: "record VMs", fn: recordArgsCompletion, args: []string{"stopped"}, want: []string{"web", "db"}, directive: noFile},
		{
			name: "record types", fn: recordArgsCompletion, args: []string{"exp", "web"}, want: []string{"screen", "keyboard"},
			directive: noFile,
		},
		{name: "nothing after the type", fn: recordArgsCompletion, args: []string{"exp", "web", "screen"}, directive: noFile},
		{name: "replay start experiments", fn: start, want: []string{"exp"}, directive: noFile},
		{name: "replay start recordings", fn: start, args: []string{"exp"}, want: recordings, directive: noFile},
		{
			name: "replay start recordings, prefix", fn: start, args: []string{"exp"}, toComplete: "recordings/w",
			want: recordings[1:], directive: noFile,
		},
		{
			name: "replay start VMs", fn: start, args: []string{"stopped", recordings[0], "web"}, want: []string{"web", "db"},
			directive: noFile,
		},
		{name: "replay VMs", fn: replayArgsCompletion, args: []string{"stopped", "web"}, want: []string{"web", "db"}, directive: noFile},
	})
}
