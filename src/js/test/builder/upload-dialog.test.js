// @vitest-environment happy-dom
// Upload refuses a template file and names Import templates, while a diagram
// with its own templates still uploads. Then the sources, what each refusal
// says, and the answers that come after the dialog closed. Mounted and driven
// as a user would.

import { describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';
import YAML from 'js-yaml';

import PackageImport from '@/components/builder/dialogs/PackageImport.vue';
import UploadDialog from '@/components/builder/dialogs/UploadDialog.vue';
import { BUILTIN_TEMPLATES } from '@/builder/catalog.js';
import { MAX_DOCUMENT_BYTES } from '@/builder/decode.js';
import { iconLibrary } from '@/builder/iconLibrary.js';
import { PACKAGE_SCHEMA_URI } from '@/builder/package.js';
import { useBuilderStore } from '@/builder/store.js';
import { TEMPLATE_FILE_SCHEMA_URI } from '@/builder/templateFile.js';

import { sampleDocument } from './fixtures.js';
import { ICON_DATA } from './png.js';

const REFUSED =
  'This is a node template file, not a diagram. To add its templates to the library, select Import templates on the Node Templates tab.';

// A template file as Download writes it: one collection, no ids.
const [server] = BUILTIN_TEMPLATES;
const FILE = {
  $schema: TEMPLATE_FILE_SCHEMA_URI,
  name: 'Plant',
  templates: [
    {
      name: server.name,
      description: server.description,
      device: server.device,
    },
  ],
};

// Opens the dialog in the page, as Builder does.
function open() {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);
  const wrapper = mount(UploadDialog, {
    attachTo: document.body,
    global: { plugins: [pinia] },
  });

  return { wrapper, store, before: store.doc };
}

// Chooses `name` with `text` in the file field, as the file picker does.
async function chooseFile(wrapper, name, text) {
  const field = wrapper.get('[data-testid="upload-file"]');

  Object.defineProperty(field.element, 'files', {
    configurable: true,
    value: [new File([text], name, { type: 'application/yaml' })],
  });
  await field.trigger('change');
  await flushPromises();
}

// Pastes `text`, then selects Upload.
async function paste(wrapper, text) {
  await wrapper.get('input[value="text"]').setValue();
  await wrapper.get('[data-testid="upload-text"]').setValue(text);
  await wrapper.get('[data-testid="upload-submit"]').trigger('click');
  await flushPromises();
}

const errorOf = (wrapper) => wrapper.find('[data-testid="upload-error"]');

describe('Upload and a template file', () => {
  test('a file that names the template file schema is refused, and the error names Import templates', async () => {
    const { wrapper, store, before } = open();

    await chooseFile(wrapper, 'plant.yaml', YAML.dump(FILE));
    await wrapper.get('[data-testid="upload-submit"]').trigger('click');
    await flushPromises();

    expect(errorOf(wrapper).text()).toBe(REFUSED);
    expect(
      wrapper.get('[data-testid="upload-file"]').attributes('aria-invalid'),
    ).toBe('true');
    expect(wrapper.emitted('uploaded')).toBeUndefined();
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(store.doc).toBe(before);
  });

  test('pasted text with a list of templates and no schema is refused too, and focus moves to the text', async () => {
    const { $schema: _, ...unnamed } = FILE;
    const { wrapper } = open();

    await paste(wrapper, JSON.stringify(unnamed));

    const text = wrapper.get('[data-testid="upload-text"]');

    expect(errorOf(wrapper).text()).toBe(REFUSED);
    expect(text.attributes('aria-invalid')).toBe('true');
    expect(text.attributes('aria-describedby')).toBe('upload-error');
    expect(document.activeElement).toBe(text.element);
    expect(wrapper.emitted('uploaded')).toBeUndefined();
  });

  test('a diagram that carries its own templates uploads as a new draft', async () => {
    const { doc } = sampleDocument();
    const { wrapper, store } = open();

    await paste(
      wrapper,
      JSON.stringify({
        ...doc,
        templates: [{ ...server, id: '3f1c6f7e-2b9a-4c1d-9e8f-0a1b2c3d4e5f' }],
      }),
    );

    expect(errorOf(wrapper).exists()).toBe(false);
    expect(wrapper.emitted('uploaded')).toEqual([[{}]]);
    expect(wrapper.emitted('close')).toHaveLength(1);
    expect(store.doc.templates.map((template) => template.name)).toEqual([
      'Server',
    ]);
  });
});

