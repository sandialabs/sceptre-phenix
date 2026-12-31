package mm

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"
)

// registerVNCPatterns registers the patterns of the vnc record and play commands, record with its options as a list.
//
//nolint:gochecknoglobals // minicli's handlers are global; register them once
var registerVNCPatterns = sync.OnceFunc(func() {
	minicli.MustRegister(&minicli.Handler{Patterns: []string{
		"vnc <record,> <kb,fb> <vm name> <filename> [option]...",
		"vnc <play,> <vm name> <filename>",
	}})
})

// vncFuzzSafe matches relative paths and VM names that minimega takes as one argument.
var vncFuzzSafe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)

// checkVNCRefusal fails the test for a refusal that wraps no error of an invalid value, or that is of plain values.
func checkVNCRefusal(t *testing.T, call string, err error, plain bool) {
	t.Helper()

	if !errors.Is(err, ErrInvalidRecordingOption) && !errors.Is(err, ErrUnsafeArg) {
		t.Fatalf("%s error = %v, want %v or %v", call, err, ErrInvalidRecordingOption, ErrUnsafeArg)
	}

	if plain {
		t.Fatalf("%s error = %v, want plain values taken", call, err)
	}
}

// FuzzVNCRecordCommand checks the vnc record command against minimega's own command parser: an accepted command reaches
// the handler as the kind, the VM, the file and the size limit that phenix asked for, each one argument that minimega
// neither expands nor fetches. A refused command wraps ErrInvalidRecordingOption or ErrUnsafeArg.
func FuzzVNCRecordCommand(f *testing.F) {
	registerVNCPatterns()

	const file = "exp/files/recordings/web-20260929-153012.fb"

	// the options of TestStartVNCRecording
	for _, seed := range []struct {
		kind, vm, file string
		maxSize        int64
		limit          bool
	}{
		{"fb", "web", file, 10240, true},
		{"fb", "web", file, 10240, false},
		{"fb", "web", file, 0, true},
		{"kb", "web", "exp/files/recordings/web.kb", 10240, true},
		{"x", "web", file, 0, true},
		{"fb", "web", "/" + file, 0, true},
		{"fb", "web", "", 0, true},
		{"fb", "web", "exp/files/a b.fb", 0, true},
		{"kb", "web", "$HOME.kb", 0, true},
		{"kb", "web", "http://a/b.kb", 0, true},
		{"kb", "web 1", "a.kb", 0, true},
		{"kb", "${VM}", "a#b.kb", -1, true},
		{"fb", "maxsize=1", "maxsize=1", 1, true},
	} {
		f.Add(seed.kind, seed.vm, seed.file, seed.maxSize, seed.limit)
	}

	f.Fuzz(func(t *testing.T, kind, vm, file string, maxSize int64, limit bool) {
		known := kind == RecordingScreen || kind == RecordingKeyboard

		command, err := vncRecordCommand(
			NewOptions(RecordingKind(kind), VMName(vm), RecordingFile(file), RecordingMaxSize(maxSize)), limit,
		)
		if err != nil {
			checkVNCRefusal(t, "vncRecordCommand()", err, known && vncFuzzSafe.MatchString(vm) && vncFuzzSafe.MatchString(file))

			return
		}

		if !known {
			t.Fatalf("vncRecordCommand() with the kind %q = %q, want an error", kind, command)
		}

		cmd, err := minicli.Compile(command)
		if err != nil || cmd == nil {
			t.Fatalf("vncRecordCommand() = %q, which minimega does not take (error %v)", command, err)
		}

		if !cmd.BoolArgs["record"] || !cmd.BoolArgs[kind] {
			t.Errorf("vncRecordCommand() = %q, which minimega reads with the choices %v, want record and %s",
				command, cmd.BoolArgs, kind)
		}

		if diff := cmp.Diff(map[string]string{"vm": vm, "filename": file}, cmd.StringArgs); diff != "" {
			t.Errorf("vncRecordCommand() = %q arguments as minimega reads them mismatch (-want +got):\n%s", command, diff)
		}

		var want []string
		if limit && kind == RecordingScreen && maxSize > 0 {
			want = append(want, "maxsize="+strconv.FormatInt(maxSize, 10)+"M")
		}

		if diff := cmp.Diff(want, cmd.ListArgs["option"]); diff != "" {
			t.Errorf("vncRecordCommand() = %q options as minimega reads them mismatch (-want +got):\n%s", command, diff)
		}

		if err := ValidateUnexpanded(command); err != nil {
			t.Errorf("vncRecordCommand() = %q, which minimega changes: %v", command, err)
		}
	})
}

