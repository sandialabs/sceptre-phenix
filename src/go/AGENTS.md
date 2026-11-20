# Go core

Read the root [`AGENTS.md`](../../AGENTS.md) first. This file applies to work
under `src/go/`. For Builder code (`api/builder/`, `types/builder/`,
`web/builder*.go`), also read [`../BUILDER.md`](../BUILDER.md).

## Commands

`make help` in `src/go` lists the targets. Run these from `src/go`:

```bash
go test -race ./path/to/package/...  # the focused test: run this first
make test                            # all Go tests, shuffled, with -race
make generate                        # the generated files, but not the API reference (make api-docs)
make deadcode                        # fails on a function that nothing reaches
```

In a new checkout or worktree, run `make generate` before the first test. The
generated files that are not tracked (see the table below) are missing, so
packages such as `web` and `cmd` do not compile.

`src/go` has no lint target. Run `make lint` or `make check` from the
repository root.

## Generated files

| Files | Tracked | Written by |
|---|---|---|
| `store/mock.go`, `web/proto/*.pb.go`, `web/rbac/known_policy.go`, `web/public/docs/index.html` | No | `make generate`, and `make api-docs` for `index.html` |
| `schemas/*.schema.json` at the repository root | Yes | `make generate` |
| `src/js/src/builder/schema/*.json`, and the code table in `docs/content/builder/reference.md` | Yes | `make generate` |
| `docs/content/cli/`, and its nav in `docs/mkdocs.yml` | Yes | `make cli-docs` |

- Do not edit a generated file. Commit the tracked ones with the change.
- Run `make generate` after a change to a `.proto` file, the store interface,
  an RBAC check, a schema (`types/schemas/`, `types/version/schemas/`,
  `types/schema.go`), or `types/builder/`.
- A generator writes the same bytes on each run. The root
  `make check-generated` generates twice. If the runs differ or a tracked
  file changes, it fails.
- Pin the version of each generator tool. `scripts/api-docs.sh` is the only
  place that pins the Redocly CLI.
- Under `web/public/`, only `docs/openapi.yml` is tracked. The rest is build
  output that `web/assets.go` embeds, so a change there shows only after a
  rebuild of the binary.

## Config schemas

- The schemas are OpenAPI YAML files, embedded with `//go:embed`:
  `types/schemas/config.yaml` is the envelope of each config, and
  `types/version/schemas/<version>.yaml` has the spec of each kind that is
  stored at that version. Edit the YAML.
- A kind decodes only at its version in `types/version.StoredVersion`.
  Validation and the config editor of the UI read the schema file of the
  `apiVersion` of the config. A schema change goes in that file.
- `types/docs_examples_test.go` checks each complete YAML config example
  in `docs/content/`, `README.md`, and `skills/`. It skips an example that
  uses `...` for content that is left out.

## REST routes

A new or changed route needs each of these:

1. The operation in `api/`, and a handler in `web/` with a row in a route
   table: in `web/server.go`, or in `web/scorch/handlers.go` for SCORCH. A
   `GET` row also answers `HEAD` with the same handler. Add `.WithoutHead()`
   to a `GET` row whose handler changes state, starts a stream, or upgrades
   to a websocket.
2. An RBAC check in the handler: `role.Allowed("<resource>", "<verb>",
   names...)`. Write the resource and the verb as string literals, because
   `web/rbac/known_policy_gen.go` reads them from the source. Use the
   resource and verb of the nearest routes, such as `experiments` `get`, or
   `vms/forwards` `create` for a part of a resource. A default role gets a
   new resource and verb only from a policy that matches both. No
   `experiments/*` policy grants `create` or `delete`. For a role that must
   have more, add a grant in `api/config/default/` and a migration for the
   stored roles (`web/rbac/migrations.go`).
3. The path and method in `web/public/docs/openapi.yml`, with parameters,
   statuses, and a response schema. Each schema and property has a title and
   a description, and each scalar property has an example, a default, or an
   enum (`types/openapi_test.go`).
4. A row in `contractRoutes` (`web/contract_test.go`) with the permissions
   that the route needs, and its error cases in `TestContractErrors`. A route
   that the unix socket serves also gets a case in `TestContractSocket`.
5. For a security-relevant action, an audit record. Such an action is a
   sign-in or sign-out, or a change to users, roles, configs, experiments,
   settings, VM settings, disks, or files. A workflow apply, VM power, a read
   of a capture or a file, and a console or remote session are also such
   actions. Log with `phenix/web/audit`: `Denied` for each RBAC refusal,
   `Failure` for a failed operation, and `Success` for one that works. Put no
   password or token in an audit field. Add
   a new action to the Audited Actions table in `docs/content/logging.md`
   (`TestActionsMatchDocs`).

The tests also enforce these:

- `TestRouterMatchesOpenAPI`: the router and `openapi.yml` have the same
  routes and methods, but `openapi.yml` can leave out the `HEAD` of a `GET`
  route. A websocket is a `GET` that answers `101`. A route of any method
  goes in `routesOfAnyMethod` with the reason.
- `TestOpenAPIListsTheRoutesWithoutHead`: the description at the top of
  `openapi.yml` lists each `.WithoutHead()` route that does not answer `101`.
  The test finds a new route that lacks `.WithoutHead()` only when the route
  answers `101`.
