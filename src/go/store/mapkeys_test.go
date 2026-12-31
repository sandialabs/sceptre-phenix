package store

import (
	"encoding"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// mapKeysNamed is a map type that is not map[string]any.
type mapKeysNamed map[string]any

// mapKeysText is a text type that is not string.
type mapKeysText string

// mapKeysStruct is a value as an app puts it in the status of an experiment.
type mapKeysStruct struct {
	Name   string
	Meta   map[string]any
	Tagged map[any]any `json:"tagged"`
	Unused map[any]any `json:"-"`
	hidden map[any]any //nolint:unused // a field that encoding/json does not write
}

// mapKeysInner is a struct that mapKeysOuter and mapKeysOuterPointer embed.
// encoding/json writes its exported field, though its type is not exported.
type mapKeysInner struct {
	Meta map[any]any
}

type mapKeysOuter struct {
	mapKeysInner //nolint:unused // encoding/json reads it
}

type mapKeysOuterPointer struct {
	*mapKeysInner //nolint:unused // encoding/json reads it
}

// mapKeysJSON writes its own JSON, so its map is not in the JSON.
type mapKeysJSON struct {
	Keys map[any]any
}

func (mapKeysJSON) MarshalJSON() ([]byte, error) { //nolint:unparam // the signature of json.Marshaler
	return []byte(`"x"`), nil
}

// mapKeysPointerJSON writes its own JSON only when encoding/json can take its
// address, as it can for an item of a list and cannot for a value of a map.
type mapKeysPointerJSON struct {
	Keys map[any]any
}

func (*mapKeysPointerJSON) MarshalJSON() ([]byte, error) { //nolint:unparam // the signature of json.Marshaler
	return []byte(`"x"`), nil
}

// mapKeysOwnMap is a map type that writes its own JSON, so its keys are not in
// the JSON.
type mapKeysOwnMap map[any]any

func (mapKeysOwnMap) MarshalJSON() ([]byte, error) { //nolint:unparam // the signature of json.Marshaler
	return []byte(`"x"`), nil
}

// mapKeysTextMap, mapKeysAppendMap and mapKeysToMap are map types that write
// their own text or JSON with the other methods that encoding/json calls.
type (
	mapKeysTextMap   map[any]any
	mapKeysAppendMap map[any]any
	mapKeysToMap     map[any]any
)

func (mapKeysTextMap) MarshalText() ([]byte, error) { //nolint:unparam // the signature of encoding.TextMarshaler
	return []byte("x"), nil
}

func (mapKeysAppendMap) AppendText(text []byte) ([]byte, error) { //nolint:unparam // the signature of encoding.TextAppender
	return append(text, 'x'), nil
}

func (mapKeysToMap) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.String("x"))
}

// mapKeysSelfMap and mapKeysSelfList are types that have themselves in them.
type (
	mapKeysSelfMap  map[string]mapKeysSelfMap
	mapKeysSelfList []mapKeysSelfList
)

// mapKeysOwnText writes its own text, so its map is not in the JSON.
type mapKeysOwnText struct {
	Keys map[any]any
}

func (mapKeysOwnText) MarshalText() ([]byte, error) { //nolint:unparam // the signature of encoding.TextMarshaler
	return []byte("x"), nil
}

