package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// restoreAsset writes the embedded template, and a second restore of the same
// path, as at the next start of the experiment, replaces the read-only file of
// the first with the same content and mode.
func TestRestoreAssetWritesEmbeddedTemplate(t *testing.T) {
	t.Parallel()

	const name = "templates/setup-ovs.tmpl"

	want, err := templates.ReadFile(name)
	if err != nil {
		t.Fatalf("templates.ReadFile(%q) = %v, want nil", name, err)
	}

	path := filepath.Join(t.TempDir(), "startup", "monitor-setup-ovs.sh")

	var firstMode os.FileMode

	for restore := 1; restore <= 2; restore++ {
		if err := restoreAsset(templates, path, name); err != nil {
			t.Fatalf("restoreAsset(%q) number %d = %v, want nil", name, restore, err)
		}

		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("os.ReadFile(%q) = %v, want nil", path, err)
		}

		if diff := cmp.Diff(string(want), string(got)); diff != "" {
			t.Errorf("restore number %d of %s mismatch (-want +got):\n%s", restore, name, diff)
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("os.Stat(%q) = %v, want nil", path, err)
		}

		if restore == 1 {
			firstMode = info.Mode()
		} else if info.Mode() != firstMode {
			t.Errorf("restore number %d gave mode %v, want %v, as the first", restore, info.Mode(), firstMode)
		}
	}
}
