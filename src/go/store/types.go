package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"phenix/types/version"
	"phenix/util/envsubst"
)

const (
	APIGroup        = "phenix.sandia.gov"
	configNameParts = 2
)

var ErrInvalidFormat = errors.New("invalid formatting")

type (
	Configs []Config
	// Annotations are a config's annotations: text values by key. The JSON and
	// YAML of a config show the keys [StructuredAnnotation] names as a map of
	// text sub-keys (see [Annotations.UnmarshalJSON]).
	Annotations map[string]string
)

type Config struct {
	Version  string         `json:"apiVersion"       yaml:"apiVersion"`
	Kind     string         `json:"kind"             yaml:"kind"`
	Metadata ConfigMetadata `json:"metadata"         yaml:"metadata"`
	Spec     map[string]any `json:"spec,omitempty"   yaml:"spec,omitempty"`
	Status   map[string]any `json:"status,omitempty" yaml:"status,omitempty"`

	// IfRevision, when not zero, makes Store.Update and Store.Delete fail with
	// ErrConflict unless the stored config is still at this revision. Zero
	// makes no check, so it does not guard a config that has no revision (see
	// [BoltDB.Init]). It is never serialized.
	IfRevision uint64 `json:"-" yaml:"-"`

	// Stored is, while the "update" config hooks run, the config as the store
	// holds it, under its name before any rename. It is nil at other times and
	// never serialized.
	Stored *Config `json:"-" yaml:"-"`

	// Force makes the config hooks accept an update of a running experiment, but
	// not its rename. config edit --force sets it. It is never serialized.
	Force bool `json:"-" yaml:"-"`

	// FilesRoot, when not empty, is the folder that the files of the config
	// must be in, such as the base directory of an experiment. The config
	// hooks then refuse a config, or leave a folder on delete, outside it. The
	// web API sets it and the CLI does not. It is never serialized.
	FilesRoot string `json:"-" yaml:"-"`
}

type ConfigMetadata struct {
	Name    string `json:"name"    yaml:"name"`
	Created string `json:"created" yaml:"created"`
	Updated string `json:"updated" yaml:"updated"`
	// Revision is set by the store on every write and only increases. It is
	// opaque: compare it for equality only. Zero means the config has no
	// revision: it did not come from the store, or see [BoltDB.Init].
	Revision    uint64      `json:"revision,omitempty"    yaml:"revision,omitempty"`
	Annotations Annotations `json:"annotations,omitempty" yaml:"annotations,omitempty"`
}

// Performs case-insensitive lookup of a config kind.
func canonicalKind(kind string) string {
	for k := range version.StoredVersion {
		if strings.EqualFold(k, kind) {
			return k
		}
	}

	return ""
}

func NewConfig(name string) (*Config, error) {
	n := strings.Split(name, "/")

	if len(n) != configNameParts {
		return nil, fmt.Errorf("invalid config name provided: %s", name)
	}

	kind, name := canonicalKind(n[0]), n[1]
	if kind == "" {
		return nil, fmt.Errorf("invalid config kind provided: %s", n[0])
	}

	version := version.StoredVersion[kind]
	version = APIGroup + "/" + version

	c := Config{ //nolint:exhaustruct // partial initialization
		Version: version,
		Kind:    kind,
		Metadata: ConfigMetadata{ //nolint:exhaustruct // partial initialization
			Name: name,
		},
	}

	return &c, nil
}

// DecodeConfigFile decodes body, the text of the config file at path, as it is
// written: JSON for a .json file, and YAML for a .yaml or .yml file.
func DecodeConfigFile(path string, body []byte) (*Config, error) {
	switch filepath.Ext(path) {
	case ".json":
		return DecodeConfigJSON(body)
	case ".yaml", ".yml":
		return DecodeConfigYAML(body)
	default:
		return nil, errors.New("invalid config extension")
	}
}

// NewConfigFromYAML decodes a YAML config after it replaces each ${NAME}
// placeholder with the value of that environment variable.
func NewConfigFromYAML(body []byte) (*Config, error) {
	return DecodeConfigYAML(envsubst.Expand(body, os.LookupEnv))
}

// BranchNameVar is the variable that holds the workflow branch name.
const BranchNameVar = "BRANCH_NAME"

// ExpandBranchName replaces each ${BRANCH_NAME} placeholder in body with the
// value from lookup, as [envsubst.Expand] does. It keeps every other
// placeholder as it is written.
func ExpandBranchName(body []byte, lookup envsubst.Lookup) []byte {
	return envsubst.ExpandOnly(body, BranchNameVar, lookup)
}

