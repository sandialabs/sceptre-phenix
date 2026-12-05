package web

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"

	"github.com/gorilla/mux"

	"phenix/api/experiment"
	"phenix/api/vncrecording"
	"phenix/util/mm"
	"phenix/util/plog"
	"phenix/web/audit"
	"phenix/web/broker"
	bt "phenix/web/broker/brokertypes"
	"phenix/web/middleware"
	"phenix/web/util"
	"phenix/web/weberror"
)

// maxVNCRecordingBody is the largest body of a recording or playback start.
const maxVNCRecordingBody = 4 << 10

// vncRecordingStart is the body of POST /experiments/{exp}/vms/{name}/vnc/recordings.
type vncRecordingStart struct {
	// Type is kb (the keyboard and mouse) or fb (the screen).
	Type string `json:"type"`
}

// vncPlaybackStart is the body of POST /experiments/{exp}/vms/{name}/vnc/playback.
type vncPlaybackStart struct {
	// Recording is the ID of the keyboard recording to play.
	Recording string `json:"recording"`
	// VM is the VM that the recording is of; empty for the VM that it plays to.
	VM string `json:"vm"`
}

// vncRecordingStopped is the answer of DELETE /experiments/{exp}/vms/{name}/vnc/recordings.
type vncRecordingStopped struct {
	// Stopped lists the types of the recordings that stopped.
	Stopped []string `json:"stopped"`
}

// vncRecordingResource is the websocket resource type of a change to the VNC recordings or the playback of a VM.
const vncRecordingResource = "experiment/vm/vnc-recording"

// broadcastVNCRecording tells the clients that may list the VNC recordings of the VM vm of experiment exp that they
// changed with action: start, stop, delete, play or playback-stop. body is the JSON result, nil for none.
func broadcastVNCRecording(exp, vm, action string, body any) {
	var result json.RawMessage

	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			plog.Error(plog.TypeSystem, "encoding VNC recording event", "exp", exp, "vm", vm, "err", err)

			return
		}

		result = data
	}

	broker.Broadcast(
		bt.NewRequestPolicy("vms/vnc-recordings", "list", exp+"/"+vm),
		bt.NewResource(vncRecordingResource, exp+"/"+vm, action),
		result,
	)
}

// vncRecordingFields are the audit fields of a recording or playback call on the VM vm of experiment exp, with the
// type t and the recording's path, when known.
func vncRecordingFields(exp, vm, t, file string) audit.Fields {
	f := audit.Fields{Experiment: exp, VM: vm, File: file}

	if t != "" {
		f.Extra = []any{"phenix.vnc.recording_type", t}
	}

	return f
}

// vncRecordingError is the error to answer for err, from a recording or playback call on the VM name of experiment
// exp. A 500 is logged.
func vncRecordingError(r *http.Request, exp, name string, err error) error {
	if requestCanceled(r, err) {
		return nil
	}

	var werr *weberror.WebError

	switch {
	case errors.As(err, &werr):
		return werr
	case errors.Is(err, vncrecording.ErrInvalid), errors.Is(err, mm.ErrInvalidVNCRecording),
		errors.Is(err, vncrecording.ErrNotKeyboard), errors.Is(err, vncrecording.ErrUnsafeEvents):
		return weberror.NewWebError(err, "%s", err.Error())
	case errors.Is(err, vncrecording.ErrUnsupported):
		return weberror.New(http.StatusNotImplemented, err.Error())
	case errors.Is(err, vncrecording.ErrNotFound), errors.Is(err, experiment.ErrFileNotFound),
		errors.Is(err, fs.ErrNotExist):
		return weberror.New(http.StatusNotFound, err.Error())
	case errors.Is(err, mm.ErrVMNotFound):
		return vmNotFound(exp, name)
	case errors.Is(err, vncrecording.ErrNotRunning), errors.Is(err, vncrecording.ErrVMNotRunning),
		errors.Is(err, vncrecording.ErrRecording), errors.Is(err, vncrecording.ErrStale),
		errors.Is(err, mm.ErrVNCRecordingRunning),
		errors.Is(err, mm.ErrVNCRecordingNotRunning), errors.Is(err, mm.ErrVNCRecordingExists),
		errors.Is(err, mm.ErrVNCPlaybackRunning), errors.Is(err, mm.ErrVNCPlaybackNotRunning):
		return weberror.New(http.StatusConflict, err.Error())
	}

	plog.Error(plog.TypeSystem, "VNC recording call", "exp", exp, "vm", name, "url", r.URL.Path, "err", err)

	return weberror.NewWebError(err, "unable to complete the VNC recording call").
		SetStatus(http.StatusInternalServerError)
}

