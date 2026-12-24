// The Mermaid download (mermaid.js): the exact text of small diagrams, and
// names that Mermaid would read as syntax.

import fc from 'fast-check';
import { describe, expect, test } from 'vitest';

import { toMermaid } from '@/builder/mermaid.js';
import { updateEdge, updateNetwork } from '@/builder/model.js';

import { sampleDocument } from './fixtures.js';

const text = (...lines) => `${lines.join('\n')}\n`;

function device(id, hostname, rest = {}) {
  return {
    id,
    kind: 'device',
    device: { hostname, interfaces: [{ id: `${id}-eth0`, name: 'eth0' }] },
    ...rest,
  };
}

const group = (id, title, rest = {}) => ({
  id,
  kind: 'group',
  group: { title },
  ...rest,
});

// The lines of a diagram of these nodes, without its header.
const drawn = (nodes) =>
  toMermaid({ nodes }).text.trimEnd().split('\n').slice(1);

// `count` connections from one device to one switch.
function connections(count, name = 'a') {
  return {
    nodes: [
      device('d', name),
      { id: 's', kind: 'switch', label: 'x', switch: {} },
    ],
    edges: Array.from({ length: count }, (_, index) => ({
      id: `e${index}`,
      sourceNodeId: 'd',
      targetNodeId: 's',
    })),
  };
}

describe('toMermaid', () => {
  test('writes the devices, switches and connections under the name', () => {
    const { doc } = sampleDocument();

    expect(toMermaid(doc)).toEqual({
      text: text(
        '---',
        'title: "Sample"',
        '---',
        'flowchart LR',
        '  n1{{"EXP"}}',
        '  n2["alpha"]',
        '  n3["bravo"]',
        '  n2 ---|"eth0: EXP"| n1',
      ),
      devices: 2,
      networks: 1,
      connections: 1,
      tooLarge: false,
    });
  });

  test('gives the same text for the same document', () => {
    const { doc } = sampleDocument();

    expect(toMermaid(structuredClone(doc))).toEqual(toMermaid(doc));
  });

  test('writes an empty flowchart for no document', () => {
    expect(toMermaid(undefined)).toEqual({
      text: text('flowchart LR'),
      devices: 0,
      networks: 0,
      connections: 0,
      tooLarge: false,
    });
  });

  test('quotes the diagram name for YAML, and writes no front matter for a blank one', () => {
    const titled = (name) => toMermaid({ metadata: { name } }).text;

    expect(titled('Site "A":\n #1 \\ <lab>')).toBe(
      text(
        '---',
        String.raw`title: "Site \"A\": #1 \\ <lab>"`,
        '---',
        'flowchart LR',
      ),
    );
    expect(titled(' \n ')).toBe(text('flowchart LR'));
  });

  test('counts a network with two switches once', () => {
    const sw = (id, networkId) => ({
      id,
      kind: 'switch',
      switch: { networkId },
    });
    const chart = toMermaid({
      networks: [{ id: 'n', name: 'CORP' }],
      nodes: [sw('a', 'n'), sw('b', 'n'), sw('c')],
    });

    expect(chart.networks).toBe(1);
  });

  test('leaves out notes, shapes, icons and lines', () => {
    expect(
      drawn([
        { id: 'n', kind: 'note', note: { text: 'todo' } },
        { id: 's', kind: 'shape', shape: { shape: 'circle' } },
        { id: 'i', kind: 'icon', icon: { label: 'pump' } },
        { id: 'l', kind: 'line', line: { label: 'fence' } },
        device('d', 'web'),
      ]),
    ).toEqual(['  n1["web"]']);
  });
});

