// @vitest-environment happy-dom
// The Layers tab, mounted: the filter, the cards' selection and keys, the
// batch actions, which keep a built-in set and say so, and what a card's
// actions and Upload say when the server refuses them or does not answer.

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

const save = vi.hoisted(() => vi.fn());
const api = vi.hoisted(() => ({
  listLayerSets: vi.fn(),
  createLayerSet: vi.fn(),
  deleteLayerSet: vi.fn(),
  setDefaultLayerSet: vi.fn(),
  listIcons: vi.fn(),
  getIcon: vi.fn(),
}));

vi.mock('file-saver', () => ({ saveAs: save }));
vi.mock('@/builder/api.js', async (importOriginal) => {
  const actual = await importOriginal();

  return { ...actual, builderApi: api };
});

import BuilderLayerSets from '@/components/builder/BuilderLayerSets.vue';
import { readLayerSet } from '@/builder/api.js';
import { iconLibrary } from '@/builder/iconLibrary.js';
import {
  layerSetFileOf,
  layerSetFileText,
  MAX_LAYER_SET_FILE_BYTES,
} from '@/builder/layerSetFile.js';
import { useBuilderStore } from '@/builder/store.js';

import { ICON_DATA } from './png.js';

const set = (id, name, more = {}) =>
  readLayerSet({
    id,
    name,
    layers: [{ id: 1, label: 'One' }],
    version: 1,
    etag: '"1"',
    ...more,
  });

const PURDUE = set('builtin:purdue', 'Purdue Model', {
  description: 'The levels of the Purdue model.',
  builtin: true,
});
const PLANT = set('plant', 'Plant zones', { description: 'Water plant' });
const OFFICE = set('office', 'Office', { description: 'Desks and printers' });
const SETS = [PURDUE, PLANT, OFFICE];

beforeEach(() => {
  vi.resetAllMocks();
  sessionStorage.clear();
  api.listLayerSets.mockResolvedValue({
    layerSets: SETS,
    defaultId: null,
    defaultEtag: '"0"',
    damaged: 0,
  });
  api.listIcons.mockResolvedValue({ icons: [] });
});

afterEach(() => {
  vi.useRealTimers();
});

function tab(sets = SETS, library = {}) {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);

  store.layerSets = {
    ...store.layerSets,
    status: 'ready',
    loaded: true,
    items: sets,
    ...library,
  };

  const wrapper = mount(BuilderLayerSets, {
    attachTo: document.body,
    global: { plugins: [pinia] },
  });

  return { wrapper, store };
}

const get = (wrapper, testid) => wrapper.get(`[data-testid="${testid}"]`);
const card = (wrapper, id) => wrapper.get(`[data-layer-set="${id}"]`);
const box = (wrapper, id) =>
  card(wrapper, id).get('[data-testid="layer-set-select"]');
const shownIds = (wrapper) =>
  wrapper
    .findAll('[data-testid="layer-sets-list"] > li')
    .map((item) => item.attributes('data-layer-set'));
const countOf = (wrapper) => get(wrapper, 'bulk-count-layer-sets').text();

