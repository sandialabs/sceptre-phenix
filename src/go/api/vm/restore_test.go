package vm_test

import (
	stdcmp "cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/api/disk"
	"phenix/api/vm"
	"phenix/util/file"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
)

// snapshotFiles lists the cluster's snapshots. Any other file.ClusterFiles
// method panics through the nil embedded interface.
type snapshotFiles struct {
	file.ClusterFiles

	snapshots []string
}

func (f snapshotFiles) GetExperimentSnapshots(string) ([]string, error) {
	return f.snapshots, nil
}

// diskMM is minimega with the images that qemu-img describes: its JSON by node and absolute path.
type diskMM struct {
	*fakeMM

	images map[string]map[string]string
	// what a path with ".." segments names on a node, when not its clean form
	links map[string]map[string]string
	// the error of compute1 for a file listing, "" for none
	listErr string

	mu  sync.Mutex
	ran []string // "<node>: <command>"
}

func (m *diskMM) MeshShellRead(_ context.Context, host, cmd string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.ran = append(m.ran, host+": "+cmd)

	args := strings.Fields(cmd)
	last := args[len(args)-1]

	if args[0] == "realpath" {
		if target, ok := m.links[host][args[2]]; ok {
			return target + "\n" + last, nil
		}

		return last + "\n" + last, nil
	}

	info, ok := m.images[host][last]
	if !ok {
		return "", errors.New("qemu-img: Could not open the image")
	}

	// as qemu-img does: any image is a raw one, and an image of another format cannot be opened as qcow2
	switch {
	case strings.Contains(cmd, " -f raw "):
		return `{"format":"raw"}`, nil
	case strings.Contains(cmd, " -f qcow2 ") && !strings.Contains(info, `{"format":"qcow2"`):
		return "", errors.New("qemu-img: Image is not in qcow2 format")
	}

	return info, nil
}

// list answers minimega's file listings with the nodes that have the file, and reports whether cmd is one.
func (m *diskMM) list(cmd mmtest.Command) ([]*minicli.Response, bool) {
	name, mesh := strings.CutPrefix(cmd.Base, "mesh send all file list ")
	if !mesh {
		var ok bool
		if name, ok = strings.CutPrefix(cmd.Base, "file list "); !ok {
			return nil, false
		}
	}

	if mesh && m.listErr != "" {
		return []*minicli.Response{mmtest.Error("compute1", m.listErr)}, true
	}

	resps := []*minicli.Response{}

	for host, images := range m.images {
		if _, ok := images[mm.GetMMFullPath(name)]; ok && mesh == (host != "head") {
			resps = append(resps, mmtest.Tabular(host, []string{"dir", "name"}, []string{"", name}))
		}
	}

	return resps, true
}

// useDiskMM makes a diskMM answer for minimega, with the experiment exp in the store, whose VM vm1 has the drive image.
func useDiskMM(t *testing.T, fake *diskMM, image string) {
	t.Helper()

	node := vmNode("vm1")
	hardware := node["hardware"].(map[string]any) //nolint:forcetypeassert // vmNode's hardware
	hardware["drives"] = []map[string]any{{"image": image}}

	db := useExperiment(t, startTime, node)
	db.experiment.Metadata.Name = "exp"
	db.experiment.Spec["experimentName"] = "exp"

	useMM(t, fake.fakeMM)

	mm.DefaultMM = fake //nolint:reassign // useMM restores it

	originalFiles := file.DefaultClusterFiles
	t.Cleanup(func() { file.DefaultClusterFiles = originalFiles }) //nolint:reassign // restore test double

	stored := []string{"vm1__snap", "vm2__snap", "vm1__a;b"}
	file.DefaultClusterFiles = snapshotFiles{snapshots: stored} //nolint:reassign // install test double
}

// restoreCommands returns sent without the commands that only read files.
func restoreCommands(sent []mmtest.Command) []mmtest.Command {
	return slices.DeleteFunc(sent, func(cmd mmtest.Command) bool {
		return cmd.Base == "args" || strings.Contains(cmd.Base, "file list ")
	})
}

