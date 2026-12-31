package v1

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/activeshadow/structs"
	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"phenix/util/mm"
	"phenix/util/plog"
)

func boolPtr(b bool) *bool { return &b }

func TestNodeExternal(t *testing.T) {
	tests := []struct {
		name string
		node Node
		want bool
	}{
		{name: "unset external is internal", node: Node{}, want: false},
		{name: "external true is external", node: Node{ExternalF: boolPtr(true)}, want: true},
		{name: "external false is internal", node: Node{ExternalF: boolPtr(false)}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.node.External(); got != tt.want {
				t.Errorf("Node.External() = %t, want %t", got, tt.want)
			}
		})
	}
}

func nodeWithGateways(external *bool, gateways ...string) Node {
	ifaces := make([]*Interface, len(gateways))
	for i, gw := range gateways {
		ifaces[i] = &Interface{
			NameF:    "eth" + string(rune('0'+i)),
			GatewayF: gw,
		}
	}

	return Node{
		GeneralF:  &General{HostnameF: "test-node"},
		ExternalF: external,
		NetworkF:  &Network{InterfacesF: ifaces},
	}
}

func nodeWithIfaces(ifaces ...*Interface) Node {
	return Node{
		GeneralF: &General{HostnameF: "test-node"},
		NetworkF: &Network{InterfacesF: ifaces},
	}
}

func TestNodeValidate(t *testing.T) {
	tests := []struct {
		name    string
		node    Node
		wantErr bool
		// substr, when set, must appear in the returned error message.
		substr string
	}{
		{
			name: "internal node, single gateway",
			node: nodeWithGateways(nil, "10.0.0.1", ""),
		},
		{
			name: "internal node, no gateways",
			node: nodeWithGateways(nil, "", ""),
		},
		{
			name: "internal node, nil network",
			node: Node{GeneralF: &General{HostnameF: "test-node"}},
		},
		{
			name:    "internal node, two gateways",
			node:    nodeWithGateways(nil, "10.0.0.1", "10.0.1.1"),
			wantErr: true,
			substr:  "more than one gateway",
		},
		{
			name:    "internal node, same gateway on two interfaces",
			node:    nodeWithGateways(nil, "10.0.0.1", "10.0.0.1"),
			wantErr: true,
			substr:  "more than one gateway",
		},
		{
			name: "external node with two gateways is exempt",
			node: nodeWithGateways(boolPtr(true), "10.0.0.1", "10.0.1.1"),
		},
		{
			name: "external key explicitly false is internal",
			node: nodeWithGateways(boolPtr(false), "10.0.0.1"),
		},
		{
			name: "internal node, duplicate interface names",
			node: nodeWithIfaces(
				&Interface{NameF: "eth0"},
				&Interface{NameF: "eth0"},
			),
			wantErr: true,
			substr:  "defined more than once",
		},
		{
			name: "internal node, gateway on dhcp interface",
			node: nodeWithIfaces(
				&Interface{NameF: "eth0", ProtoF: "dhcp", GatewayF: "10.0.0.1"},
			),
			wantErr: true,
			substr:  "the gateway is ignored",
		},
		{
			name: "internal node, gateway on manual interface",
			node: nodeWithIfaces(
				&Interface{NameF: "eth0", ProtoF: "manual", GatewayF: "10.0.0.1"},
			),
			wantErr: true,
			substr:  "the gateway is ignored",
		},
		{
			name: "internal node, delay timer that parses",
			node: Node{GeneralF: &General{HostnameF: "test-node"}, DelayF: &Delay{TimerF: "1h30m"}},
		},
		{
			name:    "internal node, delay timer without a unit",
			node:    Node{GeneralF: &General{HostnameF: "test-node"}, DelayF: &Delay{TimerF: "5"}},
			wantErr: true,
			substr:  "is not a duration",
		},
		{
			name:    "internal node, delay timer too long for a duration",
			node:    Node{GeneralF: &General{HostnameF: "test-node"}, DelayF: &Delay{TimerF: "9999999999h"}},
			wantErr: true,
			substr:  "is not a duration",
		},
		{
			name: "internal node, gateway on static interface is allowed",
			node: nodeWithIfaces(
				&Interface{
					NameF: "eth0", ProtoF: "static",
					AddressF: "10.0.0.2", MaskF: 24, GatewayF: "10.0.0.1",
				},
			),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.node.validate()

			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got nil")
				}

				if tt.substr != "" && !strings.Contains(err.Error(), tt.substr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tt.substr)
				}

				return
			}

			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
		})
	}
}

