package experiment

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	v1 "phenix/types/version/v1"
	"phenix/util/common"
	dct "phenix/util/diskchain/diskchaintest"
	"phenix/util/file"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
	"phenix/util/notes"
)

// filesDirFiles deletes cluster files from the files directory of the head node, and records their names.
type filesDirFiles struct {
	file.ClusterFiles

	deleted []string
}

func (f *filesDirFiles) DeleteFile(name string) error {
	f.deleted = append(f.deleted, name)

	return os.RemoveAll(mm.GetMMFullPath(name)) //nolint:wrapcheck // a test double
}

// useFilesDir makes a new folder minimega's files directory, and filesDirFiles the cluster files, until the test ends.
func useFilesDir(t *testing.T) (string, *filesDirFiles) {
	t.Helper()

	originalBase, originalFiles := common.PhenixBase, file.DefaultClusterFiles

	common.PhenixBase = t.TempDir() //nolint:reassign // the files directory's parent
	fake := new(filesDirFiles)
	file.DefaultClusterFiles = fake //nolint:reassign // install test double

	t.Cleanup(func() {
		common.PhenixBase, file.DefaultClusterFiles = originalBase, originalFiles //nolint:reassign // restore
	})

	return common.PhenixBase + "/images", fake
}

// tree lists the files, folders and links below dir: the mode and the content or link target of each, by relative path.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()

	found := make(map[string]string)

	err := filepath.WalkDir(dir, func(p string, entry fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return err //nolint:wrapcheck // the test reports it
		}

		var content string

		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err //nolint:wrapcheck // the test reports it
			}

			found[strings.TrimPrefix(p, dir+"/")] = "link to " + target

			return nil
		case entry.Type().IsRegular():
			body, err := os.ReadFile(p)
			if err != nil {
				return err //nolint:wrapcheck // the test reports it
			}

			content = " " + string(body)
		}

		found[strings.TrimPrefix(p, dir+"/")] = info.Mode().String() + content

		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("listing %s: %v", dir, err)
	}

	return found
}

// writeMode writes a file with content and mode, and the folders that hold it.
func writeMode(t *testing.T, path, content string, mode fs.FileMode) {
	t.Helper()

	dct.WriteFile(t, path, []byte(content))

	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("os.Chmod(%s) error = %v", path, err)
	}
}

// injectNode is a firecracker node with a snapshot, one drive, and injections.
func injectNode(hostname, image string, injections ...*v1.Injection) *v1.Node {
	node := firecrackerNode(hostname, "vmlinux", "", true, &v1.Drive{ImageF: image})
	node.InjectionsF = injections

	return node
}

// injectSpec is the experiment exp with this base directory, which deploys only to the head node.
func injectSpec(base string) *v1.ExperimentSpec {
	return &v1.ExperimentSpec{
		ExperimentNameF: "exp", BaseDirF: base, DeployModeF: string(common.DeployModeOnlyHeadnode), SchedulesF: map[string]string{},
	}
}

