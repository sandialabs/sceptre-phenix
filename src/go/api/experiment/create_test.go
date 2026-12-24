package experiment_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/experiment"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/util/common"
)

func TestCreateRejectsInvalidOptions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opts []experiment.CreateOption
		want string // in the error, naming what was rejected
	}{
		{name: "no name", opts: []experiment.CreateOption{experiment.CreateWithTopology("topo")}, want: "no experiment name provided"},
		{name: "no topology", opts: []experiment.CreateOption{experiment.CreateWithName("exp")}, want: "no topology name provided"},
		{
			name: "a default bridge too long",
			opts: append(withName("exp"), experiment.CreateWithDefaultBridge(strings.Repeat("b", experiment.MaxBridgeNameLength+1))),
			want: "default bridge name must be 15 characters or less",
		},
		{
			name: "an inverted VLAN range",
			opts: append(withName("exp"), experiment.CreateWithVLANMin(360), experiment.CreateWithVLANMax(350)),
			want: "invalid VLAN range: the range 360–350 is not within 1–4094, lowest first",
		},
		{
			name: "a VLAN range above 4094",
			opts: append(withName("exp"), experiment.CreateWithVLANMin(4095)),
			want: "the range 4095–0 is not within 1–4094",
		},
		{
			name: "a negative VLAN range end",
			opts: append(withName("exp"), experiment.CreateWithVLANMax(-1)),
			want: "the range 0–-1 is not within 1–4094",
		},
		{name: "the all name", opts: withName("all"), want: "cannot use 'all'"},
		{name: "minimega's default namespace", opts: withName("minimega"), want: "cannot use 'minimega'"},
		{name: "a reserved name in any case", opts: withName("MiniMega"), want: "cannot use 'MiniMega'"},
		{name: "phenix's cluster namespace", opts: withName("__phenix__"), want: "cannot use '__phenix__'"},
		{name: "a reserved namespace in any case", opts: withName("__PHENIX__"), want: "cannot use '__PHENIX__'"},
		{name: "a relative folder name", opts: withName(".."), want: "cannot use '..'"},
		{name: "the current folder name", opts: withName("."), want: "cannot use '.'"},
		{name: "a topology annotation", opts: withAnnotation("topology"), want: `"topology"`},
		{name: "a scenario annotation", opts: withAnnotation("scenario"), want: `"scenario"`},
		{name: "a saved VM settings annotation", opts: withAnnotation("phenix/vm-defaults"), want: `"phenix/vm-defaults"`},
		{name: "a saved disabled apps annotation", opts: withAnnotation("phenix/disabled-apps"), want: `"phenix/disabled-apps"`},
		{name: "a blank annotation key", opts: withAnnotation(" "), want: "keys cannot be empty"},
		{name: "a blank node annotation key", opts: withNodeAnnotation(" ", "x"), want: "keys cannot be empty"},
		{name: "a node annotation without a value", opts: withNodeAnnotation("custom/key", nil), want: `"custom/key"`},
		{
			name: "default apps not a bool",
			opts: withNodeAnnotation("phenix/default-apps", "false"),
			want: `"phenix/default-apps"`,
		},
		{
			name: "autotunnel not a list",
			opts: withNodeAnnotation("phenix/startup-autotunnel", "8080"),
			want: `"phenix/startup-autotunnel"`,
		},
		{
			name: "autotunnel not a list of strings",
			opts: withNodeAnnotation("phenix/startup-autotunnel", []any{"8080", 9090.0}),
			want: `"phenix/startup-autotunnel"`,
		},
		{
			name: "vyos password not a string",
			opts: withNodeAnnotation("vrouter/vyos-password", 1234.0),
			want: `"vrouter/vyos-password"`,
		},
		{name: "enable ssh not a string", opts: withNodeAnnotation("vrouter/enable-ssh", true), want: `"vrouter/enable-ssh"`},
		// a blank value would turn on C2 startup delivery for every VM
		{name: "startup via C2 blank", opts: withNodeAnnotation("phenix/startup-via-cc", " "), want: `"phenix/startup-via-cc"`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// rejected before the store is read
			err := experiment.Create(t.Context(), tc.opts...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Create(%s) error = %v, want one containing %s", tc.name, err, tc.want)
			}
		})
	}
}

