import { afterEach, describe, expect, test, vi } from 'vitest';
import YAML from 'js-yaml';

import {
  computeExportViewport,
  describeTopologyExport,
  documentBounds,
  downloadDocument,
  exportCopy,
  exportFileName,
  exportImage,
  IMAGE_PADDING,
  imagePixelRatio,
  inlineSvgPaint,
  MAX_IMAGE_SIZE,
  pictureIconNote,
  saveText,
  saveTopologyYAML,
  toJSONString,
  toYAMLString,
} from '@/builder/exporters.js';
import { parseDocument, parseText } from '@/builder/decode.js';
import { lastModified, toGEXF } from '@/builder/gexf.js';
import { MAX_DOCUMENT_ICONS } from '@/builder/icons.js';
import {
  addNetwork,
  addNode,
  connect,
  createDocument,
  groupNodes,
  setDiagramNotes,
  setDocumentInfo,
  updateEdge,
  updateNetwork,
  updateNode,
  withStamp,
} from '@/builder/model.js';

import { sampleDocument } from './fixtures.js';
import { base64Of, ICON_DATA, png } from './png.js';
import { childOf, parseXML } from './xmlReader.js';

// Stand-ins for the canvas's elements (no DOM here): enough of Element for
// the image helpers' selectors (classes, `[id]`, `[name="value"]`, `svg *`).
const fakeDocument = {
  createElement: (tag) => fakeElement(tag),
  defaultView: { getComputedStyle: (element) => computedStyle(element) },
};

function fakeElement(
  tag,
  classes = '',
  { id = null, attributes = {}, children = [] } = {},
) {
  const element = {
    tag,
    classes: new Set(classes.split(' ').filter(Boolean)),
    id,
    attributes: { ...attributes },
    inline: {},
    parent: null,
    children: [],
    ownerDocument: fakeDocument,
    classList: {
      remove: (...names) =>
        names.forEach((name) => element.classes.delete(name)),
    },
    style: {
      setProperty: (name, value) => {
        element.inline[name] = value;
      },
    },
    setAttribute: (name, value) => {
      element.attributes[name] = value;
    },
    getAttribute: (name) =>
      name === 'id' ? element.id : (element.attributes[name] ?? null),
    removeAttribute: (name) => {
      if (name === 'id') {
        element.id = null;
      }
      delete element.attributes[name];
    },
    matches: (selector) =>
      selector.split(',').some((part) => {
        const name = part.trim();

        if (name === '[id]') {
          return element.id !== null;
        }
        const attribute = name.match(/^\[([\w-]+)="([^"]*)"\]$/);
        if (attribute) {
          return element.attributes[attribute[1]] === attribute[2];
        }
        if (name === 'svg *') {
          return ancestors(element).some((up) => up.tag === 'svg');
        }

        return element.classes.has(name.slice(1));
      }),
    querySelectorAll: (selector) =>
      descendants(element).filter((item) => item.matches(selector)),
    remove: () => {
      element.parent.children.splice(
        element.parent.children.indexOf(element),
        1,
      );
      element.parent = null;
    },
    after: (sibling) => {
      const siblings = element.parent.children;

      siblings.splice(siblings.indexOf(element) + 1, 0, sibling);
      sibling.parent = element.parent;
    },
    append: (child) => {
      element.children.push(child);
      child.parent = element;
    },
    cloneNode: () =>
      fakeElement(tag, [...element.classes].join(' '), {
        id: element.id,
        attributes: element.attributes,
        children: element.children.map((child) => child.cloneNode(true)),
      }),
  };

  for (const child of children) {
    element.children.push(child);
    child.parent = element;
  }

  return element;
}

function descendants(element) {
  return element.children.flatMap((child) => [child, ...descendants(child)]);
}

function ancestors(element) {
  return element.parent ? [element.parent, ...ancestors(element.parent)] : [];
}

function find(root, className) {
  return descendants(root).find((item) => item.classes.has(className));
}

// What builder.css gives a connection line: its network's colour, and a
// wider stroke while it is selected.
function computedStyle(element) {
  const values = element.classes.has('builder-edge--network-1')
    ? {
        stroke: 'rgb(138, 83, 0)',
        'stroke-width': element.classes.has('is-selected') ? '4px' : '2px',
        'stroke-dasharray': '8px, 4px',
      }
    : {};

  return { getPropertyValue: (name) => values[name] ?? '' };
}

// Vue Flow's pane with a selected device (and handles) and a selected
// connection as NetworkEdge draws it, with its label.
function fakeCanvas() {
  const pane = fakeElement('div', 'vue-flow__transformationpane', {
    children: [
      fakeElement('svg', 'vue-flow__edges', {
        children: [
          fakeElement('g', 'vue-flow__edge selected', {
            attributes: {
              role: 'button',
              tabIndex: '0',
              'aria-pressed': 'true',
              'aria-describedby': 'builder-edge-hint',
            },
            children: [
              fakeElement('path', 'builder-edge__hit'),
              fakeElement('path', 'builder-edge__focus'),
              fakeElement(
                'path',
                'builder-edge builder-edge--network-1 is-selected',
                { id: 'edge-1' },
              ),
            ],
          }),
        ],
      }),
      fakeElement('div', 'builder-edge__label is-selected', {
        children: [fakeElement('span', 'builder-edge__issue')],
      }),
      fakeElement('div', 'builder-edge__issue builder-edge__issue--alone'),
      fakeElement('span', 'builder-edge__issue-text', {
        id: 'builder-edge-issues-edge-1',
      }),
      fakeElement('div', 'vue-flow__node selected', {
        attributes: {
          role: 'button',
          tabindex: '0',
          'aria-pressed': 'true',
          'aria-describedby': 'builder-node-hint',
        },
        children: [
          fakeElement('div', 'builder-node builder-node--device is-selected', {
            children: [
              fakeElement('div', 'vue-flow__handle builder-handle'),
              fakeElement(
                'div',
                'vue-flow__handle builder-handle builder-handle--new',
              ),
              fakeElement('span', 'builder-node__issue'),
              fakeElement('span', 'builder-node__issue-text'),
              fakeElement('span', 'builder-node__info', {
                id: 'builder-node-info-1',
              }),
            ],
          }),
        ],
      }),
    ],
  });
  const parent = fakeElement('div', 'vue-flow__pane', { children: [pane] });

  return { pane, parent };
}

describe('document download', () => {
  test('a JSON download reads back unchanged', () => {
    const { doc } = sampleDocument();
    const text = toJSONString(doc);

    expect(parseDocument(JSON.parse(text))).toEqual(doc);
  });

  test('a YAML download reads back unchanged', () => {
    const { doc } = sampleDocument();

    expect(parseDocument(YAML.load(toYAMLString(doc)))).toEqual(doc);
  });

  test('a long description reads back from either download as it was, keys in order', () => {
    const { doc: sample } = sampleDocument();
    const description = `${'A line of words past the fold: yes, # and - too. '.repeat(4)}\n\n${'Then more. '.repeat(12)}`;
    const doc = { ...sample, metadata: { ...sample.metadata, description } };
    const yaml = toYAMLString(doc);

    expect(yaml).toContain('description: >-\n');
    for (const text of [yaml, toJSONString(doc)]) {
      expect(JSON.stringify(parseText(text))).toBe(JSON.stringify(doc));
      expect(parseDocument(parseText(text))).toEqual(doc);
    }
  });

  // The creation and save stamps sit in the metadata, where the server's own
  // encoding has them.
  test('downloads hold who made and last saved the diagram in its metadata, after the description', () => {
    const stamp = {
      createdBy: 'alice',
      createdAt: '2026-10-01T15:04:05Z',
      updatedBy: 'bob',
      updatedAt: '2026-10-01T16:10:00Z',
    };
    const doc = withStamp(
      setDiagramNotes(sampleDocument().doc, ['Snapshot first.']),
      stamp,
    );
    const json = toJSONString(doc);
    const header = Object.keys(JSON.parse(json)).slice(0, 4);
    const expected = ['$schema', 'revision', 'metadata', 'nodes'];
    const metadataKeys = [
      'id',
      'name',
      'description',
      'createdBy',
      'createdAt',
      'updatedBy',
      'updatedAt',
      'notes',
    ];

    expect(header).toEqual(expected);
    expect(Object.keys(JSON.parse(json).metadata)).toEqual(metadataKeys);
    expect(JSON.parse(json).metadata).toMatchObject(stamp);
    expect(parseDocument(JSON.parse(json))).toEqual(doc);

    // YAML keeps the order too, and its times read back as the same text,
    // not as dates: the Builder reads YAML without that type.
    const yaml = toYAMLString(doc);
    const read = YAML.load(yaml, { schema: YAML.JSON_SCHEMA });

    expect(Object.keys(read).slice(0, 4)).toEqual(expected);
    expect(Object.keys(read.metadata)).toEqual(metadataKeys);
    expect(read.metadata).toMatchObject(stamp);
    expect(parseDocument(read)).toEqual(doc);
    expect(yaml.indexOf('description:')).toBeLessThan(
      yaml.indexOf('createdBy:'),
    );
    expect(yaml.indexOf('updatedAt:')).toBeLessThan(yaml.indexOf('nodes:'));

    // A diagram stored before the server kept them downloads without them.
    expect(toJSONString(sampleDocument().doc)).not.toContain('"createdBy"');
  });

  test('file names are filesystem safe, and follow the diagram name', () => {
    expect(exportFileName({ metadata: { name: 'My Topology!' } }, 'json')).toBe(
      'my-topology.json',
    );
    expect(exportFileName({}, 'png')).toBe('topology.png');
    // A name with no character that a file name keeps.
    expect(exportFileName({ metadata: { name: '发电厂' } }, 'png')).toBe(
      'topology.png',
    );
    // The name is the metadata's: one at the root is no document's.
    expect(exportFileName({ name: 'Root' }, 'png')).toBe('topology.png');
  });
});

