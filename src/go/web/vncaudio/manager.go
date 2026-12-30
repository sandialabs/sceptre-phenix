package vncaudio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"syscall"
	"time"

	"phenix/util/plog"
	"phenix/web/lifecycle"
)

const (
	defaultGrace       = 5 * time.Second
	defaultDialTimeout = 5 * time.Second

	// queueSize is the number of messages that wait for a listener, 200 ms of sound. A listener that is further behind
	// loses messages.
	queueSize = 20
)

// errPanic is in the error of a capture that panicked.
var errPanic = errors.New("the capture panicked")

// Target is a VM whose sound a listener wants. The VNC port of a VM changes when the VM is recovered, so a listener
// that reads the endpoint again then gets a new capture.
type Target struct {
	Experiment, VM string
	// Endpoint is the VM's VNC server as host:port.
	Endpoint string
}

// Options are the settings of a [Manager]. The zero value has the defaults.
type Options struct {
	// Grace is how long a capture runs on after its last listener leaves, 5 seconds when zero.
	Grace time.Duration
	// DialTimeout bounds the dial and the VNC handshake together, 5 seconds when zero.
	DialTimeout time.Duration
	// NewEncoder makes the encoder of a capture, and gives Opus in 48 kHz stereo at 96 kbit/s when nil.
	NewEncoder func() (Encoder, error)
}

// Manager captures the sound of the VMs that have listeners.
type Manager struct {
	grace       time.Duration
	dialTimeout time.Duration
	newEncoder  func() (Encoder, error)

	// mu guards captures and the fields of each capture and listener. It is held for each send, add, remove and close of
	// a listener's channel, so nothing sends on a closed one.
	mu       sync.Mutex
	captures map[Target]*capture
}

// capture is the one VNC connection and encoder of a VM.
type capture struct {
	target Target
	// cancel ends the capture.
	cancel    context.CancelFunc
	listeners map[*Listener]struct{}
	idle      *time.Timer
	// idleGen tells a stale idle timer, one stopped too late, to do nothing.
	idleGen int
}

// Listener gets the sound of one VM.
type Listener struct {
	manager  *Manager
	capture  *capture
	messages chan []byte
}

// NewManager returns a manager with no captures.
func NewManager(o Options) *Manager {
	if o.Grace == 0 {
		o.Grace = defaultGrace
	}

	if o.DialTimeout == 0 {
		o.DialTimeout = defaultDialTimeout
	}

	if o.NewEncoder == nil {
		o.NewEncoder = func() (Encoder, error) { return newOpusEncoder() }
	}

	return &Manager{
		grace:       o.Grace,
		dialTimeout: o.DialTimeout,
		newEncoder:  o.NewEncoder,
		mu:          sync.Mutex{},
		captures:    make(map[Target]*capture),
	}
}

// Listen adds a listener to the sound of t, and starts the capture when it is the first one. It does not wait for the
// connection: a capture that cannot connect closes the listener's channel. Close the listener when it is not needed.
func (m *Manager) Listen(t Target) *Listener {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.captures[t]
	if !ok {
		ctx, cancel := context.WithCancel(context.Background())

		c = &capture{target: t, cancel: cancel, listeners: make(map[*Listener]struct{}), idle: nil, idleGen: 0}
		m.captures[t] = c

		go m.run(ctx, c)
	}

	c.stopIdleLocked()

	l := &Listener{manager: m, capture: c, messages: make(chan []byte, queueSize)}
	c.listeners[l] = struct{}{}

	return l
}

// Messages gives the binary messages of the VM's sound (see [Settings]). The listeners of a VM share the bytes of a
// message, so do not change them. The channel is closed when the capture or the listener ends.
func (l *Listener) Messages() <-chan []byte {
	return l.messages
}

// Close removes the listener. The last listener of a VM to leave starts the grace period of the capture. It is safe
// to call Close again, and after the capture ended.
func (l *Listener) Close() {
	l.manager.mu.Lock()
	defer l.manager.mu.Unlock()

	if _, ok := l.capture.listeners[l]; !ok {
		return
	}

	l.capture.removeLocked(l)

	if len(l.capture.listeners) == 0 {
		l.manager.armIdleLocked(l.capture)
	}
}

// run captures the sound of c's VM until the capture fails, c is canceled, or the server stops.
func (m *Manager) run(ctx context.Context, c *capture) {
	defer c.cancel()

	ctx, release := lifecycle.WithStop(ctx, "VM sound capture")
	defer release()

	err := m.capture(ctx, c)

	// first, so that the end is logged by the time a listener sees it
	logEnd(ctx, c.target, err)

	m.end(c)
}

// capture sends the sound of c's VM to its listeners. The error is never nil. A panic is an error, so that it ends only
// this capture and not the server.
func (m *Manager) capture(ctx context.Context, c *capture) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%w: %v", errPanic, p)
		}
	}()

	encoder, err := m.newEncoder()
	if err != nil {
		return err
	}

	return readSound(ctx, c.target.Endpoint, m.dialTimeout, newFramer(encoder, func(message []byte) { m.send(c, message) }))
}

// send queues message for each listener. A listener whose queue is full loses it, and delays no other listener.
func (m *Manager) send(c *capture, message []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for l := range c.listeners {
		select {
		case l.messages <- message:
		default:
		}
	}
}

// end forgets c, so that the next Listen starts a new capture, and closes the channels of its listeners.
func (m *Manager) end(c *capture) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.forgetLocked(c)
	c.stopIdleLocked()

	for l := range c.listeners {
		c.removeLocked(l)
	}
}

// forgetLocked removes c, unless a newer capture of the VM has its place.
func (m *Manager) forgetLocked(c *capture) {
	if m.captures[c.target] == c {
		delete(m.captures, c.target)
	}
}

func (m *Manager) armIdleLocked(c *capture) {
	c.stopIdleLocked()

	gen := c.idleGen
	c.idle = time.AfterFunc(m.grace, func() { m.expire(c, gen) })
}

// expire cancels c if still nothing listens to it. It forgets c at once, so that a listener that comes before c has
// ended gets a new capture.
func (m *Manager) expire(c *capture, gen int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if gen != c.idleGen {
		return
	}

	m.forgetLocked(c)
	c.cancel()
}

func (c *capture) stopIdleLocked() {
	c.idleGen++

	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
}

func (c *capture) removeLocked(l *Listener) {
	delete(c.listeners, l)
	close(l.messages)
}

// logEnd logs why the capture of t ended: as an error when it panicked, as a warning when the capture could not start or
// did not understand the VNC server, and else for debugging, because a VM that stops closes its connection.
func logEnd(ctx context.Context, t Target, err error) {
	log := plog.Warn

	switch {
	case errors.Is(err, errPanic):
		log = plog.Error
	case ctx.Err() != nil || (!errors.Is(err, errConnect) && connectionClosed(err)):
		log = plog.Debug
	}

	log(plog.TypeSystem, "VM sound capture ended", "exp", t.Experiment, "vm", t.VM, "endpoint", t.Endpoint, "err", err)
}

// connectionClosed reports whether err, from a read, says that one side closed the connection.
func connectionClosed(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET)
}
