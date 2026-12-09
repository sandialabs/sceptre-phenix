// Package apptest has user apps for tests of code that runs the stages of
// the apps of several experiments.
package apptest

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"phenix/util/mm"
	"phenix/util/testenv"
)

// noCluster is minimega with a cluster of no hosts, which a user app run
// reads. Every other call goes to the embedded minimega.
type noCluster struct {
	mm.MM
}

func (noCluster) GetClusterHosts(bool, bool) (mm.Hosts, error) {
	return nil, nil
}

// Meet puts the user app phenix-app-<name> first on PATH until the test ends,
// and gives minimega a cluster of no hosts, so that the app can run. The
// given stage of the app ends only when that stage runs in count experiments
// at the same time. Each run of the stage leaves a file in the directory met.
// A run that waits 10 seconds for the others fails and leaves a file in the
// directory late. Code that takes the experiments one after another
// therefore fails the stage of the first one.
func Meet(tb testing.TB, name, stage string, count int) (string, string) {
	tb.Helper()

	testenv.RequireCommands(tb, "sh", "cat", "ls", "wc", "sleep")

	original := mm.DefaultMM
	mm.DefaultMM = noCluster{MM: original} //nolint:reassign // install test double

	tb.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore

	dir, met, late := tb.TempDir(), tb.TempDir(), tb.TempDir()

	script := `#!/bin/sh
input=$(cat)
if [ "$1" = ` + stage + ` ]; then
  : > '` + met + `'/$$
  tries=0
  while [ "$(ls '` + met + `' | wc -l)" -lt ` + strconv.Itoa(count) + ` ]; do
    tries=$((tries + 1))
    if [ "$tries" -gt 100 ]; then
      : > '` + late + `'/$$
      exit 1
    fi
    sleep 0.1
  done
fi
printf '%s' "$input"
`

	//nolint:gosec // G306 the test runs the app
	if err := os.WriteFile(filepath.Join(dir, "phenix-app-"+name), []byte(script), 0o700); err != nil {
		tb.Fatalf("os.WriteFile(phenix-app-%s) error = %v", name, err)
	}

	tb.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	return met, late
}

// Files counts the files in dir, one of the directories that Meet returns.
func Files(tb testing.TB, dir string) int {
	tb.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		tb.Fatalf("os.ReadDir(%s) error = %v", dir, err)
	}

	return len(entries)
}