describe('groups', () => {
  test('are subgraphs, nested as in the diagram', () => {
    expect(
      drawn([
        device('a', 'inner', { parentId: 'cell' }),
        group('site', 'Site'),
        device('b', 'outer', { parentId: 'site' }),
        group('cell', 'Cell 1', { parentId: 'site' }),
        device('c', 'alone'),
        group('empty', 'Empty'),
      ]),
    ).toEqual([
      '  subgraph g1["Site"]',
      '    n2["outer"]',
      '    subgraph g2["Cell 1"]',
      '      n1["inner"]',
      '    end',
      '  end',
      '  n3["alone"]',
      '  subgraph g3["Empty"]',
      '  end',
    ]);
  });

  test('put a node at the top level when its parent is missing or no group', () => {
    expect(
      drawn([
        device('a', 'lost', { parentId: 'gone' }),
        device('b', 'child', { parentId: 'a' }),
        group('g', 'Lost group', { parentId: 'gone' }),
      ]),
    ).toEqual([
      '  n1["lost"]',
      '  n2["child"]',
      '  subgraph g1["Lost group"]',
      '  end',
    ]);
  });

  test('that hold each other are written once, with their nodes', () => {
    expect(
      drawn([
        group('g', 'One', { parentId: 'h' }),
        group('h', 'Two', { parentId: 'g' }),
        device('a', 'web', { parentId: 'h' }),
      ]),
    ).toEqual([
      '  subgraph g1["One"]',
      '    subgraph g2["Two"]',
      '      n1["web"]',
      '    end',
      '  end',
    ]);
  });
});

describe('connections', () => {
  const edgeLines = (doc) =>
    toMermaid(doc)
      .text.split('\n')
      .filter((line) => / -[-.]- ?/.test(line));

  test('are dotted when their own line style, or else that of the network, is not solid', () => {
    const { doc, edge, network } = sampleDocument();
    const own = (lineStyle) => updateEdge(doc, edge.id, { lineStyle });
    const dashed = updateNetwork(doc, network.id, { lineStyle: 'dashed' });

    expect(edgeLines(own('dotted'))).toEqual(['  n2 -.-|"eth0: EXP"| n1']);
    expect(edgeLines(dashed)).toEqual(['  n2 -.-|"eth0: EXP"| n1']);
    expect(
      edgeLines(updateEdge(dashed, edge.id, { lineStyle: 'solid' })),
    ).toEqual(['  n2 ---|"eth0: EXP"| n1']);
  });

  test('are labeled with the interface, the network, both or nothing', () => {
    const { doc, edge } = sampleDocument();
    const withEdge = (change) => ({
      ...doc,
      networks: [{ ...doc.networks[0], lineStyle: 'solid' }],
      edges: [{ ...edge, ...change }],
    });
    const noNetwork = { networkId: undefined, lineStyle: 'solid' };

    // As on the canvas, a connection's own label replaces the network name.
    expect(edgeLines(withEdge({ label: 'uplink' }))).toEqual([
      '  n2 ---|"eth0: uplink"| n1',
    ]);
    expect(edgeLines(withEdge({ sourceHandleId: 'gone' }))).toEqual([
      '  n2 ---|"EXP"| n1',
    ]);
    expect(edgeLines(withEdge(noNetwork))).toEqual(['  n2 ---|"eth0"| n1']);
    expect(
      edgeLines(withEdge({ ...noNetwork, sourceHandleId: 'gone' })),
    ).toEqual(['  n2 --- n1']);
  });

  test('keep the direction in which they are drawn', () => {
    const { doc, edge } = sampleDocument();
    const reversed = {
      ...edge,
      sourceNodeId: edge.targetNodeId,
      sourceHandleId: undefined,
      targetNodeId: edge.sourceNodeId,
      targetHandleId: edge.sourceHandleId,
    };

    expect(edgeLines({ ...doc, edges: [reversed] })).toEqual([
      '  n1 ---|"eth0: EXP"| n2',
    ]);
  });

  test('with a missing end are left out, and not counted', () => {
    const { doc, edge } = sampleDocument();
    const chart = toMermaid({
      ...doc,
      edges: [
        { ...edge, id: 'a', targetNodeId: 'gone' },
        { ...edge, id: 'b', sourceNodeId: 'gone' },
        edge,
      ],
    });

    expect(chart.connections).toBe(1);
    expect(chart.text.match(/ --- ?/g)).toHaveLength(1);
  });
});

