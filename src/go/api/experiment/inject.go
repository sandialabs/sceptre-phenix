package experiment

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hashicorp/go-multierror"

	ifaces "phenix/types/interfaces"
	v1 "phenix/types/version/v1"
	"phenix/util/file"
	"phenix/util/firecracker"
	"phenix/util/mm"
)

var (
	// errInjectLink is the error of a folder to inject that holds a link, for a VM that may run on another host.
	// minimega copies a file, and not a link, to another host.
	errInjectLink = errors.New("minimega cannot copy a link to another host; schedule the VM on the head node, or remove the link")

	// errInjectName is the error of a file or folder to inject with a glob character in its name, for a VM that may run
	// on another host. minimega looks up a file to copy to another host as a glob.
	errInjectName = errors.New(
		`minimega cannot copy a file with "*", "?", "[" or "\" in its name to another host; ` +
			"schedule the VM on the head node, or rename the file",
	)

	// errInjectEmpty is the error of a folder to inject that is empty, or holds an empty folder, for a VM that may run on
	// another host. minimega copies only files to another host.
	errInjectEmpty = errors.New(
		"minimega cannot copy an empty folder to another host; schedule the VM on the head node, or add a file to the folder",
	)

	// errInjectOverlap is the error of a source that holds, or is in, the folder it is staged in.
	errInjectOverlap = errors.New("overlaps the folder that phenix copies it to")
)

