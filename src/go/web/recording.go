package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/gorilla/mux"

	"phenix/api/experiment"
	"phenix/api/vm"
	"phenix/util/file"
	"phenix/util/freshness"
	"phenix/util/mm"
	"phenix/util/plog"
	"phenix/web/audit"
	bt "phenix/web/broker/brokertypes"
	"phenix/web/lifecycle"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// maxRecordingBody is the most bytes of the JSON body of a recording or replay request.
const maxRecordingBody = 4 << 10

// uploadPart is the form name of each file of a recording upload.
const uploadPart = "files"

var (
	// errUploadBody marks an error of the request's body, not of the server, in a recording upload.
	errUploadBody = errors.New("unable to read the upload")

	// errUploadPart is the error for a part of a recording upload that is not a file to save.
	errUploadPart = errors.New("unexpected part")
)

// recordingStartError is the error of a start of recordings. It can also wrap the error of a stop that the start sent,
// such as mm.ErrNoRecording.
type recordingStartError struct{ err error }

func (e recordingStartError) Error() string { return e.err.Error() }

func (e recordingStartError) Unwrap() error { return e.err }

// recordingStatus is the HTTP status for err from an action on the recordings or the replay of a VM, or from an upload
// of recordings.
func recordingStatus(err error) int {
	var start recordingStartError

	switch {
	case errors.Is(err, vm.ErrInvalidRecordingType), errors.Is(err, experiment.ErrInvalidFilePath),
		errors.Is(err, experiment.ErrRecordingWriting), errors.Is(err, vm.ErrInvalidRecordingName),
		errors.Is(err, vm.ErrNotScreenRecording), errors.Is(err, vm.ErrNoRecordingFiles), errors.Is(err, errUploadBody),
		errors.Is(err, errUploadPart):
		return http.StatusBadRequest
	case errors.Is(err, mm.ErrRecordingExists), errors.Is(err, mm.ErrPlaybackExists), errors.Is(err, vm.ErrNoScreen),
		errors.Is(err, vm.ErrVMNotRunning), errors.Is(err, vm.ErrExperimentNotRunning), errors.Is(err, file.ErrExists):
		return http.StatusConflict
	case errors.Is(err, file.ErrTooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, mm.ErrRecordingUnsupported), errors.Is(err, mm.ErrRecordingPauseUnsupported):
		return http.StatusNotImplemented
	case errors.As(err, &start):
		// before the 404s: a failed start can wrap one of them from the stop that it sent
		return http.StatusInternalServerError
	case errors.Is(err, mm.ErrNoRecording), errors.Is(err, mm.ErrNoPlayback), errors.Is(err, experiment.ErrFileNotFound),
		errors.Is(err, mm.ErrVMNotFound):
		return http.StatusNotFound
	default:
		return fileErrorStatus(err)
	}
}

// recordingError is err from an action on the recordings or the replay of a VM, with its HTTP status.
func recordingError(err error) error {
	return &vmActionError{status: recordingStatus(err), err: err}
}

// recordingParams are the parameters of an action on the recordings with types, both types for none. The size limit is
// read here, by the request, because a job acts after it.
func recordingParams(types []string) (vmActionParams, error) {
	types, err := vm.RecordingTypes(types)
	if err != nil {
		return vmActionParams{}, err
	}

	return vmActionParams{types: types, path: "", maxSizeMiB: o.recordingMaxSize}, nil
}

// bulkRecordingParams are recordingParams of a bulk request.
func bulkRecordingParams(req vmActionsRequest) (vmActionParams, error) {
	return recordingParams(req.Types)
}

// replayParams are the parameters of a replay of the experiment file path.
func replayParams(path string) (vmActionParams, error) {
	if path == "" {
		return vmActionParams{}, errors.New("no recording path given")
	}

	if err := vm.ValidateReplayPath(path); err != nil {
		return vmActionParams{}, err
	}

	return vmActionParams{types: nil, path: path, maxSizeMiB: 0}, nil
}

// broadcastConsole sends an event about the VM of req to each user who may open its console.
func broadcastConsole(req vmRequest, typ, action string, body []byte) {
	fullName := req.exp + "/" + req.name

	vmBroadcast(bt.NewRequestPolicy("vms/vnc", "get", fullName), bt.NewResource(typ, fullName, action), body)
}

// broadcastRecording sends the event of a change to the recordings of the VM of req with types, none for no types.
func broadcastRecording(req vmRequest, action string, types []string) {
	if len(types) == 0 {
		return
	}

	body, _ := json.Marshal(map[string][]string{"types": types})

	broadcastConsole(req, "experiment/vm/recording", action, body)
}

