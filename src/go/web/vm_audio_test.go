package web

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/gorilla/mux"
	gwebsocket "github.com/gorilla/websocket"
	"golang.org/x/net/websocket"

	"phenix/util/mm"
	"phenix/util/plog/plogtest"
	"phenix/util/polltest"
	"phenix/web/audit"
	"phenix/web/lifecycle"
	"phenix/web/middleware"
	"phenix/web/vncaudio"
	"phenix/web/vncaudio/vncaudiotest"
)

const (
	// vmAudioPath is the sound websocket route of test-vm in test-experiment.
	vmAudioPath = "/api/v1/experiments/test-experiment/vms/test-vm/audio/ws"

	// vmAudioTestWait bounds each wait for a message.
	vmAudioTestWait = 5 * time.Second
)

// useSoundVM makes minimega give a VM with a sound device for every VM, and returns its VNC server.
func useSoundVM(t *testing.T) *vncaudiotest.Server {
	t.Helper()

	vm := vncaudiotest.Start(t)
	useTestMM(t, &testMM{vnc: mm.VNCInfo{
		Host: "127.0.0.1", Port: vm.Port(), VGA: "std", Sound: "hda", SoundSupport: mm.SoundSupportYes,
	}})

	return vm
}

// testVMSound is a manager of captures that end soon after the last listener leaves.
func testVMSound() *vncaudio.Manager {
	return vncaudio.NewManager(vncaudio.Options{Grace: 10 * time.Millisecond})
}

// dialVMAudio opens the sound websocket of vm in test-experiment as user, through a server of serveVMAudio. The
// websocket closes when the test ends.
func dialVMAudio(t *testing.T, attaches *audit.Repeats, keepalive time.Duration, user, vm string) *websocket.Conn {
	t.Helper()

	var (
		role  = testRole("vms/vnc", "get", "test-experiment/vm1", "test-experiment/vm2")
		sound = testVMSound()
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), middleware.ContextKeyRole, role)
		ctx = context.WithValue(ctx, middleware.ContextKeyUser, user)
		r = mux.SetURLVars(r.WithContext(ctx), map[string]string{"exp": "test-experiment", "name": vm})

		_ = serveVMAudio(w, r, attaches, sound, keepalive)
	}))
	t.Cleanup(srv.Close)

	return dialWebSocket(t, srv.URL, srv.URL)
}

// dialWebSocket opens the websocket at the http URL url until the test ends.
func dialWebSocket(t *testing.T, url, origin string) *websocket.Conn {
	t.Helper()

	ws, err := websocket.Dial("ws"+strings.TrimPrefix(url, "http"), "", origin)
	if err != nil {
		t.Fatalf("websocket.Dial(%s) error = %v", url, err)
	}

	t.Cleanup(func() { _ = ws.Close() })

	return ws
}

// wsMessage is a websocket message with its type.
type wsMessage struct {
	Binary bool
	Data   string
}

// receiveWS is the next message of ws.
func receiveWS(t *testing.T, ws *websocket.Conn) wsMessage {
	t.Helper()

	codec := websocket.Codec{Unmarshal: func(data []byte, payloadType byte, v any) error {
		m, ok := v.(*wsMessage)
		if !ok {
			return fmt.Errorf("receiving into a %T", v)
		}

		*m = wsMessage{Binary: payloadType == websocket.BinaryFrame, Data: string(data)}

		return nil
	}}

	_ = ws.SetReadDeadline(time.Now().Add(vmAudioTestWait))

	var m wsMessage
	if err := codec.Receive(ws, &m); err != nil {
		t.Fatalf("receiving a message of the sound websocket: %v", err)
	}

	return m
}

// wantSettings fails the test unless the next message of ws is the settings of the sound, as text.
func wantSettings(t *testing.T, ws *websocket.Conn) {
	t.Helper()

	want := wsMessage{Data: `{"codec":"opus","sampleRate":48000,"channels":2,"frameMs":10}`}
	if diff := cmp.Diff(want, receiveWS(t, ws)); diff != "" {
		t.Fatalf("first message of the sound websocket mismatch (-want +got):\n%s", diff)
	}
}

