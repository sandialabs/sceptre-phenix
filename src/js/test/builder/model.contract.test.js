import { readFileSync } from 'node:fs';

import { describe, expect, test } from 'vitest';
import fc from 'fast-check';

import {
  addInterface,
  addNetwork,
  addNode,
  connect,
  canConnect,
  connectionChanges,
  connectNodes,
  createDocument,
  DEFAULT_GRID_SIZE,
  deviceHandles,
  deviceTypeLabel,
  diagramNoteProblem,
  documentScenarios,
  documentSummary,
  edgeEndpoints,
  findEdge,
  findNode,
  fitGroups,
  groupMinimumSize,
  groupNodes,
  insertLinePoint,
  isDescendant,
  LOOK_KEYS,
  lookOf,
  MAX_DIAGRAM_NOTE_BYTES,
  MAX_DIAGRAM_NOTES,
  metadataOf,
  minimumSize,
  moveNodes,
  nearestSegment,
  networkOfSwitch,
  networkRefusal,
  nextInterfaceName,
  nodeComment,
  nodeLabel,
  nodesBounds,
  removeElements,
  removeInterface,
  removeLinePoint,
  removeNetworks,
  removeTemplate,
  resizedBox,
  resizeNode,
  sameButStamp,
  savedStamp,
  scenarioApps,
  SCHEMA_REVISION,
  SCHEMA_URI,
  setDiagramNotes,
  setDocumentInfo,
  setParent,
  setScenarios,
  setViewport,
  sizeOf,
  snappedLinePoint,
  snappedPoint,
  sourceAnnotations,
  specInterfaceFor,
  specInterfaces,
  STAMP_KEYS,
  syncInterfaceVLANs,
  ungroup,
  updateEdge,
  updateNetwork,
  updateNode,
  validateConnection,
  withStamp,
} from '@/builder/model.js';
import { copySelection, pasteClipboard } from '@/builder/clipboard.js';
import { BUILTIN_TEMPLATES } from '@/builder/catalog.js';
import { nodeOptionsFromTemplate } from '@/builder/templates.js';
import { decodeDocument } from '@/builder/decode.js';
import { validateDocument } from '@/builder/validate.js';

import { applyOp, documentOp, makeCounter, scaffold } from './arbitraries.js';
import { errorsOf, sampleDocument } from './fixtures.js';
import { ICON_DATA, ICON_KEY } from './png.js';

// The document with one node changed by hand, as no edit of the model leaves
// it.
function withNode(doc, id, change) {
  return {
    ...doc,
    nodes: doc.nodes.map((node) =>
      node.id === id ? { ...node, ...change(node) } : node,
    ),
  };
}

describe('document shape', () => {
  test('matches the server wire contract', () => {
    const doc = createDocument({ name: 'Topology' });

    expect(doc.$schema).toBe(SCHEMA_URI);
    expect(SCHEMA_URI).toBe('https://phenix.sandia.gov/schemas/builder/v1');
    expect(doc.revision).toBe(SCHEMA_REVISION);
    expect(doc.revision).toBe(1);
    // The document's own fields are in its metadata, right after the
    // revision, as the server encodes them.
    expect(Object.keys(doc).slice(0, 3)).toEqual([
      '$schema',
      'revision',
      'metadata',
    ]);
    expect(doc.metadata.id).toMatch(
      /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/,
    );
    expect(doc.metadata.name).toBe('Topology');
    expect(doc.nodes).toEqual([]);
    expect(doc.networks).toEqual([]);
    expect(doc.edges).toEqual([]);
    expect(doc.viewport).toEqual({ x: 0, y: 0, zoom: 1 });
    expect(doc.grid).toEqual({ enabled: true, size: DEFAULT_GRID_SIZE });
  });

  test('summarizes nodes, networks and edges', () => {
    const { doc } = sampleDocument();

    expect(documentSummary(doc)).toMatchObject({
      devices: 2,
      switches: 1,
      networks: 1,
      links: 1,
    });
  });
});

describe('nodes', () => {
  test('a device carries hostname, icon key, spec and handles', () => {
    const { doc, alpha } = sampleDocument();
    const node = doc.nodes.find((entry) => entry.id === alpha.id);

    expect(node.kind).toBe('device');
    expect(node.device.hostname).toBe('alpha');
    expect(node.device.iconKey).toBe('linux');
    expect(node.device.spec.general.hostname).toBe('alpha');
    expect(node.device.interfaces).toHaveLength(1);
    expect(node.device.interfaces[0]).toMatchObject({ name: 'eth0', index: 0 });
    expect(node.device.interfaces[0].id).toBeTruthy();
    expect(node).not.toHaveProperty('vlan');
  });

  test('hostnames stay unique', () => {
    let doc = createDocument();

    doc = addNode(doc, { kind: 'device', hostname: 'alpha' }).doc;
    const second = addNode(doc, { kind: 'device', hostname: 'alpha' });

    expect(second.node.device.hostname).toBe('alpha-2');
  });

  // The server folds hostnames with Go's simple lowercase (foldKey), where
  // "İx" and "ix" are one hostname.
  test('an element without a name gets the default name of its kind', () => {
    const doc = createDocument();

    expect(addNode(doc, { hostname: '  ' }).node.device.hostname).toBe('node');
    expect(addNetwork(doc, {}).network.name).toBe('EXP');
    expect(addNetwork(doc, { name: '  ' }).network.name).toBe('EXP');

    // A group with no title is numbered by its label.
    const { doc: grouped, node } = addNode(doc, { kind: 'group' });
    const untitled = withNode(grouped, node.id, () => ({
      group: { color: '' },
    }));

    expect(addNode(untitled, { kind: 'group' }).node.group.title).toBe(
      'Group 2',
    );
  });

  test('an edit of an element that is gone changes nothing', () => {
    const { doc, alpha } = sampleDocument();

    for (const next of [
      updateNode(doc, 'gone', { label: 'x' }),
      updateNetwork(doc, 'gone', { name: 'x' }),
      removeInterface(doc, alpha.id, 'gone'),
      removeTemplate(doc, 'gone'),
      fitGroups(doc, ['gone', alpha.id]),
    ]) {
      expect(next).toBe(doc);
    }

    expect(specInterfaceFor(alpha, 'gone')).toBeUndefined();
    // Without a document, there is no element.
    expect(findNode(undefined, alpha.id)).toBeUndefined();
    expect(minimumSize(undefined, alpha.id)).toEqual({ width: 16, height: 16 });
  });

  test('hostnames are unique in case as the server folds it', () => {
    let doc = createDocument();

    doc = addNode(doc, { kind: 'device', hostname: 'İx' }).doc;

    expect(
      addNode(doc, { kind: 'device', hostname: 'ix' }).node.device.hostname,
    ).toBe('ix-2');
  });

  // phenix's vrouter app configures only Router and Firewall nodes of a router
  // OS type, so the Router runs minirouter and the Firewall VyOS.
  test.each([
    ['server', 'VirtualMachine', 'linux', 'ubuntu.qc2'],
    ['workstation', 'VirtualMachine', 'windows', 'windows10.qc2'],
    ['router', 'Router', 'minirouter', 'minirouter.qc2'],
    ['firewall', 'Firewall', 'vyos', 'vyos.qc2'],
    ['external', 'HIL', undefined, undefined],
  ])(
    'the %s template adds a device of type %s on %s from %s',
    (id, type, osType, image) => {
      const template = BUILTIN_TEMPLATES.find((entry) => entry.id === id);
      const doc = createDocument();
      const { node } = addNode(doc, nodeOptionsFromTemplate(template, doc));

      expect(node.device.hostname).toBe(id);

      expect(node.device.spec.type).toBe(type);
      expect(node.device.spec.hardware?.os_type).toBe(osType);
      expect(node.device.spec.hardware?.drives?.[0]?.image).toBe(image);
    },
  );

  // A template's description says what the template is, in the palette. It
  // is not the node's description.
  test('a template writes no description into its device', () => {
    for (const template of BUILTIN_TEMPLATES) {
      const doc = createDocument();
      const { node } = addNode(doc, nodeOptionsFromTemplate(template, doc));

      expect(template.description, template.id).toBeTruthy();
      expect(node.device.spec.general.description, template.id).toBe('');
      expect(nodeComment(node), template.id).toBe('');
    }
  });

  // The server's built-in templates (BuiltinTemplates in types/builder) are
  // these, and a palette entry adds a device with that icon and spec.
  test('the built-in templates are those of the server, and each makes its device', () => {
    const { templates } = JSON.parse(
      readFileSync(
        new URL(
          '../../../go/types/builder/testdata/builtin-templates.json',
          import.meta.url,
        ),
      ),
    );

    expect(BUILTIN_TEMPLATES).toEqual(templates);
    expect(
      BUILTIN_TEMPLATES.map((template) => {
        const doc = createDocument();
        const { node } = addNode(doc, nodeOptionsFromTemplate(template, doc));

        return {
          id: template.id,
          name: template.name,
          description: template.description,
          device: { iconKey: node.device.iconKey, spec: node.device.spec },
        };
      }),
    ).toEqual(templates);
  });

  // They are shared by every diagram, so nothing may change one.
  test('a built-in template cannot be changed', () => {
    const [server] = BUILTIN_TEMPLATES;

    expect(Object.isFrozen(BUILTIN_TEMPLATES)).toBe(true);
    expect(Object.isFrozen(server.device.spec.hardware.drives[0])).toBe(true);
    expect(() => {
      server.device.spec.general.hostname = 'changed';
    }).toThrow(TypeError);

    // A device made from one is a copy, free to change.
    const doc = createDocument();
    const { node } = addNode(doc, nodeOptionsFromTemplate(server, doc));

    node.device.spec.general.description = 'mine';
    expect(server.device.spec.general.description).toBe('');
  });

  test('a device added without a template is a VirtualMachine', () => {
    const { node } = addNode(createDocument(), { kind: 'device' });

    expect(node.device.spec.type).toBe('VirtualMachine');
  });

  // What a device shows on the canvas in place of the word "Device".
  test('a device is labelled with its node type as stored, or External', () => {
    const device = (spec) => ({ kind: 'device', device: { spec } });
    const types = Object.fromEntries(
      BUILTIN_TEMPLATES.map((template) => [
        template.id,
        deviceTypeLabel(
          addNode(
            createDocument(),
            nodeOptionsFromTemplate(template, createDocument()),
          ).node,
        ),
      ]),
    );

    expect(types).toEqual({
      server: 'VirtualMachine',
      workstation: 'VirtualMachine',
      router: 'Router',
      firewall: 'Firewall',
      external: 'External',
    });
    expect(deviceTypeLabel(device({ type: 'SCEPTRE' }))).toBe('SCEPTRE');
    expect(deviceTypeLabel(device({ type: ' Router ' }))).toBe('Router');
    // An external device says so whatever its type, or without one.
    expect(deviceTypeLabel(device({ external: true }))).toBe('External');
    expect(deviceTypeLabel(device({ external: true, type: 'Router' }))).toBe(
      'External',
    );
    // Only true is external: a spec from an experiment holds null.
    expect(deviceTypeLabel(device({ external: null, type: 'Router' }))).toBe(
      'Router',
    );
    for (const spec of [{}, { type: '' }, { type: '  ' }, { type: 7 }]) {
      expect(deviceTypeLabel(device(spec)), JSON.stringify(spec)).toBe(
        'Device',
      );
    }
    expect(deviceTypeLabel({ kind: 'device' })).toBe('Device');
    expect(deviceTypeLabel(undefined)).toBe('Device');
  });

  test('a switch without a network creates one', () => {
    const doc = createDocument();
    const created = addNode(doc, { kind: 'switch', networkName: 'MGMT' });

    expect(created.network.name).toBe('MGMT');
    expect(created.node.switch.networkId).toBe(created.network.id);
    expect(networkOfSwitch(created.doc, created.node).name).toBe('MGMT');
  });

  test('notes and groups carry their own payload only', () => {
    let doc = createDocument();

    const note = addNode(doc, { kind: 'note', text: 'check me' });
    doc = note.doc;

    const group = addNode(doc, { kind: 'group', title: 'Rack 1' });

    expect(note.node.note).toEqual({ text: 'check me', color: '' });
    expect(note.node.device).toBeUndefined();
    expect(group.node.group).toMatchObject({
      title: 'Rack 1',
      collapsed: false,
    });
  });

  test('the node comment is the phenix spec description', () => {
    const { doc, alpha } = sampleDocument();
    const next = updateNode(doc, alpha.id, {
      device: { spec: { general: { description: 'jump host' } } },
    });

    expect(nodeComment(next.nodes.find((n) => n.id === alpha.id))).toBe(
      'jump host',
    );
    expect(nodeLabel(next.nodes.find((n) => n.id === alpha.id))).toBe('alpha');
  });

  test('updating a hostname does not mutate the prior device spec', () => {
    const { doc, alpha } = sampleDocument();
    const original = doc.nodes.find((node) => node.id === alpha.id);
    const originalSpec = JSON.parse(JSON.stringify(original.device.spec));

    const next = updateNode(doc, alpha.id, {
      device: { hostname: 'renamed' },
    });

    expect(original.device.spec).toEqual(originalSpec);
    expect(original.device.spec.general.hostname).toBe('alpha');
    expect(
      next.nodes.find((node) => node.id === alpha.id).device.spec.general
        .hostname,
    ).toBe('renamed');
  });

  test('multiple nodes move in one operation', () => {
    const { doc, alpha, bravo } = sampleDocument();
    const next = moveNodes(doc, [
      { id: alpha.id, position: { x: 10, y: 20 } },
      { id: bravo.id, position: { x: 30, y: 40 } },
    ]);

    expect(next.nodes.find((n) => n.id === alpha.id).position).toEqual({
      x: 10,
      y: 20,
    });
    expect(next.nodes.find((n) => n.id === bravo.id).position).toEqual({
      x: 30,
      y: 40,
    });
  });
});

