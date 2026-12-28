// @vitest-environment happy-dom
// What the canvas makes of the events Vue Flow sends for a gesture: a click
// or a drag of nodes, a new connection, a selection and a drop, in a diagram
// that can be edited and in a read-only one. And what a view change does while
// the canvas has no size.

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';
import { VueFlow } from '@vue-flow/core';
import { NodeResizer } from '@vue-flow/node-resizer';

import { PALETTE_MIME } from '@/components/builder/paletteDnd.js';
import {
  addNode,
  findNode,
  setGrid,
  sizeOf,
  updateNode,
} from '@/builder/model.js';
import { resetAllShortcuts, setShortcut } from '@/builder/keymap.js';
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
  resetAllShortcuts();
});

const at = { clientX: 50, clientY: 50 };

// A press on the canvas, and the end of the drag Vue Flow makes of it: at the
// same point, so it is a click, or where the nodes went.
async function press(opened) {
  await opened.canvas.trigger('pointerdown', at);
}

function release(opened, nodes, to = at) {
  return opened.emit('node-drag-stop', {
    event: new MouseEvent('mouseup', to),
    node: nodes[0],
    nodes,
  });
}

const flowNode = (id, position = { x: 0, y: 0 }) => ({ id, position });
const far = { clientX: 250, clientY: 50 };

describe('the end of a drag', () => {
  test('without a move clicks the node, once for a press', async () => {
    const opened = await mountCanvas(sample.doc);
    const { alpha, bravo } = sample;

    await press(opened);
    await release(opened, [flowNode(alpha.id)]);
    // A second finger lifts from another node.
    await release(opened, [flowNode(bravo.id)]);

    expect(opened.store.selection.nodes).toEqual([alpha.id]);
  });

  test('of the frame around a selection, without a move, selects nothing', async () => {
    const opened = await mountCanvas(sample.doc);
    const { alpha, bravo } = sample;

    opened.store.select({ nodes: [alpha.id, bravo.id] });
    await press(opened);
    await opened.emit('selection-drag-start');
    await release(opened, [flowNode(alpha.id), flowNode(bravo.id)]);
    expect(opened.store.selection.nodes).toEqual([alpha.id, bravo.id]);

    // The next drag is of a node again.
    await press(opened);
    await release(opened, [flowNode(bravo.id)]);
    expect(opened.store.selection.nodes).toEqual([bravo.id]);
  });

  test('moves the nodes the diagram still has', async () => {
    const opened = await mountCanvas(sample.doc);
    const { alpha } = sample;

    await press(opened);
    await release(
      opened,
      [
        flowNode('gone', { x: 9, y: 9 }),
        flowNode(alpha.id, { x: 200.4, y: 0 }),
      ],
      far,
    );

    expect(
      opened.store.doc.nodes.find((node) => node.id === alpha.id).position,
    ).toEqual({ x: 200, y: 0 });
  });

  test('moves nothing in a read-only diagram', async () => {
    const opened = await mountCanvas(sample.doc);
    const { doc } = opened.store;

    opened.store.readOnly = true;
    await press(opened);
    await release(opened, [flowNode(sample.alpha.id, { x: 200, y: 0 })], far);

    expect(opened.store.doc).toEqual(doc);
    expect(opened.store.error).toBe('');
  });
});

describe('the end of a resize', () => {
  // Resizes a note that has a size with its frame: Vue Flow draws it at the
  // size the pointer gives it, and `end` is the box it ends at.
  async function resize(end) {
    const added = addNode(sample.doc, {
      kind: 'note',
      position: { x: 400, y: 0 },
    });
    const { id } = added.node;
    const size = sizeOf(added.node);
    const { store, wrapper } = await mountCanvas(
      updateNode(added.doc, id, { size }),
    );
    const box = { x: 400, y: 0, ...size };

    store.select({ nodes: [id] });
    await flushPromises();

    const frame = wrapper.getComponent(NodeResizer).vm;
    const drawn = wrapper.getComponent(VueFlow).vm.findNode(id);

    frame.$emit('resize-start', { params: box });
    drawn.position = { x: 350, y: 0 };
    drawn.style = { ...drawn.style, width: '900px' };
    frame.$emit('resize-end', { params: { ...box, ...end } });
    await flushPromises();

    return { box, drawn, frame, node: findNode(store.doc, id), store };
  }

  test('gives the diagram the box the note was drawn at', async () => {
    const { box, node } = await resize({ x: 350, width: 900 });

    expect(node.position).toEqual({ x: 350, y: 0 });
    expect(node.size).toEqual({ width: 900, height: box.height });
  });

  test('where it began draws the note as the diagram has it', async () => {
    const { box, drawn, node, store } = await resize({});

    expect(store.canUndo).toBe(false);
    expect(node.position).toEqual({ x: 400, y: 0 });
    expect(drawn.position).toEqual({ x: 400, y: 0 });
    expect(drawn.style.width).toBe(`${box.width}px`);
  });

  test('with a second finger on another handle is one edit', async () => {
    const { box, frame, store } = await resize({ width: 900 });

    store.undo();
    frame.$emit('resize-end', { params: box });
    await flushPromises();

    expect(store.canUndo).toBe(false);
    expect(store.canRedo).toBe(true);
  });
});

