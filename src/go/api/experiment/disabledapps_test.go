package experiment_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/config"
	"phenix/api/experiment"
	"phenix/store"
	"phenix/types"
)

// createWithDisabledApps creates experiment exp of a scenario with apps app-a
// and app-b, with the apps in disabled turned off, and returns its config.
func createWithDisabledApps(t *testing.T, disabled ...string) *store.Config {
	t.Helper()

	useTestStore(t)

	for _, c := range []*store.Config{annotationTestTopology(), scenarioTestConfig("annotated")} {
		if err := store.Create(c); err != nil {
			t.Fatalf("storing %s %s: %v", c.Kind, c.Metadata.Name, err)
		}
	}

	err := experiment.Create(
		t.Context(),
		experiment.CreateWithName("exp"),
		experiment.CreateWithTopology("annotated"),
		experiment.CreateWithScenario("scn"),
		experiment.CreatedWithDisabledApplications(disabled),
	)
	if err != nil {
		t.Fatalf("Create(exp) error = %v", err)
	}

	c, err := config.Get("experiment/exp")
	if err != nil {
		t.Fatalf("config.Get(experiment/exp) error = %v", err)
	}

	return c
}

// Create saves the apps that the user disabled, and nothing when there are none.
func TestCreateSavesTheDisabledApps(t *testing.T) { //nolint:paralleltest // replaces package state
	c := createWithDisabledApps(t, "app-b", "app-a")
	if got := c.Metadata.Annotations[experiment.DisabledAppsAnnotation]; got != "app-b,app-a" {
		t.Errorf("Create(exp) annotation %s = %q, want %q", experiment.DisabledAppsAnnotation, got, "app-b,app-a")
	}

	c = createWithDisabledApps(t)
	if got, ok := c.Metadata.Annotations[experiment.DisabledAppsAnnotation]; ok {
		t.Errorf("Create(exp) with no disabled apps set annotation %s to %q", experiment.DisabledAppsAnnotation, got)
	}
}

// setApps makes the apps of the scenario of c, an experiment, the given apps.
func setApps(t *testing.T, c *store.Config, apps ...any) {
	t.Helper()

	scenario, ok := c.Spec["scenario"].(map[string]any)
	if !ok {
		t.Fatalf("spec.scenario of %s = %T, want a map", c.Metadata.Name, c.Spec["scenario"])
	}

	scenario["apps"] = apps
}

// An update that enables an app takes it off the saved list, and an update that removes an app does not. A later
// scenario that disables the enabled app then does not count as the user's choice.
func TestUpdatesDropTheAppsTheyEnable(t *testing.T) { //nolint:paralleltest // replaces package state
	c := createWithDisabledApps(t, "app-a", "app-b")

	on := func(name string) any { return map[string]any{"name": name} }
	off := func(name string) any { return map[string]any{"name": name, "disabled": true} }

	for _, step := range []struct {
		name string
		apps []any
		want string
	}{
		{name: "both disabled", apps: []any{off("app-a"), off("app-b")}, want: "app-a,app-b"},
		{name: "app-b gone", apps: []any{off("app-a")}, want: "app-a,app-b"},
		{name: "app-a enabled", apps: []any{on("app-a"), off("app-b")}, want: "app-b"},
		{name: "app-a disabled again", apps: []any{off("app-a"), off("app-b")}, want: "app-b"},
		{name: "both enabled", apps: []any{on("app-a"), on("app-b")}, want: ""},
	} {
		setApps(t, c, step.apps...)

		if err := config.Update("experiment/exp", c); err != nil {
			t.Fatalf("config.Update(experiment/exp) with %s error = %v", step.name, err)
		}

		var err error
		if c, err = config.Get("experiment/exp"); err != nil {
			t.Fatalf("config.Get(experiment/exp) error = %v", err)
		}

		if got, ok := c.Metadata.Annotations[experiment.DisabledAppsAnnotation]; got != step.want || ok != (step.want != "") {
			t.Errorf("annotation %s after an update with %s = %q (set: %t), want %q",
				experiment.DisabledAppsAnnotation, step.name, got, ok, step.want)
		}
	}
}

