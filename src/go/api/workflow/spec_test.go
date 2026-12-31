package workflow_test

import (
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"pgregory.net/rapid"

	"phenix/api/experiment"
	"phenix/api/workflow"
	"phenix/util/common"
	"phenix/util/mm"
)

// boolPtr returns a pointer to v, for the *bool fields of [workflow.Auto].
func boolPtr(v bool) *bool {
	return &v
}

func TestExportedValues(t *testing.T) {
	cases := []struct {
		name string
		got  any
		want any
	}{
		{name: "BranchAnnotation", got: workflow.BranchAnnotation, want: "phenix.workflow/branch"},
		{name: "TagsAnnotation", got: workflow.TagsAnnotation, want: "phenix.workflow/tags"},
		{name: "ErrInvalidSpec", got: workflow.ErrInvalidSpec.Error(), want: "invalid workflow config"},
		{name: "ErrInvalidName", got: workflow.ErrInvalidName.Error(), want: "invalid branch name"},
	}

	for _, tc := range cases {
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%s = %#v, want %#v", tc.name, tc.got, tc.want)
		}
	}
}

func TestDecode(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]any
		want workflow.Spec
	}{
		{name: "nil spec", in: nil, want: workflow.Spec{}},
		{name: "empty spec", in: map[string]any{}, want: workflow.Spec{}},
		{name: "null auto stays nil", in: map[string]any{"auto": nil}, want: workflow.Spec{}},
		{
			name: "null values leave fields unset",
			in: map[string]any{
				"auto":          map[string]any{"create": nil, "update": nil, "restart": nil},
				"topology":      nil,
				"scenario":      nil,
				"vlans":         nil,
				"schedules":     nil,
				"deployMode":    nil,
				"useGREMesh":    nil,
				"vlanRange":     nil,
				"defaultBridge": nil,
				"scriptPrepend": nil,
			},
			want: workflow.Spec{Auto: &workflow.Auto{}},
		},
		{
			name: "auto without flags leaves them unset",
			in:   map[string]any{"auto": map[string]any{"create": "foo"}},
			want: workflow.Spec{Auto: &workflow.Auto{Create: "foo"}},
		},
		{
			name: "every field, YAML value types",
			in: map[string]any{
				"auto":          map[string]any{"create": "foo", "update": false, "restart": true},
				"topology":      "topo",
				"scenario":      "scen",
				"vlans":         map[string]any{"EXP": 101},
				"schedules":     map[string]any{"host-a": "compute1"},
				"deployMode":    "all",
				"useGREMesh":    true,
				"vlanRange":     map[string]any{"min": 100, "max": 200},
				"defaultBridge": "br0",
				"scriptPrepend": []any{"cc auto-update true"},
			},
			want: workflow.Spec{
				Auto:          &workflow.Auto{Create: "foo", Update: boolPtr(false), Restart: boolPtr(true)},
				Topology:      "topo",
				Scenario:      "scen",
				VLANs:         map[string]int{"EXP": 101},
				Schedules:     map[string]string{"host-a": "compute1"},
				DeployMode:    "all",
				UseGREMesh:    true,
				VLANRange:     &workflow.VLANRange{Min: 100, Max: 200},
				DefaultBridge: "br0",
				ScriptPrepend: []string{"cc auto-update true"},
			},
		},
		{
			name: "JSON numbers decode into int fields",
			in: map[string]any{
				"vlans":     map[string]any{"EXP": float64(101)},
				"vlanRange": map[string]any{"min": float64(100), "max": float64(200)},
			},
			want: workflow.Spec{VLANs: map[string]int{"EXP": 101}, VLANRange: &workflow.VLANRange{Min: 100, Max: 200}},
		},
		{
			name: "unknown keys are ignored",
			in:   map[string]any{"topology": "topo", "bogus": 1, "auto": map[string]any{"bogus": "x"}},
			want: workflow.Spec{Topology: "topo", Auto: &workflow.Auto{}},
		},
		{
			name: "keys match case-insensitively",
			in:   map[string]any{"TOPOLOGY": "topo", "deploymode": "all"},
			want: workflow.Spec{Topology: "topo", DeployMode: "all"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := workflow.Decode(tc.in)
			if err != nil {
				t.Fatalf("Decode() unexpected error: %v", err)
			}

			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Decode() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDecodeErrors(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]any
		want string
	}{
		{
			name: "string for a bool",
			in:   map[string]any{"auto": map[string]any{"update": "true"}},
			want: "'auto.update' expected type 'bool', got unconvertible type 'string'",
		},
		{
			name: "string for useGREMesh",
			in:   map[string]any{"useGREMesh": "yes"},
			want: "'useGREMesh' expected type 'bool', got unconvertible type 'string'",
		},
		{
			name: "scalar for auto",
			in:   map[string]any{"auto": "yes"},
			want: "'auto' expected a map, got 'string'",
		},
		{
			name: "string for a VLAN ID",
			in:   map[string]any{"vlans": map[string]any{"EXP": "101"}},
			want: "'vlans[EXP]' expected type 'int', got unconvertible type 'string'",
		},
		{
			name: "number for topology",
			in:   map[string]any{"topology": 5},
			want: "'topology' expected type 'string', got unconvertible type 'int'",
		},
		{
			name: "list for vlanRange",
			in:   map[string]any{"vlanRange": []any{100, 200}},
			want: "'vlanRange' expected a map, got 'slice'",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := workflow.Decode(tc.in)
			if !errors.Is(err, workflow.ErrInvalidSpec) {
				t.Fatalf("Decode() error = %v, want ErrInvalidSpec", err)
			}

			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Decode() error = %q, want it to contain %q", err, tc.want)
			}

			if !reflect.DeepEqual(got, workflow.Spec{}) {
				t.Errorf("Decode() spec = %+v, want the zero spec with an error", got)
			}
		})
	}
}

