package vm_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/api/experiment"
	"phenix/api/vm"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
)

// unsafeReplayPaths are the paths that no replay takes.
func unsafeReplayPaths() []string {
	return []string{
		"../a.kb", "/recordings/a.kb", "recordings/../a.kb", "recordings//a.kb", "./recordings/a.kb", "notes.kb",
		"recordings", "recordings/", "", "recordings/a b.kb", "recordings/$HOME.kb", "recordings/a*.kb", "recordings/a?.kb",
		"recordings/a\n.kb", `recordings/a".kb`, "recordings/a\xff.kb", "recordings/a.fb", "recordings/a.txt", "recordings/a.KB",
		"recordings/a.kb.gz", "recordings/kb", "recordings/mm_vnc_a.kb", "recordings/dir/mm_vnc_a.kb",
	}
}

func TestValidateReplayPath(t *testing.T) {
	t.Parallel()

	for _, p := range []string{"recordings/a.kb", "recordings/web-20260929-153012_1.kb", "recordings/dir/a.kb", "recordings/mm_vnc.kb"} {
		if err := vm.ValidateReplayPath(p); err != nil {
			t.Errorf("ValidateReplayPath(%q) = %v, want nil", p, err)
		}
	}

	for _, p := range unsafeReplayPaths() {
		if err := vm.ValidateReplayPath(p); !errors.Is(err, experiment.ErrInvalidFilePath) {
			t.Errorf("ValidateReplayPath(%q) = %v, want %v", p, err, experiment.ErrInvalidFilePath)
		}
	}
}

// A replay of a file of the experiment sends one command, for a Linux and a Windows guest. A file that a recording did
// not make, such as one that loads another file, starts too: phenix does not look into it.
//
//nolint:paralleltest // replaces the store and minimega
func TestStartPlayback(t *testing.T) {
	for name, tt := range map[string]struct {
		path string
		rows []mmtest.VNCRow
	}{
		"a recording":                {path: "recordings/a.kb"},
		"a file with LoadFile in it": {path: "recordings/LoadFile.kb"},
		"while a recording runs": {
			path: "recordings/a.kb",
			rows: []mmtest.VNCRow{vncRow("record kb", "5s", "b.kb"), vncRow("record fb", "FULL", "b.fb")},
		},
		"a recording that ended": {path: "recordings/a.kb", rows: []mmtest.VNCRow{vncRow("record kb", "ENDED", "a.kb")}},
		"a replay on another VM": {
			path: "recordings/a.kb",
			rows: []mmtest.VNCRow{{Host: "head", Name: "db", Type: "playback kb", Time: "5s remaining", File: "/a.kb"}},
		},
	} {
		for _, osType := range guests() {
			t.Run(name+" on "+osType, func(t *testing.T) {
				useExperiment(t, startTime, guestNode(osType))

				fake := vncFake()
				fake.Version = mmtest.VersionWithCaptures // a replay needs no newer minimega
				fake.Files = []string{recordingDir + "a.kb", recordingDir + "LoadFile.kb"}
				fake.SetRows(tt.rows...)

				received := useVNC(t, fake)

				if err := vm.StartPlayback(t.Context(), testExp, "web", tt.path); err != nil {
					t.Fatalf("StartPlayback(%s) error = %v", tt.path, err)
				}

				want := []string{"vnc play web file:" + testExp + "/files/" + tt.path}
				if diff := cmp.Diff(want, vncChanges(received())); diff != "" {
					t.Errorf("StartPlayback(%s) sent commands mismatch (-want +got):\n%s", tt.path, diff)
				}
			})
		}
	}
}