// GetVNCRecordings - GET /experiments/{exp}/vms/{name}/vnc/recordings.
//
// It lists the VM's VNC recordings, newest first, and its keyboard playback.
func GetVNCRecordings(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "GetVNCRecordings")

	var (
		ctx  = r.Context()
		role = middleware.RoleFromContext(ctx)
		vars = mux.Vars(r)
		exp  = vars["exp"]
		name = vars["name"]
	)

	if !role.Allowed("vms/vnc-recordings", "list", exp+"/"+name) {
		plog.Warn(plog.TypeSecurity, "listing VNC recordings not allowed", "user", middleware.UserFromContext(ctx),
			"exp", exp, "vm", name)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	if _, err := vmTarget(exp, name, false); err != nil {
		return err
	}

	listing, err := vncrecording.List(ctx, exp, name)
	if err != nil {
		return vncRecordingError(r, exp, name, err)
	}

	w.Header().Set("Cache-Control", "no-store")

	return writeJSON(w, listing)
}

// StartVNCRecording - POST /experiments/{exp}/vms/{name}/vnc/recordings.
//
// It starts a recording of the VM's keyboard and mouse (type kb) or screen (type fb), and answers 201 with it.
func StartVNCRecording(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "StartVNCRecording")

	var (
		ctx  = r.Context()
		role = middleware.RoleFromContext(ctx)
		vars = mux.Vars(r)
		exp  = vars["exp"]
		name = vars["name"]
	)

	if !role.Allowed("vms/vnc-recordings", "create", exp+"/"+name) {
		audit.Denied(r, audit.VNCRecordStart, "starting VNC recording not allowed", vncRecordingFields(exp, name, "", ""))

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	var req vncRecordingStart

	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxVNCRecordingBody)).Decode(&req); err != nil {
		return weberror.New(http.StatusBadRequest, "invalid request body: "+err.Error())
	}

	if err := mm.ValidateVNCType(req.Type); err != nil {
		return weberror.New(http.StatusBadRequest, err.Error())
	}

	fields := vncRecordingFields(exp, name, req.Type, "")

	if _, err := vmTarget(exp, name, true); err != nil {
		audit.Failure(r, audit.VNCRecordStart, "starting VNC recording failed", fields, err)

		return err
	}

	change, cancel := changeContext(r, vmChangeTimeout)
	defer cancel()

	rec, err := vncrecording.Start(change, exp, name, req.Type)
	if err != nil {
		audit.Failure(r, audit.VNCRecordStart, "starting VNC recording failed", fields, err)

		return vncRecordingError(r, exp, name, err)
	}

	fields.File = rec.Path
	audit.Success(r, audit.VNCRecordStart, "VNC recording started", fields)
	broadcastVNCRecording(exp, name, "start", rec)

	w.Header().Set("Content-Type", mimeJSON)
	w.WriteHeader(http.StatusCreated)

	return json.NewEncoder(w).Encode(rec) //nolint:wrapcheck // the status is sent
}

// StopVNCRecordings - DELETE /experiments/{exp}/vms/{name}/vnc/recordings[?type=kb|fb].
//
// It stops the VM's recording of the type, or each of its recordings, which closes their files. A VM without such a
// recording gives 409.
func StopVNCRecordings(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "StopVNCRecordings")

	var (
		ctx  = r.Context()
		role = middleware.RoleFromContext(ctx)
		vars = mux.Vars(r)
		exp  = vars["exp"]
		name = vars["name"]
		t    = r.URL.Query().Get("type")
	)

	fields := vncRecordingFields(exp, name, t, "")

	if !role.Allowed("vms/vnc-recordings", "update", exp+"/"+name) {
		audit.Denied(r, audit.VNCRecordStop, "stopping VNC recording not allowed", fields)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	if t != "" {
		if err := mm.ValidateVNCType(t); err != nil {
			return weberror.New(http.StatusBadRequest, err.Error())
		}
	}

	if _, err := vmTarget(exp, name, true); err != nil {
		audit.Failure(r, audit.VNCRecordStop, "stopping VNC recording failed", fields, err)

		return err
	}

	change, cancel := changeContext(r, vmChangeTimeout)
	defer cancel()

	stopped, err := vncrecording.Stop(change, exp, name, t)

	for _, s := range stopped {
		audit.Success(r, audit.VNCRecordStop, "VNC recording stopped", vncRecordingFields(exp, name, s, ""))
	}

	if len(stopped) > 0 {
		broadcastVNCRecording(exp, name, "stop", vncRecordingStopped{Stopped: stopped})
	}

	if err != nil {
		audit.Failure(r, audit.VNCRecordStop, "stopping VNC recording failed", fields, err)

		return vncRecordingError(r, exp, name, err)
	}

	return writeJSON(w, vncRecordingStopped{Stopped: stopped})
}

