//go:build tools

package store

// Outside tests, only the generated mock.go imports this: without mock.go, the
// import keeps the module in the go.mod file of examples/go.
import _ "github.com/golang/mock/gomock"
