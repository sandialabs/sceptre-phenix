package vncaudio

import (
	"encoding/binary"
	"time"
)

// Settings is the first message on a sound websocket, sent as text: the format of the Opus packets that follow. Every
// later message is binary: the frame's Unix time in microseconds as 8 big-endian bytes, then one packet. An empty
// binary message is just a keepalive.
const Settings = `{"codec":"opus","sampleRate":48000,"channels":2,"frameMs":10}`

// timestampSize is the bytes of a binary message that come before the packet.
const timestampSize = 8

// message builds the binary message for a packet whose frame started arriving at the given time.
func message(at time.Time, packet []byte) []byte {
	m := make([]byte, 0, timestampSize+len(packet))
	m = binary.BigEndian.AppendUint64(m, uint64(at.UnixMicro()))

	return append(m, packet...)
}
