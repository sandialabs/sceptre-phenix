package store

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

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
	value := map[string]any{"nodes": []any{map[string]any{"a": 1}, map[any]any{"b": map[any]any{"c": "x"}}}}

	allocs := testing.AllocsPerRun(100, func() {
		if err := CheckMapKeys("spec", value); err != nil {
			t.Errorf("CheckMapKeys(spec, %v) = %v, want nil", value, err)
		}
	})

	if allocs != 0 {
		t.Errorf("CheckMapKeys(spec, %v) allocates %v times, want 0", value, allocs)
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