// A Builder JSON or YAML download carries the custom icons the diagram uses
// (see downloadDocument), so the file stands on its own.
describe('the custom icons a Builder file carries', () => {
  // An icon library holding these icons, which it finds by name ignoring
  // case, as the Builder's does.
  const libraryOf = (icons) => ({
    lookup: (name) =>
      icons.find((icon) => icon.name.toLowerCase() === name.toLowerCase()) ||
      null,
  });
  const OWN = base64Of(png(2, 2, [1, 2, 3, 255]));

  // A document of devices, the nth naming the nth of `names`.
  function devicesNaming(names) {
    let doc = createDocument({ id: 'icons', name: 'Icons' });

    names.forEach((name, index) => {
      const added = addNode(doc, {
        kind: 'device',
        hostname: `host-${index}`,
        position: { x: index * 200, y: 0 },
      });

      doc = updateNode(added.doc, added.node.id, { device: { icon: name } });
    });

    return doc;
  }

  test('carries every icon its nodes name: its own copy, else the library’s', () => {
    const doc = {
      ...devicesNaming(['plc', 'HMI']),
      icons: { HMI: { data: OWN }, unused: { data: OWN } },
    };
    const { doc: carried, note } = downloadDocument(
      doc,
      libraryOf([
        { name: 'PLC', data: ICON_DATA },
        { name: 'hmi', data: ICON_DATA },
      ]),
    );

    // Keyed by the name the nodes use. The copy the diagram carries wins,
    // and one nothing names is left out.
    expect(carried.icons).toEqual({
      plc: { data: ICON_DATA },
      HMI: { data: OWN },
    });
    expect(note).toBe('');
    expect(carried.nodes).toBe(doc.nodes);
    // The diagram itself is not changed.
    expect(Object.keys(doc.icons)).toEqual(['HMI', 'unused']);
  });

  test('says which icons neither the diagram nor the library has, and carries none of them', () => {
    const one = downloadDocument(devicesNaming(['plc']), libraryOf([]));

    expect(one.doc).not.toHaveProperty('icons');
    expect(one.note).toBe(
      "It does not carry the custom icon plc, because the server's icon library does not have it. Nodes that use it show their built-in icon.",
    );

    // Without a library, only the diagram's own copies are carried.
    const two = downloadDocument({
      ...devicesNaming(['plc', 'hmi', 'valve']),
      icons: { valve: { data: OWN } },
    });

    expect(two.doc.icons).toEqual({ valve: { data: OWN } });
    expect(two.note).toBe(
      "It does not carry the custom icons plc and hmi, because the server's icon library does not have them. Nodes that use them show their built-in icon.",
    );
  });

  // A PNG or SVG draws the icons as the canvas does. An icon the library
  // lists whose image was not read is missing from the picture.
  test('a picture says which icons it draws without their images', () => {
    const library = libraryOf([
      { name: 'plc', data: ICON_DATA },
      { name: 'hmi', id: 'h1' },
      { name: 'valve', id: 'v1' },
    ]);
    const doc = devicesNaming(['plc', 'hmi', 'gone']);

    expect(pictureIconNote(doc, library)).toBe(
      'Could not read the image of the custom icon hmi, so the picture does not show it. Try again later.',
    );
    // The diagram's own copy is drawn.
    expect(
      pictureIconNote({ ...doc, icons: { hmi: { data: OWN } } }, library),
    ).toBe('');

    const withIconNode = {
      ...doc,
      nodes: [
        ...doc.nodes,
        { id: 'n9', kind: 'icon', icon: { icon: 'valve' } },
      ],
    };

    expect(pictureIconNote(withIconNode, library)).toBe(
      'Could not read the images of the custom icons hmi and valve, so the picture does not show them. Try again later.',
    );
    // Without node icons, only icon nodes draw theirs.
    expect(
      pictureIconNote(withIconNode, library, { showNodeIcons: false }),
    ).toBe(
      'Could not read the image of the custom icon valve, so the picture does not show it. Try again later.',
    );
    expect(pictureIconNote(doc, library, { showNodeIcons: false })).toBe('');
    // A draw.io download names the file.
    expect(pictureIconNote(doc, library, { subject: 'file' })).toBe(
      'Could not read the image of the custom icon hmi, so the file does not show it. Try again later.',
    );
  });

  test(`carries at most ${MAX_DOCUMENT_ICONS} icons, and says which it left out`, () => {
    const names = Array.from(
      { length: MAX_DOCUMENT_ICONS + 2 },
      (_, index) => `icon-${String(index).padStart(2, '0')}`,
    );
    const library = libraryOf(names.map((name) => ({ name, data: ICON_DATA })));
    const { doc, note } = downloadDocument(
      devicesNaming([...names, 'gone']),
      library,
    );
    const [first, second] = names.slice(MAX_DOCUMENT_ICONS);

    expect(Object.keys(doc.icons)).toEqual(names.slice(0, MAX_DOCUMENT_ICONS));
    expect(note).toBe(
      "It does not carry the custom icon gone, because the server's icon library does not have it. Nodes that use it show their built-in icon. " +
        `It carries at most ${MAX_DOCUMENT_ICONS} custom icons, so it does not carry ${first} and ${second}.`,
    );
  });
});

describe('image geometry', () => {
  test('bounds cover every node, not the visible viewport', () => {
    const { doc } = sampleDocument();
    const bounds = documentBounds(doc);
    const xs = doc.nodes.map((node) => node.position.x);

    expect(bounds.x).toBeLessThanOrEqual(Math.min(...xs) - IMAGE_PADDING + 1);
    expect(bounds.width).toBeGreaterThan(0);
    expect(bounds.height).toBeGreaterThan(0);
  });

  test('an empty document still gives a usable canvas', () => {
    expect(documentBounds({ nodes: [] })).toEqual({
      x: 0,
      y: 0,
      width: 320,
      height: 240,
    });
  });

  test('the viewport transform fits the bounds', () => {
    const viewport = computeExportViewport({
      x: -100,
      y: -50,
      width: 800,
      height: 400,
    });

    expect(viewport.zoom).toBeLessThanOrEqual(2);
    expect(viewport.transform).toContain('scale(');
    expect(viewport.x).toBe(100 * viewport.zoom);
  });

  test('large diagrams are scaled down rather than clipped', () => {
    const viewport = computeExportViewport(
      { x: 0, y: 0, width: 20000, height: 400 },
      { maxWidth: 4096 },
    );

    expect(viewport.width).toBeLessThanOrEqual(4096);
    expect(viewport.zoom).toBeLessThan(1);
  });

  // An image zooms out past the canvas's 0.2, which would make bounds over
  // 20,480 pixels larger than the largest size.
  test('an image is never larger than the largest size, however large the diagram', () => {
    expect(MAX_IMAGE_SIZE).toBe(4096);

    for (const [width, height] of [
      [50000, 25000],
      [30000, 30000],
      [25000, 50000],
      [20481, 300],
      [1e7, 1e7],
      [1e8, 2.5e7],
    ]) {
      const viewport = computeExportViewport({ x: 0, y: 0, width, height });
      const label = `${width} x ${height}`;

      expect(viewport.width, label).toBeLessThanOrEqual(MAX_IMAGE_SIZE);
      expect(viewport.height, label).toBeLessThanOrEqual(MAX_IMAGE_SIZE);
      expect(viewport.zoom, label).toBeGreaterThan(0);
      // The whole diagram fits (to rounding), and each side is its side of
      // the bounds at the one zoom, to the whole pixel.
      expect(width * viewport.zoom, label).toBeLessThanOrEqual(
        viewport.width + 1e-6,
      );
      expect(height * viewport.zoom, label).toBeLessThanOrEqual(
        viewport.height + 1e-6,
      );
      expect(viewport.width - width * viewport.zoom, label).toBeLessThan(1);
      expect(viewport.height - height * viewport.zoom, label).toBeLessThan(1);
    }

    // Bounds 4,096,000 pixels across or more are drawn below a zoom of
    // 0.001, as small as the fit makes them.
    const huge = computeExportViewport({ x: 0, y: 0, width: 1e7, height: 1e7 });

    expect(huge.zoom).toBeCloseTo(MAX_IMAGE_SIZE / 1e7, 15);
    expect(huge).toMatchObject({ width: 4096, height: 4096 });

    const flat = computeExportViewport({
      x: 0,
      y: 0,
      width: 1e8,
      height: 2.5e7,
    });

    expect(flat.width).toBe(4096);
    expect(Math.abs(flat.height - 1024)).toBeLessThanOrEqual(1);

    const wide = computeExportViewport({
      x: 0,
      y: 0,
      width: 50000,
      height: 25000,
    });

    expect(wide.zoom).toBeLessThan(0.2);
    expect(wide.width).toBe(4096);
    // The aspect is kept, to the pixel.
    expect(Math.abs(wide.height - 2048)).toBeLessThanOrEqual(1);

    const square = computeExportViewport({
      x: 0,
      y: 0,
      width: 30000,
      height: 30000,
    });

    expect(square.width).toBe(4096);
    expect(square.height).toBe(4096);

    // A smaller largest size holds as well.
    const capped = computeExportViewport(
      { x: 0, y: 0, width: 50000, height: 25000 },
      { maxWidth: 1000, maxHeight: 800 },
    );

    expect(capped.width).toBeLessThanOrEqual(1000);
    expect(capped.height).toBeLessThanOrEqual(800);
    expect(Math.abs(capped.width / capped.height - 2)).toBeLessThan(0.01);
  });

  test('bounds with nothing to fit are drawn at zoom 1 in the smallest image', () => {
    for (const [width, height] of [
      [0, 400],
      [400, 0],
      [-20, 400],
      [400, -20],
      [Number.NaN, 400],
      [400, Number.NaN],
      [Infinity, 400],
      [400, -Infinity],
    ]) {
      expect(
        computeExportViewport({ x: 0, y: 0, width, height }),
        `${width} x ${height}`,
      ).toMatchObject({ zoom: 1, width: 1, height: 1 });
    }
  });
});

