import { describe, expect, test } from 'vitest';
import fc from 'fast-check';
import YAML from 'js-yaml';

import {
  decodeDocument,
  DEVICE_KEYS,
  DOCUMENT_KEYS,
  EDGE_KEYS,
  GRID_KEYS,
  GROUP_KEYS,
  HANDLE_KEYS,
  ICON_ENTRY_KEYS,
  ICON_NODE_KEYS,
  LAYER_KEYS,
  LAYER_SET_KEYS,
  LAYER_SET_SOURCE_KEYS,
  LINE_KEYS,
  METADATA_KEYS,
  NETWORK_KEYS,
  NODE_KEYS,
  NOTE_KEYS,
  parseDocument,
  parseImport,
  parseText,
  SHAPE_KEYS,
  SOURCE_KEYS,
  SWITCH_KEYS,
  TEMPLATE_DEVICE_KEYS,
  TEMPLATE_KEYS,
  VIEWPORT_KEYS,
} from '@/builder/decode.js';
import { canonicalJSON } from '@/builder/digest.js';
import { addNode, SCHEMA_URI, STAMP_KEYS } from '@/builder/model.js';
import bundle from '@/builder/schema/builder-v1.schema.json';

import { sampleDocument, testId } from './fixtures.js';
import { ICON_DATA } from './png.js';

// A document that uses every presentation field a document may leave out.
function decoratedDocument() {
  const sample = sampleDocument();
  const group = addNode(sample.doc, { kind: 'group', title: 'Rack' });
  const doc = JSON.parse(JSON.stringify(group.doc));
  const find = (id) => doc.nodes.find((node) => node.id === id);

  doc.icons = { plc: { data: ICON_DATA } };
  doc.layers = [
    { id: 4, label: 'Business' },
    { id: 2, label: 'Supervisory control' },
    { id: 0, label: 'Process' },
  ];
  Object.assign(find(sample.alpha.id).device, {
    icon: 'plc',
    outlineColor: '#2f6fbf',
    fillColor: '#EEF4FB',
    hideDescription: true,
    layer: 4,
  });
  Object.assign(find(sample.sw.id).switch, {
    outlineColor: '#1f7a5a',
    fillColor: '#e8f5f0',
    layer: 0,
  });
  Object.assign(find(group.node.id).group, {
    description: 'first rack\nsecond line',
    borderStyle: 'dotted',
    iconKey: 'container',
    icon: 'plc',
    hideDescription: true,
  });
  doc.networks[0].lineStyle = 'dashed';
  doc.edges[0].lineStyle = 'dash-dot';
  doc.source = {
    kind: 'topology',
    includeTopologies: ['shared', 'plant'],
    unresolvedIncludes: ['plant'],
  };
  doc.templates = [
    {
      id: testId(),
      name: 'PLC',
      description: 'Programmable logic controller',
      device: {
        iconKey: 'server',
        icon: 'plc',
        outlineColor: '#2f6fbf',
        fillColor: '#EEF4FB',
        hideDescription: true,
        layer: 2,
        spec: {
          type: 'VirtualMachine',
          general: { hostname: 'plc', vm_type: 'kvm' },
          hardware: { os_type: 'linux', drives: [{ image: 'plc.qc2' }] },
          network: { interfaces: [{ name: 'eth0', vlan: 'EXP' }] },
        },
      },
    },
  ];

  return doc;
}

