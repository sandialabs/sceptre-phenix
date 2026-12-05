package plog

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata" // the child test of TestGetLogsReturnsRecentEntry loads nonUTCZone

	"github.com/google/go-cmp/cmp"
)

var (
	logFileOnce sync.Once //nolint:gochecknoglobals // one file handler per test binary
	logFilePath string    //nolint:gochecknoglobals // one file handler per test binary
)

// TestMain removes the shared log file's directory after the tests.
func TestMain(m *testing.M) {
	code := m.Run()

	if logFilePath != "" {
		_ = CloseFile()
		_ = os.RemoveAll(filepath.Dir(logFilePath))
	}

	os.Exit(code)
}

// useLogFile adds the system log file handler once for every test: adding
// it again races the rotated-file cleanup the first one started.
func useLogFile(t *testing.T) string {
	t.Helper()

	logFileOnce.Do(func() {
		dir, err := os.MkdirTemp("", "plog-test-") //nolint:usetesting // outlives the first test; TestMain removes it
		if err != nil {
			t.Fatalf("os.MkdirTemp() error = %v", err)
		}

		logFilePath = filepath.Join(dir, "phenix.log")
		AddFileHandler(logFilePath, GetDefaultFileHandlerOpts())
	})

	return logFilePath
}

// nonUTCZone is the local zone of the child process that
// TestGetLogsReturnsRecentEntry starts. It has no daylight saving time.
const nonUTCZone = "Asia/Kolkata"

// GetLogs finds an entry just written, also when the local zone is not UTC:
// the writer and the reader must use the same zone.
func TestGetLogsReturnsRecentEntry(t *testing.T) {
	if _, offset := time.Now().Zone(); offset == 0 {
		if os.Getenv("TZ") == nonUTCZone {
			t.Fatalf("local zone is UTC with TZ=%s, want a non-UTC zone", nonUTCZone)
		}

		runInZone(t, nonUTCZone)

		return
	}

	useLogFile(t)

	Info(TypeSystem, "recent entry for GetLogs test")

	logs, err := GetLogs(time.Now().Add(-10*time.Minute), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("GetLogs: %v", err)
	}

	for _, l := range logs {
		if strings.Contains(l.Message, "recent entry for GetLogs test") {
			return
		}
	}

	t.Fatalf("entry not found in recent window (got %d entries)", len(logs))
}

// runInZone runs the current test again in a child test binary whose local
// zone is zone, because the process reads TZ only once.
func runInZone(t *testing.T, zone string) {
	t.Helper()

	args := []string{"-test.run=^" + t.Name() + "$", "-test.count=1", "-test.v"}

	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	cmd.Env = append(os.Environ(), "TZ="+zone)

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s with TZ=%s failed: %v\n%s", t.Name(), zone, err, out)
	}

	if !strings.Contains(string(out), "--- PASS: "+t.Name()) {
		t.Fatalf("%s with TZ=%s did not run:\n%s", t.Name(), zone, out)
	}
}

// LogFilePath names the file the file handler writes, for downloads of it.
func TestLogFilePath(t *testing.T) {
	path := useLogFile(t)

	if got := LogFilePath(); got != path {
		t.Errorf("LogFilePath() = %q, want %q", got, path)
	}
}

// The config watcher and POST /settings change the log file limits while
// records go to the file. LogFileLimits then gives the last values. Run with
// -race: an unlocked change of a limit is a data race.
func TestChangeLogFileLimitsWhileLogging(t *testing.T) {
	useLogFile(t)

	t.Cleanup(func() {
		defaults := GetDefaultFileHandlerOpts()
		ChangeMaxLogFileSize(defaults.MaxSize)
		ChangeMaxLogFileBackups(defaults.MaxBackups)
		ChangeMaxLogFileAge(defaults.MaxAge)
	})

	const changes = 100

	var wg sync.WaitGroup

	wg.Add(2)

	go func() {
		defer wg.Done()

		for i := range changes {
			Info(TypeSystem, "entry while the log file limits change", "i", i)
		}
	}()

	go func() {
		defer wg.Done()

		for i := range changes {
			ChangeMaxLogFileSize(100 + i)
			ChangeMaxLogFileBackups(3 + i)
			ChangeMaxLogFileAge(90 + i)
			_ = LogFileLimits()
		}
	}()

	wg.Wait()

	want := FileHandlerOpts{MaxSize: 100 + changes - 1, MaxAge: 90 + changes - 1, MaxBackups: 3 + changes - 1}
	if got := LogFileLimits(); got != want {
		t.Errorf("LogFileLimits() = %+v, want %+v", got, want)
	}
}

// The cache sits next to the system log. phenix no longer creates the log
// directory at startup, so the first cache save creates it.
func TestSaveCacheCreatesDirectory(t *testing.T) {
	cacheLock.Lock()
	saved := cachePath
	cachePath = filepath.Join(t.TempDir(), "logs", "lookupCache.json")
	want := cachePath
	cacheLock.Unlock()

	t.Cleanup(func() {
		cacheLock.Lock()
		cachePath = saved
		cacheLock.Unlock()
	})

	if err := saveCache(); err != nil {
		t.Fatalf("saveCache() error = %v", err)
	}

	if _, err := os.Stat(want); err != nil {
		t.Errorf("os.Stat(%q) error = %v, want the saved cache", want, err)
	}
}

// Before the first log write, the log directory may not exist yet. The cache
// rebuild then finds no log files instead of failing.
func TestLogFilesInMissingDirectory(t *testing.T) {
	cacheLock.Lock()
	saved := cachePath
	cachePath = filepath.Join(t.TempDir(), "missing", "lookupCache.json")
	cacheLock.Unlock()

	t.Cleanup(func() {
		cacheLock.Lock()
		cachePath = saved
		cacheLock.Unlock()
	})

	if got := getLogFilesInDirectory(); len(got) != 0 {
		t.Errorf("getLogFilesInDirectory() = %v, want none", got)
	}
}

// A record with structured attributes reaches the log file and comes back from
// GetLogs with them in Attrs, still in the message. A record without them has
// no Attrs.
func TestGetLogsCarriesStructuredAttrs(t *testing.T) {
	useLogFile(t)

	Info(TypeMinimega, "attrs round trip", "mm_vm", "v9", "mm_ns", "ns9")
	Info(TypeMinimega, "no attrs round trip")

	logs, err := GetLogs(time.Now().Add(-10*time.Minute), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("GetLogs: %v", err)
	}

	got := map[string]LogEntry{}

	for _, l := range logs {
		got[strings.Fields(l.Message)[0]+" "+strings.Fields(l.Message)[1]] = l
	}

	with := got["attrs round"]
	if want := (map[string]string{"mm_vm": "v9", "mm_ns": "ns9"}); !cmp.Equal(with.Attrs, want) {
		t.Errorf("Attrs = %v, want %v", with.Attrs, want)
	}

	if !strings.Contains(with.Message, "mm_vm=v9") {
		t.Errorf("Message = %q, want it with mm_vm=v9", with.Message)
	}

	if without := got["no attrs"]; without.Attrs != nil {
		t.Errorf("Attrs = %v, want nil", without.Attrs)
	}
}
