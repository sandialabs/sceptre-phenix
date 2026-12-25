// @vitest-environment happy-dom
// The points of a selected line on the canvas: dragging one, its keys and the
// bend a double-click adds, and what ends each without a change. What a key
// does to a point is in drawings.contract.test.js (linePointKey).

import { afterEach, beforeEach, describe, expect, test } from 'vitest';
import { flushPromises } from '@vue/test-utils';

import { addNode, findNode } from '@/builder/model.js';

import { closeCanvas, mountCanvas } from './canvas-mount.js';
import { sampleDocument } from './fixtures.js';

let line;
let opened;

// A selected line from (0, 0) to (160, 0).
beforeEach(async () => {
  const added = addNode(sampleDocument().doc, {
    kind: 'line',
    position: { x: 400, y: 400 },
  });

  line = added.node;
  opened = await mountCanvas(added.doc);
  opened.store.select({ nodes: [line.id] });
  await flushPromises();
});

afterEach(closeCanvas);

const handle = (index) =>
  opened.canvas.get(`[data-testid="line-point-${index}"]`);
const point = (index, type, init) =>
  handle(index).trigger(type, {
    pointerId: 1,
    button: 0,
    clientX: 100,
    clientY: 100,
    ...init,
  });
const saved = () => findNode(opened.store.doc, line.id).line.points;
const drawn = () =>
  opened.item(line.id).get('.builder-line__stroke').attributes('points');

describe('a drag of a point', () => {
  test('moves it with the pointer that started it, and is one edit', async () => {
    const before = saved();

    await point(1, 'pointerdown');
    await point(1, 'pointermove', { pointerId: 2, clientY: 500 });
    expect(drawn()).toBe('0,0 160,0');
    await point(1, 'pointerup', { pointerId: 2, clientY: 500 });
    expect(saved()).toEqual(before);

    await point(1, 'pointermove', { clientY: 164 });
    expect(drawn()).toBe('0,0 160,64');
    expect(saved()).toEqual(before);
    await point(1, 'pointerup', { clientY: 164 });
    expect(saved()).toEqual([
      { x: 0, y: 0 },
      { x: 160, y: 64 },
    ]);
  });

  test('that the browser ends puts the point back', async () => {
    const before = drawn();

    await point(1, 'pointerdown');
    await point(1, 'pointermove', { clientY: 164 });
    expect(drawn()).not.toBe(before);
    await point(1, 'pointercancel');

    expect(drawn()).toBe(before);
    expect(opened.store.canUndo).toBe(false);
  });

  test('takes the first button only, and no key while it runs', async () => {
    const before = drawn();

    await point(1, 'pointerdown', { button: 2 });
    await point(1, 'pointermove', { clientY: 164 });
    expect(drawn()).toBe(before);

    await point(1, 'pointerdown');
    expect(await opened.press('Delete')).toBe(false);
    await opened.press('ArrowDown');
    expect(drawn()).toBe(before);
  });
});

describe('a key on a point', () => {
  test('that it has no use for is left alone', async () => {
    handle(1).element.focus();

    expect(await opened.press('a')).toBe(false);
    expect(document.activeElement).toBe(handle(1).element);
  });

  test('that ends the last bend gives the focus to a point that is left', async () => {
    opened.store.insertLinePoint(line.id, 1, { x: 80, y: 40 });
    await flushPromises();
    handle(2).element.focus();
    await opened.press('Delete');

    expect(saved()).toHaveLength(2);
    expect(document.activeElement).toBe(handle(1).element);
  });
});

describe('a double-click on the line', () => {
  const hit = () => opened.item(line.id).get('.builder-line__hit');

  test('adds no bend to a read-only diagram, nor where the line is not drawn', async () => {
    const before = saved();

    opened.store.readOnly = true;
    await hit().trigger('dblclick');
    expect(saved()).toEqual(before);
    expect(opened.store.error).toBe('');

    opened.store.readOnly = false;
    hit().element.ownerSVGElement.getScreenCTM = () => null;
    await hit().trigger('dblclick');
    expect(saved()).toEqual(before);
  });
});