// startRecording starts the recordings that req asks for, and returns the paths of their files as JSON.
func startRecording(req vmRequest) ([]byte, error) {
	started, err := vm.StartRecording(
		req.ctx, req.exp, req.name, req.params.types, time.Now(), vm.RecordingOptions{MaxSizeMiB: req.params.maxSizeMiB},
	)

	// a recording that a failed start could not stop can still run, and the console users must see it
	broadcastRecording(req, "start", started.Types)

	if err != nil {
		return nil, recordingError(recordingStartError{err: err})
	}

	body, err := json.Marshal(started)
	if err != nil {
		return nil, fmt.Errorf("encoding the paths of the recordings: %w", err)
	}

	return body, nil
}

// changeRecording returns the doWith function of a vmAction that does change to the recordings, with the event action.
func changeRecording(
	action string, change func(ctx context.Context, exp, name string, types []string) ([]string, error),
) func(vmRequest) ([]byte, error) {
	return func(req vmRequest) ([]byte, error) {
		changed, err := change(req.ctx, req.exp, req.name, req.params.types)
		broadcastRecording(req, action, changed)

		if err != nil {
			return nil, recordingError(err)
		}

		return nil, nil
	}
}

// changePlayback returns the doWith function of a vmAction that does change to the replay, with the event action. change
// reports whether it changed the replay. The event does not name the file, which needs experiments/files list.
func changePlayback(action string, change func(req vmRequest) (bool, error)) func(vmRequest) ([]byte, error) {
	return func(req vmRequest) ([]byte, error) {
		changed, err := change(req)
		if err != nil {
			return nil, recordingError(err)
		}

		if changed {
			broadcastConsole(req, "experiment/vm/playback", action, nil)
		}

		return nil, nil
	}
}

// decodeRecordingBody decodes the JSON body of r into v. It refuses an unknown field, so that {"type": "screen"} does
// not also start a keyboard recording. Its error wraps [io.EOF] for no body.
func decodeRecordingBody(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRecordingBody))
	dec.DisallowUnknownFields()

	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid request body: %w", err)
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("invalid request body: data after the JSON value")
	}

	return nil
}

// decodePaused reads whether the body of r pauses or resumes, or returns its 400.
func decodePaused(w http.ResponseWriter, r *http.Request) (bool, error) {
	var req struct {
		Paused *bool `json:"paused"`
	}

	if err := decodeRecordingBody(w, r, &req); err != nil {
		return false, weberror.New(http.StatusBadRequest, err.Error())
	}

	if req.Paused == nil {
		return false, weberror.New(http.StatusBadRequest, "paused is required")
	}

	return *req.Paused, nil
}

// queryRecordingParams are recordingParams of the type query parameter of r, both types without it, or its 400.
func queryRecordingParams(r *http.Request) (vmActionParams, error) {
	typ, err := enumQuery(r.URL.Query(), "type", "", vm.RecordingTypeScreen, vm.RecordingTypeKeyboard)
	if err != nil {
		return vmActionParams{}, err
	}

	var types []string
	if typ != "" {
		types = []string{typ}
	}

	return recordingParams(types)
}

// recordingListBody is the answer of the routes that list recordings.
type recordingListBody struct {
	vm.RecordingList

	Support mm.RecordingSupport `json:"support"`

	// MaxSizeMiB is ui.recordings.max-size, and 0 when there is no limit.
	MaxSizeMiB int64 `json:"maxSizeMiB"`
}

// newRecordingListBody is the answer for list, with what phenix can do and the size limit.
func newRecordingListBody(list vm.RecordingList) recordingListBody {
	return recordingListBody{RecordingList: list, Support: mm.RecordingSupportStatus(), MaxSizeMiB: o.recordingMaxSize}
}

// allowedRecordings is list without the recordings and the replays of the VMs of the experiment exp whose recordings
// role may not list. A recording that names no VM stays.
func allowedRecordings(role rbac.Role, exp string, list vm.RecordingList) vm.RecordingList {
	refused := func(name string) bool {
		return name != "" && !role.Allowed("vms/recordings", "list", exp+"/"+name)
	}

	return vm.RecordingList{
		Recordings: slices.DeleteFunc(list.Recordings, func(r vm.Recording) bool { return refused(r.VM) }),
		Playbacks:  slices.DeleteFunc(list.Playbacks, func(p vm.Playback) bool { return refused(p.VM) }),
	}
}