// The sound websocket sends the settings at once as text. Each frame of the VM's sound is then a binary message of the
// time that it arrived and an Opus packet of 10 ms.
func TestVMAudioWebSocket(t *testing.T) {
	vm := useSoundVM(t)
	server := serveAs(t, "alice", testRole("vms/vnc", "get", "test-experiment/test-vm")).URL
	ws := dialWebSocket(t, server+vmAudioPath, server)

	wantSettings(t, ws)

	sent := time.Now()

	vm.Next(t).Data(t, make([]byte, 1920))

	got := receiveWS(t, ws)
	if !got.Binary || len(got.Data) <= 8 {
		t.Fatalf("message of a frame = %+v, want a binary one of 8 bytes and a packet", got)
	}

	if at := time.UnixMicro(int64(binary.BigEndian.Uint64([]byte(got.Data)))); at.Before(sent.Truncate(time.Microsecond)) ||
		at.After(time.Now()) {
		t.Errorf("time of the frame = %v, want from %v to now", at, sent)
	}

	// the table of contents byte of RFC 6716: CELT, fullband, 10 ms (configuration 30), one frame
	if toc := got.Data[8]; toc>>3 != 30 || toc&3 != 0 {
		t.Errorf("first byte of the packet = %08b, want configuration 30 and one frame", toc)
	}
}

// With no sound, the websocket sends empty binary messages.
func TestVMAudioWebSocketKeepalive(t *testing.T) {
	useSoundVM(t)

	ws := dialVMAudio(t, testVNCAttaches(new(atomic.Int64)), 10*time.Millisecond, "alice", "vm1")

	wantSettings(t, ws)

	for range 2 {
		if diff := cmp.Diff(wsMessage{Binary: true}, receiveWS(t, ws)); diff != "" {
			t.Errorf("message of a silent VM mismatch (-want +got):\n%s", diff)
		}
	}
}

func TestVMAudioTimes(t *testing.T) {
	t.Parallel()

	if vmAudioKeepalive != 15*time.Second {
		t.Errorf("vmAudioKeepalive = %v, want 15s", vmAudioKeepalive)
	}

	if vmAudioWriteTimeout != 5*time.Second {
		t.Errorf("vmAudioWriteTimeout = %v, want 5s", vmAudioWriteTimeout)
	}
}

// dialSendVMAudio opens a websocket to a server that runs sendVMAudio with messages and keepalive. The channel closes
// when sendVMAudio returns.
func dialSendVMAudio(
	t *testing.T, messages <-chan []byte, keepalive time.Duration,
) (*websocket.Conn, <-chan struct{}) {
	t.Helper()

	returned := make(chan struct{})

	srv := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
		defer close(returned)

		sendVMAudio(ws, messages, keepalive)
	}))
	t.Cleanup(srv.Close)

	return dialWebSocket(t, srv.URL, srv.URL), returned
}

// A browser that stops reading ends the websocket after the write timeout.
func TestSendVMAudioWriteTimeout(t *testing.T) {
	t.Parallel()

	messages := make(chan []byte)
	_, returned := dialSendVMAudio(t, messages, time.Hour)

	message := make([]byte, 1<<20)
	timeout := time.After(3 * vmAudioWriteTimeout)

	for {
		select {
		case messages <- message:
		case <-returned:
			return
		case <-timeout:
			t.Fatalf("sendVMAudio() to a client that does not read is still running after %v", 3*vmAudioWriteTimeout)
		}
	}
}

// Each message starts the keepalive again, so no empty message comes while sound flows.
func TestSendVMAudioKeepaliveRestarts(t *testing.T) {
	const keepalive = 500 * time.Millisecond

	messages := make(chan []byte, 1)
	ws, _ := dialSendVMAudio(t, messages, keepalive)

	wantSettings(t, ws)

	for i := range 30 {
		messages <- []byte("sound")

		if diff := cmp.Diff(wsMessage{Binary: true, Data: "sound"}, receiveWS(t, ws)); diff != "" {
			t.Fatalf("message %d while sound flows mismatch (-want +got):\n%s", i, diff)
		}

		time.Sleep(keepalive / 10)
	}

	if diff := cmp.Diff(wsMessage{Binary: true}, receiveWS(t, ws)); diff != "" {
		t.Errorf("message after the sound mismatch (-want +got):\n%s", diff)
	}
}

