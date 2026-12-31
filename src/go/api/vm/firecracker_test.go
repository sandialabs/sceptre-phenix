package vm_test

import (
	"context"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/api/vm"
	"phenix/util/common"
	"phenix/util/file"
	"phenix/util/mm"
	"phenix/util/mm/mmcli"
)

const (
	fcVM  = "fc-vm"
	kvmVM = "kvm-vm"
)

// Restart starts a firecracker VM again only once the VM has quit, which takes a moment after the kill.
//
//nolint:paralleltest // replaces minimega and the store
func TestRestartByVMType(t *testing.T) {
	tests := []struct {
		name   string
		vm     string
		vmType string
		want   []string
	}{
		{
			name:   "firecracker restarts cold",
			vm:     fcVM,
			vmType: "firecracker",
			want:   []string{"vm kill fc-vm", "vm start fc-vm"},
		},
		{
			name:   "kvm resets through QMP",
			vm:     kvmVM,
			vmType: "kvm",
			want:   []string{`vm qmp kvm-vm '{ "execute": "system_reset" }'`},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useTypedExperiment(t, test.vm, test.vmType, true)
			fake := useFakeMinimega(t, test.vm, test.vmType, fakeHost)
			fake.quitPolls = 1

			if err := vm.Restart(t.Context(), testExp, test.vm); err != nil {
				t.Fatalf("Restart(%q) = %v, want nil", test.vm, err)
			}

			if diff := cmp.Diff(test.want, fake.changes()); diff != "" {
				t.Errorf("Restart(%q) commands (-want +got):\n%s", test.vm, diff)
			}
		})
	}
}

// Restart starts a firecracker VM again even when its context ends after the kill.
//
//nolint:paralleltest // replaces minimega and the store
func TestRestartFirecrackerCanceledAfterTheKill(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	fake.before = func(base string) {
		if base == "vm kill "+fcVM {
			cancel()
		}
	}

	if err := vm.Restart(ctx, testExp, fcVM); err != nil {
		t.Errorf("Restart(%q) = %v, want nil", fcVM, err)
	}

	if diff := cmp.Diff([]string{"vm kill fc-vm", "vm start fc-vm"}, fake.changes()); diff != "" {
		t.Errorf("Restart(%q) commands (-want +got):\n%s", fcVM, diff)
	}
}

//nolint:paralleltest // replaces minimega and the store
func TestShutdownByVMType(t *testing.T) {
	tests := []struct {
		name   string
		vm     string
		vmType string
		want   []string
	}{
		{
			name:   "firecracker uses vm shutdown",
			vm:     fcVM,
			vmType: "firecracker",
			want:   []string{"vm shutdown fc-vm"},
		},
		{
			name:   "kvm powers down through QMP",
			vm:     kvmVM,
			vmType: "kvm",
			want:   []string{`vm qmp kvm-vm '{ "execute": "system_powerdown" }'`},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useTypedExperiment(t, test.vm, test.vmType, true)
			fake := useFakeMinimega(t, test.vm, test.vmType, fakeHost)

			if err := vm.Shutdown(t.Context(), testExp, test.vm); err != nil {
				t.Fatalf("Shutdown(%q) = %v, want nil", test.vm, err)
			}

			if diff := cmp.Diff(test.want, fake.changes()); diff != "" {
				t.Errorf("Shutdown(%q) commands (-want +got):\n%s", test.vm, diff)
			}
		})
	}
}

// ResetDiskState kills a firecracker VM that minimega can kill, which is not one in QUIT or ERROR. It resets the disk
// only once the VM has quit, which takes a moment after the kill.
//
//nolint:paralleltest // replaces minimega and the store
func TestResetDiskStateFirecracker(t *testing.T) {
	reset := []string{"vm reset-disk fc-vm", "vm start fc-vm"}

	for state, want := range map[string][]string{
		"RUNNING": append([]string{"vm kill fc-vm"}, reset...),
		"PAUSED":  append([]string{"vm kill fc-vm"}, reset...),
		"QUIT":    reset,
		"ERROR":   reset,
	} {
		t.Run(state, func(t *testing.T) {
			useTypedExperiment(t, fcVM, "firecracker", true)
			fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)
			fake.state = state
			fake.quitPolls = 1

			if err := vm.ResetDiskState(t.Context(), testExp, fcVM); err != nil {
				t.Fatalf("ResetDiskState(%q) in %s = %v, want nil", fcVM, state, err)
			}

			if diff := cmp.Diff(want, fake.changes()); diff != "" {
				t.Errorf("ResetDiskState(%q) in %s commands (-want +got):\n%s", fcVM, state, diff)
			}
		})
	}
}

