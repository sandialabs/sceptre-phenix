package web

import (
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/experiment"
	"phenix/store"
	"phenix/types"
	bdoc "phenix/types/builder"
	ifaces "phenix/types/interfaces"
	"phenix/util/common"
)

// appsScenario returns scenario name with apps, for topologies plant and other.
func appsScenario(t *testing.T, name string, apps ...any) store.Config {
	t.Helper()

	c := namedScenario(t, name, "plant,other")
	c.Spec = map[string]any{"apps": apps}

	return c
}

// disabledByApp maps the name of each app of scenario to whether it is disabled.
func disabledByApp(scenario ifaces.ScenarioSpec) map[string]bool {
	apps := make(map[string]bool)
	for _, app := range scenario.Apps() {
		apps[app.Name()] = app.Disabled()
	}

	return apps
}

// TestUpdatedExperimentConfigKeepsDisabledApps asserts a Builder update of an experiment keeps the apps that the user
// disabled at create, and that every other app follows the scenario.
func TestUpdatedExperimentConfigKeepsDisabledApps(t *testing.T) {
	useTestStore(t, appsScenario(t, "base", map[string]any{"name": "caldera"}))

	off := func(name string) map[string]any { return map[string]any{"name": name, "disabled": true} }
	on := func(name string) map[string]any { return map[string]any{"name": name} }

	for _, test := range []struct {
		name     string
		saved    string // the apps that the user disabled at create
		current  []any  // the apps of the experiment before the update
		scenario store.Config
		want     map[string]bool // whether each app is disabled after the update
	}{
		{
			name:     "same scenario",
			saved:    "caldera",
			current:  []any{off("caldera"), on("tap")},
			scenario: appsScenario(t, "site", on("caldera"), on("tap")),
			want:     map[string]bool{"caldera": true, "tap": false},
		},
		{
			name:     "app from another scenario",
			saved:    "caldera",
			current:  []any{off("caldera"), on("tap")},
			scenario: appsScenario(t, "site", map[string]any{"name": "caldera", "fromScenario": "base"}, on("tap")),
			want:     map[string]bool{"caldera": true, "tap": false},
		},
		{
			name:     "different scenario with an app of that name",
			saved:    "caldera,tap",
			current:  []any{off("caldera"), off("tap")},
			scenario: appsScenario(t, "drill", on("caldera"), on("scorch")),
			want:     map[string]bool{"caldera": true, "scorch": false},
		},
		{
			name:     "app that the experiment enabled since",
			saved:    "caldera,tap",
			current:  []any{on("caldera"), off("tap")},
			scenario: appsScenario(t, "site", on("caldera"), on("tap")),
			want:     map[string]bool{"caldera": false, "tap": true},
		},
		{
			name:     "app that the experiment does not have now",
			saved:    "caldera",
			current:  []any{on("tap")},
			scenario: appsScenario(t, "site", on("caldera"), on("tap")),
			want:     map[string]bool{"caldera": true, "tap": false},
		},
		{
			name:     "app that only the scenario disabled and now enables",
			saved:    "caldera",
			current:  []any{off("caldera"), off("tap")},
			scenario: appsScenario(t, "site", on("caldera"), on("tap")),
			want:     map[string]bool{"caldera": true, "tap": false},
		},
		{
			name:     "app that the scenario now disables",
			saved:    "caldera",
			current:  []any{off("caldera"), on("tap")},
			scenario: appsScenario(t, "site", on("caldera"), off("tap")),
			want:     map[string]bool{"caldera": true, "tap": true},
		},
		{
			name:     "experiment that saved no disabled apps",
			current:  []any{off("caldera"), on("tap")},
			scenario: appsScenario(t, "site", on("caldera"), on("tap")),
			want:     map[string]bool{"caldera": false, "tap": false},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			existing := pinsExperiment(t, nil, "plc-1")
			existing.Metadata.Annotations["scenario"] = "site"
			existing.Spec["scenario"] = map[string]any{"apps": test.current}

			if test.saved != "" {
				existing.Metadata.Annotations[experiment.DisabledAppsAnnotation] = test.saved
			}

			projection := &bdoc.Topology{
				Spec: map[string]any{"nodes": pinsNodes([]string{"plc-1", "hmi"})}, VLANAliases: map[string]int{}, Warnings: nil,
			}

			spec, err := projection.SpecV1()
			if err != nil {
				t.Fatalf("SpecV1 returned error: %v", err)
			}

			updated, _, err := updatedExperimentConfig(
				&existing, spec, projection, "plant", test.scenario.Metadata.Name, &test.scenario)
			if err != nil {
				t.Fatalf("updatedExperimentConfig(%s) returned error: %v", test.scenario.Metadata.Name, err)
			}

			exp, err := types.DecodeExperimentFromConfig(*updated)
			if err != nil {
				t.Fatalf("DecodeExperimentFromConfig returned error: %v", err)
			}

			if diff := cmp.Diff(test.want, disabledByApp(exp.Spec.Scenario())); diff != "" {
				t.Errorf("updatedExperimentConfig(%s) disabled apps mismatch (-want +got):\n%s", test.scenario.Metadata.Name, diff)
			}

			if got := updated.Metadata.Annotations[experiment.DisabledAppsAnnotation]; got != test.saved {
				t.Errorf("updatedExperimentConfig(%s) saved disabled apps = %q, want %q", test.scenario.Metadata.Name, got, test.saved)
			}
		})
	}
}

