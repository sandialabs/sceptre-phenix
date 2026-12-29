package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"phenix/api/workflow"
	"phenix/util/common"
	"phenix/util/plog"
	"phenix/util/sigterm"
)

const (
	workflowDeleteLong = `Delete what workflow apply deployed for a branch name

  NAME is the branch name of the deployment, not a directory. delete
  removes:

    the experiment mapped to NAME, through the phenix server
    <base-dir.injects>/NAME, the injects directory
    .NAME.tmp-* and .NAME.old-*, the staging copies of workflow apply,
      such as the leftovers of an interrupted apply

  Do not run delete and workflow apply for the same NAME at the same time.
  delete removes the injects directory and the staging copies that apply
  writes.

  delete keeps the stored configs unless you give --configs. That flag
  also removes the Topology, Scenario and Image configs that workflow apply
  stored for NAME, through the phenix server. A config that another
  experiment uses stays, with a warning that names those experiments. A
  config that an older phenix stored has no record of NAME. Use phenix
  config delete for it.

  delete does not stop a running experiment unless you give -f. When the
  experiment runs and -f is not given, or when more than one experiment is
  mapped to NAME, delete removes nothing and exits with an error.

  delete keeps the injects directory and the staging copies when the
  topology of another experiment has an injection whose absolute source
  path is in one of them, or is a directory that holds one. It logs a
  warning that names those experiments. Relative source paths are not
  checked.

  The injects directory is in --base-dir.injects when it is given on the
  command line, else in the base-dir.injects of the server, else in the
  local setting. When nothing exists for NAME, delete logs that there is
  nothing to delete and exits 0, so you can run it again.

  -n writes one "would ..." line for each item that delete would stop,
  delete or keep, and changes nothing. Progress is logged at the info
  level, and a kept injects directory at the warn level.`

	workflowDeleteExample = `
  # Delete the experiment and the injects of the branch name helloworld
  phenix workflow delete helloworld

  # Show what delete would remove; change nothing
  phenix workflow delete helloworld -n

  # Stop the running experiment, then delete it
  phenix workflow delete helloworld -f

  # Also delete the configs that workflow apply stored for helloworld
  phenix workflow delete helloworld --configs

  # Use a non-default socket
  phenix --unix-socket /run/phenix.sock workflow delete helloworld

  # Delete the injects in another injects directory
  phenix --base-dir.injects /srv/injects workflow delete helloworld

  # Compose deployment; the socket is inside the container
  docker exec phenix phenix workflow delete helloworld -f`
)

// deleteOptions is what runWorkflowDelete needs. The delete command fills it
// from its flags and the global settings; tests fill it directly. Out gets
// the lines of a dry run.
type deleteOptions struct {
	DryRun              bool
	Force               bool
	Configs             bool
	Socket              string
	InjectsBase         string
	InjectsBaseExplicit bool
	TopologiesBase      string
	Out                 io.Writer
}

// serverPart names what the server deletes for o, for an error message.
func (o deleteOptions) serverPart() string {
	if o.Configs {
		return "the experiment and the configs"
	}

	return "the experiment"
}

func newWorkflowDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "delete <NAME>",
		Short:   "Delete what workflow apply deployed for a branch name",
		Long:    workflowDeleteLong,
		Example: workflowDeleteExample,
		Args:    argsWithUsage(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts := deleteOptions{
				DryRun:              mustGet(cmd.Flags().GetBool, "dry-run"),
				Force:               mustGet(cmd.Flags().GetBool, "force"),
				Configs:             mustGet(cmd.Flags().GetBool, "configs"),
				Socket:              common.UnixSocket,
				InjectsBase:         common.InjectsBase,
				InjectsBaseExplicit: cmd.Flags().Changed(optionInjectsBase),
				TopologiesBase:      common.TopologiesBase,
				Out:                 cmd.OutOrStdout(),
			}

			ctx := sigterm.CancelContext(context.Background())

			return runWorkflowDelete(ctx, opts, args[0])
		},
	}

	cmd.Flags().BoolP("dry-run", "n", false, "show what the command would remove, and change nothing")
	cmd.Flags().BoolP("force", "f", false, "stop a running experiment before the delete")
	cmd.Flags().Bool("configs", false, "also delete the configs that workflow apply stored for the branch name")

	return cmd
}

