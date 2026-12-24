package v1

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

type injectsTB interface {
	Helper()
	Fatal(args ...any)
}

// stagedPair stages the one injection of src with perms, and returns the source in its inject pair.
func stagedPair(t injectsTB, baseDir, src, perms string) string {
	t.Helper()

	node := Node{InjectionsF: []*Injection{{SrcF: src, DstF: "/inject", PermissionsF: perms}}}

	pairs, err := node.StageInjections(context.Background(), baseDir, StagedInjectsDir(baseDir, "exp"))
	if err != nil {
		t.Fatal(err)
	}

	if got := node.FileInjects(baseDir, "exp"); len(pairs) != 1 || got != pairs[0] {
		t.Fatal(fmt.Sprintf("FileInjects() = %s after StageInjections() = %q, want the same", got, pairs))
	}

	path, _, _ := strings.Cut(strings.TrimPrefix(pairs[0], `"`), `":"`)

	return path
}

func modeOf(t injectsTB, path string) fs.FileMode {
	t.Helper()

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	return info.Mode()
}

func writeSource(t injectsTB, path string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("inject"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestInjectionPermissions checks that minimega gets a source with the octal
// permissions of the injection, and the source itself when the permissions do
// not parse as an unsigned octal number. The mode of the source never changes,
// for an absolute path and for a path relative to the base directory.
func TestInjectionPermissions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		perms string
		want  fs.FileMode
	}{
		{name: "three digits", perms: "755", want: 0o755},
		{name: "leading zero", perms: "0640", want: 0o640},
		{name: "plus sign", perms: "+755", want: 0o755},
		{name: "empty", perms: "", want: 0o600},
		{name: "negative", perms: "-755", want: 0o600},
		{name: "plus and minus", perms: "+-75", want: 0o600},
		{name: "not octal", perms: "999", want: 0o600},
		{name: "too long", perms: "00755", want: 0o600},
		{name: "four digits", perms: "0444", want: 0o444},
		{name: "no access", perms: "0", want: 0},
		{name: "hex", perms: "0x1ff", want: 0o600},
	}

	for _, tt := range tests {
		for _, relative := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, relative %t", tt.name, relative), func(t *testing.T) {
				t.Parallel()

				baseDir := t.TempDir()
				path := filepath.Join(t.TempDir(), "inject.sh")
				src := path

				if relative {
					src = "files/inject.sh"
					path = filepath.Join(baseDir, src)
				}

				writeSource(t, path)

				injected := stagedPair(t, baseDir, src, tt.perms)
				if got := modeOf(t, injected); got != tt.want {
					t.Errorf("injected source with permissions %q has mode %o, want %o", tt.perms, got, tt.want)
				}

				if (injected == path) != (tt.want == 0o600) {
					t.Errorf("injected source with permissions %q is %s, want a copy only for a mode that is not 0600", tt.perms, injected)
				}

				if got := modeOf(t, path); got != 0o600 {
					t.Errorf("source with permissions %q has mode %o after staging, want it unchanged at 0600", tt.perms, got)
				}

				if tt.want&0o400 == 0 {
					return
				}

				if body, err := os.ReadFile(injected); err != nil || string(body) != "inject" {
					t.Errorf("injected source holds %q, error %v, want the content of the source", body, err)
				}
			})
		}
	}
}

// TestInjectionPermissionsProperty checks that any permission bits written in
// octal, with or without a leading plus sign, are the mode of the injected
// source, and that the source keeps its own.
func TestInjectionPermissionsProperty(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	src := filepath.Join(t.TempDir(), "inject")
	writeSource(t, src)

	rapid.Check(t, func(rt *rapid.T) {
		want := fs.FileMode(rapid.Uint32Range(0, 0o777).Draw(rt, "mode"))
		sign := rapid.SampledFrom([]string{"", "+"}).Draw(rt, "sign")
		perms := fmt.Sprintf("%s%o", sign, uint32(want))

		if got := modeOf(rt, stagedPair(rt, baseDir, src, perms)); got != want {
			rt.Fatalf("injected source with permissions %q has mode %o, want %o", perms, got, want)
		}

		if got := modeOf(rt, src); got != 0o600 {
			rt.Fatalf("source has mode %o after staging with permissions %q, want 0600", got, perms)
		}
	})
}

