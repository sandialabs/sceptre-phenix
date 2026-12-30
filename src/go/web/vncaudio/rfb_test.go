package vncaudio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// serverInit is a ServerInit message with the given name length and name.
func serverInit(size uint32, name string) string {
	return strings.Repeat("\x00", nameLengthOffset) + string(binary.BigEndian.AppendUint32(nil, size)) + name
}

// The client sends the messages of the handshake byte for byte, asks for no screen, and refuses a server that it
// cannot get the sound from.
func TestHandshake(t *testing.T) {
	t.Parallel()

	const (
		version = "RFB 003.008\n"
		none    = "\x01\x01"
		ok      = "\x00\x00\x00\x00"

		choose = "\x01"
		shared = "\x01"
		setup  = "\x02\x00\x00\x01\xff\xff\xfe\xfd" +
			"\xff\x01\x00\x02\x03\x02\x00\x00\xbb\x80" +
			"\xff\x01\x00\x00"
	)

	tests := map[string]struct {
		server string
		want   string // what the client sends
		err    error
	}{
		"a VM of QEMU": {
			server: version + none + ok + serverInit(4, "QEMU"),
			want:   version + choose + shared + setup,
		},
		"another version, more security types, and no name": {
			server: "RFB 005.000\n" + "\x03\x13\x01\x02" + ok + serverInit(0, ""),
			want:   version + choose + shared + setup,
		},
		"the longest name": {
			server: version + none + ok + serverInit(maxNameSize, strings.Repeat("n", maxNameSize)),
			want:   version + choose + shared + setup,
		},
		"not a VNC server": {server: "HTTP/1.1 400", err: errProtocol},
		"no security type": {server: version + "\x00", want: version, err: errProtocol},
		"no type None":     {server: version + "\x02\x02\x13", want: version, err: errProtocol},
		"a security result that is not 0": {
			server: version + none + "\x00\x00\x00\x01", want: version + choose, err: errProtocol,
		},
		"a name over the bound": {
			server: version + none + ok + serverInit(maxNameSize+1, ""), want: version + choose + shared, err: errProtocol,
		},
		"a server that stops in the version": {server: version[:5], err: io.ErrUnexpectedEOF},
		"a server that stops before the security types": {
			server: version, want: version, err: io.EOF,
		},
		"a server that stops in the security types": {
			server: version + "\x02\x01", want: version, err: io.ErrUnexpectedEOF,
		},
		"a server that stops in the security result": {
			server: version + none + ok[:2], want: version + choose, err: io.ErrUnexpectedEOF,
		},
		"a server that stops in the name": {
			server: version + none + ok + serverInit(4, "QE"), want: version + choose + shared, err: io.EOF,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var sent bytes.Buffer

			err := handshake(strings.NewReader(tc.server), &sent)
			if !errors.Is(err, tc.err) {
				t.Errorf("handshake() with the server %q error = %v, want %v", tc.server, err, tc.err)
			}

			if diff := cmp.Diff(tc.want, sent.String()); diff != "" {
				t.Errorf("handshake() with the server %q sent bytes mismatch (-want +got):\n%s", tc.server, diff)
			}
		})
	}
}

// sound is the sink of the tests: the PCM that arrived, and the number of ends.
type sound struct {
	PCM  string
	Ends int
}

func (s *sound) data(chunk []byte, _ time.Time) error {
	s.PCM += string(chunk)

	return nil
}

func (s *sound) end() error {
	s.Ends++

	return nil
}

// dataMessage is a QEMU audio data message that says it has size bytes of PCM.
func dataMessage(size uint32, pcm string) string {
	return "\xff\x01\x00\x02" + string(binary.BigEndian.AppendUint32(nil, size)) + pcm
}

const (
	beginMessage = "\xff\x01\x00\x01"
	endMessage   = "\xff\x01\x00\x00"

	// acknowledgment is a FramebufferUpdate with the rectangle of the audio extension.
	acknowledgment = "\x00\x00\x00\x01" + "\x00\x00\x00\x00\x00\x00\x00\x00" + "\xff\xff\xfe\xfd"
)