describe('strict decoding', () => {
  test('round trips a valid document', () => {
    const { doc } = sampleDocument();
    const decoded = parseDocument(JSON.parse(JSON.stringify(doc)));

    expect(decoded).toEqual(doc);
  });

  test('unknown document fields are rejected, never dropped', () => {
    const { doc } = sampleDocument();

    expect(() => decodeDocument({ ...doc, extra: true })).toThrowError(
      /unknown field/i,
    );
  });

  test('unknown node fields are rejected', () => {
    const { doc } = sampleDocument();
    const payload = JSON.parse(JSON.stringify(doc));

    payload.nodes[0].vlan = 'EXP';

    expect(() => decodeDocument(payload)).toThrowError(/unknown field/i);
  });

  test('accepts complete server source provenance', () => {
    const { doc } = sampleDocument();
    const payload = {
      ...doc,
      source: {
        kind: 'topology',
        name: 'generated',
        apiVersion: 'phenix.sandia.gov/v1',
        topology: 'base',
        importedAt: '2026-08-28T20:00:00Z',
        digest: `sha256:${'a'.repeat(64)}`,
        updatedAt: '2026-08-28T19:00:00Z',
        warnings: ['Generated layout'],
      },
    };

    expect(() => decodeDocument(payload)).not.toThrow();
  });

  test('the schema URI and revision are enforced', () => {
    const { doc } = sampleDocument();

    expect(() => decodeDocument({ ...doc, $schema: 'x' })).toThrowError(
      /schema/i,
    );
    expect(() => decodeDocument({ ...doc, revision: 2 })).toThrowError(
      /revision/i,
    );
    expect(() => decodeDocument({ ...doc, revision: undefined })).toThrowError(
      'Unsupported Builder document revision 0 (expected 1).',
    );
    expect(SCHEMA_URI).toContain('/schemas/builder/v1');
  });

  test('keeps shapes, icons and lines, and refuses unknown fields in them', () => {
    const { doc } = sampleDocument();
    const shape = addNode(doc, {
      kind: 'shape',
      shape: 'circle',
      label: 'DMZ',
      fillColor: '#eef4fb',
      borderStyle: 'dotted',
    });
    const icon = addNode(shape.doc, {
      kind: 'icon',
      iconKey: 'external',
      label: 'Internet',
    });
    const line = addNode(icon.doc, {
      kind: 'line',
      points: [
        { x: 0, y: 0 },
        { x: 160, y: 40 },
      ],
      color: '#c0392b',
      lineStyle: 'dashed',
      endArrow: true,
    });
    const payload = JSON.parse(JSON.stringify(line.doc));

    expect(parseDocument(payload)).toEqual(line.doc);

    const at = (id) => payload.nodes.findIndex((node) => node.id === id);

    payload.nodes[at(line.node.id)].line.points[1].z = 1;

    expect(() => decodeDocument(payload)).toThrowError(
      /line\.points\[1\]: unknown field "z"/,
    );

    delete payload.nodes[at(line.node.id)].line.points[1].z;
    payload.nodes[at(icon.node.id)].icon.color = '#000000';

    expect(() => decodeDocument(payload)).toThrowError(
      /\.icon: unknown field "color"/,
    );

    delete payload.nodes[at(icon.node.id)].icon.color;
    payload.nodes[at(shape.node.id)].shape.text = 'DMZ';

    expect(() => decodeDocument(payload)).toThrowError(
      /\.shape: unknown field "text"/,
    );
  });

  test('a node must carry exactly one payload', () => {
    const { doc } = sampleDocument();
    const payload = JSON.parse(JSON.stringify(doc));

    payload.nodes[0].note = { text: 'x' };

    expect(() => decodeDocument(payload)).toThrowError(/exactly one/i);

    delete payload.nodes[0].note;
    payload.nodes[0].kind = 'device';
    expect(() => decodeDocument(payload)).toThrowError(
      'nodes[0]: kind "device" does not match the "switch" payload',
    );
    delete payload.nodes[0].kind;
    expect(() => decodeDocument(payload)).toThrowError(
      'nodes[0]: kind "" does not match the "switch" payload',
    );
    delete payload.nodes[0].switch;
    expect(() => decodeDocument(payload)).toThrowError(/it carries none$/);
  });

  // The server leaves out an empty list of connection points, and a file
  // written by hand may leave out more.
  test('a document may leave out its viewport, its grid and empty lists', () => {
    const { doc } = sampleDocument();
    const payload = JSON.parse(JSON.stringify(doc));

    delete payload.viewport;
    delete payload.grid;
    delete payload.nodes[2].device.interfaces;

    expect(parseDocument(payload)).toEqual({
      ...payload,
      viewport: { x: 0, y: 0, zoom: 1 },
      grid: { enabled: true, size: 16 },
    });

    payload.nodes[2].device.interfaces = null;
    expect(parseDocument(payload).nodes[2].device.interfaces).toBeNull();
    payload.nodes[2].device.interfaces = {};
    expect(() => parseDocument(payload)).toThrowError(
      'nodes[2].device: "interfaces" must be an array',
    );
    delete payload.nodes[2].device.interfaces;

    // Not the position of a node, which validation asks for.
    delete payload.nodes[2].position;
    expect(() => parseDocument(payload)).toThrowError(
      /position values must be finite numbers/,
    );
  });

  test('keeps the draft layout and edge routes, and reads null as none', () => {
    const { doc } = sampleDocument();
    const route = [
      { x: 0, y: 0 },
      { x: 40, y: 0 },
      { x: 40, y: 30 },
    ];
    const payload = JSON.parse(JSON.stringify(doc));

    payload.layout = 'cards';
    payload.edges[0].route = route;

    const decoded = parseDocument(payload);

    expect(decoded.layout).toBe('cards');
    expect(decoded.edges[0].route).toEqual(route);

    payload.layout = null;
    payload.edges[0].route = null;

    const cleared = parseDocument(payload);

    expect('layout' in cleared).toBe(false);
    expect('route' in cleared.edges[0]).toBe(false);

    payload.edges[0].route = [{ x: 0, y: 0, z: 1 }, route[1]];

    expect(() => decodeDocument(payload)).toThrowError(
      /edges\[0\]\.route\[0\]: unknown field "z"/,
    );
  });

  // Go refuses keys its Document struct lacks and JS keys DOCUMENT_KEYS lacks,
  // so both must match the schema bundle generated from the server.
  test('the document keys are the root properties of the schema bundle', () => {
    expect([...DOCUMENT_KEYS].sort()).toEqual(
      Object.keys(bundle.properties).sort(),
    );
  });

  // The same holds for every object in a document: a test on the server
  // holds each definition of the bundle to the fields of its Go type.
  test.each([
    ['metadata', METADATA_KEYS],
    ['node', NODE_KEYS],
    ['device', DEVICE_KEYS],
    ['interfaceHandle', HANDLE_KEYS],
    ['switch', SWITCH_KEYS],
    ['note', NOTE_KEYS],
    ['group', GROUP_KEYS],
    ['shape', SHAPE_KEYS],
    ['iconNode', ICON_NODE_KEYS],
    ['line', LINE_KEYS],
    ['network', NETWORK_KEYS],
    ['edge', EDGE_KEYS],
    ['viewport', VIEWPORT_KEYS],
    ['grid', GRID_KEYS],
    ['source', SOURCE_KEYS],
    ['template', TEMPLATE_KEYS],
    ['templateDevice', TEMPLATE_DEVICE_KEYS],
    ['layer', LAYER_KEYS],
    ['layerSet', LAYER_SET_KEYS],
    ['layerSetSource', LAYER_SET_SOURCE_KEYS],
    ['icon', ICON_ENTRY_KEYS],
  ])('the %s keys are the properties of its definition', (name, keys) => {
    expect([...keys].sort()).toEqual(
      Object.keys(bundle.$defs[name].properties).sort(),
    );
  });

  // The server decodes scenarios as a list of text: anything else is no
  // document, and a null entry is an empty name, which validation refuses.
  test('scenarios are a list of names', () => {
    const { doc } = sampleDocument();

    for (const scenarios of ['plant-ntp', { name: 'plant-ntp' }, [1], [{}]]) {
      expect(() => decodeDocument({ ...doc, scenarios })).toThrowError(
        /"scenarios" must be an array of scenario names/,
      );
    }

    expect(
      decodeDocument({ ...doc, scenarios: ['plant-ntp'] }).scenarios,
    ).toEqual(['plant-ntp']);
    expect(() => parseDocument({ ...doc, scenarios: [null] })).toThrowError(
      /a scenario needs a name/,
    );
  });

  // A template fills in a device, so a key added to devices is one of a
  // template's device too, but for what a device has of its own.
  test('a template device has the keys of a device, less its own', () => {
    expect([...TEMPLATE_DEVICE_KEYS]).toEqual([
      'iconKey',
      'icon',
      'iconSize',
      'outlineColor',
      'fillColor',
      'hideDescription',
      'layer',
      'spec',
    ]);
    expect(
      [...DEVICE_KEYS].filter((key) => !TEMPLATE_DEVICE_KEYS.has(key)),
    ).toEqual(['hostname', 'interfaces', 'includedFrom']);
  });

  test('keeps every presentation field', () => {
    const doc = decoratedDocument();
    const decoded = parseDocument(JSON.parse(JSON.stringify(doc)));

    expect(decoded).toEqual(doc);
    expect(JSON.stringify(decoded)).toBe(JSON.stringify(doc));
  });

  // A document that uses none of them gains no key, so it is saved as it
  // was, with the digest it had.
  test('adds no presentation field to a document without one', () => {
    const { doc } = sampleDocument();
    const text = JSON.stringify(parseDocument(JSON.parse(JSON.stringify(doc))));

    expect(text).toBe(JSON.stringify(doc));

    for (const key of [
      'templates',
      'icons',
      'icon',
      'iconSize',
      'outlineColor',
      'fillColor',
      'borderStyle',
      'lineStyle',
      'unresolvedIncludes',
      'layers',
      'layer',
    ]) {
      expect(text, key).not.toContain(`"${key}"`);
    }
  });

  test('reads null templates, icons and sound as none, and keeps empty templates and icons', () => {
    const { doc } = sampleDocument();
    const none = parseDocument({
      ...doc,
      templates: null,
      icons: null,
      sound: null,
    });

    expect('templates' in none).toBe(false);
    expect('icons' in none).toBe(false);
    expect('sound' in none).toBe(false);

    const empty = parseDocument({ ...doc, templates: [], icons: {} });

    expect(empty.templates).toEqual([]);
    expect(empty.icons).toEqual({});
  });

  // The server decodes layers as a list of objects of an ID and a label.
  // An ID that is not an integer is a validation issue (see the corpus).
  test('layers of the wrong shape are refused, and null layers are none', () => {
    const doc = decoratedDocument();
    const refused = (change) => () => decodeDocument({ ...doc, ...change });

    expect(refused({ layers: { id: 1, label: 'Control' } })).toThrowError(
      'document: "layers" must be an array of layers',
    );
    expect(refused({ layers: ['Control'] })).toThrowError(
      'layers[0]: expected an object',
    );
    expect(refused({ layers: [{ id: 1, label: 7 }] })).toThrowError(
      'document: "layers[0].label" must be text',
    );
    expect('layers' in decodeDocument({ ...doc, layers: null })).toBe(false);
    expect(() =>
      parseDocument({ ...doc, layers: [{ id: 1, label: null }] }),
    ).toThrowError(/a layer needs a label/);
  });

  test('templates and icons of the wrong shape are refused', () => {
    const doc = decoratedDocument();
    const [template] = doc.templates;
    const refused = (change) => () => decodeDocument({ ...doc, ...change });

    expect(refused({ templates: { 0: template } })).toThrowError(
      'document: "templates" must be an array',
    );
    expect(refused({ templates: ['PLC'] })).toThrowError(
      'templates[0]: expected an object',
    );
    expect(refused({ templates: [{ ...template, hint: 'x' }] })).toThrowError(
      'templates[0]: unknown field "hint"',
    );
    expect(
      refused({ templates: [{ ...template, device: 'server' }] }),
    ).toThrowError('templates[0].device: expected an object');

    // A template fills in a device, and has none of a device's own fields.
    for (const key of ['hostname', 'interfaces', 'includedFrom', 'label']) {
      expect(
        refused({
          templates: [
            template,
            { ...template, device: { ...template.device, [key]: 'x' } },
          ],
        }),
        key,
      ).toThrowError(`templates[1].device: unknown field "${key}"`);
    }

    expect(refused({ icons: [] })).toThrowError(
      'document: "icons" must be an object',
    );
    expect(refused({ icons: 'x' })).toThrowError(
      'document: "icons" must be an object',
    );
    // An entry is named by the icon's name, its key.
    expect(refused({ icons: { plc: ICON_DATA } })).toThrowError(
      'icons.plc: expected an object',
    );
    expect(
      refused({
        icons: { plc: { data: ICON_DATA, type: 'image/svg+xml' } },
      }),
    ).toThrowError('icons.plc: unknown field "type"');
    // An icon's name is its key: an entry holds its data alone.
    expect(
      refused({ icons: { plc: { name: 'plc', data: ICON_DATA } } }),
    ).toThrowError('icons.plc: unknown field "name"');
  });

  // What the server's decoder lists as issues too is refused with the same
  // issue: its code, its path and its words (decodeIssues in decode.go).
  test('refusals the server lists as issues carry the issue', () => {
    const doc = decoratedDocument();
    const switchAt = doc.nodes.findIndex((node) => node.kind === 'switch');
    const issueOf = (value) => {
      try {
        decodeDocument(value);
      } catch (error) {
        return error.issues.map(({ code, path, message, severity }) => ({
          code,
          path,
          message,
          severity,
        }));
      }

      return 'accepted';
    };
    // The document with a key of its switch's payload set to value.
    const withSwitch = (key, value) => {
      const payload = JSON.parse(JSON.stringify(doc));

      payload.nodes[switchAt].switch[key] = value;

      return payload;
    };

    expect(issueOf({ ...doc, author: 'alice' })).toEqual([
      {
        code: 'document.field.unknown',
        path: 'author',
        message: 'unknown field "author"',
        severity: 'error',
      },
    ]);
    expect(
      issueOf({ ...doc, metadata: { ...doc.metadata, author: 'alice' } }),
    ).toEqual([
      {
        code: 'document.field.unknown',
        path: 'metadata.author',
        message: 'unknown field "author"',
        severity: 'error',
      },
    ]);
    expect(issueOf(withSwitch('color2', '#fff'))).toEqual([
      {
        code: 'document.field.unknown',
        path: `nodes[${switchAt}].switch.color2`,
        message: 'unknown field "color2"',
        severity: 'error',
      },
    ]);
    expect(
      issueOf({ ...doc, icons: { plc: { data: ICON_DATA, type: 'png' } } }),
    ).toEqual([
      {
        code: 'document.field.unknown',
        path: 'icons.plc.type',
        message: 'unknown field "type"',
        severity: 'error',
      },
    ]);
    expect(issueOf({ ...doc, metadata: [] })).toEqual([
      {
        code: 'metadata.not-object',
        path: 'metadata',
        message: 'metadata must be an object',
        severity: 'error',
      },
    ]);
    expect(
      issueOf({ ...doc, metadata: { ...doc.metadata, notes: 'x' } }),
    ).toEqual([
      {
        code: 'metadata.notes.not-list',
        path: 'metadata.notes',
        message: 'notes must be a list of text',
        severity: 'error',
      },
    ]);
    expect(issueOf({ ...doc, edges: 'none' })).toEqual([
      {
        code: 'document.list.missing',
        path: 'edges',
        message: 'edges must be an array',
        severity: 'error',
      },
    ]);
    expect(issueOf({ ...doc, templates: {} })).toEqual([
      {
        code: 'template.list.not-list',
        path: 'templates',
        message: 'templates must be a list of templates',
        severity: 'error',
      },
    ]);
    expect(issueOf({ ...doc, icons: [] })).toEqual([
      {
        code: 'icon.list.not-object',
        path: 'icons',
        message: 'custom icons must be an object of icons by name',
        severity: 'error',
      },
    ]);
    // What the server's decoder refuses with its own words is no issue.
    expect(issueOf({ ...doc, viewport: 5 })).toEqual([]);
  });

  test('unknown fields beside the presentation fields are refused', () => {
    const doc = decoratedDocument();
    const withKey = (pick) => {
      const payload = JSON.parse(JSON.stringify(doc));

      pick(payload).color2 = '#fff';

      return () => decodeDocument(payload);
    };

    expect(
      withKey((d) => d.nodes.find((n) => n.kind === 'switch').switch),
    ).toThrowError(/switch: unknown field "color2"/);
    expect(
      withKey((d) => d.nodes.find((n) => n.kind === 'group').group),
    ).toThrowError(/group: unknown field "color2"/);
    expect(withKey((d) => d.networks[0])).toThrowError(
      'networks[0]: unknown field "color2"',
    );
    expect(withKey((d) => d.edges[0])).toThrowError(
      'edges[0]: unknown field "color2"',
    );
    expect(withKey((d) => d.source)).toThrowError(
      'source: unknown field "color2"',
    );
  });

  test('accepts who made and last saved the document, and reads null as none', () => {
    const { doc } = sampleDocument();
    const stamp = {
      createdBy: 'alice',
      createdAt: '2026-10-01T15:04:05Z',
      updatedBy: 'bob@example.com',
      updatedAt: '2026-10-01T16:10:00Z',
    };
    const withMetadata = (fields) => ({
      ...doc,
      metadata: { ...doc.metadata, ...fields },
    });
    const decoded = parseDocument(withMetadata(stamp));

    expect(decoded.metadata).toMatchObject(stamp);

    const none = parseDocument(
      withMetadata({
        createdBy: null,
        createdAt: null,
        updatedBy: null,
        updatedAt: null,
        notes: null,
      }),
    );

    expect(STAMP_KEYS.some((key) => key in none.metadata)).toBe(false);
    expect('notes' in none.metadata).toBe(false);
    // A key near one of them is still unknown.
    expect(() =>
      decodeDocument(withMetadata({ updatedby: 'bob' })),
    ).toThrowError(/metadata: unknown field "updatedby"/);
  });

  test('metadata and notes of the wrong shape are refused', () => {
    const { doc } = sampleDocument();

    expect(() => decodeDocument({ ...doc, metadata: 'x' })).toThrowError(
      'document: "metadata" must be an object',
    );
    expect(() => decodeDocument({ ...doc, metadata: [] })).toThrowError(
      'document: "metadata" must be an object',
    );
    expect(() =>
      decodeDocument({ ...doc, metadata: { ...doc.metadata, notes: 'x' } }),
    ).toThrowError('document: "metadata.notes" must be an array');

    // Left out, the metadata is empty, as Go decodes it, and the document
    // is refused for the id it lacks.
    const { metadata, ...bare } = doc;

    expect(metadata.id).toBeTruthy();
    expect(decodeDocument(bare).metadata).toEqual({});
    expect(() => parseDocument(bare)).toThrowError(
      'metadata.id: a document needs an ID',
    );
  });
});

