package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"

	"github.com/gorilla/mux"
	"github.com/hashicorp/go-multierror"
	"gopkg.in/yaml.v3"

	"phenix/api/config"
	"phenix/api/experiment"
	"phenix/api/experiment/startopts"
	"phenix/api/workflow"
	"phenix/store"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/types/version"
	v1 "phenix/types/version/v1"
	"phenix/util/common"
	"phenix/util/envsubst"
	"phenix/util/plog"
	"phenix/web/audit"
	"phenix/web/broker"
	bt "phenix/web/broker/brokertypes"
	"phenix/web/cache"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// workflowConfigUpdated is the audit word for a config that a workflow upsert updates.
const workflowConfigUpdated = "updated"

// ApplyWorkflow - POST /workflow/apply/{branch}.
//
// It validates the workflow config, plans what applying it to the branch does
// and prepares the plan, all before anything changes; refuses with 409 when
// the expect query parameter names another action; and carries out the plan
// unless dryRun is true. Either way it responds with the plan as JSON. A dry
// run may name, in repeated pending query parameters, the refs its config dry
// runs returned for configs the client upserts before the real apply. Each
// set query parameter sets a field of the workflow config, as [setFields] does.
func ApplyWorkflow(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "ApplyWorkflow")

	var (
		ctx     = r.Context()
		role, _ = ctx.Value(middleware.ContextKeyRole).(rbac.Role)
		branch  = mux.Vars(r)["branch"]
		applied = audit.Fields{Extra: []any{"phenix.workflow.branch", branch}}
	)

	if !role.Allowed("workflow", "create") {
		user, _ := ctx.Value(middleware.ContextKeyUser).(string)
		audit.Denied(r, audit.WorkflowApply, "applying phenix workflow not allowed", applied)

		err := weberror.NewWebError(
			nil,
			"applying phenix workflow is not allowed for user %s",
			user,
		)

		return err.SetStatus(http.StatusForbidden)
	}

	result, err := applyWorkflow(r, branch)

	applied.DryRun = result.DryRun
	applied.Experiment = result.Plan.Experiment

	if result.Plan.Action != "" {
		applied.Extra = append(applied.Extra, "phenix.workflow.action", string(result.Plan.Action))
	}

	if len(result.Variables) > 0 {
		applied.Extra = append(applied.Extra, "phenix.workflow.variables", strings.Join(result.Variables, ","))
	}

	if err != nil {
		audit.Failure(r, audit.WorkflowApply, "applying phenix workflow failed", applied, err)

		return err
	}

	done := "applied phenix workflow"
	if result.DryRun {
		done = "checked phenix workflow"
	}

	audit.Success(r, audit.WorkflowApply, done, applied)

	// A Result holds only strings, a bool and lists of strings, so marshaling it cannot fail.
	body, _ := json.Marshal(result)

	w.Header().Set("Content-Type", mimeJSON)
	_, _ = w.Write(body)

	return nil
}

// workflowActions are the actions a plan can have, the values of expect.
var workflowActions = []string{ //nolint:gochecknoglobals // constant list
	string(workflow.ActionNone), string(workflow.ActionCreate), string(workflow.ActionCreateAndStart),
	string(workflow.ActionUpdate), string(workflow.ActionUpdateAndStart), string(workflow.ActionRestart),
}

// applyWorkflow plans applying the request's workflow config to branch and,
// unless it is a dry run, carries the plan out. The result holds as much of
// the plan as was made, and whether it is a dry run, also on an error. For a
// request with variables, it also holds the used names and the warnings.
func applyWorkflow(r *http.Request, branch string) (workflow.Result, error) {
	var result workflow.Result

	// known early so that a failed dry run is audited as one
	dryRun, dryRunErr := parseDryRun(r.URL.Query())
	result.DryRun = dryRun && dryRunErr == nil

	doc, src, vars, err := readWorkflowRequest(r, branch)
	if err == nil {
		result, err = applyWorkflowConfig(r, branch, result, doc, src, vars, dryRunErr)
	}

	vars.logWarnings()

	result.Variables = vars.usedNames()
	if texts := vars.warningTexts(); len(texts) > 0 {
		result.Warnings = append(texts, result.Warnings...)
	}

	return result, err
}

