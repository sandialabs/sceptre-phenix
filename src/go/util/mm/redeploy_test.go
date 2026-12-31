package mm

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/util/mm/mmtest"
)

func TestRedeployVMKeepsItsType(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	for name, tc := range map[string]struct {
		vmType, want string
	}{
		"container": {vmType: "container", want: "vm launch container a"},
		"kvm":       {vmType: "kvm", want: "vm launch kvm a"},
		"unknown":   {vmType: "", want: "vm launch kvm a"},
	} {
		t.Run(name, func(t *testing.T) {
			received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == vmInfoCmd {
					return []*minicli.Response{mmtest.Tabular("head", []string{"name", "type", "disks"}, []string{"a", tc.vmType, ""})}
				}

				return nil
			})

			if err := (Minimega{}).RedeployVM(NS("exp"), VMName("a")); err != nil {
				t.Fatalf("RedeployVM(a) error = %v", err)
			}

			var launches []string

			for _, base := range mmtest.Bases(received()) {
				if strings.HasPrefix(base, "vm launch ") {
					launches = append(launches, base)
				}
			}

			if diff := cmp.Diff([]string{tc.want}, launches); diff != "" {
				t.Errorf("RedeployVM(a) launches mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// redeployInjects is a RedeployVM of VM a, deployed with a disk snapshot, with
// new VCPUs, memory and disk and files to inject into the disk.
func redeployInjects() []Option {
	return []Option{
		NS("exp"), VMName("a"), CPU(2), Mem(1024), Disk("/phenix/images/new.qcow2"),
		Injects("/src/a:/dst/a", "/src/b:/dst/b"), InjectPartition(2),
	}
}

// redeployInjectsSent is what redeployInjects sends, in order.
//
//nolint:gochecknoglobals // a constant list
var redeployInjectsSent = []mmtest.Command{
	{Namespace: "exp", Base: vmInfoCmd},
	{Namespace: "exp", Base: "vm config clone a"},
	{Namespace: "exp", Base: "clear vm config state"},
	{Namespace: "exp", Base: "vm kill a"},
	{Namespace: "exp", Base: "vm flush a"},
	{Namespace: "exp", Base: "vm config vcpus 2"},
	{Namespace: "exp", Base: "vm config mem 1024"},
	{Namespace: "", Base: "mesh send all file delete exp_a_snapshot"},
	{Namespace: "", Base: "file delete exp_a_snapshot"},
	{Namespace: "exp", Base: "disk snapshot /phenix/images/new.qcow2 exp_a_snapshot"},
	{Namespace: "", Base: "disk inject exp_a_snapshot:2 files /src/a:/dst/a /src/b:/dst/b"},
	{Namespace: "exp", Base: "vm config disk /phenix/images/exp_a_snapshot,writeback"},
	{Namespace: "exp", Base: "vm launch kvm a"},
	{Namespace: "exp", Base: vmLaunchCmd},
	{Namespace: "exp", Base: "vm start a"},
}

// snapshotVM answers `vm info` with VM a, deployed with disks.
func snapshotVM(disks string) mmtest.Handler {
	return func(cmd mmtest.Command) []*minicli.Response {
		if cmd.Base == vmInfoCmd {
			return []*minicli.Response{mmtest.Tabular("head", []string{"name", "type", "disks"}, []string{"a", "kvm", disks})}
		}

		return nil
	}
}

func TestRedeployVM(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	for name, tc := range map[string]struct {
		disks string
		opts  []Option
		want  []mmtest.Command
	}{
		"injects files into a new snapshot of the new disk": {
			disks: "/phenix/images/exp_a_snapshot,writeback",
			opts:  redeployInjects(),
			want:  redeployInjectsSent,
		},
		"takes the new disk's cache mode": {
			disks: "/phenix/images/exp_a_snapshot,writeback",
			opts:  []Option{NS("exp"), VMName("a"), Disk("/phenix/images/new.qcow2,none"), Injects("/x:/y")},
			want: []mmtest.Command{
				{Namespace: "exp", Base: vmInfoCmd},
				{Namespace: "exp", Base: "vm config clone a"},
				{Namespace: "exp", Base: "clear vm config state"},
				{Namespace: "exp", Base: "vm kill a"},
				{Namespace: "exp", Base: "vm flush a"},
				{Namespace: "", Base: "mesh send all file delete exp_a_snapshot"},
				{Namespace: "", Base: "file delete exp_a_snapshot"},
				{Namespace: "exp", Base: "disk snapshot /phenix/images/new.qcow2 exp_a_snapshot"},
				{Namespace: "", Base: "disk inject exp_a_snapshot:1 files /x:/y"},
				{Namespace: "exp", Base: "vm config disk /phenix/images/exp_a_snapshot,none"},
				{Namespace: "exp", Base: "vm launch kvm a"},
				{Namespace: "exp", Base: vmLaunchCmd},
				{Namespace: "exp", Base: "vm start a"},
			},
		},
		"keeps the interface and the other disks of a snapshot VM": {
			disks: "/phenix/images/exp_a_snapshot,virtio,writeback /phenix/images/data.qcow2,ide",
			opts:  []Option{NS("exp"), VMName("a"), Disk("/phenix/images/new.qcow2,none"), Injects("/x:/y")},
			want: []mmtest.Command{
				{Namespace: "exp", Base: vmInfoCmd},
				{Namespace: "exp", Base: "vm config clone a"},
				{Namespace: "exp", Base: "clear vm config state"},
				{Namespace: "exp", Base: "vm kill a"},
				{Namespace: "exp", Base: "vm flush a"},
				{Namespace: "", Base: "mesh send all file delete exp_a_snapshot"},
				{Namespace: "", Base: "file delete exp_a_snapshot"},
				{Namespace: "exp", Base: "disk snapshot /phenix/images/new.qcow2 exp_a_snapshot"},
				{Namespace: "", Base: "disk inject exp_a_snapshot:1 files /x:/y"},
				{Namespace: "exp", Base: "vm config disk /phenix/images/exp_a_snapshot,virtio,none /phenix/images/data.qcow2,ide"},
				{Namespace: "exp", Base: "vm launch kvm a"},
				{Namespace: "exp", Base: vmLaunchCmd},
				{Namespace: "exp", Base: "vm start a"},
			},
		},
		"replaces only the first of several disks": {
			disks: "/phenix/images/a.qcow2,virtio /phenix/images/data.qcow2,ide,none",
			opts:  []Option{NS("exp"), VMName("a"), Disk("/phenix/images/new.qcow2")},
			want: []mmtest.Command{
				{Namespace: "exp", Base: vmInfoCmd},
				{Namespace: "exp", Base: "vm config clone a"},
				{Namespace: "exp", Base: "clear vm config state"},
				{Namespace: "exp", Base: "vm kill a"},
				{Namespace: "exp", Base: "vm flush a"},
				{Namespace: "exp", Base: "vm config disk /phenix/images/new.qcow2,virtio /phenix/images/data.qcow2,ide,none"},
				{Namespace: "exp", Base: "vm launch kvm a"},
				{Namespace: "exp", Base: vmLaunchCmd},
				{Namespace: "exp", Base: "vm start a"},
			},
		},
		"sends no VCPUs or memory for zero": {
			disks: "/phenix/images/a.qcow2",
			opts:  []Option{NS("exp"), VMName("a"), CPU(0), Mem(0), Disk("/phenix/images/new.qcow2")},
			want: []mmtest.Command{
				{Namespace: "exp", Base: vmInfoCmd},
				{Namespace: "exp", Base: "vm config clone a"},
				{Namespace: "exp", Base: "clear vm config state"},
				{Namespace: "exp", Base: "vm kill a"},
				{Namespace: "exp", Base: "vm flush a"},
				{Namespace: "exp", Base: "vm config disk /phenix/images/new.qcow2"},
				{Namespace: "exp", Base: "vm launch kvm a"},
				{Namespace: "exp", Base: vmLaunchCmd},
				{Namespace: "exp", Base: "vm start a"},
			},
		},
		"uses the new disk as is for a VM without a snapshot": {
			disks: "/phenix/images/a.qcow2",
			opts:  []Option{NS("exp"), VMName("a"), Disk("/phenix/images/new.qcow2"), Injects("/x:/y")},
			want: []mmtest.Command{
				{Namespace: "exp", Base: vmInfoCmd},
				{Namespace: "exp", Base: "vm config clone a"},
				{Namespace: "exp", Base: "clear vm config state"},
				{Namespace: "exp", Base: "vm kill a"},
				{Namespace: "exp", Base: "vm flush a"},
				{Namespace: "exp", Base: "vm config disk /phenix/images/new.qcow2"},
				{Namespace: "exp", Base: "vm launch kvm a"},
				{Namespace: "exp", Base: vmLaunchCmd},
				{Namespace: "exp", Base: "vm start a"},
			},
		},
		"keeps the interface and cache mode without injects": {
			disks: "/phenix/images/a.qcow2,virtio,writeback",
			opts:  []Option{NS("exp"), VMName("a"), Disk("/phenix/images/new.qcow2")},
			want: []mmtest.Command{
				{Namespace: "exp", Base: vmInfoCmd},
				{Namespace: "exp", Base: "vm config clone a"},
				{Namespace: "exp", Base: "clear vm config state"},
				{Namespace: "exp", Base: "vm kill a"},
				{Namespace: "exp", Base: "vm flush a"},
				{Namespace: "exp", Base: "vm config disk /phenix/images/new.qcow2,virtio,writeback"},
				{Namespace: "exp", Base: "vm launch kvm a"},
				{Namespace: "exp", Base: vmLaunchCmd},
				{Namespace: "exp", Base: "vm start a"},
			},
		},
		"uses the new disk as is without injects": {
			disks: "/phenix/images/exp_a_snapshot",
			opts:  []Option{NS("exp"), VMName("a"), Disk("/phenix/images/new.qcow2")},
			want: []mmtest.Command{
				{Namespace: "exp", Base: vmInfoCmd},
				{Namespace: "exp", Base: "vm config clone a"},
				{Namespace: "exp", Base: "clear vm config state"},
				{Namespace: "exp", Base: "vm kill a"},
				{Namespace: "exp", Base: "vm flush a"},
				{Namespace: "exp", Base: "vm config disk /phenix/images/new.qcow2"},
				{Namespace: "exp", Base: "vm launch kvm a"},
				{Namespace: "exp", Base: vmLaunchCmd},
				{Namespace: "exp", Base: "vm start a"},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			received := useFakeMinimega(t, snapshotVM(tc.disks))

			if err := (Minimega{}).RedeployVM(tc.opts...); err != nil {
				t.Fatalf("RedeployVM(a) error = %v", err)
			}

			if diff := cmp.Diff(tc.want, received(), ignoreRaw); diff != "" {
				t.Errorf("RedeployVM(a) sent commands mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// minimega injects files into a firecracker VM's own disk copy at launch.
func TestRedeployVMFirecracker(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	const disk = "/phenix/images/new.img"

	for name, tc := range map[string]struct {
		snapshot string // the VM's snapshot column, if not true
		opts     []Option
		want     []string
	}{
		"injects and deletes files": {
			opts: []Option{Disk(disk), Injects(`"/x":"/y"`), Deletions("/etc/motd", "/a b"), InjectPartition(2)},
			want: []string{
				"vm config disk " + disk,
				"clear vm config firecracker-inject",
				`vm config firecracker-inject 2 "/x":"/y"`,
				`vm config firecracker-inject delete 2 "/etc/motd" "/a b"`,
			},
		},
		"injects nothing into partition 0": {
			opts: []Option{Disk(disk), Injects(`"/x":"/y"`), Deletions("/etc/motd"), InjectPartition(0)},
			want: []string{"vm config disk " + disk, "clear vm config firecracker-inject"},
		},
		"injects nothing into a read-only disk": {
			opts: []Option{Disk(disk + ",ro"), Injects(`"/x":"/y"`), Deletions("/etc/motd")},
			want: []string{"vm config disk " + disk + ",ro", "clear vm config firecracker-inject"},
		},
		"injects nothing without a snapshot": {
			snapshot: "false",
			opts:     []Option{Disk(disk), Injects(`"/x":"/y"`), Deletions("/etc/motd")},
			want:     []string{"vm config disk " + disk, "clear vm config firecracker-inject"},
		},
		"drops the injects of the old disk": {
			opts: []Option{Disk(disk)},
			want: []string{"vm config disk " + disk, "clear vm config firecracker-inject"},
		},
		"keeps the disk and its injects": {},
		"takes a qcow2 disk with a snapshot": {
			opts: []Option{Disk("new.qc2")},
			want: []string{"vm config disk new.qc2", "clear vm config firecracker-inject"},
		},
		"takes a read-only qcow2 disk without a snapshot": {
			snapshot: "false",
			opts:     []Option{Disk("new.qc2,ro")},
			want:     []string{"vm config disk new.qc2,ro", "clear vm config firecracker-inject"},
		},
		"takes 32 vCPUs": {opts: []Option{CPU(32)}, want: []string{"vm config vcpus 32"}},
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := tc.snapshot
			if snapshot == "" {
				snapshot = "true"
			}

			received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == vmInfoCmd {
					return []*minicli.Response{mmtest.Tabular("head", []string{"name", "type", "disks", "snapshot"},
						[]string{"a", "firecracker", "/phenix/images/old.img", snapshot})}
				}

				return nil
			})

			if err := (Minimega{}).RedeployVM(append([]Option{NS("exp"), VMName("a")}, tc.opts...)...); err != nil {
				t.Fatalf("RedeployVM(a) error = %v", err)
			}

			want := []string{
				vmInfoCmd, "vm config clone a", "clear vm config firecracker-restore", "vm kill a", "vm flush a",
			}
			want = append(want, tc.want...)
			want = append(want, "vm launch firecracker a", vmLaunchCmd, "vm start a")

			if diff := cmp.Diff(want, mmtest.Bases(received())); diff != "" {
				t.Errorf("RedeployVM(a) sent commands mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A redeploy stops at the first command minimega reports an error for, and
// reports that error.
func TestRedeployVMStopsAtTheFirstError(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	for i, failing := range redeployInjectsSent[1:] {
		t.Run(failing.Base, func(t *testing.T) {
			snapshot := snapshotVM("/phenix/images/exp_a_snapshot,writeback")

			received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == failing.Base {
					return []*minicli.Response{mmtest.Error("head", "boom")}
				}

				return snapshot(cmd)
			})

			err := (Minimega{}).RedeployVM(redeployInjects()...)
			if err == nil || !strings.Contains(err.Error(), "boom") {
				t.Errorf("RedeployVM(a) with %q failing: error = %v, want minimega's boom", failing.Base, err)
			}

			if diff := cmp.Diff(redeployInjectsSent[:i+2], received(), ignoreRaw); diff != "" {
				t.Errorf("RedeployVM(a) with %q failing sent commands mismatch (-want +got):\n%s", failing.Base, diff)
			}
		})
	}
}

// A redeploy changes nothing for a VM minimega does not know, whose type
// minimega would not read back as one argument, with a disk that is malformed
// or that minimega would refuse for the VM's type, or with too many vCPUs for a
// firecracker VM.
func TestRedeployVMChangesNothing(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	for name, tc := range map[string]struct {
		answer []*minicli.Response
		disk   string
		cpu    int
		wantIs error
	}{
		"a missing VM": {answer: nil},
		"an unsafe type": {
			answer: []*minicli.Response{mmtest.Tabular("head", []string{"name", "type"}, []string{"a", "kvm #"})},
			wantIs: ErrUnsafeArg,
		},
		"a malformed new disk": {
			answer: []*minicli.Response{mmtest.Tabular("head", []string{"name", "type", "disks"}, []string{"a", "kvm", "a.qcow2"})},
			disk:   "new.qcow2,bogus",
			wantIs: ErrMalformedDiskSpec,
		},
		"a read-only new disk of a kvm VM": {
			answer: []*minicli.Response{mmtest.Tabular("head", []string{"name", "type", "disks"}, []string{"a", "kvm", "a.qcow2"})},
			disk:   "new.qcow2,ro",
			wantIs: ErrReadOnlyDiskSpec,
		},
		"a read-only new disk of a VM of no known type": {
			answer: []*minicli.Response{mmtest.Tabular("head", []string{"name", "type", "disks"}, []string{"a", "", "a.qcow2"})},
			disk:   "new.qcow2,virtio,none,ro",
			wantIs: ErrMalformedDiskSpec,
		},
		"a malformed current disk": {
			answer: []*minicli.Response{mmtest.Tabular("head", []string{"name", "type", "disks"}, []string{"a", "kvm", "a.qcow2,,"})},
			disk:   "new.qcow2",
			wantIs: ErrMalformedDiskSpec,
		},
		"a writable qcow2 disk of a firecracker VM without a snapshot": {
			answer: []*minicli.Response{mmtest.Tabular("head", []string{"name", "type", "disks", "snapshot"},
				[]string{"a", "firecracker", "a.raw", "false"})},
			disk:   "new.qc2,writeback",
			wantIs: ErrFirecrackerLimit,
		},
		"33 vCPUs of a firecracker VM": {
			answer: []*minicli.Response{mmtest.Tabular("head", []string{"name", "type"}, []string{"a", "firecracker"})},
			cpu:    33,
			wantIs: ErrFirecrackerLimit,
		},
	} {
		t.Run(name, func(t *testing.T) {
			received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == vmInfoCmd {
					return tc.answer
				}

				return nil
			})

			err := RedeployVM(NS("exp"), VMName("a"), Disk(tc.disk), CPU(tc.cpu))

			switch {
			case err == nil:
				t.Error("RedeployVM(a) error = nil, want an error")
			case tc.wantIs != nil && !errors.Is(err, tc.wantIs):
				t.Errorf("RedeployVM(a) error = %v, want %v", err, tc.wantIs)
			}

			if diff := cmp.Diff([]string{vmInfoCmd}, mmtest.Bases(received())); diff != "" {
				t.Errorf("RedeployVM(a) sent commands mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
