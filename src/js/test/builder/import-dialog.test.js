// @vitest-environment happy-dom
// Import mounted and driven as a user would: the sources, what each refusal
// says and where focus goes then, and the answers that nobody waits for any
// more. The options are in import-dialog-render.test.js.

import { describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

import ImportDialog from '@/components/builder/dialogs/ImportDialog.vue';
import { notAvailable } from '@/components/builder/dialogs/importOptions.js';
import { MAX_DOCUMENT_BYTES } from '@/builder/decode.js';
import { useBuilderStore } from '@/builder/store.js';

import { sampleDocument } from './fixtures.js';

const SOURCES = {
  images: [],
  scenarios: [],
  experiments: [{ name: 'exp' }],
  topologies: [{ name: 'plain' }, { name: 'core' }],
};

function open({ initial = null, listed = SOURCES } = {}) {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);

  store.sources = SOURCES;
  store.fetchSources = vi.fn(async () => {
    store.sources = listed;
  });

  const wrapper = mount(ImportDialog, {
    props: { initial },
    attachTo: document.body,
    global: { plugins: [pinia] },
  });
  const by = (testid) => wrapper.find(`[data-testid="${testid}"]`);

  return {
    store,
    wrapper,
    by,
    before: store.doc,
    error: () => (by('import-error').exists() ? by('import-error').text() : ''),
    source: (value) => wrapper.get(`input[value="${value}"]`).setValue(),
    async submit() {
      by('import-submit').element.focus();
      await by('import-submit').trigger('click');
      await flushPromises();
    },
    async choose(files) {
      Object.defineProperty(by('import-file').element, 'files', {
        configurable: true,
        value: files,
      });
      await by('import-file').trigger('change');
      await flushPromises();
    },
  };
}

const focused = () => document.activeElement.dataset.testid;

// What the server answers an import with, as store.generate gives it.
function generated({ name = 'plain', ...rest } = {}) {
  const { doc } = sampleDocument();

  return {
    document: { ...doc, metadata: { ...doc.metadata, name } },
    warnings: [],
    ...rest,
  };
}

describe('the Import dialog', () => {
  test('a linked topology that the server no longer offers clears the choice, with focus on it', async () => {
    const { by, error } = open({
      initial: { kind: 'topology', name: 'core' },
      listed: { ...SOURCES, topologies: [{ name: 'plain' }] },
    });

    expect(by('import-name').element.value).toBe('core');
    await flushPromises();

    expect(by('import-name').element.value).toBe('');
    expect(error()).toBe(notAvailable('core'));
    expect(by('import-name').attributes('aria-invalid')).toBe('true');
    expect(focused()).toBe('import-name');
  });

  test('imports a config file whose diagram has no name, and says so of the draft', async () => {
    const { store, wrapper, source, submit, choose, error, by } = open();
    const large = new File(['x'], 'large.yaml');

    Object.defineProperty(large, 'size', { value: MAX_DOCUMENT_BYTES + 1 });
    store.generate = vi.fn(async () => generated({ name: '' }));
    await source('file');
    await choose([large]);
    expect(error()).toContain('5 MiB');
    expect(by('import-file').attributes('aria-invalid')).toBe('true');

    // Neither the file that is too large nor a cleared choice is imported.
    await wrapper.get('form').trigger('submit');
    await choose([]);
    await wrapper.get('form').trigger('submit');
    expect(store.generate).not.toHaveBeenCalled();

    // Back on Stored config, no name is chosen yet.
    await source('stored');
    await wrapper.get('form').trigger('submit');
    expect(store.generate).not.toHaveBeenCalled();

    await source('file');
    await choose([new File(['kind: Topology'], 'plant.yaml')]);
    expect(error()).toBe('');
    await submit();

    expect(store.generate).toHaveBeenCalledExactlyOnceWith({
      content: 'kind: Topology',
    });
    expect(wrapper.emitted('imported')).toEqual([
      [
        expect.objectContaining({
          sourceFile: 'plant.yaml',
          announcement: expect.stringMatching(/ Draft created\.$/),
        }),
      ],
    ]);
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('a refusal that is about no field marks none, and leaves focus on Import', async () => {
    const { store, wrapper, by, submit, error } = open();

    store.generate = vi.fn(async () => {
      store.setError('Could not reach the server.');

      return null;
    });
    await by('import-name').setValue('plain');
    await submit();

    expect(error()).toBe('Could not reach the server.');
    expect(wrapper.find('[aria-invalid="true"]').exists()).toBe(false);
    expect(focused()).toBe('import-submit');
    expect(wrapper.emitted('close')).toBeUndefined();
  });

  test.each([
    ['answers', () => generated()],
    [
      'fails',
      (store) => {
        store.setError('Could not reach the server.');

        return null;
      },
    ],
  ])(
    'an import that %s after Escape opens nothing and says nothing on the page',
    async (_, closing) => {
      const { store, wrapper, by, before, submit } = open();
      let settle;

      store.generate = vi.fn(async () => {
        await new Promise((resolve) => {
          settle = resolve;
        });

        return closing(store);
      });
      await by('import-name').setValue('plain');
      await submit();
      await wrapper.get('dialog').trigger('keydown', { key: 'Escape' });
      expect(wrapper.emitted('close')).toHaveLength(1);

      settle();
      await flushPromises();
      expect(store.doc).toBe(before);
      expect(store.error).toBe('');
      expect(wrapper.emitted('imported')).toBeUndefined();
      expect(wrapper.emitted('close')).toHaveLength(1);
    },
  );

  // The warnings go with the button that had focus.
  test.each([
    ['stored', 'import-name'],
    ['file', 'import-file'],
  ])(
    'a %s diagram that the editor refuses after its warnings brings the form back, with focus on its field',
    async (from, field) => {
      const { store, wrapper, by, before, ...dialog } = open();

      store.generate = async () => generated({ warnings: ['No layout.'] });
      store.openImported = () => {
        store.setError('Could not read the diagram.');

        return null;
      };
      await dialog.source(from);

      if (from === 'file') {
        await dialog.choose([new File(['kind: Topology'], 'plant.yaml')]);
      } else {
        await by('import-name').setValue('plain');
      }

      await dialog.submit();
      expect(focused()).toBe('import-continue');
      await by('import-continue').trigger('click');
      await flushPromises();

      expect(dialog.error()).toBe('Could not read the diagram.');
      expect(focused()).toBe(field);
      expect(store.doc).toBe(before);
      expect(wrapper.emitted('imported')).toBeUndefined();
      expect(wrapper.emitted('close')).toBeUndefined();
    },
  );
});
