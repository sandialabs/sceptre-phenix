// A line of the State of Health graph (components/soh/SohFlowEdge.vue): from
// center to center of its node boxes, read from the node positions, so a line
// to a node the graph does not render still ends at its center.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import SohFlowEdge from '@/components/soh/SohFlowEdge.vue';
import { NODE_BOX } from '@/utils/soh/graph.js';
import { mountComponent } from './helpers/mount.js';

// the line between two nodes at these top-left corners, with these boxes
async function line(a, b, boxA = NODE_BOX.vm, boxB = NODE_BOX.vlan) {
  const wrapper = await mountComponent(SohFlowEdge, {
    props: {
      id: 'e1',
      sourceNode: { computedPosition: a, data: { box: boxA } },
      targetNode: { computedPosition: b, data: { box: boxB } },
    },
  });
  const paths = wrapper.findAll('path');
  return { wrapper, d: paths[0].attributes('d'), paths };
}

describe('a line', () => {
  it('runs from the center of one box to the center of the other', async () => {
    const { d, paths } = await line({ x: 0, y: 0 }, { x: 400, y: 300 });
    expect(d).toBe('M 104,50 L 480,322');
    // no wide path to hover or click
    expect(paths).toHaveLength(1);
  });

  it('follows the node positions, measured or not', async () => {
    const coordinate = fc.integer({ min: -1e5, max: 1e5 });
    const point = fc.record({ x: coordinate, y: coordinate });
    await fc.assert(
      fc.asyncProperty(point, point, async (a, b) => {
        const { d, wrapper } = await line(a, b, NODE_BOX.vm, NODE_BOX.vm);
        const [x1, y1, x2, y2] = d.match(/-?\d+(\.\d+)?/g).map(Number);
        expect([x1, y1]).toEqual([a.x + 104, a.y + 50]);
        expect([x2, y2]).toEqual([b.x + 104, b.y + 50]);
        wrapper.unmount();
      }),
      { numRuns: 8 },
    );
  });
});