func withName(name string) []experiment.CreateOption {
	return []experiment.CreateOption{experiment.CreateWithName(name), experiment.CreateWithTopology("topo")}
}

func withAnnotation(key string) []experiment.CreateOption {
	return append(withName("exp"), experiment.CreateWithAnnotations(map[string]string{key: "x"}))
}

func withNodeAnnotation(key string, value any) []experiment.CreateOption {
	return append(withName("exp"), experiment.CreateWithNodeAnnotations(map[string]any{key: value}))
}

// useTestStore points the store at a new BoltDB file for the test.
func useTestStore(t *testing.T) {
	t.Helper()

	storetest.Use(t)

	originalBase := common.PhenixBase
	common.PhenixBase = t.TempDir() //nolint:reassign // experiment files go to a temporary tree

	t.Cleanup(func() { common.PhenixBase = originalBase }) //nolint:reassign // restore
}

func annotationTestTopology() *store.Config {
	vm := func(hostname string, annotations map[string]any) map[string]any {
		node := map[string]any{
			"type":    "VirtualMachine",
			"general": map[string]any{"hostname": hostname},
			"hardware": map[string]any{
				"os_type": "linux",
				"drives":  []any{map[string]any{"image": "ubuntu.qc2"}},
			},
			"network": map[string]any{
				"interfaces": []any{
					map[string]any{"name": "IF0", "type": "ethernet", "vlan": "EXP-1", "proto": "dhcp"},
				},
			},
		}

		if annotations != nil {
			node["annotations"] = annotations
		}

		return node
	}

	return &store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Topology",
		Metadata: store.ConfigMetadata{Name: "annotated"},
		Spec: map[string]any{
			"nodes": []any{
				vm("server", nil),
				vm("client", map[string]any{"phenix/default-apps": true}),
			},
		},
	}
}

func TestCreateAnnotatesEveryVMAndTheExperiment(t *testing.T) { //nolint:paralleltest // replaces package state
	useTestStore(t)

	if err := store.Create(annotationTestTopology()); err != nil {
		t.Fatalf("storing topology annotated: %v", err)
	}

	err := experiment.Create(
		t.Context(),
		experiment.CreateWithName("annotated"),
		experiment.CreateWithTopology("annotated"),
		experiment.CreateWithAnnotations(map[string]string{"phenix.workflow/tags": "run=1"}),
		experiment.CreateWithNodeAnnotations(map[string]any{
			"phenix/default-apps":       false,
			"phenix/startup-autotunnel": []any{"8080:80"},
		}),
	)
	if err != nil {
		t.Fatalf("Create(annotated) error = %v", err)
	}

	exp, err := experiment.Get("annotated")
	if err != nil {
		t.Fatalf("Get(annotated) error = %v", err)
	}

	if got := exp.Metadata.Annotations["phenix.workflow/tags"]; got != "run=1" {
		t.Errorf("Get(annotated) annotation phenix.workflow/tags = %q, want %q", got, "run=1")
	}

	if got := exp.Metadata.Annotations["topology"]; got != "annotated" {
		t.Errorf("Get(annotated) annotation topology = %q, want %q", got, "annotated")
	}

	// a node's own annotation wins over the one given for every node
	want := map[string]nodeAnnotations{
		"server": {DefaultApps: false, Autotunnel: []any{"8080:80"}},
		"client": {DefaultApps: true, Autotunnel: []any{"8080:80"}},
	}
	if diff := cmp.Diff(want, annotationsByNode(exp.Spec.Topology().Nodes())); diff != "" {
		t.Errorf("Get(annotated) node annotations mismatch (-want +got):\n%s", diff)
	}

	// the topology config itself is left as it was
	topoC, err := store.NewConfig("topology/annotated")
	if err != nil {
		t.Fatalf("store.NewConfig(topology/annotated) error = %v", err)
	}

	if err := store.Get(topoC); err != nil {
		t.Fatalf("store.Get(topology/annotated) error = %v", err)
	}

	topo, err := types.DecodeTopologyFromConfig(*topoC)
	if err != nil {
		t.Fatalf("types.DecodeTopologyFromConfig(topology/annotated) error = %v", err)
	}

	wantTopo := map[string]nodeAnnotations{"server": {}, "client": {DefaultApps: true}}
	if diff := cmp.Diff(wantTopo, annotationsByNode(topo.Nodes())); diff != "" {
		t.Errorf("topology/annotated node annotations after Create() mismatch (-want +got):\n%s", diff)
	}
}

