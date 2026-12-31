package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/gorilla/mux"

	"phenix/api/experiment"
	"phenix/api/job"
	"phenix/api/vm"
	"phenix/util/common"
	"phenix/util/mm"
	"phenix/util/plog"
	"phenix/web/audit"
	"phenix/web/broker"
	bt "phenix/web/broker/brokertypes"
	"phenix/web/cache"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/util"
	"phenix/web/weberror"
)

const (
	// maxBulkVMs is the most VMs one bulk action may name.
	maxBulkVMs = 1000
	// bulkVMWorkers is how many VMs a bulk action acts on at once.
	bulkVMWorkers = 4
	// vmActionCanceled withdraws the before broadcast of an action that gave
	// up without touching the VM.
	vmActionCanceled = "canceled"
)

// vmAction is one of the actions on a VM, as its single-VM handler and, for
// those in vmActions, the bulk action job take it.
type vmAction struct {
	// whether the role may take the action on the VM <exp>/<vm>
	allowed func(role rbac.Role, fullName string) bool
	// the RBAC resource and verb of the action's broadcasts
	resource, verb string
	// the action audited, and what is logged when the role may not
	audit  audit.Action
	denied string

	// the lock taken while the action runs, if any, and the status the lock
	// error log names
	lock       func(exp, name string) error
	lockStatus string

	// the experiment/vm broadcasts sent before acting, when acting fails, and
	// with the VM after acting; "" sends none
	before, failed, after string

	// does the action, giving up minimega commands not yet sent once ctx is
	// done (see mm.Context)
	do func(ctx context.Context, exp, name string) error
	// reads the parameters of a bulk request, for an action that takes some
	params func(req vmActionsRequest) (vmActionParams, error)
	// does an action that takes parameters, in place of do, and returns the
	// JSON that it answers with, nil for none
	doWith func(req vmRequest) ([]byte, error)
	// the single-VM route answers 201, not 200, with the JSON
	created bool

	// the action ends with the VM (else with no body): its screenshot is
	// taken at this size ("" for none), and it is reported stopped when
	// stopped is set
	withVM     bool
	screenshot string
	stopped    bool

	// what is logged once done
	done string
	// the title of a bulk action job, before its VM count
	title string
}

// run does the action for req, and returns the JSON of an action that takes parameters.
func (a *vmAction) run(req vmRequest) ([]byte, error) {
	if a.doWith != nil {
		return a.doWith(req)
	}

	return nil, a.do(req.ctx, req.exp, req.name)
}

// vmActionParams are the parameters of the VM actions that take some: the types of recordings to act on, and the file
// that a replay plays.
type vmActionParams struct {
	types []string
	path  string
	// the most MiB of a screen recording, 0 for no limit
	maxSizeMiB int64
}

// auditFields name the VM name of the experiment exp and the parameters in an audit event. A bulk request has an event
// for each VM, so the path is cut.
func (p vmActionParams) auditFields(exp, name string) audit.Fields {
	f := audit.Fields{Experiment: exp, VM: name, File: audit.Bounded(p.path)}
	if len(p.types) > 0 {
		f.Extra = []any{"phenix.recording.types", p.types}
	}

	return f
}

// job are the parameters of a bulk action job: action, and types (comma-separated) or path when set.
func (p vmActionParams) job(action string) map[string]string {
	params := map[string]string{"action": action}

	if len(p.types) > 0 {
		params["types"] = strings.Join(p.types, ",")
	}

	if p.path != "" {
		params["path"] = p.path
	}

	return params
}

// vmBroadcast sends a VM action's broadcasts; tests record them.
//
//nolint:gochecknoglobals // replaced by tests
var vmBroadcast = broker.Broadcast

