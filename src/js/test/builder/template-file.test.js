// @vitest-environment node
// Template files: what Download writes, what Import reads, and the store's
// import of a file into the user's library.

import { readFileSync } from 'node:fs';

import { beforeEach, describe, expect, test, vi } from 'vitest';
import { createPinia, setActivePinia } from 'pinia';

const phenix = vi.hoisted(() => ({ username: 'alice', role: null }));

vi.mock('@/store.js', () => ({ usePhenixStore: () => phenix }));

const api = vi.hoisted(() => ({
  listTemplates: vi.fn(),
  createTemplates: vi.fn(),
}));

vi.mock('@/builder/api.js', async (importOriginal) => {
  const actual = await importOriginal();

  return { ...actual, builderApi: api };
});

import { createBuilderApi } from '@/builder/api.js';
import { toYAMLString } from '@/builder/exporters.js';
import { savedTemplateIcons } from '@/builder/iconLibrary.js';
import { createDocument } from '@/builder/model.js';
import { LibraryError, useBuilderStore } from '@/builder/store.js';
import {
  MAX_TEMPLATE_FILE_BYTES,
  TEMPLATE_FILE_SCHEMA_URI,
  exportTemplateFile,
  importProblem,
  importedMessage,
  isTemplateFileValue,
  parseTemplateFile,
  templateFileIssues,
  templateFileName,
  templateFileOf,
  uniqueCollectionName,
  uniqueTemplateNames,
} from '@/builder/templateFile.js';
import {
  PRELOADED_GROUP_LABEL,
  collectionNames,
  paletteTemplateGroups,
  preloadedGroupLabel,
  showChoices,
  shownList,
  templateByKey,
  templateOrigin,
} from '@/builder/templates.js';
import CODES from '@/builder/schema/codes.json';
import {
  MAX_TEMPLATE_DESCRIPTION_BYTES,
  MAX_TEMPLATE_NAME_BYTES,
} from '@/builder/validate.js';

import { libraryOf } from './fixtures.js';
import { ICON_DATA } from './png.js';

// An issue of a template file, as templateFileIssues reports it.
function fileIssue(code, path, message) {
  return { code, path, message, level: 'error', severity: 'error' };
}

// A template as the server lists it, of any source.
function listed(id, init = {}) {
  return {
    id,
    source: 'library',
    name: id.toUpperCase(),
    description: '',
    device: {
      iconKey: 'server',
      spec: {
        type: 'VirtualMachine',
        general: { hostname: id, description: '', vm_type: 'kvm' },
        hardware: { os_type: 'linux', vcpus: 2, drives: [{ image: 'a.qc2' }] },
        network: { interfaces: [] },
      },
    },
    version: 1,
    etag: '"1"',
    collections: [],
    ...init,
  };
}

// An icon library that holds the icons it is given, by name.
function fakeLibrary(icons = {}) {
  const held = new Map(
    Object.entries(icons).map(([name, data]) => [name.toLowerCase(), data]),
  );

  return {
    load: vi.fn(async () => {}),
    lookup: (name) =>
      held.has(String(name).toLowerCase())
        ? { name, data: held.get(String(name).toLowerCase()) }
        : null,
    upload: vi.fn(async ({ name, data }) => {
      held.set(name.toLowerCase(), data);

      return { icon: { name, data } };
    }),
    failure: (error) => `${error.message}.`,
  };
}

// The text of a template file holding the given value, as YAML.
function fileText(value) {
  return toYAMLString({
    $schema: TEMPLATE_FILE_SCHEMA_URI,
    name: 'Plant floor',
    templates: [
      {
        name: 'PLC',
        device: { spec: { general: { hostname: 'plc' } } },
      },
    ],
    ...value,
  });
}

