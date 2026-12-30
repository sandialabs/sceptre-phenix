package tmpl_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/tmpl"
	v1 "phenix/types/version/v1"
)

// prependSpec returns the experiment of scriptSpec with a VLAN range, a VLAN alias, the deploy mode all and the
// given scriptPrepend commands.
func prependSpec(commands []string) *v1.ExperimentSpec {
	spec := scriptSpec(nil)
	spec.VLANsF = &v1.VLANSpec{AliasesF: map[string]int{"EXP": 101}, MinF: 100, MaxF: 200}
	spec.DeployModeF = "all"
	spec.ScriptPrependF = commands

	return spec
}

// TestMinimegaScriptPrepend checks that the scriptPrepend commands follow ns queueing true, in their order, before
// the VLAN, host and VM commands.
func TestMinimegaScriptPrepend(t *testing.T) {
	t.Parallel()

	commands := []string{"cc auto-update true", "# from scriptPrepend", "vm config tags \"a b\" c", "cc auto-update false"}

	lines := renderScript(t, prependSpec(commands))

	want := slices.Concat([]string{"ns queueing true"}, commands, []string{"vlans range 100 200"})
	if len(lines) < len(want) {
		t.Fatalf("the script has %d lines, want at least %d:\n%s", len(lines), len(want), strings.Join(lines, "\n"))
	}

	if diff := cmp.Diff(want, lines[:len(want)]); diff != "" {
		t.Errorf("first lines of the minimega script mismatch (-want +got):\n%s", diff)
	}

	if n := strings.Count(strings.Join(lines, "\n"), "cc auto-update true"); n != 1 {
		t.Errorf("the script has cc auto-update true %d times, want 1", n)
	}
}

// TestMinimegaScriptWithoutPrepend checks that no scriptPrepend, or an empty one, gives the script phenix wrote
// before the field existed, byte for byte.
func TestMinimegaScriptWithoutPrepend(t *testing.T) {
	t.Parallel()

	// the template leaves blank lines and spaces in place; minimega ignores them
	want := strings.Join([]string{
		"ns queueing true",
		"vlans range 100 200",
		"  ",
		"vlans add EXP 101",
		"ns add-host localhost",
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
		"vm launch kvm host-01",
		"",
	}, "\n")

	for name, commands := range map[string][]string{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var script bytes.Buffer

			if err := tmpl.GenerateFromTemplate("minimega_script.tmpl", prependSpec(commands), &script); err != nil {
				t.Fatalf("GenerateFromTemplate(minimega_script.tmpl) error = %v", err)
			}

			if diff := cmp.Diff(want, script.String()); diff != "" {
				t.Errorf("minimega script mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