describe('networks', () => {
  test('names are unique regardless of case', () => {
    let doc = createDocument();

    doc = addNetwork(doc, { name: 'EXP' }).doc;
    const again = addNetwork(doc, { name: 'exp' });

    expect(again.network.name).toBe('exp-2');
    expect(again.doc.networks).toHaveLength(2);
  });

  test('suffix checks are also case insensitive', () => {
    let doc = createDocument();

    doc = addNetwork(doc, { name: 'EXP' }).doc;
    doc = addNetwork(doc, { name: 'exp-2' }).doc;

    expect(addNetwork(doc, { name: 'Exp' }).network.name).toBe('Exp-3');
  });

  test('names are unique in case as the server folds it', () => {
    const doc = addNetwork(createDocument(), { name: 'ΣΑΣ' }).doc;

    expect(addNetwork(doc, { name: 'σασ' }).network.name).toBe('σασ-2');
  });

  test('a network added after one was removed takes a color no network uses', () => {
    let doc = createDocument();

    doc = addNetwork(doc, { name: 'A' }).doc;
    const middle = addNetwork(doc, { name: 'B' });
    doc = addNetwork(middle.doc, { name: 'C' }).doc;
    doc = removeNetworks(doc, [middle.network.id]);
    doc = addNetwork(doc, { name: 'D' }).doc;

    const colors = doc.networks.map((network) => network.color);
    expect(new Set(colors).size).toBe(3);
  });

  test('a pasted network keeps its color only if no network here uses it', () => {
    let source = createDocument();
    const net = addNetwork(source, { name: 'LAN' });
    source = addNode(net.doc, {
      kind: 'switch',
      networkId: net.network.id,
    }).doc;
    const switchId = source.nodes[0].id;
    const clip = copySelection(source, { nodes: [switchId], edges: [] });

    // The target already has a network in LAN's color.
    let target = addNetwork(createDocument(), { name: 'CORE' }).doc;
    expect(target.networks[0].color).toBe(net.network.color);

    target = pasteClipboard(target, clip).doc;
    const colors = target.networks.map((network) => network.color);
    expect(new Set(colors).size).toBe(target.networks.length);
  });

  test('renaming a network rewrites the interface vlan of connected devices', () => {
    const { doc, network, alpha } = sampleDocument();
    const renamed = updateNetwork(doc, network.id, { name: 'CORE' });
    const node = renamed.nodes.find((entry) => entry.id === alpha.id);

    expect(node.device.spec.network.interfaces[0].vlan).toBe('CORE');
    expect(renamed.networks[0].name).toBe('CORE');
  });

  // The switch is named after its network wherever a node is named.
  test('a switch is named after its network, renamed or not', () => {
    const { doc, network, sw } = sampleDocument();
    const second = addNode(doc, {
      kind: 'switch',
      networkId: network.id,
      label: 'something else',
    });
    const renamed = updateNetwork(second.doc, network.id, { name: 'MGMT' });

    expect(nodeLabel(findNode(second.doc, second.node.id))).toBe('EXP');
    expect(nodeLabel(findNode(renamed, sw.id))).toBe('MGMT');
    expect(nodeLabel(findNode(renamed, second.node.id))).toBe('MGMT');

    // Moved to another network, it takes that one's name.
    const lan = addNetwork(renamed, { name: 'LAN' });
    const moved = updateNode(lan.doc, sw.id, {
      switch: { networkId: lan.network.id },
      label: 'ignored',
    });
    expect(nodeLabel(findNode(moved, sw.id))).toBe('LAN');
  });

  test('an emptied alias is removed', () => {
    const { doc, network } = sampleDocument();

    expect(network.alias).toBe(100);

    for (const alias of [null, '']) {
      expect(
        updateNetwork(doc, network.id, { alias }).networks[0],
      ).not.toHaveProperty('alias');
    }
  });

  test('interface vlans resync from the document', () => {
    const { doc, alpha } = sampleDocument();
    const broken = {
      ...doc,
      nodes: doc.nodes.map((node) =>
        node.id === alpha.id
          ? {
              ...node,
              device: {
                ...node.device,
                spec: {
                  ...node.device.spec,
                  network: { interfaces: [{ name: 'eth0', vlan: 'WRONG' }] },
                },
              },
            }
          : node,
      ),
    };

    const fixed = syncInterfaceVLANs(broken);

    expect(
      fixed.nodes.find((n) => n.id === alpha.id).device.spec.network
        .interfaces[0].vlan,
    ).toBe('EXP');
  });

  test('deleting the last switch of a network that nothing else uses deletes the network', () => {
    const { doc, network, sw, alpha } = sampleDocument();
    const next = removeElements(doc, { nodes: [sw.id] });

    expect(next.networks).toEqual([]);
    // The interface lost its connection, so its VLAN names nothing.
    expect(specInterfaces(findNode(next, alpha.id))[0].vlan).toBe('');

    // Another switch of the network keeps it.
    const second = addNode(doc, { kind: 'switch', networkId: network.id });

    expect(
      removeElements(second.doc, { nodes: [sw.id] }).networks.map(
        (entry) => entry.id,
      ),
    ).toEqual([network.id]);

    // A deleted group takes its switch, and the network with it.
    const grouped = groupNodes(doc, [sw.id]);

    expect(
      removeElements(grouped.doc, { nodes: [grouped.group.id] }).networks,
    ).toEqual([]);
  });

  test('a network with no switch stays while something uses it, or when it had none before', () => {
    const { doc, network, sw, bravo } = sampleDocument();
    // An interface with no connection point whose VLAN names the network,
    // in another case, as an imported diagram can have.
    const named = {
      ...doc,
      nodes: doc.nodes.map((node) =>
        node.id === bravo.id
          ? {
              ...node,
              device: {
                ...node.device,
                spec: {
                  ...node.device.spec,
                  network: {
                    interfaces: [
                      ...specInterfaces(node),
                      { name: 'eth8' },
                      { name: 'eth9', vlan: 'exp' },
                    ],
                  },
                },
              },
            }
          : node,
      ),
    };

    const kept = removeElements(named, { nodes: [sw.id] });

    expect(kept.networks.map((entry) => entry.id)).toEqual([network.id]);
    expect(
      validateDocument(kept).filter(
        (entry) => entry.code === 'network.switch.missing',
      ),
    ).toEqual([
      expect.objectContaining({
        networkId: network.id,
        level: 'warning',
        message: expect.stringContaining('use Remove network'),
      }),
    ]);

    // A network that had no switch before the edit stays.
    const lone = addNetwork(doc, { name: 'OT' });
    const after = removeElements(lone.doc, { nodes: [bravo.id] });

    expect(after.networks.map((entry) => entry.id)).toEqual([
      network.id,
      lone.network.id,
    ]);
  });

  test('removing a network removes its switches and edges', () => {
    const { doc, network } = sampleDocument();
    const next = removeNetworks(doc, [network.id]);

    expect(next.networks).toHaveLength(0);
    expect(next.nodes.filter((node) => node.kind === 'switch')).toHaveLength(0);
    expect(next.edges).toHaveLength(0);
  });
});

describe('interfaces', () => {
  test('adding an interface adds a handle and a spec entry', () => {
    const { doc, alpha } = sampleDocument();
    const { doc: next, handle } = addInterface(doc, alpha.id, {});
    const node = next.nodes.find((entry) => entry.id === alpha.id);

    expect(handle.name).toBe('eth1');
    expect(handle.index).toBe(1);
    expect(deviceHandles(node)).toHaveLength(2);
    expect(specInterfaceFor(node, handle.id).name).toBe('eth1');
  });

  // A spec is free-form: one whose interfaces are no list has none.
  test('a device whose spec interfaces are no list is edited like one without interfaces', () => {
    const { doc, bravo } = sampleDocument();
    const odd = updateNode(doc, bravo.id, {
      device: {
        interfaces: [],
        spec: { ...bravo.device.spec, network: { interfaces: 'x' } },
      },
    });
    const renamed = updateNode(odd, bravo.id, {
      device: { hostname: 'charlie' },
    });
    const node = renamed.nodes.find((entry) => entry.id === bravo.id);

    expect(node.device.hostname).toBe('charlie');
    expect(deviceHandles(node)).toEqual([]);
    expect(node.device.spec.network.interfaces).toBe('x');

    // A new interface starts the list.
    const added = addInterface(odd, bravo.id);

    expect(added.handle.name).toBe('eth0');
    expect(specInterfaces(findNode(added.doc, bravo.id))).toEqual([
      expect.objectContaining({ name: 'eth0' }),
    ]);

    // Removing a connection point leaves the spec as it is.
    const pointed = withNode(odd, bravo.id, ({ device }) => ({
      device: { ...device, interfaces: bravo.device.interfaces },
    }));
    const removed = removeInterface(
      pointed,
      bravo.id,
      bravo.device.interfaces[0].id,
    );

    expect(deviceHandles(findNode(removed, bravo.id))).toEqual([]);
    expect(findNode(removed, bravo.id).device.spec).toEqual(
      findNode(odd, bravo.id).device.spec,
    );
  });

  // The server leaves an empty list out.
  test('a device stored without connection points gets those of its spec', () => {
    const { doc, bravo } = sampleDocument();
    const bare = withNode(doc, bravo.id, ({ device }) => ({
      device: { ...device, interfaces: undefined },
    }));

    expect(deviceHandles(findNode(bare, bravo.id))).toEqual([]);

    const next = updateNode(bare, bravo.id, {
      device: { hostname: 'charlie' },
    });

    expect(
      deviceHandles(findNode(next, bravo.id)).map((handle) => handle.name),
    ).toEqual(['eth0']);
  });

  test('an interface given without a name takes the next one', () => {
    const { node } = addNode(createDocument(), {
      interfaces: [{}, { name: ' ' }, { name: 'mgmt0' }],
    });

    expect(deviceHandles(node).map((handle) => handle.name)).toEqual([
      'eth0',
      'eth1',
      'mgmt0',
    ]);
  });

  // An import keeps an entry of the list that is no object as it found it.
  test('entries of the spec interfaces that are no objects are passed over', () => {
    const { doc, alpha } = sampleDocument();
    const [handle] = alpha.device.interfaces;
    const entry = alpha.device.spec.network.interfaces[0];
    const odd = {
      ...doc,
      nodes: doc.nodes.map((node) =>
        node.id === alpha.id
          ? {
              ...node,
              device: {
                ...node.device,
                spec: {
                  ...node.device.spec,
                  network: { interfaces: [null, 'x', entry] },
                },
              },
            }
          : node,
      ),
    };
    const node = (document) =>
      document.nodes.find((candidate) => candidate.id === alpha.id);

    expect(specInterfaceFor(node(odd), handle.id)).toEqual(entry);

    const removed = removeInterface(odd, alpha.id, handle.id);

    expect(node(removed).device.spec.network.interfaces).toEqual([null, 'x']);
    expect(deviceHandles(node(removed))).toEqual([]);
  });

  test('a new interface is one past the highest ethN, or eth0', () => {
    const device = (names, spec = names) => ({
      kind: 'device',
      device: {
        interfaces: names.map((name, index) => ({ id: name, name, index })),
        spec: { network: { interfaces: spec.map((name) => ({ name })) } },
      },
    });

    expect(nextInterfaceName(device([]))).toBe('eth0');
    expect(nextInterfaceName(device(['eth1', 'eth2']))).toBe('eth3');
    expect(nextInterfaceName(device(['eth2', 'eth0']))).toBe('eth3');
    expect(nextInterfaceName(device(['mgmt0', 'eth10']))).toBe('eth11');
    expect(nextInterfaceName(device(['mgmt0', 'ethernet1']))).toBe('eth0');
    // A spec entry counts without a handle of its own.
    expect(nextInterfaceName(device(['eth0'], ['eth0', 'eth4']))).toBe('eth5');
    // An entry without a name counts for nothing.
    expect(nextInterfaceName(device(['eth0'], ['eth0', undefined]))).toBe(
      'eth1',
    );
  });

  test('drawn connections and Add connection point add static Ethernet interfaces', () => {
    const { doc, alpha, sw } = sampleDocument();
    const drawn = (connection) =>
      connect(doc, {
        sourceNodeId: alpha.id,
        targetNodeId: sw.id,
        ...connection,
      });
    const specOf = (next, id) =>
      specInterfaces(next.nodes.find((node) => node.id === id));

    // eth0 is taken. The drawn connection and the button both add eth1.
    for (const next of [drawn({}).doc, addInterface(doc, alpha.id).doc]) {
      expect(specOf(next, alpha.id)).toEqual([
        expect.objectContaining({ name: 'eth0', vlan: 'EXP' }),
        expect.objectContaining({
          name: 'eth1',
          type: 'ethernet',
          proto: 'static',
        }),
      ]);
    }

    // With eth1 and eth2 on the device, the next is eth3, not eth0.
    let next = updateNode(doc, alpha.id, {
      device: {
        spec: {
          general: { hostname: 'alpha' },
          network: {
            interfaces: [
              { name: 'eth1', type: 'ethernet', proto: 'dhcp' },
              { name: 'eth2', type: 'ethernet', proto: 'static' },
            ],
          },
        },
      },
    });
    next = connect(next, { sourceNodeId: alpha.id, targetNodeId: sw.id }).doc;
    expect(specOf(next, alpha.id)).toEqual([
      expect.objectContaining({ name: 'eth1', proto: 'dhcp' }),
      expect.objectContaining({ name: 'eth2', proto: 'static' }),
      expect.objectContaining({ name: 'eth3', proto: 'static', vlan: 'EXP' }),
    ]);
  });

  test('a pasted device keeps its spec interfaces, once each, on no network', () => {
    const { doc, alpha, sw, edge } = sampleDocument();
    const pasted = pasteClipboard(
      doc,
      copySelection(doc, { nodes: [alpha.id] }),
    );
    const copy = pasted.doc.nodes.find((node) => node.id === pasted.nodeIds[0]);

    expect(deviceHandles(copy).map((handle) => handle.name)).toEqual(['eth0']);
    expect(specInterfaces(copy)).toEqual([
      expect.objectContaining({ name: 'eth0', vlan: '' }),
    ]);

    // Pasted with its switch, it keeps its connection's label and color.
    const styled = updateEdge(doc, edge.id, {
      label: 'uplink',
      color: '#c0392b',
    });
    const both = pasteClipboard(
      styled,
      copySelection(styled, { nodes: [alpha.id, sw.id] }),
    );

    expect(both.doc.edges.slice(styled.edges.length)).toEqual([
      expect.objectContaining({ label: 'uplink', color: '#c0392b' }),
    ]);
    // The copied connection uses the copy's interface: none is added for it.
    const connected = both.doc.nodes.find(
      (node) => both.nodeIds.includes(node.id) && node.kind === 'device',
    );
    expect(deviceHandles(connected).map((handle) => handle.name)).toEqual([
      'eth0',
    ]);
    expect(specInterfaces(connected).map((iface) => iface.name)).toEqual([
      'eth0',
    ]);
  });

  // A copy is named after its own hostname, and pasting again
  // cascades instead of stacking copies on each other.
  test('each paste is named after its own hostname and lands clear of the last', () => {
    const { doc, alpha } = sampleDocument();
    const clipboard = copySelection(doc, { nodes: [alpha.id] });
    const first = pasteClipboard(doc, clipboard);
    const second = pasteClipboard(first.doc, clipboard);
    const copyOf = (result) => findNode(result.doc, result.nodeIds[0]);

    expect(nodeLabel(copyOf(first))).toBe('alpha-2');
    expect(nodeLabel(copyOf(second))).toBe('alpha-3');
    expect(copyOf(first).position).toEqual({ x: 40, y: 40 });
    expect(copyOf(second).position).toEqual({ x: 80, y: 80 });

    // A label of its own is kept.
    const labelled = updateNode(doc, alpha.id, { label: 'Uplink box' });
    const pasted = pasteClipboard(
      labelled,
      copySelection(labelled, { nodes: [alpha.id] }),
    );
    expect(nodeLabel(copyOf(pasted))).toBe('Uplink box');
  });

  test('the hundredth copy goes a hundred steps, however many are there', () => {
    let { doc } = addNode(createDocument(), {
      kind: 'note',
      text: 'Check',
      color: '#ffd',
      position: { x: 0, y: 0 },
    });
    const clipboard = copySelection(doc, { nodes: [doc.nodes[0].id] });

    for (let copy = 1; copy <= 101; copy += 1) {
      doc = pasteClipboard(doc, clipboard).doc;
    }

    expect(doc.nodes.at(-3).position).toEqual({ x: 99 * 40, y: 99 * 40 });
    expect(doc.nodes.at(-2).position).toEqual({ x: 4000, y: 4000 });
    expect(doc.nodes.at(-1).position).toEqual({ x: 4000, y: 4000 });
    expect(doc.nodes.at(-1).note).toEqual({ text: 'Check', color: '#ffd' });
  });

  test('a paste into another diagram joins its network of the same name', () => {
    const { doc, alpha, sw } = sampleDocument();
    const clipboard = copySelection(doc, { nodes: [alpha.id, sw.id] });
    const other = addNetwork(createDocument(), {
      name: 'exp',
      color: '#123456',
    });
    const pasted = pasteClipboard(other.doc, clipboard).doc;

    expect(pasted.networks).toEqual(other.doc.networks);
    expect(pasted.edges.map((edge) => edge.networkId)).toEqual([
      other.network.id,
    ]);
    // The device is on the network by the name it has here.
    expect(
      pasted.nodes.find((node) => node.kind === 'device').device.spec.network
        .interfaces[0].vlan,
    ).toBe('exp');
  });

  test('a copy keeps an interface that names no VLAN as it is', () => {
    const { doc, bravo } = sampleDocument();
    const { spec } = findNode(doc, bravo.id).device;

    delete spec.network.interfaces[0].vlan;

    // Not mistaken for the network of this name.
    const named = addNetwork(doc, { name: 'undefined' }).doc;
    const { doc: pasted, nodeIds } = pasteClipboard(
      named,
      copySelection(named, { nodes: [bravo.id] }),
    );

    expect(findNode(pasted, nodeIds[0]).device.spec.network).toEqual(
      spec.network,
    );
  });

  test('removing an interface removes its edge and reindexes handles', () => {
    const { doc, alpha } = sampleDocument();
    const handle = doc.nodes.find((n) => n.id === alpha.id).device
      .interfaces[0];
    const next = removeInterface(doc, alpha.id, handle.id);
    const node = next.nodes.find((entry) => entry.id === alpha.id);

    expect(node.device.interfaces).toHaveLength(0);
    expect(next.edges).toHaveLength(0);
  });

  test('spec interfaces added by the inspector become handles', () => {
    const { doc, bravo } = sampleDocument();
    const next = updateNode(doc, bravo.id, {
      device: {
        spec: {
          general: { hostname: 'bravo' },
          network: {
            interfaces: [
              { name: 'eth0', type: 'ethernet', proto: 'dhcp' },
              { name: 'mgmt0', type: 'ethernet', proto: 'static' },
            ],
          },
        },
      },
    });

    const node = next.nodes.find((entry) => entry.id === bravo.id);

    expect(deviceHandles(node).map((handle) => handle.name)).toEqual([
      'eth0',
      'mgmt0',
    ]);
  });
});

