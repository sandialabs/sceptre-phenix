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

// Each command of a node is one line of the cc script. The line break at the
// end of a YAML block scalar only adds an empty line, which minimega skips.
func TestMinimegaCCScriptCommands(t *testing.T) {
	spec := scriptSpec(func(n *v1.Node) {
		n.CommandsF = []string{"exec df -h\n", `exec bash -c "a	b"`}
	})

	if err := spec.ValidateScript(); err != nil {
		t.Fatalf("ValidateScript() error = %v", err)
	}

	var script bytes.Buffer

	if err := tmpl.GenerateFromTemplate("minimega_cc_script.tmpl", spec.Topology().Nodes(), &script); err != nil {
		t.Fatalf("GenerateFromTemplate(minimega_cc_script.tmpl) error = %v", err)
	}

	got := slices.DeleteFunc(strings.Split(script.String(), "\n"), func(line string) bool {
		return strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#")
	})

	want := []string{"cc filter name=host-01", "cc exec df -h", `cc exec bash -c "a	b"`, "clear cc filter"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("cc script lines mismatch (-want +got):\n%s", diff)
	}
}
