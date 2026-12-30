package vncaudio

import (
	"bytes"
	"errors"
	"testing"
	"testing/iotest"

	"github.com/google/go-cmp/cmp"
)

// FuzzReadMessages checks that what the client reads does not depend on how the bytes of the server arrive: one at a
// time, they give the same sound, the same number of ends, and an error of the same kind.
func FuzzReadMessages(f *testing.F) {
	for _, tc := range readMessagesCases {
		// the largest chunk makes each mutation slow
		if len(tc.server) < maxChunkSize {
			f.Add([]byte(tc.server))
		}
	}

	f.Fuzz(func(t *testing.T, server []byte) {
		var whole, split sound

		wholeErr := readMessages(bytes.NewReader(server), &whole)
		splitErr := readMessages(iotest.OneByteReader(bytes.NewReader(server)), &split)

		if diff := cmp.Diff(whole, split); diff != "" {
			t.Errorf("readMessages(%q) one byte at a time sound mismatch (-whole +split):\n%s", server, diff)
		}

		if wholeErr == nil || splitErr == nil {
			t.Fatalf("readMessages(%q) error = %v, and %v one byte at a time, want an error", server, wholeErr, splitErr)
		}

		if errors.Is(wholeErr, errProtocol) != errors.Is(splitErr, errProtocol) {
			t.Errorf("readMessages(%q) error = %v, and %v one byte at a time, want the same kind", server, wholeErr, splitErr)
		}
	})
}