// GetExperimentRecordings - GET /experiments/{exp}/recordings.
//
// Lists the recording files of the experiment, and what minimega records and replays when the experiment runs, for the
// VMs whose recordings the role may list.
func GetExperimentRecordings(w http.ResponseWriter, r *http.Request) error {
	var (
		ctx  = r.Context()
		role = middleware.RoleFromContext(ctx)
		exp  = mux.Vars(r)["exp"]
	)

	if !role.Allowed("experiments/files", "list", exp) {
		plog.Warn(
			plog.TypeSecurity, "listing recordings not allowed", "user", middleware.UserFromContext(ctx), "exp", exp,
		)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	list, observed, err := vm.ExperimentRecordings(ctx, exp)

	switch {
	case requestCanceled(r, err):
		return nil
	case err != nil && storeStatus(err) == http.StatusNotFound:
		return experimentError(exp, err)
	case err != nil:
		return weberror.New(http.StatusBadGateway, "could not list recordings: "+err.Error())
	}

	freshness.SetObserved(w, observed)

	return writeJSON(w, newRecordingListBody(allowedRecordings(role, exp, list)))
}

// uploadReader reads a part of a recording upload, and marks an error of the body with errUploadBody.
type uploadReader struct{ part io.Reader }

func (u uploadReader) Read(p []byte) (int, error) {
	n, err := u.part.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = fmt.Errorf("%w: %w", errUploadBody, err)
	}

	return n, err
}

// saveUpload saves the files of the multipart body of r in the recordings folder of the experiment exp.
func saveUpload(r *http.Request, exp string) ([]vm.UploadedRecording, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUploadBody, err)
	}

	next := func() (vm.RecordingFile, error) {
		part, err := reader.NextPart()
		if err == io.EOF { // NextPart wraps io.EOF for a body without its last boundary
			return vm.RecordingFile{}, io.EOF
		}

		if err != nil {
			return vm.RecordingFile{}, fmt.Errorf("%w: %w", errUploadBody, err)
		}

		if name := part.FormName(); name != uploadPart {
			return vm.RecordingFile{}, fmt.Errorf("%w %q: send each file in a part named %s", errUploadPart, name, uploadPart)
		}

		return vm.RecordingFile{Name: part.FileName(), Data: uploadReader{part: part}}, nil
	}

	return vm.UploadRecordings(exp, vm.RecordingOptions{MaxSizeMiB: o.recordingMaxSize}, next)
}

// UploadRecordings - POST /experiments/{exp}/recordings.
//
// Saves the recording files of a multipart body in the experiment's files, all of them or none, and never replaces a
// file. The experiment can be stopped.
func UploadRecordings(w http.ResponseWriter, r *http.Request) error {
	var (
		role   = middleware.RoleFromContext(r.Context())
		exp    = mux.Vars(r)["exp"]
		fields = audit.Fields{Experiment: exp}
	)

	if !role.Allowed("experiments/files", "create", exp) {
		audit.Denied(r, audit.FileUpload, "uploading recordings not allowed", fields)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	var (
		mu   sync.Mutex // guards done, and w in the stop function
		done bool
	)

	// a stop of the server ends the read of the body, so that a part of a file does not stay
	release := lifecycle.Track("recording upload", func() {
		mu.Lock()
		defer mu.Unlock()

		// it can run after the handler returned, when net/http does not allow a use of w
		if !done {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now())
		}
	})

	defer func() {
		mu.Lock()
		done = true
		mu.Unlock()

		release()
	}()

	saved, err := saveUpload(r, exp)
	if err != nil {
		audit.Failure(r, audit.FileUpload, "uploading recordings failed", fields, err)

		return uploadFailed(w, r, exp, err)
	}

	paths := make([]string, 0, len(saved))

	for _, recording := range saved {
		fields.Target, fields.Extra = recording.Path, []any{"file.size", recording.Size}
		audit.Success(r, audit.FileUpload, "uploaded recording", fields)

		paths = append(paths, recording.Path)
	}

	body, err := json.Marshal(map[string][]string{"paths": paths})
	if err != nil {
		return fmt.Errorf("encoding the paths of the recordings: %w", err)
	}

	w.Header().Set("Content-Type", mimeJSON)
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(body)

	return nil
}

// uploadFailed answers an upload to the experiment exp that failed with err, or returns the error to answer. It writes
// nothing when the client left.
func uploadFailed(w http.ResponseWriter, r *http.Request, exp string, err error) error {
	status := recordingStatus(err)

	switch {
	case errors.Is(err, errUploadBody) && lifecycle.RefuseWhileStopping(w):
		// before requestGone: net/http ends the request's context when the read of its body fails
		return nil
	case requestGone(r):
		return nil
	case storeStatus(err) == http.StatusNotFound:
		return experimentError(exp, err)
	case status == http.StatusInternalServerError:
		plog.Error(plog.TypeSystem, "uploading recordings", "exp", exp, "err", err)
	}

	return weberror.New(status, err.Error())
}