// With CreateWithLookup, a topology file that the topology includes gets the
// branch of the lookup for ${BRANCH_NAME}, over the environment, and the
// environment value for every other variable.
func TestCreateWithLookupExpandsAnIncludedFile(t *testing.T) { //nolint:paralleltest // replaces package state and the environment
	t.Setenv("BRANCH_NAME", "env-branch")
	t.Setenv("CREATE_TEST_SITE", "env-site")
	useTestStore(t)

	file := filepath.Join(t.TempDir(), "include.yml")
	text := `apiVersion: phenix.sandia.gov/v1
kind: Topology
metadata:
  name: inc
spec:
  nodes:
  - type: VirtualMachine
    general:
      hostname: "${BRANCH_NAME}-fw"
    hardware:
      os_type: linux
      drives:
      - image: ubuntu.qc2
  - type: VirtualMachine
    general:
      hostname: "${CREATE_TEST_SITE}-gw"
    hardware:
      os_type: linux
      drives:
      - image: ubuntu.qc2
`

	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatalf("writing %s: %v", file, err)
	}

	topo := annotationTestTopology()
	topo.Spec["includeTopologies"] = []any{file}

	if err := store.Create(topo); err != nil {
		t.Fatalf("storing topology annotated: %v", err)
	}

	err := experiment.Create(
		t.Context(),
		experiment.CreateWithName("annotated"),
		experiment.CreateWithTopology("annotated"),
		experiment.CreateWithLookup(store.BranchNameLookup("lab-2")),
	)
	if err != nil {
		t.Fatalf("Create(annotated) error = %v", err)
	}

	exp, err := experiment.Get("annotated")
	if err != nil {
		t.Fatalf("Get(annotated) error = %v", err)
	}

	nodes := exp.Spec.Topology().Nodes()
	got := make([]string, 0, len(nodes))

	for _, node := range nodes {
		got = append(got, node.General().Hostname())
	}

	want := []string{"server", "client", "lab-2-fw", "env-site-gw"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Get(annotated) hostnames mismatch (-want +got):\n%s", diff)
	}
}

// nodeAnnotations holds the annotations Create sets on a node, nil when the
// node has none.
type nodeAnnotations struct {
	DefaultApps any
	Autotunnel  any
}

// annotationsByNode returns each node's nodeAnnotations by hostname.
func annotationsByNode(nodes []ifaces.NodeSpec) map[string]nodeAnnotations {
	got := make(map[string]nodeAnnotations, len(nodes))

	for _, node := range nodes {
		defaultApps, _ := node.GetAnnotation("phenix/default-apps")
		autotunnel, _ := node.GetAnnotation("phenix/startup-autotunnel")

		got[node.General().Hostname()] = nodeAnnotations{DefaultApps: defaultApps, Autotunnel: autotunnel}
	}

	return got
}

