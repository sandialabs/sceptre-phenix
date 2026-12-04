package cmd

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/sys/unix"
)

// mkdirMode makes the directory path with mode, after the umask.
func mkdirMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()

	if err := os.MkdirAll(path, 0o750); err != nil {
		t.Fatalf("os.MkdirAll(%s) error = %v", path, err)
	}

	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("os.Chmod(%s) error = %v", path, err)
	}
}

// refusingStat is [os.Stat], except that it refuses path with a permission error.
func refusingStat(path string) func(string) (os.FileInfo, error) {
	return func(name string) (os.FileInfo, error) {
		if name == path {
			return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrPermission}
		}

		return os.Stat(name)
	}
}

// base-dir.apps passes when the directory or its bin directory is missing, since the directory is optional, and
// warns when phenix cannot look in it.
func TestAppsDirCheck(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	good := filepath.Join(root, "good")
	mkdirMode(t, filepath.Join(good, "bin"), 0o755)

	noBin := filepath.Join(root, "nobin")
	mkdirMode(t, noBin, 0o755)

	binFile := filepath.Join(root, "binfile")
	mkdirMode(t, binFile, 0o755)
	writeProgram(t, binFile, "bin", "", 0o644)

	file := writeProgram(t, root, "file", "", 0o644)
	missing := filepath.Join(root, "missing")

	tests := map[string]struct {
		dir      string
		noAccess string // a path that access refuses
		noStat   string // a path that stat refuses
		want     doctorCheck
		wantHint string
	}{
		"good": {
			dir:  good,
			want: row("", doctorPass, good+". phenix looks for user programs in "+good+"/bin before PATH"),
		},
		"missing": {
			dir:  missing,
			want: row("", doctorPass, missing+" does not exist, so phenix finds user programs only on PATH"),
		},
		"no bin": {
			dir:  noBin,
			want: row("", doctorPass, noBin+"/bin does not exist, so phenix finds user programs only on PATH"),
		},
		"a file": {
			dir:      file,
			want:     row("", doctorWarn, file+" is not a directory, so phenix finds user programs only on PATH"),
			wantHint: "make base-dir.apps and its bin directory readable and searchable by the user that runs phenix, or remove them",
		},
		"bin a file": {
			dir:      binFile,
			want:     row("", doctorWarn, binFile+"/bin is not a directory, so phenix finds user programs only on PATH"),
			wantHint: "make base-dir.apps and its bin directory readable and searchable by the user that runs phenix, or remove them",
		},
		"bin not searchable": {
			dir:      good,
			noAccess: filepath.Join(good, "bin"),
			want: row("", doctorWarn,
				good+"/bin is not readable and searchable by this user, so phenix cannot use its programs"),
			wantHint: "make base-dir.apps and its bin directory readable and searchable by the user that runs phenix, or remove them",
		},
		"relative": {
			dir:      "apps",
			want:     row("", doctorWarn, "apps is relative, so phenix does not look in it for user programs"),
			wantHint: "set base-dir.apps to an absolute path, or unset it to use <base-dir.phenix>/apps",
		},
		"bin cannot be read": {
			dir:    good,
			noStat: filepath.Join(good, "bin"),
			want: row("", doctorWarn,
				"stat "+good+"/bin: permission denied, so phenix finds user programs only on PATH"),
			wantHint: "make base-dir.apps and its bin directory readable and searchable by the user that runs phenix, or remove them",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			env := fakeDoctorEnv(nil, false)
			env.access = func(path string, mode uint32) error {
				if path == tc.noAccess {
					return unix.EACCES
				}

				return unix.Access(path, mode)
			}
			env.stat = refusingStat(tc.noStat)

			got := env.appsDirCheck(tc.dir)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("appsDirCheck(%s) mismatch (-want +got):\n%s", tc.dir, diff)
			}

			if hint := doctorHintOf(got, appsDirHint); hint != tc.wantHint {
				t.Errorf("appsDirHint() = %q, want %q", hint, tc.wantHint)
			}
		})
	}
}

