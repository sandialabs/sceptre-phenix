package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/api/experiment"
	"phenix/api/vm"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
	"phenix/util/plog/plogtest"
)

// errorIsOrNil reports whether err wraps want, or true when want is nil.
func errorIsOrNil(err, want error) bool {
	return want == nil || errors.Is(err, want)
}

// The phenix vm replay commands print nothing, take each VM one time, and go on after a VM that fails. The error names
// each VM that failed, and the log each VM that changed.
func TestVMCmdReplay(t *testing.T) { //nolint:paralleltest // replaces the phenix store and minimega
	const (
		recording = "recordings/web-20260929-153012.kb"
		playFile  = " file:" + vmRecordFiles + "web-TIME.kb" // as vmRecordChanges shows it
	)

	var (
		webReplay = vmRecordRow("compute1", "web", "playback kb", "5s remaining", "demo.kb")
		dbReplay  = vmRecordRow("head", "db", "playback kb", "PAUSED", "demo.kb")
	)

	for name, tt := range map[string]struct {
		args     []string
		rows     []mmtest.VNCRow
		fail     map[string]string
		commands []string
		logged   string   // the log message
		vms      []string // the VMs in it
		wantErr  []string // the start of each line of the error
		is       error    // the error that it wraps
	}{
		"start on two VMs": {
			args: []string{"start", "exp", recording, "web", "db"}, commands: []string{"vnc play web" + playFile, "vnc play db" + playFile},
			logged: "vm replay started", vms: []string{"web", "db"},
		},
		"start on a VM named two times": {
			args: []string{"start", "exp", recording, "web", "web"}, commands: []string{"vnc play web" + playFile},
			logged: "vm replay started", vms: []string{"web"},
		},
		"start goes on after a VM that replays": {
			args: []string{"start", "exp", recording, "web", "nope", "db"}, rows: []mmtest.VNCRow{webReplay},
			commands: []string{"vnc play db" + playFile}, logged: "vm replay started", vms: []string{"db"},
			wantErr: []string{"unable to replay on the web VM: ", "unable to replay on the nope VM: "}, is: mm.ErrPlaybackExists,
		},
		"start of a file outside the recordings": {
			args: []string{"start", "exp", "notes.kb", "web"}, wantErr: []string{"unable to replay on the web VM: "},
			is: experiment.ErrInvalidFilePath,
		},
		"start of a file that is not there": {
			args: []string{"start", "exp", "recordings/none.kb", "web"}, wantErr: []string{"unable to replay on the web VM: "},
			is: experiment.ErrFileNotFound,
		},
		"start in a stopped experiment": {
			args: []string{"start", "stopped", recording, "web"}, wantErr: []string{"unable to replay on the web VM: "},
			is: vm.ErrExperimentNotRunning,
		},
		"pause": {
			args: []string{"pause", "exp", "web", "db"}, rows: []mmtest.VNCRow{webReplay, dbReplay}, commands: []string{"vnc pause web"},
			logged: "vm replay paused", vms: []string{"web"},
		},
		"resume": {
			args: []string{"resume", "exp", "web", "db"}, rows: []mmtest.VNCRow{webReplay, dbReplay}, commands: []string{"vnc continue db"},
			logged: "vm replay resumed", vms: []string{"db"},
		},
		"stop": {
			args: []string{"stop", "exp", "web", "db"}, rows: []mmtest.VNCRow{webReplay, dbReplay},
			commands: []string{"vnc stop web", "vnc stop db"}, logged: "vm replay stopped", vms: []string{"web", "db"},
		},
		"stop goes on after a VM that fails": {
			args: []string{"stop", "exp", "web", "db"}, rows: []mmtest.VNCRow{webReplay, dbReplay},
			fail: map[string]string{"vnc stop web": "boom"}, commands: []string{"vnc stop web", "vnc stop db"},
			logged: "vm replay stopped", vms: []string{"db"}, wantErr: []string{"unable to stop the replay on the web VM: "},
		},
		"pause none": {
			args: []string{"pause", "exp", "web"}, wantErr: []string{"unable to pause the replay on the web VM: "}, is: mm.ErrNoPlayback,
		},
		"resume none": {
			args: []string{"resume", "exp", "db"}, wantErr: []string{"unable to resume the replay on the db VM: "}, is: mm.ErrNoPlayback,
		},
		"start with no VM":  {args: []string{"start", "exp", recording}, wantErr: []string{"requires at least 3 arg(s), only received 2"}},
		"pause with no VM":  {args: []string{"pause", "exp"}, wantErr: []string{"requires at least 2 arg(s), only received 1"}},
		"resume with no VM": {args: []string{"resume", "exp"}, wantErr: []string{"requires at least 2 arg(s), only received 1"}},
		"stop with no VM":   {args: []string{"stop", "exp"}, wantErr: []string{"requires at least 2 arg(s), only received 1"}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &mmtest.VNC{Files: []string{"exp/files/" + recording, "exp/files/notes.kb"}, Fail: tt.fail}
			fake.SetRows(tt.rows...)

			received := vmRecordUse(t, fake)
			logs := plogtest.Capture(t)

			output, err := vmCmdOutput(append([]string{"replay"}, tt.args...)...)
			if output != "" {
				t.Errorf("phenix vm replay %q = %q, want no output", tt.args, output)
			}

			if (err != nil) != (len(tt.wantErr) > 0) || !errorIsOrNil(err, tt.is) {
				t.Errorf("phenix vm replay %q error = %v, want %v with %q", tt.args, err, tt.is, tt.wantErr)
			}

			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains("\n"+err.Error(), "\n"+want) {
					t.Errorf("phenix vm replay %q error = %v, want a line that starts with %q", tt.args, err, want)
				}
			}

			if diff := cmp.Diff(tt.commands, vmRecordChanges(received())); diff != "" {
				t.Errorf("phenix vm replay %q minimega commands mismatch (-want +got):\n%s", tt.args, diff)
			}

			changes := logs.Records(t, func(r map[string]any) bool {
				msg, _ := r["msg"].(string)

				return strings.HasPrefix(msg, "vm replay ")
			})
			vms := make([]string, 0, len(changes))

			for _, record := range changes {
				if record["msg"] != tt.logged || record["exp"] != "exp" {
					t.Errorf("phenix vm replay %q logged %v, want %q", tt.args, record, tt.logged)
				}

				name, _ := record["vm"].(string)
				vms = append(vms, name)
			}

			if diff := cmp.Diff(tt.vms, vms, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("phenix vm replay %q logged VMs mismatch (-want +got):\n%s", tt.args, diff)
			}
		})
	}
}
