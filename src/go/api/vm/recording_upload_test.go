package vm_test

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/api/experiment"
	"phenix/api/vm"
	"phenix/util/common"
	"phenix/util/file"
	"phenix/util/mm/mmtest"
)

// gzipData is the start of a screen recording.
const gzipData = "\x1f\x8bscreen"

// useRecordingsDir points the headnode's files at a temporary tree that holds files (name: contents) in the recordings
// folder of testExp, and returns a function that reads the files that are there.
func useRecordingsDir(t *testing.T, files map[string]string) func() map[string]string {
	t.Helper()

	base := t.TempDir()

	original := common.PhenixBase
	common.PhenixBase = base //nolint:reassign // point at a temporary tree

	t.Cleanup(func() { common.PhenixBase = original }) //nolint:reassign // restore

	dir := filepath.Join(base, "images", recordingDir)

	for name, contents := range files {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return func() map[string]string {
		t.Helper()

		got := map[string]string{}

		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}

			data, err := os.ReadFile(p)
			rel, _ := filepath.Rel(dir, p)
			got[rel] = string(data)

			return err
		})
		if err != nil {
			t.Fatal(err)
		}

		return got
	}
}

// uploads is the next function of an upload of files.
func uploads(files ...vm.RecordingFile) func() (vm.RecordingFile, error) {
	return func() (vm.RecordingFile, error) {
		if len(files) == 0 {
			return vm.RecordingFile{}, io.EOF
		}

		next := files[0]
		files = files[1:]

		return next, nil
	}
}

// upload is a file to upload with contents.
func upload(name, contents string) vm.RecordingFile {
	return vm.RecordingFile{Name: name, Data: strings.NewReader(contents)}
}

// wantOnlyFileLists fails the test if the minimega got another command than file list, or one with a namespace, which
// would make the namespace of a stopped experiment again.
func wantOnlyFileLists(t *testing.T, received []mmtest.Command) {
	t.Helper()

	for _, cmd := range received {
		isList := strings.HasPrefix(cmd.Base, "file list ") || strings.HasPrefix(cmd.Base, "mesh send all file list ")
		if !isList || cmd.Namespace != "" {
			t.Errorf("the upload sent %q, want only file list commands with no namespace", cmd.Raw)
		}
	}
}