// A PHENIX_BASE_DIR_APPS that names a missing directory passes, as the base-dir.apps row does.
func TestAppsDirSettingValue(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "missing")

	got, ok := settingValueCheck(fakeDoctorEnv(nil, false), appsKey, missing)
	want := row("", doctorPass, missing+" does not exist, so phenix finds user programs only on PATH")

	if diff := cmp.Diff(want, got); !ok || diff != "" {
		t.Errorf("settingValueCheck(%s) = %t, mismatch (-want +got):\n%s", appsKey, ok, diff)
	}
}

// The apps check lists the user programs in <base-dir.apps>/bin with those on PATH, the schedulers too, and names
// each program from the directory with the program on PATH that it hides. A program does not hide itself when the
// directory is also on PATH, and a file named only by a prefix is not a program.
func TestAppsCheckAppsDir(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	bin, path, link := filepath.Join(root, "bin"), filepath.Join(root, "path"), filepath.Join(root, "link")

	mkdirMode(t, bin, 0o755)
	mkdirMode(t, path, 0o755)

	if err := os.Symlink(bin, link); err != nil {
		t.Fatalf("os.Symlink(%s) error = %v", link, err)
	}

	writeProgram(t, bin, "phenix-app-sceptre", "#!/bin/sh\n", 0o755)
	writeProgram(t, bin, "phenix-scheduler-custom", "#!/bin/sh\n", 0o755)
	writeProgram(t, bin, "phenix-app-noexec", "#!/bin/sh\n", 0o644)
	writeProgram(t, bin, "phenix-app-", "#!/bin/sh\n", 0o755)
	writeProgram(t, bin, "qemu-img", "#!/bin/sh\n", 0o755)
	mkdirMode(t, filepath.Join(bin, "phenix-app-dir"), 0o755)

	writeProgram(t, path, "phenix-app-sceptre", "#!/bin/sh\n", 0o755)
	writeProgram(t, path, "phenix-app-other", "#!/bin/sh\n", 0o755)

	tests := map[string]struct {
		path []string
		want string
	}{
		"bin not on PATH": {
			path: []string{path},
			want: "apps: other, sceptre. SCORCH components: none. Schedulers: custom. From BIN: " +
				"phenix-app-sceptre (hides PATH/phenix-app-sceptre), phenix-scheduler-custom",
		},
		"bin on PATH": {
			path: []string{bin, path},
			want: "apps: other, sceptre. SCORCH components: none. Schedulers: custom. From BIN: " +
				"phenix-app-sceptre, phenix-scheduler-custom",
		},
		"link to bin on PATH": {
			path: []string{link, path},
			want: "apps: other, sceptre. SCORCH components: none. Schedulers: custom. From BIN: " +
				"phenix-app-sceptre, phenix-scheduler-custom",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			env := fakeDoctorEnv(map[string]string{"PATH": strings.Join(tc.path, ":")}, false)
			env.lookPath = lookPathDirs(tc.path...)

			got := env.appsCheck(bin)
			got.Detail = strings.ReplaceAll(strings.ReplaceAll(got.Detail, bin, "BIN"), path, "PATH")

			if diff := cmp.Diff(row("", doctorPass, tc.want), got); diff != "" {
				t.Errorf("appsCheck() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// userProgramIn finds only a user program, by its file name, in an absolute directory.
func TestUserProgramIn(t *testing.T) {
	t.Parallel()

	program := writeProgram(t, t.TempDir(), "phenix-app-x", "#!/bin/sh\n", 0o755)

	// every path is the program, so only the names and the directory decide
	env := fakeDoctorEnv(nil, false)
	env.stat = func(string) (os.FileInfo, error) { return os.Stat(program) }
	env.access = func(string, uint32) error { return nil }

	tests := map[string]struct {
		bin, name string
		want      bool
	}{
		"user app":       {bin: "/apps/bin", name: "phenix-app-x", want: true},
		"user scheduler": {bin: "/apps/bin", name: "phenix-scheduler-x", want: true},
		"relative bin":   {bin: "apps/bin", name: "phenix-app-x", want: false},
		"only a prefix":  {bin: "/apps/bin", name: "phenix-app-", want: false},
		"other program":  {bin: "/apps/bin", name: "qemu-img", want: false},
		"leaves bin":     {bin: "/apps/bin", name: "phenix-app-x/../../phenix-app-x", want: false},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, got := env.userProgramIn(tc.bin, tc.name); got != tc.want {
				t.Errorf("userProgramIn(%s, %s) = %t, want %t", tc.bin, tc.name, got, tc.want)
			}
		})
	}
}

// apps-writable warns when every user can write <base-dir.apps>/bin or a user program in it, and passes without the
// directory.
func TestAppsWritableCheck(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	safe := filepath.Join(root, "safe")
	mkdirMode(t, safe, 0o755)
	writeProgram(t, safe, "phenix-app-ok", "#!/bin/sh\n", 0o775)

	open := filepath.Join(root, "open")
	mkdirMode(t, open, 0o777)
	writeProgram(t, open, "phenix-app-ok", "#!/bin/sh\n", 0o755)

	programs := filepath.Join(root, "programs")
	mkdirMode(t, programs, 0o755)
	writeProgram(t, programs, "phenix-app-open", "#!/bin/sh\n", 0o757)
	writeProgram(t, programs, "phenix-scheduler-open", "#!/bin/sh\n", 0o777)
	writeProgram(t, programs, "notes.txt", "", 0o666)

	missing := filepath.Join(root, "missing")
	file := writeProgram(t, root, "file", "", 0o644)

	hint := "run chmod o-w <path> on each path, so that only an administrator can add or change the programs " +
		"that phenix runs"
	accessHint := "make base-dir.apps and its bin directory readable and searchable by the user that runs phenix, " +
		"or remove them"

	tests := map[string]struct {
		bin      string
		noStat   string // a path that stat refuses
		noList   bool   // readDir fails
		want     doctorCheck
		wantHint string
	}{
		"missing": {bin: missing, want: row("", doctorPass, "no directory "+missing)},
		"a file":  {bin: file, want: row("", doctorPass, "no directory "+file)},
		"parent a file": {
			bin:  filepath.Join(file, "bin"),
			want: row("", doctorPass, "no directory "+filepath.Join(file, "bin")),
		},
		"relative": {
			bin:  "apps/bin",
			want: row("", doctorPass, "apps/bin is relative, so phenix does not use it (the base-dir.apps row warns about it)"),
		},
		"cannot stat": {
			bin: safe, noStat: safe,
			want: row("", doctorWarn, "cannot read "+safe+": permission denied"), wantHint: accessHint,
		},
		"cannot list": {
			bin: safe, noList: true,
			want: row("", doctorWarn, "cannot list "+safe+": permission denied"), wantHint: accessHint,
		},
		"safe": {bin: safe, want: row("", doctorPass, safe+" and its programs are not writable by other users")},
		"open directory": {
			bin:      open,
			want:     row("", doctorWarn, "every user can write "+open+", and phenix runs the programs in "+open+" as its own user"),
			wantHint: hint,
		},
		"open programs": {
			bin: programs,
			want: row("", doctorWarn, "every user can write these: "+programs+"/phenix-app-open, "+
				programs+"/phenix-scheduler-open, and phenix runs the programs in "+programs+" as its own user"),
			wantHint: hint,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			env := fakeDoctorEnv(nil, false)
			env.stat = refusingStat(tc.noStat)
			env.readDir = func(name string) ([]os.DirEntry, error) {
				if tc.noList {
					return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
				}

				return os.ReadDir(name)
			}

			got := env.appsWritableCheck(tc.bin)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("appsWritableCheck(%s) mismatch (-want +got):\n%s", tc.bin, diff)
			}

			if got := doctorHintOf(got, appsWritableHint); got != tc.wantHint {
				t.Errorf("appsWritableHint() = %q, want %q", got, tc.wantHint)
			}
		})
	}
}

// apps-python warns when <base-dir.apps>/lib holds Python packages, but PYTHONUSERBASE does not name base-dir.apps.
func TestAppsPythonCheck(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	packages := filepath.Join(root, "packages")
	site := filepath.Join(packages, "lib", "python3.12")
	mkdirMode(t, filepath.Join(site, "site-packages"), 0o755)

	other := filepath.Join(root, "other")
	mkdirMode(t, filepath.Join(other, "lib", "pkgconfig"), 0o755)

	hint := "set PYTHONUSERBASE to base-dir.apps for phenix and for pip install --user, as the phenix container " +
		"image does"

	tests := map[string]struct {
		dir      string
		vars     map[string]string
		want     doctorCheck
		wantHint string
	}{
		"no lib": {
			dir:  filepath.Join(root, "missing"),
			vars: nil,
			want: row("", doctorPass, "no Python packages in "+filepath.Join(root, "missing", "lib")),
		},
		"no python directory": {
			dir:  other,
			vars: nil,
			want: row("", doctorPass, "no Python packages in "+filepath.Join(other, "lib")),
		},
		"set": {
			dir:  packages,
			vars: map[string]string{"PYTHONUSERBASE": packages + "/"},
			want: row("", doctorPass, "PYTHONUSERBASE is "+packages+", so Python apps import the packages in "+site),
		},
		"not set": {
			dir:      packages,
			vars:     nil,
			want:     row("", doctorWarn, "PYTHONUSERBASE is not set, so Python apps do not import the packages in "+site),
			wantHint: hint,
		},
		"another directory": {
			dir:  packages,
			vars: map[string]string{"PYTHONUSERBASE": "/root/.local"},
			want: row("", doctorWarn, "PYTHONUSERBASE is /root/.local, not "+packages+
				", so Python apps do not import the packages in "+site),
			wantHint: hint,
		},
		"empty": {
			dir:      packages,
			vars:     map[string]string{"PYTHONUSERBASE": ""},
			want:     row("", doctorWarn, "PYTHONUSERBASE is not set, so Python apps do not import the packages in "+site),
			wantHint: hint,
		},
		"relative": {
			dir:  "apps",
			vars: map[string]string{"PYTHONUSERBASE": "rel"},
			want: row("", doctorPass, "apps is relative, so phenix does not use it (the base-dir.apps row warns about it)"),
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := fakeDoctorEnv(tc.vars, false).appsPythonCheck(tc.dir)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("appsPythonCheck(%s) mismatch (-want +got):\n%s", tc.dir, diff)
			}

			if got := doctorHintOf(got, appsPythonHint); got != tc.wantHint {
				t.Errorf("appsPythonHint() = %q, want %q", got, tc.wantHint)
			}
		})
	}
}