// Create refuses a topology the store does not hold, and creates nothing.
func TestCreateRefusesAMissingTopology(t *testing.T) { //nolint:paralleltest // replaces package state
	useTestStore(t)

	err := experiment.Create(t.Context(), withName("exp")...)
	if err == nil || err.Error() != "topology doesn't exist" {
		t.Errorf("Create(topology topo) error = %v, want %q", err, "topology doesn't exist")
	}

	if _, err := experiment.Get("exp"); err == nil {
		t.Error("Get(exp) after a refused Create succeeded, want no experiment")
	}
}

// A default bridge of the longest name allowed passes the check of its length.
// With CreateWithBaseDirInside, as the web API passes it, Create refuses a
// base directory outside the experiments folder. Without it, as from the CLI,
// Create takes it.
func TestCreateChecksTheBaseDirOnlyWithARoot(t *testing.T) { //nolint:paralleltest // replaces package state
	tests := []struct {
		name    string
		baseDir func(outside string) string
		api     bool
		wantErr error
	}{
		{name: "API, the default", baseDir: func(string) string { return "" }, api: true},
		{name: "API, inside", baseDir: func(string) string { return experiment.BaseDirRoot() + "/annotated" }, api: true},
		{name: "API, outside", baseDir: func(o string) string { return o }, api: true, wantErr: experiment.ErrBaseDirOutside},
		{name: "API, relative", baseDir: func(string) string { return "annotated" }, api: true, wantErr: experiment.ErrBaseDirOutside},
		{name: "CLI, outside", baseDir: func(o string) string { return o }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useTestStore(t)

			if err := store.Create(annotationTestTopology()); err != nil {
				t.Fatalf("storing topology annotated: %v", err)
			}

			opts := []experiment.CreateOption{
				experiment.CreateWithName("annotated"),
				experiment.CreateWithTopology("annotated"),
			}

			if dir := tc.baseDir(t.TempDir()); dir != "" {
				opts = append(opts, experiment.CreateWithBaseDirectory(dir))
			}

			if tc.api {
				opts = append(opts, experiment.CreateWithBaseDirInside(experiment.BaseDirRoot()))
			}

			err := experiment.Create(t.Context(), opts...)
			if tc.wantErr == nil && err != nil {
				t.Errorf("Create(%s) error = %v, want nil", tc.name, err)
			}

			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("Create(%s) error = %v, want %v", tc.name, err, tc.wantErr)
			}
		})
	}
}

func TestCreateTakesTheLongestDefaultBridge(t *testing.T) { //nolint:paralleltest // replaces package state
	useTestStore(t)

	err := experiment.Create(
		t.Context(),
		append(withName("exp"), experiment.CreateWithDefaultBridge(strings.Repeat("b", experiment.MaxBridgeNameLength)))...)
	if err == nil || err.Error() != "topology doesn't exist" {
		t.Errorf("Create(bridge of %d characters) error = %v, want it to get as far as the topology", experiment.MaxBridgeNameLength, err)
	}
}

// scenarioTestConfig is a scenario of two apps, annotated with topology when it is not "".
func scenarioTestConfig(topology string) *store.Config {
	c := &store.Config{
		Version:  "phenix.sandia.gov/v2",
		Kind:     "Scenario",
		Metadata: store.ConfigMetadata{Name: "scn"},
		Spec: map[string]any{
			"apps": []any{map[string]any{"name": "app-a"}, map[string]any{"name": "app-b"}},
		},
	}

	if topology != "" {
		c.Metadata.Annotations = map[string]string{"topology": topology}
	}

	return c
}