// vmActions are the VM power, recording and replay actions, by the name the
// bulk action takes.
//
//nolint:gochecknoglobals // the action table; tests replace its functions
var vmActions = map[string]*vmAction{
	"start": {
		allowed:    func(role rbac.Role, n string) bool { return role.Allowed("vms/start", "update", n) },
		resource:   "vms/start",
		verb:       "update",
		audit:      audit.VMStart,
		denied:     "starting vm not allowed",
		lock:       cache.LockVMForStarting,
		lockStatus: "starting",
		before:     "starting",
		failed:     "errorStarting",
		after:      "start",
		do:         startVM,
		withVM:     true,
		screenshot: defaultScreenshotSize,
		done:       "vm started",
		title:      "Start",
	},
	"pause": {
		allowed:    func(role rbac.Role, n string) bool { return role.Allowed("vms/stop", "update", n) },
		resource:   "vms/stop",
		verb:       "update",
		audit:      audit.VMStop,
		denied:     "stopping vm not allowed",
		lock:       cache.LockVMForStopping,
		lockStatus: "stopping",
		before:     "stopping",
		failed:     "errorStopping",
		after:      "stop",
		do:         vm.Pause,
		withVM:     true,
		done:       "vm stopped",
		title:      "Pause",
	},
	"restart": {
		allowed:    func(role rbac.Role, n string) bool { return role.Allowed("vms/restart", "update", n) },
		resource:   "vms/restart",
		verb:       "update",
		audit:      audit.VMRestart,
		denied:     "restarting vm not allowed",
		lock:       cache.LockVMForStarting,
		lockStatus: "starting",
		before:     "restarting",
		after:      "update",
		do:         vm.Restart,
		withVM:     true,
		screenshot: defaultScreenshotSize,
		done:       "vm restarted",
		title:      "Restart",
	},
	"shutdown": {
		allowed:    func(role rbac.Role, n string) bool { return role.Allowed("vms/shutdown", "update", n) },
		resource:   "vms/shutdown",
		verb:       "update",
		audit:      audit.VMShutdown,
		denied:     "shutting down vm not allowed",
		lock:       cache.LockVMForStopping,
		lockStatus: "stopping",
		after:      "shutdown",
		do:         vm.Shutdown,
		withVM:     true,
		stopped:    true,
		done:       "vm shutdown",
		title:      "Shut down",
	},
	"resetDisk": {
		allowed:    func(role rbac.Role, n string) bool { return role.Allowed("vms/reset", "update", n) },
		resource:   "vms/reset",
		verb:       "update",
		audit:      audit.VMResetDisk,
		denied:     "resetting vm not allowed",
		lock:       cache.LockVMForStopping,
		lockStatus: "stopping",
		after:      "reset",
		do:         vm.ResetDiskState,
		withVM:     true,
		done:       "vm reset",
		title:      "Reset the disk of",
	},
	"kill": {
		allowed:  func(role rbac.Role, n string) bool { return role.Allowed("vms", "delete", n) },
		resource: "vms",
		verb:     "delete",
		audit:    audit.VMKill,
		denied:   "deleting vm not allowed",
		after:    "delete",
		do:       vm.Kill,
		done:     "vm deleted",
		title:    "Kill",
	},
	"record": {
		allowed:  func(role rbac.Role, n string) bool { return role.Allowed("vms/recordings", "create", n) },
		resource: "vms/recordings",
		verb:     "create",
		audit:    audit.RecordingStart,
		denied:   "recording vm not allowed",
		params:   bulkRecordingParams,
		doWith:   startRecording,
		created:  true,
		done:     "vm recording started",
		title:    "Record",
	},
	"pauseRecording": {
		allowed:  func(role rbac.Role, n string) bool { return role.Allowed("vms/recordings", "update", n) },
		resource: "vms/recordings",
		verb:     "update",
		audit:    audit.RecordingPause,
		denied:   "pausing vm recording not allowed",
		params:   bulkRecordingParams,
		doWith:   changeRecording("pause", vm.PauseRecording),
		done:     "vm recording paused",
		title:    "Pause the recordings of",
	},
	"resumeRecording": {
		allowed:  func(role rbac.Role, n string) bool { return role.Allowed("vms/recordings", "update", n) },
		resource: "vms/recordings",
		verb:     "update",
		audit:    audit.RecordingResume,
		denied:   "resuming vm recording not allowed",
		params:   bulkRecordingParams,
		doWith:   changeRecording("resume", vm.ResumeRecording),
		done:     "vm recording resumed",
		title:    "Resume the recordings of",
	},
	"stopRecording": {
		allowed:  func(role rbac.Role, n string) bool { return role.Allowed("vms/recordings", "delete", n) },
		resource: "vms/recordings",
		verb:     "delete",
		audit:    audit.RecordingStop,
		denied:   "stopping vm recording not allowed",
		params:   bulkRecordingParams,
		doWith:   changeRecording("stop", vm.StopRecording),
		done:     "vm recording stopped",
		title:    "Stop the recordings of",
	},
	"replay": {
		allowed: func(role rbac.Role, n string) bool {
			exp, _, _ := strings.Cut(n, "/")

			return role.Allowed("vms/playback", "create", n) && role.Allowed("experiments/files", "get", exp)
		},
		resource: "vms/playback",
		verb:     "create",
		audit:    audit.ReplayStart,
		denied:   "replaying on vm not allowed",
		params:   func(req vmActionsRequest) (vmActionParams, error) { return replayParams(req.Path) },
		doWith: changePlayback("start", func(req vmRequest) (bool, error) {
			return true, vm.StartPlayback(req.ctx, req.exp, req.name, req.params.path)
		}),
		done:  "vm replay started",
		title: "Replay on",
	},
}

