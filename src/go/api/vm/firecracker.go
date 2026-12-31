package vm

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-multierror"

	"phenix/api/experiment"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	v1 "phenix/types/version/v1"
	"phenix/util/common"
	"phenix/util/file"
	"phenix/util/firecracker"
	"phenix/util/mm"
	"phenix/util/mm/mmcli"
	"phenix/util/plog"
)

var (
	// ErrNotSupported is wrapped by the error of a VM operation that does not
	// apply to the VM's type.
	ErrNotSupported = errors.New("not supported")

	// ErrInvalidSettings wraps why Update rejected the new settings of a
	// firecracker VM.
	ErrInvalidSettings = errors.New("invalid VM settings")
)

const (
	// snapshotMemoryExt and snapshotScratchExt are the extensions of the guest
	// memory and the scratch drive in the snapshot of a firecracker VM.
	snapshotMemoryExt  = "mem"
	snapshotScratchExt = "scratch"

	// snapshotSidecarExt is the extension of the file that vm save writes next
	// to the snapshot of a firecracker VM. A snapshot without it is a KVM
	// snapshot.
	snapshotSidecarExt = "json"
	taskPollInterval   = 1 * time.Second
	percent            = 100
)

// NotSupportedError returns the error for an operation that a firecracker VM
// does not support. It wraps ErrNotSupported.
func NotSupportedError(op string) error {
	return fmt.Errorf("%s is %w for firecracker VMs", op, ErrNotSupported)
}

// NodeVMType returns the minimega VM type of a topology node: kvm when the node
// does not set one.
func NodeVMType(node ifaces.NodeSpec) string {
	return cmp.Or(node.General().VMType(), mm.DefaultVMType)
}

// lookupVMType returns the minimega VM type of the topology node vmName. It
// reads the experiment from the store and sends no minimega command.
func lookupVMType(expName, vmName string) (string, error) {
	exp, err := experiment.Get(expName)
	if err != nil {
		return "", fmt.Errorf("getting experiment %s: %w", expName, err)
	}

	node := exp.Spec.Topology().FindNodeByName(vmName)
	if node == nil {
		return mm.DefaultVMType, nil
	}

	return NodeVMType(node), nil
}

// refuseFirecracker returns the not-supported error for op when vmName is a
// firecracker VM.
func refuseFirecracker(expName, vmName, op string) error {
	vmType, err := lookupVMType(expName, vmName)
	if err != nil {
		return err
	}

	if vmType == firecracker.VMType {
		return NotSupportedError(op)
	}

	return nil
}

// validateFirecrackerNode returns an error wrapping ErrInvalidSettings when
// topology validation refuses node, a firecracker VM of an experiment with the
// default bridge. It checks no node of another type.
func validateFirecrackerNode(node ifaces.NodeSpec, bridge string) error {
	spec, ok := node.(*v1.Node)
	if !ok || NodeVMType(node) != firecracker.VMType {
		return nil
	}

	topology := v1.TopologySpec{NodesF: []*v1.Node{spec}} //nolint:exhaustruct // partial initialization

	err := topology.Init(bridge)
	if err == nil {
		return nil
	}

	// the text of a list of one error has line breaks
	var list *multierror.Error
	if errors.As(err, &list) && len(list.Errors) == 1 {
		err = list.Errors[0]
	}

	return fmt.Errorf("%w: %w", ErrInvalidSettings, err)
}

// hasScratchDrive reports whether the topology of exp gives the VM vmName a
// scratch drive. minimega's vm info does not show one.
func hasScratchDrive(exp *types.Experiment, vmName string) (bool, error) {
	size, err := firecracker.ParseSize(exp.Spec.Topology().FindNodeByName(vmName).Hardware().Scratch())
	if err != nil {
		return false, fmt.Errorf("getting scratch drive of VM %s: %w", vmName, err)
	}

	return size > 0, nil
}