// BranchNameLookup returns a lookup that gives branch for [BranchNameVar] and
// the environment value for every other name.
func BranchNameLookup(branch string) envsubst.Lookup {
	return func(name string) (string, bool) {
		if name == BranchNameVar {
			return branch, true
		}

		return os.LookupEnv(name)
	}
}

// DecodeConfigJSON decodes a JSON config as it is written. It keeps each
// ${NAME} placeholder, so text from a client never reads the environment.
func DecodeConfigJSON(body []byte) (*Config, error) {
	var c Config

	if err := json.Unmarshal(body, &c); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidFormat, err)
	}

	// ensure users aren't trying to set these values
	c.Metadata.Created = ""
	c.Metadata.Updated = ""
	c.Metadata.Revision = 0

	return &c, nil
}

// DecodeConfigYAML decodes a YAML config as it is written. It keeps each
// ${NAME} placeholder, so text from a client never reads the environment.
func DecodeConfigYAML(body []byte) (*Config, error) {
	var c Config

	if err := yaml.Unmarshal(body, &c); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidFormat, err)
	}

	// ensure users aren't trying to set these values
	c.Metadata.Created = ""
	c.Metadata.Updated = ""
	c.Metadata.Revision = 0

	return &c, nil
}

// exactYAMLConfig is a Config as [Config.MarshalYAML] writes it.
type exactYAMLConfig struct {
	Version  string            `yaml:"apiVersion"`
	Kind     string            `yaml:"kind"`
	Metadata exactYAMLMetadata `yaml:"metadata"`
	Spec     any               `yaml:"spec,omitempty"`
	Status   any               `yaml:"status,omitempty"`
}

type exactYAMLMetadata struct {
	Name        string `yaml:"name"`
	Created     string `yaml:"created"`
	Updated     string `yaml:"updated"`
	Revision    uint64 `yaml:"revision,omitempty"`
	Annotations any    `yaml:"annotations,omitempty"`
}

// MarshalYAML implements [yaml.Marshaler]. It writes the config as its fields
// are, except that it writes the annotations, spec and status as [ExactYAML]
// makes them, so that the YAML loads as the config. It writes a structured
// annotation as a map (see [Annotations.MarshalYAML]).
func (c Config) MarshalYAML() (any, error) { //nolint:unparam // implements yaml.Marshaler
	return exactYAMLConfig{
		Version: c.Version,
		Kind:    c.Kind,
		Metadata: exactYAMLMetadata{
			Name:        c.Metadata.Name,
			Created:     c.Metadata.Created,
			Updated:     c.Metadata.Updated,
			Revision:    c.Metadata.Revision,
			Annotations: exactYAMLUnlessEmpty(c.Metadata.Annotations.wire()),
		},
		Spec:   exactYAMLUnlessEmpty(c.Spec),
		Status: exactYAMLUnlessEmpty(c.Status),
	}, nil
}

// exactYAMLUnlessEmpty is m as [ExactYAML] makes it, or nil for an empty m,
// which omitempty leaves out as it leaves out an empty map.
func exactYAMLUnlessEmpty[M ~map[string]V, V any](m M) any {
	if len(m) == 0 {
		return nil
	}

	return ExactYAML(m)
}

func (c Config) APIGroup() string {
	s := strings.Split(c.Version, "/")

	if len(s) < configNameParts {
		return ""
	}

	return s[0]
}

func (c Config) APIVersion() string {
	s := strings.Split(c.Version, "/")

	switch len(s) {
	case 0:
		return ""
	case 1:
		return s[0]
	default:
		return s[1]
	}
}

func (c Config) HasAnnotation(name string) bool {
	if c.Metadata.Annotations == nil {
		return false
	}

	_, ok := c.Metadata.Annotations[name]

	return ok
}

func (c Config) FullName() string {
	return c.Kind + "/" + c.Metadata.Name
}

func ConfigFullName(name ...string) string {
	if len(name) == 1 {
		n := strings.Split(name[0], "/")

		if len(n) != configNameParts {
			return ""
		}

		kind := canonicalKind(n[0])
		if kind == "" {
			return ""
		}

		return kind + "/" + n[1]
	} else if len(name) == configNameParts {
		kind := canonicalKind(name[0])
		if kind == "" {
			return ""
		}

		return kind + "/" + name[1]
	}

	return ""
}

