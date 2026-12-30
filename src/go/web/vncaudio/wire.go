package vncaudio

import (
	"encoding/binary"
	"time"
)

// Settings is the first message of a sound websocket, as text: the format of the Opus packets that follow it. Each
// later message is binary: the time of the frame, as the Unix time in microseconds in 8 bytes (big endian), then one
// packet. An empty binary message only keeps the connection open.
const Settings = `{"codec":"opus","sampleRate":48000,"channels":2,"frameMs":10}`

// timestampSize is the number of bytes of a binary message before the packet.
const timestampSize = 8

// message is the binary message of the packet of a frame whose first PCM byte arrived at the given time.
func message(at time.Time, packet []byte) []byte {
	m := make([]byte, 0, timestampSize+len(packet))
	m = binary.BigEndian.AppendUint64(m, uint64(at.UnixMicro()))

	return append(m, packet...)
}
