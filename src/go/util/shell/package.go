package shell

import (
	"context"
)

var DefaultShell Shell = new(shell) //nolint:gochecknoglobals // default shell implementation

func FindCommandsWithPrefix(prefix string, dirs ...string) []string {
	return DefaultShell.FindCommandsWithPrefix(prefix, dirs...)
}

func FindCommand(name string, dirs ...string) (string, bool) {
	return DefaultShell.FindCommand(name, dirs...)
}

func CommandExists(cmd string) bool {
	return DefaultShell.CommandExists(cmd)
}

func ProcessExists(pid int) bool {
	return DefaultShell.ProcessExists(pid)
}

func ExecCommand(ctx context.Context, opts ...Option) ([]byte, []byte, error) {
	return DefaultShell.ExecCommand(ctx, opts...)
}
