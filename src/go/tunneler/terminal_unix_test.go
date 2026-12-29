//go:build !windows

package main

import (
	"io"
	"os"
	"testing"

	"github.com/creack/pty"
)

// typeInTerminal puts text in the input of a new terminal, as if a user types
// it, and gives that terminal.
func typeInTerminal(t *testing.T, text string) *os.File {
	t.Helper()

	keyboard, terminal, err := pty.Open()
	if err != nil {
		t.Fatalf("opening a terminal: %v", err)
	}

	t.Cleanup(func() {
		_ = terminal.Close()
		_ = keyboard.Close()
	})

	if _, err := io.WriteString(keyboard, text); err != nil {
		t.Fatalf("typing in the terminal: %v", err)
	}

	return terminal
}
