# Web UI

Read the root [`AGENTS.md`](../../AGENTS.md) first. This file applies to work
under `src/js/`: the Vue 3 UI, its tests, and its build. For Builder code
(`src/builder/`, `src/components/builder/`, `src/views/Builder.vue`, and the
`builder-*` specs), also read [`../BUILDER.md`](../BUILDER.md).

| When you                                                           | Read                                                                                                                     |
| ------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------ |
| Write, tag, or run a Playwright spec                               | [`e2e/README.md`](e2e/README.md): what each spec needs, the projects and tags, the Builder spec helpers, and the CI jobs |
| Get a failed bundle budget or Lighthouse check, or change a budget | [`perf/README.md`](perf/README.md)                                                                                       |
| Retake the screenshots in `docs/content/images`                    | [`e2e/docs-screenshots/README.md`](e2e/docs-screenshots/README.md)                                                       |

## Commands

`package.json` lists the scripts. Run them from `src/js/`.

- `npm test -- test/rbac.test.js` runs one Vitest file.
- Before you submit a UI change, run `npm test`, `npm run knip`, and
  `npm run build`. The root `make check` runs Prettier, ESLint, and knip. No
  root target runs Vitest.
- `npm run dev` needs a backend on `localhost:3000`, the proxy target in
  `vite.config.js`. `make dev` in the repository root starts one. This is
  the hardcoded exception to the port rule of the root file.
- The binary embeds the built UI. `phenix ui` shows a UI change only after
  `make build` in the repository root.
- `e2e/` and `perf/` are npm projects of their own, each with a lockfile.
  Run `npm ci` in each before you use it.
- The prek hooks here run the npm scripts, so they need `node_modules`.

## Code

- Send each REST request from a function in a `src/api/` module, or in
  `src/builder/api.js` for the Builder. A view or a component does not call
  axios with a URL.
- Declare each cache of page data in `src/utils/freshness.js`, with its
  reuse time, its stale threshold, and the live updates that invalidate it.
  Add no other cache.
- Order list rows against websocket updates by the `seq` of the server
  (`src/utils/liveRows.js`), never by the clock of the browser.
- Each UI change meets WCAG 2.2 AA and the axe-core AAA rules, which include
  7:1 text contrast. When a scan finds a violation, fix the UI (accessible
  name, contrast, ARIA). Do not exclude the rule.
- ESLint and knip fail on dead code: unused props, data, emits, refs,
  exports, files, and dependencies. Remove the dead code. Do not add an
  inline disable, or an ignore entry in `knip.jsonc`.
- `VITE_AUTH` (`enabled`, `disabled`, or `proxy`) sets the authentication
  mode at build time. Test an authentication change in each affected mode.
- Import each Font Awesome icon by name in `src/main.js`.
- Register a Buefy component in `src/utils/buefy.js` before you use its
  `b-*` tag (`test/buefy.test.js` checks this). Register a heavy component
  that only one view uses in that view.
- Wrap a long-lived third-party object, such as an xterm terminal or a
  socket, in `markRaw`.
- Stop intervals, sockets, and listeners in `beforeUnmount`.

## Tests

| What you test                                                                                                                                   | Where it goes                                                                                                                                                                                                     |
| ----------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A pure function, with no mock, no DOM, and no state left behind                                                                                 | `test/**/*.contract.test.js`: the Vitest `contract` project. It runs in `node`, in shared workers without isolation. Each suite must pass in any order, and CI runs `npm run test:contract -- --sequence.shuffle` |
| What a component or a page draws and emits. Also a suite that mocks a module, stubs a global, or leaves storage, timers, or module state behind | Any other `test/**/*.test.js`: the Vitest `unit` project. It runs in happy-dom, each file in its own worker                                                                                                       |
| Sizes, positions, CSS layout, the Vue Flow canvas, a journey across views                                                                       | A Playwright spec in `e2e/tests/`: happy-dom has no layout                                                                                                                                                        |

- Test each rule one time, at the lowest layer that can show it. A page or
  component test keeps one wiring test for each path, plus the tests of
  races and focus flows.
- Do not write a test that only restates a literal, such as hint text, the
  order of labels, or a message string. Keep the tests of accessible names,
  ARIA wiring, error text that a user or the server reads, and the corpora
  that Go and JS share.
- A test for a bug that was on `main` has a one-line comment that names the
  bug.

### Vitest

- A `unit` file that needs no DOM starts with `// @vitest-environment node`.
- `test/unit-setup.js` mocks `@/utils/axios.js` and `@/store.js` in each
  `unit` file. Mock the module again for other values, or call `vi.unmock`
  for the real module.
- Start from `test/helpers/mount.js` (`mountComponent`, `mountPage`). For a
  page, mock what it reaches with `test/helpers/mocks.js`, and add each
  stand-in there, not in one test file. Builder tests have their own helpers
  in `test/builder/`.
- To test one Inspector control, mount it on a small schema with
  `mountControl` (`test/builder/inspector-mount.js`), not in the full
  Inspector. Do not share a mount between tests through `beforeAll`.
- Act as a user: click and type, then assert on the DOM and on `emitted()`,
  not on a method that the test calls. Use the server render for static
  output only, and keep each file in one environment.
- Write repeated permission or state cases as an `it.each` table. Each row
  checks the allowed case and the refused case.
- Use `fast-check` properties for rules that hold for each input (round
  trips, order, idempotence, escaping). Pass the options to each `fc.assert`
  call, and do not call `fc.configureGlobal`. A property that mounts a
  component has a `numRuns` of 8 or less.

### Playwright

The specs need a running `phenix ui`. To build one and run the default specs,
from the repository root:

```bash
# src/js/.env sets VITE_AUTH=enabled. The default specs need disabled.
(cd src/js && npm ci && VITE_AUTH=disabled npm run build)
# Build bin/phenix around that UI (SKIP_UI=1 stops a second UI build) and
# serve it, with all state in DEV_DIR. Give each run an empty DEV_DIR: the
# read-only specs need an empty store. The command does not return: run it
# in the background, and wait until http://127.0.0.1:3197/healthz answers.
# make dev puts the phenix base directory in $DEV_DIR/phenix (E2E_BASE_DIR).
make dev SKIP_UI=1 DEV_SKIP_UI= DEV_DIR=/tmp/phenix-e2e \
  DEV_ENDPOINT=127.0.0.1:3197
cd src/js/e2e && npm ci
npx playwright install --with-deps chromium firefox
E2E_BASE_DIR=/tmp/phenix-e2e/phenix npx playwright test
```

- Add a spec to `readOnly` in `e2e/playwright.config.js` only if it creates,
  changes, and deletes nothing in the store.
