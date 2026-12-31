package vm_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/api/experiment"
	"phenix/api/vm"
	"phenix/util/common"
	"phenix/util/mm"
	"phenix/util/mm/mmcli"
	"phenix/util/mm/mmtest"
	"phenix/util/plog/plogtest"
)

const (
	recordingDir  = testExp + "/files/recordings/"
	recordingBase = "web-20260929-153012"

	// recordingListing is the listing of the files that a start checks, on the mesh.
	recordingListing = "mesh send all file list /" + recordingDir
)

// recordingNow is the time of each start: 2026-09-29 15:30:12 UTC.
func recordingNow() time.Time {
	return time.Date(2026, 9, 29, 9, 30, 12, 0, time.FixedZone("MDT", -6*60*60))
}

// guests are the os_type values of the nodes that each command must treat the same.
func guests() []string { return []string{"linux", "windows"} }

// guestNode is the topology node of the VM web with the guest system osType.
func guestNode(osType string) map[string]any {
	node := vmNode("web")
	node["hardware"].(map[string]any)["os_type"] = osType //nolint:forcetypeassert // vmNode makes it

	return node
}

// vncFake is a minimega that can pause recordings and runs the VM web on compute1.
func vncFake() *mmtest.VNC {
	return &mmtest.VNC{
		Version: mmtest.VersionWithRecordingPause, Namespace: testExp,
		VMs: []mmtest.VNCVM{{Name: "web", Host: "compute1", State: "RUNNING"}},
	}
}

// vncRow is the row of the vnc listing for the VM web, with the file name in the recordings folder of testExp.
func vncRow(typ, state, name string) mmtest.VNCRow {
	return mmtest.VNCRow{
		Host: "compute1", Name: "web", Type: typ, Time: state, File: common.PhenixBase + "/images/" + recordingDir + name,
	}
}

// useVNC makes the real mm.Minimega talk to fake until the test ends, and returns the commands that it receives.
func useVNC(t *testing.T, fake *mmtest.VNC) func() []mmtest.Command {
	t.Helper()

	return useVNCHandler(t, fake.Handle)
}

// useVNCHandler is useVNC with a handler, such as one around that of a fake.
func useVNCHandler(t *testing.T, handle mmtest.Handler) func() []mmtest.Command {
	t.Helper()

	forget := func() {
		mm.ForgetCluster()
		experiment.InvalidateFiles(testExp)
	}

	original := mm.DefaultMM
	mm.DefaultMM = new(mm.Minimega) //nolint:reassign // the test's minimega

	forget()
	t.Cleanup(func() {
		mm.DefaultMM = original //nolint:reassign // restore minimega

		forget()
	})

	return mmtest.Use(t, handle)
}

// thenFail is the handler of fake for a minimega that does a command that starts with a key of late, and then answers it
// with the error of that key.
func thenFail(fake *mmtest.VNC, late map[string]string) mmtest.Handler {
	return func(cmd mmtest.Command) []*minicli.Response {
		answer := fake.Handle(cmd)

		for prefix, msg := range late {
			if strings.HasPrefix(cmd.Base, prefix) {
				return []*minicli.Response{mmtest.Error("compute1", msg)}
			}
		}

		return answer
	}
}

// listRecordingFiles lists the files of testExp, from the listing that phenix keeps or from minimega.
func listRecordingFiles(t *testing.T) {
	t.Helper()

	if _, _, err := experiment.FilesObserved(t.Context(), testExp, ""); err != nil {
		t.Fatalf("listing the files of %s: %v", testExp, err)
	}
}

// vncReads are the commands that only ask minimega something.
var vncReads = regexp.MustCompile(`^(version|vm info|vnc|host|file list .*|mesh send all file list .*)$`)

// vncChanges are the bases of the commands in cmds that change something, nil for none.
func vncChanges(cmds []mmtest.Command) []string {
	var changes []string

	for _, base := range mmtest.Bases(cmds) {
		if !vncReads.MatchString(base) {
			changes = append(changes, base)
		}
	}

	return changes
}

const (
	recordMkdir    = "mesh send compute1 shell mkdir -p /phenix/images/test-experiment/files/recordings"
	recordScreen   = "vnc record fb web " + recordingDir + recordingBase + ".fb"
	recordKeyboard = "vnc record kb web " + recordingDir + recordingBase + ".kb"
)

// A start makes the folder one time on the host of the VM, then starts the screen and the keyboard recording under one
// name, with the size limit on the screen. It does the same for a Linux and a Windows guest.
//
//nolint:paralleltest // replaces the store and minimega
func TestStartRecording(t *testing.T) {
	both := []string{vm.RecordingTypeScreen, vm.RecordingTypeKeyboard}
	screenPath, keyboardPath := "recordings/"+recordingBase+".fb", "recordings/"+recordingBase+".kb"

	for name, tt := range map[string]struct {
		types    []string
		version  string // minimega's version answer, "" for one that can limit a recording
		maxSize  int64
		want     vm.StartedRecordings
		commands []string
	}{
		"both without a type": {
			maxSize: 10240, want: vm.StartedRecordings{Types: both, Paths: []string{screenPath, keyboardPath}},
			commands: []string{recordMkdir, recordScreen + " maxsize=10240M", recordKeyboard},
		},
		"both in any order, once": {
			types: []string{"keyboard", "screen", "keyboard"},
			want:  vm.StartedRecordings{Types: both, Paths: []string{screenPath, keyboardPath}},

			commands: []string{recordMkdir, recordScreen, recordKeyboard},
		},
		"screen": {
			types: []string{"screen"}, maxSize: 64,
			want:     vm.StartedRecordings{Types: both[:1], Paths: []string{screenPath}},
			commands: []string{recordMkdir, recordScreen + " maxsize=64M"},
		},
		"keyboard": {
			types: []string{"keyboard"}, maxSize: 64,
			want:     vm.StartedRecordings{Types: both[1:], Paths: []string{keyboardPath}},
			commands: []string{recordMkdir, recordKeyboard},
		},
		"minimega 3.4.0 has the limit": {
			version: mmtest.VersionWithCaptures, maxSize: 10240,
			want:     vm.StartedRecordings{Types: both, Paths: []string{screenPath, keyboardPath}},
			commands: []string{recordMkdir, recordScreen + " maxsize=10240M", recordKeyboard},
		},
	} {
		for _, osType := range guests() {
			t.Run(name+" on "+osType, func(t *testing.T) {
				useExperiment(t, startTime, guestNode(osType))

				fake := vncFake()
				if tt.version != "" {
					fake.Version = tt.version
				}

				received := useVNC(t, fake)

				got, err := vm.StartRecording(
					t.Context(), testExp, "web", tt.types, recordingNow(), vm.RecordingOptions{MaxSizeMiB: tt.maxSize},
				)
				if err != nil {
					t.Fatalf("StartRecording(%q) error = %v", tt.types, err)
				}

				if diff := cmp.Diff(tt.want, got); diff != "" {
					t.Errorf("StartRecording(%q) mismatch (-want +got):\n%s", tt.types, diff)
				}

				if diff := cmp.Diff(tt.commands, vncChanges(received())); diff != "" {
					t.Errorf("StartRecording(%q) sent commands mismatch (-want +got):\n%s", tt.types, diff)
				}
			})
		}
	}
}