func TestNodeDiskInjects(t *testing.T) {
	injections := []*Injection{{SrcF: "/a", DstF: "/a"}, {SrcF: "/b", DstF: "/b"}}
	deletions := []*Deletion{{PathF: "/c"}}

	tests := []struct {
		name       string
		osType     string
		injections []*Injection
		deletions  []*Deletion
		want       []string
	}{
		{name: "none", osType: "windows"},
		{
			name:       "windows injections only",
			osType:     "windows",
			injections: injections,
			want: []string{
				`disk inject img:1 options "-t lowntfs-3g -o ignore_case" files "/a":"/a"`,
				`disk inject img:1 options "-t lowntfs-3g -o ignore_case" files "/b":"/b"`,
			},
		},
		{
			name:      "linux deletions only",
			osType:    "linux",
			deletions: deletions,
			want:      []string{`disk inject img:1 delete files "/c"`},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			n := Node{
				HardwareF:   &Hardware{OSTypeF: test.osType},
				InjectionsF: test.injections,
				DeletionsF:  test.deletions,
			}

			got := n.DiskInjects("img", 1, "/base")
			if !slices.Equal(got, test.want) {
				t.Errorf("DiskInjects() = %q, want %q", got, test.want)
			}
		})
	}
}

// genNodeInterface draws an interface, or none, from few names, protocols and gateways, so
// repeated names and gateways on dhcp or manual interfaces are common.
func genNodeInterface() *rapid.Generator[*Interface] {
	return rapid.Custom(func(t *rapid.T) *Interface {
		if rapid.IntRange(0, 7).Draw(t, "nil") == 0 {
			return nil
		}

		return &Interface{
			NameF:    rapid.SampledFrom([]string{"", "eth0", "eth1"}).Draw(t, "name"),
			ProtoF:   rapid.SampledFrom([]string{"static", "DHCP", "Manual", ""}).Draw(t, "proto"),
			GatewayF: rapid.SampledFrom([]string{"10.0.0.1", "", "10.0.1.1"}).Draw(t, "gateway"),
		}
	})
}

// nodeIfaceSummary writes each interface as name/proto/gateway.
func nodeIfaceSummary(ifaces []*Interface) []string {
	summary := make([]string, len(ifaces))

	for i, iface := range ifaces {
		summary[i] = "nil"
		if iface != nil {
			summary[i] = iface.NameF + "/" + iface.ProtoF + "/" + iface.GatewayF
		}
	}

	return summary
}

// An internal node is valid exactly when its named interfaces have distinct names, no dhcp
// or manual interface sets a gateway, and at most one interface does; an external one always is.
func TestNodeValidateProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		ifaces := rapid.SliceOfN(genNodeInterface(), rapid.IntRange(0, 2).Draw(t, "min"), 4).Draw(t, "ifaces")
		var external *bool
		if rapid.IntRange(0, 7).Draw(t, "external") == 0 {
			external = boolPtr(true)
		}

		var (
			names    = make(map[string]bool)
			gateways int
			valid    = true
		)

		for _, iface := range ifaces {
			if iface == nil {
				continue
			}

			if iface.NameF != "" {
				valid = valid && !names[iface.NameF]
				names[iface.NameF] = true
			}

			if iface.GatewayF != "" {
				gateways++
				valid = valid && !strings.EqualFold(iface.ProtoF, "dhcp") && !strings.EqualFold(iface.ProtoF, "manual")
			}
		}

		valid = external != nil || valid && gateways <= 1

		node := nodeWithIfaces(ifaces...)
		node.ExternalF = external

		if err := node.validate(); (err == nil) != valid {
			t.Fatalf("Node{interfaces %v, external %v}.validate() = %v, want valid %t",
				nodeIfaceSummary(ifaces), external != nil, err, valid)
		}
	})
}

// hardwareNode returns a node of the OS type with the machine, vga and advanced settings.
func hardwareNode(osType, machine, vga string, advanced map[string]string) Node {
	return Node{
		GeneralF:  &General{HostnameF: "test-node"},
		HardwareF: &Hardware{OSTypeF: osType, MachineF: machine, VGAF: vga},
		AdvancedF: advanced,
	}
}