describe('the server’s collections', () => {
  // The listing of a server with two template files.
  function listing() {
    return {
      templates: [listed('plc')],
      collections: [],
      preloaded: [
        {
          collection: {
            id: 'server-a',
            source: 'preloaded',
            name: 'NLR Node Templates',
            templateIds: ['server-t1', 'server-t2'],
          },
          templates: [
            listed('server-t1', { source: 'preloaded' }),
            listed('server-t2', { source: 'preloaded' }),
          ],
        },
        {
          collection: {
            id: 'server-b',
            name: 'Sandia Node Templates',
            templateIds: ['server-t3'],
          },
          templates: [listed('server-t3')],
        },
        { templates: [listed('orphan')] },
      ],
      damaged: false,
      limits: {},
    };
  }

  test('the API client lists them after the library’s own, as source preloaded', async () => {
    const client = createBuilderApi({
      get: async () => ({ data: listing() }),
    });
    const library = await client.listTemplates();

    expect(library.templates.map((item) => [item.id, item.source])).toEqual([
      ['plc', 'library'],
      ['server-t1', 'preloaded'],
      ['server-t2', 'preloaded'],
      ['server-t3', 'preloaded'],
    ]);
    expect(library.collections.map((item) => [item.id, item.source])).toEqual([
      ['server-a', 'preloaded'],
      ['server-b', 'preloaded'],
    ]);
  });

  test('the palette, the Show field and the keys list them by collection', async () => {
    const client = createBuilderApi({
      get: async () => ({ data: listing() }),
    });
    const read = await client.listTemplates();
    const library = libraryOf({});

    library.items = read.templates;
    library.collections = read.collections;

    const groups = paletteTemplateGroups(createDocument(), library);

    // Each server collection's section says it is the server's, as the Node
    // Templates tab's Server source does, and each entry that it is read only.
    expect(groups.map((group) => [group.id, group.label])).toEqual([
      ['library', 'Library'],
      ['preloaded:server-a', 'Server: NLR Node Templates'],
      ['preloaded:server-b', 'Server: Sandia Node Templates'],
      ['builtin', 'Built-In'],
    ]);
    expect(groups[1].entries[0]).toMatchObject({
      key: 'preloaded:server-t1',
      source: 'preloaded',
      testid: 'palette-template-preloaded-server-t1',
      description: 'From the read-only server collection NLR Node Templates.',
    });
    expect(preloadedGroupLabel('')).toBe(PRELOADED_GROUP_LABEL);
    expect(templateByKey(null, 'preloaded:server-t3', library).id).toBe(
      'server-t3',
    );
    expect(templateByKey(null, 'library:server-t3', library)).toBeUndefined();

    const choices = showChoices(library);

    expect(choices.preloadedCollections).toEqual([
      { value: 'preloaded:server-a', label: 'NLR Node Templates' },
      { value: 'preloaded:server-b', label: 'Sandia Node Templates' },
    ]);
    expect(choices.collections).toEqual([]);

    const shown = shownList(library, 'preloaded:server-a');

    expect(shown.source).toBe('preloaded');
    expect(shown.collection.name).toBe('NLR Node Templates');
    expect(shown.templates.map((item) => item.id)).toEqual([
      'server-t1',
      'server-t2',
    ]);
    expect(shownList(library, 'preloaded:gone')).toBeNull();
    // The library's list holds none of them.
    expect(shownList(library, '').templates.map((item) => item.id)).toEqual([
      'plc',
    ]);
    expect(templateOrigin(shown.templates[0])).toBe(
      'Read from a template file on the phēnix server.',
    );
  });

  test('a collection without a name or templates, and a template listed twice', async () => {
    const template = listed('server-t1', { source: 'preloaded' });
    const library = libraryOf({
      templates: [template, { ...template }],
      collections: [
        { source: 'preloaded', id: 'a', name: '', templateIds: ['server-t1'] },
        { source: 'preloaded', id: 'b', name: 'B' },
      ],
    });

    delete library.collections[1].templateIds;

    const [server] = paletteTemplateGroups(createDocument(), library);

    expect(server.label).toBe('Server');
    expect(server.entries.map(({ description }) => description)).toEqual([
      'From a read-only server collection.',
    ]);
    expect(shownList(library, 'preloaded:b').templates).toEqual([]);
    expect(collectionNames(library, template)).toEqual(['']);
  });
});