// An upload saves its files as they are, in a running and in a stopped experiment, and the list of the recordings has
// them. A file at exactly the limit fits.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordings(t *testing.T) {
	const mib = 1 << 20

	large := gzipData + strings.Repeat("x", mib-len(gzipData))

	for name, started := range map[string]string{"a running experiment": startTime, "a stopped experiment": ""} {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, started, vmNode("web"))

			fake := vncFake()
			received := useVNC(t, fake)
			files := useRecordingsDir(t, nil)

			// the listing from before the upload, which the upload makes stale
			listRecordingFiles(t)

			before := len(received())

			got, err := vm.UploadRecordings(testExp, vm.RecordingOptions{MaxSizeMiB: 1}, uploads(
				upload("demo.kb", "0:KeyEvent,true,a\n"), upload("web-20260929-153012.fb", large), upload("0.a_b-c.kb", ""),
			))
			if err != nil {
				t.Fatalf("UploadRecordings() error = %v", err)
			}

			want := []vm.UploadedRecording{
				{Path: "recordings/demo.kb", Size: 18}, {Path: "recordings/web-20260929-153012.fb", Size: mib},
				{Path: "recordings/0.a_b-c.kb", Size: 0},
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("UploadRecordings() mismatch (-want +got):\n%s", diff)
			}

			wantFiles := map[string]string{
				"demo.kb": "0:KeyEvent,true,a\n", "web-20260929-153012.fb": large, "0.a_b-c.kb": "",
			}
			if diff := cmp.Diff(wantFiles, files()); diff != "" {
				t.Errorf("files after UploadRecordings() mismatch (-want +got):\n%s", diff)
			}

			wantOnlyFileLists(t, received()[before:])

			fake.Files = []string{recordingDir + "demo.kb"}

			list, _, err := vm.ExperimentRecordings(t.Context(), testExp)
			if err != nil {
				t.Fatalf("ExperimentRecordings() error = %v", err)
			}

			listed := []vm.Recording{{
				Path: "recordings/demo.kb", Name: "demo.kb", Type: "keyboard", State: "stopped", Size: seconds(2048),
				Modified: "2026-09-29T15:31:12Z",
			}}
			if diff := cmp.Diff(listed, list.Recordings); diff != "" {
				t.Errorf("recordings after the upload mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// An uploaded file whose name has the form of a recording name gets the start time of that name as its modification
// time. Another file keeps the time of the upload.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsSetsTheTime(t *testing.T) {
	useExperiment(t, "", vmNode("web"))
	useVNC(t, vncFake())
	useRecordingsDir(t, nil)

	recorded := time.Date(2026, time.September, 29, 15, 30, 12, 0, time.UTC)
	before := time.Now().Truncate(time.Second) // a file system can keep whole seconds only

	if _, err := vm.UploadRecordings(testExp, vm.RecordingOptions{}, uploads(
		upload("web-20260929-153012.kb", "x"), upload("web-20260929-153012_2.fb", gzipData), upload("login-setup.kb", "x"),
		upload("web-20261329-153012.kb", "x"), upload("web-00010102-030405.kb", "x"),
		upload("web-19691231-235959.kb", "x"), upload("web-23000101-000000.kb", "x"),
	)); err != nil {
		t.Fatalf("UploadRecordings() error = %v", err)
	}

	for name, isRecording := range map[string]bool{
		"web-20260929-153012.kb": true, "web-20260929-153012_2.fb": true, "login-setup.kb": false,
		"web-20261329-153012.kb": false, // no such month
		"web-00010102-030405.kb": false, // a year that no file time can hold
		"web-19691231-235959.kb": false, // before 1970, which some file systems change
		"web-23000101-000000.kb": false, // past the nanoseconds of 64 bits
	} {
		info, err := os.Stat(filepath.Join(common.PhenixBase, "images", recordingDir, name))
		if err != nil {
			t.Fatal(err)
		}

		switch got := info.ModTime(); {
		case isRecording && !got.Equal(recorded):
			t.Errorf("the modification time of the uploaded %s = %v, want %v", name, got.UTC(), recorded)
		case !isRecording && got.Before(before):
			t.Errorf("the modification time of the uploaded %s = %v, want the time of the upload, from %v", name, got, before)
		}
	}
}

// readerFunc is the Read of a source.
type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// An upload whose file cannot get the time of its name fails, and leaves no file.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsRemovesFileWithoutTime(t *testing.T) {
	useExperiment(t, "", vmNode("web"))
	useVNC(t, vncFake())
	useRecordingsDir(t, nil)

	saved := filepath.Join(common.PhenixBase, "images", recordingDir, "web-20260929-153012.kb")

	// a link to a missing file takes the place of the file: it has no time to set, and can be removed
	data := readerFunc(func([]byte) (int, error) {
		if err := errors.Join(os.Remove(saved), os.Symlink(saved+".missing", saved)); err != nil {
			t.Error(err)
		}

		return 0, io.EOF
	})

	got, err := vm.UploadRecordings(
		testExp, vm.RecordingOptions{}, uploads(vm.RecordingFile{Name: filepath.Base(saved), Data: data}),
	)
	if !errors.Is(err, fs.ErrNotExist) || len(got) != 0 {
		t.Fatalf("UploadRecordings() = %v, %v, want none and %v", got, err, fs.ErrNotExist)
	}

	if strings.Contains(err.Error(), common.PhenixBase) {
		t.Errorf("UploadRecordings() error = %v, want none with the path %s", err, common.PhenixBase)
	}

	if _, err := os.Lstat(saved); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the file after the failed upload: %v, want %v", err, fs.ErrNotExist)
	}
}

