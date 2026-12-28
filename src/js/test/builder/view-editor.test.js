// @vitest-environment happy-dom
// The editor of the Builder view, on a server of its own: the diagram's name,
// a conflict with the server's version, new drafts made of the open one, and
// what the commands change.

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
  phenix,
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

import BuilderIcons from '@/components/builder/BuilderIcons.vue';
import BuilderNewerHistory from '@/components/builder/BuilderNewerHistory.vue';
import { resetAllShortcuts, setShortcut } from '@/builder/keymap.js';
import { endBuilderSession } from '@/builder/session.js';
import { resetSettings } from '@/builder/settings.js';

import { sampleDocument } from './fixtures.js';

beforeEach(resetView);
afterEach(() => {
  closeView();
  resetAllShortcuts();
  resetSettings();
});

const named = (name, doc = sampleDocument().doc) => ({
  ...doc,
  metadata: { ...doc.metadata, name },
});

describe('the name of the diagram', () => {
  beforeEach(() => addDraft('d1', named('Pump station')));

  // Opens the name's field, and types a name into it.
  async function type(opened, name) {
    await opened.press('builder-name-edit');
    expect(focused()).toBe('builder-name-field');
    opened.find('builder-name-field').element.value = name;
    await opened.find('builder-name-field').trigger('input');
  }

  test.each([
    ['Enter', 'Pump station', 'Diagram name not changed.', 'Pump station'],
    ['Escape', 'Relay', 'Diagram name not changed.', 'Pump station'],
    ['Enter', 'Relay', 'Renamed diagram', 'Relay'],
  ])('%s on "%s" says "%s"', async (key, typed, said, name) => {
    const opened = await openEditor();

    await type(opened, typed);
    await pressKey({ key });

    expect(opened.store.announcement).toBe(said);
    expect(opened.find('builder-name').text()).toBe(name);
    expect(focused()).toBe('builder-name-edit');
  });

  test('is renamed as focus goes elsewhere, which keeps the focus', async () => {
    const opened = await openEditor();

    await type(opened, 'Relay');
    opened.find('toolbar-download').element.focus();
    await flushPromises();

    expect(opened.find('builder-name').text()).toBe('Relay');
    expect(focused()).toBe('toolbar-download');
  });
});

describe('a conflict with the server', () => {
  // Opens the draft, changes its name while the server's version has a name of
  // its own, and waits for what the panel says.
  async function conflict({ theirs = named('Theirs'), ...record } = {}) {
    addDraft('d1', named('Pump station'));

    const opened = await openEditor();
    const entry = server.drafts.get('d1');

    entry.document = theirs;
    entry.saves += 1;
    Object.assign(entry.record, record);
    opened.store.setInfo({ name: 'Mine' });
    await until(() =>
      expect(opened.find('builder-conflict').exists()).toBe(true),
    );

    return opened;
  }

  test('says how many edits it holds back, and where they are kept', async () => {
    const { find, store } = await conflict();

    expect(find('builder-conflict').text()).toMatch(
      /Your 1 unsaved change is kept in this browser\./,
    );

    drafts.store.put = async () => {
      throw new Error('full');
    };
    store.setInfo({ description: 'Two pumps' });
    await until(() =>
      expect(find('builder-conflict').text()).toMatch(
        /Your 2 unsaved changes are kept only in this tab\./,
      ),
    );
  });

  test('names who saved the other version, where users sign in', async () => {
    vi.stubEnv('VITE_AUTH', 'enabled');

    const { find } = await conflict({ lastModifiedBy: 'bob' });

    expect(find('builder-conflict').get('[role="alert"]').text()).toMatch(
      /bob/,
    );
  });

  test('says why merging is not available', async () => {
    const { find } = await conflict({
      theirs: { ...named('Theirs'), revision: 99 },
    });

    expect(find('conflict-merge-note').text()).toMatch(
      /^Merging is not available: the server version could not be read/,
    );
    expect(find('conflict-merge').exists()).toBe(false);
  });

  test('stays when the discard is cancelled, and ends when it is confirmed', async () => {
    const { find, press } = await conflict();

    await press('conflict-reload');
    expect(shownDialog()).toBe('Discard Your Unsaved Changes?');
    await press('confirm-cancel');
    expect(shownDialog()).toBeNull();
    expect(find('builder-conflict').exists()).toBe(true);

    await press('conflict-reload');
    await press('confirm-accept');
    await until(() => expect(find('builder-conflict').exists()).toBe(false));
    expect(find('builder-name').text()).toBe('Theirs');
  });

  test('that cannot be saved as a new draft stays, and can be tried again', async () => {
    const { find, press } = await conflict();
    const fork = find('conflict-fork').element;
    const save = Promise.withResolvers();

    api.createDraft.mockReturnValueOnce(save.promise);
    // Pressed again before the panel shows that it saves.
    fork.click();
    fork.click();
    await flushPromises();
    expect(find('conflict-fork').attributes('aria-disabled')).toBe('true');

    save.reject(refusal(500));
    await until(() => expect(find('builder-error').exists()).toBe(true));

    expect(api.createDraft).toHaveBeenCalledTimes(1);
    expect(find('builder-error').text()).toMatch(/Could not save a new draft/);
    expect(document.activeElement.id).toBe('conflict-title');

    // The alert goes with its button, which had focus.
    find('builder-error-dismiss').element.focus();
    await press('builder-error-dismiss');
    expect(focused()).toBe('h1');

    await press('conflict-fork');
    await until(() => expect(find('builder-conflict').exists()).toBe(false));
    expect(find('builder-name').text()).toMatch(/^Mine/);
    expect(focused()).toBe('h1');
  });
});

