package mapdecode_test

import (
	"encoding/json"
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

// tokenHolder has maps whose keys are secrets, as the tokens of a user are.
type tokenHolder struct {
	Name   string            `mapstructure:"name"`
	Tokens map[string]string `mapstructure:"tokens"`
	Groups []struct {
		Tokens map[string]string `mapstructure:"tokens"`
	} `mapstructure:"groups"`
	Nested   map[string]map[string]string `mapstructure:"nested"`
	Untagged map[string]string
}

// The error for an entry of a map leaves the key of the entry out, because the
// key can be a secret. An index of a list stays.
func TestWithoutValuesHidesMapKeys(t *testing.T) {
	t.Parallel()

	const marker = "s3cr3t-marker"

	tokens := func(key string) map[string]any {
		return map[string]any{"name": "g", "tokens": map[string]any{"good": "note", key: 5}}
	}

	tests := []struct {
		name  string
		input any
		want  string // the name of the field in the error
	}{
		{name: "token of a user", input: tokens("c2VjcmV0LW1hcmtlcg=="), want: "'tokens[...]'"},
		{name: "key of digits", input: tokens("20261229"), want: "'tokens[...]'"},
		{name: "empty key", input: tokens(""), want: "'tokens[...]'"},
		{name: "key with a closing bracket", input: tokens("12]" + marker), want: "'tokens[...]'"},
		{name: "key that looks like a path", input: tokens("0].name" + marker + "[1"), want: "'tokens[...]'"},
		{name: "key with a quote", input: tokens(marker + "' expected type '" + marker), want: "'tokens[...]'"},
		{name: "key with the text that starts a value", input: tokens(marker + ", value: '" + marker), want: "'tokens[...]'"},
		{
			name: "map in a list",
			input: map[string]any{"groups": []any{
				map[string]any{"tokens": map[string]any{}}, map[string]any{"tokens": map[string]any{marker: 5}},
			}},
			want: "'groups[1].tokens[...]'",
		},
		{
			name:  "map in a map",
			input: map[string]any{"nested": map[string]any{marker + "-outer": map[string]any{marker + "-inner": 5}}},
			want:  "'nested[...]'",
		},
		{name: "field with no tag", input: map[string]any{"Untagged": map[string]any{marker: 5}}, want: "'Untagged[...]'"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := mapdecode.WithoutValues(tt.input, new(tokenHolder))
			if err == nil {
				t.Fatal("WithoutValues() error = nil, want an error")
			}

			for _, leak := range []string{marker, "c2VjcmV0", "20261229"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("WithoutValues() error = %q, want no %q in it", err, leak)
				}
			}

			if !strings.Contains(err.Error(), tt.want+": a map entry does not decode") {
				t.Errorf("WithoutValues() error = %q, want the name %s in it", err, tt.want)
			}
		})
	}

	t.Run("map that is the whole value", func(t *testing.T) {
		t.Parallel()

		err := mapdecode.WithoutValues(map[string]any{marker: 5}, &map[string]string{})
		if err == nil || strings.Contains(err.Error(), marker) || !strings.Contains(err.Error(), "'[...]'") {
			t.Errorf("WithoutValues() error = %v, want the name '[...]' and not %q", err, marker)
		}
	})
}

// squashBase is a struct that squashHolder holds with the squash option, so
// mapstructure names its fields as fields of squashHolder.
type squashBase struct {
	Items []struct {
		Name string `mapstructure:"name"`
	} `mapstructure:"items"`
	Tokens map[string]string `mapstructure:"tokens"`
}

type squashHolder struct {
	Base squashBase `mapstructure:",squash"`
}

// hiddenBase is squashBase as a type that is not exported.
type hiddenBase squashBase

// selfPointer is a pointer type that points to itself.
type selfPointer *selfPointer

// selfSquash squashes its own type.
type selfSquash struct {
	*selfSquash `mapstructure:",squash"` //nolint:unused // only its type matters: mapdecode reads it through reflection

	Name string `mapstructure:"name"`
}