// ResetDiskState stops the captures of a VM before it kills it, as minimega forgets them with the VM.
//
//nolint:paralleltest // replaces minimega and the store
func TestResetDiskStateFirecrackerStopsCaptures(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)
	fake.capture = true

	if err := vm.ResetDiskState(t.Context(), testExp, fcVM); err != nil {
		t.Fatalf("ResetDiskState(%q) = %v, want nil", fcVM, err)
	}

	got := fake.changes()
	stop := slices.Index(got, "capture pcap delete vm "+fcVM)

	if kill := slices.Index(got, "vm kill "+fcVM); stop < 0 || stop > kill {
		t.Errorf("ResetDiskState(%q) sent %q, want the capture stopped before the kill", fcVM, got)
	}
}

// Restart reports why minimega refuses the kill, and does not wait for the VM to stop.
//
//nolint:paralleltest // replaces minimega and the store
func TestRestartFirecrackerKillFails(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)
	fake.fail = "vm kill"

	if err := vm.Restart(t.Context(), testExp, fcVM); err == nil || !strings.Contains(err.Error(), "no answer from compute-1") {
		t.Errorf("Restart(%q) error = %v, want minimega's error", fcVM, err)
	}

	if diff := cmp.Diff([]string{"vm kill fc-vm"}, fake.changes()); diff != "" {
		t.Errorf("Restart(%q) commands (-want +got):\n%s", fcVM, diff)
	}
}

// A Firecracker VM without its snapshot flag set keeps its disk, as minimega has no image to make it again from.
//
//nolint:paralleltest // replaces minimega and the store
func TestResetDiskStateFirecrackerWithoutSnapshot(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)
	fake.noSnap = true

	if err := vm.ResetDiskState(t.Context(), testExp, fcVM); err == nil {
		t.Errorf("ResetDiskState(%q) without the snapshot flag set = nil, want an error", fcVM)
	}

	if got := fake.changes(); len(got) != 0 {
		t.Errorf("ResetDiskState(%q) sent %q, want nothing", fcVM, got)
	}
}

//nolint:paralleltest // replaces minimega and the store
func TestRedeployByVMType(t *testing.T) {
	tests := []struct {
		name   string
		vm     string
		vmType string
		want   []string
	}{
		{
			name:   "firecracker launches as firecracker",
			vm:     fcVM,
			vmType: "firecracker",
			want: []string{
				"vm config clone fc-vm",
				"clear vm config firecracker-restore",
				"vm kill fc-vm",
				"vm flush fc-vm",
				"vm launch firecracker fc-vm",
				"vm launch",
				"vm start fc-vm",
			},
		},
		{
			name:   "kvm launches as kvm",
			vm:     kvmVM,
			vmType: "kvm",
			want: []string{
				"vm config clone kvm-vm",
				"clear vm config state",
				"vm kill kvm-vm",
				"vm flush kvm-vm",
				"vm launch kvm kvm-vm",
				"vm launch",
				"vm start kvm-vm",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useTypedExperiment(t, test.vm, test.vmType, true)
			fake := useFakeMinimega(t, test.vm, test.vmType, fakeHost)

			if err := vm.Redeploy(t.Context(), testExp, test.vm); err != nil {
				t.Fatalf("Redeploy(%q) = %v, want nil", test.vm, err)
			}

			if diff := cmp.Diff(test.want, fake.changes()); diff != "" {
				t.Errorf("Redeploy(%q) commands (-want +got):\n%s", test.vm, diff)
			}
		})
	}
}

