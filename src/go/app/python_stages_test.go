package app_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/app"
)

// AppBase, the base class of the Python apps in src/python, knows each lifecycle stage. phenix runs every app of a
// scenario in every stage.
func TestPythonAppsKnowEachStage(t *testing.T) {
	t.Parallel()

	const file = "../../python/phenix_apps/apps/__init__.py"

	source, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) error = %v", file, err)
	}

	tuple := regexp.MustCompile(`(?s)valid_stages: ClassVar\[.*?\] = \((.*?)\)`).FindSubmatch(source)
	if tuple == nil {
		t.Fatalf("%s has no valid_stages tuple", file)
	}

	stages := regexp.MustCompile(`"([^"]+)"`).FindAllSubmatch(tuple[1], -1)
	got := make([]app.Action, 0, len(stages))

	for _, stage := range stages {
		got = append(got, app.Action(stage[1]))
	}

	if diff := cmp.Diff(app.Actions(), got); diff != "" {
		t.Errorf("valid_stages of AppBase and app.Actions() mismatch (-want +got):\n%s", diff)
	}
}