// A start that phenix refuses changes nothing in minimega.
//
//nolint:paralleltest // replaces the store and minimega
func TestStartRecordingRefuses(t *testing.T) {
	for name, tt := range map[string]struct {
		exp, vm string // "" for testExp and web
		stopped bool
		types   []string
		change  func(*mmtest.VNC)
		want    error
		not     error // an error that the error must not wrap
		message string
	}{
		"an unknown type": {
			types: []string{"screen", "fb"}, want: vm.ErrInvalidRecordingType, message: `"fb"`,
		},
		"an unknown experiment": {exp: "missing", want: errAny, message: "missing"},
		"an unknown VM":         {vm: "db", want: mm.ErrVMNotFound, message: "db"},
		"a stopped experiment":  {stopped: true, want: vm.ErrExperimentNotRunning},
		"minimega 3.3.0": {
			change: func(f *mmtest.VNC) { f.Version = mmtest.VersionWithoutCaptures }, want: mm.ErrRecordingUnsupported,
			message: "the head node runs 3.3.0",
		},
		"minimega 3.3.0 without the VM": {
			change: func(f *mmtest.VNC) { f.Version, f.VMs = mmtest.VersionWithoutCaptures, nil },
			want:   mm.ErrRecordingUnsupported,
		},
		"no KVM VM": {
			change: func(f *mmtest.VNC) { f.VMs = nil }, want: vm.ErrNoScreen, not: mm.ErrVMNotFound, message: "web",
		},
		"a failed vm info": {
			change: func(f *mmtest.VNC) { f.Fail = map[string]string{"vm info": "boom"} }, want: errAny, not: vm.ErrNoScreen,
			message: "boom",
		},
		"a paused VM": {
			change: func(f *mmtest.VNC) { f.VMs[0].State = "PAUSED" }, want: vm.ErrVMNotRunning, message: "web",
		},
		"a kind that records": {
			change: func(f *mmtest.VNC) { f.SetRows(vncRow("record kb", "5s", "a.kb")) },
			want:   mm.ErrRecordingExists, message: "keyboard recording of VM web",
		},
		"a kind that is paused": {
			types: []string{"screen"}, change: func(f *mmtest.VNC) { f.SetRows(vncRow("record fb", "PAUSED", "a.fb")) },
			want: mm.ErrRecordingExists, message: "screen recording of VM web",
		},
		"a full screen and a keyboard that records": {
			change: func(f *mmtest.VNC) {
				f.SetRows(vncRow("record fb", "FULL", "a.fb"), vncRow("record kb", "5s", "a.kb"))
			},
			want: mm.ErrRecordingExists, message: "keyboard recording of VM web",
		},
		"a failed listing of the recordings": {
			change: func(f *mmtest.VNC) { f.Fail = map[string]string{"vnc": "mesh down"} }, want: errAny, message: "mesh down",
		},
		"a node that cannot list its files": {
			change: func(f *mmtest.VNC) { f.Fail = map[string]string{recordingListing: "no such node"} }, want: errAny,
			message: "checking for a recording file: ",
		},
	} {
		t.Run(name, func(t *testing.T) {
			started := startTime
			if tt.stopped {
				started = ""
			}

			useExperiment(t, started, vmNode("web"))

			fake := vncFake()
			if tt.change != nil {
				tt.change(fake)
			}

			received := useVNC(t, fake)
			expName, vmName := testExp, "web"

			if tt.exp != "" {
				expName = tt.exp
			}

			if tt.vm != "" {
				vmName = tt.vm
			}

			got, err := vm.StartRecording(t.Context(), expName, vmName, tt.types, recordingNow(), vm.RecordingOptions{})
			if !errMatches(err, tt.want) || !strings.Contains(err.Error(), tt.message) {
				t.Errorf("StartRecording(%s, %s, %q) error = %v, want %v with %q", expName, vmName, tt.types, err, tt.want, tt.message)
			}

			if tt.not != nil && errors.Is(err, tt.not) {
				t.Errorf("StartRecording(%s, %s, %q) error = %v wraps %v", expName, vmName, tt.types, err, tt.not)
			}

			if diff := cmp.Diff(vm.StartedRecordings{}, got); diff != "" {
				t.Errorf("StartRecording(%s, %s, %q) mismatch (-want +got):\n%s", expName, vmName, tt.types, diff)
			}

			if changes := vncChanges(received()); len(changes) > 0 {
				t.Errorf("StartRecording(%s, %s, %q) sent %q, want no change", expName, vmName, tt.types, changes)
			}
		})
	}
}

// A start removes the full and the ended recordings of its VM and its types from minimega's list first, and no other
// one.
//
//nolint:paralleltest // replaces the store and minimega
func TestStartRecordingClearsOldEntries(t *testing.T) {
	for name, tt := range map[string]struct {
		types    []string
		commands []string
	}{
		"both": {commands: []string{"vnc stop fb web", "vnc stop kb web", recordMkdir, recordScreen, recordKeyboard}},
		"the other one stays": {
			types: []string{"screen"}, commands: []string{"vnc stop fb web", recordMkdir, recordScreen},
		},
	} {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, startTime, vmNode("web"))

			fake := vncFake()
			fake.SetRows(
				vncRow("record fb", "FULL", "a.fb"), vncRow("record kb", "ENDED", "a.kb"),
				mmtest.VNCRow{Host: "head", Name: "db", Type: "record fb", Time: "5s", File: "/db.fb"},
			)

			received := useVNC(t, fake)

			if _, err := vm.StartRecording(
				t.Context(), testExp, "web", tt.types, recordingNow(), vm.RecordingOptions{},
			); err != nil {
				t.Fatalf("StartRecording(%q) error = %v", tt.types, err)
			}

			if diff := cmp.Diff(tt.commands, vncChanges(received())); diff != "" {
				t.Errorf("StartRecording(%q) sent commands mismatch (-want +got):\n%s", tt.types, diff)
			}
		})
	}

	t.Run("a failed stop starts nothing", func(t *testing.T) {
		useExperiment(t, startTime, vmNode("web"))

		fake := vncFake()
		fake.Fail = map[string]string{"vnc stop kb web": "boom"}
		fake.SetRows(vncRow("record kb", "ENDED", "a.kb"))

		received := useVNC(t, fake)

		_, err := vm.StartRecording(t.Context(), testExp, "web", nil, recordingNow(), vm.RecordingOptions{})
		if err == nil || !strings.HasPrefix(err.Error(), "recording the keyboard of VM web: ") {
			t.Errorf("StartRecording() error = %v, want one of the keyboard recording", err)
		}

		if diff := cmp.Diff([]string{"vnc stop kb web"}, vncChanges(received())); diff != "" {
			t.Errorf("StartRecording() sent commands mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("a stop that fails but removes the entry", func(t *testing.T) {
		useExperiment(t, startTime, vmNode("web"))

		fake := vncFake()
		fake.SetRows(vncRow("record fb", "ENDED", "a.fb"), vncRow("record kb", "FULL", "a.kb"))

		logs := plogtest.Capture(t)
		received := useVNCHandler(t, thenFail(fake, map[string]string{"vnc stop fb web": "no space left on device"}))

		if _, err := vm.StartRecording(t.Context(), testExp, "web", nil, recordingNow(), vm.RecordingOptions{}); err != nil {
			t.Errorf("StartRecording() error = %v, want nil", err)
		}

		want := []string{"vnc stop fb web", "vnc stop kb web", recordMkdir, recordScreen, recordKeyboard}
		if diff := cmp.Diff(want, vncChanges(received())); diff != "" {
			t.Errorf("StartRecording() sent commands mismatch (-want +got):\n%s", diff)
		}

		warnings := logs.Records(t, func(r map[string]any) bool {
			msg, _ := r["err"].(string)

			return r["level"] == "WARN" && r["type"] == "screen" && strings.Contains(msg, "no space left on device")
		})
		if len(warnings) != 1 {
			t.Errorf("StartRecording() logged %v, want one warning with the error of the stop", logs)
		}
	})
}

// Two starts at the same moment on a VM with a full recording start one recording. The other start does not stop it.
//
//nolint:paralleltest // replaces the store and minimega
func TestStartRecordingTwice(t *testing.T) {
	useExperiment(t, startTime, vmNode("web"))

	fake := vncFake()
	fake.SetRows(vncRow("record fb", "FULL", "a.fb"))

	var (
		listings atomic.Int32
		both     = make(chan struct{})
	)

	received := useVNCHandler(t, func(cmd mmtest.Command) []*minicli.Response {
		answer := fake.Handle(cmd)

		// give the other start the time to list the same recordings
		if cmd.Base == "vnc" {
			if listings.Add(1) == 2 {
				close(both)
			}

			select {
			case <-both:
			case <-time.After(200 * time.Millisecond):
			}
		}

		return answer
	})

	var (
		wg   sync.WaitGroup
		errs = make([]error, 2)
	)

	for i := range errs {
		wg.Add(1)

		go func() {
			defer wg.Done()

			_, errs[i] = vm.StartRecording(
				t.Context(), testExp, "web", []string{"screen"}, recordingNow(), vm.RecordingOptions{},
			)
		}()
	}

	wg.Wait()

	if errs[0] != nil {
		errs[0], errs[1] = errs[1], errs[0]
	}

	if errs[0] != nil || !errors.Is(errs[1], mm.ErrRecordingExists) {
		t.Errorf("two starts at the same moment = %v, want one nil and one %v", errs, mm.ErrRecordingExists)
	}

	want := []string{"vnc stop fb web", recordMkdir, recordScreen}
	if diff := cmp.Diff(want, vncChanges(received())); diff != "" {
		t.Errorf("two starts at the same moment sent commands mismatch (-want +got):\n%s", diff)
	}
}

// A start that waits for another one on the VM gives up when its context ends.
//
//nolint:paralleltest // replaces the store and minimega
func TestStartRecordingStopsWaitingWithItsContext(t *testing.T) {
	useExperiment(t, startTime, vmNode("web"))

	var (
		fake    = vncFake()
		infos   atomic.Int32
		listing = make(chan struct{}) // the first start has the VM
		waiting = make(chan struct{}) // the second start is about to wait
		release = make(chan struct{})
	)

	useVNCHandler(t, func(cmd mmtest.Command) []*minicli.Response {
		switch {
		case cmd.Base == "vnc":
			close(listing)
			<-release
		case cmd.Base == "vm info" && infos.Add(1) == 2:
			defer close(waiting)
		}

		return fake.Handle(cmd)
	})

	start := func(ctx context.Context) chan error {
		done := make(chan error, 1)

		go func() {
			_, err := vm.StartRecording(ctx, testExp, "web", nil, recordingNow(), vm.RecordingOptions{})
			done <- err
		}()

		return done
	}

	first := start(t.Context())

	<-listing

	ctx, cancel := context.WithCancel(t.Context())
	second := start(ctx)

	<-waiting
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-second:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("StartRecording() with a context that ends while it waits = %v, want %v", err, context.Canceled)
		}
	case <-time.After(10 * time.Second):
		t.Error("StartRecording() still waits 10 s after its context ended")
	}

	close(release)

	if err := <-first; err != nil {
		t.Errorf("the first StartRecording() error = %v", err)
	}
}

