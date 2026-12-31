package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/api/experiment"
	"phenix/api/vm"
	"phenix/util/common"
	"phenix/util/file"
	"phenix/util/freshness"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
	bt "phenix/web/broker/brokertypes"
	"phenix/web/rbac"
)

const (
	expRecordingsPath = "/api/v1/experiments/test-experiment/recordings"
	vmRecordingsPath  = "/api/v1/experiments/test-experiment/vms/test-vm/recordings"
	vmPlaybackPath    = "/api/v1/experiments/test-experiment/vms/test-vm/playback"

	recordingsDir  = "test-experiment/files/recordings/" // in minimega's files directory
	recordingMkdir = "mesh send compute1 shell mkdir -p /phenix/images/test-experiment/files/recordings"
	recordingStart = "2024-01-01T00:00:00Z" // the start time of a running experiment
)

// recordingGuests are the os_type values of the VMs that each route must treat the same.
func recordingGuests() []string { return []string{"linux", "windows"} }

// guestNode is the topology node of the VM name with the guest system osType.
func guestNode(name, osType string) map[string]any {
	node := vncNode(name)
	node["hardware"] = map[string]any{"vcpus": 1, "memory": 256, "os_type": osType}

	return node
}

// recordingFake is a minimega that can pause recordings, runs test-vm on compute1, and lists rows.
func recordingFake(rows ...mmtest.VNCRow) *mmtest.VNC {
	fake := &mmtest.VNC{
		Version: mmtest.VersionWithRecordingPause, Namespace: "test-experiment",
		VMs: []mmtest.VNCVM{{Name: "test-vm", Host: "compute1", State: "RUNNING"}},
	}
	fake.SetRows(rows...)

	return fake
}

// recordingRow is the row of the vnc listing for test-vm, with the file name in the recordings folder.
func recordingRow(typ, state, name string) mmtest.VNCRow {
	return mmtest.VNCRow{
		Host: "compute1", Name: "test-vm", Type: typ, Time: state, File: common.PhenixBase + "/images/" + recordingsDir + name,
	}
}

// useVNC makes the real mm.Minimega talk to fake until the test ends, and returns the commands received since. As in
// phenix ui after its startup check, minimega has answered the version command.
func useVNC(t *testing.T, fake *mmtest.VNC) func() []mmtest.Command {
	t.Helper()

	original := mm.DefaultMM
	mm.DefaultMM = new(mm.Minimega) //nolint:reassign // the real one, against the fake minimega

	t.Cleanup(func() {
		mm.DefaultMM = original //nolint:reassign // restore the default

		experiment.InvalidateFiles("test-experiment")
	})

	useMinimegaVersion(t, fake.Version)
	experiment.InvalidateFiles("test-experiment")

	return mmtest.Use(t, fake.Handle)
}

// vncReads are the commands that only ask minimega something.
var vncReads = regexp.MustCompile(`^(version|args|vm info|vnc|host|file list .*|mesh send all file list .*)$`)

// vncChanges are the bases of the commands in cmds that change something.
func vncChanges(cmds []mmtest.Command) []string {
	changes := []string{}

	for _, base := range mmtest.Bases(cmds) {
		if !vncReads.MatchString(base) {
			changes = append(changes, base)
		}
	}

	return changes
}

// vmEvent is a broadcast about a VM, with its policy as "<resource> <verb> <name>".
type vmEvent struct{ Type, Name, Action, Policy, Body string }

// consoleEvent is the event of typ and action for test-vm, which each user who may open its console gets.
func consoleEvent(typ, action, body string) vmEvent {
	return vmEvent{
		Type: typ, Name: "test-experiment/test-vm", Action: action, Policy: "vms/vnc get test-experiment/test-vm", Body: body,
	}
}

// recordVMEvents records the VM broadcasts sent for the rest of the test.
func recordVMEvents(t *testing.T) func() []vmEvent {
	t.Helper()

	var (
		mu     sync.Mutex
		events = []vmEvent{}
	)

	original := vmBroadcast
	t.Cleanup(func() { vmBroadcast = original })

	vmBroadcast = func(policy *bt.RequestPolicy, resource *bt.Resource, body json.RawMessage) {
		mu.Lock()
		defer mu.Unlock()

		events = append(events, vmEvent{
			Type: resource.Type, Name: resource.Name, Action: resource.Action,
			Policy: policy.Resource + " " + policy.Verb + " " + policy.ResourceName, Body: string(body),
		})
	}

	return func() []vmEvent {
		mu.Lock()
		defer mu.Unlock()

		return slices.Clone(events)
	}
}

// useRecordingLimit sets ui.recordings.max-size until the test ends.
func useRecordingLimit(t *testing.T, mib int64) {
	t.Helper()

	original := o.recordingMaxSize
	o.recordingMaxSize = mib

	t.Cleanup(func() { o.recordingMaxSize = original })
}

