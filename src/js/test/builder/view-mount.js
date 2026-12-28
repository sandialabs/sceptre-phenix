// What the tests of the Builder view (views/Builder.vue) open it on: a
// signed-in user, a server with drafts, and a router. Load it with vi.hoisted:
// it imports the view only once the mocks of the test file are in place.
import { flushPromises, mount } from '@vue/test-utils';
import { expect, vi } from 'vitest';
import { h } from 'vue';
import { RouterView, createMemoryHistory, createRouter } from 'vue-router';

import { ROUTES } from '../helpers/routes.js';

const clone = (value) => JSON.parse(JSON.stringify(value));

// The signed-in user, with a role that allows everything the Builder asks.
export const phenix = {};

// What the server holds: drafts by id, and what its listings answer.
export const server = {};

function draftOf(entry) {
  return {
    id: entry.id,
    title: entry.document.metadata.name,
    createdBy: 'alice',
    snapshotId: `${entry.id}-s${entry.saves}`,
    cursor: entry.saves,
    snapshots: entry.saves + 1,
    ...entry.record,
  };
}

function envelope(entry) {
  return {
    draft: draftOf(entry),
    document: clone(entry.document),
    history: null,
    cursor: entry.saves,
    etag: `"${entry.saves + 1}"`,
  };
}

// The refusal of a request with this status, as axios rejects.
export function refusal(status, message = '') {
  return Object.assign(new Error('refused'), {
    response: { status, data: { message } },
  });
}

function stored(id) {
  if (!server.drafts.has(id)) {
    throw refusal(404, 'draft not found');
  }

  return server.drafts.get(id);
}

const answers = {
  listDrafts: async () => ({
    all: [...server.drafts.values()].map((entry) => ({
      ...draftOf(entry),
      etag: `"${entry.saves + 1}"`,
    })),
    published: [],
    damaged: [],
  }),
  getDraft: async (id) => envelope(stored(id)),
  createDraft: async ({ document, title }) => {
    const entry = {
      id: `new-${server.drafts.size + 1}`,
      document: clone(document),
      saves: 0,
      record: { title },
    };

    server.drafts.set(entry.id, entry);

    return envelope(entry);
  },
  appendSnapshot: async (id, { document }, etag) => {
    const entry = stored(id);

    if (etag !== envelope(entry).etag) {
      throw refusal(412);
    }

    entry.document = clone(document);
    entry.saves += 1;

    return { ...envelope(entry), document: null };
  },
  getSnapshot: async () => {
    throw refusal(404);
  },
  deleteDraft: async (id) => {
    stored(id);
    server.drafts.delete(id);

    return true;
  },
  listSnapshots: async () => [],
  listDocuments: async () => clone(server.documents),
  getDocument: async (id) =>
    clone(server.documents.find((entry) => entry.id === id).document),
  deleteDocument: async () => true,
  getSources: async () => ({ topologies: clone(server.topologies) }),
  experimentState: async () => ({ running: false }),
  publish: async () => ({ result: { ok: true, stages: [] }, etag: '' }),
  previewPublish: async () => ({
    changes: null,
    warningIssues: [],
    errorIssues: [],
  }),
  getSchema: async () => (await import('@/builder/schema.js')).builderSchemaV1,
  listIcons: async () => ({ icons: [], maxIcons: 100, etag: '' }),
  listTemplates: async () => ({
    templates: clone(server.templates),
    collections: clone(server.collections),
    builtins: [],
    damaged: false,
    limits: {},
  }),
  listLayerSets: async () => ({
    layerSets: [],
    defaultId: null,
    defaultEtag: null,
    damaged: 0,
  }),
  listDisks: async () => [],
};

// builderApi, each request a mock that answers from `server`.
export const api = Object.fromEntries(
  Object.keys(answers).map((name) => [name, vi.fn()]),
);

// A vi.mock factory for each module the view reaches the app through.
export const modules = {
  phenix: () => ({ usePhenixStore: () => phenix }),
  router: () => ({
    default: { replace: vi.fn() },
    pageTitle: (...parts) => [...parts.filter(Boolean), 'phēnix'].join(' - '),
  }),
  api: async (importOriginal) => ({
    ...(await importOriginal()),
    builderApi: api,
  }),
  // Each view, and each test, keeps its unsaved changes in `drafts.store`.
  idb: async (importOriginal) => ({
    ...(await importOriginal()),
    createDraftStore: () => drafts.store,
  }),
};

