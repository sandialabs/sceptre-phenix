package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	appsKey          = "base-dir.apps"
	appsWritableName = "apps-writable"
	appsPythonName   = "apps-python"

	// userSchedulerPrefix names the executables phenix runs for user schedulers.
	userSchedulerPrefix = "phenix-scheduler-"

	groupWriteBit  = 0o020
	othersWriteBit = 0o002

	// Phrases in the details of rows, which their hints look for.
	notAbsolutePhrase  = "is relative"
	cannotReadPhrase   = "cannot read"
	cannotListPhrase   = "cannot list"
	othersChangePhrase = "other users can change"

	// appsAccessHint is the hint of an apps row that warns because phenix cannot look in the directory.
	appsAccessHint = "make " + appsKey + " and its bin directory readable and searchable by the user that runs " +
		"phenix, or remove them"

	// relativeAppsDetail ends the detail of an apps row whose directory is relative.
	relativeAppsDetail = " " + notAbsolutePhrase + ", so phenix does not use it (the " + appsKey + " row warns about it)"
)

// userProgramPrefixes are the name prefixes of the programs that phenix looks for in <base-dir.apps>/bin.
//
//nolint:gochecknoglobals // constant list
var userProgramPrefixes = []string{userAppPrefix, scorchComponentPrefix, userSchedulerPrefix}

// doctorAppsDir is the base-dir.apps directory of the settings of in.
func doctorAppsDir(in *doctorInput) string {
	return derivedBaseDir(in.text(appsKey), in.text("base-dir.phenix"), appsSubdir)
}

// doctorAppsBin is the directory in which phenix looks for user programs before PATH with the settings of in.
func doctorAppsBin(in *doctorInput) string {
	return filepath.Join(doctorAppsDir(in), "bin")
}

// isUserProgram tells if name is the prefix of a user app, SCORCH component or user scheduler, followed by a name.
func isUserProgram(name string) bool {
	return slices.ContainsFunc(userProgramPrefixes, func(prefix string) bool {
		return len(name) > len(prefix) && strings.HasPrefix(name, prefix)
	})
}

// userProgramIn returns the path of the program name in bin when phenix runs it from there: bin is absolute, name
// is a file name and a user program name, and the file, after symlinks, is a regular file that this user can execute.
func (e doctorEnv) userProgramIn(bin, name string) (string, bool) {
	if !filepath.IsAbs(bin) || !isUserProgram(name) || strings.Contains(name, "/") || filepath.Base(name) != name {
		return "", false
	}

	path := filepath.Join(bin, name)

	info, err := e.stat(path)
	if err != nil || !info.Mode().IsRegular() || e.access(path, unix.X_OK) != nil {
		return "", false
	}

	return path, true
}

// findUserProgram returns the path of the program name as phenix finds it: in bin first, then on PATH.
func (e doctorEnv) findUserProgram(bin, name string) (string, bool) {
	if path, ok := e.userProgramIn(bin, name); ok {
		return path, true
	}

	path, err := e.lookPath(name)

	return path, err == nil
}

// appsDirCheck checks dir, the base-dir.apps directory. The directory is optional, so a missing one passes. Each
// problem only warns: phenix then finds user programs only on PATH.
func (e doctorEnv) appsDirCheck(dir string) doctorCheck {
	if !filepath.IsAbs(dir) {
		return warnCheck(dir + " " + notAbsolutePhrase + ", so phenix does not look in it for user programs")
	}

	bin := filepath.Join(dir, "bin")

	for _, path := range []string{dir, bin} {
		info, err := e.stat(path)

		switch {
		case errors.Is(err, fs.ErrNotExist):
			return passCheck(path + " does not exist, so phenix finds user programs only on PATH")
		case err != nil:
			return warnCheck(err.Error() + ", so phenix finds user programs only on PATH")
		case !info.IsDir():
			return warnCheck(path + " is not a directory, so phenix finds user programs only on PATH")
		case e.access(path, unix.R_OK|unix.X_OK) != nil:
			return warnCheck(path + " is not readable and searchable by this user, so phenix cannot use its programs")
		}
	}

	return passCheck(dir + ". phenix looks for user programs in " + bin + " before PATH")
}

// appsDirHint is what to do about a base-dir.apps row that warns.
func appsDirHint(c doctorCheck) string {
	if strings.Contains(c.Detail, notAbsolutePhrase) {
		return "set " + appsKey + " to an absolute path, or unset it to use <base-dir.phenix>/" + appsSubdir
	}

	return appsAccessHint
}