// applyWorkflowConfig is [applyWorkflow] once the workflow config doc, parsed
// from src, is read. vars fills in the included topology files.
func applyWorkflowConfig(
	r *http.Request,
	branch string,
	result workflow.Result,
	doc map[string]any,
	src []byte,
	vars *workflowVars,
	dryRunErr error,
) (workflow.Result, error) {
	q := r.URL.Query()
	dryRun := result.DryRun

	// Repeated tag query parameters become the experiment's workflow tags.
	tags := strings.Join(q["tag"], ",")

	spec, err := decodeWorkflowConfig(doc, src)
	if err != nil {
		return result, err
	}

	if dryRunErr != nil {
		return result, dryRunErr
	}

	expect, err := enumQuery(q, "expect", "", workflowActions...)
	if err != nil {
		return result, err
	}

	// A real apply runs after the client's upsert, so it looks every config up.
	pending := q["pending"]
	if len(pending) > 0 && !dryRun {
		return result, weberror.NewWebError(nil, "pending is only allowed with dryRun=true")
	}

	plan, target, err := planWorkflow(spec, branch)
	if err != nil {
		return result, err
	}

	result.Plan = plan

	prep, err := workflow.Prepare(spec, plan, target, vars.includeReader(), pending...)
	if err != nil {
		return result, workflowWebError(err, "unable to prepare phenix workflow config")
	}

	// Prepare read every file of a stored topology it decoded. A plan that
	// changes nothing, or a pending topology, leaves files unread.
	if dryRun && vars.values != nil && prep.Topology == nil {
		if err := workflow.ReadIncludes(spec, target, vars.includeReader(), pending...); err != nil {
			return result, workflowWebError(err, "unable to prepare phenix workflow config")
		}
	}

	if err := workflow.CheckExpected(plan, expect); err != nil {
		return result, workflowWebError(err, "unable to apply phenix workflow config")
	}

	if err := checkWorkflowUpdate(spec, plan.Action, prep, target); err != nil {
		return result, err
	}

	if dryRun {
		result.Warnings = workflowDiskWarnings(r.Context(), spec, plan, prep, target)

		return result, nil
	}

	if err := executeWorkflowPlan(r.Context(), plan, spec, branch, tags, prep, target, vars.includeReader()); err != nil {
		return result, err
	}

	return result, nil
}

// checkWorkflowUpdate refuses an update or updateAndStart of exp to a spec that its Init refuses, before the apply
// changes anything and for a dry run alike. It checks nothing for another action or a pending topology.
func checkWorkflowUpdate(
	spec workflow.Spec, action workflow.Action, prep workflow.Prepared, exp *types.Experiment,
) error {
	if prep.Topology == nil || (action != workflow.ActionUpdate && action != workflow.ActionUpdateAndStart) {
		return nil
	}

	if updated := workflowSpec(spec, prep, exp); updated != nil {
		if err := updated.Init(); err != nil {
			return weberror.NewWebError(err, "unable to update experiment %s", exp.Metadata.Name)
		}
	}

	return nil
}

// workflowStartSpec is the experiment spec, as far as experiment.CheckBeforeStop reads it, that the start after
// applying the workflow uses, before apps run; nil when the action starts nothing or the topology is pending. exp is
// the experiment an update acts on, nil for a create.
func workflowStartSpec(
	spec workflow.Spec, action workflow.Action, prep workflow.Prepared, exp *types.Experiment,
) ifaces.ExperimentSpec {
	switch {
	case prep.Topology == nil:
		return nil
	case action != workflow.ActionCreateAndStart && action != workflow.ActionUpdateAndStart &&
		action != workflow.ActionRestart:
		return nil
	}

	start := workflowSpec(spec, prep, exp)
	if start != nil {
		_ = start.Init() // a topology the start refuses is reported by the start
	}

	return start
}