// html-to-image draws at the given pixel ratio, else devicePixelRatio, which
// would double the largest size on a 2x screen.
describe('the pixel ratio of a PNG', () => {
  // A canvas's width and height are whole pixels, the fraction dropped.
  const pixels = (side, ratio) => Math.floor(side * ratio);

  test("is the screen's for an image that stays within the largest size", () => {
    const small = { width: 800, height: 400 };

    expect(imagePixelRatio(small, 1)).toBe(1);
    expect(imagePixelRatio(small, 2)).toBe(2);
    expect(imagePixelRatio(small, 3)).toBe(3);
    expect(imagePixelRatio({ width: 2048, height: 2048 }, 2)).toBe(2);
    // A screen zoomed out keeps its own ratio, as html-to-image would.
    expect(imagePixelRatio(small, 0.5)).toBe(0.5);
    // Without a ratio above zero, 1.
    for (const screen of [undefined, 0, -2, Number.NaN]) {
      expect(imagePixelRatio(small, screen), String(screen)).toBe(1);
    }
  });

  test('keeps a large image within the largest size on a HiDPI screen', () => {
    for (const viewport of [
      { width: 4096, height: 4096 },
      { width: 4096, height: 1024 },
      { width: 1024, height: 4096 },
      { width: 3000, height: 1500 },
      { width: 2049, height: 10 },
    ]) {
      for (const screen of [1, 1.5, 2, 3]) {
        const ratio = imagePixelRatio(viewport, screen);
        const label = `${viewport.width} x ${viewport.height} at ${screen}x`;

        expect(ratio, label).toBeGreaterThan(0);
        expect(ratio, label).toBeLessThanOrEqual(screen);
        expect(pixels(viewport.width, ratio), label).toBeLessThanOrEqual(
          MAX_IMAGE_SIZE,
        );
        expect(pixels(viewport.height, ratio), label).toBeLessThanOrEqual(
          MAX_IMAGE_SIZE,
        );
      }
    }

    // The largest image is drawn at 1x on a 2x screen, and one that has
    // room at the most that fits.
    expect(imagePixelRatio({ width: 4096, height: 4096 }, 2)).toBe(1);
    expect(imagePixelRatio({ width: 1024, height: 4096 }, 2)).toBe(1);

    const between = imagePixelRatio({ width: 3000, height: 1500 }, 2);

    expect(between).toBeCloseTo(4096 / 3000, 12);
    expect(pixels(3000, between)).toBeGreaterThanOrEqual(4095);

    // A smaller largest size holds as well.
    expect(imagePixelRatio({ width: 500, height: 250 }, 2, 800)).toBe(1.6);
  });
});

