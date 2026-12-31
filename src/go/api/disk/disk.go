package disk

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sync/errgroup"

	"phenix/api/experiment"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/util"
	"phenix/util/firecracker"
	"phenix/util/mm"
	"phenix/util/mm/mmcli"
	"phenix/util/plog"
)

// MMDiskFiles runs the disk actions on paths the package's functions have
// already checked: the qemu-img ones through minimega, which applies its own
// backing file naming (-abssnapshot), and the file ones directly.
type MMDiskFiles struct{}

// diskSizeRe validates the size argument passed to `disk resize` before it is
// interpolated into a minimega command. It is anchored so the entire value must
// be an (optionally signed) integer followed by a unit suffix, matching the
// format the web UI allows (see views/Disks.vue).
var diskSizeRe = regexp.MustCompile(`^[+-]?\d+[KMGTPE]$`)

// ErrInvalidSize is returned for a disk size that diskSizeRe does not match.
var ErrInvalidSize = errors.New("invalid disk size")

// ValidateSize returns an error wrapping ErrInvalidSize unless size is a size that disk resize takes: an optionally
// signed integer followed by one of K, M, G, T, P, E.
func ValidateSize(size string) error {
	if !diskSizeRe.MatchString(size) {
		return fmt.Errorf(
			"%w %q: must be an optionally signed integer followed by one of K, M, G, T, P, E", ErrInvalidSize, size,
		)
	}

	return nil
}

func (MMDiskFiles) CommitDisk(path string) error {
	cmd := mmcli.NewCommand()
	cmd.Command = "disk commit " + path
	_, err := mmcli.SingleDataResponse(mmcli.Run(cmd))

	return err
}

func (MMDiskFiles) SnapshotDisk(src, dst string) error {
	cmd := mmcli.NewCommand()
	cmd.Command = fmt.Sprintf("disk snapshot %s %s", src, dst)
	_, err := mmcli.SingleDataResponse(mmcli.Run(cmd))

	return err
}

func (MMDiskFiles) RebaseDisk(src, dst string, unsafe bool) error {
	cmd := mmcli.NewCommand()
	if unsafe {
		cmd.Command = fmt.Sprintf("disk set-backing %s %s", src, dst)
	} else {
		cmd.Command = fmt.Sprintf("disk rebase %s %s", src, dst)
	}

	_, err := mmcli.SingleDataResponse(mmcli.Run(cmd))

	return err
}

func (MMDiskFiles) ResizeDisk(src, size string) error {
	if err := ValidateSize(size); err != nil {
		return err
	}

	cmd := mmcli.NewCommand()
	cmd.Command = fmt.Sprintf("disk resize %s %s", src, size)
	_, err := mmcli.SingleDataResponse(mmcli.Run(cmd))

	return err
}

// CloneDisk copies src to dst, a file it creates, so it never replaces one.
// The copy is not sparse.
func (MMDiskFiles) CloneDisk(src, dst string) error {
	return cloneFile(context.Background(), src, dst, nil)
}

// CloneDiskContext is CloneDisk that stops, leaving no file, once ctx is
// done, and tells progress of each chunk copied (see cloneFile).
func (MMDiskFiles) CloneDiskContext(ctx context.Context, src, dst string, progress func(n int64)) error {
	return cloneFile(ctx, src, dst, progress)
}

// RenameDisk renames src to dst, never replacing a file at dst.
func (MMDiskFiles) RenameDisk(src, dst string) error {
	err := renameNoReplace(src, dst)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: %s", ErrExists, dst)
	}

	if err != nil {
		return fmt.Errorf("renaming disk image: %w", err)
	}

	return nil
}

func (MMDiskFiles) DeleteDisk(src string) error {
	if err := os.Remove(src); err != nil {
		return fmt.Errorf("deleting disk image: %w", err)
	}

	return nil
}

func (MMDiskFiles) GetImages(expName string) ([]Details, error) {
	// keyed by full path, so an image reached more than once is listed once
	details := make(map[string]Details)

	// the experiment given, or else every experiment
	var experiments []types.Experiment

	if len(expName) > 0 {
		exp, err := experiment.Get(expName)
		if err != nil {
			return nil, fmt.Errorf("cannot get %v: %w", expName, err)
		}

		experiments = []types.Experiment{*exp}
	} else {
		var err error

		experiments, err = experiment.List()
		if err != nil {
			return nil, err
		}
	}

	if LocalInspection() {
		if err := getImagesLocal(experiments, details); err != nil {
			return nil, err
		}
	} else {
		// the files of the minimega files directory, then those the experiment topologies name
		paths := minimegaImageFiles()

		for _, exp := range experiments {
			paths = append(paths, topologyFiles(exp)...)
		}

		addAllResolved(details, paths)
	}

	addExperimentUses(experiments, details)

	dir := mm.GetMMFullPath("")
	images := make([]Details, 0, len(details))

	for _, image := range details {
		locate(&image, dir)
		images = append(images, image)
	}

	return images, nil
}

