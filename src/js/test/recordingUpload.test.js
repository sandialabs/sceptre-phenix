// The upload of recordings from the Recordings tab: the dialog, the requests
// that send the files, and the Upload button while they run.
import { flushPromises } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { nextTick, reactive } from 'vue';

const {
  axios,
  lastNotice,
  modules,
  notices,
  noticeText,
  rbac,
  resetMocks,
  store,
} = await vi.hoisted(() => import('./helpers/mocks.js'));
vi.mock('@/utils/notify.js', modules.notify);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/errorNotif.js', modules.errorNotif);
vi.mock('@/store.js', modules.store);

import ExperimentRecordingsTab from '@/components/experiment/ExperimentRecordingsTab.vue';
import { plural } from '@/utils/plural.js';
import { httpError, vm } from './helpers/fixtures.js';
import { byLabel, mountComponent, textOf, toasts } from './helpers/mount.js';
import { importsDone } from './helpers/onDemand.js';
import { denyOnly } from './helpers/permissions.js';

const KIB = 1024;
const GIB = 1024 ** 3;
const EXISTS =
  'A file with this name exists. An upload does not replace a file.';
// the time of the test, as a recording's name has it
const NOW = '2026-09-29T16:15:02Z';
const AT = '20260929-161502';

// a file to choose; the size is only claimed
function fileOf(name, { size = 10, head = [0x1f, 0x8b] } = {}) {
  const file = new File([new Uint8Array(head)], name);
  Object.defineProperty(file, 'size', { value: size });
  return file;
}

const listOf = (fields = {}) =>
  reactive({
    recordings: [],
    playbacks: [],
    support: { available: true, pause: true },
    maxSizeMiB: 10240,
    readAt: Date.now(),
    loaded: true,
    error: '',
    shown: true,
    reload: vi.fn(),
    ...fields,
  });
const inRecordings = (name) => ({
  path: `recordings/${name}`,
  name,
  vm: '',
  type: 'keyboard',
  state: 'stopped',
  started: '',
});

const buttonOf = (wrapper, text) =>
  wrapper.findAll('button').find((button) => textOf(button) === text);
const uploadButton = (wrapper) => wrapper.find('.recordings-buttons button');
const dialog = (wrapper) => wrapper.find('.modal');
const dropInput = (wrapper) => dialog(wrapper).find('input[type="file"]');
const vmPicker = (wrapper) => dialog(wrapper).find('select');

const press = async (button) => {
  await button.trigger('click');
  await flushPromises();
};
const openDialog = async (wrapper) => {
  await press(uploadButton(wrapper));
  await importsDone();
};

async function choose(wrapper, ...files) {
  const input = dropInput(wrapper);
  Object.defineProperty(input.element, 'files', {
    value: files,
    configurable: true,
  });
  await input.trigger('change');
  await flushPromises();
}

const pickVm = async (wrapper, name) => {
  await vmPicker(wrapper).setValue(name);
  await flushPromises();
};

// the tab with its dialog open and these files chosen
async function chosen(files = [], { list = listOf() } = {}) {
  const wrapper = await mountComponent(ExperimentRecordingsTab, {
    props: { experiment: 'demo', running: true, list },
    attachTo: document.body,
  });
  await openDialog(wrapper);
  if (files.length) await choose(wrapper, ...files);
  return wrapper;
}

// each file of the dialog: its name, size, and state, its button, and the
// lines below them
const rows = (wrapper) =>
  dialog(wrapper)
    .findAll('.upload-file')
    .map((row) => [
      ...row.findAll('.upload-line:first-child > span').map(textOf),
      row.findAll('button')[0]?.attributes('aria-label') ?? null,
      ...row.findAll(':scope > :not(:first-child)').map(textOf),
    ]);
// the state of each file
const states = (wrapper) => rows(wrapper).map((row) => row[2]);

