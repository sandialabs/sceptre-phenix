// @vitest-environment happy-dom
// The command palette, opened as Builder opens it and driven from the
// keyboard: filtering, the highlight, steps, running, and focus after it.

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { nextTick } from 'vue';

import BuilderCommandPalette from '@/components/builder/BuilderCommandPalette.vue';
import {
  loadShortcutSettings,
  setPlatform,
  setShortcut,
} from '@/builder/keymap.js';
import { RECENT_STORAGE_KEY, rememberCommand } from '@/builder/recent.js';
import { COUNT_DELAY_MS } from '@/builder/announce.js';
import { addNode, createDocument } from '@/builder/model.js';

import { context } from './command-context.js';
import { memoryStorage } from '../helpers/storage.js';
import { holdsShownText, sampleDocument, shownText } from './fixtures.js';

beforeEach(() => {
  setPlatform('other');
  loadShortcutSettings(memoryStorage());
  localStorage.clear();
});

afterEach(() => {
  vi.useRealTimers();
  setPlatform(null);
  loadShortcutSettings(memoryStorage());
  localStorage.clear();
  document.body.innerHTML = '';
});

// Opens the palette as Builder does: from a focused control, on the
// command context, with what to show first.
function open({ store = {}, view = {}, request, onClose } = {}) {
  const sample = sampleDocument();
  const ctx = context({ store: { doc: sample.doc, ...store }, view });
  const opener = document.createElement('button');

  opener.textContent = 'Commands';
  document.body.append(opener);
  opener.focus();

  const wrapper = mount(BuilderCommandPalette, {
    attachTo: document.body,
    props: { context: ctx, ...(request ? { request } : {}), onClose },
  });

  return { wrapper, ctx, opener, sample, field: wrapper.get('input') };
}

const titles = (wrapper) =>
  wrapper
    .findAll('[role="option"]')
    .map((option) => option.get('.builder-command-palette__title').text());

// The highlighted option's title, after checking that it is the field's
// active descendant and the only selected option.
function highlighted(wrapper) {
  const selected = wrapper.findAll('[role="option"][aria-selected="true"]');

  expect(selected).toHaveLength(1);
  expect(wrapper.get('input').attributes('aria-activedescendant')).toBe(
    selected[0].attributes('id'),
  );

  return selected[0].get('.builder-command-palette__title').text();
}

const said = (wrapper) =>
  wrapper.get('[data-testid="command-palette-message"]').text();

async function press(field, key, mods = {}) {
  await field.trigger('keydown', { key, ...mods });
}

async function countAfterPause(wrapper) {
  await vi.advanceTimersByTimeAsync(COUNT_DELAY_MS);
  await nextTick();
  return wrapper.get('[data-testid="command-palette-count"]').text();
}

