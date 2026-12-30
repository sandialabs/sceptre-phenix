package mm

import (
	"fmt"
	"strings"
	"sync"

	"phenix/util/mm/mmcli"
)

// SoundSupport says whether minimega can give a VM a sound device.
type SoundSupport string

const (
	// SoundSupportUnknown means that minimega gave no answer.
	SoundSupportUnknown SoundSupport = ""
	SoundSupportYes     SoundSupport = "yes"
	// SoundSupportNo means that minimega has no `vm config sound`.
	SoundSupportNo SoundSupport = "no"
)

// vmSound keeps the answer of VMSoundSupported until phenix dials minimega
// again (see mmcli.Redials), as minimega may then be another build.
var vmSound struct { //nolint:gochecknoglobals // process-wide cache
	mu        sync.Mutex
	known     bool
	supported bool
	redials   uint64 // mmcli.Redials before the answer was asked for
}

// VMSoundSupported reports whether minimega has the command `vm config sound`,
// from its answer to the read form of it. It keeps an answer until phenix dials
// minimega again, and keeps no failure.
func (Minimega) VMSoundSupported(opts ...Option) (bool, error) {
	o := NewOptions(opts...)
	redials := mmcli.Redials()

	vmSound.mu.Lock()
	known, supported := vmSound.known && vmSound.redials == redials, vmSound.supported
	vmSound.mu.Unlock()

	if known {
		return supported, nil
	}

	cmd := mmcli.NewCommand()
	cmd.Command = "vm config sound"

	_, err := mmcli.SingleResponse(mmcli.RunReadOnly(o.ctx, mmcli.HeadRead, cmd))
	if err == nil {
		// an empty answer is a yes, unless the command gave up
		err = ended(o.ctx)
	}

	switch {
	case err == nil:
		supported = true
	case strings.Contains(err.Error(), "invalid command"):
		supported = false
	default:
		return false, fmt.Errorf("asking minimega for vm config sound: %w", err)
	}

	vmSound.mu.Lock()
	vmSound.known, vmSound.supported, vmSound.redials = true, supported, redials
	vmSound.mu.Unlock()

	return supported, nil
}

// forgetVMSound drops the answer VMSoundSupported keeps.
func forgetVMSound() {
	vmSound.mu.Lock()
	vmSound.known = false
	vmSound.mu.Unlock()
}
