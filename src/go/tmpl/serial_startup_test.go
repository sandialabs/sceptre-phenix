package tmpl_test

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"phenix/tmpl"
	v1 "phenix/types/version/v1"
	"phenix/util/testenv"
)

// Each link must send on its own interface: the multicast routes of two links
// overlap, so the route table cannot pick the interface.
func TestSerialStartupMulticastInterface(t *testing.T) {
	links := []*v1.Interface{
		{AddressF: "10.0.0.1", MaskF: 24, UDPPortF: 8989, BaudRateF: 9600, DeviceF: "/dev/ttyS0"},
		{AddressF: "10.0.1.1", MaskF: 24, UDPPortF: 8990, BaudRateF: 9600, DeviceF: "/dev/ttyS1"},
	}

	var buf bytes.Buffer
	if err := tmpl.GenerateFromTemplate("serial_startup.tmpl", links, &buf); err != nil {
		t.Fatalf("generating serial script: %v", err)
	}

	script := buf.String()

	for _, addr := range []string{"10.0.0.1", "10.0.1.1"} {
		want := ",ip-add-membership=224.1.0.1:" + addr + ",ip-multicast-if=" + addr + ","
		if got := strings.Count(script, want); got != 1 {
			t.Errorf("%q appears %d times, want 1", want, got)
		}
	}

	testenv.RequireCommands(t, "bash")

	cmd := exec.Command("bash", "-n")
	cmd.Stdin = strings.NewReader(script)

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("script is not valid bash: %v\n%s", err, out)
	}
}
