package vm

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"phenix/api/disk"
	"phenix/api/experiment"
	"phenix/util/file"
	"phenix/util/mm"
	"phenix/util/mm/mmcli"
)

// maxSnapshotChain is how many files of experiments checkSnapshotDisk follows from one snapshot disk.
const maxSnapshotChain = 64

// snapshotFormat is the image format of the disk of each snapshot.
const snapshotFormat = "qcow2"

// snapshotFormats are the image formats, as qemu-img names them, that checkSnapshotDisk follows. Others, such as vmdk,
// can name more files than their backing file.
var snapshotFormats = []string{snapshotFormat, "raw"} //nolint:gochecknoglobals // constant

// snapshotFile is a file of an experiment that a snapshot disk uses, and the format to read it as, "" when the image
// that uses it does not give one.
type snapshotFile struct {
	path, format string
}

// snapshotImage is the part of `qemu-img info --output=json` that checkSnapshotDisk reads.
type snapshotImage struct {
	Format         string `json:"format"`
	Backing        string `json:"backing-filename"`
	FullBacking    string `json:"full-backing-filename"`
	BackingFormat  string `json:"backing-filename-format"`
	FormatSpecific struct {
		Data struct {
			DataFile string `json:"data-file"`
		} `json:"data"`
	} `json:"format-specific"`
}

// checkSnapshotDisk returns an error wrapping ErrUnsafeSnapshot unless the disk of the snapshot snap uses only files
// that a snapshot made by phenix can use. A backing file must be a disk of the experiment's topology, current (the image
// that the VM runs on now) or its backing file parent, an image that the disk actions manage (see disk.Resolve), or
// another snapshot disk of the same experiment. Users can upload to the files directory of an experiment, so the backing
// file of a file there is checked too, and parent is not accepted for a current there. A VM can use any other accepted
// image as it is.
//
// minimega can copy the disk from any node, so this checks the copy on each node that has one. It opens no file before
// it accepts its path.
func checkSnapshotDisk(ctx context.Context, expName, snap, current, parent string) error {
	exp, err := experiment.Get(expName)
	if err != nil {
		return fmt.Errorf("getting experiment %s: %w", expName, err)
	}

	allowed := []string{filepath.Clean(current)}
	if experimentFiles(current) == "" {
		allowed = append(allowed, parent)
	}

	for _, node := range exp.Spec.Topology().Nodes() {
		for _, drive := range node.Hardware().Drives() {
			allowed = append(allowed, mm.GetMMFullPath(drive.Image()))
		}
	}

	chain := []snapshotFile{{path: mm.GetMMFullPath(expName + "/files/" + snap + ".hdd"), format: snapshotFormat}}

	for i := 0; i < len(chain); i++ {
		if i == maxSnapshotChain {
			return fmt.Errorf("%w: it uses more than %d files", ErrUnsafeSnapshot, maxSnapshotChain)
		}

		hosts, err := fileHosts(ctx, chain[i].path)
		if err != nil {
			return err
		}

		if len(hosts) == 0 {
			if i == 0 {
				return ErrSnapshotNotFound
			}

			return fmt.Errorf("%w: no cluster node has %s", ErrUnsafeSnapshot, chain[i].path)
		}

		for _, host := range hosts {
			backing, format, err := snapshotBacking(ctx, host, chain[i])
			if err != nil {
				return err
			}

			_, unmanaged := disk.Resolve(backing)
			named := slices.Contains(allowed, backing)
			dir := experimentFiles(backing)
			snapshot := file.IsSnapshotFile(backing) && dir == experimentFiles(chain[i].path)

			switch {
			case backing == "":
			case dir != "" && (named || snapshot):
				next, err := nextSnapshotFile(backing, format)
				if err != nil {
					return err
				}

				if !slices.Contains(chain, next) {
					chain = append(chain, next)
				}
			case named, unmanaged == nil:
			default:
				return fmt.Errorf("%w: %s uses %q, which is not a disk of the VM or the topology, another snapshot, or an image "+
					"in %s; if you trust that image, redeploy the VM with it, then restore the snapshot",
					ErrUnsafeSnapshot, chain[i].path, backing, mm.GetMMFullPath(""))
			}
		}
	}

	return nil
}

// experimentFiles returns the files directory of the experiment, any one, that has the file at path, or "" for a path
// outside such a directory.
func experimentFiles(path string) string {
	root := mm.GetMMFullPath("")
	if !file.WithinDir(root, path) {
		return ""
	}

	rel, err := filepath.Rel(root, path)
	if err != nil {
		return ""
	}

	const depth = 3 // <experiment>/files/<file>

	parts := strings.SplitN(rel, "/", depth)
	if len(parts) < depth || parts[1] != "files" {
		return ""
	}

	return filepath.Join(root, parts[0], parts[1])
}

