package workflow_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/config"
	"phenix/api/workflow"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	v1 "phenix/types/version/v1"
	v2 "phenix/types/version/v2"
)

// markedConfig returns the config kind/name with the mark of branch, or with
// no annotations when branch is empty.
func markedConfig(kind, name, branch string) store.Config {
	c := store.Config{Kind: kind, Metadata: store.ConfigMetadata{Name: name}}
	if branch != "" {
		c.Metadata.Annotations = store.Annotations{workflow.BranchAnnotation: branch}
	}

	return c
}

func TestMarkConfig(t *testing.T) {
	t.Parallel()

	const key = workflow.BranchAnnotation

	tests := []struct {
		name         string
		kind, branch string
		annotations  store.Annotations
		want         store.Annotations
	}{
		{name: "topology", kind: "Topology", branch: "lab", want: store.Annotations{key: "lab"}},
		{name: "scenario", kind: "Scenario", branch: "lab", want: store.Annotations{key: "lab"}},
		{name: "image", kind: "Image", branch: "lab", want: store.Annotations{key: "lab"}},
		{
			name: "keeps the other annotations", kind: "Scenario", branch: "lab",
			annotations: store.Annotations{"topology": "lab"}, want: store.Annotations{"topology": "lab", key: "lab"},
		},
		{
			name: "replaces the mark of another branch", kind: "Topology", branch: "lab",
			annotations: store.Annotations{key: "dev"}, want: store.Annotations{key: "lab"},
		},
		{name: "experiment", kind: "Experiment", branch: "lab"},
		{name: "user", kind: "User", branch: "lab"},
		{name: "role", kind: "Role", branch: "lab"},
		{name: "branch name that no delete takes", kind: "Topology", branch: "feature/x"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := store.Config{Kind: tt.kind, Metadata: store.ConfigMetadata{Name: "x", Annotations: tt.annotations}}
			workflow.MarkConfig(&c, tt.branch)

			if diff := cmp.Diff(tt.want, c.Metadata.Annotations); diff != "" {
				t.Errorf("annotations after MarkConfig(%s, %q) mismatch (-want +got):\n%s", tt.kind, tt.branch, diff)
			}
		})
	}
}

func TestMarkedConfigs(t *testing.T) {
	t.Parallel()

	configs := store.Configs{
		markedConfig("Topology", "b", "lab"),
		markedConfig("Topology", "a", "lab"),
		markedConfig("Topology", "dev", "dev"),
		markedConfig("Topology", "plain", ""),
		markedConfig("Topology", "prefix", "lab2"),
		markedConfig("Scenario", "a", "lab"),
		markedConfig("Image", "a", "lab"),
		markedConfig("Experiment", "a", "lab"),
		markedConfig("User", "a", "lab"),
		markedConfig("Role", "a", "lab"),
	}

	marked := workflow.MarkedConfigs(configs, "lab")

	got := make([]string, 0, len(marked))
	for _, c := range marked {
		got = append(got, c.FullName())
	}

	if diff := cmp.Diff([]string{"Image/a", "Scenario/a", "Topology/a", "Topology/b"}, got); diff != "" {
		t.Errorf("MarkedConfigs(lab) mismatch (-want +got):\n%s", diff)
	}
}

// usingExperiment returns an experiment made from topology and scenario, with
// the includes of its own topology and one app for each scenario in from.
func usingExperiment(name, topology, scenario string, includes, from []string) types.Experiment {
	exp := planExp(name, false)
	exp.Metadata.Annotations = store.Annotations{}

	if topology != "" {
		exp.Metadata.Annotations["topology"] = topology
	}

	if scenario != "" {
		exp.Metadata.Annotations["scenario"] = scenario
	}

	apps := make([]*v2.ScenarioApp, 0, len(from)+1)
	apps = append(apps, &v2.ScenarioApp{NameF: "plain"})

	for _, source := range from {
		apps = append(apps, &v2.ScenarioApp{NameF: "app-" + source, FromScenarioF: source})
	}

	exp.Spec = &v1.ExperimentSpec{
		TopologyF: &v1.TopologySpec{IncludeTopologiesF: includes},
		ScenarioF: &v2.ScenarioSpec{AppsF: apps},
	}

	return exp
}

