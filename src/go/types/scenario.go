package types

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mitchellh/mapstructure"

	"phenix/store"
	ifaces "phenix/types/interfaces"
	"phenix/types/version"
	v2 "phenix/types/version/v2"
)

func init() { //nolint:gochecknoinits // interface assertion
	var spec any

	spec = new(v2.ScenarioSpec)
	_, _ = spec.(ifaces.ScenarioSpec)

	spec = new(v2.ScenarioApp)
	_, _ = spec.(ifaces.ScenarioApp)

	spec = new(v2.ScenarioAppHost)
	_, _ = spec.(ifaces.ScenarioAppHost)
}

func DecodeScenarioFromConfig(c store.Config) (ifaces.ScenarioSpec, error) {
	if c.APIVersion() != version.StoredVersion[c.Kind] {
		return nil, fmt.Errorf("unknown scenario version %s", c.APIVersion())
	}

	iface, err := version.GetVersionedSpecForKind(c.Kind, c.APIVersion())
	if err != nil {
		return nil, fmt.Errorf("getting versioned spec for config: %w", err)
	}

	if err := mapstructure.Decode(c.Spec, &iface); err != nil {
		return nil, fmt.Errorf("decoding versioned spec: %w", err)
	}

	spec, ok := iface.(ifaces.ScenarioSpec)
	if !ok {
		return nil, errors.New("invalid spec in config")
	}

	return spec, nil
}

// MakeCustomScenarioFromConfig decodes the scenario in c, merges in its
// fromScenario apps for topology and disables the apps named in disabledApps.
func MakeCustomScenarioFromConfig(
	c store.Config,
	topology string,
	disabledApps []string,
) (ifaces.ScenarioSpec, error) {
	// Get base spec from config, going to use this to create a custom config
	spec, err := DecodeScenarioFromConfig(c)
	if err != nil {
		return nil, fmt.Errorf("error make custom scenario: %w", err)
	}

	// Merge first: it replaces the disabled setting of each fromScenario app.
	if err := MergeScenariosForTopology(spec, topology); err != nil {
		return nil, fmt.Errorf("merging scenarios: %w", err)
	}

	DisableApps(spec, disabledApps)

	return spec, nil
}

// DisableApps disables the apps of scenario named in names. Call it after
// [MergeScenariosForTopology], which replaces the settings of fromScenario apps.
func DisableApps(scenario ifaces.ScenarioSpec, names []string) {
	for _, app := range scenario.Apps() {
		if slices.Contains(names, app.Name()) {
			app.SetDisabled(true)
		}
	}
}

// ScenarioHasTopology reports whether annotation, the topology annotation of a
// scenario, names topology. The annotation is a comma list of topology names.
func ScenarioHasTopology(annotation, topology string) bool {
	for name := range strings.SplitSeq(annotation, ",") {
		if strings.TrimSpace(name) == topology {
			return true
		}
	}

	return false
}

// CheckScenarioTopology checks that annotations, those of the scenario named
// name, mark it for topology, as taking app settings from it requires.
func CheckScenarioTopology(name string, annotations store.Annotations, topology string) error {
	topo, ok := annotations["topology"]
	if !ok {
		return fmt.Errorf("topology annotation missing from scenario %s", name)
	}

	if !ScenarioHasTopology(topo, topology) {
		return fmt.Errorf("experiment/scenario topology mismatch for scenario %s", name)
	}

	return nil
}

// FromScenarioConfig reads the stored scenario named name, which an app takes
// its settings from, and checks that it is marked for topology.
func FromScenarioConfig(name, topology string) (*store.Config, error) {
	c, err := store.NewConfig("scenario/" + name)
	if err == nil {
		err = store.Get(c)
	}

	if err != nil {
		return nil, fmt.Errorf("scenario %s doesn't exist", name)
	}

	if err := CheckScenarioTopology(name, c.Metadata.Annotations, topology); err != nil {
		return nil, err
	}

	return c, nil
}

func MergeScenariosForTopology(scenario ifaces.ScenarioSpec, topology string) error {
	// This will look for `fromScenario` keys in the provided scenario and, if
	// present, replace the config from the specified scenario.
	for _, app := range scenario.Apps() {
		if app.FromScenario() != "" {
			fromScenarioC, err := FromScenarioConfig(app.FromScenario(), topology)
			if err != nil {
				return err
			}

			fromScenario, err := DecodeScenarioFromConfig(*fromScenarioC)
			if err != nil {
				return fmt.Errorf("decoding scenario %s from config: %w", app.FromScenario(), err)
			}

			var found bool

			for _, fromApp := range fromScenario.Apps() {
				if fromApp.Name() == app.Name() {
					app.ReplaceWith(fromApp)

					found = true

					break
				}
			}

			if !found {
				return fmt.Errorf("no app named %s in scenario %s", app.Name(), app.FromScenario())
			}
		}
	}

	return nil
}