// TestCheckMapKeys checks that CheckMapKeys accepts text keys at any depth, and
// names the key, its type and the path of its map for each other key.
func TestCheckMapKeys(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		root  string
		value any
		want  string // the error text after that of ErrMapKey, or "" for no error
	}{
		{name: "nil", root: "spec", value: nil, want: ""},
		{name: "nil map", root: "spec", value: map[string]any(nil), want: ""},
		{name: "text", root: "spec", value: "x", want: ""},
		{
			name: "text keys",
			root: "spec",
			value: map[string]any{
				"nodes": []any{map[string]any{"1": 1}, map[any]any{"true": true, "": nil}},
				"apps":  map[any]any{"a": []any{map[any]any{"b": 1.5}}},
			},
			want: "",
		},
		{name: "map of another type", root: "spec", value: map[string]any{"vlans": map[int]string{1: "x"}}, want: ""},
		{name: "top map", root: "spec", value: map[any]any{1: "x"}, want: ": 1 (int) in spec"},
		{name: "top map with no root", root: "", value: map[any]any{1: "x"}, want: ": 1 (int)"},
		{
			name:  "nested map",
			root:  "status",
			value: map[string]any{"a": map[string]any{"b": map[any]any{true: "x"}}},
			want:  ": true (bool) in status.a.b",
		},
		{
			name:  "nested map with no root",
			root:  "",
			value: map[string]any{"a": map[string]any{"b": map[any]any{true: "x"}}},
			want:  ": true (bool) in a.b",
		},
		{
			name:  "list item",
			root:  "spec",
			value: map[string]any{"apps": []any{map[string]any{"metadata": map[any]any{1: "x", "a": "y"}}}},
			want:  ": 1 (int) in spec.apps[0].metadata",
		},
		{
			name:  "list in a list with no root",
			root:  "",
			value: []any{"x", []any{"y", "z", map[any]any{1.5: "x"}}},
			want:  ": 1.5 (float64) in [1][2]",
		},
		{
			name:  "under a map[any]any with text keys",
			root:  "spec",
			value: map[string]any{"a": map[any]any{"b": map[any]any{"c": map[any]any{nil: "x"}}}},
			want:  ": <nil> (<nil>) in spec.a.b.c",
		},
		{
			name:  "date",
			root:  "spec",
			value: map[string]any{"a": map[any]any{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC): "x"}},
			want:  ": 2026-01-01 00:00:00 +0000 UTC (time.Time) in spec.a",
		},
		{
			name:  "list of maps that Go code made",
			root:  "spec",
			value: map[string]any{"apps": []map[string]any{{"name": "a"}, {"metadata": map[any]any{1: "x"}}}},
			want:  ": 1 (int) in spec.apps[1].metadata",
		},
		{
			name:  "text keys in values that Go code made",
			root:  "spec",
			value: map[string]any{"apps": []map[string]any{{"metadata": map[any]any{"1": []string{"x"}}}}},
			want:  "",
		},
		{
			name:  "first item of a list that Go code made",
			root:  "",
			value: [][]map[any]any{{{1: "x"}}},
			want:  ": 1 (int) in [0][0]",
		},
		{
			name:  "later item of a list that Go code made",
			root:  "spec",
			value: []any{"x", []map[string]any{{"a": "b"}, {"c": []any{1, "y", map[any]any{2: "x"}}}}},
			want:  ": 2 (int) in spec[1][1].c[2]",
		},
		{
			name:  "named map type",
			root:  "spec",
			value: mapKeysNamed{"a": map[string]mapKeysNamed{"b": {"c": map[any]any{true: "x"}}}},
			want:  ": true (bool) in spec.a.b.c",
		},
		{
			name:  "names of digits and with a slash",
			root:  "spec",
			value: map[string]map[string]any{"101": {"a/b~c": map[any]any{1: "x"}}},
			want:  ": 1 (int) in spec.101.a/b~c",
		},
		{
			name:  "under a map with number keys",
			root:  "spec",
			value: map[int]any{7: map[any]any{1.5: "x"}},
			want:  ": 1.5 (float64) in spec.7",
		},
		{
			name:  "text of a named type as a key",
			root:  "spec",
			value: map[string]any{"a": []map[any]any{{mapKeysText("b"): "x"}}},
			want:  ": b (store.mapKeysText) in spec.a[0]",
		},
		{
			name:  "nil key in a map that Go code made",
			root:  "",
			value: [1]map[any]any{{nil: "x"}},
			want:  ": <nil> (<nil>) in [0]",
		},
		{
			name:  "keys of a type that writes its own text",
			root:  "spec",
			value: map[string]any{"a": map[encoding.TextMarshaler]any{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC): "x"}},
			want:  "",
		},
		{
			name: "field of a struct",
			root: "status",
			value: map[string]any{
				"apps": map[string]any{"tap": &mapKeysStruct{Name: "x", Meta: map[string]any{"site": map[any]any{1: "x"}}}},
			},
			want: ": 1 (int) in status.apps.tap.Meta.site",
		},
		{
			name:  "field of a struct with a JSON name",
			root:  "status",
			value: map[string]any{"tap": mapKeysStruct{Tagged: map[any]any{1: "x"}}},
			want:  ": 1 (int) in status.tap.tagged",
		},
		{
			name:  "fields of a struct that JSON does not write",
			root:  "status",
			value: map[string]any{"tap": mapKeysStruct{Unused: map[any]any{1: "x"}, hidden: map[any]any{1: "x"}}},
			want:  "",
		},
		{
			name:  "field of an embedded struct",
			root:  "status",
			value: []mapKeysOuter{{mapKeysInner{Meta: map[any]any{1: "x"}}}},
			want:  ": 1 (int) in status[0].Meta",
		},
		{
			name:  "field of an embedded pointer to a struct",
			root:  "status",
			value: mapKeysOuterPointer{&mapKeysInner{Meta: map[any]any{1: "x"}}},
			want:  ": 1 (int) in status.Meta",
		},
		{
			name:  "type that writes its own JSON",
			root:  "status",
			value: map[string]any{"tap": []mapKeysJSON{{Keys: map[any]any{1: "x"}}}},
			want:  "",
		},
		{
			name:  "type that writes its own text",
			root:  "status",
			value: map[string]any{"tap": []mapKeysOwnText{{Keys: map[any]any{1: "x"}}}},
			want:  "",
		},
		{
			name:  "pointer type that writes its own JSON, in a list",
			root:  "status",
			value: []mapKeysPointerJSON{{Keys: map[any]any{1: "x"}}},
			want:  "",
		},
		{
			name:  "pointer type that writes its own JSON, in a map",
			root:  "status",
			value: map[string]mapKeysPointerJSON{"a": {Keys: map[any]any{1: "x"}}},
			want:  ": 1 (int) in status.a.Keys",
		},
		{
			name:  "map type that writes its own JSON",
			root:  "status",
			value: map[string]any{"a": mapKeysOwnMap{1: "x"}, "b": []mapKeysOwnMap{{1: "x"}}},
			want:  "",
		},
		{name: "map type with MarshalText", root: "status", value: []mapKeysTextMap{{1: "x"}}, want: ""},
		{name: "map type with AppendText", root: "status", value: []mapKeysAppendMap{{1: "x"}}, want: ""},
		{name: "map type with MarshalJSONTo", root: "status", value: []mapKeysToMap{{1: "x"}}, want: ""},
		{
			name:  "map with values that hold no other map",
			root:  "spec",
			value: map[string]any{"a": []map[any]string{{"b": "x"}, {1: "x"}}},
			want:  ": 1 (int) in spec.a[1]",
		},
		{
			name:  "types that have themselves in them",
			root:  "spec",
			value: map[string]any{"a": mapKeysSelfMap{"b": mapKeysSelfMap{}}, "c": mapKeysSelfList{mapKeysSelfList{}}},
			want:  "",
		},
		{name: "nil pointer", root: "spec", value: map[string]any{"a": (*mapKeysStruct)(nil)}, want: ""},
		{name: "value that JSON cannot write", root: "spec", value: map[string]any{"a": []map[string]any{{"b": make(chan int)}}}, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := CheckMapKeys(tt.root, tt.value)
			if tt.want == "" {
				if err != nil {
					t.Errorf("CheckMapKeys(%q, %v) = %v, want nil", tt.root, tt.value, err)
				}

				return
			}

			if !errors.Is(err, ErrMapKey) {
				t.Fatalf("CheckMapKeys(%q, %v) = %v, want %v", tt.root, tt.value, err, ErrMapKey)
			}

			if want := "a map key is not text" + tt.want; err.Error() != want {
				t.Errorf("CheckMapKeys(%q, %v) = %q, want %q", tt.root, tt.value, err, want)
			}
		})
	}
}