// A copy of an experiment, made with a config create, keeps the saved apps that the copy does not enable.
func TestConfigCreateKeepsTheSavedDisabledApps(t *testing.T) { //nolint:paralleltest // replaces package state
	c := createWithDisabledApps(t, "app-a", "app-b")
	c.Metadata.Name = "copy"

	setApps(t, c, map[string]any{"name": "app-a"}, map[string]any{"name": "app-b", "disabled": true})

	created, err := config.Create(config.CreateFromConfig(c), config.CreateWithValidation())
	if err != nil {
		t.Fatalf("config.Create(experiment/copy) error = %v", err)
	}

	if got := created.Metadata.Annotations[experiment.DisabledAppsAnnotation]; got != "app-b" {
		t.Errorf("config.Create(experiment/copy) annotation %s = %q, want app-b", experiment.DisabledAppsAnnotation, got)
	}
}

// A config update keeps the saved apps, whether it changes or drops the annotation, and a file without the
// annotation is no change to apply.
func TestUpdatesKeepTheSavedDisabledApps(t *testing.T) { //nolint:paralleltest // replaces package state
	tests := []struct {
		name string
		edit func(store.Annotations)
	}{
		{name: "an update that changes them", edit: func(a store.Annotations) { a[experiment.DisabledAppsAnnotation] = "app-a" }},
		{name: "an update that drops them", edit: func(a store.Annotations) { delete(a, experiment.DisabledAppsAnnotation) }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := createWithDisabledApps(t, "app-b")
			tc.edit(c.Metadata.Annotations)

			compared, err := config.Compare(c)
			if err != nil {
				t.Fatalf("config.Compare(experiment/exp) error = %v", err)
			}

			if compared.Changed() {
				t.Errorf("config.Compare(experiment/exp) reports a change:\n%s", cmp.Diff(compared.StoredYAML, compared.FileYAML))
			}

			if err := config.Update("experiment/exp", c); err != nil {
				t.Fatalf("config.Update(experiment/exp) error = %v", err)
			}

			got, err := config.Get("experiment/exp")
			if err != nil {
				t.Fatalf("config.Get(experiment/exp) error = %v", err)
			}

			if list := got.Metadata.Annotations[experiment.DisabledAppsAnnotation]; list != "app-b" {
				t.Errorf("annotation %s after the update = %q, want app-b", experiment.DisabledAppsAnnotation, list)
			}
		})
	}
}

func TestUserDisabledApps(t *testing.T) {
	t.Parallel()

	apps := []any{
		map[string]any{"name": "caldera", "disabled": true},
		map[string]any{"name": "packetbeat"},
		map[string]any{"name": "scorch", "disabled": true},
	}

	tests := []struct {
		name  string
		saved string
		spec  map[string]any
		want  []string
	}{
		{name: "nothing saved", spec: map[string]any{"scenario": map[string]any{"apps": apps}}},
		{name: "no scenario", saved: "caldera", spec: map[string]any{}, want: []string{"caldera"}},
		{
			name:  "an app that the experiment enables and one that it does not have",
			saved: "caldera,packetbeat,windy",
			spec:  map[string]any{"scenario": map[string]any{"apps": apps}},
			want:  []string{"caldera", "windy"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c := store.Config{
				Version:  "phenix.sandia.gov/v1",
				Kind:     "Experiment",
				Metadata: store.ConfigMetadata{Name: "exp"},
				Spec:     tc.spec,
			}
			if tc.saved != "" {
				c.Metadata.Annotations = store.Annotations{experiment.DisabledAppsAnnotation: tc.saved}
			}

			exp, err := types.DecodeExperimentFromConfig(c)
			if err != nil {
				t.Fatalf("DecodeExperimentFromConfig(exp) error = %v", err)
			}

			if diff := cmp.Diff(tc.want, experiment.UserDisabledApps(exp)); diff != "" {
				t.Errorf("UserDisabledApps(exp) (-want +got):\n%s", diff)
			}
		})
	}
}
