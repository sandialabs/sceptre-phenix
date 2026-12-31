package experiment

import (
	"context"
	"errors"
	"fmt"

	ifaces "phenix/types/interfaces"
	"phenix/util/mm"
)

var errNoSoundOption = errors.New(
	"minimega has no vm config sound option, so the VMs start without a sound device; update minimega",
)

// soundlessSpec is an experiment spec that gives no VM a sound device.
type soundlessSpec struct{ ifaces.ExperimentSpec }

func (soundlessSpec) VMSound(ifaces.NodeSpec) string { return "" }

// soundWarning returns why the VMs of spec start without the sound device they ask for, or nil when none asks for one
// or minimega has `vm config sound`.
func soundWarning(ctx context.Context, spec ifaces.ExperimentSpec) error {
	asks := false

	for _, node := range spec.Topology().LaunchableNodes() {
		if spec.VMSound(node) != "" {
			asks = true

			break
		}
	}

	if !asks {
		return nil
	}

	switch supported, err := mm.VMSoundSupported(mm.Context(ctx)); {
	case err != nil:
		return fmt.Errorf(
			"the VMs start without a sound device: %w",
			err,
		)
	case !supported:
		return errNoSoundOption
	}

	return nil
}
