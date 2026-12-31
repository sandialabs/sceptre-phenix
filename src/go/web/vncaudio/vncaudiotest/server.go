// Package vncaudiotest is a fake VNC server with QEMU's audio extension, for testing code that listens to a VM's
// sound. Like net/http/httptest, only tests import it.
package vncaudiotest

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

const (
	// wait is the longest that a test waits for the client.
	wait = 5 * time.Second

	// maxClients is more connections than any test makes.
	maxClients = 64

	qemuMessage = 255
	audio       = 1
	audioEnd    = 0
	audioBegin  = 1
	audioData   = 2
)

// What a client that wants only the sound sends during the handshake.
const (
	version = "RFB 003.008\n"

	setup = "\x02\x00\x00\x01\xff\xff\xfe\xfd" + // SetEncodings: the QEMU audio pseudo-encoding, -259
		"\xff\x01\x00\x02\x03\x02\x00\x00\xbb\x80" + // the format: signed 16-bit, 2 channels, 48000 Hz
		"\xff\x01\x00\x00" // enable
)

// Server is a VM's fake VNC server on a local port.
type Server struct {
	listener *net.TCPListener
	clients  chan *Client
	serving  sync.WaitGroup

	mu       sync.Mutex
	accepted []net.Conn
	stopped  bool
}

// Client is a connection that asked for the VM's sound.
type Client struct {
	conn   net.Conn
	closed chan struct{}
}

// Start serves until the test ends.
func Start(tb testing.TB) *Server {
	tb.Helper()

	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0, Zone: ""})
	if err != nil {
		tb.Fatalf("listening for the fake VNC server: %v", err)
	}

	s := &Server{
		listener: listener, clients: make(chan *Client, maxClients), serving: sync.WaitGroup{},
		mu: sync.Mutex{}, accepted: nil, stopped: false,
	}

	s.serving.Go(func() { s.serve(tb) })
	tb.Cleanup(s.stop)

	return s
}

// Endpoint returns the server's address as host:port.
func (s *Server) Endpoint() string {
	return s.listener.Addr().String()
}

// Port returns the server's port on 127.0.0.1.
func (s *Server) Port() int {
	addr, _ := s.listener.Addr().(*net.TCPAddr)

	return addr.Port
}

// Accepted returns how many connections the server has accepted.
func (s *Server) Accepted() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.accepted)
}

// Next waits for the next client that asks for the sound.
func (s *Server) Next(tb testing.TB) *Client {
	tb.Helper()

	select {
	case c := <-s.clients:
		return c
	case <-time.After(wait):
		tb.Fatal("no client asked the fake VNC server for the sound")

		return nil
	}
}

// Data sends pcm, signed 16-bit little-endian samples, as one chunk.
func (c *Client) Data(tb testing.TB, pcm []byte) {
	tb.Helper()

	chunk := binary.BigEndian.AppendUint32([]byte{qemuMessage, audio, 0, audioData}, uint32(len(pcm))) //nolint:gosec // short
	c.Send(tb, append(chunk, pcm...))
}

// Begin says that the guest started playing sound.
func (c *Client) Begin(tb testing.TB) {
	tb.Helper()
	c.Send(tb, []byte{qemuMessage, audio, 0, audioBegin})
}

// End says that the guest stopped playing sound.
func (c *Client) End(tb testing.TB) {
	tb.Helper()
	c.Send(tb, []byte{qemuMessage, audio, 0, audioEnd})
}

// Send writes raw as is.
func (c *Client) Send(tb testing.TB, raw []byte) {
	tb.Helper()

	if _, err := c.conn.Write(raw); err != nil {
		tb.Fatalf("sending from the fake VNC server: %v", err)
	}
}

// Close closes the connection, as QEMU does when the VM ends.
func (c *Client) Close() {
	_ = c.conn.Close()
}

// WaitClosed waits for the connection to close.
func (c *Client) WaitClosed(tb testing.TB) {
	tb.Helper()

	select {
	case <-c.closed:
	case <-time.After(wait):
		tb.Fatal("the connection to the fake VNC server is still open")
	}
}

func (s *Server) serve(tb testing.TB) {
	tb.Helper()

	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}

		s.mu.Lock()
		s.accepted = append(s.accepted, conn)

		if s.stopped {
			_ = conn.Close()
		}
		s.mu.Unlock()

		s.serving.Go(func() { s.serveClient(tb, conn) })
	}
}

func (s *Server) serveClient(tb testing.TB, conn net.Conn) {
	tb.Helper()

	defer func() { _ = conn.Close() }()

	if err := handshake(conn); err != nil {
		// a client that hangs up mid-handshake is not a failure
		if errors.Is(err, errClient) {
			tb.Errorf("the client of the fake VNC server: %v", err)
		}

		return
	}

	c := &Client{conn: conn, closed: make(chan struct{})}
	defer close(c.closed)

	s.clients <- c

	_, _ = io.Copy(io.Discard, conn)
}

// stop closes every connection and waits for the goroutines to exit.
func (s *Server) stop() {
	_ = s.listener.Close()

	s.mu.Lock()
	s.stopped = true

	for _, conn := range s.accepted {
		_ = conn.Close()
	}
	s.mu.Unlock()

	s.serving.Wait()
}

// errClient marks a handshake error where the client sent the wrong bytes.
var errClient = errors.New("unexpected bytes")

// handshake takes a client up to the point where it gets the sound, and acks the audio extension as QEMU does.
func handshake(conn net.Conn) error {
	for _, step := range []struct{ send, want string }{
		{send: "RFB 003.008\n", want: version},
		{send: "\x01\x01", want: "\x01"},         // one security type, None
		{send: "\x00\x00\x00\x00", want: "\x01"}, // security OK; the client shares the VM
		{send: string(serverInit("QEMU (vm)")), want: setup},
		{send: "\x00\x00\x00\x01" + "\x00\x00\x00\x00\x00\x00\x00\x00" + "\xff\xff\xfe\xfd", want: ""},
	} {
		if _, err := io.WriteString(conn, step.send); err != nil {
			return fmt.Errorf("sending %q: %w", step.send, err)
		}

		got := make([]byte, len(step.want))
		if _, err := io.ReadFull(conn, got); err != nil {
			return fmt.Errorf("reading the answer to %q: %w", step.send, err)
		}

		if !bytes.Equal(got, []byte(step.want)) {
			return fmt.Errorf("%w: %q after %q, want %q", errClient, got, step.send, step.want)
		}
	}

	return nil
}

// serverInit builds the ServerInit message of a 640x480 screen.
func serverInit(name string) []byte {
	init := []byte{2, 128, 1, 224, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0}
	init = binary.BigEndian.AppendUint32(init, uint32(len(name))) //nolint:gosec // short

	return append(init, name...)
}