const footer = (wrapper) => [
  textOf(dialog(wrapper).find('footer [role="status"]')),
  ...dialog(wrapper)
    .findAll('footer button')
    .map(
      (button) =>
        textOf(button) +
        (button.attributes('disabled') === undefined ? '' : ' (disabled)'),
    ),
];

// Has each upload wait until the test answers it. Returns the uploads in
// order: the name that the server gets, the signal, `progress` to tell how
// many of the bytes are sent, and resolve and reject.
function deferredUploads() {
  const uploads = [];
  axios.post.mockImplementation((url, form, config) => {
    expect(url).toBe('experiments/demo/recordings');
    const [file, ...more] = form.getAll('files');
    expect(more).toEqual([]);
    const answer = Promise.withResolvers();
    config.signal.addEventListener('abort', () =>
      answer.reject(
        Object.assign(new Error('canceled'), { code: 'ERR_CANCELED' }),
      ),
    );
    const step =
      (settle) =>
      async (...args) => {
        settle(...args);
        await flushPromises();
      };
    uploads.push({
      name: file.name,
      signal: config.signal,
      progress: step((loaded, total) =>
        config.onUploadProgress({ loaded, total }),
      ),
      resolve: step(() => answer.resolve({ data: { paths: [] } })),
      reject: step(answer.reject),
    });
    return answer.promise;
  });
  return uploads;
}

beforeEach(() => {
  resetMocks();
  setActivePinia(createPinia());
  vi.useFakeTimers({ toFake: ['Date'], now: new Date(NOW) });
  axios.get.mockResolvedValue({
    data: {
      vms: [
        vm({ name: 'web' }),
        vm({ name: 'sensor', external: true }),
        vm({ name: 'hmi', running: false }),
      ],
    },
  });
});

afterEach(() => {
  vi.useRealTimers();
});

