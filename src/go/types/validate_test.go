package types_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"gopkg.in/yaml.v3"

	"phenix/store"
	"phenix/types"
	"phenix/types/version"
)

// TestValidateSchemaAccepts proves values are converted to JSON types before
// validation, so Go ints, typed maps and tagged structs validate like a
// decoded JSON document. Both values have a spec, which the Workflow schema
// requires.
func TestValidateSchemaAccepts(t *testing.T) {
	cases := []struct {
		name  string
		value any
	}{
		{
			name: "map holding Go ints",
			value: map[string]any{
				"apiVersion": "phenix.sandia.gov/v0",
				"kind":       "Workflow",
				"spec": map[string]any{
					"vlans":     map[string]int{"EXP": 101},
					"vlanRange": map[string]any{"min": 100, "max": 200},
				},
			},
		},
		{
			name: "struct with JSON tags",
			value: store.Config{
				Version: "phenix.sandia.gov/v0",
				Kind:    "Workflow",
				Spec:    map[string]any{"topology": "helloworld"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := types.ValidateSchema("Workflow", "v0", tc.value); err != nil {
				t.Fatalf("ValidateSchema() error = %v", err)
			}
		})
	}
}

// schemaFailure is where a schema error points and the keyword it breaks.
type schemaFailure struct {
	Pointer []string
	Field   string
}

// checkSchemaError returns an error unless err is a validation failure whose
// schema error has the given JSON pointer and breaks the given schema keyword.
func checkSchemaError(err error, pointer []string, field string) error {
	if !errors.Is(err, types.ErrValidationFailed) {
		return fmt.Errorf("error = %w, want ErrValidationFailed", err)
	}

	var schemaErr *openapi3.SchemaError
	if !errors.As(err, &schemaErr) {
		return fmt.Errorf("error %w carries no *openapi3.SchemaError", err)
	}

	want := schemaFailure{Pointer: pointer, Field: field}
	got := schemaFailure{Pointer: schemaErr.JSONPointer(), Field: schemaErr.SchemaField}

	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		return fmt.Errorf("schema error mismatch (-want +got):\n%s", diff)
	}

	return nil
}

// TestValidateSchemaRejects checks the chain of validation failures, whose
// pointers are relative to the validated value.
func TestValidateSchemaRejects(t *testing.T) {
	cases := []struct {
		name        string
		value       any
		wantPointer []string
		wantField   string
	}{
		{
			name:        "required property missing",
			value:       map[string]any{"apiVersion": "phenix.sandia.gov/v0"},
			wantPointer: []string{"kind"},
			wantField:   "required",
		},
		{
			name: "nested property of the wrong type",
			value: map[string]any{
				"apiVersion": "phenix.sandia.gov/v0",
				"kind":       "Workflow",
				"spec":       map[string]any{"auto": map[string]any{"update": "yes"}},
			},
			wantPointer: []string{"spec", "auto", "update"},
			wantField:   "type",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkSchemaError(types.ValidateSchema("Workflow", "v0", tc.value), tc.wantPointer, tc.wantField); err != nil {
				t.Errorf("ValidateSchema(Workflow, v0, value): %v", err)
			}
		})
	}
}

// includeTopologies may be a list, a single name (a list of one) or null (a Go topology without
// includes), as the topology decoder reads; a list of anything but names is refused.
func TestValidateSchemaTopologyIncludes(t *testing.T) {
	ver := version.StoredVersion["Topology"]

	for _, includes := range []any{[]string{"base"}, "base", nil} {
		value := map[string]any{"includeTopologies": includes, "nodes": []any{}}

		if err := types.ValidateSchema("Topology", ver, value); err != nil {
			t.Errorf("ValidateSchema(Topology, %s, includeTopologies %#v) error = %v, want nil", ver, includes, err)
		}
	}

	value := map[string]any{"includeTopologies": []any{map[string]any{"name": "x"}}, "nodes": []any{}}

	if err := types.ValidateSchema("Topology", ver, value); !errors.Is(err, types.ErrValidationFailed) {
		t.Errorf("ValidateSchema(Topology, %s, includeTopologies of mappings) error = %v, want %v", ver, err, types.ErrValidationFailed)
	}
}

