package vm

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"phenix/api/experiment"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/util/file"
	"phenix/util/mm"
	"phenix/util/mm/mmcli"
)

// CheckTarget reads the experiment expName and checks that its topology has the VM vmName, unless vmName is "", and,
// if running is set, that the experiment runs. Its error wraps the store's error when the experiment cannot be read, mm.ErrVMNotFound
// when the topology does not have the VM, and ErrExperimentNotRunning when the experiment must run and does not.
func CheckTarget(expName, vmName string, running bool) (*types.Experiment, error) {
	exp, err := experiment.Get(expName)
	if err != nil {
		return nil, fmt.Errorf("getting experiment %s: %w", expName, err)
	}

	if topo := exp.Spec.Topology(); vmName != "" && (topo == nil || topo.FindNodeByName(vmName) == nil) {
		return nil, &mm.VMNotFoundError{Err: fmt.Errorf("VM %s not found in experiment %s", vmName, expName)}
	}

	if running && !exp.Running() {
		return nil, fmt.Errorf("experiment %s: %w", expName, ErrExperimentNotRunning)
	}

	return exp, nil
}

// checkSnapshotFlag returns an error wrapping ErrSnapshotDisabled when row, the VM's `vm info` row, says that minimega
// writes to the VM's disk in place.
func checkSnapshotFlag(vmName string, row map[string]string) error {
	if row["snapshot"] == "false" {
		return fmt.Errorf("VM %s: %w", vmName, ErrSnapshotDisabled)
	}

	return nil
}

// checkOneDisk returns an error wrapping ErrMultipleDisks when row, the VM's `vm info` row, lists more than one disk.
func checkOneDisk(vmName string, row map[string]string) error {
	// minimega separates the disks with spaces (see mm.GetVMInfo)
	if n := len(strings.Fields(row["disks"])); n > 1 {
		return fmt.Errorf("VM %s has %d disks: %w", vmName, n, ErrMultipleDisks)
	}

	return nil
}

// checkVMDisks returns the path of the image that the VM vmName of the experiment expName runs on. It returns an error
// wrapping ErrMultipleDisks when minimega lists more than one disk for the VM, an error wrapping ErrSnapshotDisabled
// when its snapshot flag is not set, or the error of the listing.
func checkVMDisks(ctx context.Context, expName, vmName string) (string, error) {
	row, err := vmDisksRow(ctx, expName, vmName)
	if err != nil || row == nil {
		return "", err
	}

	if err := checkSnapshotFlag(vmName, row); err != nil {
		return "", err
	}

	// minimega writes a disk as <path>[,<interface>][,<cache>]
	path, _, _ := strings.Cut(row["disks"], ",")

	return path, checkOneDisk(vmName, row)
}

// vmDisksRow returns the disks, snapshot and cdrom columns of the `vm info` row of the VM vmName of the experiment expName, or
// nil when minimega does not have the VM.
func vmDisksRow(ctx context.Context, expName, vmName string) (map[string]string, error) {
	cmd := mmcli.NewNamespacedCommand(expName)
	cmd.Command = vmInfoCmd
	cmd.Columns = []string{"disks", "snapshot", "cdrom"}
	cmd.Filters = []string{"name=" + vmName}

	rows, err := mmcli.RunTabularCheckedContext(ctx, cmd, nil)
	if err != nil {
		return nil, fmt.Errorf("getting disks of VM %s: %w", vmName, err)
	}

	if len(rows) == 0 {
		return nil, nil //nolint:nilnil // minimega does not have the VM
	}

	return rows[0], nil
}

// HasDisk reports whether the VM vmName of exp has the image at path, relative to the minimega files directory or
// absolute, already: the topology gives it to one of the VM's drives or to its CD-ROM, or exp runs and the VM runs on
// it now. For the first disk, that is also the image that minimega gives as its backing file, which GetFor returns as
// the disk of the VM. It leaves out the backing file of a file of an experiment, which users can upload, unless phenix
// wrote that file for a snapshot. A read of minimega that fails is an error, not an image that the VM does not have.
func HasDisk(ctx context.Context, exp *types.Experiment, vmName, path string) (bool, error) {
	var node ifaces.NodeSpec
	if topo := exp.Spec.Topology(); topo != nil {
		node = topo.FindNodeByName(vmName)
	}

	if node == nil {
		return false, &mm.VMNotFoundError{Err: fmt.Errorf("VM %s not found in experiment %s", vmName, exp.Metadata.Name)}
	}

	path = mm.GetMMFullPath(path)
	is := func(image string) bool { return image != "" && mm.GetMMFullPath(image) == path }

	if is(node.Advanced()["cdrom"]) ||
		slices.ContainsFunc(node.Hardware().Drives(), func(d ifaces.NodeDrive) bool { return is(d.Image()) }) {
		return true, nil
	}

	if !exp.Running() {
		return false, nil
	}

	row, err := vmDisksRow(ctx, exp.Metadata.Name, vmName)
	if err != nil {
		return false, err
	}

	if is(row["cdrom"]) {
		return true, nil
	}

	current := ""

	for i, spec := range strings.Fields(row["disks"]) {
		image, _, _ := strings.Cut(spec, ",")
		if is(image) {
			return true, nil
		}

		if i == 0 {
			current = image
		}
	}

	if current == "" || (experimentFiles(mm.GetMMFullPath(current)) != "" && !file.IsSnapshotFile(current)) {
		return false, nil
	}

	details, obs := mm.GetVMInfoObserved(mm.NS(exp.Metadata.Name), mm.VMName(vmName), mm.Context(ctx))
	if err := cmp.Or(obs.Err, ctx.Err()); err != nil {
		return false, fmt.Errorf("getting details of VM %s: %w", vmName, err)
	}

	if len(details) != 1 {
		return false, nil
	}

	if err := details[0].DiskErr; err != nil {
		return false, fmt.Errorf("getting the backing file of the disk of VM %s: %w", vmName, err)
	}

	return is(details[0].Disk), nil
}
