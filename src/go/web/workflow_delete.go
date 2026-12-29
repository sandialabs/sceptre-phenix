package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"

	"github.com/gorilla/mux"

	"phenix/api/experiment"
	"phenix/api/workflow"
	"phenix/store"
	"phenix/types"
	"phenix/util/common"
	"phenix/util/plog"
	"phenix/web/audit"
	"phenix/web/cache"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// workflowDeleteFailed is the message of a delete that the mapped experiments refuse.
const workflowDeleteFailed = "unable to delete phenix workflow deployment"

// deleteNotAllowedError is the cause of the 403 of a role that may delete
// workflow deployments, but not an experiment or a config of this one. Its
// text names neither, since the role may not be able to list it; the audit
// record does.
type deleteNotAllowedError struct {
	experiment, config string
}

func (e *deleteNotAllowedError) Error() string {
	if e.config != "" {
		return "the role may not delete a config stored for the branch"
	}

	return "the role may not delete or stop an experiment mapped to the branch"
}

// DeleteWorkflow - DELETE /workflow/apply/{branch} deletes the experiment that
// a workflow apply mapped to the branch, and stops it first when force is true.
// With configs=true it also deletes the configs that a workflow stored for the
// branch, except those that another experiment uses. With dryRun=true it
// changes nothing. The response holds the warnings of the stop, and names the
// other experiments that inject files from the injects directory, which the
// client deletes after the request. Besides workflow delete, the role needs the
// permissions to delete the experiment and each config, and to stop the
// experiment when force does so, on a dry run too.
func DeleteWorkflow(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "DeleteWorkflow")

	var (
		ctx     = r.Context()
		role    = middleware.RoleFromContext(ctx)
		branch  = mux.Vars(r)["branch"]
		deleted = audit.Fields{Extra: []any{"phenix.workflow.branch", audit.Bounded(branch)}}
	)

	const denied = "deleting phenix workflow deployment not allowed"

	if !role.Allowed("workflow", "delete") {
		audit.Denied(r, audit.WorkflowDelete, denied, deleted)

		return workflowDeleteForbidden(ctx, nil)
	}

	var result workflow.DeleteResult

	req, err := parseWorkflowDelete(r.URL.RawQuery, branch)
	if err == nil {
		result, err = deleteWorkflow(r, req)
	}

	deleted.DryRun = req.dryRun
	deleted.Experiment = result.Experiment

	if req.force {
		deleted.Extra = append(deleted.Extra, "phenix.workflow.force", true)
	}

	if result.Stopped && !req.dryRun {
		deleted.Extra = append(deleted.Extra, "phenix.workflow.stopped", true)
	}

	if refused, ok := errors.AsType[*deleteNotAllowedError](err); ok {
		deleted.Experiment, deleted.Config = refused.experiment, refused.config
		audit.Denied(r, audit.WorkflowDelete, denied, deleted)

		return err
	}

	if err != nil {
		audit.Failure(r, audit.WorkflowDelete, "deleting phenix workflow deployment failed", deleted, err)

		return err
	}

	done := "deleted phenix workflow deployment"
	if req.dryRun {
		done = "checked phenix workflow deployment"
	}

	audit.Success(r, audit.WorkflowDelete, done, deleted)

	// A DeleteResult holds only strings, bools and lists of them, so marshaling it cannot fail.
	body, _ := json.Marshal(result)

	w.Header().Set("Content-Type", mimeJSON)
	_, _ = w.Write(body)

	return nil
}

// workflowDeleteForbidden is the 403 of a delete that the role does not allow.
func workflowDeleteForbidden(ctx context.Context, cause error) error {
	err := weberror.NewWebError(
		cause, "deleting phenix workflow deployment is not allowed for user %s", middleware.UserFromContext(ctx),
	)

	return err.SetStatus(http.StatusForbidden)
}

// workflowDeleteRequest is what a DELETE /workflow/apply/{branch} asks for.
type workflowDeleteRequest struct {
	branch                 string
	dryRun, force, configs bool
	injects                string // the absolute injects directory
}

// parseWorkflowDelete checks the branch and the query of a workflow delete. On
// an error, dryRun and force still hold what the query says.
func parseWorkflowDelete(rawQuery, branch string) (workflowDeleteRequest, error) {
	req := workflowDeleteRequest{branch: branch, dryRun: false, force: false, configs: false, injects: ""}

	// r.URL.Query drops a pair it cannot parse, which could turn a dry run into a delete.
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return req, weberror.NewWebError(err, "invalid query string")
	}

	var dryRunErr, forceErr, configsErr error

	req.dryRun, dryRunErr = parseDryRun(q)
	req.force, forceErr = parseForce(q)
	req.configs, configsErr = parseBoolQuery(q, "configs")

	if err := workflow.ValidateName(branch); err != nil {
		return req, weberror.NewWebError(err, "invalid branch name")
	}

	if err := cmp.Or(dryRunErr, forceErr, configsErr); err != nil {
		return req, err
	}

	req.injects, err = injectsDirQuery(q, branch)

	return req, err
}