describe('exporting templates', () => {
  test('the file holds the templates without ids, and the icons they name', () => {
    const plc = listed('plc', { description: 'Controller' });
    const hmi = listed('hmi', { source: 'builtin' });
    const rtu = listed('rtu', { source: 'preloaded' });

    plc.device.icon = 'plc-icon';
    rtu.device.icon = 'gone';

    const { file, missing, left } = templateFileOf(
      {
        name: 'Plant floor',
        description: 'Control network',
        templates: [plc, hmi, rtu],
      },
      fakeLibrary({ 'plc-icon': ICON_DATA }),
    );

    expect(file).toEqual({
      $schema: TEMPLATE_FILE_SCHEMA_URI,
      name: 'Plant floor',
      description: 'Control network',
      templates: [
        { name: 'PLC', description: 'Controller', device: plc.device },
        { name: 'HMI', device: hmi.device },
        { name: 'RTU', device: rtu.device },
      ],
      icons: { 'plc-icon': { data: ICON_DATA } },
    });
    expect(missing).toEqual(['gone']);
    expect(left).toEqual([]);
  });

  test('the YAML it saves reads back as the same file', () => {
    const plc = listed('plc', { description: 'Controller: "PLC" #1' });

    plc.device.icon = 'plc-icon';

    const saved = {};
    const result = exportTemplateFile(
      { name: 'Plant / Floor', templates: [plc, listed('hmi')] },
      {
        library: fakeLibrary({ 'plc-icon': ICON_DATA }),
        saveAs: (blob, fileName) => Object.assign(saved, { blob, fileName }),
        BlobCtor: class {
          constructor(parts, options) {
            this.text = parts.join('');
            this.type = options.type;
          }
        },
      },
    );

    expect(saved.fileName).toBe('plant-floor.templates.yaml');
    expect(saved.blob.type).toBe('text/yaml;charset=utf-8');
    expect(result.message).toBe(
      'Downloaded 2 templates to plant-floor.templates.yaml.',
    );

    // An icon's base64 stays on one line, past the usual width.
    expect(saved.blob.text).toContain(
      `icons:\n  plc-icon:\n    data: ${ICON_DATA}\n`,
    );

    const read = parseTemplateFile(saved.blob.text);

    expect(read).toEqual({ ok: true, file: result.file });
    expect(read.file.templates[0].device.spec.hardware.vcpus).toBe(2);
  });

  test('what the page says of icons the file does not carry', () => {
    const plc = listed('plc');

    plc.device.icon = 'gone';

    const saved = {};
    const { message } = exportTemplateFile(
      { name: 'PLC', templates: [plc] },
      {
        library: fakeLibrary(),
        saveAs: (_, fileName) => (saved.fileName = fileName),
        BlobCtor: class {},
      },
    );

    expect(message).toBe(
      "Downloaded 1 template to plc.templates.yaml. It does not carry the custom icon gone, because the server's icon library does not have it.",
    );

    // More icons than a file carries, and two the library lacks.
    const many = Array.from({ length: 53 }, (_, i) => {
      const template = listed(`t${i}`);

      template.device.icon = `icon-${i}`;

      return template;
    });
    const icons = Object.fromEntries(
      many.slice(2).map(({ device }) => [device.icon, ICON_DATA]),
    );

    expect(
      exportTemplateFile(
        { name: 'Many', templates: many },
        { library: fakeLibrary(icons), saveAs: () => {}, BlobCtor: class {} },
      ).message,
    ).toBe(
      "Downloaded 53 templates to many.templates.yaml. It does not carry the custom icons icon-0 and icon-1, because the server's icon library does not have them. It carries at most 50 custom icons, so it does not carry icon-52.",
    );
  });

  test('names that differ only in case are numbered apart, so the file imports and loads', () => {
    // A library may hold such names, from different sources.
    const mine = listed('plc', { name: 'PLC' });
    const theirs = listed('plc2', {
      name: 'plc',
      createdBy: 'bob',
      source: 'library',
    });
    const numbered = listed('plc3', { name: 'PLC (2)' });
    const spaced = listed('plc4', { name: ' Plc ' });

    const saved = {};
    const result = exportTemplateFile(
      { name: 'Plant', templates: [mine, theirs, numbered, spaced] },
      {
        library: fakeLibrary(),
        saveAs: (blob, fileName) => Object.assign(saved, { blob, fileName }),
        BlobCtor: class {
          constructor(parts) {
            this.text = parts.join('');
          }
        },
      },
    );

    // The first keeps its name. A later one takes the first number no
    // template of the file has.
    expect(result.file.templates.map((template) => template.name)).toEqual([
      'PLC',
      'plc (3)',
      'PLC (2)',
      'Plc (4)',
    ]);
    expect(result.message).toBe(
      'Downloaded 4 templates to plant.templates.yaml. Renamed "plc" to "plc (3)" and " Plc " to "Plc (4)" in the file, because the template names of a file must differ, ignoring case.',
    );
    expect(parseTemplateFile(saved.blob.text)).toEqual({
      ok: true,
      file: result.file,
    });
  });

  test('a numbered name stays within the name limit', () => {
    const long = 'é'.repeat(MAX_TEMPLATE_NAME_BYTES / 2);
    const { templates, renamed } = uniqueTemplateNames([
      { name: long },
      { name: long.toUpperCase() },
      { name: 'Other' },
    ]);

    expect(templates[0].name).toBe(long);
    expect(templates[1].name.endsWith(' (2)')).toBe(true);
    expect(
      new TextEncoder().encode(templates[1].name).length,
    ).toBeLessThanOrEqual(MAX_TEMPLATE_NAME_BYTES);
    expect(templates[2]).toEqual({ name: 'Other' });
    expect(renamed).toEqual([
      { from: long.toUpperCase(), to: templates[1].name },
    ]);
    // Names that differ are left as they are.
    expect(uniqueTemplateNames([{ name: 'A' }, { name: 'B' }])).toEqual({
      templates: [{ name: 'A' }, { name: 'B' }],
      renamed: [],
    });
  });

  // The names the server compares alike (TestTemplateFileNamesCorpus): import
  // refuses what the server refuses, and export numbers them apart.
  describe('the template names corpus shared with the server', () => {
    const corpus = JSON.parse(
      readFileSync(
        new URL(
          '../../../go/types/builder/testdata/template-file-names.json',
          import.meta.url,
        ),
      ),
    );

    // A template file of templates with these names.
    const fileOf = (names) => ({
      $schema: TEMPLATE_FILE_SCHEMA_URI,
      name: 'Names',
      templates: names.map((name) => ({
        name,
        device: { spec: { general: { hostname: 'h' } } },
      })),
    });

    test('holds cases', () => {
      expect(corpus.cases.length).toBeGreaterThan(0);
    });

    test.each(corpus.cases.map((entry) => [entry.name, entry]))(
      '%s',
      (_, { names, duplicate }) => {
        const last = names.length - 1;
        const refusal = `template name "${names[last]}" is also the name of`;
        const issues = templateFileIssues(fileOf(names)).filter(
          (issue) =>
            issue.path === `templates[${last}].name` &&
            issue.message.startsWith(refusal),
        );

        expect(issues).toHaveLength(duplicate ? 1 : 0);

        const { renamed } = uniqueTemplateNames(
          names.map((name) => ({ name })),
        );

        expect(renamed.map(({ from }) => from)).toEqual(
          duplicate ? [names[last]] : [],
        );
      },
    );
  });

  test('a template’s icon size goes into the file and reads back', () => {
    const plc = listed('plc');

    plc.device.iconSize = 'large';

    const { file } = templateFileOf({ name: 'Plant', templates: [plc] });

    expect(file.templates[0].device.iconSize).toBe('large');

    const read = parseTemplateFile(toYAMLString(file));

    expect(read.ok).toBe(true);
    expect(read.file.templates[0].device.iconSize).toBe('large');
  });

  test('a file name is safe, and never hidden', () => {
    expect(templateFileName('NLR Node Templates')).toBe(
      'nlr-node-templates.templates.yaml',
    );
    expect(templateFileName('..hidden')).toBe('hidden.templates.yaml');
    expect(templateFileName('  ')).toBe('node-templates.templates.yaml');
    expect(templateFileName('')).toBe('node-templates.templates.yaml');
    expect(templateFileName('Ünïcode')).toBe('n-code.templates.yaml');
  });
});

