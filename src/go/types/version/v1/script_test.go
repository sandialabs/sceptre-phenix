package v1

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/sandia-minimega/minimega/v2/pkg/minicli"
	"pgregory.net/rapid"

	"phenix/util/mm"
)

// scriptNode returns a node named web with each field that the minimega script writes.
func scriptNode() *Node {
	snapshot := true

	return &Node{
		GeneralF: &General{HostnameF: "web", VMTypeF: "kvm", SnapshotF: &snapshot},
		HardwareF: &Hardware{CPUF: "host,+vmx", DrivesF: []*Drive{
			{ImageF: "/phenix/images/web.qc2", IfaceF: "virtio", CacheModeF: "writeback"}, {ImageF: "$IMAGES/data.qc2"},
		}},
		NetworkF: &Network{InterfacesF: []*Interface{
			{NameF: "eth 0", BridgeF: "phenix", VLANF: "EXP-1", MACF: "00:11:22:33:44:55", DriverF: "e1000", QinQF: true},
			{NameF: "eth1"},
		}},
		InjectionsF: []*Injection{
			{SrcF: "startup/web.sh", DstF: "/etc/phenix/web.sh"},
			{SrcF: "/a dir/../it's #1.cmd", DstF: "ProgramData/a..b/..c/Start Menu/b.cmd"},
		},
		DeletionsF: []*Deletion{{PathF: "/old file"}, {PathF: "/a/..b/c.."}},
		AdvancedF: map[string]string{
			"qemu-append": `-device 'foo,bar="a b"' -serial	none`,
			"vga":         "virtio",
			"block":       "-smbios type=1\n",
		},
		CommandsF:  []string{`exec bash -c "a	b"; c`, "exec df -h\n"},
		OverridesF: map[string]string{`a "b"`: "c\nd"},
		LabelsF:    map[string]string{"notes": "a\nb"},
	}
}

func scriptSpec(node *Node) *ExperimentSpec {
	external := true

	return &ExperimentSpec{
		ExperimentNameF: "exp_1@site.a",
		BaseDirF:        "/phenix/experiments/my_exp@site,a",
		VLANsF:          &VLANSpec{AliasesF: map[string]int{"EXP-1": 101, "not in the script": 0, "": 0}},
		SchedulesF:      map[string]string{"web": "compute1", "db": ""},
		TopologyF: &TopologySpec{NodesF: []*Node{
			node,
			{
				ExternalF: &external,
				GeneralF:  &General{HostnameF: "a plc"},
				NetworkF:  &Network{InterfacesF: []*Interface{{NameF: "eth0", VLANF: "not in the script"}}},
			},
		}},
	}
}

