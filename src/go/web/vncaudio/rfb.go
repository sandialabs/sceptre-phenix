package vncaudio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"time"
)

// The parts of RFB 3.8 (RFC 6143) and of its QEMU audio extension that a client of only the sound needs. All integers
// are big endian.
const (
	versionSize = 12

	securityNone = 1

	// serverInitSize is the ServerInit message up to the name, whose length is its last 4 bytes.
	serverInitSize   = 24
	nameLengthOffset = 20

	messageFramebufferUpdate = 0
	messageBell              = 2
	messageServerCutText     = 3
	messageQEMU              = 255

	qemuAudio = 1

	audioEnd   = 0
	audioBegin = 1
	audioData  = 2

	// rectangleSize is a rectangle header, and rectangleEncodingOffset is where its encoding starts.
	rectangleSize           = 12
	rectangleEncodingOffset = 8

	// encodingQEMUAudio is the pseudo-encoding of the audio extension.
	encodingQEMUAudio = -259
)

// The largest lengths that the client takes from a server.
const (
	maxNameSize  = 64 << 10
	maxTextSize  = 16 << 20
	maxChunkSize = 1 << 20
)

var (
	// errProtocol is in each error for a message that the client does not know or refuses.
	errProtocol = errors.New("unexpected VNC message")

	// errConnect is in each error from the dial and the handshake with the VM's VNC server.
	errConnect = errors.New("connecting to the VM's VNC server")
)

// clientVersion and clientSetup are what the client sends that does not depend on the server.
//
//nolint:gochecknoglobals // constant messages
var (
	clientVersion = []byte("RFB 003.008\n")

	clientSetup = []byte{
		// SetEncodings: only encodingQEMUAudio
		2, 0, 0, 1, 0xFF, 0xFF, 0xFE, 0xFD,
		// the sample format: signed 16-bit, 2 channels, 48000 Hz
		messageQEMU, qemuAudio, 0, 2, 3, channels, 0, 0, 0xBB, 0x80,
		// enable
		messageQEMU, qemuAudio, 0, 0,
	}
)

// sink takes the sound that readMessages reads.
type sink interface {
	// data takes a chunk of PCM that arrived at the given time. The chunk is valid only during the call.
	data(chunk []byte, at time.Time) error
	// end says that the guest stopped its sound.
	end() error
}

// readSound connects to the VNC server at endpoint and gives its sound to out until the server closes the connection
// or ctx ends. The timeout covers the dial and the handshake together. The error is never nil.
func readSound(ctx context.Context, endpoint string, timeout time.Duration, out sink) error {
	deadline := time.Now().Add(timeout)
	dialer := &net.Dialer{Deadline: deadline} //nolint:exhaustruct // partial initialization

	conn, err := dialer.DialContext(ctx, "tcp", endpoint)
	if err != nil {
		return fmt.Errorf("%w: %w", errConnect, err)
	}

	defer func() { _ = conn.Close() }()

	// a closed connection ends a blocked read
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()

	_ = conn.SetDeadline(deadline)

	r := bufio.NewReader(conn)

	if err := handshake(r, conn); err != nil {
		return fmt.Errorf("%w: %w", errConnect, err)
	}

	// no read deadline from here on: a guest in silence sends nothing
	_ = conn.SetDeadline(time.Time{})

	return readMessages(r, out)
}

// handshake asks the VNC server for its sound, and shares the VM with its other VNC clients.
func handshake(r io.Reader, w io.Writer) error {
	version, err := read(r, versionSize)
	if err != nil {
		return fmt.Errorf("reading the RFB version: %w", err)
	}

	if !bytes.HasPrefix(version, []byte("RFB ")) {
		return fmt.Errorf("%w: RFB version %q", errProtocol, version)
	}

	if _, err := w.Write(clientVersion); err != nil {
		return fmt.Errorf("sending the RFB version: %w", err)
	}

	if err := authenticate(r, w); err != nil {
		return err
	}

	// ClientInit: a shared connection
	if _, err := w.Write([]byte{1}); err != nil {
		return fmt.Errorf("sending ClientInit: %w", err)
	}

	server, err := read(r, serverInitSize)
	if err != nil {
		return fmt.Errorf("reading ServerInit: %w", err)
	}

	size := binary.BigEndian.Uint32(server[nameLengthOffset:])
	if size > maxNameSize {
		return fmt.Errorf("%w: a desktop name of %d bytes", errProtocol, size)
	}

	if err := skip(r, int64(size)); err != nil {
		return fmt.Errorf("reading the desktop name: %w", err)
	}

	if _, err := w.Write(clientSetup); err != nil {
		return fmt.Errorf("asking for the sound: %w", err)
	}

	return nil
}