// deleteWorkflow plans the delete that req asks for and, unless it is a dry
// run, carries the plan out. The result holds as much as is known, also on an
// error.
func deleteWorkflow(r *http.Request, req workflowDeleteRequest) (workflow.DeleteResult, error) {
	result := workflow.DeleteResult{Branch: req.branch, DryRun: req.dryRun, InjectsDir: req.injects} //nolint:exhaustruct // set below

	exps, err := experiment.List()
	if err != nil {
		err := weberror.NewWebError(err, "unable to get list of experiments")

		return result, err.SetStatus(http.StatusInternalServerError)
	}

	var marked store.Configs

	if req.configs {
		if marked, err = markedConfigs(req.branch); err != nil {
			err := weberror.NewWebError(err, "unable to get list of configs")

			return result, err.SetStatus(http.StatusInternalServerError)
		}
	}

	role, mapped := middleware.RoleFromContext(r.Context()), workflow.Mapped(exps, req.branch)

	if refused := deleteNotAllowed(role, mapped, marked, req.force); refused != nil {
		return result, workflowDeleteForbidden(r.Context(), refused)
	}

	plan, err := workflow.NewDeletePlan(req.branch, mapped, req.force)
	result.Experiment = plan.Experiment

	if err != nil {
		if errors.Is(err, workflow.ErrRunning) {
			return result, weberror.NewWebError(err, workflowDeleteFailed).SetStatus(http.StatusConflict)
		}

		return result, workflowWebError(err, workflowDeleteFailed)
	}

	users, err := workflow.InjectsUsers(exps, req.injects, plan.Experiment)
	if err != nil {
		err := weberror.NewWebError(err, "phenix cannot tell which experiments use the injects directory %s", req.injects)

		return result, err.SetStatus(http.StatusInternalServerError)
	}

	result.InjectsUsedBy, result.InjectsUsedByHidden = listedExperiments(role, users)

	if !req.dryRun {
		err = carryOutDelete(r, plan, marked, &result)

		return result, err
	}

	result.Stopped = plan.Stop

	result.Configs, result.ConfigsKept, err = splitConfigs(role, marked, exps, plan.Experiment)
	if err != nil {
		return result, configUsersError(req.branch, "phenix deleted nothing", err)
	}

	if plan.Experiment == "" {
		return result, nil
	}

	return result, deleteRefusedNow(mapped[0])
}

// deleteRefusedNow returns the 409 that a real delete of exp gets now, because
// another request holds its lock or another process starts it.
func deleteRefusedNow(exp types.Experiment) error {
	name := exp.Metadata.Name

	if status := cache.IsExperimentLocked(name); status != "" {
		return deleteLockError(name, &cache.LockedError{What: "experiment", Name: name, Status: status})
	}

	if experiment.StartingElsewhere(exp.Status) {
		return deleteWebError(name, &experiment.StartingError{Name: name, Marker: exp.Status.Starting()})
	}

	return nil
}

// deleteLockError is the 409 of a delete of experiment name that cannot take
// its lock.
func deleteLockError(name string, err error) error {
	return weberror.NewWebError(err, "unable to lock experiment %s for deletion", name).SetStatus(http.StatusConflict)
}

// carryOutDelete deletes the experiment of plan and then the configs in marked
// that no experiment uses. It sets what it did, and who uses the injects
// directory after the delete, in result.
func carryOutDelete(r *http.Request, plan workflow.DeletePlan, marked store.Configs, result *workflow.DeleteResult) error {
	if plan.Experiment != "" {
		if err := deletePlanned(r.Context(), plan, result); err != nil {
			return err
		}
	}

	if len(marked) > 0 {
		if err := deleteMarkedConfigs(r, marked, result); err != nil {
			return err
		}
	}

	// Nothing ran since the caller listed the users.
	if plan.Experiment == "" && len(marked) == 0 {
		return nil
	}

	users, err := injectsUsersAfterDelete(*result)
	result.InjectsUsedBy, result.InjectsUsedByHidden = listedExperiments(middleware.RoleFromContext(r.Context()), users)

	return err
}

// deletePlanned stops the experiment of plan when the plan says so, and
// deletes it. It sets what the stop did in result.
func deletePlanned(ctx context.Context, plan workflow.DeletePlan, result *workflow.DeleteResult) error {
	if plan.Stop {
		// as phenix experiment delete -f does: stopped also when minimega cannot kill the VMs
		stopped, err := stopExperimentIf(plan.Experiment, true, false, func() error {
			return checkStillMapped(result.Branch, plan.Experiment)
		})

		switch {
		case errors.Is(err, experiment.ErrStopNotRunning), errors.Is(err, experiment.ErrExperimentNotFound):
			plog.Info(plog.TypeSystem, "another request already stopped or deleted the experiment", "exp", plan.Experiment)
		case err != nil:
			return err
		default:
			result.Stopped, result.Warnings = true, stopped.warnings

			for _, warning := range stopped.warnings {
				plog.Warn(plog.TypeSystem, warning, "exp", plan.Experiment)
			}
		}
	}

	err := deleteMappedExperiment(ctx, result.Branch, plan.Experiment)

	var werr *weberror.WebError
	if result.Stopped && errors.As(err, &werr) {
		werr.Message = fmt.Sprintf("experiment %s was stopped; %s", plan.Experiment, werr.Message)
	}

	return err
}

