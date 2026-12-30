package vncaudio

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"phenix/util/plog/plogtest"
	"phenix/web/lifecycle"
	"phenix/web/vncaudio/vncaudiotest"
)

const (
	// testWait bounds each wait for an event.
	testWait = 5 * time.Second

	// testGrace is a grace that a test waits for.
	testGrace = 50 * time.Millisecond
)

// newTestManager is a manager whose packets are the first sample of each frame.
func newTestManager(grace time.Duration) *Manager {
	return NewManager(Options{
		Grace:       grace,
		DialTimeout: testWait,
		NewEncoder:  func() (Encoder, error) { return &plainEncoder{}, nil },
	})
}

// targetOf is a VM whose VNC server is at endpoint.
func targetOf(endpoint string) Target {
	return Target{Experiment: "exp", VM: "vm", Endpoint: endpoint}
}

// listen adds a listener that closes when the test ends.
func listen(t *testing.T, m *Manager, target Target) *Listener {
	t.Helper()

	l := m.Listen(target)
	t.Cleanup(l.Close)

	return l
}

// frameOf is the PCM of a frame whose samples are all value.
func frameOf(value int16) []byte {
	return pcmOf(slices.Repeat([]int16{value}, frameSamples))
}

// receive is the next message of the listener.
func receive(t *testing.T, l *Listener) []byte {
	t.Helper()

	select {
	case m, ok := <-l.Messages():
		if !ok {
			t.Fatal("the listener's channel is closed, want a message")
		}

		return m
	case <-time.After(testWait):
		t.Fatal("the listener got no message")

		return nil
	}
}

// valueOf is the sample in a message of a plainEncoder.
func valueOf(message []byte) int16 {
	return int16(binary.BigEndian.Uint16(message[timestampSize:]))
}

// waitEnded waits until the listener's channel is closed.
func waitEnded(t *testing.T, l *Listener) {
	t.Helper()

	timeout := time.After(testWait)

	for {
		select {
		case _, ok := <-l.Messages():
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("the listener's channel is still open")
		}
	}
}

// Two listeners of a VM share one connection and get the same messages. The time of a message is between the send of
// its sound and its arrival. Another VNC endpoint, such as that of a recovered VM, gets a connection of its own.
func TestManagerSharesOneCapture(t *testing.T) {
	t.Parallel()

	var (
		vm        = vncaudiotest.Start(t)
		recovered = vncaudiotest.Start(t)
		m         = newTestManager(time.Minute)
		first     = listen(t, m, targetOf(vm.Endpoint()))
		second    = listen(t, m, targetOf(vm.Endpoint()))
		client    = vm.Next(t)
	)

	for value := range int16(3) {
		sent := time.Now().Truncate(time.Microsecond)

		client.Data(t, frameOf(value))

		a, b := receive(t, first), receive(t, second)
		if diff := cmp.Diff(a, b); diff != "" {
			t.Errorf("messages of 2 listeners mismatch (-first +second):\n%s", diff)
		}

		if got := valueOf(a); got != value {
			t.Errorf("message %d has the sample %d, want %d", value, got, value)
		}

		if at, now := timeOf(a), time.Now(); at.Before(sent) || at.After(now) {
			t.Errorf("message %d has the time %v, want %v to %v", value, at, sent, now)
		}
	}

	if got := vm.Accepted(); got != 1 {
		t.Errorf("connections of 2 listeners = %d, want 1", got)
	}

	other := listen(t, m, targetOf(recovered.Endpoint()))

	recovered.Next(t).Data(t, frameOf(9))

	if got := valueOf(receive(t, other)); got != 9 {
		t.Errorf("message from the other endpoint has the sample %d, want 9", got)
	}
}

// The end of a sound sends its partial frame at once.
func TestManagerSendsTailAtEnd(t *testing.T) {
	t.Parallel()

	vm := vncaudiotest.Start(t)
	l := listen(t, newTestManager(time.Minute), targetOf(vm.Endpoint()))
	client := vm.Next(t)

	client.Begin(t)
	client.Data(t, pcmOf([]int16{7, 7}))
	client.End(t)

	if got := valueOf(receive(t, l)); got != 7 {
		t.Errorf("message of the tail has the sample %d, want 7", got)
	}
}

