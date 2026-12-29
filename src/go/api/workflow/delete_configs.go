package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"phenix/api/config"
	"phenix/store"
	"phenix/types"
)

func init() { //nolint:gochecknoinits // registers with the config package, as config hooks do
	config.RegisterKeptAnnotation(BranchAnnotation, MarkedKinds()...)
}

// MarkedKinds returns the config kinds that [MarkConfig] marks. An Experiment
// is not one, because the mark would map it to the branch, and neither is a
// User or a Role, because a workflow delete must not remove accounts or
// permissions.
func MarkedKinds() []string {
	return []string{topologyKind, scenarioKind, "Image"}
}

// MarkConfig sets the [BranchAnnotation] of cfg, a config that a workflow
// stores for branch, so that a delete of the branch finds it. It leaves a kind
// that is not one of [MarkedKinds] as it is, and each config of a branch that
// does not pass [ValidateName], which no delete takes.
func MarkConfig(cfg *store.Config, branch string) {
	if ValidateName(branch) != nil || !slices.Contains(MarkedKinds(), cfg.Kind) {
		return
	}

	if cfg.Metadata.Annotations == nil {
		cfg.Metadata.Annotations = make(store.Annotations, 1)
	}

	cfg.Metadata.Annotations[BranchAnnotation] = branch
}

// MarkedConfigs returns the configs in configs that [MarkConfig] marked for
// branch, sorted by their full name.
func MarkedConfigs(configs store.Configs, branch string) store.Configs {
	var marked store.Configs

	for _, c := range configs {
		if slices.Contains(MarkedKinds(), c.Kind) && c.Metadata.Annotations[BranchAnnotation] == branch {
			marked = append(marked, c)
		}
	}

	slices.SortFunc(marked, func(a, b store.Config) int { return strings.Compare(a.FullName(), b.FullName()) })

	return marked
}

// ConfigUsers returns the sorted names of the experiments in exps, except the
// experiment named except, that use a stored config, by the full name of the
// config. An experiment uses the topology and the scenario that it names, each
// topology that its topology includes, directly or not, and each scenario that
// one of its apps takes its settings from. The error is about a stored topology
// that cannot be read, so that its includes are unknown.
func ConfigUsers(exps []types.Experiment, except string) (map[string][]string, error) {
	users := make(map[string][]string)

	for _, exp := range exps {
		if exp.Metadata.Name == except {
			continue
		}

		used, err := configsOf(exp)
		if err != nil {
			return nil, err
		}

		slices.Sort(used)

		for _, name := range slices.Compact(used) {
			users[name] = append(users[name], exp.Metadata.Name)
		}
	}

	for name := range users {
		slices.Sort(users[name])
	}

	return users, nil
}

// configsOf returns the full names of the configs that exp uses, with
// duplicates. It can hold names of configs that are not stored.
func configsOf(exp types.Experiment) ([]string, error) {
	var (
		topology  = exp.Metadata.Annotations[topologyKey]
		scenarios = []string{exp.Metadata.Annotations[scenarioKey]}
		includes  []string
	)

	if exp.Spec != nil {
		// The stored topology can lack an include that the experiment was made with.
		if t := exp.Spec.Topology(); t != nil {
			includes = t.IncludedTopologies()
		}

		for _, app := range exp.Apps() {
			scenarios = append(scenarios, app.FromScenario())
		}
	}

	stored, err := types.StoredTopologies(topology, includes)
	if err != nil {
		return nil, fmt.Errorf("finding the topologies in use: %w", err)
	}

	// The experiment also uses a topology that does not decode, which stored leaves out.
	topologies := slices.Concat(stored, []string{topology}, includes)

	var used []string

	for _, name := range topologies {
		if name != "" {
			used = append(used, topologyKind+"/"+name)
		}
	}

	for _, name := range scenarios {
		if name != "" {
			used = append(used, scenarioKind+"/"+name)
		}
	}

	return used, nil
}

// KeptConfig is a config that a workflow delete keeps, because other
// experiments use it. UsedBy names them, and UsedByHidden is true when it
// leaves out some that the role may not list.
type KeptConfig struct {
	Config       string   `json:"config"`
	UsedBy       []string `json:"usedBy"`
	UsedByHidden bool     `json:"usedByHidden"`
}

// MarshalJSON encodes k with a nil UsedBy as an empty array.
func (k KeptConfig) MarshalJSON() ([]byte, error) {
	type plain KeptConfig

	if k.UsedBy == nil {
		k.UsedBy = []string{}
	}

	return json.Marshal(plain(k)) //nolint:wrapcheck // the encoding of a plain struct
}
