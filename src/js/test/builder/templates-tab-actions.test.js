// @vitest-environment happy-dom
// What the Node Templates tab's buttons do, mounted and pressed: collections
// that take or lose templates, Duplicate, Export, Delete and Retry, where
// focus goes, and what the page says when the server refuses.

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

const save = vi.hoisted(() => vi.fn());
const api = vi.hoisted(() => ({
  listTemplates: vi.fn(),
  createTemplates: vi.fn(),
  updateTemplateCollection: vi.fn(),
  deleteTemplates: vi.fn(),
}));

vi.mock('file-saver', () => ({ saveAs: save }));
vi.mock('@/builder/api.js', async (importOriginal) => {
  const actual = await importOriginal();

  return { ...actual, builderApi: api };
});

import BuilderTemplates from '@/components/builder/BuilderTemplates.vue';
import { createDocument } from '@/builder/model.js';
import { useBuilderStore } from '@/builder/store.js';

import { libraryOf } from './fixtures.js';

const OFFLINE = Object.assign(new Error('Network Error'), {
  code: 'ERR_NETWORK',
});
const UNREACHED =
  'Could not reach the server. Check the connection and try again.';

const template = (id, init = {}) => ({
  id,
  name: id.toUpperCase(),
  device: {
    iconKey: 'router',
    spec: {
      type: 'VirtualMachine',
      general: { hostname: id, description: '', vm_type: 'kvm' },
      hardware: { os_type: 'linux', drives: [{ image: `${id}.qc2` }] },
      network: { interfaces: [] },
    },
  },
  ...init,
});

const TEMPLATES = ['plc', 'hmi', 'rtu'].map((id) => template(id));
const FLOOR = { id: 'floor', name: 'Floor', templateIds: ['plc', 'hmi'] };
// The server lists no templateIds for a collection it holds none for.
const EMPTY = { id: 'empty', name: 'Empty', templateIds: undefined };
const SERVER = [
  template('fw', { source: 'preloaded', description: 'A firewall.' }),
  template('sw', { source: 'preloaded', device: { spec: {} } }),
];
const VENDOR = {
  id: 'vendor',
  name: 'Vendor',
  source: 'preloaded',
  description: 'Of the vendor.',
  templateIds: ['fw', 'sw'],
};

beforeEach(() => {
  vi.resetAllMocks();
  sessionStorage.clear();
  // An export starts after the next paint: here, at once.
  vi.stubGlobal('requestAnimationFrame', undefined);
});

afterEach(() => {
  document.body.replaceChildren();
  vi.unstubAllGlobals();
});

// The tab on `library`, which the server lists too, showing the list `show`.
async function openTab({
  templates = [...TEMPLATES, ...SERVER],
  collections = [FLOOR, EMPTY, VENDOR],
  show = '',
  ...rest
} = {}) {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);
  const listed = libraryOf({ templates, collections, ...rest });
  // What the server lists from now on.
  const lists = (changes = {}) =>
    api.listTemplates.mockResolvedValue({
      templates: listed.items,
      collections: listed.collections,
      builtins: [],
      damaged: false,
      limits: {},
      ...changes,
    });
  const tab = document.createElement('button');

  tab.id = 'tab-templates';
  document.body.append(tab);
  store.doc = createDocument({ name: 'Plant' });
  store.templates = listed;
  store.fetchDisks = vi.fn();
  lists();

  const wrapper = mount(BuilderTemplates, {
    attachTo: document.body,
    global: { plugins: [pinia] },
  });
  const get = (testid) => wrapper.get(`[data-testid="${testid}"]`);

  if (show) {
    await get('templates-show').setValue(show);
  }

  return {
    wrapper,
    store,
    listed,
    lists,
    tab,
    get,
    find: (testid) => wrapper.find(`[data-testid="${testid}"]`),
    select: async (...ids) => {
      for (const id of ids) {
        await get(`template-select-${id}`).setValue(true);
      }
    },
    collect: async (id) => {
      await press(get('bulk-collect-templates'));
      await press(get(`bulk-collect-templates-item-${id}`));
    },
    count: () => get('bulk-count-templates').text(),
    said: () => store.announcement,
    error: () => store.error,
  };
}

async function press(button) {
  button.element.focus();
  await button.trigger('click');
  await flushPromises();
}

describe('Add to collection', () => {
  test('sends the templates that the collection does not hold yet, and says when it holds them all', async () => {
    const { select, collect, said } = await openTab();

    await select('plc');
    await collect('floor');
    expect(said()).toBe('PLC is already in Floor.');
    await select('hmi');
    await collect('floor');
    expect(said()).toBe('The selected templates are already in Floor.');
    expect(api.updateTemplateCollection).not.toHaveBeenCalled();

    await select('rtu');
    await collect('floor');
    await collect('empty');
    expect(
      api.updateTemplateCollection.mock.calls.map(([id, content]) => [
        id,
        content.templateIds,
      ]),
    ).toEqual([
      ['floor', ['plc', 'hmi', 'rtu']],
      ['empty', ['plc', 'hmi', 'rtu']],
    ]);
  });

  test('a new collection starts with the selected templates', async () => {
    const { wrapper, select, collect } = await openTab();

    await select('plc', 'rtu');
    await collect('new-collection');
    expect(wrapper.emitted('collection')).toEqual([
      [{ templateIds: ['plc', 'rtu'] }],
    ]);
  });
});