describe('Duplicate draft', () => {
  beforeEach(() => addDraft('d1', named('Pump station')));

  test('of the open draft opens the copy, with the edits not saved yet', async () => {
    const { command, find, store } = await openEditor();

    document.querySelector('.vue-flow__node').focus();
    store.setInfo({ name: 'Relay' });
    await command('Duplicate draft…');
    await until(() => expect(find('builder-name').text()).toBe('Relay (copy)'));

    expect(server.drafts.size).toBe(2);
    // The node that had focus went with the old canvas.
    expect(focused()).toBe('h1');
  });

  test('of a draft whose last changes are still being saved copies them too', async () => {
    const { find, press, store } = await openEditor();
    const save = Promise.withResolvers();
    const { appendSnapshot } = api;
    const send = appendSnapshot.getMockImplementation();

    appendSnapshot.mockImplementationOnce(async (...args) => {
      await save.promise;

      return send(...args);
    });
    store.setInfo({ name: 'Relay' });
    await press('editor-back');
    await until(() => expect(find('draft-duplicate-d1').exists()).toBe(true));
    await press('draft-duplicate-d1');
    expect(api.createDraft).not.toHaveBeenCalled();

    save.resolve();
    await until(() => expect(find('builder-canvas').exists()).toBe(true));
    expect(find('builder-name').text()).toBe('Relay (copy)');
  });
});

describe('Combine included nodes', () => {
  // A draft whose second device comes from an included topology.
  beforeEach(() => {
    const { doc, bravo } = sampleDocument();

    addDraft(
      'd1',
      named('Pump station', {
        ...doc,
        source: {
          kind: 'topology',
          name: 'root',
          includeTopologies: ['shared'],
        },
        nodes: doc.nodes.map((node) =>
          node.id === bravo.id
            ? { ...node, device: { ...node.device, includedFrom: 'shared' } }
            : node,
        ),
      }),
    );
  });

  async function selectIncluded({ store }) {
    store.select({
      nodes: store.doc.nodes
        .filter((node) => node.device?.includedFrom)
        .map((node) => node.id),
    });
    await flushPromises();
  }

  test('opens the new draft, and focus goes to its heading', async () => {
    const opened = await openEditor();

    await selectIncluded(opened);
    opened.find('inspector-combine').element.focus();
    await opened.press('inspector-combine');
    await until(() =>
      expect(opened.find('builder-name').text()).toBe('Pump-station-combined'),
    );

    expect(focused()).toBe('h1');
    expect(opened.find('inspector-combine').exists()).toBe(false);
    expect(opened.store.selection.nodes).toEqual([]);
  });

  test('from the Node Editor closes it first', async () => {
    const opened = await openEditor();

    // A change that is not saved, so Combine asks before it leaves the draft.
    goOffline();
    opened.store.setInfo({ description: 'Two pumps' });
    await until(() => expect(opened.store.saveState.pending).toBe(1));
    await selectIncluded(opened);
    await opened.command('Open Node Editor');
    expect(shownDialog()).toMatch(/bravo/);
    await opened.wrapper
      .get('dialog [data-testid="inspector-combine"]')
      .trigger('click');
    await flushPromises();
    expect(shownDialog()).toBe('Leave with Unsaved Changes?');
    expect(document.querySelectorAll('dialog[open]')).toHaveLength(1);

    await opened.press('confirm-accept');
    await until(() =>
      expect(opened.find('builder-name').text()).toBe('Pump-station-combined'),
    );

    expect(shownDialog()).toBeNull();
    // An alert hides while a dialog is open.
    opened.store.setError('Refused');
    await flushPromises();
    expect(opened.find('builder-error').isVisible()).toBe(true);
  });

  // A refused Combine closed the open draft.
  test.each([
    ['the server refuses', 'Pump station', /Could not create the draft/],
    ['has a name too long', 'n'.repeat(508), /must be at most 512 bytes/],
  ])('that %s leaves the draft open, and says why', async (_, name, why) => {
    const opened = await openEditor();

    opened.store.setInfo({ name });
    api.createDraft.mockRejectedValue(refusal(500));
    await selectIncluded(opened);
    await opened.press('inspector-combine');
    await until(() => expect(opened.store.error).toMatch(why));

    expect(opened.find('builder-error').text()).toMatch(why);
    expect(opened.find('builder-canvas').exists()).toBe(true);
    expect(opened.store.draftId).toBe('d1');
    expect(opened.store.autosave).not.toBeNull();
  });
});