// yamlQuoted is a string yaml.v3 writes double quoted, which it reads back
// as it is, whatever the string holds.
type yamlQuoted string

// MarshalYAML implements [yaml.Marshaler].
func (s yamlQuoted) MarshalYAML() (any, error) { //nolint:unparam // implements yaml.Marshaler
	return &yaml.Node{Kind: yaml.ScalarNode, Style: yaml.DoubleQuotedStyle, Tag: "!!str", Value: string(s)}, nil
}

// ExactYAML is value with double quotes on each string, at any depth and in
// map keys, that yaml.v3 would not read back as written (see [yamlKeeps]). The
// YAML is otherwise what yaml.Marshal writes for value.
func ExactYAML(value any) any {
	if text, ok := value.(string); ok {
		if yamlKeeps(text) {
			return text
		}

		return yamlQuoted(text)
	}

	reflected := reflect.ValueOf(value)

	switch reflected.Kind() { //nolint:exhaustive // other kinds hold no strings
	case reflect.Slice:
		// yaml.v3 writes a []byte as a !!binary scalar.
		if reflected.Type().Elem().Kind() == reflect.Uint8 {
			return value
		}

		items := make([]any, reflected.Len())
		for index := range items {
			items[index] = ExactYAML(reflected.Index(index).Interface())
		}

		return items
	case reflect.Map:
		if reflected.Type().Key().Kind() != reflect.String {
			return value
		}

		entries := make(map[any]any, reflected.Len())
		for iter := reflected.MapRange(); iter.Next(); {
			entries[ExactYAML(iter.Key().Interface())] = ExactYAML(iter.Value().Interface())
		}

		return entries
	default:
		return value
	}
}

// yamlKeeps reports whether yaml.v3 reads text back as it writes it. A string
// with a line break becomes a literal block scalar, which loses a leading line
// break and breaks on a first line that starts with a tab.
func yamlKeeps(text string) bool {
	if !strings.Contains(text, "\n") {
		return true
	}

	data, err := yaml.Marshal(map[string]string{"v": text})
	if err != nil {
		return false
	}

	var back map[string]string

	return yaml.Unmarshal(data, &back) == nil && back["v"] == text
}

// structuredAnnotations names the annotations a config's JSON and YAML show
// as a map of text sub-keys. In memory and in the store each is one string:
// the compact JSON object of its sub-keys. "builder-doc" is the Builder
// document a topology references (phenix/api/builder.DocumentAnnotation).
var structuredAnnotations = map[string]struct{}{"builder-doc": {}} //nolint:gochecknoglobals // fixed set

// StructuredAnnotation reports whether a config's JSON and YAML show the
// annotation key as a map of text sub-keys.
func StructuredAnnotation(key string) bool {
	_, ok := structuredAnnotations[key]

	return ok
}

// structuredValue is the sub-keys that the string of a structured annotation
// holds. It reports false for a string that is not one JSON object of text
// values, such as a string written by hand. Such a string is shown as it is.
func structuredValue(value string) (map[string]string, bool) {
	var fields map[string]*string

	if err := json.Unmarshal([]byte(value), &fields); err != nil || fields == nil {
		return nil, false
	}

	sub := make(map[string]string, len(fields))

	for key, text := range fields {
		if text == nil {
			return nil, false
		}

		sub[key] = *text
	}

	return sub, true
}

// structuredString is the string a structured annotation holds for its
// sub-keys: their compact JSON object, keys sorted, so that the same sub-keys
// always give the same string.
func structuredString(sub map[string]string) string {
	// A map of strings always encodes.
	text, _ := json.Marshal(sub)

	return string(text)
}

// wire is the annotations as the JSON and YAML of a config show them. Each
// structured annotation whose string holds sub-keys is a map[string]string.
// Everything else is the string it is.
func (a Annotations) wire() map[string]any {
	if a == nil {
		return nil
	}

	out := make(map[string]any, len(a))

	for key, value := range a {
		if StructuredAnnotation(key) {
			if sub, ok := structuredValue(value); ok {
				out[key] = sub

				continue
			}
		}

		out[key] = value
	}

	return out
}

// MarshalJSON implements [json.Marshaler]. A structured annotation is written
// as an object of its sub-keys.
func (a Annotations) MarshalJSON() ([]byte, error) {
	return json.Marshal(a.wire())
}