describe('parseImport', () => {
  test('accepts JSON and YAML builder documents', () => {
    const { doc } = sampleDocument();
    const json = parseImport(JSON.stringify(doc));

    expect(json.ok).toBe(true);
    expect(json.document.metadata.id).toBe(doc.metadata.id);

    const yaml = parseImport(
      `$schema: ${doc.$schema}\nrevision: 1\nmetadata: {id: ${doc.metadata.id}}\nnodes: []\nnetworks: []\nedges: []\nviewport: {x: 0, y: 0, zoom: 1}\ngrid: {enabled: true, size: 16}\n`,
    );

    expect(yaml.ok).toBe(true);
    expect(yaml.document.grid).toEqual({ enabled: true, size: 16 });
  });

  test('refuses phenix Topology and Experiment configs with guidance', () => {
    const result = parseImport(
      JSON.stringify({ kind: 'Topology', metadata: { name: 'x' } }),
    );

    expect(result.ok).toBe(false);
    expect(result.code).toBe('unsupported-kind');
    // Import on the drafts page is what converts them.
    expect(result.error).toMatch(/\bSelect Import on the Drafts page\b/);
    expect(result.error).toMatch(/^A Topology config is not/);

    // The article follows the kind.
    expect(
      parseImport(JSON.stringify({ kind: 'Experiment', metadata: {} })).error,
    ).toMatch(/^An Experiment config is not a Builder document\./);
    expect(
      parseImport('kind: Topology\n', { as: 'raw', expectedKind: 'Experiment' })
        .error,
    ).toBe('The document must be an Experiment config, not Topology.');
  });

  test('reports invalid documents instead of repairing them', () => {
    const { doc } = sampleDocument();
    const payload = JSON.parse(JSON.stringify(doc));

    payload.edges[0].networkId = 'missing';

    const result = parseImport(JSON.stringify(payload));

    expect(result.ok).toBe(false);
    expect(result.issues.length).toBeGreaterThan(0);
  });

  test('empty and unparsable input is named', () => {
    expect(parseImport('').code).toBe('empty');
    expect(parseImport('  ').code).toBe('empty');
    expect(parseImport('{"a": ').code).toBe('parse');
  });

  test('raw mode returns the parsed value for scenario uploads', () => {
    const result = parseImport(
      'apiVersion: phenix.sandia.gov/v1\nkind: Scenario\n',
      {
        as: 'raw',
      },
    );

    expect(result.ok).toBe(true);
    expect(result.value.kind).toBe('Scenario');
  });

  test('YAML imports stay JSON-compatible', () => {
    const result = parseImport('created: 2026-08-28T12:00:00Z\n', {
      as: 'raw',
    });

    expect(result.ok).toBe(true);
    expect(result.value.created).toBe('2026-08-28T12:00:00Z');
  });

  // Nine levels of ten aliases, in under 1 KB, expand to a billion values. An
  // asterisk that is not an alias is kept.
  test('YAML aliases are refused before they expand', () => {
    const bomb = [
      'l0: &l0 x',
      ...Array.from(
        { length: 9 },
        (_, i) => `l${i + 1}: &l${i + 1} [${Array(10).fill(`*l${i}`).join()}]`,
      ),
    ].join('\n');

    expect(bomb.length).toBeLessThan(1024);
    expect(parseImport(bomb, { as: 'raw' })).toMatchObject({
      ok: false,
      code: 'aliases',
      error: expect.stringMatching(
        /^YAML aliases \(\*name\) are not supported\./,
      ),
    });
    expect(parseImport('a: &a 1\nb: *a\n', { as: 'raw' }).code).toBe('aliases');
    expect(
      parseImport("a: &a [1]\nb: 'a *b'\nc: run *nix\nd: |\n  *e\n# *f\n", {
        as: 'raw',
      }),
    ).toEqual({
      ok: true,
      value: { a: [1], b: 'a *b', c: 'run *nix', d: '*e\n' },
    });
  });

  test('imports enforce size and expected config kind', () => {
    expect(parseImport('12345', { as: 'raw', maxBytes: 4 }).code).toBe(
      'too-large',
    );
    expect(
      parseImport('kind: Topology\n', {
        as: 'raw',
        expectedKind: 'Scenario',
      }).code,
    ).toBe('unsupported-kind');
    expect(
      parseImport('spec: {}\n', { as: 'raw', expectedKind: 'Scenario' }).error,
    ).toBe('The document must be a Scenario config, not an untyped object.');
  });
});