describe('connections', () => {
  test('an edge joins one device handle to a switch on the same network', () => {
    const { doc, edge, alpha, sw, network } = sampleDocument();

    expect(edge.sourceNodeId).toBe(alpha.id);
    expect(edge.targetNodeId).toBe(sw.id);
    expect(edge.networkId).toBe(network.id);
    expect(edge.sourceHandleId).toBeTruthy();
    expect(edge).not.toHaveProperty('vlan');
    expect(edgeEndpoints(doc, edge).device.id).toBe(alpha.id);

    // A color of its own, drawn in place of its network's, which '' removes.
    const colored = updateEdge(doc, edge.id, { color: '#c0392b' });

    expect(findEdge(colored, edge.id)).toEqual({ ...edge, color: '#c0392b' });
    expect(findEdge(doc, edge.id)).toEqual(edge);
    expect(
      findEdge(updateEdge(colored, edge.id, { color: '' }), edge.id),
    ).toEqual(edge);
  });

  test('connecting without a handle creates one', () => {
    const { doc, bravo, sw } = sampleDocument();
    const result = connect(doc, {
      sourceNodeId: bravo.id,
      targetNodeId: sw.id,
    });

    expect(result.edge.sourceHandleId).toBeTruthy();
    expect(result.error).toBeFalsy();
  });

  test('device to device is refused', () => {
    const { doc, alpha, bravo } = sampleDocument();

    expect(
      validateConnection(doc, {
        sourceNodeId: alpha.id,
        targetNodeId: bravo.id,
      }).valid,
    ).toBe(false);
  });

  test('a handle can only be used once', () => {
    const { doc, alpha, sw, edge } = sampleDocument();
    const result = validateConnection(doc, {
      sourceNodeId: alpha.id,
      sourceHandleId: edge.sourceHandleId,
      targetNodeId: sw.id,
    });

    expect(result.valid).toBe(false);
    expect(result.reason).toMatch(/already/i);
  });
});

// An interface's VLAN is its connection: typing one in the Inspector chooses
// it, and an unconnected interface keeps the VLAN it has.
describe('interface VLANs', () => {
  const nodeIn = (doc, id) => doc.nodes.find((node) => node.id === id);
  const vlans = (doc, id) =>
    Object.fromEntries(
      specInterfaces(nodeIn(doc, id)).map((iface) => [iface.name, iface.vlan]),
    );
  const edgesOf = (doc, id) =>
    doc.edges.filter(
      (edge) => edge.sourceNodeId === id || edge.targetNodeId === id,
    );

  // Applies a device's spec as the Inspector does, with these VLANs, and
  // interfaces added as { name: vlan }.
  function applyVLANs(doc, id, typed, added = {}, options = {}) {
    const spec = JSON.parse(JSON.stringify(nodeIn(doc, id).device.spec));

    spec.network.interfaces = [
      ...spec.network.interfaces.map((iface) =>
        iface.name in typed ? { ...iface, vlan: typed[iface.name] } : iface,
      ),
      ...Object.entries(added).map(([name, vlan]) => ({
        name,
        type: 'ethernet',
        proto: 'dhcp',
        vlan,
      })),
    ];

    return updateNode(doc, id, { device: { spec } }, options);
  }

  // The sample with a second network, LAN, and a second switch of EXP,
  // after its first.
  function twoNetworks() {
    const sample = sampleDocument();
    const lan = addNetwork(sample.doc, { name: 'LAN' });
    const lanSwitch = addNode(lan.doc, {
      kind: 'switch',
      networkId: lan.network.id,
    });
    const second = addNode(lanSwitch.doc, {
      kind: 'switch',
      networkId: sample.network.id,
    });

    return {
      ...sample,
      doc: second.doc,
      lan: lan.network,
      lanSwitch: lanSwitch.node,
    };
  }

  test('a typed VLAN naming a network connects the interface to its first switch', () => {
    const { doc, bravo, sw, network } = twoNetworks();
    const next = applyVLANs(doc, bravo.id, { eth0: 'exp' });
    const [edge] = edgesOf(next, bravo.id);

    expect(edge).toMatchObject({
      sourceNodeId: bravo.id,
      sourceHandleId: deviceHandles(nodeIn(next, bravo.id))[0].id,
      targetNodeId: sw.id,
      networkId: network.id,
    });
    // Written as the network is named, regardless of the case typed.
    expect(vlans(next, bravo.id)).toEqual({ eth0: 'EXP' });
    expect(connectionChanges(doc, next, bravo.id)).toEqual([
      'connected eth0 to network EXP',
    ]);

    // A network of that very name wins over one differing only by case:
    // minimega keeps such VLANs apart.
    const lower = addNode(
      { ...doc, networks: [...doc.networks, { id: 'net-lower', name: 'exp' }] },
      { kind: 'switch', networkId: 'net-lower' },
    );
    const exact = applyVLANs(lower.doc, bravo.id, { eth0: 'exp' });

    expect(edgesOf(exact, bravo.id)).toEqual([
      expect.objectContaining({
        targetNodeId: lower.node.id,
        networkId: 'net-lower',
      }),
    ]);
    expect(vlans(exact, bravo.id)).toEqual({ eth0: 'exp' });
  });

  test('a typed VLAN naming another network moves the connection', () => {
    let { doc, alpha, edge, lan, lanSwitch } = twoNetworks();
    doc = updateEdge(doc, edge.id, { label: 'uplink', color: '#c0392b' });
    const next = applyVLANs(doc, alpha.id, { eth0: 'LAN' });

    expect(edgesOf(next, alpha.id)).toEqual([
      {
        ...findEdge(doc, edge.id),
        targetNodeId: lanSwitch.id,
        networkId: lan.id,
      },
    ]);
    expect(vlans(next, alpha.id)).toEqual({ eth0: 'LAN' });
    expect(connectionChanges(doc, next, alpha.id)).toEqual([
      'moved eth0 from network EXP to network LAN',
    ]);
  });

  test('a connection drawn from the switch keeps its device at that end when it moves', () => {
    const { doc, bravo, sw, lan, lanSwitch } = twoNetworks();
    const drawn = connect(doc, {
      sourceNodeId: sw.id,
      targetNodeId: bravo.id,
      targetHandleId: bravo.device.interfaces[0].id,
    });
    const next = applyVLANs(drawn.doc, bravo.id, { eth0: 'LAN' });

    expect(edgesOf(next, bravo.id)).toEqual([
      { ...drawn.edge, sourceNodeId: lanSwitch.id, networkId: lan.id },
    ]);
  });

  test('a VLAN naming no network, or none, disconnects and is kept', () => {
    const { doc, alpha, bravo } = sampleDocument();
    const ghost = applyVLANs(doc, alpha.id, { eth0: 'GHOST' });

    expect(edgesOf(ghost, alpha.id)).toEqual([]);
    expect(vlans(ghost, alpha.id)).toEqual({ eth0: 'GHOST' });
    expect(connectionChanges(doc, ghost, alpha.id)).toEqual([
      'disconnected eth0 from network EXP',
    ]);

    // Nothing else sets it back: not a resync, an edit of the device that
    // leaves its VLAN, or one of another device.
    let later = syncInterfaceVLANs(ghost);
    later = updateNode(later, alpha.id, { device: { hostname: 'alpha-2' } });
    later = applyVLANs(later, alpha.id, {});
    later = applyVLANs(later, bravo.id, { eth0: 'EXP' });
    expect(vlans(later, alpha.id)).toEqual({ eth0: 'GHOST' });
    expect(edgesOf(later, alpha.id)).toEqual([]);

    const emptied = applyVLANs(doc, alpha.id, { eth0: '' });
    expect(edgesOf(emptied, alpha.id)).toEqual([]);
    expect(vlans(emptied, alpha.id)).toEqual({ eth0: '' });
    expect(connectionChanges(doc, emptied, alpha.id)).toEqual([
      'disconnected eth0 from network EXP',
    ]);

    // An emptied field has no value in the form. A blank one, spaces. Each
    // is stored as a disconnect on the canvas leaves it.
    for (const vlan of [undefined, '  ']) {
      const cleared = applyVLANs(doc, alpha.id, { eth0: vlan });

      expect(edgesOf(cleared, alpha.id)).toEqual([]);
      expect(vlans(cleared, alpha.id)).toEqual({ eth0: '' });
    }
  });

  // Publishing puts the interface on that network, so the canvas shows it
  // there, as a connection drawn between two devices adds its switch.
  test('a typed VLAN naming a network with no switch adds one beside the device', () => {
    let { doc, alpha, bravo } = sampleDocument();
    const lan = addNetwork(doc, { name: 'LAN' });
    const group = groupNodes(lan.doc, [bravo.id], { title: 'Rack' });
    doc = group.doc;

    const next = applyVLANs(doc, bravo.id, { eth0: 'lan' }, { eth1: 'LAN' });
    const added = next.nodes.filter(
      (node) => !doc.nodes.some((entry) => entry.id === node.id),
    );
    const device = nodeIn(next, bravo.id);

    // One switch for both interfaces, in the device's group, clear of it.
    expect(added).toEqual([
      expect.objectContaining({
        kind: 'switch',
        label: 'LAN',
        parentId: device.parentId,
        switch: { networkId: lan.network.id },
      }),
    ]);
    expect(device.parentId).toBeTruthy();

    const [hub] = added;
    const overlaps = (a, b) =>
      a.position.x < b.position.x + sizeOf(b).width &&
      b.position.x < a.position.x + sizeOf(a).width &&
      a.position.y < b.position.y + sizeOf(b).height &&
      b.position.y < a.position.y + sizeOf(a).height;

    expect(
      next.nodes.filter(
        (node) => node.kind !== 'group' && node !== hub && overlaps(node, hub),
      ),
    ).toEqual([]);
    expect(Math.abs(hub.position.y - device.position.y)).toBeLessThan(200);

    expect(
      edgesOf(next, bravo.id).map((edge) => [
        edge.targetNodeId,
        edge.networkId,
      ]),
    ).toEqual([
      [hub.id, lan.network.id],
      [hub.id, lan.network.id],
    ]);
    expect(vlans(next, bravo.id)).toEqual({ eth0: 'LAN', eth1: 'LAN' });
    expect(connectionChanges(doc, next, bravo.id)).toEqual([
      'added a switch for network LAN',
      'connected eth0 to network LAN',
      'connected eth1 to network LAN',
    ]);

    // The edit of another device leaves it be.
    expect(applyVLANs(next, alpha.id, {}).nodes).toEqual(next.nodes);
  });

  test("the switch a typed VLAN adds is on the grid only while the user's Snap to grid setting is on", () => {
    const sample = sampleDocument();
    const moved = moveNodes(sample.doc, [
      { id: sample.bravo.id, position: { x: 1001, y: 2003 } },
    ]);
    const doc = addNetwork(moved, { name: 'LAN' }).doc;
    const hubOf = (next) =>
      next.nodes.find(
        (node) =>
          node.kind === 'switch' &&
          !doc.nodes.some((entry) => entry.id === node.id),
      );

    // Off unless the setting is on.
    expect(
      hubOf(applyVLANs(doc, sample.bravo.id, { eth0: 'LAN' })).position,
    ).toEqual({ x: 991, y: 2139 });
    expect(
      hubOf(
        applyVLANs(doc, sample.bravo.id, { eth0: 'LAN' }, {}, { snap: true }),
      ).position,
    ).toEqual({ x: 992, y: 2144 });
  });

  test('only a VLAN the edit changes sets the connection', () => {
    const { doc, alpha, bravo, edge } = sampleDocument();
    // An unconnected interface that already names EXP, as an upload can.
    const unconnected = {
      ...doc,
      nodes: doc.nodes.map((node) =>
        node.id === bravo.id
          ? {
              ...node,
              device: {
                ...node.device,
                spec: {
                  ...node.device.spec,
                  network: { interfaces: [{ name: 'eth0', vlan: 'EXP' }] },
                },
              },
            }
          : node,
      ),
    };

    const described = applyVLANs(unconnected, bravo.id, {});
    expect(edgesOf(described, bravo.id)).toEqual([]);
    expect(applyVLANs(described, alpha.id, {}).edges).toEqual([edge]);

    const typed = applyVLANs(described, bravo.id, { eth0: 'exp' });
    expect(edgesOf(typed, bravo.id)).toHaveLength(1);
  });

  test('an interface added with a VLAN gets a handle and its connection', () => {
    const { doc, bravo, sw } = sampleDocument();
    const next = applyVLANs(doc, bravo.id, {}, { eth1: 'EXP' });
    const handle = deviceHandles(nodeIn(next, bravo.id)).find(
      (entry) => entry.name === 'eth1',
    );

    expect(edgesOf(next, bravo.id)).toEqual([
      expect.objectContaining({
        sourceHandleId: handle.id,
        targetNodeId: sw.id,
      }),
    ]);
  });

  test('removing a connection or its network empties the VLAN it set', () => {
    const { doc, alpha, bravo, edge, network } = sampleDocument();
    const ghost = applyVLANs(doc, bravo.id, { eth0: 'GHOST' });

    for (const next of [
      removeElements(ghost, { edges: [edge.id] }),
      removeNetworks(ghost, [network.id]),
    ]) {
      expect(vlans(next, alpha.id)).toEqual({ eth0: '' });
      expect(vlans(next, bravo.id)).toEqual({ eth0: 'GHOST' });
    }
  });

  test('a device pasted without its connection keeps a VLAN naming no network', () => {
    const { doc, bravo } = sampleDocument();
    const ghost = applyVLANs(doc, bravo.id, { eth0: 'GHOST' }, { eth1: 'EXP' });
    const pasted = pasteClipboard(
      ghost,
      copySelection(ghost, { nodes: [bravo.id] }),
    );
    const [copy] = pasted.nodeIds;

    expect(edgesOf(pasted.doc, copy)).toEqual([]);
    expect(vlans(pasted.doc, copy)).toEqual({ eth0: 'GHOST', eth1: '' });
  });
});