describe('the dialog', () => {
  const DROP = 'Drop your recordings here or click to choose them';
  const TYPES = '(Valid file types are .kb and .fb, up to 10 GiB each)';
  const text = (wrapper) => textOf(dialog(wrapper).find('.modal-card-body'));
  const vmHelp = (wrapper) =>
    textOf(
      document.getElementById(
        vmPicker(wrapper).attributes('aria-describedby') ?? '',
      ) ?? document.createElement('p'),
    );

  it('asks for files, and lists the VMs of the experiment', async () => {
    const wrapper = await chosen();
    expect(dialog(wrapper).attributes()).toMatchObject({
      role: 'dialog',
      'aria-modal': 'true',
      'aria-label': 'Upload a Recording',
    });
    expect(textOf(dialog(wrapper).find('label.upload'))).toBe(
      `${DROP}${TYPES}`,
    );
    // a type that the browser leaves out would go with no message
    expect(dropInput(wrapper).attributes('accept')).toBeUndefined();
    expect(text(wrapper)).toContain(
      'The files go to the recordings/ folder of the experiment.',
    );
    expect(dialog(wrapper).find('ul').exists()).toBe(false);

    expect(vmPicker(wrapper).element.labels[0].textContent).toBe(
      'VM (optional)',
    );
    expect(vmPicker(wrapper).findAll('option').map(textOf)).toEqual([
      'No VM: keep the file names',
      'hmi',
      'web',
    ]);
    expect(vmHelp(wrapper)).toBe(
      'Pick a VM to show the files under it in the list. Without a VM, each file keeps its name.',
    );
    expect(footer(wrapper)).toEqual(['', 'Cancel', 'Upload (disabled)']);
  });

  it('shows what becomes of each file with a VM', async () => {
    const wrapper = await chosen([
      fileOf('hmi-walkthrough.fb', { size: 2.1 * GIB }),
      fileOf('hmi-walkthrough.kb', { size: 14.2 * KIB }),
      fileOf('notes.txt', { size: 4 * KIB }),
    ]);
    await pickVm(wrapper, 'hmi');
    expect(rows(wrapper)).toEqual([
      [
        'hmi-walkthrough.fb',
        '2.1 GiB',
        'Ready',
        'Remove hmi-walkthrough.fb from the upload',
        `Saves as hmi-${AT}.fb`,
      ],
      [
        'hmi-walkthrough.kb',
        '14.2 KiB',
        'Ready',
        'Remove hmi-walkthrough.kb from the upload',
        `Saves as hmi-${AT}.kb`,
      ],
      [
        'notes.txt',
        '4.0 KiB',
        'Refused',
        'Remove notes.txt from the upload',
        'Only .kb and .fb files are recordings.',
      ],
    ]);
    expect(dialog(wrapper).find('ul').attributes('aria-label')).toBe(
      'Files of this upload',
    );
    expect(vmHelp(wrapper)).toBe(
      'phēnix saves each file as hmi-<upload time> and shows it under hmi in the list.',
    );
    expect(footer(wrapper)).toEqual(['', 'Cancel', 'Upload 2 files']);
  });

  it('shows the progress of the files while they upload', async () => {
    const uploads = deferredUploads();
    const wrapper = await chosen([
      fileOf('hmi-walkthrough.kb', { size: 14 * KIB }),
      fileOf('hmi-walkthrough.fb', { size: 2.1 * GIB }),
      fileOf('late.kb'),
      fileOf('notes.txt'),
    ]);
    await pickVm(wrapper, 'hmi');
    await press(buttonOf(wrapper, 'Upload 3 files'));
    await uploads[0].resolve();
    await uploads[1].progress(0.42 * 2.1 * GIB, 2.1 * GIB);

    expect(rows(wrapper)).toEqual([
      [
        'hmi-walkthrough.kb',
        '14.0 KiB',
        'Uploaded',
        null,
        `Saved as hmi-${AT}.kb`,
      ],
      [
        'hmi-walkthrough.fb',
        '2.1 GiB',
        'Uploading',
        'Cancel the upload of hmi-walkthrough.fb',
        `Saves as hmi-${AT}.fb`,
        '42%',
      ],
      [
        'late.kb',
        '10 B',
        'Ready',
        'Remove late.kb from the upload',
        `Saves as hmi-${AT}_1.kb`,
      ],
      [
        'notes.txt',
        '10 B',
        'Refused',
        null,
        'Only .kb and .fb files are recordings.',
      ],
    ]);
    const bar = dialog(wrapper).find('progress');
    expect(bar.attributes('aria-label')).toBe('Upload of hmi-walkthrough.fb');
    expect(bar.element.value).toBe(42);
    expect(dropInput(wrapper).exists()).toBe(false);
    expect(vmPicker(wrapper).element.value).toBe('hmi');
    expect(vmPicker(wrapper).attributes('disabled')).toBeDefined();
    expect(footer(wrapper)).toEqual([
      'Closing this window does not stop the upload. The Upload button shows its progress.',
      'Close',
    ]);
  });

  it('tells how many files it uploaded, and why not the others', async () => {
    const uploads = deferredUploads();
    const wrapper = await chosen(
      [
        fileOf('login-setup.kb'),
        fileOf('web-20260929-153012.kb'),
        fileOf('my recording.kb'),
        fileOf('range-day.fb', { size: 12.4 * GIB }),
        fileOf('notes.fb', { head: [0x68, 0x69] }),
      ],
      {
        list: listOf({ recordings: [inRecordings('web-20260929-153012.kb')] }),
      },
    );
    await press(buttonOf(wrapper, 'Upload 1 file'));
    await uploads[0].resolve();

    expect(rows(wrapper)).toEqual([
      ['login-setup.kb', '10 B', 'Uploaded', null],
      ['web-20260929-153012.kb', '10 B', 'Refused', null, EXISTS],
      [
        'my recording.kb',
        '10 B',
        'Refused',
        null,
        'The name can have only letters, digits, and the characters . _ and -',
      ],
      [
        'range-day.fb',
        '12.4 GiB',
        'Refused',
        null,
        'The file is larger than the limit of 10 GiB.',
      ],
      [
        'notes.fb',
        '10 B',
        'Refused',
        null,
        'The file is not a screen recording.',
      ],
    ]);
    expect(dropInput(wrapper).exists()).toBe(true);
    expect(vmPicker(wrapper).attributes('disabled')).toBeUndefined();
    expect(footer(wrapper)).toEqual(['1 of 5 files uploaded.', 'Close']);
    expect(toasts()).toEqual([]);
    expect(notices.open).not.toHaveBeenCalled();

    await press(buttonOf(wrapper, 'Close'));
    await openDialog(wrapper);
    expect(footer(wrapper)).toEqual(['', 'Cancel', 'Upload (disabled)']);
  });

  it('shows names with the time of the last choice of a file or a VM', async () => {
    const wrapper = await chosen();
    vi.setSystemTime(new Date('2026-09-29T16:20:00Z'));
    await pickVm(wrapper, 'hmi');
    vi.setSystemTime(new Date('2026-09-29T16:25:00Z'));
    await choose(wrapper, fileOf('a.kb'));
    expect(rows(wrapper)[0][4]).toBe('Saves as hmi-20260929-162500.kb');
    vi.setSystemTime(new Date('2026-09-29T16:30:00Z'));
    await pickVm(wrapper, 'web');
    expect(rows(wrapper)[0][4]).toBe('Saves as web-20260929-163000.kb');
  });

  it('takes a file that is dropped on it', async () => {
    const wrapper = await chosen();
    await dialog(wrapper)
      .find('.upload-draggable')
      .trigger('drop', { dataTransfer: { files: [fileOf('a.kb')] } });
    await flushPromises();
    expect(states(wrapper)).toEqual(['Ready']);
  });

  it.each([0, null])('names no size limit for %s', async (maxSizeMiB) => {
    const wrapper = await chosen([], { list: listOf({ maxSizeMiB }) });
    expect(text(wrapper)).toContain('(Valid file types are .kb and .fb)');
  });

  it('takes a refused name with a VM, and refuses one that the list gets', async () => {
    const list = listOf();
    const wrapper = await chosen([fileOf('my file.kb'), fileOf('b.kb')], {
      list,
    });
    expect(states(wrapper)).toEqual(['Refused', 'Ready']);
    await pickVm(wrapper, 'web');
    expect(states(wrapper)).toEqual(['Ready', 'Ready']);
    await pickVm(wrapper, '');
    list.recordings = [inRecordings('b.kb')];
    await nextTick();
    expect(states(wrapper)).toEqual(['Refused', 'Refused']);
    // a file outside recordings/ does not count
    list.recordings = [{ ...inRecordings('b.kb'), path: '' }];
    await nextTick();
    expect(states(wrapper)).toEqual(['Refused', 'Ready']);
    // nor does one in a folder of recordings/
    list.recordings = [
      { ...inRecordings('b.kb'), path: 'recordings/old/b.kb' },
    ];
    await nextTick();
    expect(states(wrapper)).toEqual(['Refused', 'Ready']);
    expect(axios.post).not.toHaveBeenCalled();
  });

  it('refuses a .fb file that it cannot read', async () => {
    const folder = fileOf('folder.fb');
    folder.slice = () => ({ arrayBuffer: () => Promise.reject(new Error()) });
    const wrapper = await chosen([folder, fileOf('empty.fb', { head: [] })]);
    expect(states(wrapper)).toEqual(['Refused', 'Refused']);
    expect(footer(wrapper)).toEqual(['', 'Cancel', 'Upload (disabled)']);
  });

  it('lets the browser give the same file again', async () => {
    const wrapper = await chosen();
    const cleared = vi.spyOn(dropInput(wrapper).element, 'value', 'set');
    await choose(wrapper, fileOf('a.kb'));
    expect(cleared).toHaveBeenCalledWith('');
    await press(byLabel(wrapper, 'Remove a.kb from the upload'));
    expect(rows(wrapper)).toEqual([]);
    await choose(wrapper, fileOf('a.kb'));
    expect(states(wrapper)).toEqual(['Ready']);
  });

  it('is empty again after Cancel', async () => {
    const wrapper = await chosen([fileOf('a.kb')]);
    await pickVm(wrapper, 'hmi');
    // chosen, and read after the dialog closed
    const read = Promise.withResolvers();
    const slow = fileOf('slow.fb');
    slow.slice = () => ({ arrayBuffer: () => read.promise });
    await choose(wrapper, slow);
    await press(buttonOf(wrapper, 'Cancel'));
    expect(dialog(wrapper).element.style.display).toBe('none');
    read.resolve(new Uint8Array([0x1f, 0x8b]).buffer);
    await flushPromises();

    await openDialog(wrapper);
    expect(rows(wrapper)).toEqual([]);
    expect(vmPicker(wrapper).element.value).toBe('');
    expect(axios.post).not.toHaveBeenCalled();
  });

  describe('with no VMs to pick', () => {
    it('names the permission that the role does not have', async () => {
      rbac.allowed = denyOnly(['vms', 'list']);
      const wrapper = await chosen([fileOf('a.kb')]);
      expect(axios.get).not.toHaveBeenCalled();
      expect(vmPicker(wrapper).attributes('disabled')).toBeDefined();
      expect(vmHelp(wrapper)).toBe(
        'Your role does not permit this action (vms list)',
      );
      expect(footer(wrapper)).toEqual(['', 'Cancel', 'Upload 1 file']);
    });

    it('says that they could not be listed, and reads them again', async () => {
      const vms = axios.get.getMockImplementation();
      axios.get.mockRejectedValue(httpError(500, { message: 'no answer' }));
      const wrapper = await chosen();
      expect(vmHelp(wrapper)).toBe('Could not list the VMs.');
      await press(buttonOf(wrapper, 'Cancel'));

      axios.get.mockImplementation(vms);
      await openDialog(wrapper);
      expect(axios.get.mock.calls).toEqual([
        ['experiments/demo/vms', undefined],
        ['experiments/demo/vms', undefined],
      ]);
      expect(vmPicker(wrapper).findAll('option')).toHaveLength(3);
      expect(vmHelp(wrapper)).toContain('Pick a VM');
    });
  });
});