describe('reading a template file', () => {
  test('JSON and YAML read alike', () => {
    const yaml = parseTemplateFile(fileText({ description: 'd' }));
    const json = parseTemplateFile(JSON.stringify(yaml.file));

    expect(yaml.ok).toBe(true);
    expect(json).toEqual(yaml);
    expect(yaml.file).toEqual({
      $schema: TEMPLATE_FILE_SCHEMA_URI,
      name: 'Plant floor',
      description: 'd',
      templates: [
        { name: 'PLC', device: { spec: { general: { hostname: 'plc' } } } },
      ],
    });
  });

  test('what keeps a file from being read says why', () => {
    expect(parseTemplateFile('  ')).toEqual({
      ok: false,
      error: 'The file is empty.',
      issues: [],
    });
    expect(parseTemplateFile('a: &x 1\nb: *x\n').error).toMatch(
      /^YAML aliases \(\*name\) are not supported\./,
    );
    expect(parseTemplateFile('a: [1').error).toMatch(
      /^The file is neither JSON nor YAML: /,
    );
    expect(parseTemplateFile(fileText({ templates: {} })).error).toBe(
      'This is not a template file. templates: expected a list.',
    );
    expect(parseTemplateFile(fileText({ icons: [] })).error).toBe(
      'This is not a template file. icons: expected an object.',
    );
    expect(parseTemplateFile('[1, 2]').error).toBe(
      'This is not a template file. file: expected an object.',
    );
    expect(parseTemplateFile(fileText({ author: 'alice' })).error).toBe(
      'This is not a template file. file: unknown field "author".',
    );
    expect(
      parseTemplateFile(
        fileText({ templates: [{ id: 'x', name: 'PLC', device: {} }] }),
      ).error,
    ).toBe('This is not a template file. templates[0]: unknown field "id".');
    expect(
      parseTemplateFile(
        fileText({
          templates: [{ name: 'PLC', device: { hostname: 'plc', spec: {} } }],
        }),
      ).error,
    ).toBe(
      'This is not a template file. templates[0].device: unknown field "hostname".',
    );
    expect(parseTemplateFile(fileText({ name: 12 })).error).toBe(
      'This is not a template file. name: expected text.',
    );

    const large = `${fileText({})}#${'x'.repeat(MAX_TEMPLATE_FILE_BYTES)}\n`;

    expect(parseTemplateFile(large).error).toBe(
      'The file is larger than the 8 MiB limit.',
    );
  });

  test('a file that is not valid lists each problem where it is', () => {
    const template = (name) => ({
      name,
      device: { spec: { general: { hostname: 'h' } } },
    });
    const read = parseTemplateFile(
      fileText({
        $schema: 'https://phenix.sandia.gov/schemas/builder/v1',
        name: '',
        templates: [
          template('Router'),
          { name: 'Bad', device: { icon: 'a b', spec: {} } },
          template('router'),
        ],
        icons: { 'plc-icon': { data: 'aGVsbG8=' } },
      }),
    );

    expect(read.ok).toBe(false);
    expect(read.error).toBe(
      'You cannot import this template file (6 problems):',
    );
    expect(read.issues).toEqual([
      fileIssue(
        'template.file.schema-mismatch',
        '$schema',
        `template file schema must be "${TEMPLATE_FILE_SCHEMA_URI}", not "https://phenix.sandia.gov/schemas/builder/v1"`,
      ),
      fileIssue(
        'template.collection-name.required',
        'name',
        'a collection needs a name',
      ),
      fileIssue(
        'template.hostname.required',
        'templates[1].device.spec.general.hostname',
        'a template needs a hostname',
      ),
      fileIssue(
        'template.icon.invalid',
        'templates[1].device.icon',
        'icon name "a b" must be 1 to 64 letters, digits, "_", "@", "." or "-"',
      ),
      fileIssue(
        'template.name.duplicate',
        'templates[2].name',
        'template name "router" is also the name of templates[0], ignoring case',
      ),
      fileIssue(
        'icon.png.invalid',
        'icons',
        expect.stringMatching(/^icon "plc-icon" is not an accepted PNG/),
      ),
    ]);
  });

  // The server reads a value left out, or null, as an empty one.
  test('a file may leave out any value, and lists what it needs', () => {
    const codes = (file) =>
      parseTemplateFile(JSON.stringify(file)).issues.map(
        ({ code, path }) => `${code} ${path}`,
      );

    expect(codes({})).toEqual([
      'template.file.schema-mismatch $schema',
      'template.collection-name.required name',
      'template.file.empty templates',
    ]);
    expect(
      codes({
        $schema: TEMPLATE_FILE_SCHEMA_URI,
        name: 'Plant',
        templates: [{ name: null, device: null }],
        icons: null,
      }),
    ).toEqual([
      'template.name.required templates[0].name',
      'template.spec.required templates[0].device.spec',
    ]);
  });

  test('a file holds one to 200 templates', () => {
    expect(parseTemplateFile(fileText({ templates: [] })).issues).toEqual([
      fileIssue(
        'template.file.empty',
        'templates',
        'a template file needs at least one template',
      ),
    ]);

    const many = Array.from({ length: 201 }, (_, index) => ({
      name: `T${index}`,
      device: { spec: { general: { hostname: 'h' } } },
    }));

    expect(parseTemplateFile(fileText({ templates: many })).issues).toEqual([
      fileIssue(
        'template.file.too-many',
        'templates',
        'a template file can have at most 200 templates, not 201',
      ),
    ]);
  });

  test('a collection’s name and description carry the codes the server gives them', () => {
    const codes = (init) =>
      templateFileIssues({
        $schema: TEMPLATE_FILE_SCHEMA_URI,
        name: 'Plant floor',
        templates: [
          { name: 'PLC', device: { spec: { general: { hostname: 'plc' } } } },
        ],
        ...init,
      }).map((issue) => issue.code);

    expect(codes({ name: 'x'.repeat(MAX_TEMPLATE_NAME_BYTES + 1) })).toEqual([
      'template.collection-name.too-long',
    ]);
    expect(codes({ name: 'a\u0007b' })).toEqual([
      'template.collection-name.control',
    ]);
    expect(
      codes({ description: 'x'.repeat(MAX_TEMPLATE_DESCRIPTION_BYTES + 1) }),
    ).toEqual(['template.collection-description.too-long']);
    expect(codes({ description: 'a\u0007b' })).toEqual([
      'template.collection-description.control',
    ]);
  });

  test('every code a template file issue has is one the server knows', () => {
    const read = parseTemplateFile(
      fileText({
        $schema: '',
        name: 'a\u0007b',
        description: 'x'.repeat(MAX_TEMPLATE_DESCRIPTION_BYTES + 1),
        templates: [
          { name: 'A', device: { iconKey: 'nope', spec: {} } },
          { name: 'a', device: { spec: { general: { hostname: 'h' } } } },
        ],
        icons: { 'bad name': { data: 'aGVsbG8=' } },
      }),
    );

    expect(read.issues.length).toBeGreaterThan(5);
    read.issues.forEach((issue) => {
      expect(CODES[issue.code], issue.code).toMatchObject({
        severity: 'error',
      });
      expect(issue).toMatchObject({ level: 'error', severity: 'error' });
    });
  });
});