describe('image content', () => {
  test('the image copy has no editing affordances, selection or IDs, and the canvas keeps them', () => {
    const { pane, parent } = fakeCanvas();
    const { copy, holder } = exportCopy(pane);

    // The holder keeps the copy out of sight, the accessibility tree and
    // the Tab order. The copy is unmarked, as the image keeps its attributes.
    expect(parent.children).toEqual([pane, holder]);
    expect(holder.children).toEqual([copy]);
    expect(holder.attributes).toEqual({ 'aria-hidden': 'true', inert: '' });
    expect(holder.inline).toEqual({
      position: 'absolute',
      inset: '0',
      opacity: '0',
      'pointer-events': 'none',
    });
    expect(copy.attributes).toEqual({});
    expect(copy.inline).toEqual({});

    const classes = descendants(copy).flatMap((item) => [...item.classes]);

    expect(classes).toContain('builder-edge');
    expect(classes).toContain('builder-edge__label');
    expect(classes).toContain('builder-node--device');
    for (const gone of [
      'vue-flow__handle',
      'builder-edge__hit',
      'builder-edge__focus',
      'builder-node__issue',
      'builder-node__issue-text',
      'builder-edge__issue',
      'builder-edge__issue-text',
      // The hidden text of a node's info tooltip.
      'builder-node__info',
      'is-selected',
      'selected',
    ]) {
      expect(classes).not.toContain(gone);
    }
    expect(descendants(copy).filter((item) => item.id)).toEqual([]);
    // Nodes and connections are labelled pictures, not toggle buttons.
    expect(find(copy, 'vue-flow__node').attributes).toEqual({ role: 'img' });
    expect(find(copy, 'vue-flow__edge').attributes).toEqual({ role: 'img' });

    // The live canvas is left as it is.
    expect(pane.inline).toEqual({});
    expect(find(pane, 'builder-edge').classes.has('is-selected')).toBe(true);
    expect(find(pane, 'vue-flow__node').attributes['aria-pressed']).toBe(
      'true',
    );
    expect(find(pane, 'builder-edge').id).toBe('edge-1');
    expect(find(pane, 'vue-flow__handle')).toBeTruthy();
  });

  // Arrowheads are a <marker> the stroke points at by url(#id) (LineNode.vue).
  // The copy renames both, so the canvas keeps its IDs.
  test("a line's arrowheads keep their marker in the image copy, under an ID of its own", () => {
    const arrow = 'builder-line-arrow-n1';
    const pane = fakeElement('div', 'vue-flow__transformationpane', {
      children: [
        fakeElement('div', 'vue-flow__node', {
          children: [
            fakeElement('div', 'builder-line', {
              children: [
                fakeElement('svg', 'builder-line__drawing', {
                  children: [
                    fakeElement('defs', '', {
                      children: [
                        fakeElement('marker', '', {
                          id: arrow,
                          children: [
                            fakeElement('path', 'builder-line__arrow'),
                          ],
                        }),
                      ],
                    }),
                    fakeElement('polyline', 'builder-line__hit'),
                    fakeElement(
                      'polyline',
                      'builder-edge builder-line__stroke',
                      {
                        attributes: {
                          'marker-start': `url(#${arrow})`,
                          'marker-end': `url(#${arrow})`,
                        },
                      },
                    ),
                  ],
                }),
                fakeElement('span', 'builder-line__label', { id: 'label-n1' }),
              ],
            }),
          ],
        }),
      ],
    });

    fakeElement('div', 'vue-flow__pane', { children: [pane] });

    const markerOf = (root) =>
      descendants(root).find((item) => item.tag === 'marker');
    const strokeOf = (root) => find(root, 'builder-line__stroke');
    const copies = [exportCopy(pane).copy, exportCopy(pane).copy];

    for (const copy of copies) {
      const id = markerOf(copy).id;

      expect(id).toMatch(new RegExp(`^${arrow}-image-\\d+$`));
      expect(strokeOf(copy).attributes).toMatchObject({
        'marker-start': `url(#${id})`,
        'marker-end': `url(#${id})`,
      });
      // Every other ID is removed, as before.
      expect(
        descendants(copy)
          .filter((item) => item.id)
          .map((item) => item.tag),
      ).toEqual(['marker']);
    }
    expect(markerOf(copies[0]).id).not.toBe(markerOf(copies[1]).id);

    // The canvas keeps its own.
    expect(markerOf(pane).id).toBe(arrow);
    expect(strokeOf(pane).attributes['marker-end']).toBe(`url(#${arrow})`);
    expect(find(pane, 'builder-line__label').id).toBe('label-n1');
  });

  test('a reference to an ID that the canvas does not hold stays as it is', () => {
    const { pane } = fakeCanvas();

    find(pane, 'builder-edge').setAttribute('marker-end', 'url(#elsewhere)');

    const { copy } = exportCopy(pane);

    expect(find(copy, 'builder-edge').attributes['marker-end']).toBe(
      'url(#elsewhere)',
    );
  });

  // html-to-image copies an <svg> without its class styles, so a connection
  // line drawn with no stroke at all until its paint was inlined.
  test('a connection line carries its computed paint inline', () => {
    const { pane } = fakeCanvas();
    const { copy } = exportCopy(pane);

    inlineSvgPaint(copy, computedStyle);

    expect(find(copy, 'builder-edge').inline).toMatchObject({
      stroke: 'rgb(138, 83, 0)',
      'stroke-width': '2px',
      'stroke-dasharray': '8px, 4px',
    });
    expect(find(copy, 'builder-node').inline).toEqual({});
  });

  test('an image renders the copy with its own transform in place of the pan and zoom, then removes it', async () => {
    const { doc } = sampleDocument();
    const { pane, parent } = fakeCanvas();
    let rendered;
    let holder;
    let paint;
    const toSvg = vi.fn(async (element) => {
      rendered = element;
      holder = element.parent;
      paint = { ...find(element, 'builder-edge').inline };
      return 'data:image/svg+xml,x';
    });

    await exportImage({
      element: pane,
      doc,
      format: 'svg',
      toSvg,
    });

    const [, options] = toSvg.mock.calls[0];
    const viewport = computeExportViewport(documentBounds(doc));

    expect(rendered).not.toBe(pane);
    expect(rendered.classes.has('vue-flow__transformationpane')).toBe(true);
    // The image's root is the copy, which is visible and not marked hidden
    // or inert. Its holder, left out of the image, is.
    expect(rendered.attributes).toEqual({});
    expect(rendered.inline).toEqual({});
    expect(holder).not.toBe(parent);
    expect(holder.attributes).toEqual({ 'aria-hidden': 'true', inert: '' });
    expect(options.style).toEqual({
      width: `${viewport.width}px`,
      height: `${viewport.height}px`,
      transform: viewport.transform,
      transformOrigin: '0 0',
      overflow: 'visible',
    });
    // Unselected paint, though the line on the canvas is selected.
    expect(paint).toMatchObject({
      stroke: 'rgb(138, 83, 0)',
      'stroke-width': '2px',
    });
    expect(parent.children).toEqual([pane]);
    expect(descendants(pane).filter((item) => item.inline.stroke)).toEqual([]);
  });

  test('a failed render still removes the copy and its holder', async () => {
    const { pane, parent } = fakeCanvas();
    let holder;

    await expect(
      exportImage({
        element: pane,
        doc: sampleDocument().doc,
        format: 'png',
        toPng: vi.fn(async (element) => {
          holder = element.parent;
          throw new Error('canvas too large');
        }),
      }),
    ).rejects.toThrow(/canvas too large/);
    expect(parent.children).toEqual([pane]);
    expect(holder.parent).toBeNull();
  });
});

describe('savers', () => {
  test('an image renders the whole diagram through the injected renderer', async () => {
    const { doc } = sampleDocument();
    const toPng = vi.fn(async () => 'data:image/png;base64,x');
    const saveAs = vi.fn();

    const url = await exportImage({
      element: fakeCanvas().pane,
      doc,
      format: 'png',
      toPng,
      saveAs,
      backgroundColor: '#fff',
    });

    expect(url).toContain('data:image/png');
    expect(toPng).toHaveBeenCalledTimes(1);

    const [, options] = toPng.mock.calls[0];

    expect(options.width).toBe(
      computeExportViewport(documentBounds(doc)).width,
    );
    expect(saveAs).toHaveBeenCalledWith(url, 'sample.png');
  });

  // On a 2x screen a small PNG is drawn at 2x, and a large one at most at
  // the largest size each way, though html-to-image would double it.
  test("a PNG is drawn at the screen's pixel ratio only while it stays within the largest size", async () => {
    let wide = createDocument({ id: 'wide', name: 'Wide' });

    for (const [hostname, x] of [
      ['west', 0],
      ['east', 100000],
    ]) {
      wide = addNode(wide, {
        kind: 'device',
        hostname,
        position: { x, y: 0 },
      }).doc;
    }

    for (const doc of [sampleDocument().doc, wide]) {
      const { pane } = fakeCanvas();
      const toPng = vi.fn(async () => 'data:image/png;base64,x');

      // The screen's ratio is the canvas window's.
      pane.ownerDocument = {
        ...fakeDocument,
        defaultView: { devicePixelRatio: 2 },
      };
      await exportImage({
        element: pane,
        doc,
        format: 'png',
        toPng,
      });

      const [, options] = toPng.mock.calls[0];
      const viewport = computeExportViewport(documentBounds(doc));
      const label = doc.metadata.name;

      expect(options.pixelRatio, label).toBe(imagePixelRatio(viewport, 2));
      expect(
        Math.floor(options.width * options.pixelRatio),
        label,
      ).toBeLessThanOrEqual(MAX_IMAGE_SIZE);
      expect(
        Math.floor(options.height * options.pixelRatio),
        label,
      ).toBeLessThanOrEqual(MAX_IMAGE_SIZE);
    }

    // The sample is small enough for 2x. The wide diagram fills the
    // largest width at 1x.
    const ratioOf = async (doc) => {
      const toPng = vi.fn(async () => 'data:image/png;base64,x');

      await exportImage({
        element: fakeCanvas().pane,
        doc,
        format: 'png',
        toPng,
        devicePixelRatio: 2,
      });

      return toPng.mock.calls[0][1];
    };

    expect((await ratioOf(sampleDocument().doc)).pixelRatio).toBe(2);
    expect(await ratioOf(wide)).toMatchObject({
      width: MAX_IMAGE_SIZE,
      pixelRatio: 1,
    });
  });

  test('an image is refused without a canvas element', async () => {
    await expect(exportImage({ doc: {}, toPng: vi.fn() })).rejects.toThrow(
      'The canvas is not ready.',
    );
  });

  test('saved text builds a blob with a charset', () => {
    const saveAs = vi.fn();

    class FakeBlob {
      constructor(parts, options) {
        this.parts = parts;
        this.options = options;
      }
    }

    const blob = saveText({
      text: '{}',
      mime: 'application/json',
      fileName: 'a.json',
      saveAs,
      BlobCtor: FakeBlob,
    });

    expect(blob.options.type).toBe('application/json;charset=utf-8');
    expect(saveAs).toHaveBeenCalledWith(blob, 'a.json');
  });

  test('Topology YAML is the text the server sends, named as Publish names it, in a file apart from Builder YAML', async () => {
    const { doc } = sampleDocument();
    const named = setDocumentInfo(doc, { name: 'Lab #2 (copy)' });
    const saveAs = vi.fn();
    const yaml = 'apiVersion: phenix.sandia.gov/v1\nkind: Topology\n';
    const exportTopology = vi.fn(async (_, name) => ({
      name,
      yaml,
      warnings: ['device "a" carries a node spec with hostname "b"'],
      publishBlockers: [],
    }));

    class FakeBlob {
      constructor(parts, options) {
        this.parts = parts;
        this.options = options;
      }
    }

    const saved = await saveTopologyYAML({
      doc: named,
      exportTopology,
      saveAs,
      BlobCtor: FakeBlob,
    });

    expect(exportTopology).toHaveBeenCalledWith(named, 'Lab-2-copy');
    expect(saved).toEqual({
      name: 'Lab-2-copy',
      fileName: 'lab-2-copy.topology.yaml',
      warnings: ['device "a" carries a node spec with hostname "b"'],
      publishBlockers: [],
    });
    expect(exportFileName(named, 'yaml')).not.toBe(saved.fileName);

    const [blob, fileName] = saveAs.mock.calls[0];

    expect(fileName).toBe(saved.fileName);
    expect(blob.parts).toEqual([yaml]);
    expect(blob.options.type).toBe('text/yaml;charset=utf-8');

    // A failed request saves nothing.
    const failure = new Error('status 422');

    await expect(
      saveTopologyYAML({
        doc,
        exportTopology: vi.fn(async () => Promise.reject(failure)),
        saveAs,
      }),
    ).rejects.toBe(failure);
    expect(saveAs).toHaveBeenCalledTimes(1);
  });

  test('a saved topology says what keeps it from being published yet', () => {
    expect(describeTopologyExport({ fileName: 'lab.topology.yaml' })).toBe(
      'Downloaded lab.topology.yaml.',
    );
    expect(
      describeTopologyExport({
        fileName: 'lab.topology.yaml',
        warnings: ['device "a" carries a node spec with hostname "b"'],
        publishBlockers: [
          'interface "eth1" of device "a" has no VLAN: connect it to a network, or enter a VLAN for it',
        ],
      }),
    ).toBe(
      'Downloaded lab.topology.yaml. Device "a" carries a node spec with hostname "b". ' +
        'You cannot publish this topology yet. Interface "eth1" of device "a" has no VLAN: ' +
        'connect it to a network, or enter a VLAN for it.',
    );
  });

  test('a saved topology names every check that keeps it from being published', () => {
    expect(
      describeTopologyExport({
        fileName: 'lab.topology.yaml',
        publishBlockers: [
          'interface "eth1" of device "a" has no VLAN: connect it to a network, or enter a VLAN for it',
          'IP address 10.0.0.5 is used by interface "eth0" of device "a" and interface "eth0" of device "b"',
        ],
      }),
    ).toBe(
      'Downloaded lab.topology.yaml. ' +
        'You cannot publish this topology yet. Interface "eth1" of device "a" has no VLAN: ' +
        'connect it to a network, or enter a VLAN for it. ' +
        'IP address 10.0.0.5 is used by interface "eth0" of device "a" and interface "eth0" of device "b".',
    );
  });
});

