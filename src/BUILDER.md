# Builder development

Read this before you change Builder code. The root
[`AGENTS.md`](../AGENTS.md) and the `AGENTS.md` of the area
([`go/`](go/AGENTS.md), [`js/`](js/AGENTS.md)) also apply.

The Builder is the web topology editor at `/builder`, built on Vue Flow. It
edits a `builder/v1` document and publishes it as Topology and Experiment
configs. There is no `phenix builder` command, and the unix socket of
`phenix ui` does not serve the Builder routes.

The user documentation in [`docs/content/builder/`](../docs/content/builder/)
holds the behavior and the UI rules. Read the page for the area before a
change, and update it in the same pull request.

## Layers

Go paths are relative to `src/go/`, and JS paths to `src/js/src/`.

| Layer | Code |
|---|---|
| Browser | `views/Builder.vue`, `components/builder/`, `builder/`. A Pinia store (`builder/store.js`) wraps a pure document model (`builder/model.js`). `builder/autosave.js` saves drafts, and `builder/publish.js` publishes them |
| REST | `web/builder*.go`. `web/builder.go` registers the routes and does the authorization |
| Storage | `api/builder/`: drafts, snapshots, published documents, preflight, and the icon, template, and layer set libraries, in BoltDB through `store.RecordStore`. Each draft change is a compare-and-swap on a revision. This package does no authorization |
| Document | `types/builder/`: the `builder/v1` document, its validation, generation from configs, legacy (`builder-xml`) conversion, packages, and the Topology that Publish writes |

A published Topology has a `builder-doc` annotation (`digest`, `id`, and
`path`) that names its document. Config create and update refuse a Topology
whose `builder-doc` is not valid, even with `--skip-validation`.

The routes are below `/api/v1/builder` and `/api/v1/schemas/builder`. Each
needs the RBAC permission `builder` `use`. Import, Publish, and published
documents also need the `configs` verbs of the configs they read or write. The
routes, request bodies, ETag rules, and permissions are in
[`docs/content/builder/details/administration.md`](../docs/content/builder/details/administration.md#api).

## Rules

- After a change to `types/builder/` or `types/version/schemas/`, run
  `make generate` in `src/go`. It writes `src/js/src/builder/schema/*.json`
  and the code table in `docs/content/builder/reference.md`. Commit them, and
  do not edit them by hand. CI fails when they are stale
  (`TestDocsCodeTableMatchesRegistry`).
- Go and JS check the same rules with the same codes and messages. Put a new
  rule or warning in both (`types/builder/validate.go` for a rule,
  `warnings.go` or `devicewarnings.go` for a warning, its code in
  `types/builder/codes.go`, and `builder/validate.js`), with a case in
  `types/builder/testdata/` (`validation-corpus.json`,
  `warning-corpus.json`). Describe it in
  `docs/content/builder/details/checks.md`.
- Add each route and method to `src/go/web/public/docs/openapi.yml`
  (`TestBuilderRoutesDocumented`). Each route refuses no identity, a
  configs-only role, and Global Viewer (`TestBuilderRoutesNeedTheBuilder`).
- `builderAllowed` stays a literal `role.Allowed("builder", "use")` call, so
  the generator of `web/rbac/known_policy_gen.go` finds it. The Builder role
  (`api/config/default/builder.yml`) never grants `*/*`.
- An item button (Edit, Delete, Publish, Duplicate, Open, View, Download) is
  `BuilderActionButton.vue` with an action from `builder/itemActions.js`.
- Focus never falls to `<body>`, and a dialog gives focus back to its opener.
- The phenix skill (`skills/phenix/`) leaves out the Builder on purpose.
  Builder text goes in the user documentation.

## Gotchas

- Decode client text with `store.DecodeConfigJSON` or
  `store.DecodeConfigYAML`. `store.NewConfigFromYAML` expands `${NAME}` from
  the server environment.
- Preflight lists bridges with `ovs-vsctl list-br` (`mm.GetBridges`). The
  minimega `bridge` command creates the default bridge and rewrites the
  `bridges` file, so do not use it there.
- Only `forkLocalHistory` (`builder/autosave.js`) sends `forkOf`, not
  `store.duplicateDraft`. On the server, `forkOrigin`
  (`web/builder_publish.go`) gives the new draft the source token of the
  `forkOf` draft, so a duplicate with `forkOf` could publish to the topology
  of the original.
- These hold `builderPublishLock`: Publish, the deletion of a draft
  (`web/builder_drafts.go`) or of a published document
  (`web/builder_documents.go`), `POST /builder/cleanup`,
  and the deletion or rename of a Topology config (`lockBuilderPublishing`,
  called from `web/config.go` and `web/config_delete.go`). Do not call one of
  them while you hold the lock.
- The Scenario config route replaces all annotations on `PUT`. Make the body
  of a Scenario update with `replacedScenarioConfig(stored, uploaded)`
  (`builder/publish.js`), which keeps the stored annotations and merges the
  `topology` annotation.
- Keep devices in source order. minimega starts the VMs in that order.
- When JS compares or folds a name that Go also compares, use
  `goEqualFold`, `goToLower`, or `foldKey` (`builder/goCase.js`), not
  `toLowerCase`. The case tests (`types/builder/case_test.go`) skip on a Go
  with another Unicode version. Run them with Go 1.24 or 1.25.
- Code that places, counts, or colors nodes by layer uses
  `effectiveNodeLayer`, not `nodeLayer`.
- Leave the Vue Flow `snapToGrid` prop unbound. It snaps each node when it
  mounts, and that moves drafts that are off the grid.
- Show icon bytes only through an `<img>` with a `data:image/png;base64,`
  URL, never as markup.
- If you move `Builder.vue`, update the view that `src/js/vite.config.js`
  gives `src/js/plugins/builder-assets.js`. The rest of the UI loads
  `builder/session.js`, `focusMode.js`, and `configs.js` uncompressed, so keep
  their imports small (`src/js/test/builder/session.test.js` checks the first
  two).

## Checks

- In `src/go`: `go test -race ./types/builder ./api/builder ./web`. Do not
  filter `./web` with `-run Builder`: some Builder tests have other names.
- In `src/js`: `npm test -- builder`, which also runs the Builder tests in
  `test/plugins/`, and the `builder-*` specs in `src/js/e2e/`
