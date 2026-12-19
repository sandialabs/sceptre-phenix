# Python Instructions

Read the root [`AGENTS.md`](../../AGENTS.md) first, including its shared runtime
contracts. These rules apply to all work under `src/python/`.

`src/python/` is the Python package `phenix-apps` (import name `phenix_apps`).
It holds most official apps, the `single-node` scheduler, shared helpers, Scale
plugins, SCORCH components, and an auto-loaded pytest plugin. The Go `mirror`
app is in [`src/go/cmd/phenix-app-mirror/`](../go/cmd/phenix-app-mirror/), and
[`src/go/AGENTS.md`](../go/AGENTS.md) covers it.

The core runs apps from `src/go/app/`. The user docs for apps and SCORCH are
[`docs/content/apps.md`](../../docs/content/apps.md) and
[`docs/content/scorch.md`](../../docs/content/scorch.md).

## Runtime Contracts

Every production app follows the app contract in the root `AGENTS.md`.
Progress, diagnostics, and debug output on stdout corrupt the experiment JSON
stream. Every production app must also:

1. Write newline-delimited structured JSON logs to stderr, or to the path in
   `PHENIX_LOG_FILE`.
2. Exit nonzero after surfacing invalid input or an operational failure.

JSON is the core-facing interchange format. Python `AppBase` also accepts YAML,
but only for local dry runs.