// CommitToDisk exports the disk of a firecracker VM, with or without its snapshot flag set.
//
//nolint:paralleltest // replaces minimega and the store
func TestCommitToDiskFirecracker(t *testing.T) {
	out := common.PhenixBase + "/images/out.qc2"
	headnode, _ := os.Hostname()

	tests := []struct {
		name       string
		host       string
		noSnap     bool
		wantCopied []string
	}{
		{
			name: "on the headnode",
			host: fakeHost,
		},
		{
			name:   "without the snapshot flag",
			host:   fakeHost,
			noSnap: true,
		},
		{
			name:       "on a compute node",
			host:       "compute-1",
			wantCopied: []string{"out.qc2 to " + headnode},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useTypedExperiment(t, fcVM, "firecracker", true)
			fake := useFakeMinimega(t, fcVM, "firecracker", test.host)
			fake.noSnap = test.noSnap

			files := new(fakeFiles)
			useFakeFiles(t, files)

			var progress []float64

			got, err := vm.CommitToDisk(t.Context(), testExp, fcVM, "out.qc2", func(p float64) { progress = append(progress, p) })
			if err != nil {
				t.Fatalf("CommitToDisk(%q) = %v, want nil", fcVM, err)
			}

			if got != "out.qc2" {
				t.Errorf("CommitToDisk(%q) = %q, want %q", fcVM, got, "out.qc2")
			}

			want := []string{"vm export-disk fc-vm " + out + " qcow2", "vm export-disk", "vm export-disk"}

			if diff := cmp.Diff(want, fake.changes()); diff != "" {
				t.Errorf("CommitToDisk(%q) commands (-want +got):\n%s", fcVM, diff)
			}

			if diff := cmp.Diff(test.wantCopied, files.copied); diff != "" {
				t.Errorf("CommitToDisk(%q) copies to headnode (-want +got):\n%s", fcVM, diff)
			}

			if diff := cmp.Diff([]string{"out.qc2"}, files.synced); diff != "" {
				t.Errorf("CommitToDisk(%q) syncs (-want +got):\n%s", fcVM, diff)
			}

			if diff := cmp.Diff([]float64{0.5}, progress); diff != "" {
				t.Errorf("CommitToDisk(%q) progress (-want +got):\n%s", fcVM, diff)
			}
		})
	}
}

// CommitToDisk of a firecracker VM that minimega does not have returns a VMNotFoundError.
//
//nolint:paralleltest // replaces minimega and the store
func TestCommitToDiskFirecrackerNotFound(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)
	fake.gone = true

	if _, err := vm.CommitToDisk(t.Context(), testExp, fcVM, "out.qc2", nil); !errors.Is(err, mm.ErrVMNotFound) {
		t.Errorf("CommitToDisk(%q) error = %v, want one matching %v", fcVM, err, mm.ErrVMNotFound)
	}

	if got := fake.changes(); len(got) != 0 {
		t.Errorf("CommitToDisk(%q) sent %q, want nothing", fcVM, got)
	}
}

// exportTemp matches the random end of the name of a temporary export.
var exportTemp = regexp.MustCompile(`\.tmp-[A-Z2-7]+`)

