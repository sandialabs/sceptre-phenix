package mapdecode_test

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/mitchellh/mapstructure"
	"pgregory.net/rapid"

	"phenix/util/mapdecode"
)

// weakDrive has a number of each kind that a weak decode converts.
type weakDrive struct {
	Image     string  `mapstructure:"image"`
	Partition *int    `mapstructure:"inject_partition"`
	Size      int     `mapstructure:"size"`
	Count     uint    `mapstructure:"count"`
	Ratio     float64 `mapstructure:"ratio"`
	Cache     bool    `mapstructure:"cache"`
}

type weakNode struct {
	Name   string      `mapstructure:"name"`
	Drives []weakDrive `mapstructure:"drives"`
}

// weakNumberKeys are the keys of weakDrive that hold a number.
func weakNumberKeys() []string {
	return []string{"count", "inject_partition", "ratio", "size"}
}

// Weak converts text to numbers and numbers to text, as mapstructure does.
func TestWeakConverts(t *testing.T) {
	t.Parallel()

	input := map[string]any{
		"name": 7,
		"drives": []any{
			map[string]any{"image": "a.qc2", "inject_partition": "2", "size": "10", "count": "3", "ratio": "0.5", "cache": "true"},
			map[string]any{"image": "", "cache": "", "inject_partition": nil},
		},
	}

	var got, want weakNode

	if err := mapdecode.Weak(input, &got); err != nil {
		t.Fatalf("Weak() error = %v", err)
	}

	//nolint:forbidigo // the decode to compare with
	if err := mapstructure.WeakDecode(input, &want); err != nil {
		t.Fatalf("mapstructure.WeakDecode() error = %v", err)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Weak() differs from mapstructure.WeakDecode() (-want +got):\n%s", diff)
	}

	first := got.Drives[0]
	if got.Name != "7" || first.Partition == nil || *first.Partition != 2 || first.Size != 10 || first.Count != 3 || !first.Cache {
		t.Errorf("Weak() = %+v, want the name 7 and the numbers 2, 10 and 3 in the first drive", got)
	}

	if got.Drives[1].Partition != nil {
		t.Errorf("Weak() partition of the second drive = %d, want none", *got.Drives[1].Partition)
	}
}

// Empty text for a number is an error that names the key. mapstructure gives 0.
func TestWeakRefusesEmptyNumbers(t *testing.T) {
	t.Parallel()

	for _, key := range weakNumberKeys() {
		t.Run(key, func(t *testing.T) {
			t.Parallel()

			input := map[string]any{"drives": []any{map[string]any{"image": "a.qc2"}, map[string]any{key: ""}}}

			var got weakNode

			err := mapdecode.Weak(input, &got)
			if err == nil {
				t.Fatalf("Weak(%s: \"\") = %+v, want an error", key, got)
			}

			for _, want := range []string{"drives[1]." + key, "empty text is not a number"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Weak(%s: \"\") error = %q, want %q in it", key, err, want)
				}
			}
		})
	}
}

// Weak decodes into a value behind an interface, as the versioned specs of
// phenix are, and refuses empty text for a number there also.
func TestWeakDecodesBehindAnInterface(t *testing.T) {
	t.Parallel()

	var target any = new(weakNode)

	if err := mapdecode.Weak(map[string]any{"name": "rtr", "drives": []any{map[string]any{"size": "4"}}}, &target); err != nil {
		t.Fatalf("Weak() error = %v", err)
	}

	got, ok := target.(*weakNode)
	if !ok || got.Name != "rtr" || len(got.Drives) != 1 || got.Drives[0].Size != 4 {
		t.Errorf("Weak() = %#v, want a *weakNode with the name rtr and one drive of size 4", target)
	}

	target = new(weakNode)

	if err := mapdecode.Weak(map[string]any{"drives": []any{map[string]any{"size": ""}}}, &target); err == nil {
		t.Errorf("Weak(size: \"\") = %#v, want an error", target)
	}
}

