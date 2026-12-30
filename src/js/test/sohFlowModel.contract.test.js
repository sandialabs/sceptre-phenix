// The State of Health graph model for Vue Flow: the nodes, edges and group
// boxes it gives, the bounds Fit uses, the card colors and custom styles.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  CARD_ACCENTS,
  CARD_BACKGROUND,
  CARD_BORDER,
  DOT_SCALE,
  DOT_SCALES,
  NODE_BOX,
  NODE_BOXES,
  SIMPLE_CIRCLE,
  SIMPLE_FONT,
  SIMPLE_GAP,
  SIMPLE_LINE,
  SOH_ERROR_COLOR,
  VLAN_COLOR,
  cardAccent,
  dotCenters,
  layoutInput,
  parseNodeStyle,
} from '@/utils/soh/graph.js';
import {
  cardChips,
  cardDefaults,
  cardHealth,
  cardState,
  cardStyle,
  centersOf,
  chipText,
  groupNodes,
  modelBounds,
  nodeKind,
  nodeName,
  osIconKey,
  simpleLook,
  toFlowEdges,
  toFlowNodes,
} from '@/utils/soh/flowModel.js';
import { CHECK_KINDS } from '@/utils/soh/vmHealth.js';
import { compute as layered } from '@/utils/soh/layouts/layered.js';
import { compute as radial } from '@/utils/soh/layouts/radial.js';
import { sohFixture } from './helpers/sohFixture.js';

// WCAG relative luminance and contrast ratio of #rrggbb colors
const luminance = (hex) => {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a, b) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
};
const toHex6 = (color) =>
  /^#[0-9a-f]{3}$/i.test(color)
    ? `#${[...color.slice(1)].map((d) => d + d).join('')}`
    : color;

// a VM or VLAN of GET /experiments/{name}/soh
const nodeArb = (id) =>
  fc.record({
    id: fc.constant(id),
    label: fc.string({ minLength: 1, maxLength: 12 }),
    image: fc.constantFrom('linux', 'windows', 'Router', 'Firewall', 'switch'),
    status: fc.constantFrom(
      'running',
      'notrunning',
      'notboot',
      'notdeploy',
      'external',
    ),
    tags: fc.constant({}),
  });
const graphArb = fc
  .integer({ min: 1, max: 20 })
  .chain((count) =>
    fc.tuple(
      fc.tuple(...Array.from({ length: count }, (_, i) => nodeArb(i))),
      fc.array(
        fc.record({
          x: fc.double({ min: -1e4, max: 1e4, noNaN: true }),
          y: fc.double({ min: -1e4, max: 1e4, noNaN: true }),
        }),
        { minLength: count, maxLength: count },
      ),
    ),
  )
  .map(([nodes, points]) => ({
    nodes,
    centers: new Map(nodes.map((n, i) => [n.id, points[i]])),
  }));

const PROPERTY = { numRuns: 100 };