// qcow2Info is qemu-img's description of a qcow2 image on the backing file, if it is set.
func qcow2Info(backing string) string {
	if backing == "" {
		return `{"format":"qcow2"}`
	}

	return backedInfo(backing, backing, "qcow2")
}

// backedInfo is qemu-img's description of a qcow2 image that names backing, whose path is full, as its backing file of
// the format.
func backedInfo(backing, full, format string) string {
	return fmt.Sprintf(`{"format":"qcow2","backing-filename":%q,"full-backing-filename":%q,"backing-filename-format":%q}`,
		backing, full, format)
}

// snapshotChain is the images of one node with the disk snap, which uses n files of files, itself included.
func snapshotChain(files, snap string, n int) map[string]string {
	images := map[string]string{}

	for i := 1; i < n; i++ {
		next := fmt.Sprintf("%s/vm1__%d.hdd", files, i)
		images[snap], snap = qcow2Info(next), next
	}

	images[snap] = qcow2Info("")

	return images
}

func TestRestore(t *testing.T) {
	relaunch := []string{
		"vm info",
		"vm config clone vm1",
		"vm config uuid uuid-vm1",
		"vm config state exp/files/vm1__snap.state",
		"vm config disk exp/files/vm1__snap.hdd,writeback",
		"vm kill vm1",
		"vm flush vm1",
		"vm launch kvm vm1",
		"vm launch",
		"vm start vm1",
	}

	tests := []struct {
		name    string
		snap    string
		disks   []*minicli.Response // the answer to the VM's vm info
		flush   []*minicli.Response
		wantErr error
		want    []string // the commands sent to minimega
	}{
		{
			name: "relaunches the VM from its snapshot on whichever node runs it",
			snap: "vm1__snap.SNAP",
			flush: []*minicli.Response{
				{Host: "head"},
				{Host: "compute1", Error: "vm not found: vm1"},
			},
			want: relaunch,
		},
		{
			name: "stops at an error flushing the VM",
			snap: "vm1__snap.SNAP",
			flush: []*minicli.Response{
				{Host: "head", Error: "vm is busy"},
				{Host: "compute1", Error: "vm not found: vm1"},
			},
			wantErr: errAny,
			want:    relaunch[:7],
		},
		{
			name:    "rejects a snapshot the cluster does not have",
			snap:    "vm1__other.SNAP",
			wantErr: vm.ErrSnapshotNotFound,
		},
		{
			name:    "rejects a stored snapshot whose name is not literal text to a shell",
			snap:    "vm1__a;b.SNAP",
			wantErr: disk.ErrUnsafeName,
		},
		{
			name: "rejects a VM with more than one disk before it changes anything",
			snap: "vm1__snap",
			disks: []*minicli.Response{mmtest.Tabular("compute1", []string{"disks"},
				[]string{"/tmp/minimega/1/disk-0.qcow2,virtio /phenix/images/data.qc2,virtio"})},
			wantErr: vm.ErrMultipleDisks,
			want:    relaunch[:1],
		},
		{
			name: "rejects a VM whose snapshot flag is not set before it changes anything",
			snap: "vm1__snap",
			disks: []*minicli.Response{mmtest.Tabular("compute1", []string{"disks", "snapshot"},
				[]string{"/phenix/images/base.qc2,virtio", "false"})},
			wantErr: vm.ErrSnapshotDisabled,
			want:    relaunch[:1],
		},
		{
			name:    "stops at an error reading the VM's disks",
			snap:    "vm1__snap",
			disks:   []*minicli.Response{mmtest.Error("compute1", "minimega busy")},
			wantErr: errAny,
			want:    relaunch[:1],
		},
	}

	fake := &diskMM{
		fakeMM: &fakeMM{vms: mm.VMs{{Name: "vm1", UUID: "uuid-vm1"}}},
		images: map[string]map[string]string{
			"compute1": {
				mm.GetMMFullPath("exp/files/vm1__snap.hdd"): qcow2Info(mm.GetMMFullPath("base.qc2")),
				mm.GetMMFullPath("exp/files/vm1__a;b.hdd"):  qcow2Info(mm.GetMMFullPath("base.qc2")),
			},
		},
	}
	useDiskMM(t, fake, "base.qc2")

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				received func() []mmtest.Command
				other    sync.WaitGroup
				lockedAt = -1
			)

			// Once Restore clones the VM's config, a second VM config sequence waits for the lock
			// and records how many commands had been sent.
			received = mmtest.Use(t, func(cmd mmtest.Command) []*minicli.Response {
				if resps, ok := fake.list(cmd); ok {
					return resps
				}

				switch {
				case cmd.Base == "vm info":
					return test.disks
				case strings.HasPrefix(cmd.Base, "vm flush "):
					return test.flush
				case strings.HasPrefix(cmd.Base, "vm config clone "):
					other.Add(1)

					go func() {
						defer other.Done()
						defer mm.LockVMConfig("exp")()

						lockedAt = len(restoreCommands(received()))
					}()
				}

				return nil
			})

			err := vm.Restore(t.Context(), "exp", "vm1", test.snap)

			if !errMatches(err, test.wantErr) {
				t.Errorf("Restore(%q, %q, %q) error = %v, want %v", "exp", "vm1", test.snap, err, test.wantErr)
			}

			other.Wait()

			sent := restoreCommands(received())

			if diff := cmp.Diff(test.want, mmtest.Bases(sent), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Restore(%q, %q, %q) minimega commands mismatch (-want +got):\n%s", "exp", "vm1", test.snap, diff)
			}

			for _, cmd := range sent {
				if cmd.Namespace != "exp" {
					t.Errorf("Restore(%q, %q, %q) sent %q in namespace %q, want %q",
						"exp", "vm1", test.snap, cmd.Base, cmd.Namespace, "exp")
				}
			}

			// no other VM config sequence runs in the namespace from the clone
			// until Restore returns
			if lockedAt >= 0 && lockedAt != len(sent) {
				t.Errorf("another VM config sequence locked namespace exp after %d of the %d commands Restore sent, want after all",
					lockedAt, len(sent))
			}
		})
	}
}