// ValidateScript accepts the values minimega takes as written, and refuses each value that would leave its place in
// the script, with an error that names the node and the field.
func TestExperimentSpecValidateScript(t *testing.T) { //nolint:maintidx // one table
	t.Parallel()

	const node = "validating node web: "

	tests := []struct {
		name string
		edit func(*ExperimentSpec, *Node)
		want string // text of the error, "" for none
	}{
		{name: "values that work", edit: func(*ExperimentSpec, *Node) {}},
		{
			name: "a node with nothing set",
			edit: func(_ *ExperimentSpec, n *Node) { *n = Node{} },
		},
		{
			name: "hostname",
			edit: func(_ *ExperimentSpec, n *Node) { n.GeneralF.HostnameF = "web\nvm" },
			want: `validating node "web\nvm": hostname: `,
		},
		{
			name: "VM type",
			edit: func(_ *ExperimentSpec, n *Node) { n.GeneralF.VMTypeF = "kvm a" },
			want: node + "vm_type: ",
		},
		{
			name: "CPU",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.CPUF = "host\nvm" },
			want: node + "hardware cpu: ",
		},
		{
			name: "image",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[1].ImageF = "a.qc2 b.qc2" },
			want: node + "drive 2 image: ",
		},
		{
			name: "a quote in an image",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[0].ImageF = `a".qc2` },
			want: node + "drive 1 image: ",
		},
		{
			name: "a single quote in an image",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[0].ImageF = "a'.qc2" },
			want: node + "drive 1 image: ",
		},
		{
			name: "a backslash in an image",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[0].ImageF = `a\b.qc2` },
			want: node + "drive 1 image: ",
		},
		{
			name: "a comment in an image",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[0].ImageF = "a#b.qc2" },
			want: node + "drive 1 image: ",
		},
		{
			name: "a control character in an image",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[0].ImageF = "a\x01.qc2" },
			want: node + "drive 1 image: ",
		},
		{
			name: "a comma in an image that the VM boots from a snapshot of",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[0].ImageF = "a,b.qc2" },
		},
		{
			name: "a comma in an image that the VM writes to",
			edit: func(_ *ExperimentSpec, n *Node) {
				*n.GeneralF.SnapshotF = false
				n.HardwareF.DrivesF[0].ImageF = "a.qc2,ide"
			},
			want: node + "drive 1 image: ",
		},
		{
			name: "a comma in the image of a second drive",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[1].ImageF = "a.qc2,ide" },
			want: node + "drive 2 image: ",
		},
		{
			name: "a comma in a drive interface",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[1].IfaceF = "ide,unsafe" },
			want: node + "drive 2 interface: ",
		},
		{
			name: "a comma in a cache mode",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[0].CacheModeF = "none," },
			want: node + "drive 1 cache_mode: ",
		},
		{
			name: "a comma in a bridge",
			edit: func(_ *ExperimentSpec, n *Node) { n.NetworkF.InterfacesF[0].BridgeF = "br,1" },
			want: node + `interface "eth 0" bridge: `,
		},
		{
			name: "a comma in a VLAN",
			edit: func(_ *ExperimentSpec, n *Node) { n.NetworkF.InterfacesF[1].VLANF = "EXP-1,e1000" },
			want: node + `interface "eth1" vlan: `,
		},
		{
			name: "a comma in a MAC",
			edit: func(_ *ExperimentSpec, n *Node) { n.NetworkF.InterfacesF[0].MACF = "00:11:22:33:44:55,e1000" },
			want: node + `interface "eth 0" mac: `,
		},
		{
			name: "a comma in a driver",
			edit: func(_ *ExperimentSpec, n *Node) { n.NetworkF.InterfacesF[0].DriverF = "e1000,qinq" },
			want: node + `interface "eth 0" driver: `,
		},
		{
			name: "drive interface",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[0].IfaceF = "ide\n" },
			want: node + "drive 1 interface: ",
		},
		{
			name: "cache mode",
			edit: func(_ *ExperimentSpec, n *Node) { n.HardwareF.DrivesF[0].CacheModeF = `"none"` },
			want: node + "drive 1 cache_mode: ",
		},
		{
			name: "bridge",
			edit: func(_ *ExperimentSpec, n *Node) { n.NetworkF.InterfacesF[0].BridgeF = "br 1" },
			want: node + `interface "eth 0" bridge: `,
		},
		{
			name: "VLAN",
			edit: func(_ *ExperimentSpec, n *Node) { n.NetworkF.InterfacesF[1].VLANF = "EXP #1" },
			want: node + `interface "eth1" vlan: `,
		},
		{
			name: "MAC",
			edit: func(_ *ExperimentSpec, n *Node) { n.NetworkF.InterfacesF[0].MACF = "00:11\n" },
			want: node + `interface "eth 0" mac: `,
		},
		{
			name: "driver",
			edit: func(_ *ExperimentSpec, n *Node) { n.NetworkF.InterfacesF[0].DriverF = "e1000 a" },
			want: node + `interface "eth 0" driver: `,
		},
		{
			name: "a line break in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = "virtio\nvm" },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "an unmatched double quote in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `a"b` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "an unmatched single quote in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `-name it's` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "an open quote that holds the other kind in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `"it's` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "a quote after a backslash in single quotes in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `'a\'` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "a number sign in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `virtio # the display` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "a number sign in a word of an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `virtio#1` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "a number sign at the start of an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `#virtio` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "a number sign after quotes in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `"a b"#c` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "a backslash at the end of an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `a\` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "an unknown escape in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `C:\dir` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "an unknown escape in quotes in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `'a\x'` },
			want: node + `advanced setting "vga": `,
		},
		{
			name: "quotes in quotes of the other kind in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `"it's" 'say "hi'` },
		},
		{
			name: "white space in quotes in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `-name "a b"` },
		},
		{
			name: "a number sign in quotes in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `"a #1" 'b #2'` },
		},
		{
			name: "quotes and a number sign after a backslash in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `a\"b\'c\#d "e\"f"` },
		},
		{
			name: "a backslash after a backslash in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `a\\b` },
		},
		{
			name: "a tab escape in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `a\tb` },
		},
		{
			name: "several arguments in an advanced value",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga"] = `-serial none -parallel none` },
		},
		{
			name: "white space in an advanced name",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga std"] = "" },
			want: node + "advanced setting: ",
		},
		{
			name: "a quote in an advanced name",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF[`"vga`] = "" },
			want: node + "advanced setting: ",
		},
		{
			name: "a control character in an advanced name",
			edit: func(_ *ExperimentSpec, n *Node) { n.AdvancedF["vga\x01"] = "" },
			want: node + "advanced setting: ",
		},
		{
			name: "a line break in a command",
			edit: func(_ *ExperimentSpec, n *Node) { n.CommandsF[1] = "exec df\nvm" },
			want: node + "command 2: ",
		},
		{
			name: "a line break at the start of a command",
			edit: func(_ *ExperimentSpec, n *Node) { n.CommandsF[0] = "\nvm" },
			want: node + "command 1: ",
		},
		{
			name: "a control character in a command",
			edit: func(_ *ExperimentSpec, n *Node) { n.CommandsF[0] = "exec\rdf" },
			want: node + "command 1: ",
		},
		{
			name: "a quote in an injection source",
			edit: func(_ *ExperimentSpec, n *Node) { n.InjectionsF[1].SrcF = `/a" "/b` },
			want: node + "injection 2 src: ",
		},
		{
			name: "an empty injection source",
			edit: func(_ *ExperimentSpec, n *Node) { n.InjectionsF[1].SrcF = "" },
			want: node + "injection 2 src: ",
		},
		{
			name: "a null injection",
			edit: func(_ *ExperimentSpec, n *Node) { n.InjectionsF[0] = nil },
			want: node + "injection 1 src: ",
		},
		{
			name: "a quote in the base directory of a source to stage",
			edit: func(e *ExperimentSpec, n *Node) {
				e.BaseDirF = `/a"b`
				n.InjectionsF = []*Injection{{SrcF: "/a", DstF: "/b", PermissionsF: "0644"}}
			},
			want: node + "injection 1 base directory: ",
		},
		{
			name: "a colon in an injection source",
			edit: func(_ *ExperimentSpec, n *Node) { n.InjectionsF[1].SrcF = "/a:b" },
			want: node + "injection 2 src: ",
		},
		{
			name: "a colon in an injection destination",
			edit: func(_ *ExperimentSpec, n *Node) { n.InjectionsF[1].DstF = "C:/a.cmd" },
			want: node + "injection 2 dst: ",
		},
		{
			name: "a colon in the base directory of a relative source",
			edit: func(e *ExperimentSpec, _ *Node) { e.BaseDirF = "/a:b" },
			want: node + "injection 1 src: ",
		},
		{
			name: "a colon in the base directory of a source to stage",
			edit: func(e *ExperimentSpec, n *Node) {
				e.BaseDirF = "/a:b"
				n.InjectionsF = []*Injection{{SrcF: "/a", DstF: "/b", PermissionsF: "0644"}}
			},
			want: node + "injection 1 base directory: ",
		},
		{
			name: "a colon in a base directory that no injection uses",
			edit: func(e *ExperimentSpec, n *Node) {
				e.BaseDirF = "/a:b"
				n.InjectionsF = []*Injection{{SrcF: "/a", DstF: "/b"}}
			},
		},
		{
			name: "a line break in an injection destination",
			edit: func(_ *ExperimentSpec, n *Node) { n.InjectionsF[0].DstF = "/a\nb" },
			want: node + "injection 1 dst: ",
		},
		{
			name: "a folder above an injection destination",
			edit: func(_ *ExperimentSpec, n *Node) { n.InjectionsF[0].DstF = "/etc/../../b" },
			want: node + "injection 1 dst: ",
		},
		{
			name: "an injection destination that ends in the folder above",
			edit: func(_ *ExperimentSpec, n *Node) { n.InjectionsF[0].DstF = ".." },
			want: node + "injection 1 dst: ",
		},
		{
			name: "white space in the base directory",
			edit: func(e *ExperimentSpec, _ *Node) { e.BaseDirF = "/phenix/my exp" },
			want: "base directory: ",
		},
		{
			name: "a comment in the base directory",
			edit: func(e *ExperimentSpec, _ *Node) { e.BaseDirF = "/phenix/a#b" },
			want: "base directory: ",
		},
		{
			name: "a quote in the base directory of a relative source",
			edit: func(e *ExperimentSpec, _ *Node) { e.BaseDirF = `/a"b` },
			want: node + "injection 1 src: ",
		},
		{
			name: "a line break in a deletion",
			edit: func(_ *ExperimentSpec, n *Node) { n.DeletionsF[1].PathF = "/a\nb" },
			want: node + "deletion 2 path: ",
		},
		{
			name: "a comma in a deletion",
			edit: func(_ *ExperimentSpec, n *Node) { n.DeletionsF[1].PathF = "/var/log/a,etc" },
			want: node + "deletion 2 path: ",
		},
		{
			name: "an empty deletion",
			edit: func(_ *ExperimentSpec, n *Node) { n.DeletionsF[1].PathF = "" },
			want: node + "deletion 2 path: ",
		},
		{
			name: "a folder above a deletion",
			edit: func(_ *ExperimentSpec, n *Node) { n.DeletionsF[1].PathF = "/etc/../../b" },
			want: node + "deletion 2 path: ",
		},
		{
			name: "a deletion of the image root",
			edit: func(_ *ExperimentSpec, n *Node) { n.DeletionsF[1].PathF = "/" },
			want: node + "deletion 2 path: ",
		},
		{
			name: "a deletion of the image root as two slashes",
			edit: func(_ *ExperimentSpec, n *Node) { n.DeletionsF[1].PathF = "//" },
			want: node + "deletion 2 path: ",
		},
		{
			name: "a deletion of the image root as a dot",
			edit: func(_ *ExperimentSpec, n *Node) { n.DeletionsF[1].PathF = "." },
			want: node + "deletion 2 path: ",
		},
		{
			name: "a deletion of the image root as a slash and a dot",
			edit: func(_ *ExperimentSpec, n *Node) { n.DeletionsF[1].PathF = "/." },
			want: node + "deletion 2 path: ",
		},
		{
			name: "a null deletion",
			edit: func(_ *ExperimentSpec, n *Node) { n.DeletionsF[0] = nil },
			want: node + "deletion 1 path: ",
		},
		{
			name: "VLAN alias with an ID",
			edit: func(e *ExperimentSpec, _ *Node) { e.VLANsF.AliasesF["EXP 2"] = 102 },
			want: `VLAN alias: `,
		},
		{
			name: "experiment name",
			edit: func(e *ExperimentSpec, _ *Node) { e.ExperimentNameF = "exp\n" },
			want: "experiment name: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			node := scriptNode()
			spec := scriptSpec(node)
			tt.edit(spec, node)

			err := spec.ValidateScript()
			if tt.want == "" {
				if err != nil {
					t.Errorf("ValidateScript() error = %v, want nil", err)
				}

				return
			}

			if !errors.Is(err, mm.ErrUnsafeArg) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ValidateScript() error = %v, want an ErrUnsafeArg that names %q", err, tt.want)
			}

			if err := spec.Init(); !errors.Is(err, mm.ErrUnsafeArg) {
				t.Errorf("Init() error = %v, want an ErrUnsafeArg", err)
			}
		})
	}
}

