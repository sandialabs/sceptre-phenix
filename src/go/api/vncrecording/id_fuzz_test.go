package vncrecording

import (
	"path"
	"strings"
	"testing"
)

// FuzzParseID checks ParseID, which reads the recording of a request path, against NewID: an accepted ID is the one
// NewID gives for its type and time, and it is one plain path part.
func FuzzParseID(f *testing.F) {
	for _, seed := range []string{
		"20261128T093015.250Z.kb", "20261128T093015.250Z.fb", "20261128T093015.250Z.ss", "../20261128T093015.250Z.kb",
		"20261332T250000.000Z.kb", "20261128T093015.250Z.kb/..", "", "20261128T093015.250Z.kb\n", "%2e%2e",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, s string) {
		typ, start, err := ParseID(s)
		if err != nil {
			return
		}

		if got := NewID(typ, start); got != s {
			t.Fatalf("ParseID(%q) = %q, %v; NewID gives %q", s, typ, start, got)
		}

		if path.Clean(s) != s || strings.ContainsAny(s, "/\\") || strings.HasPrefix(s, ".") {
			t.Fatalf("ParseID(%q) accepted an ID that is not one plain path part", s)
		}
	})
}

// FuzzCheckEvents checks checkEventsOf, which reads a keyboard recording before minimega plays it, against minimega's
// event names: an accepted file has no event but KeyEvent and PointerEvent.
func FuzzCheckEvents(f *testing.F) {
	for _, seed := range []string{
		"1:KeyEvent,true,a\n", "1:LoadFile,a.kb\n", "#: a comment\n1:PointerEvent,0,1,2\r\n", "1:WaitForIt,1s,a.png",
		"1:KeyEvent,true,a\n1:ClickIt,1s,b.png\n", "5m:KeyEvent,false,U+20AC\n", "1:KeyEvent,true,a,LoadFile",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, content string) {
		if checkEventsOf(strings.NewReader(content), MaxPlaybackBytes) != nil {
			return
		}

		for line := range strings.SplitSeq(content, "\n") {
			line = strings.TrimSuffix(line, "\r")
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}

			_, event, ok := strings.Cut(line, ":")
			if !ok || strings.Contains(event, ":") ||
				!(strings.HasPrefix(event, "KeyEvent,") || strings.HasPrefix(event, "PointerEvent,")) {
				t.Fatalf("checkEventsOf() accepted the line %q", line)
			}

			for _, other := range []string{"LoadFile", "WaitForIt", "ClickIt"} {
				if strings.Contains(event, other) && !strings.HasPrefix(event, "KeyEvent,") {
					t.Fatalf("checkEventsOf() accepted the line %q", line)
				}
			}
		}
	})
}