// runWorkflowDelete deletes what workflow apply deployed for the branch name
// through the phenix server at opts.Socket: the mapped experiment, with
// opts.Configs the stored configs, then the injects directory and its staging
// leftovers. It checks the name, the server
// and the injects before it sends the delete, and removes nothing locally when
// the server refuses the delete.
func runWorkflowDelete(ctx context.Context, opts deleteOptions, name string) error {
	if err := workflow.ValidateName(name); err != nil {
		return fmt.Errorf("give the branch name of a deployment: %w", err)
	}

	if isMarkerName(name) {
		return fmt.Errorf("the name %q is reserved; no deployment has it", name)
	}

	if opts.Socket == "" {
		return errors.New("no phenix unix socket configured; set --unix-socket")
	}

	client := newWorkflowClient(opts.Socket)

	base, err := deleteInjectsBase(ctx, client, opts)
	if err != nil {
		return err
	}

	var protect []string

	// The removal must not remove the working directory.
	if cwd, err := os.Getwd(); err == nil {
		protect = append(protect, cwd)
	}

	found, err := findInjectsToDelete(base, name, opts.TopologiesBase, protect)
	if err != nil {
		return err
	}

	result, err := client.delete(ctx, name, filepath.Join(base, name), opts)
	if err != nil {
		return deleteRequestError(ctx, name, opts, err)
	}

	if opts.DryRun {
		writeDeleteDryRun(opts.Out, name, result, found)

		return nil
	}

	return finishWorkflowDelete(ctx, name, base, opts.TopologiesBase, protect, result)
}

// deleteInjectsBase checks that the server supports workflow delete, and
// returns the absolute injects base: --base-dir.injects when it was given on
// the command line, else the server's setting, else the local one.
func deleteInjectsBase(ctx context.Context, client *workflowClient, opts deleteOptions) (string, error) {
	serverOpts, err := client.options(ctx)
	if err != nil {
		return "", socketRequestError("reading the phenix server options", opts.Socket, err)
	}

	if supported, _ := serverOpts[optionWorkflowDelete].(bool); !supported {
		return "", fmt.Errorf("the phenix server at %s does not support workflow delete; upgrade the phenix server", opts.Socket)
	}

	// A relative directory would be resolved against the working directory.
	serverDir, _ := serverOpts[optionInjectsBase].(string)
	if !opts.InjectsBaseExplicit && serverDir != "" && !filepath.IsAbs(serverDir) {
		return "", fmt.Errorf("the phenix server reports the relative injects directory %q; pass --base-dir.injects", serverDir)
	}

	base := injectsBaseDir(opts.InjectsBase, opts.InjectsBaseExplicit, serverOpts)
	if base == "" {
		return "", errors.New("no injects directory configured; pass --base-dir.injects")
	}

	abs, err := filepath.Abs(base)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", base, err)
	}

	return abs, nil
}

// findInjectsToDelete returns the injects directory of name in base and its
// staging leftovers, as [workflow.FindStagedInjects] does. It also refuses a
// base, an injects directory or a leftover that a wrong --base-dir.injects
// makes part of a topology directory, and an injects directory or a leftover
// that is or holds the topologies directory topologies. It removes nothing.
func findInjectsToDelete(base, name, topologies string, protect []string) (workflow.Staged, error) {
	found, err := workflow.FindStagedInjects(base, name, protect...)
	if err != nil {
		return workflow.Staged{}, injectsDeleteError(name, base, err)
	}

	cwd, _ := os.Getwd()

	for _, path := range found.Paths() {
		if topologiesUnder(topologies, path, cwd) {
			return workflow.Staged{}, fmt.Errorf(
				"refusing to delete %s: it is or holds the topologies directory %s; check --base-dir.injects",
				filepath.Join(base, filepath.Base(path)), topologies,
			)
		}
	}

	if err := checkTopologyMarkers(base, found.Paths()); err != nil {
		return workflow.Staged{}, err
	}

	return found, nil
}

