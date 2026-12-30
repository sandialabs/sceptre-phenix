# Example apps

Read the root [`AGENTS.md`](../AGENTS.md) first. The contract of a phēnix app
is in [User Apps](../docs/content/apps.md#user-apps). This file applies to
work under `examples/`.

`go/` is a reference implementation of a phēnix app. The tutorial uses the
`protonuke` app in [`src/python/`](../src/python/) as the Python example. Keep
`go/` a clear example of the production app contract. Do not add behavior that
only the example has, or that differs from the platform.

## Commands

`make -C examples help` lists the targets. It does not tell you these:

- `example-go` runs `go mod tidy`, which can change `go/go.mod` and
  `go/go.sum`.
- No target here lints or formats. Run `make lint` or `make check` from the
  repository root.

## Conventions

- The example logs with `log/slog`.
- A test of arguments, streams, or exit codes runs the test binary again
  as a subprocess, as `TestPanicRecovery` in `go/main_test.go` does.
- When the behavior or the workflow of the example or of the `protonuke` app
  changes, update `README.md` and `TUTORIAL.md` in this directory.
