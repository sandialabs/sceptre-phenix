package types_test

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"pgregory.net/rapid"

	"phenix/api/image"
	"phenix/store"
	"phenix/types"
	"phenix/types/version"
	v1 "phenix/types/version/v1"
	"phenix/util/mm"
)

// v1KindSpecs are representative specs of the kinds stored at v1. Each wants
// the outcome the v2.yaml definitions gave when config validation used them
// for every kind, except that includeTopologies and schedules are declared.
// They cover the places where the earlier v1.yaml definitions differed, so
// validating a v1 config against its own schema must keep these outcomes.
var v1KindSpecs = []struct { //nolint:gochecknoglobals // test table
	name  string
	kind  string
	spec  string
	valid bool
}{
	{"topology without nodes", "Topology", `{nodes: []}`, true},
	{"topology with a node", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: host-1}
  hardware: {os_type: linux, drives: [{image: ubuntu.qc2}]}`, true},
	{"topology with only includeTopologies", "Topology", `{includeTopologies: [base]}`, true},
	{"topology with a single includeTopologies name", "Topology", `{includeTopologies: base, nodes: []}`, true},
	{"topology with includeTopologies of mappings", "Topology", `{includeTopologies: [{name: x}], nodes: []}`, false},
	{"topology with a node missing hardware", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: host-1}`, false},
	{"topology with a 1-character hostname", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: a}
  hardware: {os_type: linux, drives: [{image: ubuntu.qc2}]}`, false},
	{"topology with an empty drive image", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: host-1}
  hardware: {os_type: linux, drives: [{image: ""}]}`, false},
	{"topology with an unknown os_type", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: host-1}
  hardware: {os_type: plan9, drives: [{image: ubuntu.qc2}]}`, false},
	{"topology with a boolean vcpus", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: host-1}
  hardware: {os_type: linux, vcpus: true, drives: [{image: ubuntu.qc2}]}`, false},
	{"topology with null optional node sections", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: host-1, snapshot: null, do_not_boot: null}
  hardware: {os_type: linux, vcpus: "4", drives: [{image: ubuntu.qc2, inject_partition: null}]}
  network: null
  injections: null
  delay: null
  advanced: null
  commands: null`, true},
	{"topology with string advanced values", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: host-1}
  hardware: {os_type: linux, drives: [{image: ubuntu.qc2}]}
  advanced: {qemu-append: -nographic}`, true},
	{"topology with a non-string advanced value", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: host-1}
  hardware: {os_type: linux, drives: [{image: ubuntu.qc2}]}
  advanced: {count: 1}`, false},
	{"topology with empty MAC, ruleset names and route", "Topology", `
