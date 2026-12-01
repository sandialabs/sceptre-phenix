package shell_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"phenix/util/shell"
)

// programDirs makes a program folder, apps, and a PATH folder, path, for the
// FindCommand and FindCommandsWithPrefix tests. Each holds programs, files
// that are not programs, and links. The parent of apps holds an executable
// escape, which a name with a path separator could reach.
func programDirs(t *testing.T) (string, string) {
	t.Helper()

	root := t.TempDir()
	apps := filepath.Join(root, "apps", "bin")
	path := filepath.Join(root, "path")

	for _, dir := range []string{apps, path, filepath.Join(apps, testPrefix+"folder")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("making %s: %v", dir, err)
		}
	}

	writeFile(t, filepath.Join(apps, testPrefix+"both"), 0o755)
	writeFile(t, filepath.Join(apps, testPrefix+"apps-only"), 0o755)
	writeFile(t, filepath.Join(apps, testPrefix+"noexec"), 0o644)
	writeFile(t, filepath.Join(root, "apps", "escape"), 0o755)
	writeFile(t, filepath.Join(root, "real"), 0o755)

	for link, target := range map[string]string{
		testPrefix + "link":     filepath.Join(root, "real"),
		testPrefix + "dangling": filepath.Join(root, "gone"),
	} {
		if err := os.Symlink(target, filepath.Join(apps, link)); err != nil {
			t.Fatalf("making symlink: %v", err)
		}
	}

	for _, name := range []string{"both", "noexec", "folder", "dangling", "path-only"} {
		writeFile(t, filepath.Join(path, testPrefix+name), 0o755)
	}

	return apps, path
}

// FindCommand returns the program in the folders it is given first, then the
// one on PATH. It skips a file that is not an executable regular file after
// symlinks, a relative or missing folder, and a name that is not a base
// name, so that the name cannot leave the folder.
func TestFindCommand(t *testing.T) {
	apps, path := programDirs(t)
	missing := filepath.Join(apps, "missing")

	t.Chdir(filepath.Dir(apps))
	t.Setenv("PATH", path)

	tests := []struct {
		name   string
		dirs   []string
		want   string
		wantOK bool
	}{
		{name: "both", dirs: []string{apps}, want: filepath.Join(apps, testPrefix+"both"), wantOK: true},
		{name: "both", dirs: nil, want: filepath.Join(path, testPrefix+"both"), wantOK: true},
		{name: "both", dirs: []string{missing, apps}, want: filepath.Join(apps, testPrefix+"both"), wantOK: true},
		{name: "both", dirs: []string{"bin"}, want: filepath.Join(path, testPrefix+"both"), wantOK: true},
		{name: "apps-only", dirs: []string{apps}, want: filepath.Join(apps, testPrefix+"apps-only"), wantOK: true},
		{name: "apps-only", dirs: []string{"bin"}, want: "", wantOK: false},
		{name: "link", dirs: []string{apps}, want: filepath.Join(apps, testPrefix+"link"), wantOK: true},
		{name: "noexec", dirs: []string{apps}, want: filepath.Join(path, testPrefix+"noexec"), wantOK: true},
		{name: "folder", dirs: []string{apps}, want: filepath.Join(path, testPrefix+"folder"), wantOK: true},
		{name: "dangling", dirs: []string{apps}, want: filepath.Join(path, testPrefix+"dangling"), wantOK: true},
		{name: "path-only", dirs: []string{apps}, want: filepath.Join(path, testPrefix+"path-only"), wantOK: true},
		{name: "missing", dirs: []string{apps}, want: "", wantOK: false},
		{name: "x/../../escape", dirs: []string{apps}, want: "", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := shell.FindCommand(testPrefix+tt.name, tt.dirs...)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("FindCommand(%q, %q) = %q, %t, want %q, %t", testPrefix+tt.name, tt.dirs, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// FindCommand never looks in a folder for a name that is not a base name.
func TestFindCommandNames(t *testing.T) {
	root := t.TempDir()
	apps := filepath.Join(root, "apps", "bin")

	if err := os.MkdirAll(apps, 0o755); err != nil {
		t.Fatalf("making %s: %v", apps, err)
	}

	writeFile(t, filepath.Join(root, "escape"), 0o755)
	writeFile(t, filepath.Join(root, "apps", "escape"), 0o755)

	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")

	for _, name := range []string{"", ".", "..", "/", "../escape", "x/../../escape", "x/../../../escape", "escape/"} {
		if got, ok := shell.FindCommand(name, apps); ok {
			t.Errorf("FindCommand(%q, %q) = %q, true, want not found", name, apps, got)
		}
	}
}

// FindCommandsWithPrefix lists the programs in the folders it is given before
// those on PATH, each name once, and skips what FindCommand skips.
func TestFindCommandsWithPrefixDirs(t *testing.T) {
	apps, path := programDirs(t)

	t.Chdir(filepath.Dir(apps))
	t.Setenv("PATH", path)

	tests := []struct {
		name string
		dirs []string
		want []string
	}{
		{
			name: "folder first",
			dirs: []string{filepath.Join(apps, "missing"), apps},
			want: []string{"apps-only", "both", "link", "dangling", "folder", "noexec", "path-only"},
		},
		{
			name: "relative folder",
			dirs: []string{"bin"},
			want: []string{"both", "dangling", "folder", "noexec", "path-only"},
		},
		{
			name: "no folder",
			dirs: nil,
			want: []string{"both", "dangling", "folder", "noexec", "path-only"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shell.FindCommandsWithPrefix(testPrefix, tt.dirs...)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("FindCommandsWithPrefix(%q, %q) mismatch (-want +got):\n%s", testPrefix, tt.dirs, diff)
			}
		})
	}
}

// For any name, a program that FindCommand finds through a folder is the file
// of that name directly in the folder.
func TestFindCommandStaysInFolder(t *testing.T) {
	root := t.TempDir()
	apps := filepath.Join(root, "a", "b")

	if err := os.MkdirAll(apps, 0o755); err != nil {
		t.Fatalf("making %s: %v", apps, err)
	}

	for _, path := range []string{filepath.Join(root, "x"), filepath.Join(root, "a", "x"), filepath.Join(apps, "x")} {
		writeFile(t, path, 0o755)
	}

	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")

	rapid.Check(t, func(rt *rapid.T) {
		parts := rapid.SliceOfN(rapid.SampledFrom([]string{"x", ".", "..", "", "b"}), 1, 4).Draw(rt, "parts")
		name := strings.Join(parts, rapid.SampledFrom([]string{"/", string(filepath.Separator)}).Draw(rt, "separator"))

		got, ok := shell.FindCommand(name, apps)
		if ok && got != filepath.Join(apps, name) {
			rt.Errorf("FindCommand(%q, %q) = %q, want a file directly in the folder", name, apps, got)
		}

		if ok && name != "x" {
			rt.Errorf("FindCommand(%q, %q) = %q, want only x found", name, apps, got)
		}
	})
}
