package setfield

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"phenix/store"
)

const (
	siteTopology = `apiVersion: phenix.sandia.gov/v1
kind: Topology
metadata:
  name: site
spec:
  nodes:
  - type: VirtualMachine
    general: {hostname: hmi}
    hardware: {memory: 1024, drives: [{image: hmi.qc2}]}
  - type: VirtualMachine
    general: {hostname: plc1}
    hardware: {memory: 512, drives: [{image: plc.qc2}]}
`
	labTopology = `apiVersion: phenix.sandia.gov/v1
kind: Topology
metadata:
  name: lab
spec:
  nodes:
  - type: VirtualMachine
    general: {hostname: plc1}
    hardware: {memory: 512, drives: [{image: plc.qc2}]}
`
	workflowConfig = `apiVersion: phenix.sandia.gov/v0
kind: Workflow
metadata:
  name: site
spec:
  auto:
    create: site
`
)

func decode(t rapid.TB, texts ...string) []*store.Config {
	t.Helper()

	configs := make([]*store.Config, 0, len(texts))

	for _, text := range texts {
		c, err := store.DecodeConfigYAML([]byte(text))
		if err != nil {
			t.Fatalf("DecodeConfigYAML() error = %v", err)
		}

		configs = append(configs, c)
	}

	return configs
}

type applyCase struct {
	name    string
	set     string
	want    int
	wantVal func(c *store.Config) any
	value   any
}

func applyCases() []applyCase {
	return []applyCase{
		{
			name:    "the one config with the field",
			set:     "spec.auto.restart=false",
			want:    2,
			wantVal: func(c *store.Config) any { return c.Spec["auto"].(map[string]any)["restart"] },
			value:   false,
		},
		{
			name:    "Kind/name and index",
			set:     "topology/lab:spec.nodes[0].hardware.memory=4096",
			want:    1,
			wantVal: func(c *store.Config) any { return node(c, 0)["hardware"].(map[string]any)["memory"] },
			value:   4096,
		},
		{
			name:    "key match",
			set:     "Topology/site:spec.nodes[general.hostname=plc1].hardware.drives=[{image: new.qc2}]",
			want:    0,
			wantVal: func(c *store.Config) any { return node(c, 1)["hardware"].(map[string]any)["drives"] },
			value:   []any{map[string]any{"image": "new.qc2"}},
		},
		{
			name:    "key match in the one config with the item",
			set:     "spec.nodes[general.hostname=hmi].general.snapshot=true",
			want:    0,
			wantVal: func(c *store.Config) any { return node(c, 0)["general"].(map[string]any)["snapshot"] },
			value:   true,
		},
	}
}

// TestApply checks which config a set changes, and the field it sets, by
// Kind/name, by the one config with the field, by index and by key match.
func TestApply(t *testing.T) {
	t.Parallel()

	for _, tt := range applyCases() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sets, err := Parse([]string{tt.set})
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			configs := decode(t, siteTopology, labTopology, workflowConfig)

			at, err := Apply(configs, sets)
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}

			if diff := cmp.Diff([]int{tt.want}, at); diff != "" {
				t.Errorf("Apply() configs (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff(tt.value, tt.wantVal(configs[tt.want])); diff != "" {
				t.Errorf("field (-want +got):\n%s", diff)
			}
		})
	}
}

func node(c *store.Config, i int) map[string]any {
	return c.Spec["nodes"].([]any)[i].(map[string]any)
}

type errorCase struct {
	name string
	set  string
	want error
}

func applyErrorCases() []errorCase {
	return []errorCase{
		{name: "in two configs", set: "spec.nodes[general.hostname=plc1].hardware.memory=4096", want: ErrAmbiguous},
		{name: "unknown field", set: "spec.auto.rebuild=true", want: ErrNoField},
		{name: "no such item", set: "Topology/site:spec.nodes[2].hardware.memory=4096", want: ErrNoField},
		{name: "wrong type", set: "spec.auto.restart=maybe", want: ErrWrongType},
	}
}

func parseErrorCases() []errorCase {
	return []errorCase{
		{name: "no value", set: "spec.auto.restart", want: ErrSyntax},
		{name: "not spec", set: "metadata.name=x", want: ErrSyntax},
		{name: "empty key", set: "spec..restart=true", want: ErrSyntax},
		{name: "unclosed item", set: "spec.nodes[0.general.snapshot=true", want: ErrSyntax},
		{name: "bad item", set: "spec.nodes[-1].general.snapshot=true", want: ErrSyntax},
		{name: "no kind", set: "/site:spec.auto.restart=true", want: ErrSyntax},
		{name: "value not YAML", set: "spec.auto.restart=[", want: ErrSyntax},
	}
}

