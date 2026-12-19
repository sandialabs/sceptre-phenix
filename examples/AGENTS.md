# Example App Instructions

Read root [`AGENTS.md`](../AGENTS.md) first, especially its app lifecycle and
stdout/stderr contracts. These rules apply under `examples/`.

## Scope

`go/` and `python/` are runnable reference implementations of phēnix apps.
Changes must remain clear examples of the production app contract, not introduce
example-only behavior that contradicts the platform.

## Setup and Commands

Python requires 3.12+. `make -C examples install-dev` creates `examples/.venv`;
set `SYSTEM_PYTHON` when the default interpreter is older. It installs
`phenix-apps` from [`src/python/`](../src/python/) in editable mode, so the
example always uses the apps package of the same commit.

| Purpose | Command |
|---|---|
| Build and test Go example | `make -C examples example-go` |
| Compile and test Python example | `make -C examples example-python` |
| Test both | `make -C examples test` |
| Checks as CI runs them | `make check` from the repository root |
| Lint and format with fixes | `make lint` from the repository root |
| Run with sample input | `make -C examples run-go` / `run-python` |

## Conventions and Tests

- Go uses `gofmt`, `golangci-lint`, `log/slog`, and JSON logs on stderr.
- Python uses Ruff (the `ruff-format` and `ruff-check` hooks in `prek.toml`, with
  `examples/pyproject.toml`) and `phenix_apps.common.logger`.
- Keep stdout exclusively for the resulting experiment JSON.
- Go tests use the subprocess pattern for arguments, streams, and exit codes.
- Python tests mock stdin and capture structured stderr.
- Update `README.md` and `TUTORIAL.md` when example behavior or workflows
  change.

`.github/workflows/ci.yml` builds/tests the Go example with Go 1.24, and
`.github/workflows/examples.yml` tests the Python example with Python 3.12. Keep workflow versions, dependencies, and Make targets aligned.