// checkTopologyMarkers refuses base when it holds an entry that marks a
// topology directory or lies inside such a directory. It refuses each of dirs,
// unless it is missing or a symbolic link, when it or a directory directly
// inside it holds such an entry.
func checkTopologyMarkers(base string, dirs []string) error {
	if marker := topologyMarker(base); marker != "" {
		return fmt.Errorf("refusing to delete in %s: it holds %s, which marks a topology directory; check --base-dir.injects", base, marker)
	}

	if ancestor, marker := topologyAncestor(workflow.ResolvedPath(base)); ancestor != "" {
		return fmt.Errorf(
			"refusing to delete in %s: it lies inside %s, which holds %s, a name that marks a topology directory; "+
				"check --base-dir.injects",
			base, ancestor, marker,
		)
	}

	for _, dir := range dirs {
		// A missing dir holds nothing, and the delete removes a link, not its target.
		if info, err := os.Lstat(dir); err != nil || info.Mode()&fs.ModeSymlink != 0 {
			continue
		}

		if holder, marker := markerHolder(dir); marker != "" {
			return fmt.Errorf(
				"refusing to delete %s: %s holds %s, which marks a topology directory; check --base-dir.injects", dir, holder, marker,
			)
		}
	}

	return nil
}

// writeDeleteDryRun writes one "would <action> <item>" line to w for each
// item that the delete would stop, delete or keep, and logs the end of the
// dry run.
func writeDeleteDryRun(w io.Writer, name string, result workflow.DeleteResult, found workflow.Staged) {
	would := func(action, item string) { fmt.Fprintf(w, "would %s %s\n", action, item) }

	if result.Stopped {
		would("stop", "experiment "+result.Experiment)
	}

	if result.Experiment != "" {
		would("delete", "experiment "+result.Experiment)
	}

	for _, config := range result.Configs {
		would("delete", "config "+config)
	}

	for _, kept := range result.ConfigsKept {
		would("keep", fmt.Sprintf("config %s: the experiments %s use it", kept.Config, shownNames(kept.UsedBy, kept.UsedByHidden)))
	}

	action, reason := "delete", ""
	if users := injectsUsers(result); users != "" {
		action = "keep"
		reason = fmt.Sprintf(": the experiments %s inject files from the injects of %s", users, name)
	}

	if found.Dir != "" {
		would(action, "directory "+found.Dir+reason)
	}

	for _, leftover := range found.Leftovers {
		would(action, "staging leftover "+leftover+reason)
	}

	if !serverFound(result) && len(found.Paths()) == 0 {
		plog.Info(plog.TypeSystem, "nothing to delete for branch name "+name, "name", name)

		return
	}

	plog.Info(plog.TypeSystem, "dry run complete; nothing was changed", "name", name)
}

// injectsUsers lists the other experiments that use the injects, for a
// message. It is "" when there are none.
func injectsUsers(result workflow.DeleteResult) string {
	return shownNames(result.InjectsUsedBy, result.InjectsUsedByHidden)
}

// shownNames lists names for a message, and says when hidden ones are left out.
func shownNames(names []string, hidden bool) string {
	shown := slices.Clone(names)
	if hidden {
		shown = append(shown, "(names hidden by the role)")
	}

	return strings.Join(shown, ", ")
}

// serverFound reports whether the server found an experiment or a config of
// the branch name.
func serverFound(result workflow.DeleteResult) bool {
	return result.Experiment != "" || len(result.Configs) > 0 || len(result.ConfigsKept) > 0
}

// finishWorkflowDelete logs what the server deleted and its warnings, then
// removes the injects directory and the staging leftovers, unless other
// experiments use them.
func finishWorkflowDelete(
	ctx context.Context, name, base, topologies string, protect []string, result workflow.DeleteResult,
) error {
	exp := result.Experiment

	if result.Stopped {
		plog.Info(plog.TypeSystem, "experiment stopped", "name", name, "exp", exp)
	}

	for _, warning := range result.Warnings {
		plog.Warn(plog.TypeSystem, warning, "name", name, "exp", exp)
	}

	if exp != "" {
		plog.Info(plog.TypeSystem, "experiment deleted", "name", name, "exp", exp)
	} else {
		plog.Info(plog.TypeSystem, "no experiment is mapped to the branch name", "name", name)
	}

	logDeletedConfigs(name, result)

	removed, kept, err := removeInjects(ctx, name, base, topologies, protect, injectsUsers(result))
	if err != nil {
		var deleted []string
		if exp != "" {
			deleted = append(deleted, "experiment "+exp)
		}

		for _, config := range result.Configs {
			deleted = append(deleted, "config "+config)
		}

		if len(deleted) > 0 {
			err = fmt.Errorf(
				"%w; already deleted: %s; fix the cause and run the command again", err, strings.Join(deleted, ", "),
			)
		}

		return err
	}

	if !serverFound(result) && !kept && len(removed.Paths()) == 0 {
		plog.Info(plog.TypeSystem, "nothing to delete for branch name "+name, "name", name)

		return nil
	}

	plog.Info(plog.TypeSystem, "workflow delete complete", "name", name)

	return nil
}