// A start answers 201 with the paths of the files, limits the screen recording to ui.recordings.max-size, tells the
// console users, and is audited. It does the same for a Linux and a Windows guest.
//
//nolint:paralleltest // replaces the store, minimega and the server options
func TestStartVMRecording(t *testing.T) {
	const (
		screen   = `recordings/test-vm-\d{8}-\d{6}\.fb`
		keyboard = `recordings/test-vm-\d{8}-\d{6}\.kb`
	)

	for name, tt := range map[string]struct {
		body  string
		types []string
		paths string // matches the paths of the answer, joined with a space
	}{
		"no body":        {body: "", types: []string{"screen", "keyboard"}, paths: screen + " " + keyboard},
		"an empty body":  {body: `{}`, types: []string{"screen", "keyboard"}, paths: screen + " " + keyboard},
		"no types":       {body: `{"types":[]}`, types: []string{"screen", "keyboard"}, paths: screen + " " + keyboard},
		"the screen":     {body: `{"types":["screen"]}`, types: []string{"screen"}, paths: screen},
		"the keyboard":   {body: `{"types":["keyboard"]}`, types: []string{"keyboard"}, paths: keyboard},
		"both reordered": {body: `{"types":["keyboard","screen"]}`, types: []string{"screen", "keyboard"}, paths: screen + " " + keyboard},
	} {
		for _, osType := range recordingGuests() {
			t.Run(name+" on "+osType, func(t *testing.T) {
				useTestStore(t, testExperiment(t, recordingStart, guestNode("test-vm", osType)))
				useRecordingLimit(t, 64)

				received := useVNC(t, recordingFake())
				events, audits := recordVMEvents(t), captureAudit(t)
				server := serveAs(t, "alice", testRole("vms/recordings", "create", "test-experiment/test-vm")).URL

				resp := do(t, http.MethodPost, server+vmRecordingsPath, tt.body)
				if resp.StatusCode != http.StatusCreated {
					t.Fatalf("POST recordings %s = %d, want %d: %s", tt.body, resp.StatusCode, http.StatusCreated, readBody(t, resp))
				}

				wantDocumentedBody(t, http.MethodPost, vmRecordingsPath, resp)

				var got struct {
					Paths []string `json:"paths"`
				}
				if err := json.Unmarshal([]byte(readBody(t, resp)), &got); err != nil {
					t.Fatalf("decoding POST recordings: %v", err)
				}

				if joined := strings.Join(got.Paths, " "); !regexp.MustCompile("^" + tt.paths + "$").MatchString(joined) {
					t.Fatalf("POST recordings %s paths = %q, want a match of %q", tt.body, joined, tt.paths)
				}

				commands := []string{recordingMkdir}

				for i, typ := range tt.types {
					command := "vnc record kb test-vm test-experiment/files/" + got.Paths[i]
					if typ == "screen" {
						command = "vnc record fb test-vm test-experiment/files/" + got.Paths[i] + " maxsize=64M"
					}

					commands = append(commands, command)
				}

				if diff := cmp.Diff(commands, vncChanges(received())); diff != "" {
					t.Errorf("POST recordings %s sent commands mismatch (-want +got):\n%s", tt.body, diff)
				}

				body, _ := json.Marshal(map[string]any{"types": tt.types})
				if diff := cmp.Diff([]vmEvent{consoleEvent("experiment/vm/recording", "start", string(body))}, events()); diff != "" {
					t.Errorf("POST recordings %s events mismatch (-want +got):\n%s", tt.body, diff)
				}

				wantAudit(t, audits(), "recording-start", "success", map[string]any{
					"user.name": "alice", "phenix.experiment.name": "test-experiment", "phenix.vm.name": "test-vm",
					"phenix.recording.types": tt.types, "event.category": "host",
				})
			})
		}
	}
}

// A change of the recordings answers 204, sends its commands and its event, and is audited, for a Linux and a Windows
// guest. A recording that is already in the asked state gets no command and no event.
//
//nolint:paralleltest // replaces the store and minimega
func TestChangeVMRecording(t *testing.T) {
	const (
		pause, resume = `{"paused":true}`, `{"paused":false}`
		both          = `{"types":["screen","keyboard"]}`
	)

	var (
		screen   = recordingRow("record fb", "5s", "a.fb")
		keyboard = recordingRow("record kb", "5s", "a.kb")
		pausedFB = recordingRow("record fb", "PAUSED", "a.fb")
		pausedKB = recordingRow("record kb", "PAUSED", "a.kb")
		full     = recordingRow("record fb", "FULL", "a.fb")
		all      = []string{"screen", "keyboard"}
	)

	for name, tt := range map[string]struct {
		rows                []mmtest.VNCRow
		method, query, body string
		commands            []string
		action, event       string // the audited action, and the body of the event, "" for no event
		types               []string
	}{
		"pause both": {
			rows: []mmtest.VNCRow{screen, keyboard}, method: http.MethodPatch, body: pause,
			commands: []string{"vnc pause fb test-vm", "vnc pause kb test-vm"}, action: "pause", event: both, types: all,
		},
		"pause the keyboard": {
			rows: []mmtest.VNCRow{screen, keyboard}, method: http.MethodPatch, query: "?type=keyboard", body: pause,
			commands: []string{"vnc pause kb test-vm"}, action: "pause", event: `{"types":["keyboard"]}`, types: all[1:],
		},
		"pause the one that runs": {
			rows: []mmtest.VNCRow{screen, pausedKB}, method: http.MethodPatch, body: pause,
			commands: []string{"vnc pause fb test-vm"}, action: "pause", event: `{"types":["screen"]}`, types: all,
		},
		"pause again": {
			rows: []mmtest.VNCRow{pausedFB, pausedKB}, method: http.MethodPatch, body: pause, action: "pause", types: all,
		},
		"resume both": {
			rows: []mmtest.VNCRow{pausedFB, pausedKB}, method: http.MethodPatch, body: resume,
			commands: []string{"vnc continue fb test-vm", "vnc continue kb test-vm"}, action: "resume", event: both, types: all,
		},
		"resume again": {
			rows: []mmtest.VNCRow{screen}, method: http.MethodPatch, query: "?type=screen", body: resume, action: "resume",
			types: all[:1],
		},
		"stop both": {
			rows: []mmtest.VNCRow{full, pausedKB}, method: http.MethodDelete,
			commands: []string{"vnc stop fb test-vm", "vnc stop kb test-vm"}, action: "stop", event: both, types: all,
		},
		"stop the screen": {
			rows: []mmtest.VNCRow{screen, keyboard}, method: http.MethodDelete, query: "?type=screen",
			commands: []string{"vnc stop fb test-vm"}, action: "stop", event: `{"types":["screen"]}`, types: all[:1],
		},
	} {
		for _, osType := range recordingGuests() {
			t.Run(name+" on "+osType, func(t *testing.T) {
				useTestStore(t, testExperiment(t, recordingStart, guestNode("test-vm", osType)))

				received := useVNC(t, recordingFake(tt.rows...))
				events, audits := recordVMEvents(t), captureAudit(t)
				server := serveAs(t, "alice", combinedRole(
					testRole("vms/recordings", "update", "test-experiment/test-vm"),
					testRole("vms/recordings", "delete", "test-experiment/test-vm"),
				)).URL

				resp := do(t, tt.method, server+vmRecordingsPath+tt.query, tt.body)
				if resp.StatusCode != http.StatusNoContent {
					t.Fatalf("%s recordings%s = %d, want %d: %s",
						tt.method, tt.query, resp.StatusCode, http.StatusNoContent, readBody(t, resp))
				}

				if diff := cmp.Diff(tt.commands, vncChanges(received()), cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("%s recordings%s sent commands mismatch (-want +got):\n%s", tt.method, tt.query, diff)
				}

				var want []vmEvent
				if tt.event != "" {
					want = []vmEvent{consoleEvent("experiment/vm/recording", tt.action, tt.event)}
				}

				if diff := cmp.Diff(want, events(), cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("%s recordings%s events mismatch (-want +got):\n%s", tt.method, tt.query, diff)
				}

				wantAudit(t, audits(), "recording-"+tt.action, "success", map[string]any{
					"user.name": "alice", "phenix.vm.name": "test-vm", "phenix.recording.types": tt.types,
				})
			})
		}
	}
}

