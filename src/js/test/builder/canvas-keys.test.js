// @vitest-environment happy-dom
// The keys of the canvas on its connections, its selection and the minimap's
// handle, and what a canvas without a size, a read-only diagram or nothing to
// act on makes of them. The held keys are in canvas-held-keys.test.js.

import { afterEach, beforeEach, describe, expect, test } from 'vitest';
import { flushPromises } from '@vue/test-utils';

import {
  addNetwork,
  addNode,
  connect,
  findNode,
  sizeOf,
} from '@/builder/model.js';
import { resetSettings, setSetting } from '@/builder/settings.js';

import { closeCanvas, focusedItem, mountCanvas } from './canvas-mount.js';
import { sampleDocument } from './fixtures.js';

let sample;

beforeEach(() => {
  sample = sampleDocument();
});

afterEach(() => {
  closeCanvas();
  resetSettings();
});

describe('the connections', () => {
  test('step from one that has focus through those of its device end', async () => {
    // The switch has a connection to bravo too, and alpha one to a switch of
    // another network.
    const { alpha, bravo, sw, edge } = sample;
    const toBravo = connect(sample.doc, {
      sourceNodeId: bravo.id,
      targetNodeId: sw.id,
    });
    const management = addNetwork(toBravo.doc, { name: 'MGMT', alias: 200 });
    const other = addNode(management.doc, {
      kind: 'switch',
      networkId: management.network.id,
    });
    const fromAlpha = connect(other.doc, {
      sourceNodeId: alpha.id,
      targetNodeId: other.node.id,
    });
    const { item, press } = await mountCanvas(fromAlpha.doc);
    const step = async () => {
      await press('PageDown');

      return focusedItem();
    };

    item(edge.id).element.focus();
    expect(await step()).toBe(fromAlpha.edge.id);
    expect(await step()).toBe(edge.id);

    // From the switch, through the connections of the switch.
    item(sw.id).element.focus();
    expect([await step(), await step()].sort()).toEqual(
      [edge.id, toBravo.edge.id].sort(),
    );
  });

  test('that are not drawn yet do not take the focus', async () => {
    const { canvas, item, store } = await mountCanvas(sample.doc);
    const { bravo, sw } = sample;

    item(bravo.id).element.focus();
    store.connectNodes({ sourceNodeId: bravo.id, targetNodeId: sw.id });
    canvas
      .get(`[data-id="${bravo.id}"]`)
      .element.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'PageDown', bubbles: true }),
      );

    expect(store.doc.edges).toHaveLength(2);
    expect(focusedItem()).toBe(bravo.id);
  });

  test('leave the selection and the focus as they hide', async () => {
    const { item, press, store } = await mountCanvas(sample.doc);
    const { alpha, edge } = sample;

    item(edge.id).element.focus();
    await press('Enter');
    expect(store.selection.edges).toEqual([edge.id]);

    setSetting('showConnections', false);
    await flushPromises();

    expect(store.selection.edges).toEqual([]);
    expect(focusedItem()).toBe(alpha.id);
  });

  test('that hide leave focus on what is no connection, and the canvas a Tab stop', async () => {
    const { canvas, item, press } = await mountCanvas(sample.doc);

    item(sample.edge.id).element.focus();
    canvas.element.focus();
    await flushPromises();
    expect(canvas.attributes('tabindex')).toBe('-1');
    setSetting('showConnections', false);
    await flushPromises();

    expect(focusedItem()).toBe('builder-canvas');
    expect(canvas.attributes('tabindex')).toBe('0');
    expect(await press('PageDown')).toBe(true);
    expect(focusedItem()).toBe('builder-canvas');

    // A node keeps it too.
    setSetting('showConnections', true);
    await flushPromises();
    item(sample.alpha.id).element.focus();
    setSetting('showConnections', false);
    await flushPromises();
    expect(focusedItem()).toBe(sample.alpha.id);
  });
});

describe('a key with nothing to act on', () => {
  test('an arrow key on a canvas without a size leaves the focus', async () => {
    const { canvas, press } = await mountCanvas(sample.doc);

    canvas.element.focus();
    expect(await press('ArrowDown')).toBe(true);
    expect(focusedItem()).toBe('builder-canvas');
  });

  test('Delete with no selection is left to the browser', async () => {
    const { canvas, press, store } = await mountCanvas(sample.doc);

    canvas.element.focus();
    expect(await press('Delete')).toBe(false);
    expect(store.doc.nodes).toHaveLength(3);
  });

  test('Delete in a read-only diagram deletes nothing', async () => {
    const { item, press, store } = await mountCanvas(sample.doc);

    store.readOnly = true;
    item(sample.alpha.id).element.focus();
    await press('Enter');
    expect(store.selection.nodes).toEqual([sample.alpha.id]);
    expect(await press('Delete')).toBe(false);
    expect(store.doc.nodes).toHaveLength(3);
  });
});

