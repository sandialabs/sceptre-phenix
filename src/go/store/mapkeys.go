package store

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrMapKey is the error of a value that has a map key that is not text.
var ErrMapKey = errors.New("a map key is not text")

// CheckMapKeys returns nil when each map key in value, at any depth, is text.
// YAML allows a key that is not text, such as 1 or 2026-01-01, and JSON does
// not. The encoding/json package of Go 1.27 writes some of these keys as text
// that differs from the YAML, and two keys can then be equal, so the store and
// the schemas refuse them here.
//
// It reads value as a YAML or JSON decode gives it: map[string]any, map[any]any
// and []any. It does not look into a value of another type. The error wraps
// [ErrMapKey] and names the key, its Go type and the path of its map, such as
// spec.apps[0].metadata. The path starts with root, the name of value, or is
// relative to value when root is "". When more than one key is not text, the
// error names one of them.
func CheckMapKeys(root string, value any) error {
	bad := findBadKey(value)
	if bad == nil {
		return nil
	}

	path := strings.TrimPrefix(root+bad.path, ".")
	if path == "" {
		return fmt.Errorf("%w: %v (%T)", ErrMapKey, bad.key, bad.key)
	}

	return fmt.Errorf("%w: %v (%T) in %s", ErrMapKey, bad.key, bad.key, path)
}

// badKey is a map key that is not text. The path leads from the checked value
// to the map of the key. It is "" or starts with "." or "[".
type badKey struct {
	key  any
	path string
}

// findBadKey returns a map key in value that is not text, or nil. It makes the
// path only on the way back from such a key, so it allocates nothing when each
// key is text.
func findBadKey(value any) *badKey {
	switch typed := value.(type) {
	case map[string]any:
		for key, val := range typed {
			if bad := findBadKey(val); bad != nil {
				bad.path = "." + key + bad.path

				return bad
			}
		}
	case map[any]any:
		for key, val := range typed {
			text, ok := key.(string)
			if !ok {
				return &badKey{key: key, path: ""}
			}

			if bad := findBadKey(val); bad != nil {
				bad.path = "." + text + bad.path

				return bad
			}
		}
	case []any:
		for i, val := range typed {
			if bad := findBadKey(val); bad != nil {
				bad.path = "[" + strconv.Itoa(i) + "]" + bad.path

				return bad
			}
		}
	}

	return nil
}
