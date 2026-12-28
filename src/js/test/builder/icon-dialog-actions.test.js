// @vitest-environment happy-dom
// The Custom Icons dialog and its Upload icon…, mounted and used: Use,
// Rename, Add to server, the rows' keys and selection, the batches, and an
// upload.

import { describe, expect, test, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { reactive } from 'vue';

import IconUpload from '@/components/builder/IconUpload.vue';
import IconDialog from '@/components/builder/dialogs/IconDialog.vue';
import { useMessage } from '@/components/builder/dialogs/message.js';
import {
  INSPECTOR_ICON_LIBRARY,
  INSPECTOR_ICONS,
} from '@/components/builder/inspector/control.js';
import { ICON_NAME_HINT, IconFileError } from '@/builder/icons.js';

import { holdsShownText, shownText } from './fixtures.js';
import { base64Of, ICON_DATA, png } from './png.js';

const OTHER = base64Of(png(3, 2, [9, 9, 9, 255]));
const BAD_NAME = `Enter a name for the icon. ${ICON_NAME_HINT}`;

// hmi and pump the user may change. Valve is the server's own.
const ICONS = [
  ...['hmi', 'pump'].map((name) => ({
    name,
    owner: 'alice',
    width: 1,
    height: 1,
    bytes: 70,
    aliases: [],
    data: ICON_DATA,
    canRename: true,
    canDelete: true,
  })),
  {
    name: 'valve',
    owner: '',
    width: 3,
    height: 2,
    bytes: 80,
    aliases: [],
    data: OTHER,
    canRename: false,
    canDelete: false,
  },
];

// The server's library, whose state the calls change as the server would.
// `fails` names the icons whose change the server refuses.
function libraryWith({ icons = ICONS, fails = [] } = {}) {
  const refuse = (name) => {
    if (fails.includes(name)) {
      throw new Error(`The server refused ${name}.`);
    }
  };
  const library = {
    state: reactive({
      status: 'ready',
      error: '',
      icons: [...icons],
      maxIcons: 2000,
    }),
    load: vi.fn(async () => {}),
    ensure: vi.fn(async () => {}),
    lookup: (name) =>
      library.state.icons.find(
        (icon) => icon.name.toLowerCase() === name.toLowerCase(),
      ) || null,
    upload: vi.fn(async ({ name, data }) => {
      refuse(name);

      const icon = { ...ICONS[0], name, data };

      library.state.icons = [...library.state.icons, icon];

      return { icon, created: true };
    }),
    rename: vi.fn(async (name, to) => {
      refuse(name);
      library.state.icons = library.state.icons.map((icon) =>
        icon.name === name ? { ...icon, name: to, aliases: [name] } : icon,
      );

      return { name: to };
    }),
    failure: (caught) => caught.message,
  };

  return library;
}

function openDialog({ library = libraryWith(), diagram = [], rasterize } = {}) {
  const wrapper = mount(IconDialog, {
    attachTo: document.body,
    props: rasterize ? { rasterize } : {},
    global: {
      provide: {
        [INSPECTOR_ICONS]: { entry: () => undefined, diagram: () => diagram },
        [INSPECTOR_ICON_LIBRARY]: library,
      },
    },
  });

  return { wrapper, library };
}

const button = (wrapper, name) => wrapper.get(`button[aria-label="${name}"]`);
const rowOf = (wrapper, list, name) =>
  wrapper.get(`[data-testid="${list}"] > li[data-icon="${name}"]`);
const boxOf = (wrapper, list, name) =>
  rowOf(wrapper, list, name).get('[data-testid="icon-select"]');
const statusOf = (wrapper) =>
  wrapper.find('[data-testid="icon-status"]').text();
const errorOf = (wrapper) => wrapper.find('[data-testid="icon-error"]').text();
const confirmOf = (wrapper) => wrapper.find('[data-testid="builder-confirm"]');
const renameField = (wrapper) =>
  wrapper.get('[data-testid="icon-rename-name"]');
const describedBy = (wrapper) =>
  (renameField(wrapper).attributes('aria-describedby') || '').split(' ');

// Chooses `file` in the hidden file field, as the file picker does.
async function choose(wrapper, file, prefix = 'icon') {
  const field = wrapper.get(`[data-testid="${prefix}-file"]`);

  Object.defineProperty(field.element, 'files', {
    configurable: true,
    value: [file],
  });
  await field.trigger('change');
  await flushPromises();
}

const svgFile = (name) =>
  new File(['<svg xmlns="http://www.w3.org/2000/svg"/>'], name, {
    type: 'image/svg+xml',
  });

describe('the Custom Icons dialog', () => {
  test('reads the library when it opens, and Use gives the field the chosen icon', async () => {
    const { wrapper, library } = openDialog();

    expect(library.load).toHaveBeenCalledOnce();
    // Use has an icon before its label, as Rename beside it has.
    expect(
      button(wrapper, 'Use pump').find('.builder-icon--check').exists(),
    ).toBe(true);
    await button(wrapper, 'Use pump').trigger('click');
    expect(wrapper.emitted('use')).toEqual([[{ name: 'pump' }]]);
  });

  test('Rename opens a form on the icon’s name, refuses a bad name with focus on the field, which the error describes, and Cancel gives focus back', async () => {
    const { wrapper, library } = openDialog();
    const rename = button(wrapper, 'Rename hmi');

    rename.element.focus();
    await rename.trigger('click');
    await flushPromises();

    const field = wrapper.get('[data-testid="icon-rename-name"]');

    expect(wrapper.get('#icon-rename-title').text()).toBe('Rename hmi');
    expect(field.element.value).toBe('hmi');
    expect(document.activeElement).toBe(field.element);
    expect(field.attributes('aria-invalid')).toBeUndefined();
    expect(describedBy(wrapper)).toEqual(['icon-rename-hint']);

    await field.setValue('not a name!');
    rename.element.focus();
    await wrapper.get('[data-testid="icon-rename-form"]').trigger('submit');
    expect(errorOf(wrapper)).toBe(BAD_NAME);
    expect(document.activeElement).toBe(field.element);
    expect(field.attributes('aria-invalid')).toBe('true');
    expect(describedBy(wrapper)).toContain('icon-dialog-error');
    expect(library.rename).not.toHaveBeenCalled();

    await wrapper.get('[data-testid="icon-rename-cancel"]').trigger('click');
    await flushPromises();
    expect(wrapper.find('[data-testid="icon-rename-form"]').exists()).toBe(
      false,
    );
    expect(document.activeElement).toBe(rename.element);

    // The same name changes nothing, and closes the form. A new form has
    // no error.
    await rename.trigger('click');
    await flushPromises();
    expect(renameField(wrapper).attributes('aria-invalid')).toBeUndefined();
    expect(describedBy(wrapper)).toEqual(['icon-rename-hint']);
    await wrapper.get('[data-testid="icon-rename-form"]').trigger('submit');
    await flushPromises();
    expect(wrapper.find('[data-testid="icon-rename-form"]').exists()).toBe(
      false,
    );
    expect(library.rename).not.toHaveBeenCalled();
  });

  test('Rename renames the icon and focuses its Rename, and a refused name keeps the form, marked invalid', async () => {
    const { wrapper, library } = openDialog({
      library: libraryWith({ fails: ['pump'] }),
    });

    await button(wrapper, 'Rename hmi').trigger('click');
    await wrapper.get('[data-testid="icon-rename-name"]').setValue('panel');
    await wrapper.get('[data-testid="icon-rename-form"]').trigger('submit');
    await flushPromises();

    expect(library.rename).toHaveBeenCalledWith('hmi', 'panel');
    expect(statusOf(wrapper)).toBe(
      'Renamed hmi to panel. hmi still works as another name.',
    );
    expect(document.activeElement).toBe(
      button(wrapper, 'Rename panel').element,
    );

    await button(wrapper, 'Rename pump').trigger('click');
    await wrapper.get('[data-testid="icon-rename-name"]').setValue('motor');
    wrapper.get('[data-testid="icon-rename-submit"]').element.focus();
    await wrapper.get('[data-testid="icon-rename-form"]').trigger('submit');
    await flushPromises();

    expect(errorOf(wrapper)).toBe('The server refused pump.');
    expect(wrapper.get('#icon-dialog-error').attributes('role')).toBe('alert');
    expect(document.activeElement).toBe(renameField(wrapper).element);
    expect(renameField(wrapper).attributes('aria-invalid')).toBe('true');
    expect(describedBy(wrapper)).toEqual([
      'icon-rename-hint',
      'icon-dialog-error',
    ]);
  });

  test('Add to server shows a ring on its own button while the server adds the icon, and ignores a second press', async () => {
    const library = libraryWith();
    let answer;

    library.upload.mockImplementationOnce(
      ({ name, data }) =>
        new Promise((resolve) => {
          answer = () =>
            resolve({ icon: { ...ICONS[0], name, data }, created: true });
        }),
    );

    const { wrapper } = openDialog({
      library,
      diagram: [
        { name: 'plc', data: OTHER },
        { name: 'rtu', data: OTHER },
      ],
    });
    const plc = button(wrapper, 'Add to server: plc');

    await plc.trigger('click');
    await plc.trigger('click');

    expect(library.upload).toHaveBeenCalledTimes(1);
    expect(plc.attributes('aria-busy')).toBe('true');
    expect(plc.find('[data-testid="builder-spinner"]').exists()).toBe(true);
    expect(plc.text()).toBe('Add to server');

    const rtu = button(wrapper, 'Add to server: rtu');

    expect(rtu.attributes('aria-busy')).toBeUndefined();
    expect(rtu.attributes('aria-disabled')).toBe('true');

    answer();
    await flushPromises();
    expect(
      button(wrapper, 'Add to server: rtu').attributes('aria-disabled'),
    ).toBeUndefined();
  });
});

// Three copies that the server lacks, so each can be selected.
const COPIES = ['plc', 'rtu', 'tank'].map((name) => ({ name, data: OTHER }));

// A promise that the test answers.
function deferred() {
  const answer = {};

  answer.promise = new Promise((resolve, reject) => {
    Object.assign(answer, { resolve, reject });
  });

  return answer;
}

describe('one change of the library at a time', () => {
  test('while an icon is added, the other buttons do nothing', async () => {
    const library = libraryWith();
    const { promise, resolve } = deferred();

    library.upload.mockReturnValueOnce(promise);

    const { wrapper } = openDialog({ library, diagram: COPIES });

    await boxOf(wrapper, 'icon-diagram-list', 'tank').setValue(true);
    await button(wrapper, 'Add to server: plc').trigger('click');
    await button(wrapper, 'Add to server: rtu').trigger('click');
    await button(wrapper, 'Rename hmi').trigger('click');
    await wrapper
      .get('[data-testid="bulk-add-icons-diagram"]')
      .trigger('click');
    expect(library.upload).toHaveBeenCalledOnce();
    expect(wrapper.find('[data-testid="icon-rename-form"]').exists()).toBe(
      false,
    );

    // The server had plc already, under another name.
    resolve({ icon: { ...ICONS[0], name: 'panel' }, created: false });
    await flushPromises();
    expect(statusOf(wrapper)).toBe(
      'The server already has this icon as panel.',
    );
    expect(document.activeElement).toBe(button(wrapper, 'Use plc').element);
  });

  test('a refused Add to server says why, and Enter during a rename sends it once', async () => {
    const library = libraryWith({ fails: ['plc'] });
    const { wrapper } = openDialog({ library, diagram: COPIES });
    const { promise, resolve } = deferred();

    await button(wrapper, 'Add to server: plc').trigger('click');
    await flushPromises();
    expect(errorOf(wrapper)).toBe('The server refused plc.');

    library.rename.mockReturnValueOnce(promise);
    await button(wrapper, 'Rename hmi').trigger('click');
    await renameField(wrapper).setValue('panel');

    const form = wrapper.get('[data-testid="icon-rename-form"]');

    await form.trigger('submit');
    await form.trigger('submit');
    expect(library.rename).toHaveBeenCalledOnce();

    // An answer without the icon's name: the typed one is said.
    resolve({});
    await flushPromises();
    expect(statusOf(wrapper)).toBe(
      'Renamed hmi to panel. hmi still works as another name.',
    );
  });

  const start = {
    'Add to server': (wrapper) =>
      button(wrapper, 'Add to server: plc').trigger('click'),
    async Rename(wrapper) {
      await button(wrapper, 'Rename hmi').trigger('click');
      await renameField(wrapper).setValue('panel');
      await wrapper.get('[data-testid="icon-rename-form"]').trigger('submit');
    },
    async 'Add selected to server'(wrapper) {
      await boxOf(wrapper, 'icon-diagram-list', 'plc').setValue(true);
      await wrapper
        .get('[data-testid="bulk-add-icons-diagram"]')
        .trigger('click');
    },
  };

  test.each(
    Object.keys(start).flatMap((name) => [
      [name, 'succeeds'],
      [name, 'fails'],
    ]),
  )(
    '%s that %s after the dialog closed changes nothing in one opened since',
    async (name, outcome) => {
      const library = libraryWith();
      const { promise, resolve, reject } = deferred();

      library.upload.mockReturnValueOnce(promise);
      library.rename.mockReturnValueOnce(promise);

      const first = openDialog({ library, diagram: COPIES }).wrapper;

      await start[name](first);
      first.unmount();

      const { wrapper } = openDialog({ library, diagram: COPIES });
      const close = wrapper.get('[data-testid="icon-close"]').element;

      close.focus();

      if (outcome === 'fails') {
        reject(new Error('The server refused it.'));
      } else {
        resolve({ icon: ICONS[0], created: true, name: 'hmi' });
      }

      await flushPromises();
      expect(document.activeElement).toBe(close);
      expect(wrapper.find('[data-testid="icon-status"]').exists()).toBe(false);
      expect(wrapper.find('[data-testid="icon-error"]').exists()).toBe(false);
    },
  );
});

describe('the Custom Icons dialog’s lists', () => {
  test('Shift with Space on a checkbox selects a range, and an input method’s key moves no focus', async () => {
    const { wrapper } = openDialog({ diagram: COPIES });
    const tank = boxOf(wrapper, 'icon-diagram-list', 'tank');

    await boxOf(wrapper, 'icon-diagram-list', 'plc').setValue(true);
    // Some browsers do not put Shift on the click that Space makes.
    await tank.trigger('keydown', { key: ' ', shiftKey: true });
    await tank.trigger('click');
    expect(statusOf(wrapper)).toBe('3 of 3 selected.');

    const hmi = rowOf(wrapper, 'icon-library-list', 'hmi');

    hmi.element.focus();
    await hmi.trigger('keydown', { key: 'End', isComposing: true });
    expect(document.activeElement).toBe(hmi.element);
  });

  // The library keeps an icon as the server's answer to a change gives it.
  test('the filter reads an icon without aliases, and a copy whose name breaks the rules is drawn', async () => {
    const { wrapper } = openDialog({
      library: libraryWith({
        icons: [
          { ...ICONS[0], aliases: null },
          { ...ICONS[1], aliases: [null, 'motor'] },
        ],
      }),
      diagram: [{ name: 'not a name!', data: OTHER }],
    });
    const filter = wrapper.get('[data-testid="icon-filter"]');
    const listed = () =>
      wrapper
        .findAll('[data-testid="icon-library-list"] > li')
        .map((row) => row.attributes('data-icon'));

    expect(
      rowOf(wrapper, 'icon-diagram-list', 'not a name!')
        .get('img')
        .attributes('src'),
    ).toBe(`data:image/png;base64,${OTHER}`);
    await filter.setValue('MOTOR');
    expect(listed()).toEqual(['pump']);
    await filter.setValue('null');
    expect(listed()).toEqual([]);
  });

  test('the server icons are one Tab stop that End moves, and nothing in them is selected or deleted', async () => {
    const { wrapper } = openDialog();
    const rows = () =>
      wrapper.findAll('[data-testid="icon-library-list"] > li');
    const stops = () =>
      rows()
        .filter((row) => row.attributes('tabindex') === '0')
        .map((row) => row.element);

    expect(stops()).toEqual([rows()[0].element]);

    rows()[0].element.focus();
    await rows()[0].trigger('keydown', { key: 'End' });
    expect(document.activeElement).toBe(rows()[2].element);
    expect(stops()).toEqual([rows()[2].element]);

    // The Icons tab deletes icons. Here a row has Use and Rename only.
    expect(
      wrapper
        .find('[data-testid="icon-library-list"] [data-testid="icon-select"]')
        .exists(),
    ).toBe(false);
    expect(wrapper.find('[data-testid="icon-delete"]').exists()).toBe(false);
    expect(
      wrapper.find('[data-testid="bulk-bar-icons-library"]').exists(),
    ).toBe(false);
    expect(rows()[0].attributes('aria-labelledby')).toBe('icon-name-library-0');

    await rows()[0].trigger('keydown', { key: ' ' });
    await rows()[0].trigger('keydown', { key: 'Delete' });
    expect(wrapper.find('[data-testid="icon-status"]').exists()).toBe(false);
    expect(confirmOf(wrapper).exists()).toBe(false);

    // With nothing selected, Escape is the dialog's.
    await rows()[0].trigger('keydown', { key: 'Escape' });
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('in the copies, Space selects, and Escape clears and leaves the dialog open', async () => {
    const { wrapper } = openDialog({ diagram: COPIES });
    const plc = rowOf(wrapper, 'icon-diagram-list', 'plc');

    plc.element.focus();
    await plc.trigger('keydown', { key: ' ' });
    expect(boxOf(wrapper, 'icon-diagram-list', 'plc').element.checked).toBe(
      true,
    );
    expect(statusOf(wrapper)).toBe('1 of 3 selected.');

    await plc.trigger('keydown', { key: 'Escape' });
    expect(statusOf(wrapper)).toBe('0 of 3 selected.');
    expect(wrapper.emitted('close')).toBeUndefined();

    await plc.trigger('keydown', { key: 'Escape' });
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('a checkbox selects its copy, Shift a range, and Select all clears them', async () => {
    const { wrapper } = openDialog({ diagram: COPIES });
    const countOf = () =>
      wrapper.get('[data-testid="bulk-count-icons-diagram"]').text();

    await boxOf(wrapper, 'icon-diagram-list', 'plc').setValue(true);
    expect(countOf()).toBe('1 of 3 selected');
    await boxOf(wrapper, 'icon-diagram-list', 'tank').trigger('click', {
      shiftKey: true,
    });
    expect(countOf()).toBe('3 of 3 selected');
    expect(boxOf(wrapper, 'icon-diagram-list', 'rtu').element.checked).toBe(
      true,
    );

    const all = wrapper.get('[data-testid="bulk-all-icons-diagram"]');

    await all.setValue(false);
    expect(countOf()).toBe('0 of 3 selected');
    expect(statusOf(wrapper)).toBe('0 of 3 selected.');
  });

  test('a failed Add selected to server is listed under its row, with focus', async () => {
    const { wrapper } = openDialog({
      library: libraryWith({ fails: ['rtu'] }),
      diagram: COPIES.slice(0, 2),
    });

    await wrapper.get('[data-testid="bulk-all-icons-diagram"]').setValue(true);
    await wrapper
      .get('[data-testid="bulk-add-icons-diagram"]')
      .trigger('click');
    await flushPromises();

    const summary = wrapper.get('[data-testid="bulk-summary"]');

    expect(summary.get('h3').text()).toBe(
      '1 of 2 icons could not be added to the server. The other 1 was added to the server.',
    );
    expect(summary.text()).toContain('rtu: The server refused rtu.');
    expect(document.activeElement).toBe(summary.element);
  });

  test('Add selected to server names what the server had already, under its name there, and what it refused', async () => {
    const library = libraryWith({ fails: ['tank'] });

    library.upload
      .mockResolvedValueOnce({ icon: {}, created: false })
      .mockResolvedValueOnce({ icon: { name: 'panel' }, created: false });

    const { wrapper } = openDialog({ library, diagram: COPIES });
    const add = wrapper.get('[data-testid="bulk-add-icons-diagram"]');

    // Nothing is selected yet.
    await add.trigger('click');
    expect(library.upload).not.toHaveBeenCalled();

    await wrapper.get('[data-testid="bulk-all-icons-diagram"]').setValue(true);
    await add.trigger('click');
    await flushPromises();

    expect(statusOf(wrapper)).toBe(
      'The server already has plc and rtu as panel.',
    );
    expect(wrapper.get('[data-testid="bulk-summary"]').text()).toContain(
      'tank: The server refused tank.',
    );
  });

  test('Add selected to server adds the diagram’s copies the server lacks', async () => {
    const diagram = [
      { name: 'hmi', data: ICON_DATA },
      { name: 'plc', data: OTHER },
    ];
    const { wrapper, library } = openDialog({ diagram });

    // The server has hmi as it is: only plc can be selected.
    expect(
      rowOf(wrapper, 'icon-diagram-list', 'hmi')
        .find('[data-testid="icon-select"]')
        .exists(),
    ).toBe(false);

    await boxOf(wrapper, 'icon-diagram-list', 'plc').setValue(true);
    await wrapper
      .get('[data-testid="bulk-add-icons-diagram"]')
      .trigger('click');
    await flushPromises();

    expect(library.upload).toHaveBeenCalledWith({ name: 'plc', data: OTHER });
    expect(statusOf(wrapper)).toBe(
      'Added 1 icon to the server. The diagram drops its copy with its next edit.',
    );
  });
});

describe('Upload icon…', () => {
  function mountUpload({ library = libraryWith(), rasterize } = {}) {
    const status = useMessage();
    const error = useMessage();
    const wrapper = mount(IconUpload, {
      attachTo: document.body,
      props: { library, status, error, rasterize, prefix: 'tab' },
    });

    return { wrapper, library, status, error };
  }

  test('the button opens the file chooser', async () => {
    const { wrapper } = mountUpload();
    const click = vi.spyOn(
      wrapper.get('[data-testid="tab-file"]').element,
      'click',
    );

    await wrapper.get('[data-testid="tab-upload"]').trigger('click');
    expect(click).toHaveBeenCalledOnce();
  });

  test('a chosen file is converted, named after the file, and Add icon sends it to the library', async () => {
    const rasterize = vi.fn(async () => ({ name: 'panel', data: ICON_DATA }));
    const { wrapper, library, status } = mountUpload({ rasterize });
    const file = svgFile('panel.svg');

    await choose(wrapper, file, 'tab');

    const name = wrapper.get('[data-testid="tab-upload-name"]');

    expect(rasterize).toHaveBeenCalledWith(file);
    expect(name.element.value).toBe('panel');
    expect(document.activeElement).toBe(name.element);
    expect(wrapper.emitted('update:busy')).toEqual([['convert'], ['']]);

    await wrapper.get('[data-testid="tab-upload-form"]').trigger('submit');
    await flushPromises();

    expect(library.upload).toHaveBeenCalledWith({
      name: 'panel',
      data: ICON_DATA,
    });
    expect(status.text).toBe('Added panel to the server.');
    expect(wrapper.emitted('uploaded')).toEqual([
      [{ icon: expect.objectContaining({ name: 'panel' }), created: true }],
    ]);
    expect(wrapper.find('[data-testid="tab-upload-form"]').exists()).toBe(
      false,
    );
  });

  test('a bad or refused name keeps the form with focus on the name, and Cancel goes back to the button', async () => {
    const rasterize = vi.fn(async () => ({ name: 'pump', data: ICON_DATA }));
    const { wrapper, library, error } = mountUpload({
      library: libraryWith({ fails: ['pump'] }),
      rasterize,
    });

    await choose(wrapper, svgFile('pump.svg'), 'tab');

    const name = wrapper.get('[data-testid="tab-upload-name"]');

    await name.setValue('..');
    wrapper.get('[data-testid="tab-upload-submit"]').element.focus();
    await wrapper.get('[data-testid="tab-upload-form"]').trigger('submit');
    expect(error.text).toBe(BAD_NAME);
    expect(name.attributes('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(name.element);
    expect(library.upload).not.toHaveBeenCalled();

    await name.setValue('pump');
    wrapper.get('[data-testid="tab-upload-cancel"]').element.focus();
    await wrapper.get('[data-testid="tab-upload-form"]').trigger('submit');
    await flushPromises();
    expect(error.text).toBe('The server refused pump.');
    expect(document.activeElement).toBe(name.element);

    await wrapper.get('[data-testid="tab-upload-cancel"]').trigger('click');
    await flushPromises();
    expect(wrapper.find('[data-testid="tab-upload-form"]').exists()).toBe(
      false,
    );
    expect(document.activeElement).toBe(
      wrapper.get('[data-testid="tab-upload"]').element,
    );
  });

  test('a file that is not an image says why', async () => {
    const rasterize = vi.fn(async () => {
      throw new IconFileError('This file is not an image.');
    });
    const library = { ...libraryWith(), failure: () => 'The server failed.' };
    const { wrapper, error } = mountUpload({ library, rasterize });

    await choose(wrapper, svgFile('notes.svg'), 'tab');
    expect(error.text).toBe('This file is not an image.');
    expect(wrapper.find('[data-testid="tab-upload-form"]').exists()).toBe(
      false,
    );

    rasterize.mockRejectedValue(new Error('no canvas'));
    await choose(wrapper, svgFile('notes.svg'), 'tab');
    expect(error.text).toBe('The server failed.');
  });

  test('a file or a name is sent once, and an icon the server has says its name', async () => {
    const rasterize = vi.fn(async () => ({ name: 'panel', data: ICON_DATA }));
    const { wrapper, library, status } = mountUpload({ rasterize });
    const chooser = vi.spyOn(
      wrapper.get('[data-testid="tab-file"]').element,
      'click',
    );
    const twice = (get, type) => {
      const { element } = get();

      element.dispatchEvent(new Event(type));
      element.dispatchEvent(new Event(type));
    };

    // The picker closed with no file chosen.
    await wrapper.get('[data-testid="tab-file"]').trigger('change');
    expect(rasterize).not.toHaveBeenCalled();

    choose(wrapper, svgFile('panel.svg'), 'tab');
    twice(() => wrapper.get('[data-testid="tab-file"]'), 'change');
    wrapper.get('[data-testid="tab-upload"]').element.click();
    await flushPromises();
    expect(rasterize).toHaveBeenCalledOnce();
    expect(chooser).not.toHaveBeenCalled();

    library.upload.mockResolvedValue({
      icon: { name: 'hmi' },
      created: false,
    });
    twice(() => wrapper.get('[data-testid="tab-upload-form"]'), 'submit');
    await flushPromises();
    expect(library.upload).toHaveBeenCalledOnce();
    expect(status.text).toBe('The server already has this icon as hmi.');
  });

  // The dialog can close before the browser or the server answers.
  test.each([
    ['a file refused', false, new Error('No.')],
    ['an icon added', true, () => ({ icon: { name: 'panel' }, created: true })],
    ['an icon refused', true, new Error('No.')],
  ])('%s after it closed changes no message', async (_, sent, answer) => {
    let settle;
    const held = () =>
      new Promise((resolve, reject) => {
        settle = () =>
          answer instanceof Error ? reject(answer) : resolve(answer());
      });
    const library = libraryWith();
    const { wrapper, status, error } = mountUpload({
      library,
      rasterize: sent ? async () => ({ name: 'panel', data: ICON_DATA }) : held,
    });

    library.upload.mockImplementation(held);
    await choose(wrapper, svgFile('panel.svg'), 'tab');

    if (sent) {
      await wrapper.get('[data-testid="tab-upload-form"]').trigger('submit');
    }

    wrapper.unmount();
    settle();
    await flushPromises();
    expect([status.text, error.text]).toEqual(['', '']);
    expect(wrapper.emitted('uploaded')).toBeUndefined();
  });

  test('a dialog that was given no icon library says so', async () => {
    const wrapper = mount(IconDialog, {
      attachTo: document.body,
      props: { rasterize: async () => ({ name: 'panel', data: OTHER }) },
    });

    expect(wrapper.text()).toContain('The icon library is not available here.');
    await choose(wrapper, svgFile('panel.svg'));
    await wrapper.get('[data-testid="icon-upload-form"]').trigger('submit');
    await flushPromises();
    expect(errorOf(wrapper)).toBe('The icon library is not available here.');
  });

  test('in the dialog, the new icon’s Use takes focus after the upload', async () => {
    const rasterize = vi.fn(async () => ({ name: 'panel', data: OTHER }));
    const { wrapper } = openDialog({ rasterize });

    await choose(wrapper, svgFile('panel.svg'));
    await wrapper.get('[data-testid="icon-upload-form"]').trigger('submit');
    await flushPromises();

    expect(document.activeElement).toBe(button(wrapper, 'Use panel').element);
  });
});

// axe-core's label-content-name-mismatch (WCAG 2.5.3).
describe('the dialog’s buttons', () => {
  test('each name holds the text its button shows', () => {
    const { wrapper } = openDialog({
      diagram: [
        { name: 'plc', data: OTHER },
        { name: 'hmi', data: ICON_DATA },
      ],
    });
    const named = wrapper.findAll('button[aria-label]');

    expect(named.map((entry) => entry.attributes('aria-label'))).toContain(
      'Add to server: plc',
    );

    for (const entry of named) {
      const name = entry.attributes('aria-label');
      const text = shownText(entry.element);

      expect(holdsShownText(name, text), `"${text}" in "${name}"`).toBe(true);
    }
  });
});