// A ping gets its pong also when the write deadline of the last message has passed, and the websocket stays open.
func TestVMAudioWebSocketPingWhileSilent(t *testing.T) {
	vm := useSoundVM(t)
	server := serveAs(t, "alice", testRole("vms/vnc", "get", "test-experiment/test-vm")).URL

	ws, resp, err := gwebsocket.DefaultDialer.DialContext(
		t.Context(), "ws"+strings.TrimPrefix(server, "http")+vmAudioPath, http.Header{"Origin": {server}},
	)
	if err != nil {
		t.Fatalf("dialing the sound websocket: %v", err)
	}

	resp.Body.Close()
	t.Cleanup(func() { _ = ws.Close() })

	_ = ws.SetReadDeadline(time.Now().Add(vmAudioWriteTimeout + vmAudioTestWait))

	if _, settings, err := ws.ReadMessage(); err != nil || string(settings) != vncaudio.Settings {
		t.Fatalf("first message of the sound websocket = %q and the error %v, want %q", settings, err, vncaudio.Settings)
	}

	client := vm.Next(t)

	time.Sleep(vmAudioWriteTimeout + 100*time.Millisecond)

	// sound comes only after the pong, so no message renews the deadline before it
	ws.SetPongHandler(func(string) error {
		client.Data(t, make([]byte, 1920))

		return nil
	})

	if err := ws.WriteControl(gwebsocket.PingMessage, nil, time.Now().Add(vmAudioTestWait)); err != nil {
		t.Fatalf("sending a ping to the sound websocket: %v", err)
	}

	if _, message, err := ws.ReadMessage(); err != nil || len(message) <= 8 {
		t.Errorf("message after the pong = %d bytes and the error %v, want 8 bytes and a packet", len(message), err)
	}
}

// The server counts an open sound websocket, to close it and wait for it at shutdown.
func TestVMAudioWebSocketIsTracked(t *testing.T) {
	lifecycle.Start()
	t.Cleanup(lifecycle.Start)

	useSoundVM(t)

	open := func() int {
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()

		return lifecycle.Wait(ctx)["VM sound"]
	}

	ws := dialVMAudio(t, testVNCAttaches(new(atomic.Int64)), time.Hour, "alice", "vm1")

	wantSettings(t, ws)

	if got := open(); got != 1 {
		t.Errorf("tracked sound websockets while one is open = %d, want 1", got)
	}

	if err := ws.Close(); err != nil {
		t.Fatalf("closing the sound websocket: %v", err)
	}

	polltest.Until(t, "the closed sound websocket is not tracked", func() bool { return open() == 0 })
}

// The end of the VM's VNC server closes the websocket.
func TestVMAudioWebSocketVMEnds(t *testing.T) {
	vm := useSoundVM(t)
	ws := dialVMAudio(t, testVNCAttaches(new(atomic.Int64)), time.Hour, "alice", "vm1")

	wantSettings(t, ws)
	vm.Next(t).Close()

	_ = ws.SetReadDeadline(time.Now().Add(vmAudioTestWait))

	if n, err := ws.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("reading the sound websocket of a VM that ended = %d bytes and the error %v, want %v", n, err, io.EOF)
	}
}

// A browser that closes the websocket of a silent VM ends the capture after the grace.
func TestVMAudioWebSocketClosedByBrowser(t *testing.T) {
	vm := useSoundVM(t)
	ws := dialVMAudio(t, testVNCAttaches(new(atomic.Int64)), time.Hour, "alice", "vm1")

	wantSettings(t, ws)

	client := vm.Next(t)

	if err := ws.Close(); err != nil {
		t.Fatalf("closing the sound websocket: %v", err)
	}

	client.WaitClosed(t)
}

