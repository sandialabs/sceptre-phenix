// @vitest-environment happy-dom
// The Nodes & Objects column of the open editor: reading the template library
// again, and what the menu of a template of the diagram does.

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';

const {
  addDraft,
  api,
  closeView,
  focused,
  modules,
  openEditor,
  refusal,
  resetView,
  shownDialog,
} = await vi.hoisted(() => import('./view-mount.js'));

vi.mock('@/store.js', modules.phenix);
vi.mock('@/router', modules.router);
vi.mock('@/builder/api.js', modules.api);
vi.mock('@/builder/idb.js', modules.idb);

import { sampleDocument } from './fixtures.js';

beforeEach(resetView);
afterEach(closeView);

describe('Retry, after the template library could not be read', () => {
  beforeEach(() => {
    addDraft('d1', sampleDocument().doc);
    api.listTemplates.mockRejectedValue(refusal(500));
  });

  test('reads it once, and gives its focus to the library button', async () => {
    const { find } = await openEditor();
    const read = Promise.withResolvers();
    const retry = find('palette-library-retry');

    expect(find('palette-library-note').text()).toBe(
      'Could not load the template library.',
    );
    api.listTemplates.mockClear().mockReturnValue(read.promise);
    retry.element.focus();
    await retry.trigger('click');
    // It is still being read.
    await retry.trigger('click');
    expect(retry.attributes('aria-busy')).toBe('true');
    expect(api.listTemplates).toHaveBeenCalledTimes(1);

    read.resolve({ templates: [], collections: [], builtins: [], limits: {} });
    await flushPromises();

    expect(find('palette-library-retry').exists()).toBe(false);
    expect(find('palette-library-note').text()).toBe('');
    expect(focused()).toBe('palette-library');
  });

  test('that fails again keeps the focus', async () => {
    const { find, press } = await openEditor();

    find('palette-library-retry').element.focus();
    await press('palette-library-retry');

    expect(focused()).toBe('palette-library-retry');
  });
});

describe('the menu of a template of the diagram', () => {
  // Opens a draft with one template, made of a device of the sample. `source`
  // is the template of the library it is a copy of.
  async function openTemplate(source) {
    const { doc, alpha } = sampleDocument();

    addDraft('d1', doc);

    const opened = await openEditor();

    opened.store.addTemplate({ name: 'Pump', device: alpha.device, source });
    await flushPromises();

    const [{ id }] = opened.store.doc.templates;

    return {
      ...opened,
      id,
      choose: async (action) => {
        await opened.press(`palette-template-actions-${id}`);
        await opened.press(`palette-template-actions-${id}-item-${action}`);
      },
    };
  }

  test('edits it', async () => {
    const { choose } = await openTemplate();

    await choose('edit');

    expect(shownDialog()).toMatch(/Pump/);
  });

  test('unlinks it from the library, with its menu or its mark, and keeps the focus on it', async () => {
    const { choose, find, id, press, store } = await openTemplate({
      kind: 'library',
      id: 't1',
      version: 1,
    });
    const [copy] = store.doc.templates;
    const { source: _, ...unlinked } = copy;

    await choose('unlink');
    expect(store.doc.templates).toEqual([unlinked]);
    expect(focused()).toBe(`palette-template-actions-${id}`);

    // The library has no t1, which a mark on the entry says. Its Unlink goes
    // with the mark.
    store.undo();
    await flushPromises();
    find(`palette-template-unlink-${id}`).element.focus();
    await press(`palette-template-unlink-${id}`);
    expect(store.doc.templates).toEqual([unlinked]);
    expect(focused()).toBe(`palette-template-diagram-${id}`);
  });

  test('saves it to the library, and tells what the copy there lacks', async () => {
    const { choose, find, store } = await openTemplate();
    const lost = 'The icon valve could not be saved.';

    vi.spyOn(store, 'saveTemplateToLibrary').mockResolvedValueOnce([]);
    await choose('library');
    expect(store.announcement).toBe('Saved Pump to the library.');
    expect(find('canvas-notice').exists()).toBe(false);

    store.saveTemplateToLibrary.mockResolvedValueOnce([lost]);
    await choose('library');
    expect(store.announcement).toBe(`Saved Pump to the library. ${lost}`);
    expect(find('canvas-notice').text()).toMatch(lost);
  });

  test('says why the library refused it', async () => {
    const { choose, find, store } = await openTemplate();

    vi.spyOn(store, 'saveTemplateToLibrary').mockRejectedValue(refusal(403));
    await choose('library');

    expect(find('builder-error').text()).toMatch(/Pump/);
  });

  test('deletes it, but not while a conflict is resolved', async () => {
    const { choose, id, store } = await openTemplate();

    store.resolvingConflict = true;
    await choose('delete');
    expect(store.doc.templates).toHaveLength(1);
    expect(focused()).toBe(`palette-template-actions-${id}`);

    store.resolvingConflict = false;
    await choose('delete');
    expect(store.doc.templates ?? []).toHaveLength(0);
    expect(focused()).toBe('palette-new-template');
  });
});