// MarshalYAML implements [yaml.Marshaler]. A structured annotation is written
// as a map of its sub-keys, and every string as [ExactYAML] makes it.
func (a Annotations) MarshalYAML() (any, error) { //nolint:unparam // implements yaml.Marshaler
	return ExactYAML(a.wire()), nil
}

// UnmarshalJSON implements [json.Unmarshaler]. A structured annotation may be
// an object of text sub-keys, which is kept as one string (see
// [structuredString]), or a string, which is kept as it is. Every other
// annotation must be a string. As with decoding into a plain map, the keys
// read are set in the annotations already there, and null leaves none.
func (a *Annotations) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage

	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("annotations: %w", err)
	}

	if raw == nil {
		*a = nil

		return nil
	}

	out := *a
	if out == nil {
		out = make(Annotations, len(raw))
	}

	// In key order, so that the same input always fails the same way.
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		value := raw[key]

		if StructuredAnnotation(key) && bytes.HasPrefix(bytes.TrimSpace(value), []byte("{")) {
			var sub map[string]string

			if err := json.Unmarshal(value, &sub); err != nil {
				return fmt.Errorf("annotation %s: each sub-key must be text: %w", key, err)
			}

			out[key] = structuredString(sub)

			continue
		}

		var text string

		if err := json.Unmarshal(value, &text); err != nil {
			return fmt.Errorf("annotation %s: %w", key, err)
		}

		out[key] = text
	}

	*a = out

	return nil
}

// UnmarshalYAML implements [yaml.Unmarshaler], as
// [Annotations.UnmarshalJSON] does for JSON: a structured annotation may be a
// map of text sub-keys.
func (a *Annotations) UnmarshalYAML(node *yaml.Node) error {
	var raw map[string]yaml.Node

	if err := node.Decode(&raw); err != nil {
		return fmt.Errorf("annotations: %w", err)
	}

	out := *a
	if out == nil {
		out = make(Annotations, len(raw))
	}

	for _, key := range slices.Sorted(maps.Keys(raw)) {
		value := raw[key]

		// An alias is decoded as the node it names.
		kind := value.Kind
		if kind == yaml.AliasNode && value.Alias != nil {
			kind = value.Alias.Kind
		}

		if StructuredAnnotation(key) && kind == yaml.MappingNode {
			var sub map[string]string

			if err := value.Decode(&sub); err != nil {
				return fmt.Errorf("annotation %s: each sub-key must be text: %w", key, err)
			}

			out[key] = structuredString(sub)

			continue
		}

		var text string

		if err := value.Decode(&text); err != nil {
			return fmt.Errorf("annotation %s: %w", key, err)
		}

		out[key] = text
	}

	*a = out

	return nil
}

// storedConfig is a Config as the store keeps it. Every annotation is one
// string, a structured one included. A phenix binary that knows no structured
// annotations reads this form.
type storedConfig struct {
	Version  string         `json:"apiVersion"`
	Kind     string         `json:"kind"`
	Metadata storedMetadata `json:"metadata"`
	Spec     map[string]any `json:"spec,omitempty"`
	Status   map[string]any `json:"status,omitempty"`
}

type storedMetadata struct {
	Name        string            `json:"name"`
	Created     string            `json:"created"`
	Updated     string            `json:"updated"`
	Revision    uint64            `json:"revision,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// StoredJSON is the JSON the store keeps for the config (see [storedConfig]).
// It loads as the config, as the JSON [json.Marshal] writes for it does. A map
// key in the spec or the status that is not text is an error that wraps
// [ErrMapKey].
func (c Config) StoredJSON() ([]byte, error) {
	if err := CheckMapKeys("spec", c.Spec); err != nil {
		return nil, fmt.Errorf("encoding config %s: %w", c.FullName(), err)
	}

	if err := CheckMapKeys("status", c.Status); err != nil {
		return nil, fmt.Errorf("encoding config %s: %w", c.FullName(), err)
	}

	data, err := json.Marshal(storedConfig{
		Version: c.Version,
		Kind:    c.Kind,
		Metadata: storedMetadata{
			Name:        c.Metadata.Name,
			Created:     c.Metadata.Created,
			Updated:     c.Metadata.Updated,
			Revision:    c.Metadata.Revision,
			Annotations: c.Metadata.Annotations,
		},
		Spec:   c.Spec,
		Status: c.Status,
	})
	if err != nil {
		return nil, fmt.Errorf("encoding config %s: %w", c.FullName(), err)
	}

	return data, nil
}