// workflowSpec is the experiment spec that applying the workflow gives, as far as its Init and
// experiment.CheckBeforeStop read it, before Init and apps run; nil when the topology cannot be copied. exp is the
// experiment an update acts on, nil for a create.
func workflowSpec(spec workflow.Spec, prep workflow.Prepared, exp *types.Experiment) ifaces.ExperimentSpec {
	// a copy, since Init sets the node defaults, such as snapshot: true, which the prepared topology lacks
	var topology v1.TopologySpec
	if raw, err := json.Marshal(prep.Topology); err != nil || json.Unmarshal(raw, &topology) != nil {
		return nil
	}

	var md store.ConfigMetadata

	md.Name = spec.ExperimentName()

	start := types.NewExperiment(md)
	start.Spec.SetTopology(&topology)
	start.Spec.SetScenario(prep.Scenario)
	start.Spec.SetSchedule(spec.Schedules)
	start.Spec.VLANs().SetAliases(maps.Clone(spec.VLANMappings())) // Init adds the aliases of the topology
	start.Spec.SetDeployMode(string(spec.ExperimentDeployMode()))
	start.Spec.SetDefaultBridge(spec.DefaultBridgeName()) // for each interface without a bridge

	if exp != nil {
		start.Spec.SetBaseDir(exp.Spec.BaseDir())
		start.Spec.SetSchedule(prep.Schedules)
		start.Spec.VLANs().SetAliases(prep.Aliases)

		if prep.ScenarioName == "" {
			start.Spec.SetScenario(exp.Spec.Scenario())
		}
	}

	return start.Spec
}

// workflowDiskWarnings are the problems that the checks of the schedules, the values of the minimega script and the
// disks would find for the start that carrying out plan makes, each one that would refuse the start saying so.
func workflowDiskWarnings(
	ctx context.Context, spec workflow.Spec, plan workflow.Plan, prep workflow.Prepared, exp *types.Experiment,
) []string {
	start := workflowStartSpec(spec, plan.Action, prep, exp)
	if start == nil {
		return nil
	}

	warnings, err := experiment.CheckDisks(ctx, start)

	var (
		out    []string
		broken *experiment.BrokenDisksError
	)

	for _, refused := range experiment.CheckScript(start) {
		problems := []error{refused}

		var values *multierror.Error
		if errors.As(refused, &values) {
			problems = values.Errors
		}

		for _, p := range problems {
			out = append(out, workflow.StartFailPrefix+p.Error())
		}
	}

	if errors.As(err, &broken) {
		for _, p := range broken.Problems {
			out = append(out, workflow.StartFailPrefix+p.String())
		}
	}

	for _, w := range warnings {
		out = append(out, w.Error())
	}

	return out
}

// readWorkflowRequest reads the workflow config of an apply request: a plain
// JSON or YAML body as [readWorkflowConfig] reads it, or a multipart request
// whose variables it fills in first and whose sets it then applies. It also returns the text that explains
// schema errors and the variables of the request, never nil.
func readWorkflowRequest(r *http.Request, branch string) (map[string]any, []byte, *workflowVars, error) {
	if !isMultipartRequest(r.Header.Get("Content-Type")) {
		doc, src, err := readWorkflowConfig(r, branch)

		return doc, src, newWorkflowVars(branch, nil), err
	}

	req, err := readMultipartConfig(r)
	if err != nil {
		return nil, nil, newWorkflowVars(branch, nil), err
	}

	vars := newWorkflowVars(branch, req.vars)

	src, err := vars.fill(req.text, workflowConfigFile, nil)
	if err != nil {
		return nil, nil, vars, fillError(err, workflowConfigFile)
	}

	doc, err := parseWorkflowConfig(src, req.contentType, branch)
	if err != nil {
		return nil, nil, vars, err
	}

	if err := setWorkflowFields(req.sets, doc); err != nil {
		return nil, nil, vars, err
	}

	return doc, src, vars, nil
}

