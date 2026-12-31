// What changed between two snapshots, as counted lines (diff.js).

import fc from 'fast-check';
import { describe, expect, test } from 'vitest';

import { applyOps, documentOp, makeCounter, scaffold } from './arbitraries.js';
import { compareDocuments } from '@/builder/diff.js';
import {
  addTemplate,
  groupNodes,
  moveNodes,
  placeholderLayers,
  removeElements,
  setGrid,
  setIconSize,
  setLayers,
  setLayerSetOptions,
  updateNetwork,
} from '@/builder/model.js';
import { deepCopy } from '@/builder/values.js';

// Two networks with a switch each, three devices and two connections.
const BASE = scaffold(makeCounter());
const DEVICES = BASE.nodes.filter((node) => node.kind === 'device');

const texts = (from, to) => compareDocuments(from, to).map(({ text }) => text);

// The document with `change` (a patch, or a function of the item) made to the
// items of `list` that `ids` names.
function edited(doc, list, ids, change) {
  return {
    ...doc,
    [list]: doc[list].map((item) =>
      ids.includes(item.id)
        ? { ...item, ...(change instanceof Function ? change(item) : change) }
        : item,
    ),
  };
}

const device = (at) => DEVICES[at].id;
const settings = (item) => ({
  device: { ...item.device, spec: { ...item.device.spec, type: 'Router' } },
});