describe('the filter of the Layers tab', () => {
  test('shows the sets that match by name or description, and says how many', async () => {
    vi.useFakeTimers();

    const { wrapper, store } = tab();
    const field = get(wrapper, 'layer-sets-filter');

    expect(wrapper.get('label[for="layer-sets-filter"]').text()).toBe(
      'Filter Layer Sets',
    );
    expect(field.attributes('type')).toBe('search');
    expect(field.attributes('aria-describedby')).toBe(
      'layer-sets-filter-count',
    );
    expect(get(wrapper, 'layer-sets-filter-count').text()).toBe('');

    await field.setValue('office');
    expect(shownIds(wrapper)).toEqual(['office']);
    expect(get(wrapper, 'layer-sets-filter-count').text()).toBe(
      '1 of 3 layer sets shown.',
    );

    // The description finds a set too, and the count is said once typing
    // stops.
    await field.setValue('water');
    expect(shownIds(wrapper)).toEqual(['plant']);
    await vi.advanceTimersByTimeAsync(500);
    expect(store.announcement).toBe('1 of 3 layer sets shown.');
    expect(store.announcementSlot).toBe('filter');
    expect(sessionStorage.getItem('phenix.builder.filter.layers')).toBe(
      'water',
    );

    await field.setValue('zebra');
    expect(shownIds(wrapper)).toEqual([]);
    expect(get(wrapper, 'layer-sets-filter-none').text()).toBe(
      'No layer sets match the filter.',
    );

    // Escape clears the text, and shows every set again.
    await field.trigger('keydown', { key: 'Escape' });
    expect(field.element.value).toBe('');
    expect(shownIds(wrapper)).toEqual(['builtin:purdue', 'plant', 'office']);
    expect(sessionStorage.getItem('phenix.builder.filter.layers')).toBeNull();
  });

  test('keeps its text for the browser tab, and a hidden set leaves the selection', async () => {
    sessionStorage.setItem('phenix.builder.filter.layers', 'o');

    const { wrapper } = tab();

    expect(get(wrapper, 'layer-sets-filter').element.value).toBe('o');
    await get(wrapper, 'layer-sets-filter').setValue('');
    await get(wrapper, 'bulk-all-layer-sets').setValue(true);
    expect(countOf(wrapper)).toBe('3 of 3 selected');

    await get(wrapper, 'layer-sets-filter').setValue('plant');
    expect(countOf(wrapper)).toBe('1 of 1 selected');
  });
});

describe('selecting layer sets', () => {
  test('a card is a Tab stop named by its set, and its keys select as the drafts page’s do', async () => {
    const { wrapper, store } = tab();
    const purdue = card(wrapper, 'builtin:purdue');
    const office = card(wrapper, 'office');

    expect(purdue.attributes('tabindex')).toBe('0');
    expect(office.attributes('tabindex')).toBe('-1');
    expect(
      purdue
        .attributes('aria-labelledby')
        .split(' ')
        .map((id) => document.getElementById(id).textContent.trim()),
    ).toEqual([expect.stringMatching(/^Purdue Model/), 'not selected']);
    expect(box(wrapper, 'plant').element.labels[0].textContent.trim()).toBe(
      'Select Plant zones',
    );

    purdue.element.focus();
    await purdue.trigger('keydown', { key: ' ' });
    expect(countOf(wrapper)).toBe('1 of 3 selected');
    expect(store.announcement).toBe('1 of 3 selected.');
    expect(purdue.classes()).toContain('is-selected');

    await purdue.trigger('keydown', { key: 'End', shiftKey: true });
    expect(document.activeElement).toBe(office.element);
    expect(countOf(wrapper)).toBe('3 of 3 selected');

    await office.trigger('keydown', { key: 'Escape' });
    expect(countOf(wrapper)).toBe('0 of 3 selected');

    // Shift and a checkbox select the range from the box last pressed.
    await box(wrapper, 'builtin:purdue').setValue(true);
    await box(wrapper, 'office').trigger('click', { shiftKey: true });
    expect(countOf(wrapper)).toBe('3 of 3 selected');
  });

  test('Shift and Space on a checkbox select a range too, and a press without Shift does not', async () => {
    const { wrapper } = tab();
    const office = box(wrapper, 'office');
    const press = async () => {
      await office.trigger('keydown', { key: ' ', shiftKey: true });
    };

    // Space went down with Shift, and the pointer pressed the box instead.
    await box(wrapper, 'builtin:purdue').setValue(true);
    await press();
    await office.trigger('pointerdown');
    await office.setValue(true);
    expect(countOf(wrapper)).toBe('2 of 3 selected');
    await office.setValue(false);

    await box(wrapper, 'builtin:purdue').setValue(false);
    await box(wrapper, 'builtin:purdue').setValue(true);
    await press();
    await office.setValue(true);
    expect(countOf(wrapper)).toBe('3 of 3 selected');
  });

  test('Download selected saves a file for each set, the built-in one too', async () => {
    const { wrapper } = tab();

    await box(wrapper, 'builtin:purdue').setValue(true);
    await box(wrapper, 'office').setValue(true);

    const download = get(wrapper, 'bulk-download-layer-sets');

    expect(download.text()).toBe('Download selected');
    expect(download.find('.builder-icon--download').exists()).toBe(true);
    await download.trigger('click');
    await flushPromises();

    expect(save.mock.calls.map(([, name]) => name)).toEqual([
      'purdue-model.layers.yaml',
      'office.layers.yaml',
    ]);
    expect(get(wrapper, 'layer-sets-status').text()).toBe(
      'Downloaded 2 layer sets.',
    );
  });

  test('with nothing selected, the row’s buttons do nothing and say why', async () => {
    const { wrapper } = tab();

    for (const testid of [
      'bulk-download-layer-sets',
      'bulk-delete-layer-sets',
    ]) {
      const button = get(wrapper, testid);

      expect(button.attributes('aria-disabled'), testid).toBe('true');
      expect(button.attributes('aria-describedby'), testid).toBe(
        'bulk-count-layer-sets',
      );
      await button.trigger('click');
    }

    expect(save).not.toHaveBeenCalled();
    expect(wrapper.find('[data-testid="builder-confirm"]').exists()).toBe(
      false,
    );
  });
});

