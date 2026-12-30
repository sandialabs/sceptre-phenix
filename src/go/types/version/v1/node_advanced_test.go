package v1

import (
	"errors"
	"strings"
	"testing"

	"phenix/util/mm"
)

// advancedNode returns a VM node host-01 with the given advanced settings.
func advancedNode(advanced map[string]string) *Node {
	return &Node{
		TypeF:     "VirtualMachine",
		GeneralF:  &General{HostnameF: "host-01"},
		HardwareF: &Hardware{OSTypeF: "linux", DrivesF: []*Drive{{ImageF: "a.qc2"}}},
		AdvancedF: advanced,
	}
}

// Init takes the advanced settings of a node that phenix writes as one "vm config <key> <value>" line minimega runs
// as written, and refuses any other setting with an error that names the node and the key.
func TestInitValidatesAdvanced(t *testing.T) {
	t.Parallel()

	// "vm config " + key + " " + value is at most 4096 bytes
	long := strings.Repeat("a", 4096-len("vm config qemu-append "))

	for name, tc := range map[string]struct {
		advanced map[string]string
		wantMsg  string // the error holds it, "" for no error
	}{
		"none":                  {advanced: nil},
		"words":                 {advanced: map[string]string{"vga": "virtio", "cpu": "host", "memory": "2048"}},
		"value with spaces":     {advanced: map[string]string{"qemu-append": "-vga std -nographic"}},
		"quoted value":          {advanced: map[string]string{"qemu-override": `"-vnc unix:" "-vnc lossy=on,vnc=unix:"`}},
		"dot and underscore":    {advanced: map[string]string{"rtc.utc": "true", "serial_ports": "1"}},
		"path":                  {advanced: map[string]string{"cdrom": "/phenix/images/tools.iso"}},
		"non-ASCII value":       {advanced: map[string]string{"tags": "grüße ✓"}},
		"empty value":           {advanced: map[string]string{"vga": ""}},
		"long value":            {advanced: map[string]string{"qemu-append": long}},
		"too long value":        {advanced: map[string]string{"qemu-append": long + "a"}, wantMsg: `advanced setting "qemu-append"`},
		"line feed":             {advanced: map[string]string{"memory": "1024\nshell touch /tmp/x"}, wantMsg: `advanced setting "memory"`},
		"carriage return":       {advanced: map[string]string{"memory": "1024\rshell id"}, wantMsg: `advanced setting "memory"`},
		"tab":                   {advanced: map[string]string{"qemu-append": "-vga\tstd"}, wantMsg: `advanced setting "qemu-append"`},
		"NUL":                   {advanced: map[string]string{"vga": "std\x00"}, wantMsg: `advanced setting "vga"`},
		"variable":              {advanced: map[string]string{"cdrom": "$HOME/a.iso"}, wantMsg: `advanced setting "cdrom"`},
		"braced variable":       {advanced: map[string]string{"cdrom": "${IMAGES}/a.iso"}, wantMsg: `advanced setting "cdrom"`},
		"fetched URL":           {advanced: map[string]string{"cdrom": "http://host/a.iso"}, wantMsg: `advanced setting "cdrom"`},
		"not UTF-8":             {advanced: map[string]string{"vga": "\xff"}, wantMsg: `advanced setting "vga"`},
		"empty key":             {advanced: map[string]string{"": "std"}, wantMsg: `advanced setting ""`},
		"key with space":        {advanced: map[string]string{"vga std": "x"}, wantMsg: `advanced setting "vga std"`},
		"key with line feed":    {advanced: map[string]string{"vga std\nshell id": "x"}, wantMsg: `advanced setting "vga std\nshell id"`},
		"key with $":            {advanced: map[string]string{"$KEY": "x"}, wantMsg: `advanced setting "$KEY"`},
		"key with tab":          {advanced: map[string]string{"vga\tx": "std"}, wantMsg: `advanced setting "vga\tx"`},
		"non-ASCII key":         {advanced: map[string]string{"vgä": "std"}, wantMsg: `advanced setting "vgä"`},
		"key starts with digit": {advanced: map[string]string{"1vga": "std"}, wantMsg: `advanced setting "1vga"`},
		"key starts with dot":   {advanced: map[string]string{".preprocess": "false"}, wantMsg: `advanced setting ".preprocess"`},
		"key starts with dash":  {advanced: map[string]string{"-vga": "std"}, wantMsg: `advanced setting "-vga"`},
		"first key refused":     {advanced: map[string]string{"b": "$B", "a": "$A"}, wantMsg: `advanced setting "a"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			spec := &ExperimentSpec{
				ExperimentNameF: "exp",
				TopologyF:       &TopologySpec{NodesF: []*Node{advancedNode(tc.advanced)}},
			}

			err := spec.Init()

			if tc.wantMsg == "" {
				if err != nil {
					t.Errorf("Init() error = %v, want nil", err)
				}

				return
			}

			if !errors.Is(err, mm.ErrUnsafeArg) || !strings.Contains(err.Error(), "validating node host-01: "+tc.wantMsg) {
				t.Errorf("Init() error = %v, want %v holding %q", err, mm.ErrUnsafeArg, "validating node host-01: "+tc.wantMsg)
			}
		})
	}
}

// Init keeps the advanced settings of an external node, which minimega does not launch, as written.
func TestInitKeepsAdvancedOfExternalNode(t *testing.T) {
	t.Parallel()

	node := advancedNode(map[string]string{"memory": "1024\nshell id"})
	node.ExternalF = boolPtr(true)

	spec := &ExperimentSpec{ExperimentNameF: "exp", TopologyF: &TopologySpec{NodesF: []*Node{node}}}

	if err := spec.Init(); err != nil {
		t.Errorf("Init() error = %v, want nil", err)
	}
}

// ValidateTopologyAdvanced names the first node, in topology order, that is not external and has an advanced setting
// ValidateAdvanced refuses.
func TestValidateTopologyAdvanced(t *testing.T) {
	t.Parallel()

	external := advancedNode(map[string]string{"memory": "1024\nshell id"})
	external.GeneralF = &General{HostnameF: "ext"}
	external.ExternalF = boolPtr(true)

	good := advancedNode(map[string]string{"qemu-append": "-vga std"})

	bad := func(host string) *Node {
		n := advancedNode(map[string]string{"cdrom": "$HOME/a.iso"})
		n.GeneralF = &General{HostnameF: host}

		return n
	}

	for name, tc := range map[string]struct {
		nodes   []*Node
		wantErr string // "" for no error
	}{
		"no nodes":      {},
		"valid":         {nodes: []*Node{good, external}},
		"first refused": {nodes: []*Node{external, good, bad("b-01"), bad("a-01")}, wantErr: `node b-01: advanced setting "cdrom": `},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := ValidateTopologyAdvanced(&TopologySpec{NodesF: tc.nodes})

			var got string
			if err != nil {
				got = err.Error()
			}

			if tc.wantErr == "" && err != nil ||
				tc.wantErr != "" && (!errors.Is(err, mm.ErrUnsafeArg) || !strings.HasPrefix(got, tc.wantErr)) {
				t.Errorf("ValidateTopologyAdvanced() error = %v, want %v starting with %q", err, mm.ErrUnsafeArg, tc.wantErr)
			}
		})
	}
}
