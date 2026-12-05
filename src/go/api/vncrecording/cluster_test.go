package vncrecording

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The playback copy is named by its digest and holds exactly the checked bytes, whatever the folder held before.
func TestWritePlayback(t *testing.T) {
	t.Parallel()

	expDir := t.TempDir()
	dir := filepath.Join(expDir, PlaybackDir)
	data := []byte("1:KeyEvent,true,a\n")
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:]) + ".kb"

	check := func(t *testing.T) {
		t.Helper()

		name, err := writePlayback(expDir, data)
		if err != nil || name != want {
			t.Fatalf("writePlayback() = %q, %v, want %q", name, err, want)
		}

		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("writePlayback() left %v (%v), want a regular file", info, err)
		}

		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != string(data) {
			t.Fatalf("writePlayback() wrote %q (%v), want %q", got, err, data)
		}
	}

	check(t) // a new folder
	check(t) // the same copy again

	// a write that a crash cut short
	if err := os.WriteFile(filepath.Join(dir, want), data[:4], 0o600); err != nil {
		t.Fatal(err)
	}

	check(t)

	// a symlink of the name, which must not be written through
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(dir, want)); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(dir, want)); err != nil {
		t.Fatal(err)
	}

	check(t)

	if got, _ := os.ReadFile(outside); string(got) != "keep" {
		t.Errorf("writePlayback() wrote %q through a symlink", got)
	}
}

// A head node copy is used only when it has the listed size; a smaller one is removed, a larger one is stale.
func TestHeadCopy(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	local := filepath.Join(dir, "r.kb")

	if done, err := headCopy(local, 5, ""); done || err != nil {
		t.Errorf("headCopy() of no copy = %v, %v, want false, nil", done, err)
	}

	if err := os.WriteFile(local, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}

	if done, err := headCopy(local, 5, ""); !done || err != nil {
		t.Errorf("headCopy() of a whole copy = %v, %v, want true, nil", done, err)
	}

	if done, err := headCopy(local, 4, ""); done || !errors.Is(err, ErrStale) {
		t.Errorf("headCopy() of a larger copy = %v, %v, want an error wrapping ErrStale", done, err)
	}

	if done, err := headCopy(local, 9, ""); done || err != nil {
		t.Errorf("headCopy() of a smaller copy = %v, %v, want false, nil", done, err)
	}

	if _, err := os.Lstat(local); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("headCopy() kept the smaller copy (%v)", err)
	}

	// a copy of the right size with other bytes is removed
	digest := sha256Hex([]byte("12345"))

	if err := os.WriteFile(local, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}

	if done, err := headCopy(local, 5, digest); !done || err != nil {
		t.Errorf("headCopy() of a copy with the digest = %v, %v, want true, nil", done, err)
	}

	if err := os.WriteFile(local, []byte("54321"), 0o600); err != nil {
		t.Fatal(err)
	}

	if done, err := headCopy(local, 5, digest); done || err != nil {
		t.Errorf("headCopy() of a copy that differs = %v, %v, want false, nil", done, err)
	}

	if _, err := os.Lstat(local); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("headCopy() kept the copy that differs (%v)", err)
	}

	// a symlink is no copy
	target := filepath.Join(dir, "t")
	if err := os.WriteFile(target, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, local); err != nil {
		t.Fatal(err)
	}

	if done, _ := headCopy(local, 5, ""); done {
		t.Error("headCopy() used a symlink")
	}
}

// A playback folder that is a symlink out of the experiment's folder is not written through.
func TestWritePlaybackSymlinkedFolder(t *testing.T) {
	t.Parallel()

	expDir, outside := t.TempDir(), t.TempDir()

	if err := os.Symlink(outside, filepath.Join(expDir, PlaybackDir)); err != nil {
		t.Fatal(err)
	}

	if name, err := writePlayback(expDir, []byte("1:KeyEvent,true,a\n")); err == nil {
		t.Errorf("writePlayback() through a symlinked folder = %q, want an error", name)
	}

	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("writePlayback() wrote %v outside the experiment's folder", entries)
	}
}

// A head node copy is read without following a symlink.
func TestFileDigestSymlink(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target, link := filepath.Join(dir, "t"), filepath.Join(dir, "l")

	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	if got, err := fileDigest(target); err != nil || got != sha256Hex([]byte("x")) {
		t.Errorf("fileDigest() = %q, %v, want the digest of x", got, err)
	}

	if _, err := fileDigest(link); err == nil {
		t.Error("fileDigest() followed a symlink")
	}
}