describe('Remove from collection', () => {
  test('takes the selected templates out, with focus on Select all, then on the tab', async () => {
    const { select, get, lists, listed, said, tab } = await openTab({
      show: 'floor',
    });
    const holding = (templateIds) =>
      lists({
        collections: listed.collections.map((entry) =>
          entry.id === 'floor' ? { ...entry, templateIds } : entry,
        ),
      });
    const remove = () => press(get('bulk-uncollect-templates'));

    // With nothing selected, it does nothing, and says why.
    await remove();
    expect(api.updateTemplateCollection).not.toHaveBeenCalled();

    holding(['hmi']);
    await select('plc');
    await remove();
    expect(said()).toContain('PLC');
    expect(document.activeElement).toBe(get('bulk-all-templates').element);

    holding([]);
    await select('hmi');
    await remove();
    expect(document.activeElement).toBe(tab);
  });

  test('a second press while the first runs sends nothing', async () => {
    const { select, get } = await openTab({ show: 'floor' });

    api.updateTemplateCollection.mockReturnValue(new Promise(() => {}));
    await select('plc');
    await press(get('bulk-uncollect-templates'));
    await press(get('bulk-uncollect-templates'));
    expect(api.updateTemplateCollection).toHaveBeenCalledTimes(1);
  });
});

describe('Duplicate', () => {
  test('a read-only collection goes to the library as a collection of its own, with its description', async () => {
    const { get, said } = await openTab({ show: 'preloaded:vendor' });

    api.createTemplates.mockResolvedValue({ created: [], collection: null });
    await press(get('collection-duplicate'));

    const [{ templates, collection }] = api.createTemplates.mock.calls[0];

    expect(templates.map((copy) => copy.name)).toEqual(['FW', 'SW']);
    expect(collection).toEqual({
      name: 'Vendor',
      description: 'Of the vendor.',
    });
    expect(said()).toBe('Added a copy of collection Vendor to the library.');
  });

  test('one with no description or no templates copies neither', async () => {
    const plain = { ...VENDOR, description: '' };
    const some = await openTab({
      collections: [plain],
      show: 'preloaded:vendor',
    });

    api.createTemplates.mockResolvedValue({ created: [], collection: null });
    await press(some.get('collection-duplicate'));
    expect(api.createTemplates.mock.calls[0][0].collection).toEqual({
      name: 'Vendor',
    });
    some.wrapper.unmount();

    const none = await openTab({
      collections: [{ ...plain, templateIds: [] }],
      show: 'preloaded:vendor',
    });

    expect(none.get('templates-empty').text()).toBe(
      'This collection has no templates.',
    );
    await press(none.get('collection-duplicate'));
    await press(none.get('collection-export'));
    expect(api.createTemplates).toHaveBeenCalledTimes(1);
    expect(save).not.toHaveBeenCalled();
  });

  test('selected templates are copied, and leave the selection, so a second press adds none', async () => {
    const { get, select, count } = await openTab({ show: 'preloaded:vendor' });
    const duplicate = () => press(get('bulk-duplicate-templates'));

    await duplicate();
    expect(api.createTemplates).not.toHaveBeenCalled();

    api.createTemplates.mockResolvedValue({ created: [], collection: null });
    await select('preloaded-fw');
    await duplicate();
    await duplicate();
    expect(api.createTemplates).toHaveBeenCalledTimes(1);
    expect(count()).toBe('0 of 2 selected');
  });

  test('sends nothing to a library that has no room, and says how many it can have', async () => {
    const { get, error } = await openTab({
      show: 'preloaded:vendor',
      limits: { templates: 4 },
    });

    await press(get('collection-duplicate'));
    expect(api.createTemplates).not.toHaveBeenCalled();
    expect(error()).toBe(
      'Could not duplicate collection Vendor. The library can have at most 4 templates. Delete some first.',
    );
  });
});