// vmReplayActions are the changes of a replay that runs. Only the single-VM
// routes take them.
//
//nolint:gochecknoglobals // the action table
var vmReplayActions = map[string]*vmAction{
	"pause": {
		allowed:  func(role rbac.Role, n string) bool { return role.Allowed("vms/playback", "update", n) },
		resource: "vms/playback",
		verb:     "update",
		audit:    audit.ReplayPause,
		denied:   "pausing vm replay not allowed",
		doWith: changePlayback("pause", func(req vmRequest) (bool, error) {
			return vm.PausePlayback(req.ctx, req.exp, req.name)
		}),
		done:  "vm replay paused",
		title: "Pause the replay on",
	},
	"resume": {
		allowed:  func(role rbac.Role, n string) bool { return role.Allowed("vms/playback", "update", n) },
		resource: "vms/playback",
		verb:     "update",
		audit:    audit.ReplayResume,
		denied:   "resuming vm replay not allowed",
		doWith: changePlayback("resume", func(req vmRequest) (bool, error) {
			return vm.ResumePlayback(req.ctx, req.exp, req.name)
		}),
		done:  "vm replay resumed",
		title: "Resume the replay on",
	},
	"stop": {
		allowed:  func(role rbac.Role, n string) bool { return role.Allowed("vms/playback", "delete", n) },
		resource: "vms/playback",
		verb:     "delete",
		audit:    audit.ReplayStop,
		denied:   "stopping vm replay not allowed",
		doWith: changePlayback("stop", func(req vmRequest) (bool, error) {
			return true, vm.StopPlayback(req.ctx, req.exp, req.name)
		}),
		done:  "vm replay stopped",
		title: "Stop the replay on",
	},
}

// startVM starts the VM in minimega, as vm.Resume does. A VM that minimega did
// not launch because the topology sets it to not boot fails with 409.
func startVM(ctx context.Context, exp, name string) error {
	err := vm.Resume(ctx, exp, name)
	if errors.Is(err, vm.ErrNotLaunched) {
		return &vmActionError{status: http.StatusConflict, err: err}
	}

	return err //nolint:wrapcheck // the error of vm.Resume as it is
}

// vmActionError is why a VM action failed, with the HTTP status its
// single-VM handler answers.
type vmActionError struct {
	status int
	err    error
}

func (e *vmActionError) Error() string {
	return e.err.Error()
}

func (e *vmActionError) Unwrap() error {
	return e.err
}

// vmRequest is a VM action asked for by user with role, by the single-VM
// request r, or from a bulk action job when jobID is not "". Its minimega
// commands not yet sent give up once ctx, the request's or the job's, is done
// (see mm.Context).
type vmRequest struct {
	ctx   context.Context //nolint:containedctx // the request's or the job's, for the action's minimega commands
	r     *http.Request
	role  rbac.Role
	user  string
	exp   string
	name  string
	jobID string
	// what an action that takes parameters acts on
	params vmActionParams
}

// logArgs are the fields of the request's log lines.
func (req vmRequest) logArgs() []any {
	args := []any{"user", req.user, "exp", req.exp, "vm", req.name}
	if req.jobID != "" {
		args = append(args, "job", req.jobID)
	}

	return args
}

