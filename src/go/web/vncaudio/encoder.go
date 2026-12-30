package vncaudio

import (
	"fmt"

	"github.com/tphakala/go-opus/opus"
)

// bitrate is the target of the variable bitrate of the Opus encoder, in bits per second.
const bitrate = 96000

// Encoder encodes the frames of one stream, in order.
type Encoder interface {
	// Encode writes one frame of interleaved samples to packet, and returns the number of bytes written.
	Encode(pcm []int16, packet []byte) (int, error)
}

// newOpusEncoder is an Opus encoder of the format in Settings.
func newOpusEncoder() (*opus.Encoder, error) {
	//nolint:exhaustruct // zero values are go-opus's defaults, not all libopus's: VBR is unconstrained and complexity is 10
	encoder, err := opus.NewEncoder(opus.EncoderConfig{SampleRate: sampleRate, Channels: channels, Bitrate: bitrate})
	if err != nil {
		return nil, fmt.Errorf("making the Opus encoder: %w", err)
	}

	return encoder, nil
}
