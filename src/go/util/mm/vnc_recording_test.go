package mm

import (
	"context"
	"errors"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"
	"pgregory.net/rapid"

	"phenix/util/mm/mmtest"
)

// registerVNCPatterns registers minimega's vnc command patterns (cmd/minimega/vnc_cli.go of minimega 3.4.0), so that
// tests check the commands phenix writes with minimega's own parser.
var registerVNCPatterns = sync.OnceFunc(func() {
	minicli.MustRegister(&minicli.Handler{Patterns: []string{
		"vnc <record,> <kb,fb> <vm name> <filename>",
		"vnc <stop,> <kb,fb> <vm name>",
	}})
	minicli.MustRegister(&minicli.Handler{Patterns: []string{
		"vnc <play,> <vm target> <filename>",
		"vnc <stop,> <vm target>",
	}})
})

// vncTestFile is a recording file as phenix names it, relative to minimega's files directory.
const vncTestFile = "exp/vnc/web/20261128T093015.250Z.kb"

func TestValidateVNCName(t *testing.T) {
	t.Parallel()

	for name, ok := range map[string]bool{
		"web": true, "web-01": true, "Web_1.local": true, "9lives": true, strings.Repeat("a", 128): true,
		"": false, "all": false, ".hidden": false, "..": false, "-flag": false, "_x": false, "a/b": false,
		"a b": false, "a,b": false, "a[1-2]": false, "a*": false, "a$b": false, `a"b`: false, "a\nb": false,
		"ünï": false, strings.Repeat("a", 129): false, "a:b": false,
	} {
		err := ValidateVNCName(name)
		if got := err == nil; got != ok {
			t.Errorf("ValidateVNCName(%q) = %v, want ok %v", name, err, ok)
		}

		if err != nil && !errors.Is(err, ErrInvalidVNCRecording) {
			t.Errorf("ValidateVNCName(%q) = %v, want an error wrapping ErrInvalidVNCRecording", name, err)
		}
	}
}

// An accepted name is one plain path part that sh reads as one word, and that minimega's parser gives the
// handler as exactly the VM name and the file name of a vnc record command.
func TestValidateVNCNameProperties(t *testing.T) { //nolint:paralleltest // minicli's registry is global
	registerVNCPatterns()

	rapid.Check(t, func(t *rapid.T) {
		special := rapid.SampledFrom([]rune("./-_ ,[]*$\"'#\\\nall"))
		name := rapid.StringOf(rapid.OneOf(special, rapid.Rune(), rapid.SampledFrom([]rune("aZ09")))).Draw(t, "name")

		if ValidateVNCName(name) != nil {
			return
		}

		if path.Clean(name) != name || strings.Contains(name, "/") || name == "." || name == ".." {
			t.Fatalf("ValidateVNCName(%q) accepted a name that is not one path part", name)
		}

		if ValidateShellWord(name) != nil || ValidateArg(name) != nil {
			t.Fatalf("ValidateVNCName(%q) accepted a name that is not one plain word", name)
		}

		command, err := vncRecordCommand(VNCKeyboard, name, "exp/vnc/"+name+"/f.kb")
		if err != nil {
			t.Fatalf("vncRecordCommand(%q) = %v", name, err)
		}

		cmd, err := minicli.Compile(command)
		if err != nil || cmd == nil || cmd.StringArgs["vm"] != name ||
			cmd.StringArgs["filename"] != "exp/vnc/"+name+"/f.kb" || !cmd.BoolArgs["kb"] {
			t.Fatalf("minimega reads %q as %#v (error %v)", command, cmd, err)
		}
	})
}

