package vm_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/vm"
	"phenix/util/common"
	"phenix/util/file"
)

// deletingFiles deletes cluster files from the files directory of the head node.
type deletingFiles struct {
	file.ClusterFiles

	deleted []string
}

func (f *deletingFiles) DeleteFile(name string) error {
	f.deleted = append(f.deleted, name)

	return os.RemoveAll(common.PhenixBase + "/images/" + name) //nolint:wrapcheck // a test double
}

// A redeploy with injections of a firecracker VM stages their sources again, from the experiment's base directory when
// they are relative, and names the copies. It changes nothing when a source is missing, and stages nothing when the VM
// takes no injections. A kvm VM gets the sources as the topology names them.
func TestRedeployStagesInjections(t *testing.T) { //nolint:paralleltest // replaces minimega and the store
	const kvmInject = `disk inject head_exp_vm_snapshot:1 files "motd":"/etc/motd"`

	tests := []struct {
		name    string
		vmType  string
		drive   map[string]any
		opts    []vm.RedeployOption
		missing bool
		noSnap  bool   // the VM writes to its disk in place
		want    string // the inject command, or "" for none
		staged  bool
		wantErr error
	}{
		{
			name: "firecracker", vmType: "firecracker", staged: true,
			want: `vm config firecracker-inject 1 "` + testExp + `/inject/fc-vm/0/motd":"/etc/motd"`,
		},
		{
			name: "firecracker with a new disk", vmType: "firecracker", staged: true,
			drive: map[string]any{"inject_partition": 0},
			opts:  []vm.RedeployOption{vm.Disk("new.raw"), vm.InjectPartition(2)},
			want:  `vm config firecracker-inject 2 "` + testExp + `/inject/fc-vm/0/motd":"/etc/motd"`,
		},
		{name: "a missing source", vmType: "firecracker", missing: true, wantErr: fs.ErrNotExist},
		{name: "partition 0", vmType: "firecracker", missing: true, drive: map[string]any{"inject_partition": 0}},
		{
			name: "a read-only disk", vmType: "firecracker", missing: true,
			opts: []vm.RedeployOption{vm.Disk("root.squashfs,ro"), vm.InjectPartition(1)},
		},
		{
			name: "a new disk of a node with a read-only first drive", vmType: "firecracker", missing: true,
			drive: map[string]any{"read_only": true, "inject_partition": 0},
			opts:  []vm.RedeployOption{vm.Disk("new.raw"), vm.InjectPartition(2)},
		},
		{name: "no snapshot", vmType: "firecracker", missing: true, noSnap: true},
		{name: "kvm", vmType: "kvm", missing: true, want: kvmInject},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			originalBase := common.PhenixBase
			common.PhenixBase = t.TempDir() //nolint:reassign // the files directory's parent

			t.Cleanup(func() { common.PhenixBase = originalBase }) //nolint:reassign // restore

			files, originalFiles := new(deletingFiles), file.DefaultClusterFiles
			file.DefaultClusterFiles = files //nolint:reassign // install test double

			t.Cleanup(func() { file.DefaultClusterFiles = originalFiles }) //nolint:reassign // restore

			drive := map[string]any{"image": "test.raw"}
			maps.Copy(drive, tc.drive)

			stored := useExperiment(t, startTime, map[string]any{
				"type":    "VirtualMachine",
				"general": map[string]any{"hostname": fcVM, "vm_type": tc.vmType, "snapshot": !tc.noSnap},
				"hardware": map[string]any{
					"vcpus": 1, "memory": 512, "os_type": "linux", "drives": []map[string]any{drive},
				},
				"injections": []map[string]any{{"src": "motd", "dst": "/etc/motd"}},
			})

			base, _ := stored.experiment.Spec["baseDir"].(string)
			stagedFile := common.PhenixBase + "/images/" + testExp + "/inject/fc-vm/0/motd"

			if err := os.MkdirAll(stagedFile, 0o750); err != nil { // of an earlier start: a folder, so not overwritten
				t.Fatalf("os.MkdirAll(%s) error = %v", stagedFile, err)
			}

			if !tc.missing {
				if err := os.WriteFile(base+"/motd", []byte("new motd"), 0o600); err != nil {
					t.Fatalf("os.WriteFile(motd) error = %v", err)
				}
			}

			fake := useFakeMinimega(t, fcVM, tc.vmType, fakeHost)
			fake.disks = "/images/head_exp_vm_snapshot"
			fake.noSnap = tc.noSnap

			err := vm.Redeploy(t.Context(), testExp, fcVM, append(tc.opts, vm.Inject(true))...)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Redeploy(%q) error = %v, want %v", fcVM, err, tc.wantErr)
			}

			var inject string

			for _, cmd := range fake.changes() {
				if strings.HasPrefix(cmd, "vm config firecracker-inject") || strings.HasPrefix(cmd, "disk inject") {
					inject = cmd
				}

				if tc.vmType == "firecracker" && strings.HasPrefix(cmd, "disk ") {
					t.Errorf("Redeploy(%q) sent %q, want no disk command for a firecracker VM", fcVM, cmd)
				}
			}

			if inject != tc.want {
				t.Errorf("Redeploy(%q) inject command = %q, want %q", fcVM, inject, tc.want)
			}

			if tc.wantErr != nil && len(fake.changes()) != 0 {
				t.Errorf("Redeploy(%q) sent %q, want nothing after the error", fcVM, fake.changes())
			}

			var wantDeleted []string
			if tc.staged {
				wantDeleted = []string{testExp + "/inject/fc-vm"}

				if got, err := os.ReadFile(stagedFile); err != nil || string(got) != "new motd" {
					t.Errorf("staged file after Redeploy(%q) = %q, %v, want %q", fcVM, got, err, "new motd")
				}
			}

			if diff := cmp.Diff(wantDeleted, files.deleted); diff != "" {
				t.Errorf("Redeploy(%q) deleted files mismatch (-want +got):\n%s", fcVM, diff)
			}
		})
	}
}
