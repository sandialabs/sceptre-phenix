package web

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"phenix/api/experiment"
	"phenix/api/workflow"
	"phenix/store"
	"phenix/types"
	"phenix/util/plog"
	"phenix/web/audit"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// markedConfigs returns the stored configs that a workflow stored for branch.
func markedConfigs(branch string) (store.Configs, error) {
	configs, err := store.List(workflow.MarkedKinds()...)
	if err != nil {
		return nil, err //nolint:wrapcheck // callers word the error themselves
	}

	return workflow.MarkedConfigs(configs, branch), nil
}

// splitConfigs returns the full names of the configs in marked that a delete
// removes, and the configs that it keeps, because experiments in exps other
// than the one named except use them. role decides which of those it names.
func splitConfigs(
	role rbac.Role, marked store.Configs, exps []types.Experiment, except string,
) ([]string, []workflow.KeptConfig, error) {
	if len(marked) == 0 {
		return nil, nil, nil
	}

	users, err := workflow.ConfigUsers(exps, except)
	if err != nil {
		return nil, nil, err //nolint:wrapcheck // callers word the error themselves
	}

	var (
		remove []string
		kept   []workflow.KeptConfig
	)

	for _, c := range marked {
		name := c.FullName()

		if len(users[name]) == 0 {
			remove = append(remove, name)

			continue
		}

		listed, hidden := listedExperiments(role, users[name])
		kept = append(kept, workflow.KeptConfig{Config: name, UsedBy: listed, UsedByHidden: hidden})
	}

	return remove, kept, nil
}

// configUsersError is the 500 of a delete that cannot tell which experiments
// use the configs. done says what the delete did. The response leaves out err,
// which can name a config that the role may not see; the log has it.
func configUsersError(branch, done string, err error) error {
	plog.Error(plog.TypeSystem, "finding the configs to delete", "branch", branch, "err", err)

	werr := weberror.NewWebError(
		nil, "%s, but it cannot tell which experiments use the configs; send the delete again", done,
	)

	return werr.SetStatus(http.StatusInternalServerError)
}

// deleteMarkedConfigs deletes the configs in marked that no experiment uses,
// and sets what it deleted and kept in result. It lists the experiments and
// the configs again, since the stop of the experiment can take minutes, and
// leaves a config that lost its mark. A Builder publication can make an
// experiment that uses the configs, so it waits for one before it lists them,
// and holds [builderPublishLock] until the configs are deleted. A config that
// it cannot delete does not stop the others. The error is a 500, also for a
// conflict: a client reads a 4xx as a delete that changed nothing.
func deleteMarkedConfigs(r *http.Request, marked store.Configs, result *workflow.DeleteResult) error {
	builderPublishLock.Lock()
	defer builderPublishLock.Unlock()

	var stored store.Configs

	exps, err := experiment.List()
	if err == nil {
		stored, err = markedConfigs(result.Branch)
	}

	if err != nil {
		return configUsersError(result.Branch, deletedSoFar(*result), err)
	}

	// Only these passed the permission check.
	stored = slices.DeleteFunc(stored, func(c store.Config) bool {
		return !slices.ContainsFunc(marked, func(m store.Config) bool { return m.FullName() == c.FullName() })
	})

	remove, kept, err := splitConfigs(middleware.RoleFromContext(r.Context()), stored, exps, "")
	if err != nil {
		return configUsersError(result.Branch, deletedSoFar(*result), err)
	}

	result.ConfigsKept = kept

	var (
		failed []string
		errs   []error
	)

	for _, c := range stored {
		name := c.FullName()
		if !slices.Contains(remove, name) {
			continue
		}

		switch err := deleteMarkedConfig(r, result.Branch, c); {
		case err == nil:
			result.Configs = append(result.Configs, name)
		case errors.Is(err, store.ErrNotExist):
			plog.Info(plog.TypeSystem, "config already deleted by another request", "config", name)
		default:
			failed, errs = append(failed, name), append(errs, err)
		}
	}

	if len(errs) == 0 {
		return nil
	}

	werr := weberror.NewWebError(
		errors.Join(errs...), "%s, but it could not delete config %s; send the delete again",
		deletedSoFar(*result), strings.Join(failed, ", config "),
	)

	return werr.SetStatus(http.StatusInternalServerError)
}

// deleteMarkedConfig deletes c, a config stored for branch, as DELETE
// /configs/{kind}/{name} does, unless c changed since it was listed. The caller
// holds [builderPublishLock].
func deleteMarkedConfig(r *http.Request, branch string, c store.Config) error {
	name := c.FullName()

	err := deleteConfigAtRevision(name, c.Metadata.Revision)
	if errors.Is(err, store.ErrNotExist) {
		return err
	}

	deleted := audit.Fields{Config: name, Extra: []any{"phenix.workflow.branch", audit.Bounded(branch)}}

	if err != nil {
		audit.Failure(r, audit.ConfigDelete, "deleting config of workflow failed", deleted, err)

		return err
	}

	audit.Success(r, audit.ConfigDelete, "deleted config of workflow", deleted)

	return nil
}

// deletedSoFar says what a delete with result removed, as the start of an
// error message.
func deletedSoFar(result workflow.DeleteResult) string {
	var deleted []string

	if result.Experiment != "" {
		deleted = append(deleted, "experiment "+result.Experiment)
	}

	for _, name := range result.Configs {
		deleted = append(deleted, "config "+name)
	}

	if len(deleted) == 0 {
		return "phenix deleted nothing"
	}

	return "phenix deleted " + strings.Join(deleted, ", ")
}
