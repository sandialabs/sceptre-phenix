package experiment_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"pgregory.net/rapid"

	"phenix/api/experiment"
	"phenix/store"
	"phenix/util/common"
	"phenix/util/file"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
	"phenix/util/testenv"
)

// listedFiles lists experiment files, copies mesh-only ones to the headnode and records deletions;
// other ClusterFiles methods panic.
type listedFiles struct {
	file.ClusterFiles

	files    file.Files
	remote   map[string]string // contents of the files only a mesh node has, by path
	listings int
	copied   []string // the paths CopyFile was given
	lost     bool     // CopyFile succeeds, but the file never arrives
	deleted  []string
	err      error
}

// errNoMeshNode is the listedFiles CopyFile error for a file no mesh node has.
var errNoMeshNode = errors.New("no mesh node has the file")

func (l *listedFiles) GetExperimentFiles(string, string) (file.Files, error) {
	l.listings++

	return l.files, nil
}

// CopyFile copies <exp>/files/<path> from the mesh node that has it to the
// headnode's files directory. Like minimega, it copies nothing for a path with
// a leading slash: `file status` names the transfer without it, so CopyFile
// returns before the file arrives.
func (l *listedFiles) CopyFile(src, _ string, _ file.CopyStatus) error {
	l.copied = append(l.copied, src)

	if strings.HasPrefix(src, "/") || l.lost {
		return nil
	}

	exp, p, _ := strings.Cut(src, "/files/")

	contents, ok := l.remote[p]
	if !ok {
		return fmt.Errorf("%w: %s", errNoMeshNode, src)
	}

	local := filepath.Join(common.PhenixBase, "images", exp, "files", p)

	if err := os.MkdirAll(filepath.Dir(local), 0o750); err != nil {
		return err
	}

	return os.WriteFile(local, []byte(contents), 0o600)
}

func (l *listedFiles) DeleteExistingFiles(names []string) error {
	l.deleted = append(l.deleted, names...)

	return l.err
}

func useListedFiles(t *testing.T, files ...file.File) *listedFiles {
	t.Helper()

	fake := &listedFiles{files: files}

	original := file.DefaultClusterFiles
	file.DefaultClusterFiles = fake //nolint:reassign // install test double

	t.Cleanup(func() { file.DefaultClusterFiles = original }) //nolint:reassign // restore test double

	return fake
}

// useExperiment makes the store hold the experiment, running or not.
func useExperiment(t *testing.T, name string, running bool) {
	t.Helper()

	ctrl := gomock.NewController(t)

	status := map[string]any{}
	if running {
		status["startTime"] = "2024-01-01T00:00:00Z"
	}

	c := store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Experiment",
		Metadata: store.ConfigMetadata{Name: name},
		Spec: map[string]any{
			"experimentName": name,
			"baseDir":        t.TempDir(),
			"topology":       map[string]any{"nodes": []map[string]any{}},
		},
		Status: status,
	}

	m := store.NewMockStore(ctrl)
	m.EXPECT().Get(gomock.Any()).DoAndReturn(func(cfg *store.Config) error {
		*cfg = c

		return nil
	}).AnyTimes()

	original := store.DefaultStore
	store.DefaultStore = m //nolint:reassign // monkey patching for test

	t.Cleanup(func() { store.DefaultStore = original }) //nolint:reassign // restore test double
}

// capturingMM reports one VM capture in state writing to path (or vmErr), the experiment captures nsCaptures (or nsErr)
// and the VNC recordings vnc (or vncErr), and counts lookups; other mm.MM methods panic.
type capturingMM struct {
	mm.MM

	path    string
	state   string
	vmErr   error
	lookups int

	nsCaptures []mm.NamespaceCapture
	nsErr      error
	nsLookups  int

	vnc        []mm.VNCRecording
	vncErr     error
	vncLookups int
}

func (c *capturingMM) GetVNCRecordings(...mm.Option) (mm.VNCRecordings, error) {
	c.vncLookups++

	return mm.VNCRecordings{Recordings: c.vnc}, c.vncErr
}

func (c *capturingMM) GetNamespaceCaptures(...mm.Option) ([]mm.NamespaceCapture, error) {
	c.nsLookups++

	return c.nsCaptures, c.nsErr
}

func (c *capturingMM) GetExperimentCapturesChecked(...mm.Option) ([]mm.Capture, error) {
	c.lookups++

	if c.vmErr != nil {
		return nil, c.vmErr
	}

	return []mm.Capture{{VM: "vm", Interface: 0, Filepath: c.path, State: c.state}}, nil
}

func useCapture(t *testing.T, path string) *capturingMM {
	t.Helper()

	fake := &capturingMM{path: path}

	original := mm.DefaultMM
	mm.DefaultMM = fake //nolint:reassign // install test double

	t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore test double

	return fake
}

func TestLocalFileFindsTheExperimentsFile(t *testing.T) { //nolint:paralleltest // replaces package state
	tests := map[string]struct {
		running  bool
		path     string
		want     string
		err      error
		listings int // of the cluster's files
		lookups  int // of the experiment's captures
	}{
		"on the headnode, without listing the cluster's files": {
			running: true, path: "scorch/run-0/out.json", want: `{"ok":true}`,
		},
		"only on a mesh node, copied to the headnode": {running: true, path: "remote.log", want: "remote", listings: 1},
		"not one of the experiment's files":           {running: true, path: "missing.log", err: experiment.ErrFileNotFound, listings: 1},
		"a pcap no capture is writing":                {running: true, path: "old.pcap", want: "old", lookups: 1},
		"a pcap a capture is still writing":           {running: true, path: "live.pcap", err: mm.ErrCaptureExists, lookups: 1},
		// a stopped experiment has no captures, and asking minimega about one
		// would recreate its namespace
		"a pcap of a stopped experiment":    {running: false, path: "live.pcap", want: "live"},
		"a path out of the files directory": {path: "../../etc/passwd", err: experiment.ErrInvalidFilePath},
		"a path through a parent":           {path: "scorch/../../x", err: experiment.ErrInvalidFilePath},
		"an absolute path":                  {path: "/scorch/run-0/out.json", err: experiment.ErrInvalidFilePath},
		"an empty path":                     {path: "", err: experiment.ErrInvalidFilePath},
		"a doubled slash":                   {path: "scorch//run-0/out.json", err: experiment.ErrInvalidFilePath},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, "exp", tc.running)
			captures := useCapture(t, "/phenix/images/exp/files/live.pcap")
			useFilesDir(t, "exp", map[string]string{
				"scorch/run-0/out.json": `{"ok":true}`,
				"old.pcap":              "old",
				"live.pcap":             "live",
			})

			files := useListedFiles(t, file.File{Name: "remote.log", Path: "remote.log"})
			files.remote = map[string]string{"remote.log": "remote"}

			local, err := experiment.LocalFile(context.Background(), "exp", tc.path)

			var got []byte
			if err == nil {
				got, err = os.ReadFile(local)
			}

			switch {
			case tc.err != nil && !errors.Is(err, tc.err):
				t.Errorf("LocalFile(exp, %q) = %q, %v; want error %v", tc.path, local, err, tc.err)
			case tc.err == nil && (err != nil || string(got) != tc.want):
				t.Errorf("LocalFile(exp, %q) = %q holding %q, %v; want a file holding %q, nil", tc.path, local, got, err, tc.want)
			}

			if files.listings != tc.listings {
				t.Errorf("LocalFile(exp, %q) GetExperimentFiles calls = %d, want %d", tc.path, files.listings, tc.listings)
			}

			if captures.lookups != tc.lookups {
				t.Errorf("LocalFile(exp, %q) GetExperimentCaptures calls = %d, want %d", tc.path, captures.lookups, tc.lookups)
			}
		})
	}
}