// readWorkflowConfig returns the request body parsed with its ${BRANCH_NAME}
// references expanded, and the body itself, which explains schema errors. It
// parses into a map rather than a store config so the schema sees every
// top-level key the body has.
func readWorkflowConfig(r *http.Request, branch string) (map[string]any, []byte, error) {
	var (
		typ = r.Header.Get("Content-Type")
		src []byte
		err error
	)

	switch typ {
	case mimeJSON: // default to JSON if not set
		src, err = io.ReadAll(r.Body)
		if err != nil {
			err := weberror.NewWebError(err, "unable to read request data")

			return nil, nil, err.SetStatus(http.StatusInternalServerError)
		}
	case mimeYAML:
		src, err = io.ReadAll(r.Body)
		if err != nil {
			err := weberror.NewWebError(err, "unable to parse request")

			return nil, nil, err.SetStatus(http.StatusInternalServerError)
		}
	default:
		return nil, nil, weberror.NewWebError(
			nil,
			"must use application/json or application/x-yaml when providing phenix workflow config",
		)
	}

	doc, err := parseWorkflowConfig(src, typ, branch)
	if err != nil {
		return nil, nil, err
	}

	return doc, src, nil
}

// parseWorkflowConfig parses src, a workflow config of the Content-Type typ,
// with its ${BRANCH_NAME} references expanded to branch.
func parseWorkflowConfig(src []byte, typ, branch string) (map[string]any, error) {
	var (
		doc map[string]any
		err error
	)

	// Only ${BRANCH_NAME} expands, to the branch, as in the configs.
	lookup := envsubst.Fixed(branch)

	if typ == mimeJSON {
		err = json.Unmarshal(store.ExpandBranchName(src, lookup), &doc)
	} else {
		err = yaml.Unmarshal(store.ExpandBranchName(src, lookup), &doc)
	}

	if err != nil {
		cause := fmt.Errorf("%w: %w", store.ErrInvalidFormat, err)

		return nil, weberror.NewWebError(cause, "unable to parse phenix workflow config")
	}

	return doc, nil
}

// decodeWorkflowConfig checks doc against the Workflow schema, then decodes
// and validates its spec. src, the body doc was parsed from, explains schema
// errors.
func decodeWorkflowConfig(doc map[string]any, src []byte) (workflow.Spec, error) {
	if err := workflow.ValidateDocument(doc); err != nil {
		if errors.Is(err, types.ErrValidationFailed) {
			return workflow.Spec{}, validationWebError(src, err)
		}

		err := weberror.NewWebError(err, "unable to validate phenix workflow config")

		return workflow.Spec{}, err.SetStatus(http.StatusInternalServerError)
	}

	// The schema requires spec, as a mapping.
	raw, _ := doc["spec"].(map[string]any)

	spec, err := workflow.Decode(raw)
	if err != nil {
		return workflow.Spec{}, weberror.NewWebError(err, "unable to parse phenix workflow config")
	}

	if err := spec.Validate(); err != nil {
		return workflow.Spec{}, weberror.NewWebError(err, "invalid phenix workflow config")
	}

	return spec, nil
}

// planWorkflow plans applying spec to branch from the stored experiments and
// checks the plan's default bridge against them. It also returns the
// experiment mapped to branch, or nil when none is.
func planWorkflow(spec workflow.Spec, branch string) (workflow.Plan, *types.Experiment, error) {
	experiments, err := experiment.List()
	if err != nil {
		err := weberror.NewWebError(err, "unable to get list of experiments")

		return workflow.Plan{}, nil, err.SetStatus(http.StatusInternalServerError)
	}

	existing := make([]string, 0, len(experiments))
	for _, exp := range experiments {
		existing = append(existing, exp.Metadata.Name)
	}

	mapped := workflow.Mapped(experiments, branch)

	plan, err := workflow.NewPlan(spec, branch, mapped, existing)
	if err != nil {
		return workflow.Plan{}, nil, workflowWebError(err, "unable to apply phenix workflow config")
	}

	if err := workflow.CheckBridge(spec, plan, experiments, common.BridgeMode); err != nil {
		return workflow.Plan{}, nil, workflowWebError(err, "unable to prepare phenix workflow config")
	}

	var target *types.Experiment
	if len(mapped) == 1 {
		target = &mapped[0]
	}

	return plan, target, nil
}