SCORCH components and schedulers use different argument shapes; see
[Component Contracts](#component-contracts).

## Source Map

- `pyproject.toml`: the source of truth for metadata, dependencies, console
  scripts, Scale plugin entry points, pytest plugin registration, Ruff, vulture, mypy,
  and package data.
- `phenix_apps/apps/__init__.py`: `AppBase`, the lifecycle, and the experiment,
  topology-mutation, and template-rendering helpers.
- `phenix_apps/apps/<app>/`: one app each, with `__main__.py`, templates, tests,
  and usually a `README.md`. Read that `README.md` before changing the app.
- `phenix_apps/apps/scale/`: the Scale app, `interface.py`, `registry.py`,
  built-in plugins, and colocated tests. Read
  [`apps/scale/README.md`](phenix_apps/apps/scale/README.md) before changing the
  app or any plugin.
- `phenix_apps/apps/scorch/`: `ComponentBase` in `app.py` plus one directory per
  SCORCH component, each with its own `README.md`.
- `phenix_apps/common/`: shared settings, structured logging, minimega helpers,
  pydantic metadata validation, and error types. Reuse these instead of
  re-implementing protocol or command handling. `common/base.py` holds
  `ExperimentBase`, the topology lookups and `mm` connection that `AppBase` and
  `ComponentBase` share.
- `phenix_apps/schedulers/`: `SchedulerBase` and the `single-node` scheduler.
- `phenix_apps/testing/`: the auto-loaded pytest plugin. See its
  [`README.md`](phenix_apps/testing/README.md).
- `app_migration_guide.md`: the `AppBase` authoring pattern; update it when that
  pattern changes.

## Component Contracts

### Apps

Subclass `AppBase`, implement only the stage methods the app needs, and use the
standard entry point:

```python
from .app import MyApp


def main():
    MyApp.main("my-app")
```

Raise a specific exception instead of calling `sys.exit()` or swallowing an
error; `AppBase.execute_stage()` records the traceback and exits nonzero. Use
`from phenix_apps.common.logger import logger`; never configure an independent
logger.

### SCORCH Components

Components subclass `ComponentBase`, use the stages `configure`, `start`,
`stop`, and `cleanup`, and take five positional arguments:

```text
<stage> <component_name> <run_id> <current_loop> <current_loop_count>
```

They read experiment JSON from stdin and write a status artifact below the
SCORCH run directory. Raise exceptions from component logic so
`ComponentBase.execute_stage()` can capture logs, write the status file, and
report the failure. Use the shared logger and do not replace streams outside the
base class. Register each component's console script in `pyproject.toml`.

Describe new or reworked component metadata as a pydantic model and set it as
the class's `metadata_model`; `execute_stage()` then parses it into
`self.config` and reports every bad field at once. Use `self.config` directly
rather than copying its fields onto the component. `metadata_model` is opt-in:
a component without one, including out-of-tree components, reads the raw
`self.metadata` Box as before, and the base never assigns its `config`. The
validation helpers and the shared field types (`Name`, `Token`, `Args`,
`FilterExpr`, `Seconds`, `Hostname`, `Interface`, `FilePath`) live in
`common/metadata.py`, re-exported from `scorch/app.py`; use them for
every hostname, interface and path. An `AppBase` app has no `metadata_model`
hook: it calls `parse_metadata(Model, self.metadata, self.name, "app")` in
`__init__` (see `apps/harden/`). `Token` and `Args` are plain-character
allowlists, safe in a minimega command or a `bash -c '...'`; `FilterExpr` also
takes the `( ) [ ] ! & | < >` of a tcpdump filter, so only pass it to a program
as arguments, never to a shell.

Type metadata strictly: `bool` for flags, `AnyHttpUrl` for URLs, IP types for
addresses, constrained strings for names and paths. A wrong type or malformed
value fails, even in a field that is not used yet; do not coerce or fall back
with a warning. Nested blocks subclass `MetadataBlock`, so only an unknown key
(a likely typo) warns. Make fixed numbers (timeouts, offsets) fields with the
old value as the default instead of module constants.

A component README is for the person configuring an experiment, and short:
what it does, what it produces, what it needs first, a field table with real
defaults, examples, troubleshooting (real error text and the fix), and
Limitations. Do not explain the validation mechanics or repeat what a table or
example shows; point to `phenix-scorch-validate` for checking a config. Keep
the README's existing title. When a change adds, removes or rewords a log
message or error, update the README's troubleshooting table to match. Test the
examples with `phenix_apps.testing.readme`.

The docs site shows each app and component README: a page in
`docs/content/apps/` or `docs/content/scorch/` includes the file. For a new
README, add that page, its `nav` entry in `docs/mkdocs.yml`, and a row in the
table of `docs/content/apps.md` or `docs/content/scorch.md`. Python-Markdown
renders the page, so put a blank line before each list and indent a nested
list by four spaces. If the README has no level 1 heading, put one in the
page above the include line.

### Scale Plugins

Plugins subclass `ScalePlugin` from `phenix_apps/apps/scale/interface.py`,
implement every abstract method, validate profile data in `validate_profile`,
and register with the `@register_plugin(name, version)` decorator from
`phenix_apps/apps/scale/registry.py`.
Add the package to the `phenix.scale.plugins` entry-point group in
`pyproject.toml` so installed packages discover it. Keep versions semantic, mark
superseded versions `deprecated=True`, document profile fields, and test
registry, validation, configure, and post-start behavior.

### Schedulers

Schedulers take no positional arguments, read experiment JSON from stdin, update
scheduling fields, and write only the resulting JSON to stdout. Extend
`SchedulerBase` and register the console script in `pyproject.toml`.

## Bundled Runtime Data

The SCEPTRE app ships configuration tables and the MyDesigner template tree;
Ignition ships a Jython 2.7 template tree; SCORCH ships scripts and binary
payloads. Treat all of it as runtime package data.

- `phenix_apps/apps/ignition/templates/` is Jython 2.7 and is excluded from
  Ruff and vulture. Do not modernize it to Python 3 syntax.
- Do not reformat, regenerate, or replace bundled third-party or binary assets
  unless the task explicitly targets them.
- When adding a runtime file, add it to `[tool.setuptools.package-data]` in
  `pyproject.toml` and confirm the built wheel contains it.

## Setup and Commands

Requirements: Python 3.12+ with pip 23+, and GNU Make. Use a virtual
environment so the editable install stays isolated. From `src/python/`:

```bash
python3.12 -m venv .venv && source .venv/bin/activate
python -m pip install --upgrade pip
make install-dev   # editable install with dev extras; needs network
```

Run from `src/python/`:

| Purpose | Command |
|---|---|
| All tests | `make test` |
| One test file or node | `make test TEST=phenix_apps/apps/scale/tests/test_registry.py` |
| Coverage | `make coverage` |
| Non-fixing lint (ruff, codespell, vulture, mypy) | `make check` |
| Format or fixing lint | `make format`, `make lint` |
| Editable install, with dev extras | `make install`, `make install-dev` |
| Remove build, test, and lint artifacts | `make clean` |

`format`, `lint`, and `all` mutate files; review the diff afterwards. `all`
runs `format`, `lint`, and `test`.

Dry-run an app locally:

```bash
make dry-run APP=scale STAGE=configure \
  INPUT=phenix_apps/apps/scale/plugins/wind_turbine/tests/test_wind_turbine_input.yaml
```

The target sets `PHENIX_LOG_FILE=""` and `PHENIX_LOG_LEVEL=debug`, appends
`--dry-run`, and pipes `INPUT` into `phenix-app-$(APP)`. It defaults to
`APP=scale` and `STAGE=post-start`, and rejects an invalid stage or a missing
input file.

## Validation

`make check && make test` is the non-mutating pre-PR sweep. Prose changes
should also pass `codespell --config ../../.codespellrc <file>`. There is no
coverage threshold.

## Testing

- Tests are colocated in a `tests/` directory below the implementation.
- For `AppBase` subclasses, prefer `@pytest.mark.app_class(cls=MyApp)` with the
  auto-loaded `mock_app` fixture. `cls` must be a keyword argument. Apply it
  module-wide with `pytestmark`.
- `mock_app` bypasses `__init__` and replaces every public `AppBase` method,
  including those inherited from `ExperimentBase` (`extract_*`, `require_node`,
  `get_annotation`, `mm_init`, `add_*`, `is_*`, `render`), with mocks. Set
  app-specific attributes in the test yourself.
- Use `real_methods=[...]` only for base methods whose real behavior is under
  test. Use `build_mock_app()` directly for non-marker flows.
- Golden files under the SCEPTRE app are intentional compatibility fixtures.
  Regenerate with `PHENIX_UPDATE_GOLDEN=1` only when the expected behavior
  changed, then review the full diff.

## Conventions

- Follow the root `.editorconfig`: four spaces by default, two spaces for YAML,
  LF endings, and an 88-character Python line target. `.ps1` and `.bat` files
  use CRLF; `phenix_apps/apps/scorch/opcexport/` ships one, so do not normalize
  its endings.
- Do not commit `python-*-amd64.exe` or `opc_pip_packages.zip` of `opcexport`.
  `make opcexport-assets` and the image build download them with
  `fetch-assets.sh`, which pins each file by SHA-256. The wheel ships the
  script, so an install that is not the image can run it too.
- Reuse `AppBase`, `ComponentBase`, `SchedulerBase`, shared settings, shared
  errors, and `common` helpers before adding parallel abstractions.
- Keep console-script names, app names in scenario metadata, entry-point
  targets, package directories, and documentation synchronized.
- Preserve unknown experiment fields and existing topology and scenario data
  while making targeted mutations.
- Validate configuration early. Name the app, component, host, or field in error
  messages. Never silently recover from invalid configuration or a failure.
- Type configuration strictly: `bool` for flags, URL and IP types for URLs and
  addresses, constrained strings for names and paths. A wrong type or malformed
  value fails, even in a field that is not used yet. Do not coerce it or fall
  back with a warning; only an unknown key, a likely typo, may warn.
- Remove a deprecated option outright; do not keep aliases or fallbacks for it.
- Make fixed tunables (timeouts, offsets, margins, poll intervals) configuration
  fields with the old value as the default, instead of module constants.
- Use a parsed configuration object directly; do not copy its fields onto
  attributes.
- When a change touches code next to a TODO, address the TODO or say in the pull
  request why not.
- Keep comments on non-obvious protocol, lifecycle, or domain logic only.
- Ruff owns formatting and imports: double quotes, 88-column target, and
  first-party imports under `phenix_apps`. `E501` is ignored, so the formatter,
  not the linter, enforces line length.
- Target Python 3.12; the phēnix image ships `ubuntu:24.04`.
- `mypy` baselines legacy modules in `pyproject.toml` (`ignore_errors`); that list only shrinks. Use `typing.Final` for constants.
- `vulture` runs at `min_confidence = 80`. Delete dead code rather than adding a
  suppression, unless the symbol is a public entry point. It does not scan
  `phenix_apps/apps/__init__.py`, `phenix_apps/common/`, or the vendored template
  trees, so unused code there needs a manual read.

## Runtime Configuration and Security

The core sets `PHENIX_DIR`, `PHENIX_FILES_DIR`, `PHENIX_LOG_LEVEL`,
`PHENIX_LOG_FILE=stderr`, `PHENIX_DRYRUN`, and `PHENIX_STORE_ENDPOINT` when it
runs an app (`src/go/app/user.go`). Most environment variables are read in
`phenix_apps/common/settings.py`:

| Variable | Meaning |
|---|---|
| `PHENIX_LOG_FILE` | `stderr` for core JSON-log IPC, a path for standalone file logging, empty for human-readable local output. Defaults to `/var/log/phenix/phenix-apps.log`, so local runs normally clear it |
| `PHENIX_LOG_LEVEL` | Logging threshold, default `INFO` |
| `PHENIX_DIR`, `PHENIX_TEMP_DIR` | phēnix data and scratch directories |
| `MM_FILEPATH`, `MM_SOCKET_PATH` | minimega file root and command socket |
| `PHENIX_CC_*` | miniccc polling rates and timeout grace periods |
| `PHENIX_SCORCH_HOST_VALIDATORS` | Literal `0` stops the SCORCH `art` and `cc` validators and the `pipe` `via` from running scenario-supplied commands on the host; on otherwise |

Read elsewhere: `PHENIX_DRYRUN` (literal `true`) in
`phenix_apps/apps/__init__.py` and `phenix_apps/apps/scorch/app.py`;
`PHENIX_FILES_DIR` in `phenix_apps/apps/scorch/app.py`. The mirror app reads
`PHENIX_DRYRUN`, `PHENIX_LOG_FILE`, `PHENIX_LOG_LEVEL`, and
`PHENIX_STORE_ENDPOINT` in its Go code.

Security requirements:

- Never commit credentials, tokens, signing keys, proprietary data, private
  images, real infrastructure details, or local environment files.
- Keep secrets and full sensitive payloads out of structured logs, status
  artifacts, fixtures, and exception text.
- Treat scenario metadata, file paths, templates, and command arguments as
  untrusted. Validate before filesystem, subprocess, network, or minimega calls.
- Avoid shell string construction when an argument-vector API exists.

## CI

`.github/workflows/python.yml` runs `make check` and `make test` here for
changes under `src/python/` or to `.codespellrc`. `examples.yml` also runs,
because the Python example installs this package. The prek hooks in `lint.yml`
run ruff and codespell on these files, but the `rumdl` hooks skip
`src/python/`. `packages.yml` builds the wheel and the image with these apps.

## Change Management

- Update the app or component `README.md` when configuration, lifecycle
  behavior, dependencies, or examples change. Write it for the person
  configuring an experiment, and keep it short: what it does, what it produces,
  what it needs first, a field table with real defaults, examples,
  troubleshooting rows with the exact error text, and Limitations. Prefer an
  example to a paragraph, do not explain validation internals or repeat what a
  table or example already shows, and keep the existing title. Check every claim
  against the code, and cover the examples with a test.
- When adding or renaming an implementation, update console scripts, entry
  points, package-data declarations, tests, docs, the tables in
  [`README.md`](README.md), and `CODEOWNERS` together.
- Maintain authorship in the root [`CODEOWNERS`](../../CODEOWNERS), not in code
  comments, docstrings, or package metadata. When you add, move, rename, or
  delete a path, update its entry in the same pull request. List the main
  authors of a path, primary first, even if they lack write access. A later
  pattern replaces every earlier owner, so give each entry its complete owner
  list. `LICENSE` files are the exception: the Sandia staff who approve license
  changes own them.