// TestWorkflowApplyKeepsDisabledApps creates an experiment on a branch with two apps turned off, as the UI does. Each
// later apply of the branch takes the edited scenario and keeps those two apps off.
func TestWorkflowApplyKeepsDisabledApps(t *testing.T) {
	topology := builderConfig(t, builderKindTopology, "plant")
	topology.Spec = map[string]any{"nodes": []any{includeNode("hmi"), includeNode("ids")}}

	useTestStore(t, topology,
		appsScenario(t, "base", map[string]any{"name": "caldera"}, map[string]any{"name": "scorch", "disabled": true}),
		appsScenario(t, "soar",
			map[string]any{"name": "caldera", "fromScenario": "base"},
			map[string]any{"name": "scorch", "fromScenario": "base"},
			map[string]any{"name": "windy"},
			map[string]any{"name": "tap"}),
		appsScenario(t, "drill", map[string]any{"name": "caldera"}, map[string]any{"name": "packetbeat"}),
	)

	originalBase := common.PhenixBase
	common.PhenixBase = t.TempDir() //nolint:reassign // experiment files go to a temporary tree

	t.Cleanup(func() { common.PhenixBase = originalBase }) //nolint:reassign // restore

	server := serveAs(t, "alice", adminRole()).URL

	resp := do(t, http.MethodPost, server+"/api/v1/experiments",
		`{"name":"lab","topology":"plant","scenario":"soar","disabled_apps":["caldera","windy"],"workflow_branch":"main"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /api/v1/experiments = %d, want %d: %s", resp.StatusCode, http.StatusNoContent, readBody(t, resp))
	}

	// the branch turns scorch on in the scenario that soar takes it from
	base, err := store.NewConfig("scenario/base")
	if err != nil {
		t.Fatalf("store.NewConfig(scenario/base) error = %v", err)
	}

	if err := store.Get(base); err != nil {
		t.Fatalf("store.Get(scenario/base) error = %v", err)
	}

	base.Spec = map[string]any{"apps": []any{map[string]any{"name": "caldera"}, map[string]any{"name": "scorch"}}}
	if err := store.Update(base); err != nil {
		t.Fatalf("store.Update(scenario/base) error = %v", err)
	}

	for _, step := range []struct {
		name, scenario string // scenario is a line of the workflow config
		want           map[string]bool
	}{
		{name: "no scenario", want: map[string]bool{"caldera": true, "scorch": false, "windy": true, "tap": false}},
		{
			name: "same scenario again", scenario: "  scenario: soar\n",
			want: map[string]bool{"caldera": true, "scorch": false, "windy": true, "tap": false},
		},
		{
			name: "different scenario", scenario: "  scenario: drill\n",
			want: map[string]bool{"caldera": true, "packetbeat": false},
		},
		{
			name: "first scenario again", scenario: "  scenario: soar\n",
			want: map[string]bool{"caldera": true, "scorch": false, "windy": true, "tap": false},
		},
	} {
		body := workflowTestYAML("  auto:\n    restart: false\n  topology: plant\n" + step.scenario)

		resp := do(t, http.MethodPost, server+"/api/v1/workflow/apply/main", body, "Content-Type", mimeYAML)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("apply with %s = %d, want %d: %s", step.name, resp.StatusCode, http.StatusOK, readBody(t, resp))
		}

		exp, err := experiment.Get("lab")
		if err != nil {
			t.Fatalf("experiment.Get(lab) error = %v", err)
		}

		if diff := cmp.Diff(step.want, disabledByApp(exp.Spec.Scenario())); diff != "" {
			t.Errorf("disabled apps after an apply with %s mismatch (-want +got):\n%s", step.name, diff)
		}
	}
}
