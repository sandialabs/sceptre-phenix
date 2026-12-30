package tmpl_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/tmpl"
	v1 "phenix/types/version/v1"
)

// TestMinimegaScriptAdvanced checks that the advanced settings that ValidateAdvanced takes give one "vm config <key>
// <value>" line each, in key order and as written, after the qemu-override of phenix and before vm launch.
func TestMinimegaScriptAdvanced(t *testing.T) {
	t.Parallel()

	advanced := map[string]string{
		"vga":           "virtio",
		"qemu-append":   "-nographic -serial mon:stdio",
		"qemu-override": `"-vnc unix:" "-vnc unix:,share=ignore"`,
		"cdrom":         "/phenix/images/tools.iso",
		"rtc.utc":       "true",
		"tags":          "",
	}

	spec := scriptSpec(func(n *v1.Node) { n.AdvancedF = advanced })

	if err := v1.ValidateTopologyAdvanced(spec.Topology()); err != nil {
		t.Fatalf("ValidateTopologyAdvanced() error = %v, want nil", err)
	}

	want := strings.Join([]string{
		"ns queueing true",
		"",
		"",
		"## VM: host-01 ##",
		"clear vm config",
		"vm config vcpus 0",
		"vm config cpu ",
		"vm config memory 0",
		"vm config snapshot false",
		"vm config disk ubuntu.qc2",
		`.preprocess false vm config qemu-override "-vnc unix:" "-vnc lossy=on,vnc=unix:"`,
		"vm config cdrom /phenix/images/tools.iso",
		"vm config qemu-append -nographic -serial mon:stdio",
		`vm config qemu-override "-vnc unix:" "-vnc unix:,share=ignore"`,
		"vm config rtc.utc true",
		"vm config tags ",
		"vm config vga virtio",
		"vm launch kvm host-01",
		"",
	}, "\n")

	var script bytes.Buffer

	if err := tmpl.GenerateFromTemplate("minimega_script.tmpl", spec, &script); err != nil {
		t.Fatalf("GenerateFromTemplate(minimega_script.tmpl) error = %v", err)
	}

	if diff := cmp.Diff(want, script.String()); diff != "" {
		t.Errorf("minimega script mismatch (-want +got):\n%s", diff)
	}
}