// A folder is staged with what it holds, and only the folder gets the
// permissions. A symbolic link is staged as the file it names.
func TestStageInjectionsFolderAndLink(t *testing.T) {
	t.Parallel()

	baseDir, src := t.TempDir(), filepath.Join(t.TempDir(), "conf")
	writeSource(t, filepath.Join(src, "sub", "a.key"))

	// a mode that a new file does not get, because of the umask
	if err := os.Chmod(filepath.Join(src, "sub", "a.key"), 0o666); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(src, "sub", "a.key"), link); err != nil {
		t.Fatal(err)
	}

	// minimega would inject this link, not the file, although the file has the mode
	sameMode, sameModeLink := filepath.Join(t.TempDir(), "b.key"), filepath.Join(t.TempDir(), "link")
	writeSource(t, sameMode)

	if err := os.Symlink(sameMode, sameModeLink); err != nil {
		t.Fatal(err)
	}

	folder := stagedPair(t, baseDir, src, "0755")
	if folder == src || filepath.Base(folder) != "conf" {
		t.Errorf("injected folder is %s, want a copy named conf", folder)
	}

	got := map[string]fs.FileMode{
		"copy":           modeOf(t, folder),
		"file inside":    modeOf(t, filepath.Join(folder, "sub", "a.key")),
		"source":         modeOf(t, src),
		"link copy":      modeOf(t, stagedPair(t, baseDir, link, "0600")),
		"same mode link": modeOf(t, stagedPair(t, baseDir, sameModeLink, "0600")),
	}

	want := map[string]fs.FileMode{
		"copy":           fs.ModeDir | 0o755,
		"file inside":    0o666,
		"source":         fs.ModeDir | 0o700,
		"link copy":      0o600,
		"same mode link": 0o600,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("modes after staging mismatch (-want +got):\n%s", diff)
	}
}

// Two sources with one name and one mode, in different folders, each get a copy
// of their own.
func TestStageInjectionsSourcesWithTheSameName(t *testing.T) {
	t.Parallel()

	baseDir, got, want := t.TempDir(), map[string]string{}, map[string]string{}

	for _, body := range []string{"first", "second"} {
		src := filepath.Join(t.TempDir(), "a.key")
		if err := os.WriteFile(src, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}

		injected := stagedPair(t, baseDir, src, "0644")

		content, err := os.ReadFile(injected)
		if err != nil {
			t.Fatal(err)
		}

		got[src], want[src] = string(content), body
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("content that each source injects mismatch (-want +got):\n%s", diff)
	}
}

// StageInjections returns the error of a context that ends while cp copies a
// source, so that a caller can tell a canceled redeploy from a failed one.
func TestStageInjectionsContextEndsInACopy(t *testing.T) {
	bin := t.TempDir()
	started, src := filepath.Join(bin, "started"), filepath.Join(t.TempDir(), "a.key")

	writeSource(t, src)

	if err := syscall.Mkfifo(started, 0o600); err != nil {
		t.Fatal(err)
	}

	// a cp that opens the pipe, and then runs until something ends it
	script := fmt.Sprintf("#!/bin/sh\n: > '%s'\nexec sleep 60\n", started)
	if err := os.WriteFile(filepath.Join(bin, "cp"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go func() {
		_, _ = os.ReadFile(started) // returns once cp runs

		cancel()
	}()

	node := Node{InjectionsF: []*Injection{{SrcF: src, DstF: "/a", PermissionsF: "0644"}}}

	_, err := node.StageInjections(ctx, t.TempDir(), t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Errorf("StageInjections() with a context canceled during the copy error = %v, want context.Canceled", err)
	}
}

// StageInjections leaves a missing source for minimega to report, and a link to
// a missing file. It refuses an empty source and a folder that holds the staged copies, with an error
// that names the node.
func TestStageInjectionsSourceErrors(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()

	missing := filepath.Join(t.TempDir(), "missing")
	if got := stagedPair(t, baseDir, missing, "0644"); got != missing {
		t.Errorf("injected source for a missing file is %s, want %s", got, missing)
	}

	dangling := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(missing, dangling); err != nil {
		t.Fatal(err)
	}

	if got := stagedPair(t, baseDir, dangling, "0644"); got != dangling {
		t.Errorf("injected source for a link to a missing file is %s, want %s", got, dangling)
	}

	for _, src := range []string{"", "."} {
		node := Node{
			GeneralF:    &General{HostnameF: "web"},
			InjectionsF: []*Injection{{SrcF: src, DstF: "/base", PermissionsF: "0711"}},
		}

		_, err := node.StageInjections(t.Context(), baseDir, StagedInjectsDir(baseDir, "exp"))
		if err == nil || !strings.HasPrefix(err.Error(), "node web: injection 1") {
			t.Errorf("StageInjections(source %q) error = %v, want one that names the node and the injection", src, err)
		}
	}
}

// StageInjections names the file that phenix cannot read, and leaves no part of
// the copy, so that a later start does not inject it.
func TestStageInjectionsUnreadableSource(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}

	baseDir, src := t.TempDir(), filepath.Join(t.TempDir(), "conf")
	secret := filepath.Join(src, "z.key")

	writeSource(t, filepath.Join(src, "a.key"))
	writeSource(t, secret)

	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}

	for _, source := range []string{src, secret} {
		node := Node{
			GeneralF:    &General{HostnameF: "web"},
			InjectionsF: []*Injection{{SrcF: source, DstF: "/conf", PermissionsF: "0755"}},
		}

		_, err := node.StageInjections(t.Context(), baseDir, StagedInjectsDir(baseDir, "exp"))
		if err == nil || !strings.HasPrefix(err.Error(), "node web: injection 1") ||
			!strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "Permission denied") {
			t.Errorf("StageInjections(%s) error = %v, want one that names the node, the injection and %s", source, err, secret)
		}

		if left, err := filepath.Glob(filepath.Join(StagedInjectsDir(baseDir, "exp"), "*")); err != nil || len(left) != 0 {
			t.Errorf("StageInjections(%s) left %q, error %v, want nothing", source, left, err)
		}
	}
}

