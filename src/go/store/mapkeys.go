package store

import (
	"encoding"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// ErrMapKey is the error of a value that has a map key that is not text.
var ErrMapKey = errors.New("a map key is not text")

// CheckMapKeys returns nil when each map key in value, at any depth, is text.
// YAML allows a key that is not text, such as 1 or 2026-01-01, and JSON does
// not. The encoding/json package of Go 1.27 writes some of these keys as text
// that differs from the YAML, and two keys can then be equal, so the store and
// the schemas refuse them here.
//
// A map[string]any, map[any]any or []any, which a YAML or JSON decode gives,
// is read here and costs no memory, down to a depth of 100. A value of another
// type, such as a []map[string]any or a struct that Go code made, is read by
// encoding/json, so the check follows the JSON struct tags. Only a map whose
// key type is an interface is checked: a decode does not make a map such as
// map[int]string. The JSON or text that a MarshalJSON or MarshalText method
// writes is not checked. A map type with such a method, on the type itself and
// not on its pointer, is not checked.
//
// The error wraps [ErrMapKey] and names the key, its Go type and the path of
// its map, such as spec.apps[0].metadata. The path starts with root, the name
// of value, or is relative to value when root is "". When more than one key is
// not text, the error names one of them. The result can be nil for a value
// that encoding/json refuses for another reason, such as a value that holds
// itself: no JSON of it has a key.
func CheckMapKeys(root string, value any) error {
	bad := findBadKey(value, 0)
	if bad == nil || bad.unwritable {
		return nil
	}

	path := strings.TrimPrefix(root+bad.path, ".")
	if path == "" {
		return fmt.Errorf("%w: %v (%T)", ErrMapKey, bad.key, bad.key)
	}

	return fmt.Errorf("%w: %v (%T) in %s", ErrMapKey, bad.key, bad.key, path)
}

// badKeyError is a map key that is not text. The path leads from the checked value
// to the map of the key. It is "" or starts with "." or "[". When unwritable
// is set, there is no such key: encoding/json refuses the value for another
// reason, and the search stops.
type badKeyError struct {
	key        any
	path       string
	unwritable bool
}

// Error makes badKeyError an error, so the search in encoding/json can return it.
func (bad *badKeyError) Error() string {
	return ErrMapKey.Error()
}

// under puts step, the place of a value in its map or list, before the path of
// bad, a key that was found in that value.
func (bad *badKeyError) under(step string) *badKeyError {
	if !bad.unwritable {
		bad.path = step + bad.path
	}

	return bad
}

// maxDecodedDepth is the depth at which findBadKey gives the rest of a value to
// encoding/json, which finds a value that holds itself. A config is not this
// deep.
const maxDecodedDepth = 100

// findBadKey returns a map key in value that is not text, or nil. It makes the
// path only on the way back from such a key, so it allocates nothing when each
// key is text and value is as a decode gives it, down to maxDecodedDepth.
func findBadKey(value any, depth int) *badKeyError {
	if depth > maxDecodedDepth {
		return findBadKeyTyped(value)
	}

	switch typed := value.(type) {
	case map[string]any:
		for key, val := range typed {
			if bad := findBadKey(val, depth+1); bad != nil {
				return bad.under("." + key)
			}
		}
	case map[any]any:
		for key, val := range typed {
			text, ok := key.(string)
			if !ok {
				return &badKeyError{key: key, path: "", unwritable: false}
			}

			if bad := findBadKey(val, depth+1); bad != nil {
				return bad.under("." + text)
			}
		}
	case []any:
		for i, val := range typed {
			if bad := findBadKey(val, depth+1); bad != nil {
				return bad.under("[" + strconv.Itoa(i) + "]")
			}
		}
	case nil, string, bool, int, int64, uint64, float64, time.Time:
	default:
		if canHoldAnyKey(reflect.TypeOf(value), nil) {
			return findBadKeyTyped(value)
		}
	}

	return nil
}

// findBadKeyTyped is findBadKey for a value of any type. It encodes value with
// encoding/json and checks each map on the way, so it reads the fields and the
// items that encoding/json writes.
func findBadKeyTyped(value any) *badKeyError {
	check := jsonv2.MarshalToFunc(func(enc *jsontext.Encoder, node any) error {
		if key, found := keyThatIsNotText(reflect.ValueOf(node)); found {
			return &badKeyError{key: key, path: pathOfNext(enc), unwritable: false}
		}

		// encoding/json then writes the value in its usual way.
		return errors.ErrUnsupported
	})

	err := jsonv2.MarshalWrite(io.Discard, value, json.DefaultOptionsV1(), jsonv2.WithMarshalers(check))
	if err == nil {
		return nil
	}

	if bad, ok := errors.AsType[*badKeyError](err); ok {
		return bad
	}

	return &badKeyError{key: nil, path: "", unwritable: true}
}

// keyThatIsNotText returns a key of node that is not text, when node is a map
// whose key type is an interface, or a pointer to such a map. A key type that
// writes its own text, which Go 1.24 also accepted, is not checked. A map type
// that writes its own JSON or text, with a method of the type itself, is not
// checked: its keys are not written.
func keyThatIsNotText(node reflect.Value) (any, bool) {
	for node.Kind() == reflect.Pointer && !node.IsNil() {
		node = node.Elem()
	}

	if node.Kind() != reflect.Map || !isAnyKey(node.Type().Key()) || writesItself(node.Type()) {
		return nil, false
	}

	for iter := node.MapRange(); iter.Next(); {
		if key := iter.Key(); key.IsNil() || key.Elem().Type() != reflect.TypeFor[string]() {
			return key.Interface(), true
		}
	}

	return nil, false
}

// writesItself reports whether encoding/json calls a method of typ to write a
// value and does not read the value. A method of only the pointer to typ does
// not count, because encoding/json calls it only for a value with an address.
func writesItself(typ reflect.Type) bool {
	return typ.Implements(reflect.TypeFor[json.Marshaler]()) ||
		typ.Implements(reflect.TypeFor[jsonv2.MarshalerTo]()) ||
		typ.Implements(reflect.TypeFor[encoding.TextMarshaler]()) ||
		typ.Implements(reflect.TypeFor[encoding.TextAppender]())
}

// isAnyKey reports whether typ, the key type of a map, is an interface that
// does not write its own text, such as any.
func isAnyKey(typ reflect.Type) bool {
	return typ.Kind() == reflect.Interface && !typ.Implements(reflect.TypeFor[encoding.TextMarshaler]())
}

// pathOfNext returns the path of the value that enc writes next, relative to
// the first value of enc, in the form of a badKeyError path.
func pathOfNext(enc *jsontext.Encoder) string {
	depth := enc.StackDepth()
	if depth == 0 {
		return ""
	}

	// The pointer names the last written value. In a list, that is the item
	// before the next one, or the list itself for the first item.
	pointer := enc.StackPointer()

	if kind, length := enc.StackIndex(depth); kind == jsontext.KindBeginArray {
		if length > 0 {
			pointer = pointer.Parent()
		}

		pointer = pointer.AppendToken(strconv.FormatInt(length, 10))
	}

	var (
		path  strings.Builder
		level int
	)

	for token := range pointer.Tokens() {
		level++

		if kind, _ := enc.StackIndex(level); kind == jsontext.KindBeginArray {
			path.WriteString("[" + token + "]")
		} else {
			path.WriteString("." + token)
		}
	}

	return path.String()
}

// canHoldAnyKey reports whether a value of typ can have a map with a key of an
// interface type in it: typ has such a map type or an interface type in it. It
// is false for a type such as []string or map[string]int, which is then not
// encoded. A type with a name can have itself in it, so each such type is put
// in seen and is not read again.
func canHoldAnyKey(typ reflect.Type, seen map[reflect.Type]bool) bool {
	switch typ.Kind() { //nolint:exhaustive // the other kinds hold no value of another type
	case reflect.Interface:
		return true
	case reflect.Map, reflect.Pointer, reflect.Slice, reflect.Array, reflect.Struct:
	default:
		return false
	}

	if typ.Name() != "" {
		if seen[typ] {
			return false
		}

		if seen == nil {
			seen = map[reflect.Type]bool{}
		}

		seen[typ] = true
	}

	if typ.Kind() != reflect.Struct {
		return (typ.Kind() == reflect.Map && isAnyKey(typ.Key())) || canHoldAnyKey(typ.Elem(), seen)
	}

	//nolint:modernize // Type.Fields allocates, and the store checks each config
	for i := range typ.NumField() {
		if canHoldAnyKey(typ.Field(i).Type, seen) {
			return true
		}
	}

	return false
}