// injectGlob are the characters that can keep a glob from matching only the file of the same name.
const injectGlob = `*?[\`

// stagedMode is the part of a file mode that a staged copy keeps.
const stagedMode = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// injectsAtLaunch reports whether the minimega script has minimega inject files into the VM of node when it launches
// the VM: a firecracker node with injections and a first drive that takes them. The VM also needs a snapshot.
func injectsAtLaunch(node ifaces.NodeSpec) bool {
	if node.External() || node.General().VMType() != firecracker.VMType || len(node.Injections()) == 0 {
		return false
	}

	drives := node.Hardware().Drives()
	if len(drives) == 0 || drives[0].ReadOnly() {
		return false
	}

	part := drives[0].InjectPartition()

	return part == nil || *part != 0
}

// StageInjects copies the injection sources of nodes, VMs of the experiment spec, below minimega's files directory,
// where the StagedInjects of each node names them. The host that launches a VM gets them from there through the mesh. A
// relative source is in the experiment's base directory. StageInjects first deletes, on every host, the copies staged
// before: a host does not get a file again that it has. It returns an error for each source that is missing or that
// minimega cannot copy, and changes nothing for a VM that has one.
func StageInjects(ctx context.Context, spec ifaces.ExperimentSpec, nodes ...ifaces.NodeSpec) error {
	return stageInjects(ctx, spec, newPlacement(spec, mmCheckEnv()), nodes)
}

func stageInjects(ctx context.Context, spec ifaces.ExperimentSpec, where *placement, nodes []ifaces.NodeSpec) error {
	var (
		errs             error
		expName, baseDir = spec.ExperimentName(), spec.BaseDir()
	)

	ready := make([]ifaces.NodeSpec, 0, len(nodes))
	dirs := make([]string, 0, len(nodes))

	for _, node := range nodes {
		if err := checkInjectSources(ctx, spec, where, node); err != nil {
			errs = multierror.Append(errs, err)

			continue
		}

		ready = append(ready, node)
		dirs = append(dirs, path.Join(v1.StagedInjectDir(expName), node.General().Hostname()))
	}

	if err := file.DeleteExistingFiles(dirs); err != nil {
		return multierror.Append(errs, fmt.Errorf("deleting old staged injections: %w", err))
	}

	for _, node := range ready {
		hostname := node.General().Hostname()

		for i, inject := range node.Injections() {
			dst := mm.GetMMFullPath(v1.StagedInject(expName, hostname, i, inject.Src()))

			if err := stageInject(injectSource(baseDir, inject.Src()), dst, inject.Permissions()); err != nil {
				errs = multierror.Append(errs, fmt.Errorf("VM %s: staging file to inject: %w", hostname, err))
			}
		}
	}

	return errs
}

// checkInjectSources returns an error for each injection source of node that StageInjects cannot stage.
func checkInjectSources(ctx context.Context, spec ifaces.ExperimentSpec, where *placement, node ifaces.NodeSpec) error {
	var (
		errs     error
		expName  = spec.ExperimentName()
		hostname = node.General().Hostname()
		staged   = filepath.Join(v1.StagedInjectDir(expName), hostname)
	)

	for i, inject := range node.Injections() {
		src := injectSource(spec.BaseDir(), inject.Src())

		remote, err := checkInjectSource(src, staged)
		if strings.ContainsAny(v1.StagedInject(expName, hostname, i, inject.Src()), injectGlob) {
			remote = fmt.Errorf("%s: %w", src, errInjectName)
		}

		if err == nil && remote != nil {
			// a host that phenix cannot tell gets the benefit of the doubt
			if onHead, hostErr := where.onHeadnode(ctx, hostname); hostErr == nil && !onHead {
				err = remote
			}
		}

		if err != nil {
			errs = multierror.Append(errs, fmt.Errorf("VM %s: file to inject: %w", hostname, err))
		}
	}

	return errs
}

// checkInjectSource returns the error of the first thing in src, when src is a folder, that minimega cannot copy to
// another host, and an error when src is missing or overlaps the folder staged of minimega's files directory.
func checkInjectSource(src, staged string) (error, error) {
	if _, err := os.Stat(src); err != nil {
		return nil, err //nolint:wrapcheck // names the file
	}

	source, err := filepath.EvalSymlinks(src)
	if err != nil {
		return nil, err //nolint:wrapcheck // names the file
	}

	if dst := resolveLinks(mm.GetMMFullPath(staged)); file.WithinDir(source, dst) || file.WithinDir(dst, source) {
		return nil, fmt.Errorf("%s: %w", src, errInjectOverlap)
	}

	var remote error

	err = filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if problem := injectProblem(path, entry, path != source); problem != nil {
			remote = fmt.Errorf("%s: %w", path, problem)

			return fs.SkipAll
		}

		return nil
	})

	return remote, err //nolint:wrapcheck // names the file
}

// resolveLinks returns the absolute path without links in the part of it that exists.
func resolveLinks(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil || path == filepath.Dir(path) {
		return resolved
	}

	return filepath.Join(resolveLinks(filepath.Dir(path)), filepath.Base(path))
}

// injectProblem returns the error of entry, at path in a folder to inject, when minimega cannot copy it to another
// host, or nil. It checks the name of entry only when named is set.
func injectProblem(path string, entry fs.DirEntry, named bool) error {
	switch {
	case entry.Type()&fs.ModeSymlink != 0:
		return errInjectLink
	case named && strings.ContainsAny(entry.Name(), injectGlob):
		return errInjectName
	case entry.IsDir():
		// the walk returns the error of a folder that cannot be read
		if entries, err := os.ReadDir(path); err == nil && len(entries) == 0 {
			return errInjectEmpty
		}
	}

	return nil
}

// startInjectNodes returns the nodes of spec that a start stages injections for, as the minimega script injects them.
func startInjectNodes(spec ifaces.ExperimentSpec) []ifaces.NodeSpec {
	var nodes []ifaces.NodeSpec

	for _, node := range spec.Topology().Nodes() {
		if injectsAtLaunch(node) && derefBool(node.General().Snapshot(), false) && !derefBool(node.General().DoNotBoot(), false) {
			nodes = append(nodes, node)
		}
	}

	return nodes
}

// injectSource returns the path of src, the source of an injection, on the head node.
func injectSource(baseDir, src string) string {
	if strings.HasPrefix(src, "/") {
		return src
	}

	return baseDir + "/" + src
}

// stageInject copies the file or folder src to dst, and gives the copy the octal permissions perms, if any.
func stageInject(src, dst, perms string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err //nolint:wrapcheck // names the file
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err //nolint:wrapcheck // names the folder
	}

	if err := copyTree(src, dst, info); err != nil {
		return err
	}

	// the rules of the FileInjects of a node, which other VMs use
	if perms == "" || len(perms) > 4 {
		return nil
	}

	mode, err := strconv.ParseUint(strings.TrimPrefix(perms, "+"), 8, 32)
	if err != nil {
		return nil //nolint:nilerr // permissions that do not parse are ignored
	}

	return os.Chmod(dst, fs.FileMode(mode)) //nolint:wrapcheck // names the file
}

// copyTree copies src, which info describes, to dst with its mode, and everything in it when it is a folder. As minimega
// does when it injects, it copies a link in a folder as a link, and refuses a file that is not a regular file.
func copyTree(src, dst string, info fs.FileInfo) error {
	switch mode := info.Mode(); {
	case mode.IsDir():
		return copyFolder(src, dst, mode)
	case mode&fs.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err //nolint:wrapcheck // names the link
		}

		return os.Symlink(target, dst) //nolint:wrapcheck // names the link
	case mode.IsRegular():
		return copyFile(src, dst, mode)
	}

	return fmt.Errorf("%s is not a regular file or a folder", src)
}

func copyFolder(src, dst string, mode fs.FileMode) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err //nolint:wrapcheck // names the folder
	}

	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err //nolint:wrapcheck // names the folder
	}

	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return err //nolint:wrapcheck // names the file
		}

		if err := copyTree(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name()), info); err != nil {
			return err
		}
	}

	return os.Chmod(dst, mode&stagedMode) //nolint:wrapcheck // names the folder
}

func copyFile(src, dst string, mode fs.FileMode) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err //nolint:wrapcheck // names the file
	}

	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err //nolint:wrapcheck // names the file
	}

	defer func() {
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
	}()

	if _, err := io.Copy(out, in); err != nil {
		return fmt.Errorf("copying %s: %w", src, err)
	}

	return out.Chmod(mode & stagedMode) //nolint:wrapcheck // names the file
}