describe('names', () => {
  const nodeLine = (name) => drawn([device('d', name)])[0];

  test.each([
    ['say "hi"', 'say #quot;hi#quot;'],
    ['a[b](c){d}|e|', 'a[b](c){d}|e|'],
    ['plc #35;', 'plc #35;35;'],
    ['`run`', '#96;run#96;'],
    ['<b>R&D</b>', '#lt;b#gt;R#amp;D#lt;/b#gt;'],
    ['two\r\n lines\tand\u00a0more', 'two lines and more'],
    ['end', 'end'],
    // Mermaid 11 drops the last semicolon of a line with "style" and a colon
    // before an entity.
    ['style:"x"', 'style#58;#quot;x#quot;'],
    ['50%%{init: {}}%%', '50#37;#37;{init#58; {}}#37;#37;'],
    [String.raw`CORP\nas-01`, 'CORP#92;nas-01'],
    ['$$x$$', '#36;#36;x#36;#36;'],
  ])('%j is written as %j', (name, written) => {
    expect(nodeLine(name)).toBe(`  n1["${written}"]`);
  });

  test('are the kind of the node when they are blank', () => {
    expect(
      drawn([
        device('d', '\n'),
        { id: 's', kind: 'switch', label: ' ' },
        group('g', '\t'),
      ]),
    ).toEqual([
      '  n1["Device"]',
      '  n2{{"Switch"}}',
      '  subgraph g1["Group"]',
      '  end',
    ]);
  });

  test('are escaped in groups, networks and interfaces too', () => {
    const { doc, alpha, network } = sampleDocument();
    const renamed = updateNetwork(doc, network.id, { name: 'A"1"' });
    const handle = alpha.device.interfaces[0].id;
    const nodes = renamed.nodes.map((node) =>
      node.id === alpha.id
        ? {
            ...node,
            device: {
              ...node.device,
              interfaces: [{ id: handle, name: 'e:0' }],
            },
          }
        : node,
    );

    expect(toMermaid({ ...renamed, nodes }).text).toContain(
      '  n2 ---|"e#58;0: A#quot;1#quot;"| n1\n',
    );
    expect(drawn([group('g', 'Cell "1"')])[0]).toBe(
      '  subgraph g1["Cell #quot;1#quot;"]',
    );
  });

  // One line, one quoted label, and the name back when it is decoded.
  test('come back whole, whatever they hold', () => {
    const CHARACTERS = { quot: '"', amp: '&', lt: '<', gt: '>' };
    const decoded = (label) =>
      label.replace(
        /#(\w+);/g,
        (_, code) => CHARACTERS[code] ?? String.fromCharCode(Number(code)),
      );
    const name = fc.string({
      unit: fc.constantFrom(...'"#<>&`:%\\$[]{}()|;-= \n', 'a', '3', 'é', '😀'),
      maxLength: 12,
    });

    fc.assert(
      fc.property(name, (rest) => {
        const hostname = `a${rest}`;
        const lines = drawn([device('d', hostname)]);
        const [, label] = lines[0].match(/^ {2}n1\["([^"<>&`:%\\$]*)"\]$/);

        expect(lines).toHaveLength(1);
        expect(decoded(label)).toBe(hostname.replace(/\s+/g, ' ').trim());
      }),
      { numRuns: 200 },
    );
  });
});

// The default limits of Mermaid 11: 500 connections and 50,000 characters.
describe('tooLarge', () => {
  test('is true past 500 connections', () => {
    expect(toMermaid(connections(500))).toMatchObject({
      connections: 500,
      tooLarge: false,
    });
    expect(toMermaid(connections(501))).toMatchObject({
      connections: 501,
      tooLarge: true,
    });
  });

  test('is true past 50,000 characters', () => {
    const rest = toMermaid(connections(0, 'a')).text.length - 1;
    const full = toMermaid(connections(0, 'a'.repeat(50_000 - rest)));
    const over = toMermaid(connections(0, 'a'.repeat(50_001 - rest)));

    expect(full.text).toHaveLength(50_000);
    expect(full.tooLarge).toBe(false);
    expect(over.tooLarge).toBe(true);
  });
});