// ValidateScript refuses an advanced value exactly when the parser of minimega refuses the line or drops a comment.
func TestValidateScriptAdvancedMatchesMinimega(t *testing.T) {
	minicli.Reset()
	t.Cleanup(minicli.Reset)
	minicli.MustRegister(&minicli.Handler{Patterns: []string{"vm config qemu-append [value]..."}})

	const end = "end-of-line"

	// a lone backslash escapes the start of the next part, or ends the value
	parts := rapid.SliceOf(rapid.OneOf(
		rapid.SampledFrom([]string{`"`, `'`, "#", " ", "a", `\`}),
		rapid.SampledFrom([]string{`\\`, `\"`, `\'`, `\#`, `\r`, `\n`, `\t`}),
		rapid.StringOfN(rapid.RuneFrom(nil, unicode.L, unicode.N, unicode.P, unicode.S), 1, 1, -1),
	))

	rapid.Check(t, func(t *rapid.T) {
		value := strings.Join(parts.Draw(t, "parts"), "")

		node := scriptNode()
		node.AdvancedF = map[string]string{"qemu-append": value}
		err := scriptSpec(node).ValidateScript()

		cmd, compileErr := minicli.Compile("vm config qemu-append " + value + " " + end)
		read := compileErr == nil && slices.Contains(cmd.ListArgs["value"], end)

		if (err == nil) != read {
			t.Errorf("ValidateScript() error = %v for %q, want accepted %t (minimega error %v)", err, value, read, compileErr)
		}
	})
}

// ValidateScript does not check the injections and deletions that the minimega script leaves out, because phenix does
// not boot the VM or does not inject files into its disk.
func TestValidateScriptOfUnusedDiskPaths(t *testing.T) {
	t.Parallel()

	yes, no, noPartition := true, false, 0

	tests := []struct {
		name    string
		edit    func(*Node)
		wantErr error
	}{
		{name: "injected", edit: func(*Node) {}, wantErr: mm.ErrUnsafeArg},
		{name: "do not boot", edit: func(n *Node) { n.GeneralF.DoNotBootF = &yes }},
		{name: "no snapshot", edit: func(n *Node) { n.GeneralF.SnapshotF = &no }},
		{name: "no inject partition", edit: func(n *Node) { n.HardwareF.DrivesF[0].InjectPartitionF = &noPartition }},
	}

	bad := map[string]func(*Node){
		"an empty source":       func(n *Node) { n.InjectionsF[0].SrcF = "" },
		"a dollar sign":         func(n *Node) { n.InjectionsF[0].DstF = "/a$b" },
		"a quote in a deletion": func(n *Node) { n.DeletionsF[0].PathF = `/a"b` },
	}

	for _, tt := range tests {
		for name, spoil := range bad {
			t.Run(tt.name+", "+name, func(t *testing.T) {
				t.Parallel()

				node := scriptNode()
				tt.edit(node)
				spoil(node)

				if err := scriptSpec(node).ValidateScript(); !errors.Is(err, tt.wantErr) {
					t.Errorf("ValidateScript() error = %v, want %v", err, tt.wantErr)
				}
			})
		}
	}
}