nodes:
- type: Router
  general: {hostname: rtr}
  hardware: {os_type: vyatta, drives: [{image: vyatta.qc2}]}
  network:
    interfaces:
    - {name: eth0, vlan: EXP, type: ethernet, proto: static, address: 10.0.0.1, mask: 24, mac: "", ruleset_out: "", ruleset_in: ""}
    routes:
    - {destination: "", next: "", cost: null}
    rulesets:
    - name: ""
      default: drop
      rules:
      - {id: 10, action: accept, protocol: tcp, source: {address: ""}, destination: null}`, true},
	{"topology with a malformed MAC", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: host-1}
  hardware: {os_type: linux, drives: [{image: ubuntu.qc2}]}
  network:
    interfaces:
    - {name: eth0, vlan: EXP, type: ethernet, proto: dhcp, mac: "00:11"}`, false},
	{"topology with a serial interface missing udp_port", "Topology", `
nodes:
- type: VirtualMachine
  general: {hostname: host-1}
  hardware: {os_type: linux, drives: [{image: ubuntu.qc2}]}
  network:
    interfaces:
    - {name: s0, vlan: EXP, type: serial, proto: static, address: 10.0.0.1, mask: 24, baud_rate: 9600, device: /dev/ttyS0}`, false},
	{"topology with an external node", "Topology", `
nodes:
- external: true
  type: HIL
  general: {hostname: plc}
  network:
    interfaces:
    - {name: eth0, proto: static, address: 10.0.0.9, mask: 24, vlan: EXP}`, true},
	{"topology with an external interface missing its name", "Topology", `
nodes:
- external: true
  type: HIL
  general: {hostname: plc}
  network:
    interfaces:
    - {proto: dhcp, vlan: EXP}`, false},

	{"experiment with a topology", "Experiment", `{topology: {nodes: []}}`, true},
	{"experiment without a topology", "Experiment", `{scenario: null}`, false},
	{"experiment with null optional sections", "Experiment", `
topology: {nodes: []}
scenario: null
vlans: {aliases: null, min: 100, max: 200}
schedules: null`, true},
	{"experiment with null vlans", "Experiment", `{topology: {nodes: []}, vlans: null}`, true},
	{"experiment with a non-integer VLAN alias", "Experiment", `{topology: {nodes: []}, vlans: {aliases: {MGMT: x}}}`, false},
	{"experiment with a non-string schedule", "Experiment", `{topology: {nodes: []}, schedules: {host-1: 1}}`, false},
	{"experiment with a scenario", "Experiment", `
topology: {nodes: []}
scenario:
  apps:
  - name: app
    assetDir: /phenix
    metadata: null
    disabled: null
    hosts: [{hostname: host-1, metadata: {a: 1}}]`, true},
	{"experiment with an empty app name", "Experiment", `{topology: {nodes: []}, scenario: {apps: [{name: ""}]}}`, true},
	{"experiment with null scenario apps", "Experiment", `{topology: {nodes: []}, scenario: {apps: null}}`, true},
	{"experiment with a scenario missing apps", "Experiment", `{topology: {nodes: []}, scenario: {}}`, false},
	{"experiment with an app missing its name", "Experiment", `{topology: {nodes: []}, scenario: {apps: [{}]}}`, false},
	{"experiment with an app host missing its hostname", "Experiment", `
topology: {nodes: []}
scenario: {apps: [{name: app, hosts: [{metadata: {}}]}]}`, false},
	{"experiment with an invalid topology", "Experiment", `{topology: {}}`, false},

	{"image with required fields", "Image", `
{format: qcow2, mirror: http://us.archive.ubuntu.com/ubuntu/, release: focal, size: 10G, variant: minbase}`, true},
	{"image with null optional lists", "Image", `
format: qcow2
mirror: http://us.archive.ubuntu.com/ubuntu/
release: focal
size: 10G
variant: minbase
overlays: null
packages: null
script_order: null
scripts: null`, true},
	{"image without a size", "Image", `
{format: qcow2, mirror: http://us.archive.ubuntu.com/ubuntu/, release: focal, variant: minbase}`, false},
	{"image with a decimal size", "Image", `
{format: qcow2, mirror: m, release: focal, size: 1.5G, variant: minbase}`, true},
	{"image with a size in megabytes", "Image", `
{format: qcow2, mirror: m, release: focal, size: 500M, variant: minbase}`, true},
	{"image with a size without a unit", "Image", `
{format: qcow2, mirror: m, release: focal, size: "10", variant: minbase}`, false},
	{"image with a lower-case size unit", "Image", `
{format: qcow2, mirror: m, release: focal, size: 10g, variant: minbase}`, false},
	{"image with a zero size", "Image", `
{format: qcow2, mirror: m, release: focal, size: 0.0G, variant: minbase}`, false},
	{"image with a non-string script", "Image", `
{format: qcow2, mirror: m, release: focal, size: 10G, variant: minbase, scripts: {POSTBUILD: 1}}`, false},
	{"image with a non-boolean compress", "Image", `
{format: qcow2, mirror: m, release: focal, size: 10G, variant: minbase, compress: "yes"}`, false},

	{"user with required fields", "User", `{first_name: John, last_name: Doe, username: john}`, true},
	{"user with a role", "User", `
first_name: John
last_name: Doe
username: john
rbac: {roleName: viewer, policies: [{resources: [experiments], verbs: [list]}]}`, true},
	{"user without a username", "User", `{first_name: John, last_name: Doe}`, false},
	{"user with an incomplete role", "User", `{first_name: John, last_name: Doe, username: john, rbac: {}}`, false},

	{"role with required fields", "Role", `
{roleName: viewer, policies: [{resources: ["*"], resourceNames: ["*"], verbs: [get]}]}`, true},
	{"role without a name", "Role", `{policies: []}`, false},
	{"role with non-list policies", "Role", `{roleName: viewer, policies: x}`, false},
}

