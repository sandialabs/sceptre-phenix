package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"phenix/app"
	"phenix/util/common"
	"phenix/util/testenv"
)

// useAppsDir sets common.AppsBase to a new directory until the test ends, and
// returns the directory of user programs in it.
func useAppsDir(t *testing.T) string {
	t.Helper()

	saved := common.AppsBase
	common.AppsBase = t.TempDir() //nolint:reassign // configuration of the test

	t.Cleanup(func() { common.AppsBase = saved }) //nolint:reassign // restore

	bin := common.UserProgramDir()
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatalf("os.MkdirAll(%s) error = %v", bin, err)
	}

	return bin
}

// writeMarkerApp writes the user app phenix-app-<name> to dir. The app writes
// marker to $PHENIX_TEST_OUT/<name>.
func writeMarkerApp(t *testing.T, dir, name, marker string) {
	t.Helper()

	script := "#!/bin/sh\ncat > /dev/null\necho " + marker + " > \"$PHENIX_TEST_OUT/" + name + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, app.UserAppPrefix+name), []byte(script), 0o700); err != nil {
		t.Fatalf("os.WriteFile(%s%s) error = %v", app.UserAppPrefix, name, err)
	}
}

// A user app found in the user program directory is listed and runs, also
// in place of a user app of the same name on PATH.
func TestUserAppInAppsDir(t *testing.T) { //nolint:paralleltest // sets common.AppsBase, PATH and mm.DefaultMM
	testenv.RequireCommands(t, "sh", "cat")

	bin, path, out := useAppsDir(t), t.TempDir(), t.TempDir()

	writeMarkerApp(t, bin, "test-apps-dir-only", "apps")
	writeMarkerApp(t, bin, "test-apps-dir-both", "apps")
	writeMarkerApp(t, path, "test-apps-dir-both", "path")

	t.Setenv("PATH", path+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PHENIX_TEST_OUT", out)
	useCountingMM(t)

	names := []string{"test-apps-dir-only", "test-apps-dir-both"}
	exp := runningStageExperiment(t, names...)

	for _, name := range names {
		if listed := app.List(); !slices.Contains(listed, name) {
			t.Errorf("List() = %v, want it to hold %s", listed, name)
		}

		user := app.GetApp(name)
		if err := user.Init(app.Name(name)); err != nil {
			t.Fatalf("Init(Name(%s)) error = %v", name, err)
		}

		if err := user.Configure(context.Background(), exp); err != nil {
			t.Fatalf("Configure(%s) error = %v", name, err)
		}

		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatalf("os.ReadFile(what %s wrote) error = %v", name, err)
		}

		if got := strings.TrimSpace(string(data)); got != "apps" {
			t.Errorf("Configure(%s) ran the app that writes %q, want the one in %s that writes apps", name, got, bin)
		}
	}
}

// GetApp returns the user app for the name of a built-in app when its program
// is only in the user program directory, and the built-in app for another
// name.
func TestGetAppInAppsDir(t *testing.T) { //nolint:paralleltest // sets common.AppsBase and PATH
	bin := useAppsDir(t)

	writeMarkerApp(t, bin, "ntp", "apps")
	t.Setenv("PATH", t.TempDir())

	if got := app.GetApp("ntp"); !isUserApp(got) {
		t.Errorf("GetApp(ntp) = %T, want *app.UserApp, since %s has phenix-app-ntp", got, bin)
	}

	if got := app.GetApp("vrouter"); isUserApp(got) {
		t.Errorf("GetApp(vrouter) = %T, want the built-in app", got)
	}
}

// isUserApp tells if a is the app that runs a user app program.
func isUserApp(a app.App) bool {
	_, ok := a.(*app.UserApp)

	return ok
}

// A user app that is in neither place fails with ErrUserAppNotFound, which
// names the user program directory, and a name that leaves the user program
// directory is not looked up there.
func TestUserAppNotInAppsDir(t *testing.T) { //nolint:paralleltest // sets common.AppsBase and PATH
	bin, out := useAppsDir(t), t.TempDir()

	writeMarkerApp(t, filepath.Dir(bin), "escape", "escape")

	t.Setenv("PATH", t.TempDir())
	t.Setenv("PHENIX_TEST_OUT", out)
	useCountingMM(t)

	for _, name := range []string{"missing", "x/../../" + app.UserAppPrefix + "escape"} {
		exp := runningStageExperiment(t, name)

		user := app.GetApp(name)
		if err := user.Init(app.Name(name)); err != nil {
			t.Fatalf("Init(Name(%s)) error = %v", name, err)
		}

		err := user.Configure(context.Background(), exp)
		if !errors.Is(err, app.ErrUserAppNotFound) {
			t.Errorf("Configure(%s) error = %v, want %v", name, err, app.ErrUserAppNotFound)
		}

		// docs/content/troubleshooting.md quotes this message
		message := "external user app " + app.UserAppPrefix + name + " does not exist in " + bin +
			" or in your path: user app not found"
		if err == nil || !strings.HasSuffix(err.Error(), message) {
			t.Errorf("Configure(%s) error = %v, want one that ends in %q", name, err, message)
		}
	}

	if _, err := os.Stat(filepath.Join(out, "escape")); err == nil {
		t.Errorf("Configure ran %s, a program outside %s", filepath.Join(filepath.Dir(bin), app.UserAppPrefix+"escape"), bin)
	}
}