// When the second recording does not start, phenix stops the first one and deletes its file. The error is that of the
// start, also when the delete fails. When the stop fails, both errors come back, and the screen recording if it still
// runs. phenix also stops a recording whose start timed out, because minimega can still start it.
//
//nolint:paralleltest // replaces the store and minimega
func TestStartRecordingIsAllOrNothing(t *testing.T) {
	screenFile, keyboardFile := recordingDir+recordingBase+".fb", recordingDir+recordingBase+".kb"
	undo := []string{recordMkdir, recordScreen, recordKeyboard, "vnc stop fb web"}

	for name, tt := range map[string]struct {
		fail     map[string]string
		late     map[string]string // the errors of thenFail
		want     vm.StartedRecordings
		messages []string // the parts of the error
		without  string   // a text that the error must not hold
		commands []string
		rows     int
		warned   bool // phenix logs the file that stays
	}{
		"the first one fails": {
			fail: map[string]string{"vnc record fb": "no vnc"}, messages: []string{"recording the screen of VM web: ", "no vnc"},
			commands: []string{recordMkdir, recordScreen},
		},
		"the second one fails": {
			fail: map[string]string{"vnc record kb": "disk full"}, messages: []string{"recording the keyboard of VM web: ", "disk full"},
			commands: append(slices.Clone(undo), "file delete "+screenFile),
		},
		"the delete fails": {
			fail:     map[string]string{"vnc record kb": "disk full", "file delete": "busy"},
			messages: []string{"recording the keyboard of VM web: ", "disk full"}, without: "busy",
			commands: append(slices.Clone(undo), "file delete "+screenFile), warned: true,
		},
		"the stop fails": {
			fail: map[string]string{"vnc record kb": "disk full", "vnc stop fb": "timed out"},
			want: vm.StartedRecordings{Types: []string{"screen"}, Paths: []string{"recordings/" + recordingBase + ".fb"}},
			messages: []string{
				"recording the keyboard of VM web: ", "disk full", "stopping the screen recording of VM web: ", "timed out",
			},
			commands: undo, rows: 1,
		},
		"the stop fails but ends the recording": {
			fail: map[string]string{"vnc record kb": "disk full"}, late: map[string]string{"vnc stop fb": "bad write"},
			messages: []string{
				"recording the keyboard of VM web: ", "disk full", "stopping the screen recording of VM web: ", "bad write",
			},
			commands: append(slices.Clone(undo), "file delete "+screenFile),
		},
		"the first one times out": {
			fail:     map[string]string{"vnc record fb": mmcli.ErrTimeout.Error()},
			messages: []string{"recording the screen of VM web: ", mmcli.ErrTimeout.Error()}, without: "not found",
			commands: []string{recordMkdir, recordScreen, "vnc stop fb web"},
		},
		"the folder times out": {
			fail:     map[string]string{recordMkdir: mmcli.ErrTimeout.Error()},
			messages: []string{"recording the screen of VM web: ", mmcli.ErrTimeout.Error()}, without: "stopping",
			commands: []string{recordMkdir},
		},
		"the second one times out": {
			fail:     map[string]string{"vnc record kb": mmcli.ErrTimeout.Error()},
			messages: []string{"recording the keyboard of VM web: ", mmcli.ErrTimeout.Error()}, without: "not found",
			commands: append(slices.Clone(undo), "file delete "+screenFile, "vnc stop kb web"),
		},
		"the second one times out but starts": {
			late:     map[string]string{"vnc record kb": mmcli.ErrTimeout.Error()},
			messages: []string{"recording the keyboard of VM web: ", mmcli.ErrTimeout.Error()}, without: "stopping",
			commands: append(slices.Clone(undo), "file delete "+screenFile, "vnc stop kb web", "file delete "+keyboardFile),
		},
		"the second one times out and cannot be stopped": {
			fail: map[string]string{"vnc stop kb": "boom"}, late: map[string]string{"vnc record kb": mmcli.ErrTimeout.Error()},
			want: vm.StartedRecordings{Types: []string{"keyboard"}, Paths: []string{"recordings/" + recordingBase + ".kb"}},
			messages: []string{
				"recording the keyboard of VM web: ", mmcli.ErrTimeout.Error(), "stopping the keyboard recording of VM web: ", "boom",
			},
			commands: append(slices.Clone(undo), "file delete "+screenFile, "vnc stop kb web"), rows: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, startTime, vmNode("web"))

			fake := vncFake()
			fake.Fail = tt.fail
			logs := plogtest.Capture(t)
			received := useVNCHandler(t, thenFail(fake, tt.late))

			// phenix keeps this listing, which does not have the file, for a few seconds
			listRecordingFiles(t)

			got, err := vm.StartRecording(t.Context(), testExp, "web", nil, recordingNow(), vm.RecordingOptions{})
			if err == nil {
				t.Fatalf("StartRecording() = %v, nil, want an error", got)
			}

			for _, message := range tt.messages {
				if !strings.Contains(err.Error(), message) {
					t.Errorf("StartRecording() error = %v, want one with %q", err, message)
				}
			}

			if tt.without != "" && strings.Contains(err.Error(), tt.without) {
				t.Errorf("StartRecording() error = %v, want none of the delete", err)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("StartRecording() mismatch (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff(tt.commands, vncChanges(received())); diff != "" {
				t.Errorf("StartRecording() sent commands mismatch (-want +got):\n%s", diff)
			}

			if rows := fake.Rows(); len(rows) != tt.rows {
				t.Errorf("minimega lists %v after the start, want %d recordings", rows, tt.rows)
			}

			warnings := logs.Records(t, func(r map[string]any) bool {
				return r["level"] == "WARN" && r["exp"] == testExp && r["vm"] == "web" && r["path"] == "recordings/"+recordingBase+".fb"
			})
			if got := len(warnings) == 1; got != tt.warned {
				t.Errorf("StartRecording() logged %v, want a warning about the file: %t", logs, tt.warned)
			}
		})
	}
}

