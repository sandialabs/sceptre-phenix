// Shared State of Health graph helpers: the VM and VLAN counts and the colors
// nodes are drawn and exported in.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  CARD_ACCENTS,
  NODE_BOX,
  adjacency,
  countVlans,
  countVms,
  displayColor,
  layoutInput,
  leafBlocks,
  nodeFill,
  placeBlock,
} from '@/utils/soh/graph.js';
import { sohFixture } from './helpers/sohFixture.js';

describe('counts', () => {
  const { nodes } = sohFixture();
  const running = nodes.filter(
    (n) => n.status === 'running' || n.image === 'switch',
  );

  it.each([
    // a firewall, a router, 16 hosts and the historian; 4 VLANs
    ['the whole graph', nodes, 19, 4],
    // the firewall, the router, 3 hosts and the historian
    ['the nodes a filter shows', running, 6, 4],
    [
      'a VLAN named in upper case',
      [{ id: 1, image: 'SWITCH' }, { id: 2 }],
      1,
      1,
    ],
    ['no nodes', [], 0, 0],
    ['a graph not loaded yet', null, 0, 0],
  ])('counts the VMs and VLANs of %s', (_, list, vms, vlans) => {
    expect(countVms(list)).toBe(vms);
    expect(countVlans(list)).toBe(vlans);
  });

  it('counts every node once, as a VM or a VLAN in whatever case', () => {
    const image = fc.oneof(
      fc.mixedCase(fc.constant('switch')),
      fc.constantFrom('linux', 'windows', 'router', 'firewall', undefined),
      fc.string(),
    );
    fc.assert(
      fc.property(fc.array(fc.record({ image })), (nodes) => {
        const vlans = countVlans(nodes);
        const switches = nodes.filter(
          (n) => String(n.image).toLowerCase() === 'switch',
        ).length;
        expect(vlans).toBe(switches);
        expect(countVms(nodes)).toBe(nodes.length - switches);
        expect(countVlans([...nodes, { image: 'Switch' }])).toBe(vlans + 1);
        expect(countVlans([...nodes, { image: 'switches' }])).toBe(vlans);
      }),
    );
  });
});