func TestNodeEffectiveVGA(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		node Node
		want string
	}{
		"linux default":      {hardwareNode("linux", "", "", nil), ""},
		"windows default":    {hardwareNode("windows", "", "", nil), ""},
		"no os type":         {hardwareNode("", "", "", nil), ""},
		"no hardware":        {Node{GeneralF: &General{HostnameF: "test-node"}}, ""},
		"field on linux":     {hardwareNode("linux", "", "virtio", nil), "virtio"},
		"field on windows":   {hardwareNode("windows", "", "std", nil), "std"},
		"field and same vga": {hardwareNode("linux", "", "virtio", map[string]string{"vga": "virtio"}), "virtio"},
		"advanced vga":       {hardwareNode("linux", "", "", map[string]string{"vga": "cirrus"}), ""},
		"qemu-append -vga":   {hardwareNode("linux", "", "", map[string]string{"qemu-append": "-nographic -vga std"}), ""},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := tc.node.EffectiveVGA(); got != tc.want {
				t.Errorf("EffectiveVGA() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNodeValidateHardwareAdvanced(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		node Node
		want error
	}{
		"no settings":           {hardwareNode("linux", "", "", nil), nil},
		"vga only":              {hardwareNode("linux", "", "virtio", nil), nil},
		"advanced vga only":     {hardwareNode("linux", "", "", map[string]string{"vga": "cirrus"}), nil},
		"same vga":              {hardwareNode("linux", "", "virtio", map[string]string{"vga": "virtio"}), nil},
		"different vga":         {hardwareNode("linux", "", "virtio", map[string]string{"vga": "cirrus"}), ErrHardwareConflict},
		"same qemu-append vga":  {hardwareNode("linux", "", "std", map[string]string{"qemu-append": "-vga std"}), nil},
		"other qemu-append vga": {hardwareNode("linux", "", "std", map[string]string{"qemu-append": "-vga qxl"}), ErrHardwareConflict},
		"last qemu-append vga":  {hardwareNode("linux", "", "std", map[string]string{"qemu-append": "-vga qxl -vga std"}), nil},
		"qemu-append no -vga":   {hardwareNode("linux", "", "std", map[string]string{"qemu-append": "-nographic"}), nil},
		"vga and other append": {
			hardwareNode("linux", "", "std", map[string]string{"vga": "std", "qemu-append": "-vga qxl"}),
			ErrHardwareConflict,
		},
		"double-quoted -vga":   {hardwareNode("linux", "", "std", map[string]string{"qemu-append": `-vga "std"`}), nil},
		"single-quoted -vga":   {hardwareNode("linux", "", "std", map[string]string{"qemu-append": "-vga 'std'"}), nil},
		"other quoted -vga":    {hardwareNode("linux", "", "std", map[string]string{"qemu-append": `-vga "qxl"`}), ErrHardwareConflict},
		"-vga without a model": {hardwareNode("linux", "", "std", map[string]string{"qemu-append": "-vga"}), ErrHardwareConflict},
		"quoted -vga option": {
			hardwareNode("linux", "", "virtio", map[string]string{"qemu-append": `"-vga" std`}),
			ErrHardwareConflict,
		},
		"-vga in a quoted arg": {
			hardwareNode("linux", "", "virtio", map[string]string{"qemu-append": `-name "guest -vga std"`}),
			nil,
		},
		"-vga after a comment": {
			hardwareNode("linux", "", "virtio", map[string]string{"qemu-append": "-nographic # -vga std"}),
			nil,
		},
		"unterminated quote": {
			hardwareNode("linux", "", "virtio", map[string]string{"qemu-append": `-vga "virtio`}),
			mm.ErrArgSyntax,
		},
		"escaped # is not a comment": {
			hardwareNode("linux", "", "virtio", map[string]string{"qemu-append": `-nographic \# -vga std`}),
			ErrHardwareConflict,
		},
		"machine only":              {hardwareNode("linux", "q35", "", nil), nil},
		"same machine":              {hardwareNode("linux", "q35", "", map[string]string{"machine": "q35"}), nil},
		"different machine":         {hardwareNode("linux", "q35", "", map[string]string{"machine": "pc"}), ErrHardwareConflict},
		"advanced machine only":     {hardwareNode("linux", "", "", map[string]string{"machine": "pc"}), nil},
		"machine with $":            {hardwareNode("linux", "${MACHINE}", "", nil), mm.ErrUnsafeArg},
		"machine with a line break": {hardwareNode("linux", "q35\nshell id", "", nil), mm.ErrUnsafeArg},
		"vga with a line break":     {hardwareNode("linux", "", "std\nshell id", nil), mm.ErrUnsafeArg},
		"vga with $":                {hardwareNode("linux", "", "$HOME", nil), mm.ErrUnsafeArg},
		"vga with a URL":            {hardwareNode("linux", "", "http://host/x", nil), mm.ErrUnsafeArg},
		"two-dash vga": {
			hardwareNode("linux", "", "virtio", map[string]string{"qemu-append": "--vga std"}),
			ErrHardwareConflict,
		},
		"different -machine": {
			hardwareNode("linux", "pc-q35-8.2", "", map[string]string{"qemu-append": "-machine pc"}),
			ErrHardwareConflict,
		},
		"different --machine type=": {
			hardwareNode("linux", "pc-q35-8.2", "", map[string]string{"qemu-append": "--machine accel=kvm,type=pc"}),
			ErrHardwareConflict,
		},
		"different -M": {
			hardwareNode("linux", "pc-q35-8.2", "", map[string]string{"qemu-append": "-nographic -M pc,usb=off"}),
			ErrHardwareConflict,
		},
		"different --M": {
			hardwareNode("linux", "pc-q35-8.2", "", map[string]string{"qemu-append": "--M pc"}),
			ErrHardwareConflict,
		},
		"same -machine with properties": {
			hardwareNode("linux", "pc-q35-8.2", "", map[string]string{"qemu-append": "-machine pc-q35-8.2,accel=kvm"}),
			nil,
		},
		"same -machine type=": {
			hardwareNode("linux", "q35", "", map[string]string{"qemu-append": "-machine usb=off,type=q35"}),
			nil,
		},
		"-machine with properties only": {
			hardwareNode("linux", "q35", "", map[string]string{"qemu-append": "-machine usb=off -M accel=kvm"}),
			nil,
		},
		"-machine word that is not a type": {
			hardwareNode("linux", "q35", "", map[string]string{"qemu-append": "-machine usb=off,pc"}),
			nil,
		},
		"last -machine same": {
			hardwareNode("linux", "q35", "", map[string]string{"qemu-append": "-machine pc -M q35 -machine usb=off"}),
			nil,
		},
		"last -machine different": {
			hardwareNode("linux", "q35", "", map[string]string{"qemu-append": "-machine q35 -M pc -machine usb=off"}),
			ErrHardwareConflict,
		},
		"last type in one -machine": {
			hardwareNode("linux", "q35", "", map[string]string{"qemu-append": "-machine q35,type=pc"}),
			ErrHardwareConflict,
		},
		"-machine without a value": {
			hardwareNode("linux", "q35", "", map[string]string{"qemu-append": "-nographic -machine"}),
			nil,
		},
		"machine and other append": {
			hardwareNode("linux", "q35", "", map[string]string{"machine": "q35", "qemu-append": "-machine pc"}),
			ErrHardwareConflict,
		},
		"-machine without a hardware machine": {
			hardwareNode("linux", "", "std", map[string]string{"machine": "q35", "qemu-append": "-machine pc"}),
			nil,
		},
		"machine and an unterminated quote": {
			hardwareNode("linux", "q35", "", map[string]string{"qemu-append": `-name "guest`}),
			mm.ErrArgSyntax,
		},
		"unterminated quote without machine or vga": {
			hardwareNode("linux", "", "", map[string]string{"qemu-append": `-name "guest`}),
			nil,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if err := tc.node.validate(); !errors.Is(err, tc.want) {
				t.Errorf("validate() = %v, want %v", err, tc.want)
			}
		})
	}
}