// --- GEXF --------------------------------------------------------------------

// Characters XML 1.0 does not allow.
const NOT_XML = /[^\t\n\r -퟿-�\u{10000}-\u{10FFFF}]/u;

// id -> {title, type, default} of one class of columns.
function columnsOf(graph, cls) {
  const attributes = graph.children.find(
    (child) => child.name === 'attributes' && child.attributes.class === cls,
  );

  return Object.fromEntries(
    attributes.children.map(({ attributes: column, children }) => [
      column.id,
      {
        title: column.title,
        type: column.type,
        ...(children.length ? { default: children[0].text } : {}),
      },
    ]),
  );
}

// for -> value of a node's or edge's attvalues.
function valuesOf(element) {
  return Object.fromEntries(
    (childOf(element, 'attvalues')?.children || []).map(({ attributes }) => [
      attributes.for,
      attributes.value,
    ]),
  );
}

// The viz: elements of a node or edge, by name.
function vizOf(element) {
  return Object.fromEntries(
    element.children
      .filter((child) => child.name.startsWith('viz:'))
      .map((child) => [child.name, child.attributes]),
  );
}

function graphOf(text) {
  const root = parseXML(text);
  const graph = childOf(root, 'graph');

  return {
    root,
    graph,
    nodes: childOf(graph, 'nodes'),
    edges: childOf(graph, 'edges'),
  };
}

// A router, and a device on EXP twice (through its two switches) and on
// MGMT, grouped, with awkward labels and annotations, and a note.
function gexfDocument() {
  let doc = createDocument({
    name: 'Plant & <lab>',
    description: 'Line one\n"two" & <three> 🚀',
  });
  const exp = addNetwork(doc, { name: 'EXP', alias: 100 });

  doc = exp.doc;

  const mgmt = addNetwork(doc, { name: 'MGMT', color: '#12345680' });

  doc = mgmt.doc;

  const switches = [exp, exp, mgmt].map(({ network }, index) => {
    const added = addNode(doc, {
      kind: 'switch',
      networkId: network.id,
      position: { x: 400, y: index * 200 },
    });

    doc = added.doc;

    return added.node;
  });
  const iface = (name, extra = {}) => ({
    name,
    type: 'ethernet',
    proto: 'static',
    vlan: '',
    ...extra,
  });
  const web = addNode(doc, {
    kind: 'device',
    hostname: 'web',
    position: { x: 10, y: 20 },
    interfaces: [{ name: 'eth0' }, { name: 'eth1' }, { name: 'eth2' }],
    spec: {
      type: 'VirtualMachine',
      general: { hostname: 'web' },
      hardware: {
        os_type: 'linux',
        vcpus: 2,
        memory: 4096,
        drives: [{ image: 'ubuntu.qc2' }],
      },
      labels: {
        role: 'web',
        Role: 'upper',
        'site name': 'R&D <lab> "a" \'b\'',
      },
      annotations: {
        criticality: 1,
        big: 3000000000,
        ratio: 0.5,
        monitored: true,
        tags: ['a,b', "it's", 'back\\slash', '🚀'],
        nested: { k: [1] },
        control: 'bell\u0007 lone\uD800 end￾',
      },
      network: {
        interfaces: [
          iface('eth0', {
            address: '10.0.0.10',
            mask: 24,
            mac: '52:54:00:00:00:10',
          }),
          iface('eth1', { address: '10.0.0.11', mask: 24 }),
          iface('eth2', { proto: 'dhcp' }),
        ],
      },
    },
  });

  doc = web.doc;

  const router = addNode(doc, {
    kind: 'device',
    hostname: 'rtr',
    position: { x: 800, y: 0 },
    interfaces: [{ name: 'eth0' }],
    spec: {
      type: 'Router',
      general: { hostname: 'rtr' },
      hardware: { os_type: 'minirouter' },
      network: {
        interfaces: [iface('eth0', { address: '10.0.0.1', mask: 24 })],
      },
    },
  });

  doc = router.doc;

  for (const [device, handle, sw] of [
    [web.node, 0, switches[0]],
    [web.node, 1, switches[1]],
    [web.node, 2, switches[2]],
    [router.node, 0, switches[0]],
  ]) {
    doc = connect(doc, {
      sourceNodeId: device.id,
      sourceHandleId: device.device.interfaces[handle].id,
      targetNodeId: sw.id,
    }).doc;
  }

  doc = groupNodes(doc, [web.node.id], { title: 'Site & <A>' }).doc;
  doc = addNode(doc, { kind: 'note', text: 'Not part of the network' }).doc;

  // A VLAN the spec kept from before its connection: publishing writes the
  // network's name instead.
  doc.nodes.find(
    (node) => node.id === web.node.id,
  ).device.spec.network.interfaces[2].vlan = 'STALE';

  return { doc, web: web.node };
}