// waitForState polls the state of a VM once a second until it is state, and
// reports false when timeout passes first.
func waitForState(expName, vmName, state string, timeout time.Duration) bool {
	after := time.After(timeout)

	for {
		select {
		case <-after:
			return false
		default:
			time.Sleep(1 * time.Second)

			current, _ := mm.GetVMState(mm.NS(expName), mm.VMName(vmName))
			if current == state {
				return true
			}
		}
	}
}

// waitForTask polls a minimega command that, with no arguments, shows the
// progress of a VM task in the table format of vm save (vm export-disk, vm
// memory-dump). It gives the percent complete to progress and returns when the
// task of the VM is completed, or with an error when it outlasts timeout.
func waitForTask(expName, vmName, command string, timeout time.Duration, progress func(float64)) error {
	cmd := mmcli.NewNamespacedCommand(expName)
	cmd.Command = command
	cmd.Columns = []string{"name", "status", "complete (%)"}
	cmd.Filters = []string{"name=" + vmName}

	deadline := time.Now().Add(timeout)

	for {
		time.Sleep(taskPollInterval)

		rows := mmcli.RunTabular(cmd)
		if len(rows) == 0 {
			return fmt.Errorf("no %s status for VM %s", command, vmName)
		}

		status := rows[0]["status"]

		if status == statusCompleted {
			return nil
		}

		if strings.Contains(status, "fail") || strings.Contains(status, "error") {
			return fmt.Errorf("%s for VM %s: %s", command, vmName, status)
		}

		done, _ := strconv.ParseFloat(rows[0]["complete (%)"], 64)
		progress(done)

		if time.Now().After(deadline) {
			return fmt.Errorf("%s for VM %s did not complete within %s", command, vmName, timeout)
		}
	}
}

// restartFirecracker cold restarts a firecracker VM, which has no reset: it
// kills the VM and starts it again from QUIT. ctx is checked until the kill is
// sent; from then on, it goes on whatever ctx says.
func restartFirecracker(ctx context.Context, expName, vmName string) error {
	cmd := mmcli.NewNamespacedCommand(expName)
	cmd.Command = "vm kill " + vmName

	if err := mmcli.ErrorResponse(mmcli.RunContext(ctx, cmd)); err != nil {
		return fmt.Errorf("killing VM %s in experiment %s: %w", vmName, expName, err)
	}

	if !waitForState(expName, vmName, vmStateQuit, shutdownTimeout) {
		return fmt.Errorf("VM %s in experiment %s did not stop within %v", vmName, expName, shutdownTimeout)
	}

	if err := mm.StartVM(mm.NS(expName), mm.VMName(vmName)); err != nil {
		return fmt.Errorf("starting VM %s in experiment %s: %w", vmName, expName, err)
	}

	return nil
}

// resetFirecrackerDisk makes the disk of a firecracker VM again from its image
// with minimega's vm reset-disk, which needs the VM in QUIT or ERROR. minimega
// refuses to kill a VM in ERROR. status is the VM's vm info row, after the
// checks of CheckResetDiskState.
func resetFirecrackerDisk(expName, vmName string, status map[string]string) error {
	if state := status["state"]; state != vmStateQuit && state != vmStateError {
		if state == vmStateRunning || state == vmStatePaused {
			err := StopCaptures(context.Background(), expName, vmName)
			if err != nil && !errors.Is(err, ErrNoCaptures) {
				return fmt.Errorf("stopping captures for VM %s in experiment %s: %w", vmName, expName, err)
			}
		}

		cmd := mmcli.NewNamespacedCommand(expName)
		cmd.Command = "vm kill " + vmName

		if err := mmcli.ErrorResponse(mmcli.Run(cmd)); err != nil {
			return fmt.Errorf("killing VM %s in experiment %s: %w", vmName, expName, err)
		}

		if !waitForState(expName, vmName, vmStateQuit, shutdownTimeout) {
			return fmt.Errorf("VM %s in experiment %s did not stop within %v", vmName, expName, shutdownTimeout)
		}
	}

	cmd := mmcli.NewNamespacedCommand(expName)
	cmd.Command = "vm reset-disk " + vmName

	if err := mmcli.ErrorResponse(mmcli.Run(cmd)); err != nil {
		return fmt.Errorf("resetting disk for VM %s in experiment %s: %w", vmName, expName, err)
	}

	if err := mm.StartVM(mm.NS(expName), mm.VMName(vmName)); err != nil {
		return fmt.Errorf("starting VM %s in experiment %s: %w", vmName, expName, err)
	}

	return nil
}

