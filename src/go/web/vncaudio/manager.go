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

	// queueSize is how many messages can wait for a listener: 200 ms of sound. A listener further behind than that
	// loses messages.
	queueSize = 20
)

// errPanic marks the error of a capture that panicked.
var errPanic = errors.New("the capture panicked")

// Target is a VM whose sound a listener wants. A VM's VNC port changes when the VM is recovered, so a listener that
// looks the endpoint up again gets a new capture.
type Target struct {
	Experiment, VM string
	// Endpoint is the VM's VNC server as host:port.
	Endpoint string
}

// Options configures a [Manager]. The zero value gives the defaults.
type Options struct {
	// Grace is how long a capture keeps running after its last listener leaves, 5 seconds when zero.
	Grace time.Duration
	// DialTimeout bounds the dial and the VNC handshake together, 5 seconds when zero.
	DialTimeout time.Duration
	// NewEncoder makes the encoder for a capture. When nil, that's Opus in 48 kHz stereo at 96 kbit/s.
	NewEncoder func() (Encoder, error)
}

// Manager captures the sound of the VMs that have listeners.
type Manager struct {
	grace       time.Duration
	dialTimeout time.Duration
	newEncoder  func() (Encoder, error)

	// mu guards captures and the fields of each capture and listener. It's held whenever a listener's channel is sent
	// on, added, removed or closed, so nothing sends on a closed one.
	mu       sync.Mutex
	captures map[Target]*capture
}

// capture is a VM's one VNC connection and encoder.
type capture struct {
	target Target
	// cancel ends the capture.
	cancel    context.CancelFunc
	listeners map[*Listener]struct{}
	idle      *time.Timer
	// idleGen tells a stale idle timer (one stopped after it fired) to do nothing.
	idleGen int
}

// Listener receives the sound of one VM.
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

// Listen adds a listener for the sound of t, starting the capture if it's the first one. It doesn't wait for the
// connection: a capture that can't connect closes the listener's channel. Close the listener when you're done with it.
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

// Messages returns the binary messages of the VM's sound (see [Settings]). A VM's listeners share the bytes of each
// message, so don't modify them. The channel is closed when the capture or the listener ends.
func (l *Listener) Messages() <-chan []byte {
	return l.messages
}

// Close removes the listener. When a VM's last listener leaves, the capture's grace period starts. Calling Close
// again, or after the capture ended, is safe.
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

	// log first, so the end is in the log by the time a listener sees it
	logEnd(ctx, c.target, err)

	m.end(c)
}

// capture sends the sound of c's VM to its listeners. The error is never nil. A panic comes back as an error, so it
// ends only this capture and not the server.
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

// send queues message for each listener. A listener whose queue is full misses it, without holding up the others.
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

// end forgets c, so the next Listen starts a new capture, and closes its listeners' channels.
func (m *Manager) end(c *capture) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.forgetLocked(c)
	c.stopIdleLocked()

	for l := range c.listeners {
		c.removeLocked(l)
	}
}

// forgetLocked removes c, unless a newer capture of the VM has taken its place.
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

// expire cancels c if it still has no listener. It forgets c right away, so a listener that shows up before c has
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

// logEnd logs why the capture of t ended. A panic is an error. A cancel, or a connection that closed after the
// handshake, is only debug, because a VM that stops closes its connection. Anything else is a warning.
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

// connectionClosed reports whether err, from a read, means that one side closed the connection.
func connectionClosed(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET)
}