// The sound websocket is refused, before it opens, for a VM with no sound device, a VM that may have one because
// minimega did not say, a VM whose endpoint minimega cannot give, and while the server stops. It answers nothing to a
// client that has left.
func TestVMAudioWebSocketRefusals(t *testing.T) {
	var (
		role  = testRole("vms/vnc", "get", "test-experiment/test-vm")
		sound = mm.VNCInfo{Host: "127.0.0.1", Port: 1, Sound: "hda", SoundSupport: mm.SoundSupportYes}
	)

	tests := map[string]struct {
		vnc         mm.VNCInfo
		vncErr      error
		stopping    bool
		wantStatus  int
		wantMessage string
		wantAudited string // the error of the failure record, or "" for no record
	}{
		"no sound device": {
			vnc:         mm.VNCInfo{Host: "127.0.0.1", Port: 1, SoundSupport: mm.SoundSupportYes},
			wantStatus:  http.StatusConflict,
			wantMessage: "the VM has no sound device",
			wantAudited: "the VM has no sound device",
		},
		"the sound device none": {
			vnc:         mm.VNCInfo{Host: "127.0.0.1", Port: 1, Sound: "none", SoundSupport: mm.SoundSupportYes},
			wantStatus:  http.StatusConflict,
			wantMessage: "the VM has no sound device",
			wantAudited: "the VM has no sound device",
		},
		"an unknown sound option": {
			vnc:         mm.VNCInfo{Host: "127.0.0.1", Port: 1},
			wantStatus:  http.StatusConflict,
			wantMessage: "phenix does not know if the VM has a sound device",
			wantAudited: "phenix does not know if the VM has a sound device",
		},
		"no endpoint": {
			vncErr:      errors.New("vm not found"),
			wantStatus:  http.StatusBadRequest,
			wantMessage: "unable to get VNC endpoint",
			wantAudited: "vm not found",
		},
		"a server that stops": {
			vnc:         sound,
			stopping:    true,
			wantStatus:  http.StatusServiceUnavailable,
			wantMessage: lifecycle.Unavailable,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			useTestMM(t, &testMM{vnc: tc.vnc, vncErr: tc.vncErr})

			if tc.stopping {
				lifecycle.Start()
				lifecycle.Stop()
				t.Cleanup(lifecycle.Start)
			}

			events := captureAudit(t)
			attaches := testVNCAttaches(new(atomic.Int64))

			rec := vncServe(t.Context(), func(w http.ResponseWriter, r *http.Request) error {
				return serveVMAudio(w, r, attaches, testVMSound(), time.Hour)
			}, role, "")

			if rec.Code != tc.wantStatus {
				t.Errorf("GET vms/test-vm/audio/ws = %d, want %d", rec.Code, tc.wantStatus)
			}

			if got := errorMessage(t, rec.Code, rec.Body.String()); got != tc.wantMessage {
				t.Errorf("GET vms/test-vm/audio/ws message = %q, want %q", got, tc.wantMessage)
			}

			if tc.wantAudited != "" {
				wantAudit(t, events(), "audio-attach", "failure", map[string]any{
					"user.name": "alice", "phenix.experiment.name": "test-experiment", "phenix.vm.name": "test-vm",
					"error.message": tc.wantAudited,
				})
			}

			if got := countAudit(events(), "audio-attach", "success", nil); got != 0 {
				t.Errorf("audio-attach success records of a refusal = %d, want 0", got)
			}
		})
	}

	t.Run("a request that has left", func(t *testing.T) {
		useTestMM(t, &testMM{vncErr: fmt.Errorf("vnc: %w", context.Canceled)})

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		rec := vncServe(ctx, func(w http.ResponseWriter, r *http.Request) error {
			return serveVMAudio(w, r, testVNCAttaches(new(atomic.Int64)), testVMSound(), time.Hour)
		}, role, "")
		if rec.Body.Len() != 0 {
			t.Errorf("GET vms/test-vm/audio/ws whose client left wrote %q, want nothing", rec.Body.String())
		}
	})
}