func TestVNCRecordCommand(t *testing.T) { //nolint:paralleltest // minicli's registry is global
	registerVNCPatterns()

	for name, tc := range map[string]struct {
		typ, vm, file string
		want          string
	}{
		"a keyboard recording": {
			typ: VNCKeyboard, vm: "web", file: vncTestFile, want: "vnc record kb web " + vncTestFile,
		},
		"a framebuffer recording": {
			typ: VNCFramebuffer, vm: "web", file: "exp/vnc/web/a.fb", want: "vnc record fb web exp/vnc/web/a.fb",
		},
		"another type":           {typ: "ss", vm: "web", file: vncTestFile},
		"a VM target":            {typ: VNCKeyboard, vm: "web[1-3]", file: vncTestFile},
		"every VM":               {typ: VNCKeyboard, vm: "all", file: vncTestFile},
		"an absolute file":       {typ: VNCKeyboard, vm: "web", file: "/etc/passwd"},
		"a parent folder":        {typ: VNCKeyboard, vm: "web", file: "exp/files/../../x.kb"},
		"a file with a space":    {typ: VNCKeyboard, vm: "web", file: "exp/files/a b.kb"},
		"a file with a variable": {typ: VNCKeyboard, vm: "web", file: "exp/files/$HOME.kb"},
		"no file":                {typ: VNCKeyboard, vm: "web", file: ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := vncRecordCommand(tc.typ, tc.vm, tc.file)

			if tc.want == "" {
				if !errors.Is(err, ErrInvalidVNCRecording) {
					t.Fatalf("vncRecordCommand(%q, %q, %q) = %q, %v, want an error wrapping ErrInvalidVNCRecording",
						tc.typ, tc.vm, tc.file, got, err)
				}

				return
			}

			if err != nil || got != tc.want {
				t.Fatalf("vncRecordCommand(%q, %q, %q) = %q, %v, want %q", tc.typ, tc.vm, tc.file, got, err, tc.want)
			}

			cmd, err := minicli.Compile(got)
			if err != nil || cmd == nil || cmd.StringArgs["vm"] != tc.vm || cmd.StringArgs["filename"] != tc.file ||
				!cmd.BoolArgs[tc.typ] {
				t.Errorf("minimega reads %q as %#v (error %v)", got, cmd, err)
			}
		})
	}
}

func TestParseVNCActivities(t *testing.T) {
	t.Parallel()

	rows := []map[string]string{
		{"host": "compute1", "name": "web", "type": "record kb", "time": "1m2.5s", "filename": "/phenix/images/" + vncTestFile},
		{"host": "compute1", "name": "web", "type": "playback kb", "time": "PAUSED", "filename": "/x.kb"},
		{"host": "compute2", "name": "db", "type": "playback kb", "time": "4s remaining", "filename": "N/A"},
		{"host": "compute2", "name": " ", "type": "record fb"},
	}

	want := []VNCActivity{
		{Host: "compute1", VM: "web", Kind: VNCRecordKeyboard, Time: "1m2.5s", File: "/phenix/images/" + vncTestFile},
		{Host: "compute1", VM: "web", Kind: VNCPlaybackKeyboard, Time: "PAUSED", File: "/x.kb"},
		{Host: "compute2", VM: "db", Kind: VNCPlaybackKeyboard, Time: "4s remaining", File: "N/A"},
	}

	got := parseVNCActivities(rows)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("parseVNCActivities() mismatch (-want +got):\n%s", diff)
	}

	if tp, ok := got[0].Recording(); !ok || tp != VNCKeyboard {
		t.Errorf("%+v.Recording() = %q, %v, want kb, true", got[0], tp, ok)
	}

	if !got[1].Paused() || got[2].Paused() || !got[2].Playback() {
		t.Errorf("Paused() and Playback() of %+v and %+v are wrong", got[1], got[2])
	}
}

// vncFake answers the vnc commands of a test: list rows for `vnc` and `vm info`, and the errors of the commands whose
// base starts with a key of fail.
func vncFake(list []map[string]string, fail map[string]string) mmtest.Handler {
	return func(cmd mmtest.Command) []*minicli.Response {
		for prefix, msg := range fail {
			if strings.HasPrefix(cmd.Base, prefix) {
				return []*minicli.Response{mmtest.Error("compute1", msg)}
			}
		}

		if cmd.Base == vncListCmd {
			header := []string{"name", "type", "time", "filename"}
			resp := mmtest.Tabular("compute1", header)

			for _, row := range list {
				resp.Tabular = append(resp.Tabular, []string{row["name"], row["type"], row["time"], row["filename"]})
			}

			return []*minicli.Response{resp}
		}

		if cmd.Base == vmInfoCmd {
			return []*minicli.Response{mmtest.Tabular("compute1", []string{"name", "state"}, []string{"web", "RUNNING"})}
		}

		return nil
	}
}

// vncCommands is the bases of the vnc and shell commands among cmds, the head node's own lookups left out.
func vncCommands(cmds []mmtest.Command) []string {
	var bases []string

	for _, cmd := range cmds {
		if strings.HasPrefix(cmd.Base, "vnc") || strings.HasPrefix(cmd.Base, "mesh send compute1 shell") {
			bases = append(bases, cmd.Namespace+": "+cmd.Base)
		}
	}

	return bases
}