// TestValidateSchemaExperimentWithoutScenario checks that an experiment
// without a scenario, whose Go spec marshals the scenario to null, is valid.
func TestValidateSchemaExperimentWithoutScenario(t *testing.T) {
	value := map[string]any{"topology": map[string]any{"nodes": []any{}}, "scenario": nil}

	if err := types.ValidateSchema("Experiment", "v1", value); err != nil {
		t.Errorf("ValidateSchema(Experiment, v1, scenario null) error = %v, want nil", err)
	}
}

// TestValidateSchemaLookupErrors proves a missing schema is a lookup failure,
// not a validation failure, so callers can report it as an internal error.
func TestValidateSchemaLookupErrors(t *testing.T) {
	cases := []struct {
		name        string
		component   string
		ver         string
		wantPrefix  string
		invalidKind bool
	}{
		{
			name:        "unknown component",
			component:   "Nope",
			ver:         "v0",
			wantPrefix:  "getting validator for config: invalid kind: no schema definition found for version v0 of Nope",
			invalidKind: true,
		},
		{
			name:        "kind not in that version's schemas",
			component:   "Topology",
			ver:         "v2",
			wantPrefix:  "getting validator for config: invalid kind: no schema definition found for version v2 of Topology",
			invalidKind: true,
		},
		{
			name:        "unknown version",
			component:   "Workflow",
			ver:         "v9",
			wantPrefix:  "getting validator for config: reading embedded OpenAPI schema schemas/v9.yaml: ",
			invalidKind: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := types.ValidateSchema(tc.component, tc.ver, map[string]any{})
			if err == nil || !strings.HasPrefix(err.Error(), tc.wantPrefix) {
				t.Fatalf("ValidateSchema() error = %v, want prefix %q", err, tc.wantPrefix)
			}

			if errors.Is(err, types.ErrValidationFailed) {
				t.Errorf("ValidateSchema() error %v wraps ErrValidationFailed", err)
			}

			if got := errors.Is(err, version.ErrInvalidKind); got != tc.invalidKind {
				t.Errorf("error wraps ErrInvalidKind = %t, want %t", got, tc.invalidKind)
			}
		})
	}
}

// TestValidateConfigSpecErrorChain checks a per-kind schema failure, whose
// pointer is relative to the spec, as ValidateConfigSpec reports it through
// ValidateSchema.
func TestValidateConfigSpecErrorChain(t *testing.T) {
	cfg := store.Config{
		Version:  "phenix.sandia.gov/v2",
		Kind:     "Scenario",
		Metadata: store.ConfigMetadata{Name: "apps"},
		Spec:     map[string]any{"apps": []any{map[string]any{}}},
	}

	if err := checkSchemaError(types.ValidateConfigSpec(cfg), []string{"apps", "0", "name"}, "required"); err != nil {
		t.Errorf("ValidateConfigSpec(Scenario without an app name): %v", err)
	}
}

// mapKeyDocs are YAML documents by name that are valid but for %s, a place for
// a map key.
func mapKeyDocs() map[string]string {
	return map[string]string{
		"Scenario": "apiVersion: phenix.sandia.gov/v2\nkind: Scenario\nmetadata:\n  name: s\n" +
			"spec:\n  apps:\n  - name: ntp\n    metadata:\n      %s: x\n",
		"Topology": "apiVersion: phenix.sandia.gov/v1\nkind: Topology\nmetadata:\n  name: t\n" +
			"spec:\n  nodes:\n  - type: VirtualMachine\n    general:\n      hostname: host-00\n" +
			"    annotations:\n      site:\n        %s: rack\n" +
			"    hardware:\n      os_type: linux\n      drives:\n      - image: ubuntu.qc2\n",
		"Workflow": "apiVersion: phenix.sandia.gov/v0\nkind: Workflow\nspec:\n  vlans:\n    %s: 101\n",
	}
}

// mapKeys are YAML map keys that are not text.
func mapKeys() []string {
	return []string{"1", "0644", "2026-01-01", "true"}
}