export const drafts = { store: null };

let wrapper = null;

// Before each test: an empty server, and no unsaved changes in the browser.
// The first one loads the view, which takes a while.
export async function resetView() {
  const [{ createMemoryStore }] = await Promise.all([
    import('./memory-store.js'),
    import('@/views/Builder.vue'),
  ]);

  Object.assign(phenix, {
    username: 'alice',
    auth: true,
    token: null,
    role: {
      name: 'Builder',
      policies: [
        { resources: ['*', '*/*'], resourceNames: ['*'], verbs: ['*'] },
      ],
    },
    logout: vi.fn(),
  });
  Object.assign(server, {
    drafts: new Map(),
    documents: [],
    topologies: [],
    templates: [],
    collections: [],
  });
  drafts.store = createMemoryStore();
  for (const [name, answer] of Object.entries(answers)) {
    api[name].mockReset().mockImplementation(answer);
  }
}

// After each test: the view closes, the page is empty, and the clock, the
// spies and the build's variables are real again, also after a failure.
export function closeView() {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
  wrapper?.unmount();
  wrapper = null;
  document.body.innerHTML = '';
  localStorage.clear();
  sessionStorage.clear();
}

// Puts a draft with this document on the server. `record` is over the fields
// its listing has.
export function addDraft(id, document, record = {}) {
  server.drafts.set(id, { id, document: clone(document), saves: 0, record });
}

// The network goes, so no save gets an answer until the function this returns
// is called.
export function goOffline() {
  const send = api.appendSnapshot.getMockImplementation();

  api.appendSnapshot.mockRejectedValue(new Error('Network Error'));

  return () => api.appendSnapshot.mockImplementation(send);
}

// Waits until `check` throws no more: a draft opens only after a paint.
export const until = (check) => vi.waitFor(check, { interval: 2 });

// Opens the Builder at `path`, once what it asks for as it opens is answered.
// Returns the store, the router and how to find and press its controls.
export async function openBuilder(path = '/builder') {
  const [{ default: Builder }, { useBuilderStore }, { createPinia }] =
    await Promise.all([
      import('@/views/Builder.vue'),
      import('@/builder/store.js'),
      import('pinia'),
    ]);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ROUTES.map((route) =>
      route.name === 'builder'
        ? { ...route, component: Builder, meta: { title: 'Builder' } }
        : { ...route, component: { render: () => h('p', route.name) } },
    ),
  });
  const pinia = createPinia();

  await router.push(path);
  wrapper = mount(
    { render: () => h(RouterView) },
    { attachTo: document.body, global: { plugins: [pinia, router] } },
  );
  await flushPromises();

  const find = (id) => wrapper.find(`[data-testid="${id}"]`);
  const press = async (id) => {
    await wrapper.get(`[data-testid="${id}"]`).trigger('click');
    await flushPromises();
  };

  return {
    wrapper,
    router,
    store: useBuilderStore(pinia),
    view: wrapper.findComponent(Builder),
    find,
    press,
    // Runs the command with this title from the command palette, and then
    // the choices of its next steps.
    command: async (...titles) => {
      await pressKey({ key: 'k', ctrlKey: true });
      for (const title of titles) {
        await find('command-palette-input').setValue(title);
        await wrapper
          .findAll('.builder-command-palette__option')
          .find(
            (option) =>
              option.get('.builder-command-palette__title').text() === title,
          )
          .trigger('click');
        await flushPromises();
      }
    },
  };
}

// Opens the draft `id` of the server in the editor, by its address.
export async function openEditor(id = 'd1') {
  const opened = await openBuilder(`/builder?draft=${id}`);

  await until(() => expect(opened.find('builder-canvas').exists()).toBe(true));
  await flushPromises();

  return opened;
}

// Presses a key where focus is. Tells whether the view took it.
export async function pressKey(init) {
  const event = new KeyboardEvent('keydown', {
    bubbles: true,
    cancelable: true,
    ...init,
  });

  document.activeElement.dispatchEvent(event);
  await flushPromises();

  return event.defaultPrevented;
}

// The title of the open dialog on top, or null.
export const shownDialog = () =>
  [...document.querySelectorAll('dialog[open] h2')]
    .at(-1)
    ?.textContent.trim() ?? null;

// The test id of what has focus, or its tag for an element without one.
export function focused() {
  const element = document.activeElement;

  return element.dataset.testid ?? element.localName;
}
