.PHONY: all api-docs build check check-generated clean cli-docs deadcode deb dev docker docs-build docs-screenshots docs-serve examples example-go example-python generate generate-go help help-all install-dev install-wrapper uninstall-wrapper lint prek run-examples test tunneler ui version
.DEFAULT_GOAL := help

DOCKER_TAG ?= latest
SYSTEM_PYTHON ?= python3
DOCS_VENV := docs/.venv
DOCS_PORT ?= 8000

# dev runs phenix ui with all of its state in DEV_DIR. Vite serves the UI, so
# the binary does not bundle it unless DEV_SKIP_UI is empty.
DEV_DIR      ?= $(CURDIR)/.dev
DEV_ENDPOINT ?= 127.0.0.1:3000
DEV_SKIP_UI  ?= 1
DEV_PATH     := $(abspath $(DEV_DIR))

ifneq ($(filter dev,$(MAKECMDGOALS)),)
ifeq ($(DEV_PATH),)
$(error DEV_DIR is empty)
endif
ifneq ($(words $(CURDIR) $(DEV_PATH)),2)
$(error make dev needs a DEV_DIR and a repository path without spaces)
endif
endif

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
INSTALL_HINT_NPM    := Please install npm (brew install node@24, then put its keg-only bin directory on PATH: brew info node@24)
else
INSTALL_HINT_GO     := Please install Go 1.24+ (https://go.dev/doc/install)
INSTALL_HINT_PROTOC := Please install protobuf-compiler (e.g. sudo apt install protobuf-compiler)
INSTALL_HINT_NPM    := Please install npm (e.g. sudo apt install npm)
endif

help:
	@echo "Available targets:"
	@echo ""
	@echo "Development:"
	@echo "  all            - Run all development tasks (lint, test) and build examples"
	@echo "  check          - Run prek hooks without committing fixes (for CI)"
	@echo "  check-generated - Check that 'make generate' is reproducible and writes only ignored files,"
	@echo "                   and that the CLI reference is current"
	@echo "  deadcode       - Find dead code (Go deadcode and knip)"
	@echo "  dev            - Run phenix ui on $(DEV_ENDPOINT) with its config, store and logs in DEV_DIR"
	@echo "  generate       - Generate all derived sources (generate-go and api-docs)"
	@echo "  generate-go    - Generate Go code (protobuf, mocks, RBAC policy)"
	@echo "  api-docs       - Render the API reference served at /docs/"
	@echo "  cli-docs       - Regenerate the CLI reference in docs/content/cli (tracked; commit it)"
	@echo "  lint           - Run prek hooks and fix issues (formatting, linting, etc)"
	@echo "  prek           - Alias for 'lint'"
	@echo "  test           - Run unit tests"
	@echo "  examples       - Build/Check example applications"
	@echo "  run-examples   - Run example applications"
	@echo ""
	@echo "Build:"
	@echo "  build          - Build the main phenix binary for the host (SKIP_UI=1, SKIP_API_DOCS=1 to reuse outputs)"
	@echo "  deb            - Build the phenix .deb package"
	@echo "  docker         - Build the phenix docker image"
	@echo "  ui             - Build the frontend UI"
	@echo "  tunneler       - Build phenix-tunneler binaries"
	@echo ""
	@echo "Documentation:"
	@echo "  docs-build     - Build the documentation site with strict checks"
	@echo "  docs-serve     - Serve the documentation site locally with live reload"
	@echo "  docs-screenshots - Recapture web UI docs images from a running phenix ui (E2E_BASE_URL)"
	@echo ""
	@echo "Installation:"
	@echo "  install-dev        - Install development and build dependencies"
	@echo "  install-wrapper    - Install the Docker wrapper script (required for shell completion)"
	@echo "  uninstall-wrapper  - Uninstall the Docker wrapper script"
	@echo ""
	@echo "Cleanup:"
	@echo "  clean        - Clean build artifacts"
	@echo ""
	@echo "Help:"
	@echo "  help         - Show this help message"
	@echo "  help-all     - Show help for all sub-projects"
	@echo "  version      - Show versions of installed tools"

all: lint test examples

build: bin/phenix

deb:
	./scripts/build-deb.sh

# phenix ui reads config.yaml and users.yaml from its working directory first, so these
# files keep ~/.config/phenix out; the relative socket path fits the macOS length limit.
dev: $(if $(DEV_SKIP_UI),,bin/phenix)
ifneq ($(DEV_SKIP_UI),)
	$(call check-command,go,$(INSTALL_HINT_GO))
	$(MAKE) -C src/go phenix
endif
	mkdir -p $(DEV_PATH)/phenix $(DEV_PATH)/minimega
	touch $(DEV_PATH)/config.yaml $(DEV_PATH)/users.yaml
	cd $(DEV_PATH) && $(CURDIR)/src/go/bin/phenix ui \
		--listen-endpoint $(DEV_ENDPOINT) \
		--unix-socket phenix.sock \
		--base-dir.phenix $(DEV_PATH)/phenix \
		--base-dir.minimega $(DEV_PATH)/minimega \
		--store.endpoint bolt://$(DEV_PATH)/store.bdb \
		--log.system.path $(DEV_PATH)/phenix.log

docker:
	$(call check-command,docker,Please install Docker (https://docs.docker.com/get-started/get-docker/))
	@docker info > /dev/null 2>&1 || { echo "Docker daemon is not running"; exit 1; }
	docker build -t phenix:$(DOCKER_TAG) -f docker/Dockerfile .

clean:
	$(RM) bin/phenix
	$(RM) -r docs/site
	$(MAKE) -C src/go clean
	$(MAKE) -C src/js clean
	$(MAKE) -C src/python clean
	$(MAKE) -C examples clean

# Linting, formatting, and other static checks are handled entirely by prek.
# `check` runs the same hooks as CI (which leaves `cli-docs` to ci.yml): it
# doesn't commit any fixes it makes, but fails if a hook would have changed a
# file. `lint` is the dev-facing alias that also applies fixes.
check:
	$(call check-command,prek,Please install prek (run 'make install-dev' or see https://prek.j178.dev/installation/))
	prek run --all-files --show-diff-on-failure

test: generate-go
	$(MAKE) -C src/go test
	$(MAKE) -C examples test

lint: prek

prek:
	$(call check-command,prek,Please install prek (run 'make install-dev' or see https://prek.j178.dev/installation/))
	prek run --all-files

# `generate` produces every derived source: the Go code generation and the
# API reference HTML. Go-only targets depend on generate-go, so building and
# testing Go needs no Node.js.
generate: generate-go api-docs

generate-go:
	$(MAKE) -C src/go generate

api-docs:
	$(MAKE) -C src/go api-docs

cli-docs:
	$(MAKE) -C src/go cli-docs

check-generated:
	./scripts/check-generated.sh

# The dead-code sweep: deadcode for Go, knip for the UI. Each fails on a find.
deadcode:
	$(MAKE) -C src/go deadcode
	cd src/js && npm run knip

install-dev:
	$(call check-command,go,$(INSTALL_HINT_GO))
	$(call check-command,protoc,$(INSTALL_HINT_PROTOC))
	$(call check-command,npm,$(INSTALL_HINT_NPM))
	@if ! command -v prek > /dev/null; then \
		curl --proto '=https' --tlsv1.2 -LsSf https://github.com/j178/prek/releases/download/v0.5.10/prek-installer.sh | sh; \
	fi
	# Stop when prek is older than prek.toml needs: such a prek installs only some hooks
	prek validate-config prek.toml
	prek install
	$(MAKE) -C src/go install-dev
	$(MAKE) -C src/js install-dev
	$(MAKE) -C examples install-dev

install-wrapper:
	@echo "Installing wrapper script to /usr/local/bin/phenix (requires sudo)..."
	@sudo install -m 0755 scripts/phenix-wrapper.sh /usr/local/bin/phenix
	@echo "Done."
	@echo ""
	@echo "NOTE: If you have an active alias for 'phenix', run 'unalias phenix' so the wrapper script is used."
	@echo ""
	@echo "To enable shell completion, add the following to your shell profile (e.g. ~/.bashrc, ~/.zshrc):"
	@echo "  source <(phenix completion bash)  # for bash"
	@echo "  source <(phenix completion zsh)   # for zsh"

uninstall-wrapper:
	@echo "Uninstalling /usr/local/bin/phenix (requires sudo)..."
	@if [ -f /usr/local/bin/phenix ]; then \
		sudo rm /usr/local/bin/phenix; \
		echo "Done."; \
	else \
		echo "/usr/local/bin/phenix not found."; \
	fi

tunneler:
	$(MAKE) -C src/go phenix-tunneler

# The documentation site uses its own virtual environment so the pinned MkDocs
# dependencies stay separate from the examples' environment.
$(DOCS_VENV)/bin/mkdocs: docs/requirements.txt
	$(call check-command,$(SYSTEM_PYTHON),Please install Python 3.12+ or set SYSTEM_PYTHON variable)
	$(SYSTEM_PYTHON) -m venv $(DOCS_VENV)
	$(DOCS_VENV)/bin/pip install -r docs/requirements.txt
	touch $@

docs-build: $(DOCS_VENV)/bin/mkdocs
	$(DOCS_VENV)/bin/mkdocs build --strict --config-file docs/mkdocs.yml

# Needs a running `phenix ui` built with VITE_AUTH=disabled, at E2E_BASE_URL,
# and Playwright's Chromium (see src/js/e2e/docs-screenshots/README.md).
docs-screenshots:
	cd src/js/e2e && npm ci && npm run docs-screenshots

docs-serve: $(DOCS_VENV)/bin/mkdocs
	$(DOCS_VENV)/bin/mkdocs serve --config-file docs/mkdocs.yml --dev-addr 127.0.0.1:$(DOCS_PORT)

ui:
	$(MAKE) -C src/js dist/index.html

# SKIP_UI=1 reuses an existing src/js/dist; SKIP_API_DOCS=1 skips rendering
# the API reference, which needs Node.js and network access the first time.
bin/phenix: generate-go $(if $(SKIP_UI),,ui) $(if $(SKIP_API_DOCS),,api-docs)
	$(call check-command,go,$(INSTALL_HINT_GO))
	cp -a src/js/dist/* src/go/web/public
	$(MAKE) -C src/go phenix
	mkdir -p bin
	cp src/go/bin/phenix bin/phenix

examples: generate-go
	$(MAKE) -C examples all

example-go: generate-go
	$(MAKE) -C examples example-go

example-python:
	$(MAKE) -C examples example-python

run-examples: generate-go
	$(MAKE) -C examples run

help-all: help
	@echo ""
	@echo "----------------------------------------------------------------"
	@echo "src/go targets:"
	@$(MAKE) -C src/go help
	@echo ""
	@echo "----------------------------------------------------------------"
	@echo "src/js targets:"
	@$(MAKE) -C src/js help
	@echo ""
	@echo "----------------------------------------------------------------"
	@echo "src/python targets:"
	@$(MAKE) -C src/python help
	@echo ""
	@echo "----------------------------------------------------------------"
	@echo "examples targets:"
	@$(MAKE) -C examples help

version:
	@echo "Tools Versions:"
	@echo "----------------------------------------------------------------"
	@printf "Go:         " && (go version 2>/dev/null || echo "Not installed")
	@printf "Python:     " && (python3 --version 2>/dev/null || echo "Not installed")
	@printf "Node:       " && (node --version 2>/dev/null || echo "Not installed")
	@printf "NPM:        " && (npm --version 2>/dev/null || echo "Not installed")
	@printf "Protoc:     " && (protoc --version 2>/dev/null || echo "Not installed")
	@printf "Docker:     " && (docker --version 2>/dev/null || echo "Not installed")