// runVMAction takes the action on the VM with its single-VM handler's RBAC check, lock, broadcasts and logs, returning
// the VM as JSON when the action ends with one. It fails with 403 (job.ErrForbidden) for a role that may not act, 404
// for a VM or experiment that does not exist, 409 for an experiment that does not run or a locked VM, and the status
// of a *vmActionError that the action gives; a job's VMs are audited when it finishes (see auditVMActionJob).
//
//nolint:funlen // the action's steps in order
func runVMAction(req vmRequest, a *vmAction) ([]byte, error) {
	var (
		fullName = req.exp + "/" + req.name
		acted    = req.params.auditFields(req.exp, req.name)
	)

	if !a.allowed(req.role, fullName) {
		if req.r != nil {
			audit.Denied(req.r, a.audit, a.denied, acted)
		}

		return nil, &vmActionError{status: http.StatusForbidden, err: job.ErrForbidden}
	}

	// failed audits a single-VM request's failure
	failed := func(err error) {
		if req.r != nil {
			audit.Failure(req.r, a.audit, string(a.audit)+" failed", acted, err)
		}
	}

	if _, err := vmTarget(req.exp, req.name, true); err != nil {
		failed(err)

		status := http.StatusInternalServerError

		var werr *weberror.WebError
		if errors.As(err, &werr) {
			status = werr.Status
		}

		return nil, &vmActionError{status: status, err: err}
	}

	if a.lock != nil {
		if err := a.lock(req.exp, req.name); err != nil {
			plog.Error(
				plog.TypeSystem, "locking VM", "exp", req.exp, "vm", req.name, "action", a.lockStatus, "err", err,
			)
			failed(err)

			return nil, &vmActionError{status: http.StatusConflict, err: err}
		}

		defer cache.UnlockVM(req.exp, req.name)
	}

	policy := bt.NewRequestPolicy(a.resource, a.verb, fullName)

	broadcast := func(action string, body []byte) {
		if action != "" {
			vmBroadcast(policy, bt.NewResource("experiment/vm", fullName, action), body)
		}
	}

	// fail sends the failure broadcast, if the action has one
	fail := func(status int, err error) error {
		broadcast(a.failed, nil)

		return &vmActionError{status: status, err: err}
	}

	// nothing is broadcast for an action whose request or job has ended
	if err := req.ctx.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", a.title, err)
	}

	broadcast(a.before, nil)

	body, err := a.run(req)
	if err != nil {
		if !endedWith(req.ctx, err) {
			failed(err)

			// the action can name its own status, such as 409 for a VM minimega did not launch
			var actionErr *vmActionError

			switch {
			case errors.As(err, &actionErr):
				return nil, fail(actionErr.status, err)
			case errors.Is(err, mm.ErrVMNotFound):
				return nil, fail(http.StatusNotFound, vmNotFound(req.exp, req.name))
			}

			return nil, fail(http.StatusInternalServerError, err)
		}

		// the VM was not touched: no failure, and the transition is withdrawn
		if a.before != "" {
			broadcast(vmActionCanceled, nil)
		}

		return nil, fmt.Errorf("%s: %w", a.title, err)
	}

	if req.r != nil {
		audit.Success(req.r, a.audit, a.done, acted)
	} else {
		plog.Info(plog.TypeAction, a.done, req.logArgs()...)
	}

	if a.withVM {
		exp, err := experiment.Get(req.exp)
		if err != nil {
			return nil, fail(http.StatusBadRequest, err)
		}

		// the action is done, so the VM is read for the broadcast whatever
		// req.ctx says
		v, err := vm.GetFor(context.WithoutCancel(req.ctx), exp, req.name)
		if err != nil {
			return nil, fail(http.StatusInternalServerError, err)
		}

		if a.screenshot != "" {
			v.Screenshot = vmScreenshot(req.ctx, req.exp, req.name, a.screenshot)
		}

		if a.stopped {
			v.Running = false
		}

		body, err = marshaler.Marshal(util.VMToProtobuf(req.exp, *v, exp.Spec.Topology()))
		if err != nil {
			return nil, &vmActionError{status: http.StatusInternalServerError, err: err}
		}
	}

	broadcast(a.after, body)

	return body, nil
}