// StageInjects copies each source to <experiment>/inject/<hostname>/<n>/<name>, a folder with all it holds, with their
// modes, or the permissions of the injection. It leaves the sources as they are, and replaces what it staged before.
func TestStageInjects(t *testing.T) { //nolint:paralleltest // replaces package globals
	images, files := useFilesDir(t)
	base, outside := t.TempDir(), t.TempDir()

	writeMode(t, base+"/startup/web1-hostname.sh", "hostname web1", 0o640)
	writeMode(t, outside+"/run.sh", "run", 0o700)
	writeMode(t, outside+"/conf/app.conf", "conf", 0o600)
	writeMode(t, outside+"/conf/sub/tool", "tool", 0o755)

	if err := os.Symlink("sub/tool", outside+"/conf/link"); err != nil {
		t.Fatalf("os.Symlink() error = %v", err)
	}

	if err := os.Chmod(outside+"/conf/sub", 0o500); err != nil {
		t.Fatalf("os.Chmod(conf/sub) error = %v", err)
	}

	writeMode(t, images+"/exp/inject/web1/7/old", "old", 0o600)
	writeMode(t, images+"/exp/inject/web2/0/keep", "keep", 0o600)

	node := injectNode("web1", "a.raw",
		&v1.Injection{SrcF: "startup/web1-hostname.sh", DstF: "/etc/phenix/startup/1_hostname-start.sh", PermissionsF: "0755"},
		&v1.Injection{SrcF: outside + "/run.sh", DstF: "/usr/local/bin/"},
		&v1.Injection{SrcF: outside + "/conf/", DstF: "/etc"},
	)

	t.Cleanup(func() {
		_ = os.Chmod(outside+"/conf/sub", 0o700)
		_ = os.Chmod(images+"/exp/inject/web1/2/conf/sub", 0o700)
	})

	if err := StageInjects(t.Context(), injectSpec(base), node); err != nil {
		t.Fatalf("StageInjects(web1) error = %v", err)
	}

	want := map[string]string{
		"web1/0/web1-hostname.sh": "-rwxr-xr-x hostname web1",
		"web1/1/run.sh":           "-rwx------ run",
		"web1/2/conf/app.conf":    "-rw------- conf",
		"web1/2/conf/sub":         "dr-x------",
		"web1/2/conf/sub/tool":    "-rwxr-xr-x tool",
		"web1/2/conf/link":        "link to sub/tool",
		"web2/0/keep":             "-rw------- keep",
	}

	got := tree(t, images+"/exp/inject")
	for _, folder := range []string{"web1", "web1/0", "web1/1", "web1/2", "web1/2/conf", "web2", "web2/0"} {
		delete(got, folder)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("staged files mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]string{"exp/inject/web1"}, files.deleted); diff != "" {
		t.Errorf("deleted files mismatch (-want +got):\n%s", diff)
	}

	if got, want := tree(t, base)["startup/web1-hostname.sh"], "-rw-r----- hostname web1"; got != want {
		t.Errorf("source file after StageInjects(web1) = %q, want %q", got, want)
	}

	wantArgs := `"exp/inject/web1/0/web1-hostname.sh":"/etc/phenix/startup/1_hostname-start.sh" ` +
		`"exp/inject/web1/1/run.sh":"/usr/local/bin/" "exp/inject/web1/2/conf":"/etc"`
	if got := node.StagedInjects("exp"); got != wantArgs {
		t.Errorf("StagedInjects(exp) = %s, want %s", got, wantArgs)
	}
}

// StageInjects names each missing source with its VM, changes nothing for that VM, and stages the files of the others.
func TestStageInjectsMissingSource(t *testing.T) { //nolint:paralleltest // replaces package globals
	images, files := useFilesDir(t)
	base := t.TempDir()

	writeMode(t, base+"/a", "a", 0o600)
	writeMode(t, images+"/exp/inject/web1/0/a", "staged before", 0o600)

	err := StageInjects(t.Context(), injectSpec(base),
		injectNode("web1", "a.raw", &v1.Injection{SrcF: "a", DstF: "/a"}, &v1.Injection{SrcF: "gone", DstF: "/b"}),
		injectNode("web2", "a.raw", &v1.Injection{SrcF: "/gone/c", DstF: "/c"}),
		injectNode("web3", "a.raw", &v1.Injection{SrcF: "a", DstF: "/a"}),
	)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("StageInjects() error = %v, want one matching %v", err, fs.ErrNotExist)
	}

	want := []string{
		"VM web1: file to inject: stat " + base + "/gone: no such file or directory",
		"VM web2: file to inject: stat /gone/c: no such file or directory",
	}
	if diff := cmp.Diff(want, errorTexts(err)); diff != "" {
		t.Errorf("StageInjects() errors mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]string{"exp/inject/web3"}, files.deleted); diff != "" {
		t.Errorf("deleted files mismatch (-want +got):\n%s", diff)
	}

	staged := tree(t, images+"/exp/inject")
	for name, want := range map[string]string{"web1/0/a": "-rw------- staged before", "web2": "", "web3/0/a": "-rw------- a"} {
		if got := staged[name]; got != want {
			t.Errorf("staged %s after StageInjects() = %q, want %q", name, got, want)
		}
	}
}

// A folder with a link is refused for a VM that may run on another host than the head node, because minimega would copy
// the file that the link names, or fail.
func TestStageInjectsLinks(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := map[string]struct {
		schedule string
		hosts    mm.Hosts
		hostsErr error
		wantErr  error
	}{
		"scheduled on the head node":   {schedule: "head"},
		"scheduled on another host":    {schedule: "compute1", wantErr: errInjectLink},
		"cluster of the head node":     {hosts: mm.Hosts{{Name: "head", Headnode: true}}},
		"cluster of two hosts":         {hosts: mm.Hosts{{Name: "head", Headnode: true}, {Name: "compute1"}}, wantErr: errInjectLink},
		"hosts that phenix cannot get": {hostsErr: errors.New("no answer")},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			images, _ := useFilesDir(t)
			src := t.TempDir()

			writeMode(t, src+"/conf/app.conf", "conf", 0o600)

			if err := os.Symlink("/lib/app.service", src+"/conf/app.service"); err != nil {
				t.Fatalf("os.Symlink() error = %v", err)
			}

			spec := injectSpec(t.TempDir())
			spec.DeployModeF = string(common.DeployModeAll)
			spec.SchedulesF["web1"] = tc.schedule

			where := newPlacement(spec, checkEnv{
				isHeadnode: func(host string) (bool, error) { return host == "head", nil },
				hosts:      func(context.Context) (mm.Hosts, error) { return tc.hosts, tc.hostsErr },
			})

			node := injectNode("web1", "a.raw", &v1.Injection{SrcF: src + "/conf", DstF: "/etc"})

			err := stageInjects(t.Context(), spec, where, []ifaces.NodeSpec{node})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("stageInjects() error = %v, want %v", err, tc.wantErr)
			}

			want := "link to /lib/app.service"
			if tc.wantErr != nil {
				want = ""
			}

			if got := tree(t, images)["exp/inject/web1/0/conf/app.service"]; got != want {
				t.Errorf("staged link = %q, want %q", got, want)
			}
		})
	}
}