// A replay starts, pauses, resumes and stops with 204, its command, its event, which does not name the file, and its
// audit record, for a Linux and a Windows guest. A replay that is already in the asked state gets no command and event.
//
//nolint:paralleltest // replaces the store and minimega
func TestVMPlayback(t *testing.T) {
	var (
		playing = recordingRow("playback kb", "5s remaining", "a.kb")
		paused  = recordingRow("playback kb", "PAUSED", "a.kb")
	)

	for name, tt := range map[string]struct {
		rows         []mmtest.VNCRow
		method, body string
		commands     []string
		action       string
		file         any // the audited file
	}{
		"start": {
			method: http.MethodPost, body: `{"path":"recordings/a.kb"}`, action: "start", file: "recordings/a.kb",
			commands: []string{"vnc play test-vm file:" + recordingsDir + "a.kb"},
		},
		"pause": {
			rows: []mmtest.VNCRow{playing}, method: http.MethodPatch, body: `{"paused":true}`, action: "pause",
			commands: []string{"vnc pause test-vm"},
		},
		"pause again": {rows: []mmtest.VNCRow{paused}, method: http.MethodPatch, body: `{"paused":true}`, action: "pause"},
		"resume": {
			rows: []mmtest.VNCRow{paused}, method: http.MethodPatch, body: `{"paused":false}`, action: "resume",
			commands: []string{"vnc continue test-vm"},
		},
		"resume again": {rows: []mmtest.VNCRow{playing}, method: http.MethodPatch, body: `{"paused":false}`, action: "resume"},
		"stop": {
			rows: []mmtest.VNCRow{paused}, method: http.MethodDelete, action: "stop", commands: []string{"vnc stop test-vm"},
		},
	} {
		for _, osType := range recordingGuests() {
			t.Run(name+" on "+osType, func(t *testing.T) {
				useTestStore(t, testExperiment(t, recordingStart, guestNode("test-vm", osType)))

				fake := recordingFake(tt.rows...)
				fake.Version = mmtest.VersionWithCaptures // a replay needs no newer minimega
				fake.Files = []string{recordingsDir + "a.kb"}

				received := useVNC(t, fake)
				events, audits := recordVMEvents(t), captureAudit(t)
				server := serveAs(t, "alice", combinedRole(
					testRole("vms/playback", "*", "test-experiment/test-vm"), testRole("experiments/files", "get", "test-experiment"),
				)).URL

				resp := do(t, tt.method, server+vmPlaybackPath, tt.body)
				if resp.StatusCode != http.StatusNoContent {
					t.Fatalf("%s playback %s = %d, want %d: %s",
						tt.method, tt.body, resp.StatusCode, http.StatusNoContent, readBody(t, resp))
				}

				if diff := cmp.Diff(tt.commands, vncChanges(received()), cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("%s playback %s sent commands mismatch (-want +got):\n%s", tt.method, tt.body, diff)
				}

				var want []vmEvent
				if len(tt.commands) > 0 {
					want = []vmEvent{consoleEvent("experiment/vm/playback", tt.action, "")}
				}

				if diff := cmp.Diff(want, events(), cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("%s playback %s events mismatch (-want +got):\n%s", tt.method, tt.body, diff)
				}

				wantAudit(t, audits(), "replay-"+tt.action, "success", map[string]any{
					"user.name": "alice", "phenix.vm.name": "test-vm", "file.path": tt.file, "phenix.recording.types": nil,
				})
			})
		}
	}
}

// recordingRefusal is a request that a recording or replay route refuses.
type recordingRefusal struct {
	method, path, body string
	stopped            bool              // the experiment does not run
	change             func(*mmtest.VNC) // changes the fake, which runs test-vm and lists a.kb
	late               map[string]string // the error after a command that starts with the key and that minimega does
	want               int
	message            string // a part of the error message
	// event is an event that the failed action still sends
	event *vmEvent
	// changes are the commands that the failed action sends, none for a refused one
	changes []string
}

