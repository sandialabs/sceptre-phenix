package shell_test

import (
	"os"
	"path/filepath"
	"testing"

	"phenix/util/shell"
)

// FindCommand finds a program through its folder only as the file of that
// name directly in the folder: a name never reaches a file elsewhere, such as
// one in a parent folder. Any other result is the name itself, as
// [exec.LookPath] gives a path.
func FuzzFindCommand(f *testing.F) {
	root := f.TempDir()
	apps := filepath.Join(root, "a", "b")

	if err := os.MkdirAll(apps, 0o755); err != nil {
		f.Fatalf("making %s: %v", apps, err)
	}

	for _, path := range []string{filepath.Join(root, "x"), filepath.Join(root, "a", "x"), filepath.Join(apps, "x")} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
			f.Fatalf("writing %s: %v", path, err)
		}
	}

	f.Chdir(f.TempDir())
	f.Setenv("PATH", "")

	for _, name := range []string{"x", "", ".", "..", "/", "../x", "../../x", "b/../x", "x/", "./x", "x\x00"} {
		f.Add(name)
	}

	f.Fuzz(func(t *testing.T, name string) {
		got, ok := shell.FindCommand(name, apps)
		if !ok || got == name {
			return
		}

		if got != filepath.Join(apps, name) || filepath.Dir(got) != apps {
			t.Errorf("FindCommand(%q, %q) = %q, want a file directly in the folder", name, apps, got)
		}
	})
}
