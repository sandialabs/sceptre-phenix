// @vitest-environment node
// A selected node gets is-selected, and a node the checks found something about
// gets their mark. styles.test.js checks the rules that draw both. A line and a
// shape show the pattern and the color they were given, and what edits them is
// drawn at their position.

import { describe, expect, test, vi } from 'vitest';
import { createSSRApp, h } from 'vue';
import { renderToString } from 'vue/server-renderer';

import DeviceNode from '@/components/builder/nodes/DeviceNode.vue';
import GroupNode from '@/components/builder/nodes/GroupNode.vue';
import IconNode from '@/components/builder/nodes/IconNode.vue';
import LineNode from '@/components/builder/nodes/LineNode.vue';
import NoteNode from '@/components/builder/nodes/NoteNode.vue';
import ShapeNode from '@/components/builder/nodes/ShapeNode.vue';
import SwitchNode from '@/components/builder/nodes/SwitchNode.vue';
import { CANVAS_EDITING } from '@/components/builder/nodes/canvasEditing.js';

import { toFlowNodes } from '@/builder/adapters/vueflow.js';
import { addNode } from '@/builder/model.js';

import { sampleDocument } from './fixtures.js';

// Rendered alone, a node has no canvas handles or tooltip wrapper.
vi.mock('@vue-flow/core', async (importOriginal) => {
  const { ref } = await import('vue');

  return {
    ...(await importOriginal()),
    Handle: { name: 'Handle', render: () => null },
    useNode: () => ({ id: '', nodeEl: ref(null) }),
  };
});

const COMPONENTS = {
  device: DeviceNode,
  switch: SwitchNode,
  note: NoteNode,
  group: GroupNode,
  shape: ShapeNode,
  icon: IconNode,
  line: LineNode,
};

// The node of a kind in the sample document, with a note, a group, a shape
// and an icon added, drawn alone. `patch` changes what the kind holds,
// `issue` is what the checks found about it, and `provide` is what the canvas
// gives it.
async function render(kind, selected, { patch = {}, issue, provide } = {}) {
  const sample = sampleDocument();
  let { doc } = sample;
  const nodes = { device: sample.alpha, switch: sample.sw };

  for (const added of ['note', 'group', 'shape', 'icon', 'line']) {
    const result = addNode(doc, {
      kind: added,
      position: { x: 400, y: 400 },
    });

    doc = result.doc;
    nodes[added] = result.node;
  }

  const { id } = nodes[kind];

  doc = {
    ...doc,
    nodes: doc.nodes.map((node) =>
      node.id === id ? { ...node, [kind]: { ...node[kind], ...patch } } : node,
    ),
  };

  const flow = toFlowNodes(doc, {
    issues: new Map(issue ? [[id, issue]] : []),
  }).find((node) => node.id === id);
  const app = createSSRApp({
    render: () => h(COMPONENTS[kind], { id, data: flow.data, selected }),
  });

  for (const [key, value] of provide ?? []) {
    app.provide(key, value);
  }

  const drawn = {};
  const html = await renderToString(app, drawn);

  // The canvas's label layer holds what is drawn over the nodes.
  return provide ? drawn.teleports['#labels'] : html;
}

// The classes of the node's own element.
function classesOf(html) {
  const node = html.match(/<div class="([^"]*\bbuilder-node\b[^"]*)"/);

  return node[1].split(/\s+/);
}

describe('a selected node on the canvas', () => {
  // A line has no box of its own to select: its stroke shows it.
  test.each(Object.keys(COMPONENTS).filter((kind) => kind !== 'line'))(
    'a %s has the is-selected class only while it is selected',
    async (kind) => {
      expect(classesOf(await render(kind, true))).toContain('is-selected');
      expect(classesOf(await render(kind, false))).not.toContain('is-selected');
    },
  );
});

describe('what the canvas draws of a node', () => {
  test.each(['line', 'shape'])(
    'the handles of a selected %s, at its position until Vue Flow has placed it',
    async (kind) => {
      const doc = { nodes: [] };
      const layer = (placed) =>
        render(kind, true, {
          provide: [
            [
              CANVAS_EDITING,
              { store: { readOnly: false, doc }, flowNode: () => placed },
            ],
            ['builderEdgeLabels', '#labels'],
          ],
        });

      expect(await layer(undefined)).toContain('translate(400px, 400px)');
      expect(await layer({ computedPosition: { x: 9, y: 8 } })).toContain(
        'translate(9px, 8px)',
      );
    },
  );

  test.each(Object.keys(COMPONENTS))(
    'the mark of what the checks found about a %s',
    async (kind) => {
      const html = await render(kind, false, {
        issue: { level: 'error', text: 'Error: too long' },
      });

      expect(html).toMatch(/data-level="error"[^>]*data-testid="node-issue"/);
      expect(html).toContain('Error: too long</span>');
      expect(await render(kind, false)).not.toContain('node-issue');
    },
  );

  test('the border of a shape', async () => {
    const border = async (borderStyle) =>
      (await render('shape', false, { patch: { borderStyle } })).match(
        /data-border="([^"]*)"/,
      )?.[1];

    expect(await border('dotted')).toBe('dotted');
    expect(await border(undefined)).toBeUndefined();
  });

  test('the color of a line, with a casing where the canvas would hide it', async () => {
    const pale = await render('line', false, { patch: { color: '#ffffcc' } });
    const strong = await render('line', false, { patch: { color: '#7a7a7a' } });
    const casing = (html) =>
      html.match(/class="([^"]*builder-edge__casing[^"]*)"/)?.[1].split(' ');

    expect(pale).toContain('--bx-edge-color:#ffffcc');
    expect(casing(pale)).toContain('is-low-light');
    expect(strong).toContain('--bx-edge-color:#7a7a7a');
    expect(casing(strong)).toBeUndefined();
    expect(await render('line', false)).not.toContain('--bx-edge-color');
  });
});