// uploadNames are names of files, with whether an upload takes them.
func uploadNames() map[string]bool {
	return map[string]bool{
		"demo.kb": true, "demo.fb": true, "0.kb": true, "web-20260929-153012_2.fb": true, "a..kb": true, "A.b_c-d.kb": true,
		"mm_vnc.kb": true, "a_mm_vnc_.kb": true,
		strings.Repeat("a", 252) + ".kb": true,

		"../x.kb": false, "a/b.kb": false, `..\x.kb`: false, "$HOME.kb": false, "a b.kb": false, "x.KB": false, "x.txt": false,
		"x.kb.gz": false, ".kb": false, "-x.kb": false, "_x.kb": false, ".x.kb": false, "": false, "..": false, "kb": false,
		"xkb": false, "x.kb\n": false, "x\n.kb": false, `x".kb`: false, "x'.kb": false, "x*.kb": false, "x?.kb": false,
		"x#.kb": false, "file:x.kb": false, "é.kb": false, "x\x00.kb": false, strings.Repeat("a", 253) + ".kb": false,
		"mm_vnc_a.kb": false, "mm_vnc_a.fb": false, "mm_vnc_.kb": false,
	}
}

// An uploaded recording has only a name that is safe in a file path and in the minimega command of a replay, and that
// phenix does not take for a paste.
func TestValidateRecordingName(t *testing.T) {
	t.Parallel()

	for name, want := range uploadNames() {
		if err := vm.ValidateRecordingNameOf(name); (err == nil) != want {
			t.Errorf("validateRecordingName(%q) = %v, want one that is taken: %t", name, err, want)
		}
	}
}

