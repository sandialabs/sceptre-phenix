package vncaudio

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// frontendFixture is a sound websocket's messages that the web UI's unit and browser tests use. It must match what the
// encoder gives for fixtureFrame.
var frontendFixture = filepath.Join( //nolint:gochecknoglobals // test fixture path
	"..", "..", "..", "js", "test", "helpers", "vncSoundFixture.json",
)

var updateFrontendFixture = flag.Bool( //nolint:gochecknoglobals // test flag
	"update-frontend-fixture",
	false,
	"rewrite the web UI's VM sound test fixture from the Opus encoder",
)

// soundFixture is the file: the settings message, and the binary messages in base64.
type soundFixture struct {
	Settings string   `json:"settings"`
	Messages [][]byte `json:"messages"`
}

// fixtureFrame is the PCM of frame n of a triangle wave of 480 Hz on both channels, made with integers only, so that it
// is the same on each architecture.
func fixtureFrame(n int) []byte {
	const (
		period = 100
		peak   = 8000
	)

	samples := make([]int16, 0, frameSamples)

	for i := range frameSamples / channels {
		// 0 to period/2 and back, then -peak to peak
		distance := (n*frameSamples/channels + i) % period
		distance = min(distance, period-distance)
		sample := int16(distance*4*peak/period - peak)

		samples = append(samples, sample, sample)
	}

	return pcmOf(samples)
}

// The web UI's sound fixture is what the server sends for half a second of a tone, so the UI tests cannot drift from
// the server. To write it again, run go test ./web/vncaudio -run TestFrontendFixture -update-frontend-fixture.
func TestFrontendFixture(t *testing.T) {
	t.Parallel()

	const frames = 50

	encoder, err := newOpusEncoder()
	if err != nil {
		t.Fatalf("newOpusEncoder() error = %v", err)
	}

	want := soundFixture{Settings: Settings, Messages: nil}
	f := newFramer(encoder, func(message []byte) { want.Messages = append(want.Messages, message) })

	for n := range frames {
		if err := f.data(fixtureFrame(n), testStart.Add(time.Duration(n)*10*time.Millisecond)); err != nil {
			t.Fatalf("data() of frame %d error = %v", n, err)
		}
	}

	if len(want.Messages) != frames {
		t.Fatalf("messages of %d frames = %d, want %d", frames, len(want.Messages), frames)
	}

	if *updateFrontendFixture {
		body, err := json.MarshalIndent(want, "", "  ")
		if err != nil {
			t.Fatalf("marshaling the sound fixture: %v", err)
		}

		if err := os.WriteFile(frontendFixture, append(body, '\n'), 0o600); err != nil {
			t.Fatalf("writing %s: %v", frontendFixture, err)
		}
	}

	file, err := os.ReadFile(frontendFixture)
	if err != nil {
		t.Fatalf("reading %s: %v", frontendFixture, err)
	}

	var got soundFixture
	if err := json.Unmarshal(file, &got); err != nil {
		t.Fatalf("decoding %s: %v", frontendFixture, err)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("%s is out of date; run this test with -update-frontend-fixture (-want +got):\n%s", frontendFixture, diff)
	}
}
