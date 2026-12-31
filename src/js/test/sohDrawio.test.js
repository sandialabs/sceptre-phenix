// draw.io export of the State of Health graph.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import { buildDrawio, DRAWIO_SCALE } from '@/utils/soh/drawio.js';
import {
  CARD_ACCENTS,
  SOH_ERROR_COLOR,
  STATUS_COLORS,
  VLAN_COLOR,
} from '@/utils/soh/graph.js';
import { sohFixture } from './helpers/sohFixture.js';

const parse = (xml) => {
  const doc = new DOMParser().parseFromString(xml, 'application/xml');
  expect(doc.querySelector('parsererror')).toBeNull();
  return doc;
};

// the style string of a cell as {key: value}; a bare word is its shape
const styleOf = (cell) =>
  Object.fromEntries(
    cell
      .getAttribute('style')
      .split(';')
      .filter(Boolean)
      .map((part) => (part.includes('=') ? part.split('=') : ['shape', part])),
  );

// the vertex of a node, by its label
const vertex = (doc, label) =>
  [...doc.querySelectorAll('UserObject')].find(
    (o) => o.getAttribute('label') === label,
  );

function fixture() {
  const soh = sohFixture();
  const dmz0 = soh.nodes.find((n) => n.label === 'dmz-0');
  dmz0.label = `dmz-0 <a&b "q" 'x'>`;
  dmz0.status = 'running';
  dmz0.soh = {
    errors: true,
    reachability: [
      {
        metadata: { target: '10.0.0.9' },
        error: 'timeout <script>',
      },
      { metadata: { target: '10.0.0.1' }, success: 'ok', error: '' },
    ],
    listeners: [{ metadata: { port: 443 }, error: 'not listening' }],
  };
  const historian = soh.nodes.find((n) => n.label === 'historian');
  historian.soh = { errors: false, processes: [{ metadata: { proc: 'x' } }] };
  soh.nodes.find((n) => n.label === 'corp-0').soh = { errors: true };
  const positions = new Map(
    soh.nodes.map((n, i) => [n.id, { x: i * 10 - 40.123, y: i * 5 }]),
  );
  return { soh, dmz0, positions };
}