// An upload that phenix refuses saves nothing, keeps the files that are there, and sends minimega nothing but file list.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsRefuses(t *testing.T) {
	broken := errors.New("broken source")

	type refusal struct {
		exp     string // "" for testExp
		files   []vm.RecordingFile
		listed  []string          // the files that the head node lists
		mesh    []string          // the files that only compute1 lists
		taken   map[string]string // the files on the head node
		fail    map[string]string
		want    error
		message string
	}

	one := func(name, contents string) []vm.RecordingFile { return []vm.RecordingFile{upload(name, contents)} }

	cases := map[string]refusal{
		"no files":              {want: vm.ErrNoRecordingFiles},
		"an unknown experiment": {exp: "missing", files: one("a.kb", "x"), want: errAny, message: "missing"},
		"a file that the head node lists": {
			files: one("a.kb", "x"), listed: []string{recordingDir + "a.kb"}, want: file.ErrExists,
			message: "file exists: recordings/a.kb",
		},
		"a file that only a mesh node lists": {
			files: one("a.kb", "x"), mesh: []string{recordingDir + "a.kb"}, want: file.ErrExists,
			message: "file exists: recordings/a.kb",
		},
		"a file on the head node that minimega does not list": {
			files: one("a.kb", "new"), taken: map[string]string{"a.kb": "old"}, want: file.ErrExists,
			message: "file exists: recordings/a.kb",
		},
		"a node that cannot list": {
			files: one("a.kb", "x"), fail: map[string]string{recordingListing: "no such node"}, want: errAny,
			message: "checking for recordings/a.kb: ",
		},
		"an empty screen recording":         {files: one("a.fb", ""), want: vm.ErrNotScreenRecording, message: "a.fb"},
		"a screen recording of 1 byte":      {files: one("a.fb", "\x1f"), want: vm.ErrNotScreenRecording, message: "a.fb"},
		"a screen recording that is text":   {files: one("a.fb", "text"), want: vm.ErrNotScreenRecording, message: "a.fb"},
		"a screen recording over the limit": {files: one("a.fb", gzipData+strings.Repeat("x", 1<<20)), want: file.ErrTooLarge},
		"a keyboard recording over the limit": {
			files: one("a.kb", strings.Repeat("x", 1<<20+1)), want: file.ErrTooLarge,
			message: "file too large: recordings/a.kb is larger than 1 MiB (ui.recordings.max-size)",
		},
		"a keyboard recording that cannot be read": {
			files: []vm.RecordingFile{{Name: "a.kb", Data: iotest.ErrReader(broken)}}, want: broken,
		},
		"a screen recording that cannot be read": {
			files: []vm.RecordingFile{{Name: "a.fb", Data: iotest.ErrReader(broken)}}, want: broken,
		},
	}

	for name, ok := range uploadNames() {
		if !ok {
			cases[fmt.Sprintf("the name %.20q", name)] = refusal{files: one(name, gzipData), want: vm.ErrInvalidRecordingName}
		}
	}

	for name, tt := range cases {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, "", vmNode("web"))

			fake := vncFake()
			fake.Files, fake.Fail = tt.listed, tt.fail

			received := useVNCHandler(t, func(cmd mmtest.Command) []*minicli.Response {
				if tt.mesh == nil || !strings.HasPrefix(cmd.Base, "mesh send all file list ") {
					return fake.Handle(cmd)
				}

				rows := make([][]string, 0, len(tt.mesh))
				for _, listed := range tt.mesh {
					rows = append(rows, []string{"", listed, "1", "2026-09-29T15:31:12Z"})
				}

				return []*minicli.Response{mmtest.Tabular("compute1", []string{"dir", "name", "size", "modified"}, rows...)}
			})
			files := useRecordingsDir(t, tt.taken)

			expName := testExp
			if tt.exp != "" {
				expName = tt.exp
			}

			got, err := vm.UploadRecordings(expName, vm.RecordingOptions{MaxSizeMiB: 1}, uploads(tt.files...))
			if !errMatches(err, tt.want) || !strings.Contains(err.Error(), tt.message) {
				t.Errorf("UploadRecordings() error = %v, want %v with %q", err, tt.want, tt.message)
			}

			if len(got) != 0 {
				t.Errorf("UploadRecordings() = %v beside an error, want none", got)
			}

			want := maps.Clone(tt.taken)
			if want == nil {
				want = map[string]string{}
			}

			if diff := cmp.Diff(want, files()); diff != "" {
				t.Errorf("files after a refused upload mismatch (-want +got):\n%s", diff)
			}

			wantOnlyFileLists(t, received())
		})
	}
}

// A limit of 0 takes a file of any size.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsWithNoLimit(t *testing.T) {
	useExperiment(t, "", vmNode("web"))
	useVNC(t, vncFake())
	useRecordingsDir(t, nil)

	const size = 1<<20 + 1

	got, err := vm.UploadRecordings(testExp, vm.RecordingOptions{}, uploads(upload("a.kb", strings.Repeat("x", size))))
	if err != nil {
		t.Fatalf("UploadRecordings() with no limit error = %v", err)
	}

	if diff := cmp.Diff([]vm.UploadedRecording{{Path: "recordings/a.kb", Size: size}}, got); diff != "" {
		t.Errorf("UploadRecordings() with no limit mismatch (-want +got):\n%s", diff)
	}
}

