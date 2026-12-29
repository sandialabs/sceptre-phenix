// Package proto holds the protobuf messages of the web API. `make generate`
// writes the Go code from the .proto files, and git ignores that code. This
// file is tracked so that Dependabot, which does not run the generators, can
// load the package.
package proto