// workflowWebError wraps a workflow API error in a web error: 409 for a
// conflict or a changed plan, 400 for an invalid config or an unresolved
// reference, and 500 for anything else.
func workflowWebError(err error, message string) *weberror.WebError {
	status := http.StatusInternalServerError

	switch {
	case errors.Is(err, workflow.ErrConflict), errors.Is(err, workflow.ErrPlanChanged):
		status = http.StatusConflict
	case errors.Is(err, workflow.ErrInvalidSpec), errors.Is(err, workflow.ErrUnresolved):
		status = http.StatusBadRequest
	}

	return weberror.NewWebError(err, "%s", message).SetStatus(status)
}

// executeWorkflowPlan carries out plan with what prep resolved. exp is the
// experiment mapped to branch, which the update actions act on. A create
// reads the included topology files again with read.
func executeWorkflowPlan(
	ctx context.Context,
	plan workflow.Plan,
	spec workflow.Spec,
	branch, tags string,
	prep workflow.Prepared,
	exp *types.Experiment,
	read types.IncludeReader,
) error {
	switch plan.Action {
	case workflow.ActionNone:
		// Nothing to carry out; the response gives the reason.
	case workflow.ActionCreate, workflow.ActionCreateAndStart:
		return createFromWorkflow(
			spec, branch, tags, prep, plan.Action == workflow.ActionCreateAndStart, middleware.UserFromContext(ctx), read,
		)
	case workflow.ActionUpdate, workflow.ActionUpdateAndStart, workflow.ActionRestart:
		return updateFromWorkflow(ctx, exp, spec, tags, prep, plan.Action)
	}

	return nil
}

// createFromWorkflow creates the experiment auto.create names from what prep
// resolved, maps it to branch, tags it and starts it when start is true. read
// fills in the topology files that the topology includes.
func createFromWorkflow(
	spec workflow.Spec,
	branch, tags string,
	prep workflow.Prepared,
	start bool,
	owner string,
	read types.IncludeReader,
) error {
	expName := spec.ExperimentName()

	err := cache.LockExperimentForCreation(expName)
	if err != nil {
		err := weberror.NewWebError(err, "unable to create new experiment")

		return err.SetStatus(http.StatusInternalServerError)
	}

	defer cache.UnlockExperiment(expName)

	annotations := map[string]string{workflow.BranchAnnotation: branch}

	if tags != "" {
		annotations[workflow.TagsAnnotation] = tags
	}

	opts := []experiment.CreateOption{
		experiment.CreateWithName(expName),
		experiment.CreateWithAnnotations(annotations),
		experiment.CreateWithTopology(prep.TopologyName),
		experiment.CreateWithScenario(prep.ScenarioName),
		experiment.CreateWithVLANAliases(spec.VLANMappings()),
		experiment.CreateWithSchedules(spec.Schedules),
		experiment.CreateWithVLANMin(spec.VLANMin()),
		experiment.CreateWithVLANMax(spec.VLANMax()),
		experiment.CreateWithDeployMode(spec.ExperimentDeployMode()),
		experiment.CreateWithDefaultBridge(spec.DefaultBridgeName()),
		experiment.CreateWithGREMesh(spec.UseGREMesh),
		experiment.CreateWithBaseDirInside(experiment.BaseDirRoot()),
		experiment.CreateWithIncludes(read),
	}

	err = experiment.Create(context.Background(), opts...)
	if err != nil {
		err := weberror.NewWebError(err, "unable to create new experiment")

		return err.SetStatus(http.StatusInternalServerError)
	}

	if start {
		cache.UnlockExperiment(expName)

		if _, err := startExperiment(expName, owner, startopts.Options{}); err != nil { //nolint:exhaustruct // the default start
			return err
		}
	}

	return nil
}