- `wantDocumentedBody`: a JSON response matches the schema of its status and
  has no field that the schema leaves out. Send `[]`, not `null`, for an
  empty list.
- `TestEveryRouteChecksPermissions`: a role with no permissions gets 401 or
  403 (404 for the job routes in `rbacHidden`). A route outside `/api/v1`,
  or one that each signed-in user can call, goes in `rbacExempt` with the
  reason.

## minimega

- Code that serves a web request, a websocket, or a background job gives its
  context to minimega. The `util/mm` package documentation lists the helpers.
  CLI commands, startup, and background loops use plain `mmcli.Run`.
- `mmcli.RunReadOnly` takes only a command that changes nothing in minimega,
  with the wait line (`HeadRead`, `MeshRead`, or `ScreenshotRead`) that its
  godoc gives. Nothing checks this: you and the reviewer do.
- minimega expands `$NAME` from its environment in each argument, and quotes
  do not stop it. It also fetches an argument that starts with `file:`,
  `http://`, `https://`, or `tar:`. Code that puts user input in a command
  checks it first, or sends the command with `.preprocess false`. The checks
  are `mm.ValidateArg` or `mmcli.SafeArg` (a bare argument),
  `mm.ValidateQuotedArg` (a quoted one), and `disk.Resolve` then
  `disk.ValidateMinimegaPath` (a path). `ValidateMinimegaPath` does not check
  for a scheme: `Resolve` makes the path absolute first. The fake minimega of
  the tests (`util/mm/mmtest`) fails a test that sends a `$` that minimega
  expands. It does not find a scheme.
- A failed minimega read is an error, or an explicit unknown value. It is
  never an empty success.
- A new cache, or a result that is used again, names its bound and its
  invalidation in the registry in `util/freshness/doc.go`. When it serves
  minimega data, it reports the age with `freshness.SetObserved`.
- A long-lived handler (a websocket, a terminal, a streamed response)
  registers with `phenix/web/lifecycle` (`Track`, `TrackConn`, or
  `WithStop`) and ends on the stop signal. A gorilla websocket closes with
  code 1001 and `lifecycle.CloseReason`.

## CLI, settings, and `phenix doctor`

- A flag whose default depends on the user or the host sets
  `DocDefaultAnnotation` (`cmd/root.go`), so that `make cli-docs` writes the
  same text on each machine. Add a new top-level command to `relatedPages`
  (`cmd/gendocs/seealso.go`).
- A new or changed root flag or `ui` setting also goes in the settings tables
  of `docs/content/settings.md` and `README.md`.
  If the Global Flags table lacks a root flag, `cmd/settings_docs_test.go`
  fails. If the environment variable or default of a Settings Reference row
  differs from the flag, it also fails. It does not find a row that is missing
  from a Settings Reference table.
- Register a doctor check in `cmd/doctor_registry.go` with an id, a group,
  and a hint. The `doctorGroup*` constants in that file are the groups: use
  the group of the nearest check. Put the test beside the check, and a row
  in the table in `docs/content/doctor.md` (`TestDoctorChecksMatchDocs`).
- A doctor check warns, unless the problem stops phēnix: then it fails. A
  check that cannot get its data gives `skip` with the reason. A check waits
  on minimega, the server, or the store lock only up to `--timeout`.

## Dead code

`make deadcode` and the `go-deadcode` prek hook fail on a function that
nothing reaches from `main` or from a test. Remove the function. If
reflection or code outside this module uses it, add it to
`deadcode-allow.txt` with the reason instead. `scripts/go-deadcode.sh` pins
the deadcode version: pin a release that needs no newer Go than `go.mod`.

## Tests

- A test that needs a command, or another part of its environment, calls
  `phenix/util/testenv` (`RequireCommands`, `Skipf`), not `t.Skip`. The test
  then skips on your machine and fails in CI. Install the tool in `ci.yml`
  in the same change.
- Add a test that reads `README.md`, `docs/content/`, or `skills/` to
  `DOCS_TESTS` in the Makefile, with its package. For most changes to only
  these files, CI runs no other Go tests (`make test-docs`).
- Check parsers, sanitizers, round trips, and list invariants with
  `pgregory.net/rapid` properties beside the table tests. Keep a property
  fast, and do not pin a seed.
- Give a parser or sanitizer of untrusted input (request headers, paths,
  archive entry names) a fuzz target: `func FuzzXxx` in a
  `<file>_fuzz_test.go`, with seeds from the table tests and an oracle to
  compare with. `make fuzz` runs each target.

Go tests follow the Go wiki
[TestComments](https://go.dev/wiki/TestComments):

- Use no assert library, and no helper that only wraps a comparison and a
  failure.
- Run table cases as `t.Run` subtests. Use `t.Error` for independent checks.
  Use `t.Fatal` only for a failure that stops the rest of the test.
- Compare decoded values with `cmp.Diff`, and print the result as
  `(-want +got)`.
- Check errors with `errors.Is` or `errors.As`, not with their text.
- Print the actual value before the expected one:
  `Func(input) = got, want want`.
- Call `t.Helper` in each test helper.