// GetVMRecordings - GET /experiments/{exp}/vms/{name}/recordings.
//
// Lists only what minimega lists for the VM: the recordings that run or that it closed, and the replay.
func GetVMRecordings(w http.ResponseWriter, r *http.Request) error {
	var (
		ctx  = r.Context()
		role = middleware.RoleFromContext(ctx)
		vars = mux.Vars(r)
		exp  = vars["exp"]
		name = vars["name"]
	)

	if !role.Allowed("vms/recordings", "list", exp+"/"+name) {
		plog.Warn(
			plog.TypeSecurity, "listing recordings not allowed",
			"user", middleware.UserFromContext(ctx), "exp", exp, "vm", name,
		)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	if _, err := vmTarget(exp, name, false); err != nil {
		return err
	}

	list, err := vm.Recordings(ctx, exp, name)

	switch {
	case requestCanceled(r, err):
		return nil
	case err != nil:
		return weberror.New(http.StatusBadGateway, "could not list recordings: "+err.Error())
	}

	return writeJSON(w, newRecordingListBody(list))
}

// StartVMRecording - POST /experiments/{exp}/vms/{name}/recordings.
//
// Starts the recordings with the types of the body, both without a body, all of them or none.
func StartVMRecording(w http.ResponseWriter, r *http.Request) error {
	action := vmActions["record"]

	if err := allowVMAction(r, action); err != nil {
		return err
	}

	var req struct {
		Types []string `json:"types"`
	}

	if err := decodeRecordingBody(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		return weberror.New(http.StatusBadRequest, err.Error())
	}

	params, err := recordingParams(req.Types)
	if err != nil {
		return weberror.New(http.StatusBadRequest, err.Error())
	}

	return serveAction(w, r, action, params)
}

// UpdateVMRecording - PATCH /experiments/{exp}/vms/{name}/recordings[?type={type}].
//
// Pauses or resumes the recordings of the VM, or the one of type.
func UpdateVMRecording(w http.ResponseWriter, r *http.Request) error {
	action := vmActions["pauseRecording"]

	// resume needs the same permission
	if err := allowVMAction(r, action); err != nil {
		return err
	}

	paused, err := decodePaused(w, r)
	if err != nil {
		return err
	}

	params, err := queryRecordingParams(r)
	if err != nil {
		return err
	}

	if !paused {
		action = vmActions["resumeRecording"]
	}

	return serveAction(w, r, action, params)
}

// StopVMRecording - DELETE /experiments/{exp}/vms/{name}/recordings[?type={type}].
//
// Stops the recordings of the VM, or the one of type.
func StopVMRecording(w http.ResponseWriter, r *http.Request) error {
	action := vmActions["stopRecording"]

	if err := allowVMAction(r, action); err != nil {
		return err
	}

	params, err := queryRecordingParams(r)
	if err != nil {
		return err
	}

	return serveAction(w, r, action, params)
}

// StartVMPlayback - POST /experiments/{exp}/vms/{name}/playback.
//
// Replays the keyboard recording that the body names on the VM.
func StartVMPlayback(w http.ResponseWriter, r *http.Request) error {
	action := vmActions["replay"]

	if err := allowVMAction(r, action); err != nil {
		return err
	}

	var req struct {
		Path string `json:"path"`
	}

	if err := decodeRecordingBody(w, r, &req); err != nil {
		return weberror.New(http.StatusBadRequest, err.Error())
	}

	params, err := replayParams(req.Path)
	if err != nil {
		return weberror.New(http.StatusBadRequest, err.Error())
	}

	return serveAction(w, r, action, params)
}

// UpdateVMPlayback - PATCH /experiments/{exp}/vms/{name}/playback.
//
// Pauses or resumes the replay on the VM.
func UpdateVMPlayback(w http.ResponseWriter, r *http.Request) error {
	action := vmReplayActions["pause"]

	// resume needs the same permission
	if err := allowVMAction(r, action); err != nil {
		return err
	}

	paused, err := decodePaused(w, r)
	if err != nil {
		return err
	}

	if !paused {
		action = vmReplayActions["resume"]
	}

	return serveAction(w, r, action, vmActionParams{types: nil, path: "", maxSizeMiB: 0})
}

// StopVMPlayback - DELETE /experiments/{exp}/vms/{name}/playback.
func StopVMPlayback(w http.ResponseWriter, r *http.Request) error {
	return serveAction(w, r, vmReplayActions["stop"], vmActionParams{types: nil, path: "", maxSizeMiB: 0})
}
