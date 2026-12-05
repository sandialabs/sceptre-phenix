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
  `make check-generated` generates twice, and fails when the runs differ or a
  tracked file changes.
- Pin the version of each generator tool. `scripts/api-docs.sh` is the only
  place that pins the Redocly CLI.
- Under `web/public/`, only `web/public/docs/openapi.yml` is tracked. The
  rest is build output that `web/assets.go` embeds, so a change there shows
  only after a rebuild of the binary.

## Config schemas

- The schemas are OpenAPI YAML files, embedded with `//go:embed`:
  `types/schemas/config.yaml` is the envelope of each config, and
  `types/version/schemas/<version>.yaml` has the spec of each kind that is
  stored at that version. Edit the YAML.
- A kind decodes only at its version in `types/version.StoredVersion`.
  Validation and the config editor of the UI read the schema file of the
  `apiVersion` of the config, so a schema change goes in that file.
- `types/docs_examples_test.go` validates each complete YAML config example
  in `docs/content/`, `README.md`, and `skills/`. It skips an example that
  uses `...` for content that is left out.

## REST routes

A new or changed route needs each of these:

1. The operation in `api/`, and a handler in `web/` that `web/server.go`
   registers.
2. An RBAC check in the handler: `role.Allowed("<resource>", "<verb>",
   names...)`. Write the resource and the verb as string literals, because
   `web/rbac/known_policy_gen.go` reads them from the source. Use the
   resource and verb of the nearest routes, such as `experiments` `get`, or
   `vms/forwards` `create` for a part of a resource. A default role that
   grants `experiments/*` already has a new `experiments/<part>` resource.
   Other new resources need a grant in the default roles
   (`api/config/default/`), and a migration for the stored roles
   (`web/rbac/migrations.go`).
3. The path and method in `web/public/docs/openapi.yml`, with parameters,
   statuses, and a response schema. Each schema and property has a title and
   a description, and each scalar property has an example, a default, or an
   enum (`types/openapi_test.go`).
4. A row in `contractRoutes` (`web/contract_test.go`) with the permissions
   that the route needs, and its error cases in `TestContractErrors`. A route
   that the unix socket serves also gets a case in `TestContractSocket`.
5. An audit record, when the action is security-relevant: a sign-in or
   sign-out, a change to users, roles, configs, experiments, settings, VM
   settings, disks, or files, a workflow apply, VM power, a read of a capture or a
   file, or a console or remote session. Log with `phenix/web/audit`:
   `Denied` at each RBAC refusal, `Failure` when the operation fails, and
   `Success` when it works. Put no password or token in an audit field. Add
   a new action to the Audited Actions table in `docs/content/logging.md`
   (`TestActionsMatchDocs`).

The tests also enforce these:

- `TestRouterMatchesOpenAPI`: the router and `openapi.yml` have the same
  routes and methods. A websocket is a `GET` that answers `101`. A route of
  any method goes in `routesOfAnyMethod` with the reason.
- `wantDocumentedBody`: a JSON response matches the schema of its status and
  has no field that the schema leaves out. Send `[]`, not `null`, for an
  empty list.
- `TestEveryRouteChecksPermissions`: a role with no permissions gets 401 or
  403 (404 for the job routes in `rbacHidden`). A route outside `/api/v1`,
  or one that each signed-in user may call, goes in `rbacExempt` with the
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
  checks it first with `mm.ValidateArg` or `mmcli.SafeArg` (a bare argument),
  `mm.ValidateQuotedArg` (a quoted one), or `disk.Resolve` and then
  `disk.ValidateMinimegaPath` (a path), or sends the command with
  `.preprocess false`. `ValidateMinimegaPath` does not check for a scheme:
  `Resolve` makes the path absolute first. The fake minimega of the tests
  (`util/mm/mmtest`) fails a test that sends a `$` which minimega would
  expand. It does not find a scheme.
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
  `cmd/settings_docs_test.go` fails when the Global Flags table lacks a root
  flag, or when the environment variable or default of a Settings Reference
  row differs from the flag. It does not find a row that is missing from a
  Settings Reference table.
- Register a doctor check in `cmd/doctor_registry.go` with an id, a group,
  and a hint. The `doctorGroup*` constants in that file are the groups: use
  the group of the nearest check. Put the test beside the check, and a row
  in the table in `docs/content/doctor.md` (`TestDoctorChecksMatchDocs`).
- A doctor check warns, unless the problem stops phēnix: then it fails. A
  check that cannot get its data gives `skip` with the reason. A check never
  waits on minimega or the server, and waits on the store lock only up to
  `--timeout`.

## Dead code

`make deadcode` and the `go-deadcode` prek hook fail on a function that
nothing reaches from `main` or from a test. Remove the function. Add it to
`deadcode-allow.txt`, with the reason, only when reflection or code outside
this module uses it. `scripts/go-deadcode.sh` pins the deadcode version: keep
the pin at or below the Go version in `go.mod`.

## Tests

- A test that needs a command, or another part of its environment, calls
  `phenix/util/testenv` (`RequireCommands`, `Skipf`), not `t.Skip`. The test
  then skips on your machine and fails in CI. Install the tool in `ci.yml`
  in the same change.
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
- Run table cases as `t.Run` subtests. Use `t.Error` for independent checks,
  and `t.Fatal` only when the test cannot continue.
- Compare decoded values with `cmp.Diff`, and print the result as
  `(-want +got)`.
- Check errors with `errors.Is` or `errors.As`, not with their text.
- Print the actual value before the expected one:
  `Func(input) = got, want want`.
- Call `t.Helper` in each test helper.