// nextSnapshotFile returns the experiment's file at path, for which the image that uses it gives format. It returns an
// error wrapping ErrUnsafeSnapshot for a format that checkSnapshotDisk does not follow.
func nextSnapshotFile(path, format string) (snapshotFile, error) {
	if format != "" && !slices.Contains(snapshotFormats, format) {
		return snapshotFile{}, fmt.Errorf("%w: %s has the format %q", ErrUnsafeSnapshot, path, format)
	}

	if file.IsSnapshotFile(path) {
		format = snapshotFormat
	}

	return snapshotFile{path: path, format: format}, nil
}

// snapshotBacking returns the absolute path of the backing file of the image from on host, or "", and the format that
// the image gives for it. It returns an error wrapping ErrUnsafeSnapshot for an image that can use other files.
func snapshotBacking(ctx context.Context, host string, from snapshotFile) (string, string, error) {
	path := from.path
	cmd := "qemu-img info --force-share --output=json "

	// for some formats, such as vmdk, qemu-img opens the files that the image names
	if from.format != "" {
		cmd += "-f " + from.format + " "
	}

	resp, err := mm.MeshShellRead(ctx, host, cmd+path)
	if err != nil {
		return "", "", fmt.Errorf("getting image info for %s on %s: %w", path, host, err)
	}

	var image snapshotImage

	if err := json.Unmarshal([]byte(resp), &image); err != nil {
		return "", "", fmt.Errorf("parsing image info for %s on %s: %w", path, host, err)
	}

	if !slices.Contains(snapshotFormats, image.Format) {
		return "", "", fmt.Errorf("%w: %s has the format %q", ErrUnsafeSnapshot, path, image.Format)
	}

	if data := image.FormatSpecific.Data.DataFile; data != "" {
		return "", "", fmt.Errorf("%w: %s keeps its data in another file, %q", ErrUnsafeSnapshot, path, data)
	}

	name := cmp.Or(image.FullBacking, image.Backing)
	if name == "" {
		return "", "", nil
	}

	if !filepath.IsAbs(name) {
		return "", "", fmt.Errorf("%w: %s uses %q, which is not the path of a file", ErrUnsafeSnapshot, path, name)
	}

	backing, err := cleanPathOn(ctx, host, name)

	return backing, image.BackingFormat, err
}

// fileHosts returns the cluster nodes that have the file at path, which is in the minimega files directory.
func fileHosts(ctx context.Context, path string) ([]string, error) {
	if err := disk.ValidateMinimegaPath(path); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsafeSnapshot, err)
	}

	rel, err := filepath.Rel(mm.GetMMFullPath(""), path)
	if err != nil {
		return nil, fmt.Errorf("naming %s in the minimega files directory: %w", path, err)
	}

	var hosts []string

	for _, list := range []struct {
		line    mmcli.ReadLine
		command string
	}{
		{mmcli.MeshRead, "mesh send all file list " + rel},
		{mmcli.HeadRead, "file list " + rel},
	} {
		cmd := mmcli.NewCommand()
		cmd.Command = list.command

		rows, err := mmcli.RunTabularReadOnlyChecked(ctx, list.line, cmd, nil)
		if err != nil {
			return nil, fmt.Errorf("listing %s: %w", rel, err)
		}

		for _, row := range rows {
			if !slices.Contains(hosts, row["host"]) {
				hosts = append(hosts, row["host"])
			}
		}
	}

	return hosts, nil
}

// cleanPathOn returns name, the absolute path that an image on host gives for its backing file, without the ".."
// segments that minimega writes when it runs without -abssnapshot. It returns an error wrapping ErrUnsafeSnapshot when
// a symlink on host makes the clean path a different file.
func cleanPathOn(ctx context.Context, host, name string) (string, error) {
	clean := filepath.Clean(name)
	if clean == name {
		return name, nil
	}

	if err := disk.ValidateMinimegaPath(name); err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnsafeSnapshot, err)
	}

	resp, err := mm.MeshShellRead(ctx, host, fmt.Sprintf("realpath -m %s %s", name, clean))
	if err != nil {
		return "", fmt.Errorf("resolving %s on %s: %w", name, host, err)
	}

	if got, want, ok := strings.Cut(resp, "\n"); !ok || got != want {
		return "", fmt.Errorf("%w: %s on %s is not the file %s", ErrUnsafeSnapshot, name, host, clean)
	}

	return clean, nil
}