// A commit of a firecracker VM to an image that exists replaces the image on every node, as minimega neither exports
// to a file that exists nor copies one to a node that has it. A failed export keeps the old image, and a later
// failure keeps the new one.
//
//nolint:paralleltest // replaces minimega and the store
func TestCommitToDiskFirecrackerReplacesAnImage(t *testing.T) {
	const (
		out = "/phenix/images/out.qc2"
		tmp = out + ".tmp"
	)

	headnode, _ := os.Hostname()
	export := []string{"vm export-disk fc-vm " + tmp + " qcow2", "vm export-disk"}

	tests := []struct {
		name       string
		host       string
		failExport bool
		fail       string // the command that fails
		existsErr  error
		want       []string
		wantCopied []string
		wantSynced []string
	}{
		{
			name: "on the headnode", host: fakeHost,
			want: append(export[:2:2], "vm export-disk",
				"mesh send all shell rm -f "+out, "shell mv -T "+tmp+" "+out, "shell rm -f "+tmp),
			wantSynced: []string{"out.qc2"},
		},
		{
			name: "on a compute node", host: "compute-1",
			want: append(export[:2:2], "vm export-disk",
				"mesh send all shell rm -f "+out, "shell mv -T "+tmp+" "+out, "shell rm -f "+tmp,
				"mesh send compute-1 shell rm -f "+tmp),
			wantCopied: []string{"out.qc2.tmp to " + headnode},
			wantSynced: []string{"out.qc2"},
		},
		{
			name: "a failed export", host: fakeHost, failExport: true,
			want: append(export[:2:2], "shell rm -f "+tmp),
		},
		{
			name: "a failed removal of the old image", host: fakeHost, fail: "mesh send all shell rm",
			want: append(export[:2:2], "vm export-disk", "mesh send all shell rm -f "+out),
		},
		{
			name: "a failed move of the new image", host: fakeHost, fail: "shell mv",
			want: append(export[:2:2], "vm export-disk", "mesh send all shell rm -f "+out, "shell mv -T "+tmp+" "+out),
		},
		{name: "a check for the image that fails", host: fakeHost, existsErr: errors.New("no answer from compute-1")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useTypedExperiment(t, fcVM, "firecracker", true)
			fake := useFakeMinimega(t, fcVM, "firecracker", test.host)
			fake.fail = test.fail

			if test.failExport {
				fake.failTask = "vm export-disk"
			}

			files := &fakeFiles{images: []string{"out.qc2"}, existsErr: test.existsErr}
			useFakeFiles(t, files)

			wantErr := test.failExport || test.fail != "" || test.existsErr != nil

			got, err := vm.CommitToDisk(t.Context(), testExp, fcVM, "out.qc2", nil)
			if (err != nil) != wantErr {
				t.Fatalf("CommitToDisk(%q) error = %v, want an error: %t", fcVM, err, wantErr)
			}

			if test.fail != "" && !strings.Contains(err.Error(), "the new image is "+out+".tmp-") {
				t.Errorf("CommitToDisk(%q) error = %v, want one that names the new image", fcVM, err)
			}

			if !wantErr && got != "out.qc2" {
				t.Errorf("CommitToDisk(%q) = %q, want %q", fcVM, got, "out.qc2")
			}

			if diff := cmp.Diff(test.want, untemp(fake.changes()), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("CommitToDisk(%q) commands (-want +got):\n%s", fcVM, diff)
			}

			if diff := cmp.Diff(test.wantCopied, untemp(files.copied), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("CommitToDisk(%q) copies to headnode (-want +got):\n%s", fcVM, diff)
			}

			if diff := cmp.Diff(test.wantSynced, files.synced); diff != "" {
				t.Errorf("CommitToDisk(%q) syncs (-want +got):\n%s", fcVM, diff)
			}
		})
	}
}

// untemp returns the commands with .tmp for the random end of a temporary export.
func untemp(commands []string) []string {
	out := make([]string, 0, len(commands))

	for _, c := range commands {
		out = append(out, exportTemp.ReplaceAllString(c, ".tmp"))
	}

	return out
}

//nolint:paralleltest // replaces minimega and the store
func TestMemorySnapshotFirecracker(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)

	var progress []string

	got, err := vm.MemorySnapshot(t.Context(), testExp, fcVM, "mem.elf", func(s string) { progress = append(progress, s) })
	if err != nil {
		t.Fatalf("MemorySnapshot(%q) = %v, want nil", fcVM, err)
	}

	dir := common.PhenixBase + "/images/" + testExp + "/files"

	if want := dir + "/mem.elf"; got != want {
		t.Errorf("MemorySnapshot(%q) = %q, want %q", fcVM, got, want)
	}

	want := []string{
		"shell mkdir -p " + dir,
		"vm memory-dump fc-vm " + dir + "/mem.elf elf",
		"vm memory-dump",
		"vm memory-dump",
	}

	if diff := cmp.Diff(want, fake.changes()); diff != "" {
		t.Errorf("MemorySnapshot(%q) commands (-want +got):\n%s", fcVM, diff)
	}

	if diff := cmp.Diff([]string{"0.5", "completed"}, progress); diff != "" {
		t.Errorf("MemorySnapshot(%q) progress (-want +got):\n%s", fcVM, diff)
	}
}

// MemorySnapshot of a firecracker VM on a compute node copies the dump to the headnode.
//
//nolint:paralleltest // replaces minimega and the store
func TestMemorySnapshotFirecrackerOnAComputeNode(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", "compute-1")

	if _, err := vm.MemorySnapshot(t.Context(), testExp, fcVM, "mem.elf", nil); err != nil {
		t.Fatalf("MemorySnapshot(%q) = %v, want nil", fcVM, err)
	}

	got := fake.changes()
	if want := "file get " + testExp + "/files/mem.elf"; len(got) == 0 || got[len(got)-1] != want {
		t.Errorf("MemorySnapshot(%q) sent %q, want %q last", fcVM, got, want)
	}
}