describe('the collection an import makes', () => {
  test('a name a collection of the library has gets a number', () => {
    expect(uniqueCollectionName('Plant', [])).toBe('Plant');
    expect(uniqueCollectionName('Plant', ['plant'])).toBe('Plant (2)');
    expect(uniqueCollectionName('Plant', ['Plant', 'Plant (2)'])).toBe(
      'Plant (3)',
    );

    const long = 'é'.repeat(MAX_TEMPLATE_NAME_BYTES / 2);
    const numbered = uniqueCollectionName(long, [long]);

    expect(numbered.endsWith(' (2)')).toBe(true);
    expect(new TextEncoder().encode(numbered).length).toBeLessThanOrEqual(
      MAX_TEMPLATE_NAME_BYTES,
    );
  });

  test('a library holds so many templates and collections', () => {
    const library = libraryOf({
      templates: [{ id: 'a' }, { id: 'b' }, { id: 'c', source: 'preloaded' }],
      collections: [{ id: 'c1' }],
    });

    expect(importProblem({ ...library, limits: { templates: 3 } }, 1)).toBe('');
    expect(importProblem({ ...library, limits: { templates: 3 } }, 2)).toBe(
      'The library can have at most 3 templates, and this file would exceed that. Delete some templates first.',
    );
    expect(
      importProblem(
        { ...library, limits: { templates: 9, collections: 1 } },
        1,
      ),
    ).toBe(
      'The library can have at most 1 collections. Delete a collection first.',
    );
    expect(importedMessage('Plant', 2)).toBe(
      'Imported 2 templates as collection Plant.',
    );
  });
});

