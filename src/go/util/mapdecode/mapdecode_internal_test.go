package mapdecode

import (
	"reflect"
	"testing"
)

// mapKeyStart follows the name through the type, and counts the first bracket
// as the one of a key where the type has no field for a part of the name.
func TestMapKeyStart(t *testing.T) {
	t.Parallel()

	type holder struct {
		A    map[string]string `mapstructure:"a"`
		List []struct {
			A map[string]string `mapstructure:"a"`
		} `mapstructure:"list"`
		Plain struct {
			Inner string `mapstructure:"inner"`
		} `mapstructure:"plain"`
		Dotted map[string]string `mapstructure:"plain.inner"`
	}

	// plain has a field whose name starts a longer name in the structs below.
	type plain struct {
		Plain struct {
			Inner string `mapstructure:"inner"`
		} `mapstructure:"plain"`
	}

	type longerFirst struct {
		Dotted map[string]string `mapstructure:"plain.inner"`
		Plain  struct {
			Inner string `mapstructure:"inner"`
		} `mapstructure:"plain"`
	}

	type longerBesideSquash struct {
		Dotted map[string]string `mapstructure:"plain.inner"`
		Base   plain             `mapstructure:",squash"`
	}

	type loop *loop

	typ := reflect.TypeFor[holder]()

	tests := []struct {
		name string
		text string
		typ  reflect.Type
		want int
	}{
		{name: "map key", text: "a[k]' expected type", typ: typ, want: 1},
		{name: "map with no entry in the name", text: "a' expected a map, got 'string'", typ: typ, want: -1},
		{name: "map key after a list index", text: "list[3].a[k]' expected type", typ: typ, want: 9},
		{name: "list index only", text: "list[3]' expected a map, got 'int'", typ: typ, want: -1},
		{name: "name that only starts with the name of a field", text: "ab[k]' expected type", typ: typ, want: 2},
		{name: "name of no field", text: "zz[k]' expected type", typ: typ, want: 2},
		{name: "list index with no end", text: "list[3", typ: typ, want: 4},
		{name: "longest name of a field", text: "plain.inner[k]' expected type", typ: typ, want: 11},
		{
			name: "longest name of a field that comes first", text: "plain.inner[k]' expected type",
			typ: reflect.TypeFor[longerFirst](), want: 11,
		},
		{
			name: "longest name beside a squashed struct", text: "plain.inner[k]' expected type",
			typ: reflect.TypeFor[longerBesideSquash](), want: 11,
		},
		{name: "pointer type that points to itself", text: "a[k]' expected type", typ: reflect.TypeFor[loop](), want: 1},
		{name: "no type", text: "zz[k]' expected type", typ: nil, want: 2},
		{name: "no type and no closing quote", text: "zz[k", typ: nil, want: 2},
		{name: "bracket after the closing quote", text: "zz' got unconvertible type '[]int'", typ: nil, want: -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := mapKeyStart(tt.text, tt.typ); got != tt.want {
				t.Errorf("mapKeyStart(%q) = %d, want %d", tt.text, got, tt.want)
			}
		})
	}
}