// A listener that comes within the grace uses the connection of the last one, and an idle timer that fires too late
// does not end the capture under it. The connection closes when nobody listened for the grace.
func TestManagerGrace(t *testing.T) {
	t.Parallel()

	t.Run("a listener within the grace", func(t *testing.T) {
		t.Parallel()

		vm := vncaudiotest.Start(t)
		m := newTestManager(time.Minute)
		target := targetOf(vm.Endpoint())

		first := listen(t, m, target)
		client := vm.Next(t)

		first.Close()
		first.Close()

		m.mu.Lock()
		c := m.captures[target]
		stale := c.idleGen
		m.mu.Unlock()

		second := listen(t, m, target)

		// what a timer does that was stopped after it fired
		m.expire(c, stale)

		client.Data(t, frameOf(5))

		if got := valueOf(receive(t, second)); got != 5 {
			t.Errorf("message after the first listener left has the sample %d, want 5", got)
		}

		if got := vm.Accepted(); got != 1 {
			t.Errorf("connections = %d, want 1", got)
		}

		if _, ok := <-first.Messages(); ok {
			t.Error("the closed listener got a message, want a closed channel")
		}
	})

	t.Run("no listener for the grace", func(t *testing.T) {
		t.Parallel()

		vm := vncaudiotest.Start(t)
		m := newTestManager(testGrace)
		target := targetOf(vm.Endpoint())

		first, second := listen(t, m, target), listen(t, m, target)
		client := vm.Next(t)

		first.Close()

		m.mu.Lock()

		if c := m.captures[target]; c == nil || c.idle != nil {
			t.Error("the grace started with a listener left, want it to start when the last one leaves")
		}

		m.mu.Unlock()

		left := time.Now()

		second.Close()
		client.WaitClosed(t)

		if got := time.Since(left); got < testGrace {
			t.Errorf("the connection closed %v after the last listener left, want at least %v", got, testGrace)
		}

		// the VM has a new capture
		third := listen(t, m, targetOf(vm.Endpoint()))
		vm.Next(t).Data(t, frameOf(3))

		if got := valueOf(receive(t, third)); got != 3 {
			t.Errorf("message of the new capture has the sample %d, want 3", got)
		}
	})
}

// A listener that comes after the grace, but before the old capture has ended, gets a new capture, and the end of the
// old one does not remove the new one.
func TestManagerListenBeforeOldCaptureEnds(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	vm := vncaudiotest.Start(t)
	target := targetOf(vm.Endpoint())
	m := NewManager(Options{
		Grace:       time.Minute,
		DialTimeout: testWait,
		NewEncoder: func() (Encoder, error) {
			// keeps the old capture from its end
			<-release

			return &plainEncoder{}, nil
		},
	})

	listen(t, m, target).Close()

	m.mu.Lock()
	old := m.captures[target]
	gen := old.idleGen
	m.mu.Unlock()

	// what the idle timer does after the grace
	m.expire(old, gen)

	l := listen(t, m, target)

	m.end(old)

	m.mu.Lock()
	current := m.captures[target]
	m.mu.Unlock()

	close(release)

	if l.capture == old {
		t.Fatal("the listener after the grace joined the canceled capture, want a new one")
	}

	if current != l.capture {
		t.Fatalf("capture of the VM after the end of the old one = %p, want the new one %p", current, l.capture)
	}

	vm.Next(t).Data(t, frameOf(6))

	if got := valueOf(receive(t, l)); got != 6 {
		t.Errorf("message of the new capture has the sample %d, want 6", got)
	}
}