// app-runtimes checks the programs in <base-dir.apps>/bin before those on PATH, and warns about a program there
// that is not executable, which phenix skips for the one on PATH.
func TestAppRuntimesCheckAppsDir(t *testing.T) {
	t.Parallel()

	in := fakeDoctorInput(newDoctorTestDir(t), nil)
	bin, path := doctorAppsBin(in), t.TempDir()

	mkdirMode(t, bin, 0o755)
	writeProgram(t, bin, "phenix-app-skipped", "#!/bin/sh\n", 0o644)
	writeProgram(t, bin, "phenix-app-crlf", "#!/bin/sh\r\n", 0o755)
	writeProgram(t, path, "phenix-app-skipped", "#!/bin/sh\n", 0o755)
	writeProgram(t, path, "phenix-app-crlf", "#!/bin/sh\n", 0o755)

	in.env.lookup = fakeDoctorEnv(map[string]string{"PATH": path}, false).lookup
	in.env.lookPath = lookPathDirs(path)

	got := appRuntimesCheck(in)
	got.Detail = strings.ReplaceAll(strings.ReplaceAll(got.Detail, bin, "BIN"), path, "PATH")

	want := row("", doctorWarn, "the #! line of BIN/phenix-app-crlf ends in a carriage return (Windows line ends), "+
		"so the kernel cannot find its interpreter, BIN/phenix-app-skipped is not executable by this user, so phenix "+
		"runs PATH/phenix-app-skipped in its place")
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("appRuntimesCheck() mismatch (-want +got):\n%s", diff)
	}
}

