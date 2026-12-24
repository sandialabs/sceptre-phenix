package plog

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
)

type uiHandler struct {
	level    slog.Level
	attrs    []slog.Attr
	callback func(time time.Time, level, logtype, message string, attrs map[string]string)
}

// StructuredAttrPrefix marks the attributes that reach the UI as structured
// fields (LogEntry.Attrs) as well as message text.
const StructuredAttrPrefix = "mm_"

// NewUIHandler is NewUIAttrsHandler for a callback that takes no attributes.
func NewUIHandler(
	level string,
	cb func(time time.Time, level, logtype, message string),
) slog.Handler {
	return NewUIAttrsHandler(level, func(t time.Time, level, logtype, message string, _ map[string]string) {
		cb(t, level, logtype, message)
	})
}

// NewUIAttrsHandler calls cb with each record. The message holds all
// attributes as text. The attrs map holds those that start with
// StructuredAttrPrefix, or is nil when there are none.
func NewUIAttrsHandler(
	level string,
	cb func(time time.Time, level, logtype, message string, attrs map[string]string),
) slog.Handler {
	var l slog.Level

	err := l.UnmarshalText([]byte(level))
	if err != nil {
		l = slog.LevelInfo
	}

	return &uiHandler{ //nolint:exhaustruct // partial initialization
		level:    l,
		callback: cb,
	}
}

// Enabled implements the [slog.Handler] interface for the ui handler.
func (h uiHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.level
}

// Handle implements the [slog.Handler] interface for the ui handler.
func (h uiHandler) Handle(_ context.Context, r slog.Record) error {
	parts := []string{r.Message}
	logtype := string(TypeSystem)

	var structured map[string]string

	add := func(attr slog.Attr) {
		if attr.Key == logAttrType {
			logtype = attr.Value.String()
		} else if _, ok := logKeysIgnored[attr.Key]; !ok {
			v := attr.Value.Resolve().Any()
			parts = append(parts, fmt.Sprintf("%s=%v", attr.Key, v))

			if strings.HasPrefix(attr.Key, StructuredAttrPrefix) {
				if structured == nil {
					structured = map[string]string{}
				}

				structured[attr.Key] = fmt.Sprint(v)
			}
		}
	}

	for _, attr := range h.attrs {
		add(attr)
	}

	r.Attrs(func(attr slog.Attr) bool {
		add(attr)

		return true
	})

	h.callback(r.Time.UTC(), r.Level.String(), logtype, strings.Join(parts, " "), structured)

	return nil
}

// WithAttrs implements the [slog.Handler] interface for the ui handler.
func (h *uiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &uiHandler{
		level:    h.level,
		attrs:    slices.Concat(h.attrs, attrs),
		callback: h.callback,
	}
}

// WithGroup implements the [slog.Handler] interface for the ui handler. This
// function is currently not implemented, and instead simply returns this same
// handler.
func (h *uiHandler) WithGroup(name string) slog.Handler {
	return h
}
