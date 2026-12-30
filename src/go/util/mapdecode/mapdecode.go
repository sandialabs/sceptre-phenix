// Package mapdecode decodes maps into structs with mapstructure, for the
// decodes of phenix that need a result that the library does not give.
package mapdecode

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/mitchellh/mapstructure"
)

// errEmptyNumber is the error of empty text where a number goes.
var errEmptyNumber = errors.New("empty text is not a number")

// Weak decodes input into output as [mapstructure.WeakDecode] does, with one
// difference: empty text for a number is an error. mapstructure turns it into
// 0, which hides a ${NAME} placeholder that has no value.
func Weak(input, output any) error {
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		DecodeHook:       mapstructure.DecodeHookFuncValue(refuseEmptyNumber),
		WeaklyTypedInput: true,
		Result:           output,
	})
	if err != nil {
		return fmt.Errorf("creating the decoder: %w", err)
	}

	return decoder.Decode(input)
}

// refuseEmptyNumber is the decode hook of [Weak]. It changes no value.
func refuseEmptyNumber(from, to reflect.Value) (any, error) {
	if from.Kind() == reflect.String && from.Len() == 0 && (to.CanInt() || to.CanUint() || to.CanFloat()) {
		return nil, errEmptyNumber
	}

	return from.Interface(), nil
}

// WithoutValues decodes input into output as [mapstructure.Decode] does, for
// input that holds a secret. Its error for a value of the wrong type names the
// key and leaves the value out. For an entry of a map, the error also leaves
// the key of the entry out, because a map can hold secrets as its keys. An
// error that has its name in no known place becomes "a value does not decode"
// when it has a bracket, which can hold a key, or when it is for a json.Number,
// which it shows. One value stays: the error for a negative number in an
// unsigned field has the number, unless the field is an entry of a map or the
// number is a json.Number.
func WithoutValues(input, output any) error {
	err := mapstructure.Decode(input, output)
	if err == nil {
		return nil
	}

	target := targetType(output)

	var failed *mapstructure.Error
	if errors.As(err, &failed) {
		cleaned := make([]string, len(failed.Errors))
		for i, text := range failed.Errors {
			cleaned[i] = clean(text, target)
		}

		return &mapstructure.Error{Errors: cleaned}
	}

	if text := clean(err.Error(), target); text != err.Error() {
		return errors.New(text)
	}

	return err
}

// maxPointers is the most pointers that the code follows from one value or
// type. A pointer type can point to itself.
const maxPointers = 16

// targetType returns the type that a decode into output fills, which is the
// type behind the pointers and the interfaces of output. It is nil when output
// has no value.
func targetType(output any) reflect.Type {
	value := reflect.ValueOf(output)

	for range maxPointers {
		if !value.IsValid() || (value.Kind() != reflect.Pointer && value.Kind() != reflect.Interface) || value.IsNil() {
			break
		}

		value = value.Elem()
	}

	if !value.IsValid() {
		return nil
	}

	return value.Type()
}

// behindPointers returns the type that typ points to, through each pointer.
// It is nil for a nil type and for a pointer type that leads back to itself.
func behindPointers(typ reflect.Type) reflect.Type {
	for range maxPointers {
		if typ == nil || typ.Kind() != reflect.Pointer {
			return typ
		}

		typ = typ.Elem()
	}

	return nil
}

// clean returns text, one error of a decode into a value of the type target,
// without the value and without the key of a map entry.
func clean(text string, target reflect.Type) string {
	// mapstructure ends a type error with ", value: '<the value>'".
	text, _, _ = strings.Cut(text, ", value: '")

	start := nameStart(text)
	if start < 0 {
		// The name is in no known place, so a bracket can be the one of a key.
		// The error for a json.Number has the number.
		if strings.Contains(text, "[") || strings.HasPrefix(text, "error decoding json.Number") {
			return "a value does not decode"
		}

		return text
	}

	key := mapKeyStart(text[start:], target)
	if key < 0 {
		return text
	}

	return text[:start+key] + "[...]': a map entry does not decode"
}

// nameStart returns the index in text of the name of the field, for each form
// of error that starts with the name in quotes, or -1.
func nameStart(text string) int {
	for _, prefix := range []string{"'", "cannot parse '"} {
		if strings.HasPrefix(text, prefix) {
			return len(prefix)
		}
	}

	return -1
}

// mapKeyStart returns the index in name of the bracket that opens the first
// map key, or -1 when it finds none. name starts with the name of a field as
// mapstructure writes it (ipsec[0].secret) and can have more text after it. typ
// is the type that the decode fills: it tells a map key from a list index, so
// no text of a key is read. Where typ does not tell what a part of the name is,
// the first bracket of that part counts as the one of a key.
func mapKeyStart(name string, typ reflect.Type) int {
	at := 0

	for {
		typ = behindPointers(typ)
		if typ == nil {
			return firstBracket(name, at)
		}

		switch typ.Kind() { //nolint:exhaustive // a value of each other kind has no entries
		case reflect.Map:
			if strings.HasPrefix(name[at:], "[") {
				return at
			}

			return -1
		case reflect.Slice, reflect.Array:
			if !strings.HasPrefix(name[at:], "[") {
				return -1
			}

			end := strings.IndexByte(name[at:], ']')
			if end < 0 {
				return at
			}

			at += end + 1
			typ = typ.Elem()
		case reflect.Struct:
			rest := strings.TrimPrefix(name[at:], ".")

			field, length := fieldAt(rest, typ)
			if field == nil {
				return firstBracket(name, at)
			}

			at = len(name) - len(rest) + length
			typ = field
		case reflect.Interface:
			return firstBracket(name, at)
		default:
			return -1
		}
	}
}

// fieldAt returns the type of the field of the struct typ whose name starts
// name, and the length of that name. The type is nil when no field has the
// name, and when fields of different types have it, which a squashed struct
// allows. seen holds the types that the search is in, for a struct that
// squashes itself.
func fieldAt(name string, typ reflect.Type, seen ...reflect.Type) (reflect.Type, int) {
	if slices.Contains(seen, typ) {
		return nil, 0
	}

	var (
		found  reflect.Type
		length int
	)

	// keep takes a field that has the first n bytes of name as its name.
	keep := func(field reflect.Type, n int) {
		switch {
		case n > length:
			found, length = field, n
		case n == length && n > 0 && field != found:
			found = nil
		}
	}

	for i := range typ.NumField() {
		field := typ.Field(i)

		tag, options, _ := strings.Cut(field.Tag.Get("mapstructure"), ",")

		// mapstructure names the fields of a squashed struct as fields of typ.
		if slices.Contains(strings.Split(options, ","), "squash") {
			if inner := behindPointers(field.Type); inner != nil && inner.Kind() == reflect.Struct {
				keep(fieldAt(name, inner, append(seen, typ)...))
			}

			continue
		}

		if !field.IsExported() {
			continue
		}

		if tag == "" {
			tag = field.Name
		}

		// The name of a field ends at a dot, at a bracket, or at the closing quote.
		if rest, ok := strings.CutPrefix(name, tag); ok && (rest == "" || strings.ContainsAny(rest[:1], ".['")) {
			keep(field.Type, len(tag))
		}
	}

	return found, length
}

// firstBracket returns the index of the first bracket in name at or after
// from and before the quote that closes the name, or -1.
func firstBracket(name string, from int) int {
	end := strings.IndexByte(name[from:], '\'')
	if end < 0 {
		end = len(name) - from
	}

	bracket := strings.IndexByte(name[from:from+end], '[')
	if bracket < 0 {
		return -1
	}

	return from + bracket
}