describe('node colors', () => {
  it('matches the graph: status colors only while running, VLAN icon always', () => {
    expect(nodeFill({ status: 'running' }, true)).toBe('#4F8F00');
    expect(nodeFill({ status: 'running' }, false)).toBeUndefined();
    expect(nodeFill({ status: 'external' }, false)).toBe('#4fa8f0');
    expect(nodeFill({ status: 'ignore' }, false)).toBe('url(#switch)');
  });

  const linux = (status, style) => ({
    status,
    image: 'linux',
    tags: style ? { __sohStyle: style } : {},
  });

  it.each([
    ['the status color', linux('notrunning'), true, '#ff6b5b'],
    [
      'the card accent of a VM not booted',
      linux('notboot'),
      true,
      CARD_ACCENTS.notboot,
    ],
    [
      'black for a VM not booted of a stopped experiment',
      linux('notboot'),
      false,
      '#000000',
    ],
    ['black for a VM with no status color', linux('running'), false, '#000000'],
    ['the VLAN color', { status: 'ignore', image: 'switch' }, true, '#9aa7b5'],
    [
      'a custom rgb() fill over the status color',
      linux('running', 'stroke: red; fill: rgb(1, 2, 3); '),
      true,
      '#010203',
    ],
    ['a custom fill by name', linux('running', 'fill: black'), true, '#000000'],
    [
      'a custom rgba() fill',
      linux('running', 'fill: rgba(255, 0, 16, 0.5)'),
      true,
      '#ff0010',
    ],
    [
      'a short custom hex fill',
      linux('running', 'fill: #abc'),
      true,
      '#aabbcc',
    ],
    [
      'a custom hex fill in lower case',
      linux('running', 'fill:#4F8F00'),
      true,
      '#4f8f00',
    ],
    [
      'a custom hex fill without its alpha',
      linux('running', 'fill: #4f8f00ff'),
      true,
      '#4f8f00',
    ],
    [
      'the status color for a custom fill that is not a color',
      linux('running', 'fill: url(#linux)'),
      true,
      '#4f8f00',
    ],
  ])('exports %s', (_, node, running, want) => {
    expect(displayColor(node, running)).toBe(want);
  });

  const hexArb = fc
    .array(fc.integer({ min: 0, max: 255 }), { minLength: 3, maxLength: 3 })
    .map((rgb) => ({
      rgb,
      hex: '#' + rgb.map((v) => v.toString(16).padStart(2, '0')).join(''),
    }));

  it('exports a custom fill written as hex or rgb() as the same color', () => {
    fc.assert(
      fc.property(
        hexArb,
        fc.boolean(),
        fc.mixedCase(fc.constantFrom('fill', 'fill ')),
        fc.constantFrom('', 'stroke: red;', 'stroke-width: 2; '),
        (color, asRgb, key, other) => {
          const { rgb, hex } = color;
          const value = asRgb ? `rgb(${rgb.join(', ')})` : hex.toUpperCase();
          const style = `${other}${key}:${value}; opacity: 1`;
          for (const running of [true, false]) {
            expect(displayColor(linux('notrunning', style), running)).toBe(hex);
          }
          // VLANs keep the VLAN color
          const vlan = { image: 'switch', tags: { __sohStyle: style } };
          expect(displayColor(vlan, true)).toBe('#9aa7b5');
        },
      ),
    );
  });

  it('exports some #rrggbb color for any node', () => {
    const node = fc.record(
      {
        status: fc.oneof(fc.string(), fc.constantFrom('running', 'ignore')),
        image: fc.oneof(fc.string(), fc.constantFrom('switch', 'router')),
        tags: fc.oneof(
          fc.anything(),
          fc.record({ __sohStyle: fc.oneof(fc.string(), fc.anything()) }),
        ),
      },
      { requiredKeys: [] },
    );
    fc.assert(
      fc.property(
        fc.oneof(node, fc.constant(null)),
        fc.boolean(),
        (n, running) => {
          expect(displayColor(n, running)).toMatch(/^#[0-9a-f]{6}$/);
        },
      ),
      // a style that cannot convert to text
      { examples: [[{ tags: { __sohStyle: [{ toString: '' }] } }, false]] },
    );
  });
});

describe('VLAN blocks', () => {
  const { nodes, edges } = sohFixture();
  const graph = layoutInput(nodes, edges);

  it('sizes each node of the layout input by its card or pill', () => {
    for (const n of graph.nodes) {
      const box = n.image === 'switch' ? NODE_BOX.vlan : NODE_BOX.vm;
      expect([n.width, n.height]).toEqual([box.width, box.height]);
    }
  });

  it('packs the hosts of a VLAN as cards that do not touch, under its pill', () => {
    const blocks = leafBlocks(graph, adjacency(graph));
    const corp = nodes.find((n) => n.label === 'corp').id;
    const block = blocks.get(corp);
    const positions = new Map();
    placeBlock(positions, corp, block, 0, 0);
    const pill = positions.get(corp);
    const cards = block.leaves.map((id) => positions.get(id));
    const top = Math.min(...cards.map((c) => c.y));
    // 16 units from the bottom of the pill to the top of the first row
    expect(
      top - NODE_BOX.vm.height / 2 - (pill.y + NODE_BOX.vlan.height / 2),
    ).toBe(16);
    // neighbors in a row and in a column are a gap apart
    const xs = [...new Set(cards.map((c) => c.x))].sort((a, b) => a - b);
    const ys = [...new Set(cards.map((c) => c.y))].sort((a, b) => a - b);
    expect(xs[1] - xs[0]).toBeGreaterThan(NODE_BOX.vm.width);
    expect(ys[1] - ys[0]).toBeGreaterThan(NODE_BOX.vm.height);
    // the grid is centered under the pill, and the block holds it
    expect((xs[0] + xs.at(-1)) / 2).toBe(pill.x);
    expect(xs.at(-1) - xs[0] + NODE_BOX.vm.width).toBeLessThanOrEqual(block.w);
    expect(ys.at(-1) + NODE_BOX.vm.height / 2).toBeLessThanOrEqual(block.h);
  });
});
