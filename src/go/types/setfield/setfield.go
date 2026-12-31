// Package setfield sets a field of a config by its path, as the --set flag of
// the config and workflow commands gives it: [Kind/name:]path=value.
//
// A path starts with spec and names a field of the config's schema. A list
// item is named by its index, as in nodes[0], or by the value of one of its
// fields, as in nodes[general.hostname=plc1]. The value is YAML.
package setfield

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"gopkg.in/yaml.v3"

	"phenix/store"
	"phenix/types/version"
)

var (
	// ErrSyntax is the error of a set that does not parse.
	ErrSyntax = errors.New("want [Kind/name:]spec.path=value")

	// ErrNoField is the error of a path that names no field of the config, or
	// a list item the config does not have.
	ErrNoField = errors.New("no such field")

	// ErrAmbiguous is the error of a path with no Kind/name that more than one
	// config has.
	ErrAmbiguous = errors.New("more than one config has the field")

	// ErrWrongType is the error of a value that the field's schema refuses.
	ErrWrongType = errors.New("wrong type for the field")
)

// Set is one parsed [Kind/name:]path=value. Kind and Name are "" when Arg
// names no config.
type Set struct {
	Arg   string
	Kind  string
	Name  string
	Path  string
	steps []step
	value any
}

// step is one step of a path: a mapping key, or a list item by its index or,
// when match is set, by the value of a field.
type step struct {
	key    string
	index  int
	match  []string
	equals string
}

// Parse parses each arg as [Kind/name:]path=value. It returns nil for no args.
func Parse(args []string) ([]Set, error) {
	var sets []Set

	for _, arg := range args {
		s, err := parse(arg)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", arg, err)
		}

		sets = append(sets, s)
	}

	return sets, nil
}

func parse(arg string) (Set, error) {
	s := Set{Arg: arg, Kind: "", Name: "", Path: "", steps: nil, value: nil}
	rest := arg

	// A Kind/name ends at the first colon. A path has no slash outside its
	// [...] items, and a value comes after an equals sign.
	if head, tail, ok := strings.Cut(arg, ":"); ok && strings.Contains(head, "/") && !strings.ContainsAny(head, "[=") {
		s.Kind, s.Name, _ = strings.Cut(head, "/")
		if s.Kind == "" {
			return s, ErrSyntax
		}

		rest = tail
	}

	depth := 0

	eq := strings.IndexFunc(rest, func(r rune) bool {
		switch r {
		case '[':
			depth++
		case ']':
			depth--
		}

		return r == '=' && depth == 0
	})
	if eq < 0 {
		return s, ErrSyntax
	}

	s.Path = rest[:eq]

	steps, err := parsePath(s.Path)
	if err != nil {
		return s, err
	}

	if steps[0].key != "spec" || len(steps) == 1 {
		return s, fmt.Errorf("%w: a path starts with spec", ErrSyntax)
	}

	s.steps = steps[1:]

	if err := yaml.Unmarshal([]byte(rest[eq+1:]), &s.value); err != nil {
		return s, fmt.Errorf("%w: the value is not YAML: %w", ErrSyntax, err)
	}

	return s, nil
}

// parsePath parses key(.key)* where each key may be followed by [index] or
// [field.path=value] items.
func parsePath(path string) ([]step, error) {
	var steps []step

	for rest := path; ; rest = rest[1:] {
		end := strings.IndexAny(rest, ".[")
		if end < 0 {
			end = len(rest)
		}

		if end == 0 {
			return nil, fmt.Errorf("%w: empty key in %s", ErrSyntax, path)
		}

		steps = append(steps, step{key: rest[:end], index: 0, match: nil, equals: ""})
		rest = rest[end:]

		for strings.HasPrefix(rest, "[") {
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return nil, fmt.Errorf("%w: unclosed [ in %s", ErrSyntax, path)
			}

			item, err := parseItem(rest[1:end])
			if err != nil {
				return nil, fmt.Errorf("%w in %s", err, path)
			}

			steps = append(steps, item)
			rest = rest[end+1:]
		}

		if rest == "" {
			return steps, nil
		}

		if rest[0] != '.' {
			return nil, fmt.Errorf("%w: want . or [ after ] in %s", ErrSyntax, path)
		}
	}
}