describe('Alt, Shift and an arrow key', () => {
  const RESIZE = { altKey: true, shiftKey: true };

  // Holds the key: once, and repeated by the browser.
  async function hold({ press, store }, key) {
    const said = store.announcementSeq;

    await press(key, RESIZE);
    await press(key, { ...RESIZE, repeat: true });

    return store.announcementSeq - said;
  }

  test('say once that nothing selected has a size to change', async () => {
    const opened = await mountCanvas(sample.doc);

    opened.canvas.element.focus();
    expect(await hold(opened, 'ArrowLeft')).toBe(1);
    expect(opened.store.announcement).toBe(
      'Select one group, note, shape or icon to resize it.',
    );
  });

  test.each([
    ['note', 'cannot be smaller.'],
    ['group', 'cannot be smaller: its members need the room.'],
  ])('say once that a %s is at its least size', async (kind, said) => {
    const added = addNode(sample.doc, { kind, position: { x: 400, y: 0 } });
    const opened = await mountCanvas(added.doc);
    const { store } = opened;
    const size = () => sizeOf(findNode(store.doc, added.node.id));

    store.select({ nodes: [added.node.id] });
    opened.canvas.element.focus();
    // To the least size, however large it starts.
    for (let last = null; last !== JSON.stringify(size());) {
      last = JSON.stringify(size());
      await opened.press('ArrowLeft', RESIZE);
      await opened.press('ArrowUp', RESIZE);
    }

    const least = size();

    expect(await hold(opened, 'ArrowLeft')).toBe(1);
    expect(store.announcement.endsWith(said)).toBe(true);
    expect(size()).toEqual(least);
  });
});

describe('the handle of the minimap', () => {
  async function openHandle() {
    const opened = await mountCanvas(sample.doc, {
      props: { showMinimap: true },
    });
    const handle = opened.canvas.get('[data-testid="minimap-resize"]');

    handle.element.focus();

    return {
      ...opened,
      handle,
      width: () => Number(handle.attributes('aria-valuenow')),
      point: (type, init) =>
        handle.trigger(type, { pointerId: 1, button: 0, ...init }),
    };
  }

  test('takes no key it has no use for, and none with a modifier', async () => {
    const { press, width } = await openHandle();
    const before = width();

    expect(await press('ArrowUp', { ctrlKey: true })).toBe(false);
    expect(await press('a')).toBe(false);
    expect(width()).toBe(before);

    expect(await press('ArrowUp')).toBe(true);
    expect(width()).toBeGreaterThan(before);
  });

  test('drags with one pointer and the first button, once it moves', async () => {
    const { point, width } = await openHandle();
    const before = width();

    await point('pointerdown', { button: 2, clientX: 100, clientY: 100 });
    await point('pointermove', { clientX: 60, clientY: 60 });
    expect(width()).toBe(before);

    await point('pointerdown', { clientX: 100, clientY: 100 });
    // A second finger does not start another drag.
    await point('pointerdown', { pointerId: 2, clientX: 0, clientY: 0 });
    await point('pointermove', { clientX: 99.5, clientY: 100 });
    expect(width()).toBe(before);

    // Less than a pixel is no drag, so its end stores no size.
    await point('pointerup', { clientX: 99.5, clientY: 100 });
    expect(localStorage.getItem('phenix.builder.minimap')).toBeNull();
    await point('pointerdown', { clientX: 100, clientY: 100 });
    await point('pointermove', { clientX: 80, clientY: 100 });
    expect(width()).toBeGreaterThan(before);
  });

  test('takes the size back on Escape, or when the browser ends the drag', async () => {
    const { point, press, width } = await openHandle();
    const before = width();
    const drag = async () => {
      await point('pointerdown', { clientX: 100, clientY: 100 });
      await point('pointermove', { clientX: 80, clientY: 100 });
      expect(width()).toBeGreaterThan(before);
    };

    await drag();
    expect(await press('Escape')).toBe(true);
    expect(width()).toBe(before);

    await drag();
    await point('pointercancel');
    expect(width()).toBe(before);
    // With no drag, it ends nothing.
    await point('pointercancel');
    expect(width()).toBe(before);
  });
});
