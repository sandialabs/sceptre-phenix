// @vitest-environment happy-dom
// The template editor (TemplateDialog.vue) mounted and driven as a user
// would: what it copies and saves, what a refusal says, and where focus goes.
// Its form is in templates-render.test.js and library-render.test.js.

import { describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

import TemplateDialog from '@/components/builder/dialogs/TemplateDialog.vue';
import { BUILTIN_TEMPLATES } from '@/builder/catalog.js';
import { useBuilderStore } from '@/builder/store.js';

import { libraryOf, sampleDocument } from './fixtures.js';

const [SERVER] = BUILTIN_TEMPLATES;
const PLC = {
  id: 'plc',
  source: 'library',
  name: 'PLC',
  description: 'A controller.',
  device: SERVER.device,
  etag: '"1"',
};

function open(mode, template = PLC, { limits } = {}) {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);

  store.doc = sampleDocument().doc;
  store.templates = libraryOf({
    templates: [PLC],
    ...(limits && { limits }),
  });
  store.fetchTemplates = vi.fn(async () => {});
  store.fetchDisks = vi.fn();

  const wrapper = mount(TemplateDialog, {
    attachTo: document.body,
    props: { mode, template },
    global: { plugins: [pinia] },
  });
  const by = (testid) => wrapper.find(`[data-testid="${testid}"]`);

  return {
    store,
    wrapper,
    by,
    error: () =>
      by('template-error').exists() ? by('template-error').text() : '',
    async press(testid) {
      by(testid).element.focus();
      by(testid).element.click();
      await flushPromises();
    },
    async submit() {
      await wrapper.get('form#template-about').trigger('submit');
      await flushPromises();
    },
  };
}

const focused = () => document.activeElement;
const refused = (status, data = {}, headers = {}) =>
  Object.assign(new Error(`status ${status}`), {
    response: { status, data, headers },
  });

describe('a template viewed', () => {
  test('is duplicated to the library once, and the page says so', async () => {
    const { store, wrapper, by, press } = open('view', SERVER);
    let answer;

    store.createLibraryTemplates = vi.fn(
      () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
    );

    const save = by('template-save').element;

    // The second press comes before the button shows its ring.
    save.click();
    save.click();
    await flushPromises();
    expect(by('template-status').text()).toBe('Duplicating the template…');

    // The dialog waits for the answer.
    await press('template-cancel');
    expect(wrapper.emitted('close')).toBeUndefined();

    answer();
    await flushPromises();
    expect(store.createLibraryTemplates).toHaveBeenCalledExactlyOnceWith([
      SERVER,
    ]);
    expect(store.announcement).toBe(
      `Added a copy of ${SERVER.name} to the library.`,
    );
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('is not duplicated when the library is full or refuses it, and the dialog says why', async () => {
    const full = open('view', SERVER, { limits: { templates: 1 } });

    full.store.createLibraryTemplates = vi.fn();
    await full.press('template-save');
    expect(full.error()).toBe(
      'Could not duplicate the template. The library can have at most 1 templates. Delete some first.',
    );
    expect(full.store.createLibraryTemplates).not.toHaveBeenCalled();

    const denied = open('view', SERVER);

    denied.store.createLibraryTemplates = async () => {
      throw refused(403);
    };
    await denied.press('template-save');
    expect(denied.error()).toMatch(/^Could not duplicate the template\. /);
    expect(denied.by('template-status').exists()).toBe(false);
    expect(focused()).toBe(denied.by('template-save').element);
    expect(denied.wrapper.emitted('close')).toBeUndefined();
  });
});

describe('a template edited', () => {
  test('Save takes the text of the node field being typed in, and Enter meanwhile saves nothing more', async () => {
    const { store, wrapper, submit } = open('library-edit');
    let answer;

    store.updateLibraryTemplate = vi.fn(
      () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
    );

    const field = wrapper.get('[id="#/properties/description-input"]').element;

    field.focus();
    field.value = 'Main PLC';
    field.dispatchEvent(new Event('input', { bubbles: true }));
    // Safari does not move focus to a button that is clicked.
    await submit();
    await submit();
    answer();
    await flushPromises();

    expect(store.updateLibraryTemplate).toHaveBeenCalledOnce();

    const [id, saved, etag] = store.updateLibraryTemplate.mock.calls[0];

    expect([id, etag]).toEqual(['plc', '"1"']);
    expect(saved.device.spec.general.description).toBe('Main PLC');
    expect(store.announcement).toBe('Updated template PLC.');
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  // The tag of the refusal, else the tag that the library has now, else the
  // tag it was opened with.
  test.each([
    ['the refusal', { etag: '"3"' }, [{ ...PLC, etag: '"2"' }], '"3"'],
    ['the library', {}, [{ ...PLC, etag: '"2"' }], '"2"'],
    ['the editor, when the library has it no more', {}, [], '"1"'],
  ])(
    'one that changed on the server is saved again with the tag of %s',
    async (_, headers, templates, expected) => {
      const { store, wrapper, submit, error } = open('library-edit');

      store.updateLibraryTemplate = vi
        .fn()
        .mockRejectedValueOnce(refused(412, {}, headers))
        .mockResolvedValueOnce({});
      store.fetchTemplates = async () => {
        store.templates = libraryOf({ templates });
      };
      await submit();
      expect(error()).toMatch(/^This template changed after you opened it\./);
      expect(wrapper.emitted('close')).toBeUndefined();

      await submit();
      expect(store.updateLibraryTemplate.mock.lastCall[2]).toBe(expected);
      expect(wrapper.emitted('close')).toHaveLength(1);
    },
  );

  test('one that the diagram cannot take now stays open, and says so', async () => {
    const { store, wrapper, submit, error } = open('diagram-new', {
      name: 'PLC',
      device: SERVER.device,
    });

    store.resolvingConflict = true;
    await submit();

    expect(error()).toBe(
      'Could not save the template. The diagram cannot be changed now.',
    );
    expect(store.doc.templates).toBeUndefined();
    expect(wrapper.emitted('close')).toBeUndefined();
  });

  test('Keep editing puts focus on the name when no control had it', async () => {
    const { wrapper, by, press } = open('library-edit');

    await by('template-name').setValue('PLC 2');
    by('template-name').element.blur();
    wrapper.get('button[aria-label="Close dialog"]').element.click();
    await flushPromises();
    expect(focused()).toBe(by('template-keep').element);

    await press('template-keep');
    expect(focused()).toBe(by('template-name').element);
    expect(by('template-name').element.value).toBe('PLC 2');
  });
});