func TestDeleteFilesDeletesListedFilesAndRefusesTheRest(t *testing.T) { //nolint:paralleltest // replaces package state
	useExperiment(t, "exp", true)
	captures := useCapture(t, "/phenix/images/exp/files/live.pcap")

	fake := useListedFiles(t,
		file.File{Name: "a.log", Path: "a.log"},
		file.File{Name: "b.json", Path: "scorch/run-0/b.json"},
		file.File{Name: "old.pcap", Path: "old.pcap"},
		file.File{Name: "live.pcap", Path: "live.pcap"},
		file.File{Name: "ive.pcap", Path: "ive.pcap"},
		file.File{Name: "live.pcap", Path: "sub/live.pcap"},
		file.File{Name: "a*.log", Path: "a*.log"},
		file.File{Name: "x #y", Path: "x #y"},
	)

	deleted, refused, err := experiment.DeleteFiles(context.Background(), "exp", []string{
		"a.log", "scorch/run-0/b.json", "old.pcap", "a.log", "live.pcap", "ive.pcap", "sub/live.pcap",
		"a*.log", "x #y", "missing.txt", "scorch", "../exp2/files/a.log", "/a.log", "",
	})
	if err != nil {
		t.Fatalf("DeleteFiles(exp, ...) error = %v", err)
	}

	// only the file the capture writes is refused, not one whose name or base
	// name resembles it
	wantDeleted := []string{"a.log", "scorch/run-0/b.json", "old.pcap", "ive.pcap", "sub/live.pcap"}
	if diff := cmp.Diff(wantDeleted, deleted); diff != "" {
		t.Errorf("DeleteFiles(exp, ...) deleted mismatch (-want +got):\n%s", diff)
	}

	wantNames := []string{
		"exp/files/a.log", "exp/files/scorch/run-0/b.json", "exp/files/old.pcap", "exp/files/ive.pcap",
		"exp/files/sub/live.pcap",
	}
	if diff := cmp.Diff(wantNames, fake.deleted); diff != "" {
		t.Errorf("DeleteFiles(exp, ...) DeleteExistingFiles names mismatch (-want +got):\n%s", diff)
	}

	wantRefused := map[string]error{
		"live.pcap":           mm.ErrCaptureExists,
		"a*.log":              experiment.ErrInvalidFilePath,
		"x #y":                experiment.ErrInvalidFilePath,
		"missing.txt":         experiment.ErrFileNotFound,
		"scorch":              experiment.ErrFileNotFound,
		"../exp2/files/a.log": experiment.ErrInvalidFilePath,
		"/a.log":              experiment.ErrInvalidFilePath,
		"":                    experiment.ErrInvalidFilePath,
	}

	if diff := cmp.Diff(wantRefused, refused, cmpopts.EquateErrors()); diff != "" {
		t.Errorf("DeleteFiles(exp, ...) refused mismatch (-want +got):\n%s", diff)
	}

	var writing *experiment.CaptureWritingError
	if !errors.As(refused["live.pcap"], &writing) || writing.Capture.VM != "vm" {
		t.Errorf("DeleteFiles(exp, ...) refused live.pcap with %v, want a %T naming VM vm", refused["live.pcap"], writing)
	}

	// the captures are listed once, for the first pcap
	if captures.lookups != 1 {
		t.Errorf("DeleteFiles(exp, ...) GetExperimentCaptures calls = %d, want 1", captures.lookups)
	}
}

func TestCaptureFile(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"/phenix/images/exp/files/a.pcap":           "a.pcap",
		"/other/base/exp/files/sub/a.pcap":          "sub/a.pcap",
		"/phenix/images/exp2/files/a.pcap":          "",
		"/phenix/images/myexp/files/a.pcap":         "",
		"/phenix/images/exp/files/":                 "",
		"/phenix/images/exp/captures/a.pcap":        "",
		"relative/exp/files/a.pcap":                 "a.pcap",
		"exp/files/sub/a.pcapng":                    "sub/a.pcapng",
		"myexp/files/a.pcap":                        "",
		"":                                          "",
		"/phenix/images/exp/files/exp/files/a.pcap": "exp/files/a.pcap",
	}

	for capturePath, want := range tests {
		t.Run(capturePath, func(t *testing.T) {
			t.Parallel()

			got, ok := experiment.CaptureFile("exp", capturePath)
			if got != want || ok != (want != "") {
				t.Errorf("CaptureFile(exp, %q) = %q, %t; want %q, %t", capturePath, got, ok, want, want != "")
			}
		})
	}
}

// DeleteFiles reports a cluster that cannot list or delete the files, and deletes nothing it cannot list.
func TestDeleteFilesReportsClusterFailures(t *testing.T) { //nolint:paralleltest // replaces package state
	down := errors.New("mesh down")

	tests := []struct {
		name        string
		listErr     error
		deleteErr   error
		want        string
		wantDeleted []string
	}{
		{name: "a failing delete", deleteErr: down, want: "deleting experiment files", wantDeleted: []string{"exp/files/a.log"}},
		{name: "a failing listing", listErr: down, want: "getting list of experiment files"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := useListedFiles(t, file.File{Name: "a.log", Path: "a.log"})
			fake.err = tc.deleteErr

			if tc.listErr != nil {
				useFilesBrokenListing(t, fake, tc.listErr)
			}

			deleted, refused, err := experiment.DeleteFiles(context.Background(), "exp", []string{"a.log"})
			if !errors.Is(err, down) || !strings.Contains(err.Error(), tc.want) || deleted != nil {
				t.Errorf("DeleteFiles(exp, [a.log]) = %v, %v; want nil and an error containing %q", deleted, err, tc.want)
			}

			if len(refused) != 0 {
				t.Errorf("DeleteFiles(exp, [a.log]) refused %v, want nothing", refused)
			}

			if diff := cmp.Diff(tc.wantDeleted, fake.deleted, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("DeleteFiles(exp, [a.log]) DeleteExistingFiles names mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestDeleteFileReturnsTheRefusal(t *testing.T) { //nolint:paralleltest // replaces package state
	fake := useListedFiles(t, file.File{Name: "a.log", Path: "a.log"})

	if err := experiment.DeleteFile(context.Background(), "exp", "a.log"); err != nil {
		t.Errorf("DeleteFile(exp, a.log) error = %v", err)
	}

	if err := experiment.DeleteFile(context.Background(), "exp", "b.log"); !errors.Is(err, experiment.ErrFileNotFound) {
		t.Errorf("DeleteFile(exp, b.log) error = %v, want %v", err, experiment.ErrFileNotFound)
	}

	if err := experiment.DeleteFile(context.Background(), "bad*", "a.log"); !errors.Is(err, experiment.ErrInvalidFilePath) {
		t.Errorf("DeleteFile(bad*, a.log) error = %v, want %v", err, experiment.ErrInvalidFilePath)
	}

	if diff := cmp.Diff([]string{"exp/files/a.log"}, fake.deleted); diff != "" {
		t.Errorf("DeleteFile() DeleteExistingFiles names mismatch (-want +got):\n%s", diff)
	}
}

// useFilesDir points the headnode's files at a temporary tree holding files
// (path relative to the experiment's files directory: contents).
func useFilesDir(t *testing.T, exp string, files map[string]string) {
	t.Helper()

	base := t.TempDir()

	original := common.PhenixBase
	common.PhenixBase = base //nolint:reassign // point at a temporary tree

	t.Cleanup(func() { common.PhenixBase = original }) //nolint:reassign // restore

	for p, contents := range files {
		local := filepath.Join(base, "images", exp, "files", p)

		if err := os.MkdirAll(filepath.Dir(local), 0o750); err != nil {
			t.Fatalf("creating the directory of %s: %v", p, err)
		}

		if err := os.WriteFile(local, []byte(contents), 0o600); err != nil {
			t.Fatalf("writing %s: %v", p, err)
		}
	}
}

var zipLimits = experiment.ZipLimits{MaxFiles: 10, MaxBytes: 1 << 20} //nolint:gochecknoglobals // test limits

type zipEntry struct {
	Name   string
	Method uint16
	Data   string
}

// readZip returns the archive's entries in order.
func readZip(t *testing.T, buf *bytes.Buffer) []zipEntry {
	t.Helper()

	archive, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("reading zip: %v", err)
	}

	entries := make([]zipEntry, 0, len(archive.File))

	for _, f := range archive.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("opening zip entry %s: %v", f.Name, err)
		}

		data, err := io.ReadAll(rc)
		_ = rc.Close()

		if err != nil {
			t.Fatalf("reading zip entry %s: %v", f.Name, err)
		}

		entries = append(entries, zipEntry{Name: f.Name, Method: f.Method, Data: string(data)})
	}

	return entries
}

func TestZipFilesArchivesTheFiles(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "exp", map[string]string{
		"a.log":               "alpha",
		"scorch/run-0/b.json": `{"ok":true}`,
		"c.gz":                "gzipped",
		"d.qcow":              "qcow",
		"recordings/e.fb":     "gzip data",
	})
	useExperiment(t, "exp", false)
	useListedFiles(t)

	var buf bytes.Buffer

	zipped, err := experiment.ZipFiles(
		context.Background(), "exp", []string{"a.log", "scorch/run-0/b.json", "a.log", "c.gz", "d.qcow", "recordings/e.fb"},
		zipLimits, func() io.Writer { return &buf },
	)
	if err != nil {
		t.Fatalf("ZipFiles(exp, ...) error = %v", err)
	}

	if diff := cmp.Diff([]string{"a.log", "scorch/run-0/b.json", "c.gz", "d.qcow", "recordings/e.fb"}, zipped); diff != "" {
		t.Errorf("ZipFiles(exp, ...) zipped mismatch (-want +got):\n%s", diff)
	}

	// each file once, and the gzipped ones and the disk image stored rather than compressed again
	want := []zipEntry{
		{Name: "a.log", Method: zip.Deflate, Data: "alpha"},
		{Name: "scorch/run-0/b.json", Method: zip.Deflate, Data: `{"ok":true}`},
		{Name: "c.gz", Method: zip.Store, Data: "gzipped"},
		{Name: "d.qcow", Method: zip.Store, Data: "qcow"},
		{Name: "recordings/e.fb", Method: zip.Store, Data: "gzip data"},
	}
	if diff := cmp.Diff(want, readZip(t, &buf)); diff != "" {
		t.Errorf("ZipFiles(exp, ...) archive mismatch (-want +got):\n%s", diff)
	}
}