describe('Delete selected on the Layers tab', () => {
  test('asks once, keeps the built-in set, and lists it in the summary', async () => {
    api.deleteLayerSet.mockResolvedValue(undefined);

    const { wrapper } = tab();

    await get(wrapper, 'bulk-all-layer-sets').setValue(true);

    const remove = get(wrapper, 'bulk-delete-layer-sets');

    expect(remove.classes()).toContain('builder-button--danger');
    expect(remove.find('.builder-icon--trash').exists()).toBe(true);
    await remove.trigger('click');

    const confirm = get(wrapper, 'builder-confirm');

    expect(
      document.getElementById(confirm.attributes('aria-labelledby'))
        .textContent,
    ).toBe('Delete 2 Layer Sets?');
    expect(confirm.text()).toContain(
      'This will delete Plant zones and Office from the server. Diagrams keep their copies of the layers. You cannot undo this. Purdue Model stays because you cannot delete a built-in layer set.',
    );
    expect(get(wrapper, 'confirm-accept').text()).toBe('Delete 2 layer sets');

    await get(wrapper, 'confirm-cancel').trigger('click');
    expect(wrapper.find('[data-testid="builder-confirm"]').exists()).toBe(
      false,
    );
    expect(api.deleteLayerSet).not.toHaveBeenCalled();

    await remove.trigger('click');
    await get(wrapper, 'confirm-accept').trigger('click');
    await flushPromises();

    expect(api.deleteLayerSet.mock.calls.map(([id]) => id)).toEqual([
      'plant',
      'office',
    ]);

    const summary = get(wrapper, 'bulk-summary');

    expect(summary.text()).toContain(
      '1 of 3 layer sets could not be deleted. The other 2 were deleted.',
    );
    expect(summary.text()).toContain(
      'Purdue Model: You cannot delete a built-in layer set.',
    );
    expect(document.activeElement).toBe(summary.element);
  });

  test('while it runs, a card’s Download is off and saves nothing', async () => {
    let finish;

    api.deleteLayerSet.mockReturnValue(
      new Promise((resolve) => {
        finish = resolve;
      }),
    );

    const { wrapper } = tab();

    await box(wrapper, 'plant').setValue(true);
    await box(wrapper, 'office').setValue(true);
    await get(wrapper, 'bulk-delete-layer-sets').trigger('click');
    await get(wrapper, 'confirm-accept').trigger('click');
    await flushPromises();

    const download = card(wrapper, 'builtin:purdue').get(
      '[data-testid="layer-set-download"]',
    );

    expect(download.attributes('aria-disabled')).toBe('true');
    await download.trigger('click');
    await flushPromises();
    expect(save).not.toHaveBeenCalled();
    expect(get(wrapper, 'bulk-progress-layer-sets').text()).toContain(
      'Deleting',
    );

    finish();
    await flushPromises();
    expect(download.attributes('aria-disabled')).toBeUndefined();
  });

  test('with only built-in sets selected, it says why and asks nothing', async () => {
    const { wrapper } = tab();

    await box(wrapper, 'builtin:purdue').setValue(true);
    await get(wrapper, 'bulk-delete-layer-sets').trigger('click');
    await flushPromises();

    expect(wrapper.find('[data-testid="builder-confirm"]').exists()).toBe(
      false,
    );
    expect(get(wrapper, 'bulk-summary').text()).toContain(
      'Purdue Model: You cannot delete a built-in layer set.',
    );
    expect(api.deleteLayerSet).not.toHaveBeenCalled();

    // Dismiss gives focus to Select all.
    await get(wrapper, 'bulk-summary-dismiss').trigger('click');
    await flushPromises();
    expect(wrapper.find('[data-testid="bulk-summary"]').exists()).toBe(false);
    expect(document.activeElement).toBe(
      get(wrapper, 'bulk-all-layer-sets').element,
    );
  });

  test('one set alone asks as its own Delete does, also from the Delete key', async () => {
    const { wrapper } = tab();
    const plant = card(wrapper, 'plant');

    plant.element.focus();
    await plant.trigger('keydown', { key: ' ' });
    await plant.trigger('keydown', { key: 'Delete' });

    const confirm = get(wrapper, 'builder-confirm');

    expect(
      document.getElementById(confirm.attributes('aria-labelledby'))
        .textContent,
    ).toBe('Delete Layer Set Plant zones?');
    expect(confirm.text()).toContain(
      'This will delete the layer set from the server. Diagrams keep their copies of its layers.',
    );
  });
});