// updateFromWorkflow applies the workflow to exp using only what prep
// resolved, so nothing is looked up after a running experiment is stopped. A
// restart checks the values and the disks of the start it makes (see
// experiment.CheckBeforeStop) and stops the experiment first; a restart
// or an updateAndStart starts it afterward. The caller checks the spec of an
// update or updateAndStart (see checkWorkflowUpdate).
func updateFromWorkflow(
	ctx context.Context,
	exp *types.Experiment,
	spec workflow.Spec,
	tags string,
	prep workflow.Prepared,
	action workflow.Action,
) error {
	expName := exp.Metadata.Name

	if action == workflow.ActionRestart {
		if start := workflowStartSpec(spec, action, prep, exp); start != nil {
			warnings, err := experiment.CheckBeforeStop(ctx, start)
			for _, w := range warnings {
				plog.Warn(plog.TypeSystem, w.Error(), "exp", expName)
			}

			if err != nil {
				return startWebError(err, "unable to restart experiment %s, which is still running", expName)
			}
		}

		var err error

		if _, err = stopExperiment(expName, false, false); err != nil {
			return err
		}

		// Need to get the experiment again after it's stopped so the spec and
		// status we're working with are accurate (e.g., so when we update the store
		// later we don't write the old status).
		exp, err = experiment.Get(expName)
		if err != nil {
			err := weberror.NewWebError(err, "unable to update experiment %s", expName)

			return err.SetStatus(http.StatusInternalServerError)
		}
	}

	if err := cache.LockExperimentForUpdate(expName); err != nil {
		err := weberror.NewWebError(err, "unable to update experiment %s", expName)

		return err.SetStatus(http.StatusConflict)
	}

	defer cache.UnlockExperiment(expName)

	exp.Spec.SetTopology(prep.Topology)
	exp.Metadata.Annotations["topology"] = prep.TopologyName

	if prep.ScenarioName != "" {
		exp.Spec.SetScenario(prep.Scenario)
		exp.Metadata.Annotations["scenario"] = prep.ScenarioName
	}

	// default is to not override existing tags if no new tags are passed
	// TODO: perhaps sorting tags and only updating those that are passed
	// while leaving old tags that have not been overridden
	if tags != "" {
		exp.Metadata.Annotations[workflow.TagsAnnotation] = tags
	}

	exp.Spec.VLANs().SetAliases(prep.Aliases)
	exp.Spec.SetDefaultBridge(spec.DefaultBridgeName())
	exp.Spec.SetSchedule(prep.Schedules)
	exp.Spec.SetDeployMode(string(spec.ExperimentDeployMode()))
	_ = exp.Spec.SetVLANRange(spec.VLANMin(), spec.VLANMax(), true)
	exp.Spec.SetUseGREMesh(spec.UseGREMesh)

	if err := experiment.SaveStopped(exp); err != nil {
		status := http.StatusInternalServerError
		if experimentBusy(err) || errors.Is(err, store.ErrConflict) {
			status = http.StatusConflict
		}

		return weberror.NewWebError(err, "unable to write updated experiment %s", expName).SetStatus(status)
	}

	if err := experiment.Reconfigure(context.Background(), expName); err != nil {
		return reconfigureWebError(err, expName)
	}

	if action == workflow.ActionRestart || action == workflow.ActionUpdateAndStart {
		cache.UnlockExperiment(expName)

		owner := middleware.UserFromContext(ctx)

		if _, err := startExperiment(expName, owner, startopts.Options{}); err != nil { //nolint:exhaustruct // the default start
			return err
		}
	}

	return nil
}