// deleteNotAllowed returns the refusal of the first experiment in mapped that
// role may not delete, or may not stop when force stops it, else of the first
// config in marked that role may not delete. It returns nil when role may do
// all of that.
func deleteNotAllowed(role rbac.Role, mapped []types.Experiment, marked store.Configs, force bool) *deleteNotAllowedError {
	for _, exp := range mapped {
		name := exp.Metadata.Name

		if !role.Allowed("experiments", "delete", name) ||
			force && exp.Running() && !role.Allowed("experiments/stop", "update", name) {
			return &deleteNotAllowedError{experiment: name, config: ""}
		}
	}

	for _, c := range marked {
		if name := c.FullName(); !role.Allowed("configs", "delete", name) {
			return &deleteNotAllowedError{experiment: "", config: name}
		}
	}

	return nil
}

// listedExperiments returns the experiments in names that role may list, and
// whether it left out others.
func listedExperiments(role rbac.Role, names []string) ([]string, bool) {
	listed := slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		return !role.Allowed("experiments", "list", name)
	})

	return listed, len(listed) < len(names)
}

// injectsUsersAfterDelete returns the experiments that inject files from the
// injects directory of result, from a new list of experiments. The stop before
// the delete can take minutes, and the delete of the configs can wait for a
// Builder publication, so the list from before them can lack a user. It does
// not leave out the deleted experiment: once the delete releases its lock, a
// new experiment can take that name. When it cannot tell the users, the error
// tells the client to keep the directory.
func injectsUsersAfterDelete(result workflow.DeleteResult) ([]string, error) {
	var users []string

	exps, err := experiment.List()
	if err == nil {
		users, err = workflow.InjectsUsers(exps, result.InjectsDir, "")
	}

	if err != nil {
		plog.Error(plog.TypeSystem, "finding the users of the injects after the delete", "exp", result.Experiment, "err", err)

		werr := weberror.NewWebError(
			err,
			"%s, but it cannot tell which experiments use the injects directory %s; "+
				"keep the directory and send the delete again",
			deletedSoFar(result), result.InjectsDir,
		)

		return nil, werr.SetStatus(http.StatusInternalServerError)
	}

	return users, nil
}

// injectsDirQuery is the cleaned injects query parameter, which must be an
// absolute path of at most [workflow.MaxPathLen] bytes, or the branch's
// directory in the injects base when the query does not have it.
func injectsDirQuery(q url.Values, branch string) (string, error) {
	values, ok := q["injects"]

	switch {
	case !ok:
		return filepath.Join(common.InjectsBase, branch), nil
	case len(values) > 1:
		return "", weberror.NewWebError(nil, "injects must be given at most once")
	case len(values[0]) > workflow.MaxPathLen:
		return "", weberror.NewWebError(nil, "injects must be at most %d bytes long", workflow.MaxPathLen)
	case !filepath.IsAbs(values[0]):
		return "", weberror.NewWebError(nil, "injects must be an absolute path, not %q", values[0])
	default:
		return filepath.Clean(values[0]), nil
	}
}

// deleteMappedExperiment deletes the stopped experiment name as DELETE
// /experiments/{name} does, with the context ctx of the request. An experiment
// that another request deleted first is not an error. One that is no longer
// mapped to branch stays (see [checkStillMapped]).
func deleteMappedExperiment(ctx context.Context, branch, name string) error {
	if err := cache.LockExperimentForDeletion(name); err != nil {
		plog.Error(plog.TypeSystem, "locking experiment", "exp", name, "action", "deletion", "err", err)

		return deleteLockError(name, err)
	}

	defer cache.UnlockExperiment(name)

	if err := checkStillMapped(branch, name); err != nil {
		return err
	}

	err := experiment.Delete(
		name,
		experiment.DeleteWithBaseDirInside(experiment.BaseDirRoot()),
		experiment.DeleteWithContext(ctx),
	)
	if errors.Is(err, experiment.ErrExperimentNotFound) {
		plog.Info(plog.TypeSystem, "experiment already deleted by another request", "exp", name)

		return nil
	}

	if err != nil {
		plog.Error(plog.TypeSystem, "deleting experiment", "exp", name, "err", err)

		return deleteWebError(name, err)
	}

	broadcastExperimentDeleted(name)

	return nil
}

// checkStillMapped returns a 409 when the stored experiment name is no longer
// mapped to branch: another request changed it, or gave the name to a new
// experiment. An experiment that is not stored is left to the caller, which
// holds the lock of the experiment.
func checkStillMapped(branch, name string) error {
	exp, err := experiment.Get(name)

	switch {
	case errors.Is(err, store.ErrNotExist):
		return nil
	case err != nil:
		return deleteWebError(name, err)
	case len(workflow.Mapped([]types.Experiment{*exp}, branch)) == 0:
		err := weberror.NewWebError(nil, "experiment %s is no longer mapped to branch %s", name, branch)

		return err.SetStatus(http.StatusConflict)
	}

	return nil
}
