package plog

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// MaxFilterRegexLen caps LogFilter.Regex, to bound the cost of a request.
const MaxFilterRegexLen = 256

// filterLevels orders the levels. FATAL comes from the mm_level attribute.
var filterLevels = map[string]int{"DEBUG": 0, "INFO": 1, "WARN": 2, "ERROR": 3, "FATAL": 4} //nolint:gochecknoglobals // constant table

// FilterError is a bad filter value. REST maps it to 400.
type FilterError struct{ Msg string }

func (e *FilterError) Error() string { return e.Msg }

// LogFilter is the one filter for REST, WS and the TUI. The JSON names match
// the query parameter names. Empty fields match everything.
type LogFilter struct {
	LevelMin  string    `json:"levelMin,omitempty"`
	Types     []string  `json:"types,omitempty"`
	VM        []string  `json:"vm,omitempty"`
	Namespace []string  `json:"namespace,omitempty"`
	Component []string  `json:"component,omitempty"`
	Node      []string  `json:"node,omitempty"`
	Text      string    `json:"text,omitempty"`
	Regex     string    `json:"regex,omitempty"`
	Since     time.Time `json:"since,omitzero"`
	Until     time.Time `json:"until,omitzero"`

	re *regexp.Regexp
}

// Compile checks the filter and compiles Regex (RE2, at most MaxFilterRegexLen
// bytes). Call it before Match: a filter with a Regex that is not compiled
// matches nothing.
func (f *LogFilter) Compile() error {
	if _, ok := filterLevels[f.LevelMin]; f.LevelMin != "" && !ok {
		return &FilterError{"unknown levelMin " + f.LevelMin}
	}

	f.re = nil

	if f.Regex == "" {
		return nil
	}

	if len(f.Regex) > MaxFilterRegexLen {
		return &FilterError{"regex is longer than 256 characters"}
	}

	re, err := regexp.Compile(f.Regex)
	if err != nil {
		return &FilterError{"bad regex: " + err.Error()}
	}

	f.re = re

	return nil
}

// Equality returns the filter without Text and Regex, for the WS path. It needs
// no Compile.
func (f LogFilter) Equality() LogFilter {
	f.Text, f.Regex, f.re = "", "", nil

	return f
}

// FromQuery reads a filter from query parameters named as the JSON fields.
// Repeat a parameter for many values. since and until are RFC 3339.
func FromQuery(q url.Values) (LogFilter, error) {
	f := LogFilter{
		LevelMin: q.Get("levelMin"), Types: q["types"], VM: q["vm"], Namespace: q["namespace"],
		Component: q["component"], Node: q["node"], Text: q.Get("text"), Regex: q.Get("regex"),
	}

	for k, dst := range map[string]*time.Time{"since": &f.Since, "until": &f.Until} {
		if v := q.Get(k); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return f, &FilterError{"bad " + k + ": " + err.Error()}
			}

			*dst = t
		}
	}

	return f, f.Compile()
}

// Match reports whether the entry passes the filter. mm_level, when it names
// a known level, replaces Level, so FATAL ranks above ERROR.
func (f LogFilter) Match(e LogEntry) bool {
	if f.Regex != "" && f.re == nil {
		return false
	}

	level := e.Level
	if _, ok := filterLevels[e.Attrs["mm_level"]]; ok {
		level = e.Attrs["mm_level"]
	}

	switch {
	case filterLevels[level] < filterLevels[f.LevelMin]:
	case len(f.Types) > 0 && !slices.Contains(f.Types, e.Type):
	case !oneOf(f.VM, e.Attrs["mm_vm"]), !oneOf(f.Namespace, e.Attrs["mm_ns"]),
		!oneOf(f.Component, e.Attrs["mm_component"]), !oneOf(f.Node, e.Attrs["mm_node"]):
	case !f.Since.IsZero() && e.Time < f.Since.UnixMicro(), !f.Until.IsZero() && e.Time > f.Until.UnixMicro():
	case f.Text != "" && !strings.Contains(strings.ToLower(e.Message), strings.ToLower(f.Text)):
	case f.re != nil && !f.re.MatchString(e.Message):
	default:
		return true
	}

	return false
}

// oneOf is true when want is empty or holds got.
func oneOf(want []string, got string) bool { return len(want) == 0 || slices.Contains(want, got) }