describe('the Upload dialog, from the keyboard', () => {
  test('opens as a modal dialog with focus on it, and Escape asks to close it', async () => {
    const { wrapper } = open();
    const dialog = wrapper.get('dialog');

    expect(dialog.element.open).toBe(true);
    expect(document.activeElement).toBe(dialog.element);

    await dialog.trigger('keydown', { key: 'Escape' });
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('choosing another source clears the error of the last one', async () => {
    const { wrapper } = open();

    await wrapper.get('[data-testid="upload-submit"]').trigger('click');
    await flushPromises();
    expect(errorOf(wrapper).text()).toBe('Choose a file to upload.');
    expect(document.activeElement?.id).toBe('upload-file');

    await wrapper.get('input[value="text"]').setValue();
    expect(errorOf(wrapper).exists()).toBe(false);
    expect(wrapper.find('[data-testid="upload-file"]').exists()).toBe(false);
  });
});

describe('the Upload dialog, opening a published diagram', () => {
  test('a second press while it opens opens nothing more', async () => {
    const { wrapper, store } = open();
    let finish;
    const openPublished = vi
      .spyOn(store, 'openPublishedDocument')
      .mockImplementation(
        () =>
          new Promise((resolve) => {
            finish = resolve;
          }),
      );

    store.documents = [{ id: 'plant', name: 'Plant' }];
    await wrapper.get('input[value="published"]').setValue();
    await wrapper.get('[data-testid="upload-published"]').setValue('plant');

    const submit = wrapper.get('[data-testid="upload-submit"]');

    await submit.trigger('click');
    await flushPromises();
    await submit.trigger('click');
    await flushPromises();
    expect(openPublished).toHaveBeenCalledTimes(1);

    finish(true);
    await flushPromises();
    expect(wrapper.emitted('uploaded')).toEqual([[{ draftCreated: true }]]);
  });

  test('names each diagram by what it has, and says why one did not open', async () => {
    const { wrapper, store } = open();

    store.documents = [
      { id: 'p1', name: 'Plant', target: 'plant' },
      { id: 'p2', target: 'core', source: 'file' },
      { id: 'p3' },
    ];
    store.openPublishedDocument = async () => {
      store.setError('This diagram is gone.');

      return null;
    };
    await sourceOf(wrapper, 'published');

    const field = wrapper.get('[data-testid="upload-published"]');

    expect(field.findAll('option').map((option) => option.text())).toEqual([
      'Select a diagram',
      'Plant',
      'core (File)',
      'p3',
    ]);

    await field.setValue('p2');
    await submit(wrapper);
    expect(errorOf(wrapper).text()).toBe('This diagram is gone.');
    expect(
      wrapper.get('[data-testid="upload-submit"]').attributes('aria-disabled'),
    ).toBeUndefined();
    expect(wrapper.emitted('close')).toBeUndefined();
  });
});

// A promise that the test answers.
function deferred() {
  const answer = {};

  answer.promise = new Promise((resolve, reject) => {
    Object.assign(answer, { resolve, reject });
  });

  return answer;
}

const sourceOf = (wrapper, value) =>
  wrapper.get(`input[value="${value}"]`).setValue();

async function submit(wrapper) {
  await wrapper.get('[data-testid="upload-submit"]').trigger('click');
  await flushPromises();
}

// Gives a file field these files, as the file picker does.
async function choose(field, files) {
  Object.defineProperty(field.element, 'files', {
    configurable: true,
    value: files,
  });
  await field.trigger('change');
  await flushPromises();
}

describe.each([
  ['file', 'upload-file', 'Choose a file to upload.'],
  ['legacy', 'upload-legacy-file', 'Choose a file to convert.'],
])('the file field of the %s source', (source, testid, none) => {
  test('refuses a file that is too large, when chosen and on submit, and a cleared choice', async () => {
    const { wrapper, store } = open();

    store.convertLegacy = vi.fn();
    await sourceOf(wrapper, 'text');
    await sourceOf(wrapper, source);

    const field = wrapper.get(`[data-testid="${testid}"]`);
    const large = new File(['x'], 'large.json');

    Object.defineProperty(large, 'size', { value: MAX_DOCUMENT_BYTES + 1 });
    await choose(field, [large]);

    const tooLarge = errorOf(wrapper).text();

    expect(tooLarge).toContain('5 MiB');
    expect(field.attributes('aria-invalid')).toBe('true');
    await submit(wrapper);
    expect(errorOf(wrapper).text()).toBe(tooLarge);
    expect(document.activeElement).toBe(field.element);

    await choose(field, []);
    expect(errorOf(wrapper).exists()).toBe(false);
    await submit(wrapper);
    expect(errorOf(wrapper).text()).toBe(none);
    expect(store.convertLegacy).not.toHaveBeenCalled();
  });

  test('a dialog closed while the file is read sends nothing', async () => {
    const { wrapper, store, before } = open();
    const file = new File(['{}'], 'plant.json');
    const text = deferred();

    file.text = () => text.promise;
    store.convertLegacy = vi.fn();
    await sourceOf(wrapper, source);
    await choose(wrapper.get(`[data-testid="${testid}"]`), [file]);
    await submit(wrapper);
    wrapper.unmount();
    text.resolve(JSON.stringify(sampleDocument().doc));
    await flushPromises();

    expect(store.convertLegacy).not.toHaveBeenCalled();
    expect(store.doc).toBe(before);
    expect(wrapper.emitted('uploaded')).toBeUndefined();
  });
});

describe('the Upload dialog, converting a legacy diagram', () => {
  // The dialog with `name` chosen as the legacy file, and what the server
  // answers its conversion with.
  async function withLegacy(name, answer) {
    const opened = open();

    opened.store.convertLegacy = vi.fn(answer);
    await sourceOf(opened.wrapper, 'legacy');
    await choose(opened.wrapper.get('[data-testid="upload-legacy-file"]'), [
      new File(['<mxGraphModel/>'], name),
    ]);

    return opened;
  }

  const converted = (warnings = []) => ({
    document: sampleDocument().doc,
    warnings,
    source: null,
    sourceToken: 'legacy',
  });

  test('opens a conversion without warnings at once, and lets the server name one whose file has a bad name', async () => {
    const result = converted();
    const { wrapper, store } = await withLegacy(
      'pla\u0007nt.xml',
      async () => result,
    );

    // The second press sends nothing.
    wrapper.get('[data-testid="upload-submit"]').element.click();
    await submit(wrapper);

    expect(store.convertLegacy).toHaveBeenCalledExactlyOnceWith({
      content: '<mxGraphModel/>',
      name: '',
    });
    expect(store.doc.metadata.id).toBe(result.document.metadata.id);
    expect(wrapper.emitted('uploaded')).toEqual([
      [
        expect.objectContaining({
          sourceFile: 'pla\u0007nt.xml',
          sourceToken: 'legacy',
          announcement: expect.stringMatching(/Draft created\.$/),
        }),
      ],
    ]);
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('a refusal that is not about the file marks no field, and leaves focus on Convert', async () => {
    const { wrapper, store } = await withLegacy('plant.xml', async () => {
      store.setError('Your session has ended. Log in again.');

      return null;
    });

    wrapper.get('[data-testid="upload-submit"]').element.focus();
    await submit(wrapper);

    expect(errorOf(wrapper).text()).toBe(
      'Your session has ended. Log in again.',
    );
    expect(
      wrapper
        .get('[data-testid="upload-legacy-file"]')
        .attributes('aria-invalid'),
    ).toBeUndefined();
    expect(document.activeElement.dataset.testid).toBe('upload-submit');
  });

  // `closing` is what the server gives after the dialog closed.
  test.each([
    ['answers', () => converted()],
    [
      'fails',
      (store) => {
        store.setError('Could not convert the legacy diagram.');

        return null;
      },
    ],
  ])(
    'a conversion that %s after the dialog closed opens nothing and says nothing on the page',
    async (_, closing) => {
      const answer = deferred();
      const { wrapper, store, before } = await withLegacy(
        'plant.xml',
        async () => {
          await answer.promise;

          return closing(store);
        },
      );

      await submit(wrapper);
      expect(store.convertLegacy).toHaveBeenCalledOnce();
      wrapper.unmount();
      answer.resolve();
      await flushPromises();

      expect(store.doc).toBe(before);
      expect(store.error).toBe('');
    },
  );

  test('a file the server cannot convert is marked, and takes focus', async () => {
    const { wrapper, store } = await withLegacy('plant.xml', async () => {
      store.setError('Could not convert the legacy diagram.', 'content');

      return null;
    });

    wrapper.get('[data-testid="upload-submit"]').element.focus();
    await submit(wrapper);

    const file = wrapper.get('[data-testid="upload-legacy-file"]');

    expect(errorOf(wrapper).text()).toBe(
      'Could not convert the legacy diagram.',
    );
    expect(file.attributes('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(file.element);
  });

  // The warnings go with the button that had focus.
  test('a converted diagram that the editor refuses brings the form back, with the reason and focus on its field', async () => {
    const { wrapper, store } = await withLegacy('plant.xml', async () =>
      converted(['A line was not imported.']),
    );

    await submit(wrapper);
    expect(document.activeElement.dataset.testid).toBe('upload-continue');

    refuseDocuments(store);
    await wrapper.get('[data-testid="upload-continue"]').trigger('click');
    await flushPromises();

    expect(errorOf(wrapper).text()).toBe('Could not read the diagram.');
    expect(document.activeElement.dataset.testid).toBe('upload-legacy-file');
    expect(wrapper.emitted('uploaded')).toBeUndefined();
  });
});

// The store refuses each document, as it does one that it cannot decode.
function refuseDocuments(store) {
  store.setDocument = vi.fn(() => {
    store.setError('Could not read the diagram.');

    return null;
  });
}

describe('the Upload dialog, given a package or custom icons', () => {
  const pkg = (document = sampleDocument().doc) => ({
    $schema: PACKAGE_SCHEMA_URI,
    document,
    requirements: {
      scenarios: [],
      topologies: [],
      templates: [],
      icons: [],
      images: [],
      apps: [],
      files: [],
    },
  });
  const withIcons = () => ({
    ...sampleDocument().doc,
    icons: { plc: { data: ICON_DATA } },
  });

  test('says why a package cannot be read or checked, on the text or on none', async () => {
    const { wrapper, store } = open();

    store.resolvePackage = vi.fn(async () => {
      throw new Error('Network Error');
    });
    await paste(wrapper, JSON.stringify({ ...pkg(), requirements: null }));
    expect(errorOf(wrapper).text()).toMatch(
      /^Could not open this Builder package\. /,
    );
    expect(document.activeElement.dataset.testid).toBe('upload-text');
    expect(store.resolvePackage).not.toHaveBeenCalled();

    await paste(wrapper, JSON.stringify(pkg()));
    expect(errorOf(wrapper).text()).toMatch(/^Could not check the package\. /);
    expect(
      wrapper.get('[data-testid="upload-text"]').attributes('aria-invalid'),
    ).toBeUndefined();
  });

  test.each([
    ['answers', (check) => check.resolve({ dependencies: [] })],
    ['fails', (check) => check.reject(new Error('Network Error'))],
  ])(
    'a check of a package that %s after the dialog closed changes nothing',
    async (_, answer) => {
      const { wrapper, store, before } = open();
      const check = deferred();

      store.resolvePackage = () => check.promise;
      await paste(wrapper, JSON.stringify(pkg()));
      wrapper.unmount();
      answer(check);
      await flushPromises();

      expect(store.doc).toBe(before);
      expect(store.error).toBe('');
      expect(wrapper.emitted('uploaded')).toBeUndefined();
    },
  );

  test('Continue opens a pasted package once, and one that the editor refuses brings the form back with focus on its field', async () => {
    const { wrapper, store } = open();

    store.resolvePackage = async () => ({ dependencies: [] });
    refuseDocuments(store);
    await paste(wrapper, JSON.stringify(pkg()));

    const next = wrapper.get('[data-testid="upload-package-continue"]');

    expect(document.activeElement).toBe(next.element);
    next.element.click();
    next.element.click();
    await flushPromises();

    expect(store.setDocument).toHaveBeenCalledOnce();
    expect(errorOf(wrapper).text()).toBe('Could not read the diagram.');
    expect(document.activeElement.dataset.testid).toBe('upload-text');
    expect(wrapper.emitted('uploaded')).toBeUndefined();
  });

  test('while the package is opened, its list neither continues nor cancels', async () => {
    const list = mount(PackageImport, {
      props: { dependencies: [], busy: true },
    });

    for (const button of list.findAll('button')) {
      await button.trigger('click');
    }
    expect(list.emitted('continue')).toBeUndefined();
    expect(list.emitted('cancel')).toBeUndefined();
  });

  test.each([
    ['a package', () => pkg(withIcons())],
    ['a diagram', withIcons],
  ])(
    'a page left while the icons of %s are added opens nothing',
    async (_, content) => {
      const { wrapper, store, before } = open();
      const read = deferred();

      // The library has the icon already, so no warning holds the diagram.
      vi.spyOn(iconLibrary, 'load').mockReturnValue(read.promise);
      vi.spyOn(iconLibrary, 'lookup').mockReturnValue({ data: ICON_DATA });
      store.resolvePackage = async () => ({ dependencies: [] });
      await paste(wrapper, JSON.stringify(content()));

      const next = wrapper.find('[data-testid="upload-package-continue"]');

      if (next.exists()) {
        await next.trigger('click');
      }

      expect(iconLibrary.load).toHaveBeenCalled();
      wrapper.unmount();
      read.resolve();
      await flushPromises();

      expect(store.doc).toBe(before);
    },
  );
});