// GetVNCRecording - GET /experiments/{exp}/vms/{name}/vnc/recordings/{recording}.
//
// It downloads a stopped recording of the VM, copied to the head node first when a compute node has it. The
// framebuffer viewer of the console reads it inline with ?inline=true. A recording that minimega still writes gives
// 409.
func GetVNCRecording(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "GetVNCRecording")

	var (
		ctx       = r.Context()
		role      = middleware.RoleFromContext(ctx)
		vars      = mux.Vars(r)
		exp       = vars["exp"]
		name      = vars["name"]
		recording = vars["recording"]
		inline    = r.URL.Query().Get("inline") == "true"
	)

	fields := vncRecordingFields(exp, name, "", vncrecording.FilePath(name, recording))
	fields.Extra = append(fields.Extra, "phenix.file.preview", inline)

	if !role.Allowed("vms/vnc-recordings", "get", exp+"/"+name) {
		audit.Denied(r, audit.VNCRecordDownload, "getting VNC recording not allowed", fields)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	if _, _, err := vncrecording.ParseID(recording); err != nil {
		return weberror.New(http.StatusBadRequest, err.Error())
	}

	if _, err := vmTarget(exp, name, false); err != nil {
		return err
	}

	local, rec, err := vncrecording.Local(ctx, exp, name, recording)
	if err != nil {
		audit.Failure(r, audit.VNCRecordDownload, "getting VNC recording failed", fields, err)

		return vncRecordingError(r, exp, name, err)
	}

	// a recording file is never text for the browser to show; the viewer reads the bytes
	d := util.Download{Path: local, Name: name + "_" + rec.ID, ContentType: "application/octet-stream", MaxSize: 0}
	if inline {
		d.Name = ""
	}

	w.Header().Set("Cache-Control", "no-store")

	served, err := util.ServeDownload(w, r, d)
	if err != nil {
		audit.Failure(r, audit.VNCRecordDownload, "getting VNC recording failed", fields, err)

		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, util.ErrNotRegular) {
			return weberror.New(http.StatusNotFound, rec.Path+": "+vncrecording.ErrNotFound.Error())
		}

		plog.Error(plog.TypeSystem, "sending VNC recording", "exp", exp, "vm", name, "file", rec.Path, "err", err)

		return weberror.New(http.StatusInternalServerError, "unable to read "+rec.Path)
	}

	if served.Started {
		audit.Success(r, audit.VNCRecordDownload, "downloaded VNC recording", fields)
	}

	return nil
}

// DeleteVNCRecording - DELETE /experiments/{exp}/vms/{name}/vnc/recordings/{recording}.
//
// It deletes a stopped recording of the VM from every node. A recording that minimega still writes gives 409.
func DeleteVNCRecording(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "DeleteVNCRecording")

	var (
		ctx       = r.Context()
		role      = middleware.RoleFromContext(ctx)
		vars      = mux.Vars(r)
		exp       = vars["exp"]
		name      = vars["name"]
		recording = vars["recording"]
	)

	fields := vncRecordingFields(exp, name, "", vncrecording.FilePath(name, recording))

	if !role.Allowed("vms/vnc-recordings", "delete", exp+"/"+name) {
		audit.Denied(r, audit.VNCRecordDelete, "deleting VNC recording not allowed", fields)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	if _, _, err := vncrecording.ParseID(recording); err != nil {
		return weberror.New(http.StatusBadRequest, err.Error())
	}

	if _, err := vmTarget(exp, name, false); err != nil {
		return err
	}

	rec, err := vncrecording.Delete(ctx, exp, name, recording)
	if err != nil {
		audit.Failure(r, audit.VNCRecordDelete, "deleting VNC recording failed", fields, err)

		return vncRecordingError(r, exp, name, err)
	}

	audit.Success(r, audit.VNCRecordDelete, "VNC recording deleted", fields)
	broadcastVNCRecording(exp, name, "delete", rec)

	w.WriteHeader(http.StatusNoContent)

	return nil
}