// The copy of a folder goes to the same place in the guest as its source: cp
// takes the end of the source path as minimega gives it.
func TestStageInjectionsKeepsTheEndOfTheSource(t *testing.T) {
	t.Parallel()

	src := filepath.Join(t.TempDir(), "conf")
	writeSource(t, filepath.Join(src, "sub", "a.key"))

	inject := func(t *testing.T, source string) []string {
		t.Helper()

		dst := t.TempDir()
		if out, err := exec.CommandContext(t.Context(), "cp", "-fr", source, dst).CombinedOutput(); err != nil {
			t.Fatalf("cp -fr %s error = %v: %s", source, err, out)
		}

		var paths []string

		err := filepath.WalkDir(dst, func(path string, _ fs.DirEntry, err error) error {
			paths = append(paths, strings.TrimPrefix(path, dst))

			return err
		})
		if err != nil {
			t.Fatal(err)
		}

		return paths
	}

	// the cp of macOS refuses a source that ends in "/..", which the cp of Linux takes as "/."
	for end, same := range map[string]string{"": "", "/": "/", "/.": "/.", "/./": "/.", "/sub/..": "/."} {
		t.Run("conf"+end, func(t *testing.T) {
			t.Parallel()

			staged := stagedPair(t, t.TempDir(), src+end, "0755")
			if strings.HasPrefix(staged, src) {
				t.Fatalf("injected source is %s, want a copy", staged)
			}

			if diff := cmp.Diff(inject(t, src+same), inject(t, staged)); diff != "" {
				t.Errorf("files of the injected copy %s mismatch (-source +copy):\n%s", staged, diff)
			}
		})
	}
}

// A start replaces a copy with folders that their owner cannot change.
func TestStageInjectionsReplacesReadOnlyFolders(t *testing.T) {
	t.Parallel()

	baseDir, src := t.TempDir(), filepath.Join(t.TempDir(), "conf")
	writeSource(t, filepath.Join(src, "sub", "a.key"))

	if err := os.Chmod(filepath.Join(src, "sub"), 0o500); err != nil {
		t.Fatal(err)
	}

	yes := true
	spec := &ExperimentSpec{ExperimentNameF: "exp", BaseDirF: baseDir, TopologyF: &TopologySpec{NodesF: []*Node{{
		GeneralF:    &General{SnapshotF: &yes},
		HardwareF:   &Hardware{DrivesF: []*Drive{{ImageF: "a.qc2"}}},
		InjectionsF: []*Injection{{SrcF: src, DstF: "/a", PermissionsF: "0555"}},
	}}}}

	t.Cleanup(func() {
		for _, dir := range []string{src, StagedInjectsDir(baseDir, "exp")} {
			if err := RemoveStagedInjects(dir); err != nil {
				t.Errorf("RemoveStagedInjects(%s) error = %v", dir, err)
			}
		}
	})

	for start := range 2 {
		if err := spec.StageInjections(t.Context()); err != nil {
			t.Fatalf("StageInjections() of start %d error = %v", start+1, err)
		}
	}
}