describe('an upload', () => {
  it('sends one file at a time, and only after the click', async () => {
    const uploads = deferredUploads();
    const list = listOf();
    const wrapper = await chosen(
      [fileOf('x.fb'), fileOf('y.kb'), fileOf('x.kb')],
      { list },
    );
    await pickVm(wrapper, 'hmi');
    expect(axios.post).not.toHaveBeenCalled();

    // the names have the time of the click, not of the choice
    vi.setSystemTime(new Date('2026-09-29T16:20:00Z'));
    const click = buttonOf(wrapper, 'Upload 3 files');
    await Promise.all([press(click), press(click)]);
    const names = [
      'hmi-20260929-162000.fb',
      'hmi-20260929-162000_1.kb',
      'hmi-20260929-162000.kb',
    ];
    for (const [i, name] of names.entries()) {
      expect(uploads.map((upload) => upload.name)).toEqual(
        names.slice(0, i + 1),
      );
      expect(rows(wrapper)[i][4]).toBe(`Saves as ${name}`);
      expect(list.reload).toHaveBeenCalledTimes(i);
      // the list can have the file before the upload ends
      list.recordings = [...list.recordings, inRecordings(name)];
      await uploads[i].resolve();
      expect(rows(wrapper)[i].slice(2)).toEqual([
        'Uploaded',
        null,
        `Saved as ${name}`,
      ]);
    }
    expect(uploads).toHaveLength(3);
    expect(list.reload).toHaveBeenCalledTimes(3);
    expect(footer(wrapper)).toEqual(['3 of 3 files uploaded.', 'Close']);
  });

  it('shows its progress on the button of the tab', async () => {
    const uploads = deferredUploads();
    const wrapper = await chosen([
      fileOf('a.kb', { size: 100 }),
      fileOf('b.kb', { size: 300 }),
      fileOf('c.txt', { size: 9999 }),
    ]);
    const shown = () => textOf(uploadButton(wrapper));
    expect(shown()).toBe('Upload');
    await press(buttonOf(wrapper, 'Upload 2 files'));
    expect(shown()).toBe('Uploading 0%');
    // the request is larger than the file
    await uploads[0].progress(110, 220);
    expect(shown()).toBe('Uploading 13%');
    // an event with no total
    await uploads[0].progress(110);
    expect(shown()).toBe('Uploading 25%');
    await uploads[0].reject(httpError(500, { message: 'disk full' }));
    await uploads[1].progress(200, 400);
    expect(shown()).toBe('Uploading 63%');
    await uploads[1].resolve();
    expect(shown()).toBe('Upload');
  });

  it('shows 0% for an empty file', async () => {
    deferredUploads();
    const wrapper = await chosen([fileOf('empty.kb', { size: 0 })]);
    await press(buttonOf(wrapper, 'Upload 1 file'));
    expect(textOf(uploadButton(wrapper))).toBe('Uploading 0%');
  });

  it('goes on while the dialog is closed, and then tells its result', async () => {
    const uploads = deferredUploads();
    const wrapper = await chosen([fileOf('a.kb'), fileOf('b.kb')]);
    await press(buttonOf(wrapper, 'Upload 2 files'));
    await press(buttonOf(wrapper, 'Close'));
    await openDialog(wrapper);
    expect(states(wrapper)).toEqual(['Uploading', 'Ready']);
    await press(buttonOf(wrapper, 'Close'));
    await uploads[0].resolve();
    expect(toasts()).toEqual([]);
    await uploads[1].resolve();
    expect(toasts()).toEqual([
      { text: 'Uploaded 2 files', type: 'is-success' },
    ]);

    await openDialog(wrapper);
    expect(rows(wrapper)).toEqual([]);
    expect(footer(wrapper)).toEqual(['', 'Cancel', 'Upload (disabled)']);
  });

  it('goes on after the tab is gone, and names the files that failed', async () => {
    const uploads = deferredUploads();
    const wrapper = await chosen([
      fileOf('a.kb'),
      fileOf('b.kb'),
      fileOf('c.kb'),
      fileOf('d.txt'),
    ]);
    await press(buttonOf(wrapper, 'Upload 3 files'));
    wrapper.unmount();
    await uploads[0].resolve();
    await uploads[1].reject(httpError(500, { message: 'disk full' }));
    expect(notices.open).not.toHaveBeenCalled();
    await uploads[2].resolve();
    expect(uploads).toHaveLength(3);
    expect(lastNotice().type).toBe('is-warning');
    for (const part of [
      'Uploaded 2 of 4 files: 2 failed',
      'b.kb: disk full',
      'd.txt: Only .kb and .fb files are recordings.',
    ]) {
      expect(noticeText()).toContain(part);
    }
    expect(noticeText()).not.toContain('Retry');
  });

  describe.each([
    ['nobody is signed in', null],
    ['another user is signed in', 'bob'],
  ])('after a sign-out, when %s', (_, username) => {
    // starts the upload, then signs out, which leaves the page
    async function signOutDuring(...files) {
      const uploads = deferredUploads();
      const wrapper = await chosen(files);
      await press(buttonOf(wrapper, `Upload ${plural(files.length, 'file')}`));
      wrapper.unmount();
      store.username = username;
      return uploads;
    }

    it('sends no file that waits', async () => {
      const uploads = await signOutDuring(fileOf('a.kb'), fileOf('b.kb'));
      await uploads[0].resolve();
      expect(uploads).toHaveLength(1);
      expect(toasts()).toEqual([]);
    });

    it('does not tell the result', async () => {
      const uploads = await signOutDuring(fileOf('a.kb'));
      await uploads[0].reject(httpError(500, { message: 'disk full' }));
      expect(notices.open).not.toHaveBeenCalled();
    });
  });

  it.each([
    [
      '403',
      httpError(403, { message: 'forbidden' }),
      'Your role does not permit this action (experiments/files create)',
    ],
    [
      '409',
      httpError(409, { message: 'file exists: recordings/a.kb' }),
      EXISTS,
    ],
    [
      '413',
      httpError(413, { message: 'file too large' }),
      'The file is larger than the limit of 10 GiB.',
    ],
    [
      '413 with no known limit',
      httpError(413, { message: 'file too large' }),
      'The file is larger than the limit of the server.',
      { maxSizeMiB: null },
    ],
    [
      '400',
      httpError(400, { message: 'bad name', cause: 'a.kb' }),
      'bad name: a.kb',
    ],
    ['503', httpError(503, { message: 'shutting down' }), 'shutting down'],
    ['no answer', new Error('socket hang up'), 'socket hang up'],
  ])('says why the server refused a file: %s', async (_, err, text, fields) => {
    const uploads = deferredUploads();
    const list = listOf(fields);
    const wrapper = await chosen([fileOf('a.kb'), fileOf('b.kb')], { list });
    await press(buttonOf(wrapper, 'Upload 2 files'));
    await uploads[0].reject(err);
    expect(rows(wrapper)[0].slice(2)).toEqual(['Refused', null, text]);
    expect(list.reload).toHaveBeenCalledTimes(text === EXISTS ? 1 : 0);
    // the next file goes on
    await uploads[1].resolve();
    expect(footer(wrapper)).toEqual(['1 of 2 files uploaded.', 'Close']);
  });

  it('stops for a canceled file, and goes on with the next', async () => {
    const uploads = deferredUploads();
    const wrapper = await chosen([fileOf('a.kb'), fileOf('b.kb')]);
    await press(buttonOf(wrapper, 'Upload 2 files'));
    expect(uploads[0].signal.aborted).toBe(false);
    await press(byLabel(wrapper, 'Cancel the upload of a.kb'));
    expect(uploads[0].signal.aborted).toBe(true);
    expect(rows(wrapper).map(([name]) => name)).toEqual(['b.kb']);
    expect(uploads.map(({ name }) => name)).toEqual(['a.kb', 'b.kb']);

    // with no file left there is no result to tell
    await press(byLabel(wrapper, 'Cancel the upload of b.kb'));
    expect(rows(wrapper)).toEqual([]);
    expect(footer(wrapper)).toEqual(['', 'Cancel', 'Upload (disabled)']);
    expect(toasts()).toEqual([]);
    expect(notices.open).not.toHaveBeenCalled();
  });

  it('does not send a file that is removed while it waits', async () => {
    const uploads = deferredUploads();
    const wrapper = await chosen([fileOf('a.kb'), fileOf('b.kb')]);
    await press(buttonOf(wrapper, 'Upload 2 files'));
    await press(byLabel(wrapper, 'Remove b.kb from the upload'));
    await uploads[0].resolve();
    expect(uploads).toHaveLength(1);
    expect(footer(wrapper)).toEqual(['1 of 1 file uploaded.', 'Close']);
  });

  it('gives the form again for new files, with the uploaded ones', async () => {
    const uploads = deferredUploads();
    const wrapper = await chosen([fileOf('a.kb'), fileOf('b.txt')]);
    await press(buttonOf(wrapper, 'Upload 1 file'));
    await uploads[0].resolve();
    // a.kb exists now, though the list does not have it yet
    await choose(wrapper, fileOf('a.kb'), fileOf('c.kb'));
    expect(rows(wrapper)).toEqual([
      ['a.kb', '10 B', 'Uploaded', null],
      [
        'b.txt',
        '10 B',
        'Refused',
        'Remove b.txt from the upload',
        'Only .kb and .fb files are recordings.',
      ],
      ['a.kb', '10 B', 'Refused', 'Remove a.kb from the upload', EXISTS],
      ['c.kb', '10 B', 'Ready', 'Remove c.kb from the upload'],
    ]);
    expect(footer(wrapper)).toEqual(['', 'Cancel', 'Upload 1 file']);
    await press(buttonOf(wrapper, 'Upload 1 file'));
    expect(uploads.map(({ name }) => name)).toEqual(['a.kb', 'c.kb']);
    // the first a.kb was in the batch before
    await uploads[1].resolve();
    expect(footer(wrapper)).toEqual(['1 of 3 files uploaded.', 'Close']);
  });

  it('offers the second of two files with one name when the first fails', async () => {
    const uploads = deferredUploads();
    const wrapper = await chosen([fileOf('a.kb'), fileOf('a.kb')]);
    expect(states(wrapper)).toEqual(['Ready', 'Refused']);
    await press(buttonOf(wrapper, 'Upload 1 file'));
    expect(states(wrapper)).toEqual(['Uploading', 'Refused']);
    await uploads[0].reject(httpError(500, { message: 'disk full' }));
    expect(uploads).toHaveLength(1);
    expect(states(wrapper)).toEqual(['Refused', 'Ready']);
    expect(footer(wrapper)).toEqual([
      '0 of 2 files uploaded.',
      'Cancel',
      'Upload 1 file',
    ]);
    await pickVm(wrapper, 'web');
    expect(footer(wrapper)[0]).toBe('');
  });
});