describe('a command', () => {
  beforeEach(() => addDraft('d1', sampleDocument().doc));

  const said = async (opened, title) => {
    await opened.command(title);

    return opened.store.announcement;
  };

  test('hides and shows what the nodes have, and the connections', async () => {
    const opened = await openEditor();
    const icons = () =>
      opened.wrapper.findAll('.builder-node__header .builder-icon');

    expect(icons()).not.toHaveLength(0);
    expect(await said(opened, 'Hide node icons')).toBe('Node icons hidden.');
    expect(icons()).toHaveLength(0);
    expect(await said(opened, 'Show node icons')).toBe('Node icons shown.');
    expect(icons()).not.toHaveLength(0);

    expect(await said(opened, 'Hide node descriptions')).toBe(
      'Node descriptions hidden.',
    );
    expect(await said(opened, 'Show node descriptions')).toBe(
      'Node descriptions shown.',
    );

    await opened.command('Hide connections');
    expect(await said(opened, 'Show connections')).toBe('Connections shown.');
  });

  test('sets the size of the icons on the canvas', async () => {
    const opened = await openEditor();
    const size = () => opened.wrapper.get('[data-icon-size]').attributes();
    const before = size()['data-icon-size'];

    expect(await said(opened, 'Node icon size: Large')).toBe(
      'Node icons are Large on your canvas.',
    );
    expect(size()['data-icon-size']).toBe('large');
    expect(await said(opened, 'Node icon size: Off')).toBe(
      'Node icons use the sizes of the diagram.',
    );
    expect(size()['data-icon-size']).toBe(before);
  });

  test('sets the theme of the Builder', async () => {
    const opened = await openEditor();
    const theme = () =>
      opened.wrapper.get('.builder-root').attributes('data-builder-theme');

    await opened.command('Theme: Dark');
    expect(theme()).toBe('dark');
    await opened.command('Theme: Light');
    expect(theme()).toBe('light');
  });

  test('moves focus to the canvas, or to the Inspector', async () => {
    const opened = await openEditor();

    await opened.command('Focus canvas');
    expect(document.activeElement.id).toBe('builder-canvas');
    await opened.command('Hide Inspector');
    await opened.command('Focus Inspector');
    expect(document.activeElement.id).toBe('inspector-title');
    expect(opened.find('pane-hide-end').attributes('aria-expanded')).toBe(
      'true',
    );
  });

  test('opens the Upload dialog, once the draft can be left', async () => {
    const opened = await openEditor();

    await opened.command('Upload…');

    expect(shownDialog()).toMatch(/^Upload/);
  });

  test('opens the experiment that the diagram was published with', async () => {
    addDraft('d1', sampleDocument().doc, { experiment: 'pump-run' });

    const { command, router } = await openEditor();

    await command('Open experiment');

    await until(() =>
      expect(router.currentRoute.value).toMatchObject({
        name: 'experiment',
        params: { id: 'pump-run' },
      }),
    );
  });

  test('to edit the layers from Settings closes Settings', async () => {
    const opened = await openEditor();

    await opened.command('Settings…');
    await opened.press('settings-edit-layers');

    expect(shownDialog()).toBe('Layers of This Diagram');
    expect(document.querySelectorAll('dialog[open]')).toHaveLength(1);
  });

  test('says how to leave focus mode, with its keys or without', async () => {
    const opened = await openEditor();

    expect(await said(opened, 'Focus mode')).toMatch(
      /Exit focus mode or \S+ shows it again\.$/,
    );
    await opened.press('editor-focus-mode');
    setShortcut('view.focusMode', []);
    expect(await said(opened, 'Focus mode')).toMatch(
      / Exit focus mode shows it again\.$/,
    );
  });

  test('takes no keys from a role without the Builder', async () => {
    phenix.role = null;

    const { find } = await openBuilder();

    expect(await pressKey({ key: 'k', ctrlKey: true })).toBe(false);
    expect(find('builder-no-access').exists()).toBe(true);
  });
});