func (MMDiskFiles) GetImage(path string) (Details, error) {
	path = mm.GetMMFullPath(path)

	var images []Details

	if LocalInspection() {
		locked, _ := lockedInodes()

		entry, err := cachedChain(path)
		if err == nil {
			images = chainDetails(entry, locked)
		} else if image, ok := refusedImage(path, locked); ok {
			images = []Details{image}
		} else {
			return Details{}, err
		}
	} else {
		images = resolveImage(path)
		if len(images) == 0 {
			if image, ok := refusedImage(path, nil); ok {
				images = []Details{image}
			}
		}
	}

	if len(images) == 0 {
		return Details{}, fmt.Errorf("could not resolve file specified: %s", path)
	}

	locate(&images[0], mm.GetMMFullPath(""))

	return images[0], nil
}

// addExperimentUses records which experiments use each disk: the images their
// topologies name, the kernel and initrd of a firecracker node included, and
// the images backing those, all matched by full path.
func addExperimentUses(experiments []types.Experiment, details map[string]Details) {
	for _, exp := range experiments {
		use := ExperimentUse{Name: exp.Metadata.Name, Running: exp.Running()}
		used := make(map[string]bool)

		for _, node := range exp.Spec.Topology().Nodes() {
			var names []string

			for _, drive := range node.Hardware().Drives() {
				names = append(names, drive.Image())
			}

			for _, boot := range bootFiles(node) {
				names = append(names, boot.path)
			}

			for _, name := range names {
				if name == "" {
					continue
				}

				image, ok := details[mm.GetMMFullPath(name)]
				if !ok {
					continue
				}

				used[image.FullPath] = true
				for _, backing := range image.BackingImages {
					used[backing] = true
				}
			}
		}

		for path := range used {
			if image, ok := details[path]; ok {
				image.Experiments = append(image.Experiments, use)
				details[path] = image
			}
		}
	}
}

// bootFile is a file that a firecracker node boots: its kind, "kernel" or
// "initrd", and its path as the topology names it.
type bootFile struct{ kind, path string }

// bootFiles returns the kernel and the initrd that node names, or none when
// node is not a firecracker node.
func bootFiles(node ifaces.NodeSpec) []bootFile {
	if node.Hardware() == nil || node.General().VMType() != firecracker.VMType {
		return nil
	}

	files := []bootFile{{"kernel", node.Hardware().Kernel()}, {"initrd", node.Hardware().Initrd()}}

	return slices.DeleteFunc(files, func(f bootFile) bool { return f.path == "" })
}

// getImagesLocal is GetImages with images inspected by phenix itself (see
// local.go): the files directory first, then images the experiments use.
func getImagesLocal(experiments []types.Experiment, details map[string]Details) error {
	paths, err := imageFiles(mm.GetMMFullPath(""))
	if err != nil {
		return err
	}

	// a topology names its images explicitly, so any extension is listed
	for _, exp := range experiments {
		for _, node := range exp.Spec.Topology().Nodes() {
			for _, drive := range node.Hardware().Drives() {
				if path := drive.Image(); path != "" {
					paths = append(paths, mm.GetMMFullPath(path))
				}
			}
		}
	}

	resolveLocal(util.Unique(paths), details)

	return nil
}

// diskReadsAtOnce is how many `file list` or `disk info` reads the disk list
// sends to minimega at once, without a local qemu-img.
const diskReadsAtOnce = 4

// minimegaImageFiles lists the images in the minimega files directory down to maxDepth, in the order a breadth-first
// walk finds them, with one non-recursive `file list` per folder because minimega stops a recursive listing at its
// first unreadable entry. It lists the folders of one level at once. Like imageFiles, it does not follow symlinked
// folders and leaves out what is not a regular file (see minimegaMayInspect).
func minimegaImageFiles() []string {
	var images []string

	for level := []string{""}; len(level) > 0; {
		rows := make([][]map[string]string, len(level))

		var reads errgroup.Group

		reads.SetLimit(diskReadsAtOnce)

		for i, folder := range level {
			reads.Go(func() error {
				cmd := mmcli.NewCommand()
				cmd.Command = strings.TrimSpace("file list " + folder)
				rows[i] = mmcli.RunTabularReadOnly(context.Background(), mmcli.HeadRead, cmd)

				return nil
			})
		}

		_ = reads.Wait()

		var next []string

		for _, listed := range rows {
			for _, row := range listed {
				name := row["name"]

				switch {
				case name == "" || skipped(name):
					continue
				case row["dir"] != "":
					if listable(name) && !tooDeep(mm.GetMMFullPath(""), name) {
						next = append(next, name)
					}
				case knownImage(name):
					if path := mm.GetMMFullPath(name); minimegaMayInspect(path) {
						images = append(images, path)
					}
				}
			}
		}

		level = next
	}

	return images
}

