// @vitest-environment happy-dom
// Leaving the open draft of the Builder view with changes that the server
// does not have: what the question says, what Stay keeps, and what the Drafts
// button, the libraries' commands and the Node Editor do when what they are
// about is gone.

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
  openBuilder,
  openEditor,
  pressKey,
  resetView,
  server,
  shownDialog,
  until,
} = await vi.hoisted(() => import('./view-mount.js'));

vi.mock('@/store.js', modules.phenix);
vi.mock('@/router', modules.router);
vi.mock('@/builder/api.js', modules.api);
vi.mock('@/builder/idb.js', modules.idb);

import { afterPaint } from '@/builder/busy.js';
import BuilderTemplates from '@/components/builder/BuilderTemplates.vue';

import { sampleDocument } from './fixtures.js';

beforeEach(resetView);
afterEach(closeView);

const LEAVE = 'Leave with Unsaved Changes?';

const named = (name, doc = sampleDocument().doc) => ({
  ...doc,
  metadata: { ...doc.metadata, name },
});

// Opens a draft and changes its name, with no network to save the change.
async function openUnsaved() {
  addDraft('d1', named('Pump station'));

  const opened = await openEditor();
  const goOnline = goOffline();

  opened.store.setInfo({ name: 'Relay' });
  await until(() => expect(opened.store.saveState.pending).toBe(1));

  return { ...opened, goOnline };
}

const question = () => document.getElementById('leave-unsaved-message');

describe('the question before the open draft is left', () => {
  test('says that the changes are kept in this browser', async () => {
    const { command, press, find } = await openUnsaved();

    await command('Upload…');
    expect(shownDialog()).toBe(LEAVE);
    expect(question().textContent.trim()).toBe(
      'Your 1 unsaved change is kept in this browser and saved when you ' +
        'next open this draft, unless you log out first.',
    );

    await press('confirm-cancel');
    expect(shownDialog()).toBeNull();
    expect(find('builder-name').text()).toBe('Relay');
  });

  test.each([
    [1, 'leaving loses it.'],
    [2, 'leaving loses them.'],
  ])(
    'says that leaving loses %i change that this browser cannot keep',
    async (edits, lost) => {
      addDraft('d1', named('Pump station'));

      const { command, store } = await openEditor();

      goOffline();
      drafts.store.put = async () => {
        throw new Error('full');
      };
      for (let edit = 1; edit <= edits; edit += 1) {
        store.setInfo({ description: `Pump ${edit}` });
      }
      await until(() => expect(store.saveState.pending).toBe(edits));
      await command('Upload…');

      expect(question().textContent).toMatch(/kept only in this tab, so /);
      expect(question().textContent.trim().endsWith(lost)).toBe(true);
    },
  );

  test('goes, and the draft is left, once a save lands', async () => {
    const { command, goOnline, store } = await openUnsaved();

    await command('Upload…');
    expect(shownDialog()).toBe(LEAVE);
    goOnline();
    await store.saveNow();
    await flushPromises();

    expect(shownDialog()).toMatch(/^Upload/);
  });

  test('counts the changes of the drafts closed before too', async () => {
    addDraft('d1', named('Pump station'));
    addDraft('d2', named('Relay'));

    const opened = await openBuilder();
    const { press, router, store, find } = opened;

    goOffline();
    // Opens a draft, changes it and closes it again.
    async function change(id) {
      await press(`draft-open-${id}`);
      await until(() => expect(find('builder-canvas').exists()).toBe(true));
      store.setInfo({ description: 'Changed' });
      await until(() => expect(store.saveState.pending).toBe(1));
      await press('editor-back');
      await until(() => expect(find('drafts-blank').exists()).toBe(true));
    }

    await change('d1');
    router.push('/experiments');
    await until(() => expect(shownDialog()).toBe(LEAVE));
    expect(question().textContent.trim()).toBe(
      'Your 1 unsaved change to a draft you closed is kept in this browser ' +
        'and saved when you next open that draft, unless you log out first.',
    );
    await press('confirm-cancel');

    await change('d2');
    router.push('/experiments');
    await until(() => expect(shownDialog()).toBe(LEAVE));
    expect(question().textContent.trim()).toBe(
      'Your 2 unsaved changes to drafts you closed are kept in this browser ' +
        'and saved when you next open those drafts, unless you log out first.',
    );
    await press('confirm-accept');
    await until(() =>
      expect(router.currentRoute.value.path).toBe('/experiments'),
    );
  });
});