describe('nodes and edges', () => {
  it('names what each node is drawn as and the icon it shows', () => {
    const cases = [
      [{ image: 'switch' }, 'vlan', 'vlan'],
      [{ image: 'Router' }, 'router', 'router'],
      [{ image: 'FIREWALL' }, 'firewall', 'firewall'],
      [{ image: 'linux' }, 'vm', 'linux'],
      [{ image: 'rhel' }, 'vm', 'rhel'],
      [{ image: 'Windows' }, 'vm', 'windows'],
      [{ image: 'solaris' }, 'vm', null],
      [{}, 'vm', null],
    ];
    for (const [node, kind, icon] of cases) {
      expect([nodeKind(node), osIconKey(node)], node.image).toEqual([
        kind,
        icon,
      ]);
    }
  });

  it('gives every node of the fixture, VLANs and groups included, its own id', async () => {
    const { nodes, edges } = sohFixture();
    const { positions, groups } = await layered(layoutInput(nodes, edges));
    const ids = [
      ...toFlowNodes(nodes, positions),
      ...groupNodes(groups, positions, nodes),
    ].map((n) => n.id);
    expect(groups.length).toBeGreaterThan(0);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it('centers each box on its layout center, and reads the centers back', () => {
    fc.assert(
      fc.property(graphArb, ({ nodes, centers }) => {
        const flow = toFlowNodes(nodes, centers);
        for (const n of flow) {
          const box = n.data.kind === 'vlan' ? NODE_BOX.vlan : NODE_BOX.vm;
          expect(n.data.box).toEqual(box);
        }
        const back = centersOf(flow);
        expect([...back.keys()]).toEqual([...centers.keys()]);
        for (const [id, c] of centers) {
          expect(back.get(id).x).toBeCloseTo(c.x, 6);
          expect(back.get(id).y).toBeCloseTo(c.y, 6);
        }
      }),
      PROPERTY,
    );
  });

  it('places a node the layout left out in the middle of the others', () => {
    const nodes = [0, 1, 2].map((id) => ({ id, label: `vm${id}` }));
    const centers = new Map([
      [0, { x: 0, y: 0 }],
      [1, { x: 400, y: 200 }],
    ]);
    expect(centersOf(toFlowNodes(nodes, centers)).get(2)).toEqual({
      x: 200,
      y: 100,
    });
  });

  it('keeps Vue Flow from naming nodes and lines as its own', () => {
    const { nodes, edges } = sohFixture();
    const centers = new Map(nodes.map((n, i) => [n.id, { x: i * 300, y: 0 }]));
    for (const n of toFlowNodes(nodes, centers)) {
      expect(n.domAttributes).toEqual({ 'aria-roledescription': undefined });
      expect('aria-roledescription' in n.domAttributes).toBe(true);
      expect(n).toMatchObject({
        focusable: false,
        selectable: false,
        connectable: false,
        draggable: true,
      });
      expect(n.ariaLabel).toBeUndefined();
    }
    const flowEdges = toFlowEdges(edges, new Set(), nodes);
    expect(flowEdges).toHaveLength(edges.length);
    for (const e of flowEdges) {
      expect(e.ariaLabel).toBeNull();
      expect(e.domAttributes).toEqual({
        'aria-hidden': 'true',
        'aria-roledescription': undefined,
      });
      expect(e).toMatchObject({ focusable: false, selectable: false });
    }
  });

  it('draws only the edges whose two nodes it draws, faintly when asked', () => {
    const edgeArb = (ids) =>
      fc.array(
        fc.record({
          source: fc.integer({ min: -2, max: ids + 2 }),
          target: fc.integer({ min: -2, max: ids + 2 }),
        }),
        { maxLength: 30 },
      );
    fc.assert(
      fc.property(
        graphArb.chain((g) =>
          fc.tuple(fc.constant(g), edgeArb(g.nodes.length)),
        ),
        fc.func(fc.boolean()),
        ([{ nodes }, raw], faintOf) => {
          const edges = raw.map((e, id) => ({ ...e, id }));
          const faint = new Set(
            edges.filter((e) => faintOf(e.id)).map((e) => e.id),
          );
          const flowIds = new Set(
            toFlowNodes(nodes, new Map()).map((n) => n.id),
          );
          const flow = toFlowEdges(edges, faint, nodes);
          for (const e of flow) {
            expect(flowIds.has(e.source) && flowIds.has(e.target)).toBe(true);
            const id = Number(e.id.slice(1));
            expect(e.class.includes('soh-edge--faint')).toBe(faint.has(id));
          }
          expect(flow).toHaveLength(
            edges.filter(
              (e) =>
                flowIds.has(String(e.source)) && flowIds.has(String(e.target)),
            ).length,
          );
        },
      ),
      PROPERTY,
    );
  });

  it('marks the highlighted node and names each VLAN with its ID', () => {
    const nodes = [
      { id: 0, label: 'web', image: 'linux' },
      { id: 7, label: 'DMZ', image: 'switch' },
      { id: 8, label: 'ot', image: 'switch' },
    ];
    const flow = toFlowNodes(nodes, new Map(), {
      highlight: '7',
      vlanIds: { dmz: 101 },
    });
    expect(
      flow.map((n) => [n.id, n.type, n.data.highlighted, n.data.vlanId]),
    ).toEqual([
      ['0', 'sohVm', false, null],
      ['7', 'sohVlan', true, 101],
      ['8', 'sohVlan', false, null],
    ]);
  });
});

describe('group boxes and bounds', () => {
  const groupsArb = graphArb.chain((g) =>
    fc.tuple(
      fc.constant(g),
      fc.array(
        fc.record({
          id: fc.integer(),
          label: fc.option(fc.string({ maxLength: 8 }), { nil: undefined }),
          members: fc.subarray(
            g.nodes.map((n) => n.id),
            { minLength: 1 },
          ),
          padding: fc.integer({ min: 0, max: 20 }),
        }),
        { maxLength: 4 },
      ),
    ),
  );

  // whether box a {x0, y0, x1, y1} holds box b
  const holds = (a, b) =>
    a.x0 <= b.x0 + 1e-6 &&
    a.y0 <= b.y0 + 1e-6 &&
    a.x1 >= b.x1 - 1e-6 &&
    a.y1 >= b.y1 - 1e-6;
  const boxOf = (n, c) => {
    const box =
      String(n.image).toLowerCase() === 'switch' ? NODE_BOX.vlan : NODE_BOX.vm;
    return {
      x0: c.x - box.width / 2,
      y0: c.y - box.height / 2,
      x1: c.x + box.width / 2,
      y1: c.y + box.height / 2,
    };
  };

  it('puts each group box around every member box, behind the cards', () => {
    fc.assert(
      fc.property(groupsArb, ([{ nodes, centers }, raw]) => {
        const groups = raw.map((g, i) => ({ ...g, id: `g${i}` }));
        const boxes = groupNodes(groups, centers, nodes);
        expect(boxes).toHaveLength(groups.length);
        for (const [i, b] of boxes.entries()) {
          expect(b).toMatchObject({
            type: 'sohGroup',
            zIndex: -1,
            draggable: false,
            selectable: false,
            focusable: false,
          });
          const outer = {
            x0: b.position.x,
            y0: b.position.y,
            x1: b.position.x + parseFloat(b.style.width),
            y1: b.position.y + parseFloat(b.style.height),
          };
          for (const id of groups[i].members) {
            const n = nodes.find((x) => x.id === id);
            expect(holds(outer, boxOf(n, centers.get(id)))).toBe(true);
          }
        }
      }),
      PROPERTY,
    );
  });

  it('bounds every card, pill and group box, so Fit shows them all', () => {
    fc.assert(
      fc.property(groupsArb, ([{ nodes, centers }, groups]) => {
        const b = modelBounds(centers, nodes, groups);
        const outer = {
          x0: b.x,
          y0: b.y,
          x1: b.x + b.width,
          y1: b.y + b.height,
        };
        for (const n of nodes) {
          expect(holds(outer, boxOf(n, centers.get(n.id)))).toBe(true);
        }
        for (const g of groupNodes(groups, centers, nodes)) {
          expect(
            holds(outer, {
              x0: g.position.x,
              y0: g.position.y,
              x1: g.position.x + parseFloat(g.style.width),
              y1: g.position.y + parseFloat(g.style.height),
            }),
          ).toBe(true);
        }
      }),
      PROPERTY,
    );
    expect(modelBounds(new Map(), [], [])).toBeNull();
  });

  it('links a VLAN group to its ID, and leaves a block box without a heading', async () => {
    const { nodes, edges } = sohFixture();
    const { positions } = await radial(layoutInput(nodes, edges));
    const [vlan] = groupNodes(
      [{ id: 'vlan-102', label: 'CORP', members: [102], padding: 8 }],
      positions,
      nodes,
      { corp: 202 },
    );
    expect(vlan.data).toEqual({ label: 'CORP', members: [102], vlanId: 202 });
    const [block] = groupNodes(
      [{ id: 'block-102', members: [102], padding: 6 }],
      positions,
      nodes,
      { corp: 202 },
    );
    expect(block.data).toEqual({ label: null, members: [102], vlanId: null });
  });
});

describe('card colors and styles', () => {
  // Main bug: a black not booted node vanished on the dark graph.
  it('gives every accent and the card edge 3:1 contrast on the card and on the graph', () => {
    for (const color of [...Object.values(CARD_ACCENTS), CARD_BORDER]) {
      const hex = toHex6(color.toLowerCase());
      expect(hex, color).toMatch(/^#[0-9a-f]{6}$/);
      expect(contrast(hex, CARD_BACKGROUND), color).toBeGreaterThanOrEqual(3);
      expect(contrast(hex, '#333333'), color).toBeGreaterThanOrEqual(3);
    }
    expect(
      contrast(SOH_ERROR_COLOR.toLowerCase(), '#333333'),
    ).toBeGreaterThanOrEqual(3);
    expect(CARD_ACCENTS.notboot).not.toBe('black');
  });

  it('colors a card by status only while the experiment runs, but an external VM always', () => {
    expect(cardAccent('running', true)).toBe(CARD_ACCENTS.running);
    expect(cardAccent('NotBoot', true)).toBe(CARD_ACCENTS.notboot);
    expect(cardAccent('running', false)).toBeNull();
    expect(cardAccent('external', false)).toBe(CARD_ACCENTS.external);
    expect(cardAccent('ignore', true)).toBeNull();
  });

  it.each([
    ['a running VM', { status: 'running' }, true, 'Running'],
    [
      'a stopped experiment',
      { status: 'notdeploy' },
      false,
      'Experiment stopped',
    ],
    [
      'an external VM of a stopped experiment',
      { status: 'external' },
      false,
      'External',
    ],
    ['a VM not booted', { status: 'notboot' }, true, 'Not booted'],
  ])('says the state of %s', (_, node, running, label) => {
    expect(cardState(node, running).label).toBe(label);
  });

  it.each([
    ['no results', null, 'none', 'No results', 'no results'],
    [
      'passing checks',
      { files: [{ metadata: {}, error: '' }] },
      'passing',
      'All passing',
      'all checks passing',
    ],
    [
      'one failing check',
      { files: [{ error: 'gone' }, { error: '' }] },
      'failing',
      '1 failing',
      '1 failing check',
    ],
    [
      'two failing checks',
      { files: [{ error: 'gone' }], services: [{ error: 'down' }] },
      'failing',
      '2 failing',
      '2 failing checks',
    ],
  ])('tells the health of a VM with %s', (_, soh, key, label, spoken) => {
    expect(cardHealth({ soh })).toMatchObject({ key, label, spoken });
  });

  const hex = fc
    .array(fc.integer({ min: 0, max: 255 }), { minLength: 3, maxLength: 3 })
    .map(
      (rgb) => '#' + rgb.map((v) => v.toString(16).padStart(2, '0')).join(''),
    );
  const DASHES = {
    solid: 'stroke-dasharray: 0; ',
    dashed: 'stroke-dasharray: 3 2.236; ',
    dotted: 'stroke-dasharray: 0 2.094; stroke-linecap: round; ',
  };

  it('reads back the style the style modal saves, as card variables', () => {
    fc.assert(
      fc.property(
        fc.option(hex, { nil: null }),
        fc.option(hex, { nil: null }),
        fc.option(fc.constantFrom('solid', 'dashed', 'dotted'), { nil: null }),
        (fill, stroke, dash) => {
          // the text saveStyle writes to the __sohStyle tag
          const css =
            (fill ? `fill: ${fill}; ` : '') +
            (stroke ? `stroke: ${stroke}; ` : '') +
            (dash ? DASHES[dash] : '');
          expect(parseNodeStyle(css)).toEqual({ fill, stroke, dash });
          const node = { image: 'linux', tags: { __sohStyle: css } };
          expect(cardStyle(node)).toEqual({
            ...(fill && { '--soh-accent': fill }),
            ...(stroke && { '--soh-border': stroke }),
            ...(dash && { '--soh-border-style': dash }),
          });
          // a VLAN has no custom style
          expect(cardStyle({ ...node, image: 'switch' })).toEqual({});
        },
      ),
      PROPERTY,
    );
  });

  it.each([
    [
      'an rgb() fill',
      'fill: rgb(1, 2, 3)',
      { fill: '#010203', stroke: null, dash: null },
    ],
    [
      'a comma-separated dot',
      'stroke-dasharray: 0, 2.094',
      { fill: null, stroke: null, dash: 'dotted' },
    ],
    [
      'text that is no color',
      'fill: url(#x); stroke: red',
      { fill: null, stroke: null, dash: null },
    ],
    ['no style', undefined, { fill: null, stroke: null, dash: null }],
  ])('reads %s', (_, css, want) => {
    expect(parseNodeStyle(css)).toEqual(want);
  });

  it('starts the style modal from the card as drawn', () => {
    expect(cardDefaults({ status: 'running' }, true)).toEqual({
      fill: CARD_ACCENTS.running,
      stroke: CARD_BORDER,
      dash: 'solid',
    });
    expect(cardDefaults({ status: 'running' }, false).fill).toBe(CARD_BORDER);
  });
});

describe('the Simple display', () => {
  const MODES = ['simple', 'detailed'];
  const boxFor = (n, mode) =>
    String(n.image).toLowerCase() === 'switch'
      ? NODE_BOXES[mode].vlan
      : NODE_BOXES[mode].vm;

  it('draws round nodes of the Simple box, each centered on its layout center', () => {
    fc.assert(
      fc.property(graphArb, fc.constantFrom(...MODES), (g, mode) => {
        const flow = toFlowNodes(g.nodes, g.centers, { mode, running: true });
        for (const [i, n] of flow.entries()) {
          const vlan = n.data.kind === 'vlan';
          const types = {
            simple: vlan ? 'sohSimpleVlan' : 'sohSimpleVm',
            detailed: vlan ? 'sohVlan' : 'sohVm',
          };
          expect(n.type).toBe(types[mode]);
          expect(n.data.box).toEqual(boxFor(g.nodes[i], mode));
          // only a Simple node carries the look of its circle
          expect(n.data.look).toEqual(
            mode === 'simple' ? simpleLook(g.nodes[i], true) : undefined,
          );
        }
        const back = centersOf(flow);
        for (const [id, c] of g.centers) {
          expect(back.get(id).x).toBeCloseTo(c.x, 6);
          expect(back.get(id).y).toBeCloseTo(c.y, 6);
        }
      }),
      PROPERTY,
    );
  });

  it('keeps a Simple box small, with the circle in its middle and room for the name', () => {
    for (const box of Object.values(NODE_BOXES.simple)) {
      expect(box.width).toBeLessThan(NODE_BOX.vm.width);
      expect(box.height).toBeLessThan(NODE_BOX.vm.height);
      expect(box.width).toBeGreaterThanOrEqual(SIMPLE_CIRCLE);
      // room for the gap and one line of the name under the circle, and as
      // much above
      expect((box.height - SIMPLE_CIRCLE) / 2).toBe(SIMPLE_GAP + SIMPLE_LINE);
      // a name of 14 characters, at about half an em each, fits the box
      expect(box.width).toBeGreaterThanOrEqual(14 * (SIMPLE_FONT / 2));
    }
    expect(SIMPLE_LINE).toBeGreaterThan(SIMPLE_FONT);
    // a target of at least 24 by 24 CSS pixels at zoom 1 (WCAG 2.5.8)
    expect(SIMPLE_CIRCLE).toBeGreaterThanOrEqual(24);
  });

  it('bounds and boxes the Simple boxes of a mode, so Fit shows them all', () => {
    fc.assert(
      fc.property(graphArb, ({ nodes, centers }) => {
        const all = [{ id: 'g', members: nodes.map((n) => n.id) }];
        for (const mode of MODES) {
          const b = modelBounds(centers, nodes, [], mode);
          const [box] = groupNodes(all, centers, nodes, null, mode);
          for (const n of nodes) {
            const c = centers.get(n.id);
            const { width, height } = boxFor(n, mode);
            expect(b.x).toBeLessThanOrEqual(c.x - width / 2 + 1e-6);
            expect(b.y).toBeLessThanOrEqual(c.y - height / 2 + 1e-6);
            expect(b.x + b.width).toBeGreaterThanOrEqual(
              c.x + width / 2 - 1e-6,
            );
            expect(b.y + b.height).toBeGreaterThanOrEqual(
              c.y + height / 2 - 1e-6,
            );
            expect(box.position.x).toBeLessThanOrEqual(c.x - width / 2);
            expect(box.position.y).toBeLessThanOrEqual(c.y - height / 2);
          }
        }
        // Simple nodes are narrower than cards and pills; a VLAN is taller
        // than its pill, for the alias under the circle
        const simple = modelBounds(centers, nodes, [], 'simple');
        const cards = modelBounds(centers, nodes, [], 'detailed');
        expect(simple.width).toBeLessThan(cards.width);
      }),
      PROPERTY,
    );
  });

  it.each([
    [
      'a running VM: its status color, a light edge',
      { image: 'linux', status: 'running' },
      true,
      {
        fill: CARD_ACCENTS.running,
        stroke: CARD_BORDER,
        strokeWidth: 2,
        dash: 'solid',
        failing: false,
        icon: 'linux',
        showIcon: false,
      },
    ],
    [
      'a VM not booted: the light gray that shows on the graph',
      { image: 'Router', status: 'notboot' },
      true,
      {
        fill: CARD_ACCENTS.notboot,
        stroke: CARD_BORDER,
        strokeWidth: 2,
        dash: 'solid',
        failing: false,
        icon: 'router',
        showIcon: false,
      },
    ],
    [
      'a VM of a stopped experiment: its image, as it has no status color',
      { image: 'windows', status: 'running' },
      false,
      {
        fill: CARD_BACKGROUND,
        stroke: CARD_BORDER,
        strokeWidth: 2,
        dash: 'solid',
        failing: false,
        icon: 'windows',
        showIcon: true,
      },
    ],
    [
      'an external VM of a stopped experiment: its status color',
      { image: 'linux', status: 'external' },
      false,
      {
        fill: CARD_ACCENTS.external,
        stroke: CARD_BORDER,
        strokeWidth: 2,
        dash: 'solid',
        failing: false,
        icon: 'linux',
        showIcon: false,
      },
    ],
    [
      'a VM with failing checks: an orange edge over its custom edge',
      {
        image: 'linux',
        status: 'running',
        soh: { errors: true },
        tags: {
          __sohStyle:
            'fill: #123456; stroke: #abcdef; stroke-dasharray: 0 2.094; ',
        },
      },
      true,
      {
        fill: '#123456',
        stroke: SOH_ERROR_COLOR,
        strokeWidth: 3,
        dash: 'solid',
        failing: true,
        icon: 'linux',
        showIcon: false,
      },
    ],
    [
      'a VM with a custom style',
      {
        image: 'solaris',
        status: 'running',
        tags: {
          __sohStyle:
            'fill: #123456; stroke: #abcdef; stroke-dasharray: 3 2.236; ',
        },
      },
      false,
      {
        fill: '#123456',
        stroke: '#abcdef',
        strokeWidth: 2,
        dash: 'dashed',
        failing: false,
        icon: null,
        showIcon: false,
      },
    ],
    [
      'a VLAN: the VLAN icon, with no custom style',
      {
        image: 'switch',
        status: 'ignore',
        tags: { __sohStyle: 'fill: #123456; ' },
      },
      true,
      {
        fill: CARD_BACKGROUND,
        stroke: VLAN_COLOR,
        strokeWidth: 2,
        dash: 'solid',
        failing: false,
        icon: 'vlan',
        showIcon: true,
      },
    ],
  ])('draws %s', (_, node, running, look) => {
    expect(simpleLook(node, running)).toEqual(look);
  });

  it('names a VM by its label, state and health, as its card does', () => {
    const { nodes } = sohFixture();
    const historian = nodes.find((n) => n.label === 'historian');
    expect(nodeName(historian, true)).toBe(
      'historian, Running, 1 failing check. Open State of Health details',
    );
    expect(nodeName(historian, false)).toBe(
      'historian, Experiment stopped, 1 failing check. Open State of Health details',
    );
  });

  it('gives the layouts the boxes of the mode', () => {
    const { nodes, edges } = sohFixture();
    for (const mode of MODES) {
      const input = layoutInput(nodes, edges, mode);
      expect(input.boxes).toBe(NODE_BOXES[mode]);
      for (const [i, n] of input.nodes.entries()) {
        expect({ width: n.width, height: n.height }).toEqual(
          boxFor(nodes[i], mode),
        );
      }
    }
    expect(layoutInput(nodes, edges).boxes).toBe(NODE_BOX);
  });
});

describe('export positions', () => {
  it('scales card centers back to the old dot units', () => {
    fc.assert(
      fc.property(
        fc.array(
          fc.tuple(
            fc.integer(),
            fc.double({ min: -1e5, max: 1e5, noNaN: true }),
            fc.double({ min: -1e5, max: 1e5, noNaN: true }),
          ),
        ),
        (rows) => {
          const centers = new Map(rows.map(([id, x, y]) => [id, { x, y }]));
          const dots = dotCenters(centers);
          expect([...dots.keys()]).toEqual([...centers.keys()]);
          for (const [id, c] of centers) {
            expect(dots.get(id).x * DOT_SCALE).toBeCloseTo(c.x, 6);
            expect(dots.get(id).y * DOT_SCALE).toBeCloseTo(c.y, 6);
          }
          // Simple centers are on a smaller scale of their own
          const small = dotCenters(centers, 'simple');
          for (const [id, c] of centers) {
            expect(small.get(id).x * DOT_SCALES.simple).toBeCloseTo(c.x, 6);
            expect(small.get(id).y * DOT_SCALES.simple).toBeCloseTo(c.y, 6);
          }
        },
      ),
      PROPERTY,
    );
  });

  it('gives a host block the same width in dot units in both modes', async () => {
    const { nodes, edges } = sohFixture();
    const block = async (mode) => {
      const { positions, groups } = await layered(
        layoutInput(nodes, edges, mode),
      );
      // corp's nine hosts, three to a row, in dot units
      const corp = groups.find((g) => g.members[0] === 102).members.slice(1);
      const dots = dotCenters(positions, mode);
      const xs = corp.map((id) => dots.get(id).x);
      return Math.max(...xs) - Math.min(...xs);
    };
    const [simple, detailed] = [await block('simple'), await block('detailed')];
    expect(simple).toBeCloseTo(detailed, 6);
    expect(detailed).toBeCloseTo(2 * 42, 6);
    expect(DOT_SCALES.simple).toBeLessThan(DOT_SCALES.detailed);
  });
});

// a HostState with a result list for each [key, passing, failing]
const sohOf = (kinds) =>
  Object.fromEntries(
    kinds.map(([key, passing, failing]) => [
      key,
      [
        ...Array.from({ length: passing }, () => ({ error: '' })),
        ...Array.from({ length: failing }, () => ({ error: 'down' })),
      ],
    ]),
  );

const chipKeys = ({ shown, hidden }) => [
  shown.map((k) => k.key),
  hidden.map((k) => k.key),
];

describe('card chips', () => {
  // Main bug: the last chip, often the failing one, was cut at the card edge.
  it('puts the failing kinds first and the rest in a +N chip', () => {
    const soh = sohOf([
      ['networking', 2, 0],
      ['reachability', 2, 0],
      ['services', 1, 0],
      ['processes', 1, 1],
      ['customTests', 1, 0],
    ]);
    const chips = cardChips(soh);
    expect(chipKeys(chips)).toEqual([
      ['processes', 'networking'],
      ['reachability', 'services', 'customTests'],
    ]);
    expect(chips.shown.map(chipText)).toEqual(['Proc 1/2', 'Net 2/2']);
  });

  it('shows every chip, failing first, when they fit', () => {
    const soh = sohOf([
      ['networking', 2, 0],
      ['reachability', 1, 1],
    ]);
    expect(chipKeys(cardChips(soh))).toEqual([
      ['reachability', 'networking'],
      [],
    ]);
    expect(chipKeys(cardChips(null))).toEqual([[], []]);
  });

  it('keeps room for the +N chip, or shows it alone', () => {
    const soh = sohOf([
      ['networking', 1, 0],
      ['services', 1, 0],
    ]);
    // both chips fit: 54.4 px each, less the 3 px gap that the last one lacks
    expect(chipKeys(cardChips(soh, 106))).toEqual([
      ['networking', 'services'],
      [],
    ]);
    expect(chipKeys(cardChips(soh, 80))).toEqual([
      ['networking'],
      ['services'],
    ]);
    expect(chipKeys(cardChips(soh, 21))).toEqual([
      [],
      ['networking', 'services'],
    ]);
  });

  it('keeps every kind once, failing ones first, each part in display order, and shows more chips with more room', () => {
    const entryArb = (key) =>
      fc.tuple(
        fc.constant(key),
        fc.integer({ min: 0, max: 99 }),
        fc.integer({ min: 0, max: 99 }),
      );
    const kindsArb = fc
      .subarray(CHECK_KINDS.map((k) => k.key))
      .chain((keys) => fc.tuple(...keys.map(entryArb)));
    const roomArb = fc.integer({ min: 0, max: 600 });
    fc.assert(
      fc.property(kindsArb, roomArb, roomArb, (kinds, a, b) => {
        const soh = sohOf(kinds);
        const { shown, hidden } = cardChips(soh, Math.min(a, b));
        const listed = kinds.filter(([, p, f]) => p + f > 0);
        const inOrder = (failing) =>
          CHECK_KINDS.map((k) => k.key).filter((key) =>
            listed.some(([k, , f]) => k === key && f > 0 === failing),
          );
        expect([...shown, ...hidden].map((k) => k.key)).toEqual([
          ...inOrder(true),
          ...inOrder(false),
        ]);
        expect(
          cardChips(soh, Math.max(a, b)).shown.length,
        ).toBeGreaterThanOrEqual(shown.length);
      }),
      PROPERTY,
    );
  });
});
