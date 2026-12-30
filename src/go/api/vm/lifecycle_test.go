package vm_test

import (
	"context"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/api/vm"
	"phenix/util/mm/mmtest"
)

// lifecycleCall is one call of a vm.LifecycleHook.
type lifecycleCall struct {
	Action, Exp, VM string
}

//nolint:gochecknoglobals // vm.RegisterLifecycleHook cannot remove a hook, so the tests share one
var (
	lifecycleOnce  sync.Once
	lifecycleMu    sync.Mutex
	lifecycleCalls []lifecycleCall
)

// heardLifecycle registers, once for the package's tests, a hook that records each call, and returns a function that
// gives the calls since heardLifecycle.
func heardLifecycle(t *testing.T) func() []lifecycleCall {
	t.Helper()

	lifecycleOnce.Do(func() {
		vm.RegisterLifecycleHook(func(action, exp, name string) {
			lifecycleMu.Lock()
			defer lifecycleMu.Unlock()

			lifecycleCalls = append(lifecycleCalls, lifecycleCall{Action: action, Exp: exp, VM: name})
		})
	})

	lifecycleMu.Lock()
	before := len(lifecycleCalls)
	lifecycleMu.Unlock()

	return func() []lifecycleCall {
		lifecycleMu.Lock()
		defer lifecycleMu.Unlock()

		return append([]lifecycleCall(nil), lifecycleCalls[before:]...)
	}
}

// A VM change that can take a VM's miniccc client away, or bring it back, tells the lifecycle hooks once it ends,
// also when minimega fails it; a pause does not.
//
//nolint:paralleltest // replaces minimega and shares the lifecycle hook
func TestVMChangesTellLifecycleHooks(t *testing.T) {
	tests := map[string]struct {
		change func(ctx context.Context, exp, name string) error
		failOn string
		want   []lifecycleCall
	}{
		"restart":    {change: vm.Restart, want: []lifecycleCall{{"restart", testExp, "vm1"}}},
		"shutdown":   {change: vm.Shutdown, want: []lifecycleCall{{"shutdown", testExp, "vm1"}}},
		"reset disk": {change: vm.ResetDiskState, want: []lifecycleCall{{"reset-disk", testExp, "vm1"}}},
		"redeploy": {
			change: func(ctx context.Context, exp, name string) error { return vm.Redeploy(ctx, exp, name) },
			want:   []lifecycleCall{{"redeploy", testExp, "vm1"}},
		},
		"restore": {
			change: func(ctx context.Context, exp, name string) error { return vm.Restore(ctx, exp, name, "snap1") },
			want:   []lifecycleCall{{"restore", testExp, "vm1"}},
		},
		"kill":          {change: vm.Kill, want: []lifecycleCall{{"kill", testExp, "vm1"}}},
		"resume":        {change: vm.Resume, want: []lifecycleCall{{"resume", testExp, "vm1"}}},
		"failed resume": {change: vm.Resume, failOn: "vm start", want: []lifecycleCall{{"resume", testExp, "vm1"}}},
		"pause":         {change: vm.Pause},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			useMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == "vm info summary" {
					return stateRow("QUIT")
				}

				return failOn(tc.failOn)(cmd)
			})

			heard := heardLifecycle(t)

			_ = tc.change(t.Context(), testExp, "vm1")

			if diff := cmp.Diff(tc.want, heard()); diff != "" {
				t.Errorf("%s of %s/vm1 lifecycle hook calls mismatch (-want +got):\n%s", name, testExp, diff)
			}
		})
	}
}