// checkMapKeyError returns an error unless err is a validation failure for a
// map key that is not text, and its text ends with path, the path of the map.
func checkMapKeyError(err error, path string) error {
	if err == nil {
		return fmt.Errorf("error = nil, want %w", store.ErrMapKey)
	}

	if !errors.Is(err, types.ErrValidationFailed) || !errors.Is(err, store.ErrMapKey) {
		return fmt.Errorf("error = %w, want %w that wraps %w", err, types.ErrValidationFailed, store.ErrMapKey)
	}

	if !strings.HasSuffix(err.Error(), " in "+path) {
		return fmt.Errorf("error = %w, want it to end with the path %s", err, path)
	}

	return nil
}

// TestValidateSchemaRefusesMapKeysInTypedValues checks that a value that Go code
// made, with a list of maps that a decode does not give, is invalid for a map
// key that is not text.
func TestValidateSchemaRefusesMapKeysInTypedValues(t *testing.T) {
	t.Parallel()

	spec := func(key any) map[string]any {
		return map[string]any{"apps": []map[string]any{{"name": "ntp", "metadata": map[any]any{key: "x"}}}}
	}

	if err := types.ValidateSchema("Scenario", "v2", spec("1")); err != nil {
		t.Errorf(`ValidateSchema(Scenario with the key "1") error = %v, want nil`, err)
	}

	if err := checkMapKeyError(types.ValidateSchema("Scenario", "v2", spec(1)), "apps[0].metadata"); err != nil {
		t.Errorf("ValidateSchema(Scenario with the key 1): %v", err)
	}
}

// TestValidateSchemaRefusesMapKeys checks that a document with a map key that
// is not text is invalid, also when encoding/json writes the key as text.
func TestValidateSchemaRefusesMapKeys(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		kind, ver string
		whole     bool // the schema is that of the whole document, not of its spec
		wantPath  string
	}{
		{kind: "Scenario", ver: "v2", whole: false, wantPath: "apps[0].metadata"},
		{kind: "Topology", ver: "v1", whole: false, wantPath: "nodes[0].annotations.site"},
		{kind: "Workflow", ver: "v0", whole: true, wantPath: "spec.vlans"},
	} {
		validate := func(t *testing.T, key string) error {
			t.Helper()

			var doc map[string]any
			if err := yaml.Unmarshal(fmt.Appendf(nil, mapKeyDocs()[tc.kind], key), &doc); err != nil {
				t.Fatalf("yaml.Unmarshal(%s with the key %s) error = %v", tc.kind, key, err)
			}

			if tc.whole {
				return types.ValidateSchema(tc.kind, tc.ver, doc)
			}

			return types.ValidateSchema(tc.kind, tc.ver, doc["spec"])
		}

		t.Run(tc.kind+" text", func(t *testing.T) {
			t.Parallel()

			if err := validate(t, `"1"`); err != nil {
				t.Errorf(`ValidateSchema(%s with the key "1") error = %v, want nil`, tc.kind, err)
			}
		})

		for _, key := range mapKeys() {
			t.Run(tc.kind+" "+key, func(t *testing.T) {
				t.Parallel()

				if err := checkMapKeyError(validate(t, key), tc.wantPath); err != nil {
					t.Errorf("ValidateSchema(%s with the key %s): %v", tc.kind, key, err)
				}
			})
		}
	}
}