const OFFLINE = Object.assign(new Error('Network Error'), {
  code: 'ERR_NETWORK',
});
const STALE = Object.assign(new Error('412'), { response: { status: 412 } });
const UNREACHED =
  'Could not reach the server. Check the connection and try again.';

const action = (wrapper, id, name) =>
  card(wrapper, id).get(`[data-testid="layer-set-${name}"]`);
const errorOf = (wrapper) => get(wrapper, 'layer-sets-error').text();
const statusOf = (wrapper) => get(wrapper, 'layer-sets-status').text();

async function press(button) {
  button.element.focus();
  await button.trigger('click');
  await flushPromises();
}

// Chooses `file` in the page's file dialog; undefined for one cancelled.
async function choose(wrapper, file) {
  const field = get(wrapper, 'layer-sets-file');

  Object.defineProperty(field.element, 'files', {
    configurable: true,
    value: file ? [file] : [],
  });
  await field.trigger('change');
  await flushPromises();
}

const fileOf = (content, name = 'plant.yaml') =>
  Object.assign(new File([content], name), {
    text: async () => content,
  });
const PLANT_FILE = fileOf(layerSetFileText(layerSetFileOf(PLANT).file));

describe('a card’s actions', () => {
  test('Duplicate adds a copy, whose Edit takes focus although the filter hid it', async () => {
    const copy = set('copy', 'Office copy');
    const { wrapper } = tab();

    api.createLayerSet.mockResolvedValue(copy);
    api.listLayerSets.mockResolvedValue({ layerSets: [...SETS, copy] });
    await get(wrapper, 'layer-sets-filter').setValue('desks');
    await press(action(wrapper, 'office', 'duplicate'));

    expect(statusOf(wrapper)).toBe(
      'Added layer set Office copy, a copy of Office.',
    );
    expect(get(wrapper, 'layer-sets-filter').element.value).toBe('');
    expect(document.activeElement).toBe(
      action(wrapper, 'copy', 'edit').element,
    );
  });

  test('Delete asks first, and focus goes to the card now in its place, or stays where it moved to', async () => {
    const { wrapper } = tab();
    const left = (...sets) =>
      api.listLayerSets.mockResolvedValue({ layerSets: sets });
    const accept = () => get(wrapper, 'confirm-accept');

    await press(action(wrapper, 'plant', 'delete'));
    await press(get(wrapper, 'confirm-cancel'));
    expect(wrapper.find('[data-testid="builder-confirm"]').exists()).toBe(
      false,
    );
    expect(api.deleteLayerSet).not.toHaveBeenCalled();

    left(PURDUE, OFFICE);
    await press(action(wrapper, 'plant', 'delete'));
    await press(accept());
    expect(statusOf(wrapper)).toBe('Deleted layer set Plant zones.');
    expect(document.activeElement).toBe(
      action(wrapper, 'office', 'edit').element,
    );

    let finish;

    api.deleteLayerSet.mockReturnValue(
      new Promise((resolve) => (finish = resolve)),
    );
    left(PURDUE);
    await press(action(wrapper, 'office', 'delete'));
    await press(accept());
    get(wrapper, 'layer-sets-filter').element.focus();
    finish();
    await flushPromises();
    expect(shownIds(wrapper)).toEqual(['builtin:purdue']);
    expect(document.activeElement).toBe(
      get(wrapper, 'layer-sets-filter').element,
    );
  });

  test('the only set deleted leaves focus on New layer set', async () => {
    const { wrapper } = tab([OFFICE]);

    api.listLayerSets.mockResolvedValue({ layerSets: [] });
    await press(action(wrapper, 'office', 'delete'));
    await press(get(wrapper, 'confirm-accept'));
    expect(wrapper.find('[data-testid="layer-sets-filter"]').exists()).toBe(
      false,
    );
    expect(document.activeElement).toBe(get(wrapper, 'layer-sets-new').element);
  });

  test.each([
    ['duplicate', 'createLayerSet', OFFLINE, `duplicate Office. ${UNREACHED}`],
    ['delete', 'deleteLayerSet', OFFLINE, `delete Office. ${UNREACHED}`],
    [
      'delete',
      'deleteLayerSet',
      STALE,
      'delete Office. Someone changed it after the list loaded. Check the updated list, then try again.',
    ],
    [
      'default-toggle',
      'setDefaultLayerSet',
      OFFLINE,
      `make Office the default. ${UNREACHED}`,
    ],
  ])('%s that fails says why', async (name, call, error, message) => {
    const { wrapper } = tab();

    api[call].mockRejectedValue(error);
    await press(action(wrapper, 'office', name));
    if (name === 'delete') {
      await press(get(wrapper, 'confirm-accept'));
    }
    expect(errorOf(wrapper)).toBe(`Could not ${message}`);
    expect(shownIds(wrapper)).toContain('office');
  });

  test('Clear default that fails says so, and the set stays the default', async () => {
    const { wrapper } = tab(SETS, { defaultId: 'office' });

    api.setDefaultLayerSet.mockRejectedValue(OFFLINE);
    await press(action(wrapper, 'office', 'default-toggle'));
    expect(errorOf(wrapper)).toBe(`Could not clear the default. ${UNREACHED}`);
    expect(action(wrapper, 'office', 'default').text()).toBe('Default');
  });

  // The browser refuses a file with its own words, or with none.
  test('a download that the browser refuses says so, for one set and for several', async () => {
    const { wrapper } = tab();

    save.mockImplementationOnce(() => {
      throw new Error('No space is left.');
    });
    await press(action(wrapper, 'office', 'download'));
    expect(errorOf(wrapper)).toBe(
      'Could not download Office. No space is left.',
    );
    save.mockImplementationOnce(() => {
      throw new Error('');
    });
    await press(action(wrapper, 'office', 'download'));
    expect(errorOf(wrapper)).toBe('Could not download Office.');

    await get(wrapper, 'bulk-all-layer-sets').setValue(true);
    save
      .mockImplementationOnce(() => {
        throw new Error('No space is left.');
      })
      .mockImplementationOnce(() => {
        throw new Error('');
      });
    await press(get(wrapper, 'bulk-download-layer-sets'));

    const summary = get(wrapper, 'bulk-summary');

    expect(summary.text()).toContain(
      '2 of 3 layer sets could not be downloaded.',
    );
    expect(summary.text()).toContain(
      'Purdue Model: Could not download the file. No space is left.',
    );
    expect(summary.text()).toMatch(
      /Plant zones: Could not download the file\.(?! No)/,
    );
    expect(document.activeElement).toBe(summary.element);

    // Dismiss with no card in the list leaves focus on New layer set.
    await get(wrapper, 'layer-sets-filter').setValue('zebra');
    await press(get(wrapper, 'bulk-summary-dismiss'));
    expect(document.activeElement).toBe(get(wrapper, 'layer-sets-new').element);
  });

  test('a set shows its custom icon, and its file says when it lacks one', async () => {
    api.listIcons.mockResolvedValue({
      icons: [{ id: 'plc', name: 'plc', data: ICON_DATA }],
    });
    api.getIcon.mockRejectedValue(OFFLINE);
    await iconLibrary.load();

    const { wrapper } = tab([
      set('a', 'Known', { icon: 'plc' }),
      set('b', 'Unknown', { icon: 'gone' }),
    ]);

    expect(card(wrapper, 'a').get('h2 img').attributes('src')).toContain(
      ICON_DATA,
    );
    expect(card(wrapper, 'b').find('h2 img').exists()).toBe(false);
    await get(wrapper, 'bulk-all-layer-sets').setValue(true);
    await press(get(wrapper, 'bulk-download-layer-sets'));
    expect(statusOf(wrapper)).toBe(
      'Downloaded 2 layer sets. Some custom icons are not in the file of Unknown.',
    );
  });
});

