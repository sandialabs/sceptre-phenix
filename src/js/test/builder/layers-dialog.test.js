// @vitest-environment happy-dom
// The layers editor (LayersDialog.vue) in use: the edits of a set and of a
// diagram, the saves that are refused, and where focus goes when a button
// goes.

import { afterEach, describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

import LayersDialog from '@/components/builder/dialogs/LayersDialog.vue';
import { iconLibrary } from '@/builder/iconLibrary.js';
import { useBuilderStore } from '@/builder/store.js';

import { sampleDocument } from './fixtures.js';
import { ICON_DATA } from './png.js';

const PLANT = {
  id: 'plant',
  name: 'Plant',
  description: 'Two levels.',
  matchConflict: 'lowest',
  layerOutlines: false,
  builtin: false,
  version: 2,
  etag: '"2"',
  layers: [
    { id: 2, label: 'Control' },
    { id: 1, label: 'Field' },
  ],
};
const SITE = { ...PLANT, id: 'site', name: 'Site', builtin: true, version: 1 };

function open({ props = {}, sets = [PLANT, SITE], library, doc } = {}) {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);

  store.doc = { ...sampleDocument().doc, ...doc };
  store.history.reset(store.doc, 'Draft loaded');
  store.fetchLayerSets = vi.fn(async () => {});
  store.layerSets = {
    ...store.layerSets,
    status: 'ready',
    loaded: true,
    items: sets,
    ...library,
  };

  const wrapper = mount(LayersDialog, {
    props,
    attachTo: document.body,
    global: { plugins: [pinia] },
  });
  const by = (testid) => wrapper.find(`[data-testid="${testid}"]`);

  return {
    store,
    wrapper,
    by,
    status: () => by('layers-status').text(),
    error: () => by('layers-error').text(),
    link: () => by('layers-link').text(),
    async click(testid) {
      by(testid).element.focus();
      await by(testid).trigger('click');
      await flushPromises();
    },
  };
}

const editSet = (options) =>
  open({ ...options, props: { mode: 'library', setId: 'plant' } });
const linkTo = (version, name = 'Plant') => ({
  layers: PLANT.layers,
  layerSet: { name, source: { id: 'plant', version } },
});
const focused = () => document.activeElement.dataset.testid;
const rowIds = (wrapper) =>
  wrapper
    .findAll('[data-testid="layer-row"]')
    .map((row) => Number(row.attributes('data-layer-id')));