// vmScreenshot returns the VM's screenshot as a data URL, or "" when it
// cannot be taken by the deadline of change.
func vmScreenshot(change context.Context, exp, name, size string) string {
	ctx, cancel := screenshotContext(change)
	defer cancel()

	screenshot, err := util.GetScreenshotContext(ctx, exp, name, size)
	if err != nil {
		plog.Error(plog.TypeSystem, "getting screenshot", "err", err)

		return ""
	}

	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(screenshot)
}

// allowVMAction audits and returns the 403 of a role that may not take the action on the request's VM. A handler that
// must read a body before serveAction calls it first.
func allowVMAction(r *http.Request, a *vmAction) error {
	var (
		vars      = mux.Vars(r)
		exp, name = vars["exp"], vars["name"]
	)

	if a.allowed(middleware.RoleFromContext(r.Context()), exp+"/"+name) {
		return nil
	}

	audit.Denied(r, a.audit, a.denied, audit.Fields{Experiment: exp, VM: name})

	return weberror.New(http.StatusForbidden, "forbidden")
}

// serveVMAction is serveAction for the named power action, which takes no parameters.
func serveVMAction(w http.ResponseWriter, r *http.Request, action string) error {
	return serveAction(w, r, vmActions[action], vmActionParams{types: nil, path: "", maxSizeMiB: 0})
}

// serveAction takes the action with params on the request's VM and answers with the VM or the JSON of the action, or
// 204 when the action ends without one, or returns the error of a failed action.
func serveAction(w http.ResponseWriter, r *http.Request, a *vmAction, params vmActionParams) error {
	ctx, cancel := changeContext(r, vmChangeTimeout)
	defer cancel()

	vars := mux.Vars(r)

	body, err := runVMAction(vmRequest{
		ctx:    ctx,
		r:      r,
		role:   middleware.RoleFromContext(ctx),
		user:   middleware.UserFromContext(ctx),
		exp:    vars["exp"],
		name:   vars["name"],
		jobID:  "",
		params: params,
	}, a)

	var (
		actionErr *vmActionError
		werr      *weberror.WebError
	)

	switch {
	case requestCanceled(r, err):
	case errors.As(err, &actionErr) && actionErr.status == http.StatusForbidden:
		return weberror.New(http.StatusForbidden, "forbidden")
	case errors.As(err, &werr):
		return werr
	case errors.As(err, &actionErr):
		return weberror.New(actionErr.status, actionErr.Error())
	case err != nil:
		return weberror.New(http.StatusInternalServerError, err.Error())
	case body == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Content-Type", mimeJSON)

		if a.created {
			w.WriteHeader(http.StatusCreated)
		}

		_, _ = w.Write(body)
	}

	return nil
}

// vmActionsRequest is the body of a bulk VM action. The recording actions take
// Types, and a replay takes Path.
type vmActionsRequest struct {
	Action string   `json:"action"`
	VMs    []string `json:"vms"`
	Types  []string `json:"types,omitempty"`
	Path   string   `json:"path,omitempty"`
}

