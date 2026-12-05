package vncrecording

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"phenix/api/experiment"
	"phenix/util/file"
	"phenix/util/mm"
)

// Cluster is what the package reads from and changes on the cluster: the experiment's state, minimega's VNC
// recordings and playbacks, and the recording files of the nodes. Tests replace it with SetCluster.
//
//nolint:interfacebloat // the one seam of every minimega, store and file call of the package, which tests replace
type Cluster interface {
	// Supported returns an error wrapping ErrUnsupported unless the head node runs minimega 3.4.0 or later.
	Supported(ctx context.Context) error
	// Running reports whether the experiment exp runs.
	Running(exp string) bool
	// Activities lists the recordings and playbacks of the experiment's namespace.
	Activities(ctx context.Context, exp string) ([]mm.VNCActivity, error)
	// Target returns the host and the state of the VM vm of the experiment.
	Target(ctx context.Context, exp, vm string) (mm.VNCTarget, error)
	// StartRecording starts a recording of type t of the VM vm, run by host, into file (relative to minimega's
	// files directory), never replacing a file.
	StartRecording(ctx context.Context, exp, host, vm, t, file string) error
	// StopRecording stops the recording of type t of the VM vm.
	StopRecording(ctx context.Context, exp, vm, t string) error
	// StartPlayback plays the keyboard recording file (relative to minimega's files directory) to the VM vm.
	StartPlayback(ctx context.Context, exp, vm, file string) error
	// StopPlayback stops the playback to the VM vm.
	StopPlayback(ctx context.Context, exp, vm string) error
	// Files lists the copies of the experiment's recording files on every node, by their paths relative to the
	// experiment's folder.
	Files(ctx context.Context, exp string) ([]StoredFile, error)
	// Fetch returns the head node path of the recording file rel (relative to the experiment's folder), copying it
	// from a mesh node first when the head node has no copy of size bytes and, unless digest is "", that SHA-256
	// digest. Its error wraps ErrStale when no such copy reaches the head node.
	Fetch(ctx context.Context, exp, rel string, size int64, digest string) (string, error)
	// Digest returns the SHA-256 digest, as hex, of the file at full (relative to minimega's files directory) on
	// host.
	Digest(ctx context.Context, host, full string) (string, error)
	// RemoveFromHost removes the file at full (relative to minimega's files directory) from host only.
	RemoveFromHost(host, full string) error
	// WritePlayback writes data on the head node, as the file that minimega plays, and returns its path relative to
	// the experiment's folder.
	WritePlayback(exp string, data []byte) (string, error)
	// CopyToHost has host get the file at full (relative to minimega's files directory) from a node that has it, and
	// waits for the copy.
	CopyToHost(ctx context.Context, full, host string) error
	// Delete deletes the recording file rel (relative to the experiment's folder) from every node.
	Delete(ctx context.Context, exp, rel string) error
	// IsHeadnode reports whether host is the head node.
	IsHeadnode(host string) bool
	// Now is the time.
	Now() time.Time
}

// minimegaCluster is the Cluster of minimega and the experiment store.
type minimegaCluster struct{}

// Supported asks for the capture support of minimega, which has the same minimum version: minimega 3.4.0 is the first
// release with the VNC recorder and player fixes of minimega PR #1700.
func (minimegaCluster) Supported(ctx context.Context) error {
	if s := mm.QueryCaptureSupport(ctx); !s.Available {
		return fmt.Errorf("%w: %s", ErrUnsupported, strings.Replace(s.Reason, "requires", "VNC recording requires", 1))
	}

	return nil
}

func (minimegaCluster) Running(exp string) bool { return experiment.Running(exp) }

func (minimegaCluster) Activities(ctx context.Context, exp string) ([]mm.VNCActivity, error) {
	return mm.GetVNCActivities(ctx, exp) //nolint:wrapcheck // passthrough
}

func (minimegaCluster) Target(ctx context.Context, exp, vm string) (mm.VNCTarget, error) {
	return mm.GetVNCTarget(ctx, exp, vm) //nolint:wrapcheck // passthrough
}

func (minimegaCluster) StartRecording(ctx context.Context, exp, host, vm, t, file string) error {
	return mm.StartVNCRecording(ctx, exp, host, vm, t, file) //nolint:wrapcheck // passthrough
}

func (minimegaCluster) StopRecording(ctx context.Context, exp, vm, t string) error {
	return mm.StopVNCRecording(ctx, exp, vm, t) //nolint:wrapcheck // passthrough
}