func TestZipFilesRefusesBeforeWriting(t *testing.T) { //nolint:paralleltest // replaces package state
	useExperiment(t, "exp", true)
	useCapture(t, "/phenix/images/exp/files/live.pcap")
	useFilesDir(
		t,
		"exp",
		map[string]string{
			"a.log":     "alpha",
			"big.bin":   string(make([]byte, 2048)),
			"big2.bin":  string(make([]byte, 2048)),
			"live.pcap": "x",
		},
	)
	useListedFiles(t, file.File{Name: "remote.bin", Path: "remote.bin", Size: 4096})

	small := experiment.ZipLimits{MaxFiles: 2, MaxBytes: 3000}

	tests := map[string]struct {
		paths []string
		want  error
	}{
		"none":            {paths: nil, want: experiment.ErrInvalidFilePath},
		"too many":        {paths: []string{"a.log", "b", "c"}, want: experiment.ErrDownloadTooLarge},
		"repeats once":    {paths: []string{"a.log", "big.bin", "big.bin"}, want: nil},
		"too big locally": {paths: []string{"big.bin", "big2.bin"}, want: experiment.ErrDownloadTooLarge},
		"too big listed":  {paths: []string{"remote.bin"}, want: experiment.ErrDownloadTooLarge},
		"escapes":         {paths: []string{"../../etc/passwd"}, want: experiment.ErrInvalidFilePath},
		"absolute":        {paths: []string{"/a.log"}, want: experiment.ErrInvalidFilePath},
		"missing":         {paths: []string{"a.log", "missing.log"}, want: experiment.ErrFileNotFound},
		"capturing":       {paths: []string{"live.pcap"}, want: mm.ErrCaptureExists},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var started bool

			_, err := experiment.ZipFiles(context.Background(), "exp", tc.paths, small, func() io.Writer {
				started = true

				return io.Discard
			})

			if !errors.Is(err, tc.want) {
				t.Errorf("ZipFiles(exp, %q) error = %v, want %v", tc.paths, err, tc.want)
			}

			// an archive is started only when nothing is refused
			if want := tc.want == nil; started != want {
				t.Errorf("ZipFiles(exp, %q) started the archive = %t, want %t", tc.paths, started, want)
			}

			if tc.want == nil {
				return
			}

			if _, err := experiment.PlanZip(context.Background(), "exp", tc.paths, small); !errors.Is(err, tc.want) {
				t.Errorf("PlanZip(exp, %q) error = %v, want %v", tc.paths, err, tc.want)
			}
		})
	}
}

func TestZipFilesReturnsTheFilesSentBeforeFailing(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "partial", map[string]string{
		"a.log": "alpha",
		"b.gz":  string(make([]byte, 16<<10)), // stored, so larger than the zip writer's buffer
		"c.log": "gamma",
	})
	useListedFiles(t)

	// takes the first write, a.log flushed, and fails every later one
	var writes int

	failing := writerFunc(func(p []byte) (int, error) {
		writes++
		if writes > 1 {
			return 0, errors.New("client went away")
		}

		return len(p), nil
	})

	zipped, err := experiment.ZipFiles(context.Background(), "partial", []string{"a.log", "b.gz", "c.log"}, zipLimits,
		func() io.Writer { return failing })
	if err == nil {
		t.Error("ZipFiles(partial, ...) to a failing writer error = nil, want the write error")
	}

	if diff := cmp.Diff([]string{"a.log"}, zipped); diff != "" {
		t.Errorf("ZipFiles(partial, ...) to a failing writer zipped mismatch (-want +got):\n%s", diff)
	}
}

// writerFunc is an [io.Writer] of a function.
type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// With SkipFailed, a file that vanished after the plan is left out, reported,
// and listed in MISSING.txt, and the rest are archived.
func TestZipPlanSkipsFailedFiles(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "exp", map[string]string{"a.log": "alpha", "gone.log": "soon gone", "c.log": "gamma"})
	useListedFiles(t)

	paths := []string{"a.log", "gone.log", "c.log"}

	plan, err := experiment.PlanZip(context.Background(), "exp", paths, zipLimits)
	if err != nil {
		t.Fatalf("PlanZip(exp, %q) error = %v", paths, err)
	}

	wantPlan := experiment.ZipPlan{
		Name:  "exp",
		Paths: paths,
		Sizes: map[string]int64{"a.log": 5, "gone.log": 9, "c.log": 5},
		Total: 19,
	}
	if diff := cmp.Diff(wantPlan, plan); diff != "" {
		t.Errorf("PlanZip(exp, %q) mismatch (-want +got):\n%s", paths, diff)
	}

	if err := os.Remove(filepath.Join(common.PhenixBase, "images", "exp", "files", "gone.log")); err != nil {
		t.Fatalf("removing gone.log: %v", err)
	}

	var (
		buf     bytes.Buffer
		bytesIn int64
		failed  = map[string]error{}
		started []string
	)

	archived, err := plan.Write(t.Context(), &buf, experiment.ZipHooks{
		OnStart:    func(p string) { started = append(started, p) },
		OnFile:     func(p string, err error) { failed[p] = err },
		OnBytes:    func(n int64) { bytesIn += n },
		SkipFailed: true,
	})
	if err != nil {
		t.Fatalf("ZipPlan.Write(SkipFailed) error = %v", err)
	}

	if diff := cmp.Diff([]string{"a.log", "c.log"}, archived); diff != "" {
		t.Errorf("ZipPlan.Write(SkipFailed) archived mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(paths, started); diff != "" {
		t.Errorf("ZipPlan.Write(SkipFailed) OnStart paths mismatch (-want +got):\n%s", diff)
	}

	wantFailed := map[string]error{"a.log": nil, "gone.log": experiment.ErrFileNotFound, "c.log": nil}
	if diff := cmp.Diff(wantFailed, failed, cmpopts.EquateErrors()); diff != "" {
		t.Errorf("ZipPlan.Write(SkipFailed) OnFile outcomes mismatch (-want +got):\n%s", diff)
	}

	if want := int64(len("alpha") + len("gamma")); bytesIn != want {
		t.Errorf("ZipPlan.Write(SkipFailed) OnBytes total = %d, want %d", bytesIn, want)
	}

	entries := readZip(t, &buf)
	names := make([]string, 0, len(entries))

	for _, e := range entries {
		names = append(names, e.Name)

		if e.Name == "MISSING.txt" && !strings.Contains(e.Data, "gone.log: ") {
			t.Errorf("ZipPlan.Write(SkipFailed) MISSING.txt = %q, want it to list gone.log", e.Data)
		}
	}

	if diff := cmp.Diff([]string{"a.log", "c.log", "MISSING.txt"}, names); diff != "" {
		t.Errorf("ZipPlan.Write(SkipFailed) archive entries mismatch (-want +got):\n%s", diff)
	}

	// without SkipFailed the archive fails
	if _, err := plan.Write(t.Context(), io.Discard, experiment.ZipHooks{}); !errors.Is(err, experiment.ErrFileNotFound) {
		t.Errorf("ZipPlan.Write() error = %v, want %v", err, experiment.ErrFileNotFound)
	}
}

func TestZipPlanWriteStopsWhenCanceled(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "exp2", map[string]string{"a.log": "alpha", "b.log": "beta"})
	useListedFiles(t)

	plan, err := experiment.PlanZip(context.Background(), "exp2", []string{"a.log", "b.log"}, zipLimits)
	if err != nil {
		t.Fatalf("PlanZip(exp2, [a.log b.log]) error = %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	_, err = plan.Write(ctx, io.Discard, experiment.ZipHooks{OnStart: func(string) { cancel() }})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("ZipPlan.Write() canceled on the first file error = %v, want %v", err, context.Canceled)
	}
}