// exportFirecrackerDisk writes the disk of a firecracker VM to out as a qcow2
// image with minimega's vm export-disk, then makes the image available on
// every cluster node. It replaces an image out that exists, as a commit of a KVM
// VM does. The VM keeps its state. It returns out relative to the phenix images
// directory. Unsent minimega commands give up once ctx is done, until the export
// starts; after that it ignores ctx.
func exportFirecrackerDisk(ctx context.Context, expName, vmName, out string, cb func(float64)) (string, error) {
	cmd := mmcli.NewNamespacedCommand(expName)
	cmd.Command = vmInfoCmd
	cmd.Columns = []string{"host", "name"}
	cmd.Filters = []string{"name=" + vmName}

	status := mmcli.RunTabularContext(ctx, cmd)
	if len(status) == 0 {
		if err := ctx.Err(); err != nil {
			return "", fmt.Errorf("getting VM %s: %w", vmName, err)
		}

		return "", &mm.VMNotFoundError{Err: errors.New("vm not found")}
	}

	rel, _ := filepath.Rel(common.PhenixBase+"/images/", out)

	exists, err := file.AnyFileExists([]string{rel})
	if err != nil {
		return "", fmt.Errorf("checking for image %s: %w", rel, err)
	}

	export := diskExport{exp: expName, vm: vmName, host: status[0]["host"], cb: cb}

	if exists {
		err = export.replace(ctx, rel)
	} else {
		err = export.toHeadnode(ctx, rel)
	}

	if err != nil {
		return "", err
	}

	if err := file.SyncFile(rel); err != nil {
		return "", fmt.Errorf("syncing new backing image across cluster: %w", err)
	}

	return rel, nil
}

// diskExport is an export of the disk of the firecracker VM vm, which runs on
// host. It reports its progress to cb, if set.
type diskExport struct {
	exp, vm, host string
	cb            func(float64)
}

// toHeadnode exports the disk to the new image rel, a path relative to the
// phenix images directory, on the VM's node and on the headnode. ctx is checked
// until the export starts.
func (e diskExport) toHeadnode(ctx context.Context, rel string) error {
	cmd := mmcli.NewNamespacedCommand(e.exp)
	cmd.Command = fmt.Sprintf("vm export-disk %s %s/images/%s qcow2", e.vm, common.PhenixBase, rel)
	// minimega can copy the disk before it answers: a timeout gives the command
	// its own connection, as in dumpFirecrackerMemory
	cmd.Timeout = taskTimeout

	if err := mmcli.ErrorResponse(mmcli.RunContext(ctx, cmd)); err != nil {
		return fmt.Errorf("starting disk export for VM %s: %w", e.vm, err)
	}

	err := waitForTask(e.exp, e.vm, "vm export-disk", taskTimeout, func(done float64) {
		if e.cb != nil {
			e.cb(done / percent)
		}
	})
	if err != nil {
		return fmt.Errorf("exporting disk for VM %s: %w", e.vm, err)
	}

	if mm.IsHeadnode(e.host) {
		return nil
	}

	headnode, _ := os.Hostname()

	if err := file.CopyFile(rel, headnode, nil); err != nil {
		return fmt.Errorf("pulling exported disk to headnode: %w", err)
	}

	return nil
}