// appsWritableCheck warns when a user other than root and the user that runs phenix can change what phenix runs from
// dir, the base-dir.apps directory: dir, its bin directory and a user program in it, or a directory that Python
// imports packages from and what is directly in it. A relative dir passes, because phenix does not use it.
func appsWritableCheck(in *doctorInput, dir string) doctorCheck {
	if !filepath.IsAbs(dir) {
		return passCheck(dir + relativeAppsDetail)
	}

	info, err := in.env.stat(dir)

	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ENOTDIR) || err == nil && !info.IsDir():
		return passCheck("no directory " + dir)
	case err != nil:
		return warnCheck(fmt.Sprintf("%s %s: %v", cannotReadPhrase, dir, unwrapPathError(err)))
	}

	var (
		bin   = filepath.Join(dir, "bin")
		lib   = filepath.Join(dir, "lib")
		paths = []string{dir, bin}
	)

	programs, err := in.env.readDir(bin)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, unix.ENOTDIR) {
		return warnCheck(fmt.Sprintf("%s %s: %v", cannotListPhrase, bin, unwrapPathError(err)))
	}

	for _, entry := range programs {
		if isUserProgram(entry.Name()) {
			paths = append(paths, filepath.Join(bin, entry.Name()))
		}
	}

	paths = append(paths, lib)
	for _, python := range in.env.pythonDirs(lib) {
		site := filepath.Join(python, "site-packages")
		paths = append(paths, python, site)

		packages, _ := in.env.readDir(site) // a missing one holds no packages
		for _, entry := range packages {
			paths = append(paths, filepath.Join(site, entry.Name()))
		}
	}

	var problems []string

	for _, path := range paths {
		if info, err := in.env.stat(path); err == nil {
			if problem := in.changeableBy(info); problem != "" {
				problems = append(problems, path+" ("+problem+")")
			}
		}
	}

	if len(problems) == 0 {
		return passCheck("only root and the user that runs phenix can change the programs and Python package directories in " + dir)
	}

	return warnCheck(othersChangePhrase + " " + shortList(problems) + ", and phenix runs what is in " + dir +
		" as its own user")
}

// changeableBy says why a user other than root and the user that runs phenix can change the file info describes, or
// "". The group of root, and a group with the id of the owner, which holds only the owner, can write.
func (in *doctorInput) changeableBy(info os.FileInfo) string {
	mode := info.Mode().Perm()
	if mode&othersWriteBit != 0 {
		return fmt.Sprintf("every user can write, mode %04o", mode)
	}

	owner, group, ok := fileOwners(info)

	switch {
	case !ok:
		return ""
	case !in.secretOwnerOK(owner):
		return "belongs to " + in.env.userLabel(owner)
	case mode&groupWriteBit != 0 && group != 0 && group != owner:
		return fmt.Sprintf("group %d can write, mode %04o", group, mode)
	}

	return ""
}

// pythonDirs returns the python<version> directories in lib.
func (e doctorEnv) pythonDirs(lib string) []string {
	entries, err := e.readDir(lib)
	if err != nil {
		return nil
	}

	var dirs []string

	for _, entry := range entries {
		path := filepath.Join(lib, entry.Name())
		if info, err := e.stat(path); err == nil && info.IsDir() && strings.HasPrefix(entry.Name(), "python") {
			dirs = append(dirs, path)
		}
	}

	return dirs
}

// appsWritableHint is what to do about an apps-writable row that warns.
func appsWritableHint(c doctorCheck) string {
	return hostHints(c, [][2]string{
		{cannotReadPhrase, appsAccessHint},
		{cannotListPhrase, appsAccessHint},
		{othersChangePhrase, "run chown root <path> and chmod go-w <path> on each path, so that only an administrator " +
			"can change what phenix runs"},
	})
}

// appsPythonCheck warns when the lib directory of dir, the base-dir.apps directory, holds Python packages but
// PYTHONUSERBASE does not name dir: Python then does not import them for the apps. A relative dir passes, because
// phenix does not use it.
func (e doctorEnv) appsPythonCheck(dir string) doctorCheck {
	if !filepath.IsAbs(dir) {
		return passCheck(dir + relativeAppsDetail)
	}

	lib := filepath.Join(dir, "lib")

	pythons := e.pythonDirs(lib)
	if len(pythons) == 0 {
		return passCheck("no Python packages in " + lib)
	}

	userBase, ok := e.lookup("PYTHONUSERBASE")

	switch {
	case ok && filepath.Clean(userBase) == filepath.Clean(dir):
		return passCheck("PYTHONUSERBASE is " + dir + ", so Python apps import the packages in " +
			strings.Join(pythons, ", "))
	case !ok || userBase == "":
		return warnCheck("PYTHONUSERBASE is not set, so Python apps do not import the packages in " +
			strings.Join(pythons, ", "))
	}

	return warnCheck(fmt.Sprintf("PYTHONUSERBASE is %s, not %s, so Python apps do not import the packages in %s",
		userBase, dir, strings.Join(pythons, ", ")))
}

// appsPythonHint is what to do about an apps-python row that warns.
func appsPythonHint(doctorCheck) string {
	return "set PYTHONUSERBASE to " + appsKey + " for phenix and for pip install --user, as the phenix container " +
		"image does"
}