// TestConfigUsers checks which stored configs each experiment uses: site
// includes net, which includes site again and core.
func TestConfigUsers(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	for name, includes := range map[string][]string{
		"site": {"net", "missing"}, "net": {"site", "core"}, "core": nil, "alone": nil,
	} {
		c := store.Config{
			Version: store.APIGroup + "/v1", Kind: "Topology", Metadata: store.ConfigMetadata{Name: name},
			Spec: map[string]any{"includeTopologies": includes, "nodes": []any{}},
		}
		if err := store.Create(&c); err != nil {
			t.Fatalf("store.Create(%s) error = %v", name, err)
		}
	}

	bare := planExp("bare", false)
	bare.Metadata.Annotations = store.Annotations{"topology": "alone", "scenario": "scn"}

	tests := []struct {
		name string
		exps []types.Experiment
		want map[string][]string
	}{
		{
			name: "topology with nested includes",
			exps: []types.Experiment{usingExperiment("a", "site", "", nil, nil)},
			want: map[string][]string{"Topology/site": {"a"}, "Topology/net": {"a"}, "Topology/core": {"a"}},
		},
		{
			name: "included topology by itself",
			exps: []types.Experiment{usingExperiment("a", "core", "", nil, nil)},
			want: map[string][]string{"Topology/core": {"a"}},
		},
		{
			name: "includes of the experiment's own topology",
			exps: []types.Experiment{usingExperiment("a", "gone", "", []string{"net", "gone-too"}, nil)},
			want: map[string][]string{
				"Topology/gone": {"a"}, "Topology/gone-too": {"a"},
				"Topology/net": {"a"}, "Topology/site": {"a"}, "Topology/core": {"a"},
			},
		},
		{
			name: "scenario, and scenarios that apps take settings from",
			exps: []types.Experiment{usingExperiment("a", "", "scn", nil, []string{"base", "base", "scn"})},
			want: map[string][]string{"Scenario/scn": {"a"}, "Scenario/base": {"a"}},
		},
		{
			name: "two users, sorted, without the deleted experiment",
			exps: []types.Experiment{
				usingExperiment("b", "alone", "", nil, nil), usingExperiment("lab", "alone", "scn", nil, nil), bare,
				usingExperiment("a", "alone", "", nil, nil),
			},
			want: map[string][]string{"Topology/alone": {"a", "b", "bare"}, "Scenario/scn": {"bare"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := workflow.ConfigUsers(tt.exps, "lab")
			if err != nil {
				t.Fatalf("ConfigUsers() error = %v", err)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ConfigUsers() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestConfigApplyKeepsTheMark checks that config apply and config diff do not
// see the mark that a workflow set on a stored config, and that an update from
// the file keeps it. On an experiment, the annotation is the user's own.
func TestConfigApplyKeepsTheMark(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	file := func(kind, version string, spec map[string]any) *store.Config {
		return &store.Config{
			Version: store.APIGroup + "/" + version, Kind: kind, Metadata: store.ConfigMetadata{Name: "lab"}, Spec: spec,
		}
	}

	stored := file("Topology", "v1", map[string]any{"nodes": []any{}})
	workflow.MarkConfig(stored, "lab")

	if err := store.Create(stored); err != nil {
		t.Fatalf("store.Create(topology/lab) error = %v", err)
	}

	changed := map[string]any{"nodes": []any{map[string]any{
		"type": "VirtualMachine", "general": map[string]any{"hostname": "vm1"},
		"hardware": map[string]any{"os_type": "linux", "drives": []any{map[string]any{"image": "a.qc2"}}},
	}}}

	for _, tt := range []struct {
		spec map[string]any
		want config.ApplyAction
	}{
		{spec: map[string]any{"nodes": []any{}}, want: config.ApplyUnchanged},
		{spec: changed, want: config.ApplyUpdated},
		{spec: changed, want: config.ApplyUnchanged},
	} {
		if got, err := config.Apply(file("Topology", "v1", tt.spec)); err != nil || got != tt.want {
			t.Fatalf("config.Apply(topology/lab) = %q, %v, want %q", got, err, tt.want)
		}

		got, err := config.Get("topology/lab")
		if err != nil {
			t.Fatalf("config.Get(topology/lab) error = %v", err)
		}

		if branch := got.Metadata.Annotations[workflow.BranchAnnotation]; branch != "lab" {
			t.Errorf("branch annotation after config.Apply = %q, want lab", branch)
		}
	}

	exp := file("Experiment", "v1", map[string]any{"topology": map[string]any{"nodes": []any{}}})
	exp.Metadata.Annotations = store.Annotations{workflow.BranchAnnotation: "lab"}

	if err := store.Create(exp); err != nil {
		t.Fatalf("store.Create(experiment/lab) error = %v", err)
	}

	cmp, err := config.Compare(file("Experiment", "v1", map[string]any{"topology": map[string]any{"nodes": []any{}}}))
	if err != nil || !cmp.Changed() {
		t.Errorf("config.Compare(experiment/lab without its branch) = changed %t, %v, want changed", cmp != nil && cmp.Changed(), err)
	}
}