describe('text that a value was written as reads back as that value', () => {
  // Strings that YAML could take for something else, or must quote.
  const tricky = fc.oneof(
    fc.constantFrom(
      'yes',
      'no',
      'null',
      '~',
      '<<',
      '0x1F',
      '1_000',
      '.inf',
      '.nan',
      '1e3',
      '2001-12-14',
      '12:30:45',
      '',
      '{}',
      '[]',
      'x\n',
      ' x ',
      '\u0085',
      '\u0000',
      '\u0007',
      '\t',
      '\u001b',
      '\u007f',
    ),
    fc.stringMatching(/^[0-9a-fA-FxXoOeE_.+:-]{1,8}$/),
  );
  // Past 80 columns: printable text that YAML folds (>) or keeps (|), or
  // text with control characters that it quotes.
  const word = fc.stringMatching(/^[a-zA-Z0-9:#'",.{}[\]&*!|>%@-]{1,12}$/);
  const breaks = fc.constantFrom('', ' ', '\n', ' \n ', 'yes', '- x');
  const textOf = (...parts) =>
    fc
      .array(fc.oneof(...parts), { minLength: 30, maxLength: 80 })
      .map((words) => words.join(' '));
  const long = fc.oneof(
    textOf(word, word, breaks),
    textOf(word, breaks, tricky, fc.string()),
  );
  const value = fc.dictionary(
    tricky,
    fc.oneof(
      tricky,
      long,
      fc.integer(),
      fc.double({ noNaN: true, noDefaultInfinity: true }),
      fc.boolean(),
      fc.constant(null),
      fc.array(fc.oneof(tricky, long), { maxLength: 3 }),
      fc.dictionary(tricky, tricky, { maxKeys: 3 }),
    ),
  );

  test('as YAML', () => {
    fc.assert(
      fc.property(value, (v) => {
        // The options of toYAMLString (exporters.js), which loads the app store.
        const text = YAML.dump(v, { noRefs: true, sortKeys: false });

        expect(canonicalJSON(parseText(text))).toBe(canonicalJSON(v));
      }),
      { numRuns: 300 },
    );
  });

  test('as pretty printed JSON', () => {
    fc.assert(
      fc.property(value, (v) => {
        const text = `${JSON.stringify(v, null, 2)}\n`;

        expect(canonicalJSON(parseText(text))).toBe(canonicalJSON(v));
      }),
      { numRuns: 300 },
    );
  });
});