// TestV1SchemasKeepValidation proves each kind stored at v1 accepts and
// rejects the representative specs exactly as config validation did before
// it validated every config against its own apiVersion's schema.
func TestV1SchemasKeepValidation(t *testing.T) {
	for _, tc := range v1KindSpecs {
		t.Run(tc.name, func(t *testing.T) {
			ver := version.StoredVersion[tc.kind]
			if ver != "v1" {
				t.Fatalf("%s is stored at %s, want v1", tc.kind, ver)
			}

			var spec map[string]any
			if err := yaml.Unmarshal([]byte(tc.spec), &spec); err != nil {
				t.Fatalf("parsing spec: %v", err)
			}

			c := store.Config{
				Version:  store.APIGroup + "/" + ver,
				Kind:     tc.kind,
				Metadata: store.ConfigMetadata{Name: "fixture"},
				Spec:     spec,
			}

			err := types.ValidateConfigSpec(c)

			switch {
			case tc.valid && err != nil:
				t.Errorf("ValidateConfigSpec() error = %v, want nil", err)
			case !tc.valid && !errors.Is(err, types.ErrValidationFailed):
				t.Errorf("ValidateConfigSpec() error = %v, want ErrValidationFailed", err)
			}
		})
	}
}

// The Topology schema accepts a machine type of one word and only the vga values that QEMU takes for -vga on x86.
func TestV1TopologyMachineAndVGA(t *testing.T) {
	tests := map[string]struct {
		hardware string
		valid    bool
	}{
		"machine and vga":     {`{os_type: linux, machine: pc-q35-8.2, vga: virtio, drives: [{image: u.qc2}]}`, true},
		"empty machine, vga":  {`{os_type: linux, machine: "", vga: "", drives: [{image: u.qc2}]}`, true},
		"vga none":            {`{os_type: linux, vga: none, drives: [{image: u.qc2}]}`, true},
		"unknown vga":         {`{os_type: linux, vga: svga, drives: [{image: u.qc2}]}`, false},
		"upper-case vga":      {`{os_type: linux, vga: QXL, drives: [{image: u.qc2}]}`, false},
		"machine with spaces": {`{os_type: linux, machine: "q35 -vga std", drives: [{image: u.qc2}]}`, false},
		"machine options":     {`{os_type: linux, machine: "q35,accel=kvm", drives: [{image: u.qc2}]}`, false},
		"machine with $":      {`{os_type: linux, machine: "${M}", drives: [{image: u.qc2}]}`, false},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var spec map[string]any

			yml := "nodes:\n- {type: VirtualMachine, general: {hostname: host-1}, hardware: " + tc.hardware + "}"
			if err := yaml.Unmarshal([]byte(yml), &spec); err != nil {
				t.Fatalf("parsing spec: %v", err)
			}

			c := store.Config{
				Version:  store.APIGroup + "/v1",
				Kind:     "Topology",
				Metadata: store.ConfigMetadata{Name: "fixture"},
				Spec:     spec,
			}

			err := types.ValidateConfigSpec(c)

			switch {
			case tc.valid && err != nil:
				t.Errorf("ValidateConfigSpec(%s) error = %v, want nil", tc.hardware, err)
			case !tc.valid && !errors.Is(err, types.ErrValidationFailed):
				t.Errorf("ValidateConfigSpec(%s) error = %v, want ErrValidationFailed", tc.hardware, err)
			}
		})
	}
}

