package vncaudio

import (
	"encoding/binary"
	"fmt"
	"time"
)

const (
	sampleRate = 48000
	channels   = 2

	// framesPerSecond makes each frame 10 ms long.
	framesPerSecond = 100

	// frameSamples is the samples in a frame, counting both channels.
	frameSamples = sampleRate / framesPerSecond * channels

	// sampleSize is the bytes in one PCM sample.
	sampleSize = 2

	// frameSize is the PCM bytes in a frame.
	frameSize = frameSamples * sampleSize

	// maxPacketSize is the buffer for one packet. A single Opus frame is at most 1275 bytes.
	maxPacketSize = 1500
)

// framer cuts the PCM chunks from QEMU into frames, encodes each one, and hands its binary message to send. A chunk
// can end in the middle of a frame, or even of a sample.
type framer struct {
	encoder Encoder
	send    func(message []byte)

	// partial is the PCM of the frame still being filled, and at is when its first byte arrived.
	partial []byte
	at      time.Time

	pcm    []int16
	packet []byte
}

func newFramer(encoder Encoder, send func(message []byte)) *framer {
	return &framer{
		encoder: encoder,
		send:    send,
		partial: make([]byte, 0, frameSize),
		at:      time.Time{},
		pcm:     make([]int16, frameSamples),
		packet:  make([]byte, maxPacketSize),
	}
}

// data adds a chunk of signed 16-bit little-endian PCM that arrived at the given time.
func (f *framer) data(chunk []byte, at time.Time) error {
	for len(chunk) > 0 {
		if len(f.partial) == 0 {
			f.at = at
		}

		n := min(frameSize-len(f.partial), len(chunk))
		f.partial = append(f.partial, chunk[:n]...)
		chunk = chunk[n:]

		if len(f.partial) == frameSize {
			if err := f.encode(); err != nil {
				return err
			}
		}
	}

	return nil
}

// end pads a partial frame with silence and sends it, so the tail of a sound doesn't wait for the next one.
func (f *framer) end() error {
	if len(f.partial) == 0 {
		return nil
	}

	f.partial = append(f.partial, make([]byte, frameSize-len(f.partial))...)

	return f.encode()
}

// encode sends the full frame and starts an empty one.
func (f *framer) encode() error {
	for i := range f.pcm {
		f.pcm[i] = int16(binary.LittleEndian.Uint16(f.partial[i*sampleSize:])) //nolint:gosec // the bits of a signed sample
	}

	f.partial = f.partial[:0]

	n, err := f.encoder.Encode(f.pcm, f.packet)
	if err != nil {
		return fmt.Errorf("encoding a sound frame: %w", err)
	}

	f.send(message(f.at, f.packet[:n]))

	return nil
}
