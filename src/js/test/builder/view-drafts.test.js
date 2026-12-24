// @vitest-environment happy-dom
// The drafts page of the Builder view, on a server of its own: what a button
// of a card, or of the page, does with the draft, and what a failure leaves.

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';

const {
  addDraft,
  api,
  closeView,
  focused,
  modules,
  openBuilder,
  pressKey,
  refusal,
  resetView,
  server,
  shownDialog,
  until,
} = await vi.hoisted(() => import('./view-mount.js'));

vi.mock('@/store.js', modules.phenix);
vi.mock('@/router', modules.router);
vi.mock('@/builder/api.js', modules.api);
vi.mock('@/builder/idb.js', modules.idb);

import { sampleDocument } from './fixtures.js';

beforeEach(resetView);
afterEach(closeView);

const named = (name) => {
  const { doc } = sampleDocument();

  return { ...doc, metadata: { ...doc.metadata, name } };
};

describe('a new blank diagram', () => {
  test('takes a name that no draft has, also when a draft has no title', async () => {
    addDraft('d1', named(''), { title: '' });
    addDraft('d2', named('x'), { title: '', name: 'Untitled topology' });

    const { find, press } = await openBuilder();

    await press('drafts-blank');
    await until(() => expect(find('builder-canvas').exists()).toBe(true));

    expect(api.createDraft).toHaveBeenCalledTimes(1);
    expect(find('builder-name').text()).toBe('Untitled topology 2');
    expect(focused()).toBe('h1');
  });

  test('is made once, and no other start works while it is made', async () => {
    const { wrapper, find } = await openBuilder();
    const blank = find('drafts-blank');

    // Pressed before the page shows that it is busy.
    blank.element.click();
    blank.element.click();
    find('drafts-import').element.click();
    await until(() => expect(find('builder-canvas').exists()).toBe(true));

    expect(api.createDraft).toHaveBeenCalledTimes(1);
    expect(wrapper.find('dialog').exists()).toBe(false);
  });

  test('that the server refuses leaves the drafts page, with why', async () => {
    api.createDraft.mockRejectedValue(refusal(403));

    const { find, press } = await openBuilder();

    await press('drafts-blank');
    await until(() => expect(find('builder-error').exists()).toBe(true));

    expect(find('builder-error').text()).toMatch(/Could not create the draft/);
    expect(find('builder-canvas').exists()).toBe(false);
  });
});

// A promise that the test settles, for an answer the server takes a while to
// give.
function pending(mock) {
  const answer = Promise.withResolvers();

  mock.mockImplementationOnce(() => answer.promise);

  return answer;
}

describe('Duplicate on a card', () => {
  test('opens the copy, and says which draft it copies once it takes a while', async () => {
    addDraft('d1', named('Pump station'));

    const { find, press, store } = await openBuilder();
    const answer = pending(api.getDraft);

    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    await press('draft-duplicate-d1');
    expect(find('draft-duplicate-d1').attributes('aria-busy')).toBe('true');
    vi.advanceTimersByTime(1000);
    expect(store.announcement).toBe('Duplicating Pump station…');
    vi.useRealTimers();

    answer.resolve({
      draft: {},
      document: named('Pump station'),
      history: null,
      cursor: 0,
      etag: '"1"',
    });
    await until(() => expect(find('builder-canvas').exists()).toBe(true));

    expect(find('builder-name').text()).toBe('Pump station (copy)');
    expect(server.drafts.size).toBe(2);
  });

  test.each([
    ['its other name', { title: '', name: 'pump' }, 'Duplicating pump…'],
    ['no name', { title: '' }, 'Duplicating the draft…'],
  ])('says it for a draft with %s too', async (_, record, said) => {
    addDraft('d1', named('Pump station'), record);

    const { press, store } = await openBuilder();

    pending(api.getDraft);
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    await press('draft-duplicate-d1');
    vi.advanceTimersByTime(1000);

    expect(store.announcement).toBe(said);
  });

  test('of a draft that someone deleted leaves the drafts page, with why', async () => {
    addDraft('d1', named('Pump station'));

    const { find, press } = await openBuilder();

    server.drafts.clear();
    await press('draft-duplicate-d1');

    expect(find('builder-error').text()).toMatch(
      /Could not read the draft to copy/,
    );
    expect(find('builder-canvas').exists()).toBe(false);
    expect(find('draft-duplicate-d1').attributes('aria-busy')).toBeUndefined();
  });

  test('twice makes one copy', async () => {
    addDraft('d1', named('Pump station'));

    const { find } = await openBuilder();
    const copy = find('draft-duplicate-d1').element;

    copy.click();
    copy.click();
    await until(() => expect(find('builder-canvas').exists()).toBe(true));
    await flushPromises();

    expect(api.createDraft).toHaveBeenCalledTimes(1);
  });
});

