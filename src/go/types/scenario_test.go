package types_test

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	v2 "phenix/types/version/v2"
)

func scenarioConfig(name, topology string, apps ...any) store.Config {
	c := store.Config{
		Version:  store.APIGroup + "/v2",
		Kind:     "Scenario",
		Metadata: store.ConfigMetadata{Name: name},
		Spec:     map[string]any{"apps": apps},
	}

	if topology != "" {
		c.Metadata.Annotations = store.Annotations{"topology": topology}
	}

	return c
}

func appNames(spec ifaces.ScenarioSpec) map[string]bool {
	names := make(map[string]bool)
	for _, a := range spec.Apps() {
		names[a.Name()] = a.Disabled()
	}

	return names
}

func TestDecodeScenarioFromConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		config  store.Config
		want    map[string]bool
		wantErr bool
	}{
		{
			name:   "apps",
			config: scenarioConfig("s", "", map[string]any{"name": "ntp"}, map[string]any{"name": "soh", "disabled": true}),
			want:   map[string]bool{"ntp": false, "soh": true},
		},
		{name: "unknown version", config: store.Config{Version: store.APIGroup + "/v1", Kind: "Scenario"}, wantErr: true},
		{name: "kind without a versioned spec", config: store.Config{Version: store.APIGroup + "/v2", Kind: "Setting"}, wantErr: true},
		{name: "spec that is not a scenario", config: store.Config{Version: store.APIGroup + "/v1", Kind: "Ruleset"}, wantErr: true},
		{
			name:    "spec that does not decode",
			config:  store.Config{Version: store.APIGroup + "/v2", Kind: "Scenario", Spec: map[string]any{"apps": "x"}},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := types.DecodeScenarioFromConfig(tt.config)
			if tt.wantErr {
				if err == nil {
					t.Errorf("DecodeScenarioFromConfig() = %v, want an error", got)
				}

				return
			}

			if err != nil {
				t.Fatalf("DecodeScenarioFromConfig() error = %v", err)
			}

			if diff := cmp.Diff(tt.want, appNames(got)); diff != "" {
				t.Errorf("DecodeScenarioFromConfig() apps (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMakeCustomScenarioFromConfig(t *testing.T) {
	t.Parallel()

	c := scenarioConfig("s", "", map[string]any{"name": "ntp"}, map[string]any{"name": "soh"}, map[string]any{"name": "tap"})

	got, err := types.MakeCustomScenarioFromConfig(c, "lab", []string{"soh", "missing"})
	if err != nil {
		t.Fatalf("MakeCustomScenarioFromConfig() error = %v", err)
	}

	if diff := cmp.Diff(map[string]bool{"ntp": false, "soh": true, "tap": false}, appNames(got)); diff != "" {
		t.Errorf("MakeCustomScenarioFromConfig() apps (-want +got):\n%s", diff)
	}

	if _, err := types.MakeCustomScenarioFromConfig(store.Config{Kind: "Scenario"}, "lab", nil); err == nil {
		t.Error("MakeCustomScenarioFromConfig() of a config without a version error = nil, want an error")
	}
}

// The topology annotation of a scenario is a comma list of topology names, and
// a name that is only part of one of them does not match.
func TestCheckScenarioTopology(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		annotations store.Annotations
		topology    string
		wantErr     bool
	}{
		{name: "exact", annotations: store.Annotations{"topology": "lab"}, topology: "lab"},
		{name: "in comma list", annotations: store.Annotations{"topology": "lab,prod"}, topology: "prod"},
		{name: "in comma list with spaces", annotations: store.Annotations{"topology": "lab, prod"}, topology: "prod"},
		{name: "other topology", annotations: store.Annotations{"topology": "lab"}, topology: "prod", wantErr: true},
		{name: "part of a name", annotations: store.Annotations{"topology": "lab-prod"}, topology: "lab", wantErr: true},
		{name: "no annotation", annotations: store.Annotations{}, topology: "lab", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := types.CheckScenarioTopology("s", tt.annotations, tt.topology)
			if (err != nil) != tt.wantErr {
				t.Errorf("CheckScenarioTopology(s, %v, %s) error = %v, want error %t", tt.annotations, tt.topology, err, tt.wantErr)
			}
		})
	}
}

func storeScenario(t *testing.T, c store.Config) {
	t.Helper()

	if err := store.Create(&c); err != nil {
		t.Fatalf("store.Create(%s) error = %v", c.Metadata.Name, err)
	}
}

func TestFromScenarioConfig(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)
	storeScenario(t, scenarioConfig("base", "lab"))

	got, err := types.FromScenarioConfig("base", "lab")
	if err != nil {
		t.Fatalf("FromScenarioConfig(base, lab) error = %v", err)
	}

	if got.Metadata.Name != "base" {
		t.Errorf("FromScenarioConfig(base, lab) name = %q, want base", got.Metadata.Name)
	}

	for _, tt := range []struct{ name, topology string }{{"base", "prod"}, {"missing", "lab"}, {"bad/name", "lab"}} {
		if _, err := types.FromScenarioConfig(tt.name, tt.topology); err == nil {
			t.Errorf("FromScenarioConfig(%s, %s) error = nil, want an error", tt.name, tt.topology)
		}
	}
}