// A user's failed sound attaches to one VM with one error are audited once a minute, and a VNC endpoint that minimega
// cannot give is then logged as an error; the rest are logged at debug level. Another error has its own record.
func TestVMAudioWebSocketFailureRateLimited(t *testing.T) {
	const (
		noVM     = "vm not found"
		noDevice = "the VM has no sound device"
	)

	var (
		role     = testRole("vms/vnc", "get", "test-experiment/test-vm")
		clock    = new(atomic.Int64)
		attaches = testVNCAttaches(clock)
		events   = captureAudit(t)
		logs     = plogtest.Capture(t)

		silent = mm.VNCInfo{Host: "127.0.0.1", Port: 1, SoundSupport: mm.SoundSupportYes}
	)

	serve := func(w http.ResponseWriter, r *http.Request) error {
		return serveVMAudio(w, r, attaches, testVMSound(), time.Hour)
	}

	steps := []struct {
		advance time.Duration
		vncErr  error // of minimega, or nil for a VM with no sound device
		err     string
		status  int
		want    int      // the failure records with err so far
		levels  []string // of the log records of the endpoint
	}{
		{vncErr: errors.New(noVM), err: noVM, status: http.StatusBadRequest, want: 1, levels: []string{"ERROR"}},
		{vncErr: errors.New(noVM), err: noVM, status: http.StatusBadRequest, want: 1, levels: []string{"DEBUG"}},
		{err: noDevice, status: http.StatusConflict, want: 1, levels: []string{}},
		{err: noDevice, status: http.StatusConflict, want: 1, levels: []string{}},
		{advance: vncFailureWindow, err: noDevice, status: http.StatusConflict, want: 2, levels: []string{}},
		{vncErr: errors.New(noVM), err: noVM, status: http.StatusBadRequest, want: 2, levels: []string{"ERROR"}},
	}

	for i, s := range steps {
		clock.Add(int64(s.advance))
		useTestMM(t, &testMM{vnc: silent, vncErr: s.vncErr})

		if rec := vncServe(t.Context(), serve, role, ""); rec.Code != s.status {
			t.Errorf("step %d: GET vms/test-vm/audio/ws = %d, want %d", i, rec.Code, s.status)
		}

		fields := map[string]any{"user.name": "alice", "phenix.vm.name": "test-vm", "error.message": s.err}
		if got := countAudit(events(), "audio-attach", "failure", fields); got != s.want {
			t.Errorf("step %d: audio-attach failure records of %q = %d, want %d", i, s.err, got, s.want)
		}

		logged := logs.Take(t, plogtest.Message("getting VNC endpoint for VM sound"))
		levels := make([]string, 0, len(logged))

		for _, record := range logged {
			level, _ := record["level"].(string)
			levels = append(levels, level)
		}

		if diff := cmp.Diff(s.levels, levels); diff != "" {
			t.Errorf("step %d: levels of the endpoint's log records mismatch (-want +got):\n%s", i, diff)
		}
	}
}

// A sound websocket refused for want of vms/vnc is audited, and does not connect to the VM.
func TestVMAudioWebSocketDenialIsAudited(t *testing.T) {
	vm := useSoundVM(t)
	server := serveAs(t, "alice", testRole("vms/vnc", "get", "test-experiment/other-vm")).URL
	events := captureAudit(t)

	resp := do(t, http.MethodGet, server+vmAudioPath, "")
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("GET vms/test-vm/audio/ws without vms/vnc get = %d, want %d: %s",
			resp.StatusCode, http.StatusForbidden, readBody(t, resp))
	}

	wantDenied(t, events(), "audio-attach")

	if got := vm.Accepted(); got != 0 {
		t.Errorf("connections to the VM of a refused websocket = %d, want 0", got)
	}
}

// A user's sound attaches to one VM are audited once each 5 minutes, because the UI connects again after a failure;
// another user or VM has its own record, and the first attach after the window counts those skipped.
func TestVMAudioWebSocketAttachAuditedOnceAWindow(t *testing.T) {
	useSoundVM(t)

	var (
		clock    = new(atomic.Int64)
		attaches = testVNCAttaches(clock)
		events   = captureAudit(t)
	)

	steps := []struct {
		advance  time.Duration
		user, vm string
		want     int // the user's success records of vm so far
	}{
		{user: "alice", vm: "vm1", want: 1},
		{user: "alice", vm: "vm1", want: 1},
		{user: "bob", vm: "vm1", want: 1},
		{user: "alice", vm: "vm2", want: 1},
		{advance: vncAttachWindow - time.Second, user: "alice", vm: "vm1", want: 1},
		{advance: time.Second, user: "alice", vm: "vm1", want: 2},
	}

	for i, s := range steps {
		clock.Add(int64(s.advance))

		// the settings come after the audit
		wantSettings(t, dialVMAudio(t, attaches, time.Hour, s.user, s.vm))

		fields := map[string]any{"user.name": s.user, "phenix.experiment.name": "test-experiment", "phenix.vm.name": s.vm}
		if got := countAudit(events(), "audio-attach", "success", fields); got != s.want {
			t.Errorf("step %d: %s's audio-attach success records of %s = %d, want %d", i, s.user, s.vm, got, s.want)
		}
	}

	// the attach after the window counts the 2 skipped
	wantAudit(t, events(), "audio-attach", "success", map[string]any{
		"user.name": "alice", "phenix.vm.name": "vm1", "phenix.suppressed": 2,
	})
}