// TestSpecValidate checks the bridge name limit, which counts bytes, as the
// Linux interface name limit does.
func TestSpecValidate(t *testing.T) {
	const limit = experiment.MaxBridgeNameLength

	cases := []struct {
		name    string
		bridge  string
		wantErr bool
	}{
		{name: "unset bridge defaults to phenix", bridge: "", wantErr: false},
		{name: "ASCII name at the limit", bridge: strings.Repeat("b", limit), wantErr: false},
		{name: "multi-byte name at the limit", bridge: strings.Repeat("é", limit/2) + "b", wantErr: false},
		{name: "ASCII name one byte over", bridge: strings.Repeat("b", limit+1), wantErr: true},
		{name: "multi-byte name one byte over", bridge: strings.Repeat("é", limit/2+1), wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := workflow.Spec{DefaultBridge: tc.bridge}.Validate()

			if !tc.wantErr {
				if err != nil {
					t.Fatalf("Validate() unexpected error: %v", err)
				}

				return
			}

			if !errors.Is(err, workflow.ErrInvalidSpec) {
				t.Fatalf("Validate() error = %v, want ErrInvalidSpec", err)
			}

			for _, part := range []string{strconv.Quote(tc.bridge), "longer than " + strconv.Itoa(limit) + " characters"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("Validate() error = %q, want it to contain %q", err, part)
				}
			}
		})
	}
}

