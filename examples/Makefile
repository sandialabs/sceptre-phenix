.PHONY: all build clean example-go help run run-go test
.DEFAULT_GOAL := help

# NOTE: Linting/formatting (golangci-lint) is handled by `prek` from the repository root, not by this Makefile.
# Run `make lint` (or `prek run --all-files`) from the repo root.

GO ?= go

all: test run

# Define a helper for checking command existence
check-command = @if ! command -v $(1) > /dev/null; then \
		echo "Error: '$(1)' not found. $(2)"; \
		exit 1; \
	fi

help:
	@echo "Available targets:"
	@echo ""
	@echo "Development:"
	@echo "  all            - Run the tests and the example app"
	@echo "  test           - Run the tests of the example"
	@echo ""
	@echo "Examples:"
	@echo "  example-go     - Build and test Go example"
	@echo "  run-go         - Run Go example with dummy input"
	@echo "  run            - Run the Go example"
	@echo ""
	@echo "Cleanup:"
	@echo "  clean          - Clean build artifacts"
	@echo ""
	@echo "Help:"
	@echo "  help           - Show this help message"

build: example-go

example-go:
	@echo "Building go example"
	$(call check-command,$(GO),Please install Go 1.24+ or set GO variable)
	cd go && $(GO) mod tidy
	cd go && $(GO) build -v -o example-app .
	cd go && $(GO) test -v .

run-go: example-go
	@echo ""
	@echo "Running go example with dummy input..."
	@echo "----------------------------------------------------------------"
	@echo "NOTE: The Go app adds an 'example-go-processed' annotation to the JSON on STDOUT."
	@echo "All log messages are written to STDERR."
	@echo "----------------------------------------------------------------"
	@echo '{"apiVersion": "phenix.sandia.gov/v1", "kind": "Experiment", "spec": {"experimentName": "manual-run", "baseDir": "/tmp/manual-run", "scenario": {"apps": [{"name": "example", "hosts": []}]}}}' | ./go/example-app running
	@echo ""

run: run-go

clean:
	$(RM) go/example-app

test: example-go
