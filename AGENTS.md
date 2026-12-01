# AGENTS.md

phēnix defines, deploys, and manages cyber experiments on minimega. The core,
CLI, REST API, and server are Go (`src/go/`). The web UI is Vue 3 (`src/js/`).
The official apps are the Python package `phenix-apps` (`src/python/`) and the
Go `mirror` app (`src/go/cmd/phenix-app-mirror/`). `examples/` has a Go and a
Python app.

## Read first

This file applies to the whole repository. Before you change an area, also
read its file:

| Before you change | Read |
|---|---|
| Go code under `src/go/` | [`src/go/AGENTS.md`](src/go/AGENTS.md) |
| The web UI, its tests, or its build under `src/js/` | [`src/js/AGENTS.md`](src/js/AGENTS.md) |
| A Python app, scheduler, or SCORCH component under `src/python/` | [`src/python/AGENTS.md`](src/python/AGENTS.md) |
| An example app under `examples/` | [`examples/AGENTS.md`](examples/AGENTS.md) |
| The Builder (`/builder`; a path with `builder` in it) | [`src/BUILDER.md`](src/BUILDER.md) |

These sources say how phēnix is used and built. The code is the authority
where one of them differs from it.

| Need | Source |
|---|---|
| What a command, config, or REST route does for a user | [`skills/phenix/SKILL.md`](skills/phenix/SKILL.md); for `phenix image`, [`skills/phenix-image/SKILL.md`](skills/phenix-image/SKILL.md) |
| User documentation | [`docs/content/`](docs/content/), published at <https://phenix.sceptre.dev/latest/> |
| Requirements, install, macOS, settings | [`README.md`](README.md) |
| The Linux development container | [`.devcontainer/README.md`](.devcontainer/README.md) |
| The contribution workflow for people | [`.github/CONTRIBUTING.md`](.github/CONTRIBUTING.md) |
| minimega commands and behavior | [API reference](https://sandia-minimega.github.io/minimega/reference/minimega/), [source](https://github.com/sandia-minimega/minimega). Read them before you change code that builds a minimega command |
| Images and topologies | [`sceptre-phenix-images`](https://github.com/sandialabs/sceptre-phenix-images), [`sceptre-phenix-topologies`](https://github.com/sandialabs/sceptre-phenix-topologies) |

## Commands

`make help` lists the targets of the root Makefile, and `make help-all` those
of each area. Run these from the repository root:

```bash
make install-dev      # development tools
make generate         # mocks, protobuf, RBAC policy, schemas, API reference
make lint             # all prek hooks, with fixes
make check            # the same hooks as CI: fails when a hook changes a file
make check-generated  # generated files are reproducible, CLI reference is current
make test             # Go and example tests (not Vitest, Playwright, or src/python/)
make build            # the UI, the API reference, and bin/phenix
```

`make help` does not tell you these:

- `SYSTEM_PYTHON=/path/to/python3.12 make install-dev` uses another Python.
- `GOOS=linux GOARCH=amd64 make build` cross-compiles.
- `make check` runs the generators, so it can change generated files.
- `scripts/api-docs.sh lint src/go/web/public/docs/openapi.yml` lints the
  OpenAPI document, and `scripts/api-docs.sh lint-schemas` the config schemas.
- Install frontend dependencies with `npm ci`, never `npm install`.

## Change impact

When you change one of these, inspect and update the others in the same pull
request:

| Change | Also inspect or update |
|---|---|
| CLI, REST, or UI capability | The same capability in the other two, where it applies. Document a gap |
| CLI command, flag, or help text | `make cli-docs`, then commit `docs/content/cli/` and `docs/mkdocs.yml` |
| Config field or version | Versioned structs, interfaces, schemas, examples, API output, and docs |
| REST route | Domain API, route registration, RBAC, OpenAPI, UI client, and tests |
| RBAC role or policy | Policy generation, migrations, each place that authorizes, and migration tests |
| Log or error message text | Text that quotes it: search `docs/content/` and `skills/` for the old message |
| App contract, or the experiment JSON or environment variables that apps get (`src/go/app/user.go`) | `AppBase` (`src/python/phenix_apps/apps/__init__.py`), `src/python/phenix_apps/common/settings.py`, the mirror app, `examples/`, and `docs/content/apps.md` |
| New setting, external program, file, directory, service, port, or feature flag | A `phenix doctor` check (see [`src/go/AGENTS.md`](src/go/AGENTS.md)) |
| New user-facing feature | A page in `docs/content/` and a minimal example in `README.md`. A feature of a built-in app (`src/go/app/`) needs no `README.md` example |
| File or directory added, removed, or with a new owner | `CODEOWNERS` |
| Page in `docs/content/` renamed, moved, or deleted | Add its old path to `redirect_maps` in `docs/mkdocs.yml`: an installed skill links to the published pages |
| Skill added, removed, or renamed | `.claude-plugin/marketplace.json`, and the table and commands in `docs/content/ai-agents.md` and `README.md` |

The skills in `skills/` teach the use of phēnix, and an installed skill cannot
read this repository. Change a skill only when a statement in it becomes
false, or when a new trap gives no error message. All other detail goes in
`docs/content/` and `openapi.yml`.

## Rules

- The core logs through `phenix/util/plog` with a `LogType` and key/value
  fields.
- To decide what phēnix does with a topology node, use `ManagedByPhenix()`,
  `Launchable()`, and `Schedulable()`, not `External()` with
  `general.do_not_boot`.
- Keep stored BoltDB data, RBAC migrations, and the public API compatible. A
  break must be deliberate and documented. phēnix has no config upgraders: a
  kind decodes only at its stored version, so a new version breaks every
  stored config of that kind.
- CLI, REST, websocket, and UI authorize the same action in the same way.
- The UI is for desktop browsers only. Do not design, test, or take
  screenshots for phone widths.
- All text is US English: code, comments, documentation, commit messages, and
  pull requests. Each `<html>` tag has `lang="en-US"`.
- Commit no VM images, packet captures, keys, or credentials.

## Validation

1. Add a focused test for a behavior change. Run the narrowest test that
   covers the change, then the checks of the area (its `AGENTS.md`).
2. Run `make generate`, and `make cli-docs` after a CLI change. Review the
   generated diff.
3. Run `make check`, `make check-generated`, and `make test`.
4. Report each check that you did not run, with the reason (no Docker, no
   minimega, no VM images, no root, no running server).

On macOS, experiments, VM operations, `phenix image` builds, and the
`E2E_LIFECYCLE=1` suites cannot run, because they need minimega and KVM.
Report them as not runnable on macOS, not as failures.

A service that you start for a test (`phenix ui`, Vite, a Playwright target)
does not listen on port 9200, 5601, 3000, 3001, or 9001, unless a hardcoded
value needs that port or the user asks for it. Give another port, such as
`phenix ui --listen-endpoint 127.0.0.1:3197` (the default of the Playwright
and Lighthouse configs and of `scripts/ci-start-phenix-ui.sh`). `make dev`
uses port 3000 unless you set `DEV_ENDPOINT`.

## Commits and pull requests

[`.github/CONTRIBUTING.md`](.github/CONTRIBUTING.md) has the full workflow.

- Write commit subjects as [Conventional
  Commits](https://www.conventionalcommits.org/en/v1.0.0/). CI checks each
  commit. The changelog is made from the subjects, so write each one for a
  reader of the changelog.
- Name a branch `<type>-<description>` with no `/`, such as
  `feat-add-user-authentication`.
- Rebase on `main`. A pull request normally has one commit for each logical
  change: squash the work-in-progress commits.
- Add a `Co-authored-by` trailer for each AI agent that contributed.
- Do not edit `CHANGELOG.md`. The release workflow writes it.
- Fill in `.github/pull_request_template.md`. Keep the description short:
  purpose, changes, related issue, and what a reviewer must know.

## CI and releases

`.github/workflows/` is the description of CI. Read a workflow before you
change it.

- Workflows name each action by a full version tag, and
  `.github/workflows/actions.lock` pins the commits. After a change to a
  `uses:` line, run `gh actions-lock` and commit the lockfile with the
  workflow. Do not edit the lockfile by hand.
- Each job has a timeout and the least permissions that it needs.
- Each job on a GitHub-hosted Linux VM starts with
  `step-security/harden-runner` in audit mode. Container jobs cannot run it.
- When you change a tool version, a path filter, or a command, change each
  workflow and each local command that has the same value. For a Go or Node.js
  version, "Pinned versions" in
  [`.devcontainer/README.md`](.devcontainer/README.md) lists the files.
- A draft pull request does not get the `pull_request` runs of `e2e.yml`,
  `podman.yml`, or `security.yml`. They start when the draft is marked ready
  for review, or on each push when it has the `ci-full` label. A push that
  only rebases a pull request does not repeat the `pull_request` runs of
  `e2e.yml`, `packages.yml`, or `podman.yml` when they passed for the previous
  commit. On a pull request, the Firefox, axe, and `perf` jobs of `e2e.yml`
  run only for a UI change. A skipped check is not a passed check.
- Do not publish artifacts, push images, or create releases. One exception:
  a push of a branch to a fork is allowed, and the workflows of the fork then
  publish packages to the registry of that fork.