// A source folder that holds the folder it would be copied to, or is in it, is refused before anything is deleted.
func TestStageInjectsOverlap(t *testing.T) { //nolint:paralleltest // replaces package globals
	images, files := useFilesDir(t)
	writeMode(t, images+"/exp/inject/web1/0/conf/a", "a", 0o600)

	alias := t.TempDir() + "/alias"
	if err := os.Symlink(images, alias); err != nil {
		t.Fatalf("os.Symlink() error = %v", err)
	}

	for _, src := range []string{images, images + "/exp", alias, images + "/exp/inject/web1/0/conf"} {
		node := injectNode("web1", "a.raw", &v1.Injection{SrcF: src, DstF: "/etc"})

		if err := StageInjects(t.Context(), injectSpec(t.TempDir()), node); !errors.Is(err, errInjectOverlap) {
			t.Errorf("StageInjects(%s) error = %v, want one matching %v", src, err, errInjectOverlap)
		}
	}

	if len(files.deleted) != 0 {
		t.Errorf("StageInjects() of overlapping sources deleted %q, want nothing", files.deleted)
	}
}

// minimega injects at launch only into a firecracker VM with injections and a writable first drive that does not turn
// injection off.
func TestInjectsAtLaunch(t *testing.T) {
	t.Parallel()

	part := func(p int) *int { return &p }

	tests := map[string]struct {
		modify func(*v1.Node)
		want   bool
	}{
		"injections":         {modify: func(*v1.Node) {}, want: true},
		"partition 2":        {modify: func(n *v1.Node) { n.HardwareF.DrivesF[0].InjectPartitionF = part(2) }, want: true},
		"partition 0":        {modify: func(n *v1.Node) { n.HardwareF.DrivesF[0].InjectPartitionF = part(0) }},
		"read-only drive":    {modify: func(n *v1.Node) { n.HardwareF.DrivesF[0].ReadOnlyF = true }},
		"no drives":          {modify: func(n *v1.Node) { n.HardwareF.DrivesF = nil }},
		"no injections":      {modify: func(n *v1.Node) { n.InjectionsF = nil }},
		"kvm":                {modify: func(n *v1.Node) { n.GeneralF.VMTypeF = "kvm" }},
		"external, no parts": {modify: func(n *v1.Node) { *n = v1.Node{GeneralF: n.GeneralF, ExternalF: boolPtr(true)} }},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			node := injectNode("web1", "a.raw", &v1.Injection{SrcF: "/a", DstF: "/a"})
			tc.modify(node)

			if got := injectsAtLaunch(node); got != tc.want {
				t.Errorf("injectsAtLaunch() = %t, want %t", got, tc.want)
			}
		})
	}
}

// launchInjectNode is a stored firecracker node that boots from image and gets the file src, with the default apps off
// so that phenix adds no injections of its own.
func launchInjectNode(hostname, image, kernel, src string, general map[string]any) map[string]any {
	node := launchNode(hostname, image, map[string]any{
		"general":     map[string]any{"hostname": hostname, "vm_type": "firecracker", "snapshot": true},
		"annotations": map[string]any{"phenix/default-apps": false},
		"injections":  []any{map[string]any{"src": src, "dst": "/etc/motd"}},
	})

	node["hardware"].(map[string]any)["kernel"] = kernel //nolint:forcetypeassert // set by launchNode

	//nolint:forcetypeassert // set above
	maps.Copy(node["general"].(map[string]any), general)

	return node
}

