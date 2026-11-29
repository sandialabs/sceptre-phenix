package vncrecording

import (
	"path"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// genIDTime draws a time between the years 1970 and 9999, with nanoseconds, in any time zone.
func genIDTime() *rapid.Generator[time.Time] {
	return rapid.Custom(func(t *rapid.T) time.Time {
		seconds := rapid.Int64Range(0, 253402300799).Draw(t, "seconds")
		nanos := rapid.Int64Range(0, 999_999_999).Draw(t, "nanos")
		offset := rapid.IntRange(-14*3600, 14*3600).Draw(t, "offset")

		return time.Unix(seconds, nanos).In(time.FixedZone("zone", offset))
	})
}

// NewID and ParseID round-trip a recording's type and its start, kept to the millisecond in UTC, and the ID is one
// path part that sorts as the start time does.
func TestIDProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		typ := rapid.SampledFrom([]string{"kb", "fb"}).Draw(t, "type")
		a, b := genIDTime().Draw(t, "a"), genIDTime().Draw(t, "b")

		id := NewID(typ, a)

		gotType, gotStart, err := ParseID(id)
		if err != nil || gotType != typ || !gotStart.Equal(a.UTC().Truncate(time.Millisecond)) {
			t.Fatalf("ParseID(NewID(%q, %v)) = %q, %v, %v", typ, a, gotType, gotStart, err)
		}

		if path.Base(id) != id || path.Clean(id) != id {
			t.Fatalf("NewID(%q, %v) = %q, which is not one path part", typ, a, id)
		}

		ta, tb := a.Truncate(time.Millisecond), b.Truncate(time.Millisecond)
		if ib := NewID(typ, b); ta.Before(tb) != (id < ib) && !ta.Equal(tb) {
			t.Fatalf("NewID(%v) = %q and NewID(%v) = %q do not sort as the times", a, id, b, ib)
		}
	})
}