describe('drag-to-connect between any nodes', () => {
  const vlanOf = (doc, node, handleId) =>
    doc.nodes
      .find((entry) => entry.id === node.id)
      .device.spec.network.interfaces.find(
        (iface) =>
          iface.name ===
          deviceHandles(doc.nodes.find((entry) => entry.id === node.id)).find(
            (handle) => handle.id === handleId,
          ).name,
      ).vlan;

  test('switch to a device with no interfaces adds one on the network', () => {
    let { doc, sw, network } = sampleDocument();
    const added = addNode(doc, { kind: 'device', hostname: 'charlie' });
    doc = added.doc;

    const result = connectNodes(doc, {
      sourceNodeId: sw.id,
      targetNodeId: added.node.id,
    });

    expect(result.error).toBeFalsy();
    expect(result.edges).toHaveLength(1);
    const [edge] = result.edges;
    const charlie = result.doc.nodes.find((node) => node.id === added.node.id);
    expect(deviceHandles(charlie).map((handle) => handle.name)).toEqual([
      'eth0',
    ]);
    expect(edge.networkId).toBe(network.id);
    expect(edge.targetHandleId).toBe(deviceHandles(charlie)[0].id);
    expect(vlanOf(result.doc, charlie, edge.targetHandleId)).toBe('EXP');
  });

  test('device to switch adds the next free interface', () => {
    const { doc, alpha, sw, network } = sampleDocument();
    const result = connectNodes(doc, {
      sourceNodeId: alpha.id,
      targetNodeId: sw.id,
    });

    expect(result.error).toBeFalsy();
    const updated = result.doc.nodes.find((node) => node.id === alpha.id);
    expect(deviceHandles(updated).map((handle) => handle.name)).toEqual([
      'eth0',
      'eth1',
    ]);
    expect(result.edges[0].sourceHandleId).toBe(deviceHandles(updated)[1].id);
    expect(result.edges[0].networkId).toBe(network.id);
    // The network has no subnet, so the user types the address.
    expect(result.assigned).toEqual([]);
    expect(result.unaddressed).toEqual([{ nodeId: alpha.id, name: 'eth1' }]);

    const addressed = connectNodes(
      updateNetwork(doc, network.id, { subnet: '10.0.0.0/24' }),
      { sourceNodeId: alpha.id, targetNodeId: sw.id },
    );

    expect(addressed.assigned).toEqual([
      expect.objectContaining({
        name: 'eth1',
        address: expect.stringMatching(/^10\.0\.0\.\d+$/),
      }),
    ]);
    expect(addressed.unaddressed).toEqual([]);
  });

  test('two devices get a network of their own through a new switch', () => {
    let doc = createDocument();
    const a = addNode(doc, {
      kind: 'device',
      hostname: 'a',
      position: { x: 0, y: 0 },
    });
    doc = a.doc;
    const b = addNode(doc, {
      kind: 'device',
      hostname: 'b',
      position: { x: 400, y: 200 },
    });
    doc = b.doc;

    const result = connectNodes(doc, {
      sourceNodeId: a.node.id,
      targetNodeId: b.node.id,
    });

    expect(result.error).toBeFalsy();
    expect(result.node.kind).toBe('switch');
    expect(result.doc.networks).toHaveLength(1);
    expect(result.edges).toHaveLength(2);
    for (const edge of result.edges) {
      expect(edge.networkId).toBe(result.doc.networks[0].id);
      expect([edge.sourceNodeId, edge.targetNodeId]).toContain(result.node.id);
    }

    // Halfway between the two devices.
    const center = (node) => ({
      x: node.position.x + 80,
      y: node.position.y + 48,
    });
    const middle = {
      x: (center(a.node).x + center(b.node).x) / 2,
      y: (center(a.node).y + center(b.node).y) / 2,
    };
    // Exactly there, without Snap to grid.
    expect(result.node.position).toEqual({
      x: middle.x - 90,
      y: middle.y - 36,
    });
    // With it, on the grid, within one grid step of the exact middle.
    const snapped = connectNodes(
      doc,
      { sourceNodeId: a.node.id, targetNodeId: b.node.id },
      { snap: true },
    ).node.position;
    expect(snapped).toEqual({ x: 192, y: 112 });
    expect(Math.abs(snapped.x + 90 - middle.x)).toBeLessThanOrEqual(
      DEFAULT_GRID_SIZE,
    );
    expect(Math.abs(snapped.y + 36 - middle.y)).toBeLessThanOrEqual(
      DEFAULT_GRID_SIZE,
    );

    for (const device of [a.node, b.node]) {
      const updated = result.doc.nodes.find((node) => node.id === device.id);
      const [handle] = deviceHandles(updated);
      expect(handle.name).toBe('eth0');
      expect(vlanOf(result.doc, updated, handle.id)).toBe(
        result.doc.networks[0].name,
      );
    }
  });

  test('two devices keep the interfaces they were dragged between', () => {
    const { doc, alpha, bravo } = sampleDocument();
    const free = addInterface(doc, bravo.id, {});
    const alphaFree = addInterface(free.doc, alpha.id, {});

    const result = connectNodes(alphaFree.doc, {
      sourceNodeId: alpha.id,
      sourceHandleId: alphaFree.handle.id,
      targetNodeId: bravo.id,
      targetHandleId: free.handle.id,
    });

    expect(result.error).toBeFalsy();
    const handles = result.edges.flatMap((edge) => [
      edge.sourceHandleId,
      edge.targetHandleId,
    ]);
    expect(handles).toContain(alphaFree.handle.id);
    expect(handles).toContain(free.handle.id);
  });

  test('an interface already in use is refused', () => {
    const { doc, alpha, bravo, edge } = sampleDocument();
    const result = connectNodes(doc, {
      sourceNodeId: alpha.id,
      sourceHandleId: edge.sourceHandleId,
      targetNodeId: bravo.id,
    });

    expect(result.error).toMatch(/already connected/);
    expect(result.doc).toBe(doc);
  });

  test('the new switch never lands on top of other nodes', () => {
    // Palette spacing: 160px-wide devices 220px apart leave only a 60px gap.
    let doc = createDocument();
    const a = addNode(doc, {
      kind: 'device',
      hostname: 'a',
      position: { x: 80, y: 80 },
    });
    doc = a.doc;
    const b = addNode(doc, {
      kind: 'device',
      hostname: 'b',
      position: { x: 300, y: 80 },
    });
    doc = b.doc;

    const result = connectNodes(doc, {
      sourceNodeId: a.node.id,
      targetNodeId: b.node.id,
    });
    const box = (node) => ({
      left: node.position.x,
      top: node.position.y,
      right: node.position.x + (node.kind === 'switch' ? 180 : 160),
      bottom: node.position.y + (node.kind === 'switch' ? 72 : 96),
    });
    const overlaps = (p, q) =>
      p.left < q.right &&
      p.right > q.left &&
      p.top < q.bottom &&
      p.bottom > q.top;

    const sw = box(result.node);
    for (const device of [a.node, b.node]) {
      expect(overlaps(sw, box(device))).toBe(false);
    }
    // Still between the two devices horizontally, just below them.
    expect(sw.left + 90).toBeGreaterThan(160);
    expect(sw.left + 90).toBeLessThan(380);
    expect(sw.top).toBeGreaterThanOrEqual(176);

    // With no free place around them, it goes below the two devices.
    const covered = addNode(doc, {
      kind: 'shape',
      position: { x: -5000, y: -5000 },
      size: { width: 20000, height: 20000 },
    });

    expect(
      connectNodes(covered.doc, {
        sourceNodeId: a.node.id,
        targetNodeId: b.node.id,
      }).node.position,
    ).toEqual({ x: 180, y: 216 });
  });

  test('two devices in a group keep their new switch in that group', () => {
    const { doc, alpha, bravo, edge } = sampleDocument();
    const grouped = groupNodes(
      removeElements(doc, { nodes: [], edges: [edge.id] }),
      [alpha.id, bravo.id],
    );
    const group = grouped.doc.nodes.find((node) => node.kind === 'group');

    const result = connectNodes(grouped.doc, {
      sourceNodeId: alpha.id,
      targetNodeId: bravo.id,
    });

    expect(result.error).toBeFalsy();
    expect(result.node.parentId).toBe(group.id);
  });

  test('canConnect reports why a pair cannot be joined', () => {
    let { doc, alpha, bravo, sw, edge } = sampleDocument();
    const note = addNode(doc, { kind: 'note' });
    doc = note.doc;

    expect(
      canConnect(doc, { sourceNodeId: sw.id, targetNodeId: bravo.id }),
    ).toEqual({
      valid: true,
    });
    expect(
      canConnect(doc, {
        sourceNodeId: sw.id,
        targetNodeId: alpha.id,
        targetHandleId: edge.sourceHandleId,
      }).reason,
    ).toMatch(/already connected/);
    expect(
      canConnect(doc, {
        sourceNodeId: sw.id,
        targetNodeId: alpha.id,
        targetHandleId: 'nope',
      }).reason,
    ).toMatch(/Unknown interface/);
    expect(
      connect(doc, {
        sourceNodeId: sw.id,
        targetNodeId: alpha.id,
        targetHandleId: 'nope',
      }),
    ).toEqual({
      doc,
      edge: null,
      error: 'Unknown interface on device alpha.',
    });
    expect(
      canConnect(doc, { sourceNodeId: alpha.id, targetNodeId: 'gone' }).reason,
    ).toBe('Choose two nodes to connect.');
    expect(
      canConnect(doc, { sourceNodeId: alpha.id, targetNodeId: note.node.id })
        .valid,
    ).toBe(false);
    expect(
      canConnect(doc, { sourceNodeId: alpha.id, targetNodeId: alpha.id }).valid,
    ).toBe(false);
  });

  test('switches, notes, groups and self-connections are refused', () => {
    let { doc, alpha, sw } = sampleDocument();
    const other = addNode(doc, { kind: 'switch' });
    doc = other.doc;
    const note = addNode(doc, { kind: 'note' });
    doc = note.doc;
    const group = addNode(doc, { kind: 'group' });
    doc = group.doc;

    const refuse = (sourceNodeId, targetNodeId, pattern) => {
      const result = connectNodes(doc, { sourceNodeId, targetNodeId });
      expect(result.error).toMatch(pattern);
      expect(result.doc).toBe(doc);
      expect(result.edges).toEqual([]);
    };

    refuse(sw.id, other.node.id, /You cannot connect two switches/);
    refuse(alpha.id, note.node.id, /Notes and groups/);
    refuse(group.node.id, sw.id, /Notes and groups/);
    refuse(alpha.id, alpha.id, /itself/);
  });
});