describe('importing a template file in the store', () => {
  let store;

  beforeEach(() => {
    setActivePinia(createPinia());
    store = useBuilderStore();
    api.listTemplates.mockReset();
    api.createTemplates.mockReset();
    api.listTemplates.mockResolvedValue({
      templates: [listed('plc')],
      collections: [
        { id: 'c1', source: 'library', name: 'Plant floor' },
        {
          id: 'server-1',
          source: 'preloaded',
          name: 'Server floor',
          templateIds: [],
        },
      ],
      builtins: [],
      damaged: false,
      limits: {},
    });
    api.createTemplates.mockResolvedValue({ created: [], collection: null });
  });

  test('the templates go to the library as a new collection, and the icons first', async () => {
    const read = parseTemplateFile(
      fileText({
        description: 'From the plant',
        templates: [
          {
            name: 'PLC',
            device: {
              icon: 'new-icon',
              spec: { general: { hostname: 'plc' } },
            },
          },
          {
            name: 'HMI',
            device: { icon: 'taken', spec: { general: { hostname: 'hmi' } } },
          },
        ],
        icons: {
          'new-icon': { data: ICON_DATA },
          taken: { data: ICON_DATA },
        },
      }),
    );
    const library = fakeLibrary({ taken: 'other bytes' });

    await store.fetchTemplates();

    const imported = await store.importTemplateFile(read.file, { library });

    expect(library.upload).toHaveBeenCalledExactlyOnceWith({
      name: 'new-icon',
      data: ICON_DATA,
    });
    expect(imported).toEqual({
      collection: 'Plant floor (2)',
      templates: 2,
      warnings: [
        "The server has a different icon named taken. The imported templates show the server's icon.",
      ],
    });
    expect(api.createTemplates).toHaveBeenCalledExactlyOnceWith({
      templates: read.file.templates,
      collection: { name: 'Plant floor (2)', description: 'From the plant' },
    });
  });

  test('a template’s icon size comes along into the library', async () => {
    const read = parseTemplateFile(
      fileText({
        templates: [
          {
            name: 'PLC',
            device: {
              iconSize: 'medium',
              spec: { general: { hostname: 'plc' } },
            },
          },
        ],
      }),
    );

    expect(read.ok).toBe(true);

    await store.fetchTemplates();
    await store.importTemplateFile(read.file, { library: fakeLibrary() });

    const [request] = api.createTemplates.mock.calls[0];

    expect(request.templates[0].device.iconSize).toBe('medium');
  });

  test('an icon size the Builder does not know keeps a file from being imported', () => {
    const read = parseTemplateFile(
      fileText({
        templates: [
          {
            name: 'PLC',
            device: {
              iconSize: 'huge',
              spec: { general: { hostname: 'plc' } },
            },
          },
        ],
      }),
    );

    expect(read.ok).toBe(false);
    expect(read.issues.map((issue) => issue.path)).toEqual([
      'templates[0].device.iconSize',
    ]);
  });

  test('an icon the library refuses does not stop the import', async () => {
    const read = parseTemplateFile(
      fileText({
        name: 'Server floor',
        templates: [
          {
            name: 'PLC',
            device: {
              icon: 'new-icon',
              spec: { general: { hostname: 'plc' } },
            },
          },
        ],
        icons: { 'new-icon': { data: ICON_DATA } },
      }),
    );
    const library = fakeLibrary();

    library.upload.mockRejectedValue(new Error('the icon library is full'));
    await store.fetchTemplates();

    const imported = await store.importTemplateFile(read.file, { library });

    // A server collection's name is not one of the library's.
    expect(imported.collection).toBe('Server floor');
    expect(imported.warnings).toEqual([
      'Could not add custom icon new-icon to the server: the icon library is full. Imported templates that use it show their built-in icon.',
    ]);
    expect(api.createTemplates).toHaveBeenCalledTimes(1);
  });

  test('a library that would be too full takes nothing', async () => {
    api.listTemplates.mockResolvedValue({
      templates: [listed('plc')],
      collections: [],
      builtins: [],
      limits: { templates: 1 },
    });
    await store.fetchTemplates();

    const read = parseTemplateFile(fileText({}));

    await expect(
      store.importTemplateFile(read.file, { library: fakeLibrary() }),
    ).rejects.toBeInstanceOf(LibraryError);
    expect(api.createTemplates).not.toHaveBeenCalled();
  });
});

