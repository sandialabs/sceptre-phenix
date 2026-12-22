package vm_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/api/vm"
	"phenix/util/file"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
)

// CheckTarget finds the VM, when named, in the experiment's topology and, when asked,
// checks that the experiment runs.
//
//nolint:paralleltest // replaces the store
func TestCheckTarget(t *testing.T) {
	tests := []struct {
		name    string
		started string
		exp, vm string
		running bool
		wantErr error
	}{
		{name: "a VM of a running experiment", started: startTime, exp: testExp, vm: "vm1", running: true},
		{name: "a VM of a stopped experiment that need not run", exp: testExp, vm: "vm1"},
		{
			name: "a stopped experiment that must run", exp: testExp, vm: "vm1", running: true,
			wantErr: vm.ErrExperimentNotRunning,
		},
		{name: "a VM the topology does not have", started: startTime, exp: testExp, vm: "vm2", wantErr: mm.ErrVMNotFound},
		{name: "an experiment the store does not have", exp: "missing", vm: "vm1", wantErr: errAny},
		{name: "no VM, a running experiment", started: startTime, exp: testExp, running: true},
		{name: "no VM, a stopped experiment that must run", exp: testExp, running: true, wantErr: vm.ErrExperimentNotRunning},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useExperiment(t, test.started, vmNode("vm1"))

			exp, err := vm.CheckTarget(test.exp, test.vm, test.running)
			if !errMatches(err, test.wantErr) {
				t.Fatalf("CheckTarget(%q, %q, %t) error = %v, want %v", test.exp, test.vm, test.running, err, test.wantErr)
			}

			if test.wantErr == nil && exp.Metadata.Name != testExp {
				t.Errorf("CheckTarget(%q, %q, %t) = experiment %q, want %q",
					test.exp, test.vm, test.running, exp.Metadata.Name, testExp)
			}
		})
	}
}

// Snapshot refuses, before it saves anything, a VM whose disk minimega writes
// in place and a VM with more than one disk.
//
//nolint:paralleltest // replaces the store and minimega
func TestSnapshotRefusesDisksItCannotSave(t *testing.T) {
	tests := []struct {
		name     string
		disks    string
		snapshot string
		wantErr  error
	}{
		{name: "snapshot flag not set", disks: "/phenix/images/vm1.qc2", snapshot: "false", wantErr: vm.ErrSnapshotDisabled},
		{
			name:  "two disks",
			disks: "/tmp/minimega/0/disk-0.qcow2,virtio /phenix/images/data.qc2", snapshot: "true",
			wantErr: vm.ErrMultipleDisks,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useExperiment(t, startTime, vmNode("vm1"))

			fake := &shellMM{fakeMM: &fakeMM{vms: mm.VMs{runningVM("vm1")}}}
			useMMDouble(t, fake)

			received := mmtest.Use(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == "vm info" {
					return []*minicli.Response{mmtest.Tabular("compute1", []string{"host", "id", "disks", "snapshot"},
						[]string{"compute1", "0", test.disks, test.snapshot})}
				}

				return nil
			})

			err := vm.Snapshot(t.Context(), testExp, "vm1", "snap", nil, vm.WithSaveTiming(time.Millisecond, time.Minute))
			if !errMatches(err, test.wantErr) {
				t.Errorf("Snapshot error = %v, want %v", err, test.wantErr)
			}

			if diff := cmp.Diff([]string{"vm info"}, mmtest.Bases(received())); diff != "" {
				t.Errorf("Snapshot minimega commands mismatch (-want +got):\n%s", diff)
			}

			if len(fake.shells) != 0 {
				t.Errorf("Snapshot shell commands = %q, want none", fake.shells)
			}
		})
	}
}

// useMMDouble makes fake answer for minimega's Go API for the rest of the test.
func useMMDouble(t *testing.T, fake mm.MM) {
	t.Helper()

	original := mm.DefaultMM
	t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore test double

	mm.DefaultMM = fake //nolint:reassign // install test double
}