describe('moving nodes', () => {
  test('moving a group carries its members and keeps their connections', () => {
    const { doc, alpha, bravo, edge } = sampleDocument();
    const grouped = groupNodes(doc, [alpha.id, bravo.id]);
    const group = grouped.doc.nodes.find((node) => node.kind === 'group');
    const at = (next, id) => next.nodes.find((node) => node.id === id).position;

    const moved = moveNodes(grouped.doc, [
      {
        id: group.id,
        position: { x: group.position.x + 300, y: group.position.y + 40 },
      },
    ]);

    for (const id of [alpha.id, bravo.id]) {
      expect(at(moved, id)).toEqual({
        x: at(grouped.doc, id).x + 300,
        y: at(grouped.doc, id).y + 40,
      });
    }
    expect(moved.edges).toEqual(grouped.doc.edges);
    expect(moved.edges[0].id).toBe(edge.id);
  });

  test('a group moved to where it is leaves its members as they are', () => {
    const { doc, alpha } = sampleDocument();
    const { doc: grouped, group } = groupNodes(doc, [alpha.id]);
    const next = moveNodes(grouped, [
      { id: group.id, position: { ...group.position } },
    ]);

    expect(findNode(next, alpha.id)).toBe(findNode(grouped, alpha.id));
  });

  test('a member moved together with its group keeps its own position', () => {
    const { doc, alpha, bravo } = sampleDocument();
    const grouped = groupNodes(doc, [alpha.id, bravo.id]);
    const group = grouped.doc.nodes.find((node) => node.kind === 'group');
    const alphaAt = grouped.doc.nodes.find(
      (node) => node.id === alpha.id,
    ).position;

    const moved = moveNodes(grouped.doc, [
      {
        id: group.id,
        position: { x: group.position.x + 10, y: group.position.y },
      },
      { id: alpha.id, position: { x: alphaAt.x + 10, y: alphaAt.y } },
    ]);

    expect(moved.nodes.find((node) => node.id === alpha.id).position).toEqual({
      x: alphaAt.x + 10,
      y: alphaAt.y,
    });
  });

  test('nested groups move with their parent', () => {
    const { doc, alpha } = sampleDocument();
    const inner = groupNodes(doc, [alpha.id]);
    const innerGroup = inner.doc.nodes.find((node) => node.kind === 'group');
    const outer = groupNodes(inner.doc, [innerGroup.id]);
    const outerGroup = outer.doc.nodes.find(
      (node) => node.kind === 'group' && node.id !== innerGroup.id,
    );
    const before = outer.doc.nodes.find(
      (node) => node.id === alpha.id,
    ).position;

    const moved = moveNodes(outer.doc, [
      {
        id: outerGroup.id,
        position: { x: outerGroup.position.x, y: outerGroup.position.y + 50 },
      },
    ]);

    expect(moved.nodes.find((node) => node.id === alpha.id).position).toEqual({
      x: before.x,
      y: before.y + 50,
    });
  });
});

describe('routes a layout drew', () => {
  test('a connection keeps its route only while its ends stay where they were', () => {
    const { doc, sw, alpha, bravo, edge } = sampleDocument();
    const route = [
      { x: 160, y: 48 },
      { x: 180, y: 48 },
      { x: 180, y: 36 },
      { x: 200, y: 36 },
    ];
    const withRoute = (next) => ({
      ...next,
      edges: next.edges.map((entry) => ({ ...entry, route })),
    });
    const routed = withRoute(doc);
    const routeOf = (next) => findEdge(next, edge.id)?.route;
    const alphaAt = findNode(routed, alpha.id).position;

    // Edits that leave its ends where they were keep it.
    for (const next of [
      moveNodes(routed, [{ id: bravo.id, position: { x: 0, y: 400 } }]),
      moveNodes(routed, [{ id: alpha.id, position: { ...alphaAt } }]),
      updateNode(routed, alpha.id, { device: { hostname: 'alpha-2' } }),
      updateEdge(routed, edge.id, { label: 'uplink' }),
    ]) {
      expect(routeOf(next)).toBe(route);
    }

    // An end moved, resized, put in a group or given another interface,
    // whose handles then move down its side, drops it.
    for (const next of [
      moveNodes(routed, [{ id: alpha.id, position: { x: 16, y: 0 } }]),
      moveNodes(routed, [{ id: sw.id, position: { x: 200, y: 16 } }]),
      updateNode(routed, sw.id, { size: { width: 240, height: 72 } }),
      groupNodes(routed, [alpha.id]).doc,
      addInterface(routed, alpha.id).doc,
    ]) {
      expect(findEdge(next, edge.id)).toBeDefined();
      expect(routeOf(next)).toBeUndefined();
    }

    // A pasted copy of a routed connection is drawn from its new place.
    const pasted = pasteClipboard(
      routed,
      copySelection(routed, { nodes: [alpha.id, sw.id] }),
    ).doc;
    const copies = pasted.edges.filter(
      (entry) => !routed.edges.some((old) => old.id === entry.id),
    );

    expect(copies).toHaveLength(1);
    expect(copies[0].route).toBeUndefined();

    // So does its group moving it, or its leaving the group.
    const grouped = groupNodes(doc, [alpha.id]);
    const inGroup = withRoute(grouped.doc);
    const group = findNode(inGroup, grouped.group.id);

    for (const next of [
      moveNodes(inGroup, [
        {
          id: group.id,
          position: { x: group.position.x + 32, y: group.position.y },
        },
      ]),
      ungroup(inGroup, group.id),
      setParent(inGroup, alpha.id, null),
    ]) {
      expect(routeOf(next)).toBeUndefined();
    }

    // One drawn from the switch has no source interface, and keeps its route
    // by the same rule.
    const drawn = connect(removeElements(doc, { edges: [edge.id] }), {
      sourceNodeId: sw.id,
      targetNodeId: alpha.id,
      targetHandleId: edge.sourceHandleId,
    });
    const from = withRoute(drawn.doc);
    const moved = (id) =>
      findEdge(
        moveNodes(from, [{ id, position: { x: 0, y: 400 } }]),
        drawn.edge.id,
      ).route;

    expect(moved(bravo.id)).toBe(route);
    expect(moved(alpha.id)).toBeUndefined();
  });
});

describe('grouping and deletion', () => {
  test('grouping reparents nodes and ungrouping restores positions', () => {
    const { doc, alpha, bravo } = sampleDocument();
    const grouped = groupNodes(doc, [alpha.id, bravo.id]);
    const groupNode = grouped.doc.nodes.find((node) => node.kind === 'group');

    expect(groupNode).toBeTruthy();
    expect(
      grouped.doc.nodes.find((node) => node.id === alpha.id).parentId,
    ).toBe(groupNode.id);

    // Each new group has a title of its own.
    expect(groupNode.group.title).toBe('Group');
    expect(
      groupNodes(ungroup(grouped.doc, groupNode.id), [alpha.id]).group.group
        .title,
    ).toBe('Group');
    expect(addNode(grouped.doc, { kind: 'group' }).node.group.title).toBe(
      'Group 2',
    );

    const flat = ungroup(grouped.doc, groupNode.id);

    expect(
      flat.nodes.find((node) => node.id === alpha.id).parentId,
    ).toBeFalsy();
    expect(flat.nodes.find((node) => node.id === alpha.id).position).toEqual(
      doc.nodes.find((node) => node.id === alpha.id).position,
    );
  });

  // A node moves into a group, between groups and out of one, and its
  // place on the canvas follows.
  describe("changing a node's group", () => {
    const boxOf = (node) => ({ ...node.position, ...sizeOf(node) });
    const inside = (outer, inner) =>
      inner.x >= outer.x &&
      inner.y >= outer.y &&
      inner.x + inner.width <= outer.x + outer.width &&
      inner.y + inner.height <= outer.y + outer.height;
    const overlaps = (a, b) =>
      a.x < b.x + b.width &&
      b.x < a.x + a.width &&
      a.y < b.y + b.height &&
      b.y < a.y + a.height;

    function grouped() {
      const { doc, alpha, bravo, sw } = sampleDocument();
      const made = groupNodes(doc, [alpha.id]);

      return { doc: made.doc, group: made.group, alpha, bravo, sw };
    }

    test('a node joins a group inside its box, which grows to hold it', () => {
      const { doc, group, bravo } = grouped();
      const next = setParent(doc, bravo.id, group.id);
      const box = boxOf(findNode(next, group.id));

      expect(findNode(next, bravo.id).parentId).toBe(group.id);
      expect(inside(box, boxOf(findNode(next, bravo.id)))).toBe(true);
      expect(inside(box, boxOf(findNode(next, group.id)))).toBe(true);
      for (const member of next.nodes.filter((n) => n.parentId === group.id)) {
        expect(inside(box, boxOf(member))).toBe(true);
      }
    });

    test('a node that leaves a group leaves its box too', () => {
      const { doc, group, alpha } = grouped();
      const next = setParent(doc, alpha.id, null);

      expect(findNode(next, alpha.id).parentId).toBeUndefined();
      expect(
        overlaps(
          boxOf(findNode(next, group.id)),
          boxOf(findNode(next, alpha.id)),
        ),
      ).toBe(false);
    });

    test('a node outside the box of the group it leaves stays where it is', () => {
      const { doc, alpha } = grouped();
      const away = { x: 2000, y: 0 };
      const next = setParent(
        moveNodes(doc, [{ id: alpha.id, position: away }]),
        alpha.id,
        null,
      );

      expect(findNode(next, alpha.id).parentId).toBeUndefined();
      expect(findNode(next, alpha.id).position).toEqual(away);
    });

    test('a node takes a free spot in a group with room, which keeps its size', () => {
      const { doc, group, alpha, bravo, sw } = grouped();
      const roomy = moveNodes(
        resizeNode(doc, group.id, { width: 800, height: 600 }),
        [{ id: bravo.id, position: { x: 2000, y: 0 } }],
      );
      const next = setParent(roomy, bravo.id, group.id);
      const box = boxOf(findNode(next, group.id));
      const joined = findNode(next, bravo.id);

      expect(box).toEqual({ ...group.position, width: 800, height: 600 });
      expect(inside(box, boxOf(joined))).toBe(true);
      // Beside alpha, not below it, where the group would grow and move the
      // switch away.
      expect(joined.position.y).toBe(findNode(next, alpha.id).position.y);
      expect(findNode(next, sw.id).position).toEqual(
        findNode(roomy, sw.id).position,
      );
      expect(
        next.nodes.filter(
          (node) =>
            node.kind !== 'group' &&
            node !== joined &&
            overlaps(boxOf(node), boxOf(joined)),
        ),
      ).toEqual([]);
    });

    // The group grows over the switch. All the space below it is in the outer
    // group, which the switch is not in.
    test('a covered node with no free spot below a group goes out of its outer group', () => {
      const { doc, group, bravo, sw } = grouped();
      const outer = addNode(doc, {
        kind: 'group',
        position: { x: -50000, y: -50000 },
        size: { width: 1e6, height: 1e6 },
      });
      const nested = moveNodes(
        withNode(outer.doc, group.id, () => ({ parentId: outer.node.id })),
        [{ id: sw.id, position: { x: 0, y: 180 } }],
      );
      const next = setParent(nested, bravo.id, group.id);

      expect(
        overlaps(
          boxOf(findNode(next, outer.node.id)),
          boxOf(findNode(next, sw.id)),
        ),
      ).toBe(false);
      expect(
        inside(
          boxOf(findNode(next, group.id)),
          boxOf(findNode(next, bravo.id)),
        ),
      ).toBe(true);
    });

    test("the free spot beside the group it leaves is on the grid only while the user's Snap to grid setting is on", () => {
      const { doc, group, alpha } = grouped();
      // A group off the grid, so a spot beside it is off the grid too.
      const off = moveNodes(doc, [
        {
          id: group.id,
          position: {
            x: findNode(doc, group.id).position.x + 5,
            y: findNode(doc, group.id).position.y + 3,
          },
        },
      ]);
      const leave = (options) =>
        findNode(setParent(off, alpha.id, null, options), alpha.id).position;
      const onGrid = (point) => point.x % 16 === 0 && point.y % 16 === 0;

      expect(onGrid(leave())).toBe(false);
      expect(onGrid(leave({ snap: false }))).toBe(false);
      expect(onGrid(leave({ snap: true }))).toBe(true);
    });

    test('a nested group moves with its members, out to the group above', () => {
      const { doc, group, alpha, bravo } = grouped();
      const outer = groupNodes(doc, [group.id, bravo.id]);
      const next = setParent(outer.doc, group.id, null);
      const moved = findNode(next, group.id);

      expect(moved.parentId).toBeUndefined();
      expect(inside(boxOf(moved), boxOf(findNode(next, alpha.id)))).toBe(true);
      expect(
        overlaps(boxOf(findNode(next, outer.group.id)), boxOf(moved)),
      ).toBe(false);
    });

    test('a move that changes nothing, or would close a loop, is no change', () => {
      const { doc, group, alpha, bravo } = grouped();

      expect(setParent(doc, alpha.id, group.id)).toBe(doc);
      expect(setParent(doc, bravo.id, null)).toBe(doc);
      expect(setParent(doc, group.id, group.id)).toBe(doc);
      expect(setParent(doc, bravo.id, alpha.id)).toBe(doc);
      // Ungrouping anything but a group changes nothing either.
      expect(ungroup(doc, alpha.id)).toBe(doc);
    });

    test('a group grows to its members and resizes no smaller than they need', () => {
      const { doc, group, alpha } = grouped();
      const moved = moveNodes(doc, [
        { id: alpha.id, position: { x: 900, y: 700 } },
      ]);
      const fitted = fitGroups(moved, [group.id]);

      expect(
        inside(
          boxOf(findNode(fitted, group.id)),
          boxOf(findNode(fitted, alpha.id)),
        ),
      ).toBe(true);
      expect(fitGroups(fitted, [group.id, group.id])).toBe(fitted);

      const least = groupMinimumSize(fitted, group.id);
      const box = boxOf(findNode(fitted, group.id));
      const member = boxOf(findNode(fitted, alpha.id));
      expect(box.x + least.width).toBeGreaterThanOrEqual(
        member.x + member.width,
      );
      expect(box.y + least.height).toBeGreaterThanOrEqual(
        member.y + member.height,
      );
      expect(least.width).toBeLessThan(box.width);
      expect(minimumSize(fitted, group.id)).toEqual(least);

      // A group with no members only keeps its title readable.
      const empty = addNode(doc, { kind: 'group' });

      expect(fitGroups(empty.doc, [empty.node.id])).toBe(empty.doc);
      expect(minimumSize(empty.doc, empty.node.id)).toEqual({
        width: 120,
        height: 80,
      });
    });

    test('nodesBounds holds every node box, with the padding asked for', () => {
      const { doc } = grouped();
      const bounds = nodesBounds(doc.nodes);

      for (const node of doc.nodes) {
        expect(inside(bounds, boxOf(node))).toBe(true);
      }
      expect(nodesBounds(doc.nodes, 10)).toEqual({
        x: bounds.x - 10,
        y: bounds.y - 10,
        width: bounds.width + 20,
        height: bounds.height + 20,
      });
      expect(nodesBounds([], 10)).toEqual({ x: 0, y: 0, width: 0, height: 0 });
    });
  });

  // A note is named after its text, not "Note".
  test('a note is named after its first line', () => {
    const doc = createDocument();
    const blank = addNode(doc, { kind: 'note' }).node;
    const written = addNode(doc, {
      kind: 'note',
      text: '\n  Firewall   rules\npending review',
    }).node;
    const renamed = addNode(doc, {
      kind: 'note',
      label: 'Todo',
      text: 'x',
    }).node;

    expect(blank.label).toBe('');
    expect(nodeLabel(blank)).toBe('Note');
    expect(nodeLabel(written)).toBe('Firewall rules');
    expect(nodeLabel(renamed)).toBe('Todo');
    // Notes once were all labelled "Note".
    expect(nodeLabel({ ...written, label: 'Note' })).toBe('Firewall rules');
  });

  test('deleting a device deletes its edges', () => {
    const { doc, alpha } = sampleDocument();
    const next = removeElements(doc, { nodes: [alpha.id], edges: [] });

    expect(next.nodes.find((node) => node.id === alpha.id)).toBeUndefined();
    expect(next.edges).toHaveLength(0);
  });
});