// MemorySnapshot reports a dump that minimega could not write as failed.
//
//nolint:paralleltest // replaces minimega and the store
func TestMemorySnapshotFirecrackerFails(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)
	fake.failTask = "vm memory-dump"

	var progress []string

	_, err := vm.MemorySnapshot(t.Context(), testExp, fcVM, "mem.elf", func(s string) { progress = append(progress, s) })
	if err == nil {
		t.Errorf("MemorySnapshot(%q) = nil, want an error", fcVM)
	}

	if diff := cmp.Diff([]string{"failed"}, progress); diff != "" {
		t.Errorf("MemorySnapshot(%q) progress (-want +got):\n%s", fcVM, diff)
	}
}

// MemorySnapshot gives up on a dump that minimega reports as active for longer than its time limit.
//
//nolint:paralleltest // replaces minimega and the store
func TestMemorySnapshotFirecrackerGivesUp(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)
	fake.stuckTask = "vm memory-dump"

	var progress []string

	_, err := vm.MemorySnapshot(t.Context(), testExp, fcVM, "mem.elf", func(s string) { progress = append(progress, s) },
		vm.WithDumpTiming(time.Millisecond, 500*time.Millisecond))
	if err == nil || !strings.Contains(err.Error(), "did not complete within 500ms") {
		t.Errorf("MemorySnapshot(%q) error = %v, want one containing %q", fcVM, err, "did not complete within 500ms")
	}

	if len(progress) == 0 || progress[len(progress)-1] != "failed" {
		t.Errorf("MemorySnapshot(%q) progress = %q, want it to end with failed", fcVM, progress)
	}
}

// minimega answers a memory dump of a firecracker VM, and an export of its disk, only after it has copied the memory or
// the disk. Other commands of phenix go on in that time.
//
//nolint:paralleltest // replaces minimega and the store
func TestFirecrackerCopyHoldsUpNoCommand(t *testing.T) {
	tests := []struct {
		command string
		run     func(ctx context.Context) error
	}{
		{
			command: "vm memory-dump " + fcVM,
			run: func(ctx context.Context) error {
				_, err := vm.MemorySnapshot(ctx, testExp, fcVM, "mem.elf", nil)

				return err
			},
		},
		{
			command: "vm export-disk " + fcVM,
			run: func(ctx context.Context) error {
				_, err := vm.CommitToDisk(ctx, testExp, fcVM, "out.qc2", nil)

				return err
			},
		},
	}

	for _, test := range tests {
		t.Run(test.command, func(t *testing.T) {
			useTypedExperiment(t, fcVM, "firecracker", true)
			useFakeFiles(t, new(fakeFiles))

			fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)
			during := make(chan error, 1)

			fake.before = func(base string) {
				if !strings.HasPrefix(base, test.command+" ") {
					return
				}

				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()

				other := mmcli.NewCommand()
				other.Command = "host"

				during <- mmcli.ErrorResponse(mmcli.RunContext(ctx, other))
			}

			if err := test.run(t.Context()); err != nil {
				t.Fatalf("%s: %v, want nil", test.command, err)
			}

			if err := <-during; err != nil {
				t.Errorf("a command during %s = %v, want nil", test.command, err)
			}
		})
	}
}

// minimega answers a save of a firecracker VM only after it has written the guest memory, which can take longer than
// the caller's deadline. Snapshot still resumes the VM and moves the files.
//
//nolint:paralleltest // replaces minimega and the store
func TestSnapshotFirecrackerOutlastsTheDeadline(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	fake.before = func(base string) {
		if strings.HasPrefix(base, "vm save "+fcVM) {
			<-ctx.Done()
			time.Sleep(100 * time.Millisecond)
		}
	}

	if err := vm.Snapshot(ctx, testExp, fcVM, "snap1", nil, vm.WithSaveTiming(time.Millisecond, time.Minute)); err != nil {
		t.Errorf("Snapshot(%q) = %v, want nil", fcVM, err)
	}

	var (
		out    = testExp + "_" + fcVM + "__snap1"
		images = common.PhenixBase + "/images/"
		dir    = images + testExp + "/files"
		move   = func(ext string) string {
			return "shell mv " + images + out + "." + ext + " " + dir + "/" + fcVM + "__snap1." + ext
		}
	)

	want := []string{
		"vm save " + fcVM + " " + out, "vm save", "vm save", "vm start " + fcVM,
		"shell mkdir -p " + dir, move("state"), move("hdd"), move("mem"), move("json"),
	}

	if diff := cmp.Diff(want, fake.changes()); diff != "" {
		t.Errorf("Snapshot(%q) commands (-want +got):\n%s", fcVM, diff)
	}
}