// Topology validation rejects a node whose hardware machine or vga differs from its advanced settings, as
// TopologySpec.Init does, so phenix does not store or publish such a topology.
func TestV1TopologyHardwareConflict(t *testing.T) {
	tests := map[string]struct {
		hardware string
		advanced string
		want     error
	}{
		"different vga":        {"vga: virtio", "{vga: qxl}", v1.ErrHardwareConflict},
		"different append vga": {"vga: virtio", `{qemu-append: "-vga std"}`, v1.ErrHardwareConflict},
		"different machine":    {"machine: q35", "{machine: pc}", v1.ErrHardwareConflict},
		"same vga":             {"vga: virtio", "{vga: virtio}", nil},
		"advanced only":        {"vga: ''", "{vga: qxl, machine: pc}", nil},
		"different append machine": {
			"machine: pc-q35-8.2", `{qemu-append: "-machine pc"}`, v1.ErrHardwareConflict,
		},
		"same append machine": {"machine: pc-q35-8.2", `{qemu-append: "-machine pc-q35-8.2,accel=kvm"}`, nil},
		"template text":       {`memory: "{{ .Memory }}", vcpus: "${VCPUS}"`, "{}", nil},
		"template text, machine and vga": {
			`memory: "${MEMORY}", vcpus: "{{ .VCPUs }}", machine: q35, vga: virtio`, "{machine: q35}", nil,
		},
		"template text and a conflict": {
			`memory: "{{ .Memory }}", vga: virtio`, "{vga: qxl}", v1.ErrHardwareConflict,
		},
		// The schema matches a key by exact case, and the decode of a node does not.
		"vga key in another case":     {`Vga: "std\nshell id"`, "{}", mm.ErrUnsafeArg},
		"machine key in another case": {`Machine: "q35\nshell id"`, "{}", mm.ErrUnsafeArg},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var spec map[string]any

			node := "hardware: {os_type: linux, drives: [{image: u.qc2}], " + tc.hardware + "}, advanced: " + tc.advanced
			yml := "nodes:\n- {type: VirtualMachine, general: {hostname: host-1}, " + node + "}"
			if err := yaml.Unmarshal([]byte(yml), &spec); err != nil {
				t.Fatalf("parsing spec: %v", err)
			}

			c := store.Config{
				Version:  store.APIGroup + "/v1",
				Kind:     "Topology",
				Metadata: store.ConfigMetadata{Name: "fixture"},
				Spec:     spec,
			}

			err := types.ValidateConfigSpec(c)

			switch {
			case tc.want == nil && err != nil:
				t.Errorf("ValidateConfigSpec(%s) error = %v, want nil", node, err)
			case tc.want != nil && (!errors.Is(err, types.ErrValidationFailed) || !errors.Is(err, tc.want)):
				t.Errorf("ValidateConfigSpec(%s) error = %v, want ErrValidationFailed wrapping %v", node, err, tc.want)
			}
		})
	}
}

// Topology validation skips external nodes, which phenix does not start, and names each other node that has a hardware
// conflict on one line.
func TestV1TopologyHardwareConflictNodes(t *testing.T) {
	const conflict = "hardware: {os_type: linux, drives: [{image: u.qc2}], vga: virtio}, advanced: {vga: qxl}"

	tests := map[string]struct {
		nodes []string
		want  []string
	}{
		"external nodes": {
			nodes: []string{
				"{external: true, type: HIL, general: {hostname: ext-1}, " + conflict + "}",
				"{external: true, type: HIL, general: {hostname: ext-2}, hardware: {os_type: linux, vga: {}}}",
			},
		},
		"two conflicts": {
			nodes: []string{
				"{type: VirtualMachine, general: {hostname: host-1}, " + conflict + "}",
				"{external: true, type: HIL, general: {hostname: ext-1}, " + conflict + "}",
				"{external: null, type: VirtualMachine, general: {hostname: host-2}, " + conflict + "}",
			},
			want: []string{"node host-1", "node host-2"},
		},
		"no nodes": {},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var spec map[string]any

			if err := yaml.Unmarshal([]byte("nodes: ["+strings.Join(tc.nodes, ", ")+"]"), &spec); err != nil {
				t.Fatalf("parsing spec: %v", err)
			}

			err := types.ValidateConfigSpec(store.Config{
				Version:  store.APIGroup + "/v1",
				Kind:     "Topology",
				Metadata: store.ConfigMetadata{Name: "fixture"},
				Spec:     spec,
			})

			if len(tc.want) == 0 {
				if err != nil {
					t.Errorf("ValidateConfigSpec(%s) error = %v, want nil", tc.nodes, err)
				}

				return
			}

			if !errors.Is(err, types.ErrValidationFailed) || !errors.Is(err, v1.ErrHardwareConflict) {
				t.Fatalf("ValidateConfigSpec(%s) error = %v, want ErrValidationFailed wrapping %v",
					tc.nodes, err, v1.ErrHardwareConflict)
			}

			if got := regexp.MustCompile(`node \S+-\d`).FindAllString(err.Error(), -1); !slices.Equal(got, tc.want) ||
				strings.Contains(err.Error(), "\n") {
				t.Errorf("ValidateConfigSpec(%s) error = %q, want one line that names %v", tc.nodes, err, tc.want)
			}
		})
	}
}

