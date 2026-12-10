package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"phenix/store"
	"phenix/types/setfield"
	"phenix/util/envsubst"
)

const setFlagName = "set"

// setHelp is the paragraph about --set in the help of a command that reads
// config files.
const setHelp = `

  -s, --set changes one field of a config for this run only; the files on
  disk stay as they are. Write it as [Kind/name:]spec.path=value, where the
  value is YAML. Pick a list item by index, as in spec.nodes[0], or by one
  of its fields, as in
  spec.nodes[general.hostname=plc1].hardware.memory=4096. Kind/name: is
  only needed when more than one config has the field. The command fails
  if the field doesn't exist or the value is the wrong type.`

// addSetFlag adds -s, --set to cmd.
func addSetFlag(cmd *cobra.Command) {
	cmd.Flags().StringArrayP(
		setFlagName, "s", nil,
		"change one field of a config for this run: [Kind/name:]spec.path=value, with a YAML value (repeatable)",
	)
}

// setsFromFlags parses the --set values of cmd.
func setsFromFlags(cmd *cobra.Command) ([]setfield.Set, error) {
	sets, err := setfield.Parse(mustGet(cmd.Flags().GetStringArray, setFlagName))
	if err != nil {
		return nil, fmt.Errorf("--set %w", err)
	}

	return sets, nil
}

// setFileFields applies sets to the configs of files, with ${BRANCH_NAME} as
// branch, as the server applies them, and adds each set to the Sets of the
// file whose config it changes. It returns the configs as maps, in the order
// of files, or nil with no sets.
func setFileFields(files []*configFile, branch string, sets []setfield.Set) ([]map[string]any, error) {
	if len(sets) == 0 {
		return nil, nil
	}

	docs := make([]map[string]any, 0, len(files))
	configs := make([]*store.Config, 0, len(files))

	for _, f := range files {
		var doc map[string]any

		if err := yaml.Unmarshal(store.ExpandBranchName(f.Body, envsubst.Fixed(branch)), &doc); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}

		docs = append(docs, doc)
		configs = append(configs, setfield.ConfigOf(doc))
	}

	at, err := setfield.Apply(configs, sets)
	if err != nil {
		return nil, fmt.Errorf("--set %w", err)
	}

	for i, s := range sets {
		files[at[i]].Sets = append(files[at[i]].Sets, s.Arg)
	}

	return docs, nil
}