// Where the type of the target does not tell a map key from a list index, the
// error hides from the first bracket. An index that the type does tell stays.
func TestWithoutValuesHidesKeysOfOtherTargets(t *testing.T) {
	t.Parallel()

	const marker = "s3cr3t-marker"

	entry := map[string]any{marker: 5}

	var behindInterface any = new(tokenHolder)

	tests := []struct {
		name   string
		input  any
		target any
		want   string
	}{
		{
			name: "target behind an interface", input: map[string]any{"tokens": entry}, target: &behindInterface,
			want: "'tokens[...]': a map entry does not decode",
		},
		{
			name: "field of any type that holds a map", input: map[string]any{"any": entry},
			target: &struct {
				Any any `mapstructure:"any"`
			}{Any: map[string]string{}},
			want: "'any[...]': a map entry does not decode",
		},
		{
			name: "map of the keys that no field takes", input: map[string]any{"name": "g", marker: 5},
			target: &struct {
				Name  string            `mapstructure:"name"`
				Other map[string]string `mapstructure:",remain"`
			}{},
			want: "'[...]': a map entry does not decode",
		},
		{
			name: "map in an array", input: map[string]any{"groups": []any{map[string]any{}, map[string]any{"tokens": entry}}},
			// mapstructure cannot fill an array of structs that hold a map.
			target: &struct {
				Groups [2]*struct {
					Tokens map[string]string `mapstructure:"tokens"`
				} `mapstructure:"groups"`
			}{},
			want: "'groups[1].tokens[...]': a map entry does not decode",
		},
		{
			name: "map of a squashed struct", input: map[string]any{"tokens": entry}, target: new(squashHolder),
			want: "'tokens[...]': a map entry does not decode",
		},
		{
			name:   "list of a squashed struct",
			input:  map[string]any{"items": []any{map[string]any{"name": "a"}, map[string]any{"name": []any{marker}}}},
			target: new(squashHolder),
			want:   "'items[1].name' expected type 'string', got unconvertible type '[]interface {}'",
		},
		{
			name:  "list of a squashed pointer",
			input: map[string]any{"items": []any{map[string]any{"name": "a"}, map[string]any{"name": []any{marker}}}},
			target: &struct {
				Base *squashBase `mapstructure:",squash"`
			}{Base: new(squashBase)},
			want: "'items[1].name' expected type 'string', got unconvertible type '[]interface {}'",
		},
		{
			name:  "list of a squashed struct that is not exported",
			input: map[string]any{"items": []any{map[string]any{"name": "a"}, map[string]any{"name": []any{marker}}}},
			target: &struct {
				hiddenBase `mapstructure:",squash"`
			}{},
			want: "'items[1].name' expected type 'string', got unconvertible type '[]interface {}'",
		},
		{
			name:  "list of a squashed struct with another option",
			input: map[string]any{"items": []any{map[string]any{"name": "a"}, map[string]any{"name": []any{marker}}}},
			target: &struct {
				Base squashBase `mapstructure:",omitempty,squash"`
			}{},
			want: "'items[1].name' expected type 'string', got unconvertible type '[]interface {}'",
		},
		{
			name: "name that a list and a squashed map have", input: map[string]any{"x": entry},
			target: &struct {
				X    []string `mapstructure:"x"`
				Base struct {
					X map[string]string `mapstructure:"x"`
				} `mapstructure:",squash"`
			}{},
			want: "'x[...]': a map entry does not decode",
		},
		{
			name: "squashed pointer type that points to itself", input: map[string]any{"name": []any{marker}},
			target: &struct {
				Loop selfPointer `mapstructure:",squash"`
				Name string      `mapstructure:"name"`
			}{},
			want: "'name' expected type 'string', got unconvertible type '[]interface {}'",
		},
		{
			name:  "list in a struct field",
			input: map[string]any{"role": map[string]any{"policies": []any{map[string]any{}, map[string]any{"name": []any{marker}}}}},
			target: &struct {
				Role struct {
					Policies []struct {
						Name string `mapstructure:"name"`
					} `mapstructure:"policies"`
				} `mapstructure:"role"`
			}{},
			want: "'role.policies[1].name' expected type 'string', got unconvertible type '[]interface {}'",
		},
		{
			name: "number of the json.Number type", input: map[string]any{"port": json.Number("12345.678")},
			target: &struct {
				Port int `mapstructure:"port"`
			}{},
			want: "a value does not decode",
		},
		{
			name: "number that an unsigned field cannot hold", input: map[string]any{"counts": map[string]any{marker: -7}},
			target: &struct {
				Counts map[string]uint `mapstructure:"counts"`
			}{},
			want: "cannot parse 'counts[...]': a map entry does not decode",
		},
		{
			name: "error with a name that has no quotes", input: map[string]any{"numbers": map[string]any{marker: json.Number("1.5")}},
			target: &struct {
				Numbers map[string]int `mapstructure:"numbers"`
			}{},
			want: "a value does not decode",
		},
		{
			name: "error with a type in the first quotes", input: struct{ A []string }{A: []string{marker}}, target: &map[string]string{},
			want: "a value does not decode",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := mapdecode.WithoutValues(tt.input, tt.target)
			if err == nil {
				t.Fatal("WithoutValues() error = nil, want an error")
			}

			for _, leak := range []string{marker, "1.5", "12345"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("WithoutValues() error = %q, want no %q in it", err, leak)
				}
			}

			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("WithoutValues() error = %q, want %q in it", err, tt.want)
			}
		})
	}
}