// growFile appends n bytes to the experiment's file.
func growFile(t *testing.T, exp, p string, n int) {
	t.Helper()

	local := filepath.Join(common.PhenixBase, "images", exp, "files", p)

	f, err := os.OpenFile(local, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("opening %s to grow it: %v", p, err)
	}

	defer f.Close()

	if _, err := f.Write(make([]byte, n)); err != nil {
		t.Fatalf("growing %s: %v", p, err)
	}
}

// With SkipFailed, a file that grows before or while it is archived keeps its
// planned size of it in the archive, and MISSING.txt says it was cut short.
func TestZipPlanKeepsThePlannedPartOfAFileThatGrows(t *testing.T) { //nolint:paralleltest // replaces package state
	big := string(make([]byte, 40<<10)) // more than one io.Copy buffer
	useFilesDir(t, "grow", map[string]string{"before.gz": "alpha", "during.gz": big, "c.log": "gamma"})
	useListedFiles(t)

	limits := experiment.ZipLimits{MaxFiles: 3, MaxBytes: 64 << 10}

	plan, err := experiment.PlanZip(context.Background(), "grow", []string{"before.gz", "during.gz", "c.log"}, limits)
	if err != nil {
		t.Fatalf("PlanZip(grow, [before.gz during.gz c.log]) error = %v", err)
	}

	growFile(t, "grow", "before.gz", 1<<20)

	var (
		buf     bytes.Buffer
		bytesIn int64
		current string
		grown   bool
		outcome = map[string]error{}
	)

	archived, err := plan.Write(t.Context(), &buf, experiment.ZipHooks{
		OnStart: func(p string) { current = p },
		OnFile:  func(p string, err error) { outcome[p] = err },
		OnBytes: func(n int64) {
			bytesIn += n

			if current == "during.gz" && !grown {
				grown = true

				growFile(t, "grow", "during.gz", 1<<20)
			}
		},
		SkipFailed: true,
	})
	if err != nil {
		t.Fatalf("ZipPlan.Write(SkipFailed) error = %v", err)
	}

	if diff := cmp.Diff([]string{"before.gz", "during.gz", "c.log"}, archived); diff != "" {
		t.Errorf("ZipPlan.Write(SkipFailed) archived mismatch (-want +got):\n%s", diff)
	}

	wantOutcome := map[string]error{
		"before.gz": experiment.ErrFileTruncated,
		"during.gz": experiment.ErrFileTruncated,
		"c.log":     nil,
	}
	if diff := cmp.Diff(wantOutcome, outcome, cmpopts.EquateErrors()); diff != "" {
		t.Errorf("ZipPlan.Write(SkipFailed) OnFile outcomes mismatch (-want +got):\n%s", diff)
	}

	if bytesIn > plan.Total {
		t.Errorf("ZipPlan.Write(SkipFailed) OnBytes total = %d, want at most the planned %d", bytesIn, plan.Total)
	}

	if int64(buf.Len()) > limits.MaxBytes {
		t.Errorf("ZipPlan.Write(SkipFailed) wrote %d bytes, want at most %d", buf.Len(), limits.MaxBytes)
	}

	got := map[string]string{}

	for _, e := range readZip(t, &buf) {
		got[e.Name] = e.Data
	}

	notes := got["MISSING.txt"]
	delete(got, "MISSING.txt")

	// the planned part of each file
	if diff := cmp.Diff(map[string]string{"before.gz": "alpha", "during.gz": big, "c.log": "gamma"}, got); diff != "" {
		t.Errorf("ZipPlan.Write(SkipFailed) archived files mismatch (-want +got):\n%s", diff)
	}

	for _, want := range []string{
		"changed while archiving",
		"before.gz: changed while archiving, so the archive includes only the first 5 bytes",
		fmt.Sprintf("during.gz: changed while archiving, so the archive includes only the first %d bytes", len(big)),
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("ZipPlan.Write(SkipFailed) MISSING.txt = %q, want it to contain %q", notes, want)
		}
	}

	if strings.Contains(notes, "phenix could not add these files") {
		t.Errorf("ZipPlan.Write(SkipFailed) MISSING.txt = %q, want no file left out", notes)
	}

	// without SkipFailed a grown file fails the archive, which stays within the limit
	buf.Reset()

	if _, err := plan.Write(t.Context(), &buf, experiment.ZipHooks{}); !errors.Is(err, experiment.ErrDownloadTooLarge) {
		t.Errorf("ZipPlan.Write() of a grown file error = %v, want %v", err, experiment.ErrDownloadTooLarge)
	}

	if int64(buf.Len()) > limits.MaxBytes {
		t.Errorf("ZipPlan.Write() of a grown file wrote %d bytes, want at most %d", buf.Len(), limits.MaxBytes)
	}
}

// ZipFiles archives each file asked for once, in the order first asked, when
// all of them are files within the limits, and otherwise refuses before writing.
func TestZipFilesProperties(t *testing.T) { //nolint:paralleltest // replaces package state
	files := map[string]string{"a.log": "alpha", "b/c.json": `{"ok":true}`, "d.gz": "gzipped", "e.txt": ""}
	useFilesDir(t, "exp", files)
	useListedFiles(t)

	rapid.Check(t, func(t *rapid.T) {
		// mostly the files, so most draws are archived
		listed := rapid.SampledFrom([]string{"a.log", "b/c.json", "d.gz", "e.txt"})
		paths := rapid.SliceOfN(rapid.OneOf(
			listed, listed, listed,
			rapid.SampledFrom([]string{"missing.log", "../a.log", "/a.log", "b//c.json", ""}),
		), 0, 6).Draw(t, "paths")
		var (
			unique []string
			total  int64
			bad    bool
		)

		for _, p := range paths {
			if !slices.Contains(unique, p) {
				unique = append(unique, p)
				contents, ok := files[p]
				bad = bad || !ok
				total += int64(len(contents))
			}
		}

		// limits at, just under or just over what is asked for
		limits := experiment.ZipLimits{
			MaxFiles: max(0, len(unique)+rapid.IntRange(-1, 1).Draw(t, "files over")),
			MaxBytes: max(0, total+rapid.Int64Range(-1, 1).Draw(t, "bytes over")),
		}

		var buf bytes.Buffer

		started := false

		zipped, err := experiment.ZipFiles(context.Background(), "exp", paths, limits, func() io.Writer {
			started = true

			return &buf
		})

		if len(unique) == 0 || len(unique) > limits.MaxFiles || bad || total > limits.MaxBytes {
			if started || !errors.Is(err, experiment.ErrInvalidFilePath) && !errors.Is(err, experiment.ErrFileNotFound) &&
				!errors.Is(err, experiment.ErrDownloadTooLarge) {
				t.Fatalf("ZipFiles(exp, %q, %+v) = %q, %v, started %t; want a refusal before writing", paths, limits, zipped, err, started)
			}

			return
		}

		if err != nil {
			t.Fatalf("ZipFiles(exp, %q, %+v) error = %v", paths, limits, err)
		}

		archive, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatalf("reading the zip of ZipFiles(exp, %q, %+v): %v", paths, limits, err)
		}

		entries := make([]string, 0, len(archive.File))

		for _, f := range archive.File {
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("opening zip entry %s: %v", f.Name, err)
			}

			data, err := io.ReadAll(rc)
			_ = rc.Close()

			if err != nil || string(data) != files[f.Name] {
				t.Fatalf("zip entry %s = %q, %v; want %q", f.Name, data, err, files[f.Name])
			}

			entries = append(entries, f.Name)
		}

		if diff := cmp.Diff(unique, zipped); diff != "" {
			t.Fatalf("ZipFiles(exp, %q, %+v) zipped mismatch (-want +got):\n%s", paths, limits, diff)
		}

		if diff := cmp.Diff(unique, entries); diff != "" {
			t.Fatalf("ZipFiles(exp, %q, %+v) archive entries mismatch (-want +got):\n%s", paths, limits, diff)
		}
	})
}

// filesBrokenListing is a listedFiles whose listing fails with err.
type filesBrokenListing struct {
	*listedFiles

	err error
}

func (l *filesBrokenListing) GetExperimentFiles(string, string) (file.Files, error) {
	l.listings++

	return nil, l.err
}