// A start whose context ends before its first change sends none, and one whose context ends after that change goes on,
// also to undo a start that fails.
//
//nolint:paralleltest // replaces the store and minimega
func TestStartRecordingFinishesOnceStarted(t *testing.T) {
	for name, tt := range map[string]struct {
		cancelAt string // the start of the command at which the context ends
		rows     []mmtest.VNCRow
		fail     map[string]string
		want     []string
		wantErr  error
	}{
		"before the first change": {cancelAt: recordingListing, wantErr: context.Canceled},
		"after the first record":  {cancelAt: recordScreen, want: []string{recordMkdir, recordScreen, recordKeyboard}},
		"after the first stop": {
			cancelAt: "vnc stop fb", rows: []mmtest.VNCRow{vncRow("record fb", "FULL", "a.fb")},
			want: []string{"vnc stop fb web", recordMkdir, recordScreen, recordKeyboard},
		},
		"between two stops": {
			cancelAt: "vnc stop fb", rows: []mmtest.VNCRow{vncRow("record fb", "FULL", "a.fb"), vncRow("record kb", "FULL", "a.kb")},
			want: []string{"vnc stop fb web", "vnc stop kb web", recordMkdir, recordScreen, recordKeyboard},
		},
		"after a failed second record": {
			cancelAt: recordKeyboard, fail: map[string]string{"vnc record kb": "disk full"}, wantErr: errAny,
			want: []string{
				recordMkdir, recordScreen, recordKeyboard, "vnc stop fb web", "file delete " + recordingDir + recordingBase + ".fb",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, startTime, vmNode("web"))

			fake := vncFake()
			fake.Fail = tt.fail
			fake.SetRows(tt.rows...)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			received := useVNCHandler(t, func(cmd mmtest.Command) []*minicli.Response {
				if strings.HasPrefix(cmd.Base, tt.cancelAt) {
					cancel()
				}

				return fake.Handle(cmd)
			})

			_, err := vm.StartRecording(ctx, testExp, "web", nil, recordingNow(), vm.RecordingOptions{})
			if !errMatches(err, tt.wantErr) {
				t.Errorf("StartRecording() error = %v, want %v", err, tt.wantErr)
			}

			if diff := cmp.Diff(tt.want, vncChanges(received())); diff != "" {
				t.Errorf("StartRecording() sent commands mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A recording takes the first name that has no screen and no keyboard file. It never takes a name that phenix cannot
// check, because minimega truncates a file that exists.
//
//nolint:paralleltest // replaces the store and minimega
func TestRecordingNames(t *testing.T) {
	t.Run("only the keyboard file exists", func(t *testing.T) {
		useExperiment(t, startTime, vmNode("web"))

		fake := vncFake()
		fake.Files = []string{recordingDir + recordingBase + ".kb"}
		useVNC(t, fake)

		want := []string{"recordings/" + recordingBase + "_1.fb"}

		got, err := vm.StartRecording(t.Context(), testExp, "web", []string{"screen"}, recordingNow(), vm.RecordingOptions{})
		if err != nil || !slices.Equal(got.Paths, want) {
			t.Errorf("StartRecording(screen) = %q, %v, want %q", got.Paths, err, want)
		}
	})

	t.Run("only the screen file exists", func(t *testing.T) {
		useExperiment(t, startTime, vmNode("web"))

		fake := vncFake()
		fake.Files = []string{recordingDir + recordingBase + ".fb"}
		useVNC(t, fake)

		want := []string{"recordings/" + recordingBase + "_1.kb"}

		got, err := vm.StartRecording(t.Context(), testExp, "web", []string{"keyboard"}, recordingNow(), vm.RecordingOptions{})
		if err != nil || !slices.Equal(got.Paths, want) {
			t.Errorf("StartRecording(keyboard) = %q, %v, want %q", got.Paths, err, want)
		}
	})

	t.Run("the check fails", func(t *testing.T) {
		errCheck := errors.New("mesh down")

		got, err := vm.RecordingBaseOf("web", recordingNow(), func(string) (bool, error) { return false, errCheck })
		if !errors.Is(err, errCheck) || got != "" {
			t.Errorf("recordingBase() = %q, %v, want %v", got, err, errCheck)
		}
	})

	t.Run("every name is taken", func(t *testing.T) {
		var checked []string

		got, err := vm.RecordingBaseOf("web", recordingNow(), func(base string) (bool, error) {
			checked = append(checked, base)

			return true, nil
		})
		if !errors.Is(err, vm.ErrRecordingNamesTaken) || got != "" || !strings.HasSuffix(err.Error(), ": "+recordingBase) {
			t.Errorf("recordingBase() = %q, %v, want %v with the name", got, err, vm.ErrRecordingNamesTaken)
		}

		if len(checked) != 100 || checked[0] != recordingBase || checked[99] != recordingBase+"_99" {
			t.Errorf("recordingBase() checked %q, want %s, then _1 to _99", checked, recordingBase)
		}
	})
}

// recordingChanges are the calls that change the recordings of a VM.
func recordingChanges() map[string]func(context.Context, string, string, []string) ([]string, error) {
	return map[string]func(context.Context, string, string, []string) ([]string, error){
		"stop": vm.StopRecording, "pause": vm.PauseRecording, "resume": vm.ResumeRecording,
	}
}

// Stop, pause and resume send one command for each recording of the types, and none for a recording that is in that
// state. They do the same for a Linux and a Windows guest.
//
//nolint:paralleltest // replaces the store and minimega
func TestChangeRecordings(t *testing.T) {
	var (
		running  = []mmtest.VNCRow{vncRow("record fb", "5s", "a.fb"), vncRow("record kb", "5s", "a.kb")}
		paused   = []mmtest.VNCRow{vncRow("record fb", "PAUSED", "a.fb"), vncRow("record kb", "PAUSED", "a.kb")}
		mixed    = []mmtest.VNCRow{running[0], paused[1]}
		finished = []mmtest.VNCRow{vncRow("record fb", "FULL", "a.fb"), vncRow("record kb", "ENDED", "a.kb")}
		other    = mmtest.VNCRow{Host: "head", Name: "db", Type: "record fb", Time: "5s", File: "/db.fb"}
		both     = []string{"screen", "keyboard"}
	)

	for name, tt := range map[string]struct {
		change   string // a key of recordingChanges
		vm       string // "" for web
		stopped  bool   // the experiment does not run
		types    []string
		version  string // minimega's version answer, "" for one that can pause
		rows     []mmtest.VNCRow
		fail     map[string]string
		want     []string
		commands []string
		wantErr  error
		message  string // a part of the error
	}{
		"stop both": {
			change: "stop", rows: running, want: both, commands: []string{"vnc stop fb web", "vnc stop kb web"},
		},
		"stop the screen": {
			change: "stop", types: both[:1], rows: running, want: both[:1], commands: []string{"vnc stop fb web"},
		},
		"stop the keyboard": {
			change: "stop", types: both[1:], rows: running, want: both[1:], commands: []string{"vnc stop kb web"},
		},
		"stop a paused, a full and an ended one": {
			change: "stop", rows: finished, want: both, commands: []string{"vnc stop fb web", "vnc stop kb web"},
		},
		"stop both of one": {
			change: "stop", rows: running[:1], want: both[:1], commands: []string{"vnc stop fb web"},
		},
		"stop with minimega 3.4.0": {
			change: "stop", version: mmtest.VersionWithCaptures, rows: running[:1], want: both[:1],
			commands: []string{"vnc stop fb web"},
		},
		"pause both":       {change: "pause", rows: running, want: both, commands: []string{"vnc pause fb web", "vnc pause kb web"}},
		"pause the screen": {change: "pause", types: both[:1], rows: running, want: both[:1], commands: []string{"vnc pause fb web"}},
		"pause the other":  {change: "pause", rows: mixed, want: both[:1], commands: []string{"vnc pause fb web"}},
		"pause again":      {change: "pause", rows: paused, want: []string{}},
		"resume both": {
			change: "resume", rows: paused, want: both, commands: []string{"vnc continue fb web", "vnc continue kb web"},
		},
		"resume the keyboard": {
			change: "resume", types: both[1:], rows: paused, want: both[1:], commands: []string{"vnc continue kb web"},
		},
		"resume again": {change: "resume", rows: running, want: []string{}},
		"pause with minimega 3.3.0": {
			change: "pause", version: mmtest.VersionWithoutCaptures, rows: running, wantErr: mm.ErrRecordingPauseUnsupported,
			message: "requires minimega 3.6.0 or later",
		},
		"pause none with minimega 3.3.0": {
			change: "pause", version: mmtest.VersionWithoutCaptures, wantErr: mm.ErrRecordingPauseUnsupported,
		},
		"resume with minimega 3.3.0": {
			change: "resume", version: mmtest.VersionWithoutCaptures, rows: paused, wantErr: mm.ErrRecordingPauseUnsupported,
		},
		"stop none":             {change: "stop", rows: []mmtest.VNCRow{other}, wantErr: mm.ErrNoRecording, message: ": web"},
		"stop the missing type": {change: "stop", types: both[1:], rows: running[:1], wantErr: mm.ErrNoRecording},
		"pause a full one":      {change: "pause", rows: finished, wantErr: mm.ErrNoRecording},
		"resume an ended one":   {change: "resume", rows: finished, wantErr: mm.ErrNoRecording},
		"one of two stops fails": {
			change: "stop", rows: running, fail: map[string]string{"vnc stop fb": "boom"}, want: both[1:],
			commands: []string{"vnc stop fb web", "vnc stop kb web"}, wantErr: errAny,
			message: "stopping the screen recording of VM web: ",
		},
		"both pauses fail": {
			change: "pause", rows: running, fail: map[string]string{"vnc pause": "boom"}, want: []string{},
			commands: []string{"vnc pause fb web", "vnc pause kb web"}, wantErr: errAny,
			message: "pausing the keyboard recording of VM web: ",
		},
		"a failed listing": {
			change: "stop", rows: running, fail: map[string]string{"vnc": "mesh down"}, wantErr: errAny, message: "mesh down",
		},
		"an unknown type":      {change: "stop", types: []string{"kb"}, rows: running, wantErr: vm.ErrInvalidRecordingType},
		"an unknown VM":        {change: "pause", vm: "db", rows: []mmtest.VNCRow{other}, wantErr: mm.ErrVMNotFound},
		"a stopped experiment": {change: "stop", stopped: true, rows: running, wantErr: vm.ErrExperimentNotRunning},
	} {
		for _, osType := range guests() {
			t.Run(name+" on "+osType, func(t *testing.T) {
				started, vmName := startTime, "web"
				if tt.stopped {
					started = ""
				}

				if tt.vm != "" {
					vmName = tt.vm
				}

				useExperiment(t, started, guestNode(osType))

				fake := vncFake()
				fake.Fail = tt.fail
				fake.SetRows(tt.rows...)

				if tt.version != "" {
					fake.Version = tt.version
				}

				received := useVNC(t, fake)

				got, err := recordingChanges()[tt.change](t.Context(), testExp, vmName, tt.types)
				if !errMatches(err, tt.wantErr) || err != nil && !strings.Contains(err.Error(), tt.message) {
					t.Errorf("%s recording %q error = %v, want %v with %q", tt.change, tt.types, err, tt.wantErr, tt.message)
				}

				if diff := cmp.Diff(tt.want, got); diff != "" {
					t.Errorf("%s recording %q mismatch (-want +got):\n%s", tt.change, tt.types, diff)
				}

				if diff := cmp.Diff(tt.commands, vncChanges(received())); diff != "" {
					t.Errorf("%s recording %q sent commands mismatch (-want +got):\n%s", tt.change, tt.types, diff)
				}
			})
		}
	}
}

// A change that minimega makes although it answers an error counts as made, beside the error. phenix reads the list
// again to know this, and does not guess when it cannot.
//
//nolint:paralleltest // replaces the store and minimega
func TestChangeRecordingsReadsAgainAfterAnError(t *testing.T) {
	const failed = "no space left on device"

	var (
		running = []mmtest.VNCRow{vncRow("record fb", "5s", "a.fb"), vncRow("record kb", "5s", "a.kb")}
		paused  = []mmtest.VNCRow{vncRow("record fb", "PAUSED", "a.fb"), vncRow("record kb", "PAUSED", "a.kb")}
		both    = []string{"screen", "keyboard"}
	)

	for name, tt := range map[string]struct {
		change string // a key of recordingChanges
		rows   []mmtest.VNCRow
		fail   map[string]string // the errors of commands that change nothing
		late   map[string]string // the errors of thenFail
		blind  bool              // the second listing fails
		gone   bool              // the recording ends before the second listing
		want   []string
	}{
		"a stop that ends the recording": {change: "stop", rows: running, late: map[string]string{"vnc stop fb": failed}, want: both},
		"a stop of one that ended by itself": {
			change: "stop", rows: []mmtest.VNCRow{vncRow("record fb", "ENDED", "a.fb")},
			late: map[string]string{"vnc stop fb": failed}, want: both[:1],
		},
		"a stop that changes nothing": {change: "stop", rows: running, fail: map[string]string{"vnc stop fb": failed}, want: both[1:]},
		"a stop with no second listing": {
			change: "stop", rows: running[:1], late: map[string]string{"vnc stop fb": failed}, blind: true, want: []string{},
		},
		"a pause that pauses":          {change: "pause", rows: running, late: map[string]string{"vnc pause kb": failed}, want: both},
		"a pause that changes nothing": {change: "pause", rows: running, fail: map[string]string{"vnc pause kb": failed}, want: both[:1]},
		"a pause of one that is gone": {
			change: "pause", rows: running[:1], late: map[string]string{"vnc pause fb": failed}, gone: true, want: []string{},
		},
		"a resume that resumes":         {change: "resume", rows: paused, late: map[string]string{"vnc continue": failed}, want: both},
		"a resume that changes nothing": {change: "resume", rows: paused, fail: map[string]string{"vnc continue": failed}, want: []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, startTime, vmNode("web"))

			fake := vncFake()
			fake.Fail = tt.fail
			fake.SetRows(tt.rows...)

			var (
				listings atomic.Int32
				handle   = thenFail(fake, tt.late)
			)

			useVNCHandler(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == "vnc" && listings.Add(1) == 2 {
					if tt.blind {
						return []*minicli.Response{mmtest.Error("compute1", "mesh down")}
					}

					if tt.gone {
						fake.SetRows()
					}
				}

				return handle(cmd)
			})

			got, err := recordingChanges()[tt.change](t.Context(), testExp, "web", nil)
			if err == nil || !strings.Contains(err.Error(), failed) {
				t.Errorf("%s error = %v, want one with %q", name, err, failed)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("%s changed types mismatch (-want +got):\n%s", name, diff)
			}
		})
	}
}

// The second listing has a deadline of its own, 10 seconds at most: phenix waits for its answer also with a
// DefaultCommandTimeout that ends each command without a deadline at once.
//
//nolint:paralleltest // replaces the store, minimega and the timeout
func TestChangeRecordingsLimitsTheSecondListing(t *testing.T) {
	const failed = "no space left on device"

	useExperiment(t, startTime, vmNode("web"))

	fake := vncFake()
	fake.SetRows(vncRow("record fb", "5s", "a.fb"))

	var (
		listings atomic.Int32
		handle   = thenFail(fake, map[string]string{"vnc stop fb": failed})
	)

	useVNCHandler(t, func(cmd mmtest.Command) []*minicli.Response {
		if cmd.Base == "vnc" && listings.Add(1) == 2 {
			time.Sleep(50 * time.Millisecond)
		}

		return handle(cmd)
	})

	deadlines := new(listingDeadlines)
	mm.DefaultMM = deadlines //nolint:reassign // useVNCHandler restores minimega

	original := mmcli.DefaultCommandTimeout
	mmcli.DefaultCommandTimeout = time.Nanosecond //nolint:reassign // see above

	t.Cleanup(func() { mmcli.DefaultCommandTimeout = original }) //nolint:reassign // restore the timeout

	// the deadline of the request bounds the first listing and the stop
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	got, err := vm.StopRecording(ctx, testExp, "web", nil)
	if err == nil || !strings.Contains(err.Error(), failed) {
		t.Errorf("StopRecording() error = %v, want one with %q", err, failed)
	}

	if want := []string{"screen"}; !slices.Equal(got, want) {
		t.Errorf("StopRecording() = %q, want %q from the second listing", got, want)
	}

	if left := deadlines.left; len(left) != 2 || left[1] <= 0 || left[1] > 10*time.Second {
		t.Errorf("StopRecording() gave its listings %v to answer (0s for no limit), want 10s at most for the second of 2", left)
	}
}

// listingDeadlines is minimega, and keeps how long each listing of the recordings can take, 0 for one with no deadline.
type listingDeadlines struct {
	mm.Minimega

	left []time.Duration
}

func (d *listingDeadlines) GetVNCRecordings(opts ...mm.Option) (mm.VNCRecordings, error) {
	var left time.Duration
	if deadline, ok := mm.ContextOf(opts...).Deadline(); ok {
		left = time.Until(deadline)
	}

	d.left = append(d.left, left)

	return d.Minimega.GetVNCRecordings(opts...)
}

// A stop of a recording that another caller stopped after the first listing gives the error, and does not count as
// made.
//
//nolint:paralleltest // replaces the store and minimega
func TestStopRecordingThatAnotherCallerStopped(t *testing.T) {
	useExperiment(t, startTime, vmNode("web"))

	fake := vncFake()
	fake.SetRows(vncRow("record fb", "5s", "a.fb"))

	useVNCHandler(t, func(cmd mmtest.Command) []*minicli.Response {
		if cmd.Base == "vnc stop fb web" {
			fake.SetRows()
		}

		return fake.Handle(cmd)
	})

	got, err := vm.StopRecording(t.Context(), testExp, "web", nil)
	if !errors.Is(err, mm.ErrNoRecording) || len(got) != 0 {
		t.Errorf("StopRecording() of a recording that is gone = %q, %v, want none and %v", got, err, mm.ErrNoRecording)
	}
}

// A change that phenix did not send, because its context ended, changed nothing, so phenix does not read the list again.
//
//nolint:paralleltest // replaces the store and minimega
func TestChangeRecordingsNotSent(t *testing.T) {
	useExperiment(t, startTime, vmNode("web"))

	fake := vncFake()
	fake.SetRows(vncRow("record fb", "5s", "a.fb"))

	received := useVNC(t, fake)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	original := mm.DefaultMM
	mm.DefaultMM = cancelsAfterListing{cancel: cancel} //nolint:reassign // the test's minimega

	t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore minimega

	got, err := vm.StopRecording(ctx, testExp, "web", nil)
	if !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Errorf("StopRecording() with a context that ends = %q, %v, want none and %v", got, err, context.Canceled)
	}

	if n := mmtest.Count(received(), "vnc"); n != 1 {
		t.Errorf("StopRecording() with a context that ends sent %d vnc commands, want the first listing only", n)
	}
}

// cancelsAfterListing is minimega for a request that ends once it has a listing of the recordings.
type cancelsAfterListing struct {
	mm.Minimega

	cancel context.CancelFunc
}

func (c cancelsAfterListing) GetVNCRecordings(opts ...mm.Option) (mm.VNCRecordings, error) {
	defer c.cancel()

	return c.Minimega.GetVNCRecordings(opts...)
}

// Each change of a recording or a replay refuses an empty VM name, for which minimega would list every VM.
//
//nolint:paralleltest // replaces the store and minimega
func TestRecordingsNeedAVMName(t *testing.T) {
	calls := map[string]func(ctx context.Context) error{
		"start a recording": func(ctx context.Context) error {
			_, err := vm.StartRecording(ctx, testExp, "", nil, recordingNow(), vm.RecordingOptions{})

			return err
		},
		"start a replay": func(ctx context.Context) error {
			return vm.StartPlayback(ctx, testExp, "", "recordings/a.kb")
		},
		"pause a replay": func(ctx context.Context) error {
			_, err := vm.PausePlayback(ctx, testExp, "")

			return err
		},
		"resume a replay": func(ctx context.Context) error {
			_, err := vm.ResumePlayback(ctx, testExp, "")

			return err
		},
		"stop a replay": func(ctx context.Context) error { return vm.StopPlayback(ctx, testExp, "") },
	}

	for name, change := range recordingChanges() {
		calls[name+" a recording"] = func(ctx context.Context) error {
			_, err := change(ctx, testExp, "", nil)

			return err
		}
	}

	for name, call := range calls {
		for _, state := range []string{"PAUSED", "5s remaining"} {
			t.Run(name+", "+state, func(t *testing.T) {
				useExperiment(t, startTime, vmNode("web"))

				fake := vncFake()
				fake.SetRows(
					vncRow("record fb", state, "a.fb"), vncRow("record kb", state, "a.kb"), vncRow("playback kb", state, "a.kb"),
				)

				received := useVNC(t, fake)

				if err := call(t.Context()); !errors.Is(err, mm.ErrVMNotFound) {
					t.Errorf("%s with no VM name error = %v, want %v", name, err, mm.ErrVMNotFound)
				}

				if sent := mmtest.Bases(received()); len(sent) > 0 {
					t.Errorf("%s with no VM name sent %q, want nothing", name, sent)
				}
			})
		}
	}
}

// A change whose context ends after its first command goes on.
//
//nolint:paralleltest // replaces the store and minimega
func TestChangeRecordingsFinishesOnceStarted(t *testing.T) {
	useExperiment(t, startTime, vmNode("web"))

	fake := vncFake()
	fake.SetRows(vncRow("record fb", "5s", "a.fb"), vncRow("record kb", "5s", "a.kb"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	useVNCHandler(t, func(cmd mmtest.Command) []*minicli.Response {
		if cmd.Base == "vnc stop fb web" {
			cancel()
		}

		return fake.Handle(cmd)
	})

	if got, err := vm.StopRecording(ctx, testExp, "web", nil); err != nil || len(got) != 2 {
		t.Errorf("StopRecording() with a context that ends = %q, %v, want both types", got, err)
	}

	if rows := fake.Rows(); len(rows) != 0 {
		t.Errorf("minimega lists %v after the stop, want no recording", rows)
	}
}

// A start, also one that fails, and each change make phenix list the files again.
//
//nolint:paralleltest // replaces the store and minimega
func TestRecordingChangesRenewTheFiles(t *testing.T) {
	start := func(ctx context.Context, expName, vmName string, types []string) ([]string, error) {
		started, err := vm.StartRecording(ctx, expName, vmName, types, recordingNow(), vm.RecordingOptions{})

		return started.Types, err
	}

	for name, tt := range map[string]struct {
		change func(context.Context, string, string, []string) ([]string, error)
		rows   []mmtest.VNCRow
		fail   map[string]string
	}{
		"a start":        {change: start},
		"a failed start": {change: start, fail: map[string]string{"vnc record": "boom"}},
		"a stop":         {change: vm.StopRecording, rows: []mmtest.VNCRow{vncRow("record fb", "5s", "a.fb")}},
		"a pause":        {change: vm.PauseRecording, rows: []mmtest.VNCRow{vncRow("record fb", "5s", "a.fb")}},
	} {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, startTime, vmNode("web"))

			fake := vncFake()
			fake.Fail = tt.fail
			fake.SetRows(tt.rows...)

			received := useVNC(t, fake)
			listings := func() int { return mmtest.Count(received(), "file list "+testExp+"/files/ recursive") }

			listRecordingFiles(t)

			if _, err := tt.change(t.Context(), testExp, "web", nil); (err != nil) != (tt.fail != nil) {
				t.Errorf("%s error = %v, want one: %t", name, err, tt.fail != nil)
			}

			before := listings()

			listRecordingFiles(t)

			if got := listings() - before; got != 1 {
				t.Errorf("listing the files after %s asked minimega %d times, want once", name, got)
			}
		})
	}
}