// A node that sets neither machine nor vga is stored as before: the experiment store maps the spec with structs, and
// the map has no machine or vga key.
func TestHardwareStoredWithoutUnsetFields(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		hardware *Hardware
		want     []string
	}{
		"unset": {&Hardware{OSTypeF: "linux"}, nil},
		"set":   {&Hardware{OSTypeF: "linux", MachineF: "q35", VGAF: "virtio"}, []string{"machine", "vga"}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stored := structs.MapDefaultCase(tc.hardware, structs.CASESNAKE)

			var got []string

			for _, key := range []string{"machine", "vga"} {
				if _, ok := stored[key]; ok {
					got = append(got, key)
				}
			}

			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("stored hardware keys mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// firecrackerTestNode returns a valid firecracker node web1 with one drive and
// nics interfaces. change edits it.
func firecrackerTestNode(nics int, change func(*Node)) Node {
	ifaces := make([]*Interface, nics)
	for i := range ifaces {
		ifaces[i] = &Interface{NameF: fmt.Sprintf("eth%d", i), VLANF: "EXP"}
	}

	n := Node{
		GeneralF: &General{HostnameF: "web1", VMTypeF: "firecracker"},
		HardwareF: &Hardware{
			OSTypeF: "linux", KernelF: "vmlinux", DrivesF: []*Drive{{ImageF: "debian.qc2"}},
		},
		NetworkF: &Network{InterfacesF: ifaces},
	}

	if change != nil {
		change(&n)
	}

	return n
}

// kvmVMType is the VM type of a node that is not a firecracker node.
const kvmVMType = "kvm"

func TestNodeValidateFirecracker(t *testing.T) {
	tests := []struct {
		name string
		node Node
		// substr is part of the error, or "" when the node is valid.
		substr string
	}{
		{name: "valid", node: firecrackerTestNode(1, nil)},
		{
			name: "unset os_type, vcpus and snapshot use the defaults",
			node: firecrackerTestNode(1, func(n *Node) { n.HardwareF.OSTypeF = "" }),
		},
		{
			name:   "windows",
			node:   firecrackerTestNode(1, func(n *Node) { n.HardwareF.OSTypeF = "windows" }),
			substr: "run only linux",
		},
		{
			name:   "no kernel",
			node:   firecrackerTestNode(1, func(n *Node) { n.HardwareF.KernelF = " " }),
			substr: "hardware.kernel is not set",
		},
		{
			name:   "kernel path that ends the minimega command",
			node:   firecrackerTestNode(1, func(n *Node) { n.HardwareF.KernelF = "vmlinux\nvm kill all" }),
			substr: "hardware.kernel: ",
		},
		{
			name:   "initrd path with a space",
			node:   firecrackerTestNode(1, func(n *Node) { n.HardwareF.InitrdF = "initrd.img vmlinux" }),
			substr: "hardware.initrd: ",
		},
		{name: "32 vcpus", node: firecrackerTestNode(1, func(n *Node) { n.HardwareF.VCPUF = 32 })},
		{
			name:   "33 vcpus",
			node:   firecrackerTestNode(1, func(n *Node) { n.HardwareF.VCPUF = 33 }),
			substr: "have 1 to 32 vCPUs",
		},
		{
			name:   "negative vcpus",
			node:   firecrackerTestNode(1, func(n *Node) { n.HardwareF.VCPUF = -1 }),
			substr: "have 1 to 32 vCPUs",
		},
		{
			name: "qcow2 without snapshot",
			node: firecrackerTestNode(1, func(n *Node) {
				n.GeneralF.SnapshotF = boolPtr(false)
				n.HardwareF.DrivesF[0].ImageF = "debian.QCOW2"
			}),
			substr: "need a raw image",
		},
		{
			name: "raw without snapshot",
			node: firecrackerTestNode(1, func(n *Node) {
				n.GeneralF.SnapshotF = boolPtr(false)
				n.HardwareF.DrivesF[0].ImageF = "debian.raw"
			}),
		},
		{
			name:   "serial interface",
			node:   firecrackerTestNode(1, func(n *Node) { n.NetworkF.InterfacesF[0].TypeF = "serial" }),
			substr: "is a serial interface",
		},
		{
			name:   "qinq interface",
			node:   firecrackerTestNode(1, func(n *Node) { n.NetworkF.InterfacesF[0].QinQF = true }),
			substr: "not supported for firecracker nodes yet",
		},
		{name: "17 devices", node: firecrackerTestNode(14, nil)},
		{
			name: "19 devices",
			node: firecrackerTestNode(15, func(n *Node) {
				n.HardwareF.DrivesF = append(n.HardwareF.DrivesF, &Drive{ImageF: "data.raw"})
			}),
			substr: "node web1 needs 19 Firecracker devices (2 disks, 15 NICs, vsock, entropy); " +
				"the limit is 17 without firecracker-pci",
		},
		{
			name: "no entropy device",
			node: firecrackerTestNode(15, func(n *Node) {
				n.AdvancedF = map[string]string{"firecracker-entropy": "false"}
			}),
		},
		{
			name: "31 devices with pci",
			node: firecrackerTestNode(28, func(n *Node) {
				n.AdvancedF = map[string]string{"firecracker-pci": "true"}
			}),
		},
		{
			name: "32 devices with pci",
			node: firecrackerTestNode(29, func(n *Node) {
				n.AdvancedF = map[string]string{"firecracker-pci": "true"}
			}),
			substr: "the limit is 31 with firecracker-pci",
		},
		{
			name: "overrides and a drive interface only warn",
			node: firecrackerTestNode(1, func(n *Node) {
				n.OverridesF = map[string]string{"a": "b"}
				n.HardwareF.DrivesF[0].IfaceF = "ide"
			}),
		},
		{
			name: "kvm node is not checked",
			node: firecrackerTestNode(1, func(n *Node) {
				n.GeneralF.VMTypeF = kvmVMType
				n.HardwareF.OSTypeF = "windows"
				n.HardwareF.KernelF = ""
			}),
		},
		{
			name: "read-only qcow2 without snapshot",
			node: firecrackerTestNode(1, func(n *Node) {
				n.GeneralF.SnapshotF = boolPtr(false)
				n.HardwareF.DrivesF[0].ReadOnlyF = true
			}),
		},
		{
			name: "scratch drive",
			node: firecrackerTestNode(1, func(n *Node) { n.HardwareF.ScratchF = "64M" }),
		},
		{
			name:   "scratch size with an unknown suffix",
			node:   firecrackerTestNode(1, func(n *Node) { n.HardwareF.ScratchF = "12x" }),
			substr: `hardware.scratch: invalid size "12x"`,
		},
		{
			name:   "scratch size that is not a multiple of 512",
			node:   firecrackerTestNode(1, func(n *Node) { n.HardwareF.ScratchF = "1000" }),
			substr: "multiple of 512 bytes",
		},
		{name: "17 devices with scratch", node: firecrackerTestNode(13, func(n *Node) { n.HardwareF.ScratchF = "1G" })},
		{
			name:   "18 devices with scratch",
			node:   firecrackerTestNode(14, func(n *Node) { n.HardwareF.ScratchF = "1G" }),
			substr: "needs 18 Firecracker devices (1 disk, scratch, 14 NICs, vsock, entropy)",
		},
		{
			name: "injections into a read-only first drive",
			node: firecrackerTestNode(1, func(n *Node) {
				n.HardwareF.DrivesF[0].ReadOnlyF = true
				n.InjectionsF = []*Injection{{SrcF: "a.sh", DstF: "/etc/a.sh"}}
			}),
			substr: "injections need a writable first drive",
		},
		{
			name: "deletions from a read-only first drive",
			node: firecrackerTestNode(1, func(n *Node) {
				n.HardwareF.DrivesF[0].ReadOnlyF = true
				n.DeletionsF = []*Deletion{{PathF: "/etc/old"}}
			}),
			substr: "injections need a writable first drive",
		},
		{
			name: "injections with a read-only first drive and inject partition 0",
			node: firecrackerTestNode(1, func(n *Node) {
				part := 0
				n.HardwareF.DrivesF[0].ReadOnlyF = true
				n.HardwareF.DrivesF[0].InjectPartitionF = &part
				n.InjectionsF = []*Injection{{SrcF: "a.sh", DstF: "/etc/a.sh"}}
			}),
		},
		{
			name: "injections with a read-only second drive",
			node: firecrackerTestNode(1, func(n *Node) {
				n.HardwareF.DrivesF = append(n.HardwareF.DrivesF, &Drive{ImageF: "tools.img", ReadOnlyF: true})
				n.InjectionsF = []*Injection{{SrcF: "a.sh", DstF: "/etc/a.sh"}}
			}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.node.validate()

			if tt.substr == "" {
				if err != nil {
					t.Fatalf("validate() = %v, want nil", err)
				}

				return
			}

			if !errors.Is(err, ErrFirecrackerNode) {
				t.Fatalf("validate() = %v, want an error wrapping ErrFirecrackerNode", err)
			}

			if !strings.Contains(err.Error(), tt.substr) {
				t.Errorf("validate() = %q, want it to contain %q", err.Error(), tt.substr)
			}
		})
	}
}

// TestNodeFirecrackerCorpus checks that validation refuses the nodes of the
// corpus that the capacity preflight check has an issue about, with the reason
// that the message of the issue ends with. When the message ends with none, the
// error names the field of the issue. An issue with a code is only a warning.
func TestNodeFirecrackerCorpus(t *testing.T) {
	data, err := os.ReadFile("../../builder/testdata/firecracker-corpus.json")
	if err != nil {
		t.Fatalf("reading corpus: %v", err)
	}

	var corpus struct {
		Spec  json.RawMessage `json:"spec"`
		Cases []struct {
			Name       string            `json:"name"`
			General    map[string]any    `json:"general"`
			Hardware   map[string]any    `json:"hardware"`
			Advanced   map[string]string `json:"advanced"`
			Injections []*Injection      `json:"injections"`
			Deletions  []*Deletion       `json:"deletions"`
			Pad        int               `json:"pad"`
			Tail       string            `json:"tail"`
			Issues     []struct {
				Code    string `json:"code"`
				Field   string `json:"field"`
				Message string `json:"message"`
			} `json:"issues"`
		} `json:"cases"`
	}

	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatalf("decoding corpus: %v", err)
	}

	for _, tt := range corpus.Cases {
		t.Run(tt.Name, func(t *testing.T) {
			sections, err := json.Marshal(struct {
				General  map[string]any `json:"general,omitempty"`
				Hardware map[string]any `json:"hardware,omitempty"`
			}{General: tt.General, Hardware: tt.Hardware})
			if err != nil {
				t.Fatalf("encoding general and hardware: %v", err)
			}

			var node Node

			if err := errors.Join(json.Unmarshal(corpus.Spec, &node), json.Unmarshal(sections, &node)); err != nil {
				t.Fatalf("decoding node: %v", err)
			}

			node.AdvancedF, node.InjectionsF, node.DeletionsF = tt.Advanced, tt.Injections, tt.Deletions
			node.HardwareF.KernelArgsF += strings.Repeat("a", tt.Pad) + tt.Tail

			err = node.validate()

			if len(tt.Issues) == 0 || tt.Issues[0].Code != "" {
				if err != nil {
					t.Errorf("validate() = %v, want nil", err)
				}

				return
			}

			if !errors.Is(err, ErrFirecrackerNode) {
				t.Fatalf("validate() = %v, want an error wrapping ErrFirecrackerNode", err)
			}

			_, reason, _ := strings.Cut(tt.Issues[0].Message, " is a firecracker VM")
			_, reason, _ = strings.Cut(reason, ": ")

			if reason == "" {
				if name := tt.Issues[0].Field[strings.LastIndex(tt.Issues[0].Field, ".")+1:]; !strings.Contains(err.Error(), name) {
					t.Errorf("validate() = %q, want it to contain %q", err, name)
				}

				return
			}

			if !strings.HasSuffix(err.Error(), ": "+reason) {
				t.Errorf("validate() = %q, want it to end with %q", err, reason)
			}
		})
	}
}

func TestNodeFirecrackerIgnoredHardware(t *testing.T) {
	for _, tt := range []struct {
		name         string
		vmType       string
		machine, vga string
		want         string
	}{
		{name: "machine", vmType: "firecracker", machine: "q35", want: `node=web1 machine=q35 vga=""`},
		{name: "vga", vmType: "firecracker", vga: "virtio", want: `node=web1 machine="" vga=virtio`},
		{name: "neither", vmType: "firecracker"},
		{name: "kvm node", vmType: kvmVMType, machine: "q35", vga: "virtio"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer

			plog.AddHandler(t.Name(), slog.NewTextHandler(&logs, nil))
			t.Cleanup(func() { plog.RemoveHandler(t.Name()) })

			n := firecrackerTestNode(1, func(n *Node) {
				n.GeneralF.VMTypeF = tt.vmType
				n.HardwareF.MachineF, n.HardwareF.VGAF = tt.machine, tt.vga
			})
			if err := n.validate(); err != nil {
				t.Fatalf("validate() = %v, want nil", err)
			}

			got := logs.String()
			warned := strings.Contains(got, "level=WARN")

			if warned != (tt.want != "") || !strings.Contains(got, tt.want) {
				t.Errorf("validate() logged %q, want a warning with %q", got, tt.want)
			}
		})
	}
}

func TestNodeSetDefaultsFirecrackerCPU(t *testing.T) {
	for vmType, want := range map[string]string{"kvm": "Broadwell", "firecracker": ""} {
		t.Run(vmType, func(t *testing.T) {
			n := firecrackerTestNode(1, func(n *Node) { n.GeneralF.VMTypeF = vmType })
			n.setDefaults("phenix")

			if got := n.HardwareF.CPUF; got != want {
				t.Errorf("setDefaults() cpu = %q, want %q", got, want)
			}
		})
	}
}

func TestHardwareFirecrackerAppend(t *testing.T) {
	for args, want := range map[string]string{
		"":                         "root=/dev/vda1 rw",
		"console=ttyS0":            "console=ttyS0 root=/dev/vda1 rw",
		" root=/dev/vda ro quiet ": "root=/dev/vda ro quiet",
		"quiet root=LABEL=rootfs":  "quiet root=LABEL=rootfs",
		"rootdelay=5":              "rootdelay=5 root=/dev/vda1 rw",
		"quiet -- single":          "quiet root=/dev/vda1 rw -- single",
	} {
		t.Run(args, func(t *testing.T) {
			if got := (&Hardware{KernelArgsF: args}).FirecrackerAppend(); got != want {
				t.Errorf("FirecrackerAppend(%q) = %q, want %q", args, got, want)
			}
		})
	}
}

// A read-only first drive is usually a file system without partitions, so
// phenix boots it read only from the whole device.
func TestHardwareFirecrackerAppendReadOnlyRoot(t *testing.T) {
	for args, want := range map[string]string{
		"":                    "root=/dev/vda ro",
		"console=ttyS0":       "console=ttyS0 root=/dev/vda ro",
		"root=/dev/vda1 rw":   "root=/dev/vda1 rw",
		"init=/sbin/init.sh ": "init=/sbin/init.sh root=/dev/vda ro",
	} {
		t.Run(args, func(t *testing.T) {
			h := &Hardware{KernelArgsF: args, DrivesF: []*Drive{{ImageF: "root.squashfs", ReadOnlyF: true}, {ImageF: "data.raw"}}}
			if got := h.FirecrackerAppend(); got != want {
				t.Errorf("FirecrackerAppend(%q) = %q, want %q", args, got, want)
			}
		})
	}

	second := &Hardware{DrivesF: []*Drive{{ImageF: "debian.raw"}, {ImageF: "tools.img", ReadOnlyF: true}}}
	if got, want := second.FirecrackerAppend(), "root=/dev/vda1 rw"; got != want {
		t.Errorf("FirecrackerAppend() with a read-only second drive = %q, want %q", got, want)
	}
}

func TestHardwareDiskConfigReadOnly(t *testing.T) {
	tests := []struct {
		name     string
		drives   []*Drive
		snapshot string
		want     string
	}{
		{
			name:   "read-only drive",
			drives: []*Drive{{ImageF: "root.squashfs", ReadOnlyF: true}},
			want:   "root.squashfs,ro",
		},
		{
			name: "ro after the interface and the cache mode",
			drives: []*Drive{
				{ImageF: "root.raw", IfaceF: "virtio", CacheModeF: "unsafe", ReadOnlyF: true},
				{ImageF: "data.raw"},
			},
			want: "root.raw,virtio,unsafe,ro data.raw",
		},
		{
			name:     "snapshot of a writable drive",
			drives:   []*Drive{{ImageF: "base.qc2"}, {ImageF: "data.raw", IfaceF: "virtio"}},
			snapshot: "snap.qc2",
			want:     "snap.qc2,writeback snap.qc2_1,virtio,writeback",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Hardware{DrivesF: tt.drives}).DiskConfig(tt.snapshot); got != tt.want {
				t.Errorf("DiskConfig(%q) = %q, want %q", tt.snapshot, got, tt.want)
			}
		})
	}
}