describe('scenarios', () => {
  test('the scenarios a document lists are replaced, and none is left out', () => {
    const empty = createDocument();
    const names = ['foo', 'bar'];
    const doc = setScenarios(empty, names);

    expect(doc.scenarios).toEqual(['foo', 'bar']);
    // The list is the document's own: changing the one given changes
    // nothing.
    names.push('baz');
    expect(doc.scenarios).toEqual(['foo', 'bar']);
    expect(empty).not.toHaveProperty('scenarios');
    expect(setScenarios(doc, [])).not.toHaveProperty('scenarios');
  });

  test('the names a document lists are its text entries, in order', () => {
    expect(documentScenarios({ scenarios: ['b', 'a'] })).toEqual(['b', 'a']);
    expect(documentScenarios({ scenarios: ['a', '', null, 5] })).toEqual(['a']);
    expect(documentScenarios(createDocument())).toEqual([]);
    expect(documentScenarios(undefined)).toEqual([]);
  });

  test('the apps of a scenario are listed in its order, with their hosts', () => {
    expect(
      scenarioApps({
        apps: [
          {
            name: 'ntp',
            hosts: [
              { hostname: 'router', metadata: { server: true } },
              { metadata: {} },
              { hostname: 'host-b' },
            ],
          },
          { name: 'soh', disabled: true },
          { assetDir: '/phenix/assets' },
          'vrouter',
        ],
      }),
    ).toEqual([
      { name: 'ntp', hosts: ['router', 'host-b'], disabled: false },
      { name: 'soh', hosts: [], disabled: true },
    ]);
    expect(scenarioApps(undefined)).toEqual([]);
    expect(scenarioApps({ apps: null })).toEqual([]);
  });
});

// The strict check refuses such documents when they are opened. The local
// history of a draft is opened without it.
describe('a document with a broken reference', () => {
  test('a switch whose network is gone takes no connection and keeps its label', () => {
    const { doc, alpha, bravo, sw, network } = sampleDocument();
    const broken = { ...doc, networks: [] };
    const connection = { sourceNodeId: bravo.id, targetNodeId: sw.id };
    const reason = 'That switch has no network.';

    expect(canConnect(broken, connection)).toEqual({ valid: false, reason });
    expect(connect(broken, connection).error).toBe(reason);
    expect(
      findNode(updateNode(broken, sw.id, { label: 'OT' }), sw.id).label,
    ).toBe('OT');
    // The interface keeps the VLAN that it had.
    expect(
      specInterfaces(findNode(syncInterfaceVLANs(broken), alpha.id))[0].vlan,
    ).toBe('EXP');

    const included = withNode(broken, alpha.id, ({ device }) => ({
      device: { ...device, includedFrom: 'plant' },
    }));

    expect(networkRefusal(included, network.id)).toBe(
      'You cannot rename this network: alpha from included topology plant is on it.',
    );
  });

  test('a network that a connection names stays when its last switch goes', () => {
    const { doc, sw } = sampleDocument();
    const other = addNode(doc, { kind: 'switch', networkName: 'OT' });
    const crossed = {
      ...other.doc,
      edges: other.doc.edges.map((edge) => ({
        ...edge,
        networkId: other.network.id,
      })),
    };
    const next = removeElements(crossed, { nodes: [other.node.id] });

    expect(next.edges).toHaveLength(1);
    expect(next.networks.map((network) => network.id)).toContain(
      other.network.id,
    );
    expect(findNode(next, sw.id)).toBeDefined();
  });

  test('groups that hold each other, or a group that is gone, end the walk up', () => {
    const { doc, alpha, bravo } = sampleDocument();
    const first = groupNodes(doc, [alpha.id]);
    const second = groupNodes(first.doc, [first.group.id]);
    const loop = withNode(second.doc, second.group.id, () => ({
      parentId: first.group.id,
    }));

    expect(isDescendant(loop, alpha.id, bravo.id)).toBe(false);
    expect(
      findNode(setParent(loop, alpha.id, null), alpha.id).parentId,
    ).toBeUndefined();

    const orphan = withNode(doc, alpha.id, () => ({ parentId: 'gone' }));

    expect(findNode(setParent(orphan, alpha.id, null), alpha.id)).toEqual(
      findNode(doc, alpha.id),
    );
  });

  test('two devices with one interface ID are not connected', () => {
    const { doc, alpha, bravo, edge } = sampleDocument();
    const free = removeElements(doc, { edges: [edge.id] });
    const twins = withNode(free, bravo.id, ({ device }) => ({
      device: { ...device, interfaces: alpha.device.interfaces },
    }));

    expect(
      connectNodes(twins, {
        sourceNodeId: alpha.id,
        sourceHandleId: edge.sourceHandleId,
        targetNodeId: bravo.id,
        targetHandleId: edge.sourceHandleId,
      }),
    ).toEqual({
      doc: twins,
      edges: [],
      error: 'Interface eth0 is already connected.',
    });
  });
});

describe('source annotations', () => {
  test("are sorted by key, without the Builders' own or values that are not text", () => {
    const doc = createDocument();

    doc.source = {
      kind: 'experiment',
      name: 'exp',
      annotations: {
        topology: 'core',
        'builder-xml': '<mxGraphModel/>',
        'builder-experiment': '{}',
        scenario: 'ntp',
        count: 3,
        Owner: 'alice',
        zone: 'lab',
      },
    };

    expect(sourceAnnotations(doc)).toEqual([
      ['Owner', 'alice'],
      ['scenario', 'ntp'],
      ['topology', 'core'],
      ['zone', 'lab'],
    ]);
    expect(sourceAnnotations(createDocument())).toEqual([]);
    expect(sourceAnnotations({ source: { annotations: null } })).toEqual([]);
  });
});

// The creator and last editor, with times, that the server writes into the
// metadata of every document it stores (stampedSnapshot in api/builder).
describe('the stamp of a stored document', () => {
  const stamp = {
    createdBy: 'alice',
    createdAt: '2026-10-01T15:04:05Z',
    updatedBy: 'bob',
    updatedAt: '2026-10-01T16:10:00Z',
  };

  test('is set in the metadata after the description, as the server encodes it', () => {
    const doc = createDocument({ name: 'Lab', description: 'A lab' });
    const stamped = withStamp(doc, stamp);

    expect(stamped.metadata).toMatchObject(stamp);
    expect(Object.keys(stamped.metadata)).toEqual([
      'id',
      'name',
      'description',
      'createdBy',
      'createdAt',
      'updatedBy',
      'updatedAt',
    ]);
    expect(Object.keys(stamped)).toEqual(Object.keys(doc));
    // A new document: the one given keeps what it had.
    expect(stamped).not.toBe(doc);
    expect(doc.metadata.createdBy).toBeUndefined();
    expect(stamped.nodes).toBe(doc.nodes);
  });

  test('comes before the notes, and after the last key before it that the metadata has', () => {
    const { description, ...bare } = createDocument({
      name: 'Lab',
      notes: ['Snapshot first.'],
    }).metadata;
    const { name, ...nameless } = bare;

    expect(description).toBe('');
    expect(name).toBe('Lab');
    expect(Object.keys(withStamp({ metadata: bare }, stamp).metadata)).toEqual([
      'id',
      'name',
      ...STAMP_KEYS,
      'notes',
    ]);
    expect(
      Object.keys(withStamp({ metadata: nameless }, stamp).metadata),
    ).toEqual(['id', ...STAMP_KEYS, 'notes']);
  });

  test('replaces every value: one the stamp lacks is removed', () => {
    const doc = withStamp(createDocument(), stamp);
    const saved = withStamp(doc, {
      updatedBy: 'carol',
      updatedAt: '2026-10-02T08:00:00Z',
    });

    expect(saved.metadata.updatedBy).toBe('carol');
    expect(saved.metadata.updatedAt).toBe('2026-10-02T08:00:00Z');
    expect('createdBy' in saved.metadata).toBe(false);
    expect('createdAt' in saved.metadata).toBe(false);

    // An empty stamp is that of a document that names no one. Empty text
    // and values that are not text are none.
    const cleared = withStamp(doc, {});

    expect(STAMP_KEYS.some((key) => key in cleared.metadata)).toBe(false);
    expect(
      Object.keys(
        withStamp(doc, { createdBy: '', createdAt: null, updatedBy: 7 })
          .metadata,
      ),
    ).toEqual(Object.keys(createDocument().metadata));
  });

  test('moves keys that are out of place, and keeps a document that holds it already', () => {
    const doc = withStamp(createDocument(), stamp);
    const { createdBy, ...rest } = doc.metadata;
    const misplaced = { ...doc, metadata: { ...rest, createdBy } };

    expect(Object.keys(misplaced.metadata).at(-1)).toBe('createdBy');
    expect(Object.keys(withStamp(misplaced, stamp).metadata)).toEqual(
      Object.keys(doc.metadata),
    );
    expect(withStamp(doc, { ...stamp })).toBe(doc);
    expect(withStamp(createDocument(), {}).metadata).not.toHaveProperty(
      'createdBy',
    );

    const plain = createDocument();

    expect(withStamp(plain, {})).toBe(plain);
    expect(withStamp(plain, undefined)).toBe(plain);
  });

  test('a listed snapshot gives the stamp its save wrote', () => {
    const doc = withStamp(createDocument(), stamp);

    // The server lists times with a fraction of a second. The document
    // holds the second it falls in.
    expect(
      savedStamp(doc, {
        createdBy: 'dana',
        createdAt: '2026-10-03T09:30:15.987654321Z',
      }),
    ).toEqual({
      createdBy: 'alice',
      createdAt: '2026-10-01T15:04:05Z',
      updatedBy: 'dana',
      updatedAt: '2026-10-03T09:30:15Z',
    });
    expect(
      savedStamp(doc, { createdBy: 'dana', createdAt: '2026-10-03T09:30:15Z' })
        .updatedAt,
    ).toBe('2026-10-03T09:30:15Z');
    // A time with an offset is the same moment in UTC.
    expect(
      savedStamp(doc, {
        createdBy: 'dana',
        createdAt: '2026-10-03T03:30:15.5-06:00',
      }).updatedAt,
    ).toBe('2026-10-03T09:30:15Z');
    // Nothing is made up for a snapshot that does not say.
    expect(savedStamp(createDocument(), {})).toEqual({
      createdBy: undefined,
      createdAt: undefined,
      updatedBy: undefined,
      updatedAt: '',
    });
    expect(savedStamp(doc, { createdAt: 'yesterday' }).updatedAt).toBe('');
    expect(
      withStamp(createDocument(), savedStamp(createDocument(), undefined))
        .metadata,
    ).not.toHaveProperty('updatedAt');
  });

  test('two documents that differ only in it hold the same content', () => {
    const doc = createDocument();
    const stamped = withStamp(doc, stamp);

    expect(sameButStamp(doc, stamped)).toBe(true);
    expect(sameButStamp(stamped, withStamp(stamped, {}))).toBe(true);
    expect(sameButStamp(doc, doc)).toBe(true);
    // Any other change is content, a pan and the rest of the metadata
    // included.
    expect(
      sameButStamp(doc, setViewport(stamped, { x: 4, y: 0, zoom: 1 })),
    ).toBe(false);
    expect(sameButStamp(doc, setDocumentInfo(stamped, { name: 'Other' }))).toBe(
      false,
    );
    expect(sameButStamp(doc, setDiagramNotes(stamped, ['A note']))).toBe(false);
    expect(sameButStamp(doc, { ...stamped, layout: 'elk' })).toBe(false);
    expect(sameButStamp(doc, null)).toBe(false);
  });
});