describe('Upload layer set…', () => {
  test('opens the file dialog, and adds the set of the file, or says why not', async () => {
    const { wrapper } = tab();
    const open = vi.spyOn(get(wrapper, 'layer-sets-file').element, 'click');
    const added = set('new', 'Plant zones 2');

    await press(get(wrapper, 'layer-sets-upload'));
    expect(open).toHaveBeenCalledTimes(1);

    // The dialog was cancelled.
    await choose(wrapper, undefined);
    expect(api.createLayerSet).not.toHaveBeenCalled();

    api.createLayerSet.mockResolvedValue(added);
    api.listLayerSets.mockResolvedValue({ layerSets: [...SETS, added] });
    await choose(wrapper, PLANT_FILE);
    expect(statusOf(wrapper)).toBe(
      'Uploaded plant.yaml as layer set Plant zones 2, with 1 layer.',
    );
    expect(document.activeElement).toBe(action(wrapper, 'new', 'edit').element);

    api.createLayerSet.mockRejectedValue(OFFLINE);
    await choose(wrapper, PLANT_FILE);
    expect(errorOf(wrapper)).toBe(`Could not upload plant.yaml. ${UNREACHED}`);
    expect(wrapper.find('[data-testid="layer-sets-issues"]').exists()).toBe(
      false,
    );
  });

  test('a file that is too large is not read', async () => {
    const { wrapper } = tab();
    const text = vi.fn();

    await choose(wrapper, {
      name: 'big.yaml',
      size: MAX_LAYER_SET_FILE_BYTES + 1,
      text,
    });
    expect(errorOf(wrapper)).toMatch(
      /^Could not upload big\.yaml\. The file is larger than the \d+ MiB limit\.$/,
    );
    expect(text).not.toHaveBeenCalled();
  });

  test('the problems of a file are listed, each with the place it is about, if any', async () => {
    const { wrapper, store } = tab();

    store.uploadLayerSetFile = async () => {
      throw Object.assign(new Error('bad'), {
        issues: [
          { path: 'layers[0].id', message: 'must be a number' },
          { path: '', message: 'names no layer' },
        ],
      });
    };
    await choose(wrapper, PLANT_FILE);
    expect(
      get(wrapper, 'layer-sets-issues')
        .findAll('li')
        .map((issue) => issue.text()),
    ).toEqual(['layers[0].id: must be a number', 'names no layer']);
  });

  test('does nothing while another change runs', async () => {
    const { wrapper } = tab();

    api.createLayerSet.mockReturnValue(new Promise(() => {}));
    await press(action(wrapper, 'office', 'duplicate'));
    await choose(wrapper, PLANT_FILE);
    expect(api.createLayerSet).toHaveBeenCalledTimes(1);

    const open = vi.spyOn(get(wrapper, 'layer-sets-file').element, 'click');

    await press(get(wrapper, 'layer-sets-upload'));
    expect(open).not.toHaveBeenCalled();
  });
});