// authenticate chooses the security type None, the one that QEMU offers when the VM's VNC server has no password.
func authenticate(r io.Reader, w io.Writer) error {
	count, err := read(r, 1)
	if err != nil {
		return fmt.Errorf("reading the number of security types: %w", err)
	}

	types, err := read(r, int(count[0]))
	if err != nil {
		return fmt.Errorf("reading the security types: %w", err)
	}

	// an empty list is how a server refuses the connection
	if !slices.Contains(types, securityNone) {
		return fmt.Errorf("%w: security types %v without None", errProtocol, types)
	}

	if _, err := w.Write([]byte{securityNone}); err != nil {
		return fmt.Errorf("sending the security type: %w", err)
	}

	result, err := read(r, 4) //nolint:mnd // a 32-bit integer
	if err != nil {
		return fmt.Errorf("reading the security result: %w", err)
	}

	if code := binary.BigEndian.Uint32(result); code != 0 {
		return fmt.Errorf("%w: security result %d", errProtocol, code)
	}

	return nil
}

// readMessages gives the sound of the server messages to out until a read or out fails, or a message of a type that
// the client does not know arrives, whose length it cannot tell. The error is never nil. r should be buffered.
func readMessages(r io.Reader, out sink) error {
	var chunk []byte

	for {
		kind, err := read(r, 1)
		if err != nil {
			return fmt.Errorf("reading a VNC message: %w", err)
		}

		switch kind[0] {
		case messageFramebufferUpdate:
			err = skipUpdate(r)
		case messageBell:
		case messageServerCutText:
			err = skipCutText(r)
		case messageQEMU:
			chunk, err = readAudio(r, out, chunk)
		default:
			err = fmt.Errorf("%w: type %d", errProtocol, kind[0])
		}

		if err != nil {
			return err
		}
	}
}

// skipUpdate reads a FramebufferUpdate, which holds only the acknowledgment of the audio extension, a rectangle with
// no data: the client never asks for the framebuffer.
func skipUpdate(r io.Reader) error {
	header, err := read(r, 3) //nolint:mnd // 1 byte of padding and the number of rectangles
	if err != nil {
		return fmt.Errorf("reading a FramebufferUpdate: %w", err)
	}

	for range binary.BigEndian.Uint16(header[1:]) {
		rectangle, err := read(r, rectangleSize)
		if err != nil {
			return fmt.Errorf("reading a rectangle: %w", err)
		}

		encoding := int32(binary.BigEndian.Uint32(rectangle[rectangleEncodingOffset:])) //nolint:gosec // a signed field
		if encoding != encodingQEMUAudio {
			return fmt.Errorf("%w: a rectangle of encoding %d", errProtocol, encoding)
		}
	}

	return nil
}

// skipCutText reads a ServerCutText. Its length is negative for the extended clipboard.
func skipCutText(r io.Reader) error {
	header, err := read(r, 7) //nolint:mnd // 3 bytes of padding and the length
	if err != nil {
		return fmt.Errorf("reading a ServerCutText: %w", err)
	}

	size := int64(int32(binary.BigEndian.Uint32(header[3:]))) //nolint:gosec // a signed field
	if size < 0 {
		size = -size
	}

	if size > maxTextSize {
		return fmt.Errorf("%w: a ServerCutText of %d bytes", errProtocol, size)
	}

	if err := skip(r, size); err != nil {
		return fmt.Errorf("reading a ServerCutText: %w", err)
	}

	return nil
}

// readAudio reads a QEMU audio message after its type, and gives its sound to out. It reads the sound into chunk, and
// returns chunk for the next call. Sound can come with no begin before it: a second client of a VM gets none.
func readAudio(r io.Reader, out sink, chunk []byte) ([]byte, error) {
	header, err := read(r, 3) //nolint:mnd // the subtype and the operation
	if err != nil {
		return chunk, fmt.Errorf("reading a QEMU message: %w", err)
	}

	if header[0] != qemuAudio {
		return chunk, fmt.Errorf("%w: QEMU subtype %d", errProtocol, header[0])
	}

	switch operation := binary.BigEndian.Uint16(header[1:]); operation {
	case audioBegin:
		return chunk, nil
	case audioEnd:
		return chunk, out.end()
	case audioData:
	default:
		return chunk, fmt.Errorf("%w: QEMU audio operation %d", errProtocol, operation)
	}

	length, err := read(r, 4) //nolint:mnd // a 32-bit integer
	if err != nil {
		return chunk, fmt.Errorf("reading the length of a sound chunk: %w", err)
	}

	size := binary.BigEndian.Uint32(length)
	if size > maxChunkSize {
		return chunk, fmt.Errorf("%w: a sound chunk of %d bytes", errProtocol, size)
	}

	chunk = slices.Grow(chunk[:0], int(size))[:size]
	if _, err := io.ReadFull(r, chunk); err != nil {
		return chunk, fmt.Errorf("reading a sound chunk: %w", err)
	}

	return chunk, out.data(chunk, time.Now())
}

// read reads the next n bytes.
func read(r io.Reader, n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)

	return b, err //nolint:wrapcheck // the callers say what they read
}

// skip reads the next n bytes and drops them.
func skip(r io.Reader, n int64) error {
	_, err := io.CopyN(io.Discard, r, n)

	return err //nolint:wrapcheck // the callers say what they read
}