//nolint:paralleltest // replaces minimega and the store
func TestSnapshotMovesFiles(t *testing.T) {
	var (
		images = common.PhenixBase + "/images/"
		dir    = images + testExp + "/files"
	)

	tests := []struct {
		name    string
		vm      string
		vmType  string
		scratch string
		exts    []string
	}{
		{name: "firecracker", vm: fcVM, vmType: "firecracker", exts: []string{"state", "hdd", "mem", "json"}},
		{
			name: "firecracker with a scratch drive", vm: fcVM, vmType: "firecracker", scratch: "64M",
			exts: []string{"state", "hdd", "mem", "json", "scratch"},
		},
		{
			name: "firecracker with no scratch drive", vm: fcVM, vmType: "firecracker", scratch: "0",
			exts: []string{"state", "hdd", "mem", "json"},
		},
		{name: "kvm", vm: kvmVM, vmType: "kvm", exts: []string{"state", "hdd"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			node := typedNode(test.vm, test.vmType)
			node["hardware"].(map[string]any)["scratch"] = test.scratch //nolint:forcetypeassert // typedNode's hardware

			stored := useExperiment(t, startTime, node)
			fake := useFakeMinimega(t, test.vm, test.vmType, fakeHost)

			if err := vm.Snapshot(
				t.Context(),
				testExp,
				test.vm,
				"snap1",
				nil,
				vm.WithSaveTiming(time.Millisecond, time.Minute),
			); err != nil {
				t.Fatalf("Snapshot(%q) = %v, want nil", test.vm, err)
			}

			out := testExp + "_" + test.vm + "__snap1"
			want := []string{
				"vm save " + test.vm + " " + out,
				"vm save",
				"vm save",
				"vm start " + test.vm,
				"shell mkdir -p " + dir,
			}

			for _, ext := range test.exts {
				want = append(want, "shell mv "+images+out+"."+ext+" "+dir+"/"+test.vm+"__snap1."+ext)
			}

			if diff := cmp.Diff(want, fake.changes()); diff != "" {
				t.Errorf("Snapshot(%q) commands (-want +got):\n%s", test.vm, diff)
			}

			if stored.gets != 1 {
				t.Errorf("Snapshot(%q) read the experiment %d times, want 1", test.vm, stored.gets)
			}
		})
	}
}

// Snapshot refuses a firecracker VM with a read-only drive before it changes anything.
//
//nolint:paralleltest // replaces minimega and the store
func TestSnapshotRefusesReadOnlyRoot(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)
	fake.disks = "/phenix/images/root.squashfs,ro"

	err := vm.Snapshot(t.Context(), testExp, fcVM, "snap1", nil, vm.WithSaveTiming(time.Millisecond, time.Minute))
	if !errors.Is(err, vm.ErrReadOnlyRoot) {
		t.Fatalf("Snapshot(%q) = %v, want %v", fcVM, err, vm.ErrReadOnlyRoot)
	}

	if changes := fake.changes(); len(changes) != 0 {
		t.Errorf("Snapshot(%q) sent %q, want no changes", fcVM, changes)
	}
}

