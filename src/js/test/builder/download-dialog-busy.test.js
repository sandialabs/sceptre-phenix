// @vitest-environment happy-dom
// The Download dialog while a format is made: a ring in place of the
// button's icon, the status, one format at a time, and no second start. Then
// what it says when a format fails, and a package that the user must accept.

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

const exporters = vi.hoisted(() => ({
  exportImage: vi.fn(),
  saveText: vi.fn(),
}));

vi.mock('@/builder/exporters.js', async (importOriginal) => ({
  ...(await importOriginal()),
  ...exporters,
}));

import DownloadDialog from '@/components/builder/dialogs/DownloadDialog.vue';
import { exportFileName } from '@/builder/exporters.js';
import { useBuilderStore } from '@/builder/store.js';
import { afterPaint, busyTask } from '@/builder/busy.js';
import { builderSettings } from '@/builder/settings.js';
import { iconLibrary } from '@/builder/iconLibrary.js';
import { toMermaid } from '@/builder/mermaid.js';

import { sampleDocument } from './fixtures.js';

// Promises a test has not settled. afterEach settles them, so that the
// shared download task of a failed test does not stay busy for the next.
const pending = [];

// A promise and the function that settles it.
function deferred() {
  let resolve;
  const promise = new Promise((done) => {
    resolve = done;
  });

  pending.push(resolve);

  return { promise, resolve };
}

function open(props = {}) {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);

  store.doc = sampleDocument().doc;

  const wrapper = mount(DownloadDialog, {
    attachTo: document.body,
    props: { viewportElement: () => document.createElement('div'), ...props },
    global: { plugins: [pinia] },
  });

  return { wrapper, store };
}

const button = (wrapper, format) =>
  wrapper.get(`[data-testid="download-${format}"]`);
const statusOf = (wrapper) => wrapper.get('[role="status"]').text();

// The browser paints, then the work starts (see afterPaint in busy.js).
// This paint comes after the one that the work waits for.
async function paint() {
  await afterPaint();
  await flushPromises();
}

beforeEach(() => {
  exporters.exportImage.mockReset();
  exporters.saveText.mockReset();
});

afterEach(async () => {
  for (const resolve of pending.splice(0)) {
    resolve('data:,');
  }
  await vi.waitFor(() => expect(busyTask('download')).toBe(''));
});