// listable reports whether folder, relative to the minimega files directory,
// can be passed to `file list` as one literal path: minimega would also read a
// scheme (such as "file:" or "http:") in a relative path as a URL to fetch.
func listable(folder string) bool {
	first, _, _ := strings.Cut(folder, "/")

	if !minimegaSafe(folder) || strings.Contains(first, ":") {
		plog.Debug(plog.TypeSystem, "disk list leaves out a folder minimega cannot list", "folder", folder)

		return false
	}

	return true
}

// topologyFiles lists the images the experiment's topology names, of any
// extension, that phenix can read (see usableImage).
func topologyFiles(exp types.Experiment) []string {
	var paths []string

	for _, node := range exp.Spec.Topology().Nodes() {
		for _, drive := range node.Hardware().Drives() {
			if len(drive.Image()) == 0 {
				continue
			}

			if path := mm.GetMMFullPath(drive.Image()); usableImage(path) {
				paths = append(paths, path)
			}
		}
	}

	return paths
}

// addAllResolved adds, in order, the image at each of paths and the images backing it, as minimega inspects them,
// unless the path is listed already; an image listed already is kept. It inspects up to diskReadsAtOnce images at
// once, so it can also inspect an image that an earlier one turns out to back; that image keeps its first details.
func addAllResolved(details map[string]Details, paths []string) {
	var pending []string

	for _, path := range util.Unique(paths) {
		if _, ok := details[path]; !ok {
			pending = append(pending, path)
		}
	}

	resolved := make([][]Details, len(pending))

	var reads errgroup.Group

	reads.SetLimit(diskReadsAtOnce)

	for i, path := range pending {
		reads.Go(func() error {
			resolved[i] = resolveImage(path)

			return nil
		})
	}

	_ = reads.Wait()

	for i, path := range pending {
		if _, ok := details[path]; ok {
			continue
		}

		images := resolved[i]
		if len(images) == 0 {
			if image, ok := refusedImage(path, nil); ok {
				images = []Details{image}
			}
		}

		for _, image := range images {
			if _, ok := details[image.FullPath]; !ok {
				details[image.FullPath] = image
			}
		}
	}
}

// resolveImage inspects the image at path, a cleaned absolute path, and the
// images backing it through minimega.
func resolveImage(path string) []Details {
	if !minimegaSafe(path) {
		plog.Warn(plog.TypeSystem, "minimega cannot inspect a disk image with this name", "image", path)

		return nil
	}

	cmd := mmcli.NewCommand()
	cmd.Command = fmt.Sprintf("disk info %v recursive", path)
	images := mmcli.RunTabularReadOnly(context.Background(), mmcli.HeadRead, cmd)

	// minimega reports a backing file as its overlay's directory joined with
	// the stored name, so it can hold ".." segments
	paths := make([]string, len(images))
	for i, row := range images {
		if i == 0 {
			paths[i] = filepath.Clean(row["image"])
		} else {
			paths[i] = mm.CleanBackingPath(row["image"])
		}
	}

	imageDetails := make([]Details, 0, len(images))
	headers := make([]imageHeader, len(images))

	for i, row := range images {
		image := Details{ //nolint:exhaustruct // partial initialization
			Name:          filepath.Base(paths[i]),
			FullPath:      paths[i],
			Size:          row["disksize"],
			VirtualSize:   row["virtualsize"],
			BackingImages: []string{},
		}

		switch {
		case qcowFormat(row["format"]):
			image.Kind = VMImage
			image.BackingImages = slices.Clone(paths[i+1:])
		case strings.HasSuffix(image.Name, "_rootfs.tgz"):
			image.Kind = ContainerImage
		case strings.HasSuffix(image.Name, ".hdd"):
			image.Kind = VMImage
		case strings.HasSuffix(image.Name, ".iso"):
			image.Kind = ISOImage
		default:
			image.Kind = UNKNOWN
		}

		headers[i] = readHeader(paths[i], paths[i])
		image.setFormat(row["format"], headers[i])

		var err error

		image.InUse, err = strconv.ParseBool(row["inuse"])
		if err != nil {
			plog.Warn(plog.TypeSystem, "could not determine if image in use", "image", path)
		}

		imageDetails = append(imageDetails, image)
	}

	setRefusedBackings(imageDetails, headers)

	// a backing file on the last row means minimega could not read the rest of
	// the chain; unknown is not broken, so only a chain phenix reads is checked
	if len(images) > 0 && images[len(images)-1]["backingfile"] != "" && usableImage(path) {
		if res, ok := brokenChain(path); ok {
			imageDetails[0].setChain(res)
		}
	}

	return imageDetails
}