// DeleteSnapshot deletes each file that the snapshot of a firecracker VM has. It deletes the two files of a KVM
// snapshot and does not report the others as missing.
//
//nolint:paralleltest // replaces minimega and the store
func TestDeleteSnapshotFiles(t *testing.T) {
	tests := []struct {
		name string
		exts []string // the files of the snapshot
	}{
		{name: "kvm", exts: []string{".state", ".hdd"}},
		{name: "firecracker", exts: []string{".state", ".hdd", ".mem", ".json"}},
		{name: "firecracker with a scratch drive", exts: []string{".state", ".hdd", ".mem", ".json", ".scratch"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			const snap = fcVM + "__snap1"

			useTypedExperiment(t, fcVM, "firecracker", false)
			useFakeMinimega(t, fcVM, "firecracker", fakeHost)

			// another snapshot, whose name starts as snap does
			files := &fakeFiles{snapshots: []string{snap, snap + "0"}, files: file.Files{{Path: snap + "0.mem"}}}

			var want, wantDeleted []string

			for _, ext := range test.exts {
				files.files = append(files.files, file.File{Path: snap + ext})
				want = append(want, snap+ext)
				wantDeleted = append(wantDeleted, testExp+"/files/"+snap+ext)
			}

			useFakeFiles(t, files)

			got, err := vm.DeleteSnapshot(t.Context(), testExp, fcVM, snap)
			if err != nil {
				t.Fatalf("DeleteSnapshot(%q) error = %v, want nil", snap, err)
			}

			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("DeleteSnapshot(%q) (-want +got):\n%s", snap, diff)
			}

			if diff := cmp.Diff(wantDeleted, files.deleted); diff != "" {
				t.Errorf("DeleteSnapshot(%q) deleted files (-want +got):\n%s", snap, diff)
			}
		})
	}
}

// Update stores no settings that topology validation refuses for a firecracker node. It does not validate a KVM node.
//
//nolint:paralleltest // replaces the store
func TestUpdateFirecrackerNode(t *testing.T) {
	tests := []struct {
		name    string
		vmType  string
		image   string
		opt     vm.UpdateOption
		wantErr error
	}{
		{
			name: "qcow2 without a snapshot", vmType: "firecracker", image: "debian.qc2",
			opt: vm.UpdateWithSnapshot(false), wantErr: vm.ErrInvalidSettings,
		},
		{name: "raw without a snapshot", vmType: "firecracker", image: "debian.raw", opt: vm.UpdateWithSnapshot(false)},
		{
			name: "too many CPUs", vmType: "firecracker", image: "debian.raw",
			opt: vm.UpdateWithCPU(33), wantErr: vm.ErrInvalidSettings,
		},
		{name: "a new image", vmType: "firecracker", image: "debian.qc2", opt: vm.UpdateWithDisk("new.qc2")},
		{name: "kvm without a snapshot", vmType: "kvm", image: "debian.qc2", opt: vm.UpdateWithSnapshot(false)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			node := typedNode(fcVM, test.vmType)
			hardware := node["hardware"].(map[string]any) //nolint:forcetypeassert // typedNode's hardware
			hardware["kernel"] = "vmlinux"
			hardware["drives"] = []map[string]any{{"image": test.image}}

			// a node that validation refuses does not hold up the change of another
			invalid := typedNode("other", "firecracker")

			stored := useExperiment(t, "", node, invalid)

			err := vm.Update(vm.UpdateExperiment(testExp), vm.UpdateVM(fcVM), test.opt)
			if !errMatches(err, test.wantErr) {
				t.Errorf("Update(%q) error = %v, want %v", fcVM, err, test.wantErr)
			}

			wantSaved := 1
			if test.wantErr != nil {
				wantSaved = 0
			}

			if got := len(stored.saved); got != wantSaved {
				t.Errorf("Update(%q) experiment saves = %d, want %d", fcVM, got, wantSaved)
			}
		})
	}
}