// A restore gives QEMU a disk that uses only images of phenix, disks of the experiment and other snapshots of it. It
// refuses any other disk before it changes the VM.
//
//nolint:maintidx,paralleltest // a long table; replaces the store, minimega and cluster files
func TestRestoreChecksTheSnapshotDisk(t *testing.T) {
	var (
		root  = mm.GetMMFullPath("")
		files = path.Join(root, "exp/files")
		snap  = path.Join(files, "vm1__snap.hdd")
		first = path.Join(files, "vm1__first.hdd")
		drive = path.Join(files, "drive.qc2")
		other = path.Join(root, "other/files/drive.qc2")
	)

	const (
		outside = "/data/images/base.qc2"
		child   = "/data/images/child.qc2" // an image on outside
	)

	// on returns the images of one node
	on := func(node string, images map[string]string) map[string]map[string]string {
		return map[string]map[string]string{node: images}
	}

	tests := []struct {
		name     string
		image    string // the drive image of vm1 in the topology, base.qc2 when empty
		current  string // the image that vm1 runs on now, the image in the topology when empty
		parent   string // the backing file of current
		images   map[string]map[string]string
		links    map[string]map[string]string
		listErr  string // the error of compute1 for a file listing
		wantErr  error
		wantHint string // text the error adds to say what to do
	}{
		{name: "an image of phenix", images: on("compute1", map[string]string{snap: qcow2Info(root + "/base.qc2")})},
		{name: "an image of phenix on the headnode", images: on("head", map[string]string{snap: qcow2Info(root + "/base.qc2")})},
		{
			name:   "the injection snapshot of the VM",
			images: on("compute1", map[string]string{snap: qcow2Info(root + "/head_exp_vm1_snapshot")}),
		},
		{name: "no backing file", images: on("compute1", map[string]string{snap: qcow2Info("")})},
		{
			name: "a path relative to the VM's folder, without -abssnapshot",
			images: on("compute1", map[string]string{
				snap: qcow2Info("/tmp/minimega/5/../../.." + root + "/base.qc2"),
			}),
		},
		{
			name: "an image outside the images folder that the topology uses", image: outside,
			images: on("compute1", map[string]string{snap: qcow2Info(outside)}),
		},
		{
			name: "an image outside the images folder that the topology uses and the VM does not", image: outside,
			current: root + "/base.qc2",
			images:  on("compute1", map[string]string{snap: qcow2Info(outside)}),
		},
		{
			name: "an image outside the images folder that the VM was redeployed with", current: outside,
			images: on("compute1", map[string]string{snap: qcow2Info(outside)}),
		},
		{
			name: "an image with a backing file that the VM was redeployed with", current: child, parent: outside,
			images: on("compute1", map[string]string{snap: qcow2Info(child)}),
		},
		{
			name: "the backing file of the image that the VM was redeployed with", current: child, parent: outside,
			images: on("compute1", map[string]string{snap: qcow2Info(outside)}),
		},
		{
			name:    "an image outside the images folder that no one named",
			images:  on("compute1", map[string]string{snap: qcow2Info(outside), outside: qcow2Info("")}),
			wantErr: vm.ErrUnsafeSnapshot, wantHint: "redeploy the VM with it, then restore the snapshot",
		},
		{
			name: "a drive of the topology in the experiment's files", image: "exp/files/drive.qc2", parent: root + "/base.qc2",
			images: on("compute1", map[string]string{snap: qcow2Info(drive), drive: qcow2Info(root + "/base.qc2")}),
		},
		{
			name: "a raw drive of the topology in the experiment's files", image: "exp/files/drive.qc2",
			images: on("compute1", map[string]string{snap: backedInfo(drive, drive, "raw"), drive: `{"format":"raw"}`}),
		},
		{
			name: "a raw drive of the topology whose data looks like another format", image: "exp/files/drive.qc2",
			images: on("compute1", map[string]string{snap: backedInfo(drive, drive, "raw"), drive: `{"format":"vmdk"}`}),
		},
		{
			name: "a drive in the experiment's files whose format the disk does not give", image: "exp/files/drive.qc2",
			images: on("compute1", map[string]string{snap: backedInfo(drive, drive, ""), drive: `{"format":"raw"}`}),
		},
		{
			name: "an experiment file that the VM was redeployed with", current: drive, parent: root + "/base.qc2",
			images: on("compute1", map[string]string{snap: qcow2Info(drive), drive: qcow2Info(root + "/base.qc2")}),
		},
		{
			name: "a drive in the experiment's files that was replaced", image: "exp/files/drive.qc2", parent: "/etc/shadow",
			images:  on("compute1", map[string]string{snap: qcow2Info(drive), drive: qcow2Info("/etc/shadow")}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "an experiment file that the VM was redeployed with and that was replaced", current: drive, parent: "/etc/shadow",
			images:  on("compute1", map[string]string{snap: qcow2Info(drive), drive: qcow2Info("/etc/shadow")}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "a drive in the files of another experiment", image: "other/files/drive.qc2", parent: root + "/base.qc2",
			images: on("compute1", map[string]string{snap: qcow2Info(other), other: qcow2Info(root + "/base.qc2")}),
		},
		{
			name: "a drive on a snapshot in the files of another experiment", image: "other/files/drive.qc2",
			images: on("compute1", map[string]string{
				snap: qcow2Info(other), other: qcow2Info(root + "/other/files/vm9__snap.hdd"),
				root + "/other/files/vm9__snap.hdd": qcow2Info(root + "/base.qc2"),
			}),
		},
		{
			name: "a drive in the files of another experiment that was replaced", image: "other/files/drive.qc2",
			images:  on("compute1", map[string]string{snap: qcow2Info(other), other: qcow2Info("/etc/shadow")}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "a file of another experiment that the VM was redeployed with and that was replaced", current: other,
			parent:  "/etc/shadow",
			images:  on("compute1", map[string]string{snap: qcow2Info(other), other: qcow2Info("/etc/shadow")}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "an earlier snapshot whose format the disk does not give",
			images: on("compute1", map[string]string{
				snap: backedInfo(first, first, ""), first: qcow2Info(root + "/base.qc2"),
			}),
		},
		{
			name: "a drive that one node's copy reads as raw and another node's copy as qcow2", image: "exp/files/drive.qc2",
			images: map[string]map[string]string{
				"compute1": {snap: backedInfo(drive, drive, "raw"), drive: qcow2Info("/etc/shadow")},
				"head":     {snap: qcow2Info(drive), drive: qcow2Info("/etc/shadow")},
			},
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name:    "an experiment file that no one named",
			images:  on("compute1", map[string]string{snap: qcow2Info(drive), drive: qcow2Info(root + "/base.qc2")}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "an earlier snapshot, by a relative path",
			images: on("compute1", map[string]string{
				snap: backedInfo("vm1__first.hdd", first, "qcow2"), first: qcow2Info(root + "/base.qc2"),
			}),
		},
		{
			name:    "a host file, without its full path",
			images:  on("compute1", map[string]string{snap: `{"format":"qcow2","backing-filename":"/etc/shadow"}`}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{name: "a loop", images: on("compute1", map[string]string{snap: qcow2Info(first), first: qcow2Info(snap)})},
		{name: "as many files as a chain can have", images: on("compute1", snapshotChain(files, snap, 64))},
		{
			name: "more files than a chain can have", images: on("compute1", snapshotChain(files, snap, 65)),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "an earlier snapshot, which only its own node has",
			images: map[string]map[string]string{
				"head":     {snap: qcow2Info(first)},
				"compute1": {snap: qcow2Info(first), first: qcow2Info(root + "/base.qc2")},
			},
		},
		{
			name:   "a host file",
			images: on("compute1", map[string]string{snap: qcow2Info("/etc/shadow")}), wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "a host file in the copy on another node",
			images: map[string]map[string]string{
				"compute1": {snap: qcow2Info(root + "/base.qc2")},
				"head":     {snap: qcow2Info("/etc/shadow")},
			},
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "a host file in the copy on the first node",
			images: map[string]map[string]string{
				"compute1": {snap: qcow2Info("/etc/shadow")},
				"head":     {snap: qcow2Info(root + "/base.qc2")},
			},
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "a host file behind an earlier snapshot",
			images: on("compute1", map[string]string{
				snap: qcow2Info(first), first: qcow2Info("/dev/sda"),
			}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "a host file behind an earlier snapshot that the disk opens as raw",
			images: on("compute1", map[string]string{
				snap: backedInfo(first, first, "raw"), first: qcow2Info("/etc/shadow"),
			}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name:    "a host file behind a path that starts in the images folder",
			images:  on("compute1", map[string]string{snap: qcow2Info(root + "/../../etc/shadow")}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name:    "a host file through a symlink",
			images:  on("compute1", map[string]string{snap: qcow2Info(root + "/link/../secret")}),
			links:   on("compute1", map[string]string{root + "/link/../secret": "/data/secret"}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "a file of another experiment",
			images: on("compute1", map[string]string{
				snap: qcow2Info(root + "/other/files/vm1__snap.hdd"), root + "/other/files/vm1__snap.hdd": qcow2Info(""),
			}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "an earlier snapshot with a name that minimega expands",
			images: on("compute1", map[string]string{
				snap: qcow2Info(files + "/vm1__*.hdd"), files + "/vm1__*.hdd": qcow2Info(""),
			}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name:    "a path with a space and a symlink",
			images:  on("compute1", map[string]string{snap: qcow2Info(root + "/a b/../base.qc2")}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name:    "a file: URL",
			images:  on("compute1", map[string]string{snap: qcow2Info("file:/etc/shadow")}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name:    "a json: pseudo-protocol",
			images:  on("compute1", map[string]string{snap: qcow2Info(`json:{"driver":"file","filename":"/etc/shadow"}`)}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "an external data file",
			images: on("compute1", map[string]string{
				snap: `{"format":"qcow2","format-specific":{"type":"qcow2","data":{"data-file":"/etc/shadow"}}}`,
			}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name:    "a format that can name other files",
			images:  on("compute1", map[string]string{snap: `{"format":"vmdk"}`}),
			wantErr: errAny,
		},
		{
			name: "a drive in the experiment's files in a format that can name other files", image: "exp/files/drive.qc2",
			images:  on("compute1", map[string]string{snap: backedInfo(drive, drive, ""), drive: `{"format":"vmdk"}`}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name: "a drive in the experiment's files opened as a format that can name other files", image: "exp/files/drive.qc2",
			images:  on("compute1", map[string]string{snap: backedInfo(drive, drive, "vmdk"), drive: qcow2Info("")}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name:    "an earlier snapshot opened as a format that can name other files",
			images:  on("compute1", map[string]string{snap: backedInfo(first, first, "vmdk"), first: qcow2Info("")}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{
			name:    "an experiment file that no node has",
			images:  on("compute1", map[string]string{snap: qcow2Info(first)}),
			wantErr: vm.ErrUnsafeSnapshot,
		},
		{name: "no node has the disk", wantErr: vm.ErrSnapshotNotFound},
		{
			name: "a node that cannot list its files", listErr: "timed out",
			images: on("head", map[string]string{snap: qcow2Info(root + "/base.qc2")}), wantErr: errAny,
		},
		{name: "qemu-img fails", images: on("compute1", map[string]string{snap: ""}), wantErr: errAny},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			image := stdcmp.Or(test.image, "base.qc2")
			current := stdcmp.Or(test.current, mm.GetMMFullPath(image))

			fake := &diskMM{
				// mm.GetVMInfo gives the backing file of a disk that has one
				fakeMM: &fakeMM{vms: mm.VMs{{Name: "vm1", UUID: "uuid-vm1", Disk: stdcmp.Or(test.parent, current)}}},
				images: test.images, links: test.links, listErr: test.listErr,
			}
			useDiskMM(t, fake, image)

			received := mmtest.Use(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == "vm info" {
					return []*minicli.Response{mmtest.Tabular("compute1", []string{"disks", "snapshot"},
						[]string{current + ",virtio,writeback", "true"})}
				}

				resps, _ := fake.list(cmd)

				return resps
			})

			err := vm.Restore(t.Context(), "exp", "vm1", "vm1__snap")
			if !errMatches(err, test.wantErr) {
				t.Errorf("Restore(exp, vm1, vm1__snap) error = %v, want %v", err, test.wantErr)
			}

			if test.wantErr != nil && !strings.Contains(fmt.Sprint(err), "vm1__snap of VM vm1") {
				t.Errorf("Restore(exp, vm1, vm1__snap) error = %v, want the snapshot and the VM named", err)
			}

			if !strings.Contains(fmt.Sprint(err), test.wantHint) {
				t.Errorf("Restore(exp, vm1, vm1__snap) error = %v, want it to say %q", err, test.wantHint)
			}

			changed := len(restoreCommands(received())) > 1 // more than the VM's vm info
			if want := test.wantErr == nil; changed != want {
				t.Errorf("Restore(exp, vm1, vm1__snap) sent %q, want changes %t", mmtest.Bases(received()), want)
			}

			// qemu-img never opens a file before its path is accepted
			for _, cmd := range fake.ran {
				if !strings.Contains(cmd, "qemu-img") {
					continue
				}

				if !strings.Contains(cmd, " "+files+"/") && !strings.Contains(cmd, " "+root+"/other/files/") {
					t.Errorf("Restore(exp, vm1, vm1__snap) ran %q, want qemu-img only on files of experiments", cmd)
				}

				// nor does it detect the format of a snapshot disk, which can make it open other files
				if strings.HasSuffix(cmd, ".hdd") && !strings.Contains(cmd, " -f qcow2 ") {
					t.Errorf("Restore(exp, vm1, vm1__snap) ran %q, want the disk opened as qcow2", cmd)
				}
			}
		})
	}
}
