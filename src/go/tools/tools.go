//go:build tools
// +build tools

package tools

import (
	_ "github.com/golang/mock/mockgen"
	// Only the generated web/proto code imports this: keep it in go.mod without that code.
	_ "github.com/golang/protobuf/proto"
	_ "google.golang.org/protobuf/cmd/protoc-gen-go"
)
