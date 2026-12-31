## phēnix

[![Package Build Status](https://github.com/sandialabs/sceptre-phenix/actions/workflows/packages.yml/badge.svg?branch=main)](https://github.com/sandialabs/sceptre-phenix/actions/workflows/packages.yml)
[![License](https://img.shields.io/badge/License-GPLv3-blue.svg)](LICENSE)

phēnix is an automated experimentation, emulation, and orchestration platform.

## 📖 Overview

phēnix provides a framework for defining, deploying, and managing complex cyber experiments. It orchestrates virtual machines, networks, and applications to create realistic emulation environments.

> [!NOTE]
> For full documentation, visit [phenix.sceptre.dev](https://phenix.sceptre.dev).
> The documentation source lives in [`docs/`](docs/); see
> [Contributing](.github/CONTRIBUTING.md#documentation) to build and preview it locally.

## 🚀 Getting Started

### Prerequisites

* Linux environment (Ubuntu 24.04+ recommended)
* Docker & Docker Compose

### Running with Docker (Preferred)

The easiest way to get phēnix running is using Docker.

> [!TIP]
> You can skip building locally by pulling the latest image from the container registry:
>
> ```bash
> docker pull ghcr.io/sandialabs/sceptre-phenix/phenix:main
> ```

> [!IMPORTANT]
> currently the main image available on GHCR defaults to having UI authentication disabled. If you want to enable authentication, you'll need to build the image yourself, setting the PHENIX_WEB_AUTH=enabled Docker build argument. See [issue #4](https://github.com/sandialabs/sceptre-phenix/issues/4) for additional details.

To build the phēnix container image from source (does not require installing local dependencies):

```bash
make docker
```

The compose file checks the `phenix` container's health with `phenix healthcheck`, which probes the server's `/healthz` endpoint; `docker exec phenix phenix healthcheck --ready` also checks minimega, the store and free disk space. See [Health Checks](https://phenix.sceptre.dev/latest/health/).

To check the configuration without the server, run `docker exec phenix phenix doctor`. `phenix doctor --report` prints the same result with host names and secrets replaced, ready to paste into a bug report. See [Checking the Configuration](https://phenix.sceptre.dev/latest/doctor/).

### Native Installation (.deb)

As an alternative to running phēnix using Docker, you can build a native Debian package (`.deb`) which installs the binaries and dependencies directly onto your system.

```bash
./scripts/build-deb.sh
```

Once the build is complete, you can install the generated package:

```bash
sudo apt install ./build/deb/phenix_<version>_amd64.deb
```

Each [GitHub release](https://github.com/sandialabs/sceptre-phenix/releases) also attaches the `.deb` and SPDX JSON software bills of materials (SBOMs) of it and of the phenix and JIT UI container images. The Debian package is for amd64 only. On arm64, run phēnix from the container image.

### Shell Completion

phēnix supports shell completion (tab-completion) for Bash, Zsh, Fish, and PowerShell.

> [!IMPORTANT]
> **Docker Users:** If you are running phēnix via Docker, standard shell aliases (e.g., `alias phenix='docker exec ...'`) will break completion due to TTY allocation issues. You **must** install the wrapper script:
>
> ```bash
> # This command installs the `scripts/phenix-wrapper.sh` script to /usr/local/bin/phenix.
> make install-wrapper
> ```

Once the wrapper is installed (and any existing aliases removed), enable completion by sourcing the script in your shell profile (e.g., `~/.bashrc` or `~/.zshrc`):

```bash
# Bash (requires the bash-completion package)
source <(phenix completion bash)

# Zsh (load compinit first, e.g. `autoload -U compinit && compinit`)
source <(phenix completion zsh)
```

### Deploy a Topology Directory

`phenix workflow apply` deploys a topology directory through the running `phenix ui` server's unix socket. The directory can hold `phenix-configs/` (topology, scenario and other configs), `phenix-injects/` (files to inject into VMs, copied to `/phenix/injects/<name>`) and `phenix.yml` (the workflow config, which creates, updates or restarts the experiment). `<name>` is the directory's name unless `-b` sets it, and `${BRANCH_NAME}` in the configs expands to it. The server dry-runs every config and the workflow config before anything changes:

```bash
# Validate everything and log the plan; change nothing
phenix workflow apply /phenix/topologies/helloworld -n

# Deploy it; a bare name is looked up under base-dir.topologies
phenix workflow apply helloworld

# Allow restarting the experiment if it's already running
phenix workflow apply helloworld -f

# Set variables for the ${NAME} placeholders in the configs. -e overrides site.env
phenix workflow apply helloworld -e MEMORY=4096 --env-file site.env

# Set one config field for this run without editing the files
phenix workflow apply helloworld --set 'spec.nodes[general.hostname=plc1].hardware.memory=4096'

# Print the configs with the variables filled in, and send nothing
phenix workflow render helloworld -e MEMORY=4096

# Delete the experiment and the injects of the branch name helloworld; -f stops it first
phenix workflow delete helloworld -f

# Also delete the configs that the apply stored
phenix workflow delete helloworld --configs

# Docker Compose: the socket is inside the phenix container
docker exec phenix phenix workflow apply /phenix/topologies/helloworld -f
```

See [Workflow](https://phenix.sceptre.dev/latest/workflow/) for the directory layout, the variables, the `phenix.yml` reference, more examples and the REST API.

### Capture Experiment Traffic

An experiment capture records the traffic of a running experiment on all of its hosts into one file on the head node. It needs a minimega build with experiment captures on every node:

```bash
# Capture all VLANs of exp1. The command prints the capture ID.
phenix experiment capture start exp1

# Show the captures, their counters and the Open vSwitch mirror budget
phenix experiment capture list exp1

# Stop capture 1. The file stays in the experiment's files directory.
phenix experiment capture stop exp1 1
```

See [Experiment Packet Captures](https://phenix.sceptre.dev/latest/packet-captures/) for the options, the web UI, the REST API and the limits.

### Record a VM Console

A recording saves the screen, and the key presses and pointer events, of a VM's console as experiment files.

```bash
# Record the screen, and the keyboard and mouse, of web. The command prints the files.
phenix vm record start exp1 web

# Stop both recordings. The files stay in the experiment's files directory.
phenix vm record stop exp1 web

# List the recordings and the running replays of exp1
phenix vm record list exp1

# Copy a recording file into the experiment's files
phenix vm record upload exp1 login.kb

# Replay a keyboard recording on web and db
phenix vm replay start exp1 recordings/web-20260929-153012.kb web db
```

See [Record and Replay the Console](https://phenix.sceptre.dev/latest/vms/#record-and-replay-the-console) for the web UI.

### Inspect a Topology

Show what phēnix derives from a stored topology, without starting an experiment:

```bash
# The layer-2 segments: interfaces grouped by bridge and VLAN
phenix topology network-segments water-plant

# The VMs an experiment of the topology launches in minimega
phenix topology launchable-vm-names water-plant

# The same data as GET /topologies/{topo}/network-segments
phenix topology network-segments water-plant -o json
```

See [phenix topology](https://phenix.sceptre.dev/latest/cli/topology/) for the output and the REST API.

## 🤖 AI Agents

The [`skills/`](skills/) directory has two [agent skills](https://agentskills.io), `phenix` and `phenix-image`, that teach an AI coding agent to use phēnix. Install them with the GitHub CLI (2.90 or later), for Claude Code or another agent:

```bash
gh skill install sandialabs/sceptre-phenix phenix --agent claude-code --scope user
gh skill install sandialabs/sceptre-phenix phenix-image --agent claude-code --scope user
```

Or install both as a Claude Code plugin:

```text
/plugin install phenix --marketplace sandialabs/sceptre-phenix
```

[AI Agents](https://phenix.sceptre.dev/latest/ai-agents/) in the documentation has the other ways to install, how to match the skills to your phēnix version, and how to give an agent safe access.

## 🛠️ Local Development

If you wish to build and run the services locally without Docker, follow these steps.

### Prerequisites

* Go 1.24+ (for core development)
* Python 3.12+ (for app development)
* Node.js 24+ & npm (for UI development)
* Protoc 3.12+ (for Protocol Buffers generation)

To install the required system packages on Ubuntu:

```bash
sudo apt update
sudo apt install -y protobuf-compiler python3 python3-pip python3-venv
```

For Go 1.24+, follow the [official installation instructions](https://go.dev/doc/install).

For Node.js, the simplest way to get (and stay on) the right version is
[nvm](https://github.com/nvm-sh/nvm):

```bash
curl -o- https://raw.githubusercontent.com/nvm-sh/nvm/v0.40.3/install.sh | bash
nvm install 24
```

The UI source tree has a `.nvmrc`, so `nvm use` (or `nvm install`) run from
`src/js` selects the correct Node version automatically. UI dependencies are
installed with `npm ci` from `src/js` (one-off tools like `prettier` can be
run with `npx` without a global install).

On older Ubuntu releases (<24.04), Python 3.12+ will need to be manually installed and pointed to with `SYSTEM_PYTHON`:

```shell
sudo apt install -y software-properties-common
sudo add-apt-repository -y ppa:deadsnakes/ppa
sudo apt install python3.12 python3.12-venv

SYSTEM_PYTHON=/usr/bin/python3.12 make install-dev
```

### Development Container

`.devcontainer/` provides a Linux environment with these prerequisites and the
host Docker socket mounted. Open the repository in VS Code and run
**Dev Containers: Reopen in Container**. See
[`.devcontainer/README.md`](.devcontainer/README.md) for what works inside it
and what does not.

### Makefile

We use a `Makefile` to standardize development tasks. Run `make help` to see all available targets.

```bash
# Development
make all         # Run all tools (lint, test, build examples)
make check       # Run linters without fixing (for CI)
make check-generated # Check that `make generate` is reproducible and does not change tracked files
make dev         # Run phenix ui on 127.0.0.1:3000 with its state in .dev/
make generate    # Generate Go code (protobuf, mocks, RBAC policy), JSON Schemas and the API reference
make api-docs    # Render the API reference served at /docs/ (src/go/web/public/docs/index.html)
make lint        # Run linters and formatters, fixing issues in place
make test        # Run unit tests

# Build
make build       # Build the UI, the API reference and the main phenix binary for the host
make deb         # Build the phenix .deb package
make docker      # Build the phenix docker image
make tunneler    # Build phenix-tunneler binaries

# Installation
make install-dev # Install development and build dependencies

# Cleanup
make clean       # Clean build artifacts
```

The `phenix-tunneler serve` command can provide a local web interface for
listing and managing listeners. It is disabled by default; enable it with
`--web-listen 127.0.0.1:8080`. The address can be changed with that option.

### Build

To build the phēnix core services locally:

```bash
git clone https://github.com/sandialabs/sceptre-phenix.git
cd sceptre-phenix
make build
```

`make build` also renders the API reference that `bin/phenix` serves at
`/docs/`. That step runs the Redocly CLI with `npx` (its version is pinned in
`scripts/api-docs.sh`), so it needs network access the first time. To build
offline, skip it with `SKIP_API_DOCS=1`. `SKIP_UI=1` reuses an existing UI
build in `src/js/dist`.

```bash
make build SKIP_API_DOCS=1 SKIP_UI=1
```

`make build` builds `bin/phenix` for the host platform. Set `GOOS` and
`GOARCH` to cross-compile, for example for a Linux server:

```bash
make build GOOS=linux GOARCH=amd64
```

### Run the Backend Locally

`make dev` builds phēnix for the host and runs `phenix ui` on
`127.0.0.1:3000`, the backend that the Vite development server in `src/js`
proxies to. It keeps the config file, the BoltDB store, the log, the unix
socket and the phēnix and minimega base directories in `.dev/`. It needs no
`/phenix` directory, and it does not touch `~/.config/phenix` or
`~/phenix_logs`.
Delete `.dev/` to start again.

```bash
make dev
cd src/js && npm run dev   # in a second terminal
```

Set `DEV_ENDPOINT` to listen on another address and `DEV_DIR` to keep the
state in another directory. Vite serves the UI, so `make dev` does not bundle
it into the binary; `make dev DEV_SKIP_UI=` builds and bundles it.

### Developing on macOS

phēnix builds and runs on macOS, so most development needs no Linux machine.
Go builds and tests, code generation, prek, the web UI, Vitest, the REST API
and the Playwright smoke tests work on macOS. Experiments, VM operations,
`phenix image` builds and the `E2E_LIFECYCLE=1` Playwright suites need
minimega and KVM. Docker Desktop on macOS does not give containers
`/dev/kvm`, so run those on a Linux host with KVM.

Install the tools with Homebrew. `node@24` is keg-only, so put its `bin`
directory on `PATH`. The `python3` of macOS is too old, so point
`SYSTEM_PYTHON` at Python 3.12:

```bash
brew install go protobuf node@24 python@3.12
export PATH="$(brew --prefix node@24)/bin:$PATH"
SYSTEM_PYTHON=python3.12 make install-dev
```

## Logging & Configuration

phēnix features a centralized, structured, and dynamic logging system. This system aggregates logs from the core daemon, internal Go services, and external Python/Go user applications into a unified stream that can be routed to files, the console, and the web UI.

### 🏗️ Architecture

The logging architecture is designed to be **centralized**. The phēnix core acts as the aggregator.

```mermaid
graph TD
    subgraph "phēnix core"
        Core[phēnix Daemon]
        Plog[plog Package]
        FileLog[File Logger]
        ConsoleLog[Console Logger]
        UILog[UI Logger]
        Config[Viper Config]
    end

    subgraph "Go Apps (e.g. ovs-patch)"
        GoApp[Go Application]
        GoSlog[slog JSON Handler]
    end

    subgraph "Python Apps (e.g. scale)"
        PyApp[Python Application]
        PyLog[Python Logger]
        PySink[phēnix Stderr Sink]
    end

    Config -->|Watches config.yaml| Plog
    Core -->|Uses| Plog

    Plog -->|Write JSON/Text| FileLog
    Plog -->|Write Text| ConsoleLog
    Plog -->|Publish| UILog

    GoApp -->|Log| GoSlog
    GoSlog -->|JSON via Stderr| Core

    PyApp -->|Log| PyLog
    PyLog -->|Log| PySink
    PySink -->|JSON via Stderr| Core

    Core -->|ProcessStderrLogs| Plog
```

### ⚙️ Configuration

Logging settings are managed via the `phenix settings` command, which modifies the `config.yaml` file. Changes are applied **dynamically** (hot-swapped) without restarting the service.

#### Settings Reference

| Setting Key | Environment Variable | Default | Description |
| :--- | :--- | :--- | :--- |
| `experiment.disk-check` | `PHENIX_EXPERIMENT_DISK_CHECK` | `error` | What a start does when a VM disk image or CD-ROM image is missing, or its backing chain is broken: `error` refuses the start, `warn` starts with a warning, and `off` does not check. |
| `log.level` | `PHENIX_LOG_LEVEL` | `info` | Global log verbosity (`debug`, `info`, `warn`, `error`). |
| `color` | `PHENIX_COLOR` | `auto` | When phēnix colors its output: statuses in tables, `phenix doctor` rows, warnings and errors. `auto` colors only a terminal, and not when `NO_COLOR` is set or `TERM` is `dumb`. `on` and `off` ignore both variables. JSON and YAML output never have color. phēnix refuses another value. |
| `log.console` | `PHENIX_LOG_CONSOLE` | `stderr` | Destination for console logs (`stderr`, `stdout`, or a file path). Uses **Text/Human-Readable** format. Note: Setting this to a file path will prevent console logs from appearing in `docker logs`. |
| `log.system.path` | `PHENIX_LOG_SYSTEM_PATH` | `/var/log/phenix/phenix.log` | Path to the persistent system log file (used by UI). Uses **JSON** format. This is independent of `log.console` and is always active. |
| `log.system.max-size` | `PHENIX_LOG_SYSTEM_MAX_SIZE` | `100` | Max size in MB before rotation. |
| `log.system.max-backups` | `PHENIX_LOG_SYSTEM_MAX_BACKUPS` | `3` | Number of old log files to retain. |
| `log.system.max-age` | `PHENIX_LOG_SYSTEM_MAX_AGE` | `90` | Max age in days to retain old logs. |
| `ui.logs.level` | `PHENIX_UI_LOGS_LEVEL` | `""` | Log level for the web UI stream (defaults to `log.level`). |
| `minimega.read-connections` | `PHENIX_MINIMEGA_READ_CONNECTIONS` | `16` | Maximum number of read-only commands that phēnix sends to minimega at the same time, from 3 to 64. A change applies at once. |
| `ui.logs.minimega-path` | `PHENIX_UI_LOGS_MINIMEGA_PATH` | `""` | Path to the minimega log file to display in the UI and offer for download on the Logs page. **(Restart Required)** |
| `ui.netflow.max-size` | `PHENIX_UI_NETFLOW_MAX_SIZE` | `100` | Maximum size in megabytes of each recorded netflow capture; `0` does not record captures. **(Restart Required)** |
| `ui.captures.max-size` | `PHENIX_UI_CAPTURES_MAX_SIZE` | `10240` | Maximum size in megabytes of each packet capture file that minimega writes; `0` sets no limit. **(Restart Required)** |
| `ui.recordings.max-size` | `PHENIX_UI_RECORDINGS_MAX_SIZE` | `10240` | Maximum size in megabytes of each VNC screen recording that minimega writes, and of each recording file that a user uploads; `0` sets no limit. **(Restart Required)** |
| `base-dir.injects` | `PHENIX_BASE_DIR_INJECTS` | `<base-dir.phenix>/injects` | Directory that `phenix workflow apply` stages a topology directory's `phenix-injects/` into, as `<base-dir.injects>/<name>`, and that `phenix workflow delete` removes it from. The `phenix ui` server's value is used unless `--base-dir.injects` is given. Use an absolute path. **(Restart Required)** |
| `base-dir.topologies` | `PHENIX_BASE_DIR_TOPOLOGIES` | `<base-dir.phenix>/topologies` | Directory where `phenix workflow apply NAME` looks for `NAME` when it isn't an existing path. Use an absolute path. |
| `base-dir.builder-templates` | `PHENIX_BASE_DIR_BUILDER_TEMPLATES` | `<base-dir.phenix>/builder/templates` | Directory of Builder node template files that `phenix ui` reads at start as read-only server collections. Use an absolute path. **(Restart Required)** |

#### Configuration Precedence

phēnix resolves each setting in the following order (highest to lowest):

1. **Command Line Flags**: Arguments passed directly to the binary (e.g., `phenix ui --log.level=debug`).
2. **Environment Variables**: Variables like `PHENIX_LOG_LEVEL`.
3. **Config File**: Settings defined in `config.yaml` (managed via `phenix settings set`).
4. **Defaults**: Internal application defaults.

> [!NOTE]
> An environment variable, such as one set in Docker Compose, overrides a value that `phenix settings set` writes to the config file. Unset the variable to use the file's value; `phenix doctor` warns about each such override.

#### Managing Settings

> [!TIP]
> Use `phenix settings set` to change configuration on the fly.

```bash
# View all current runtime settings
phenix settings list

# Change log level to debug
phenix settings set log.level debug

# Revert a setting to default
phenix settings unset log.level

# Reset all settings (deletes the config file)
phenix settings unset --all
```

### 👨‍💻 Developer Guide

> [!TIP]
> Check out the [Example Applications](examples/README.md) for complete, runnable reference implementations in Go and Python.

#### The Logging Contract

All applications (Go or Python) running under phēnix must adhere to the following contract to ensure their logs are correctly parsed and displayed in the UI:

1. **Output**: Logs must be written to `stderr`.
2. **Format**: Logs must be single-line **JSON** objects.
3. **Required Fields**:
    * `level`: `DEBUG`, `INFO`, `WARN`, `ERROR`
    * `msg`: The log message string.
    * `time`: Timestamp (RFC3339 or similar).
4. **Optional Fields**:
    * `traceback`: For exceptions/panics (string).

#### Python Apps

Use the `phenix_apps.common.logger`. It is pre-configured to output JSON to stderr.

> [!IMPORTANT]
> For fatal errors, **raise an exception** (e.g., `ValueError`, `RuntimeError`) instead of calling `sys.exit(1)`. The `AppBase` class wraps execution in a try/except block and will automatically catch the exception, log the traceback as structured JSON, and exit cleanly.

```python
from phenix_apps.common.logger import logger

def my_func():
    try:
        logger.bind(custom_field="value").info("Starting operation")
        # ... code ...
    except Exception:
        # Automatically captures traceback and formats as JSON
        logger.exception("Operation failed")
```

#### Go Apps

Use `log/slog` with a JSON handler.

```go
import (
    "log/slog"
    "os"
)

func main() {
    logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
    slog.SetDefault(logger)

    slog.Info("Application started", "app", "my-app")
}
```

#### phēnix Core

Use the `phenix/util/plog` package.

```go
import "phenix/util/plog"

func MyFunc() {
    // Always provide a LogType enum
    plog.Info(plog.TypeSystem, "System initialized", "version", "1.0")
}
```

Web handlers log security-relevant actions (capture access, consoles, disk
changes, file deletion, ...) as `AUDIT` records with ECS fields through
`phenix/web/audit`. These always reach the system log file, whatever
`log.level` is; see [Audit Events](docs/content/logging.md#audit-events).

### 🧠 Decision Log

| Decision | Reasoning |
| :--- | :--- |
| **Wrapper (`plog`)** | We needed to enforce the `LogType` field for UI filtering and handle multiplexing to files/sockets, which raw `slog` doesn't do out-of-the-box. |
| **JSON on Stderr** | `stderr` is the standard channel for container/process logs. JSON allows the core to parse, filter, and reformat logs from child processes without complex regex. |
| **Viper + fsnotify** | Allows for "hot-swapping" configuration (like log levels) without restarting the daemon, critical for debugging live experiments. |
| **`settings` vs `settings db`** | Separated the legacy BoltDB settings (business logic) from the new runtime configuration (system behavior) to avoid confusion. |

### ⚠️ Gotchas & Troubleshooting

* **Do NOT delete `config.yaml`**: If you delete the config file while `phenix ui` is running, its file watcher stops until `phenix ui` restarts. `phenix settings unset --all` also deletes the file, so on a running server, unset each setting with `phenix settings unset <key>`.
* **Tracebacks**: In Python, standard `print(e)` or `traceback.print_exc()` writes raw text to stderr, which breaks the JSON parser. Always use `logger.exception()`.
* **Timestamps**: Ensure timestamps are consistent. The core now enforces `2006-01-02 15:04:05.000` format for file logs for easier reading.

### 🌐 HTTP Request Logging

To view detailed HTTP request logs (method, path, status, duration), start the UI with the `--log-requests` flag

## 🤝 Contributing

Please refer to [CONTRIBUTING.md](.github/CONTRIBUTING.md) for details on our code of conduct, and the process for submitting pull requests.

## 📄 License

This project is licensed under the terms of the [LICENSE](LICENSE) file.