//nolint:paralleltest // replaces minimega and the store
func TestRestoreChecksSnapshotType(t *testing.T) {
	tests := []struct {
		name    string
		vm      string
		vmType  string
		sidecar bool
		want    []string
		wantErr error
	}{
		{
			name:    "firecracker snapshot on a firecracker VM",
			vm:      fcVM,
			vmType:  "firecracker",
			sidecar: true,
			want: []string{
				"vm config clone fc-vm",
				"vm config uuid " + fakeUUID,
				"clear vm config firecracker-inject",
				"vm config firecracker-restore test-experiment/files/fc-vm__snap1",
				"vm config disk test-experiment/files/fc-vm__snap1.hdd,writeback",
				"vm kill fc-vm",
				"vm flush fc-vm",
				"vm launch firecracker fc-vm",
				"vm launch",
				"vm start fc-vm",
			},
		},
		{
			name:    "kvm snapshot on a firecracker VM",
			vm:      fcVM,
			vmType:  "firecracker",
			wantErr: vm.ErrNotSupported,
		},
		{
			name:    "firecracker snapshot on a kvm VM",
			vm:      kvmVM,
			vmType:  "kvm",
			sidecar: true,
			wantErr: vm.ErrNotSupported,
		},
		{
			name:   "kvm snapshot on a kvm VM",
			vm:     kvmVM,
			vmType: "kvm",
			want: []string{
				"vm config clone kvm-vm",
				"vm config uuid " + fakeUUID,
				"vm config state test-experiment/files/kvm-vm__snap1.state",
				"vm config disk test-experiment/files/kvm-vm__snap1.hdd,writeback",
				"vm kill kvm-vm",
				"vm flush kvm-vm",
				"vm launch kvm kvm-vm",
				"vm launch",
				"vm start kvm-vm",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useTypedExperiment(t, test.vm, test.vmType, true)
			fake := useFakeMinimega(t, test.vm, test.vmType, fakeHost)

			snap := test.vm + "__snap1"
			files := &fakeFiles{
				snapshots: []string{snap},
				files: file.Files{
					{Name: snap + ".hdd", Path: snap + ".hdd"},
					{Name: snap + ".state", Path: snap + ".state"},
				},
			}

			if test.sidecar {
				files.files = append(files.files, file.File{Name: snap + ".json", Path: snap + ".json"})
			}

			useFakeFiles(t, files)

			err := vm.Restore(t.Context(), testExp, test.vm, snap)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("Restore(%q, %q) = %v, want %v", test.vm, snap, err, test.wantErr)
			}

			if diff := cmp.Diff(test.want, fake.changes()); diff != "" {
				t.Errorf("Restore(%q, %q) commands (-want +got):\n%s", test.vm, snap, diff)
			}
		})
	}
}

//nolint:paralleltest // replaces minimega and the store
func TestOpticalDiscNotSupportedForFirecracker(t *testing.T) {
	useTypedExperiment(t, fcVM, "firecracker", true)
	fake := useFakeMinimega(t, fcVM, "firecracker", fakeHost)

	if err := vm.ChangeOpticalDisc(t.Context(), testExp, fcVM, "/phenix/images/test.iso"); !errors.Is(err, vm.ErrNotSupported) {
		t.Errorf("ChangeOpticalDisc(%q) = %v, want %v", fcVM, err, vm.ErrNotSupported)
	}

	if err := vm.EjectOpticalDisc(t.Context(), testExp, fcVM); !errors.Is(err, vm.ErrNotSupported) {
		t.Errorf("EjectOpticalDisc(%q) = %v, want %v", fcVM, err, vm.ErrNotSupported)
	}

	if got := fake.changes(); len(got) != 0 {
		t.Errorf("optical disc commands = %q, want none", got)
	}
}

//nolint:paralleltest // replaces minimega and the store
func TestListAndGetSetVMType(t *testing.T) {
	tests := []struct {
		name     string
		topology string
		running  bool
		vms      mm.VMs
		want     string
	}{
		{
			name:     "stopped experiment uses the topology",
			topology: "firecracker",
			want:     "firecracker",
		},
		{
			name:     "topology without a type is kvm",
			topology: "",
			want:     "kvm",
		},
		{
			name:     "running experiment uses minimega",
			topology: "kvm",
			running:  true,
			vms:      mm.VMs{{Name: fcVM, Running: true, VMType: "firecracker"}},
			want:     "firecracker",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useTypedExperiment(t, fcVM, test.topology, test.running)

			useMM(t, &fakeMM{vms: test.vms})

			vms, err := vm.List(t.Context(), testExp)
			if err != nil {
				t.Fatalf("List(%q) = %v, want nil", testExp, err)
			}

			if len(vms) != 1 {
				t.Fatalf("List(%q) returned %d VMs, want 1", testExp, len(vms))
			}

			if got := vms[0].VMType; got != test.want {
				t.Errorf("List(%q)[0].VMType = %q, want %q", testExp, got, test.want)
			}

			got, err := vm.Get(t.Context(), testExp, fcVM)
			if err != nil {
				t.Fatalf("Get(%q) = %v, want nil", fcVM, err)
			}

			if got.VMType != test.want {
				t.Errorf("Get(%q).VMType = %q, want %q", fcVM, got.VMType, test.want)
			}
		})
	}
}
