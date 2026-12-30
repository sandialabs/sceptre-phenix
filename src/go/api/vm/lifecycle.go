package vm

import "sync"

// LifecycleHook is told about a change to a VM's power or launch, such as a restart, a redeploy or a restore, with
// the action, the experiment and the VM. It runs on the caller's goroutine, so it must return at once.
type LifecycleHook func(action, exp, vm string)

//nolint:gochecknoglobals // process-wide hook registry, as experiment.RegisterHook
var (
	lifecycleMu    sync.Mutex
	lifecycleHooks []LifecycleHook
)

// RegisterLifecycleHook adds hook to the hooks that Restart, Shutdown, ResetDiskState, Resume, Redeploy, Kill and
// Restore call once they end, whether they worked or not, and that CommitToDisk calls once it ends when it stopped
// the VM. Only the hooks of the process that runs the change hear
// of it: a change by the phenix command line does not reach phenix ui.
func RegisterLifecycleHook(hook LifecycleHook) {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()

	lifecycleHooks = append(lifecycleHooks, hook)
}

// lifecycleChanged calls each LifecycleHook for the action on the VM.
func lifecycleChanged(action, exp, vm string) {
	lifecycleMu.Lock()
	hooks := lifecycleHooks
	lifecycleMu.Unlock()

	for _, hook := range hooks {
		hook(action, exp, vm)
	}
}