// useFilesBrokenListing makes the cluster's listing of files fail with err; fake does the rest.
func useFilesBrokenListing(t *testing.T, fake *listedFiles, err error) {
	t.Helper()

	original := file.DefaultClusterFiles
	file.DefaultClusterFiles = &filesBrokenListing{listedFiles: fake, err: err} //nolint:reassign // install test double

	t.Cleanup(func() { file.DefaultClusterFiles = original }) //nolint:reassign // restore test double
}

func TestCaptureWritingError(t *testing.T) {
	t.Parallel()

	err := error(&experiment.CaptureWritingError{Path: "sub/a.pcap", Capture: mm.Capture{VM: "vm"}})

	if got, want := err.Error(), mm.ErrCaptureExists.Error()+": minimega is still writing a capture to sub/a.pcap"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}

	if !errors.Is(fmt.Errorf("deleting: %w", err), mm.ErrCaptureExists) {
		t.Errorf("errors.Is(%v, mm.ErrCaptureExists) = false, want true", err)
	}

	if errors.Is(err, experiment.ErrFileNotFound) {
		t.Errorf("errors.Is(%v, ErrFileNotFound) = true, want false", err)
	}
}

// A file only a mesh node has is not found when the cluster cannot list its files, and the copy's error is
// returned when the copy to the headnode fails.
func TestLocalFileClusterFailures(t *testing.T) { //nolint:paralleltest // replaces package state
	down := errors.New("mesh down")

	tests := []struct {
		name     string
		listErr  error
		lost     bool
		wantErr  error
		wantText string
	}{
		{name: "the listing fails", listErr: down, wantErr: down, wantText: "getting list of experiment files"},
		{name: "the copy fails", wantErr: errNoMeshNode, wantText: "copying remote.log to the headnode"},
		{
			name: "the copy ends before the file arrives", lost: true,
			wantErr: experiment.ErrFileNotFound, wantText: "copying remote.log to the headnode",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useFilesDir(t, "exp", nil)

			// no mesh node holds the file it lists
			fake := useListedFiles(t, file.File{Name: "remote.log", Path: "remote.log"})
			fake.lost = tc.lost

			if tc.listErr != nil {
				useFilesBrokenListing(t, fake, tc.listErr)
			}

			local, err := experiment.LocalFile(context.Background(), "exp", "remote.log")
			if local != "" || !errors.Is(err, tc.wantErr) || !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("LocalFile(exp, remote.log) = %q, %v; want \"\" and an error matching %v, containing %q",
					local, err, tc.wantErr, tc.wantText)
			}
		})
	}
}

// A file only a mesh node has is copied by its path relative to minimega's files base, with no leading slash.
func TestLocalFileCopiesByTheRelativePath(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "exp", nil)

	fake := useListedFiles(t, file.File{Name: "c.pcap", Path: "caps/c.pcap"})
	fake.remote = map[string]string{"caps/c.pcap": "pcap"}

	local, err := experiment.LocalFile(context.Background(), "exp", "caps/c.pcap")
	if err != nil {
		t.Fatalf("LocalFile(exp, caps/c.pcap) = %q, %v; want the copied file, nil", local, err)
	}

	if diff := cmp.Diff([]string{"exp/files/caps/c.pcap"}, fake.copied); diff != "" {
		t.Errorf("LocalFile(exp, caps/c.pcap) CopyFile paths mismatch (-want +got):\n%s", diff)
	}
}

// PlanZip lists the cluster's files at most once, for the files the headnode does not have, and fails when it
// cannot list them.
func TestPlanZipListsTheClusterOnce(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "exp", map[string]string{"a.log": "alpha"})

	t.Run("listed once", func(t *testing.T) {
		fake := useListedFiles(t, file.File{Path: "r1.log", Size: 3}, file.File{Path: "r2.log", Size: 4})

		plan, err := experiment.PlanZip(context.Background(), "exp", []string{"r1.log", "a.log", "r2.log"}, zipLimits)
		if err != nil {
			t.Fatalf("PlanZip() error = %v", err)
		}

		want := experiment.ZipPlan{
			Name: "exp", Paths: []string{"r1.log", "a.log", "r2.log"},
			Sizes: map[string]int64{"r1.log": 3, "a.log": 5, "r2.log": 4}, Total: 12,
		}
		if diff := cmp.Diff(want, plan); diff != "" {
			t.Errorf("PlanZip() mismatch (-want +got):\n%s", diff)
		}

		if fake.listings != 1 {
			t.Errorf("PlanZip() GetExperimentFiles calls = %d, want 1", fake.listings)
		}
	})

	t.Run("not listed for headnode files", func(t *testing.T) {
		fake := useListedFiles(t)

		if _, err := experiment.PlanZip(context.Background(), "exp", []string{"a.log"}, zipLimits); err != nil || fake.listings != 0 {
			t.Errorf("PlanZip(a.log) error = %v, listings %d; want nil, 0", err, fake.listings)
		}
	})

	t.Run("the listing fails", func(t *testing.T) {
		down := errors.New("mesh down")
		useFilesBrokenListing(t, useListedFiles(t), down)

		_, err := experiment.PlanZip(context.Background(), "exp", []string{"a.log", "r1.log"}, zipLimits)
		if !errors.Is(err, down) || !strings.Contains(err.Error(), "getting list of experiment files") {
			t.Errorf("PlanZip() error = %v, want a listing error wrapping %v", err, down)
		}
	})

	t.Run("a limit of zero files", func(t *testing.T) {
		useListedFiles(t)

		_, err := experiment.PlanZip(context.Background(), "exp", []string{"a.log"}, experiment.ZipLimits{MaxFiles: 0, MaxBytes: 1 << 20})
		if !errors.Is(err, experiment.ErrDownloadTooLarge) {
			t.Errorf("PlanZip(MaxFiles 0) error = %v, want %v", err, experiment.ErrDownloadTooLarge)
		}
	})

	t.Run("files at the byte limit", func(t *testing.T) {
		useListedFiles(t)

		plan, err := experiment.PlanZip(context.Background(), "exp", []string{"a.log"}, experiment.ZipLimits{MaxFiles: 1, MaxBytes: 5})
		if err != nil || plan.Total != 5 {
			t.Errorf("PlanZip(MaxBytes 5) = %+v, %v; want a total of 5", plan, err)
		}
	})
}

// A request that ends before or while a file is archived stops the archive with the context's error, archiving
// nothing more.
func TestZipPlanWriteStopsWhenCanceledEarly(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "exp", map[string]string{"big.gz": string(make([]byte, 256<<10)), "b.log": "beta"})
	useListedFiles(t)

	plan, err := experiment.PlanZip(context.Background(), "exp", []string{"big.gz", "b.log"}, zipLimits)
	if err != nil {
		t.Fatalf("PlanZip() error = %v", err)
	}

	t.Run("before the first file", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		started := 0

		archived, err := plan.Write(ctx, io.Discard, experiment.ZipHooks{OnStart: func(string) { started++ }})
		if !errors.Is(err, context.Canceled) || len(archived) != 0 || started != 0 {
			t.Errorf("Write(canceled) = %q, %v, %d files started; want none, %v", archived, err, started, context.Canceled)
		}
	})

	t.Run("while copying a file", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		var (
			bytesIn int64
			outcome []string
		)

		archived, err := plan.Write(ctx, io.Discard, experiment.ZipHooks{
			OnBytes: func(n int64) {
				bytesIn += n

				cancel()
			},
			OnFile:     func(p string, _ error) { outcome = append(outcome, p) },
			SkipFailed: true,
		})
		if !errors.Is(err, context.Canceled) || len(archived) != 0 || len(outcome) != 0 {
			t.Errorf("Write(canceled while copying) = %q, %v, OnFile for %q; want none, %v", archived, err, outcome, context.Canceled)
		}

		if bytesIn >= plan.Sizes["big.gz"] {
			t.Errorf("Write(canceled while copying) read %d bytes, want fewer than the file's %d", bytesIn, plan.Sizes["big.gz"])
		}
	})
}

// A file that grows while it is archived fails an archive without SkipFailed, as one grown before it is archived does.
func TestZipPlanRefusesAFileThatGrowsWhileArchived(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "grow", map[string]string{"during.gz": string(make([]byte, 40<<10))})
	useListedFiles(t)

	plan, err := experiment.PlanZip(context.Background(), "grow", []string{"during.gz"}, zipLimits)
	if err != nil {
		t.Fatalf("PlanZip() error = %v", err)
	}

	grown := false

	archived, err := plan.Write(t.Context(), io.Discard, experiment.ZipHooks{OnBytes: func(int64) {
		if !grown {
			grown = true

			growFile(t, "grow", "during.gz", 1)
		}
	}})

	if !errors.Is(err, experiment.ErrDownloadTooLarge) || !strings.Contains(err.Error(), "during.gz grew to more than") {
		t.Errorf("Write() of a file grown while archived error = %v, want %v naming it", err, experiment.ErrDownloadTooLarge)
	}

	if len(archived) != 0 {
		t.Errorf("Write() of a file grown while archived archived %q, want nothing", archived)
	}
}