// Create copies the scenario into the experiment, with the disabled apps off, and
// stores the base directory, VLAN range and aliases, schedules and GRE mesh it is given.
func TestCreateStoresTheScenarioAndSettings(t *testing.T) { //nolint:paralleltest // replaces package state
	useTestStore(t)

	for _, c := range []*store.Config{annotationTestTopology(), scenarioTestConfig("annotated")} {
		if err := store.Create(c); err != nil {
			t.Fatalf("storing %s %s: %v", c.Kind, c.Metadata.Name, err)
		}
	}

	baseDir := t.TempDir()

	err := experiment.Create(
		t.Context(),
		experiment.CreateWithName("exp"),
		experiment.CreateWithTopology("annotated"),
		experiment.CreateWithScenario("scn"),
		experiment.CreatedWithDisabledApplications([]string{"app-b"}),
		experiment.CreateWithBaseDirectory(baseDir),
		experiment.CreateWithVLANMin(100),
		experiment.CreateWithVLANMax(200),
		experiment.CreateWithVLANAliases(map[string]int{"EXP-1": 150}),
		experiment.CreateWithSchedules(map[string]string{"server": "node1"}),
		experiment.CreateWithGREMesh(true),
	)
	if err != nil {
		t.Fatalf("Create(exp) error = %v", err)
	}

	exp, err := experiment.Get("exp")
	if err != nil {
		t.Fatalf("Get(exp) error = %v", err)
	}

	type settings struct {
		Scenario    string
		Disabled    map[string]bool
		BaseDir     string
		VLANMin     int
		VLANMax     int
		VLANAliases map[string]int
		Schedules   map[string]string
		UseGREMesh  bool
	}

	got := settings{
		Scenario:    exp.Metadata.Annotations["scenario"],
		Disabled:    map[string]bool{},
		BaseDir:     exp.Spec.BaseDir(),
		VLANMin:     exp.Spec.VLANs().Min(),
		VLANMax:     exp.Spec.VLANs().Max(),
		VLANAliases: exp.Spec.VLANs().Aliases(),
		Schedules:   exp.Spec.Schedules(),
		UseGREMesh:  exp.Spec.UseGREMesh(),
	}

	if exp.Spec.Scenario() != nil {
		for _, a := range exp.Spec.Scenario().Apps() {
			got.Disabled[a.Name()] = a.Disabled()
		}
	}

	want := settings{
		Scenario:    "scn",
		Disabled:    map[string]bool{"app-a": false, "app-b": true},
		BaseDir:     baseDir,
		VLANMin:     100,
		VLANMax:     200,
		VLANAliases: map[string]int{"EXP-1": 150},
		Schedules:   map[string]string{"server": "node1"},
		UseGREMesh:  true,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Get(exp) after Create() mismatch (-want +got):\n%s", diff)
	}
}

