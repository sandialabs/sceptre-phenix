// The State of Health graph drawn as SVG for the image exports: well formed,
// one card for each VM, escaped text, a box that holds every card, and each
// icon embedded once however many cards show it.
import fc from 'fast-check';
import { Window } from 'happy-dom';
import { describe, expect, it } from 'vitest';

import { fitText, graphSvg } from '@/utils/soh/cardSvg.js';
import { composeSvg } from '@/utils/soh/exportImage.js';
import {
  CARD_ACCENTS,
  CARD_BACKGROUND,
  NODE_BOX,
  NODE_BOXES,
  SIMPLE_CIRCLE,
  SIMPLE_FONT,
  SIMPLE_GAP,
  SOH_ERROR_COLOR,
  STATUS_LABELS,
} from '@/utils/soh/graph.js';
import { sohFixture } from './helpers/sohFixture.js';

// The composed SVG document, or a failure when it is not well formed: no
// parse error, and no & that does not start an entity.
function parse(svg) {
  expect(svg).not.toMatch(/&(?!(?:amp|lt|gt|quot|apos|#\d+);)/);
  const window = new Window();
  try {
    const doc = new window.DOMParser().parseFromString(svg, 'image/svg+xml');
    expect(doc.querySelector('parsererror')).toBeNull();
    return doc;
  } finally {
    window.close();
  }
}

const ICONS = {
  linux: 'data:image/png;base64,TElOVVg=',
  windows: 'data:image/png;base64,V0lORE9XUw==',
  centos: 'data:image/png;base64,Q0VOVE9T',
  router: 'data:image/png;base64,Uk9VVEVS',
  firewall: 'data:image/png;base64,RklSRVdBTEw=',
  vlan: 'data:image/png;base64,VkxBTg==',
};

// the fixture laid out on a grid, as {graph, defs, bbox} and composed
function drawn(nodes, edges, more = {}) {
  const centers = new Map(
    nodes.map((n, i) => [
      n.id,
      { x: (i % 5) * 260, y: Math.floor(i / 5) * 160 },
    ]),
  );
  const out = graphSvg({
    nodes,
    edges,
    centers,
    groups: [],
    faintEdges: new Set(),
    running: true,
    vlanIds: { corp: 202 },
    icons: ICONS,
    ...more,
  });
  const { svg } = composeSvg({
    ...out,
    transform: { k: 1, x: 0, y: 0 },
    scale: 1,
    title: 'State of Health: demo',
    subtitle: 'all',
  });
  return { ...out, svg, centers };
}

describe('graph SVG', () => {
  const { nodes, edges } = sohFixture();

  it('draws one card for each VM and a pill for each VLAN, with their text', () => {
    const { svg } = drawn(nodes, edges);
    const doc = parse(svg);
    const vms = nodes.filter((n) => n.image !== 'switch');
    expect(doc.querySelectorAll('g.soh-card')).toHaveLength(vms.length);
    expect(doc.querySelectorAll('g.soh-vlan')).toHaveLength(
      nodes.length - vms.length,
    );
    const texts = [...doc.querySelectorAll('g.soh-card text')].map(
      (t) => t.textContent,
    );
    for (const vm of vms) expect(texts).toContain(vm.label);
    // the historian fails one of its checks, and its edge says so in color
    const historian = [...doc.querySelectorAll('g.soh-card')].find((g) =>
      g.textContent.includes('historian'),
    );
    expect(historian.textContent).toContain('1 failing');
    expect(historian.textContent).toContain('Svc 1/2');
    expect(historian.querySelector('rect').getAttribute('stroke')).toBe(
      SOH_ERROR_COLOR,
    );
    // a VLAN with a known ID says it
    const corp = [...doc.querySelectorAll('g.soh-vlan')].find((g) =>
      g.textContent.includes('corp'),
    );
    expect(corp.textContent).toContain('VLAN 202');
    // corp-5's custom style draws its card
    const styled = [...doc.querySelectorAll('g.soh-card')].find((g) =>
      g.textContent.includes('corp-5'),
    );
    const [edge, band] = styled.querySelectorAll('rect');
    expect(edge.getAttribute('stroke')).toBe('#abcdef');
    expect(edge.getAttribute('stroke-dasharray')).toBe('6 4');
    expect(band.getAttribute('fill')).toBe('#123456');
  });

  it('embeds each icon once, however many cards show it', () => {
    const { svg, defs } = drawn(nodes, edges);
    // the fixture shows every icon
    for (const [key, url] of Object.entries(ICONS)) {
      expect(svg.split(url).length - 1, key).toBe(1);
    }
    expect(defs.match(/<image /g)).toHaveLength(Object.keys(ICONS).length);
    expect(svg.match(/<use href="#soh-icon-linux"/g).length).toBeGreaterThan(1);
  });

  it.each(['detailed', 'simple'])(
    'leaves out an icon it has no image for (%s)',
    (mode) => {
      // a Simple node shows its icon while the experiment is stopped
      const { svg, defs } = drawn(nodes, edges, {
        icons: { vlan: ICONS.vlan },
        running: false,
        mode,
      });
      expect(defs).toBe(
        `<image id="soh-icon-vlan" href="${ICONS.vlan}" width="24" height="24"/>`,
      );
      expect(svg).not.toContain('#soh-icon-linux');
    },
  );

  it('counts the addresses and check kinds that do not fit, and draws a failing card solid', () => {
    const down = [{ error: 'down' }];
    const web = {
      id: 0,
      label: 'web',
      image: 'linux',
      status: 'running',
      tags: { __sohStyle: 'stroke-dasharray: 3 2' },
      ips: ['10.0.0.1', '10.0.0.2', '10.0.0.3'],
      soh: { errors: true, files: down, services: down, processes: down },
    };
    const doc = parse(drawn([web], []).svg);
    const card = doc.querySelector('g.soh-card');
    const texts = [...card.querySelectorAll('text')].map((t) => t.textContent);
    expect(texts).toContain('10.0.0.1, 10.0.0.2 +1');
    expect(texts).toContain('Files 0/1  Svc 0/1  +1');
    expect(card.querySelector('rect').hasAttribute('stroke-dasharray')).toBe(
      false,
    );
  });

  it('leaves out a node with no center, and its edges', () => {
    const [web, db, lan] = ['web', 'db', 'lan'].map((label, id) => ({
      id,
      label,
      image: label === 'lan' ? 'switch' : 'linux',
      status: 'running',
    }));
    const { graph } = drawn(
      [web, db, lan],
      [
        { id: 0, source: 0, target: 2 },
        { id: 1, source: 1, target: 2 },
      ],
      {
        centers: new Map([
          [0, { x: 0, y: 0 }],
          [2, { x: 0, y: 200 }],
        ]),
      },
    );
    expect(graph).toContain('>web<');
    expect(graph).not.toContain('>db<');
    expect(graph.match(/<line /g)).toHaveLength(1);
  });

  it('boxes each layout group behind its cards, headed with its VLAN ID', () => {
    const corp = nodes
      .filter((n) => /^corp-\d+$/.test(n.label))
      .map((n) => n.id);
    const historian = nodes.find((n) => n.label === 'historian').id;
    const { svg, bbox, centers } = drawn(nodes, edges, {
      groups: [
        { id: 'vlan-corp', label: 'CORP', members: corp },
        { id: 'block', members: [historian] },
      ],
    });
    const doc = parse(svg);
    const boxes = [...doc.querySelectorAll('rect[stroke-dasharray="6 4"]')]
      .filter((r) => !r.closest('g.soh-card'))
      .map((r) => {
        const [x, y, width, height] = ['x', 'y', 'width', 'height'].map((a) =>
          Number(r.getAttribute(a)),
        );
        return { x, y, width, height };
      });
    expect(boxes).toHaveLength(2);
    const holds = (box, ids) => {
      for (const id of ids) {
        const c = centers.get(id);
        expect(c.x).toBeGreaterThan(box.x);
        expect(c.x).toBeLessThan(box.x + box.width);
        expect(c.y).toBeGreaterThan(box.y);
        expect(c.y).toBeLessThan(box.y + box.height);
      }
    };
    holds(boxes[0], corp);
    holds(boxes[1], [historian]);
    // a VLAN group says its VLAN ID; a host block has no heading
    const headings = [...doc.querySelectorAll('text')]
      .map((t) => t.textContent)
      .filter((t) => /^CORP/.test(t));
    expect(headings).toEqual(['CORP (202)']);
    // the drawing's box holds the group boxes too
    for (const box of boxes) {
      expect(bbox.x).toBeLessThanOrEqual(box.x);
      expect(bbox.y).toBeLessThanOrEqual(box.y);
      expect(bbox.x + bbox.width).toBeGreaterThanOrEqual(box.x + box.width);
      expect(bbox.y + bbox.height).toBeGreaterThanOrEqual(box.y + box.height);
    }
  });

  it('draws faint lines for the edges of hosts in a VLAN block', () => {
    const faint = new Set([edges[0].id]);
    const { graph } = drawn(nodes, edges, { faintEdges: faint });
    const lines = graph.match(/<line [^>]*>/g);
    expect(lines).toHaveLength(edges.length);
    expect(
      lines.filter((l) => l.includes('stroke-opacity="0.2"')),
    ).toHaveLength(1);
  });

  it('escapes any text, and its box holds every card', () => {
    const label = fc.string({ maxLength: 30 });
    fc.assert(
      fc.property(
        fc.array(
          fc.tuple(label, fc.constantFrom('linux', 'switch', 'Router')),
          {
            minLength: 1,
            maxLength: 12,
          },
        ),
        fc.array(fc.string({ maxLength: 20 }), { maxLength: 4 }),
        (rows, ips) => {
          const list = rows.map(([text, image], id) => ({
            id,
            label: text,
            image,
            status: 'running',
            tags: {},
            soh: null,
            ips,
          }));
          const { svg, bbox, centers } = drawn(list, []);
          const doc = parse(svg);
          expect(doc.querySelectorAll('g.soh-card, g.soh-vlan')).toHaveLength(
            list.length,
          );
          for (const n of list) {
            const c = centers.get(n.id);
            const box = n.image === 'switch' ? NODE_BOX.vlan : NODE_BOX.vm;
            expect(bbox.x).toBeLessThanOrEqual(c.x - box.width / 2);
            expect(bbox.y).toBeLessThanOrEqual(c.y - box.height / 2);
            expect(bbox.x + bbox.width).toBeGreaterThanOrEqual(
              c.x + box.width / 2,
            );
            expect(bbox.y + bbox.height).toBeGreaterThanOrEqual(
              c.y + box.height / 2,
            );
          }
        },
      ),
      { numRuns: 50 },
    );
  });

  it('cuts long text with an ellipsis, by character', () => {
    expect(fitText('historian', 22)).toBe('historian');
    expect(fitText('abcdef', 4)).toBe('abc…');
    expect(fitText('漢字漢字漢字', 3)).toBe('漢字…');
    fc.assert(
      fc.property(
        fc.string({ unit: 'grapheme' }),
        fc.integer({ min: 1, max: 40 }),
        (s, max) => {
          const out = [...fitText(s, max)];
          expect(out.length).toBeLessThanOrEqual(max);
          if ([...s].length <= max) expect(out.join('')).toBe(s);
          else expect(out.at(-1)).toBe('…');
        },
      ),
      { numRuns: 100 },
    );
  });
});

describe('graph SVG of Simple nodes', () => {
  const { nodes, edges } = sohFixture();
  const vms = nodes.filter((n) => n.image !== 'switch');
  const simple = (more = {}) =>
    drawn(nodes, edges, { mode: 'simple', ...more });

  // the Simple group of the node with this label
  const nodeOf = (doc, label) =>
    [...doc.querySelectorAll('g.soh-simple, g.soh-simple-vlan')].find(
      (g) => g.querySelector('text').textContent === label,
    );

  it('draws a circle with its name for each VM and VLAN, and no card, under the title and over the legend', () => {
    const { svg } = simple();
    const doc = parse(svg);
    expect(doc.querySelector('title').textContent).toBe(
      'State of Health: demo',
    );
    expect(
      [...doc.querySelectorAll('g.legend text')].map((t) => t.textContent),
    ).toEqual([
      'VLAN segment',
      ...Object.values(STATUS_LABELS),
      'Checks failing',
    ]);
    expect(doc.querySelectorAll('g.soh-card, g.soh-vlan')).toHaveLength(0);
    expect(doc.querySelectorAll('g.soh-simple')).toHaveLength(vms.length);
    expect(doc.querySelectorAll('g.soh-simple-vlan')).toHaveLength(
      nodes.length - vms.length,
    );
    for (const n of nodes) {
      const g = nodeOf(doc, n.label);
      const circle = g.querySelector('circle');
      // the stroke is inside the circle, as the page's border
      const r = Number(circle.getAttribute('r'));
      const width = Number(circle.getAttribute('stroke-width'));
      expect(r + width / 2).toBeCloseTo(SIMPLE_CIRCLE / 2, 6);
      // the name is centered under the circle in the page's font size, its
      // baseline one gap and one font size below the circle, as on the page
      const label = g.querySelector('text');
      expect(label.getAttribute('text-anchor')).toBe('middle');
      expect(label.getAttribute('x')).toBe(circle.getAttribute('cx'));
      expect(Number(label.getAttribute('font-size'))).toBe(SIMPLE_FONT);
      expect(Number(label.getAttribute('y'))).toBeCloseTo(
        Number(circle.getAttribute('cy')) +
          SIMPLE_CIRCLE / 2 +
          SIMPLE_GAP +
          SIMPLE_FONT,
        6,
      );
    }
  });

  it('cuts a long name to the width of a Simple box, with an ellipsis', () => {
    const name = 'substation-gateway-north-07';
    const list = [{ id: 0, label: name, image: 'linux', status: 'running' }];
    const doc = parse(drawn(list, [], { mode: 'simple' }).svg);
    const text = doc.querySelector('g.soh-simple text').textContent;
    expect(text).toBe(`${name.slice(0, text.length - 1)}…`);
    // about half an em for each character
    expect(text.length * (SIMPLE_FONT / 2)).toBeLessThanOrEqual(
      NODE_BOXES.simple.vm.width,
    );
    // a name of the sample, as power-provider, is not cut
    const short = [
      { id: 0, label: 'power-provider', image: 'linux', status: 'running' },
    ];
    expect(
      parse(drawn(short, [], { mode: 'simple' }).svg).querySelector(
        'g.soh-simple text',
      ).textContent,
    ).toBe('power-provider');
  });

  it('fills a circle with the status color, marks failing checks, and draws custom styles', () => {
    const doc = parse(simple().svg);
    const circle = (label) =>
      nodeOf(doc, label).querySelector('circle').attributes;
    const attr = (label, name) => circle(label).getNamedItem(name)?.value;
    expect(attr('corp-0', 'fill')).toBe(CARD_ACCENTS.running);
    expect(attr('historian', 'stroke')).toBe(SOH_ERROR_COLOR);
    expect(attr('historian', 'stroke-width')).toBe('3');
    expect(attr('corp-5', 'fill')).toBe('#123456');
    expect(attr('corp-5', 'stroke')).toBe('#abcdef');
    expect(attr('corp-5', 'stroke-dasharray')).toBe('6 4');
    // a running VM shows its status color, not its image; a VLAN its icon
    expect(nodeOf(doc, 'corp-0').querySelector('use')).toBeNull();
    expect(nodeOf(doc, 'corp').querySelector('use').getAttribute('href')).toBe(
      '#soh-icon-vlan',
    );
  });

  it('shows the image of each VM of a stopped experiment, each icon embedded once', () => {
    const { svg, defs } = simple({ running: false });
    const doc = parse(svg);
    const linux = nodeOf(doc, 'corp-0');
    expect(linux.querySelector('circle').getAttribute('fill')).toBe(
      CARD_BACKGROUND,
    );
    expect(linux.querySelector('use').getAttribute('href')).toBe(
      '#soh-icon-linux',
    );
    // the image is 20px wide, as on the page, in the middle of the circle
    const [, tx, ty, s] = linux
      .querySelector('use')
      .getAttribute('transform')
      .match(/^translate\(([-\d.]+),([-\d.]+)\) scale\(([\d.]+)\)$/)
      .map(Number);
    const side =
      Number(doc.querySelector('[id="soh-icon-linux"]').getAttribute('width')) *
      s;
    const circle = linux.querySelector('circle');
    expect(side).toBeCloseTo(20, 0);
    expect(tx + side / 2).toBeCloseTo(Number(circle.getAttribute('cx')), 0);
    expect(ty + side / 2).toBeCloseTo(Number(circle.getAttribute('cy')), 0);
    // the external VMs keep their status color
    const external = nodes.find((n) => n.status === 'external');
    expect(
      nodeOf(doc, external.label).querySelector('circle').getAttribute('fill'),
    ).toBe(CARD_ACCENTS.external);
    for (const url of Object.values(ICONS)) {
      expect(svg.split(url).length - 1).toBeLessThanOrEqual(1);
    }
    expect(defs).toContain('id="soh-icon-linux"');
  });

  it('holds every Simple box and group box, in less room than the cards', () => {
    const corp = nodes
      .filter((n) => /^corp-\d+$/.test(n.label))
      .map((n) => n.id);
    const groups = [{ id: 'vlan-corp', label: 'CORP', members: corp }];
    const { bbox, centers, svg } = simple({ groups });
    const doc = parse(svg);
    expect(
      [...doc.querySelectorAll('text')].map((t) => t.textContent),
    ).toContain('CORP (202)');
    for (const n of nodes) {
      const c = centers.get(n.id);
      const box =
        n.image === 'switch' ? NODE_BOXES.simple.vlan : NODE_BOXES.simple.vm;
      expect(bbox.x).toBeLessThanOrEqual(c.x - box.width / 2);
      expect(bbox.y).toBeLessThanOrEqual(c.y - box.height / 2);
      expect(bbox.x + bbox.width).toBeGreaterThanOrEqual(c.x + box.width / 2);
      expect(bbox.y + bbox.height).toBeGreaterThanOrEqual(c.y + box.height / 2);
    }
    // at the same centers, the cards take more room
    expect(bbox.width).toBeLessThan(drawn(nodes, edges, { groups }).bbox.width);
  });

  it('draws cards when the mode is Detailed, as without a mode', () => {
    expect(drawn(nodes, edges, { mode: 'detailed' }).svg).toBe(
      drawn(nodes, edges).svg,
    );
    expect(drawn(nodes, edges).svg).not.toContain('soh-simple');
  });

  it('escapes any name of a Simple node', () => {
    fc.assert(
      fc.property(
        fc.array(
          fc.tuple(
            fc.string({ maxLength: 30 }),
            fc.constantFrom('linux', 'switch', 'Router'),
          ),
          { minLength: 1, maxLength: 12 },
        ),
        (rows) => {
          const list = rows.map(([label, image], id) => ({
            id,
            label,
            image,
            status: 'running',
            tags: {},
            soh: null,
          }));
          const doc = parse(drawn(list, [], { mode: 'simple' }).svg);
          expect(
            doc.querySelectorAll('g.soh-simple, g.soh-simple-vlan'),
          ).toHaveLength(list.length);
        },
      ),
      { numRuns: 50 },
    );
  });
});