describe('a click on a node', () => {
  test('gives it the focus that is elsewhere', async () => {
    const opened = await mountCanvas(sample.doc);
    const { alpha } = sample;

    opened.item(sample.bravo.id).element.focus();
    await press(opened);
    await opened.emit('node-click', {
      event: new MouseEvent('click', at),
      node: flowNode(alpha.id),
    });

    expect(opened.store.selection.nodes).toEqual([alpha.id]);
    expect(focusedItem()).toBe(alpha.id);
  });

  test('twice asks to edit it, but not a line, and not on its handles', async () => {
    const line = addNode(sample.doc, { kind: 'line' });
    const { emit, item, wrapper } = await mountCanvas(line.doc);
    const twice = async (id, target = item(id).element) => {
      const event = new MouseEvent('dblclick');

      Object.defineProperty(event, 'target', { value: target });
      await emit('node-double-click', { event, node: flowNode(id) });

      return wrapper.emitted('edit');
    };
    const { alpha } = sample;

    expect(await twice(line.node.id)).toBeUndefined();
    expect(
      await twice(alpha.id, item(alpha.id).get('.vue-flow__handle').element),
    ).toBeUndefined();
    expect(await twice(alpha.id)).toEqual([[alpha.id]]);
  });
});

describe('a new connection', () => {
  const connections = ({ store }) => store.doc.edges.length;

  test('that ends at no point is not made', async () => {
    const opened = await mountCanvas(sample.doc);

    await opened.emit('connect-start', { nodeId: sample.bravo.id });
    await opened.emit('connect-end');

    expect(connections(opened)).toBe(1);
    expect(opened.store.notice).toBeNull();
  });

  test('is made in a diagram that can be edited, and not in a read-only one', async () => {
    const opened = await mountCanvas(sample.doc);
    const connection = {
      source: sample.bravo.id,
      sourceHandle: sample.bravo.device.interfaces[0].id,
      target: sample.sw.id,
      targetHandle: null,
    };

    opened.store.readOnly = true;
    await opened.emit('connect', connection);
    expect(connections(opened)).toBe(1);
    expect(opened.store.error).toBe('');

    opened.store.readOnly = false;
    await opened.emit('connect', connection);
    expect(connections(opened)).toBe(2);
  });
});

describe('a selection', () => {
  const select = (id, selected = true) => ({ type: 'select', id, selected });

  test('comes with other changes of the nodes', async () => {
    const { emit, store } = await mountCanvas(sample.doc);
    const { alpha } = sample;

    await emit('nodes-change', [
      { type: 'dimensions', id: sample.bravo.id },
      select(alpha.id),
    ]);

    expect(store.selection.nodes).toEqual([alpha.id]);
  });

  test('of a connection that hides, or is selected already, changes nothing', async () => {
    const { emit, store } = await mountCanvas(sample.doc);
    const { edge } = sample;

    await emit('edges-change', [select(edge.id)]);
    expect(store.selection.edges).toEqual([edge.id]);

    const before = store.selection;

    await emit('edges-change', [select(edge.id)]);
    expect(store.selection).toBe(before);

    setSetting('showConnections', false);
    await flushPromises();
    await emit('edges-change', [select(edge.id)]);
    expect(store.selection.edges).toEqual([]);
  });
});

test('a drop on a read-only diagram adds nothing', async () => {
  const { canvas, store } = await mountCanvas(sample.doc);
  const dataTransfer = {
    getData: (type) => (type === PALETTE_MIME ? 'note' : ''),
  };

  store.readOnly = true;
  await canvas.trigger('drop', { ...at, dataTransfer });
  expect(store.doc.nodes).toHaveLength(3);
  expect(store.error).toBe('');
});

describe('the canvas', () => {
  test('draws the grid only for a diagram that has it on', async () => {
    const { canvas, store } = await mountCanvas(sample.doc);

    expect(canvas.find('.vue-flow__background').exists()).toBe(true);
    store.setDocument(setGrid(sample.doc, { enabled: false }));
    await flushPromises();
    expect(canvas.find('.vue-flow__background').exists()).toBe(false);
  });

  test('without a size has no part in view, and nothing for Fit to change', async () => {
    const { canvas, store, wrapper } = await mountCanvas(sample.doc);

    expect(wrapper.vm.visibleArea()).toBeNull();
    await canvas.get('.vue-flow__controls-fitview').trigger('click');
    expect(store.announcement).toBe('The diagram already fits the view.');
  });

  test('that closes while Reset view waits to fit leaves nothing behind', async () => {
    setSetting('openZoom', 'fit');

    const { wrapper } = await mountCanvas(sample.doc);
    const reset = wrapper.vm.resetViewport();

    wrapper.unmount();

    await expect(reset).resolves.toBeUndefined();
  });

  test('names a zoom button without a key alone in its tooltip', async () => {
    const { canvas } = await mountCanvas(sample.doc);
    const button = canvas.get('.vue-flow__controls-zoomin').element;

    canvas.element.getBoundingClientRect = () => new DOMRect(0, 0, 900, 600);
    button.getBoundingClientRect = () => new DOMRect(10, 500, 26, 26);
    setShortcut('view.zoomIn', []);
    button.focus();
    await vi.waitFor(() =>
      expect(canvas.get('[data-testid="zoom-tooltip"]').text()).toBe('Zoom in'),
    );
  });
});