// recordingRefusals are the refused requests of the recordings routes that change something, by name.
func recordingRefusals() map[string]recordingRefusal {
	const (
		post, patch, del = http.MethodPost, http.MethodPatch, http.MethodDelete
		pause            = `{"paused":true}`
		other            = "/api/v1/experiments/other-experiment/vms/test-vm/recordings"
		missing          = "/api/v1/experiments/test-experiment/vms/missing-vm/recordings"
	)

	var (
		old  = func(f *mmtest.VNC) { f.Version = mmtest.VersionWithoutCaptures }
		rows = func(rows ...mmtest.VNCRow) func(*mmtest.VNC) { return func(f *mmtest.VNC) { f.SetRows(rows...) } }
		runs = rows(recordingRow("record fb", "5s", "b.fb"))
		fail = func(command, msg string) func(*mmtest.VNC) {
			return func(f *mmtest.VNC) {
				runs(f)
				f.Fail = map[string]string{command: msg}
			}
		}
		stopped = consoleEvent("experiment/vm/recording", "stop", `{"types":["screen"]}`)
	)

	return map[string]recordingRefusal{
		"start with an unknown type": {
			method: post, body: `{"types":["screen","fb"]}`, want: http.StatusBadRequest, message: `"fb"`,
		},
		"start with an unknown field": {
			method: post, body: `{"type":"screen"}`, want: http.StatusBadRequest, message: "invalid request body: ",
		},
		"start with a malformed body": {
			method: post, body: `{"types":`, want: http.StatusBadRequest, message: "invalid request body: ",
		},
		"start with two bodies": {
			method: post, body: `{"types":["screen"]}{}`, want: http.StatusBadRequest, message: "invalid request body: ",
		},
		"start with a body over 4 KiB": {
			method: post, body: `{"types":["` + strings.Repeat("a", 4<<10) + `"]}`, want: http.StatusBadRequest,
			message: "too large",
		},
		"start in an unknown experiment": {method: post, path: other, want: http.StatusNotFound, message: "other-experiment"},
		"start on an unknown VM":         {method: post, path: missing, want: http.StatusNotFound, message: "missing-vm"},
		"start in a stopped experiment":  {method: post, stopped: true, want: http.StatusConflict, message: "is not running"},
		"start on a paused VM": {
			method: post, change: func(f *mmtest.VNC) { f.VMs[0].State = "PAUSED" }, want: http.StatusConflict,
			message: "test-vm",
		},
		"start on a VM with no screen": {
			method: post, change: func(f *mmtest.VNC) { f.VMs = nil }, want: http.StatusConflict, message: "no VNC screen",
		},
		"start of a recording that runs": {
			method: post, change: runs, want: http.StatusConflict, message: "screen recording of VM test-vm",
		},
		"start with an old minimega": {
			method: post, change: func(f *mmtest.VNC) { f.Version = mmtest.VersionWithoutCaptures },
			want: http.StatusNotImplemented, message: "requires minimega 3.4.0 or later; the head node runs 3.3.0",
		},
		"start that minimega fails": {
			method: post, body: `{"types":["screen"]}`, want: http.StatusInternalServerError, message: "disk full",
			change:  func(f *mmtest.VNC) { f.Fail = map[string]string{"vnc record": "disk full"} },
			changes: []string{recordingMkdir, "vnc record fb"},
		},

		"pause without paused": {method: patch, body: `{}`, change: runs, want: http.StatusBadRequest, message: "paused is required"},
		"pause with paused null": {
			method: patch, body: `{"paused":null}`, change: runs, want: http.StatusBadRequest, message: "paused is required",
		},
		"pause without a body": {method: patch, change: runs, want: http.StatusBadRequest, message: "invalid request body: "},
		"pause with an unknown field": {
			method: patch, body: `{"paused":true,"type":"screen"}`, change: runs, want: http.StatusBadRequest,
			message: "invalid request body: ",
		},
		"pause of an unknown type": {
			method: patch, path: vmRecordingsPath + "?type=fb", body: pause, change: runs, want: http.StatusBadRequest,
			message: `"fb"`,
		},
		"pause in an unknown experiment": {
			method: patch, path: other, body: pause, want: http.StatusNotFound, message: "other-experiment",
		},
		"pause on an unknown VM": {method: patch, path: missing, body: pause, want: http.StatusNotFound, message: "missing-vm"},
		"pause of no recording":  {method: patch, body: pause, want: http.StatusNotFound, message: "no recording"},
		"pause of a full recording": {
			method: patch, body: pause, change: rows(recordingRow("record fb", "FULL", "b.fb")), want: http.StatusNotFound,
			message: "no recording",
		},
		"pause in a stopped experiment": {
			method: patch, body: pause, stopped: true, want: http.StatusConflict, message: "is not running",
		},
		"pause with an old minimega": {
			method: patch, body: pause, change: old, want: http.StatusNotImplemented,
			message: "requires minimega 3.6.0 or later; the head node runs 3.3.0",
		},
		"pause that minimega fails": {
			method: patch, body: pause, change: fail("vnc pause", "boom"), want: http.StatusInternalServerError, message: "boom",
			changes: []string{"vnc pause fb"},
		},

		"stop of an unknown type": {
			method: del, path: vmRecordingsPath + "?type=fb", change: runs, want: http.StatusBadRequest, message: `"fb"`,
		},
		"stop of an empty type": {
			method: del, path: vmRecordingsPath + "?type=", change: runs, want: http.StatusBadRequest,
			message: "screen, keyboard",
		},
		"stop in an unknown experiment": {method: del, path: other, want: http.StatusNotFound, message: "other-experiment"},
		"stop on an unknown VM":         {method: del, path: missing, want: http.StatusNotFound, message: "missing-vm"},
		"stop of no recording":          {method: del, want: http.StatusNotFound, message: "no recording"},
		"stop of the type that does not record": {
			method: del, path: vmRecordingsPath + "?type=keyboard", change: runs, want: http.StatusNotFound,
			message: "no recording",
		},
		"stop in a stopped experiment": {method: del, stopped: true, want: http.StatusConflict, message: "is not running"},
		"stop that minimega fails": {
			method: del, change: fail("vnc stop", "boom"), want: http.StatusInternalServerError, message: "boom",
			changes: []string{"vnc stop fb"},
		},
		"stop that minimega fails for the keyboard": {
			method: del, want: http.StatusInternalServerError, message: "boom",
			change: func(f *mmtest.VNC) {
				f.SetRows(recordingRow("record fb", "5s", "b.fb"), recordingRow("record kb", "5s", "b.kb"))
				f.Fail = map[string]string{"vnc stop kb": "boom"}
			},
			event: &stopped, changes: []string{"vnc stop fb", "vnc stop kb"},
		},
		"stop that minimega fails after it ends the recording": {
			method: del, change: runs, late: map[string]string{"vnc stop fb": "no space left on device"},
			want: http.StatusInternalServerError, message: "no space left on device",
			event: &stopped, changes: []string{"vnc stop fb"},
		},
		"stop of a recording that another request stopped": {
			method: del, change: runs, late: map[string]string{"vnc stop fb": "fb recording test-vm not found"},
			want: http.StatusNotFound, message: "no recording", changes: []string{"vnc stop fb"},
		},
	}
}