// genWeakValue draws a value for a key of weakDrive: text, a number, a
// boolean, or nothing. Some of the text is not a number, and none is empty.
func genWeakValue() *rapid.Generator[any] {
	return rapid.OneOf(
		rapid.Just[any](nil),
		rapid.Map(rapid.IntRange(0, 1000), func(n int) any { return n }),
		rapid.Map(rapid.IntRange(0, 1000), func(n int) any { return strconv.Itoa(n) }),
		rapid.Map(rapid.Float64Range(0, 1000), func(f float64) any { return f }),
		rapid.Map(rapid.Bool(), func(b bool) any { return b }),
		rapid.Map(rapid.SampledFrom([]string{"x", "1.5", "true", "0x10", " "}), func(s string) any { return s }),
	)
}

// Weak gives the result or the error of mapstructure.WeakDecode for input
// that has no empty text. With empty text for a number it names each such key.
func TestWeakProperties(t *testing.T) {
	t.Parallel()

	keys := []string{"cache", "count", "image", "inject_partition", "ratio", "size"}

	rapid.Check(t, func(t *rapid.T) {
		drive := make(map[string]any, len(keys))

		for _, key := range keys {
			if rapid.Bool().Draw(t, "has "+key) {
				drive[key] = genWeakValue().Draw(t, key)
			}
		}

		var got, want weakNode

		gotErr := mapdecode.Weak(map[string]any{"drives": []any{maps.Clone(drive)}}, &got)
		//nolint:forbidigo // the decode to compare with
		wantErr := mapstructure.WeakDecode(map[string]any{"drives": []any{maps.Clone(drive)}}, &want)

		if (gotErr == nil) != (wantErr == nil) || (gotErr != nil && gotErr.Error() != wantErr.Error()) {
			t.Fatalf("Weak(%v) error = %v, want the error of mapstructure.WeakDecode: %v", drive, gotErr, wantErr)
		}

		if diff := cmp.Diff(want, got); gotErr == nil && diff != "" {
			t.Fatalf("Weak(%v) differs from mapstructure.WeakDecode() (-want +got):\n%s", drive, diff)
		}

		empty := rapid.SliceOfNDistinct(rapid.SampledFrom(weakNumberKeys()), 1, -1, rapid.ID[string]).Draw(t, "empty")
		for _, key := range empty {
			drive[key] = ""
		}

		err := mapdecode.Weak(map[string]any{"drives": []any{drive}}, new(weakNode))
		if err == nil {
			t.Fatalf("Weak(%v) error = nil, want an error for the empty text", drive)
		}

		for _, key := range empty {
			if want := fmt.Sprintf("error decoding 'drives[0].%s': empty text is not a number", key); !strings.Contains(err.Error(), want) {
				t.Fatalf("Weak(%v) error = %q, want %q in it", drive, err, want)
			}
		}
	})
}

// credentials has only text fields, as the secrets of a config are.
type credentials struct {
	Name   string `mapstructure:"name"`
	Secret string `mapstructure:"secret"`
	Peers  []struct {
		Key string `mapstructure:"key"`
	} `mapstructure:"peers"`
}

// WithoutValues decodes as mapstructure does, and cuts only the value from an
// error.
func TestWithoutValues(t *testing.T) {
	t.Parallel()

	const marker = "s3cr3t-marker"

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		var got credentials

		if err := mapdecode.WithoutValues(map[string]any{"name": "rtr", "secret": marker}, &got); err != nil || got.Secret != marker {
			t.Errorf("WithoutValues() = %+v, %v, want the secret %q and no error", got, err, marker)
		}
	})

	t.Run("field of a struct", func(t *testing.T) {
		t.Parallel()

		err := mapdecode.WithoutValues(map[string]any{"secret": []any{marker}}, new(credentials))

		var failed *mapstructure.Error
		if !errors.As(err, &failed) || strings.Contains(err.Error(), marker) || !strings.Contains(err.Error(), "'secret'") {
			t.Errorf("WithoutValues() error = %v, want a *mapstructure.Error that names the key and not %q", err, marker)
		}
	})

	t.Run("each field of the wrong type", func(t *testing.T) {
		t.Parallel()

		input := map[string]any{
			"name":   []any{marker + "-1"},
			"secret": 12345678,
			"peers":  []any{map[string]any{"key": "ok"}, map[string]any{"key": map[string]any{"k": marker + "-2"}}},
		}

		err := mapdecode.WithoutValues(input, new(credentials))
		if err == nil {
			t.Fatal("WithoutValues() error = nil, want an error")
		}

		for _, leak := range []string{marker, "12345678"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("WithoutValues() error = %q, want no %q in it", err, leak)
			}
		}

		for _, key := range []string{"'name'", "'secret'", "'peers[1].key'"} {
			if !strings.Contains(err.Error(), key) {
				t.Errorf("WithoutValues() error = %q, want the key %s in it", err, key)
			}
		}
	})

	t.Run("value that has the text that starts a value", func(t *testing.T) {
		t.Parallel()

		err := mapdecode.WithoutValues(map[string]any{"secret": []any{marker + ", value: '" + marker}}, new(credentials))
		if err == nil || strings.Contains(err.Error(), marker) || !strings.Contains(err.Error(), "'secret'") {
			t.Errorf("WithoutValues() error = %v, want the key and not %q", err, marker)
		}
	})

	t.Run("value that is not in a struct", func(t *testing.T) {
		t.Parallel()

		var got string

		err := mapdecode.WithoutValues([]any{marker}, &got)
		if err == nil || strings.Contains(err.Error(), marker) || !strings.Contains(err.Error(), "expected type 'string'") {
			t.Errorf("WithoutValues() error = %v, want the expected type and not %q", err, marker)
		}
	})

	t.Run("error with no value in it", func(t *testing.T) {
		t.Parallel()

		err, want := mapdecode.WithoutValues("text", new(credentials)), mapstructure.Decode("text", new(credentials))
		if err == nil || want == nil || err.Error() != want.Error() {
			t.Errorf("WithoutValues() error = %v, want the error of mapstructure.Decode: %v", err, want)
		}
	})
}

