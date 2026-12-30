package tmpl_test

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/util/mm"
)

// FuzzMinimegaScriptPrepend checks that an experiment refuses a scriptPrepend command that is not one line minimega
// runs as written, and that the script of an experiment it takes has the command as exactly one line after ns
// queueing true, with the rest of the script as it is without the command.
func FuzzMinimegaScriptPrepend(f *testing.F) {
	for _, seed := range []string{
		"cc auto-update true", "# comment", "", " ", "a\nb", "a\rb", "$HOME", "a$", "file:x", "ünïcode", "\xff",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, command string) {
		spec := prependSpec([]string{command})

		if err := spec.Init(); err != nil {
			if mm.ValidateCommand(command) == nil || !errors.Is(err, mm.ErrUnsafeArg) {
				t.Fatalf("Init() with scriptPrepend %q error = %v, want only a refused command", command, err)
			}

			return
		}

		without := prependSpec(nil)
		if err := without.Init(); err != nil {
			t.Fatalf("Init() without scriptPrepend error = %v", err)
		}

		lines, base := renderScript(t, spec), renderScript(t, without)

		if len(lines) < 2 {
			t.Fatalf("the script has %d lines, want at least 2", len(lines))
		}

		if lines[1] != command {
			t.Fatalf("line 2 of the script = %q, want %q", lines[1], command)
		}

		if diff := cmp.Diff(base, append(lines[:1:1], lines[2:]...)); diff != "" {
			t.Errorf("script without the scriptPrepend line mismatch (-want +got):\n%s", diff)
		}

		checkUnexpanded(t, lines)
	})
}