describe('a press on the one selected item', () => {
  test('shows the Inspector where it is hidden, and keeps the selection', async () => {
    const { doc, alpha, edge } = sampleDocument();

    addDraft('d1', doc);

    const { command, find, store, wrapper } = await openEditor();
    const inspector = () => find('pane-hide-end').attributes('aria-expanded');

    for (const [kind, id] of [
      ['nodes', alpha.id],
      ['edges', edge.id],
    ]) {
      store.select({ [kind]: [id] });
      await command('Hide Inspector');
      expect(inspector()).toBe('false');
      wrapper.get(`.builder-canvas [data-id="${id}"]`).element.focus();
      await pressKey({ key: 'Enter' });

      expect(inspector()).toBe('true');
      expect(store.selection[kind]).toEqual([id]);
    }
  });
});

describe('Reset view', () => {
  test('closes the open sections, and keeps focus on what it closes', async () => {
    addDraft('d1', sampleDocument().doc);

    const opened = await openEditor();

    opened.store.select({
      nodes: [opened.store.doc.nodes.find((node) => node.device).id],
    });
    await flushPromises();

    const section = opened.wrapper.get('.builder-inspector details');
    const summary = section.get('summary');

    section.element.open = true;
    section.get('input, select, button').element.focus();
    await opened.command('Reset view');
    expect(section.element.open).toBe(false);
    expect(document.activeElement).toBe(summary.element);

    // Focus elsewhere stays, and what has it is scrolled into view again.
    const scrolled = vi.spyOn(Element.prototype, 'scrollIntoView');
    const button = opened.find('editor-reset-view').element;

    section.element.open = true;
    button.focus();
    await opened.press('editor-reset-view');
    expect(section.element.open).toBe(false);
    expect(scrolled.mock.contexts).toEqual([button]);

    // No control has focus, and the page does not scroll.
    button.blur();
    await opened.press('editor-reset-view');
    expect(scrolled).toHaveBeenCalledTimes(1);
  });
});

describe('Go to an issue', () => {
  // Opens a draft with a connection, and goes to the issue `about` names.
  async function goTo(about) {
    const sample = sampleDocument();

    addDraft('d1', sample.doc);

    const opened = await openEditor();

    opened.store.goToIssue(about(sample));
    await flushPromises();

    return { ...opened, ...sample };
  }

  test('about a node focuses it on the canvas', async () => {
    const { bravo, store } = await goTo(({ bravo }) => ({ nodeId: bravo.id }));

    expect(document.activeElement.dataset.id).toBe(bravo.id);
    expect(store.announcement).toBe('Selected bravo');
  });

  test('about a connection says what it selected', async () => {
    const { edge, store } = await goTo(({ edge }) => ({ edgeId: edge.id }));

    expect(store.selection.edges).toEqual([edge.id]);
    expect(store.announcement).toMatch(
      /^Selected the connection between alpha /,
    );
  });

  test('about the field of a node or connection focuses the field', async () => {
    const { bravo, edge, store } = await goTo(({ bravo }) => ({
      nodeId: bravo.id,
      field: 'hostname',
    }));

    expect(document.activeElement.value).toBe('bravo');
    store.goToIssue({ edgeId: edge.id, field: 'label' });
    await flushPromises();
    expect(document.activeElement.closest('form')).not.toBeNull();
    expect(store.selection.nodes).not.toContain(bravo.id);
  });

  test('about a hidden connection says that it is hidden', async () => {
    const sample = sampleDocument();

    addDraft('d1', sample.doc);

    const opened = await openEditor();

    await opened.command('Hide connections');
    opened.store.goToIssue({ edgeId: sample.edge.id });
    await flushPromises();

    expect(opened.store.announcement).toBe(
      "Connections are hidden. Selected alpha, the connection's source.",
    );
    expect(document.activeElement.dataset.id).toBe(sample.alpha.id);
  });

  test('about a node deleted at the same time leaves the focus', async () => {
    const sample = sampleDocument();

    addDraft('d1', sample.doc);

    const { store } = await openEditor();

    store.goToIssue({ nodeId: sample.bravo.id });
    store.removeSelection();
    await flushPromises();

    expect(store.doc.nodes).toHaveLength(2);
    expect(focused()).toBe('h1');
  });

  test('is forgotten when the session ends', async () => {
    const { find } = await goTo(({ bravo }) => ({ nodeId: bravo.id }));

    endBuilderSession();
    await flushPromises();

    expect(find('builder-error').exists()).toBe(false);
  });
});