// parseItem parses the text between [ and ]: an index, or field.path=value.
func parseItem(text string) (step, error) {
	if index, err := strconv.Atoi(text); err == nil && index >= 0 {
		return step{key: "", index: index, match: nil, equals: ""}, nil
	}

	field, value, ok := strings.Cut(text, "=")
	if !ok || field == "" || slices.Contains(strings.Split(field, "."), "") {
		return step{}, fmt.Errorf("%w: want [index] or [field=value], not [%s]", ErrSyntax, text)
	}

	return step{key: "", index: -1, match: strings.Split(field, "."), equals: value}, nil
}

// Apply sets the field of each set in configs, in order, and returns the
// index in configs of the config that each set changed. A set with a
// Kind/name changes that config; one without changes the one config that has
// the field. The configs before the error may be changed.
func Apply(configs []*store.Config, sets []Set) ([]int, error) {
	at := make([]int, 0, len(sets))

	for _, s := range sets {
		i, err := s.target(configs)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", s.Arg, err)
		}

		if err := s.apply(configs[i], true); err != nil {
			return nil, fmt.Errorf("%q: %s: %w", s.Arg, configs[i].FullName(), err)
		}

		at = append(at, i)
	}

	return at, nil
}

// ConfigOf returns the config that doc, a whole config as a map, holds, for
// [Apply]. Its spec is that of doc, so Apply changes doc.
func ConfigOf(doc map[string]any) *store.Config {
	var c store.Config

	c.Version, _ = doc["apiVersion"].(string)
	c.Kind, _ = doc["kind"].(string)
	c.Spec, _ = doc["spec"].(map[string]any)

	if md, ok := doc["metadata"].(map[string]any); ok {
		c.Metadata.Name, _ = md["name"].(string)
	}

	return &c
}

// target returns the index of the config that s changes.
func (s Set) target(configs []*store.Config) (int, error) {
	if s.Kind != "" {
		for i, c := range configs {
			if strings.EqualFold(c.Kind, s.Kind) && c.Metadata.Name == s.Name {
				return i, nil
			}
		}

		return 0, fmt.Errorf("no config %s/%s", s.Kind, s.Name)
	}

	var found []int

	for i, c := range configs {
		// A value of the wrong type is reported once the field is found.
		err := s.apply(c, false)

		switch {
		case err == nil, errors.Is(err, ErrWrongType):
			found = append(found, i)
		case !errors.Is(err, ErrNoField):
			return 0, fmt.Errorf("%s: %w", c.FullName(), err)
		}
	}

	switch len(found) {
	case 0:
		return 0, fmt.Errorf("%w %s in any config", ErrNoField, s.Path)
	case 1:
		return found[0], nil
	}

	names := make([]string, 0, len(found))
	for _, i := range found {
		names = append(names, configs[i].FullName())
	}

	return 0, fmt.Errorf(
		"%w: %s; put Kind/name: before the path, as in %s:%s",
		ErrAmbiguous, strings.Join(names, ", "), names[0], s.Path,
	)
}

// apply checks that c has the field of s and that the value fits it, and
// with write, sets it.
func (s Set) apply(c *store.Config, write bool) error {
	if c.Spec == nil {
		return fmt.Errorf("%w: the config has no spec", ErrNoField)
	}

	// config apply and config diff take a kind in any case; the schemas are
	// named as phenix spells the kinds.
	kind := c.Kind

	for k := range version.StoredVersion {
		if strings.EqualFold(k, kind) {
			kind = k
		}
	}

	schema, err := version.GetVersionedValidatorForKind(kind, c.APIVersion())
	if err != nil {
		return err
	}

	// The Workflow schema is that of the whole config; the others are of the spec.
	if kind == "Workflow" {
		schema = schema.Properties["spec"].Value
	}

	_, err = put(c.Spec, []*openapi3.Schema{schema}, s.steps, s.value, write)

	return err
}