describe('Stay', () => {
  test.each(['Duplicate draft…', 'Combine included nodes into a new draft'])(
    'makes no new draft for %s',
    async (title) => {
      const { doc } = sampleDocument();

      addDraft('d1', {
        ...doc,
        source: {
          kind: 'topology',
          name: 'root',
          includeTopologies: ['shared'],
        },
        nodes: doc.nodes.map((node) =>
          node.device
            ? { ...node, device: { ...node.device, includedFrom: 'shared' } }
            : node,
        ),
      });

      const { command, press, store } = await openEditor();

      goOffline();
      store.setInfo({ name: 'Relay' });
      await until(() => expect(store.saveState.pending).toBe(1));
      await command(title);
      expect(shownDialog()).toBe(LEAVE);
      await press('confirm-cancel');
      // Combine starts only after a paint.
      await afterPaint();
      await flushPromises();

      expect(api.createDraft).not.toHaveBeenCalled();
      expect(store.draftId).toBe('d1');
    },
  );
});

describe('the Drafts button', () => {
  test('waits for the save of changes that this browser cannot keep', async () => {
    addDraft('d1', named('Pump station'));

    const { find, press, store } = await openEditor();
    const save = Promise.withResolvers();
    const send = api.appendSnapshot.getMockImplementation();

    drafts.store.put = async () => {
      throw new Error('full');
    };
    api.appendSnapshot.mockImplementation(async (...args) => {
      await save.promise;

      return send(...args);
    });
    store.setInfo({ name: 'Relay' });
    await until(() => expect(store.saveState.storageFailed).toBe(true));
    await press('editor-back');
    expect(find('editor-back').text()).toBe('Saving…');

    save.resolve();
    await until(() => expect(find('drafts-blank').exists()).toBe(true));
    expect(server.drafts.get('d1').document.metadata.name).toBe('Relay');
  });

  test('of a draft that someone deleted leaves focus on the tab', async () => {
    addDraft('d1', named('Pump station'));

    const { find, press } = await openEditor();

    server.drafts.clear();
    await press('editor-back');
    await until(() => expect(find('drafts-blank').exists()).toBe(true));
    await until(() => expect(focused()).toBe('drafts-tab-drafts'));
  });
});

