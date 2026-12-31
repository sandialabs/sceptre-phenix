package v1

import (
	"errors"
	"fmt"

	ifaces "phenix/types/interfaces"
)

// Sound values of a topology or a node (the device) and of an experiment (on or off).
const (
	SoundHDA  = "hda"
	SoundAC97 = "ac97"
	SoundNone = "none"

	SoundOn  = "on"
	SoundOff = "off"
)

// ErrSoundConflict means that a node's hardware sound and the sound of its advanced settings differ.
var ErrSoundConflict = errors.New("hardware sound conflicts with the advanced settings")

// ValidateSound returns an error that wraps ErrSoundConflict when both settings are set and differ.
func ValidateSound(hardware, advanced string) error {
	if hardware == "" || advanced == "" || hardware == advanced {
		return nil
	}

	return fmt.Errorf(
		"%w: hardware sound is %q, advanced sound is %q; remove one of them",
		ErrSoundConflict, hardware, advanced,
	)
}

// VMSound returns the value for `vm config sound` of the node, or "" for no line. Only a KVM VM gets sound, and none
// does when the experiment sets off. Otherwise the first of these that is set wins: the node's advanced sound (as
// written), its hardware sound, the topology's sound, then hda when the experiment sets on. none on the node means no
// line, but none on the topology does not stop an experiment's on.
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