// A replay that phenix refuses changes nothing in minimega, and a path that no replay takes asks it nothing.
//
//nolint:paralleltest // replaces the store and minimega
func TestStartPlaybackRefuses(t *testing.T) {
	type refusal struct {
		vm      string // "" for web
		path    string // "" for recordings/a.kb
		stopped bool
		change  func(*mmtest.VNC)
		want    error
		not     error // an error that the error must not wrap
		silent  bool  // minimega gets no command at all
	}

	tests := map[string]refusal{
		"an unknown VM":        {vm: "db", want: mm.ErrVMNotFound},
		"a stopped experiment": {stopped: true, want: vm.ErrExperimentNotRunning, silent: true},
		"minimega 3.3.0": {
			change: func(f *mmtest.VNC) { f.Version = mmtest.VersionWithoutCaptures }, want: mm.ErrRecordingUnsupported,
		},
		"no KVM VM":   {change: func(f *mmtest.VNC) { f.VMs = nil }, want: vm.ErrNoScreen, not: mm.ErrVMNotFound},
		"a paused VM": {change: func(f *mmtest.VNC) { f.VMs[0].State = "PAUSED" }, want: vm.ErrVMNotRunning},
		"a second replay": {
			change: func(f *mmtest.VNC) { f.SetRows(vncRow("playback kb", "5s remaining", "b.kb")) }, want: mm.ErrPlaybackExists,
		},
		"a file that is not listed": {path: "recordings/b.kb", want: experiment.ErrFileNotFound},
		"a file that minimega writes": {
			change: func(f *mmtest.VNC) { f.SetRows(vncRow("record kb", "5s", "a.kb")) }, want: experiment.ErrRecordingWriting,
		},
		"a file of a paused recording": {
			change: func(f *mmtest.VNC) { f.SetRows(vncRow("record kb", "PAUSED", "a.kb")) }, want: experiment.ErrRecordingWriting,
		},
		"a failed vnc": {change: func(f *mmtest.VNC) { f.Fail = map[string]string{"vnc": "mesh down"} }, want: errAny},
	}

	for _, p := range unsafeReplayPaths() {
		if p != "" {
			tests["the path "+p] = refusal{path: p, want: experiment.ErrInvalidFilePath, silent: true}
		}
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			started, vmName, path := startTime, "web", "recordings/a.kb"
			if tt.stopped {
				started = ""
			}

			if tt.vm != "" {
				vmName = tt.vm
			}

			if tt.path != "" {
				path = tt.path
			}

			useExperiment(t, started, vmNode("web"))

			fake := vncFake()
			fake.Files = []string{
				recordingDir + "a.kb", testExp + "/files/notes.kb", recordingDir + "a.fb", recordingDir + "mm_vnc_a.kb",
			}

			if tt.change != nil {
				tt.change(fake)
			}

			received := useVNC(t, fake)

			err := vm.StartPlayback(t.Context(), testExp, vmName, path)
			if !errMatches(err, tt.want) || tt.not != nil && errors.Is(err, tt.not) {
				t.Errorf("StartPlayback(%s, %q) error = %v, want %v, and not %v", vmName, path, err, tt.want, tt.not)
			}

			if changes := vncChanges(received()); len(changes) > 0 {
				t.Errorf("StartPlayback(%s, %q) sent %q, want no change", vmName, path, changes)
			}

			if sent := mmtest.Bases(received()); tt.silent && len(sent) > 0 {
				t.Errorf("StartPlayback(%s, %q) sent %q, want no command", vmName, path, sent)
			}
		})
	}
}

