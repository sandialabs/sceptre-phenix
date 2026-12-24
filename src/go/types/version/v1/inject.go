package v1

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// StagedInjectsDir returns the folder of the base directory baseDir that holds the staged copies of the injection
// sources of experiment exp (see Node.StageInjections). Each start of exp makes it again. The folder is its own, as
// experiments can share a base directory.
func StagedInjectsDir(baseDir, exp string) string {
	return filepath.Join(baseDir, "mm_files", "injects", exp)
}

// RemoveStagedInjects deletes dir, a folder of staged copies. It first gives the owner access to each folder in dir,
// because a copy of a folder can have a mode that does not let its owner delete what it holds.
func RemoveStagedInjects(dir string) error {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(path, 0o700) //nolint:gosec // a folder needs the execute bit
		}

		return nil
	})

	return os.RemoveAll(dir) //nolint:wrapcheck // the caller says what the copies are for
}

// StageInjections makes StagedInjectsDir again, with the copies that the VMs of e need: those that the minimega script
// injects files into. The script then injects these copies. It fails for a source that it cannot copy, but not for a
// missing one, which minimega reports.
func (e ExperimentSpec) StageInjections(ctx context.Context) error {
	dir := StagedInjectsDir(e.BaseDirF, e.ExperimentNameF)

	if err := RemoveStagedInjects(dir); err != nil {
		return fmt.Errorf("deleting the staged injections of the last start: %w", err)
	}

	if e.TopologyF == nil {
		return nil
	}

	for _, n := range e.TopologyF.NodesF {
		if n == nil || !n.injectedAtStart() {
			continue
		}

		if _, err := n.StageInjections(ctx, e.BaseDirF, dir); err != nil {
			return err
		}
	}

	return nil
}

// StageInjections returns the "src":"dst" pairs that inject the files of n with their permissions. minimega gives a
// file in the guest the mode of its source, so the source of an injection whose permissions are different is a copy in
// dir with that mode. The source itself does not change. It refuses the paths that ExperimentSpec.ValidateScript
// refuses for a node that the minimega script injects files into.
func (n Node) StageInjections(ctx context.Context, baseDir, dir string) ([]string, error) {
	if err := n.validateDiskPaths(baseDir); err != nil {
		return nil, fmt.Errorf("node %s: %w", n.GeneralF.Hostname(), err)
	}

	for i, inject := range n.InjectionsF {
		mode, ok := inject.mode()
		if !ok {
			continue
		}

		src := injectionSource(baseDir, inject.SrcF)

		if err := stageSource(ctx, src, stagedSource(dir, src, mode), mode); err != nil {
			return nil, fmt.Errorf(
				"node %s: injection %d: copying %s to give it the permissions %s: %w",
				n.GeneralF.Hostname(), i+1, src, inject.PermissionsF, err,
			)
		}
	}

	return n.fileInjects(baseDir, dir), nil
}

// FileInjects returns the "src":"dst" pairs of the node's injections, separated by spaces, with the staged copy of a
// source where StageInjections made one for a start of experiment exp.
func (n Node) FileInjects(baseDir, exp string) string {
	return strings.Join(n.fileInjects(baseDir, StagedInjectsDir(baseDir, exp)), " ")
}

func (n Node) fileInjects(baseDir, dir string) []string {
	injects := make([]string, len(n.InjectionsF))

	for i, inject := range n.InjectionsF {
		src := injectionSource(baseDir, inject.SrcF)

		if mode, ok := inject.mode(); ok {
			if staged := stagedSource(dir, src, mode); exists(staged) {
				src = staged + sourceSuffix(src)
			}
		}

		injects[i] = fmt.Sprintf(`"%s":"%s"`, src, inject.DstF)
	}

	return injects
}

// injectionSource returns the path on the host of an injection's src: a relative one is relative to baseDir.
func injectionSource(baseDir, src string) string {
	if strings.HasPrefix(src, "/") {
		return src
	}

	return baseDir + "/" + src
}

// mode returns the file mode that the permissions of i give in octal, or false when they give none.
func (i Injection) mode() (fs.FileMode, bool) {
	if i.PermissionsF == "" || len(i.PermissionsF) > 4 {
		return 0, false
	}

	perms, err := strconv.ParseUint(strings.TrimPrefix(i.PermissionsF, "+"), 8, 32)
	if err != nil {
		return 0, false
	}

	return fs.FileMode(perms).Perm(), true
}

// stagedSource returns the path in dir of the copy of src with mode. Injections of one source with one mode share it.
func stagedSource(dir, src string, mode fs.FileMode) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%o %s", mode, src))

	return filepath.Join(dir, hex.EncodeToString(sum[:8]), filepath.Base(filepath.Clean(src)))
}

// sourceSuffix returns what the path of the copy of src needs at its end to mean the same as src to the cp of minimega:
// "/." for a source that ends in "/." or "/..", whose content goes in a folder that exists, and "/" for one that ends
// in "/".
func sourceSuffix(src string) string {
	switch {
	case filepath.Base(src) == ".", filepath.Base(src) == "..":
		return "/."
	case strings.HasSuffix(src, "/"):
		return "/"
	default:
		return ""
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)

	return err == nil
}

// stageSource copies the file or folder src to staged and gives the copy mode, unless src has that mode, does not
// exist, or is staged already.
func stageSource(ctx context.Context, src, staged string, mode fs.FileMode) error {
	if exists(staged) {
		return nil
	}

	info, err := os.Lstat(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err //nolint:wrapcheck // the caller names the source
	}

	if info.Mode()&^fs.ModeDir == mode {
		return nil
	}

	resolved, err := filepath.EvalSymlinks(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err //nolint:wrapcheck // the caller names the source
	}

	dir := filepath.Dir(staged)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err //nolint:wrapcheck // the caller names the source
	}

	if err := copySource(ctx, resolved, staged, mode); err != nil {
		_ = RemoveStagedInjects(dir) // an incomplete copy must not look staged

		return err
	}

	return nil
}

// copySource copies the file or folder src to dst, with the modes of what a folder holds, and gives dst mode.
func copySource(ctx context.Context, src, dst string, mode fs.FileMode) error {
	dir, err := filepath.EvalSymlinks(filepath.Dir(dst))
	if err != nil {
		return err //nolint:wrapcheck // the caller names the source
	}

	if rel, err := filepath.Rel(src, dir); err == nil && filepath.IsLocal(rel) {
		return errors.New("the folder holds the staged injections of the experiment")
	}

	preserve := "-p"
	if runtime.GOOS == "linux" {
		preserve = "--preserve=mode" // -p also keeps the owner, which a network file system can refuse
	}

	// cp keeps the holes of a sparse file and shares its blocks where the file system can
	out, err := exec.CommandContext(ctx, "cp", "-R", preserve, "--", src, dst).CombinedOutput()
	if err != nil && ctx.Err() != nil {
		return fmt.Errorf("cp: %w", ctx.Err()) // cp gives only the signal that ended it
	}

	if err != nil {
		return fmt.Errorf("cp: %w: %s", err, strings.TrimSpace(string(out)))
	}

	return os.Chmod(dst, mode) //nolint:wrapcheck // the caller names the source
}