// An experiment stages only the injections that its minimega script makes, one
// copy for each source and mode. It drops the copies of its last start, and
// keeps those of an experiment with the same base directory.
func TestExperimentSpecStageInjections(t *testing.T) {
	t.Parallel()

	var (
		baseDir   = t.TempDir()
		shared    = filepath.Join(t.TempDir(), "shared")
		unused    = filepath.Join(t.TempDir(), "unused")
		yes, no   = true, false
		partition = 0
	)

	writeSource(t, shared)
	writeSource(t, unused)

	node := func(src, perms string) *Node {
		return &Node{
			GeneralF:    &General{SnapshotF: &yes},
			HardwareF:   &Hardware{DrivesF: []*Drive{{ImageF: "a.qc2"}}},
			InjectionsF: []*Injection{{SrcF: src, DstF: "/a", PermissionsF: perms}},
		}
	}

	external, noBoot, noSnapshot, noPartition := node(unused, "0644"), node(unused, "0644"), node(unused, "0644"), node(unused, "0644")
	external.ExternalF = &yes
	noBoot.GeneralF.DoNotBootF = &yes
	noSnapshot.GeneralF.SnapshotF = &no
	noPartition.HardwareF.DrivesF[0].InjectPartitionF = &partition

	spec := &ExperimentSpec{ExperimentNameF: "exp", BaseDirF: baseDir, TopologyF: &TopologySpec{NodesF: []*Node{
		node(shared, "0644"), node(shared, "0644"), node(shared, "0755"), external, noBoot, noSnapshot, noPartition,
	}}}

	other := filepath.Join(StagedInjectsDir(baseDir, "other"), "old", "kept")

	writeSource(t, other)
	writeSource(t, filepath.Join(StagedInjectsDir(baseDir, "exp"), "old", "stale"))

	if err := spec.StageInjections(t.Context()); err != nil {
		t.Fatalf("StageInjections() error = %v", err)
	}

	staged, err := filepath.Glob(filepath.Join(StagedInjectsDir(baseDir, "exp"), "*", "*"))
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, 0, len(staged))
	for _, path := range staged {
		got = append(got, fmt.Sprintf("%s %o", filepath.Base(path), modeOf(t, path)))
	}

	slices.Sort(got)

	if diff := cmp.Diff([]string{"shared 644", "shared 755"}, got); diff != "" {
		t.Errorf("staged copies mismatch (-want +got):\n%s", diff)
	}

	if !exists(other) {
		t.Errorf("StageInjections() deleted %s, a copy of another experiment", other)
	}
}

// TestNodeInjectsCommandArgs checks the minimega inject arguments FileInjects
// returns: a relative source is under baseDir, an absolute one is as given,
// and a source that is missing or has no permissions is still listed.
func TestNodeInjectsCommandArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		injects []*Injection
		want    string
	}{
		{name: "none", injects: nil, want: ""},
		{
			name:    "relative source",
			injects: []*Injection{{SrcF: "files/a.txt", DstF: "/etc/a.txt"}},
			want:    `"/base/files/a.txt":"/etc/a.txt"`,
		},
		{
			name:    "absolute source",
			injects: []*Injection{{SrcF: "/abs/b.txt", DstF: "/b.txt", PermissionsF: "0644"}},
			want:    `"/abs/b.txt":"/b.txt"`,
		},
		{
			name: "several, in order",
			injects: []*Injection{
				{SrcF: "a", DstF: "/a"},
				{SrcF: "/b", DstF: "/b dir/b"},
			},
			want: `"/base/a":"/a" "/b":"/b dir/b"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			node := Node{InjectionsF: tt.injects}
			if got := node.FileInjects("/base", "exp"); got != tt.want {
				t.Errorf("FileInjects(/base) = %s, want %s", got, tt.want)
			}
		})
	}
}