// Decode reads scriptPrepend as the other fields: a null value leaves it unset and a value of the wrong type is an
// error. Validate refuses a command that minimega would not run as written, naming its index.
func TestDecodeScriptPrepend(t *testing.T) {
	cases := []struct {
		name        string
		in          map[string]any
		want        []string
		wantDecode  string // a part of the Decode error, "" for none
		wantInvalid string // a part of the Validate error, "" for none
	}{
		{name: "absent", in: map[string]any{}},
		{name: "null", in: map[string]any{"scriptPrepend": nil}},
		{name: "empty", in: map[string]any{"scriptPrepend": []any{}}, want: []string{}},
		{
			name: "valid", in: map[string]any{"scriptPrepend": []any{"cc auto-update true", "# note"}},
			want: []string{"cc auto-update true", "# note"},
		},
		{
			name: "a string", in: map[string]any{"scriptPrepend": "cc auto-update true"},
			wantDecode: "'scriptPrepend': source data must be an array or slice, got string",
		},
		{
			name: "a number entry", in: map[string]any{"scriptPrepend": []any{5}},
			wantDecode: "'scriptPrepend[0]' expected type 'string', got unconvertible type 'int'",
		},
		{
			name: "a bad entry", in: map[string]any{"scriptPrepend": []any{"cc auto-update true", "shell echo $HOME"}},
			want:        []string{"cc auto-update true", "shell echo $HOME"},
			wantInvalid: "scriptPrepend[1]: ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := workflow.Decode(tc.in)

			if tc.wantDecode != "" {
				if !errors.Is(err, workflow.ErrInvalidSpec) || !strings.Contains(err.Error(), tc.wantDecode) {
					t.Errorf("Decode() error = %v, want %v holding %q", err, workflow.ErrInvalidSpec, tc.wantDecode)
				}

				return
			}

			if err != nil {
				t.Fatalf("Decode() error = %v, want nil", err)
			}

			if diff := cmp.Diff(tc.want, got.ScriptPrepend); diff != "" {
				t.Errorf("Decode() ScriptPrepend mismatch (-want +got):\n%s", diff)
			}

			err = got.Validate()

			if tc.wantInvalid == "" {
				if err != nil {
					t.Errorf("Validate() error = %v, want nil", err)
				}

				return
			}

			if !errors.Is(err, workflow.ErrInvalidSpec) || !errors.Is(err, mm.ErrUnsafeArg) ||
				!strings.Contains(err.Error(), tc.wantInvalid) {
				t.Errorf("Validate() error = %v, want %v and %v holding %q", err, workflow.ErrInvalidSpec, mm.ErrUnsafeArg, tc.wantInvalid)
			}
		})
	}
}

func TestValidateName(t *testing.T) {
	valid := []string{"main", "a", "9lives", "feature-1", "v1.2.3", "A_b.c-D", "a..b", "hw-test"}
	invalid := []string{"", ".", "..", ".hidden", "-dash", "_under", "a/b", "../etc", "a b", "a\nb", "main\n", "a\tb", "a\\b", "naïve"}

	for _, name := range valid {
		if err := workflow.ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) unexpected error: %v", name, err)
		}
	}

	for _, name := range invalid {
		err := workflow.ValidateName(name)
		if !errors.Is(err, workflow.ErrInvalidName) {
			t.Errorf("ValidateName(%q) error = %v, want ErrInvalidName", name, err)

			continue
		}

		if !strings.Contains(err.Error(), strconv.Quote(name)) {
			t.Errorf("ValidateName(%q) error = %q, want it to quote the name", name, err)
		}
	}

	// The pattern accepts ASCII letters only, and the message says so.
	want := `invalid branch name "café": must start with an ASCII letter or digit` +
		` and contain only ASCII letters, digits, '.', '_' and '-'`
	if err := workflow.ValidateName("café"); err == nil || err.Error() != want {
		t.Errorf("ValidateName(%q) error = %v, want %s", "café", err, want)
	}
}

// specNameValid is the model of a branch name: an ASCII letter or digit, then ASCII letters, digits, '.', '_'
// or '-'.
func specNameValid(name string) bool {
	for i, c := range []byte(name) {
		alnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !alnum && (i == 0 || !strings.ContainsRune("._-", rune(c))) {
			return false
		}
	}

	return name != ""
}