describe('Export', () => {
  test('saves one template, the selection or the collection, each as a file', async () => {
    const { get, select } = await openTab({ show: 'floor' });

    await press(get('bulk-export-templates'));
    expect(save).not.toHaveBeenCalled();

    await press(get('template-export-plc'));
    await press(get('collection-export'));
    await select('hmi');
    await press(get('bulk-export-templates'));

    const files = await Promise.all(
      save.mock.calls.map(async ([blob, name]) => [name, await blob.text()]),
    );

    expect(files.map(([name]) => name.split('.')[0])).toEqual([
      'plc',
      'floor',
      'floor',
    ]);
    expect(files.map(([, text]) => /name: HMI/.test(text))).toEqual([
      false,
      true,
      true,
    ]);
    expect(files.map(([, text]) => /name: PLC/.test(text))).toEqual([
      true,
      true,
      false,
    ]);
  });

  test('a card of the server exports its description too', async () => {
    const { get } = await openTab({ show: 'preloaded:vendor' });

    await press(get('template-export-preloaded-fw'));
    expect(await save.mock.calls[0][0].text()).toContain('A firewall.');
  });

  // The browser refuses a file with its own words, or with none.
  test.each([
    [
      'No space is left.',
      'Could not download the templates. No space is left.',
    ],
    ['', 'Could not download the templates.'],
  ])('that the browser refuses with "%s" says so', async (reason, message) => {
    const { get, error } = await openTab();

    save.mockImplementation(() => {
      throw new Error(reason);
    });
    await press(get('template-export-plc'));
    expect(error()).toBe(message);
  });
});

describe('Delete', () => {
  test('selected templates go, with focus on Select all, and a collection goes, with focus on Show', async () => {
    const { get, find, select, lists, listed, said } = await openTab();

    // Nothing is selected, so nothing is asked.
    await press(get('bulk-delete-templates'));
    expect(find('builder-confirm').exists()).toBe(false);

    api.deleteTemplates.mockResolvedValue({ templates: 1, collections: 0 });
    await select('rtu');
    await press(get('bulk-delete-templates'));
    lists({ templates: listed.items.filter((item) => item.id !== 'rtu') });
    await press(get('confirm-accept'));
    expect(find('template-card-rtu').exists()).toBe(false);
    expect(document.activeElement).toBe(get('bulk-all-templates').element);

    await get('templates-show').setValue('floor');
    await press(get('collection-delete'));
    lists({ collections: [] });
    await press(get('confirm-accept'));
    expect(said()).toBe('Deleted collection Floor.');
    expect(document.activeElement).toBe(get('templates-show').element);
  });
});

// Each change with a server that does not answer it: the page says what could
// not be done, and focus stays on the button that asked.
test.each([
  [
    'Add to collection',
    { ids: ['rtu'] },
    'updateTemplateCollection',
    async ({ collect }) => {
      await collect('floor');
      return 'bulk-collect-templates';
    },
    'add to collection Floor',
  ],
  [
    'Remove from collection',
    { show: 'floor', ids: ['plc'] },
    'updateTemplateCollection',
    async ({ get }) => {
      await press(get('bulk-uncollect-templates'));
      return 'bulk-uncollect-templates';
    },
    'remove from collection Floor',
  ],
  [
    'Duplicate collection',
    { show: 'preloaded:vendor' },
    'createTemplates',
    async ({ get }) => {
      await press(get('collection-duplicate'));
      return 'collection-duplicate';
    },
    'duplicate collection Vendor',
  ],
  [
    'Duplicate selected',
    { show: 'preloaded:vendor', ids: ['preloaded-fw', 'preloaded-sw'] },
    'createTemplates',
    async ({ get }) => {
      await press(get('bulk-duplicate-templates'));
      return 'bulk-duplicate-templates';
    },
    'duplicate 2 templates',
  ],
  [
    'Delete selected',
    { ids: ['plc'] },
    'deleteTemplates',
    async ({ get }) => {
      await press(get('bulk-delete-templates'));
      await press(get('confirm-accept'));
      return 'bulk-delete-templates';
    },
    'delete the template',
  ],
  [
    'Delete collection',
    { show: 'floor' },
    'deleteTemplates',
    async ({ get }) => {
      await press(get('collection-delete'));
      await press(get('confirm-accept'));
      return 'collection-delete';
    },
    'delete collection Floor',
  ],
])('%s that fails says why', async (_, { ids = [], show }, call, act, what) => {
  const opened = await openTab({ show });

  api[call].mockRejectedValue(OFFLINE);
  await opened.select(...ids);
  const asked = await act(opened);
  expect(opened.error()).toBe(`Could not ${what}. ${UNREACHED}`);
  expect(document.activeElement).toBe(opened.get(asked).element);
  if (ids.length) {
    expect(opened.count()).toContain(`${ids.length} of`);
  }
});

test('Retry reads the library again, and gives focus to the tab once it goes', async () => {
  const { store, listed, get, find, tab } = await openTab();

  store.templates = { ...listed, status: 'failed', error: UNREACHED };
  await flushPromises();
  api.listTemplates.mockRejectedValueOnce(OFFLINE);
  await press(get('templates-retry'));
  expect(document.activeElement).toBe(get('templates-retry').element);

  await press(get('templates-retry'));
  expect(find('templates-retry').exists()).toBe(false);
  expect(document.activeElement).toBe(tab);
});

test('an empty library says how to start, and where the other templates are', async () => {
  const { get } = await openTab({ templates: [], collections: [] });

  expect(get('templates-empty').text()).toBe(
    'The library has no templates. Select New template to make one. Built-in templates and server collections are under Show.',
  );
});
