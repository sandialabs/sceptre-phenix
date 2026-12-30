package v1

import (
	"errors"
	"fmt"

	ifaces "phenix/types/interfaces"
)

// The sound devices of a topology and of a node, and the sound choices of an experiment.
const (
	SoundHDA  = "hda"
	SoundAC97 = "ac97"
	SoundNone = "none"

	SoundOn  = "on"
	SoundOff = "off"
)

// ErrSoundConflict is the validation error of a node whose hardware sound differs from the sound of its advanced
// settings.
var ErrSoundConflict = errors.New("sound setting conflicts with the advanced settings")

// ValidateSound returns an error that wraps ErrSoundConflict when both settings have a value and the values differ.
func ValidateSound(hardware, advanced string) error {
	if hardware == "" || advanced == "" || hardware == advanced {
		return nil
	}

	return fmt.Errorf(
		"%w: hardware sound is %q, but the advanced settings set sound %q; remove one of them",
		ErrSoundConflict, hardware, advanced,
	)
}

// VMSound returns the value that `vm config sound` gets for the node, or "" for no line. The first rule that applies
// decides:
//  1. No line for a VM that is not a KVM VM, nor for any VM when the experiment sets off.
//  2. The advanced sound of the node, as it is, and no line for none.
//  3. The hardware sound of the node: hda or ac97, and no line for none.
//  4. The sound of the topology: hda or ac97.
//  5. hda when the experiment sets on.
func (e ExperimentSpec) VMSound(node ifaces.NodeSpec) string {
	if node.General().VMType() != "kvm" || e.SoundF == SoundOff {
		return ""
	}

	if advanced := node.Advanced()["sound"]; advanced != "" {
		if advanced == SoundNone {
			return ""
		}

		return advanced
	}

	switch sound := node.Hardware().Sound(); sound {
	case SoundHDA, SoundAC97:
		return sound
	case SoundNone:
		return ""
	}

	if e.TopologyF != nil && (e.TopologyF.SoundF == SoundHDA || e.TopologyF.SoundF == SoundAC97) {
		return e.TopologyF.SoundF
	}

	if e.SoundF == SoundOn {
		return SoundHDA
	}

	return ""
}