func seconds(n int64) *int64 { return &n }

// The lists of an experiment hold each recording file, with what minimega says about it while the experiment runs. They
// leave out a recording that minimega finished and whose file is gone.
//
//nolint:paralleltest // replaces the store and minimega
func TestExperimentRecordings(t *testing.T) {
	const modified = "2026-09-29T15:31:12Z"

	var (
		size  = seconds(2048)
		files = []string{
			recordingDir + "web-20260929-153012.fb", recordingDir + "web-20260929-153012.kb",
			recordingDir + "web-20260929-160000.fb", recordingDir + "db-20260929-153012_2.fb",
			recordingDir + "db-20260928-100000.kb", recordingDir + "demo.kb",
			testExp + "/files/out.pcap", testExp + "/files/other.kb", recordingDir + "typed",
		}
		stopped = func(name, vmName, typ, start string, duration *int64) vm.Recording {
			return vm.Recording{
				Path: "recordings/" + name, Name: name, VM: vmName, Type: typ, State: "stopped", Started: start,
				DurationSeconds: duration, Size: size, Modified: modified,
			}
		}
		demo   = stopped("demo.kb", "", "keyboard", "", nil)
		dbOld  = stopped("db-20260928-100000.kb", "db", "keyboard", "2026-09-28T10:00:00Z", seconds(106272))
		ended  = stopped("db-20260929-153012_2.fb", "db", "screen", "2026-09-29T15:30:12Z", seconds(60))
		screen = stopped("web-20260929-153012.fb", "web", "screen", "2026-09-29T15:30:12Z", seconds(60))
		keys   = stopped("web-20260929-153012.kb", "web", "keyboard", "2026-09-29T15:30:12Z", seconds(60))
		full   = stopped("web-20260929-160000.fb", "web", "screen", "2026-09-29T16:00:00Z", nil)
	)

	running := func(r vm.Recording, state, host string, elapsed *int64) vm.Recording {
		r.State, r.Host, r.ElapsedSeconds = state, host, elapsed
		if elapsed != nil {
			r.DurationSeconds = nil
		}

		return r
	}

	rows := []mmtest.VNCRow{
		vncRow("record fb", "1m5.9s", "web-20260929-153012.fb"),
		vncRow("record kb", "PAUSED", "web-20260929-153012.kb"),
		vncRow("playback kb", "PAUSED", "demo.kb"),
		{Host: "head", Name: "db", Type: "record fb", Time: "ENDED", File: "/phenix/images/" + recordingDir + "db-20260929-153012_2.fb"},
		{Host: "head", Name: "db", Type: "record kb", Time: "2s", File: "/phenix/images/" + recordingDir + "db-20260929-170000.kb"},
		{Host: "head", Name: "db", Type: "playback kb", Time: "1m10s remaining", File: "/tmp/typed.kb"},
		{Host: "head", Name: "app", Type: "record fb", Time: "FULL", File: "/tmp/app.fb"},
		{Host: "head", Name: "ftp", Type: "record fb", Time: "FULL", File: "/phenix/images/" + recordingDir + "web-20260929-160000.fb"},
		// a file with no recording extension
		{Host: "head", Name: "ftp", Type: "record kb", Time: "FULL", File: "/phenix/images/" + recordingDir + "typed"},
		// a user deleted the files of these
		{Host: "head", Name: "mail", Type: "record fb", Time: "FULL", File: "/phenix/images/" + recordingDir + "mail-20260929-153012.fb"},
		{Host: "head", Name: "mail", Type: "record kb", Time: "ENDED", File: "/phenix/images/" + recordingDir + "mail-20260929-153012.kb"},
	}

	for name, tt := range map[string]struct {
		started string
		files   []string
		fail    map[string]string
		want    vm.RecordingList
		wantErr string
	}{
		"a running experiment": {
			started: startTime, files: files,
			want: vm.RecordingList{
				Recordings: []vm.Recording{
					demo,
					{Path: "", Name: "app.fb", VM: "app", Type: "screen", State: "full", Host: "head"},
					dbOld,
					running(ended, "stopped", "head", nil),
					{
						Path: "recordings/db-20260929-170000.kb", Name: "db-20260929-170000.kb", VM: "db", Type: "keyboard",
						State: "recording", Started: "2026-09-29T17:00:00Z", ElapsedSeconds: seconds(2), Host: "head",
					},
					{Path: "recordings/typed", Name: "typed", VM: "ftp", Type: "keyboard", State: "full", Host: "head"},
					func() vm.Recording {
						// minimega says which VM it records, whatever the name says
						r := running(full, "full", "head", nil)
						r.VM = "ftp"

						return r
					}(),
					running(screen, "recording", "compute1", seconds(65)),
					running(keys, "paused", "compute1", nil),
				},
				Playbacks: []vm.Playback{
					{VM: "db", Path: "", RemainingSeconds: seconds(70), Host: "head"},
					{VM: "web", Path: "recordings/demo.kb", Paused: true, Host: "compute1"},
				},
			},
		},
		"a stopped experiment": {
			files: files,
			want: vm.RecordingList{
				Recordings: []vm.Recording{demo, dbOld, ended, screen, keys, full}, Playbacks: []vm.Playback{},
			},
		},
		"a failed vnc":     {started: startTime, files: files, fail: map[string]string{"vnc": "mesh down"}, wantErr: "mesh down"},
		"a failed listing": {started: startTime, fail: map[string]string{"file list": "no dir"}, wantErr: "no dir"},
	} {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, tt.started, vmNode("web"), vmNode("db"))

			fake := vncFake()
			fake.Files, fake.Fail = tt.files, tt.fail
			fake.SetRows(rows...)

			received := useVNC(t, fake)

			got, observed, err := vm.ExperimentRecordings(t.Context(), testExp)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("ExperimentRecordings() error = %v, want one with %q", err, tt.wantErr)
				}

				return
			}

			if err != nil {
				t.Fatalf("ExperimentRecordings() error = %v", err)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ExperimentRecordings() mismatch (-want +got):\n%s", diff)
			}

			if observed.At.IsZero() {
				t.Error("ExperimentRecordings() gives no time of the listing")
			}

			if n := mmtest.Count(received(), "vnc"); (n > 0) != (tt.started != "") {
				t.Errorf("ExperimentRecordings() asked for the VNC recordings %d times with the start time %q", n, tt.started)
			}

			// a recording that starts between the two reads must not show as stopped
			bases := mmtest.Bases(received())
			listing := slices.IndexFunc(bases, func(base string) bool { return strings.HasPrefix(base, "file list ") })

			if tt.started != "" && slices.Index(bases, "vnc") < listing {
				t.Errorf("ExperimentRecordings() sent %q, want the files listed before vnc", bases)
			}
		})
	}

	t.Run("an unknown experiment", func(t *testing.T) {
		useExperiment(t, startTime)
		useVNC(t, vncFake())

		if _, _, err := vm.ExperimentRecordings(t.Context(), "missing"); err == nil {
			t.Error("ExperimentRecordings(missing) error = nil, want one")
		}
	})
}