func (minimegaCluster) StartPlayback(ctx context.Context, exp, vm, file string) error {
	return mm.StartVNCPlayback(ctx, exp, vm, file) //nolint:wrapcheck // passthrough
}

func (minimegaCluster) StopPlayback(ctx context.Context, exp, vm string) error {
	return mm.StopVNCPlayback(ctx, exp, vm) //nolint:wrapcheck // passthrough
}

func (minimegaCluster) Files(ctx context.Context, exp string) ([]StoredFile, error) {
	files, err := mm.GetVNCRecordingFiles(ctx, exp, Dir)
	if err != nil {
		return nil, err //nolint:wrapcheck // the error names the folder
	}

	stored := make([]StoredFile, 0, len(files))

	for _, f := range files {
		if rel, ok := strings.CutPrefix(f.Path, exp+"/"); ok {
			stored = append(stored, StoredFile{Path: rel, Size: f.Size, Host: f.Host})
		}
	}

	return stored, nil
}

// headCopySize returns the size of the head node's file at local, and false when it has no regular file there.
// Lstat: a symlink is not followed out of the files directory.
func headCopySize(local string) (int64, bool) {
	info, err := os.Lstat(local)
	if err != nil || !info.Mode().IsRegular() {
		return 0, false
	}

	return info.Size(), true
}

// headCopy reports whether the head node's file at local is a copy of a recording of size bytes and, unless digest
// is "", that digest. It removes a copy that is not, so that file get fetches the file again: minimega keeps a file of
// the name that the head node already has. Its error wraps ErrStale for a copy larger than the recording, which only
// grows.
func headCopy(local string, size int64, digest string) (bool, error) {
	n, ok := headCopySize(local)

	switch {
	case !ok:
		return false, nil
	case n > size:
		return false, fmt.Errorf("%w: the head node copy has %d bytes, the listing %d", ErrStale, n, size)
	case n == size && digest == "":
		return true, nil
	case n == size:
		got, err := fileDigest(local)
		if err != nil {
			return false, err
		}

		if got == digest {
			return true, nil
		}
	}

	if err := os.Remove(local); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("removing the head node copy that differs: %w", err)
	}

	return false, nil
}

// fileDigest is the SHA-256 digest, as hex, of the regular file at local, not followed through a symlink.
func fileDigest(local string) (string, error) {
	f, err := openRegular(local)
	if err != nil {
		return "", fmt.Errorf("hashing the head node copy: %w", err)
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hashing the head node copy: %w", err)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func (minimegaCluster) Fetch(ctx context.Context, exp, rel string, size int64, digest string) (string, error) {
	full := path.Join(exp, rel)
	local := mm.GetMMFullPath(full)

	unlock, err := acquireTransfer(ctx, mm.Headnode(), full)
	if err != nil {
		return "", err
	}
	defer unlock()

	copier := file.MMClusterFiles{}
	// A canceled earlier request may have left minimega transferring this file.
	if err := copier.WaitForCopyContext(ctx, full, mm.Headnode()); err != nil {
		return "", fmt.Errorf("waiting for the previous transfer of %s: %w", rel, err)
	}

	done, err := headCopy(local, size, digest)

	switch {
	case err != nil:
		return "", fmt.Errorf("checking the head node copy of %s: %w", rel, err)
	case done:
		return local, nil
	}

	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("getting %s: %w", rel, err)
	}

	// minimega names transfers by the path relative to its files directory, without a leading slash
	if err := copier.CopyFileContext(ctx, full, mm.Headnode()); err != nil {
		return "", fmt.Errorf("copying %s to the head node: %w", rel, err)
	}

	if n, ok := headCopySize(local); !ok || n != size {
		return "", fmt.Errorf("%w: the head node got %d of the %d bytes of %s", ErrStale, n, size, rel)
	}

	if digest != "" {
		got, err := fileDigest(local)
		if err != nil {
			return "", fmt.Errorf("checking the copy of %s: %w", rel, err)
		}

		if got != digest {
			_ = os.Remove(local)

			return "", fmt.Errorf("%w: the head node copy of %s has the digest %s, the recording %s", ErrStale, rel, got,
				digest)
		}
	}

	return local, nil
}

func (minimegaCluster) Digest(ctx context.Context, host, full string) (string, error) {
	return mm.VNCFileDigest(ctx, host, full) //nolint:wrapcheck // passthrough
}

func (minimegaCluster) RemoveFromHost(host, full string) error {
	return mm.RemoveVNCFile(host, full) //nolint:wrapcheck // passthrough
}

// playbackWrites serializes the writes of playback copies, so that two playbacks of one recording do not write the
// same file at once.
//
//nolint:gochecknoglobals // one lock for the process
var playbackWrites sync.Mutex