// The Image schema accepts a size exactly when image.ValidateSize does.
func TestV1ImageSizeMatchesValidateSize(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		size := rapid.StringOfN(rapid.SampledFrom([]rune("00123456789..MGmgT -")), 0, 8, -1).Draw(t, "size")

		c := store.Config{
			Version:  store.APIGroup + "/v1",
			Kind:     "Image",
			Metadata: store.ConfigMetadata{Name: "fixture"},
			Spec:     map[string]any{"format": "qcow2", "mirror": "m", "release": "focal", "size": size, "variant": "minbase"},
		}

		schemaErr := types.ValidateConfigSpec(c)
		sizeErr := image.ValidateSize(size)

		if (schemaErr == nil) != (sizeErr == nil) {
			t.Fatalf("ValidateConfigSpec(size %q) = %v, want valid = %t as ValidateSize = %v",
				size, schemaErr, sizeErr == nil, sizeErr)
		}
	})
}

// v1Config returns a config of the kind at v1 with the YAML spec.
func v1Config(t *testing.T, kind, yml string) store.Config {
	t.Helper()

	var spec map[string]any

	if err := yaml.Unmarshal([]byte(yml), &spec); err != nil {
		t.Fatalf("parsing spec: %v", err)
	}

	return store.Config{
		Version:  store.APIGroup + "/v1",
		Kind:     kind,
		Metadata: store.ConfigMetadata{Name: "fixture"},
		Spec:     spec,
	}
}

// The Topology schema accepts only minimega's sound devices, none, and an empty value, for the topology and for a node.
func TestV1TopologySound(t *testing.T) {
	tests := map[string]struct {
		sound string
		valid bool
	}{
		"hda":            {"hda", true},
		"ac97":           {"ac97", true},
		"none":           {"none", true},
		"empty":          {`""`, true},
		"upper-case hda": {"HDA", false},
		"on":             {`"on"`, false},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			for _, yml := range []string{
				"{nodes: [], sound: " + tc.sound + "}",
				"nodes:\n- {type: VirtualMachine, general: {hostname: host-1}, " +
					"hardware: {os_type: linux, sound: " + tc.sound + ", drives: [{image: u.qc2}]}}",
			} {
				err := types.ValidateConfigSpec(v1Config(t, "Topology", yml))

				switch {
				case tc.valid && err != nil:
					t.Errorf("ValidateConfigSpec(%s) error = %v, want nil", yml, err)
				case !tc.valid && !errors.Is(err, types.ErrValidationFailed):
					t.Errorf("ValidateConfigSpec(%s) error = %v, want ErrValidationFailed", yml, err)
				}
			}
		})
	}
}

