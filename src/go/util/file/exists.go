package file

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"phenix/util/mm/mmcli"
)

// errNoExistenceCheck is AnyFileExists's error when DefaultClusterFiles cannot check for files.
var errNoExistenceCheck = errors.New("the cluster files cannot be checked for existing files")

// fileExister is the optional part of ClusterFiles that checks for named files.
type fileExister interface {
	AnyFileExists(names []string) (bool, error)
}

// AnyFileExists reports whether any of the named files (paths relative to minimega's files directory, in one
// directory, matched exactly) exists on the headnode or a mesh node.
func AnyFileExists(names []string) (bool, error) {
	if len(names) == 0 {
		return false, nil
	}

	if e, ok := DefaultClusterFiles.(fileExister); ok {
		return e.AnyFileExists(names) //nolint:wrapcheck // passthrough
	}

	return false, errNoExistenceCheck
}

// AnyFileExists lists the files' directory, narrowed to their common prefix, on the mesh and the headnode.
func (MMClusterFiles) AnyFileExists(names []string) (bool, error) {
	clean := make([]string, len(names))

	for i, name := range names {
		clean[i] = strings.TrimPrefix(path.Clean("/"+name), "/")

		if path.Dir(clean[i]) != path.Dir(clean[0]) {
			return false, fmt.Errorf("checking files %s and %s: not in one directory", clean[0], clean[i])
		}
	}

	dir := path.Dir(clean[0])

	pattern, ok := listingPattern(dir, clean)
	if !ok {
		return false, fmt.Errorf("checking files in %s: the directory cannot be listed safely", dir)
	}

	if err := mmcli.SafeArg(pattern); err != nil {
		return false, fmt.Errorf("checking files in %s: %w", dir, err)
	}

	for _, command := range []string{"file list " + pattern, "mesh send all file list " + pattern} {
		listed, err := listFileNames(command)
		if err != nil {
			return false, fmt.Errorf("checking files in %s: %w", dir, err)
		}

		for _, names := range listed {
			for _, name := range clean {
				if present(names, name) {
					return true, nil
				}
			}
		}
	}

	return false, nil
}