describe('the focus', () => {
  const focused = () =>
    document.activeElement.getAttribute('aria-label') ??
    (document.activeElement.type === 'file'
      ? 'the drop input'
      : textOf(document.activeElement));
  const pressFocused = async (button) => {
    button.element.focus();
    await press(button);
  };

  it('goes to the next row when a file is removed, then to the drop input', async () => {
    const wrapper = await chosen(
      ['a.kb', 'b.kb', 'c.kb'].map((n) => fileOf(n)),
    );
    await pressFocused(byLabel(wrapper, 'Remove b.kb from the upload'));
    expect(focused()).toBe('Remove c.kb from the upload');
    await pressFocused(byLabel(wrapper, 'Remove c.kb from the upload'));
    expect(focused()).toBe('the drop input');
  });

  it('stays in the dialog as an upload starts and ends', async () => {
    const uploads = deferredUploads();
    const wrapper = await chosen([fileOf('a.kb'), fileOf('b.kb')]);
    await pressFocused(buttonOf(wrapper, 'Upload 2 files'));
    expect(focused()).toBe('Close');
    byLabel(wrapper, 'Cancel the upload of a.kb').element.focus();
    await uploads[0].resolve();
    expect(focused()).toBe('Cancel the upload of b.kb');
    await uploads[1].resolve();
    expect(dialog(wrapper).element.contains(document.activeElement)).toBe(true);
    expect(document.activeElement).not.toBe(dialog(wrapper).element);
  });

  it('returns to the Upload button when the dialog closes', async () => {
    const wrapper = await chosen();
    await press(buttonOf(wrapper, 'Cancel'));
    await pressFocused(uploadButton(wrapper));
    await choose(wrapper, fileOf('a.kb'));
    byLabel(wrapper, 'Remove a.kb from the upload').element.focus();
    document.dispatchEvent(new KeyboardEvent('keyup', { key: 'Escape' }));
    await flushPromises();
    expect(dialog(wrapper).element.style.display).toBe('none');
    expect(document.activeElement).toBe(uploadButton(wrapper).element);
  });
});