// playbackRefusals are the refused requests of the playback routes, by name.
func playbackRefusals() map[string]recordingRefusal {
	const (
		post, patch, del = http.MethodPost, http.MethodPatch, http.MethodDelete
		play, pause      = `{"path":"recordings/a.kb"}`, `{"paused":true}`
		other            = "/api/v1/experiments/other-experiment/vms/test-vm/playback"
		missing          = "/api/v1/experiments/test-experiment/vms/missing-vm/playback"
	)

	var (
		rows  = func(rows ...mmtest.VNCRow) func(*mmtest.VNC) { return func(f *mmtest.VNC) { f.SetRows(rows...) } }
		plays = rows(recordingRow("playback kb", "5s remaining", "b.kb"))
		fail  = func(command string) func(*mmtest.VNC) {
			return func(f *mmtest.VNC) {
				if command != "vnc play" {
					plays(f)
				}

				f.Fail = map[string]string{command: "boom"}
			}
		}
	)

	return map[string]recordingRefusal{
		"replay without a body": {method: post, want: http.StatusBadRequest, message: "invalid request body: "},
		"replay with an unknown field": {
			method: post, body: `{"path":"recordings/a.kb","vm":"x"}`, want: http.StatusBadRequest,
			message: "invalid request body: ",
		},
		"replay without a path": {method: post, body: `{}`, want: http.StatusBadRequest, message: "no recording path given"},
		"replay of a file outside recordings": {
			method: post, body: `{"path":"a.kb"}`, want: http.StatusBadRequest, message: "is not a file in recordings/",
		},
		"replay of a path that is not clean": {
			method: post, body: `{"path":"recordings/../a.kb"}`, want: http.StatusBadRequest,
			message: "is not a file in recordings/",
		},
		"replay of a screen recording": {
			method: post, body: `{"path":"recordings/a.fb"}`, want: http.StatusBadRequest,
			message: "not a keyboard recording: recordings/a.fb",
		},
		"replay of a file with the name of a paste": {
			method: post, body: `{"path":"recordings/mm_vnc_a.kb"}`, want: http.StatusBadRequest,
			message: "the name prefix mm_vnc_ is reserved for console pastes",
		},
		"replay of a recording that runs": {
			method: post, body: play, change: rows(recordingRow("record kb", "5s", "a.kb")), want: http.StatusBadRequest,
			message: "recordings/a.kb",
		},
		"replay in an unknown experiment": {
			method: post, path: other, body: play, want: http.StatusNotFound, message: "other-experiment",
		},
		"replay on an unknown VM": {method: post, path: missing, body: play, want: http.StatusNotFound, message: "missing-vm"},
		"replay of an unknown file": {
			method: post, body: `{"path":"recordings/b.kb"}`, want: http.StatusNotFound, message: "recordings/b.kb",
		},
		"replay in a stopped experiment": {
			method: post, body: play, stopped: true, want: http.StatusConflict, message: "is not running",
		},
		"replay on a paused VM": {
			method: post, body: play, change: func(f *mmtest.VNC) { f.VMs[0].State = "PAUSED" }, want: http.StatusConflict,
			message: "test-vm",
		},
		"replay on a VM with no screen": {
			method: post, body: play, change: func(f *mmtest.VNC) { f.VMs = nil }, want: http.StatusConflict,
			message: "no VNC screen",
		},
		"replay while one runs": {method: post, body: play, change: plays, want: http.StatusConflict, message: "already runs"},
		"replay with an old minimega": {
			method: post, body: play, change: func(f *mmtest.VNC) { f.Version = mmtest.VersionWithoutCaptures },
			want: http.StatusNotImplemented, message: "requires minimega 3.4.0 or later; the head node runs 3.3.0",
		},
		"replay that minimega fails": {
			method: post, body: play, change: fail("vnc play"), want: http.StatusInternalServerError, message: "boom",
			changes: []string{"vnc play"},
		},

		"pause the replay without paused": {
			method: patch, body: `{}`, change: plays, want: http.StatusBadRequest, message: "paused is required",
		},
		"pause the replay with an unknown field": {
			method: patch, body: `{"paused":true,"path":"x"}`, change: plays, want: http.StatusBadRequest,
			message: "invalid request body: ",
		},
		"pause the replay in an unknown experiment": {
			method: patch, path: other, body: pause, want: http.StatusNotFound, message: "other-experiment",
		},
		"pause the replay on an unknown VM": {
			method: patch, path: missing, body: pause, want: http.StatusNotFound, message: "missing-vm",
		},
		"pause no replay": {method: patch, body: pause, want: http.StatusNotFound, message: "no replay"},
		"pause the replay in a stopped experiment": {
			method: patch, body: pause, stopped: true, want: http.StatusConflict, message: "is not running",
		},
		"pause the replay that minimega fails": {
			method: patch, body: pause, change: fail("vnc pause"), want: http.StatusInternalServerError, message: "boom",
			changes: []string{"vnc pause"},
		},

		"stop the replay in an unknown experiment": {
			method: del, path: other, want: http.StatusNotFound, message: "other-experiment",
		},
		"stop the replay on an unknown VM": {method: del, path: missing, want: http.StatusNotFound, message: "missing-vm"},
		"stop no replay":                   {method: del, want: http.StatusNotFound, message: "no replay"},
		"stop the replay in a stopped experiment": {
			method: del, stopped: true, want: http.StatusConflict, message: "is not running",
		},
		"stop the replay that minimega fails": {
			method: del, change: fail("vnc stop"), want: http.StatusInternalServerError, message: "boom",
			changes: []string{"vnc stop"},
		},
	}
}

// Each refused request gets the status that openapi.yml documents for the reason, changes nothing in minimega, and
// sends no event. A change that minimega fails answers 500, with an event for the recordings that did change.
//
//nolint:paralleltest // replaces the store and minimega
func TestRecordingRoutesRefuse(t *testing.T) {
	for route, cases := range map[string]map[string]recordingRefusal{
		vmRecordingsPath: recordingRefusals(), vmPlaybackPath: playbackRefusals(),
	} {
		for name, tt := range cases {
			t.Run(name, func(t *testing.T) {
				if tt.path == "" {
					tt.path = route
				}

				checkRecordingRefusal(t, tt)
			})
		}
	}
}

// checkRecordingRefusal makes tt's request as an admin and checks its answer, commands and events.
func checkRecordingRefusal(t *testing.T, tt recordingRefusal) {
	t.Helper()

	started := recordingStart
	if tt.stopped {
		started = ""
	}

	useTestStore(t, testExperiment(t, started, vncNode("test-vm")))

	fake := recordingFake()
	fake.Files = []string{recordingsDir + "a.kb", recordingsDir + "a.fb", recordingsDir + "mm_vnc_a.kb"}

	if tt.change != nil {
		tt.change(fake)
	}

	useVNC(t, fake)

	received := mmtest.Use(t, func(cmd mmtest.Command) []*minicli.Response {
		answer := fake.Handle(cmd)

		for prefix, msg := range tt.late {
			if strings.HasPrefix(cmd.Base, prefix) {
				return []*minicli.Response{mmtest.Error("compute1", msg)}
			}
		}

		return answer
	})
	events := recordVMEvents(t)
	server := serveAs(t, "alice", adminRole()).URL

	resp := do(t, tt.method, server+tt.path, tt.body)
	if resp.StatusCode != tt.want {
		t.Fatalf("%s %s %s = %d, want %d: %s", tt.method, tt.path, tt.body, resp.StatusCode, tt.want, readBody(t, resp))
	}

	wantDocumentedBody(t, tt.method, tt.path, resp)

	if spec := loadOpenAPI(t); !spec.documents(tt.method, tt.path, tt.want) {
		t.Errorf("openapi.yml documents %d for %s %s = false, want true", tt.want, tt.method, tt.path)
	}

	got := errorMessage(t, resp.StatusCode, readBody(t, resp))
	if !strings.Contains(got, tt.message) {
		t.Errorf("%s %s %s message = %q, want one with %q", tt.method, tt.path, tt.body, got, tt.message)
	}

	changes := vncChanges(received())
	if !slices.EqualFunc(changes, tt.changes, strings.HasPrefix) {
		t.Errorf("%s %s %s sent %q, want the commands %q", tt.method, tt.path, tt.body, changes, tt.changes)
	}

	var want []vmEvent
	if tt.event != nil {
		want = []vmEvent{*tt.event}
	}

	if diff := cmp.Diff(want, events(), cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("%s %s %s events mismatch (-want +got):\n%s", tt.method, tt.path, tt.body, diff)
	}
}