// filesFailingWriter takes ok writes, then fails every later one.
type filesFailingWriter struct {
	ok, writes int
}

func (w *filesFailingWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes > w.ok {
		return 0, errors.New("client went away")
	}

	return len(p), nil
}

// A writer that fails ends the archive with an error naming the step it failed at, even with SkipFailed.
func TestZipPlanWriteReportsWriterFailures(t *testing.T) { //nolint:paralleltest // replaces package state
	// a file larger than the zip writer's buffer, stored as it is
	big := string(make([]byte, 16<<10))
	useFilesDir(t, "exp", map[string]string{"a.log": "alpha", "big.gz": big, "b.log": "beta"})
	useListedFiles(t)

	tests := []struct {
		name         string
		paths        []string
		ok           int
		skip         bool
		want         string
		wantArchived []string
		wantFailed   []string // files OnFile reported failing
	}{
		{name: "the first flush", paths: []string{"a.log"}, want: "writing zip archive"},
		{name: "the end of the archive", paths: []string{"a.log"}, ok: 1, want: "finishing zip archive", wantArchived: []string{"a.log"}},
		{
			name: "a large file, skipped, then the next file and the list of the missing", paths: []string{"big.gz", "b.log"},
			skip: true, want: "adding MISSING.txt to zip archive", wantFailed: []string{"big.gz", "b.log"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := experiment.PlanZip(context.Background(), "exp", tc.paths, zipLimits)
			if err != nil {
				t.Fatalf("PlanZip() error = %v", err)
			}

			var failed []string

			archived, err := plan.Write(t.Context(), &filesFailingWriter{ok: tc.ok}, experiment.ZipHooks{
				OnFile: func(p string, err error) {
					if err != nil {
						failed = append(failed, p)
					}
				},
				SkipFailed: tc.skip,
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "client went away") {
				t.Errorf("Write() error = %v, want one containing %q", err, tc.want)
			}

			if diff := cmp.Diff(tc.wantArchived, archived, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Write() archived mismatch (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff(tc.wantFailed, failed, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Write() OnFile failures mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A file phenix cannot open is left out with SkipFailed and fails the archive without it.
func TestZipPlanWriteUnreadableFile(t *testing.T) { //nolint:paralleltest // replaces package state
	if os.Geteuid() == 0 {
		testenv.Skipf(t, "root opens a file of any mode")
	}

	useFilesDir(t, "exp", map[string]string{"a.log": "alpha", "secret.log": "x"})
	useListedFiles(t)

	plan, err := experiment.PlanZip(context.Background(), "exp", []string{"secret.log", "a.log"}, zipLimits)
	if err != nil {
		t.Fatalf("PlanZip() error = %v", err)
	}

	if err := os.Chmod(filepath.Join(common.PhenixBase, "images", "exp", "files", "secret.log"), 0); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer

	archived, err := plan.Write(t.Context(), &buf, experiment.ZipHooks{SkipFailed: true})
	if err != nil || !slices.Equal(archived, []string{"a.log"}) {
		t.Errorf("Write(SkipFailed) = %q, %v; want [a.log], nil", archived, err)
	}

	entries := readZip(t, &buf)
	if len(entries) != 2 || !strings.Contains(entries[1].Data, "secret.log: opening secret.log: ") {
		t.Errorf("Write(SkipFailed) entries = %+v, want a.log and MISSING.txt naming secret.log", entries)
	}

	if _, err := plan.Write(t.Context(), io.Discard, experiment.ZipHooks{}); !errors.Is(err, os.ErrPermission) {
		t.Errorf("Write() error = %v, want %v", err, os.ErrPermission)
	}
}

// DeleteFiles with DeleteFilesDryRun refuses the same paths, returns the
// paths that it would delete, and deletes nothing.
func TestDeleteFilesDryRun(t *testing.T) { //nolint:paralleltest // replaces package state
	useExperiment(t, "exp2", true)
	useCapture(t, "/phenix/images/exp2/files/live.pcap")

	fake := useListedFiles(t, file.File{Name: "a.log", Path: "a.log"}, file.File{Name: "live.pcap", Path: "live.pcap"})

	deleted, refused, err := experiment.DeleteFiles(
		context.Background(), "exp2", []string{"a.log", "live.pcap", "missing.txt"}, experiment.DeleteFilesDryRun(),
	)
	if err != nil {
		t.Fatalf("DeleteFiles(exp2, ..., DeleteFilesDryRun()) error = %v", err)
	}

	if diff := cmp.Diff([]string{"a.log"}, deleted); diff != "" {
		t.Errorf("DeleteFiles dry run deleted mismatch (-want +got):\n%s", diff)
	}

	wantRefused := map[string]error{"live.pcap": mm.ErrCaptureExists, "missing.txt": experiment.ErrFileNotFound}
	if diff := cmp.Diff(wantRefused, refused, cmpopts.EquateErrors()); diff != "" {
		t.Errorf("DeleteFiles dry run refused mismatch (-want +got):\n%s", diff)
	}

	if len(fake.deleted) != 0 {
		t.Errorf("DeleteFiles dry run DeleteExistingFiles names = %q, want none", fake.deleted)
	}
}

// errListing is the error of a failed list of the experiment captures.
var errListing = errors.New("minimega is busy")

// LocalFile refuses a pcap or pcapng file that a running VM interface capture or experiment capture still writes, and
// names the experiment capture.
func TestLocalFileRefusesFilesThatCapturesWrite(t *testing.T) { //nolint:paralleltest // replaces package state
	captures := []mm.NamespaceCapture{
		{ID: "3", State: "running", Path: "/phenix/images/exp/files/all.pcapng"},
		{ID: "4", State: "stalled", Path: "exp/files/rel.pcap"},
		{ID: "5", State: "stopped", Path: "/phenix/images/exp/files/done.pcapng"},
	}

	tests := map[string]struct {
		path     string
		features bool
		vmState  string
		vmErr    error
		nsErr    error
		// the experiment capture named by the refusal, "" for a VM capture
		wantCapture string
		wantErr     error
		wantLookups int // of the experiment captures
	}{
		"a pcapng of a running experiment capture": {
			path: "all.pcapng", features: true, wantCapture: "3", wantErr: mm.ErrCaptureExists, wantLookups: 1,
		},
		"a pcap that minimega lists by its relative path": {
			path: "rel.pcap", features: true, wantCapture: "4", wantErr: mm.ErrCaptureExists, wantLookups: 1,
		},
		"the file of a stopped experiment capture": {path: "done.pcapng", features: true, wantLookups: 1},
		"a pcapng of a running VM capture": {
			path: "live.pcapng", features: true, wantErr: mm.ErrCaptureExists, wantLookups: 1,
		},
		"a pcapng of a VM capture that minimega 3.4.0 runs": {
			path: "live.pcapng", features: true, vmState: "running", wantErr: mm.ErrCaptureExists, wantLookups: 1,
		},
		"a pcapng of a full VM capture":   {path: "live.pcapng", features: true, vmState: "full", wantLookups: 1},
		"a pcapng of a failed VM capture": {path: "live.pcapng", features: true, vmState: "failed", wantLookups: 1},
		"a failed list of the VM captures": {
			path: "done.pcapng", features: true, vmErr: errListing, wantErr: errListing, wantLookups: 1,
		},
		"a failed list of the VM captures of an older minimega": {
			path: "all.pcapng", vmErr: errListing, wantErr: errListing,
		},
		"an experiment capture file of an older minimega": {path: "all.pcapng"},
		"a failed list of the experiment captures": {
			path: "done.pcapng", features: true, nsErr: errListing, wantErr: errListing, wantLookups: 1,
		},
		"a file that is not a capture": {path: "a.log", features: true, nsErr: errListing},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			mm.ForgetCluster()
			t.Cleanup(mm.ForgetCluster)

			if tc.features {
				mmtest.Use(t, mmtest.AnswerVersion(mmtest.VersionWithCaptures))

				if _, err := mm.MinimegaVersion(); err != nil {
					t.Fatalf("asking the fake minimega for its version: %v", err)
				}
			}

			useExperiment(t, "exp", true)

			fake := useCapture(t, "/phenix/images/exp/files/live.pcapng")
			fake.nsCaptures, fake.nsErr = captures, tc.nsErr
			fake.state, fake.vmErr = tc.vmState, tc.vmErr

			useFilesDir(t, "exp", map[string]string{
				"all.pcapng": "a", "rel.pcap": "r", "done.pcapng": "d", "live.pcapng": "l", "a.log": "log",
			})
			useListedFiles(t)

			_, err := experiment.LocalFile(context.Background(), "exp", tc.path)

			switch {
			case tc.wantErr == nil && err != nil:
				t.Fatalf("LocalFile(exp, %q) error = %v, want nil", tc.path, err)
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
				t.Fatalf("LocalFile(exp, %q) error = %v, want %v", tc.path, err, tc.wantErr)
			}

			var writing *experiment.CaptureWritingError
			if errors.As(err, &writing) && writing.ExperimentCapture != tc.wantCapture {
				t.Errorf("LocalFile(exp, %q) refused for experiment capture %q, want %q",
					tc.path, writing.ExperimentCapture, tc.wantCapture)
			}

			if fake.nsLookups != tc.wantLookups {
				t.Errorf("LocalFile(exp, %q) GetNamespaceCaptures calls = %d, want %d", tc.path, fake.nsLookups, tc.wantLookups)
			}
		})
	}
}

// vncRecordings are recordings of the experiment exp in each state, by the name that minimega lists.
func vncRecordings() []mm.VNCRecording {
	const dir = "/phenix/images/exp/files/recordings/"

	return []mm.VNCRecording{
		{VM: "web", Kind: mm.RecordingScreen, State: mm.RecordingRuns, Filepath: dir + "runs.fb"},
		{VM: "web", Kind: mm.RecordingKeyboard, State: mm.RecordingPaused, Filepath: dir + "paused.kb"},
		{VM: "db", Kind: mm.RecordingScreen, State: mm.RecordingFull, Filepath: dir + "full.fb"},
		{VM: "ftp", Kind: mm.RecordingScreen, State: mm.RecordingEnded, Filepath: dir + "ended.fb"},
	}
}

// LocalFile, DeleteFiles and ZipFiles refuse a file that a VNC recording still writes, a paused one included, and accept
// one that minimega closed. They list the recordings once, and only for a recording file of a running experiment.
func TestFilesRefuseARunningRecording(t *testing.T) { //nolint:paralleltest // replaces package state
	files := map[string]string{
		"recordings/runs.fb": "r", "recordings/paused.kb": "p", "recordings/full.fb": "f", "recordings/ended.fb": "e",
		"recordings/old.kb": "o", "runs.fb": "other", "a.log": "log",
	}

	calls := map[string]func(paths ...string) error{
		"LocalFile": func(paths ...string) error {
			var errs error

			for _, p := range paths {
				_, err := experiment.LocalFile(t.Context(), "exp", p)
				errs = errors.Join(errs, err)
			}

			return errs
		},
		"DeleteFiles": func(paths ...string) error {
			_, refused, err := experiment.DeleteFiles(t.Context(), "exp", paths)
			for _, refusal := range refused {
				err = errors.Join(err, refusal)
			}

			return err
		},
		"ZipFiles": func(paths ...string) error {
			_, err := experiment.ZipFiles(
				t.Context(), "exp", paths, experiment.DefaultZipLimits(), func() io.Writer { return io.Discard },
			)

			return err
		},
	}

	tests := map[string]struct {
		paths       []string
		stopped     bool
		listErr     error
		wantErr     error
		wantVM      string // the VM that the refusal names, "" for no such refusal
		wantLookups int    // of the recordings; LocalFile, called for each path, looks once for each recording file
	}{
		"a running recording": {
			paths: []string{"recordings/runs.fb"}, wantErr: experiment.ErrRecordingWriting, wantVM: "web", wantLookups: 1,
		},
		"a paused recording": {
			paths: []string{"recordings/paused.kb"}, wantErr: experiment.ErrRecordingWriting, wantVM: "web", wantLookups: 1,
		},
		"a full and an ended recording":      {paths: []string{"recordings/full.fb", "recordings/ended.fb"}, wantLookups: 1},
		"a file that minimega does not list": {paths: []string{"recordings/old.kb"}, wantLookups: 1},
		"the same name in another folder":    {paths: []string{"runs.fb"}, wantLookups: 1},
		"a failed listing": {
			paths: []string{"recordings/old.kb"}, listErr: errListing, wantErr: errListing, wantLookups: 1,
		},
		"a failed listing, with a file that is not a recording first": {
			paths: []string{"a.log", "recordings/full.fb"}, listErr: errListing, wantErr: errListing, wantLookups: 1,
		},
		"a recording of a stopped experiment": {paths: []string{"recordings/runs.fb"}, stopped: true, listErr: errListing},
		"a file that is not a recording":      {paths: []string{"a.log"}, listErr: errListing},
	}

	for name, tc := range tests {
		for call, run := range calls {
			t.Run(name+"/"+call, func(t *testing.T) {
				mm.ForgetCluster()
				t.Cleanup(mm.ForgetCluster)

				useExperiment(t, "exp", !tc.stopped)
				useFilesDir(t, "exp", files)

				listed := make([]file.File, 0, len(files))
				for p := range files {
					listed = append(listed, file.File{Name: filepath.Base(p), Path: p})
				}

				useListedFiles(t, listed...)

				fake := useCapture(t, "")
				fake.vnc, fake.vncErr = vncRecordings(), tc.listErr

				err := run(tc.paths...)

				switch {
				case tc.wantErr == nil && err != nil:
					t.Errorf("%s(exp, %q) error = %v, want nil", call, tc.paths, err)
				case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
					t.Errorf("%s(exp, %q) error = %v, want %v", call, tc.paths, err, tc.wantErr)
				}

				var writing *experiment.RecordingWritingError
				if errors.As(err, &writing) != (tc.wantVM != "") || writing != nil && writing.VM != tc.wantVM {
					t.Errorf("%s(exp, %q) error = %#v, want a refusal that names the VM %q", call, tc.paths, err, tc.wantVM)
				}

				want := tc.wantLookups
				if call == "LocalFile" && want > 0 {
					want = len(slices.DeleteFunc(slices.Clone(tc.paths), func(p string) bool { return p == "a.log" }))
				}

				if fake.vncLookups != want {
					t.Errorf("%s(exp, %q) GetVNCRecordings calls = %d, want %d", call, tc.paths, fake.vncLookups, want)
				}
			})
		}
	}
}

func TestRecordingWritingError(t *testing.T) {
	t.Parallel()

	err := error(&experiment.RecordingWritingError{Path: "recordings/a.fb", VM: "web"})

	want := "recording still running: minimega is still writing a VNC recording of VM web to recordings/a.fb"
	if got := err.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}

	if !errors.Is(err, experiment.ErrRecordingWriting) || errors.Is(err, mm.ErrCaptureExists) {
		t.Errorf("%v wraps ErrRecordingWriting: %t, and mm.ErrCaptureExists: %t; want true and false",
			err, errors.Is(err, experiment.ErrRecordingWriting), errors.Is(err, mm.ErrCaptureExists))
	}
}

// CheckListedFile accepts a listed file that minimega can read by its name and does not still write, and gives the
// reason for each other path.
func TestCheckListedFile(t *testing.T) { //nolint:paralleltest // replaces package state
	tests := map[string]struct {
		path    string
		listErr error // of the cluster's files
		wantErr error
		wantMsg string // a part of the error, "" for none
	}{
		"a listed file":              {path: "recordings/full.fb"},
		"a listed file of any kind":  {path: "a.log"},
		"a file that is not listed":  {path: "recordings/missing.kb", wantErr: experiment.ErrFileNotFound},
		"a folder of a listed file":  {path: "recordings", wantErr: experiment.ErrFileNotFound},
		"a path that is not clean":   {path: "recordings/../a.log", wantErr: experiment.ErrInvalidFilePath},
		"an absolute path":           {path: "/a.log", wantErr: experiment.ErrInvalidFilePath},
		"no path":                    {path: "", wantErr: experiment.ErrInvalidFilePath},
		"a recording still written":  {path: "recordings/runs.fb", wantErr: experiment.ErrRecordingWriting},
		"a failed list of the files": {path: "a.log", listErr: errListing, wantErr: errListing},
		"a listed file that minimega would read as a glob": {
			path: "recordings/a*.kb", wantErr: experiment.ErrInvalidFilePath,
			wantMsg: `minimega cannot read "recordings/a*.kb" because of its characters`,
		},
		"a listed file that minimega would split": {path: "recordings/a b.kb", wantErr: experiment.ErrInvalidFilePath},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			useExperiment(t, "exp", true)

			fake := useListedFiles(t,
				file.File{Name: "full.fb", Path: "recordings/full.fb"},
				file.File{Name: "runs.fb", Path: "recordings/runs.fb"},
				file.File{Name: "a*.kb", Path: "recordings/a*.kb"},
				file.File{Name: "a b.kb", Path: "recordings/a b.kb"},
				file.File{Name: "a.log", Path: "a.log"},
			)
			if tc.listErr != nil {
				useFilesBrokenListing(t, fake, tc.listErr)
			}

			useCapture(t, "").vnc = vncRecordings()

			err := experiment.CheckListedFile(t.Context(), "exp", tc.path)

			switch {
			case tc.wantErr == nil && err != nil:
				t.Errorf("CheckListedFile(exp, %q) = %v, want nil", tc.path, err)
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
				t.Errorf("CheckListedFile(exp, %q) = %v, want %v", tc.path, err, tc.wantErr)
			case tc.wantMsg != "" && !strings.Contains(err.Error(), tc.wantMsg):
				t.Errorf("CheckListedFile(exp, %q) = %v, want one holding %q", tc.path, err, tc.wantMsg)
			}
		})
	}
}

// LocalFileExists reports a file of any kind, a dangling symbolic link and a directory too, and a path it cannot
// check, but not a missing file.
func TestLocalFileExists(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "exp", map[string]string{"a.pcap": "x", "sub/b.pcap": "y"})

	files := filepath.Join(common.PhenixBase, "images", "exp", "files")
	if err := os.Symlink(filepath.Join(common.PhenixBase, "missing"), filepath.Join(files, "link.pcap")); err != nil {
		t.Fatal(err)
	}

	tests := map[string]bool{
		"a.pcap":        true,
		"sub":           true,
		"sub/b.pcap":    true,
		"link.pcap":     true,
		"a.pcap/c.pcap": true, // not a directory: the headnode cannot tell
		"missing.pcap":  false,
		"sub/c.pcap":    false,
	}

	for clean, want := range tests {
		if got := experiment.LocalFileExists("exp", clean); got != want {
			t.Errorf("LocalFileExists(exp, %q) = %t, want %t", clean, got, want)
		}
	}
}

// WriteNewFile writes a new file in the experiment's files, makes its folders, adds a suffix for a path that is taken
// and never replaces a file; it refuses a path that is not clean.
func TestWriteNewFile(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "exp", map[string]string{"shots/a.png": "old", "shots/a-1.png": "older", "b": "plain"})

	tests := []struct {
		path, want, contents string
	}{
		{"shots/new/c.png", "shots/new/c.png", "c"},
		{"shots/a.png", "shots/a-2.png", "a2"},
		{"shots/a.png", "shots/a-3.png", "a3"},
		{"b", "b-1", "b1"},
	}

	for _, tc := range tests {
		got, err := experiment.WriteNewFile("exp", tc.path, []byte(tc.contents))
		if err != nil {
			t.Fatalf("WriteNewFile(%q) error = %v", tc.path, err)
		}

		if got != tc.want {
			t.Errorf("WriteNewFile(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}

	want := map[string]string{
		"shots/a.png": "old", "shots/a-1.png": "older", "shots/a-2.png": "a2", "shots/a-3.png": "a3",
		"shots/new/c.png": "c", "b": "plain", "b-1": "b1",
	}

	got := make(map[string]string, len(want))

	for p := range want {
		data, err := os.ReadFile(filepath.Join(common.PhenixBase, "images", "exp", "files", p))
		if err != nil {
			t.Fatalf("reading %s: %v", p, err)
		}

		got[p] = string(data)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("files after WriteNewFile mismatch (-want +got):\n%s", diff)
	}

	for _, bad := range []string{"", "../x.png", "/x.png", "a//b.png", "a/"} {
		if _, err := experiment.WriteNewFile("exp", bad, []byte("x")); !errors.Is(err, experiment.ErrInvalidFilePath) {
			t.Errorf("WriteNewFile(%q) error = %v, want %v", bad, err, experiment.ErrInvalidFilePath)
		}
	}
}

// CopyNewFile and RemoveNewFile refuse a path that is not clean, and name the file in an error but not its folder on the
// headnode.
func TestCopyNewFileErrors(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "exp", map[string]string{"shots": "a file, not a folder"})
	mmtest.Use(t, nil)

	for _, bad := range []string{"", "../x.kb", "/x.kb", "a//b.kb", "a/"} {
		if _, err := experiment.CopyNewFile("exp", bad, strings.NewReader("x"), 0); !errors.Is(err, experiment.ErrInvalidFilePath) {
			t.Errorf("CopyNewFile(%q) error = %v, want %v", bad, err, experiment.ErrInvalidFilePath)
		}

		if err := experiment.RemoveNewFile("exp", bad); !errors.Is(err, experiment.ErrInvalidFilePath) {
			t.Errorf("RemoveNewFile(%q) error = %v, want %v", bad, err, experiment.ErrInvalidFilePath)
		}
	}

	_, copyErr := experiment.CopyNewFile("exp", "shots/a.kb", strings.NewReader("x"), 0)

	for call, err := range map[string]error{
		"CopyNewFile": copyErr, "RemoveNewFile": experiment.RemoveNewFile("exp", "shots/a.kb"),
	} {
		if !errors.Is(err, syscall.ENOTDIR) || !strings.Contains(err.Error(), "shots/a.kb: ") ||
			strings.Contains(err.Error(), common.PhenixBase) {
			t.Errorf("%s(shots/a.kb) error = %v, want %v with only the path in the files", call, err, syscall.ENOTDIR)
		}
	}

	local := filepath.Join(common.PhenixBase, "images", "exp", "files", "a.kb")
	full := &fs.PathError{Op: "write", Path: local, Err: syscall.ENOSPC}

	_, err := experiment.CopyNewFile("exp", "a.kb", iotest.ErrReader(full), 0)
	if !errors.Is(err, syscall.ENOSPC) || strings.Contains(err.Error(), common.PhenixBase) {
		t.Errorf("CopyNewFile(a.kb) on a full disk error = %v, want %v without %s", err, syscall.ENOSPC, common.PhenixBase)
	}
}

// SetNewFileTime sets the modification time of a file on the headnode, and makes phenix list the files again. It refuses
// a path that is not clean, and names the file in an error but not its folder on the headnode.
func TestSetNewFileTime(t *testing.T) { //nolint:paralleltest // replaces package state
	useFilesDir(t, "exp", map[string]string{"recordings/a.kb": "x", "b.kb": "x"})

	received := mmtest.Use(t, nil)
	list := func() int {
		t.Helper()

		if _, err := file.GetExperimentFiles("exp", ""); err != nil {
			t.Fatalf("listing the files: %v", err)
		}

		return mmtest.Count(received(), "file list exp/files/ recursive")
	}

	file.InvalidateExperimentFiles("exp")
	t.Cleanup(func() { file.InvalidateExperimentFiles("exp") })

	listings := list()
	want := time.Date(2026, time.September, 29, 15, 30, 12, 0, time.UTC)

	if err := experiment.SetNewFileTime("exp", "recordings/a.kb", want); err != nil {
		t.Fatalf("SetNewFileTime(recordings/a.kb) error = %v", err)
	}

	for p, isSet := range map[string]bool{"recordings/a.kb": true, "b.kb": false} {
		info, err := os.Stat(filepath.Join(common.PhenixBase, "images", "exp", "files", p))
		if err != nil {
			t.Fatal(err)
		}

		if got := info.ModTime(); got.Equal(want) != isSet {
			t.Errorf("the modification time of %s = %v, want %v: %t", p, got.UTC(), want, isSet)
		}
	}

	if got := list() - listings; got != 1 {
		t.Errorf("listing the files after SetNewFileTime asked minimega %d times, want once", got)
	}

	for _, bad := range []string{"", "../b.kb", "/b.kb", "recordings//a.kb", "recordings/"} {
		if err := experiment.SetNewFileTime("exp", bad, want); !errors.Is(err, experiment.ErrInvalidFilePath) {
			t.Errorf("SetNewFileTime(%q) error = %v, want %v", bad, err, experiment.ErrInvalidFilePath)
		}
	}

	err := experiment.SetNewFileTime("exp", "recordings/missing.kb", want)
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "recordings/missing.kb: ") ||
		strings.Contains(err.Error(), common.PhenixBase) {
		t.Errorf("SetNewFileTime(recordings/missing.kb) error = %v, want %v with only the path in the files", err, fs.ErrNotExist)
	}
}