// readMessagesCases are the seeds of FuzzReadMessages also. The case ends with [io.EOF] when err is nil.
//
//nolint:gochecknoglobals // test table
var readMessagesCases = map[string]struct {
	server string
	want   sound
	err    error
}{
	"nothing": {},
	"a sound between a begin and an end": {
		server: beginMessage + dataMessage(4, "\x01\x02\x03\x04") + dataMessage(2, "\x05\x06") + endMessage,
		want:   sound{PCM: "\x01\x02\x03\x04\x05\x06", Ends: 1},
	},
	"a sound with no begin": {
		server: dataMessage(4, "\x01\x02\x03\x04"), want: sound{PCM: "\x01\x02\x03\x04"},
	},
	"a chunk that splits a sample, and an empty one": {
		server: dataMessage(3, "\x01\x02\x03") + dataMessage(0, "") + dataMessage(1, "\x04"),
		want:   sound{PCM: "\x01\x02\x03\x04"},
	},
	"the largest chunk": {
		server: dataMessage(maxChunkSize, strings.Repeat("\x07", maxChunkSize)),
		want:   sound{PCM: strings.Repeat("\x07", maxChunkSize)},
	},
	"messages that are not sound": {
		server: acknowledgment + "\x00\x00\x00\x00" + "\x02" + "\x03\x00\x00\x00\x00\x00\x00\x03abc" +
			"\x03\x00\x00\x00\xff\xff\xff\xfcwxyz" + dataMessage(2, "\x01\x02"),
		want: sound{PCM: "\x01\x02"},
	},
	"an unknown type": {
		server: dataMessage(2, "\x01\x02") + "\x01" + dataMessage(2, "\x03\x04"),
		want:   sound{PCM: "\x01\x02"}, err: errProtocol,
	},
	"an unknown QEMU subtype":                  {server: "\xff\x00\x00\x02", err: errProtocol},
	"an unknown audio operation":               {server: "\xff\x01\x00\x03", err: errProtocol},
	"an audio operation over 255":              {server: "\xff\x01\x01\x01", err: errProtocol},
	"a rectangle of the screen":                {server: "\x00\x00\x00\x01" + strings.Repeat("\x00", 12), err: errProtocol},
	"a chunk that is too large":                {server: dataMessage(maxChunkSize+1, ""), err: errProtocol},
	"a text that is too long":                  {server: "\x03\x00\x00\x00\x01\x00\x00\x01", err: errProtocol},
	"a text that is too long and extended":     {server: "\x03\x00\x00\x00\xfe\xff\xff\xff", err: errProtocol},
	"a text of the lowest length":              {server: "\x03\x00\x00\x00\x80\x00\x00\x00", err: errProtocol},
	"a server that stops in a chunk":           {server: dataMessage(4, "\x01\x02"), err: io.ErrUnexpectedEOF},
	"a server that stops in an acknowledgment": {server: acknowledgment[:9], err: io.ErrUnexpectedEOF},
	"a server that stops in a text":            {server: "\x03\x00\x00\x00\x00\x00\x00\x03ab", err: io.EOF},
}

// The sound reaches the sink with or without a begin before it, the messages that are not sound are skipped, and a
// message whose length the client cannot tell or that is too large is a protocol error.
func TestReadMessages(t *testing.T) {
	t.Parallel()

	for name, tc := range readMessagesCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			want := tc.err
			if want == nil {
				want = io.EOF
			}

			var got sound

			err := readMessages(strings.NewReader(tc.server), &got)
			if !errors.Is(err, want) {
				t.Errorf("readMessages(%.60q) error = %v, want %v", tc.server, err, want)
			}

			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("readMessages(%.60q) sound mismatch (-want +got):\n%s", tc.server, diff)
			}
		})
	}
}

// failingSink fails each call with err.
type failingSink struct{ err error }

func (s failingSink) data([]byte, time.Time) error { return s.err }

func (s failingSink) end() error { return s.err }

// An error of the encoder ends the read loop.
func TestReadMessagesStopsOnSinkError(t *testing.T) {
	t.Parallel()

	want := errors.New("the encoder failed")

	for _, server := range []string{dataMessage(2, "\x01\x02"), endMessage} {
		r := strings.NewReader(server + beginMessage)

		if err := readMessages(r, failingSink{err: want}); !errors.Is(err, want) {
			t.Errorf("readMessages(%q) with a sink that fails error = %v, want %v", server, err, want)
		}

		if r.Len() != len(beginMessage) {
			t.Errorf("readMessages(%q) with a sink that fails left %d bytes, want %d", server, r.Len(), len(beginMessage))
		}
	}
}
