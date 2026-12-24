package disk

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"phenix/util/mm"
)

// DiskFiles defines disk API functions. The package's functions check every
// path before calling them (see Resolve), so the actions only receive cleaned
// absolute paths inside the minimega files directory.
type DiskFiles interface {
	// Get list of VM disk images, container filesystems, ISOs, and the other
	// images topologies name (see GetImages).
	// Looks in the minimega files directory and its folders, plus any images
	// that expName references; if expName is empty, will check all known
	// experiments.
	GetImages(expName string) ([]Details, error)
	// Gets a single image
	GetImage(path string) (Details, error)

	// commits a qcow2. This writes the contents of the disk at `path` to its backing file.
	CommitDisk(path string) error
	// creates a snapshot `dst` of the disk at `src`. `dst` will then be a new image backed by `src`
	SnapshotDisk(src, dst string) error
	// rebases disk at `src` onto `dst`. Any difference between the old backing file and `dst` is written to `src`
	// when `unsafe` is true, will only change the reference to the backing file rather than actually moving contents
	// dst can be left blank to make `src` into an independent image, unless `unsafe` is true
	RebaseDisk(src, dst string, unsafe bool) error
	// resizes the specified disk.
	// size is suffixed with one of "K,M,G,T,P,E" and can be absolute or relative with a +/-
	// for example: "50G" or "-500M"
	ResizeDisk(src, size string) error

	// makes a copy of `src` at `dst`, a new file.
	CloneDisk(src, dst string) error
	// renames `src` to `dst`, which must not exist.
	// Note that if this image backs others, they will need to be rebased to the new name (can use unsafe)
	RenameDisk(src, dst string) error
	// deletes `src`. It does not check what uses the image: the package's DeleteDisk does.
	// Note that if this image backs others, they will become invalid
	DeleteDisk(src string) error
}

var DefaultDiskFiles DiskFiles = new(MMDiskFiles) //nolint:gochecknoglobals // default implementation

// GetImages lists the disk images: those under the minimega files directory
// at any depth (except in the folders Resolve refuses), the images the
// experiment expName (or, when it is "", every experiment) names wherever
// they are, and the images backing any of them.
func GetImages(expName string) ([]Details, error) {
	return DefaultDiskFiles.GetImages(expName)
}

// GetImage inspects the image at path, relative to the minimega files
// directory or absolute, which must be a regular file.
func GetImage(path string) (Details, error) {
	path = mm.GetMMFullPath(path)

	if err := requireFile(path); err != nil {
		return Details{}, err
	}

	return DefaultDiskFiles.GetImage(path)
}

// CommitDisk writes the image at path into its backing image. Both must be
// images the disk actions act on (see Resolve).
func CommitDisk(path string) error {
	path, _, err := CheckCommitDisk(path)
	if err != nil {
		return err
	}

	return DefaultDiskFiles.CommitDisk(path)
}

// CheckCommitDisk checks a commit of the image at path as CommitDisk does,
// without the commit. It returns the resolved path and the backing image
// that the commit writes.
func CheckCommitDisk(path string) (string, string, error) {
	path, err := minimegaImage(path)
	if err != nil {
		return "", "", err
	}

	info, err := DefaultDiskFiles.GetImage(path)
	if err != nil {
		return "", "", err
	}

	if err := info.Refusal(); err != nil {
		return "", "", err
	}

	if len(info.BackingImages) == 0 {
		return "", "", fmt.Errorf("image %s has no backing image to commit to", path)
	}

	if _, err := Resolve(info.BackingImages[0]); err != nil {
		return "", "", fmt.Errorf("committing into the backing image: %w", err)
	}

	// qemu reads the image and writes its backing image
	const imageAndBacking = 2

	if err := confined(path, imageAndBacking); err != nil {
		return "", "", err
	}

	return path, info.BackingImages[0], nil
}

func SnapshotDisk(src, dst string) error {
	src, err := minimegaImage(src)
	if err != nil {
		return err
	}

	dst, err = newImage(dst)
	if err != nil {
		return err
	}

	return DefaultDiskFiles.SnapshotDisk(src, dst)
}

// RebaseDisk rebases the image at src onto the image at dst, or makes it
// independent when dst is "". Unless unsafe, qemu writes into src what it
// reads from both backing chains, so both must stay in the files directory.
// An unsafe rebase needs a dst: without one, src would lose the data that only
// its backing chain holds.
func RebaseDisk(src, dst string, unsafe bool) error {
	src, dst, err := CheckRebaseDisk(src, dst, unsafe)
	if err != nil {
		return err
	}

	return DefaultDiskFiles.RebaseDisk(src, dst, unsafe)
}

// CheckRebaseDisk checks a rebase as RebaseDisk does, without the rebase. It
// returns the resolved paths of src and dst ("" stays "").
func CheckRebaseDisk(src, dst string, unsafe bool) (string, string, error) {
	src, err := minimegaImage(src)
	if err != nil {
		return "", "", err
	}

	if unsafe && dst == "" {
		return "", "", fmt.Errorf("%w: give a new backing image, or copy the data too", ErrLosesData)
	}

	if dst != "" {
		if dst, err = minimegaImage(dst); err != nil {
			return "", "", err
		}
	}

	for _, image := range []string{src, dst} {
		if !unsafe && image != "" {
			if err := confined(image, -1); err != nil {
				return "", "", err
			}
		}
	}

	return src, dst, nil
}

// ResizeDisk resizes the image at src, which must keep its data in itself.
func ResizeDisk(src, size string) error {
	src, err := CheckResizeDisk(src)
	if err != nil {
		return err
	}

	return DefaultDiskFiles.ResizeDisk(src, size)
}