describe('the libraries', () => {
  const template = {
    id: 't1',
    source: 'library',
    version: 1,
    etag: '"1"',
    name: 'Pump',
    description: '',
    collections: ['c1'],
    device: { type: 'VirtualMachine', os: 'linux' },
  };
  const collection = {
    id: 'c1',
    source: 'library',
    version: 1,
    etag: '"1"',
    name: 'Plant',
    description: '',
    templateIds: ['t1'],
  };

  beforeEach(() => {
    server.templates = [template];
    server.collections = [collection];
    api.listIcons.mockImplementation(async () => ({
      icons: [{ name: 'valve', mediaType: 'image/png', etag: '"1"' }],
      maxIcons: 100,
      etag: '"1"',
    }));
  });

  test('open from the editor, on the drafts page', async () => {
    addDraft('d1', named('Pump station'));

    const { command, find } = await openEditor();

    await command('Open Node Templates library');
    await until(() =>
      expect(find('drafts-tab-templates').attributes('aria-selected')).toBe(
        'true',
      ),
    );
  });

  test('stay closed while the user stays in the draft', async () => {
    addDraft('d1', named('Pump station'));

    const { command, find, press, store } = await openEditor();

    drafts.store.put = async () => {
      throw new Error('full');
    };
    goOffline();
    store.setInfo({ name: 'Relay' });
    await until(() => expect(store.saveState.storageFailed).toBe(true));
    for (const steps of [
      ['Open Node Templates library'],
      ['Find icon', 'valve'],
    ]) {
      await command(...steps);
      expect(shownDialog()).toBe(LEAVE);
      await press('confirm-cancel');
      expect(find('builder-canvas').exists()).toBe(true);
    }
  });

  test('show a collection, or an icon, from the drafts page', async () => {
    const { command, find } = await openBuilder();

    await command('Find collection', 'Plant');
    expect(find('drafts-tab-templates').attributes('aria-selected')).toBe(
      'true',
    );
    await command('Find icon', 'valve');
    expect(find('drafts-tab-icons').attributes('aria-selected')).toBe('true');
  });

  test('open no dialog on a template or collection that is gone', async () => {
    const { wrapper } = await openBuilder();
    const templates = wrapper.getComponent(BuilderTemplates);
    const open = async (event, options) => {
      templates.vm.$emit(event, options);
      await flushPromises();

      return shownDialog();
    };

    expect(
      await open('template', { mode: 'library-edit', id: 'no' }),
    ).toBeNull();
    expect(await open('collection', { id: 'no' })).toBeNull();
    // A template of a diagram, where none is open.
    expect(await open('template', { mode: 'diagram-new' })).toBeNull();

    // An open dialog would hold back the next read of the lists.
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    api.listDrafts.mockClear();
    window.dispatchEvent(new Event('focus'));
    vi.runAllTimers();
    expect(api.listDrafts).toHaveBeenCalledTimes(1);
    await flushPromises();
    expect(
      await open('template', { mode: 'view', id: 't1', source: 'library' }),
    ).toMatch(/Pump/);
  });
});

describe('the Node Editor', () => {
  test('of a node that someone else deleted closes, and focus goes to the heading', async () => {
    addDraft('d1', named('Pump station'));

    const { command, store, wrapper } = await openEditor();
    const [device] = store.doc.nodes.filter((node) => node.device);

    store.select({ nodes: [device.id] });
    await flushPromises();
    await command('Open Node Editor');
    expect(shownDialog()).toMatch(/alpha/);

    // Their version has no such node, and merges with the change made here.
    const theirs = server.drafts.get('d1');

    theirs.saves += 1;
    theirs.document = {
      ...theirs.document,
      nodes: theirs.document.nodes.filter((node) => node.id !== device.id),
      edges: [],
    };
    store.setInfo({ name: 'Relay' });
    await until(() => expect(store.doc.nodes).toHaveLength(2));
    await flushPromises();
    await wrapper.get('dialog [aria-label="Close dialog"]').trigger('click');
    await flushPromises();

    expect(shownDialog()).toBeNull();
    expect(focused()).toBe('h1');
    expect(store.doc.metadata.name).toBe('Relay');
  });
});

describe('Settings on the drafts page', () => {
  test('to edit the layers shows the Layers tab', async () => {
    const { find, press } = await openBuilder();

    await press('drafts-settings');
    await press('settings-edit-layers');

    expect(shownDialog()).toBeNull();
    expect(find('drafts-tab-layers').attributes('aria-selected')).toBe('true');
    expect(focused()).toBe('drafts-tab-layers');
  });
});

describe('Escape', () => {
  test('closes a dialog that the focus left', async () => {
    const { press } = await openBuilder();

    await press('drafts-settings');
    expect(shownDialog()).toMatch(/Settings/);
    document.activeElement.blur();
    await pressKey({ key: 'Escape' });

    expect(shownDialog()).toBeNull();
  });
});