// TestCheckMapKeysDoesNotAllocate checks that a value with only text keys costs
// no memory, because the store checks each config that it writes. It is not
// parallel, because [testing.AllocsPerRun] counts for the whole process.
func TestCheckMapKeysDoesNotAllocate(t *testing.T) {
	value := map[string]any{
		"nodes": []any{map[string]any{"a": 1}, map[any]any{"b": map[any]any{"c": "x"}}},
		"typed": []any{[]string{"x"}, map[string]int{"a": 1}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 1.5, uint8(1)},
		"times": []time.Time{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
	}

	allocs := testing.AllocsPerRun(100, func() {
		if err := CheckMapKeys("spec", value); err != nil {
			t.Errorf("CheckMapKeys(spec, %v) = %v, want nil", value, err)
		}
	})

	if allocs != 0 {
		t.Errorf("CheckMapKeys(spec, %v) allocates %v times, want 0", value, allocs)
	}
}

// TestCheckMapKeysStopsAtACycle checks that a value that holds itself two
// times gives no error, and that the check ends. encoding/json reports the
// cycle.
func TestCheckMapKeysStopsAtACycle(t *testing.T) {
	t.Parallel()

	decoded := map[string]any{}
	decoded["a"], decoded["b"] = []any{decoded}, decoded

	type node struct {
		Parent   *node
		Children []*node
		Meta     any
	}

	typed := &node{Parent: nil, Children: nil, Meta: nil}
	typed.Children = []*node{{Parent: typed, Children: nil, Meta: nil}, {Parent: typed, Children: nil, Meta: nil}}

	for name, value := range map[string]any{"decoded": decoded, "typed": typed} {
		if err := CheckMapKeys("spec", value); err != nil {
			t.Errorf("CheckMapKeys(spec, a %s value that holds itself) = %v, want nil", name, err)
		}
	}
}

// TestCheckMapKeysOfADeepValue checks that a key far below the depth of a
// config is still an error, with its full path.
func TestCheckMapKeysOfADeepValue(t *testing.T) {
	t.Parallel()

	const depth = 1001

	var value any = map[any]any{1: "x"}
	for range depth {
		value = []any{value}
	}

	err := CheckMapKeys("spec", value)
	if want := "a map key is not text: 1 (int) in spec" + strings.Repeat("[0]", depth); err == nil || err.Error() != want {
		t.Errorf("CheckMapKeys(spec, a key under %d lists) = %v, want %.60s...", depth, err, want)
	}

	if !errors.Is(err, ErrMapKey) {
		t.Errorf("CheckMapKeys(spec, a key under %d lists) = %v, want %v", depth, err, ErrMapKey)
	}
}

// genMapKeysText draws a text key. Some look like a number.
func genMapKeysText() *rapid.Generator[string] {
	return rapid.StringMatching(`[a-c0-9]{1,2}`)
}

// genMapKeysTree draws a value with only text keys as a YAML decode gives it,
// with at most depth levels of maps and lists.
func genMapKeysTree(depth int) *rapid.Generator[any] {
	leaf := rapid.SampledFrom([]any{nil, true, 1, 1.5, "x"})
	if depth == 0 {
		return leaf
	}

	child := genMapKeysTree(depth - 1)
	textMap := rapid.MapOfN(genMapKeysText(), child, 0, 3)

	anyMap := rapid.Custom(func(t *rapid.T) any {
		out := map[any]any{}
		for key, value := range textMap.Draw(t, "entries") {
			out[key] = value
		}

		return out
	})

	return rapid.OneOf(leaf, rapid.SliceOfN(child, 0, 3).AsAny(), textMap.AsAny(), anyMap)
}

// mapKeysPath puts step, a key or an [index], before the path rest.
func mapKeysPath(step, rest string) string {
	if step == "" || rest == "" || rest[0] == '[' {
		return step + rest
	}

	return step + "." + rest
}

// CheckMapKeys accepts each tree of text keys. With one other key in a map at
// any place in the same tree, it names that key and the path of its map.
func TestCheckMapKeysProperties(t *testing.T) {
	t.Parallel()

	badKeys := []any{0, 1, 420, -7, true, false, nil, 1.5, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}

	rapid.Check(t, func(t *rapid.T) {
		siblings := genMapKeysTree(2)
		inner := map[any]any{genMapKeysText().Draw(t, "inner key"): siblings.Draw(t, "inner value")}

		var (
			tree any = inner
			path string
		)

		for _, layer := range rapid.SliceOfN(rapid.SampledFrom([]string{"list", "text map", "any map"}), 0, 4).Draw(t, "layers") {
			key := genMapKeysText().Draw(t, "key")

			switch layer {
			case "list":
				items := rapid.SliceOfN(siblings, 0, 3).Draw(t, "items")
				index := rapid.IntRange(0, len(items)).Draw(t, "index")
				tree, path = slices.Insert(items, index, tree), mapKeysPath(fmt.Sprintf("[%d]", index), path)
			case "text map":
				entries := rapid.MapOfN(genMapKeysText(), siblings, 0, 3).Draw(t, "entries")
				entries[key] = tree
				tree, path = entries, mapKeysPath(key, path)
			case "any map":
				tree, path = map[any]any{key: tree, key + "x": siblings.Draw(t, "sibling")}, mapKeysPath(key, path)
			}
		}

		root := rapid.SampledFrom([]string{"", "spec"}).Draw(t, "root")

		if err := CheckMapKeys(root, tree); err != nil {
			t.Fatalf("CheckMapKeys(%q, %v) = %v, want nil", root, tree, err)
		}

		bad := rapid.SampledFrom(badKeys).Draw(t, "bad key")
		inner[bad] = "x"

		want := fmt.Sprintf("%v: %v (%T)", ErrMapKey, bad, bad)
		if path = mapKeysPath(root, path); path != "" {
			want += " in " + path
		}

		err := CheckMapKeys(root, tree)
		if !errors.Is(err, ErrMapKey) || err.Error() != want {
			t.Fatalf("CheckMapKeys(%q, %v) = %v, want %s", root, tree, err, want)
		}
	})
}
