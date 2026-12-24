// @vitest-environment happy-dom
// Import mounted and driven as a user would: what a refusal says and where
// focus goes then. The options are in import-dialog-render.test.js.

import { describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

import ImportDialog from '@/components/builder/dialogs/ImportDialog.vue';
import { useBuilderStore } from '@/builder/store.js';

import { sampleDocument } from './fixtures.js';

const SOURCES = {
  images: [],
  scenarios: [],
  experiments: [],
  topologies: [{ name: 'plain' }],
};

function open() {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);

  store.sources = SOURCES;
  store.fetchSources = vi.fn(async () => {});

  const wrapper = mount(ImportDialog, {
    props: { initial: null },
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
