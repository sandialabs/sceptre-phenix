package plog

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestLogFilterMatch(t *testing.T) {
	t.Parallel()

	t0 := time.Unix(1000, 0)
	e := LogEntry{
		Time: t0.UnixMicro(), Level: "ERROR", Type: "MINIMEGA", Message: "Disk Full on vm1",
		Attrs: map[string]string{"mm_vm": "vm1", "mm_ns": "ns1", "mm_component": "vm", "mm_node": "n1"},
	}
	fatal := e
	fatal.Attrs = map[string]string{"mm_level": "FATAL"}

	warning := LogEntry{Level: "WARN", Attrs: map[string]string{"mm_level": "warning"}}

	tests := []struct {
		name string
		f    LogFilter
		e    LogEntry
		want bool
	}{
		{"empty", LogFilter{}, e, true},
		{"level equal", LogFilter{LevelMin: "ERROR"}, e, true},
		{"level too low", LogFilter{LevelMin: "FATAL"}, e, false},
		{"fatal passes fatal", LogFilter{LevelMin: "FATAL"}, fatal, true},
		{"fatal over error", LogFilter{LevelMin: "FATAL"}, LogEntry{Level: "ERROR"}, false},
		{"unknown mm_level keeps Level", LogFilter{LevelMin: "WARN"}, warning, true},
		{"type hit", LogFilter{Types: []string{"HTTP", "MINIMEGA"}}, e, true},
		{"type miss", LogFilter{Types: []string{"HTTP"}}, e, false},
		{"vm hit", LogFilter{VM: []string{"vm1"}}, e, true},
		{"vm miss", LogFilter{VM: []string{"vm2"}}, e, false},
		{"vm on entry without attrs", LogFilter{VM: []string{"vm1"}}, LogEntry{}, false},
		{"namespace miss", LogFilter{Namespace: []string{"x"}}, e, false},
		{"namespace hit", LogFilter{Namespace: []string{"ns1"}}, e, true},
		{"component miss", LogFilter{Component: []string{"x"}}, e, false},
		{"component hit", LogFilter{Component: []string{"vm"}}, e, true},
		{"node miss", LogFilter{Node: []string{"x"}}, e, false},
		{"node hit", LogFilter{Node: []string{"n1"}}, e, true},
		{"since before", LogFilter{Since: t0.Add(-time.Second)}, e, true},
		{"since after", LogFilter{Since: t0.Add(time.Second)}, e, false},
		{"until after", LogFilter{Until: t0.Add(time.Second)}, e, true},
		{"since equal is in", LogFilter{Since: t0}, e, true},
		{"until equal is in", LogFilter{Until: t0}, e, true},
		{"until before", LogFilter{Until: t0.Add(-time.Second)}, e, false},
		{"text any case", LogFilter{Text: "disk FULL"}, e, true},
		{"text miss", LogFilter{Text: "nope"}, e, false},
		{"regex hit", LogFilter{Regex: `^Disk .* vm\d$`}, e, true},
		{"regex miss", LogFilter{Regex: `^vm`}, e, false},
		{"all", LogFilter{LevelMin: "WARN", VM: []string{"vm1"}, Text: "disk", Regex: "full"}, e, false}, // regex is case sensitive
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if err := tt.f.Compile(); err != nil {
				t.Fatal(err)
			}

			if got := tt.f.Match(tt.e); got != tt.want {
				t.Errorf("Match = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLogFilterUncompiledRegexMatchesNothing(t *testing.T) {
	t.Parallel()

	if (LogFilter{Regex: "a"}).Match(LogEntry{Message: "a"}) {
		t.Error("uncompiled regex matched")
	}
}

func TestLogFilterEquality(t *testing.T) {
	t.Parallel()

	f := LogFilter{VM: []string{"vm1"}, Text: "zzz", Regex: "zzz"}
	if err := f.Compile(); err != nil {
		t.Fatal(err)
	}

	eq := f.Equality()
	if eq.Text != "" || eq.Regex != "" || len(eq.VM) != 1 {
		t.Errorf("Equality = %+v", eq)
	}

	if !eq.Match(LogEntry{Message: "m", Attrs: map[string]string{"mm_vm": "vm1"}}) {
		t.Error("equality filter applied text or regex")
	}
}

func TestLogFilterCompileErrors(t *testing.T) {
	t.Parallel()

	for name, f := range map[string]LogFilter{
		"bad level": {LevelMin: "LOUD"},
		"bad regex": {Regex: "("},
		"too long":  {Regex: strings.Repeat("a", MaxFilterRegexLen+1)},
	} {
		err := f.Compile()

		var fe *FilterError
		if !errors.As(err, &fe) {
			t.Errorf("%s: err = %v, want *FilterError", name, err)
		}
	}

	if err := (&LogFilter{Regex: strings.Repeat("a", MaxFilterRegexLen)}).Compile(); err != nil {
		t.Errorf("regex at the cap: %v", err)
	}
}

func TestFromQuery(t *testing.T) {
	t.Parallel()

	q := url.Values{
		"levelMin": {"WARN"}, "types": {"A", "B"}, "vm": {"v1", "v2"}, "namespace": {"n"}, "component": {"c"},
		"node": {"x"}, "text": {"t"}, "regex": {"r+"}, "since": {"2026-01-02T03:04:05Z"}, "until": {"2026-01-03T00:00:00Z"},
	}

	f, err := FromQuery(q)
	if err != nil {
		t.Fatal(err)
	}

	if f.LevelMin != "WARN" || len(f.Types) != 2 || len(f.VM) != 2 || f.Namespace[0] != "n" || f.Component[0] != "c" ||
		f.Node[0] != "x" || f.Text != "t" || f.Regex != "r+" || f.re == nil ||
		!f.Since.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) || !f.Until.Equal(time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("FromQuery = %+v", f)
	}

	if f, err := FromQuery(url.Values{}); err != nil || !f.Since.IsZero() || !f.Until.IsZero() {
		t.Errorf("empty query: %+v, %v", f, err)
	}

	for _, bad := range []url.Values{{"since": {"x"}}, {"until": {"x"}}, {"regex": {"("}}, {"levelMin": {"x"}}} {
		var fe *FilterError
		if _, err := FromQuery(bad); !errors.As(err, &fe) {
			t.Errorf("%v: err = %v, want *FilterError", bad, err)
		}
	}
}