// A listener that does not read loses the messages that its queue has no room for, and the other listener gets each
// message.
func TestManagerSlowListener(t *testing.T) {
	t.Parallel()

	const sent = 3 * queueSize

	vm := vncaudiotest.Start(t)
	m := newTestManager(time.Minute)
	slow, fast := listen(t, m, targetOf(vm.Endpoint())), listen(t, m, targetOf(vm.Endpoint()))
	client := vm.Next(t)

	for value := range int16(sent) {
		client.Data(t, frameOf(value))

		if got := valueOf(receive(t, fast)); got != value {
			t.Fatalf("message %d of the listener that reads has the sample %d, want %d", value, got, value)
		}
	}

	slow.Close()

	var got []int16
	for message := range slow.Messages() {
		got = append(got, valueOf(message))
	}

	want := make([]int16, 0, queueSize)
	for value := range int16(queueSize) {
		want = append(want, value)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("messages of the listener that does not read mismatch (-want +got):\n%s", diff)
	}
}

// listenTCP listens on a local port until the test ends.
func listenTCP(t *testing.T) *net.TCPListener {
	t.Helper()

	l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatalf("listening on a local port: %v", err)
	}

	t.Cleanup(func() { _ = l.Close() })

	return l
}

// accept is the next client of l, which it does not answer.
func accept(t *testing.T, l *net.TCPListener) net.Conn {
	t.Helper()

	_ = l.SetDeadline(time.Now().Add(testWait))

	conn, err := l.Accept()
	if err != nil {
		t.Fatalf("accepting the client: %v", err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

// The time for the dial and the handshake does not limit the silence after them.
func TestManagerSilenceAfterHandshake(t *testing.T) {
	t.Parallel()

	const dialTimeout = 500 * time.Millisecond

	vm := vncaudiotest.Start(t)
	m := NewManager(Options{
		Grace:       time.Minute,
		DialTimeout: dialTimeout,
		NewEncoder:  func() (Encoder, error) { return &plainEncoder{}, nil },
	})
	l := listen(t, m, targetOf(vm.Endpoint()))
	client := vm.Next(t)

	select {
	case message, ok := <-l.Messages():
		t.Fatalf("the listener of a silent VM got the message %v (channel open: %t), want nothing", message, ok)
	case <-time.After(2 * dialTimeout):
	}

	client.Data(t, frameOf(4))

	if got := valueOf(receive(t, l)); got != 4 {
		t.Errorf("message after the silence has the sample %d, want 4", got)
	}
}

// Whatever ends the capture of a VM closes the channel of its listener, and the next listener connects again. The end
// is logged one time, as a warning when the VNC server is not one that phenix can use.
func TestManagerEnds(t *testing.T) {
	logs := plogtest.Capture(t)

	tests := map[string]struct {
		// start gives the endpoint of the VM, and what ends a capture after it connected.
		start func(t *testing.T) (string, func())
		// encoder is the error of NewEncoder.
		encoder error
		// dialTimeout is testWait when zero.
		dialTimeout time.Duration
		level       string
	}{
		"a refused dial": {
			start: func(t *testing.T) (string, func()) {
				t.Helper()

				l := listenTCP(t)
				_ = l.Close()

				return l.Addr().String(), func() {}
			},
			level: "WARN",
		},
		"a server that does not answer the handshake": {
			start: func(t *testing.T) (string, func()) {
				t.Helper()

				l := listenTCP(t)

				return l.Addr().String(), func() { accept(t, l) }
			},
			dialTimeout: 200 * time.Millisecond,
			level:       "WARN",
		},
		"a server that closes the connection before the handshake": {
			start: func(t *testing.T) (string, func()) {
				t.Helper()

				l := listenTCP(t)

				return l.Addr().String(), func() { _ = accept(t, l).Close() }
			},
			level: "WARN",
		},
		"a server that closes the connection": {
			start: func(t *testing.T) (string, func()) {
				t.Helper()

				vm := vncaudiotest.Start(t)

				return vm.Endpoint(), func() { vm.Next(t).Close() }
			},
			level: "DEBUG",
		},
		"a server that sends an unknown message": {
			start: func(t *testing.T) (string, func()) {
				t.Helper()

				vm := vncaudiotest.Start(t)

				return vm.Endpoint(), func() { vm.Next(t).Send(t, []byte{1}) }
			},
			level: "WARN",
		},
		"no encoder": {
			start:   func(*testing.T) (string, func()) { return "127.0.0.1:1", func() {} },
			encoder: errors.New("no encoder"),
			level:   "WARN",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			dialTimeout := tc.dialTimeout
			if dialTimeout == 0 {
				dialTimeout = testWait
			}

			endpoint, end := tc.start(t)
			m := NewManager(Options{
				Grace:       time.Minute,
				DialTimeout: dialTimeout,
				NewEncoder:  func() (Encoder, error) { return &plainEncoder{}, tc.encoder },
			})

			for range 2 {
				logs.Take(t, nil)

				l := listen(t, m, targetOf(endpoint))
				end()
				waitEnded(t, l)

				ended := logs.Take(t, plogtest.Message("VM sound capture ended"))
				if len(ended) != 1 || ended[0]["level"] != tc.level || ended[0]["endpoint"] != endpoint {
					t.Errorf("records of the end of the capture = %v, want one of %s at level %s", ended, endpoint, tc.level)
				}
			}

			m.mu.Lock()
			defer m.mu.Unlock()

			if len(m.captures) != 0 {
				t.Errorf("captures after the end = %d, want 0", len(m.captures))
			}
		})
	}
}

// panicEncoder is an encoder that panics.
type panicEncoder struct{}

func (panicEncoder) Encode([]int16, []byte) (int, error) {
	panic("no packet")
}

// A panic in the capture of a VM ends only that capture, is logged as an error, and the next listener connects again.
func TestManagerEncoderPanic(t *testing.T) {
	logs := plogtest.Capture(t)
	vm := vncaudiotest.Start(t)
	m := NewManager(Options{
		Grace:       time.Minute,
		DialTimeout: testWait,
		NewEncoder:  func() (Encoder, error) { return panicEncoder{}, nil },
	})

	for range 2 {
		l := listen(t, m, targetOf(vm.Endpoint()))
		client := vm.Next(t)

		client.Data(t, frameOf(1))
		waitEnded(t, l)
		client.WaitClosed(t)

		ended := logs.Take(t, plogtest.Message("VM sound capture ended"))
		if len(ended) != 1 || ended[0]["level"] != "ERROR" {
			t.Errorf("records of the end of a capture that panicked = %v, want one at level ERROR", ended)
		}
	}

	if got := vm.Accepted(); got != 2 {
		t.Errorf("connections of 2 listeners, each after a panic = %d, want 2", got)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.captures) != 0 {
		t.Errorf("captures after a panic = %d, want 0", len(m.captures))
	}
}

// The stop of the server ends each capture, and the lifecycle waits for it.
func TestManagerStopsAtShutdown(t *testing.T) {
	lifecycle.Start()
	t.Cleanup(lifecycle.Start)

	vm := vncaudiotest.Start(t)
	l := listen(t, newTestManager(time.Minute), targetOf(vm.Endpoint()))
	client := vm.Next(t)

	lifecycle.Stop()
	waitEnded(t, l)
	client.WaitClosed(t)

	ctx, cancel := context.WithTimeout(t.Context(), testWait)
	defer cancel()

	if open := lifecycle.Wait(ctx); open != nil {
		t.Errorf("lifecycle.Wait() after the stop = %v, want nil", open)
	}
}

// The zero value of the options has the defaults of the design.
func TestNewManagerDefaults(t *testing.T) {
	t.Parallel()

	m := NewManager(Options{})

	if m.grace != 5*time.Second || m.dialTimeout != 5*time.Second {
		t.Errorf("NewManager() grace = %v, dial timeout = %v, want 5s and 5s", m.grace, m.dialTimeout)
	}

	encoder, err := m.newEncoder()
	if err != nil {
		t.Fatalf("the default encoder error = %v", err)
	}

	if n, err := encoder.Encode(make([]int16, frameSamples), make([]byte, maxPacketSize)); err != nil || n < 1 {
		t.Errorf("the default encoder gave %d bytes and the error %v for a frame, want a packet", n, err)
	}
}