// TestValidateConfigRefusesMapKeys checks that ValidateConfig refuses a map key
// that is not text in the spec and in the status, and that ValidateConfigSpec
// gives its error, whose path starts with spec.
func TestValidateConfigRefusesMapKeys(t *testing.T) {
	t.Parallel()

	const status = "status:\n  apps:\n    ntp:\n      %s: x\n"

	for _, tc := range []struct {
		name, doc string
		wantPath  string
	}{
		{name: "Scenario spec", doc: mapKeyDocs()["Scenario"], wantPath: "spec.apps[0].metadata"},
		{name: "Topology spec", doc: mapKeyDocs()["Topology"], wantPath: "spec.nodes[0].annotations.site"},
		{
			name:     "status",
			doc:      strings.Replace(mapKeyDocs()["Scenario"], "%s", "text", 1) + status,
			wantPath: "status.apps.ntp",
		},
	} {
		decode := func(t *testing.T, key string) store.Config {
			t.Helper()

			cfg, err := store.DecodeConfigYAML(fmt.Appendf(nil, tc.doc, key))
			if err != nil {
				t.Fatalf("DecodeConfigYAML(%s with the key %s) error = %v", tc.name, key, err)
			}

			return *cfg
		}

		t.Run(tc.name+" text", func(t *testing.T) {
			t.Parallel()

			if err := types.ValidateConfigSpec(decode(t, `"1"`)); err != nil {
				t.Errorf(`ValidateConfigSpec(%s with the key "1") error = %v, want nil`, tc.name, err)
			}
		})

		for _, key := range mapKeys() {
			t.Run(tc.name+" "+key, func(t *testing.T) {
				t.Parallel()

				cfg := decode(t, key)

				if err := checkMapKeyError(types.ValidateConfig(cfg), tc.wantPath); err != nil {
					t.Errorf("ValidateConfig(%s with the key %s): %v", tc.name, key, err)
				}

				if err := checkMapKeyError(types.ValidateConfigSpec(cfg), tc.wantPath); err != nil {
					t.Errorf("ValidateConfigSpec(%s with the key %s): %v", tc.name, key, err)
				}
			})
		}
	}
}

// TestValidateConfigSpecRejectsWorkflowKind proves a Workflow document cannot
// pass config validation, so phenix config create and POST /configs, which
// validate through config.Create, reject one.
func TestValidateConfigSpecRejectsWorkflowKind(t *testing.T) {
	cfg := store.Config{
		Version:  "phenix.sandia.gov/v0",
		Kind:     "Workflow",
		Metadata: store.ConfigMetadata{Name: "wf"},
		Spec:     map[string]any{"topology": "helloworld"},
	}

	if err := checkSchemaError(types.ValidateConfigSpec(cfg), []string{"kind"}, "enum"); err != nil {
		t.Errorf("ValidateConfigSpec(Workflow config): %v", err)
	}
}

// TestValidateConfigSpecUsesOwnVersion proves a config validates against the
// schema file of its own apiVersion: each kind has a schema at its stored
// version, and a kind at a version whose file does not hold it gives
// ErrValidationFailed that wraps version.ErrInvalidKind.
func TestValidateConfigSpecUsesOwnVersion(t *testing.T) {
	specs := map[string]map[string]any{
		"Topology":   {"nodes": []any{}},
		"Scenario":   {"apps": []any{map[string]any{"name": "app"}}},
		"Experiment": {"topology": map[string]any{"nodes": []any{}}},
		"Image":      {"format": "qcow2", "mirror": "m", "release": "focal", "size": "10G", "variant": "minbase"},
		"User":       {"first_name": "John", "last_name": "Doe", "username": "john"},
		"Role":       {"roleName": "viewer", "policies": []any{}},
	}

	config := func(kind, ver string) store.Config {
		return store.Config{
			Version:  store.APIGroup + "/" + ver,
			Kind:     kind,
			Metadata: store.ConfigMetadata{Name: "own-version"},
			Spec:     specs[kind],
		}
	}

	for kind := range specs {
		t.Run(kind, func(t *testing.T) {
			stored := version.StoredVersion[kind]
			if err := types.ValidateConfigSpec(config(kind, stored)); err != nil {
				t.Errorf("ValidateConfigSpec(%s %s) error = %v", stored, kind, err)
			}

			other := map[string]string{"v1": "v2", "v2": "v1"}[stored]

			err := types.ValidateConfigSpec(config(kind, other))
			if !errors.Is(err, types.ErrValidationFailed) || !errors.Is(err, version.ErrInvalidKind) {
				t.Errorf("ValidateConfigSpec(%s %s) error = %v, want ErrValidationFailed wrapping ErrInvalidKind", other, kind, err)
			}
		})
	}
}
