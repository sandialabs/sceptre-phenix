// @vitest-environment happy-dom
// The Builder view with its draft open in other tabs of the browser, or with
// changes that closed tabs left: what it says, when it asks which changes to
// save, and what it does with the answer.

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';

const {
  addDraft,
  api,
  closeView,
  drafts,
  focused,
  goOffline,
  modules,
  openEditor,
  phenix,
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
import { draftKey, tabRecordKey } from '@/builder/idb.js';
import { setDocumentInfo } from '@/builder/model.js';
import { createTabCoordinator, lockName, openChannel } from '@/builder/tabs.js';

import { sampleDocument } from './fixtures.js';

const CHOICE = 'Choose Which Changes to Save';

// Web Locks, as far as the tabs use them: one that is free is held from then
// on, and one that another tab holds does not come free.
const held = new Set();

Object.defineProperty(navigator, 'locks', {
  configurable: true,
  value: {
    async request(name, _, callback) {
      if (held.has(name)) {
        return new Promise(() => {});
      }

      held.add(name);

      return callback({ name });
    },
    query: async () => ({ held: [...held].map((name) => ({ name })) }),
  },
});

let leaveOtherTab = () => {};

beforeEach(async () => {
  const { doc } = sampleDocument();

  await resetView();
  addDraft('d1', { ...doc, metadata: { ...doc.metadata, name: 'Pump' } });
});

afterEach(() => {
  leaveOtherTab();
  leaveOtherTab = () => {};
  closeView();
});

// Another tab of this browser with the draft open. It holds the lock of a tab
// that is open, unless `locked` is false.
function openOtherTab(state, { locked = true } = {}) {
  const tab = createTabCoordinator({
    actor: 'alice',
    draftId: 'd1',
    tab: 'other',
    state,
    channel: openChannel(draftKey('alice', 'd1'), {
      Channel: BroadcastChannel,
    }),
    records: async () => [],
  });

  if (locked) {
    held.add(lockName('other'));
  }
  leaveOtherTab = () => {
    tab.close();
    held.delete(lockName('other'));
  };

  return tab;
}

const waiting = { pending: 2, status: 'offline', changedAt: '2026-01-02' };

describe('another tab with unsaved changes', () => {
  test('is a choice once this tab has some too, which the user can put off', async () => {
    openOtherTab(waiting);

    const { find, press, store, wrapper } = await openEditor();

    await until(() =>
      expect(find('builder-tabs').text()).toMatch(/another tab, which has 2/),
    );
    expect(store.announcement).toBe('This draft is also open in another tab.');

    store.setInfo({ name: 'Relay' });
    await until(() => expect(shownDialog()).toBe(CHOICE));
    await press('tabs-choice-later');
    expect(shownDialog()).toBeNull();

    await find('builder-tabs').get('button').trigger('click');
    expect(shownDialog()).toBe(CHOICE);

    const mine = find('tabs-choice-row-this').get('button');

    await mine.trigger('click');
    await until(() =>
      expect(wrapper.get('.builder-tabs-choice__status').text()).toBe(
        'Downloaded relay.json.',
      ),
    );
  });

  test('does not take focus from a field that is typed into', async () => {
    openOtherTab(waiting);

    const { find, press, store } = await openEditor();

    await until(() => expect(find('builder-tabs').exists()).toBe(true));
    await press('builder-name-edit');
    store.setInfo({ description: 'Two pumps' });
    await until(() =>
      expect(store.announcement).toBe(
        'This draft has unsaved changes in another tab. Choose which to save.',
      ),
    );

    expect(shownDialog()).toBeNull();
    expect(focused()).toBe('builder-name-field');
  });

  test('that is chosen there makes a new draft of the changes here', async () => {
    const other = openOtherTab(waiting);
    const { find, store } = await openEditor();

    await until(() => expect(find('builder-tabs').exists()).toBe(true));
    store.setInfo({ name: 'Relay' });
    await until(() => expect(shownDialog()).toBe(CHOICE));
    other.choose('tab:other');
    await until(() => expect(store.draftId).not.toBe('d1'));
    await flushPromises();

    expect(shownDialog()).toBeNull();
    expect(find('builder-conflict').exists()).toBe(false);
    expect(server.drafts.get(store.draftId).document.metadata.name).toMatch(
      /^Relay/,
    );
    expect(server.drafts.get('d1').document.metadata.name).toBe('Pump');
  });

  test('that is chosen there and saved leaves the panel of a conflict to say it', async () => {
    const other = openOtherTab(waiting);
    const { find, store } = await openEditor();

    await until(() => expect(find('builder-tabs').exists()).toBe(true));
    store.setInfo({ name: 'Relay' });
    await until(() => expect(shownDialog()).toBe(CHOICE));

    const said = store.announcement;

    // The new draft takes a while.
    api.createDraft.mockReturnValue(new Promise(() => {}));
    other.choose('tab:other');
    other.publish({ pending: 0, status: 'idle' });
    await until(() => expect(shownDialog()).toBeNull());

    expect(find('builder-conflict').get('h2').text()).toBe(
      "You chose another tab's changes",
    );
    expect(store.announcement).toBe(said);
  });

  test('that saved them leaves nothing to choose', async () => {
    const other = openOtherTab(waiting);
    const { find, store } = await openEditor();

    await until(() => expect(find('builder-tabs').exists()).toBe(true));
    document.activeElement.blur();
    store.setInfo({ name: 'Relay' });
    await until(() => expect(shownDialog()).toBe(CHOICE));
    other.publish({ pending: 0, status: 'idle' });
    await until(() => expect(shownDialog()).toBeNull());
    await flushPromises();

    expect(store.announcement).toMatch(/^Nothing is left to choose\./);
    // No control opened the choice, so none can take the focus back.
    expect(focused()).toBe('h1');
  });

  test('that is gone when it is chosen leaves the choice open', async () => {
    openOtherTab(waiting, { locked: false });

    const { find, store, wrapper } = await openEditor();

    await until(() => expect(find('builder-tabs').exists()).toBe(true));
    store.setInfo({ name: 'Relay' });
    await until(() => expect(shownDialog()).toBe(CHOICE));
    await find('tabs-choice-row-tab').get('input').setValue(true);
    await wrapper.get('dialog form').trigger('submit');
    await until(() =>
      expect(store.announcement).toBe('That tab is closed. Choose again.'),
    );

    expect(shownDialog()).toBe(CHOICE);
    expect(store.draftId).toBe('d1');
  });
});

describe('changes that closed tabs left', () => {
  // Leaves one unsaved change in each of these closed tabs: another name for
  // the diagram.
  async function leave(...names) {
    const goOnline = goOffline();
    const { store } = await openEditor();

    store.setInfo({ name: 'Changed' });
    await until(() => expect(store.saveState.pending).toBe(1));
    closeView();
    goOnline();

    const [{ key }] = await drafts.store.all();
    const record = await drafts.store.get(key);

    await drafts.store.remove(key);
    for (const name of names) {
      const entries = record.entries.map((entry) => ({
        ...entry,
        snapshot: setDocumentInfo(entry.snapshot, { name }),
      }));

      await drafts.store.put(
        {
          ...record,
          key: tabRecordKey(draftKey(phenix.username, 'd1'), name),
          tab: name,
          entries,
        },
        { write: entries },
      );
    }
  }

  async function openChoice() {
    const opened = await openEditor();

    await until(() => expect(shownDialog()).toBe(CHOICE));

    return {
      ...opened,
      rows: opened.wrapper.findAll('[data-testid="tabs-choice-row-closed"]'),
      choose: async (row) => {
        await row.get('input').setValue(true);
        await opened.wrapper.get('dialog form').trigger('submit');
        await until(() => expect(shownDialog()).toBeNull());
        await flushPromises();
      },
    };
  }

  test.each([
    [['Relay', 'Valve'], 'Saved the changes a closed tab left as a new draft.'],
    [
      ['Relay', 'Valve', 'Tank'],
      'Saved the changes 2 closed tabs left as new drafts.',
    ],
  ])(
    'of %j: one is saved, and the others are new drafts',
    async (names, said) => {
      await leave(...names);

      const { choose, rows, store } = await openChoice();

      expect(rows).toHaveLength(names.length);
      await choose(rows[0]);

      expect(store.announcement).toBe(said);
      expect(server.drafts.size).toBe(names.length);
      expect(server.drafts.get('d1').document.metadata.name).toBe(
        store.doc.metadata.name,
      );
    },
  );

  // '' is a browser where no user signed in.
  test.each(['alice', ''])(
    'of "%s" that cannot be made a new draft stay in this browser, and the page says so',
    async (username) => {
      phenix.username = username;
      await leave('Relay', 'Valve');

      const { choose, find, rows } = await openChoice();

      api.createDraft.mockRejectedValue(refusal(500));
      await choose(rows[0]);
      expect(find('builder-error').text()).toMatch(
        /^Could not save the changes a closed tab left as a new draft\. They are kept in this browser\./,
      );

      // The draft asks about both again the next time it opens.
      closeView();
      expect((await openChoice()).rows).toHaveLength(2);
    },
  );

  test('are chosen once, and a failure nothing else tells is told', async () => {
    await leave('Relay', 'Valve');

    const { find, store, wrapper } = await openChoice();

    vi.spyOn(store, 'loadDraft').mockRejectedValue(new Error('blocked'));
    // Pressed again before the dialog shows that it works.
    wrapper.get('dialog form').trigger('submit');
    wrapper.get('dialog form').trigger('submit');
    await until(() => expect(shownDialog()).toBeNull());

    expect(api.createDraft).toHaveBeenCalledTimes(1);
    expect(find('builder-error').text()).toMatch(
      /Could not save the changes you chose/,
    );
  });

  test('can be downloaded, unless they are gone', async () => {
    await leave('Relay', 'Valve');

    const { rows, wrapper } = await openChoice();
    const [first, second] = rows.map((row) => row.get('button'));
    const status = () => wrapper.get('.builder-tabs-choice__status').text();

    await first.trigger('click');
    await until(() =>
      expect(status()).toMatch(/^Downloaded (relay|valve)\.json\.$/),
    );

    drafts.store.get = async () => {
      throw new Error('blocked');
    };
    await second.trigger('click');
    await until(() =>
      expect(status()).toBe('These changes are no longer in this browser.'),
    );
  });
});