// RunVMActions - POST /experiments/{exp}/vms/actions.
//
// Takes one action on several VMs in a background job, a few at a time, each as its single-VM route would,
// skipping the VMs the role may not act on; with none left it answers 403 and starts no job.
func RunVMActions(w http.ResponseWriter, r *http.Request) error {
	var (
		ctx  = r.Context()
		role = middleware.RoleFromContext(ctx)
		user = middleware.UserFromContext(ctx)
		exp  = mux.Vars(r)["exp"]
		req  vmActionsRequest
		body bytes.Buffer // what the decoder read
	)

	source := io.TeeReader(http.MaxBytesReader(w, r.Body, maxFilesRequestBytes), &body)
	if err := json.NewDecoder(source).Decode(&req); err != nil {
		return weberror.New(http.StatusBadRequest, "invalid request body: "+err.Error())
	}

	action, ok := vmActions[req.Action]
	if !ok {
		return weberror.New(http.StatusBadRequest, fmt.Sprintf("unknown action %q", req.Action))
	}

	var params vmActionParams

	if action.params != nil {
		// as decodeRecordingBody does; a power action ignores an unknown field
		strict := json.NewDecoder(&body)
		strict.DisallowUnknownFields()

		err := strict.Decode(new(vmActionsRequest))
		if err != nil {
			return weberror.New(http.StatusBadRequest, "invalid request body: "+err.Error())
		}

		if params, err = action.params(req); err != nil {
			return weberror.New(http.StatusBadRequest, err.Error())
		}
	}

	names := uniqueNames(req.VMs)

	switch {
	case len(names) == 0:
		return weberror.New(http.StatusBadRequest, "no VMs given")
	case len(names) > maxBulkVMs:
		return weberror.New(http.StatusBadRequest, fmt.Sprintf("the request has %d VMs, and the limit is %d", len(names), maxBulkVMs))
	}

	var permitted bool

	// the job skips the VMs refused here
	for _, name := range names {
		if action.allowed(role, exp+"/"+name) {
			permitted = true
		} else {
			audit.Denied(r, action.audit, action.denied, params.auditFields(exp, name))
		}
	}

	if !permitted {
		return weberror.New(http.StatusForbidden, "forbidden")
	}

	return startJob(w, r, job.Spec{
		Kind:       job.KindVMAction,
		Owner:      "",
		Experiment: exp,
		Title:      action.title + " " + countOf(len(names), "VM"),
		Params:     params.job(req.Action),
		Items:      names,
		BytesTotal: 0,
		Cancelable: true,
		Run: func(ctx context.Context, run *job.Run) error {
			todo := names
			if req.Action == "start" || req.Action == "restart" {
				todo = checkVMDisks(ctx, run, exp, names, func(name string) bool { return action.allowed(role, exp+"/"+name) })
			}

			runVMActions(ctx, run, vmRequest{
				ctx: ctx, r: nil, role: role, user: user, exp: exp, name: "", jobID: run.ID(), params: params,
			}, action, todo)

			return nil
		},
	})
}

// checkVMDisks checks the disk images and CD-ROM images of the VMs a bulk start or restart names that the role is
// allowed to act on and that minimega launches again (see experiment.CheckDisks and relaunched), fails each VM with a
// broken image with its problems, and returns the VMs left to act on, in order.
func checkVMDisks(ctx context.Context, run *job.Run, exp string, names []string, allowed func(string) bool) []string {
	if common.CurrentDiskCheck() == common.DiskCheckOff {
		return names
	}

	stored, err := experiment.Get(exp)
	if err != nil {
		plog.Warn(plog.TypeSystem, "not checking the VM disks", "exp", exp, "job", run.ID(), "err", err)

		return names
	}

	states, err := mm.GetVMStates(mm.NS(exp), mm.Context(ctx))
	if err != nil {
		plog.Warn(plog.TypeSystem, "checking the disks of every VM: cannot get the VM states", "exp", exp, "err", err)
	}

	checked := make([]string, 0, len(names))
	for _, name := range names {
		if allowed(name) && relaunched(states[name]) {
			checked = append(checked, name)
		}
	}

	if len(checked) == 0 {
		return names
	}

	warnings, err := experiment.CheckDisks(ctx, stored.Spec, experiment.CheckVMs(checked...))
	for _, w := range warnings {
		plog.Warn(plog.TypeSystem, w.Error(), "exp", exp, "job", run.ID())
	}

	var broken *experiment.BrokenDisksError
	if !errors.As(err, &broken) {
		return names
	}

	problems := make(map[string][]string)
	for _, p := range broken.Problems {
		problems[p.VM] = append(problems[p.VM], p.String())
	}

	left := make([]string, 0, len(names))

	for _, name := range names {
		if len(problems[name]) > 0 {
			run.ItemFailed(name, fmt.Errorf("%w: %s", experiment.ErrBrokenDisks, strings.Join(problems[name], ". ")))

			continue
		}

		left = append(left, name)
	}

	return left
}

// relaunched reports whether a start or restart of a VM in minimega state state launches its qemu process again, which
// opens its images: a VM that quit or failed, or one whose state is not known. A start of a VM that is building, paused
// or running only resumes it, and a restart of a running VM resets it; qemu already holds its images open.
func relaunched(state string) bool {
	switch state {
	case "BUILDING", "RUNNING", "PAUSED":
		return false
	}

	return true
}

