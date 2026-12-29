// Package mapdecode decodes maps into structs with mapstructure, for the
// decodes of phenix that need a result that the library does not give.
package mapdecode

import (
	"errors"
	"fmt"
	"reflect"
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

// WithoutValues decodes input into output as [mapstructure.Decode] does. Its
// error for a value of the wrong type names the key and leaves the value out,
// for input that holds a secret. The error for a negative number in an
// unsigned field still has the number.
func WithoutValues(input, output any) error {
	err := mapstructure.Decode(input, output)
	if err == nil {
		return nil
	}

	// mapstructure ends a type error with ", value: '<the value>'".
	const value = ", value: '"

	var failed *mapstructure.Error
	if errors.As(err, &failed) {
		cleaned := make([]string, len(failed.Errors))
		for i, text := range failed.Errors {
			cleaned[i], _, _ = strings.Cut(text, value)
		}

		return &mapstructure.Error{Errors: cleaned}
	}

	if text, _, found := strings.Cut(err.Error(), value); found {
		return errors.New(text)
	}

	return err
}
