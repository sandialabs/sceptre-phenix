package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/spf13/cobra"

	"phenix/api/config"
	"phenix/util/sigterm"
)

func newConfigValidateCmd() *cobra.Command {
	desc := `Check configuration files and store nothing

  This subcommand checks each configuration in the given JSON or YAML files
  as "phenix config create" does, with one more check of topology nodes, and
  stores nothing. Give the files as
  arguments, with -f, or both. Each one is the path of a file with the
  extension .json, .yaml or .yml. A directory is an error. To check the files
  of a directory, let the shell give them: "phenix config validate DIR/*".

  The command runs the checks that phenix runs before it stores a
  configuration: the schema of the kind, the name, and the checks of the
  kind. For an experiment, these include the reserved names and the default
  bridge, and a warning for each host of a scenario app that is not in the
  topology. For a topology, they include the builder-doc annotation. The
  command also checks the nodes of a topology as "phenix workflow apply"
  does. Config create does not run this check, so the command can refuse a
  topology that config create stores. The command does not run the
  configure stage of the apps of an experiment. It refuses a Builder file,
  as config create does.

  A configuration that is stored already is not an error. The command then
  shows the note "would update <kind>/<name>": config apply updates it, and
  config create refuses it. It prints one line for each configuration, and
  one indented line for each note and warning. A note or a warning does not
  make a configuration fail. The command checks all configurations, and then
  exits with an error if one or more failed.` + configVarsHelp

	example := `
  phenix config validate topology.yml scenario.yml
  phenix config validate -f topology.yml -f experiment.yml
  phenix config validate ./configs/*
  phenix config validate topology.yml -e NODES=3 --env-file site.env
  phenix config validate topology.yml --set 'spec.nodes[0].hardware.memory=4096'`

	cmd := &cobra.Command{
		Use:     "validate <file>... [-f <file>]...",
		Short:   "Check configuration files and store nothing",
		Long:    desc,
		Example: example,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths := slices.Concat(mustGet(cmd.Flags().GetStringArray, configFileFlag), args)
			if len(paths) == 0 {
				return errors.New("must provide at least one configuration file")
			}

			vars, err := configVarsFromFlags(cmd)
			if err != nil {
				return err
			}

			sets, err := setsFromFlags(cmd)
			if err != nil {
				return err
			}

			configs, err := loadFileConfigs(paths, vars, sets)
			if err != nil {
				return err
			}

			ctx := sigterm.CancelContext(commandContext(cmd))

			return validateConfigs(ctx, cmd.OutOrStdout(), cmd.ErrOrStderr(), configs)
		},
	}

	cmd.Flags().StringArrayP(configFileFlag, "f", nil, "Configuration file to check (repeatable); the same as an argument")
	addVarFlags(cmd)
	addSetFlag(cmd)

	_ = cmd.MarkFlagFilename(configFileFlag, "json", "yaml", "yml")

	return cmd
}

// validateConfigs checks each config with [config.Check]. It writes to out a
// line for each valid config, with an indented line for each of its notes and
// warnings, and writes the error of each config that failed to errOut. It
// returns an error when one or more failed, and checks no more configs once
// ctx is done.
func validateConfigs(ctx context.Context, out, errOut io.Writer, configs []fileConfig) error {
	failed := 0

	for i, f := range configs {
		if err := ctx.Err(); err != nil {
			return validateCanceled(i, len(configs), err)
		}

		if f.err != nil {
			failed++

			fmt.Fprintf(errOut, "%s: error: %s\n", f.label(), configFileError(f.src, f.err))

			continue
		}

		result, err := config.Check(config.CreateFromConfig(f.config), config.CreateWithContext(ctx))
		if err != nil {
			if ctx.Err() != nil && errors.Is(err, context.Canceled) {
				fmt.Fprintf(errOut, "%s: canceled\n", f.label())

				return validateCanceled(i, len(configs), ctx.Err())
			}

			failed++

			fmt.Fprintf(errOut, "%s: error: %s\n", f.label(), configFileError(f.src, err))

			continue
		}

		fmt.Fprintf(out, "%s valid\n", f.label())

		for _, note := range result.Notes {
			fmt.Fprintf(out, "  note: %s\n", note)
		}

		for _, warning := range result.Warnings {
			fmt.Fprintf(out, "  warning: %s\n", warning)
		}
	}

	if failed > 0 {
		return fmt.Errorf("%d of %d configurations failed", failed, len(configs))
	}

	return nil
}

// validateCanceled is the error of a config validate that a signal canceled
// after it checked some of total configs.
func validateCanceled(checked, total int, err error) error {
	return fmt.Errorf("%s: %w", canceled(fmt.Sprintf("checked %d of %d configurations", checked, total), err), err)
}

func init() { //nolint:gochecknoinits // cobra command
	subcommandOf("config").AddCommand(newConfigValidateCmd())
}
