package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestRestoreAssetWritesEmbeddedTemplate(t *testing.T) {
	t.Parallel()

	const name = "templates/setup-ovs.tmpl"

	want, err := templates.ReadFile(name)
	if err != nil {
		t.Fatalf("templates.ReadFile(%q) = %v, want nil", name, err)
	}

	path := filepath.Join(t.TempDir(), "startup", "monitor-setup-ovs.sh")

	if err := restoreAsset(templates, path, name); err != nil {
		t.Fatalf("restoreAsset(%q) = %v, want nil", name, err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v, want nil", path, err)
	}

	if diff := cmp.Diff(string(want), string(got)); diff != "" {
		t.Errorf("restored %s mismatch (-want +got):\n%s", name, diff)
	}
}