func TestStartVNCRecording(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	const (
		reserve = iota
		record
		remove
	)

	// the shell commands go to the host without a namespace
	commands := func(full string) []string {
		return []string{
			reserve: ": mesh send compute1 shell sh -c \"mkdir -p " + path.Dir(full) + " || exit 100; set -C && : > " +
				full + " || exit 101\"",
			record: "exp: vnc record kb web " + vncTestFile,
			remove: ": mesh send compute1 shell sh -c \"[ -s " + full + " ] || rm -f " + full + "\"",
		}
	}

	for name, tc := range map[string]struct {
		fail    map[string]string
		want    []int
		wantErr error
	}{
		"reserves the file and starts the recording": {
			want: []int{reserve, record},
		},
		"refuses a file that exists": {
			fail:    map[string]string{"mesh send compute1 shell sh -c \"mkdir": "exit status 101"},
			want:    []int{reserve},
			wantErr: ErrVNCRecordingExists,
		},
		"removes the empty file when minimega already records the VM": {
			fail:    map[string]string{"vnc record": "kb recording for web already running"},
			want:    []int{reserve, record, remove},
			wantErr: ErrVNCRecordingRunning,
		},
		"removes the empty file when minimega has no such VM": {
			fail:    map[string]string{"vnc record": "vm not found: web"},
			want:    []int{reserve, record, remove},
			wantErr: ErrVMNotFound,
		},
	} {
		t.Run(name, func(t *testing.T) {
			received := useFakeMinimega(t, vncFake(nil, tc.fail))

			err := StartVNCRecording(context.Background(), "exp", "compute1", "web", VNCKeyboard, vncTestFile)

			switch {
			case tc.wantErr == nil && err != nil:
				t.Fatalf("StartVNCRecording() = %v, want nil", err)
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
				t.Fatalf("StartVNCRecording() = %v, want an error wrapping %v", err, tc.wantErr)
			}

			all := commands(GetMMFullPath(vncTestFile))
			want := make([]string, 0, len(tc.want))

			for _, i := range tc.want {
				want = append(want, all[i])
			}

			if diff := cmp.Diff(want, vncCommands(received())); diff != "" {
				t.Errorf("StartVNCRecording() commands mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A start refuses what phenix would not write into the commands before it sends any.
func TestStartVNCRecordingRefusesUnsafeValues(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	for name, args := range map[string][4]string{
		"a VM target":       {"exp", "compute1", "web,db", vncTestFile},
		"a host with space": {"exp", "compute 1", "web", vncTestFile},
		"a namespace quote": {`ex"p`, "compute1", "web", vncTestFile},
		"an absolute file":  {"exp", "compute1", "web", "/tmp/x.kb"},
	} {
		t.Run(name, func(t *testing.T) {
			received := useFakeMinimega(t, vncFake(nil, nil))

			if err := StartVNCRecording(context.Background(), args[0], args[1], args[2], VNCKeyboard, args[3]); err == nil {
				t.Fatalf("StartVNCRecording(%q) = nil, want an error", args)
			}

			if got := vncCommands(received()); len(got) != 0 {
				t.Errorf("StartVNCRecording(%q) sent %q, want nothing", args, got)
			}
		})
	}
}

func TestStopVNCRecording(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	received := useFakeMinimega(t, vncFake(nil, map[string]string{"vnc stop fb": "fb recording web not found"}))

	if err := StopVNCRecording(context.Background(), "exp", "web", VNCKeyboard); err != nil {
		t.Errorf("StopVNCRecording(kb) = %v, want nil", err)
	}

	if err := StopVNCRecording(context.Background(), "exp", "web", VNCFramebuffer); !errors.Is(err,
		ErrVNCRecordingNotRunning) {
		t.Errorf("StopVNCRecording(fb) = %v, want an error wrapping ErrVNCRecordingNotRunning", err)
	}

	want := []string{"exp: vnc stop kb web", "exp: vnc stop fb web"}
	if diff := cmp.Diff(want, vncCommands(received())); diff != "" {
		t.Errorf("StopVNCRecording() commands mismatch (-want +got):\n%s", diff)
	}
}

func TestVNCPlayback(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	registerVNCPatterns()

	received := useFakeMinimega(t, vncFake(nil, map[string]string{
		"vnc play db":  "kb playback db already playing",
		"vnc stop db":  "kb playback not found for db",
		"vnc play app": "vm not found: app",
	}))

	ctx := context.Background()

	if err := StartVNCPlayback(ctx, "exp", "web", vncTestFile); err != nil {
		t.Errorf("StartVNCPlayback(web) = %v, want nil", err)
	}

	if err := StartVNCPlayback(ctx, "exp", "db", vncTestFile); !errors.Is(err, ErrVNCPlaybackRunning) {
		t.Errorf("StartVNCPlayback(db) = %v, want an error wrapping ErrVNCPlaybackRunning", err)
	}

	if err := StartVNCPlayback(ctx, "exp", "app", vncTestFile); !errors.Is(err, ErrVMNotFound) {
		t.Errorf("StartVNCPlayback(app) = %v, want an error wrapping ErrVMNotFound", err)
	}

	if err := StopVNCPlayback(ctx, "exp", "web"); err != nil {
		t.Errorf("StopVNCPlayback(web) = %v, want nil", err)
	}

	if err := StopVNCPlayback(ctx, "exp", "db"); !errors.Is(err, ErrVNCPlaybackNotRunning) {
		t.Errorf("StopVNCPlayback(db) = %v, want an error wrapping ErrVNCPlaybackNotRunning", err)
	}

	if err := StartVNCPlayback(ctx, "exp", "all", vncTestFile); !errors.Is(err, ErrInvalidVNCRecording) {
		t.Errorf("StartVNCPlayback(all) = %v, want an error wrapping ErrInvalidVNCRecording", err)
	}

	want := []string{
		"exp: vnc play web " + vncTestFile, "exp: vnc play db " + vncTestFile, "exp: vnc play app " + vncTestFile,
		"exp: vnc stop web", "exp: vnc stop db",
	}

	got := vncCommands(received())
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("playback commands mismatch (-want +got):\n%s", diff)
	}

	// minimega's parser takes the stop of a playback as one, not as a recording stop
	for _, base := range []string{"vnc stop web", "vnc play web " + vncTestFile} {
		cmd, err := minicli.Compile(base)
		if err != nil || cmd == nil || cmd.StringArgs["vm"] != "web" || cmd.BoolArgs["kb"] {
			t.Errorf("minimega reads %q as %#v (error %v)", base, cmd, err)
		}
	}
}

func TestGetVNCActivities(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	list := []map[string]string{
		{"name": "web", "type": "record fb", "time": "3s", "filename": "/phenix/images/exp/vnc/web/a.fb"},
	}

	received := useFakeMinimega(t, vncFake(list, nil))

	got, err := GetVNCActivities(context.Background(), "exp")
	if err != nil {
		t.Fatalf("GetVNCActivities() = %v", err)
	}

	want := []VNCActivity{
		{Host: "compute1", VM: "web", Kind: VNCRecordFramebuffer, Time: "3s", File: "/phenix/images/exp/vnc/web/a.fb"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("GetVNCActivities() mismatch (-want +got):\n%s", diff)
	}

	if n := mmtest.Count(received(), vncListCmd); n != 1 {
		t.Errorf("GetVNCActivities() sent %d vnc commands, want 1", n)
	}

	// a listing that fails is an error, never an empty success
	useFakeMinimega(t, vncFake(nil, map[string]string{vncListCmd: "boom"}))

	if got, err := GetVNCActivities(context.Background(), "exp"); err == nil {
		t.Errorf("GetVNCActivities() = %v, nil, want an error", got)
	}
}

func TestGetVNCTarget(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	useFakeMinimega(t, vncFake(nil, nil))

	got, err := GetVNCTarget(context.Background(), "exp", "web")
	if err != nil {
		t.Fatalf("GetVNCTarget() = %v", err)
	}

	if want := (VNCTarget{Host: "compute1", State: "RUNNING"}); got != want || !got.Live() {
		t.Errorf("GetVNCTarget() = %+v, want %+v, live", got, want)
	}

	useFakeMinimega(t, func(mmtest.Command) []*minicli.Response { return nil })

	if _, err := GetVNCTarget(context.Background(), "exp", "web"); !errors.Is(err, ErrVMNotFound) {
		t.Errorf("GetVNCTarget() of a VM minimega lacks = %v, want an error wrapping ErrVMNotFound", err)
	}

	for state, live := range map[string]bool{"RUNNING": true, "PAUSED": true, "QUIT": false, "ERROR": false, "": false} {
		if got := (VNCTarget{State: state}).Live(); got != live {
			t.Errorf("VNCTarget{State: %q}.Live() = %v, want %v", state, got, live)
		}
	}
}

// A listing keeps the files of the folder, with their nodes, and drops folders, other paths and bad sizes.
func TestParseVNCFiles(t *testing.T) {
	t.Parallel()

	rows := []map[string]string{
		{hostColumn: "compute1", "dir": "", "name": "exp/vnc/web/20261128T093015.250Z.kb", "size": "120"},
		{hostColumn: "compute1", "dir": "<dir>", "name": "exp/vnc/web", "size": "4096"},
		{hostColumn: "head", "dir": "", "name": "exp/vnc/web/20261128T093015.250Z.kb", "size": "40"},
		{hostColumn: "head", "dir": "", "name": "exp/vnc/../files/a.pcap", "size": "1"},
		{hostColumn: "head", "dir": "", "name": "exp/files/vnc/web/x.kb", "size": "1"},
		{hostColumn: "head", "dir": "", "name": "exp/vnc/web/y.kb", "size": "-1"},
		{hostColumn: "head", "dir": "", "name": "exp/vnc/web/z.kb", "size": "x"},
	}

	want := []VNCFile{
		{Host: "compute1", Path: "exp/vnc/web/20261128T093015.250Z.kb", Size: 120},
		{Host: "head", Path: "exp/vnc/web/20261128T093015.250Z.kb", Size: 40},
	}

	if diff := cmp.Diff(want, parseVNCFiles("exp/vnc/", rows)); diff != "" {
		t.Errorf("parseVNCFiles() mismatch (-want +got):\n%s", diff)
	}
}

// A listing asks the mesh and the head node for the experiment's folder only.
func TestGetVNCRecordingFilesNames(t *testing.T) {
	t.Parallel()

	for _, bad := range [][2]string{{"all", "vnc"}, {"exp", "../files"}, {"exp/x", "vnc"}, {"exp", ""}} {
		if _, err := GetVNCRecordingFiles(context.Background(), bad[0], bad[1]); !errors.Is(err, ErrInvalidVNCRecording) {
			t.Errorf("GetVNCRecordingFiles(%q, %q) = %v, want an error wrapping ErrInvalidVNCRecording", bad[0], bad[1], err)
		}
	}
}

// The digest of a recording file comes from sha256sum on its node, which must print a SHA-256 digest.
func TestVNCFileDigest(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	const digest = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

	full := GetMMFullPath(vncTestFile)
	command := "mesh send compute1 shell sha256sum -b -- " + full

	for name, tc := range map[string]struct {
		out     string
		want    string
		wantErr bool
	}{
		"the digest":             {out: digest + " *" + full + "\n", want: digest},
		"output that is not one": {out: "sha256sum: " + full + ": No such file or directory\n", wantErr: true},
		"an uppercase digest":    {out: strings.ToUpper(digest) + " *" + full + "\n", wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == command {
					return []*minicli.Response{mmtest.Text("compute1", tc.out)}
				}

				return nil
			})

			got, err := VNCFileDigest(context.Background(), "compute1", vncTestFile)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("VNCFileDigest() = %q, %v, want %q (error %v)", got, err, tc.want, tc.wantErr)
			}

			if n := mmtest.Count(received(), command); n != 1 {
				t.Errorf("VNCFileDigest() sent %q %d times, want once", command, n)
			}
		})
	}
}

// A copy is removed from one node with rm -f, and a path phenix would not write into a shell command is refused.
func TestRemoveVNCFile(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	received := useFakeMinimega(t, func(mmtest.Command) []*minicli.Response { return nil })

	if err := RemoveVNCFile("compute1", vncTestFile); err != nil {
		t.Fatalf("RemoveVNCFile() = %v", err)
	}

	want := []string{": mesh send compute1 shell rm -f -- " + GetMMFullPath(vncTestFile)}
	if diff := cmp.Diff(want, vncCommands(received())); diff != "" {
		t.Errorf("RemoveVNCFile() commands mismatch (-want +got):\n%s", diff)
	}

	for _, bad := range []string{"/etc/passwd", "exp/../files/a.kb", "exp/vnc/web/a b.kb", "exp/vnc/web/$(id).kb"} {
		if err := RemoveVNCFile("compute1", bad); !errors.Is(err, ErrInvalidVNCRecording) {
			t.Errorf("RemoveVNCFile(%q) = %v, want an error wrapping ErrInvalidVNCRecording", bad, err)
		}

		if _, err := VNCFileDigest(context.Background(), "compute1", bad); !errors.Is(err, ErrInvalidVNCRecording) {
			t.Errorf("VNCFileDigest(%q) = %v, want an error wrapping ErrInvalidVNCRecording", bad, err)
		}
	}
}