// The duration of a recording is the whole seconds from the start in its name to the last change of its file. A recording
// that runs, and one with no two times that are a second apart, has none.
//
//nolint:paralleltest // replaces the store and minimega
func TestExperimentRecordingsDuration(t *testing.T) {
	const name = recordingBase + ".fb" // started at 15:30:12 UTC

	for caseName, tt := range map[string]struct {
		file     string
		time     string // minimega's time of the recording, "" when it does not list it
		modified string
		state    string
		want     *int64
	}{
		"stopped":                  {name, "", "2026-09-29T15:31:27Z", "stopped", seconds(75)},
		"ended":                    {name, "ENDED", "2026-09-29T15:31:27Z", "stopped", seconds(75)},
		"full":                     {name, "FULL", "2026-09-29T15:31:27Z", "full", seconds(75)},
		"paused":                   {name, "PAUSED", "2026-09-29T15:31:27Z", "paused", seconds(75)},
		"running":                  {name, "1m20s", "2026-09-29T15:31:27Z", "recording", nil},
		"a time zone west of UTC":  {name, "", "2026-09-29T09:31:27-06:00", "stopped", seconds(75)},
		"a time zone east of UTC":  {name, "", "2026-09-30T01:01:27+09:30", "stopped", seconds(75)},
		"one second":               {name, "", "2026-09-29T15:30:13Z", "stopped", seconds(1)},
		"a part of a second more":  {name, "", "2026-09-29T15:30:13.9Z", "stopped", seconds(1)},
		"less than one second":     {name, "", "2026-09-29T15:30:12.9Z", "stopped", nil},
		"the time in the name":     {name, "", "2026-09-29T15:30:12Z", "stopped", nil},
		"older than the name":      {name, "", "2026-09-29T15:29:12Z", "stopped", nil},
		"no modification time":     {name, "", "", "stopped", nil},
		"a bad modification time":  {name, "", "yesterday", "stopped", nil},
		"a name with no time":      {"demo.fb", "", "2026-09-29T15:31:27Z", "stopped", nil},
		"a name with a bad time":   {"web-20261329-153012.fb", "", "2026-12-29T15:31:27Z", "stopped", nil},
		"a year before file times": {"web-00010102-030405.fb", "", "2026-09-29T15:31:27Z", "stopped", nil},
		"the second before 1970":   {"web-19691231-235959.fb", "", "1970-01-01T00:01:14Z", "stopped", nil},
		"the first file time":      {"web-19700101-000000.fb", "", "1970-01-01T00:01:15Z", "stopped", seconds(75)},
	} {
		t.Run(caseName, func(t *testing.T) {
			useExperiment(t, startTime, vmNode("web"))

			fake := vncFake()
			if tt.time != "" {
				fake.SetRows(vncRow("record fb", tt.time, tt.file))
			}

			useVNCHandler(t, func(cmd mmtest.Command) []*minicli.Response {
				if !strings.HasPrefix(cmd.Base, "file list ") {
					return fake.Handle(cmd)
				}

				return []*minicli.Response{mmtest.Tabular(
					"head", []string{"dir", "name", "size", "modified"}, []string{"", recordingDir + tt.file, "2048", tt.modified},
				)}
			})

			list, _, err := vm.ExperimentRecordings(t.Context(), testExp)
			if err != nil || len(list.Recordings) != 1 {
				t.Fatalf("ExperimentRecordings() = %+v, %v, want one recording", list.Recordings, err)
			}

			got := list.Recordings[0]
			if got.State != tt.state || got.Modified != tt.modified {
				t.Errorf("the recording is %q and modified at %q, want %q and %q", got.State, got.Modified, tt.state, tt.modified)
			}

			if diff := cmp.Diff(tt.want, got.DurationSeconds); diff != "" {
				t.Errorf("DurationSeconds mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// The lists of a VM hold only what minimega lists for it, without the size, and nothing for a stopped experiment.
//
//nolint:paralleltest // replaces the store and minimega
func TestRecordings(t *testing.T) {
	want := vm.RecordingList{
		Recordings: []vm.Recording{{
			Path: "recordings/" + recordingBase + ".fb", Name: recordingBase + ".fb", VM: "web", Type: "screen", State: "recording",
			Started: "2026-09-29T15:30:12Z", ElapsedSeconds: seconds(5), Host: "compute1",
		}},
		Playbacks: []vm.Playback{{VM: "web", Path: "recordings/a.kb", RemainingSeconds: seconds(7), Host: "compute1"}},
	}

	fake := vncFake()
	fake.Files = []string{recordingDir + recordingBase + ".fb", recordingDir + "web-20260929-160000.fb"}
	fake.SetRows(
		vncRow("record fb", "5s", recordingBase+".fb"), vncRow("playback kb", "7s remaining", "a.kb"),
		mmtest.VNCRow{Host: "head", Name: "db", Type: "record kb", Time: "5s", File: "/db.kb"},
	)

	t.Run("a running experiment", func(t *testing.T) {
		useExperiment(t, startTime, vmNode("web"))
		useVNC(t, fake)

		got, err := vm.Recordings(t.Context(), testExp, "web")
		if err != nil {
			t.Fatalf("Recordings() error = %v", err)
		}

		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("Recordings() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("a failed vnc", func(t *testing.T) {
		useExperiment(t, startTime, vmNode("web"))

		failing := vncFake()
		failing.Fail = map[string]string{"vnc": "mesh down"}
		useVNC(t, failing)

		if _, err := vm.Recordings(t.Context(), testExp, "web"); err == nil {
			t.Error("Recordings() with a failed vnc error = nil, want one")
		}
	})

	for name, list := range map[string]func() (vm.RecordingList, error){
		"a stopped experiment": func() (vm.RecordingList, error) { return vm.Recordings(t.Context(), testExp, "web") },
		"an experiment with no recordings": func() (vm.RecordingList, error) {
			got, _, err := vm.ExperimentRecordings(t.Context(), testExp)

			return got, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, "", vmNode("web"))
			received := useVNC(t, vncFake())

			got, err := list()
			if err != nil {
				t.Fatalf("listing the recordings: %v", err)
			}

			body, err := json.Marshal(got)
			if want := `{"recordings":[],"playbacks":[]}`; err != nil || string(body) != want {
				t.Errorf("the lists as JSON = %s, %v, want %s", body, err, want)
			}

			if n := mmtest.Count(received(), "vnc"); n > 0 {
				t.Errorf("listing the recordings sent %d vnc commands, want none", n)
			}
		})
	}
}

// parsedRecording is what ParseRecordingName gives for a name.
type parsedRecording struct {
	vm, started, typ string
	ok               bool
}

// recordingNames are file names, also the seeds of FuzzParseRecordingName, with what they give.
func recordingNames() map[string]parsedRecording {
	return map[string]parsedRecording{
		"web-20260929-153012.fb":                 {vm: "web", started: "2026-09-29T15:30:12Z", typ: "screen", ok: true},
		"web-20260929-153012.kb":                 {vm: "web", started: "2026-09-29T15:30:12Z", typ: "keyboard", ok: true},
		"web-20260929-153012_1.kb":               {vm: "web", started: "2026-09-29T15:30:12Z", typ: "keyboard", ok: true},
		"web-20260929-153012_99.fb":              {vm: "web", started: "2026-09-29T15:30:12Z", typ: "screen", ok: true},
		"a-b_c.d-20260929-153012.fb":             {vm: "a-b_c.d", started: "2026-09-29T15:30:12Z", typ: "screen", ok: true},
		"web-20260101-000000-20260929-153012.fb": {vm: "web-20260101-000000", started: "2026-09-29T15:30:12Z", typ: "screen", ok: true},
		"web-20260929-153012_0.kb":               {typ: "keyboard"},
		"web-20260929-153012_100.kb":             {typ: "keyboard"},
		"web-20261329-153012.fb":                 {typ: "screen"},
		"web-20260929-253012.fb":                 {typ: "screen"},
		"-20260929-153012.fb":                    {typ: "screen"},
		"demo.kb":                                {typ: "keyboard"},
		".fb":                                    {typ: "screen"},
		"web-20260929-153012.FB":                 {},
		"web-20260929-153012.fb.gz":              {},
		"web-20260929-153012":                    {},
		"":                                       {},
		"web-٢٠٢٦٠٩٢٩-153012.fb":                 {typ: "screen"},
		"web-20260929-153012.fb\n":               {},
		strings.Repeat("a", 300) + "-20260929-153012.fb": {
			vm: strings.Repeat("a", 300), started: "2026-09-29T15:30:12Z", typ: "screen", ok: true,
		},
	}
}

func TestParseRecordingName(t *testing.T) {
	t.Parallel()

	for _, name := range slices.Sorted(maps.Keys(recordingNames())) {
		want := recordingNames()[name]

		vmName, started, typ, ok := vm.ParseRecordingName(name)

		start := ""
		if !started.IsZero() {
			start = started.Format(time.RFC3339)
		}

		if vmName != want.vm || start != want.started || typ != want.typ || ok != want.ok {
			t.Errorf("ParseRecordingName(%q) = %q, %q, %q, %t, want %q, %q, %q, %t",
				name, vmName, start, typ, ok, want.vm, want.started, want.typ, want.ok)
		}
	}
}

func TestRecordingTypes(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		types, want []string
		wantErr     error
	}{
		"none":            {want: []string{"screen", "keyboard"}},
		"empty":           {types: []string{}, want: []string{"screen", "keyboard"}},
		"one":             {types: []string{"keyboard"}, want: []string{"keyboard"}},
		"repeats, sorted": {types: []string{"keyboard", "screen", "keyboard"}, want: []string{"screen", "keyboard"}},
		"minimega's name": {types: []string{"screen", "fb"}, wantErr: vm.ErrInvalidRecordingType},
		"another case":    {types: []string{"Screen"}, wantErr: vm.ErrInvalidRecordingType},
		"no text":         {types: []string{""}, wantErr: vm.ErrInvalidRecordingType},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			given := slices.Clone(tt.types)

			got, err := vm.RecordingTypes(tt.types)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("RecordingTypes(%q) error = %v, want %v", tt.types, err, tt.wantErr)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("RecordingTypes(%q) mismatch (-want +got):\n%s", tt.types, diff)
			}

			if !slices.Equal(given, tt.types) {
				t.Errorf("RecordingTypes(%q) changed its argument to %q", given, tt.types)
			}
		})
	}
}
