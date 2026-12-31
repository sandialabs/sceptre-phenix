package vm_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	expcapture "phenix/api/capture"
	"phenix/api/vm"
	"phenix/util/mm"
)

// remoteMM is fakeMM on a cluster whose head node runs no VM, so the record keeps a completed capture whatever the
// head node's files directory holds.
type remoteMM struct {
	*fakeMM
}

func (remoteMM) IsHeadnode(string) bool { return false }

// recordedKind is a completed capture of the record: its VM, interface, kind and VLAN.
type recordedKind struct {
	VM          string
	Interface   int
	Kind, VLAN  string
	HasFile     bool
	HasStartEnd bool
}

// The record has each capture that a VM, VLAN or subnet start began, with its kind and VLAN, completed once phenix
// stops it.
func TestCapturesAreRecorded(t *testing.T) {
	opts := vm.CaptureOptions{}

	tests := map[string]struct {
		start, stop func(ctx context.Context) error
		want        []recordedKind
	}{
		"vm": {
			start: func(ctx context.Context) error {
				b := runningVM("b", "EXP_4 (104)")

				return vm.StartCaptureForVM(ctx, &b, testExp, "b", 0, "out", opts)
			},
			stop: func(ctx context.Context) error { return vm.StopCaptures(ctx, testExp, "b") },
			want: []recordedKind{{"b", 0, expcapture.KindVM, "EXP_4", true, true}},
		},
		"vlan": {
			start: func(ctx context.Context) error {
				_, err := vm.CaptureVLAN(ctx, testExp, "EXP_4", nil, opts)

				return err
			},
			stop: func(ctx context.Context) error {
				_, err := vm.StopCaptureVLAN(ctx, testExp, "EXP_4", nil)

				return err
			},
			// d has no capture that minimega lists, so the stop leaves it running
			want: []recordedKind{{"b", 0, expcapture.KindVLAN, "EXP_4", true, true}},
		},
		"subnet": {
			start: func(ctx context.Context) error {
				_, err := vm.CaptureSubnet(ctx, testExp, "10.0.1.0/24", nil, opts)

				return err
			},
			stop: func(ctx context.Context) error {
				_, err := vm.StopCaptureSubnet(ctx, testExp, "10.0.1.0/24", nil)

				return err
			},
			want: []recordedKind{{"b", 0, expcapture.KindSubnet, "EXP_4", true, true}},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			expcapture.Forget(testExp)
			t.Cleanup(func() { expcapture.Forget(testExp) })

			fake := useSubnetVMs(t, false, &fakeMM{captures: []mm.Capture{{VM: "b", Interface: 0, Filepath: "x"}}})
			mm.DefaultMM = remoteMM{fake} //nolint:reassign // useMM restores the default

			if err := tt.start(t.Context()); err != nil {
				t.Fatalf("start error = %v", err)
			}

			if err := tt.stop(t.Context()); err != nil {
				t.Fatalf("stop error = %v", err)
			}

			_, completed := expcapture.VMCaptures(testExp, nil, time.Now(), errors.New("not listed"))

			got := make([]recordedKind, 0, len(completed))
			for _, c := range completed {
				got = append(got, recordedKind{
					c.VM, c.Interface, c.Kind, c.VLAN, c.File != "", !c.Start.IsZero() && !c.Stop.IsZero(),
				})
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("VMCaptures() completed mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