// A promise that the test answers.
function deferred() {
  const answer = {};

  answer.promise = new Promise((resolve, reject) => {
    Object.assign(answer, { resolve, reject });
  });

  return answer;
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('the editor of a layer set', () => {
  test('each change is said, and Save sends them all', async () => {
    const { store, wrapper, by, click, status } = editSet();

    store.saveLayerSet = vi.fn(async (id, content) => ({ ...content, id }));

    await click('layer-add');
    expect(status()).toBe('Added Layer 3.');
    await wrapper
      .get('[data-layer-id="2"] [data-testid="layer-remove"]')
      .trigger('click');
    expect(status()).toBe('Removed layer Control.');
    expect(rowIds(wrapper)).toEqual([3, 1]);

    await by('layers-outlines').trigger('click');
    expect(status()).toBe('Turned on layer colors for node outlines.');
    await by('layers-outlines').trigger('click');
    expect(status()).toBe('Turned off layer colors for node outlines.');
    await by('layers-conflict').setValue('highest');
    expect(status()).toBe('Set the match conflict rule to highest layer ID.');
    await by('layers-conflict').setValue('lowest');
    expect(status()).toBe('Set the match conflict rule to lowest layer ID.');

    await click('layers-set-icon');
    await click('layers-set-icon-item-server');
    await click('layers-save');

    expect(store.saveLayerSet).toHaveBeenCalledExactlyOnceWith(
      'plant',
      expect.objectContaining({
        name: 'Plant',
        iconKey: 'server',
        layers: [
          { id: 3, label: 'Layer 3' },
          { id: 1, label: 'Field' },
        ],
      }),
      '"2"',
    );
    expect(wrapper.emitted('saved')).toHaveLength(1);
  });

  test('a built-in set ignores its switch', async () => {
    const { by, click, status } = open({
      props: { mode: 'library', setId: 'site' },
    });

    await click('layers-outlines');

    expect(by('layers-outlines').attributes('aria-checked')).toBe('false');
    expect(status()).toBe('');
  });

  test('Cancel with changes asks first, and Discard changes closes', async () => {
    const { wrapper, click, by } = editSet();

    await by('layers-set-name').setValue('Plant 2');
    await click('layers-cancel');
    expect(wrapper.emitted('close')).toBeUndefined();

    await click('confirm-cancel');
    expect(by('builder-confirm').exists()).toBe(false);
    expect(focused()).toBe('layers-cancel');

    await click('layers-cancel');
    await click('confirm-accept');
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('Save refuses a bad name or description with focus on the field, and a set that another version of phenix wrote badly', async () => {
    const { store, wrapper, by, click, error } = editSet({
      sets: [
        { ...PLANT, layers: [{ id: 1, label: 'Field', color: 'chartreuse' }] },
      ],
    });

    store.saveLayerSet = vi.fn();

    await by('layers-set-name').setValue('');
    await click('layers-save');
    expect(focused()).toBe('layers-set-name');
    expect(by('layers-set-name').attributes('aria-invalid')).toBe('true');

    await by('layers-set-name').setValue('Plant');
    await by('layers-set-description').setValue('Bad\u0007description');
    await click('layers-save');
    expect(focused()).toBe('layers-set-description');
    expect(error()).toContain('control characters');

    // The bad color also stops a change of another field of its layer.
    await by('layers-set-description').setValue('');
    await click('layer-icon');
    await click('layer-icon-item-server');
    expect(by('layers-status').text()).toBe('');
    await click('layers-save');
    expect(error()).toMatch(/color/i);
    expect(store.saveLayerSet).not.toHaveBeenCalled();
    expect(wrapper.emitted('close')).toBeUndefined();
  });

  test.each([
    ['plant', 'Edit Layer Set Plant', 'Could not save the layer set.'],
    ['', 'New Layer Set', 'Could not add the layer set.'],
    // Deleted while the page showed it.
    ['gone', 'Edit Layer Set', 'Could not save the layer set.'],
  ])(
    'a refused Save of %j says why, keeps the typed name and focus',
    async (setId, title, message) => {
      const { store, wrapper, by, click, error } = open({
        props: { mode: 'library', setId },
      });
      const refuse = deferred();

      store.saveLayerSet = vi.fn(() => refuse.promise);
      store.createLayerSet = vi.fn(() => refuse.promise);

      expect(wrapper.get('h2').text()).toBe(title);
      await by('layers-set-name').setValue('Mine');
      // The presses after the first send nothing.
      by('layers-save').element.click();
      await click('layers-save');
      await click('layers-save');
      refuse.reject(new Error('Network Error'));
      await flushPromises();

      expect(
        store.saveLayerSet.mock.calls.length +
          store.createLayerSet.mock.calls.length,
      ).toBe(1);
      expect(error()).toContain(message);
      expect(by('layers-set-name').element.value).toBe('Mine');
      expect(focused()).toBe('layers-save');
      expect(wrapper.emitted('close')).toBeUndefined();
    },
  );
});

describe('the custom icons of the layers', () => {
  const layers = [
    { id: 3, label: 'Copy', icon: 'valve' },
    { id: 2, label: 'Shared', icon: 'pump' },
    { id: 1, label: 'Lost', icon: 'gone' },
  ];
  const names = (wrapper) =>
    wrapper
      .findAll('[data-testid="layer-icon"]')
      .map((button) => button.attributes('aria-label').split(': ')[1]);
  const copiesIn = async (dialog) => {
    vi.spyOn(iconLibrary, 'load').mockResolvedValue();
    await dialog.click('layer-icon');
    await dialog.click('layer-icon-item-custom-icon');

    return dialog.wrapper
      .findAll('[data-testid="icon-diagram-list"] > li')
      .map((row) => row.attributes('data-icon'));
  };

  test('a diagram draws its own copy, else the icon of the server', async () => {
    vi.spyOn(iconLibrary, 'lookup').mockImplementation((name) =>
      name === 'pump' ? { name, data: ICON_DATA } : null,
    );

    const dialog = open({
      doc: { layers, icons: { valve: { data: ICON_DATA } } },
    });

    expect(names(dialog.wrapper)).toEqual([
      'valve (custom icon)',
      'pump (custom icon)',
      'gone (custom icon not found)',
    ]);
    expect(await copiesIn(dialog)).toEqual(['valve']);
    dialog.wrapper.unmount();
    expect(await copiesIn(open())).toEqual([]);
  });

  test('a layer set draws the icons of the server only', async () => {
    vi.spyOn(iconLibrary, 'lookup').mockImplementation((name) =>
      name === 'pump' ? { name, data: ICON_DATA } : null,
    );

    const dialog = editSet({
      sets: [{ ...PLANT, layers }],
      doc: { icons: { valve: { data: ICON_DATA } } },
    });

    expect(names(dialog.wrapper)).toEqual([
      'valve (custom icon not found)',
      'pump (custom icon)',
      'gone (custom icon not found)',
    ]);
    expect(await copiesIn(dialog)).toEqual([]);
  });
});

describe('the editor of a diagram', () => {
  test('refuses each change while a conflict is being resolved, and says that nothing changed', async () => {
    const { store, wrapper, by, click, status } = open({ doc: linkTo(1) });
    const before = store.doc;

    store.resolvingConflict = true;
    await click('layer-add');
    await click('layer-remove');
    await click('layers-outlines');
    await click('layers-update');
    await click('layers-unlink');

    expect(store.doc).toBe(before);
    expect(rowIds(wrapper)).toEqual([2, 1]);
    expect(by('layers-unlink').exists()).toBe(true);
    expect(status()).toBe('');
    expect(store.announcement).toMatch(/^Not changed: /);
  });

  test('Update from layer set and Unlink move focus to Save as new set…', async () => {
    const { store, click, status, link } = open({ doc: linkTo(1) });

    await click('layers-update');
    expect(status()).toBe(
      'Updated the layers from layer set Plant, version 2.',
    );
    expect(link()).toBe('Linked to layer set Plant, version 2.');
    expect(focused()).toBe('layers-save-new');

    await click('layers-unlink');
    expect(status()).toBe('Unlinked the layers from layer set Plant.');
    expect(focused()).toBe('layers-save-new');
    expect(store.layerSetLink.status).toBe('unlinked');
  });

  test('names a linked set that the server does not have, and the layer IDs that the list lacks', async () => {
    const { store, link, by } = open({ sets: [SITE], doc: linkTo(1) });

    expect(link()).toBe(
      'Linked to layer set Plant, which is not on this server.',
    );

    const [first, second] = store.doc.nodes;

    store.setNodeLayer(first.id, 7);
    store.setNodeLayer(second.id, 9);
    await flushPromises();
    expect(by('layers-unlisted').text()).toContain('not in this list: 9, 7.');
  });

  test('Apply says when the layers are a copy already, and does nothing with no set to apply', async () => {
    const { store, by, click, status } = open();

    await by('layers-choose').setValue('site');
    await click('layers-apply');
    expect(status()).toBe('Applied layer set Site.');
    await click('layers-apply');
    expect(status()).toBe('The layers are a copy of layer set Site already.');

    const applied = store.doc;

    // A later read of the library has no sets.
    store.layerSets = { ...store.layerSets, items: [] };
    await flushPromises();
    await click('layers-apply');
    expect(store.doc).toBe(applied);
  });

  test.each([
    ['fails again', { status: 'failed', error: 'Offline.' }, 'layers-retry'],
    [
      'finds sets',
      { status: 'ready', loaded: true, items: [PLANT] },
      'layers-choose',
    ],
    [
      'finds no set',
      { status: 'ready', loaded: true, items: [] },
      'layers-save-new',
    ],
  ])('Retry that %s leaves focus on a control', async (_, answer, expected) => {
    const { store, by, click, link } = open({
      library: {
        status: 'failed',
        error: 'Offline.',
        loaded: false,
        items: [],
      },
      doc: linkTo(1),
    });

    expect(link()).toBe('Could not load the layer sets. Offline.');

    store.fetchLayerSets = async () => {
      store.layerSets = { ...store.layerSets, status: 'loading' };
      await flushPromises();
      store.layerSets = { ...store.layerSets, ...answer };
    };
    await click('layers-retry');
    expect(focused()).toBe(expected);

    // Focus that the user moved meanwhile stays.
    if (by('layers-retry').exists()) {
      by('layers-retry').element.click();
      by('layers-done').element.focus();
      await flushPromises();
      expect(focused()).toBe('layers-done');
    }
  });

  test('Save as new set… refuses a bad field with focus on it, and says why the server refused', async () => {
    const { store, wrapper, by, click, error } = open();
    const refuse = deferred();
    const submit = async () => {
      await by('layers-new-set').trigger('submit');
      await flushPromises();
    };

    store.createLayerSet = vi.fn(() => refuse.promise);
    await click('layers-save-new');

    await by('layers-new-name').setValue(' ');
    await submit();
    expect(focused()).toBe('layers-new-name');

    const description = wrapper.get('#layers-new-description');

    await by('layers-new-name').setValue('Mine');
    await description.setValue('Bad\u0007description');
    await submit();
    expect(document.activeElement).toBe(description.element);
    expect(description.attributes('aria-invalid')).toBe('true');

    await description.setValue(' Two levels. ');
    await submit();
    // Enter in the field while the set is saved sends nothing more.
    await submit();
    expect(store.createLayerSet).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ name: 'Mine', description: 'Two levels.' }),
      expect.anything(),
    );
    refuse.reject(new Error('Network Error'));
    await flushPromises();
    expect(error()).toContain('Could not add the layer set.');
    expect(by('layers-new-name').element.value).toBe('Mine');
  });

  test('a refused Save to layer set keeps focus on its button, and no second save starts meanwhile', async () => {
    const { store, by, click, error } = open({
      doc: { ...linkTo(2), layers: [{ id: 1, label: 'Changed' }] },
    });
    const refuse = deferred();

    store.saveToLayerSet = vi.fn(() => refuse.promise);
    await click('layers-save-new');
    store.createLayerSet = vi.fn(() => refuse.promise);
    by('layers-new-set').element.dispatchEvent(new Event('submit'));
    await click('layers-save-to-set');
    expect(store.saveToLayerSet).not.toHaveBeenCalled();
    refuse.reject(new Error('Network Error'));
    await flushPromises();

    await click('layers-save-to-set');
    expect(store.saveToLayerSet).toHaveBeenCalledOnce();
    expect(error()).toContain('Could not save the layer set.');
    expect(focused()).toBe('layers-save-to-set');
  });

  test('a second press of Done while it writes the rows closes once', async () => {
    const { wrapper, by } = open();

    by('layers-done').element.click();
    by('layers-done').element.click();
    await flushPromises();
    expect(wrapper.emitted('close')).toHaveLength(1);
  });
});