describe('an answer that comes after the tab closed', () => {
  test.each([
    ['duplicate', (wrapper) => press(action(wrapper, 'office', 'duplicate'))],
    ['upload', (wrapper) => choose(wrapper, PLANT_FILE)],
  ])('to %s keeps the filter', async (_, ask) => {
    const answer = Promise.withResolvers();
    const { wrapper } = tab([OFFICE, PLANT]);

    api.createLayerSet.mockReturnValue(answer.promise);
    await get(wrapper, 'layer-sets-filter').setValue('desks');
    await ask(wrapper);

    wrapper.unmount();
    answer.resolve(set('new', 'New'));
    await flushPromises();
    expect(sessionStorage.getItem('phenix.builder.filter.layers')).toBe(
      'desks',
    );
  });

  test('to a new set keeps the filter when the tab closes before its card takes focus', async () => {
    const { wrapper } = tab([OFFICE, PLANT]);

    api.createLayerSet.mockResolvedValue(set('new', 'New'));
    await get(wrapper, 'layer-sets-filter').setValue('desks');
    await press(get(wrapper, 'layer-sets-new'));
    await get(wrapper, 'layers-set-name').setValue('New');

    // The card takes focus on a timer, which the close comes before.
    vi.useFakeTimers({ toFake: ['setTimeout'] });
    await press(get(wrapper, 'layers-save'));
    expect(api.createLayerSet).toHaveBeenCalledOnce();

    wrapper.unmount();
    await vi.runAllTimersAsync();
    expect(sessionStorage.getItem('phenix.builder.filter.layers')).toBe(
      'desks',
    );
  });
});