// CommitToDisk refuses a VM whose snapshot flag is not set before it copies,
// stops or writes anything.
//
//nolint:paralleltest // replaces the store, minimega, cluster files, PATH and the phenix base directory
func TestCommitToDiskRefusesAVMWithoutSnapshot(t *testing.T) {
	base := commitTree(t)

	node := vmNode("vm1")
	hardware := node["hardware"].(map[string]any) //nolint:forcetypeassert // vmNode's hardware
	hardware["drives"] = []map[string]any{{"image": "vm1.qc2"}}
	useExperiment(t, startTime, node)

	originalFiles := file.DefaultClusterFiles
	t.Cleanup(func() { file.DefaultClusterFiles = originalFiles }) //nolint:reassign // restore test double

	file.DefaultClusterFiles = &commitFiles{} //nolint:reassign // install test double

	runs := useQemuImg(t, "")
	chain := fmt.Sprintf(`[{"filename":%q,"backing-filename":%q},{"filename":%q}]`,
		base+"/images/vm1.qc2", base+"/images/base.qc2", base+"/images/base.qc2")
	answer := commitMinimega(chain, nil, nil)

	received := useMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
		if cmd.Base == "vm info" {
			return []*minicli.Response{mmtest.Tabular("compute1", []string{"host", "name", "id", "state", "snapshot"},
				[]string{"compute1", "vm1", "5", "RUNNING", "false"})}
		}

		return answer(cmd)
	})

	if _, err := vm.CommitToDisk(t.Context(), testExp, "vm1", "new.qc2", nil); !errMatches(err, vm.ErrSnapshotDisabled) {
		t.Errorf("CommitToDisk error = %v, want %v", err, vm.ErrSnapshotDisabled)
	}

	if diff := cmp.Diff(stopQueries(base)[:3], mmtest.Bases(received())); diff != "" {
		t.Errorf("CommitToDisk minimega commands mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]string(nil), runs(), cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("CommitToDisk qemu-img runs mismatch (-want +got):\n%s", diff)
	}

	if got := filesIn(t, base+"/images"); !cmp.Equal([]string{"base.qc2", "vm1.qc2"}, got) {
		t.Errorf("CommitToDisk left images %q, want only base.qc2 and vm1.qc2", got)
	}
}

// HasDisk accepts the images that the topology gives the VM and those it runs on, and the backing file of the first one,
// but not the backing file of a file that a user can upload.
//
//nolint:paralleltest // replaces the store and minimega
func TestHasDisk(t *testing.T) {
	const parent = "/data/parent.qc2"

	files := mm.GetMMFullPath(testExp + "/files")

	tests := []struct {
		name, disks, cdrom, path string
		stopped                  bool
		want                     bool
	}{
		{name: "the drive of the topology", path: "/images/vm1.qc2", want: true},
		{name: "the drive of the topology, stopped", stopped: true, path: "/images/vm1.qc2", want: true},
		{name: "the drive of another VM", stopped: true, path: "/images/vm2.qc2"},
		{name: "the current disk, stopped", stopped: true, disks: "/data/now.qc2", path: "/data/now.qc2"},
		{name: "the current disk", disks: "/data/now.qc2,virtio,writeback", path: "/data/now.qc2", want: true},
		{name: "the second current disk", disks: "/data/now.qc2 /data/two.qc2,ide", path: "/data/two.qc2", want: true},
		{name: "the backing file of an image", disks: "/data/now.qc2", path: parent, want: true},
		{name: "the backing file of a snapshot disk", disks: files + "/vm1__s.hdd,writeback", path: parent, want: true},
		{name: "the backing file of an uploaded file", disks: files + "/upload.qc2", path: parent},
		{name: "the backing file of an uploaded file, with a second disk",
			disks: files + "/upload.qc2 /data/two.qc2", path: parent},
		{name: "the current CD-ROM", disks: "/data/now.qc2", cdrom: "/data/now.iso", path: "/data/now.iso", want: true},
		{name: "a relative path of the current disk", disks: mm.GetMMFullPath("sub/now.qc2"), path: "sub/now.qc2", want: true},
		{name: "the images folder, with no CD-ROM", disks: "/data/now.qc2", path: mm.GetMMFullPath("")},
		{name: "a VM that minimega does not have", path: parent},
		{name: "another file", disks: "/data/now.qc2", path: "/etc/shadow"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			started := startTime
			if test.stopped {
				started = ""
			}

			useExperiment(t, started, vmNode("vm1"), vmNode("vm2"))

			info := runningVM("vm1")
			info.Disk = parent
			useMM(t, &fakeMM{vms: mm.VMs{info}})

			mmtest.Use(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base != "vm info" || test.disks == "" {
					return nil
				}

				return []*minicli.Response{mmtest.Tabular("compute1", []string{"disks", "snapshot", "cdrom"},
					[]string{test.disks, "true", test.cdrom})}
			})

			exp, err := vm.CheckTarget(testExp, "vm1", false)
			if err != nil {
				t.Fatalf("CheckTarget(%s, vm1) error = %v", testExp, err)
			}

			got, err := vm.HasDisk(t.Context(), exp, "vm1", test.path)
			if err != nil || got != test.want {
				t.Errorf("HasDisk(vm1, %s) on %q = %t, %v, want %t", test.path, test.disks, got, err, test.want)
			}
		})
	}
}