describe('GEXF', () => {
  const modified = '2026-03-04T12:00:00Z';

  afterEach(() => vi.useRealTimers());

  test('writes a GEXF 1.3 graph of the devices and networks', () => {
    const { doc } = gexfDocument();
    const gexf = toGEXF(doc, { modified });
    const lines = gexf.text.split('\n');
    const { root, graph, nodes, edges } = graphOf(gexf.text);

    expect(lines[0]).toBe('<?xml version="1.0" encoding="UTF-8"?>');
    // Gephi Lite reads a file as GEXF when <gexf is on its first two lines.
    expect(lines[1]).toMatch(/^<gexf /);
    expect(root.name).toBe('gexf');
    expect(root.attributes).toEqual({
      xmlns: 'http://gexf.net/1.3',
      'xmlns:viz': 'http://gexf.net/1.3/viz',
      'xmlns:xsi': 'http://www.w3.org/2001/XMLSchema-instance',
      'xsi:schemaLocation': 'http://gexf.net/1.3 http://gexf.net/1.3/gexf.xsd',
      version: '1.3',
    });

    const meta = childOf(root, 'meta');

    expect(meta.attributes.lastmodifieddate).toBe('2026-03-04');
    expect(childOf(meta, 'creator').text).toBe('phēnix Builder');
    expect(childOf(meta, 'description').text).toBe(doc.metadata.description);
    expect(graph.attributes).toEqual({
      mode: 'static',
      defaultedgetype: 'undirected',
      idtype: 'string',
    });

    // EXP's second switch, the group and the note are no nodes.
    const labels = new Map(
      nodes.children.map(({ attributes }) => [attributes.id, attributes.label]),
    );

    expect([...labels.values()]).toEqual(['EXP', 'MGMT', 'web', 'rtr']);
    expect(nodes.attributes.count).toBe('4');
    expect(
      edges.children.map(({ attributes }) => [
        labels.get(attributes.source),
        labels.get(attributes.target),
      ]),
    ).toEqual([
      ['web', 'EXP'],
      ['web', 'EXP'],
      ['web', 'MGMT'],
      ['rtr', 'EXP'],
    ]);
    expect(edges.attributes.count).toBe('4');
    expect(
      new Set(edges.children.map(({ attributes }) => attributes.id)).size,
    ).toBe(4);
    expect(gexf).toMatchObject({ devices: 2, networks: 2, connections: 4 });
  });

  test('types its columns, with one for each label and annotation key', () => {
    const { doc } = gexfDocument();
    const { graph, nodes, edges } = graphOf(toGEXF(doc, { modified }).text);
    const nodeColumns = columnsOf(graph, 'node');

    expect(nodeColumns).toMatchObject({
      kind: { title: 'Node kind', type: 'string' },
      memory_mb: { title: 'Memory (MB)', type: 'integer' },
      ip_addresses: { title: 'IP addresses', type: 'liststring' },
      vlans_text: { title: 'VLANs (text)', type: 'string' },
      external: { title: 'External', type: 'boolean', default: 'false' },
      'label.role': { title: 'Label: role', type: 'string' },
      'label.Role': { title: 'Label: Role', type: 'string' },
      'label.site_name': { title: 'Label: site name', type: 'string' },
      'annotation.criticality': { type: 'integer' },
      'annotation.big': { type: 'long' },
      'annotation.ratio': { type: 'double' },
      'annotation.monitored': { type: 'boolean' },
      'annotation.tags': { type: 'liststring' },
      'annotation.nested': { type: 'string' },
    });
    // Only types every reader takes, and ids of letters, digits, _ . and -.
    for (const [id, { type }] of Object.entries(nodeColumns)) {
      expect(['string', 'integer', 'long', 'double', 'boolean']).toContain(
        type.replace(/^liststring$/, 'string'),
      );
      expect(id).toMatch(/^[\p{L}\p{N}_.-]+$/u);
    }
    expect(columnsOf(graph, 'edge')).toMatchObject({
      network: { type: 'string' },
      mask: { type: 'integer' },
      qinq: { type: 'boolean', default: 'false' },
    });

    const web = nodes.children.find(
      ({ attributes }) => attributes.label === 'web',
    );

    expect(valuesOf(web)).toMatchObject({
      kind: 'device',
      memory_mb: '4096',
      interface_count: '3',
      ip_addresses: '[10.0.0.10, 10.0.0.11]',
      // The connected interface's network, not the VLAN its spec kept.
      vlans: '[EXP, MGMT]',
      vlans_text: 'EXP|MGMT',
      group: 'Site & <A>',
      'label.site_name': 'R&D <lab> "a" \'b\'',
      'annotation.big': '3000000000',
      'annotation.tags': `['a,b', "it's", 'back\\\\slash', 🚀]`,
      'annotation.nested': '{"k":[1]}',
      // What XML 1.0 does not allow is left out.
      'annotation.control': 'bell lone end',
    });
    expect(valuesOf(edges.children[0])).toMatchObject({
      device: 'web',
      network: 'EXP',
      interface: 'eth0',
      ip_address: '10.0.0.10',
      mask: '24',
      mac: '52:54:00:00:00:10',
    });
  });

  test('gives keys cut inside a character their own columns', () => {
    const { doc, web } = gexfDocument();
    const stem = 'k'.repeat(47);
    // Each key's 48th character is outside the BMP, two UTF-16 code units.
    const keys = [stem, `${stem}\u{20000}`, `${stem}\u{21000}`];
    const spec = doc.nodes.find((node) => node.id === web.id).device.spec;

    spec.labels = Object.fromEntries(keys.map((key, i) => [key, `v${i}`]));
    spec.annotations = Object.fromEntries(keys.map((key, i) => [key, i]));

    const { text } = toGEXF(doc, { modified });
    const { graph, nodes } = graphOf(text);
    const columns = columnsOf(graph, 'node');

    expect(text).not.toMatch(NOT_XML);

    for (const prefix of ['label', 'annotation']) {
      const ids = Object.keys(columns).filter((id) =>
        id.startsWith(`${prefix}.`),
      );

      expect(ids.sort()).toEqual(keys.map((key) => `${prefix}.${key}`).sort());
    }

    const values = valuesOf(
      nodes.children.find(({ attributes }) => attributes.label === 'web'),
    );

    keys.forEach((key, i) => {
      expect(values[`label.${key}`]).toBe(`v${i}`);
      expect(values[`annotation.${key}`]).toBe(String(i));
    });
  });

  test('lists the scenario apps each device runs, when the scenario is known', () => {
    const { doc } = gexfDocument();
    const content = {
      apps: [
        { name: 'scada', hosts: [{ hostname: 'web' }, { hostname: 'rtr' }] },
        {
          name: 'protonuke',
          hosts: [{ hostname: 'web', metadata: { args: '-serve' } }],
        },
        { name: 'wireshark', disabled: true, hosts: [{ hostname: 'web' }] },
        { name: 'ntp' },
        { name: 'elsewhere', hosts: [{ hostname: 'not-in-diagram' }] },
      ],
    };
    const devices = (text) => {
      const { graph, nodes } = graphOf(text);
      const byLabel = Object.fromEntries(
        nodes.children.map((node) => [node.attributes.label, valuesOf(node)]),
      );

      return { columns: columnsOf(graph, 'node'), byLabel };
    };
    const appValues = (values) =>
      Object.fromEntries(
        Object.entries(values).filter(([id]) => /app/.test(id)),
      );

    // The document names its scenarios and holds none of their content,
    // which Download reads from the server for the file.
    doc.scenarios = ['scn', 'other'];

    const read = devices(toGEXF(doc, { modified, scenarios: [content] }).text);

    expect(read.columns).toMatchObject({
      apps: { title: 'Scenario apps', type: 'liststring' },
      apps_text: { title: 'Scenario apps (text)', type: 'string' },
      app_count: { title: 'Scenario app count', type: 'integer' },
      disabled_apps: { title: 'Disabled scenario apps', type: 'liststring' },
    });
    expect(appValues(read.byLabel.web)).toEqual({
      apps: '[scada, protonuke]',
      apps_text: 'scada|protonuke',
      app_count: '2',
      disabled_apps: '[wireshark]',
    });
    expect(appValues(read.byLabel.rtr)).toEqual({
      apps: '[scada]',
      apps_text: 'scada',
      app_count: '1',
    });
    // Networks run no apps.
    expect(appValues(read.byLabel.EXP)).toEqual({});

    // Without the content, the file says nothing of apps rather than that
    // there are none.
    const unread = devices(toGEXF(doc, { modified }).text);

    expect(Object.keys(unread.columns).filter((id) => /app/.test(id))).toEqual(
      [],
    );

    // Each scenario's apps, an app two of them run on a host once.
    const second = {
      apps: [
        { name: 'scada', hosts: [{ hostname: 'web' }] },
        { name: 'historian', hosts: [{ hostname: 'rtr' }] },
      ],
    };
    const both = devices(
      toGEXF(doc, { modified, scenarios: [content, second] }).text,
    );

    expect(appValues(both.byLabel.web)).toMatchObject({
      apps: '[scada, protonuke]',
      app_count: '2',
    });
    expect(appValues(both.byLabel.rtr)).toMatchObject({
      apps: '[scada, historian]',
      app_count: '2',
    });

    // A scenario of no apps: every device runs none.
    const none = devices(toGEXF(doc, { modified, scenarios: [{}] }).text);

    expect(appValues(none.byLabel.web)).toEqual({ app_count: '0' });
    expect(appValues(none.byLabel.rtr)).toEqual({ app_count: '0' });

    // The scenarios are among the file's keywords.
    expect(toGEXF(doc, { modified }).text).toMatch(
      /<keywords>[^<]*scn, other[^<]*<\/keywords>/,
    );
  });

  test('escapes what it writes, and writes nothing XML 1.0 does not allow', () => {
    const { text } = toGEXF(gexfDocument().doc, { modified });

    expect(text).not.toMatch(NOT_XML);
    expect(text).toContain('<description>Line one\n"two" &amp; &lt;three&gt;');
    expect(text).toContain('title="Label: site name"');
    // A line break in an attribute is a reference: a parser reads a space.
    expect(text).not.toMatch(/="[^"]*\n/);
  });

  test('puts each node at its center, y up, in r g b a colors', () => {
    const { nodes, edges } = graphOf(
      toGEXF(gexfDocument().doc, { modified }).text,
    );
    const node = (label) =>
      vizOf(
        nodes.children.find(({ attributes }) => attributes.label === label),
      );

    // A 160 × 96 device placed by its top-left corner at (10, 20).
    expect(node('web')).toEqual({
      'viz:color': { r: '107', g: '124', b: '147', a: '1' },
      'viz:position': { x: '90', y: '-68', z: '0' },
      'viz:size': { value: '10' },
      'viz:shape': { value: 'disc' },
    });
    expect(node('rtr')['viz:shape']).toEqual({ value: 'diamond' });
    expect(node('EXP')['viz:color']).toEqual({
      r: '47',
      g: '111',
      b: '191',
      a: '1',
    });
    expect(node('MGMT')['viz:color']).toEqual({
      r: '18',
      g: '52',
      b: '86',
      a: '0.502',
    });
    // One size for every node: Gephi scales sizes and positions together.
    expect(
      new Set(nodes.children.map((item) => vizOf(item)['viz:size'].value)),
    ).toEqual(new Set(['10']));
    // An edge has its network's color, and its dash pattern as a shape.
    expect(vizOf(edges.children[2])).toEqual({
      'viz:color': { r: '18', g: '52', b: '86', a: '0.502' },
      'viz:shape': { value: 'dashed' },
    });
  });

  // A device's color is its fill, else outline, else its phenix type's. A
  // switch keeps its network's color.
  test("colors a device by its fill, then its outline, and a network's node by the network", () => {
    const { doc, web } = gexfDocument();
    const rtr = doc.nodes.find((node) => node.label === 'rtr');
    const exp = doc.nodes.find((node) => node.kind === 'switch');
    let colored = updateNode(doc, web.id, {
      device: { outlineColor: '#102030', fillColor: '#ffd400' },
    });

    colored = updateNode(colored, rtr.id, {
      device: { outlineColor: '#a3273f' },
    });
    colored = updateNode(colored, exp.id, {
      switch: { outlineColor: '#111111', fillColor: '#eeeeee' },
    });

    const { nodes } = graphOf(toGEXF(colored, { modified }).text);
    const color = (label) =>
      vizOf(
        nodes.children.find(({ attributes }) => attributes.label === label),
      )['viz:color'];

    expect(color('web')).toEqual({ r: '255', g: '212', b: '0', a: '1' });
    expect(color('rtr')).toEqual({ r: '163', g: '39', b: '63', a: '1' });
    expect(color('EXP')).toEqual({ r: '47', g: '111', b: '191', a: '1' });
    // A fill that is no #rrggbb, which only an edited file can hold, is
    // not written: the device keeps the color of its kind.
    const edited = structuredClone(colored);

    edited.nodes.find((node) => node.id === web.id).device.fillColor = 'red';
    delete edited.nodes.find((node) => node.id === web.id).device.outlineColor;
    expect(
      vizOf(
        graphOf(toGEXF(edited, { modified }).text).nodes.children.find(
          ({ attributes }) => attributes.label === 'web',
        ),
      )['viz:color'],
    ).toEqual({ r: '107', g: '124', b: '147', a: '1' });
    // No new column: the colors are presentation, not data.
    expect(toGEXF(colored, { modified }).text).not.toMatch(/outline|fill/i);
  });

  // An edge's shape is the pattern its line is drawn in: its own line
  // style, else its network's, else the pattern of the network's place.
  test("shapes an edge by its line style, then its network's", () => {
    const { doc } = gexfDocument();
    const shapes = (document) =>
      graphOf(toGEXF(document, { modified }).text).edges.children.map(
        (edge) => vizOf(edge)['viz:shape'].value,
      );
    const exp = doc.networks.find((network) => network.name === 'EXP');
    const mgmt = doc.networks.find((network) => network.name === 'MGMT');

    // web to EXP twice, web to MGMT, rtr to EXP: by the networks' places.
    expect(shapes(doc)).toEqual(['solid', 'solid', 'dashed', 'solid']);

    const styled = updateNetwork(
      updateNetwork(doc, exp.id, { lineStyle: 'dotted' }),
      mgmt.id,
      { lineStyle: 'solid' },
    );

    expect(shapes(styled)).toEqual(['dotted', 'dotted', 'solid', 'dotted']);
    // One connection's own style. dash-dot is GEXF's dashed.
    expect(
      shapes(updateEdge(styled, styled.edges[1].id, { lineStyle: 'dash-dot' })),
    ).toEqual(['dotted', 'dashed', 'solid', 'dotted']);
    expect(
      shapes(updateEdge(styled, styled.edges[0].id, { lineStyle: 'solid' })),
    ).toEqual(['solid', 'dotted', 'solid', 'dotted']);
  });

  test('writes an rgb() color with decimals, its channels rounded', () => {
    const { doc } = gexfDocument();
    const networks = doc.networks.map((network) =>
      network.name === 'MGMT'
        ? { ...network, color: 'rgb(18.4 51.6 86 / 50%)' }
        : network,
    );
    const { nodes } = graphOf(toGEXF({ ...doc, networks }, { modified }).text);
    const mgmt = nodes.children.find(
      ({ attributes }) => attributes.label === 'MGMT',
    );

    expect(vizOf(mgmt)['viz:color']).toEqual({
      r: '18',
      g: '52',
      b: '86',
      a: '0.5',
    });
  });

  test('tells apart the edges of a device with two interfaces on one network', () => {
    const { doc, web } = gexfDocument();
    const kinds = (text) =>
      graphOf(text).edges.children.map(({ attributes }) => attributes.kind);

    expect(kinds(toGEXF(doc, { modified }).text)).toEqual([
      'eth0',
      'eth1',
      undefined,
      undefined,
    ]);

    // Two interfaces of one name: the second is told by its place.
    const renamed = structuredClone(doc);

    renamed.nodes.find((node) => node.id === web.id).device.interfaces[1].name =
      'eth0';
    expect(kinds(toGEXF(renamed, { modified }).text).slice(0, 2)).toEqual([
      'eth0',
      '#2',
    ]);
  });

  test('writes the same file for the same document', () => {
    const { doc } = gexfDocument();
    const first = toGEXF(doc, { modified });

    expect(toGEXF(structuredClone(doc), { modified }).text).toBe(first.text);
    // Without its last change, the file is dated today.
    vi.useFakeTimers({ now: new Date(2026, 0, 2) });
    expect(toGEXF(doc, {}).text).toContain('lastmodifieddate="2026-01-02"');
  });

  // The file's date is this tab's last change, else the shown save's, else
  // the server's last change to the draft.
  test('is dated by the last change known of the diagram', () => {
    vi.useFakeTimers({ now: new Date(2020, 0, 1) });

    const { doc } = gexfDocument();
    const saved = withStamp(doc, { updatedAt: '2026-05-06T12:00:00Z' });
    const times = {
      changedAt: '2026-07-08T12:00:00Z',
      doc: saved,
      updated: '2026-03-04T12:00:00Z',
    };
    const dated = (modified) =>
      /lastmodifieddate="([^"]+)"/.exec(toGEXF(doc, { modified }).text)[1];

    expect(lastModified(times)).toBe('2026-07-08T12:00:00Z');
    expect(lastModified({ ...times, changedAt: null })).toBe(
      '2026-05-06T12:00:00Z',
    );
    expect(lastModified({ ...times, changedAt: null, doc })).toBe(
      '2026-03-04T12:00:00Z',
    );
    // A published diagram opened read only has no draft: its document says
    // when it was last saved.
    expect(dated(lastModified({ doc: saved }))).toBe('2026-05-06');
    // One that does not say is dated today, as before.
    expect(lastModified({ doc })).toBe('');
    expect(lastModified()).toBe('');
    expect(dated(lastModified({ doc }))).toBe('2020-01-01');
  });

  test('writes every node and connection of a diagram with several networks', () => {
    let doc = createDocument({ name: 'Large' });
    let sw = null;

    for (let index = 0; index < 50; index += 1) {
      if (index % 10 === 0) {
        const created = addNetwork(doc, { name: `NET-${index / 10 + 1}` });
        const added = addNode(created.doc, {
          kind: 'switch',
          networkId: created.network.id,
        });

        doc = added.doc;
        sw = added.node;
      }

      const device = addNode(doc, {
        kind: 'device',
        hostname: `host-${index + 1}`,
        position: { x: index * 10, y: index * 10 },
        interfaces: [{ name: 'eth0' }],
      });

      doc = connect(device.doc, {
        sourceNodeId: device.node.id,
        sourceHandleId: device.node.device.interfaces[0].id,
        targetNodeId: sw.id,
      }).doc;
    }

    const { nodes, edges } = graphOf(toGEXF(doc, { modified }).text);

    expect(nodes.children).toHaveLength(55);
    expect(edges.children).toHaveLength(50);
  });

  // One network, and a device on it for each of `devices`: {hostname, label,
  // position, spec, interfaces}.
  function networkOf(devices, network = { name: 'EXP' }) {
    const exp = addNetwork(createDocument({ name: 'Plant' }), network);
    const sw = addNode(exp.doc, { kind: 'switch', networkId: exp.network.id });
    let { doc } = sw;

    for (const { interfaces = [{ name: 'eth0' }], spec, ...rest } of devices) {
      const { doc: next, node } = addNode(doc, {
        kind: 'device',
        interfaces: interfaces.map(({ name }) => ({ name })),
        spec: {
          general: { hostname: rest.hostname },
          network: { interfaces },
          ...spec,
        },
        ...rest,
      });

      doc = node.device.interfaces.reduce(
        (joined, handle) =>
          connect(joined, {
            sourceNodeId: node.id,
            sourceHandleId: handle.id,
            targetNodeId: sw.node.id,
          }).doc,
        next,
      );
    }

    return doc;
  }

  const nodeNamed = (nodes, label) =>
    nodes.children.find(({ attributes }) => attributes.label === label);

  test('writes the settings that only some devices and interfaces have', () => {
    const doc = networkOf([
      {
        hostname: 'fw',
        interfaces: [
          { name: 'eth0', dns: ['10.0.0.2', '10.0.0.3'], qinq: true },
          { name: 'eth1', dns: '10.0.0.2', autostart: true },
        ],
        spec: {
          type: 'Firewall',
          general: { hostname: 'fw', snapshot: true, do_not_boot: false },
          // A number in quotes is text in a config.
          hardware: { vcpus: '2', memory: 'much' },
          injections: [{ src: 'a.conf', dst: '/etc/a.conf' }],
        },
      },
      { hostname: 'hw', interfaces: [], spec: { external: true, network: {} } },
    ]);
    const firewall = doc.nodes.find((node) => node.label === 'fw').device;

    firewall.spec.network.rulesets = [{ name: 'in' }, { name: 'out' }];
    delete doc.nodes.find((node) => node.label === 'hw').device.spec.network;

    const { nodes, edges } = graphOf(toGEXF(doc, { modified }).text);
    const fw = valuesOf(nodeNamed(nodes, 'fw'));

    expect(fw).toMatchObject({
      snapshot: 'true',
      do_not_boot: 'false',
      vcpus: '2',
      rulesets: '[in, out]',
      injections: '[/etc/a.conf]',
      injection_count: '1',
    });
    expect(fw).not.toHaveProperty('memory_mb');
    expect(fw).not.toHaveProperty('external');

    const hw = nodeNamed(nodes, 'hw');

    expect(valuesOf(hw)).toMatchObject({
      external: 'true',
      interface_count: '0',
      route_count: '0',
    });
    // An external device looks different from a VM.
    expect(vizOf(hw)['viz:shape']).not.toEqual(
      vizOf(nodeNamed(nodes, 'fw'))['viz:shape'],
    );

    const [first, second] = edges.children.map(valuesOf);

    expect(first).toMatchObject({ dns: '[10.0.0.2, 10.0.0.3]', qinq: 'true' });
    expect(first).not.toHaveProperty('autostart');
    // The DNS servers of an interface are one address or a list.
    expect(second).toMatchObject({ dns: '[10.0.0.2]', autostart: 'true' });
  });

  test('gives keys of one form their own columns, and an empty value none', () => {
    const doc = networkOf([
      {
        hostname: 'web',
        spec: {
          labels: { 'a b': '1', 'a:b': '2', '!!!': '3' },
          annotations: { unset: null, huge: 1e300 },
        },
      },
    ]);
    const { graph, nodes } = graphOf(toGEXF(doc, { modified }).text);
    const columns = columnsOf(graph, 'node');

    expect(columns).toMatchObject({
      'label.a_b': { title: 'Label: a b' },
      'label.a_b_2': { title: 'Label: a:b' },
      'label.key': { title: 'Label: !!!' },
      // No whole number type of a reader holds it.
      'annotation.huge': { type: 'double' },
    });
    expect(columns).not.toHaveProperty(['annotation.unset']);
    expect(valuesOf(nodeNamed(nodes, 'web'))).toMatchObject({
      'label.a_b': '1',
      'label.a_b_2': '2',
      'label.key': '3',
      'annotation.huge': '1e+300',
    });
  });

  // The hostname and the network's name can be empty while they are edited.
  test('labels a node without a name by its kind, and leaves out an empty label', () => {
    const doc = networkOf([{ hostname: 'web' }, { hostname: 'db' }]);
    const [sw, web, db] = doc.nodes;

    web.device.hostname = '';
    web.label = '';
    doc.networks[0].name = '';
    sw.label = '';
    // Nothing of this name can be in an XML file.
    db.device.hostname = '\u0007';
    db.device.interfaces[0].name = '\u0007';
    db.device.spec.network.interfaces[0].name = '\u0007';

    const { nodes, edges } = graphOf(toGEXF(doc, { modified }).text);

    expect(nodes.children.map(({ attributes }) => attributes.label)).toEqual([
      'Switch',
      'device',
      undefined,
    ]);
    expect(edges.children.map(({ attributes }) => attributes.label)).toEqual([
      'eth0',
      undefined,
    ]);
  });

  test('gives each edge of a device on one network a kind of its own', () => {
    const doc = networkOf([
      {
        hostname: 'web',
        interfaces: [{ name: 'a b' }, { name: 'a  b' }, { name: 'a   b' }],
      },
    ]);

    // A handle's place is optional in a stored diagram.
    for (const handle of doc.nodes[1].device.interfaces) {
      delete handle.index;
    }

    const { edges } = graphOf(toGEXF(doc, { modified }).text);

    expect(edges.children.map(({ attributes }) => attributes.kind)).toEqual([
      'a b',
      '#1',
      '#1 (2)',
    ]);
  });

  test('writes a diagram that has no name, colors or place of its own', () => {
    const doc = networkOf([
      // The center of a 160 × 96 device here is the origin.
      { hostname: 'web', position: { x: -80, y: -48 } },
    ]);

    delete doc.metadata.name;
    delete doc.networks[0].color;

    const { root, nodes } = graphOf(toGEXF(doc, { modified }).text);

    expect(childOf(childOf(root, 'meta'), 'description')).toBeUndefined();
    expect(vizOf(nodeNamed(nodes, 'web'))['viz:position']).toEqual({
      x: '0',
      y: '0',
      z: '0',
    });
    // The first color of the palette, as the canvas draws the network.
    expect(vizOf(nodeNamed(nodes, 'EXP'))['viz:color']).toEqual({
      r: '47',
      g: '111',
      b: '191',
      a: '1',
    });
  });

  // Two devices whose same annotation key holds values of two types, routes
  // with and without a next hop and a cost, and a connection drawn from a
  // switch to a device.
  test('widens mixed annotation columns, writes routes, and reads either end', () => {
    const exp = addNetwork(createDocument({ name: 'Mixed' }), { name: 'EXP' });
    const sw = addNode(exp.doc, { kind: 'switch', networkId: exp.network.id });
    const device = (doc, hostname, annotations, routes = []) =>
      addNode(doc, {
        kind: 'device',
        hostname,
        interfaces: [{ name: 'eth0' }],
        spec: {
          general: { hostname },
          annotations,
          network: {
            interfaces: [{ name: 'eth0', type: 'ethernet', proto: 'dhcp' }],
            routes,
          },
        },
      });
    const a = device(sw.doc, 'a', { mixed: 1, text: 2, same: 3, wide: 4 }, [
      { destination: '10.1.0.0/24', next: '10.0.0.1', cost: 5 },
      { destination: '10.2.0.0/24', next: '10.0.0.2' },
      { destination: '0.0.0.0/0', cost: 0 },
    ]);
    const b = device(a.doc, 'b', {
      mixed: 0.5,
      text: 'two',
      same: 6,
      wide: 3000000000,
    });
    const { doc, edge } = connect(b.doc, {
      sourceNodeId: sw.node.id,
      targetNodeId: b.node.id,
      targetHandleId: b.node.device.interfaces[0].id,
    });

    expect(edge).toMatchObject({ sourceNodeId: sw.node.id });

    const { graph, nodes, edges } = graphOf(toGEXF(doc, { modified }).text);
    const byLabel = (label) =>
      valuesOf(
        nodes.children.find(({ attributes }) => attributes.label === label),
      );

    expect(columnsOf(graph, 'node')).toMatchObject({
      'annotation.mixed': { type: 'double' },
      'annotation.text': { type: 'string' },
      'annotation.same': { type: 'integer' },
      'annotation.wide': { type: 'long' },
    });
    expect(byLabel('a')).toMatchObject({
      'annotation.mixed': '1',
      'annotation.text': '2',
      routes:
        '[10.1.0.0/24 via 10.0.0.1 cost 5, 10.2.0.0/24 via 10.0.0.2, 0.0.0.0/0 cost 0]',
      route_count: '3',
    });
    expect(byLabel('b')).toMatchObject({
      'annotation.mixed': '0.5',
      'annotation.text': 'two',
    });
    expect(edges.children).toHaveLength(1);
    expect(valuesOf(edges.children[0])).toMatchObject({
      device: 'b',
      network: 'EXP',
      interface: 'eth0',
    });
  });
});