// Library templates carry no icons, so Save to library first puts the
// diagram's custom icon copy into the icon library, under its name.
describe('saving a template of the diagram to the library', () => {
  let store;

  // A template of the diagram naming the custom icon `icon`.
  const diagramTemplate = (icon) => ({
    id: 'd1',
    name: 'PLC',
    device: { icon, spec: { general: { hostname: 'plc' } } },
  });

  beforeEach(() => {
    setActivePinia(createPinia());
    store = useBuilderStore();
    store.doc = {
      ...createDocument(),
      icons: { 'plc-icon': { data: ICON_DATA }, other: { data: ICON_DATA } },
    };
    api.listTemplates.mockReset();
    api.createTemplates.mockReset();
    api.listTemplates.mockResolvedValue({
      templates: [],
      collections: [],
      builtins: [],
      limits: {},
    });
    api.createTemplates.mockResolvedValue({ created: [], collection: null });
  });

  test('adds the diagram’s copy of its icon to the icon library first', async () => {
    const library = fakeLibrary();
    const warnings = await store.saveTemplateToLibrary(
      diagramTemplate('plc-icon'),
      { library },
    );

    expect(warnings).toEqual([]);
    // Only the icon the template names, under its name.
    expect(library.upload).toHaveBeenCalledExactlyOnceWith({
      name: 'plc-icon',
      data: ICON_DATA,
    });
    expect(library.upload.mock.invocationCallOrder[0]).toBeLessThan(
      api.createTemplates.mock.invocationCallOrder[0],
    );
    expect(api.createTemplates).toHaveBeenCalledExactlyOnceWith({
      templates: [
        {
          name: 'PLC',
          device: {
            icon: 'plc-icon',
            spec: { general: { hostname: 'plc' } },
          },
        },
      ],
      collection: null,
    });
    // The diagram keeps its copies.
    expect(Object.keys(store.doc.icons)).toEqual(['plc-icon', 'other']);
  });

  test('an icon the library has, or one the diagram has no copy of, uploads nothing', async () => {
    const library = fakeLibrary({ 'plc-icon': ICON_DATA });

    expect(
      await store.saveTemplateToLibrary(diagramTemplate('plc-icon'), {
        library,
      }),
    ).toEqual([]);
    expect(
      await store.saveTemplateToLibrary(diagramTemplate('elsewhere'), {
        library,
      }),
    ).toEqual([]);
    expect(
      await store.saveTemplateToLibrary(diagramTemplate(undefined), {
        library,
      }),
    ).toEqual([]);
    expect(library.upload).not.toHaveBeenCalled();
    expect(api.createTemplates).toHaveBeenCalledTimes(3);
  });

  test('an icon the library refuses, or has other bytes for, is a warning, and the template is saved', async () => {
    const refusing = fakeLibrary();

    refusing.upload.mockRejectedValue(new Error('the icon library is full'));

    expect(
      await store.saveTemplateToLibrary(diagramTemplate('plc-icon'), {
        library: refusing,
      }),
    ).toEqual([
      'Could not add custom icon plc-icon to the server: the icon library is full. The saved template shows its built-in icon.',
    ]);
    expect(
      await store.saveTemplateToLibrary(diagramTemplate('plc-icon'), {
        library: fakeLibrary({ 'plc-icon': 'other bytes' }),
      }),
    ).toEqual([
      "The server has a different icon named plc-icon. The saved template shows the server's icon.",
    ]);
    expect(api.createTemplates).toHaveBeenCalledTimes(2);
  });

  test('the copy is found by the name the template gives', () => {
    const icons = { 'plc-icon': { data: ICON_DATA } };

    expect(savedTemplateIcons(diagramTemplate('plc-icon'), icons)).toEqual({
      'plc-icon': { data: ICON_DATA },
    });
    expect(savedTemplateIcons(diagramTemplate('PLC-icon'), icons)).toEqual({});
    expect(savedTemplateIcons(diagramTemplate('plc-icon'), null)).toEqual({});
    expect(savedTemplateIcons(diagramTemplate(''), icons)).toEqual({});
  });
});