// read_only and scratch are only for firecracker nodes, and minimega refuses
// a read-only drive for the other VM types.
func TestNodeValidateFirecrackerOnly(t *testing.T) {
	tests := []struct {
		name    string
		vmType  string
		change  func(*Node)
		wantErr bool
	}{
		{name: "kvm node without them", vmType: "kvm", change: func(*Node) {}},
		{
			name: "kvm node with a read-only drive", vmType: "kvm", wantErr: true,
			change: func(n *Node) { n.HardwareF.DrivesF[0].ReadOnlyF = true },
		},
		{
			name: "container node with a scratch drive", vmType: "container", wantErr: true,
			change: func(n *Node) { n.HardwareF.ScratchF = "64M" },
		},
		{
			name: "node without a VM type with a scratch drive", vmType: "", wantErr: true,
			change: func(n *Node) { n.HardwareF.ScratchF = "64M" },
		},
		{
			name: "firecracker node with both", vmType: "firecracker",
			change: func(n *Node) {
				n.HardwareF.DrivesF[0].ReadOnlyF = true
				n.HardwareF.ScratchF = "64M"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := firecrackerTestNode(1, func(n *Node) {
				n.GeneralF.VMTypeF = tt.vmType
				tt.change(n)
			})

			err := node.validate()

			if got := errors.Is(err, ErrFirecrackerOnly); got != tt.wantErr {
				t.Errorf("validate() = %v, want an error wrapping ErrFirecrackerOnly: %t", err, tt.wantErr)
			}

			if !tt.wantErr && err != nil {
				t.Errorf("validate() = %v, want nil", err)
			}
		})
	}
}