describe('Publish on a card', () => {
  test('of a draft that cannot be read opens no dialog, and reads the lists again', async () => {
    addDraft('d1', named('Pump station'));
    addDraft('d2', named('Relay'));

    const { find, press, store } = await openBuilder();

    server.drafts.delete('d1');
    // The store itself reads the lists again only for a 404.
    api.getDraft.mockRejectedValueOnce(refusal(500));
    await press('draft-publish-d1');

    expect(shownDialog()).toBeNull();
    expect(find('builder-error').text()).toMatch(/Could not load the draft/);
    expect(find('draft-card-d1').exists()).toBe(false);
    expect(find('draft-card-d2').exists()).toBe(true);

    // Nothing is left of it: Publish in the editor closes to the open draft.
    await press('draft-open-d2');
    await until(() => expect(find('builder-canvas').exists()).toBe(true));
    await press('toolbar-publish');
    await pressKey({ key: 'Escape' });
    expect(shownDialog()).toBeNull();
    expect(store.draftId).toBe('d2');
    expect(store.autosave).not.toBeNull();
  });

  // Opens the dialog of a card's Publish, sends it, and closes the dialog
  // while the server still works. Returns the server's answer.
  async function publishAndClose({ press, wrapper }) {
    await press('draft-publish-d1');
    expect(shownDialog()).toBe('Publish Pump station');

    const answer = pending(api.publish);

    await wrapper.get('dialog form').trigger('submit');
    await flushPromises();
    expect(api.publish).toHaveBeenCalledTimes(1);
    api.listDrafts.mockClear();
    wrapper
      .get('dialog')
      .element.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }),
      );
    await flushPromises();
    expect(shownDialog()).toBeNull();
    expect(api.listDrafts).not.toHaveBeenCalled();

    return answer;
  }

  test('closed while it publishes, reads the lists again once it ends', async () => {
    addDraft('d1', named('Pump station'));

    const opened = await openBuilder();
    const answer = await publishAndClose(opened);

    // The draft is not free for another action yet.
    expect(opened.find('draft-open-d1').attributes('aria-disabled')).toBe(
      'true',
    );

    answer.resolve({
      result: { ok: true, stages: [], draft: {} },
      etag: '"9"',
    });
    await flushPromises();

    expect(api.listDrafts).toHaveBeenCalled();
    expect(opened.find('builder-error').exists()).toBe(false);
    expect(
      opened.find('draft-open-d1').attributes('aria-disabled'),
    ).toBeUndefined();
  });

  test('that fails after its dialog closed says so on the page', async () => {
    addDraft('d1', named('Pump station'));

    const opened = await openBuilder();
    const answer = await publishAndClose(opened);

    answer.reject(refusal(500));
    await flushPromises();

    expect(opened.find('builder-error').text()).toMatch(
      /Could not publish the diagram/,
    );
    expect(api.listDrafts).toHaveBeenCalled();
  });

  test('left with its page while it publishes, reads nothing more', async () => {
    addDraft('d1', named('Pump station'));

    const opened = await openBuilder();
    const answer = await publishAndClose(opened);

    opened.wrapper.unmount();
    answer.resolve({ result: { ok: false, stages: [] }, etag: '' });
    await flushPromises();

    expect(api.listDrafts).not.toHaveBeenCalled();
  });
});

describe('a batch on the drafts page', () => {
  test('that could not delete a draft lists it, until it is dismissed', async () => {
    addDraft('d1', named('Pump station'));
    addDraft('d2', named('Relay'));

    const { find, press } = await openBuilder();

    api.deleteDraft.mockImplementation(async (id) => {
      if (id === 'd2') {
        throw refusal(403);
      }

      return server.drafts.delete(id);
    });
    await find('bulk-all-drafts').setValue(true);
    await press('bulk-delete-drafts');
    await press('confirm-accept');
    await until(() => expect(find('bulk-summary').exists()).toBe(true));

    expect(find('bulk-summary').get('h3').text()).toBe(
      '1 of 2 drafts could not be deleted. The other 1 was deleted.',
    );
    expect(find('bulk-summary').get('li').text()).toMatch(/^Relay: /);
    expect(focused()).toBe('bulk-summary');

    await press('bulk-summary-dismiss');

    expect(find('bulk-summary').exists()).toBe(false);
    expect(focused()).toBe('bulk-all-drafts');
  });
});

// How long after the page shows again the lists are read again.
const RELIST_DELAY_MS = 250;

