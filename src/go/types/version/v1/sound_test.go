package v1

import (
	"errors"
	"testing"
)

// soundNode returns a VM of the type with the hardware and advanced sound settings.
func soundNode(vmType, hardware, advanced string) *Node {
	return &Node{
		GeneralF:  &General{HostnameF: "test-node", VMTypeF: vmType},
		HardwareF: &Hardware{SoundF: hardware},
		AdvancedF: map[string]string{"sound": advanced},
	}
}

func TestVMSound(t *testing.T) {
	t.Parallel()

	const kvm = "kvm"

	noHardware := &Node{GeneralF: &General{HostnameF: "test-node", VMTypeF: kvm}}

	tests := map[string]struct {
		experiment string
		topology   *TopologySpec
		node       *Node
		want       string
	}{
		"nothing asks":              {"", &TopologySpec{}, soundNode(kvm, "", ""), ""},
		"container VM":              {SoundOn, &TopologySpec{SoundF: SoundHDA}, soundNode("container", SoundHDA, SoundHDA), ""},
		"experiment off":            {SoundOff, &TopologySpec{SoundF: SoundHDA}, soundNode(kvm, SoundHDA, ""), ""},
		"experiment off, advanced":  {SoundOff, &TopologySpec{}, soundNode(kvm, "", SoundAC97), ""},
		"advanced over on":          {SoundOn, &TopologySpec{SoundF: SoundHDA}, soundNode(kvm, "", SoundAC97), SoundAC97},
		"advanced as it is":         {"", &TopologySpec{}, soundNode(kvm, "", " HDA"), " HDA"},
		"advanced none":             {"", &TopologySpec{SoundF: SoundHDA}, soundNode(kvm, "", SoundNone), ""},
		"advanced none over on":     {SoundOn, &TopologySpec{SoundF: SoundHDA}, soundNode(kvm, "", SoundNone), ""},
		"advanced, hardware none":   {SoundOn, &TopologySpec{SoundF: SoundHDA}, soundNode(kvm, SoundNone, SoundNone), ""},
		"hardware hda":              {"", &TopologySpec{SoundF: SoundAC97}, soundNode(kvm, SoundHDA, ""), SoundHDA},
		"hardware ac97 over on":     {SoundOn, &TopologySpec{SoundF: SoundHDA}, soundNode(kvm, SoundAC97, ""), SoundAC97},
		"hardware none over on":     {SoundOn, &TopologySpec{SoundF: SoundHDA}, soundNode(kvm, SoundNone, ""), ""},
		"topology hda":              {"", &TopologySpec{SoundF: SoundHDA}, soundNode(kvm, "", ""), SoundHDA},
		"topology none":             {"", &TopologySpec{SoundF: SoundNone}, soundNode(kvm, "", ""), ""},
		"on, topology ac97":         {SoundOn, &TopologySpec{SoundF: SoundAC97}, soundNode(kvm, "", ""), SoundAC97},
		"on, topology none":         {SoundOn, &TopologySpec{SoundF: SoundNone}, soundNode(kvm, "", ""), SoundHDA},
		"on, topology empty":        {SoundOn, &TopologySpec{}, soundNode(kvm, "", ""), SoundHDA},
		"on, no topology":           {SoundOn, nil, soundNode(kvm, "", ""), SoundHDA},
		"no topology":               {"", nil, soundNode(kvm, "", ""), ""},
		"no hardware, topology hda": {"", &TopologySpec{SoundF: SoundHDA}, noHardware, SoundHDA},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			spec := ExperimentSpec{TopologyF: tc.topology, SoundF: tc.experiment}

			if got := spec.VMSound(tc.node); got != tc.want {
				t.Errorf("VMSound() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateSound(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		hardware string
		advanced string
		want     error
	}{
		"both empty":       {"", "", nil},
		"hardware only":    {SoundHDA, "", nil},
		"advanced only":    {"", SoundAC97, nil},
		"equal":            {SoundHDA, SoundHDA, nil},
		"different":        {SoundHDA, SoundAC97, ErrSoundConflict},
		"none against hda": {SoundNone, SoundHDA, ErrSoundConflict},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if err := ValidateSound(tc.hardware, tc.advanced); !errors.Is(err, tc.want) {
				t.Errorf("ValidateSound(%q, %q) = %v, want %v", tc.hardware, tc.advanced, err, tc.want)
			}
		})
	}
}
