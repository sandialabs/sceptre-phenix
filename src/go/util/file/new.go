package file

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// maxNewSuffix bounds the suffixes WriteNew tries for a name that is taken.
const maxNewSuffix = 100

// newFileMode is the mode of a file that CopyNew makes.
const newFileMode = 0o600

var (
	// ErrExists is the error for a name that is taken. WriteNew returns it when each suffixed name is taken too.
	ErrExists = errors.New("file exists")

	// ErrTooLarge is returned by CopyNew for a source that is larger than the limit.
	ErrTooLarge = errors.New("file too large")
)

// WriteNew writes data to a new file at name (a path relative to dir) in the local folder dir. It never replaces a
// file: when the name is taken, it adds -1, -2 and so on before the extension. It returns the name that it wrote.
// The folder of the file must exist.
func WriteNew(dir, name string, data []byte) (string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)

	for n := range maxNewSuffix {
		candidate := name
		if n > 0 {
			candidate = fmt.Sprintf("%s-%d%s", stem, n, ext)
		}

		_, err := CopyNew(filepath.Join(dir, candidate), bytes.NewReader(data), 0)
		if errors.Is(err, fs.ErrExist) {
			continue
		}

		if err != nil {
			return "", fmt.Errorf("writing %s: %w", candidate, err)
		}

		return candidate, nil
	}

	return "", fmt.Errorf("%w: %s and %d other names", ErrExists, name, maxNewSuffix-1)
}

// CopyNew copies src to a file at local that it creates, and returns its size. It fails with [fs.ErrExist] when a file is
// there, and with ErrTooLarge when src holds more than limit bytes (0 sets no limit). It removes a file that it could not
// write in full.
func CopyNew(local string, src io.Reader, limit int64) (int64, error) {
	f, err := os.OpenFile(local, os.O_CREATE|os.O_EXCL|os.O_WRONLY, newFileMode)
	if err != nil {
		return 0, err //nolint:wrapcheck // the caller wraps it
	}

	if limit > 0 {
		src = io.LimitReader(src, limit+1)
	}

	size, err := io.Copy(f, src)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}

	if err == nil && limit > 0 && size > limit {
		err = ErrTooLarge
	}

	if err != nil {
		_ = os.Remove(local)

		return 0, err //nolint:wrapcheck // the caller wraps it
	}

	return size, nil
}