// auditVMActionJob audits, as the user who started it, the action a finished
// bulk action job took on each of its VMs, or failed to take: those it
// skipped were audited as refused when the job was asked for.
func auditVMActionJob(j job.Job) {
	a, ok := vmActions[j.Params["action"]]
	if !ok {
		return
	}

	params := vmActionParams{types: nil, path: j.Params["path"], maxSizeMiB: 0}
	if types := j.Params["types"]; types != "" {
		params.types = strings.Split(types, ",")
	}

	for _, item := range j.Items {
		acted := params.auditFields(j.Experiment, item.Name)
		acted.Extra = append(acted.Extra, "phenix.job.id", j.ID)

		switch item.Status {
		case job.ItemSucceeded:
			audit.Background(j.Owner, a.audit, a.done, audit.OutcomeSuccess, acted)
		case job.ItemFailed:
			audit.BackgroundFailure(j.Owner, a.audit, string(a.audit)+" failed", acted, errors.New(item.Error))
		case job.ItemCanceled:
			audit.BackgroundFailure(j.Owner, a.audit, string(a.audit)+" failed", acted, errors.New("canceled"))
		case job.ItemSkipped, job.ItemPending, job.ItemRunning:
		}
	}
}

// runVMActions takes the action on each VM, bulkVMWorkers at a time, until
// ctx is done: then it starts no more, and the VMs in progress finish, but
// for those whose minimega commands were still waiting to be sent, which give
// up and are left for the job to report canceled.
func runVMActions(ctx context.Context, run *job.Run, req vmRequest, action *vmAction, names []string) {
	var (
		queue = make(chan string)
		wg    sync.WaitGroup
	)

	for range min(bulkVMWorkers, len(names)) {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for name := range queue {
				one := req
				one.name = name

				run.ItemStarted(name)

				body, err := runVMAction(one, action)

				switch {
				case endedWith(ctx, err):
					// canceled with the job (see job.Registry.Cancel)
				case errors.Is(err, job.ErrForbidden):
					run.ItemSkipped(name, job.ErrForbidden.Error())
				case err != nil:
					run.ItemFailed(name, err)
				case body == nil:
					run.ItemSucceeded(name, nil)
				default:
					run.ItemSucceeded(name, json.RawMessage(body))
				}
			}
		}()
	}

dispatch:
	for _, name := range names {
		// select picks at random when a worker is free too
		if ctx.Err() != nil {
			break
		}

		select {
		case <-ctx.Done():
			break dispatch
		case queue <- name:
		}
	}

	close(queue)
	wg.Wait()
}

// uniqueNames returns the names that are not empty, once each, in order.
func uniqueNames(names []string) []string {
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))

	for _, name := range names {
		if name == "" || seen[name] {
			continue
		}

		seen[name] = true
		out = append(out, name)
	}

	return out
}

// DeleteVM - DELETE /experiments/{exp}/vms/{name}.
func DeleteVM(w http.ResponseWriter, r *http.Request) error {
	return serveVMAction(w, r, "kill")
}

// StartVM - POST /experiments/{exp}/vms/{name}/start.
func StartVM(w http.ResponseWriter, r *http.Request) error {
	return serveVMAction(w, r, "start")
}

// StopVM - POST /experiments/{exp}/vms/{name}/stop.
func StopVM(w http.ResponseWriter, r *http.Request) error {
	return serveVMAction(w, r, "pause")
}

// RestartVM - POST /experiments/{exp}/vms/{name}/restart.
func RestartVM(w http.ResponseWriter, r *http.Request) error {
	return serveVMAction(w, r, "restart")
}

// ShutdownVM - POST /experiments/{exp}/vms/{name}/shutdown.
func ShutdownVM(w http.ResponseWriter, r *http.Request) error {
	return serveVMAction(w, r, "shutdown")
}

// ResetVM - POST /experiments/{exp}/vms/{name}/reset.
func ResetVM(w http.ResponseWriter, r *http.Request) error {
	return serveVMAction(w, r, "resetDisk")
}