describe('the lists', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  });

  // The user comes back to the page.
  async function comeBack() {
    window.dispatchEvent(new Event('focus'));
    vi.advanceTimersByTime(RELIST_DELAY_MS);
    await flushPromises();
  }

  test('are read again when the page shows again', async () => {
    const { find } = await openBuilder();

    addDraft('d1', named('Pump station'));
    await comeBack();
    expect(find('draft-card-d1').exists()).toBe(true);

    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    addDraft('d2', named('Relay'));
    await comeBack();
    expect(find('draft-card-d2').exists()).toBe(false);
  });

  test('are not read while a dialog is open, or while the page says what failed', async () => {
    addDraft('d1', named('Pump station'));

    const { find, press } = await openBuilder();

    await press('draft-delete-d1');
    await press('confirm-cancel');
    await press('drafts-settings');
    api.listDrafts.mockClear();
    await comeBack();
    expect(api.listDrafts).not.toHaveBeenCalled();

    document
      .querySelector('dialog')
      .dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }),
      );
    api.getDraft.mockRejectedValueOnce(refusal(500));
    await press('draft-open-d1');
    await comeBack();
    expect(find('builder-error').text()).toMatch(/Could not load the draft/);
    expect(api.listDrafts).not.toHaveBeenCalled();

    // A list that could not be read is read again, and then says no more.
    await press('builder-error-dismiss');
    api.listDrafts.mockRejectedValueOnce(refusal(500));
    await comeBack();
    expect(find('builder-error').text()).toMatch(/Could not list drafts/);
    await comeBack();
    expect(find('builder-error').exists()).toBe(false);
  });

  test('asked for while they are read, are read once more when that ends', async () => {
    const first = pending(api.listDocuments);
    const { find, press } = await openBuilder();

    // The user makes a diagram and leaves it, which reads the lists again
    // before the first read ended.
    vi.useRealTimers();
    await press('drafts-blank');
    await until(() => expect(find('builder-canvas').exists()).toBe(true));

    const second = pending(api.listDocuments);

    await press('editor-back');
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    await comeBack();
    api.listDrafts.mockClear();

    first.resolve([]);
    await flushPromises();
    vi.advanceTimersByTime(RELIST_DELAY_MS);
    expect(api.listDrafts).not.toHaveBeenCalled();

    second.resolve([]);
    await flushPromises();
    vi.advanceTimersByTime(RELIST_DELAY_MS);
    expect(api.listDrafts).toHaveBeenCalledTimes(1);
  });

  test('in the editor, only the libraries are read again', async () => {
    addDraft('d1', named('Pump station'));
    vi.useRealTimers();

    const { find, press } = await openBuilder();

    await press('draft-open-d1');
    await until(() => expect(find('builder-canvas').exists()).toBe(true));
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });

    const libraries = [api.listTemplates, api.listLayerSets, api.listIcons];

    for (const read of [...libraries, api.listDrafts]) {
      read.mockClear();
    }
    await comeBack();

    for (const read of libraries) {
      expect(read).toHaveBeenCalledTimes(1);
    }
    expect(api.listDrafts).not.toHaveBeenCalled();
  });
});

describe('a published diagram', () => {
  const published = {
    id: 'p1',
    name: 'Pump station',
    kind: 'Topology',
    target: 'pump',
    experiment: 'pump-run',
  };

  test('opens read-only: a panel says so, and its name cannot be edited', async () => {
    server.documents = [{ ...published, document: named('Pump station') }];

    const { find, press } = await openBuilder();

    await press('draft-open-p1');
    await until(() => expect(find('builder-published').exists()).toBe(true));

    expect(find('builder-published').text()).toMatch(
      /viewing the published diagram Pump station/,
    );
    expect(find('builder-name-edit').exists()).toBe(false);
  });

  test('with Exp opens its experiment, or says that it is gone', async () => {
    server.documents = [published];

    const { find, press, router } = await openBuilder();

    api.experimentState.mockRejectedValueOnce(refusal(404));
    await press('published-experiment-p1');
    await until(() => expect(find('builder-error').exists()).toBe(true));
    expect(router.currentRoute.value.name).toBe('builder');

    await press('published-experiment-p1');
    await until(() =>
      expect(router.currentRoute.value).toMatchObject({
        name: 'experiment',
        params: { id: 'pump-run' },
      }),
    );
  });
});

describe('a link to the Builder', () => {
  test('that names no draft says so', async () => {
    const { find } = await openBuilder('/builder?draft=file/plant');

    expect(find('builder-error').text()).toMatch(
      /This link does not name a draft/,
    );
    expect(api.getDraft).not.toHaveBeenCalled();
  });

  test('to a topology that is not there says so', async () => {
    server.topologies = [{ name: 'pump' }, null];

    const { find } = await openBuilder('/builder?topology=plant');

    expect(find('builder-error').text()).toMatch(
      /Topology plant does not exist, or your role cannot read it/,
    );
  });
});
