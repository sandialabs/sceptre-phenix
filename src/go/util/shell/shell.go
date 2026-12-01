package shell

import (
	"context"
)

type Shell interface {
	FindCommandsWithPrefix(prefix string, dirs ...string) []string
	FindCommand(name string, dirs ...string) (string, bool)
	CommandExists(string) bool
	ProcessExists(int) bool
	ExecCommand(context.Context, ...Option) ([]byte, []byte, error)
}