func TestValidateNameProperties(t *testing.T) {
	t.Parallel()

	const base = "/srv/injects"

	rapid.Check(t, func(t *rapid.T) {
		name := rapid.StringOfN(rapid.SampledFrom([]rune("aZ09._-/\\ \né")), 0, 6, -1).Draw(t, "name")
		err := workflow.ValidateName(name)

		if valid := specNameValid(name); valid != (err == nil) {
			t.Fatalf("ValidateName(%q) error = %v, want valid = %t", name, err, valid)
		}

		if err != nil {
			if !errors.Is(err, workflow.ErrInvalidName) {
				t.Fatalf("ValidateName(%q) error = %v, want ErrInvalidName", name, err)
			}

			return
		}

		// a valid name is one directory below base
		if dir := filepath.Join(base, name); filepath.Dir(dir) != base || filepath.Base(dir) != name {
			t.Fatalf("ValidateName(%q) = nil, but filepath.Join(%q, %q) = %q", name, base, name, dir)
		}
	})
}

// genSpecRecase returns s with each ASCII letter's case flipped or not, as drawn.
func genSpecRecase(t *rapid.T, s, label string) string {
	flips := rapid.SliceOfN(rapid.Bool(), len(s), len(s)).Draw(t, label)

	b := []byte(s)
	for i, flip := range flips {
		switch c := b[i]; {
		case flip && c >= 'a' && c <= 'z':
			b[i] = c - 'a' + 'A'
		case flip && c >= 'A' && c <= 'Z':
			b[i] = c - 'A' + 'a'
		}
	}

	return string(b)
}

// genSpecBoolPtr draws nil, true or false.
func genSpecBoolPtr() *rapid.Generator[*bool] {
	return rapid.SampledFrom([]*bool{nil, boolPtr(true), boolPtr(false)})
}

// genSpecSpec draws a workflow spec that the Workflow schema accepts.
func genSpecSpec() *rapid.Generator[workflow.Spec] {
	name := rapid.StringMatching(`[a-z0-9-]{0,6}`)
	id := rapid.IntRange(0, 4094)
	bridge := rapid.StringMatching(`[a-zA-Z0-9_@.-]{0,` + strconv.Itoa(experiment.MaxBridgeNameLength) + `}`)

	return rapid.Custom(func(t *rapid.T) workflow.Spec {
		spec := workflow.Spec{
			Topology:      name.Draw(t, "topology"),
			Scenario:      name.Draw(t, "scenario"),
			DeployMode:    rapid.SampledFrom([]string{"", "all", "No-Headnode", "only-headnode"}).Draw(t, "deployMode"),
			UseGREMesh:    rapid.Bool().Draw(t, "useGREMesh"),
			DefaultBridge: bridge.Draw(t, "defaultBridge"),
		}

		if rapid.Bool().Draw(t, "auto") {
			spec.Auto = &workflow.Auto{
				Create:  name.Draw(t, "create"),
				Update:  genSpecBoolPtr().Draw(t, "update"),
				Restart: genSpecBoolPtr().Draw(t, "restart"),
			}
		}

		if rapid.Bool().Draw(t, "vlanRange") {
			spec.VLANRange = &workflow.VLANRange{Min: id.Draw(t, "min"), Max: id.Draw(t, "max")}
		}

		aliases := rapid.SliceOfDistinct(rapid.SampledFrom([]string{"EXP", "MGMT", "exp"}), rapid.ID).Draw(t, "vlans")
		if len(aliases) > 0 {
			spec.VLANs = make(map[string]int)
			for _, alias := range aliases {
				spec.VLANs[alias] = id.Draw(t, "vlan")
			}
		}

		spec.ScriptPrepend = rapid.SliceOfN(rapid.SampledFrom([]string{"cc auto-update true", "# note", ""}), 0, 3).
			Draw(t, "scriptPrepend")

		hosts := rapid.SliceOfDistinct(rapid.SampledFrom([]string{"host-a", "Host-A", "b"}), rapid.ID).Draw(t, "schedules")
		if len(hosts) > 0 {
			spec.Schedules = make(map[string]string)
			for _, host := range hosts {
				spec.Schedules[host] = name.Draw(t, "schedule")
			}
		}

		return spec
	})
}