// The modes of the playback folder and of a playback copy: minimega, as root, reads them.
const (
	playbackDirMode  = 0o750
	playbackFileMode = 0o640
)

func (minimegaCluster) WritePlayback(exp string, data []byte) (string, error) {
	name, err := writePlayback(mm.GetMMFullPath(exp), data)
	if err != nil {
		return "", err
	}

	return path.Join(PlaybackDir, name), nil
}

// writePlayback writes data into the PlaybackDir folder of the experiment folder expDir, named by its SHA-256 digest,
// and returns the name. It makes and writes the folder through an os.Root of expDir, so that no symlink, of the folder
// or in it, takes the write outside the experiment's folder. A file of that name with other bytes, as a write that a
// crash cut short leaves, or a symlink of that name, is replaced.
func writePlayback(expDir string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:]) + "." + mm.VNCKeyboard

	if err := os.MkdirAll(expDir, playbackDirMode); err != nil {
		return "", fmt.Errorf("making the experiment folder: %w", err)
	}

	exp, err := os.OpenRoot(expDir)
	if err != nil {
		return "", fmt.Errorf("opening the experiment folder: %w", err)
	}
	defer exp.Close()

	if err := exp.Mkdir(PlaybackDir, playbackDirMode); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("making %s: %w", PlaybackDir, err)
	}

	root, err := exp.OpenRoot(PlaybackDir)
	if err != nil {
		return "", fmt.Errorf("opening %s: %w", PlaybackDir, err)
	}
	defer root.Close()

	playbackWrites.Lock()
	defer playbackWrites.Unlock()

	same, err := rootFileIs(root, name, data)

	switch {
	case err != nil:
		return "", err
	case same:
		return name, nil
	}

	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("removing the old %s: %w", name, err)
	}

	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, playbackFileMode)
	if err != nil {
		return "", fmt.Errorf("creating %s: %w", name, err)
	}

	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}

	if err := errors.Join(werr, f.Close()); err != nil {
		_ = root.Remove(name)

		return "", fmt.Errorf("writing %s: %w", name, err)
	}

	return name, nil
}

// rootFileIs reports whether the regular file name of root holds exactly data.
func rootFileIs(root *os.Root, name string, data []byte) (bool, error) {
	info, err := root.Lstat(name)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("checking %s: %w", name, err)
	case !info.Mode().IsRegular() || info.Size() != int64(len(data)):
		return false, nil
	}

	f, err := root.Open(name)
	if err != nil {
		return false, fmt.Errorf("opening %s: %w", name, err)
	}
	defer f.Close()

	held, err := io.ReadAll(io.LimitReader(f, int64(len(data))+1))
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", name, err)
	}

	return bytes.Equal(held, data), nil
}

func (minimegaCluster) CopyToHost(ctx context.Context, full, host string) error {
	return (file.MMClusterFiles{}).CopyFileContext(ctx, full, host) //nolint:wrapcheck // passthrough
}

func (minimegaCluster) Delete(ctx context.Context, exp, rel string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("deleting %s: %w", rel, err)
	}

	full := path.Join(exp, rel)
	// The outer recording/playback locks exclude new transfers. Wait for any
	// transfer left by a canceled request before deleting copies on all nodes.
	if err := (file.MMClusterFiles{}).WaitForCopyContext(ctx, full, ""); err != nil {
		return fmt.Errorf("waiting to delete %s: %w", rel, err)
	}

	return file.DeleteFile(full) //nolint:wrapcheck // passthrough
}

func (minimegaCluster) IsHeadnode(host string) bool { return mm.IsHeadnode(host) }

func (minimegaCluster) Now() time.Time { return time.Now() }

//nolint:gochecknoglobals // the process's cluster, which tests replace
var cluster = struct {
	mu sync.RWMutex
	c  Cluster
}{mu: sync.RWMutex{}, c: minimegaCluster{}}

// currentCluster is the Cluster that the package uses now.
//
//nolint:ireturn // the Cluster that SetCluster set, which may be a test's
func currentCluster() Cluster {
	cluster.mu.RLock()
	defer cluster.mu.RUnlock()

	return cluster.c
}

// SetCluster makes the package use c, and returns the function that restores the previous Cluster. Only tests call it.
func SetCluster(c Cluster) func() {
	cluster.mu.Lock()
	defer cluster.mu.Unlock()

	previous := cluster.c
	cluster.c = c

	return func() {
		cluster.mu.Lock()
		defer cluster.mu.Unlock()

		cluster.c = previous
	}
}
