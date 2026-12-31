package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"phenix/api/experiment"
	"phenix/api/experiment/startopts"
	"phenix/api/job"
	"phenix/app"
	"phenix/types"
	"phenix/util/plog"
	"phenix/web/audit"
	"phenix/web/middleware"
	"phenix/web/weberror"
)

// startAllExperiments answers POST /experiments/all/start: it starts, at the
// same time in a background job, each stopped experiment that the role may
// start, as phenix experiment start all does, and answers 202 with the job.
// The job leaves out the experiments the role may not start, and takes the
// others in the order of their names. It cannot be canceled, because all its
// starts begin at once. A role that may start none
// of the experiments gets 403. The start options of the body apply to each
// start; an item's result holds what a start with options reports (see
// allStartResult).
func startAllExperiments(w http.ResponseWriter, r *http.Request) error {
	role := middleware.RoleFromContext(r.Context())
	all := audit.Fields{Experiment: experiment.ReservedName}

	if !role.Allowed("experiments/start", "update") {
		audit.Denied(r, audit.ExperimentStart, "starting experiments not allowed", all)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	names, permitted, err := allTargets(
		func(name string) bool { return role.Allowed("experiments/start", "update", name) },
		func(exp types.Experiment) bool { return !exp.Running() },
	)
	if err != nil {
		audit.Failure(r, audit.ExperimentStart, "starting experiments failed", all, err)

		return weberror.New(storeStatus(err), "unable to list experiments")
	}

	if !permitted {
		audit.Denied(r, audit.ExperimentStart, "starting experiments not allowed", all)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	// the options are read only for a role that may start an experiment
	opts, err := startRequestOptions(w, r)
	if err != nil {
		return err
	}

	owner := middleware.UserFromContext(r.Context())

	return startJob(w, r, job.Spec{
		Kind:       job.KindExperimentsStart,
		Owner:      "",
		Experiment: "",
		Title:      "Start " + countOf(len(names), "experiment"),
		Params:     startJobParams(opts),
		Items:      names,
		BytesTotal: 0,
		Cancelable: false,
		Run: func(ctx context.Context, run *job.Run) error {
			return eachItemAtOnce(ctx, run, names, func(name string) {
				outcome, err := startExperiment(name, owner, opts)

				switch {
				case err == nil:
					run.ItemSucceeded(name, newAllStartResult(opts, outcome))
				case errors.Is(err, experiment.ErrExperimentRunning):
					run.ItemSkipped(name, "the experiment is already running")
				default:
					run.ItemFailed(name, err)
				}
			})
		},
	})
}

// eachItemAtOnce is the work of a job that acts on all its experiments at the same time: it marks each of names
// running and calls do for it, in a goroutine of its own, and waits for every call to end. do records the outcome of
// its item in run. A call that panics fails its item, because the job registry guards only the goroutine of the job.
// It does nothing for a job whose ctx is done, which only a shutdown causes for a job that cannot be canceled.
func eachItemAtOnce(ctx context.Context, run *job.Run, names []string, do func(name string)) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("the job did not begin: %w", err)
	}

	var calls sync.WaitGroup

	for _, name := range names {
		calls.Add(1)

		go func() {
			defer calls.Done()

			defer func() {
				if p := recover(); p != nil {
					plog.Error(plog.TypeSystem, "job item panicked", "exp", name, "job", run.ID(), "panic", p)
					run.ItemFailed(name, fmt.Errorf("the item failed unexpectedly: %v", p))
				}
			}()

			run.ItemStarted(name)
			do(name)
		}()
	}

	calls.Wait()

	return nil
}

// allTargets lists the experiments and returns the names, in their order, of those that allowed accepts and for
// which eligible is true. permitted is false when there are experiments and allowed accepts none of them.
func allTargets(allowed func(name string) bool, eligible func(types.Experiment) bool) ([]string, bool, error) {
	experiments, err := experiment.List()
	if err != nil {
		return nil, false, fmt.Errorf("listing the experiments: %w", err)
	}

	var (
		names     = make([]string, 0, len(experiments))
		permitted = len(experiments) == 0
	)

	for _, exp := range experiments {
		if !allowed(exp.Metadata.Name) {
			continue
		}

		permitted = true

		if eligible(exp) {
			names = append(names, exp.Metadata.Name)
		}
	}

	// the work begins in the order of the names, whatever order the store lists them in
	slices.Sort(names)

	return names, permitted, nil
}