// logDeletedConfigs logs each config that the server deleted for the branch
// name, and warns about each one that it kept.
func logDeletedConfigs(name string, result workflow.DeleteResult) {
	for _, config := range result.Configs {
		plog.Info(plog.TypeSystem, "config deleted", "name", name, "config", config)
	}

	for _, kept := range result.ConfigsKept {
		plog.Warn(
			plog.TypeSystem, "config kept: other experiments use it",
			"name", name, "config", kept.Config, "experiments", shownNames(kept.UsedBy, kept.UsedByHidden),
			"hint", "delete those experiments, then run phenix workflow delete "+name+" --configs again",
		)
	}
}

// removeInjects removes the injects directory of name in base and its staging
// leftovers, and logs each removal. It keeps them all, and warns, when users
// lists other experiments (see [injectsUsers]). It returns what it removed and
// whether it kept what it found.
func removeInjects(
	ctx context.Context, name, base, topologies string, protect []string, users string,
) (workflow.Staged, bool, error) {
	if ctx.Err() != nil {
		return workflow.Staged{}, false, fmt.Errorf(
			"interrupted before the injects of branch name %s were deleted: %w", name, context.Cause(ctx),
		)
	}

	// The injects can change while the server deletes the experiment.
	found, err := findInjectsToDelete(base, name, topologies, protect)
	if err != nil {
		return workflow.Staged{}, false, err
	}

	if users != "" && len(found.Paths()) > 0 {
		hint := "delete those experiments or remove their injections from those paths, then run phenix workflow delete " + name + " again"

		plog.Warn(
			plog.TypeSystem, "injects kept: other experiments inject files from them",
			"name", name, "paths", strings.Join(found.Paths(), ", "), "experiments", users, "hint", hint,
		)

		return workflow.Staged{}, true, nil
	}

	removed, err := workflow.RemoveStagedInjects(base, name, workflow.RemoveOptions{Protect: protect})

	if removed.Dir != "" {
		plog.Info(plog.TypeSystem, "injects directory deleted", "name", name, "dir", removed.Dir)
	}

	for _, leftover := range removed.Leftovers {
		plog.Info(plog.TypeSystem, "staging leftover deleted", "name", name, "path", leftover)
	}

	if err != nil {
		return removed, false, injectsDeleteError(name, base, err)
	}

	return removed, false, nil
}

// injectsDeleteError describes a failure to find or remove the injects of
// name in base, with a remedy for a permission error.
func injectsDeleteError(name, base string, err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("deleting the injects of branch name %s: %w; run phenix as a user who can write to %s", name, err, base)
	}

	return fmt.Errorf("deleting the injects of branch name %s: %w", name, err)
}

// deleteRequestError describes a failed delete request for name, and says
// what it deleted: nothing for a refusal (4xx), and not the injects for any
// other failure. With force, a refusal can follow the stop of the experiment.
// A real delete that got no answer may have deleted what the server deletes.
func deleteRequestError(ctx context.Context, name string, opts deleteOptions, err error) error {
	what := "deleting the workflow deployment of branch name " + name
	if opts.DryRun {
		what = "dry run of the delete of branch name " + name
	}

	var apiErr *workflowAPIError

	switch {
	case errors.Is(err, errServerUnreachable) && !opts.DryRun:
		return fmt.Errorf(
			"%w; the phenix server may have deleted %s; run the command again",
			socketRequestError(what, opts.Socket, err), opts.serverPart(),
		)
	case errors.Is(err, errServerUnreachable):
		return socketRequestError(what, opts.Socket, err)
	case errors.As(err, &apiErr) && apiErr.Status < http.StatusInternalServerError:
		return fmt.Errorf("%s: %w; nothing was deleted", what, err)
	default:
		return mayStillFinish(ctx, fmt.Errorf("%s: %w; the injects were not deleted", what, err))
	}
}

// socketRequestError describes a failed request made while doing what,
// naming the socket when the server did not answer.
func socketRequestError(what, socket string, err error) error {
	if errors.Is(err, errServerUnreachable) {
		return fmt.Errorf("%s via %s: %w", what, socket, err)
	}

	return fmt.Errorf("%s: %w", what, err)
}