// Two experiments of one scenario, a full run and a run without its slow apps,
// keep their own disabled apps. The scenarios that they take apps from stay as they were.
func TestCreateDisablesAppsOfSourceScenarios(t *testing.T) { //nolint:paralleltest // replaces package state
	useTestStore(t)

	scenario := func(name, topology string, apps ...any) *store.Config {
		return &store.Config{
			Version:  "phenix.sandia.gov/v2",
			Kind:     "Scenario",
			Metadata: store.ConfigMetadata{Name: name, Annotations: map[string]string{"topology": topology}},
			Spec:     map[string]any{"apps": apps},
		}
	}

	sources := []*store.Config{
		scenario("monitoring", "other,annotated",
			map[string]any{
				"name": "packetbeat", "runPeriodically": "10m",
				"hosts": []any{map[string]any{"hostname": "server", "metadata": map[string]any{"interval": "10s"}}},
			},
			map[string]any{"name": "elasticsearch"}),
		scenario("attack", "annotated",
			map[string]any{"name": "caldera", "metadata": map[string]any{"adversary": "discovery"}},
			map[string]any{"name": "exfil", "disabled": true}),
	}
	layered := scenario("exercise", "annotated",
		map[string]any{"name": "packetbeat", "fromScenario": "monitoring"},
		map[string]any{"name": "elasticsearch", "fromScenario": "monitoring"},
		map[string]any{"name": "caldera", "fromScenario": "attack"},
		map[string]any{"name": "exfil", "fromScenario": "attack"},
		map[string]any{"name": "scoreboard"})

	for _, c := range append([]*store.Config{annotationTestTopology(), layered}, sources...) {
		if err := store.Create(c); err != nil {
			t.Fatalf("storing %s %s: %v", c.Kind, c.Metadata.Name, err)
		}
	}

	runs := []struct {
		name     string
		disabled []string
		want     map[string]bool // whether each app is disabled
	}{
		{
			name: "full",
			want: map[string]bool{"packetbeat": false, "elasticsearch": false, "caldera": false, "exfil": true, "scoreboard": false},
		},
		{
			name:     "quick",
			disabled: []string{"packetbeat", "caldera", "scoreboard"},
			want:     map[string]bool{"packetbeat": true, "elasticsearch": false, "caldera": true, "exfil": true, "scoreboard": true},
		},
	}

	for _, run := range runs {
		err := experiment.Create(
			t.Context(),
			experiment.CreateWithName(run.name),
			experiment.CreateWithTopology("annotated"),
			experiment.CreateWithScenario("exercise"),
			experiment.CreatedWithDisabledApplications(run.disabled),
		)
		if err != nil {
			t.Fatalf("Create(%s) error = %v", run.name, err)
		}
	}

	for _, run := range runs {
		exp, err := experiment.Get(run.name)
		if err != nil {
			t.Fatalf("Get(%s) error = %v", run.name, err)
		}

		got := map[string]bool{}
		for _, a := range exp.Spec.Scenario().Apps() {
			got[a.Name()] = a.Disabled()
		}

		if diff := cmp.Diff(run.want, got); diff != "" {
			t.Errorf("Get(%s) disabled apps (-want +got):\n%s", run.name, diff)
		}

		// a disabled app keeps its settings, for a trigger by hand
		app := exp.Spec.Scenario().App("packetbeat")
		if app.RunPeriodically() != "10m" || len(app.Hosts()) != 1 || app.Hosts()[0].Metadata()["interval"] != "10s" {
			t.Errorf("Get(%s) packetbeat = %+v, want the settings of scenario monitoring", run.name, app)
		}
	}

	for _, source := range sources {
		stored, err := store.NewConfig("scenario/" + source.Metadata.Name)
		if err != nil {
			t.Fatalf("store.NewConfig(scenario/%s) error = %v", source.Metadata.Name, err)
		}

		if err := store.Get(stored); err != nil {
			t.Fatalf("store.Get(scenario/%s) error = %v", source.Metadata.Name, err)
		}

		if diff := cmp.Diff(source.Spec, stored.Spec); diff != "" {
			t.Errorf("scenario/%s after Create() (-want +got):\n%s", source.Metadata.Name, diff)
		}
	}
}

// Create refuses a scenario the store does not hold, or one that is not marked
// for the topology, and creates nothing.
func TestCreateRefusesABadScenario(t *testing.T) { //nolint:paralleltest // replaces package state
	tests := []struct {
		name     string
		scenario *store.Config // stored as scenario scn, or nil
		want     string        // the error
	}{
		{name: "a scenario that does not exist", want: "scenario doesn't exist"},
		{name: "a scenario with no topology", scenario: scenarioTestConfig(""), want: "topology annotation missing from scenario"},
		{
			name:     "a scenario of another topology",
			scenario: scenarioTestConfig("other"),
			want:     "experiment/scenario topology mismatch for scenario scn",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useTestStore(t)

			if err := store.Create(annotationTestTopology()); err != nil {
				t.Fatalf("storing topology annotated: %v", err)
			}

			if tc.scenario != nil {
				if err := store.Create(tc.scenario); err != nil {
					t.Fatalf("storing scenario scn: %v", err)
				}
			}

			err := experiment.Create(
				t.Context(),
				experiment.CreateWithName("exp"), experiment.CreateWithTopology("annotated"), experiment.CreateWithScenario("scn"))
			if err == nil || err.Error() != tc.want {
				t.Errorf("Create(scenario scn) error = %v, want %q", err, tc.want)
			}

			if _, err := experiment.Get("exp"); err == nil {
				t.Error("Get(exp) after a refused Create succeeded, want no experiment")
			}
		})
	}
}