// Each changing route refuses a role with every other permission of recordings and replays, with 403, one audited
// refusal, and no command to minimega, also when the body is malformed. A replay needs both of its permissions.
//
//nolint:paralleltest // replaces the store and minimega
func TestRecordingRoutesNeedPermission(t *testing.T) {
	const name = "test-experiment/test-vm"

	permissions := map[string]rbac.Role{
		"list recordings":   testRole("vms/recordings", "list", name),
		"create recordings": testRole("vms/recordings", "create", name),
		"update recordings": testRole("vms/recordings", "update", name),
		"delete recordings": testRole("vms/recordings", "delete", name),
		"create playback":   testRole("vms/playback", "create", name),
		"update playback":   testRole("vms/playback", "update", name),
		"delete playback":   testRole("vms/playback", "delete", name),
		"get files":         testRole("experiments/files", "get", "test-experiment"),
		"list files":        testRole("experiments/files", "list", "test-experiment"),
		"open the console":  testRole("vms/vnc", "get", name),
	}

	// without is a role with every permission but the one named missing
	without := func(missing string) rbac.Role {
		var others []rbac.Role

		for permission, role := range permissions {
			if permission != missing {
				others = append(others, role)
			}
		}

		return combinedRole(others...)
	}

	for route, tt := range map[string]struct {
		method, path, body string
		missing            string
		action             string
	}{
		"start":                       {http.MethodPost, vmRecordingsPath, `{}`, "create recordings", "recording-start"},
		"start, malformed":            {http.MethodPost, vmRecordingsPath, `{`, "create recordings", "recording-start"},
		"pause, malformed":            {http.MethodPatch, vmRecordingsPath, `{`, "update recordings", "recording-pause"},
		"stop, bad type":              {http.MethodDelete, vmRecordingsPath + "?type=fb", "", "delete recordings", "recording-stop"},
		"replay, malformed":           {http.MethodPost, vmPlaybackPath, `{`, "create playback", "replay-start"},
		"pause the replay, malformed": {http.MethodPatch, vmPlaybackPath, `{`, "update playback", "replay-pause"},
		"pause":                       {http.MethodPatch, vmRecordingsPath, `{"paused":true}`, "update recordings", "recording-pause"},
		"resume":                      {http.MethodPatch, vmRecordingsPath, `{"paused":false}`, "update recordings", "recording-pause"},
		"stop":                        {http.MethodDelete, vmRecordingsPath, "", "delete recordings", "recording-stop"},
		"replay":                      {http.MethodPost, vmPlaybackPath, `{"path":"recordings/a.kb"}`, "create playback", "replay-start"},
		"replay, no files":            {http.MethodPost, vmPlaybackPath, `{"path":"recordings/a.kb"}`, "get files", "replay-start"},
		"pause the replay":            {http.MethodPatch, vmPlaybackPath, `{"paused":true}`, "update playback", "replay-pause"},
		"resume the replay":           {http.MethodPatch, vmPlaybackPath, `{"paused":false}`, "update playback", "replay-pause"},
		"stop the replay":             {http.MethodDelete, vmPlaybackPath, "", "delete playback", "replay-stop"},
	} {
		t.Run(route, func(t *testing.T) {
			useTestStore(t, testExperiment(t, recordingStart, vncNode("test-vm")))

			fake := recordingFake(recordingRow("record fb", "5s", "b.fb"), recordingRow("playback kb", "PAUSED", "a.kb"))
			fake.Files = []string{recordingsDir + "a.kb"}

			received, audits := useVNC(t, fake), captureAudit(t)
			server := serveAs(t, "alice", without(tt.missing)).URL

			resp := do(t, tt.method, server+tt.path, tt.body)
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s %s without %s = %d, want %d: %s",
					tt.method, tt.path, tt.missing, resp.StatusCode, http.StatusForbidden, readBody(t, resp))
			}

			denied := map[string]any{"event.reason": "forbidden", "user.name": "alice", "phenix.vm.name": "test-vm"}
			if got := countAudit(audits(), tt.action, "failure", denied); got != 1 || len(audits()) != 1 {
				t.Errorf("%s %s without %s has %d audited refusals of %s in %v, want 1 alone",
					tt.method, tt.path, tt.missing, got, tt.action, audits())
			}

			if cmds := mmtest.Bases(received()); len(cmds) != 0 {
				t.Errorf("%s %s without %s sent %q, want nothing", tt.method, tt.path, tt.missing, cmds)
			}
		})
	}
}

// Each change of a replay needs its own permission, also when the route checked that of another one before the body.
func TestVMReplayActionsPermissions(t *testing.T) {
	t.Parallel()

	const name = "test-experiment/test-vm"

	verbs := map[string]string{"pause": "update", "resume": "update", "stop": "delete"}
	got := make(map[string]string, len(vmReplayActions))

	for key, a := range vmReplayActions {
		for _, verb := range []string{"list", "get", "create", "update", "delete"} {
			if a.allowed(testRole("vms/playback", verb, name), name) {
				got[key] += verb
			}

			if a.allowed(testRole("vms/playback", verb, "test-experiment/other-vm"), name) {
				t.Errorf("replay action %s is allowed with vms/playback %s on another VM, want it refused", key, verb)
			}
		}
	}

	if diff := cmp.Diff(verbs, got); diff != "" {
		t.Errorf("vms/playback verbs that allow each replay action mismatch (-want +got):\n%s", diff)
	}
}

// A failed start of both recordings answers 500 whatever the stop of the first one says, and its event names the
// recording that can still run. A start that was undone in full sends no event.
//
//nolint:paralleltest // replaces the store and minimega
func TestRecordingEvents(t *testing.T) {
	screen := consoleEvent("experiment/vm/recording", "start", `{"types":["screen"]}`)
	undone := []string{recordingMkdir, "vnc record fb", "vnc record kb", "vnc stop fb"}

	for name, tt := range map[string]recordingRefusal{
		"the stop fails": {
			change: func(f *mmtest.VNC) { f.Fail = map[string]string{"vnc record kb": "disk full", "vnc stop fb": "boom"} },
			event:  &screen, message: "disk full", changes: undone,
		},
		"the stop finds no recording": {
			change: func(f *mmtest.VNC) {
				f.Fail = map[string]string{"vnc record kb": "disk full", "vnc stop fb": "fb recording test-vm not found"}
			},
			event: &screen, message: "disk full", changes: undone,
		},
		"the stop finds no VM": {
			change: func(f *mmtest.VNC) {
				f.Fail = map[string]string{"vnc record kb": "disk full", "vnc stop fb": "vm not found: test-vm"}
			},
			event: &screen, message: "disk full", changes: undone,
		},
		"the start is undone": {
			change:  func(f *mmtest.VNC) { f.Fail = map[string]string{"vnc record kb": "disk full"} },
			message: "disk full", changes: append(slices.Clone(undone), "file delete"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			tt.method, tt.path, tt.want = http.MethodPost, vmRecordingsPath, http.StatusInternalServerError

			checkRecordingRefusal(t, tt)
		})
	}
}

