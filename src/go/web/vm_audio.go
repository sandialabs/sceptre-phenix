package web

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gorilla/mux"
	"golang.org/x/net/websocket"

	"phenix/util/mm"
	"phenix/util/plog"
	"phenix/web/audit"
	"phenix/web/lifecycle"
	"phenix/web/middleware"
	"phenix/web/vncaudio"
	"phenix/web/weberror"
)

const (
	// vmAudioKeepalive is how long a sound websocket is silent before it sends an empty message.
	vmAudioKeepalive = 15 * time.Second

	// vmAudioWriteTimeout is how long each message of a sound websocket has to be written.
	vmAudioWriteTimeout = 5 * time.Second
)

var (
	// errNoSoundDevice is the audited error of a listener to a VM with no sound device.
	errNoSoundDevice = errors.New("the VM has no sound device")

	// errSoundUnknown is the audited error of a listener when minimega did not say whether it has `vm config sound`.
	errSoundUnknown = errors.New("phenix does not know if the VM has a sound device")
)

// vmAudio captures the sound of the VMs that somebody listens to.
//
//nolint:gochecknoglobals // one capture of each VM for every server and router
var vmAudio = vncaudio.NewManager(vncaudio.Options{Grace: 0, DialTimeout: 0, NewEncoder: nil})

// GetVMAudioWebSocket - GET /experiments/{exp}/vms/{name}/audio/ws.
//
// It sends the sound of the VM as Opus packets, in the messages that vncaudio.Settings describes.
func GetVMAudioWebSocket(w http.ResponseWriter, r *http.Request) error {
	return serveVMAudio(w, r, vncAttaches, vmAudio, vmAudioKeepalive)
}

// serveVMAudio serves GetVMAudioWebSocket with the captures of sound, auditing attaches and attach failures through
// attaches.
func serveVMAudio(
	w http.ResponseWriter, r *http.Request, attaches *audit.Repeats, sound *vncaudio.Manager, keepalive time.Duration,
) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "GetVMAudioWebSocket")

	var (
		role = middleware.RoleFromContext(r.Context())
		vars = mux.Vars(r)
		exp  = vars["exp"]
		name = vars["name"]
	)

	fields := audit.Fields{Experiment: exp, VM: name}

	// the same permission as the console that plays the sound
	if !role.Allowed("vms/vnc", "get", exp+"/"+name) {
		audit.Denied(r, audit.AudioAttach, "vm sound access not allowed", fields)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	info, err := mm.GetVNCInfo(mm.NS(exp), mm.VMName(name), mm.Context(r.Context()))
	if err != nil {
		audited := attaches.Failure(r, audit.AudioAttach, "vm sound attach failed", fields, err)

		if requestCanceled(r, err) {
			return nil
		}

		log := plog.Debug
		if audited {
			log = plog.Error
		}

		log(plog.TypeSystem, "getting VNC endpoint for VM sound", "exp", exp, "vm", name, "err", err)

		return weberror.New(http.StatusBadRequest, "unable to get VNC endpoint")
	}

	if soundDevice(info) == "" {
		refusal := errNoSoundDevice
		if info.SoundSupport == mm.SoundSupportUnknown {
			refusal = errSoundUnknown
		}

		attaches.Failure(r, audit.AudioAttach, "vm sound attach failed", fields, refusal)

		return weberror.New(http.StatusConflict, refusal.Error())
	}

	if lifecycle.RefuseWhileStopping(w) {
		return nil
	}

	websocket.Handler(func(ws *websocket.Conn) {
		defer lifecycle.TrackConn("VM sound", ws)()

		attaches.Success(r, audit.AudioAttach, "vm sound attached", fields)

		listener := sound.Listen(vncaudio.Target{Experiment: exp, VM: name, Endpoint: info.Endpoint()})
		defer listener.Close()

		sendVMAudio(ws, listener.Messages(), keepalive)
	}).ServeHTTP(w, r)

	return nil
}

// sendVMAudio sends the settings and then the messages to ws, and an empty message each time that nothing was sent for
// keepalive. It closes ws and returns when messages closes, a write fails, or the browser closes ws.
func sendVMAudio(ws *websocket.Conn, messages <-chan []byte, keepalive time.Duration) {
	done := make(chan struct{})

	// a browser that closes ws shows only as the end of a read while the VM is silent
	go func() {
		defer close(done)

		_, _ = io.Copy(io.Discard, ws)
	}()

	defer func() {
		// the deadline of the last message can have passed
		_ = ws.SetWriteDeadline(time.Now().Add(vmAudioWriteTimeout))
		_ = ws.Close()

		<-done
	}()

	send := func(message any) error {
		_ = ws.SetWriteDeadline(time.Now().Add(vmAudioWriteTimeout))

		if err := websocket.Message.Send(ws, message); err != nil {
			return err
		}

		// the reader goroutine answers a ping with a write of its own
		_ = ws.SetWriteDeadline(time.Time{})

		return nil
	}

	if err := send(vncaudio.Settings); err != nil {
		return
	}

	idle := time.NewTimer(keepalive)
	defer idle.Stop()

	for {
		var message []byte

		select {
		case <-done:
			return
		case next, ok := <-messages:
			if !ok {
				return
			}

			message = next
		case <-idle.C:
			message = []byte{}
		}

		if err := send(message); err != nil {
			return
		}

		idle.Reset(keepalive)
	}
}

// soundDevice is the VM's sound device, or "" for none.
func soundDevice(info mm.VNCInfo) string {
	if info.Sound == "none" {
		return ""
	}

	return info.Sound
}
