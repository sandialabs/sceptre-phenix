package scheduler

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/util/common"
	"phenix/util/testenv"
)

// writeUserScheduler writes the user scheduler phenix-scheduler-<name> to dir.
// It schedules vm1 on host.
func writeUserScheduler(t *testing.T, dir, name, host string) {
	t.Helper()

	script := "#!/bin/sh\ncat > /dev/null\necho '{\"spec\":{\"schedules\":{\"vm1\":\"" + host + "\"}}}'\n"
	if err := os.WriteFile(filepath.Join(dir, "phenix-scheduler-"+name), []byte(script), 0o700); err != nil {
		t.Fatalf("writing user scheduler %s error = %v", name, err)
	}
}

// A user scheduler in the user program directory is listed and runs, also in
// place of a user scheduler of the same name on PATH. One in neither place
// fails with ErrUserSchedulerNotFound, which names the directory.
func TestUserSchedulerInAppsDir(t *testing.T) { //nolint:paralleltest // sets common.AppsBase and PATH, shares the fake minimega
	testenv.RequireCommands(t, "sh", "cat")

	saved := common.AppsBase
	common.AppsBase = t.TempDir() //nolint:reassign // configuration of the test

	t.Cleanup(func() { common.AppsBase = saved }) //nolint:reassign // restore

	bin, path := common.UserProgramDir(), t.TempDir()
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatalf("os.MkdirAll(%s) error = %v", bin, err)
	}

	writeUserScheduler(t, bin, "apps-only", "compute2")
	writeUserScheduler(t, bin, "apps-both", "compute2")
	writeUserScheduler(t, path, "apps-both", "compute1")

	t.Setenv("PATH", path+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, name := range []string{"apps-only", "apps-both"} {
		t.Run(name, func(t *testing.T) {
			useScanMinimega(t, scanMesh{})

			if listed := List(); !slices.Contains(listed, name) {
				t.Errorf("List() = %v, want it to hold %s", listed, name)
			}

			if !slices.Contains(Available(), Info{Name: name, Builtin: false, Description: ""}) {
				t.Errorf("Available() = %v, want it to hold the user scheduler %s", Available(), name)
			}

			spec := schedulerSpec(t, nil)
			if _, err := Schedule(t.Context(), name, spec); err != nil {
				t.Fatalf("Schedule(%s) error = %v", name, err)
			}

			if diff := cmp.Diff(map[string]string{"vm1": "compute2"}, spec.Schedules()); diff != "" {
				t.Errorf("Schedule(%s) schedules mismatch (-want +got):\n%s", name, diff)
			}
		})
	}

	t.Run("missing", func(t *testing.T) {
		useScanMinimega(t, scanMesh{})

		_, err := Schedule(t.Context(), "apps-missing", schedulerSpec(t, nil))
		if !errors.Is(err, ErrUserSchedulerNotFound) {
			t.Errorf("Schedule(apps-missing) error = %v, want %v", err, ErrUserSchedulerNotFound)
		}

		// docs/content/troubleshooting.md quotes the message of a user app, which this one matches
		message := "external user scheduler phenix-scheduler-apps-missing does not exist in " + bin +
			" or in your path: user scheduler not found"
		if err == nil || !strings.HasSuffix(err.Error(), message) {
			t.Errorf("Schedule(apps-missing) error = %v, want one that ends in %q", err, message)
		}
	})
}