// The merge of a fromScenario app takes disabled from the source scenario, so it
// must not undo the list of disabled apps.
func TestMakeCustomScenarioDisablesFromScenarioApps(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)
	storeScenario(t, scenarioConfig("base", "lab", map[string]any{"name": "soh"}, map[string]any{"name": "tap"}))

	c := scenarioConfig(
		"s", "lab", map[string]any{"name": "soh", "fromScenario": "base"}, map[string]any{"name": "tap", "fromScenario": "base"})

	got, err := types.MakeCustomScenarioFromConfig(c, "lab", []string{"soh"})
	if err != nil {
		t.Fatalf("MakeCustomScenarioFromConfig() error = %v", err)
	}

	if diff := cmp.Diff(map[string]bool{"soh": true, "tap": false}, appNames(got)); diff != "" {
		t.Errorf("MakeCustomScenarioFromConfig() apps (-want +got):\n%s", diff)
	}

	if _, err := types.MakeCustomScenarioFromConfig(c, "prod", nil); err == nil {
		t.Error("MakeCustomScenarioFromConfig() for another topology error = nil, want an error")
	}
}

// Scenarios of a wind plant. base serves four topologies, nids adds a traffic
// mirror to it, and soar takes apps from both and adds one of its own.
const (
	plantBaseScenario = `
apiVersion: phenix.sandia.gov/v2
kind: Scenario
metadata:
  name: base
  annotations:
    topology: base, hids, nids, soar
spec:
  apps:
  - name: protonuke
    hosts:
    - hostname: ws-ot
      metadata:
        args: -level info -http 172.16.10.0/24
    - hostname: nuke-pns
      metadata:
        args: -level info -serve -http
  - name: vrouter
    hosts:
    - hostname: rtr-site
      metadata:
        acl:
          ingress:
            eth0: site-in
          rulesets:
          - name: site-in
            default: drop
            rules:
            - action: accept
              source: {address: 172.16.60.0/24}
  - name: soh
    runPeriodically: 5m
    metadata:
      c2Timeout: 3m
      hostListeners:
        rtr-site: ["0.0.0.0:22"]
  - name: scorch
    disabled: true
    metadata:
      components:
      - {name: load-test, type: cc}
`
	plantNIDSScenario = `
apiVersion: phenix.sandia.gov/v2
kind: Scenario
metadata:
  name: nids
  annotations:
    topology: nids,soar
spec:
  apps:
  - name: vrouter
    fromScenario: base
  - name: mirror
    assetDir: /phenix/topologies/nids
    metadata:
      mirrorNet: 172.30.0.0/16
      mirrorVLAN: mirror
    hosts:
    - hostname: ids
      metadata:
        setupOVS: true
        vlans: [ot]
`
	plantSOARScenario = `
apiVersion: phenix.sandia.gov/v2
kind: Scenario
metadata:
  name: soar
  annotations:
    topology: soar
spec:
  apps:
  - name: vrouter
    fromScenario: base
  - name: mirror
    fromScenario: nids
  - name: protonuke
    fromScenario: base
  - name: soh
    fromScenario: base
    disabled: true
    runPeriodically: 30s
    metadata:
      c2Timeout: 1m
    hosts:
    - hostname: old-host
      metadata: {}
  - name: scorch
    fromScenario: base
    disabled: false
  - name: windy
    metadata:
      tap: MGMT,172.16.60.51/16
`
)

func scenarioFromYAML(t *testing.T, text string) store.Config {
	t.Helper()

	c, err := store.NewConfigFromYAML([]byte(text))
	if err != nil {
		t.Fatalf("store.NewConfigFromYAML() error = %v", err)
	}

	return *c
}