// A struct that squashes its own type does not stop the search for a field.
func TestWithoutValuesWithASelfSquash(t *testing.T) {
	t.Parallel()

	err := mapdecode.WithoutValues(map[string]any{"name": []any{"s3cr3t-marker"}}, new(selfSquash))
	if err == nil || strings.Contains(err.Error(), "s3cr3t-marker") || !strings.Contains(err.Error(), "'name' expected type 'string'") {
		t.Errorf("WithoutValues() error = %v, want the type error of name with no value", err)
	}
}

// A target that mapstructure refuses gives the error of mapstructure.
func TestWithoutValuesWithNoTarget(t *testing.T) {
	t.Parallel()

	input := map[string]any{"tokens": map[string]any{"key": 5}}

	for name, target := range map[string]any{"nil": nil, "not a pointer": tokenHolder{}} {
		err, want := mapdecode.WithoutValues(input, target), mapstructure.Decode(input, target)
		if err == nil || want == nil || err.Error() != want.Error() {
			t.Errorf("WithoutValues(target %s) error = %v, want the error of mapstructure.Decode: %v", name, err, want)
		}
	}
}

// No key of a map entry that does not decode is in the error of WithoutValues,
// for a key of any text.
func TestWithoutValuesMapKeyProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		marker := "mark-" + strconv.Itoa(rapid.IntRange(10_000_000, 99_999_999).Draw(t, "number"))
		around := rapid.StringOfN(rapid.RuneFrom([]rune("a1[].',: =")), 0, 8, -1)

		entries := map[string]any{"good": "note"}
		for range rapid.IntRange(1, 3).Draw(t, "entries") {
			entries[around.Draw(t, "before")+marker+around.Draw(t, "after")] = 5
		}

		err := mapdecode.WithoutValues(map[string]any{"tokens": entries}, new(tokenHolder))
		if err == nil {
			t.Fatalf("WithoutValues(%v) error = nil, want an error", entries)
		}

		if strings.Contains(err.Error(), marker) {
			t.Fatalf("WithoutValues(%v) error = %q, want no %q in it", entries, err, marker)
		}

		if !strings.Contains(err.Error(), "'tokens[...]': a map entry does not decode") {
			t.Fatalf("WithoutValues(%v) error = %q, want the name 'tokens[...]' in it", entries, err)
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