describe('the Download dialog while a format is made', () => {
  test('PNG shows a ring in place of its icon and keeps its name, and the others wait', async () => {
    const image = deferred();

    exporters.exportImage.mockReturnValue(image.promise);

    const { wrapper, store } = open();
    const png = button(wrapper, 'png');

    png.element.focus();
    await png.trigger('click');

    // At once, before the image holds the page.
    expect(statusOf(wrapper)).toBe('Preparing PNG…');
    expect(png.attributes('aria-busy')).toBe('true');
    expect(png.find('[data-testid="builder-spinner"]').exists()).toBe(true);
    expect(png.find('.builder-icon').exists()).toBe(false);
    expect(png.text()).toBe('PNG');
    expect(png.attributes('aria-label')).toBeUndefined();
    expect(document.activeElement).toBe(png.element);
    for (const format of [
      'json',
      'yaml',
      'topology-yaml',
      'svg',
      'drawio',
      'gexf',
      'mermaid',
    ]) {
      expect(button(wrapper, format).attributes('aria-disabled'), format).toBe(
        'true',
      );
      expect(button(wrapper, format).attributes('aria-busy'), format).toBe(
        undefined,
      );
    }

    await vi.waitFor(() =>
      expect(exporters.exportImage).toHaveBeenCalledOnce(),
    );

    // A second press, and a press on another format, start nothing.
    await png.trigger('click');
    await button(wrapper, 'svg').trigger('click');
    await paint();
    expect(exporters.exportImage).toHaveBeenCalledOnce();
    expect(statusOf(wrapper)).toBe('Preparing PNG…');

    image.resolve('data:image/png;base64,');
    await flushPromises();

    expect(statusOf(wrapper)).toBe(
      `Downloaded ${exportFileName(store.doc, 'png')}.`,
    );
    expect(png.attributes('aria-busy')).toBeUndefined();
    expect(png.find('.builder-icon').exists()).toBe(true);
    expect(button(wrapper, 'svg').attributes('aria-disabled')).toBeUndefined();
    expect(document.activeElement).toBe(png.element);
  });

  test('a format started by a palette command shows its ring on its button', async () => {
    const image = deferred();

    exporters.exportImage.mockReturnValue(image.promise);

    const { wrapper } = open({ start: 'svg' });

    await flushPromises();

    const svg = button(wrapper, 'svg');

    expect(document.activeElement).toBe(svg.element);
    expect(svg.attributes('aria-busy')).toBe('true');
    expect(statusOf(wrapper)).toBe('Preparing SVG…');

    await vi.waitFor(() =>
      expect(exporters.exportImage).toHaveBeenCalledWith(
        expect.objectContaining({ format: 'svg' }),
      ),
    );
    image.resolve('data:image/svg+xml,');
    await flushPromises();
    expect(svg.attributes('aria-busy')).toBeUndefined();
  });

  test('Builder JSON shows its ring while the icon library is read', async () => {
    const { wrapper } = open();
    const json = button(wrapper, 'json');

    await json.trigger('click');
    expect(json.attributes('aria-busy')).toBe('true');
    expect(statusOf(wrapper)).toBe('Preparing Builder JSON…');

    await vi.waitFor(() => expect(exporters.saveText).toHaveBeenCalledOnce());
    await vi.waitFor(() =>
      expect(json.attributes('aria-busy')).toBeUndefined(),
    );
    expect(statusOf(wrapper)).toMatch(/^Downloaded .*\.json\./);
  });

  test('draw.io saves the diagram as an mxfile in the light colors, with the node icon setting', async () => {
    const { wrapper, store } = open();
    const drawio = button(wrapper, 'drawio');

    store.resolvedTheme = 'dark';
    builderSettings.showNodeIcons = false;

    try {
      await drawio.trigger('click');
      expect(drawio.attributes('aria-busy')).toBe('true');
      expect(statusOf(wrapper)).toBe('Preparing draw.io…');

      await vi.waitFor(() => expect(exporters.saveText).toHaveBeenCalledOnce());

      const [{ text, mime, fileName }] = exporters.saveText.mock.calls[0];

      expect(fileName).toBe(exportFileName(store.doc, 'drawio'));
      expect(mime).toBe('application/vnd.jgraph.mxfile');
      expect(text).toMatch(/^<mxfile host="phenix" type="device">/);
      expect(text).toContain('background="#ffffff"');
      // Devices and switches draw no icon while the setting is off.
      expect(text).not.toMatch(/style="[^"]*image=/);
      await vi.waitFor(() =>
        expect(drawio.attributes('aria-busy')).toBeUndefined(),
      );
      expect(statusOf(wrapper)).toBe(`Downloaded ${fileName}.`);
    } finally {
      builderSettings.showNodeIcons = true;
    }
  });

  test('draw.io says which custom icons it saved without their images', async () => {
    const { wrapper, store } = open();
    const [device] = store.doc.nodes.filter((node) => node.kind === 'device');

    store.doc = {
      ...store.doc,
      nodes: store.doc.nodes.map((node) =>
        node === device
          ? { ...node, device: { ...node.device, icon: 'plc' } }
          : node,
      ),
    };
    // The library lists plc, and its image could not be read.
    vi.spyOn(iconLibrary, 'ensureImages').mockResolvedValue();
    vi.spyOn(iconLibrary, 'lookup').mockImplementation((name) =>
      name === 'plc' ? { name: 'plc', id: 'p1' } : null,
    );

    try {
      await button(wrapper, 'drawio').trigger('click');
      await vi.waitFor(() => expect(exporters.saveText).toHaveBeenCalledOnce());
      await vi.waitFor(() =>
        expect(statusOf(wrapper)).toBe(
          `Downloaded ${exportFileName(store.doc, 'drawio')}. Could not read the image of the custom icon plc, so the file does not show it. Try again later.`,
        ),
      );
    } finally {
      vi.restoreAllMocks();
    }
  });

  test('Mermaid saves the diagram as a flowchart, and says what it holds', async () => {
    const { wrapper, store } = open();
    const mermaid = button(wrapper, 'mermaid');

    await mermaid.trigger('click');
    expect(mermaid.attributes('aria-busy')).toBe('true');
    expect(statusOf(wrapper)).toBe('Preparing Mermaid…');

    await vi.waitFor(() =>
      expect(mermaid.attributes('aria-busy')).toBeUndefined(),
    );
    expect(exporters.saveText).toHaveBeenCalledExactlyOnceWith({
      text: toMermaid(store.doc).text,
      mime: 'text/vnd.mermaid',
      fileName: 'sample.mmd',
      saveAs: expect.any(Function),
    });
    expect(statusOf(wrapper)).toBe(
      'Downloaded sample.mmd: 2 devices, 1 network and 1 connection.',
    );
  });

  test('the palette command of Mermaid starts its download', async () => {
    open({ start: 'mermaid' });

    await vi.waitFor(() =>
      expect(exporters.saveText).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ mime: 'text/vnd.mermaid' }),
      ),
    );
  });

  test('Mermaid saves a diagram past the default limits of Mermaid, and says so', async () => {
    const { wrapper, store } = open();
    const [edge] = store.doc.edges;

    store.doc = {
      ...store.doc,
      edges: Array.from({ length: 501 }, (_, index) => ({
        ...edge,
        id: `edge-${index}`,
      })),
    };
    await button(wrapper, 'mermaid').trigger('click');
    await vi.waitFor(() =>
      expect(statusOf(wrapper)).toBe(
        'Downloaded sample.mmd: 2 devices, 1 network and 501 connections. Some Mermaid tools refuse a diagram of this size.',
      ),
    );
    expect(exporters.saveText).toHaveBeenCalledOnce();
  });

  test('Mermaid says why a file was not saved', async () => {
    exporters.saveText.mockImplementation(() => {
      throw new Error('the disk is full');
    });

    const { wrapper } = open();

    await button(wrapper, 'mermaid').trigger('click');
    await vi.waitFor(() =>
      expect(wrapper.get('[role="alert"]').text()).toBe(
        'Could not download the Mermaid file. the disk is full',
      ),
    );
    expect(statusOf(wrapper)).toBe('');
  });

  test('edits the Inspector cannot apply disable every format', async () => {
    const { wrapper } = open({
      unapplied: { title: 'Device alpha', fields: ['Memory'] },
    });

    for (const format of [
      'json',
      'png',
      'drawio',
      'gexf',
      'mermaid',
      'package',
    ]) {
      const target = button(wrapper, format);

      expect(target.attributes('aria-disabled'), format).toBe('true');
      expect(target.attributes('disabled'), format).toBe('');
      await target.trigger('click');
    }
    await paint();

    expect(exporters.exportImage).not.toHaveBeenCalled();
    expect(exporters.saveText).not.toHaveBeenCalled();
    expect(statusOf(wrapper)).toBe('');
  });
});