// Pause, resume and stop of a replay send one command, and none for a replay that is in that state. minimega would also
// stop a paste in the console, so phenix changes only a replay that it lists. The guest system makes no difference.
//
//nolint:paralleltest // replaces the store and minimega
func TestChangePlayback(t *testing.T) {
	changes := map[string]func(context.Context, string, string) (bool, error){
		"pause": vm.PausePlayback, "resume": vm.ResumePlayback,
		"stop": func(ctx context.Context, expName, vmName string) (bool, error) {
			err := vm.StopPlayback(ctx, expName, vmName)

			return err == nil, err
		},
	}

	var (
		playing = vncRow("playback kb", "5s remaining", "a.kb")
		paused  = vncRow("playback kb", "PAUSED", "a.kb")
		paste   = mmtest.VNCRow{Host: "compute1", Name: "web", Type: "playback kb", Time: "5s remaining", File: "/tmp/mm_vnc_1"}
	)

	for name, tt := range map[string]struct {
		change   string // a key of changes
		vm       string // "" for web
		stopped  bool   // the experiment does not run
		rows     []mmtest.VNCRow
		fail     map[string]string
		want     bool
		commands []string
		wantErr  error
	}{
		"pause":                       {change: "pause", rows: []mmtest.VNCRow{playing}, want: true, commands: []string{"vnc pause web"}},
		"pause again":                 {change: "pause", rows: []mmtest.VNCRow{paused}},
		"resume":                      {change: "resume", rows: []mmtest.VNCRow{paused}, want: true, commands: []string{"vnc continue web"}},
		"resume again":                {change: "resume", rows: []mmtest.VNCRow{playing}},
		"stop":                        {change: "stop", rows: []mmtest.VNCRow{playing}, want: true, commands: []string{"vnc stop web"}},
		"stop a paused one":           {change: "stop", rows: []mmtest.VNCRow{paused}, want: true, commands: []string{"vnc stop web"}},
		"pause of a paste":            {change: "pause", rows: []mmtest.VNCRow{paste}, wantErr: mm.ErrNoPlayback},
		"resume of a paste":           {change: "resume", rows: []mmtest.VNCRow{paste}, wantErr: mm.ErrNoPlayback},
		"stop of a paste":             {change: "stop", rows: []mmtest.VNCRow{paste}, wantErr: mm.ErrNoPlayback},
		"stop of a recording":         {change: "stop", rows: []mmtest.VNCRow{vncRow("record kb", "5s", "a.kb")}, wantErr: mm.ErrNoPlayback},
		"a failed pause":              {change: "pause", rows: []mmtest.VNCRow{playing}, fail: map[string]string{"vnc pause": "boom"}, commands: []string{"vnc pause web"}, wantErr: errAny},
		"a failed listing":            {change: "stop", rows: []mmtest.VNCRow{playing}, fail: map[string]string{"vnc": "boom"}, wantErr: errAny},
		"an unknown VM":               {change: "stop", vm: "db", wantErr: mm.ErrVMNotFound},
		"pause, a stopped experiment": {change: "pause", stopped: true, rows: []mmtest.VNCRow{playing}, wantErr: vm.ErrExperimentNotRunning},
		"stop, a stopped experiment":  {change: "stop", stopped: true, rows: []mmtest.VNCRow{playing}, wantErr: vm.ErrExperimentNotRunning},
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

				received := useVNC(t, fake)

				got, err := changes[tt.change](t.Context(), testExp, vmName)
				if got != tt.want || !errMatches(err, tt.wantErr) {
					t.Errorf("%s replay = %t, %v, want %t, %v", tt.change, got, err, tt.want, tt.wantErr)
				}

				if diff := cmp.Diff(tt.commands, vncChanges(received())); diff != "" {
					t.Errorf("%s replay sent commands mismatch (-want +got):\n%s", tt.change, diff)
				}

				if tt.stopped && slices.ContainsFunc(received(), func(c mmtest.Command) bool { return strings.HasPrefix(c.Base, "vnc") }) {
					t.Errorf("%s replay asked minimega about a stopped experiment", tt.change)
				}
			})
		}
	}
}

// A context that is done sends no replay.
//
//nolint:paralleltest // replaces the store and minimega
func TestStartPlaybackStopsWithItsContext(t *testing.T) {
	useExperiment(t, startTime, vmNode("web"))

	fake := vncFake()
	fake.Files = []string{recordingDir + "a.kb"}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	received := useVNCHandler(t, func(cmd mmtest.Command) []*minicli.Response {
		if strings.HasPrefix(cmd.Base, "file list") {
			cancel()
		}

		return fake.Handle(cmd)
	})

	if err := vm.StartPlayback(ctx, testExp, "web", "recordings/a.kb"); !errors.Is(err, context.Canceled) {
		t.Errorf("StartPlayback() with a context that ends = %v, want %v", err, context.Canceled)
	}

	if changes := vncChanges(received()); len(changes) > 0 {
		t.Errorf("StartPlayback() with a context that ends sent %q, want no change", changes)
	}
}