// specEncode returns spec as a parsed config holds it: a zero value is left out or null, an int may be a JSON
// number, and with recase every key is in a drawn letter case.
func specEncode(t *rapid.T, spec workflow.Spec, recase bool) map[string]any {
	key := func(k string) string {
		if recase {
			return genSpecRecase(t, k, "key")
		}

		return k
	}

	num := func(n int) any {
		if rapid.Bool().Draw(t, "jsonNumber") {
			return float64(n)
		}

		return n
	}

	out := map[string]any{}
	put := func(m map[string]any, k string, v any, zero bool) {
		switch {
		case !zero:
			m[key(k)] = v
		case rapid.Bool().Draw(t, "null"):
			m[key(k)] = nil
		}
	}

	if spec.Auto != nil {
		auto := map[string]any{}
		put(auto, "create", spec.Auto.Create, spec.Auto.Create == "")

		putFlag := func(k string, v *bool) {
			if v != nil {
				put(auto, k, *v, false)
			} else {
				put(auto, k, nil, true)
			}
		}

		putFlag("update", spec.Auto.Update)
		putFlag("restart", spec.Auto.Restart)

		out[key("auto")] = auto
	}

	put(out, "topology", spec.Topology, spec.Topology == "")
	put(out, "scenario", spec.Scenario, spec.Scenario == "")
	put(out, "deployMode", spec.DeployMode, spec.DeployMode == "")
	put(out, "useGREMesh", spec.UseGREMesh, !spec.UseGREMesh)
	put(out, "defaultBridge", spec.DefaultBridge, spec.DefaultBridge == "")

	if spec.VLANRange != nil {
		out[key("vlanRange")] = map[string]any{key("min"): num(spec.VLANRange.Min), key("max"): num(spec.VLANRange.Max)}
	}

	vlans := map[string]any{}
	for _, alias := range slices.Sorted(maps.Keys(spec.VLANs)) {
		vlans[alias] = num(spec.VLANs[alias])
	}

	put(out, "vlans", vlans, spec.VLANs == nil)

	schedules := map[string]any{}
	for host, node := range spec.Schedules {
		schedules[host] = node
	}

	put(out, "schedules", schedules, spec.Schedules == nil)

	commands := make([]any, 0, len(spec.ScriptPrepend))
	for _, c := range spec.ScriptPrepend {
		commands = append(commands, c)
	}

	put(out, "scriptPrepend", commands, len(spec.ScriptPrepend) == 0)

	return out
}

// Decode gives back any spec from its keys in any letter case, with null or missing zero values and ints as
// JSON numbers or not.
func TestDecodeProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		want := genSpecSpec().Draw(t, "spec")
		in := specEncode(t, want, true)

		got, err := workflow.Decode(in)
		if err != nil {
			t.Fatalf("Decode(%v) error = %v", in, err)
		}

		if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
			t.Fatalf("Decode(%v) mismatch (-want +got):\n%s", in, diff)
		}
	})
}

func TestSpecAuto(t *testing.T) {
	cases := []struct {
		name        string
		auto        *workflow.Auto
		wantCreate  string
		wantUpdate  bool
		wantRestart bool
	}{
		{name: "auto missing", auto: nil, wantCreate: "", wantUpdate: true, wantRestart: true},
		{name: "flags unset", auto: &workflow.Auto{Create: "foo"}, wantCreate: "foo", wantUpdate: true, wantRestart: true},
		{name: "flags true", auto: &workflow.Auto{Update: boolPtr(true), Restart: boolPtr(true)}, wantUpdate: true, wantRestart: true},
		{name: "flags false", auto: &workflow.Auto{Update: boolPtr(false), Restart: boolPtr(false)}, wantUpdate: false, wantRestart: false},
		{name: "only update false", auto: &workflow.Auto{Update: boolPtr(false)}, wantUpdate: false, wantRestart: true},
		{name: "only restart false", auto: &workflow.Auto{Restart: boolPtr(false)}, wantUpdate: true, wantRestart: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := workflow.Spec{Auto: tc.auto}

			if got := spec.ExperimentName(); got != tc.wantCreate {
				t.Errorf("ExperimentName() = %q, want %q", got, tc.wantCreate)
			}

			if got := spec.AutoUpdate(); got != tc.wantUpdate {
				t.Errorf("AutoUpdate() = %t, want %t", got, tc.wantUpdate)
			}

			if got := spec.AutoRestart(); got != tc.wantRestart {
				t.Errorf("AutoRestart() = %t, want %t", got, tc.wantRestart)
			}
		})
	}
}