// An experiment of the soar topology gets each app as its source scenario
// defines it, less the apps that the user disables.
func TestMakeCustomScenarioFromLayeredScenarios(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)
	storeScenario(t, scenarioFromYAML(t, plantBaseScenario))
	storeScenario(t, scenarioFromYAML(t, plantNIDSScenario))

	tests := []struct {
		name         string
		disabledApps []string
		wantDisabled []string
	}{
		{name: "no disabled apps", wantDisabled: []string{"scorch"}},
		{
			name:         "an app from each source and a local app",
			disabledApps: []string{"protonuke", "mirror", "windy"},
			wantDisabled: []string{"mirror", "protonuke", "scorch", "windy"},
		},
		{
			name:         "an app the source disables and one the scenario does not have",
			disabledApps: []string{"scorch", "caldera"},
			wantDisabled: []string{"scorch"},
		},
		{
			name:         "every app",
			disabledApps: []string{"vrouter", "mirror", "protonuke", "soh", "scorch", "windy"},
			wantDisabled: []string{"vrouter", "mirror", "protonuke", "soh", "scorch", "windy"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MakeCustomScenarioFromConfig(scenarioFromYAML(t, plantSOARScenario), "soar", tt.disabledApps)
			if err != nil {
				t.Fatalf("MakeCustomScenarioFromConfig(soar, %q) error = %v", tt.disabledApps, err)
			}

			want := &v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{
				{
					NameF:         "vrouter",
					FromScenarioF: "base",
					HostsF: []*v2.ScenarioAppHost{{HostnameF: "rtr-site", MetadataF: map[string]any{"acl": map[string]any{
						"ingress": map[string]any{"eth0": "site-in"},
						"rulesets": []any{map[string]any{
							"name": "site-in", "default": "drop", "rules": []any{
								map[string]any{"action": "accept", "source": map[string]any{"address": "172.16.60.0/24"}},
							},
						}},
					}}}},
				},
				{
					NameF:         "mirror",
					FromScenarioF: "nids",
					AssetDirF:     "/phenix/topologies/nids",
					MetadataF:     map[string]any{"mirrorNet": "172.30.0.0/16", "mirrorVLAN": "mirror"},
					HostsF: []*v2.ScenarioAppHost{
						{HostnameF: "ids", MetadataF: map[string]any{"setupOVS": true, "vlans": []any{"ot"}}},
					},
				},
				{
					NameF:         "protonuke",
					FromScenarioF: "base",
					HostsF: []*v2.ScenarioAppHost{
						{HostnameF: "ws-ot", MetadataF: map[string]any{"args": "-level info -http 172.16.10.0/24"}},
						{HostnameF: "nuke-pns", MetadataF: map[string]any{"args": "-level info -serve -http"}},
					},
				},
				{
					NameF:            "soh",
					FromScenarioF:    "base",
					RunPeriodicallyF: "5m",
					MetadataF: map[string]any{
						"c2Timeout":     "3m",
						"hostListeners": map[string]any{"rtr-site": []any{"0.0.0.0:22"}},
					},
				},
				{
					NameF:         "scorch",
					FromScenarioF: "base",
					MetadataF:     map[string]any{"components": []any{map[string]any{"name": "load-test", "type": "cc"}}},
				},
				{NameF: "windy", MetadataF: map[string]any{"tap": "MGMT,172.16.60.51/16"}},
			}}
			for _, app := range want.AppsF {
				app.DisabledF = slices.Contains(tt.wantDisabled, app.NameF)
			}

			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("MakeCustomScenarioFromConfig(soar, %q) (-want +got):\n%s", tt.disabledApps, diff)
			}
		})
	}
}

func TestMergeScenariosForTopology(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	storeScenario(t, scenarioConfig("base", "lab", map[string]any{
		"name":            "soh",
		"assetDir":        "/assets",
		"metadata":        map[string]any{"c2Timeout": "5m"},
		"hosts":           []any{map[string]any{"hostname": "web", "metadata": map[string]any{"k": "v"}}},
		"runPeriodically": "10m",
		"disabled":        true,
	}))
	storeScenario(t, store.Config{
		Version:  store.APIGroup + "/v2",
		Kind:     "Scenario",
		Metadata: store.ConfigMetadata{Name: "broken", Annotations: store.Annotations{"topology": "lab"}},
		Spec:     map[string]any{"apps": "x"},
	})

	spec := &v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{
		{NameF: "soh", FromScenarioF: "base"},
		{NameF: "ntp", MetadataF: map[string]any{"keep": true}},
	}}

	if err := types.MergeScenariosForTopology(spec, "lab"); err != nil {
		t.Fatalf("MergeScenariosForTopology() error = %v", err)
	}

	want := []*v2.ScenarioApp{
		{
			NameF:            "soh",
			FromScenarioF:    "base",
			AssetDirF:        "/assets",
			MetadataF:        map[string]any{"c2Timeout": "5m"},
			HostsF:           []*v2.ScenarioAppHost{{HostnameF: "web", MetadataF: map[string]any{"k": "v"}}},
			RunPeriodicallyF: "10m",
			DisabledF:        true,
		},
		{NameF: "ntp", MetadataF: map[string]any{"keep": true}},
	}

	if diff := cmp.Diff(want, spec.AppsF); diff != "" {
		t.Errorf("apps after MergeScenariosForTopology() (-want +got):\n%s", diff)
	}

	for _, tt := range []struct {
		name, topology string
		app            *v2.ScenarioApp
	}{
		{name: "scenario for another topology", topology: "prod", app: &v2.ScenarioApp{NameF: "soh", FromScenarioF: "base"}},
		{name: "scenario that does not decode", topology: "lab", app: &v2.ScenarioApp{NameF: "soh", FromScenarioF: "broken"}},
		{name: "app not in scenario", topology: "lab", app: &v2.ScenarioApp{NameF: "tap", FromScenarioF: "base"}},
	} {
		err := types.MergeScenariosForTopology(&v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{tt.app}}, tt.topology)
		if err == nil {
			t.Errorf("MergeScenariosForTopology() with %s error = nil, want an error", tt.name)
		}
	}
}
