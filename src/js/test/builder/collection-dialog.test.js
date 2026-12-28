// @vitest-environment happy-dom
// The collection dialog (CollectionDialog.vue) mounted and driven as a user
// would: what it saves, what a refusal says, and where focus goes. Its form
// is in library-render.test.js.

import { describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

import CollectionDialog from '@/components/builder/dialogs/CollectionDialog.vue';
import { useBuilderStore } from '@/builder/store.js';

import { libraryOf } from './fixtures.js';

const PLANT = { id: 'c1', name: 'Plant', templateIds: ['a'], etag: '"1"' };

function open({ collections = [], ...props } = {}) {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);

  store.templates = libraryOf({ collections });
  store.fetchTemplates = vi.fn(async () => {});
  store.createCollection = vi.fn(async () => {});
  store.updateCollection = vi.fn(async () => {});

  const wrapper = mount(CollectionDialog, {
    attachTo: document.body,
    props,
    global: { plugins: [pinia] },
  });
  const by = (testid) => wrapper.find(`[data-testid="collection-${testid}"]`);

  return {
    store,
    wrapper,
    by,
    error: () => (by('error').exists() ? by('error').text() : ''),
    async submit() {
      await wrapper.get('form').trigger('submit');
      await flushPromises();
    },
  };
}

const refused = (status, headers = {}) =>
  Object.assign(new Error(`status ${status}`), {
    response: { status, data: {}, headers },
  });

describe('the collection dialog', () => {
  test('starts in Name, and creates a collection of the selected templates, which the page says', async () => {
    const { store, wrapper, by, submit } = open({ templateIds: ['a', 'b'] });

    expect(document.activeElement).toBe(by('name').element);
    await by('name').setValue(' Plant floor ');
    await by('description').setValue(' Level 1 ');
    await submit();

    expect(store.createCollection).toHaveBeenCalledExactlyOnceWith({
      name: 'Plant floor',
      description: 'Level 1',
      templateIds: ['a', 'b'],
    });
    expect(store.announcement).toBe(
      'Created collection Plant floor with 2 templates.',
    );
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test.each([
    ['no name', '', '', 'name', 'Enter a name.'],
    [
      'a long description',
      'Plant',
      'x'.repeat(1025),
      'description',
      'Use a shorter description (at most 1024 bytes).',
    ],
  ])(
    '%s is refused at its field, which takes focus',
    async (_, name, description, field, message) => {
      const { store, by, error, submit } = open();

      await by('name').setValue(name);
      await by('description').setValue(description);
      await submit();

      expect(error()).toBe(message);
      expect(document.activeElement).toBe(by(field).element);
      expect(by(field).attributes('aria-invalid')).toBe('true');
      expect(by(field).attributes('aria-describedby')).toContain(
        'collection-error',
      );
      expect(store.createCollection).not.toHaveBeenCalled();
    },
  );

  test('a full library refuses a new collection and still saves one it holds', async () => {
    const collections = Array.from({ length: 50 }, (_, index) => ({
      name: `C${index}`,
    }));
    const added = open({ collections });

    await added.by('name').setValue('One more');
    await added.submit();
    expect(added.error()).toBe('The library can have at most 50 collections.');
    expect(added.store.createCollection).not.toHaveBeenCalled();
    added.wrapper.unmount();

    const [collection] = libraryOf({ collections }).collections;
    const edited = open({ collections, collection });

    await edited.submit();
    expect(edited.store.updateCollection).toHaveBeenCalledOnce();
  });

  test('while it saves, it neither closes nor saves twice', async () => {
    const { store, wrapper, by, submit } = open();
    let settle;

    store.createCollection = vi.fn(
      () =>
        new Promise((resolve) => {
          settle = resolve;
        }),
    );
    await by('name').setValue('Plant');
    await submit();
    await submit();
    await by('cancel').trigger('click');
    await wrapper.get('dialog').trigger('keydown', { key: 'Escape' });

    expect(store.createCollection).toHaveBeenCalledOnce();
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(by('save').attributes('aria-busy')).toBe('true');

    settle();
    await flushPromises();
    expect(store.announcement).toBe('Created collection Plant.');
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('a failed save says why and keeps what was typed for the next try', async () => {
    const { store, wrapper, by, error, submit } = open();

    store.createCollection.mockRejectedValueOnce(refused(403));
    await by('name').setValue('Plant');
    await submit();

    expect(error()).toMatch(/^Could not save the collection\. /);
    expect(by('name').element.value).toBe('Plant');
    expect(wrapper.emitted('close')).toBeUndefined();

    await submit();
    expect(store.createCollection).toHaveBeenCalledTimes(2);
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  // `read` is the library as it is read again after the refusal. `sent` is
  // what the next Save replaces: the templates it holds now, against the tag.
  test.each([
    [
      'the tag that the refusal gave',
      { etag: '"3"' },
      [{ ...PLANT, templateIds: ['a', 'b'], etag: '"2"' }],
      { templateIds: ['a', 'b'], etag: '"3"' },
    ],
    [
      'the tag of the library when the refusal gave none',
      {},
      [{ ...PLANT, templateIds: ['b'], etag: '"2"' }],
      { templateIds: ['b'], etag: '"2"' },
    ],
    [
      'the tag it had when the server sends neither a tag nor templates',
      {},
      [{ ...PLANT, templateIds: undefined, etag: undefined }],
      { templateIds: [], etag: '"1"' },
    ],
    [
      'the collection as it opened when the library no longer lists it',
      {},
      [],
      { templateIds: ['a'], etag: '"1"' },
    ],
  ])(
    'a collection changed elsewhere is replaced only by a second Save, against %s',
    async (_, headers, read, sent) => {
      const [collection] = libraryOf({ collections: [PLANT] }).collections;
      const { store, wrapper, by, error, submit } = open({
        collections: [PLANT],
        collection,
      });

      store.updateCollection.mockRejectedValueOnce(refused(412, headers));
      store.fetchTemplates.mockImplementation(async () => {
        store.templates = libraryOf({ collections: read });
      });
      await by('name').setValue('Plant 2');
      await submit();

      expect(store.updateCollection.mock.calls[0]).toEqual([
        'c1',
        { name: 'Plant 2', description: '', templateIds: ['a'] },
        '"1"',
      ]);
      expect(error()).toBe(
        'This collection changed after you opened it. To replace that change, select Save again. To keep it, select Cancel and open the collection again.',
      );
      expect(wrapper.emitted('close')).toBeUndefined();

      await submit();
      expect(store.updateCollection.mock.calls[1]).toEqual([
        'c1',
        { name: 'Plant 2', description: '', templateIds: sent.templateIds },
        sent.etag,
      ]);
      expect(store.announcement).toBe('Updated collection Plant 2.');
      expect(wrapper.emitted('close')).toHaveLength(1);
    },
  );
});