describe('a template file given to Upload', () => {
  const templates = [{ name: 'PLC', device: { iconKey: 'server' } }];

  test('is one when it names the template file schema', () => {
    expect(
      isTemplateFileValue({
        $schema: TEMPLATE_FILE_SCHEMA_URI,
        name: 'Plant',
        templates,
      }),
    ).toBe(true);
    // Even with keys a file may not have: Upload refuses it all the same.
    expect(
      isTemplateFileValue({ $schema: TEMPLATE_FILE_SCHEMA_URI, nodes: [] }),
    ).toBe(true);
  });

  test('is one when it names no schema and has only a list of templates and the keys of a file', () => {
    expect(isTemplateFileValue({ name: 'Plant', templates })).toBe(true);
    expect(isTemplateFileValue({ templates: [], icons: {} })).toBe(true);
    expect(isTemplateFileValue({ $schema: null, templates })).toBe(true);
  });

  test('is not a diagram, which names its own schema or has keys only a diagram has', () => {
    const diagram = createDocument();

    expect(isTemplateFileValue({ ...diagram, templates })).toBe(false);
    expect(isTemplateFileValue({ templates, nodes: [] })).toBe(false);
    expect(isTemplateFileValue({ templates, revision: 1 })).toBe(false);
    expect(
      isTemplateFileValue({ $schema: 'https://example.com/x', templates }),
    ).toBe(false);
  });

  test('is not anything else', () => {
    for (const value of [null, 'text', [], {}, { templates: {} }]) {
      expect(isTemplateFileValue(value), JSON.stringify(value)).toBe(false);
    }
  });
});
