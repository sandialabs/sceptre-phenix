# Default build metadata to embedded values generated at build time.
COMMIT := $(or $(COMMIT),$(shell git log -1 --format="%h" 2>/dev/null))
TAG    := $(or $(TAG),$(shell git tag --points-at HEAD 2>/dev/null | head -n 1),$(shell git branch --show-current 2>/dev/null),$(COMMIT))
REPO   := $(or $(REPO),$(shell git config --get remote.origin.url 2>/dev/null | awk -F'github.com[:/]' '{print $$2}' | sed 's/\.git$$//'))
DATE   := $(shell date -u)

# phenix and phenix-debug build for the host. Set GOOS and GOARCH to cross-compile.
GOOS   := $(or $(GOOS),$(shell go env GOOS 2>/dev/null))
GOARCH := $(or $(GOARCH),$(shell go env GOARCH 2>/dev/null))

# Generators run programs here, so they drop a GOOS or GOARCH set to cross-compile.
HOSTENV := env -u GOOS -u GOARCH

SOURCES   := $(shell find . -name '*.go')
UISOURCES := $(shell find web -name '*.go' -not -path 'web/rbac/known_policy.go')

TUNNELSOURCES := $(shell find tunneler -name '*.go' )

THISFILE := $(lastword $(MAKEFILE_LIST))
THISDIR  := $(shell dirname $(realpath $(THISFILE)))
GOBIN    := $(THISDIR)/bin

# Define a helper for checking command existence
check-command = @if ! command -v $(1) > /dev/null; then \
		echo "Error: '$(1)' not found. $(2)"; \
		exit 1; \
	fi