describe('draw.io export', () => {
  const { soh, dmz0, positions } = fixture();
  const xml = buildDrawio({
    experiment: 'exp <1> & co',
    nodes: soh.nodes,
    edges: soh.edges,
    positions,
    running: true,
  });
  const doc = parse(xml);

  it('is an uncompressed draw.io file with one page for the experiment', () => {
    expect(doc.documentElement.tagName).toBe('mxfile');
    const pages = doc.querySelectorAll('diagram');
    expect(pages).toHaveLength(1);
    expect(pages[0].getAttribute('name')).toBe('State of Health: exp <1> & co');
    const root = pages[0].querySelector('mxGraphModel > root');
    const [cell0, cell1] = root.children;
    expect([cell0.getAttribute('id'), cell1.getAttribute('parent')]).toEqual([
      '0',
      '0',
    ]);
  });

  it('draws each node once, at the position the graph shows', () => {
    const objects = [...doc.querySelectorAll('UserObject')];
    expect(objects.map((o) => o.getAttribute('label'))).toEqual(
      soh.nodes.map((n) => n.label),
    );
    for (const n of soh.nodes) {
      const geo = vertex(doc, n.label).querySelector('mxGeometry');
      const [x, y, w, h] = ['x', 'y', 'width', 'height'].map((a) =>
        Number(geo.getAttribute(a)),
      );
      const p = positions.get(n.id);
      expect(x + w / 2).toBeCloseTo(p.x * DRAWIO_SCALE, 1);
      expect(y + h / 2).toBeCloseTo(p.y * DRAWIO_SCALE, 1);
    }
  });

  it('draws each VM-VLAN edge between the cells of its nodes', () => {
    const cellId = new Map(
      soh.nodes.map((n) => [n.id, vertex(doc, n.label).getAttribute('id')]),
    );
    const edges = [...doc.querySelectorAll('mxCell[edge="1"]')];
    expect(
      edges.map((e) => [e.getAttribute('source'), e.getAttribute('target')]),
    ).toEqual(
      soh.edges.map((e) => [cellId.get(e.source), cellId.get(e.target)]),
    );
    const ids = [...doc.querySelectorAll('[id]')].map((e) => e.id);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it('gives VMs, routers, firewalls and VLANs each their own shape', () => {
    const shape = (label) =>
      styleOf(vertex(doc, label).querySelector('mxCell')).shape;
    const shapes = ['dmz-1', 'rtr', 'fw', 'dmz'].map(shape);
    expect(new Set(shapes).size).toBe(4);
    expect(shape('dmz-2')).toBe(shapes[0]);
  });

  it('fills each node with the color the graph draws, and rings SOH errors', () => {
    const style = (label) =>
      styleOf(vertex(doc, label).querySelector('mxCell'));
    const byStatus = (status) =>
      soh.nodes.find((n) => n.status === status && n !== dmz0).label;
    expect(style('rtr').fillColor).toBe(STATUS_COLORS.running.toLowerCase());
    expect(style(byStatus('notrunning')).fillColor).toBe(
      STATUS_COLORS.notrunning,
    );
    expect(style(byStatus('notboot')).fillColor).toBe(CARD_ACCENTS.notboot);
    expect(style('dmz').fillColor).toBe(VLAN_COLOR);
    expect(style(dmz0.label).strokeColor).toBe(SOH_ERROR_COLOR);
    expect(style('historian').strokeColor).not.toBe(SOH_ERROR_COLOR);
  });

  it('shows the status and the failed SOH checks as the tooltip', () => {
    expect(vertex(doc, dmz0.label).getAttribute('tooltip')).toBe(
      'Status: Running\n' +
        'Failed SOH checks (2): reachability 10.0.0.9: timeout <script>; ' +
        'listeners 443: not listening',
    );
    expect(vertex(doc, 'historian').getAttribute('tooltip')).toBe(
      'Status: Running\nSOH checks passed',
    );
    // corp-0 has errors with no failed check
    expect(vertex(doc, 'corp-0').getAttribute('tooltip')).toBe(
      'Status: Running\nSOH errors',
    );
    expect(vertex(doc, 'dmz').getAttribute('tooltip')).toBe('VLAN segment');
  });

  it('shows no status colors while the experiment is stopped', () => {
    const stopped = parse(
      buildDrawio({ experiment: 'e', nodes: soh.nodes, positions }),
    );
    const fill = (label) =>
      styleOf(vertex(stopped, label).querySelector('mxCell')).fillColor;
    const notboot = soh.nodes.find((n) => n.status === 'notboot');
    expect(fill('rtr')).toBe('#000000');
    expect(fill(notboot.label)).toBe('#000000');
    expect(fill('dmz')).toBe(VLAN_COLOR);
  });

  it('puts a node the graph has not placed under the others', () => {
    const nodes = [
      { id: 'a', label: 'a', image: 'linux', status: 'running' },
      { id: 'b', label: 'b', image: 'linux', status: 'running' },
    ];
    const one = parse(
      buildDrawio({
        experiment: 'e',
        nodes,
        positions: new Map([['a', { x: 10, y: 20 }]]),
      }),
    );
    const y = (label) =>
      Number(vertex(one, label).querySelector('mxGeometry').getAttribute('y'));
    expect(y('b')).toBeGreaterThan(y('a'));
  });

  it('reads back any label and experiment name as given', () => {
    // text as XML 1.0 allows it, with the characters markup gives meaning to
    const text = fc
      .string({
        unit: fc.oneof(
          fc.constantFrom('<', '>', '&', '"', "'", '\t', '\n', ' ', '#', ';'),
          fc.string({ unit: 'grapheme', minLength: 1, maxLength: 1 }),
        ),
        minLength: 1,
      })
      .filter((s) => s.trim() !== '' && !/\r/.test(s));
    fc.assert(
      fc.property(text, text, (label, experiment) => {
        const out = parse(
          buildDrawio({
            experiment,
            nodes: [{ id: 1, label, image: 'linux', status: 'running' }],
          }),
        );
        expect(out.querySelector('UserObject').getAttribute('label')).toBe(
          label,
        );
        expect(out.querySelector('diagram').getAttribute('name')).toBe(
          `State of Health: ${experiment}`,
        );
      }),
      { numRuns: 100 },
    );
  });
});