// WorkflowUpsertConfig - POST /workflow/configs/{branch}.
//
// It creates or updates a config, with ${BRANCH_NAME} in the body expanded to
// the branch and the fields of the set query parameters set. With dryRun=true
// it runs every check but stores nothing, runs no config hook and responds
// 200 with what the upsert would do.
//
//nolint:funlen // handler
func WorkflowUpsertConfig(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "WorkflowUpsertConfig")

	var (
		ctx     = r.Context()
		role, _ = ctx.Value(middleware.ContextKeyRole).(rbac.Role)
		vars    = mux.Vars(r)
		scope   = vars["branch"]
	)

	// A parse error quotes the text it failed on, so a caller who may not
	// write configs is refused before the body is even read.
	if !role.Allowed("configs", "create") && !role.Allowed("configs", "update") {
		user, _ := ctx.Value(middleware.ContextKeyUser).(string)
		audit.Denied(r, audit.ConfigCreate, "creating or updating config not allowed",
			audit.Fields{Extra: []any{"phenix.workflow.branch", scope}})

		err := weberror.NewWebError(
			nil,
			"creating or updating configs not allowed for %s",
			user,
		)

		return err.SetStatus(http.StatusForbidden)
	}

	dryRun, err := parseDryRun(r.URL.Query())
	if err != nil {
		return err
	}

	var (
		typ    = r.Header.Get("Content-Type")
		format string
		parse  func([]byte) (*store.Config, error)
		src    []byte
		sets   []string
		filled = newWorkflowVars(scope, nil)
	)

	// The variables are filled in before the kind and name are read.
	if isMultipartRequest(typ) {
		if typ, src, filled, sets, err = readConfigRequest(r, scope); err != nil {
			return err
		}
	}

	switch typ {
	case mimeJSON:
		format, parse = "JSON", store.DecodeConfigJSON
	case mimeYAML:
		format, parse = "YAML", store.DecodeConfigYAML
	default:
		return weberror.NewWebError(
			nil,
			"must use application/json or application/x-yaml when providing topology/scenario config",
		)
	}

	if src == nil {
		if src, err = io.ReadAll(r.Body); err != nil {
			err := weberror.NewWebError(err, "unable to read request data")

			return err.SetStatus(http.StatusInternalServerError)
		}
	}

	// The checks for the named config run before the body is parsed, so only
	// a caller who may write this config sees a parse error.
	name, err := configName(src, typ, scope)
	if err != nil {
		filled.logWarnings()

		return weberror.NewWebError(err, "unable to parse %s config", format)
	}

	filled.nameConfig(name)
	filled.logWarnings()

	extra := filled.auditVariables([]any{"phenix.workflow.branch", scope})

	exists, err := authorizeConfigWrite(r, role, name, extra)
	if err != nil {
		return err
	}

	var (
		action, verb, done = audit.ConfigCreate, "creating", "created"
		upserted           = audit.Fields{Config: name, DryRun: dryRun, Extra: extra}
	)

	if exists {
		action, verb, done = audit.ConfigUpdate, "updating", workflowConfigUpdated
	}

	if dryRun {
		done = "checked"
	}

	cfg, err := upsertWorkflowConfig(src, configUpsert{
		name: name, scope: scope, format: format, parse: parse, sets: sets, exists: exists, dryRun: dryRun,
	})
	if err != nil {
		audit.Failure(r, action, verb+" config from workflow failed", upserted, err)

		return err
	}

	audit.Success(r, action, done+" config from workflow", upserted)

	if dryRun {
		writeConfigDryRun(w, exists, cfg, filled)

		return nil
	}

	w.Header().Set("Location", apiLocation(strings.ToLower("configs/"+name)))
	w.WriteHeader(http.StatusCreated)

	cfg.Spec = nil
	cfg.Status = nil

	body, err := json.Marshal(cfg)
	if err != nil {
		plog.Error(plog.TypeSystem, "marshaling config", "config", cfg.FullName(), "err", err)

		return nil
	}

	broker.Broadcast(
		bt.NewRequestPolicy("configs", "list", cfg.FullName()),
		bt.NewResource("config", cfg.FullName(), "create"),
		body,
	)

	return nil
}