// HasDisk returns the error of minimega's listing, and does not say that the VM has the disk.
//
//nolint:paralleltest // replaces the store and minimega
func TestHasDiskReturnsTheListingError(t *testing.T) {
	useExperiment(t, startTime, vmNode("vm1"))
	useMM(t, &fakeMM{vms: mm.VMs{runningVM("vm1")}})

	mmtest.Use(t, func(mmtest.Command) []*minicli.Response {
		return []*minicli.Response{mmtest.Error("compute1", "no answer")}
	})

	exp, err := vm.CheckTarget(testExp, "vm1", false)
	if err != nil {
		t.Fatalf("CheckTarget(%s, vm1) error = %v", testExp, err)
	}

	if got, err := vm.HasDisk(t.Context(), exp, "vm1", "/data/now.qc2"); err == nil || got {
		t.Errorf("HasDisk(vm1) with no listing = %t, %v, want false and the error", got, err)
	}
}

// HasDisk returns an error when minimega does not give the details of the VM or the backing file of its disk, or when
// the context ends while it reads them, and does not say that the VM does not have the image.
//
//nolint:paralleltest // replaces the store and minimega
func TestHasDiskReturnsTheErrorOfTheDetails(t *testing.T) {
	const parent = "/data/parent.qc2"

	var (
		failure = []*minicli.Response{mmtest.Error("compute1", "no answer")}
		details = []*minicli.Response{mmtest.Tabular("compute1", []string{"name", "host", "disks", "snapshot"},
			[]string{"vm1", "compute1", "/data/now.qc2", "true"})}
	)

	tests := []struct {
		name          string
		details, disk []*minicli.Response // the answers for the details of the VM and for its disk
		cancel        bool                // the context ends as minimega is asked for the details
		want          bool
		wantErr       error
	}{
		{name: "both answered", want: true, details: details,
			disk: []*minicli.Response{mmtest.Tabular("compute1", []string{"image", "backingfile"},
				[]string{"/data/now.qc2", parent})}},
		{name: "no details", details: failure, wantErr: errAny},
		{name: "the context ends", cancel: true, wantErr: context.Canceled},
		{name: "no backing file", details: details, disk: failure, wantErr: errAny},
		{name: "an empty answer for the backing file", details: details, wantErr: errAny},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useExperiment(t, startTime, vmNode("vm1"))
			useMM(t, &fakeMM{})
			mm.DefaultMM = mm.Minimega{} //nolint:reassign // useMM restores it

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			mmtest.Use(t, func(cmd mmtest.Command) []*minicli.Response {
				switch {
				case strings.Contains(cmd.Base, "disk info "):
					return test.disk
				case cmd.Base != "vm info":
					return nil
				case strings.Contains(cmd.Raw, "uptime"): // a column of the details only
					if test.cancel {
						cancel()
					}

					return test.details
				}

				return []*minicli.Response{mmtest.Tabular("compute1", []string{"disks", "snapshot", "cdrom"},
					[]string{"/data/now.qc2", "true", ""})}
			})

			exp, err := vm.CheckTarget(testExp, "vm1", false)
			if err != nil {
				t.Fatalf("CheckTarget(%s, vm1) error = %v", testExp, err)
			}

			got, err := vm.HasDisk(ctx, exp, "vm1", parent)
			if got != test.want || !errMatches(err, test.wantErr) {
				t.Errorf("HasDisk(vm1, %s) = %t, %v, want %t, %v", parent, got, err, test.want, test.wantErr)
			}
		})
	}
}

// HasDisk returns an error wrapping mm.ErrVMNotFound for a VM that the topology does not have.
//
//nolint:paralleltest // replaces the store
func TestHasDiskOfAVMOutsideTheTopology(t *testing.T) {
	useExperiment(t, "", vmNode("vm1"))

	exp, err := vm.CheckTarget(testExp, "vm1", false)
	if err != nil {
		t.Fatalf("CheckTarget(%s, vm1) error = %v", testExp, err)
	}

	if got, err := vm.HasDisk(t.Context(), exp, "vm2", "/images/vm1.qc2"); !errors.Is(err, mm.ErrVMNotFound) || got {
		t.Errorf("HasDisk(vm2) = %t, %v, want false, %v", got, err, mm.ErrVMNotFound)
	}
}