// recordingRows are the VM, the path and the state of each recording, and the VM of each replay, that the body of a
// list route holds, with what phenix can do and the size limit.
type recordingRows struct {
	Recordings, Playbacks []string
	Available, Pause      bool
	MaxSizeMiB            int64
}

// decodeRecordingRows reads the answer of a list route, which must send [] and not null for an empty list.
func decodeRecordingRows(t *testing.T, resp *http.Response) recordingRows {
	t.Helper()

	var (
		list struct {
			vm.RecordingList

			Support    mm.RecordingSupport `json:"support"`
			MaxSizeMiB int64               `json:"maxSizeMiB"`
		}
		raw  = readBody(t, resp)
		rows = recordingRows{Recordings: []string{}, Playbacks: []string{}}
	)

	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		t.Fatalf("recordings body %q does not decode: %v", raw, err)
	}

	if list.Recordings == nil || list.Playbacks == nil {
		t.Errorf("recordings body = %s, want [] and not null for an empty list", raw)
	}

	for _, r := range list.Recordings {
		rows.Recordings = append(rows.Recordings, r.VM+" "+r.Path+" "+r.State)
	}

	for _, p := range list.Playbacks {
		rows.Playbacks = append(rows.Playbacks, p.VM)
	}

	rows.Available, rows.Pause = list.Support.Available, list.Support.Pause
	rows.MaxSizeMiB = list.MaxSizeMiB

	return rows
}

// The recordings of an experiment leave out the VMs whose recordings the role may not list, and keep a file that names
// no VM. A stopped experiment lists its files, and phenix does not ask minimega for its recordings.
//
//nolint:paralleltest // replaces the store, minimega and the server options
func TestGetExperimentRecordings(t *testing.T) {
	const webFB, dbKB = "test-vm-20260929-153012.fb", "db-20260929-160000.kb"

	var (
		files  = testRole("experiments/files", "list", "test-experiment")
		one    = combinedRole(files, testRole("vms/recordings", "list", "test-experiment/test-vm"))
		every  = combinedRole(files, testRole("vms/recordings", "list", "test-experiment/*"))
		listed = []string{recordingsDir + webFB, recordingsDir + dbKB, recordingsDir + "demo.kb", "test-experiment/files/a.log"}
		rows   = []mmtest.VNCRow{
			recordingRow("record fb", "5s", webFB),
			recordingRow("playback kb", "PAUSED", "demo.kb"),
			{Host: "head", Name: "db", Type: "playback kb", Time: "5s remaining", File: "/tmp/x.kb"},
		}
	)

	for name, tt := range map[string]struct {
		role    rbac.Role
		exp     string // "" for test-experiment
		stopped bool
		files   []string
		fail    map[string]string
		want    int
		rows    recordingRows
	}{
		"every VM": {
			role: every, files: listed, want: http.StatusOK,
			rows: recordingRows{
				Recordings: []string{
					" recordings/demo.kb stopped", "db recordings/" + dbKB + " stopped",
					"test-vm recordings/" + webFB + " recording",
				},
				Playbacks: []string{"db", "test-vm"}, Available: true, Pause: true, MaxSizeMiB: 512,
			},
		},
		"one VM": {
			role: one, files: listed, want: http.StatusOK,
			rows: recordingRows{
				Recordings: []string{" recordings/demo.kb stopped", "test-vm recordings/" + webFB + " recording"},
				Playbacks:  []string{"test-vm"}, Available: true, Pause: true, MaxSizeMiB: 512,
			},
		},
		"no VM": {
			role: files, files: listed[:2], want: http.StatusOK,
			rows: recordingRows{Recordings: []string{}, Playbacks: []string{}, Available: true, Pause: true, MaxSizeMiB: 512},
		},
		"a stopped experiment": {
			role: every, stopped: true, files: listed, want: http.StatusOK,
			rows: recordingRows{
				Recordings: []string{
					" recordings/demo.kb stopped", "db recordings/" + dbKB + " stopped", "test-vm recordings/" + webFB + " stopped",
				},
				Playbacks: []string{}, Available: true, Pause: true, MaxSizeMiB: 512,
			},
		},
		"without experiments/files list": {
			role: testRole("vms/recordings", "list", "test-experiment/*"), files: listed, want: http.StatusForbidden,
		},
		"an unknown experiment":  {role: adminRole(), exp: "other-experiment", want: http.StatusNotFound},
		"a failed vnc":           {role: every, files: listed, fail: map[string]string{"vnc": "mesh down"}, want: http.StatusBadGateway},
		"a failed files listing": {role: every, fail: map[string]string{"file list": "no dir"}, want: http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			started, path := recordingStart, expRecordingsPath
			if tt.stopped {
				started = ""
			}

			if tt.exp != "" {
				path = "/api/v1/experiments/" + tt.exp + "/recordings"
			}

			useTestStore(t, testExperiment(t, started, vncNode("test-vm"), vncNode("db")))
			useRecordingLimit(t, 512)

			fake := recordingFake(rows...)
			fake.Files, fake.Fail = tt.files, tt.fail
			received := useVNC(t, fake)
			server := serveAs(t, "alice", tt.role).URL

			resp := do(t, http.MethodGet, server+path, "")
			if resp.StatusCode != tt.want {
				t.Fatalf("GET %s = %d, want %d: %s", path, resp.StatusCode, tt.want, readBody(t, resp))
			}

			wantDocumentedBody(t, http.MethodGet, path, resp)

			if tt.want != http.StatusOK {
				return
			}

			if resp.Header.Get(freshness.HeaderObservedAt) == "" {
				t.Errorf("GET %s has no %s header, want one", path, freshness.HeaderObservedAt)
			}

			if diff := cmp.Diff(tt.rows, decodeRecordingRows(t, resp)); diff != "" {
				t.Errorf("GET %s mismatch (-want +got):\n%s", path, diff)
			}

			if asked := slices.Contains(mmtest.Bases(received()), "vnc"); asked == tt.stopped {
				t.Errorf("GET %s asked minimega for its recordings = %t, want %t", path, asked, !tt.stopped)
			}
		})
	}
}

