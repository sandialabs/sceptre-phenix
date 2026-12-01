//nolint:testpackage // testing internals
package scorch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/util/common"
)

// A user component whose program is in the user program directory runs that
// program, also in place of a program of the same name on PATH, and one with
// no program in either place fails with ErrUserComponentNotFound.
func TestUserComponentInAppsDir(t *testing.T) { //nolint:paralleltest // sets common.AppsBase and PATH
	saved := common.AppsBase
	common.AppsBase = t.TempDir() //nolint:reassign // configuration of the test

	t.Cleanup(func() { common.AppsBase = saved }) //nolint:reassign // restore

	bin := common.UserProgramDir()
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatalf("os.MkdirAll(%s) error = %v", bin, err)
	}

	// the program that saves its input moves to bin, and one that fails takes its place on PATH
	dir := userFakeComponent(t, "")
	program := componentProgram("fake")

	if err := os.Rename(filepath.Join(dir, program), filepath.Join(bin, program)); err != nil {
		t.Fatalf("os.Rename(%s) error = %v", program, err)
	}

	if err := os.WriteFile(filepath.Join(dir, program), []byte("#!/bin/sh\nexit 3\n"), 0o700); err != nil {
		t.Fatalf("os.WriteFile(%s) error = %v", program, err)
	}

	var u UserComponent
	_ = u.Init(userComponentOptions()...)

	if err := u.Configure(context.Background()); err != nil {
		t.Fatalf("UserComponent.Configure() error = %v", err)
	}

	args, _ := userComponentInput(t, dir, ActionConfigure)
	if diff := cmp.Diff([]string{string(ActionConfigure), "probe", "1", "2", "3"}, args); diff != "" {
		t.Errorf("UserComponent.Configure() arguments mismatch (-want +got):\n%s", diff)
	}

	var missing UserComponent
	_ = missing.Init(userComponentOptions(Type("apps-dir-missing"))...)

	err := missing.Configure(context.Background())
	if !errors.Is(err, ErrUserComponentNotFound) {
		t.Errorf("UserComponent.Configure() of a missing program error = %v, want %v", err, ErrUserComponentNotFound)
	}

	// docs/content/troubleshooting.md quotes the message of a user app, which this one matches
	message := "external user component phenix-scorch-component-apps-dir-missing does not exist in " + bin +
		" or in your path: user component not found"
	if err == nil || !strings.HasSuffix(err.Error(), message) {
		t.Errorf("UserComponent.Configure() of a missing program error = %v, want one that ends in %q", err, message)
	}
}