// wrongValue is a value that is not text, and the text that an error must not
// have.
type wrongValue struct {
	value any
	leak  string
}

// genWrongValue draws a value of a wrong type for a text field.
func genWrongValue() *rapid.Generator[wrongValue] {
	return rapid.Custom(func(t *rapid.T) wrongValue {
		number := rapid.IntRange(10_000_000, 99_999_999).Draw(t, "number")
		marker := "mark-" + strconv.Itoa(number)

		switch rapid.IntRange(0, 4).Draw(t, "shape") {
		case 0:
			return wrongValue{value: number, leak: strconv.Itoa(number)}
		case 1:
			return wrongValue{value: float64(number) + 0.5, leak: fmt.Sprint(float64(number) + 0.5)}
		case 2:
			return wrongValue{value: []any{marker}, leak: marker}
		case 3:
			return wrongValue{value: map[string]any{"k": marker}, leak: marker}
		default:
			return wrongValue{value: []any{map[string]any{marker: true}}, leak: marker}
		}
	})
}

// No value of a wrong type is in the error of WithoutValues, for any number of
// such values, and the error names the key of each one.
func TestWithoutValuesProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		wrong := map[string]wrongValue{}
		input := map[string]any{}

		for _, key := range []string{"name", "secret"} {
			if rapid.Bool().Draw(t, key+" is wrong") {
				wrong["'"+key+"'"] = genWrongValue().Draw(t, key)
				input[key] = wrong["'"+key+"'"].value
			} else {
				input[key] = "text"
			}
		}

		peers := make([]any, rapid.IntRange(0, 4).Draw(t, "peers"))
		for i := range peers {
			peer := map[string]any{"key": "text"}

			if rapid.Bool().Draw(t, "peer is wrong") {
				name := fmt.Sprintf("'peers[%d].key'", i)
				wrong[name] = genWrongValue().Draw(t, name)
				peer["key"] = wrong[name].value
			}

			peers[i] = peer
		}

		input["peers"] = peers

		var got credentials

		err := mapdecode.WithoutValues(input, &got)

		if len(wrong) == 0 {
			if err != nil || got.Name != "text" || got.Secret != "text" || len(got.Peers) != len(peers) {
				t.Fatalf("WithoutValues(%v) = %+v, %v, want each text and no error", input, got, err)
			}

			return
		}

		if err == nil {
			t.Fatalf("WithoutValues(%v) error = nil, want an error", input)
		}

		for _, key := range slices.Sorted(maps.Keys(wrong)) {
			if strings.Contains(err.Error(), wrong[key].leak) {
				t.Fatalf("WithoutValues(%v) error = %q, want no %q in it", input, err, wrong[key].leak)
			}

			if !strings.Contains(err.Error(), key) {
				t.Fatalf("WithoutValues(%v) error = %q, want the key %s in it", input, err, key)
			}
		}
	})
}