// stopAllExperiments answers POST /experiments/all/stop: it stops, at the
// same time in a background job, each running or starting experiment that
// the role may stop, as phenix experiment stop all does, and answers 202 with
// the job. The job leaves out the experiments the role may not stop, and takes the others
// in the order of their names. It cannot be canceled, because all its stops
// begin at once. A role that may stop none of the experiments gets 403. The
// force and keepInjectionSnapshots query parameters apply to each stop; the
// result of an item holds the warnings of its stop, if any.
func stopAllExperiments(w http.ResponseWriter, r *http.Request) error {
	role := middleware.RoleFromContext(r.Context())
	all := audit.Fields{Experiment: experiment.ReservedName}

	if !role.Allowed("experiments/stop", "update") {
		audit.Denied(r, audit.ExperimentStop, "stopping experiments not allowed", all)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	names, permitted, err := allTargets(
		func(name string) bool { return role.Allowed("experiments/stop", "update", name) },
		func(exp types.Experiment) bool { return exp.Running() || experiment.StartingElsewhere(exp.Status) },
	)
	if err != nil {
		audit.Failure(r, audit.ExperimentStop, "stopping experiments failed", all, err)

		return weberror.New(storeStatus(err), "unable to list experiments")
	}

	if !permitted {
		audit.Denied(r, audit.ExperimentStop, "stopping experiments not allowed", all)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	// the options are read only for a role that may stop an experiment
	force, err := parseForce(r.URL.Query())
	if err != nil {
		return err
	}

	keep, err := parseBoolQuery(r.URL.Query(), "keepInjectionSnapshots")
	if err != nil {
		return err
	}

	params := map[string]string{}
	addStopParams(params, force, keep)

	return startJob(w, r, job.Spec{
		Kind:       job.KindExperimentsStop,
		Owner:      "",
		Experiment: "",
		Title:      "Stop " + countOf(len(names), "experiment"),
		Params:     params,
		Items:      names,
		BytesTotal: 0,
		Cancelable: false,
		Run: func(ctx context.Context, run *job.Run) error {
			return eachItemAtOnce(ctx, run, names, func(name string) {
				stopped, err := stopExperiment(name, force, keep)

				switch {
				case err == nil:
					run.ItemSucceeded(name, newAllWarnings(stopped.warnings))
				case errors.Is(err, experiment.ErrStopNotRunning):
					run.ItemSkipped(name, "the experiment is not running")
				default:
					run.ItemFailed(name, err)
				}
			})
		},
	})
}

// restartAllExperiments answers POST /experiments/all/restart: it restarts,
// at the same time in a background job, each running or starting experiment
// that the role may stop and start, as phenix experiment restart all does, and
// answers 202 with the job. The job leaves out the experiments the role may not restart,
// and takes the others in the order of their names. It cannot be canceled,
// because all its restarts begin at once. A role that may restart none of the
// experiments gets 403. The restart options of the body apply to each
// restart; the result of an item holds what its restart reports (see
// allStartResult).
func restartAllExperiments(w http.ResponseWriter, r *http.Request) error {
	role := middleware.RoleFromContext(r.Context())
	all := audit.Fields{Experiment: experiment.ReservedName}

	if !role.Allowed("experiments/stop", "update") || !role.Allowed("experiments/start", "update") {
		audit.Denied(r, audit.ExperimentRestart, "restarting experiments not allowed", all)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	names, permitted, err := allTargets(
		func(name string) bool {
			return role.Allowed("experiments/stop", "update", name) && role.Allowed("experiments/start", "update", name)
		},
		func(exp types.Experiment) bool { return exp.Running() || experiment.StartingElsewhere(exp.Status) },
	)
	if err != nil {
		audit.Failure(r, audit.ExperimentRestart, "restarting experiments failed", all, err)

		return weberror.New(storeStatus(err), "unable to list experiments")
	}

	if !permitted {
		audit.Denied(r, audit.ExperimentRestart, "restarting experiments not allowed", all)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	// the options are read only for a role that may restart an experiment
	opts, err := restartRequestOptions(w, r)
	if err != nil {
		return err
	}

	owner := middleware.UserFromContext(r.Context())

	params := startJobParams(opts.Options)
	if params == nil {
		params = map[string]string{}
	}

	addStopParams(params, opts.Force, opts.KeepInjectionSnapshots)

	return startJob(w, r, job.Spec{
		Kind:       job.KindExperimentsRestart,
		Owner:      "",
		Experiment: "",
		Title:      "Restart " + countOf(len(names), "experiment"),
		Params:     params,
		Items:      names,
		BytesTotal: 0,
		Cancelable: false,
		Run: func(ctx context.Context, run *job.Run) error {
			return eachItemAtOnce(ctx, run, names, func(name string) {
				outcome, err := restartExperiment(ctx, name, owner, opts)

				switch {
				case err == nil:
					run.ItemSucceeded(name, newAllRestartResult(outcome))
				case errors.Is(err, experiment.ErrStopNotRunning):
					run.ItemSkipped(name, "the experiment is not running")
				default:
					run.ItemFailed(name, err)
				}
			})
		},
	})
}

// allStartResult is the result of an item of a job of job.KindExperimentsStart, job.KindExperimentsStop or
// job.KindExperimentsRestart: what a start with options, a stop or a restart reports.
type allStartResult struct {
	DryRun   bool     `json:"dryRun,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
	MMScript string   `json:"mmScript,omitempty"`
	// the job that runs the apps of the experiment on their schedule
	PeriodicJob string `json:"periodicJob,omitempty"`
}

// newAllStartResult is the result of a start with opts that outcome reports, or nil when it has nothing to tell.
func newAllStartResult(opts startopts.Options, outcome startOutcome) any {
	result := allStartResult{DryRun: opts.DryRun, Warnings: nil, MMScript: "", PeriodicJob: ""}

	if opts.DryRun || opts.TreatMinimegaErrorsAsWarnings {
		result.Warnings = outcome.warnings
	}

	if opts.DryRun {
		result.MMScript = outcome.mmScript
	}

	if outcome.periodic != nil {
		result.PeriodicJob = outcome.periodic.ID
	}

	if !opts.DryRun && !opts.TreatMinimegaErrorsAsWarnings && result.PeriodicJob == "" {
		return nil
	}

	return result
}

// startOptionsOf are the start options that startJobParams wrote to params, the params of a job.
func startOptionsOf(params map[string]string) startopts.Options {
	var opts startopts.Options

	opts.DryRun = params["dryRun"] != ""
	opts.TreatMinimegaErrorsAsWarnings = params["treatMinimegaErrorsAsWarnings"] != ""

	if periodic, err := strconv.ParseBool(params["honorRunPeriodically"]); err == nil {
		opts.HonorRunPeriodically = &periodic
	}

	// the params hold the numbers that startJobParams formatted, or nothing
	opts.VLANMin, _ = strconv.Atoi(params["vlanMin"])
	opts.VLANMax, _ = strconv.Atoi(params["vlanMax"])

	return opts
}

// stopAuditFields are the audit fields of the stop options that addStopParams put in params.
func stopAuditFields(params map[string]string) []any {
	var fields []any

	if params["force"] != "" {
		fields = append(fields, "phenix.experiment.force", true)
	}

	if params["keepInjectionSnapshots"] != "" {
		fields = append(fields, "phenix.experiment.keep_injection_snapshots", true)
	}

	return fields
}

// addStopParams adds the stop options that are set to params, the params of a job, by their names in the API.
func addStopParams(params map[string]string, force, keep bool) {
	if force {
		params["force"] = strconv.FormatBool(force)
	}

	if keep {
		params["keepInjectionSnapshots"] = strconv.FormatBool(keep)
	}
}

// newAllWarnings is the result of an item whose stop warned of warnings, or nil when it has nothing to tell.
func newAllWarnings(warnings []string) any {
	if len(warnings) == 0 {
		return nil
	}

	return allStartResult{DryRun: false, Warnings: warnings, MMScript: "", PeriodicJob: ""}
}

// newAllRestartResult is the result of an item whose restart reports outcome: its warnings and the job of its
// scheduled runs, or nil when it has nothing to tell.
func newAllRestartResult(outcome startOutcome) any {
	result := allStartResult{DryRun: false, Warnings: outcome.warnings, MMScript: "", PeriodicJob: ""}

	if outcome.periodic != nil {
		result.PeriodicJob = outcome.periodic.ID
	}

	if len(result.Warnings) == 0 && result.PeriodicJob == "" {
		return nil
	}

	return result
}

// startJobParams are the params of a job of job.KindExperimentsStart or job.KindExperimentsRestart: the start
// options that are set, by their JSON names.
func startJobParams(opts startopts.Options) map[string]string {
	params := map[string]string{}

	if opts.DryRun {
		params["dryRun"] = "true"
	}

	if opts.TreatMinimegaErrorsAsWarnings {
		params["treatMinimegaErrorsAsWarnings"] = "true"
	}

	if opts.HonorRunPeriodically != nil {
		params["honorRunPeriodically"] = strconv.FormatBool(*opts.HonorRunPeriodically)
	}

	if opts.VLANMin != 0 {
		params["vlanMin"] = strconv.Itoa(opts.VLANMin)
	}

	if opts.VLANMax != 0 {
		params["vlanMax"] = strconv.Itoa(opts.VLANMax)
	}

	if len(params) == 0 {
		return nil
	}

	return params
}

// triggerAllExperiments answers POST /experiments/all/trigger: it runs the
// stage of the apps, one experiment after another in a background job, in
// each experiment that the role may trigger, as phenix experiment trigger
// does for all. The running stage runs only in running experiments. The job
// skips an experiment that does not have an app, or for which the stage does
// not apply to one, and leaves out the experiments the role may not trigger.
// A cancel stops the apps that run, and the job before its next experiment. A
// role that may trigger none of the experiments gets 403.
//
//nolint:funlen // the checks of the request, then the job
func triggerAllExperiments(w http.ResponseWriter, r *http.Request, stageParam string, query url.Values) error {
	var (
		role       = middleware.RoleFromContext(r.Context())
		appsFilter = query.Get("apps")
		triggered  = audit.Fields{
			Experiment: experiment.ReservedName,
			Extra:      []any{"phenix.app.names", appsFilter, "phenix.app.stage", cmp.Or(stageParam, string(app.ActionRunning))},
		}
	)

	if !role.Allowed("experiments/trigger", "create") {
		audit.Denied(r, audit.AppTrigger, "triggering experiment apps not allowed", triggered)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	stage, werr := triggerStage(query)
	if werr != nil {
		return werr
	}

	triggered.Extra = []any{"phenix.app.names", appsFilter, "phenix.app.stage", string(stage)}

	apps, werr := triggerApps(appsFilter)
	if werr != nil {
		return werr
	}

	experiments, err := experiment.List()
	if err != nil {
		audit.Failure(r, audit.AppTrigger, "triggering experiment apps failed", triggered, err)

		return weberror.New(storeStatus(err), "unable to list experiments")
	}

	var (
		targets   = make([]types.Experiment, 0, len(experiments))
		permitted = len(experiments) == 0
	)

	for _, exp := range experiments {
		if !role.Allowed("experiments/trigger", "create", exp.Metadata.Name) {
			continue
		}

		permitted = true

		if stage != app.ActionRunning || exp.Running() {
			targets = append(targets, exp)
		}
	}

	if !permitted {
		audit.Denied(r, audit.AppTrigger, "triggering experiment apps not allowed", triggered)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	// after the permission checks, so a role that may trigger no experiment gets 403
	if query.Has("hosts") {
		return weberror.New(http.StatusBadRequest, "hosts works only with one experiment")
	}

	names := make([]string, 0, len(targets))
	for _, exp := range targets {
		names = append(names, exp.Metadata.Name)
	}

	return startJob(w, r, job.Spec{
		Kind:       job.KindExperimentsTrigger,
		Owner:      "",
		Experiment: "",
		Title:      "Trigger the " + string(stage) + " stage in " + countOf(len(names), "experiment"),
		Params:     map[string]string{"stage": string(stage), "apps": strings.Join(apps, ",")},
		Items:      names,
		BytesTotal: 0,
		Cancelable: true,
		Run: func(ctx context.Context, run *job.Run) error {
			for i := range targets {
				exp := &targets[i]
				name := exp.Metadata.Name

				if err := ctx.Err(); err != nil {
					return fmt.Errorf("triggering experiment apps: %w", err)
				}

				if werr := triggerStageError(exp, stage, apps); werr != nil {
					run.ItemSkipped(name, werr.Message)

					continue
				}

				run.ItemStarted(name)

				if err := runTriggeredApps(ctx, name, stage, apps, query); err != nil {
					run.ItemFailed(name, err)

					continue
				}

				run.ItemSucceeded(name, nil)
			}

			return nil
		},
	})
}

// auditExperimentsJob audits, as the user who started it, what a finished
// job that starts, stops, restarts or triggers all experiments did to each of
// its experiments. A start, a stop or a restart is audited with the options
// of the job, as its single route does.
func auditExperimentsJob(j job.Job) {
	action, done := audit.ExperimentStart, "experiment started"
	extra := startOptionsOf(j.Params).Fields()

	switch j.Kind {
	case job.KindExperimentsStop:
		action, done = audit.ExperimentStop, "experiment stopped"
		extra = stopAuditFields(j.Params)
	case job.KindExperimentsRestart:
		action, done = audit.ExperimentRestart, "experiment restarted"
		extra = append(extra, stopAuditFields(j.Params)...)
	case job.KindExperimentsTrigger:
		action, done = audit.AppTrigger, "experiment apps triggered"
		extra = []any{"phenix.app.names", j.Params["apps"], "phenix.app.stage", j.Params["stage"]}
	}

	for _, item := range j.Items {
		fields := audit.Fields{Experiment: item.Name, Extra: append(slices.Clone(extra), "phenix.job.id", j.ID)}

		switch item.Status {
		case job.ItemSucceeded:
			audit.Background(j.Owner, action, done, audit.OutcomeSuccess, fields)
		case job.ItemFailed:
			audit.BackgroundFailure(j.Owner, action, string(action)+" failed", fields, errors.New(item.Error))
		case job.ItemCanceled:
			audit.BackgroundFailure(j.Owner, action, string(action)+" failed", fields, errors.New("canceled"))
		case job.ItemSkipped, job.ItemPending, job.ItemRunning:
		}
	}
}
