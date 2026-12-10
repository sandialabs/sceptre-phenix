# Example apps

Read the root [`AGENTS.md`](../AGENTS.md) first: its Rules section has the
contract of a phēnix app (the stage argument, stdin, stdout, and stderr).
This file applies to work under `examples/`.

`go/` and `python/` are reference implementations of a phēnix app. Keep each
one a clear example of the production app contract. Do not add behavior that
only an example has, or that differs from the platform.

## Commands

`make -C examples help` lists the targets. It does not tell you these:

- The Python targets make `examples/.venv` and install `phenix-apps` from
  GitHub (`python/requirements.txt`). `SYSTEM_PYTHON` selects the Python, as
  in the root file.
- `example-go` runs `go mod tidy`, which can change `go/go.mod` and
  `go/go.sum`.
- No target here lints or formats. Run `make lint` or `make check` from the
  repository root.

## Conventions

- Go logs with `log/slog`. Python logs with `phenix_apps.common.logger`.
- A Go test of arguments, streams, or exit codes runs the test binary again
  as a subprocess, as `TestPanicRecovery` in `go/main_test.go` does.
- A Python test mocks `sys.stdin` and reads the logs from captured stderr.
- When the behavior or the workflow of an example changes, update `README.md`
  and `TUTORIAL.md` in this directory.