// FuzzVNCPlayCommand checks the vnc play command as FuzzVNCRecordCommand does: an accepted command reaches the handler
// as the VM and the file: URL that minimega takes apart to exactly the path that phenix asked for.
func FuzzVNCPlayCommand(f *testing.F) {
	registerVNCPatterns()

	for _, seed := range [][2]string{
		{"web", "exp/files/recordings/a.kb"},
		{"web", "exp/files/a%2fb:c.kb"},
		{"web", "exp/files/a.kb?x"},
		{"web", "exp/files/a b.kb"},
		{"web", "exp/files/$HOME.kb"},
		{"web", "exp/files/a#b.kb"},
		{"web", "/etc/a.kb"},
		{"web", ""},
		{"web", "file:a.kb"},
		{"web 1", "a.kb"},
		{"", "a.kb"},
	} {
		f.Add(seed[0], seed[1])
	}

	f.Fuzz(func(t *testing.T, vm, file string) {
		command, err := vncPlayCommand(NewOptions(VMName(vm), RecordingFile(file)))
		if err != nil {
			checkVNCRefusal(t, "vncPlayCommand()", err, vncFuzzSafe.MatchString(vm) && vncFuzzSafe.MatchString(file))

			return
		}

		cmd, err := minicli.Compile(command)
		if err != nil || cmd == nil {
			t.Fatalf("vncPlayCommand() = %q, which minimega does not take (error %v)", command, err)
		}

		if diff := cmp.Diff(map[string]string{"vm": vm, "filename": "file:" + file}, cmd.StringArgs); diff != "" {
			t.Errorf("vncPlayCommand() = %q arguments as minimega reads them mismatch (-want +got):\n%s", command, diff)
		}

		if u, err := url.Parse(cmd.StringArgs["filename"]); err != nil || u.Scheme != "file" || u.Opaque != file {
			t.Errorf("vncPlayCommand() = %q, whose file minimega fetches as %+v (error %v), want %q", command, u, err, file)
		}

		if expanded := os.Expand(command, func(string) string { return "<env>" }); expanded != command {
			t.Errorf("vncPlayCommand() = %q, which minimega expands to %q", command, expanded)
		}
	})
}

// FuzzVNCRow checks the reading of one row of minimega's vnc listing: at most one entry with the values of the row, a
// recording that counts as written unless minimega closed its file, and no playback for a paste.
func FuzzVNCRow(f *testing.F) {
	const file = "/phenix/images/exp/files/recordings/a.kb"

	for _, typ := range []string{"record fb", "record kb", "playback kb", "stream fb", ""} {
		for _, listed := range []string{"1m5s", "PAUSED", "FULL", "ENDED", "7s remaining", " remaining", "", "-1", "full"} {
			f.Add(typ, listed, file)
		}

		f.Add(typ, "7s remaining", "/tmp/minimega/mm_vnc_123")
	}

	f.Fuzz(func(t *testing.T, typ, listed, file string) {
		var list VNCRecordings

		vncRow(map[string]string{"name": "web", "type": typ, "time": listed, "filename": file, hostColumn: "head"}, &list)

		kind, isRecording := strings.CutPrefix(typ, "record ")
		isRecording = isRecording && (kind == RecordingScreen || kind == RecordingKeyboard)
		paste := strings.HasPrefix(filepath.Base(file), "mm_vnc_")

		if got := len(list.Recordings); got > 1 || (got == 1) != isRecording {
			t.Fatalf("vncRow(%q, %q, %q) recordings = %+v, want one: %t", typ, listed, file, list.Recordings, isRecording)
		}

		if got, want := len(list.Playbacks), typ == "playback kb" && !paste; got > 1 || (got == 1) != want {
			t.Fatalf("vncRow(%q, %q, %q) playbacks = %+v, want one: %t", typ, listed, file, list.Playbacks, want)
		}

		for _, r := range list.Recordings {
			if want := listed != "FULL" && listed != "ENDED"; r.Writing() != want {
				t.Errorf("vncRow(%q, %q, %q) recording %+v counts as written: %t, want %t", typ, listed, file, r, !want, want)
			}

			_, err := time.ParseDuration(listed)
			if r.VM != "web" || r.Kind != kind || r.Filepath != file || r.Host != "head" || (r.Elapsed != nil) != (err == nil) {
				t.Errorf("vncRow(%q, %q, %q) recording = %+v, want the values of the row", typ, listed, file, r)
			}
		}

		for _, p := range list.Playbacks {
			if p.VM != "web" || p.Filepath != file || p.Host != "head" || p.Paused != (listed == "PAUSED") ||
				p.Remaining != nil && !strings.HasSuffix(listed, " remaining") {
				t.Errorf("vncRow(%q, %q, %q) playback = %+v, want the values of the row", typ, listed, file, p)
			}
		}
	})
}