describe('the command palette', () => {
  test('opens with focus in its search field, on the first command, by group', async () => {
    vi.useFakeTimers();
    const { wrapper, field } = open({ store: { canUndo: true } });

    expect(document.activeElement).toBe(field.element);
    expect(field.attributes()).toMatchObject({
      role: 'combobox',
      'aria-expanded': 'true',
      'aria-controls': 'command-palette-list',
    });
    expect(wrapper.get('[role="listbox"]').attributes('aria-label')).toBe(
      'Commands',
    );
    expect(
      wrapper
        .findAll('.builder-command-palette__group')
        .map((group) => group.text()),
    ).toEqual([
      'General',
      'Edit',
      'Selection',
      'Structure',
      'Add',
      'Go To',
      'View',
      'Draft',
    ]);
    expect(highlighted(wrapper)).toBe('Keyboard shortcuts');

    // The count waits for typing to pause.
    expect(wrapper.get('[data-testid="command-palette-count"]').text()).toBe(
      '',
    );
    expect(await countAfterPause(wrapper)).toMatch(/^\d+ results$/);
  });

  test('typing filters the options, and the highlight goes back to the first', async () => {
    vi.useFakeTimers();
    const { wrapper, field } = open();

    await field.setValue('zoom');
    expect(titles(wrapper).slice(0, 2)).toEqual(['Zoom in', 'Zoom out']);
    await press(field, 'ArrowDown');
    expect(highlighted(wrapper)).toBe('Zoom out');

    // Zoom out still matches, and the highlight leaves it all the same.
    await field.setValue('zoo');
    expect(titles(wrapper).slice(0, 2)).toEqual(['Zoom in', 'Zoom out']);
    expect(highlighted(wrapper)).toBe('Zoom in');

    await field.setValue('@qqzzxx');
    expect(titles(wrapper)).toEqual([]);
    expect(field.attributes('aria-expanded')).toBe('false');
    expect(field.attributes('aria-activedescendant')).toBeUndefined();
    expect(
      wrapper.get('[data-testid="command-palette-list"]').attributes('hidden'),
    ).toBeDefined();
    expect(wrapper.find('[data-testid="command-palette-empty"]').exists()).toBe(
      true,
    );
    expect(await countAfterPause(wrapper)).toBe('No results');
  });

  test('Up and Down move the highlight and wrap, and Page Up and Page Down move between groups', async () => {
    const { wrapper, field } = open({ store: { canUndo: true } });
    const all = titles(wrapper);
    const moves = [];

    for (const key of [
      'ArrowDown',
      'ArrowUp',
      'ArrowUp',
      'ArrowDown',
      'PageDown',
      'PageDown',
      'PageUp',
      'PageUp',
      'PageUp',
    ]) {
      await press(field, key);
      moves.push(highlighted(wrapper));
    }

    expect(moves).toEqual([
      'Settings…',
      'Keyboard shortcuts',
      all.at(-1),
      'Keyboard shortcuts',
      'Undo',
      'Select all',
      'Undo',
      'Keyboard shortcuts',
      'Save now',
    ]);

    // Home and End move the caret in the field, and modifiers leave the
    // arrows to others.
    for (const [key, mods] of [
      ['Home', {}],
      ['End', {}],
      ['ArrowDown', { altKey: true }],
      ['ArrowDown', { ctrlKey: true }],
    ]) {
      await press(field, key, mods);
      expect(highlighted(wrapper), key).toBe('Save now');
    }
  });

  test('Enter closes the palette, then runs the highlighted command and remembers it', async () => {
    const ranBeforeClose = [];
    const { wrapper, ctx, field, opener } = open({
      store: { canUndo: true },
      onClose: () => ranBeforeClose.push(ctx.store.undo.mock.calls.length),
    });

    await field.setValue('undo');
    expect(highlighted(wrapper)).toBe('Undo');
    await press(field, 'Enter');
    await flushPromises();

    expect(wrapper.emitted('close')).toHaveLength(1);
    expect(ranBeforeClose).toEqual([0]);
    expect(ctx.store.undo).toHaveBeenCalledOnce();
    expect(JSON.parse(localStorage.getItem(RECENT_STORAGE_KEY))).toEqual([
      { id: 'edit.undo', choices: [] },
    ]);

    // Builder removes it, and the dialog gives focus back.
    wrapper.unmount();
    expect(document.activeElement).toBe(opener);
    expect(ctx.view.focusCanvas).not.toHaveBeenCalled();
  });

  test('a click on an option runs it too', async () => {
    const { wrapper, ctx, field } = open();

    await field.setValue('zoom in');
    await wrapper.get('[role="option"]').trigger('click');
    await flushPromises();

    expect(wrapper.emitted('close')).toHaveLength(1);
    expect(ctx.view.zoomIn).toHaveBeenCalledOnce();
  });

  test('an unavailable command stays in the palette, which says why', async () => {
    const { wrapper, ctx, field } = open();

    await field.setValue('undo');
    await press(field, 'Enter');

    expect(said(wrapper)).toBe('Undo is unavailable. Nothing to undo.');
    expect(wrapper.get('[role="option"]').attributes('aria-disabled')).toBe(
      'true',
    );
    expect(wrapper.emitted('close')).toBeUndefined();
    await flushPromises();
    expect(ctx.store.undo).not.toHaveBeenCalled();

    // Typing again clears the message.
    await field.setValue('undo ');
    expect(said(wrapper)).toBe('');
  });

  test('a command with steps asks for each choice, and Backspace in the empty field goes back', async () => {
    const { wrapper, ctx, field, sample } = open();
    const chip = () => wrapper.find('[data-testid="command-palette-step"]');
    const label = () => wrapper.get('label[for="command-palette-input"]');

    await field.setValue('connect');
    await press(field, 'Enter');

    expect(chip().text()).toBe('Connect device to a switch ›');
    expect(label().text()).toBe('Connect device to a switch: choose a device');
    expect(field.element.value).toBe('');
    expect(field.attributes('placeholder')).toBe('Device');
    expect(wrapper.get('[role="listbox"]').attributes('aria-label')).toBe(
      'Device choices',
    );
    expect(titles(wrapper)).toEqual(['alpha', 'bravo']);

    await field.setValue('bra');
    await press(field, 'Enter');
    expect(chip().text()).toBe('Connect device to a switch › bravo ›');
    expect(label().text()).toBe(
      'Connect device to a switch › bravo: choose a switch',
    );
    expect(titles(wrapper)).toEqual(['EXP']);

    // Backspace goes back a step with what was typed before it.
    await press(field, 'Backspace');
    expect(chip().text()).toBe('Connect device to a switch ›');
    expect(field.element.value).toBe('bra');

    // In a field with text, Backspace is the field's.
    await press(field, 'Backspace');
    expect(chip().text()).toBe('Connect device to a switch ›');

    await field.setValue('');
    await press(field, 'Backspace');
    expect(chip().exists()).toBe(false);
    expect(field.element.value).toBe('connect');
    expect(highlighted(wrapper)).toBe('Connect device to a switch');

    // All the way through: the command runs with both choices.
    await press(field, 'Enter');
    await press(field, 'Enter');
    await press(field, 'Enter');
    await flushPromises();
    expect(wrapper.emitted('close')).toHaveLength(1);
    expect(ctx.store.connect).toHaveBeenCalledExactlyOnceWith({
      sourceNodeId: sample.alpha.id,
      sourceHandleId: null,
      targetNodeId: sample.sw.id,
    });
  });

  test('opened on a command it starts at its choices, and on @ it lists the nodes', async () => {
    const step = open({ request: { command: 'structure.connect' } });

    await flushPromises();
    expect(
      step.wrapper.get('[data-testid="command-palette-step"]').text(),
    ).toBe('Connect device to a switch ›');
    expect(titles(step.wrapper)).toEqual(['alpha', 'bravo']);
    // Backspace leaves the step for the commands.
    await press(step.field, 'Backspace');
    expect(step.wrapper.get('[role="listbox"]').attributes('aria-label')).toBe(
      'Commands',
    );
    step.wrapper.unmount();

    const nodes = open({ request: { query: '@' } });

    await flushPromises();
    expect(nodes.field.element.value).toBe('@');
    expect(nodes.wrapper.get('[role="listbox"]').attributes('aria-label')).toBe(
      'Nodes',
    );
    expect(titles(nodes.wrapper)).toEqual(['EXP', 'alpha', 'bravo']);
  });

  test('Shift+Enter adds a node to the selection and stays open, and the selection is summed up as it closes', async () => {
    const { wrapper, ctx, field, sample } = open({
      request: { query: '@' },
    });

    await press(field, 'ArrowDown');
    await press(field, 'Enter', { shiftKey: true });

    expect(ctx.store.select).toHaveBeenCalledExactlyOnceWith({
      nodes: [sample.alpha.id],
      edges: [],
    });
    expect(said(wrapper)).toBe(
      'Added alpha to the selection, 1 item selected.',
    );
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(ctx.store.announce).not.toHaveBeenCalled();

    await press(field, 'ArrowDown');
    await press(field, 'Enter', { shiftKey: true });
    expect(ctx.store.selection.nodes).toEqual([
      sample.alpha.id,
      sample.bravo.id,
    ]);
    expect(said(wrapper)).toBe(
      'Added bravo to the selection, 2 items selected.',
    );

    await press(field, 'Escape');
    expect(wrapper.emitted('close')).toHaveLength(1);
    wrapper.unmount();
    expect(ctx.store.announce).toHaveBeenCalledExactlyOnceWith(
      'Selected alpha and bravo.',
    );
  });

  test('Escape closes it, and focus goes back to the opener, or to the canvas when the opener is gone', async () => {
    const first = open();

    await press(first.field, 'Escape');
    expect(first.wrapper.emitted('close')).toHaveLength(1);
    first.wrapper.unmount();
    expect(document.activeElement).toBe(first.opener);

    const second = open();

    second.opener.remove();
    await press(second.field, 'Escape');
    second.wrapper.unmount();
    expect(second.ctx.view.focusCanvas).toHaveBeenCalledOnce();
  });

  test('on the drafts landing, focus goes to the shown tab when the opener is gone', async () => {
    document.body.innerHTML = `
      <button class="builder-tab" aria-selected="false">Drafts</button>
      <button class="builder-tab" aria-selected="true">Templates</button>`;

    const { wrapper, field, opener, ctx } = open({ view: { editing: false } });

    expect(field.attributes('placeholder')).toBe(
      'Search commands and draft names',
    );
    opener.remove();
    await press(field, 'Escape');
    wrapper.unmount();

    expect(document.activeElement.textContent).toBe('Templates');
    expect(ctx.view.focusCanvas).not.toHaveBeenCalled();
  });

  test('the palette’s own key closes it from the field, but not a key that types there', async () => {
    const { wrapper, field } = open();
    const keydown = (key, mods = {}) => {
      const event = new KeyboardEvent('keydown', {
        key,
        bubbles: true,
        cancelable: true,
        ...mods,
      });

      field.element.dispatchEvent(event);

      return event;
    };

    // As if the key had been given before the recorder refused it.
    setShortcut('palette.open', ['Mod+K', '/'], memoryStorage());

    expect(keydown('/').defaultPrevented).toBe(false);
    expect(
      keydown('k', { ctrlKey: true, isComposing: true }).defaultPrevented,
    ).toBe(false);
    expect(wrapper.emitted('close')).toBeUndefined();

    expect(keydown('k', { ctrlKey: true }).defaultPrevented).toBe(true);
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('with no match, no key moves or runs anything', async () => {
    const { wrapper, field } = open();

    await field.setValue('@zqxj');
    expect(titles(wrapper)).toEqual([]);
    for (const key of ['ArrowDown', 'PageDown', 'Enter']) {
      await press(field, key);
    }
    await flushPromises();

    expect(field.attributes('aria-activedescendant')).toBeUndefined();
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(said(wrapper)).toBe('');
  });

  test('a list with nothing in it gives a tip only where one helps', async () => {
    const empty = async (doc, text) => {
      const { wrapper, field } = open({ store: { doc } });

      await field.setValue(text);

      const lines = wrapper
        .get('[data-testid="command-palette-empty"]')
        .findAll('p');

      wrapper.unmount();

      return lines.length;
    };

    // No node has the name, or there is no node.
    expect(await empty(sampleDocument().doc, '@no such node')).toBe(2);
    expect(await empty(createDocument({ name: 'Empty' }), '@')).toBe(1);
  });

  test('a pointer at rest does not take the highlight back from the keys', async () => {
    const { wrapper, field } = open({ store: { canUndo: true } });
    const [first, second, third] = titles(wrapper);
    const at = (x) =>
      wrapper
        .findAll('[role="option"]')[1]
        .trigger('mousemove', { clientX: x, clientY: 10 });

    expect(highlighted(wrapper)).toBe(first);
    await at(10);
    expect(highlighted(wrapper)).toBe(second);
    await press(field, 'ArrowDown');
    expect(highlighted(wrapper)).toBe(third);
    // The list moved under it.
    await at(10);
    expect(highlighted(wrapper)).toBe(third);
    await at(11);
    expect(highlighted(wrapper)).toBe(second);
  });

  test('asks to close once', async () => {
    const { wrapper } = open();
    const { element } = wrapper.get('button[aria-label="Close dialog"]');

    element.click();
    element.click();

    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('Enter during composition chooses nothing', async () => {
    const { wrapper, ctx, field } = open({ store: { canUndo: true } });

    await field.setValue('undo');
    await press(field, 'Enter', { isComposing: true });
    await flushPromises();

    expect(wrapper.emitted('close')).toBeUndefined();
    expect(ctx.store.undo).not.toHaveBeenCalled();
  });
});

describe('several nodes in the palette', () => {
  const option = (wrapper, title) =>
    wrapper
      .findAll('[role="option"]')
      .find(
        (entry) =>
          entry.get('.builder-command-palette__title').text() === title,
      );

  // The sample with pump-1, pump-2 and so on.
  function pumps(size) {
    let { doc } = sampleDocument();
    const ids = [];

    for (let i = 1; i <= size; i += 1) {
      const added = addNode(doc, {
        kind: 'device',
        hostname: `pump-${i}`,
        position: { x: 0, y: i * 100 },
      });

      doc = added.doc;
      ids.push(added.node.id);
    }

    return { doc, ids };
  }

  // Whether an option shows a check, after checking that its name says so
  // too.
  function checked(entry) {
    const shows = entry.find('.builder-icon--check').exists();

    expect(entry.attributes('aria-label').endsWith(', selected')).toBe(shows);

    return shows;
  }

  test('a choice of another command has no check, also for a selected node', async () => {
    const { alpha, doc } = sampleDocument();
    const { wrapper } = open({
      store: { doc, selection: { nodes: [alpha.id], edges: [] } },
      request: { command: 'structure.connect' },
    });

    await flushPromises();
    expect(checked(option(wrapper, 'alpha'))).toBe(false);
  });

  test('a selected node has a check, which follows Shift+Enter', async () => {
    const { wrapper, field } = open({ request: { query: '@' } });
    const state = () =>
      ['EXP', 'alpha', 'bravo'].map((title) => checked(option(wrapper, title)));

    await flushPromises();
    expect(state()).toEqual([false, false, false]);

    await press(field, 'ArrowDown');
    await press(field, 'Enter', { shiftKey: true });
    expect(state()).toEqual([false, true, false]);
    // The highlight is still what aria-selected says.
    await press(field, 'ArrowDown');
    expect(highlighted(wrapper)).toBe('bravo');
    expect(option(wrapper, 'alpha').attributes('aria-selected')).toBe('false');

    // A command search lists nodes too, and marks them in the same way.
    await field.setValue('alpha');
    expect(checked(option(wrapper, 'alpha'))).toBe(true);
    await option(wrapper, 'alpha').trigger('click', { shiftKey: true });
    expect(checked(option(wrapper, 'alpha'))).toBe(false);
  });

  test('a search starts on the best node, below Select all, which Up reaches', async () => {
    const { doc } = pumps(3);
    const { wrapper, field } = open({ store: { doc } });

    await field.setValue('@pump');
    expect(titles(wrapper)).toEqual([
      'Select all 3 matches',
      'pump-1',
      'pump-2',
      'pump-3',
    ]);
    expect(highlighted(wrapper)).toBe('pump-1');

    await press(field, 'ArrowUp');
    expect(highlighted(wrapper)).toBe('Select all 3 matches');
    await press(field, 'PageDown');
    expect(highlighted(wrapper)).toBe('pump-1');
  });

  test('Enter goes to the best node, not to Select all', async () => {
    const { doc, ids } = pumps(3);
    const { ctx, field } = open({ store: { doc } });

    await field.setValue('@pump');
    await press(field, 'Enter');
    await flushPromises();
    expect(ctx.store.selection.nodes).toEqual([ids[0]]);
  });

  test('Select all selects every match, also those that do not show', async () => {
    vi.useFakeTimers();
    const { doc, ids } = pumps(60);
    const { wrapper, ctx, field } = open({ store: { doc } });

    await field.setValue('@pump');
    expect(wrapper.findAll('[role="option"]')).toHaveLength(51);
    expect(wrapper.get('.builder-command-palette__more').text()).toBe(
      'Showing 50 of 60 nodes. Enter more text to narrow the list.',
    );
    expect(await countAfterPause(wrapper)).toBe('60 nodes');

    await press(field, 'ArrowUp');
    await press(field, 'Enter');
    await vi.runAllTimersAsync();
    expect(wrapper.emitted('close')).toHaveLength(1);
    expect([...ctx.store.selection.nodes].sort()).toEqual([...ids].sort());
    expect(ctx.store.announce).toHaveBeenCalledExactlyOnceWith(
      'Selected 60 nodes',
    );
    // A search is not a recent command.
    expect(localStorage.getItem(RECENT_STORAGE_KEY)).toBeNull();
  });

  test('Shift+Enter on Select all adds the matches and stays open', async () => {
    const { doc, ids } = pumps(60);
    const other = doc.nodes[0].id;
    const { wrapper, ctx, field } = open({
      store: { doc, selection: { nodes: [other, ids[0]], edges: [] } },
    });

    await field.setValue('@pump');
    await press(field, 'ArrowUp');
    await press(field, 'Enter', { shiftKey: true });
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(said(wrapper)).toBe(
      'Added 59 nodes to the selection, 61 items selected.',
    );
    expect([...ctx.store.selection.nodes].sort()).toEqual(
      [other, ...ids].sort(),
    );
    expect(checked(option(wrapper, 'pump-2'))).toBe(true);
    expect(highlighted(wrapper)).toBe('Select all 60 matches');
  });
});

describe('labels in the palette', () => {
  // The sample with a third device. alpha and bravo have the role plc, and
  // charlie has the role hmi.
  function labelled() {
    const sample = sampleDocument();
    const added = addNode(sample.doc, {
      kind: 'device',
      hostname: 'charlie',
      position: { x: 400, y: 400 },
    });
    const roles = {
      [sample.alpha.id]: 'plc',
      [sample.bravo.id]: 'plc',
      [added.node.id]: 'hmi',
    };

    return {
      ...sample,
      charlie: added.node,
      doc: {
        ...added.doc,
        nodes: added.doc.nodes.map((node) =>
          roles[node.id]
            ? {
                ...node,
                device: {
                  ...node.device,
                  spec: {
                    ...node.device.spec,
                    labels: { role: roles[node.id] },
                  },
                },
              }
            : node,
        ),
      },
    };
  }

  test('Enter on the command asks for a label, and Enter on a label selects its devices', async () => {
    const { doc, alpha, bravo } = labelled();
    const { wrapper, ctx, field } = open({ store: { doc } });

    await field.setValue('tag');
    expect(highlighted(wrapper)).toBe('Select devices with label');
    await press(field, 'Enter');
    expect(field.element.value).toBe('l:');
    expect(wrapper.get('[role="listbox"]').attributes('aria-label')).toBe(
      'Labels',
    );
    expect(titles(wrapper)).toEqual(['role', 'role=hmi', 'role=plc']);

    await field.setValue('l:plc');
    await press(field, 'Enter');
    await flushPromises();
    expect(wrapper.emitted('close')).toHaveLength(1);
    expect(ctx.store.selection).toEqual({
      nodes: [alpha.id, bravo.id],
      edges: [],
    });
    expect(ctx.store.announce).toHaveBeenCalledExactlyOnceWith(
      'Selected 2 devices with label role=plc',
    );
  });

  test('Shift+Enter on a recent label adds its devices, as it does under l:', async () => {
    const { doc, alpha, charlie } = labelled();

    rememberCommand('selection.label', ['label:role=hmi']);

    const { wrapper, ctx } = open({
      store: { doc, selection: { nodes: [alpha.id], edges: [] } },
    });
    const at = titles(wrapper).indexOf('Select devices with label › role=hmi');

    await wrapper
      .findAll('[role="option"]')
      [at].trigger('click', { shiftKey: true });

    expect(ctx.store.selection.nodes).toEqual([alpha.id, charlie.id]);
    expect(wrapper.emitted('close')).toBeUndefined();
  });

  test('a chosen label is a recent command', async () => {
    const { doc, charlie } = labelled();
    const first = open({ store: { doc }, request: { query: 'l:hmi' } });

    await flushPromises();
    await press(first.field, 'Enter');
    await flushPromises();
    first.wrapper.unmount();

    const second = open({ store: { doc } });

    expect(titles(second.wrapper)[0]).toBe(
      'Select devices with label › role=hmi',
    );
    await press(second.field, 'Enter');
    await flushPromises();
    expect(second.wrapper.emitted('close')).toHaveLength(1);
    expect(second.ctx.store.selection.nodes).toEqual([charlie.id]);
  });

  test('Shift+Enter adds the devices of a label, removes none, and stays open', async () => {
    const { doc, alpha, bravo, charlie, edge } = labelled();
    const { wrapper, ctx, field } = open({
      store: { doc, selection: { nodes: [alpha.id], edges: [edge.id] } },
      request: { query: 'l:plc' },
    });

    await flushPromises();
    await press(field, 'Enter', { shiftKey: true });
    expect(ctx.store.selection).toEqual({
      nodes: [alpha.id, bravo.id],
      edges: [edge.id],
    });
    expect(said(wrapper)).toBe(
      'Added 1 device to the selection, 3 items selected.',
    );

    // Again: nothing is removed.
    await press(field, 'Enter', { shiftKey: true });
    expect(ctx.store.selection.nodes).toEqual([alpha.id, bravo.id]);
    expect(said(wrapper)).toBe('2 devices already selected, 3 items selected.');

    await field.setValue('l:hmi');
    await wrapper.get('[role="option"]').trigger('click', { shiftKey: true });
    expect(ctx.store.selection.nodes).toEqual([alpha.id, bravo.id, charlie.id]);
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(ctx.store.announce).not.toHaveBeenCalled();

    await press(field, 'Escape');
    wrapper.unmount();
    expect(ctx.store.announce).toHaveBeenCalledExactlyOnceWith(
      'Selected alpha, bravo, charlie and 1 connection.',
    );
  });
});

// axe-core's label-content-name-mismatch (WCAG 2.5.3): an option's name
// holds all that it shows, in its order, the key caps and hints too.
describe('the name of an option', () => {
  test.each(['other', 'mac'])(
    'holds what the option shows, on %s',
    async (platform) => {
      setPlatform(platform);

      const { wrapper, field } = open();
      let checked = 0;

      for (const query of [
        '',
        'undo',
        'group',
        'zoom',
        '@',
        '@a',
        '#',
        'alp',
      ]) {
        await field.setValue(query);

        for (const option of wrapper.findAll('[role="option"]')) {
          const name = option.attributes('aria-label');
          const text = shownText(option.element);

          expect(holdsShownText(name, text), `"${text}" in "${name}"`).toBe(
            true,
          );
          checked += 1;
        }
      }

      expect(checked).toBeGreaterThan(10);
    },
  );

  test('the keys in words describe an option only where the caps differ from them', async () => {
    const { wrapper, field } = open();
    const option = () => wrapper.get('[role="option"]');

    await field.setValue('undo');
    expect(option().attributes('aria-label')).toBe(
      'Undo, Unavailable: Nothing to undo., Ctrl+Z',
    );
    expect(option().attributes('aria-describedby')).toBeUndefined();

    setPlatform('mac');
    await field.setValue('undo ');

    const described = option().attributes('aria-describedby');

    expect(option().attributes('aria-label')).toMatch(/, ⌘Z$/);
    expect(wrapper.get(`#${described}`).text()).toBe('Command+Z');
  });
});
