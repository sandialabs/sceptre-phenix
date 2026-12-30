package vncaudio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

// plainEncoder is an encoder whose packet is the first sample of the frame, in 2 bytes, and which keeps the frames.
type plainEncoder struct {
	frames [][]int16
	err    error
}

func (e *plainEncoder) Encode(pcm []int16, packet []byte) (int, error) {
	if e.err != nil {
		return 0, e.err
	}

	e.frames = append(e.frames, slices.Clone(pcm))

	return copy(packet, binary.BigEndian.AppendUint16(nil, uint16(pcm[0]))), nil
}

// pcmOf is samples as QEMU sends them.
func pcmOf(samples []int16) []byte {
	pcm := make([]byte, 0, len(samples)*sampleSize)
	for _, sample := range samples {
		pcm = binary.LittleEndian.AppendUint16(pcm, uint16(sample))
	}

	return pcm
}

// testStart is when the first chunk of a test arrives.
var testStart = time.UnixMicro(1_800_000_000_000_000) //nolint:gochecknoglobals // test value

// timeOf is the time in a binary message.
func timeOf(message []byte) time.Time {
	return time.UnixMicro(int64(binary.BigEndian.Uint64(message)))
}

// Any split of a PCM stream into chunks gives the same frames: full ones, and at the end the rest with silence behind
// it. The time of a frame is the time of the chunk that its first byte came in.
func TestFrames(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(rt *rapid.T) {
		// few frames, with a bias to a length near a full frame
		size := rapid.OneOf(
			rapid.IntRange(0, 3*frameSize),
			rapid.Custom(func(rt *rapid.T) int {
				return frameSize*rapid.IntRange(1, 3).Draw(rt, "frames") + rapid.IntRange(-3, 3).Draw(rt, "more")
			}),
		).Draw(rt, "size")

		pcm := make([]byte, size)
		seed := rapid.Byte().Draw(rt, "seed")

		for i := range pcm {
			pcm[i] = byte(i*7+i/251) ^ seed
		}

		var (
			encoder  plainEncoder
			messages [][]byte
			starts   []time.Time // of each frame
			at       = testStart
		)

		f := newFramer(&encoder, func(message []byte) { messages = append(messages, message) })

		for sent := 0; sent < size; {
			n := rapid.OneOf(rapid.IntRange(1, 5), rapid.IntRange(1, 2*frameSize)).Draw(rt, "chunk")
			chunk := slices.Clone(pcm[sent:min(sent+n, size)])

			for first := (sent + frameSize - 1) / frameSize * frameSize; first < sent+len(chunk); first += frameSize {
				starts = append(starts, at)
			}

			if err := f.data(chunk, at); err != nil {
				rt.Fatalf("data() of %d bytes error = %v", len(chunk), err)
			}

			// the caller reuses the chunk
			clear(chunk)

			sent += len(chunk)
			at = at.Add(time.Millisecond)
		}

		if got, want := len(messages), size/frameSize; got != want {
			rt.Errorf("messages of %d bytes before the end = %d, want %d", size, got, want)
		}

		// the second end has no partial frame
		for range 2 {
			if err := f.end(); err != nil {
				rt.Fatalf("end() error = %v", err)
			}
		}

		padded := append(slices.Clone(pcm), make([]byte, (frameSize-size%frameSize)%frameSize)...)

		if got := pcmOf(slices.Concat(encoder.frames...)); !bytes.Equal(got, padded) {
			rt.Errorf("frames of %d bytes = %d bytes that differ from the PCM and its silence, want %d bytes",
				size, len(got), len(padded))
		}

		times := make([]time.Time, 0, len(messages))
		for _, message := range messages {
			times = append(times, timeOf(message))
		}

		if diff := cmp.Diff(starts, times); diff != "" && len(starts)+len(times) > 0 {
			rt.Errorf("frame times of %d bytes mismatch (-want +got):\n%s", size, diff)
		}
	})
}

// A binary message is the Unix time in microseconds in 8 big-endian bytes, then the packet.
func TestMessage(t *testing.T) {
	t.Parallel()

	got := message(time.UnixMicro(0x0102030405060708), []byte{0xAA, 0xBB})
	want := []byte{1, 2, 3, 4, 5, 6, 7, 8, 0xAA, 0xBB}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("message() mismatch (-want +got):\n%s", diff)
	}
}

// An error of the encoder is the error of the call that gave the frame.
func TestFramesEncoderError(t *testing.T) {
	t.Parallel()

	want := errors.New("no")
	f := newFramer(&plainEncoder{err: want}, func([]byte) { t.Error("a frame that did not encode was sent") })

	if err := f.data(make([]byte, frameSize), testStart); !errors.Is(err, want) {
		t.Errorf("data() with an encoder that fails error = %v, want %v", err, want)
	}

	if err := f.data([]byte{1}, testStart); err != nil {
		t.Errorf("data() of a partial frame error = %v, want nil", err)
	}

	if err := f.end(); !errors.Is(err, want) {
		t.Errorf("end() with an encoder that fails error = %v, want %v", err, want)
	}
}
