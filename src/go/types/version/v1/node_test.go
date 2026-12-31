package v1

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/activeshadow/structs"
	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"phenix/util/mm"
)

func TestNodeExternal(t *testing.T) {
	tests := []struct {
		name string
		node Node
		want bool
	}{
		{name: "unset external is internal", node: Node{}, want: false},
		{name: "external true is external", node: Node{ExternalF: new(true)}, want: true},
		{name: "external false is internal", node: Node{ExternalF: new(false)}, want: false},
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
			node: nodeWithGateways(new(true), "10.0.0.1", "10.0.1.1"),
		},
		{
			name: "external key explicitly false is internal",
			node: nodeWithGateways(new(false), "10.0.0.1"),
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
		{
			name:    "internal node, hardware and advanced sound differ",
			node:    *soundNode("kvm", SoundHDA, SoundAC97),
			wantErr: true,
			substr:  ErrSoundConflict.Error(),
		},
		{
			name: "internal node, hardware and advanced sound are equal",
			node: *soundNode("kvm", SoundHDA, SoundHDA),
		},
		{
			name: "external node, hardware and advanced sound differ",
			node: Node{
				GeneralF:  &General{HostnameF: "test-node"},
				HardwareF: &Hardware{SoundF: SoundHDA},
				AdvancedF: map[string]string{"sound": SoundAC97},
				ExternalF: new(true),
			},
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
			external = new(true)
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