// The recordings of a VM are only what minimega lists for it, and nothing is asked for a stopped experiment.
//
//nolint:paralleltest // replaces the store, minimega and the server options
func TestGetVMRecordings(t *testing.T) {
	const (
		other   = "/api/v1/experiments/other-experiment/vms/test-vm/recordings"
		missing = "/api/v1/experiments/test-experiment/vms/missing-vm/recordings"
	)

	allowed := testRole("vms/recordings", "list", "test-experiment/test-vm")

	for name, tt := range map[string]struct {
		role    rbac.Role
		path    string // "" for the recordings of test-vm
		stopped bool
		version string // "" for a minimega that can pause
		fail    map[string]string
		want    int
		rows    recordingRows
	}{
		"a running experiment": {
			role: allowed, want: http.StatusOK,
			rows: recordingRows{
				Recordings: []string{"test-vm recordings/b.fb full"}, Playbacks: []string{"test-vm"},
				Available: true, Pause: true, MaxSizeMiB: 512,
			},
		},
		"minimega 3.4.0": {
			role: allowed, version: mmtest.VersionWithCaptures, want: http.StatusOK,
			rows: recordingRows{
				Recordings: []string{"test-vm recordings/b.fb full"}, Playbacks: []string{"test-vm"},
				Available: true, Pause: true, MaxSizeMiB: 512,
			},
		},
		"a stopped experiment": {
			role: allowed, stopped: true, want: http.StatusOK,
			rows: recordingRows{Recordings: []string{}, Playbacks: []string{}, Available: true, Pause: true, MaxSizeMiB: 512},
		},
		"without list": {
			role: combinedRole(
				testRole("vms/recordings", "create", "test-experiment/test-vm"),
				testRole("vms/recordings", "list", "test-experiment/db"), testRole("experiments/files", "list", "test-experiment"),
			),
			want: http.StatusForbidden,
		},
		"an unknown experiment": {role: adminRole(), path: other, want: http.StatusNotFound},
		"an unknown VM":         {role: adminRole(), path: missing, want: http.StatusNotFound},
		"a failed vnc":          {role: allowed, fail: map[string]string{"vnc": "mesh down"}, want: http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			started, path := recordingStart, vmRecordingsPath
			if tt.stopped {
				started = ""
			}

			if tt.path != "" {
				path = tt.path
			}

			useTestStore(t, testExperiment(t, started, vncNode("test-vm"), vncNode("db")))
			useRecordingLimit(t, 512)

			fake := recordingFake(
				recordingRow("record fb", "FULL", "b.fb"), recordingRow("playback kb", "PAUSED", "a.kb"),
				mmtest.VNCRow{Host: "head", Name: "db", Type: "record kb", Time: "5s", File: "/tmp/x.kb"},
			)
			fake.Files, fake.Fail = []string{recordingsDir + "old.fb"}, tt.fail

			if tt.version != "" {
				fake.Version = tt.version
			}

			received := useVNC(t, fake)
			server := serveAs(t, "alice", tt.role).URL

			resp := do(t, http.MethodGet, server+path, "")
			if resp.StatusCode != tt.want {
				t.Fatalf("GET %s = %d, want %d: %s", path, resp.StatusCode, tt.want, readBody(t, resp))
			}

			wantDocumentedBody(t, http.MethodGet, path, resp)

			if tt.want == http.StatusOK {
				if diff := cmp.Diff(tt.rows, decodeRecordingRows(t, resp)); diff != "" {
					t.Errorf("GET %s mismatch (-want +got):\n%s", path, diff)
				}
			}

			if tt.stopped && len(received()) != 0 {
				t.Errorf("GET %s of a stopped experiment sent %q, want nothing", path, mmtest.Bases(received()))
			}
		})
	}
}

// Without a limit, each list route sends maxSizeMiB as 0 and does not leave it out.
//
//nolint:paralleltest // replaces the store, minimega and the server options
func TestGetRecordingsWithoutLimit(t *testing.T) {
	for name, path := range map[string]string{"an experiment": expRecordingsPath, "a VM": vmRecordingsPath} {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, testExperiment(t, recordingStart, vncNode("test-vm")))
			useRecordingLimit(t, 0)
			useVNC(t, recordingFake())

			resp := do(t, http.MethodGet, serveAs(t, "alice", adminRole()).URL+path, "")
			raw := readBody(t, resp)

			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s = %d, want %d: %s", path, resp.StatusCode, http.StatusOK, raw)
			}

			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(raw), &body); err != nil {
				t.Fatalf("recordings body %q does not decode: %v", raw, err)
			}

			if got, ok := body["maxSizeMiB"]; !ok || string(got) != "0" {
				t.Errorf("GET %s maxSizeMiB = %q (sent: %t), want 0: %s", path, got, ok, raw)
			}
		})
	}
}

func TestRecordingStatus(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		err  error
		want int
	}{
		{vm.ErrInvalidRecordingType, http.StatusBadRequest},
		{experiment.ErrInvalidFilePath, http.StatusBadRequest},
		{experiment.ErrRecordingWriting, http.StatusBadRequest},
		{mm.ErrNoRecording, http.StatusNotFound},
		{mm.ErrNoPlayback, http.StatusNotFound},
		{experiment.ErrFileNotFound, http.StatusNotFound},
		{mm.ErrVMNotFound, http.StatusNotFound},
		{mm.ErrRecordingExists, http.StatusConflict},
		{mm.ErrPlaybackExists, http.StatusConflict},
		{vm.ErrNoScreen, http.StatusConflict},
		{vm.ErrVMNotRunning, http.StatusConflict},
		{vm.ErrExperimentNotRunning, http.StatusConflict},
		{mm.ErrRecordingUnsupported, http.StatusNotImplemented},
		{mm.ErrRecordingPauseUnsupported, http.StatusNotImplemented},
		{vm.ErrInvalidRecordingName, http.StatusBadRequest},
		{vm.ErrNotScreenRecording, http.StatusBadRequest},
		{vm.ErrNoRecordingFiles, http.StatusBadRequest},
		{errUploadBody, http.StatusBadRequest},
		{errUploadPart, http.StatusBadRequest},
		{file.ErrExists, http.StatusConflict},
		{file.ErrTooLarge, http.StatusRequestEntityTooLarge},
		{errors.New("boom"), http.StatusInternalServerError},

		// a failed start is no 404 for the error of the stop that it sent
		{recordingStartError{errors.Join(errBoom, mm.ErrNoRecording)}, http.StatusInternalServerError},
		{recordingStartError{errors.Join(errBoom, mm.ErrVMNotFound)}, http.StatusInternalServerError},
		{recordingStartError{errBoom}, http.StatusInternalServerError},
		{recordingStartError{mm.ErrRecordingExists}, http.StatusConflict},
		{recordingStartError{mm.ErrRecordingUnsupported}, http.StatusNotImplemented},
		{recordingStartError{vm.ErrNoScreen}, http.StatusConflict},
	} {
		if got := recordingStatus(fmt.Errorf("recording: %w", tt.err)); got != tt.want {
			t.Errorf("recordingStatus(%v) = %d, want %d", tt.err, got, tt.want)
		}
	}
}