// The notes of a diagram, which its metadata holds.
describe('the notes of a diagram', () => {
  test('are kept in order and as written, and a blank one is dropped', () => {
    const doc = createDocument({ name: 'Lab' });
    const noted = setDiagramNotes(doc, [
      'Snapshot the PLCs.',
      '  ',
      'Two lines\n\tand a tab',
      '\n',
    ]);

    expect(noted.metadata.notes).toEqual([
      'Snapshot the PLCs.',
      'Two lines\n\tand a tab',
    ]);
    expect(Object.keys(noted.metadata).at(-1)).toBe('notes');
    expect(doc.metadata).not.toHaveProperty('notes');
    expect(noted.nodes).toBe(doc.nodes);
    expect(
      validateDocument(noted).filter((issue) => issue.level === 'error'),
    ).toEqual([]);
  });

  test('the same notes keep the same document, and none leave no key', () => {
    const noted = setDiagramNotes(createDocument(), ['one', 'two']);

    expect(setDiagramNotes(noted, ['one', 'two'])).toBe(noted);
    expect(setDiagramNotes(noted, ['two', 'one']).metadata.notes).toEqual([
      'two',
      'one',
    ]);

    const cleared = setDiagramNotes(noted, ['', ' ']);

    expect(cleared.metadata).not.toHaveProperty('notes');
    expect(setDiagramNotes(cleared, [])).toBe(cleared);
    expect(setDiagramNotes(cleared, undefined)).toBe(cleared);
    // An empty list the document holds is no notes, written as none.
    expect(
      setDiagramNotes(
        { ...cleared, metadata: { ...cleared.metadata, notes: [] } },
        [],
      ).metadata,
    ).not.toHaveProperty('notes');
  });

  test('are bounded as the server bounds them', () => {
    const issues = (notes) =>
      validateDocument({
        ...createDocument(),
        metadata: { ...createDocument().metadata, notes },
      })
        .filter((issue) => issue.path.startsWith('metadata.notes'))
        .map((issue) => `${issue.path}: ${issue.message}`);

    expect(MAX_DIAGRAM_NOTES).toBe(100);
    expect(issues(Array(MAX_DIAGRAM_NOTES).fill('note'))).toEqual([]);
    expect(issues(Array(MAX_DIAGRAM_NOTES + 1).fill('note'))).toEqual([
      'metadata.notes: a diagram can have at most 100 notes, not 101',
    ]);
    expect(issues(['é'.repeat(2048)])).toEqual([]);
    expect(issues([`${'é'.repeat(2048)}x`])).toEqual([
      'metadata.notes[0]: note must be at most 4096 bytes',
    ]);
    expect(issues(['ok', '\u0085'])).toEqual([
      'metadata.notes[1]: note must not be blank',
    ]);
    expect(issues(['bell\u0007', 'one\r\ntwo'])).toEqual([
      'metadata.notes[0]: note must not contain control characters other than newline and tab',
      'metadata.notes[1]: note must not contain control characters other than newline and tab',
    ]);
  });

  test('a note the server would refuse is never written', () => {
    const noted = setDiagramNotes(createDocument(), ['kept']);
    const longest = 'é'.repeat(MAX_DIAGRAM_NOTE_BYTES / 2);
    const tooLong = `${longest}x`;

    // Too long in UTF-8 bytes, not in characters: 2049 characters, 4097
    // bytes.
    expect(MAX_DIAGRAM_NOTE_BYTES).toBe(4096);
    expect(diagramNoteProblem(longest)).toBe('');
    expect(diagramNoteProblem(tooLong)).toMatch(/at most 4096 bytes\./);
    // A control character but the newline and the tab.
    expect(diagramNoteProblem('two\nlines\tand a tab')).toBe('');
    expect(diagramNoteProblem('bell\u0007')).toMatch(/control characters/);
    expect(diagramNoteProblem('one\r\ntwo')).toMatch(/control characters/);
    expect(diagramNoteProblem('delete\u007f')).toMatch(/control characters/);
    // A blank note is dropped, not refused.
    expect(diagramNoteProblem(' \n')).toBe('');

    // The document keeps the notes it had, the valid ones sent beside the
    // refused one included.
    for (const refused of [tooLong, 'bell\u0007', 'one\r\ntwo']) {
      expect(setDiagramNotes(noted, ['kept', refused])).toBe(noted);
      expect(setDiagramNotes(noted, ['other', refused])).toBe(noted);
    }

    const longestNoted = setDiagramNotes(noted, [longest]);

    expect(longestNoted.metadata.notes).toEqual([longest]);
    expect(
      validateDocument(longestNoted).filter((issue) => issue.level === 'error'),
    ).toEqual([]);
  });

  test('metadataOf gives a document its metadata, and other values none', () => {
    const doc = createDocument({ name: 'Lab' });

    expect(metadataOf(doc)).toBe(doc.metadata);
    expect(metadataOf(null)).toEqual({});
    expect(metadataOf({ nodes: [] })).toEqual({});
  });
});

// Presentation fields of nodes, networks and connections: none is set unless
// asked for, and one emptied again leaves no key.
describe('colors, line styles and group fields', () => {
  test('a new node, network or connection has none of them', () => {
    const { doc, alpha, sw, network, edge } = sampleDocument();
    const group = addNode(doc, { kind: 'group', title: 'Core' }).node;

    expect(Object.keys(findNode(doc, alpha.id).device)).toEqual([
      'hostname',
      'iconKey',
      'spec',
      'interfaces',
    ]);
    expect(findNode(doc, sw.id).switch).toEqual({ networkId: network.id });
    expect(group.group).toEqual({ title: 'Core', color: '', collapsed: false });
    expect(Object.keys(network)).not.toContain('lineStyle');
    expect(Object.keys(edge)).not.toContain('lineStyle');
  });

  test("a new device takes its look from addNode's look option", () => {
    const { doc } = sampleDocument();
    const look = {
      iconKey: 'router',
      icon: '',
      iconSize: 'large',
      outlineColor: '#2f6fbf',
      fillColor: '#1f7a5a',
    };
    const added = addNode(doc, { kind: 'device', hostname: 'edge', look });

    expect(lookOf(added.node.device)).toEqual(look);
    expect(LOOK_KEYS).toEqual([
      'iconKey',
      'icon',
      'iconSize',
      'outlineColor',
      'fillColor',
    ]);
    expect(errorsOf(added.doc)).toEqual([]);

    // An icon key that is none of the registry's is picked from the spec,
    // as the iconKey option's is, and wins over that option.
    expect(
      addNode(doc, {
        kind: 'device',
        iconKey: 'firewall',
        look: { iconKey: 'router' },
      }).node.device.iconKey,
    ).toBe('router');
    expect(
      addNode(doc, { kind: 'device', look: { iconKey: 'https://x/y.png' } })
        .node.device.iconKey,
    ).toBe('linux');
    // An empty color is not written, nor is no custom icon.
    expect(
      Object.keys(
        addNode(doc, {
          kind: 'device',
          look: { icon: '', outlineColor: '', fillColor: undefined },
        }).node.device,
      ),
    ).toEqual(['hostname', 'iconKey', 'spec', 'interfaces']);
  });

  // A node names a custom icon, which the icon library resolves: the
  // writers only name it, and the document need not carry a copy.
  test('a custom icon is named by a device and by a group, and emptied away', () => {
    const { doc, alpha } = sampleDocument();
    const device = (document) => findNode(document, alpha.id).device;
    const added = addNode(doc, {
      kind: 'device',
      hostname: 'plc',
      look: { iconKey: 'router', icon: 'plc' },
    });

    expect(added.node.device).toMatchObject({
      iconKey: 'router',
      icon: 'plc',
    });
    expect('icons' in added.doc).toBe(false);

    const named = updateNode(doc, alpha.id, { device: { icon: 'plc' } });

    expect(device(named).icon).toBe('plc');
    // A rename, a new icon key or a color keeps it.
    for (const patch of [
      { hostname: 'a2' },
      { iconKey: 'router' },
      { fillColor: '#1f7a5a' },
    ]) {
      expect(device(updateNode(named, alpha.id, { device: patch })).icon).toBe(
        'plc',
      );
    }
    expect(
      device(updateNode(named, alpha.id, { device: { icon: '' } })),
    ).toEqual(device(doc));

    const group = addNode(doc, {
      kind: 'group',
      title: 'Zone',
      icon: 'plc',
    });

    expect(group.node.group).toEqual({
      title: 'Zone',
      color: '',
      collapsed: false,
      icon: 'plc',
    });
    expect(
      findNode(
        updateNode(group.doc, group.node.id, { group: { title: 'Cell' } }),
        group.node.id,
      ).group.icon,
    ).toBe('plc');
    expect(
      findNode(
        updateNode(group.doc, group.node.id, { group: { icon: '' } }),
        group.node.id,
      ).group,
    ).toEqual({ title: 'Zone', color: '', collapsed: false });

    // A document passes the checks whether or not it carries a copy of the
    // icon. One that names something that is no icon name does not.
    const icons = { plc: { data: ICON_DATA } };

    expect(errorsOf(named)).toEqual([]);
    expect(errorsOf({ ...named, icons })).toEqual([]);
    expect(errorsOf({ ...group.doc, icons })).toEqual([]);

    const unnamed = updateNode(doc, alpha.id, { device: { icon: ICON_KEY } });

    expect(errorsOf(unnamed).map((issue) => issue.path)).toEqual([
      `nodes[${unnamed.nodes.indexOf(findNode(unnamed, alpha.id))}].device.icon`,
    ]);
  });

  test("a device's colors are set, kept by other edits, and emptied away", () => {
    const { doc, alpha } = sampleDocument();
    const colored = updateNode(doc, alpha.id, {
      device: { outlineColor: '#2f6fbf', fillColor: '#1f7a5a' },
    });
    const device = (document) => findNode(document, alpha.id).device;

    expect(device(colored)).toMatchObject({
      outlineColor: '#2f6fbf',
      fillColor: '#1f7a5a',
    });
    expect(errorsOf(colored)).toEqual([]);
    // A rename, or a new icon, keeps them.
    expect(
      device(updateNode(colored, alpha.id, { device: { hostname: 'a2' } })),
    ).toMatchObject({ outlineColor: '#2f6fbf', fillColor: '#1f7a5a' });
    expect(
      device(updateNode(colored, alpha.id, { device: { iconKey: 'router' } })),
    ).toMatchObject({ iconKey: 'router', fillColor: '#1f7a5a' });

    const cleared = device(
      updateNode(colored, alpha.id, {
        device: { outlineColor: '', fillColor: '' },
      }),
    );

    expect('outlineColor' in cleared).toBe(false);
    expect('fillColor' in cleared).toBe(false);
    expect(cleared).toEqual(device(doc));
    // The writers store what they are given. The diagram checks refuse a
    // color that is not #rrggbb.
    expect(
      errorsOf(updateNode(doc, alpha.id, { device: { fillColor: 'red' } })).map(
        (issue) => issue.message,
      ),
    ).toEqual(['color "red" must be a hex color such as #2f6fbf']);
  });

  test("a switch's colors are set, kept by other edits, and emptied away", () => {
    const { doc, sw, network } = sampleDocument();
    const colored = updateNode(doc, sw.id, {
      switch: { outlineColor: '#a3273f', fillColor: '#6b6f18' },
    });
    const payload = (document) => findNode(document, sw.id).switch;

    expect(payload(colored)).toEqual({
      networkId: network.id,
      outlineColor: '#a3273f',
      fillColor: '#6b6f18',
    });
    expect(errorsOf(colored)).toEqual([]);
    // A move keeps the payload, and so does a patch of one color.
    expect(
      payload(updateNode(colored, sw.id, { position: { x: 1, y: 2 } })),
    ).toEqual(payload(colored));
    expect(
      payload(updateNode(colored, sw.id, { switch: { fillColor: '' } })),
    ).toEqual({ networkId: network.id, outlineColor: '#a3273f' });

    // Bound to another network, it keeps its colors.
    const other = addNetwork(colored, { name: 'MGMT' });
    const moved = updateNode(other.doc, sw.id, {
      switch: { networkId: other.network.id },
    });

    expect(payload(moved)).toEqual({
      networkId: other.network.id,
      outlineColor: '#a3273f',
      fillColor: '#6b6f18',
    });
    expect(findNode(moved, sw.id).label).toBe('MGMT');
    // A new switch is given its colors, or none.
    expect(
      addNode(doc, {
        kind: 'switch',
        networkId: network.id,
        outlineColor: '#111111',
        fillColor: '#eeeeee',
      }).node.switch,
    ).toEqual({
      networkId: network.id,
      outlineColor: '#111111',
      fillColor: '#eeeeee',
    });
  });

  test("a network's line style is set by addNetwork and updateNetwork, and '' removes it", () => {
    const { doc, network } = sampleDocument();
    const styled = updateNetwork(doc, network.id, { lineStyle: 'dotted' });
    const found = (document) =>
      document.networks.find((entry) => entry.id === network.id);

    expect(found(styled).lineStyle).toBe('dotted');
    expect(errorsOf(styled)).toEqual([]);
    // Another edit keeps it.
    expect(
      found(updateNetwork(styled, network.id, { description: 'core' }))
        .lineStyle,
    ).toBe('dotted');
    expect(
      'lineStyle' in
        found(updateNetwork(styled, network.id, { lineStyle: '' })),
    ).toBe(false);
    expect(
      addNetwork(doc, { name: 'MGMT', lineStyle: 'dash-dot' }).network
        .lineStyle,
    ).toBe('dash-dot');
    expect('lineStyle' in addNetwork(doc, { name: 'MGMT' }).network).toBe(
      false,
    );
  });

  test("a connection's line style is set by connect and updateEdge, and '' removes it", () => {
    const { doc, edge, bravo, sw } = sampleDocument();
    const styled = updateEdge(doc, edge.id, { lineStyle: 'dashed' });

    expect(findEdge(styled, edge.id).lineStyle).toBe('dashed');
    expect(errorsOf(styled)).toEqual([]);
    // A new label keeps it.
    expect(
      findEdge(updateEdge(styled, edge.id, { label: 'uplink' }), edge.id)
        .lineStyle,
    ).toBe('dashed');
    expect(
      'lineStyle' in
        findEdge(updateEdge(styled, edge.id, { lineStyle: '' }), edge.id),
    ).toBe(false);

    const connected = connect(doc, {
      sourceNodeId: bravo.id,
      targetNodeId: sw.id,
      lineStyle: 'dotted',
    });

    expect(connected.edge.lineStyle).toBe('dotted');
    expect(errorsOf(connected.doc)).toEqual([]);
  });

  test("a group's description, border pattern and icon are set, and emptied away", () => {
    const { doc } = sampleDocument();
    const plain = addNode(doc, { kind: 'group', title: 'Core' });
    const described = updateNode(plain.doc, plain.node.id, {
      group: {
        description: 'DMZ hosts',
        borderStyle: 'double',
        iconKey: 'firewall',
      },
    });
    const payload = (document) => findNode(document, plain.node.id).group;

    expect(payload(described)).toEqual({
      title: 'Core',
      color: '',
      collapsed: false,
      description: 'DMZ hosts',
      borderStyle: 'double',
      iconKey: 'firewall',
    });
    expect(errorsOf(described)).toEqual([]);
    // Its description is its comment, which its accessible name ends with.
    expect(nodeComment(findNode(described, plain.node.id))).toBe('DMZ hosts');
    expect(nodeComment(plain.node)).toBe('');
    // A new title keeps them.
    expect(
      payload(
        updateNode(described, plain.node.id, { group: { title: 'Edge' } }),
      ),
    ).toMatchObject({ title: 'Edge', description: 'DMZ hosts' });
    expect(
      payload(
        updateNode(described, plain.node.id, {
          group: { description: '', borderStyle: '', iconKey: '' },
        }),
      ),
    ).toEqual(plain.node.group);

    // A new group is given them, or none. Grouping nodes gives none.
    expect(
      addNode(doc, {
        kind: 'group',
        title: 'Zone',
        description: 'Level 2',
        borderStyle: 'solid',
        iconKey: 'vlan',
      }).node.group,
    ).toEqual({
      title: 'Zone',
      color: '',
      collapsed: false,
      description: 'Level 2',
      borderStyle: 'solid',
      iconKey: 'vlan',
    });
    expect(
      groupNodes(doc, [doc.nodes[0].id], { title: 'Made' }).group.group,
    ).toEqual({ title: 'Made', color: '', collapsed: false });
  });

  // A paste into an empty document carries every one of them: the copy is
  // self contained.
  test('a copy carries colors, line styles and group fields into another document', () => {
    const { doc, alpha, sw, network, edge } = sampleDocument();
    const grouped = groupNodes(doc, [alpha.id, sw.id], { title: 'Core' });
    let source = updateNode(grouped.doc, grouped.group.id, {
      group: { description: 'DMZ', borderStyle: 'dotted', iconKey: 'vlan' },
    });

    source = updateNode(source, alpha.id, {
      device: { outlineColor: '#2f6fbf', fillColor: '#1f7a5a' },
    });
    source = updateNode(source, sw.id, {
      switch: { outlineColor: '#a3273f', fillColor: '#6b6f18' },
    });
    source = updateNetwork(source, network.id, { lineStyle: 'dash-dot' });
    source = updateEdge(source, edge.id, { lineStyle: 'dotted' });

    const pasted = pasteClipboard(
      createDocument({ name: 'Other' }),
      copySelection(source, { nodes: [grouped.group.id] }),
    ).doc;
    const byKind = (kind) => pasted.nodes.find((node) => node.kind === kind);

    expect(byKind('device').device).toMatchObject({
      iconKey: 'linux',
      outlineColor: '#2f6fbf',
      fillColor: '#1f7a5a',
    });
    expect(byKind('switch').switch).toEqual({
      networkId: pasted.networks[0].id,
      outlineColor: '#a3273f',
      fillColor: '#6b6f18',
    });
    expect(byKind('group').group).toMatchObject({
      title: 'Core',
      description: 'DMZ',
      borderStyle: 'dotted',
      iconKey: 'vlan',
    });
    expect(pasted.networks[0]).toMatchObject({
      name: 'EXP',
      lineStyle: 'dash-dot',
    });
    expect(pasted.edges).toHaveLength(1);
    expect(pasted.edges[0].lineStyle).toBe('dotted');
    expect(errorsOf(pasted)).toEqual([]);

    // A copy of nodes that have none of them has none either.
    const plain = pasteClipboard(
      createDocument({ name: 'Other' }),
      copySelection(grouped.doc, { nodes: [grouped.group.id] }),
    ).doc;

    expect(
      Object.keys(plain.nodes.find((node) => node.kind === 'device').device),
    ).toEqual(['hostname', 'iconKey', 'spec', 'interfaces']);
    expect(plain.nodes.find((node) => node.kind === 'switch').switch).toEqual({
      networkId: plain.networks[0].id,
    });
    expect(
      Object.keys(plain.nodes.find((node) => node.kind === 'group').group),
    ).toEqual(['title', 'color', 'collapsed']);
    expect('lineStyle' in plain.networks[0]).toBe(false);
    expect('lineStyle' in plain.edges[0]).toBe(false);
  });

  // The copy carries the custom icons the document carries for its nodes, and
  // the paste adds them. The library resolves the rest by name.
  test('a copy carries the copies of custom icons its nodes use, and no others', () => {
    const { doc, alpha, bravo } = sampleDocument();
    const group = addNode(doc, {
      kind: 'group',
      title: 'Zone',
      icon: 'plc',
    });
    const source = {
      ...updateNode(
        updateNode(group.doc, alpha.id, { device: { icon: 'plc' } }),
        bravo.id,
        { device: { icon: 'other' } },
      ),
      icons: {
        plc: { data: ICON_DATA },
        other: { data: 'AAAA' },
      },
    };
    const copied = copySelection(source, {
      nodes: [alpha.id, group.node.id],
    });

    expect(copied.icons).toEqual({ plc: { data: ICON_DATA } });
    // The copy is its own: a later change of the document is not in it.
    expect(copied.icons.plc).not.toBe(source.icons.plc);
    expect(copySelection(doc, { nodes: [alpha.id] }).icons).toEqual({});
    // An icon that only the icon library has is copied by its name.
    expect(
      copySelection({ ...source, icons: {} }, { nodes: [alpha.id] }),
    ).toMatchObject({ icons: {}, nodes: [{ device: { icon: 'plc' } }] });

    const pasted = pasteClipboard(createDocument({ name: 'Other' }), copied);

    expect(pasted).not.toHaveProperty('dropped');
    expect(pasted.doc.icons).toEqual({ plc: { data: ICON_DATA } });
    expect(
      pasted.doc.nodes.map((node) => (node.device || node.group).icon),
    ).toEqual(['plc', 'plc']);
    expect(errorsOf(pasted.doc)).toEqual([]);

    // A payload without the copy (one of a diagram that carried none)
    // pastes the nodes naming the icon all the same.
    const bare = pasteClipboard(createDocument({ name: 'Other' }), {
      ...copied,
      icons: undefined,
    });

    expect('icons' in bare.doc).toBe(false);
    expect(
      bare.doc.nodes.map((node) => (node.device || node.group).icon),
    ).toEqual(['plc', 'plc']);
    expect(errorsOf(bare.doc)).toEqual([]);

    // A copy the document carries already stays as it is.
    const carrying = { ...createDocument(), icons: { plc: { data: 'BBBB' } } };

    expect(pasteClipboard(carrying, copied).doc.icons).toEqual({
      plc: { data: 'BBBB' },
    });
    // Nothing to paste changes nothing.
    expect(pasteClipboard(doc, { nodes: [] })).toEqual({ doc, nodeIds: [] });
  });
});