// The Experiment schema accepts only on and off for the sound choice.
func TestV1ExperimentSound(t *testing.T) {
	tests := map[string]struct {
		sound string
		valid bool
	}{
		"on":             {`"on"`, true},
		"off":            {`"off"`, true},
		"upper-case Off": {`"Off"`, false},
		"empty":          {`""`, false},
		"a device":       {"hda", false},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := types.ValidateConfigSpec(v1Config(t, "Experiment", "{topology: {nodes: []}, sound: "+tc.sound+"}"))

			switch {
			case tc.valid && err != nil:
				t.Errorf("ValidateConfigSpec(sound: %s) error = %v, want nil", tc.sound, err)
			case !tc.valid && !errors.Is(err, types.ErrValidationFailed):
				t.Errorf("ValidateConfigSpec(sound: %s) error = %v, want ErrValidationFailed", tc.sound, err)
			}
		})
	}
}

// Topology validation rejects a node whose hardware sound differs from its advanced sound, as TopologySpec.Init does,
// so phenix doesn't store or publish such a topology. The error names every such node on one line and skips external
// nodes, which phenix doesn't start.
func TestV1TopologySoundConflict(t *testing.T) {
	const conflict = "hardware: {os_type: linux, drives: [{image: u.qc2}], sound: hda}, advanced: {sound: ac97}"

	tests := map[string]struct {
		nodes []string
		want  []string
	}{
		"no nodes": {},
		"equal values": {
			nodes: []string{
				"{type: VirtualMachine, general: {hostname: host-1}, " +
					"hardware: {os_type: linux, drives: [{image: u.qc2}], sound: hda}, advanced: {sound: hda}}",
			},
		},
		"external nodes": {
			nodes: []string{
				"{external: true, type: HIL, general: {hostname: ext-1}, " + conflict + "}",
				"{external: true, type: HIL, general: {hostname: ext-2}, hardware: {os_type: linux, sound: {}}}",
			},
		},
		"two conflicts": {
			nodes: []string{
				"{type: VirtualMachine, general: {hostname: host-1}, " + conflict + "}",
				"{external: true, type: HIL, general: {hostname: ext-1}, " + conflict + "}",
				"{external: null, type: VirtualMachine, general: {hostname: host-2}, " + conflict + "}",
			},
			want: []string{"node host-1", "node host-2"},
		},
		"template text and a conflict": {
			nodes: []string{
				"{type: VirtualMachine, general: {hostname: host-1}, hardware: {os_type: linux, " +
					"memory: '{{ .Memory }}', drives: [{image: u.qc2}], sound: none}, advanced: {sound: hda}}",
			},
			want: []string{"node host-1"},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := types.ValidateConfigSpec(v1Config(t, "Topology", "nodes: ["+strings.Join(tc.nodes, ", ")+"]"))

			if len(tc.want) == 0 {
				if err != nil {
					t.Errorf("ValidateConfigSpec(%s) error = %v, want nil", tc.nodes, err)
				}

				return
			}

			if !errors.Is(err, types.ErrValidationFailed) || !errors.Is(err, v1.ErrSoundConflict) {
				t.Fatalf("ValidateConfigSpec(%s) error = %v, want ErrValidationFailed wrapping %v",
					tc.nodes, err, v1.ErrSoundConflict)
			}

			if got := regexp.MustCompile(`node \S+-\d`).FindAllString(err.Error(), -1); !slices.Equal(got, tc.want) ||
				strings.Contains(err.Error(), "\n") {
				t.Errorf("ValidateConfigSpec(%s) error = %q, want one line that names %v", tc.nodes, err, tc.want)
			}
		})
	}
}

// A node whose vga and whose sound both differ from its advanced settings gets both errors.
func TestV1TopologyHardwareAndSoundConflict(t *testing.T) {
	yml := "nodes:\n- {type: VirtualMachine, general: {hostname: host-1}, advanced: {vga: qxl, sound: ac97}, " +
		"hardware: {os_type: linux, vga: virtio, sound: hda, drives: [{image: u.qc2}]}}"

	err := types.ValidateConfigSpec(v1Config(t, "Topology", yml))

	for _, want := range []error{types.ErrValidationFailed, v1.ErrHardwareConflict, v1.ErrSoundConflict} {
		if !errors.Is(err, want) {
			t.Errorf("ValidateConfigSpec() error = %v, want %v", err, want)
		}
	}
}