// TestParseErrors checks sets that do not parse.
func TestParseErrors(t *testing.T) {
	t.Parallel()

	for _, tt := range parseErrorCases() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, err := Parse([]string{tt.set}); !errors.Is(err, tt.want) {
				t.Errorf("Parse() error = %v, want %v", err, tt.want)
			}
		})
	}
}

// TestApplyErrors checks an ambiguous path, unknown fields and items, and a
// value of the wrong type.
func TestApplyErrors(t *testing.T) {
	t.Parallel()

	for _, tt := range applyErrorCases() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sets, err := Parse([]string{tt.set})
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			if _, err := Apply(decode(t, siteTopology, labTopology, workflowConfig), sets); !errors.Is(err, tt.want) {
				t.Errorf("Apply() error = %v, want %v", err, tt.want)
			}
		})
	}
}

// TestApplyRefusesMapKeys checks a value with a map key that is not text, for a
// field that takes any key. The same value with a text key is set.
func TestApplyRefusesMapKeys(t *testing.T) {
	t.Parallel()

	for _, format := range []string{
		"Topology/site:spec.nodes[0].annotations={site: {%s: rack}}",
		"Workflow/site:spec.vlans={%s: 101}",
	} {
		for key, want := range map[string]error{
			`"1"`: nil, "1": store.ErrMapKey, "0644": store.ErrMapKey, "2026-01-01": store.ErrMapKey, "true": store.ErrMapKey,
		} {
			set := fmt.Sprintf(format, key)

			t.Run(set, func(t *testing.T) {
				t.Parallel()

				sets, err := Parse([]string{set})
				if err != nil {
					t.Fatalf("Parse(%q) error = %v", set, err)
				}

				_, err = Apply(decode(t, siteTopology, workflowConfig), sets)
				if !errors.Is(err, want) {
					t.Errorf("Apply(%q) error = %v, want %v", set, err, want)
				}

				if want != nil && !errors.Is(err, ErrWrongType) {
					t.Errorf("Apply(%q) error = %v, want %v", set, err, ErrWrongType)
				}
			})
		}
	}
}

// setfieldItem is a list item of the site topology as a set names it, and the
// index of the node it names, or -1 for none.
type setfieldItem struct {
	text  string
	index int
}

// genSetfieldItem draws a node of the site topology by index or by hostname,
// some of which it does not have.
func genSetfieldItem() *rapid.Generator[setfieldItem] {
	byIndex := rapid.Custom(func(t *rapid.T) setfieldItem {
		i := rapid.IntRange(0, 3).Draw(t, "index")
		if i > 1 {
			return setfieldItem{text: fmt.Sprintf("[%d]", i), index: -1}
		}

		return setfieldItem{text: fmt.Sprintf("[%d]", i), index: i}
	})

	byHostname := rapid.Custom(func(t *rapid.T) setfieldItem {
		host := rapid.SampledFrom([]string{"hmi", "plc1", "plc2"}).Draw(t, "hostname")
		return setfieldItem{text: "[general.hostname=" + host + "]", index: slices.Index([]string{"hmi", "plc1"}, host)}
	})

	return rapid.OneOf(byIndex, byHostname)
}

// Apply sets exactly the field a set names, and on an error changes nothing.
func TestApplyProperties(t *testing.T) {
	t.Parallel()

	values := map[string]any{"true": true, "false": false, "maybe": nil, "[true]": nil, "1": nil}

	rapid.Check(t, func(t *rapid.T) {
		item := genSetfieldItem().Draw(t, "item")
		text := rapid.SampledFrom(slices.Sorted(maps.Keys(values))).Draw(t, "value")

		sets, err := Parse([]string{"Topology/site:spec.nodes" + item.text + ".general.snapshot=" + text})
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}

		want := decode(t, siteTopology, labTopology)
		got := decode(t, siteTopology, labTopology)

		_, err = Apply(got, sets)

		switch {
		case item.index < 0:
			if !errors.Is(err, ErrNoField) {
				t.Fatalf("Apply() error = %v, want %v", err, ErrNoField)
			}
		case values[text] == nil:
			if !errors.Is(err, ErrWrongType) {
				t.Fatalf("Apply() error = %v, want %v", err, ErrWrongType)
			}
		case err != nil:
			t.Fatalf("Apply() error = %v", err)
		default:
			node(want[0], item.index)["general"].(map[string]any)["snapshot"] = values[text]
		}

		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("configs (-want +got):\n%s", diff)
		}
	})
}