// StartVNCPlayback - POST /experiments/{exp}/vms/{name}/vnc/playback.
//
// It plays a stopped keyboard recording of a VM of the same experiment to the VM name. The role needs
// vms/vnc-playback create on the VM that it plays to and vms/vnc-recordings get on the VM that the recording is of.
func StartVNCPlayback(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "StartVNCPlayback")

	var (
		ctx  = r.Context()
		role = middleware.RoleFromContext(ctx)
		vars = mux.Vars(r)
		exp  = vars["exp"]
		name = vars["name"]
	)

	if !role.Allowed("vms/vnc-playback", "create", exp+"/"+name) {
		audit.Denied(r, audit.VNCPlaybackStart, "starting VNC playback not allowed", vncRecordingFields(exp, name, "", ""))

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	var req vncPlaybackStart

	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxVNCRecordingBody)).Decode(&req); err != nil {
		return weberror.New(http.StatusBadRequest, "invalid request body: "+err.Error())
	}

	source := req.VM
	if source == "" {
		source = name
	}

	fields := vncRecordingFields(exp, name, mm.VNCKeyboard, vncrecording.FilePath(source, req.Recording))

	if _, _, err := vncrecording.ParseID(req.Recording); err != nil {
		return weberror.New(http.StatusBadRequest, err.Error())
	}

	if err := mm.ValidateVNCName(source); err != nil {
		return weberror.New(http.StatusBadRequest, err.Error())
	}

	// playing a recording reads it, so the role must be able to download it
	if !role.Allowed("vms/vnc-recordings", "get", exp+"/"+source) {
		audit.Denied(r, audit.VNCPlaybackStart, "reading the VNC recording to play not allowed", fields)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	for _, vm := range []string{source, name} {
		if _, err := vmTarget(exp, vm, true); err != nil {
			audit.Failure(r, audit.VNCPlaybackStart, "starting VNC playback failed", fields, err)

			return err
		}
	}

	change, cancel := changeContext(r, vmChangeTimeout)
	defer cancel()

	if _, err := vncrecording.Play(change, exp, name, source, req.Recording); err != nil {
		audit.Failure(r, audit.VNCPlaybackStart, "starting VNC playback failed", fields, err)

		return vncRecordingError(r, exp, name, err)
	}

	audit.Success(r, audit.VNCPlaybackStart, "VNC playback started", fields)
	broadcastVNCRecording(exp, name, "play", nil)
	w.WriteHeader(http.StatusNoContent)

	return nil
}

// StopVNCPlayback - DELETE /experiments/{exp}/vms/{name}/vnc/playback.
//
// It stops the keyboard playback to the VM, and the text that minimega types on it. A VM without one gives 409.
func StopVNCPlayback(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "StopVNCPlayback")

	var (
		ctx    = r.Context()
		role   = middleware.RoleFromContext(ctx)
		vars   = mux.Vars(r)
		exp    = vars["exp"]
		name   = vars["name"]
		fields = vncRecordingFields(exp, name, mm.VNCKeyboard, "")
	)

	if !role.Allowed("vms/vnc-playback", "delete", exp+"/"+name) {
		audit.Denied(r, audit.VNCPlaybackStop, "stopping VNC playback not allowed", fields)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	if _, err := vmTarget(exp, name, true); err != nil {
		audit.Failure(r, audit.VNCPlaybackStop, "stopping VNC playback failed", fields, err)

		return err
	}

	change, cancel := changeContext(r, vmChangeTimeout)
	defer cancel()

	if err := vncrecording.StopPlayback(change, exp, name); err != nil {
		audit.Failure(r, audit.VNCPlaybackStop, "stopping VNC playback failed", fields, err)

		return vncRecordingError(r, exp, name, err)
	}

	audit.Success(r, audit.VNCPlaybackStop, "VNC playback stopped", fields)
	broadcastVNCRecording(exp, name, "playback-stop", nil)
	w.WriteHeader(http.StatusNoContent)

	return nil
}