describe('compareDocuments', () => {
  test.each([
    [
      'a node deleted, and the same node added',
      BASE,
      removeElements(BASE, { nodes: [device(2)] }),
      ['1 node deleted'],
      ['1 node added'],
    ],
    [
      'the settings of two nodes',
      BASE,
      edited(BASE, 'nodes', [device(0), device(1)], settings),
      ['2 nodes changed settings'],
    ],
    [
      'the position of a node',
      BASE,
      moveNodes(BASE, [{ id: device(0), position: { x: 5, y: 5 } }]),
      ['1 node changed position'],
    ],
    [
      'the size of a node',
      BASE,
      edited(BASE, 'nodes', [device(0)], { size: { width: 9, height: 9 } }),
      ['1 node resized'],
    ],
    [
      'networks deleted, and the same networks added',
      BASE,
      { ...BASE, networks: [] },
      ['2 networks deleted'],
      ['2 networks added'],
    ],
    [
      'a connection deleted, and the same connection added',
      BASE,
      { ...BASE, edges: BASE.edges.slice(1) },
      ['1 connection deleted'],
      ['1 connection added'],
    ],
    [
      'the description of two networks',
      BASE,
      edited(
        BASE,
        'networks',
        BASE.networks.map(({ id }) => id),
        { description: 'Plant floor' },
      ),
      ['2 networks changed'],
    ],
    [
      'the label of a connection',
      BASE,
      edited(BASE, 'edges', [BASE.edges[0].id], { label: 'uplink' }),
      ['1 connection changed'],
    ],
    [
      'the name of the diagram',
      BASE,
      { ...BASE, metadata: { ...BASE.metadata, name: 'Pump station' } },
      ['Diagram name or description changed'],
    ],
    [
      'the description of the diagram',
      BASE,
      {
        ...BASE,
        metadata: { ...BASE.metadata, description: 'Training range' },
      },
      ['Diagram name or description changed'],
    ],
    [
      'the notes of the diagram',
      BASE,
      { ...BASE, metadata: { ...BASE.metadata, notes: ['Check the PLCs'] } },
      ['Diagram notes, icon size or grid changed'],
    ],
    [
      'the icon size',
      BASE,
      setIconSize(BASE, 'large'),
      ['Diagram notes, icon size or grid changed'],
    ],
    [
      'the grid',
      BASE,
      setGrid(BASE, { size: 32 }),
      ['Diagram notes, icon size or grid changed'],
    ],
    [
      'the layout chosen, which moved no node',
      BASE,
      { ...BASE, layout: 'cards' },
      ['Layout changed'],
    ],
    [
      'the layers',
      BASE,
      setLayers(BASE, [{ id: 0, label: 'Field' }]),
      ['Layers changed'],
    ],
    [
      'the options of the layer set',
      BASE,
      setLayerSetOptions(BASE, { layerOutlines: true }),
      ['Layers changed'],
    ],
    [
      'the scenarios',
      BASE,
      { ...BASE, scenarios: ['ntp'] },
      ['Scenarios changed'],
    ],
    [
      'the sound device',
      BASE,
      { ...BASE, sound: 'hda' },
      ['Sound device changed'],
    ],
    [
      'a template',
      BASE,
      addTemplate(BASE, { name: 'PLC', device: { spec: {} } }).doc,
      ['Templates changed'],
    ],
    [
      'a custom icon',
      { ...BASE, icons: { plc: { data: 'YQ==' } } },
      { ...BASE, icons: { plc: { data: 'Yg==' } } },
      ['Custom icons changed'],
    ],
  ])('counts %s', (_, from, to, forward, back = forward) => {
    expect(texts(from, to)).toEqual(forward);
    expect(texts(to, from)).toEqual(back);
  });

  test('counts a node in each line that it is in, and gives the lines in order', () => {
    const { doc } = groupNodes(BASE, [device(0), device(1)]);
    const moved = moveNodes(doc, [
      { id: device(0), position: { x: 900, y: 900 } },
    ]);
    const to = {
      ...edited(moved, 'nodes', [device(0)], settings),
      scenarios: ['ntp'],
    };

    expect(compareDocuments(BASE, to)).toEqual([
      { key: 'nodesAdded', count: 1, text: '1 node added' },
      { key: 'nodesSettings', count: 1, text: '1 node changed settings' },
      { key: 'nodesPosition', count: 1, text: '1 node changed position' },
      { key: 'nodesGroup', count: 2, text: '2 nodes moved to another group' },
      { key: 'scenarios', count: 1, text: 'Scenarios changed' },
    ]);
  });

  // Positions are absolute, so the members of a group move with it.
  test('counts each node of a moved group', () => {
    const { doc, group } = groupNodes(BASE, [device(0), device(1)]);
    const { x, y } = group.position;

    expect(
      texts(
        doc,
        moveNodes(doc, [{ id: group.id, position: { x: x + 64, y } }]),
      ),
    ).toEqual(['3 nodes changed position']);
  });

  test('a list or an object that is missing is the same as an empty one', () => {
    const bare = { ...DEVICES[0].device, spec: { general: { hostname: 'a' } } };
    const from = edited(BASE, 'nodes', [device(0)], {
      device: { ...bare, interfaces: null },
    });
    const to = edited(BASE, 'nodes', [device(0)], {
      device: {
        ...bare,
        interfaces: [],
        spec: { ...bare.spec, network: { interfaces: [] } },
      },
    });

    expect(texts(from, to)).toEqual([]);
    expect(
      texts(
        { ...BASE, scenarios: [], templates: [], icons: {}, layers: [] },
        BASE,
      ),
    ).toEqual([]);
    expect(
      texts({ metadata: { id: 'a' } }, { nodes: [], networks: [], edges: [] }),
    ).toEqual([]);
    // The editor offers these layers when the diagram has none.
    expect(texts({ ...BASE, layers: placeholderLayers() }, BASE)).toEqual([]);
  });

  // phenix looks some annotations and labels up by their key only, so a key
  // with no value counts.
  test.each(
    ['annotations', 'labels'].flatMap((map) =>
      [null, [], {}, { a: null }].map((value) => [map, value]),
    ),
  )('a key of %s with the value %j counts', (map, value) => {
    const withMap = (entries) => {
      const doc = deepCopy(BASE);

      doc.nodes.find(({ id }) => id === device(0)).device.spec[map] = entries;

      return doc;
    };

    expect(texts(withMap(undefined), withMap({ key: value }))).toEqual([
      '1 node changed settings',
    ]);
    expect(texts(withMap(null), withMap({}))).toEqual([]);
  });

  test('what the server stamps, the view and the order of the lists do not count', () => {
    const from = {
      ...addTemplate(
        addTemplate(BASE, { name: 'PLC', device: { spec: {} } }).doc,
        { name: 'HMI', device: { spec: {} } },
      ).doc,
      scenarios: ['ntp', 'dns'],
      layers: [
        { id: 1, label: 'Control' },
        { id: 0, label: 'Field' },
      ],
    };
    const to = {
      ...from,
      $schema: 'another',
      revision: 2,
      viewport: { x: 40, y: 50, zoom: 2 },
      metadata: {
        ...from.metadata,
        id: 'another',
        createdBy: 'alice',
        createdAt: '2026-10-01T15:04:05Z',
        updatedBy: 'bob',
        updatedAt: '2026-10-02T15:04:05Z',
      },
      ...Object.fromEntries(
        ['nodes', 'networks', 'edges', 'templates', 'scenarios', 'layers'].map(
          (key) => [key, from[key].toReversed()],
        ),
      ),
    };

    expect(texts(from, to)).toEqual([]);
  });

  test('a rename of a network counts its switch and the device on it, which hold its name', () => {
    expect(
      texts(BASE, updateNetwork(BASE, BASE.networks[0].id, { name: 'plant' })),
    ).toEqual(['2 nodes changed settings', '1 network changed']);
  });

  test('a document compared with itself has no change, and the other way round swaps added and deleted', () => {
    const SWAPPED = { Added: 'Deleted', Deleted: 'Added' };
    const counts = (from, to) =>
      Object.fromEntries(
        compareDocuments(from, to).map(({ key, count }) => [key, count]),
      );
    const swapped = (lines) =>
      Object.fromEntries(
        Object.entries(lines).map(([key, count]) => [
          key.replace(/Added$|Deleted$/, (end) => SWAPPED[end]),
          count,
        ]),
      );

    fc.assert(
      fc.property(
        fc.array(documentOp, { maxLength: 8 }),
        fc.array(documentOp, { maxLength: 12 }),
        (before, after) => {
          const counter = makeCounter();
          const from = applyOps(scaffold(counter), before, counter);
          const to = applyOps(from, after, counter);

          expect(compareDocuments(from, deepCopy(from))).toEqual([]);
          expect(counts(to, from)).toEqual(swapped(counts(from, to)));
        },
      ),
      { numRuns: 60 },
    );
  });
});