describe('a library that cannot be read', () => {
  test('says why, and Retry gives focus to itself while it fails, then to New layer set', async () => {
    const { wrapper } = tab([], {
      status: 'failed',
      error: UNREACHED,
      loaded: false,
    });

    expect(wrapper.text()).toContain(
      `Could not load the layer sets. ${UNREACHED}`,
    );
    expect(wrapper.find('[data-testid="layer-sets-loading"]').exists()).toBe(
      false,
    );
    api.listLayerSets.mockRejectedValueOnce(OFFLINE);
    await press(get(wrapper, 'layer-sets-retry'));
    expect(document.activeElement).toBe(
      get(wrapper, 'layer-sets-retry').element,
    );

    await press(get(wrapper, 'layer-sets-retry'));
    expect(shownIds(wrapper)).toHaveLength(3);
    expect(document.activeElement).toBe(get(wrapper, 'layer-sets-new').element);
  });

  test('Retry leaves focus where it went meanwhile', async () => {
    const { wrapper } = tab(SETS, { status: 'failed', error: UNREACHED });

    await get(wrapper, 'layer-sets-retry').trigger('click');
    get(wrapper, 'layer-sets-filter').element.focus();
    await flushPromises();
    expect(document.activeElement).toBe(
      get(wrapper, 'layer-sets-filter').element,
    );
  });

  test.each([
    [
      1,
      'The server could not read 1 layer set. A newer version of phēnix may have saved it.',
    ],
    [
      2,
      'The server could not read 2 layer sets. A newer version of phēnix may have saved them.',
    ],
  ])('%i that the server could not read shows in a note', (damaged, note) => {
    expect(
      tab(SETS, { damaged }).wrapper.text().replace(/\s+/g, ' '),
    ).toContain(note);
  });
});

test('a card says when its set changed, with or without who changed it', () => {
  const { wrapper } = tab([
    set('a', 'By a user', { updated: '2026-09-28T19:07:00Z', updatedBy: 'al' }),
    set('b', 'By no one', { updated: '2026-09-28T19:07:00Z' }),
  ]);

  expect(card(wrapper, 'a').text()).toMatch(/Updated \S.* by al/);
  expect(card(wrapper, 'b').text()).toMatch(/Updated \S/);
  expect(card(wrapper, 'b').text()).not.toContain(' by ');
});