// put sets value at steps below node, a value that one of schemas describes,
// and returns node with the value set. A nil schema allows any value. put
// changes node only with write, and then it makes each missing mapping.
func put(node any, schemas []*openapi3.Schema, steps []step, value any, write bool) (any, error) {
	if len(steps) == 0 {
		return value, checkValue(schemas, value)
	}

	st := steps[0]

	if st.key != "" {
		fields := properties(schemas, st.key)
		if len(fields) == 0 {
			return nil, fmt.Errorf("%w %s", ErrNoField, st.key)
		}

		m, ok := node.(map[string]any)

		switch {
		case node == nil:
			m = map[string]any{}
		case !ok:
			return nil, fmt.Errorf("%w: %s is in a %T, not a mapping", ErrNoField, st.key, node)
		}

		child, err := put(m[st.key], fields, steps[1:], value, write)
		if err != nil {
			return nil, err
		}

		if write {
			m[st.key] = child
		}

		return m, nil
	}

	elems := items(schemas)
	if len(elems) == 0 {
		return nil, fmt.Errorf("%w: [%s] of a field that is not a list", ErrNoField, st)
	}

	list, _ := node.([]any)

	i, err := st.find(list)
	if err != nil {
		return nil, err
	}

	child, err := put(list[i], elems, steps[1:], value, write)
	if err != nil {
		return nil, err
	}

	if write {
		list[i] = child
	}

	return list, nil
}

// String is the text of an item step between [ and ].
func (st step) String() string {
	if st.match == nil {
		return strconv.Itoa(st.index)
	}

	return strings.Join(st.match, ".") + "=" + st.equals
}

// find returns the index of the item of list that st names.
func (st step) find(list []any) (int, error) {
	if st.match == nil {
		if st.index >= len(list) {
			return 0, fmt.Errorf("%w: item %d of %d", ErrNoField, st.index, len(list))
		}

		return st.index, nil
	}

	found := -1

	for i, item := range list {
		v := item

		for _, key := range st.match {
			m, _ := v.(map[string]any)
			v = m[key]
		}

		if v == nil || fmt.Sprint(v) != st.equals {
			continue
		}

		if found >= 0 {
			return 0, fmt.Errorf("items %d and %d both have %s", found, i, st)
		}

		found = i
	}

	if found < 0 {
		return 0, fmt.Errorf("%w: no item has %s", ErrNoField, st)
	}

	return found, nil
}

// properties returns the schemas of the field key in schemas.
func properties(schemas []*openapi3.Schema, key string) []*openapi3.Schema {
	var out []*openapi3.Schema

	for _, s := range alternatives(schemas) {
		switch {
		case s == nil:
			out = append(out, nil)
		case s.Properties[key] != nil:
			out = append(out, s.Properties[key].Value)
		case s.AdditionalProperties.Schema != nil:
			out = append(out, s.AdditionalProperties.Schema.Value)
		case s.AdditionalProperties.Has != nil && *s.AdditionalProperties.Has:
			out = append(out, nil)
		}
	}

	return out
}

// items returns the schemas of the items of the lists in schemas.
func items(schemas []*openapi3.Schema) []*openapi3.Schema {
	var out []*openapi3.Schema

	for _, s := range alternatives(schemas) {
		switch {
		case s == nil:
			out = append(out, nil)
		case s.Items != nil:
			out = append(out, s.Items.Value)
		}
	}

	return out
}

// alternatives returns schemas and, in turn, the schemas of their allOf,
// anyOf and oneOf.
func alternatives(schemas []*openapi3.Schema) []*openapi3.Schema {
	var out []*openapi3.Schema

	for _, s := range schemas {
		out = append(out, s)

		if s == nil {
			continue
		}

		for _, refs := range []openapi3.SchemaRefs{s.AllOf, s.AnyOf, s.OneOf} {
			for _, ref := range refs {
				out = append(out, alternatives([]*openapi3.Schema{ref.Value})...)
			}
		}
	}

	return out
}

// checkValue returns an error unless one of schemas allows value and each map
// key in value is text.
func checkValue(schemas []*openapi3.Schema, value any) error {
	if err := store.CheckMapKeys("", value); err != nil {
		return fmt.Errorf("%w: %w", ErrWrongType, err)
	}

	// As JSON, as the validation of a config sees it.
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrWrongType, err)
	}

	var doc any

	_ = json.Unmarshal(data, &doc)

	var first error

	for _, s := range schemas {
		if s == nil {
			return nil
		}

		err := s.VisitJSON(doc)
		if err == nil {
			return nil
		}

		if first == nil {
			first = err
		}
	}

	return fmt.Errorf("%w: %w", ErrWrongType, first)
}