// When one file of an upload fails, or the source of the files, none of its files stays. A file that was there before
// does.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsIsAllOrNothing(t *testing.T) {
	errSource := errors.New("the source ended")

	for name, tt := range map[string]struct {
		second vm.RecordingFile
		err    error // the error of the source for the second file
		want   error
	}{
		"a bad name":                 {second: upload("b.txt", "x"), want: vm.ErrInvalidRecordingName},
		"a taken name":               {second: upload("old.kb", "new"), want: file.ErrExists},
		"the name of the first file": {second: upload("a.kb", "new"), want: file.ErrExists},
		"a file over the limit":      {second: upload("b.kb", strings.Repeat("x", 1<<20+1)), want: file.ErrTooLarge},
		"a source that fails":        {err: errSource, want: errSource},
		"a source that ends too early": {
			err: errors.Join(errSource, io.EOF), want: errSource,
		},
	} {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, startTime, vmNode("web"))
			useVNC(t, vncFake())

			before := map[string]string{"old.kb": "old"}
			files := useRecordingsDir(t, before)

			calls, sizes := 0, []int{}

			got, err := vm.UploadRecordings(testExp, vm.RecordingOptions{MaxSizeMiB: 1}, func() (vm.RecordingFile, error) {
				calls++
				sizes = append(sizes, len(files()))

				switch calls {
				case 1:
					return upload("a.kb", "first"), nil
				case 2:
					return tt.second, tt.err
				case 3:
					return upload("c.kb", "third"), nil
				}

				return vm.RecordingFile{}, io.EOF
			})
			if !errors.Is(err, tt.want) || len(got) != 0 {
				t.Errorf("UploadRecordings() = %v, %v, want none and %v", got, err, tt.want)
			}

			if !slices.Equal(sizes, []int{1, 2}) {
				t.Errorf("the folder held %v files before each file of the upload, want [1 2]", sizes)
			}

			if diff := cmp.Diff(before, files()); diff != "" {
				t.Errorf("files after a failed upload mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// An upload that cannot remove a file that it saved says so, beside the error of the file that failed and without the
// path of the head node.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsReportsWhatStays(t *testing.T) {
	useExperiment(t, "", vmNode("web"))
	useVNC(t, vncFake())
	useRecordingsDir(t, nil)

	saved := filepath.Join(common.PhenixBase, "images", recordingDir, "a.kb")
	calls := 0

	_, err := vm.UploadRecordings(testExp, vm.RecordingOptions{}, func() (vm.RecordingFile, error) {
		calls++
		if calls == 1 {
			return upload("a.kb", "first"), nil
		}

		// a folder that is not empty is in the place of the file, which no user can remove as a file
		if err := os.Remove(saved); err != nil {
			t.Error(err)
		}

		if err := os.MkdirAll(filepath.Join(saved, "sub"), 0o750); err != nil {
			t.Error(err)
		}

		return upload("b.txt", "second"), nil
	})

	if !errors.Is(err, vm.ErrInvalidRecordingName) || !strings.Contains(err.Error(), "removing recordings/a.kb: ") {
		t.Errorf("UploadRecordings() error = %v, want %v and one for the file that stays", err, vm.ErrInvalidRecordingName)
	}

	if err != nil && strings.Contains(err.Error(), common.PhenixBase) {
		t.Errorf("UploadRecordings() error = %v, want none with the path %s", err, common.PhenixBase)
	}
}

// The files listing that phenix made during a failed upload does not keep a file that the upload removed.
//
//nolint:paralleltest // replaces the store, minimega and the files directory
func TestUploadRecordingsRollbackDropsTheListing(t *testing.T) {
	useExperiment(t, "", vmNode("web"))

	fake := vncFake()
	useVNC(t, fake)
	useRecordingsDir(t, nil)

	errSource := errors.New("the source ended")
	calls := 0

	_, err := vm.UploadRecordings(testExp, vm.RecordingOptions{}, func() (vm.RecordingFile, error) {
		calls++
		if calls == 1 {
			return upload("a.kb", "first"), nil
		}

		// a listing made while the second file arrives has the first
		fake.Files = []string{recordingDir + "a.kb"}
		listRecordingFiles(t)
		fake.Files = nil

		return vm.RecordingFile{}, errSource
	})
	if !errors.Is(err, errSource) {
		t.Fatalf("UploadRecordings() error = %v, want %v", err, errSource)
	}

	files, _, err := experiment.FilesObserved(t.Context(), testExp, "")
	if err != nil || len(files) != 0 {
		t.Errorf("files listed after a failed upload = %v, %v, want none", files, err)
	}
}