// Start stages the injections of the firecracker VMs that it launches after it deletes those of an earlier start on the
// cluster, and before minimega reads the script that names them. A dry run stages nothing. A missing source fails the
// start, or is a warning with minimega errors as warnings, as a failed disk inject is.
func TestStartStagesInjections(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name         string
		opts         []StartOption
		missing      bool
		want         map[string]string // the staged files when minimega reads the script; nil when it reads none
		wantErr      string
		wantWarnings []string
	}{
		{
			name: "a start",
			want: map[string]string{"web1/0/motd": "-rw-r----- motd"},
		},
		{
			name: "a dry run",
			opts: []StartOption{StartWithDryRun(true)},
		},
		{
			name:    "a missing source",
			missing: true,
			wantErr: "staging files to inject: 1 error occurred:\n\t* VM web1: file to inject: " +
				"stat {base}/motd: no such file or directory\n\n",
		},
		{
			name:    "a missing source, with minimega errors as warnings",
			opts:    []StartOption{StartWithMMErrorsAsWarnings(true)},
			missing: true,
			want:    map[string]string{},
			wantWarnings: []string{
				"VM web1: file to inject: stat {base}/motd: no such file or directory",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storetest.Use(t)

			images, _ := useFilesDir(t)
			image, kernel := t.TempDir()+"/root.ext4", t.TempDir()+"/vmlinux"
			dct.WriteFile(t, image, []byte("raw"))
			dct.WriteFile(t, kernel, []byte("kernel"))

			base := storeLaunchExperiment(t, nil,
				launchInjectNode("web1", image, kernel, "motd", nil),
				launchInjectNode("noboot", image, kernel, "/gone", map[string]any{"do_not_boot": true}),
				launchInjectNode("nosnap", image, kernel, "/gone", map[string]any{"snapshot": false}),
			)

			if !tc.missing {
				writeMode(t, base+"/motd", "motd", 0o640)
			}

			writeMode(t, images+"/exp/inject/removed/0/motd", "of an earlier start", 0o600)

			original := mm.DefaultMM
			mm.DefaultMM = launchMM{} //nolint:reassign // install test double

			t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore default

			var staged map[string]string

			replies := defaultLaunchReplies()

			mmtest.Use(t, func(cmd mmtest.Command) []*minicli.Response {
				if strings.HasPrefix(cmd.Base, "read ") {
					staged = make(map[string]string)

					for name, content := range tree(t, images+"/exp/inject") {
						if !strings.HasPrefix(content, "d") {
							staged[name] = content
						}
					}
				}

				return replies[cmd.Base]
			})

			ctx := notes.Context(t.Context(), false)
			err := Start(ctx, append(tc.opts, StartWithName("exp"))...)

			if got, want := gotErr(err), strings.ReplaceAll(tc.wantErr, "{base}", base); got != want {
				t.Errorf("Start(exp) error = %q, want %q", got, want)
			}

			if diff := cmp.Diff(tc.want, staged); diff != "" {
				t.Errorf("staged files at the read of the script mismatch (-want +got):\n%s", diff)
			}

			got := notes.Warnings(ctx, true)
			warnings := make([]string, 0, len(got))

			for _, w := range got {
				warnings = append(warnings, strings.ReplaceAll(w.Error(), base, "{base}"))
			}

			if diff := cmp.Diff(tc.wantWarnings, warnings, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Start(exp) warnings mismatch (-want +got):\n%s", diff)
			}

			script, _ := os.ReadFile(base + "/mm_files/exp.mm")
			wantLine := `vm config firecracker-inject 1 "exp/inject/web1/0/motd":"/etc/motd"`

			if !strings.Contains(string(script), wantLine) {
				t.Errorf("minimega script lacks %q:\n%s", wantLine, script)
			}
		})
	}
}

// A start, a stop and a delete of an experiment with a firecracker VM delete its staged injections with its snapshots.
func TestDeleteSnapshotsDeletesStagedInjections(t *testing.T) { //nolint:paralleltest // replaces package globals
	useStartMM(t, &startMM{})

	exp := types.NewExperiment(store.ConfigMetadata{Name: "exp"})
	kvm := &v1.Node{GeneralF: &v1.General{HostnameF: "a", VMTypeF: "kvm"}}

	for _, tc := range []struct {
		name  string
		nodes []*v1.Node
		want  []string
	}{
		{name: "kvm only", nodes: []*v1.Node{kvm}, want: []string{"head_exp_a_snapshot"}},
		{
			name: "firecracker", nodes: []*v1.Node{kvm, injectNode("b", "b.raw")},
			want: []string{"head_exp_a_snapshot", "head_exp_b_snapshot", "exp/inject"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := useDeletedFiles(t)

			exp.Spec.SetTopology(&v1.TopologySpec{NodesF: tc.nodes})

			if err := deleteSnapshots(exp); err != nil {
				t.Fatalf("deleteSnapshots(exp) error = %v", err)
			}

			if diff := cmp.Diff(tc.want, files.files()); diff != "" {
				t.Errorf("deleteSnapshots(exp) deleted files mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