// scenario-apps finds the program of an app in <base-dir.apps>/bin, but never one whose name leaves the directory.
func TestMissingProgramsAppsDir(t *testing.T) {
	t.Parallel()

	in := fakeDoctorInput(newDoctorTestDir(t), nil)
	bin := doctorAppsBin(in)

	mkdirMode(t, bin, 0o755)
	writeProgram(t, bin, "phenix-app-mine", "#!/bin/sh\n", 0o755)
	writeProgram(t, filepath.Dir(bin), "phenix-app-x", "#!/bin/sh\n", 0o755)

	in.env.lookPath = lookPathIn(nil)

	uses := map[string][]string{"mine": {"scenario s1"}, "gone": {"scenario s1"}, "x/../../phenix-app-x": {"scenario s1"}}

	got := in.missingPrograms(uses, nil, userAppPrefix, bin)
	want := []string{"phenix-app-gone (scenario s1)", "phenix-app-x/../../phenix-app-x (scenario s1)"}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("missingPrograms() mismatch (-want +got):\n%s", diff)
	}
}

// The registered rows base-dir.apps, apps, apps-writable and apps-python check the directory that base-dir.apps
// sets, or its bin directory, and give their hints.
func TestDoctorAppsRowsUseTheSetting(t *testing.T) {
	t.Parallel()

	dir := newDoctorTestDir(t)
	custom := filepath.Join(dir, "custom")
	bin, site := filepath.Join(custom, "bin"), filepath.Join(custom, "lib", "python3.12")

	mkdirMode(t, bin, 0o777)
	mkdirMode(t, site, 0o755)
	writeProgram(t, bin, "phenix-app-mine", "#!/bin/sh\n", 0o755)

	dirHint := "set base-dir.apps to an absolute path, or unset it to use <base-dir.phenix>/apps"
	relative := " is relative, so phenix does not use it (the base-dir.apps row warns about it)"

	tests := map[string]struct {
		apps string
		want []doctorResult
	}{
		"absolute": {
			apps: custom,
			want: []doctorResult{
				{
					ID: appsKey, Group: doctorGroupDirs, Name: appsKey, Status: doctorPass,
					Detail: custom + ". phenix looks for user programs in " + bin + " before PATH",
				},
				{
					ID: "apps", Group: doctorGroupApps, Name: "apps", Status: doctorPass,
					Detail: "apps: mine. SCORCH components: none. Schedulers: none. From " + bin + ": phenix-app-mine",
				},
				{
					ID: appsWritableName, Group: doctorGroupApps, Name: appsWritableName, Status: doctorWarn,
					Detail: "every user can write " + bin + ", and phenix runs the programs in " + bin + " as its own user",
					Hint: "run chmod o-w <path> on each path, so that only an administrator can add or change the " +
						"programs that phenix runs",
				},
				{
					ID: appsPythonName, Group: doctorGroupApps, Name: appsPythonName, Status: doctorWarn,
					Detail: "PYTHONUSERBASE is not set, so Python apps do not import the packages in " + site,
					Hint: "set PYTHONUSERBASE to base-dir.apps for phenix and for pip install --user, as the phenix " +
						"container image does",
				},
			},
		},
		"relative": {
			apps: "apps",
			want: []doctorResult{
				{
					ID: appsKey, Group: doctorGroupDirs, Name: appsKey, Status: doctorWarn,
					Detail: "apps is relative, so phenix does not look in it for user programs", Hint: dirHint,
				},
				{
					ID: "apps", Group: doctorGroupApps, Name: "apps", Status: doctorPass,
					Detail: "no phenix-app-*, phenix-scorch-component-* or phenix-scheduler-* programs in apps/bin or on PATH",
				},
				{
					ID: appsWritableName, Group: doctorGroupApps, Name: appsWritableName, Status: doctorPass,
					Detail: "apps/bin" + relative,
				},
				{ID: appsPythonName, Group: doctorGroupApps, Name: appsPythonName, Status: doctorPass, Detail: "apps" + relative},
			},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			in := fakeDoctorInput(dir, map[string]string{appsKey: tc.apps})

			byID := make(map[string]doctorResult)
			for _, r := range runDoctorChecks(t.Context(), in, doctorChecks(), nil) {
				byID[r.ID] = r
			}

			for _, want := range tc.want {
				if diff := cmp.Diff(want, byID[want.ID]); diff != "" {
					t.Errorf("result %s with %s %s mismatch (-want +got):\n%s", want.ID, appsKey, tc.apps, diff)
				}
			}
		})
	}
}