describe('the Download dialog when a format is not made', () => {
  const errorOf = (wrapper) => wrapper.get('[role="alert"]').text();
  const done = () => vi.waitFor(() => expect(busyTask('download')).toBe(''));

  // Presses a format's button, and waits until the format ended.
  async function press(wrapper, format) {
    button(wrapper, format).element.focus();
    await button(wrapper, format).trigger('click');
    await paint();
    await done();
    await flushPromises();
  }

  afterEach(() => {
    vi.restoreAllMocks();
  });

  test.each([
    ['topology-yaml', 'exportTopology', 'download Topology YAML'],
    ['package', 'buildPackage', 'download the Builder package'],
  ])(
    '%s says why the server did not give it, or that its answer cannot be read',
    async (format, action, words) => {
      const { wrapper, store } = open();

      store[action] = vi
        .fn()
        .mockRejectedValueOnce(new TypeError('The answer is not a file.'))
        .mockRejectedValueOnce(new Error('Network Error'));

      await press(wrapper, format);
      expect(errorOf(wrapper)).toBe(
        `Could not ${words}. The answer is not a file.`,
      );
      await press(wrapper, format);
      expect(errorOf(wrapper)).toBe(
        `Could not ${words}. Could not reach the server. Check the connection and try again.`,
      );
      expect(statusOf(wrapper)).toBe('');
      expect(document.activeElement).toBe(button(wrapper, format).element);
      expect(exporters.saveText).not.toHaveBeenCalled();
    },
  );

  test('a picture of no canvas, and a file that cannot be saved, say why', async () => {
    const actual = await vi.importActual('@/builder/exporters.js');

    exporters.exportImage.mockImplementation(actual.exportImage);
    exporters.saveText.mockImplementation(() => {
      throw new Error('The disk is full.');
    });

    const { wrapper } = open({ viewportElement: undefined });

    for (const [format, message] of [
      ['png', 'Could not download the image. The canvas is not ready.'],
      ['drawio', 'Could not download the draw.io file. The disk is full.'],
      ['gexf', 'Could not download the GEXF file. The disk is full.'],
    ]) {
      await press(wrapper, format);
      expect(errorOf(wrapper)).toBe(message);
      expect(statusOf(wrapper)).toBe('');
    }
  });

  test.each([
    ['forbidden', 'your role cannot read scenario ntp'],
    ['missing', 'scenario ntp is not on this server'],
    ['invalid', 'scenario ntp is not on this server'],
    ['error', 'could not read scenario ntp'],
  ])(
    'a graph without the apps of a scenario whose read is %s says so',
    async (problem, reason) => {
      const { wrapper, store } = open();

      store.doc = { ...store.doc, scenarios: ['ntp'] };
      store.readScenario = async () => ({ content: null, problem });
      await press(wrapper, 'gexf');

      expect(statusOf(wrapper)).toMatch(/^Downloaded sample\.gexf: /);
      expect(statusOf(wrapper)).toContain(
        ` It lists no scenario apps: ${reason}.`,
      );
    },
  );

  test.each(['json', 'yaml'])(
    'the palette command of Builder %s starts its download',
    async (start) => {
      open({ start });

      await vi.waitFor(() =>
        expect(exporters.saveText).toHaveBeenCalledExactlyOnceWith(
          expect.objectContaining({ fileName: `sample.${start}` }),
        ),
      );
    },
  );

  test('a YAML package that names what it does not carry is saved once, only when the user says so', async () => {
    const { wrapper, store } = open();

    store.buildPackage = vi.fn(async () => ({
      package: { requirements: { apps: ['ntp'] } },
      warnings: [
        'The app ntp is not in the package.',
        { code: 'package.image', message: 'An image is not in the package.' },
      ],
    }));
    await wrapper
      .get('[data-testid="download-package-format"]')
      .setValue('yaml');
    await press(wrapper, 'package');

    // An older server sends a warning as text, which has no code.
    expect(
      wrapper
        .findAll('[data-testid="download-package-warning"]')
        .map((item) => [
          item.text().replace(/\s+/g, ' '),
          item.find('[data-testid="issue-code"]').exists(),
        ]),
    ).toEqual([
      ['Warning: The app ntp is not in the package.', false],
      ['Warning: An image is not in the package. package.image', true],
    ]);
    expect(
      wrapper.get('[data-testid="download-package-held"] > p').text(),
    ).toContain('2 items');
    expect(exporters.saveText).not.toHaveBeenCalled();

    const save = wrapper.get('[data-testid="download-package-save"]');

    expect(document.activeElement).toBe(save.element);
    save.element.click();
    save.element.click();
    await flushPromises();

    expect(exporters.saveText).toHaveBeenCalledExactlyOnceWith({
      text: expect.stringMatching(/^requirements:\n/),
      mime: 'text/yaml',
      fileName: expect.stringMatching(/\.yaml$/),
      saveAs: expect.any(Function),
    });
    expect(document.activeElement).toBe(button(wrapper, 'package').element);
  });

  test('a package that the server sends after the dialog closed is not saved', async () => {
    const { wrapper, store } = open();
    const built = deferred();

    store.buildPackage = vi.fn(() => built.promise);
    await button(wrapper, 'package').trigger('click');
    await vi.waitFor(() => expect(store.buildPackage).toHaveBeenCalled());
    wrapper.unmount();
    built.resolve({ package: {}, warnings: [] });
    await done();

    expect(exporters.saveText).not.toHaveBeenCalled();
  });
});