// replace is toHeadnode for an image rel that a cluster node has already.
// minimega does not export to a file that exists, and its file get keeps one,
// so replace exports to a temporary file, removes the old image from the other
// nodes, and moves the temporary file to rel on the headnode. A failed export
// keeps the old image. A later failure keeps the temporary file, as the old
// image can be gone, and names it in the error.
func (e diskExport) replace(ctx context.Context, rel string) error {
	var (
		tmp    = rel + ".tmp-" + rand.Text()
		images = common.PhenixBase + "/images/"
	)

	if err := e.toHeadnode(ctx, tmp); err != nil {
		e.remove(images + tmp)

		return err
	}

	// before the move, as the nodes can share the images directory
	cmd := mmcli.NewCommand()
	cmd.Command = "mesh send all shell rm -f " + images + rel

	if err := mmcli.ErrorResponse(mmcli.Run(cmd)); err != nil {
		return fmt.Errorf("removing the old image %s from cluster nodes (the new image is %s): %w", rel, images+tmp, err)
	}

	// -T fails when rel is a folder, in place of moving the image into it
	if err := mm.MeshShell("", fmt.Sprintf("mv -T %s %s", images+tmp, images+rel)); err != nil {
		return fmt.Errorf("replacing image %s (the new image is %s): %w", rel, images+tmp, err)
	}

	e.remove(images + tmp)

	return nil
}

// remove removes the temporary file path from the headnode and the VM's node.
// It logs a file it cannot remove.
func (e diskExport) remove(path string) {
	hosts := []string{""}
	if !mm.IsHeadnode(e.host) {
		hosts = append(hosts, e.host)
	}

	for _, host := range hosts {
		if err := mm.MeshShell(host, "rm -f "+path); err != nil {
			plog.Warn(plog.TypeSystem, "removing exported disk", "exp", e.exp, "vm", e.vm, "path", path, "err", err)
		}
	}
}

// dumpFirecrackerMemory writes an ELF dump of the memory of a firecracker VM
// to out with minimega's vm memory-dump. The dump does not start once ctx is
// done; after it starts, it ignores ctx and gives up after timing.timeout.
func dumpFirecrackerMemory(
	ctx context.Context, expName, vmName, out string, cb func(string), timing dumpTiming,
) error {
	report := func(s string) {
		if cb != nil {
			cb(s)
		}
	}

	cmd := mmcli.NewNamespacedCommand(expName)
	cmd.Command = fmt.Sprintf("vm memory-dump %s %s elf", vmName, out)
	// minimega answers after it writes the guest memory: a timeout gives the
	// command its own connection, so the shared one stays free
	cmd.Timeout = timing.timeout

	if err := mmcli.ErrorResponse(mmcli.RunContext(ctx, cmd)); err != nil {
		return fmt.Errorf("starting memory snapshot for VM %s: %w", vmName, err)
	}

	err := waitForTask(expName, vmName, "vm memory-dump", timing.timeout, func(done float64) {
		report(strconv.FormatFloat(done/percent, 'f', -1, 64))
	})
	if err != nil {
		report(statusFailed)

		return fmt.Errorf("creating memory snapshot for VM %s: %w", vmName, err)
	}

	report(statusCompleted)

	return nil
}

// checkSnapshotType refuses to restore a snapshot on a VM of the other type. A
// firecracker snapshot has a sidecar file and a KVM snapshot does not.
func checkSnapshotType(expName, vmName, snap string, firecrackerVM bool) error {
	files, err := file.GetExperimentFiles(expName, "")
	if err != nil {
		return fmt.Errorf("getting experiment files: %w", err)
	}

	var (
		sidecar    = snap + "." + snapshotSidecarExt
		hasSidecar bool
	)

	for _, f := range files {
		if f.Path == sidecar {
			hasSidecar = true

			break
		}
	}

	switch {
	case firecrackerVM && !hasSidecar:
		return fmt.Errorf(
			"snapshot %s is a KVM snapshot: restoring it on firecracker VM %s is %w",
			snap, vmName, ErrNotSupported,
		)
	case !firecrackerVM && hasSidecar:
		return fmt.Errorf(
			"snapshot %s is a firecracker snapshot: restoring it on VM %s is %w",
			snap, vmName, ErrNotSupported,
		)
	}

	return nil
}