// configUpsert is what WorkflowUpsertConfig upserts: the config name, as
// Kind/name, its branch, the body's format and parser, the fields to set,
// whether it is stored already, and whether to only check it.
type configUpsert struct {
	name, scope, format string
	parse               func([]byte) (*store.Config, error)
	sets                []string
	exists, dryRun      bool
}

// configStoreError is the error of a config create or update that failed with err: 500 when the store failed, and
// 400 when a check or a config hook refused the config.
func configStoreError(err error, format string, args ...any) *weberror.WebError {
	werr := weberror.NewWebError(err, format, args...)
	if errors.Is(err, config.ErrStoreFailed) {
		return werr.SetStatus(http.StatusInternalServerError)
	}

	return werr
}

// upsertWorkflowConfig parses the config body src, with ${BRANCH_NAME}
// expanded to u.scope, and creates or updates it, or with u.dryRun only checks
// it; it returns the config as stored or checked.
func upsertWorkflowConfig(src []byte, u configUpsert) (*store.Config, error) {
	cfg, err := u.parse(store.ExpandBranchName(src, envsubst.Fixed(u.scope)))
	if err != nil {
		return nil, weberror.NewWebError(err, "unable to parse %s config", u.format)
	}

	// The permission checks above were for the name before expansion.
	if fmt.Sprintf("%s/%s", cfg.Kind, cfg.Metadata.Name) != u.name {
		return nil, weberror.NewWebError(nil, "a config's kind and name can use only the ${BRANCH_NAME} placeholder")
	}

	if err := setFields(u.sets, cfg); err != nil {
		return nil, err
	}

	name := u.name

	if u.exists {
		if err := keepUserSecrets(name, cfg); err != nil {
			return nil, weberror.NewWebError(err, "unable to read config %s", name).
				SetStatus(http.StatusInternalServerError)
		}

		err = updateOrValidate(name, cfg, u.dryRun)
		if err != nil {
			if errors.Is(err, store.ErrNotExist) {
				return nil, weberror.NewWebError(err, "config to update (%s) does not exist", name).
					SetStatus(http.StatusNotFound)
			}

			if errors.Is(err, store.ErrConflict) {
				return nil, conflictWebError(err, name)
			}

			if errors.Is(err, types.ErrValidationFailed) {
				return nil, validationWebError(src, err)
			}

			if errors.Is(err, store.ErrInvalidFormat) {
				cause := errors.Unwrap(err)

				return nil, weberror.NewWebError(cause, "invalid formatting").
					WithMetadata("validation", cause.Error(), true)
			}

			if werr := baseDirWebError(err); werr != nil {
				return nil, werr
			}

			if experimentBusy(err) {
				return nil, weberror.NewWebError(err, "unable to update config %s", name).
					SetStatus(http.StatusConflict)
			}

			return nil, configStoreError(err, "unable to update config %s", name)
		}

		return cfg, nil
	}

	cfg, err = createOrValidate(cfg, u.dryRun)
	if err != nil {
		if errors.Is(err, store.ErrExist) {
			return nil, weberror.NewWebError(err, "config to create (%s) already exists", name).
				SetStatus(http.StatusConflict)
		}

		if errors.Is(err, types.ErrValidationFailed) {
			return nil, validationWebError(src, err)
		}

		if errors.Is(err, store.ErrInvalidFormat) {
			cause := errors.Unwrap(err)

			return nil, weberror.NewWebError(cause, "invalid formatting").
				WithMetadata("validation", cause.Error(), true)
		}

		if errors.Is(err, version.ErrInvalidKind) {
			return nil, weberror.NewWebError(err, "unknown config kind provided")
		}

		if werr := baseDirWebError(err); werr != nil {
			return nil, werr
		}

		return nil, configStoreError(err, "unable to create new config %s", name)
	}

	return cfg, nil
}