func TestSpecValueAccessors(t *testing.T) {
	var unset workflow.Spec

	set := workflow.Spec{
		Topology:      "topo",
		Scenario:      "scen",
		VLANs:         map[string]int{"EXP": 101},
		Schedules:     map[string]string{"host-a": "compute1"},
		VLANRange:     &workflow.VLANRange{Min: 100, Max: 200},
		DefaultBridge: "br0",
	}

	cases := []struct {
		name string
		got  any
		want any
	}{
		{name: "unset topology", got: unset.ExperimentTopology(), want: ""},
		{name: "unset scenario", got: unset.ExperimentScenario(), want: ""},
		{name: "unset VLAN min", got: unset.VLANMin(), want: 0},
		{name: "unset VLAN max", got: unset.VLANMax(), want: 0},
		{name: "unset default bridge", got: unset.DefaultBridgeName(), want: "phenix"},
		{name: "unset VLAN mappings", got: unset.VLANMappings(), want: map[string]int{}},
		{name: "unset schedule mappings", got: unset.ScheduleMappings(), want: map[string]string{}},
		{name: "topology", got: set.ExperimentTopology(), want: "topo"},
		{name: "scenario", got: set.ExperimentScenario(), want: "scen"},
		{name: "VLAN min", got: set.VLANMin(), want: 100},
		{name: "VLAN max", got: set.VLANMax(), want: 200},
		{name: "default bridge", got: set.DefaultBridgeName(), want: "br0"},
		{name: "VLAN mappings", got: set.VLANMappings(), want: map[string]int{"EXP": 101}},
		{name: "schedule mappings", got: set.ScheduleMappings(), want: map[string]string{"host-a": "compute1"}},
	}

	for _, tc := range cases {
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%s = %#v, want %#v", tc.name, tc.got, tc.want)
		}
	}
}

func TestSpecMappingDefaultsAreFresh(t *testing.T) {
	var spec workflow.Spec

	spec.VLANMappings()["EXP"] = 101
	spec.ScheduleMappings()["host-a"] = "compute1"

	if got := spec.VLANMappings(); len(got) != 0 {
		t.Errorf("VLANMappings() = %v after writing to an earlier result, want a new empty map", got)
	}

	if got := spec.ScheduleMappings(); len(got) != 0 {
		t.Errorf("ScheduleMappings() = %v after writing to an earlier result, want a new empty map", got)
	}
}

func TestSpecExperimentDeployMode(t *testing.T) {
	orig := common.DeployMode
	common.DeployMode = common.DeployModeOnlyHeadnode //nolint:reassign // exercise the fallback to the server setting

	t.Cleanup(func() { common.DeployMode = orig }) //nolint:reassign // restore global config

	cases := []struct {
		mode string
		want common.DeploymentMode
	}{
		{mode: "", want: common.DeployModeOnlyHeadnode},
		{mode: "bogus", want: common.DeployModeOnlyHeadnode},
		{mode: "no-headnode", want: common.DeployModeNoHeadnode},
		{mode: "ALL", want: common.DeployModeAll},
		{mode: "all", want: common.DeployModeAll},
	}

	for _, tc := range cases {
		spec := workflow.Spec{DeployMode: tc.mode}

		if got := spec.ExperimentDeployMode(); got != tc.want {
			t.Errorf("ExperimentDeployMode() with deployMode %q = %q, want %q", tc.mode, got, tc.want)
		}
	}
}