# Install hints: Homebrew on macOS, apt elsewhere.
UNAME_S := $(shell uname -s)
ifeq ($(UNAME_S),Darwin)
INSTALL_HINT_GO     := Please install Go 1.24+ (brew install go)
INSTALL_HINT_PROTOC := Please install protobuf-compiler (brew install protobuf)
INSTALL_HINT_CURL   := Please install curl (brew install curl)
else
INSTALL_HINT_GO     := Please install Go 1.24+ (https://go.dev/doc/install)
INSTALL_HINT_PROTOC := Please install protobuf-compiler (e.g. sudo apt install protobuf-compiler)
INSTALL_HINT_CURL   := Please install curl (e.g. sudo apt install curl)
endif

# Prepend this repo's bin directory to our path since we'll want to
# install some build tools there for use during the build process.
PATH := $(GOBIN):$(PATH)

# Export GOBIN env variable so `go install` picks it up correctly.
export GOBIN

.PHONY: all api-docs check-protoc clean cli-docs deadcode deadcode-tests fuzz generate generate-builder-schema generate-mocks generate-protobuf generate-schemas go-generate help install install-dev phenix phenix-app-mirror phenix-debug phenix-tunneler test test-cover test-docs test-split test-stress
.DEFAULT_GOAL := help

help:
	@echo "Build targets:"
	@echo "  phenix             - Build the main phenix binary for the host (GOOS, GOARCH to cross-compile)"
	@echo "  phenix-app-mirror  - Build the mirror app (bin/phenix-app-mirror)"
	@echo "  phenix-debug       - Build the phenix binary with debug symbols"
	@echo "  phenix-tunneler    - Build tunneler binaries"
	@echo ""
	@echo "Development targets:"
	@echo "  all                - Run all tools (test)"
	@echo "  test               - Run unit tests (V=1 for verbose output,"
	@echo "                       COVERPROFILE=<file> to write a coverage profile)"
	@echo "  test-cover         - Run unit tests into coverage.out and print the total"
	@echo "  test-docs          - Run only the tests that read README.md, docs/content, or skills"
	@echo "  test-split         - Run unit tests as CI does, with TEST_FIRST_PKGS (default ./web)"
	@echo "                       in a go test process of their own"
	@echo "  test-stress        - Run the concurrency-heavy packages STRESS_COUNT times with -race"
	@echo "  fuzz               - Run every Go fuzz target for FUZZTIME (default 30s) each"
	@echo "                       (FUZZ_SHARD=2/4 to run the second of four shards)"
	@echo "  deadcode           - Fail on unreachable functions not in deadcode-allow.txt"
	@echo "  deadcode-tests     - List functions that only tests reach (advice only)"
	@echo ""
	@echo "NOTE: Linting/formatting (golangci-lint) is handled by 'prek' from"
	@echo "      the repository root, not by this Makefile. Run 'make lint'"
	@echo "      (or 'prek run --all-files') from the repo root."
	@echo ""
	@echo "Code Generation targets:"
	@echo "  generate           - Run all code generation tools"
	@echo "  generate-mocks     - Generate mocks"
	@echo "  generate-protobuf  - Generate protobufs"
	@echo "  generate-schemas   - Export the JSON schemas in schemas/ for editors and SchemaStore"
	@echo "  go-generate        - Run go generate"
	@echo "  api-docs           - Render the API reference (web/public/docs/index.html)"
	@echo "  cli-docs           - Regenerate the tracked CLI reference (docs/content/cli)"
	@echo "  generate-builder-schema - Write the web UI's Builder schema bundle and error codes"
	@echo ""
	@echo "Installation targets:"
	@echo "  install            - Install Go module dependencies"
	@echo "  install-dev        - Install development and build dependencies"
	@echo ""
	@echo "Cleanup targets:"
	@echo "  clean              - Clean artifacts"
	@echo ""
	@echo "Help targets:"
	@echo "  help               - Show this help message"

all: test

generate: generate-mocks generate-protobuf go-generate generate-schemas generate-builder-schema

# The committed schemas/ files, exported from the embedded OpenAPI schemas.
# CI regenerates them and fails when the result differs from what is committed.
generate-schemas:
	$(HOSTENV) go run ./tools/schema-export -out ../../schemas

# The web UI's copy of the Builder document schema, which embeds the v1
# and v2 config schemas, is committed, and so are its copy of the Builder
# error codes and the docs' table of them. CI regenerates them and fails
# when the result differs from what is committed. Only a Go of phenix's
# Unicode version writes the copy of Go's case mapping (case_test.go).
BUILDER_SCHEMA_TESTS := TestFrontendSchemaBundleMatchesSchemaJSON|TestFrontendCodesMatchRegistry|TestFrontendCaseTableMatchesUnicode|TestFoldCorpus

# The docs' table of error codes is written and checked only where the
# repository's docs directory exists: the Docker and Podman images build
# phenix without it. A full checkout, as CI's Go job has, always has it, so
# the table is still regenerated and checked there.
ifneq ($(wildcard $(THISDIR)/../../docs/.),)
BUILDER_SCHEMA_TESTS := $(BUILDER_SCHEMA_TESTS)|TestDocsCodeTableMatchesRegistry
endif

# The Docker and Podman builds run make generate in a copy of src/go without
# src/js. They build the web UI from the committed copies, so they skip this.
generate-builder-schema:
ifneq ($(wildcard $(THISDIR)/../js/src/builder/schema/.),)
	$(HOSTENV) go test ./types/builder -run '^($(BUILDER_SCHEMA_TESTS))$$' -count=1 -update-frontend-schema
else
	@echo "generate-builder-schema: no src/js/src/builder/schema, so nothing to write"
endif

# Shuffled test order exposes tests that depend on each other; a failing
# package prints the -test.shuffle seed to rerun it with.
TEST_FLAGS = $(if $(V),-v) -race -shuffle=on

test:
	$(call check-command,go,$(INSTALL_HINT_GO))
	go test $(TEST_FLAGS) $(if $(COVERPROFILE),-coverprofile=$(COVERPROFILE)) ./...

# go test starts packages in list order, so the slow web package starts late.
# test-split tests it in a go test process of its own, beside the others.
TEST_FIRST_PKGS ?= ./web
TEST_REST_PKGS  ?= ./...
# The value of the go test -p flag for that second process: the packages it tests at one time.
TEST_REST_P     ?= 3

test-split: export TEST_FIRST_PKGS := $(TEST_FIRST_PKGS)
test-split: export TEST_REST_PKGS := $(TEST_REST_PKGS)
test-split: export TEST_REST_P := $(TEST_REST_P)
test-split: export COVERPROFILE := $(COVERPROFILE)
test-split:
	$(call check-command,go,$(INSTALL_HINT_GO))
	../../scripts/go-test-split.sh $(TEST_FLAGS)

# The tests that compare README.md, docs/content, and skills with the code.
# The Lint workflow runs them for a change that does not start the CI workflow.
# Go caches a pass even when a file outside the module changes, so -count=1.
DOCS_TESTS     := TestDocs.*|TestActionsMatchDocs|TestDeprecatedSettingsDocumented|TestDeprecationsDocumented|TestDoctorChecksMatchDocs|TestGlobalFlagsMatchSettingsDocs|TestRelatedPagesExist|TestRepoExampleConfigsValidate|TestSettingsReferenceMatchesFlags
DOCS_TEST_PKGS := ./cmd ./cmd/gendocs ./types ./types/builder ./web/audit

test-docs:
	$(call check-command,go,$(INSTALL_HINT_GO))
	go test -count=1 -run '^($(DOCS_TESTS))$$' $(DOCS_TEST_PKGS)

# Packages whose shared state many goroutines touch: grants, the job registry,
# the freshness sequence and the audit writer.
STRESS_COUNT ?= 20
STRESS_PKGS  ?= ./api/job/... ./util/freshness/... ./web/audit/... ./web/capability/... ./web/middleware/...

test-stress:
	$(call check-command,go,$(INSTALL_HINT_GO))
	go test -race -shuffle=on -count=$(STRESS_COUNT) $(STRESS_PKGS)

# Each target fuzzes for FUZZTIME; a failing input lands in its testdata/fuzz/.
FUZZTIME ?= 30s
export FUZZTIME

fuzz:
	$(call check-command,go,$(INSTALL_HINT_GO))
	../../scripts/go-fuzz.sh

deadcode: generate
	../../scripts/go-deadcode.sh

# deadcode-tests runs the deadcode version that scripts/go-deadcode.sh pins.
DEADCODE_VERSION := $(shell sed -n 's/^DEADCODE_VERSION=//p' ../../scripts/go-deadcode.sh 2>/dev/null)
DEADCODE         := go run golang.org/x/tools/cmd/deadcode@$(DEADCODE_VERSION)
DEADCODE_FMT     := {{range .Funcs}}{{printf "%s.%s %s\n" $$.Path .Name .Position}}{{end}}

# Functions that only tests reach. Test helper packages (*test) are left out.
deadcode-tests: generate
	$(call check-command,go,$(INSTALL_HINT_GO))
	@prod=$$($(DEADCODE) -f '$(DEADCODE_FMT)' ./...) || exit 1; \
	test=$$($(DEADCODE) -test -f '$(DEADCODE_FMT)' ./...) || exit 1; \
	{ printf '%s\n' "$$test"; echo '--'; printf '%s\n' "$$prod"; } | awk ' \
		$$0 == "--" { prod = 1; next } \
		!prod { dead[$$1]; next } \
		{ pkg = $$1; sub(/\.[^\/]*$$/, "", pkg) } \
		NF && !($$1 in dead) && pkg !~ /test(\/|$$)/ { print "reached only from tests: " $$0 }'

test-cover:
	$(MAKE) test COVERPROFILE=coverage.out
	go tool cover -func=coverage.out | tail -n 1

clean:
	$(RM) bin/phenix
	$(RM) bin/phenix-app-mirror
	$(RM) bin/phenix-debug
	$(RM) store/mock.go
	$(RM) web/proto/*.pb.go
	$(RM) web/public/docs/index.html
	$(RM) web/public/favicon*.ico
	$(RM) web/public/index.html
	$(RM) web/public/builder-assets.json
	$(RM) -r web/public/assets
	$(RM) web/rbac/known_policy.go
	go clean -testcache

install:
	$(call check-command,go,$(INSTALL_HINT_GO))
	go mod tidy

install-dev: bin/mockgen bin/protoc-gen-go
	$(call check-command,curl,$(INSTALL_HINT_CURL))
	# prek runs golangci-lint from its own isolated, version-pinned install
	# (see prek.toml) and doesn't put it on PATH, so this system-wide install
	# is what IDEs/editors (e.g. the VS Code Go extension, GoLand) pick up for
	# real-time linting, and what you get running `golangci-lint` directly for
	# quick ad-hoc checks. Keep the version in sync with prek.toml/../prek.toml
	# so editor and manual runs match prek/CI results.
	curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/HEAD/install.sh | sh -s -- -b $(GOBIN) v2.15.0

bin/mockgen:
	$(HOSTENV) go install github.com/golang/mock/mockgen

bin/protoc-gen-go:
	$(HOSTENV) go install google.golang.org/protobuf/cmd/protoc-gen-go

api-docs: web/public/docs/index.html

# Unlike the outputs above, the CLI reference is tracked; check-generated fails when it is stale.
cli-docs: generate
	$(HOSTENV) go run ./cmd/gendocs -out ../../docs/content/cli -mkdocs ../../docs/mkdocs.yml

# The Redocly version is pinned in scripts/api-docs.sh, shared with every
# other place that renders the API reference.
web/public/docs/index.html: web/public/docs/openapi.yml ../../scripts/api-docs.sh
	../../scripts/api-docs.sh build web/public/docs/openapi.yml web/public/docs/index.html

web/public/index.html:
	$(MAKE) -C ../js dist/index.html
	cp -a ../js/dist/* web/public

generate-mocks: store/mock.go

store/mock.go: store/store.go bin/mockgen
	$(HOSTENV) $(GOBIN)/mockgen -self_package phenix/store -destination store/mock.go -package store phenix/store Store

check-protoc:
	@command -v protoc >/dev/null 2>&1 || { echo "Error: protoc is not installed. $(INSTALL_HINT_PROTOC)"; exit 1; }

generate-protobuf: check-protoc web/proto/experiment.pb.go web/proto/host.pb.go web/proto/user.pb.go web/proto/role.pb.go web/proto/vm.pb.go

web/proto/experiment.pb.go: web/proto/*.proto bin/protoc-gen-go
	protoc -I . -I web/proto --go_out=paths=source_relative:. ./web/proto/experiment.proto

web/proto/host.pb.go: web/proto/*.proto bin/protoc-gen-go
	protoc -I . -I web/proto --go_out=paths=source_relative:. ./web/proto/host.proto

web/proto/user.pb.go: web/proto/*.proto bin/protoc-gen-go
	protoc -I . -I web/proto --go_out=paths=source_relative:. ./web/proto/user.proto

web/proto/role.pb.go: web/proto/*.proto bin/protoc-gen-go
	protoc -I . -I web/proto --go_out=paths=source_relative:. ./web/proto/role.proto

web/proto/vm.pb.go: web/proto/*.proto bin/protoc-gen-go
	protoc -I . -I web/proto --go_out=paths=source_relative:. ./web/proto/vm.proto

go-generate: web/rbac/known_policy.go

web/rbac/known_policy.go: $(UISOURCES)
	$(call check-command,go,$(INSTALL_HINT_GO))
	$(HOSTENV) go generate web/rbac/known_policy_gen.go

phenix: bin/phenix
bin/phenix: $(SOURCES) generate
	mkdir -p bin
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) go build -ldflags="-X 'phenix/version.Commit=$(COMMIT)' -X 'phenix/version.Tag=$(TAG)' -X 'phenix/version.Date=$(DATE)' -X 'phenix/version.Repo=$(REPO)' -s -w" -trimpath -o bin/phenix main.go

# The mirror app needs no generated code. It has no file prerequisites, since
# $(SOURCES) holds generated files that would run the generators; go build
# skips the work when nothing changed.
phenix-app-mirror:
	mkdir -p bin
	CGO_ENABLED=0 GOOS=linux go build -ldflags="-X 'phenix/version.Commit=$(COMMIT)' -X 'phenix/version.Tag=$(TAG)' -X 'phenix/version.Date=$(DATE)' -s -w" -trimpath -o bin/phenix-app-mirror ./cmd/phenix-app-mirror

phenix-debug: bin/phenix-debug
bin/phenix-debug: $(SOURCES) generate
	mkdir -p bin
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) go build -gcflags "all=-N -l" -trimpath -o bin/phenix-debug main.go

phenix-tunneler: bin/phenix-tunneler-linux-amd64 bin/phenix-tunneler-linux-arm64 bin/phenix-tunneler-darwin-arm64 bin/phenix-tunneler-darwin-amd64 bin/phenix-tunneler-windows-amd64.exe bin/phenix-tunneler-windows-arm64.exe

bin/phenix-tunneler-linux-amd64: $(TUNNELSOURCES)
	mkdir -p bin
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-X 'phenix/version.Commit=$(COMMIT)' -s -w" -trimpath -o bin/phenix-tunneler-linux-amd64 $(TUNNELSOURCES)

bin/phenix-tunneler-linux-arm64: $(TUNNELSOURCES)
	mkdir -p bin
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="-X 'phenix/version.Commit=$(COMMIT)' -s -w" -trimpath -o bin/phenix-tunneler-linux-arm64 $(TUNNELSOURCES)

bin/phenix-tunneler-darwin-arm64: $(TUNNELSOURCES)
	mkdir -p bin
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags="-X 'phenix/version.Commit=$(COMMIT)' -s -w" -trimpath -o bin/phenix-tunneler-darwin-arm64 $(TUNNELSOURCES)

bin/phenix-tunneler-darwin-amd64: $(TUNNELSOURCES)
	mkdir -p bin
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -ldflags="-X 'phenix/version.Commit=$(COMMIT)' -s -w" -trimpath -o bin/phenix-tunneler-darwin-amd64 $(TUNNELSOURCES)

bin/phenix-tunneler-windows-amd64.exe: $(TUNNELSOURCES)
	mkdir -p bin
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags="-X 'phenix/version.Commit=$(COMMIT)' -s -w" -trimpath -o bin/phenix-tunneler-windows-amd64.exe $(TUNNELSOURCES)

bin/phenix-tunneler-windows-arm64.exe: $(TUNNELSOURCES)
	mkdir -p bin
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -ldflags="-X 'phenix/version.Commit=$(COMMIT)' -s -w" -trimpath -o bin/phenix-tunneler-windows-arm64.exe $(TUNNELSOURCES)