// CheckResizeDisk checks a resize of the image at src as ResizeDisk does,
// without the resize, and returns the resolved path.
func CheckResizeDisk(src string) (string, error) {
	src, err := minimegaImage(src)
	if err != nil {
		return "", err
	}

	if err := confined(src, 1); err != nil {
		return "", err
	}

	return src, nil
}

func CloneDisk(src, dst string) error {
	src, err := Resolve(src)
	if err != nil {
		return err
	}

	if err := requireFile(src); err != nil {
		return err
	}

	dst, err = newImage(dst)
	if err != nil {
		return err
	}

	return DefaultDiskFiles.CloneDisk(src, dst)
}

// CloneSize checks a clone of src to dst as CloneDisk does, without cloning,
// and returns the bytes it would copy.
func CloneSize(src, dst string) (int64, error) {
	src, err := Resolve(src)
	if err != nil {
		return 0, err
	}

	if err := requireFile(src); err != nil {
		return 0, err
	}

	if _, err := newImage(dst); err != nil {
		return 0, err
	}

	info, err := os.Stat(src)
	if err != nil {
		return 0, fmt.Errorf("disk image: %w", err)
	}

	return info.Size(), nil
}

// contextCloner is a DiskFiles whose clones can be canceled and report their
// progress.
type contextCloner interface {
	CloneDiskContext(ctx context.Context, src, dst string, progress func(n int64)) error
}

// CloneDiskContext is CloneDisk that stops once ctx is done and tells
// progress of the bytes copied, when the DiskFiles can; otherwise it clones as
// CloneDisk does.
func CloneDiskContext(ctx context.Context, src, dst string, progress func(n int64)) error {
	src, err := Resolve(src)
	if err != nil {
		return err
	}

	if err := requireFile(src); err != nil {
		return err
	}

	dst, err = newImage(dst)
	if err != nil {
		return err
	}

	if cloner, ok := DefaultDiskFiles.(contextCloner); ok {
		return cloner.CloneDiskContext(ctx, src, dst, progress)
	}

	return DefaultDiskFiles.CloneDisk(src, dst)
}

func RenameDisk(src, dst string) error {
	src, dst, err := CheckRenameDisk(src, dst)
	if err != nil {
		return err
	}

	return DefaultDiskFiles.RenameDisk(src, dst)
}

// CheckRenameDisk checks a rename of src to dst as RenameDisk does, without
// the rename, and returns the resolved paths.
func CheckRenameDisk(src, dst string) (string, string, error) {
	src, err := existingFile(src)
	if err != nil {
		return "", "", err
	}

	dst, err = newImage(dst)
	if err != nil {
		return "", "", err
	}

	return src, dst, nil
}

// DeleteDisk deletes the image at src. Unless force is set, it first finds the images and experiments that use the
// image (see Users), and refuses with an *InUseError when there are any.
func DeleteDisk(src string, force bool) error {
	src, err := CheckDeleteDisk(src, force)
	if err != nil {
		return err
	}

	return DefaultDiskFiles.DeleteDisk(src)
}

// CheckDeleteDisk checks a delete of the image at src as DeleteDisk does,
// without the delete, and returns the resolved path.
func CheckDeleteDisk(src string, force bool) (string, error) {
	src, err := existingFile(src)
	if err != nil {
		return "", err
	}

	if !force {
		images, experiments, err := Users(src)
		if err != nil {
			return "", fmt.Errorf("finding what uses disk image %s: %w", src, err)
		}

		if len(images) > 0 || len(experiments) > 0 {
			return "", &InUseError{Path: src, Images: images, Experiments: experiments}
		}
	}

	return src, nil
}

// minimegaImage resolves path (see Resolve) for an action minimega runs on
// it: minimega must be able to take it as an argument, and it must be a
// regular file.
func minimegaImage(path string) (string, error) {
	path, err := Resolve(path)
	if err != nil {
		return "", err
	}

	if err := ValidateMinimegaPath(path); err != nil {
		return "", err
	}

	if err := requireFile(path); err != nil {
		return "", err
	}

	return path, nil
}

// existingFile resolves path (see Resolve), which must exist and not be a
// folder. Any name is accepted, as phenix acts on it itself.
func existingFile(path string) (string, error) {
	path, err := Resolve(path)
	if err != nil {
		return "", err
	}

	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("disk image: %w", err)
	}

	if info.IsDir() {
		return "", fmt.Errorf("%w: %s is a folder", ErrNotManaged, path)
	}

	return path, nil
}

// newImage resolves dst (see Resolve) for an image an action creates:
// minimega must be able to take it as an argument, it must not exist yet, and
// its folder must.
func newImage(dst string) (string, error) {
	dst, err := Resolve(dst)
	if err != nil {
		return "", err
	}

	if err := ValidateMinimegaPath(dst); err != nil {
		return "", err
	}

	if _, err := os.Lstat(dst); err == nil {
		return "", fmt.Errorf("%w: %s", ErrExists, dst)
	} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return "", fmt.Errorf("new disk image: %w", err)
	}

	// ENOTDIR: a folder above the image's folder is a file
	info, err := os.Stat(filepath.Dir(dst))
	if errors.Is(err, syscall.ENOTDIR) || (err == nil && !info.IsDir()) {
		return "", fmt.Errorf("%w: %s is not a folder", ErrNotManaged, filepath.Dir(dst))
	}

	if err != nil {
		return "", fmt.Errorf("folder for the new disk image: %w", err)
	}

	return dst, nil
}