describe('snapping a point', () => {
  const coordinate = fc.oneof(
    fc.double({ min: -1e4, max: 1e4, noNaN: true }),
    fc.constant(-0),
  );

  test('lands on the grid or a whole pixel, within half a step, never on -0', () => {
    fc.assert(
      fc.property(
        coordinate,
        coordinate,
        fc.integer({ min: 4, max: 200 }),
        fc.boolean(),
        (x, y, size, snap) => {
          const doc = { grid: { size } };
          const step = snap ? size : 1;
          const point = snappedPoint(doc, { x, y }, snap);

          expect(snappedPoint(doc, point, snap)).toEqual(point);
          for (const [value, from] of [
            [point.x, x],
            [point.y, y],
          ]) {
            expect(Object.is(value, -0)).toBe(false);
            expect(Math.abs(value % step)).toBe(0);
            expect(Math.abs(value - from)).toBeLessThanOrEqual(step / 2 + 1e-9);
          }
        },
      ),
      {
        numRuns: 300,
        examples: [
          [-0.3, 0.2, 16, false],
          [-0, 0, 16, true],
        ],
      },
    );
  });

  test('a point of a line never lands on -0 either', () => {
    fc.assert(
      fc.property(
        coordinate,
        coordinate,
        fc.integer({ min: -50, max: 50 }),
        fc.integer({ min: 4, max: 200 }),
        fc.boolean(),
        (x, y, at, size, snap) => {
          const line = { position: { x: at, y: -at } };
          const bend = snappedLinePoint(line, { x, y }, { size, snap });

          expect(Object.is(bend.x, -0) || Object.is(bend.y, -0)).toBe(false);
        },
      ),
      { numRuns: 200, examples: [[-0.3, 0.2, 0, 16, false]] },
    );
  });

  test('a box a resize leaves never lands on -0 either', () => {
    const counter = makeCounter();
    const id = counter.id();
    const doc = addNode(createDocument({ id: counter.id() }), {
      id,
      kind: 'shape',
      position: { x: 0, y: 0 },
    }).doc;

    fc.assert(
      fc.property(
        coordinate,
        coordinate,
        fc.double({ min: 0, max: 400, noNaN: true }),
        (x, y, side) => {
          const { position } = resizedBox(doc, id, {
            x,
            y,
            width: side,
            height: side,
          });

          expect(Object.is(position.x, -0) || Object.is(position.y, -0)).toBe(
            false,
          );
        },
      ),
      { numRuns: 200 },
    );
  });
});

describe('a document after any edits', () => {
  // What every edit must keep true, or a message saying what broke.
  function brokenRule(doc) {
    const errors = validateDocument(doc).filter(
      (issue) => issue.level === 'error',
    );

    if (errors.length) {
      return `invalid: ${errors[0].path} ${errors[0].message}`;
    }

    const ids = [...doc.nodes, ...doc.edges, ...doc.networks].map(
      (entry) => entry.id,
    );

    if (new Set(ids).size !== ids.length) {
      return 'an id is used twice';
    }

    const byId = new Map(doc.nodes.map((node) => [node.id, node]));

    for (const node of doc.nodes) {
      const seen = new Set();

      for (let at = node; at.parentId; at = byId.get(at.parentId)) {
        if (byId.get(at.parentId)?.kind !== 'group') {
          return `${at.id} is in no group`;
        }
        if (seen.has(at.id)) {
          return `${node.id} is in a cycle of groups`;
        }
        seen.add(at.id);
      }
    }

    if (
      doc.edges.some(
        (edge) => !byId.has(edge.sourceNodeId) || !byId.has(edge.targetNodeId),
      )
    ) {
      return 'a connection has a missing end';
    }

    // Read back the same, keys in the same order.
    const text = JSON.stringify(doc);

    return JSON.stringify(decodeDocument(JSON.parse(text))) === text
      ? ''
      : 'the document reads back changed';
  }

  // Whether a node's box lies inside its group's box.
  function insideGroup(doc, id) {
    const node = doc.nodes.find((entry) => entry.id === id);
    const group = doc.nodes.find((entry) => entry.id === node?.parentId);

    if (!group) {
      return true;
    }
    const size = sizeOf(node);
    const room = sizeOf(group);

    return (
      node.position.x >= group.position.x &&
      node.position.y >= group.position.y &&
      node.position.x + size.width <= group.position.x + room.width &&
      node.position.y + size.height <= group.position.y + room.height
    );
  }

  test('stays valid, with unique ids, real groups and connected ends', () => {
    fc.assert(
      fc.property(
        fc.array(documentOp, { minLength: 1, maxLength: 40, size: 'max' }),
        (edits) => {
          const counter = makeCounter();
          let doc = scaffold(counter);

          expect(brokenRule(doc)).toBe('');
          // A group first, so that parent and ungroup edits have a target.
          for (const edit of [{ op: 'group', nodes: [2, 3] }, ...edits]) {
            const before = doc;

            doc = applyOp(doc, edit, counter);
            expect(brokenRule(doc)).toBe('');
            if (edit.op === 'parent' && doc !== before) {
              const moved = before.nodes[edit.node % before.nodes.length];

              expect(insideGroup(doc, moved.id)).toBe(true);
            }
          }
        },
      ),
      { numRuns: 100 },
    );
  });
});

describe('the points of a line, for any line', () => {
  const spot = fc.record({
    x: fc.integer({ min: -100, max: 100 }),
    y: fc.integer({ min: -100, max: 100 }),
  });
  const points = fc.array(spot, { minLength: 2, maxLength: 10 });

  test('a bend added and then removed leaves the line as it was', () => {
    fc.assert(
      fc.property(points, spot, spot, fc.nat(), (path, at, bend, pick) => {
        const counter = makeCounter();
        const id = counter.id();
        const doc = addNode(createDocument({ id: counter.id() }), {
          id,
          kind: 'line',
          position: at,
          points: path,
        }).doc;
        const index = 1 + (pick % (path.length - 1));
        const bent = insertLinePoint(doc, id, index, bend);

        expect(findNode(bent, id).line.points).toHaveLength(path.length + 1);
        expect(findNode(removeLinePoint(bent, id, index), id)).toEqual(
          findNode(doc, id),
        );
      }),
      { numRuns: 200 },
    );
  });

  // How far a point is from the segment that ends at point `index`.
  function distanceTo(path, index, point) {
    const from = path[index - 1];
    const to = path[index];
    const dx = to.x - from.x;
    const dy = to.y - from.y;
    const length = dx * dx + dy * dy;
    const along = length
      ? Math.min(
          1,
          Math.max(
            0,
            ((point.x - from.x) * dx + (point.y - from.y) * dy) / length,
          ),
        )
      : 0;

    return Math.hypot(
      from.x + along * dx - point.x,
      from.y + along * dy - point.y,
    );
  }

  test('the nearest segment is a segment, no farther than the one a point is on', () => {
    fc.assert(
      fc.property(
        points,
        fc.nat(),
        fc.double({ min: 0, max: 1, noNaN: true }),
        (path, pick, t) => {
          const on = 1 + (pick % (path.length - 1));
          const from = path[on - 1];
          const to = path[on];
          const point = {
            x: from.x + (to.x - from.x) * t,
            y: from.y + (to.y - from.y) * t,
          };
          const found = nearestSegment(path, point);

          expect(found).toBeGreaterThanOrEqual(1);
          expect(found).toBeLessThanOrEqual(path.length - 1);
          expect(distanceTo(path, found, point)).toBeLessThanOrEqual(
            distanceTo(path, on, point) + 1e-9,
          );
        },
      ),
      { numRuns: 300 },
    );
    expect(nearestSegment([{ x: 0, y: 0 }], { x: 5, y: 5 })).toBe(1);
  });
});