// How long a tooltip stays after the pointer leaves its button.
const HIDE_DELAY_MS = 200;

describe('the tooltip of the theme button', () => {
  beforeEach(() => addDraft('d1', sampleDocument().doc));

  const shown = () =>
    document
      .querySelector('[data-testid="header-tooltip"]')
      ?.textContent.trim();

  // Opens the editor in the light theme, with the button in view.
  async function openLight() {
    const opened = await openEditor();
    const button = opened.find('editor-theme').element;

    button.getBoundingClientRect = () => new DOMRect(900, 10, 80, 30);
    opened.store.setTheme('light');

    return { ...opened, button };
  }

  test('says what the next press does, while the button has focus', async () => {
    const { button, press } = await openLight();

    button.focus();
    await flushPromises();
    expect(shown()).toBe('Switch to System theme');
    await press('editor-theme');
    expect(shown()).toBe('Switch to Dark theme');

    // It goes after the pointer, also when another button's text changes.
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    button.dispatchEvent(new MouseEvent('mouseleave'));
    setShortcut('palette.open', []);
    await flushPromises();
    expect(shown()).toBe('Switch to Dark theme');
    vi.advanceTimersByTime(HIDE_DELAY_MS);
    await flushPromises();
    expect(shown()).toBeUndefined();
  });

  test('stays as it is while it goes away', async () => {
    const { button, store } = await openLight();
    const { matches } = button;
    const at = { clientX: 910, clientY: 20 };
    let pointed = true;

    button.matches = (selector) =>
      selector === ':hover' ? pointed : matches.call(button, selector);
    button.dispatchEvent(
      new MouseEvent('pointermove', { bubbles: true, ...at }),
    );
    button.dispatchEvent(new MouseEvent('mouseenter', at));
    await until(() => expect(shown()).toBe('Switch to System theme'));

    pointed = false;
    button.dispatchEvent(new MouseEvent('mouseleave', at));
    store.setTheme('dark');
    await flushPromises();
    expect(shown()).toBe('Switch to System theme');
    await until(() => expect(shown()).toBeUndefined());
  });
});

describe('what the page keeps', () => {
  test('focus that went with a closed notice goes to the heading or the tab', async () => {
    addDraft('d1', sampleDocument().doc);

    const { press, wrapper } = await openEditor();

    document.activeElement.blur();
    wrapper.getComponent(BuilderNewerHistory).vm.$emit('lost-focus');
    expect(focused()).toBe('h1');

    await press('editor-back');
    await until(() =>
      expect(wrapper.findComponent(BuilderIcons).exists()).toBe(true),
    );
    await press('drafts-tab-icons');
    document.activeElement.blur();
    wrapper.getComponent(BuilderIcons).vm.$emit('lost-focus');
    expect(focused()).toBe('drafts-tab-icons');
  });
});

describe('the page title', () => {
  test('is left alone once another page shows', async () => {
    const { router } = await openBuilder();

    expect(document.title).toBe('Builder - phēnix');
    router.afterEach(() => {
      document.title = 'Experiments';
    });
    await router.push('/experiments');
    await flushPromises();

    expect(document.title).toBe('Experiments');
  });
});
