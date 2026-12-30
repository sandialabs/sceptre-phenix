// The dialog that replays a keyboard recording on the VMs that the user checks.
import { flushPromises } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { axios, modules, notify, rbac, resetMocks } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/notify.js', modules.notify);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/errorNotif.js', modules.errorNotif);
vi.mock('@/store.js', modules.store);

import ReplayModal from '@/recordings/ReplayModal.vue';
import { httpError, vm } from './helpers/fixtures.js';
import { buttons, mountComponent, textOf, toasts } from './helpers/mount.js';
import { denyOnly } from './helpers/permissions.js';

const MIB = 1024 ** 2;
const LIST_URL = 'experiments/demo/recordings';
const VMS_URL = 'experiments/demo/vms';
const SECONDS_5 = '5000000000:KeyEvent,true,a\n';

const recording = (name, fields = {}) => ({
  path: `recordings/${name}`,
  name,
  vm: '',
  type: 'keyboard',
  state: 'stopped',
  started: '',
  size: 1229,
  host: '',
  ...fields,
});
const LOGIN = recording('login-setup.kb');
const WEB = recording('web-20260929-153012.kb', {
  vm: 'web',
  started: '2026-09-29T15:30:12Z',
});
const VMS = [
  vm({ name: 'web', host: 'compute1' }),
  vm({ name: 'plc', host: 'compute2' }),
  vm({ name: 'sensor', external: true, running: false, host: '' }),
  vm({ name: 'historian', host: 'compute2' }),
  vm({ name: 'db', host: 'compute2', state: 'PAUSED', running: false }),
];

// Answers the requests of the dialog: `files` gives the text of a recording
// by its name, or the error, or a promise of either.
function answer({ files = {}, vms = VMS, ...list } = {}) {
  const lists = {
    [LIST_URL]: {
      recordings: [LOGIN, WEB],
      playbacks: [],
      support: { available: true, pause: true },
      ...list,
    },
    [VMS_URL]: { vms },
  };
  axios.get.mockImplementation(async (url) => {
    if (lists[url]) return { data: lists[url] };
    const file = await files[url.split('/').at(-1)];
    if (typeof file !== 'string') throw file ?? httpError(404, {});
    return { data: file };
  });
}

async function open(props = {}) {
  const wrapper = await mountComponent(ReplayModal, {
    props: { experiment: 'demo', ...props },
    attachTo: document.body,
  });
  await flushPromises();
  return wrapper;
}

const picker = (wrapper) => wrapper.find('select');
const pick = async (wrapper, name) => {
  await picker(wrapper).setValue(`recordings/${name}`);
  await flushPromises();
};
const lengthLine = (wrapper) => textOf(wrapper.find('.replay-length'));
const fileReads = () =>
  axios.get.mock.calls.map(([url]) => url).filter((url) => /\.kb$/.test(url));

// each row: the name, the state, and the host or the reason
const rows = (wrapper) =>
  wrapper
    .findAll('.replay-vm')
    .map((row) => row.findAll('.control-label > *').map(textOf));
const box = (wrapper, name) =>
  wrapper
    .findAll('.replay-vm')
    .find((row) => textOf(row.find('b')) === name)
    .find('input');
const checked = (wrapper) =>
  wrapper
    .findAll('.replay-vm')
    .filter((row) => row.find('input').element.checked)
    .map((row) => textOf(row.find('b')));
const filterBy = (wrapper, text) =>
  wrapper.find('[aria-label="Filter the VMs"]').setValue(text);
const press = async (wrapper, text) => {
  await wrapper
    .findAll('button')
    .find((button) => textOf(button) === text)
    .trigger('click');
  await flushPromises();
};
// the last button of the dialog, as `buttons` tells it
const replayButton = (wrapper) => buttons(wrapper).at(-1);

beforeEach(() => {
  resetMocks();
  setActivePinia(createPinia());
  answer();
});

describe('the recordings', () => {
  it('are the keyboard files that are not written now, newest first', async () => {
    const later = { started: '2026-09-30T08:00:00Z' };
    answer({
      recordings: [
        recording('b.kb'),
        recording('a.kb'),
        recording('web-20260930-080000.kb', { ...later, state: 'recording' }),
        recording('plc-20260930-080000.kb', { ...later, state: 'paused' }),
        recording('db-20260930-080000.fb', { ...later, type: 'screen' }),
        recording('mm_vnc_1.kb'),
        WEB,
        recording('db-20260930-080000.kb', later),
      ],
    });
    const wrapper = await open();
    expect(picker(wrapper).element.labels[0].textContent).toBe('Recording');
    expect(picker(wrapper).findAll('option').map(textOf)).toEqual([
      'db-20260930-080000.kb',
      WEB.name,
      'a.kb',
      'b.kb',
    ]);
    expect(picker(wrapper).element.value).toBe(
      'recordings/db-20260930-080000.kb',
    );
  });

  it.each([
    ['is selected', LOGIN.path, LOGIN.path],
    ['that is gone gives the first one', 'recordings/gone.kb', WEB.path],
  ])('the one that the caller names %s', async (_, path, want) => {
    expect(picker(await open({ path })).element.value).toBe(want);
  });

  it('can be none, which leaves nothing to replay', async () => {
    answer({ recordings: [] });
    const wrapper = await open({ vms: ['web'] });
    expect(picker(wrapper).exists()).toBe(false);
    expect(textOf(wrapper)).toContain(
      'This experiment has no keyboard recording to replay.',
    );
    expect(checked(wrapper)).toEqual(['web']);
    expect(replayButton(wrapper)).toBe('Replay (disabled)');
  });
});

describe('the length of the recording', () => {
  it('follows the selected one', async () => {
    answer({
      files: {
        [WEB.name]: SECONDS_5,
        [LOGIN.name]: SECONDS_5.repeat(2),
      },
    });
    const wrapper = await open();
    expect(lengthLine(wrapper)).toBe('5 s of input · 1 event');
    expect(axios.get.mock.lastCall).toEqual([
      `experiments/demo/files/${WEB.name}`,
      expect.objectContaining({ params: { path: WEB.path } }),
    ]);
    await pick(wrapper, LOGIN.name);
    expect(lengthLine(wrapper)).toBe('10 s of input · 2 events');
  });

  it.each([
    ['a file with LoadFile', '5:LoadFile,b.kb\n', {}, 1, ''],
    ['a file that cannot be read', httpError(404, {}), {}, 1, ''],
    ['10 MiB', SECONDS_5, { size: 10 * MIB }, 1, '5 s of input · 1 event'],
    ['more than 10 MiB', SECONDS_5, { size: 10 * MIB + 1 }, 0, ''],
    [
      'a size that is not known',
      SECONDS_5,
      { size: undefined },
      1,
      '5 s of input · 1 event',
    ],
  ])('for %s', async (_, file, fields, reads, want) => {
    answer({
      recordings: [{ ...LOGIN, ...fields }],
      files: { [LOGIN.name]: file },
    });
    const wrapper = await open();
    expect(lengthLine(wrapper)).toBe(want);
    expect(fileReads()).toHaveLength(reads);
    expect(notify.error).not.toHaveBeenCalled();
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);
  });

  it('goes when the next recording has none', async () => {
    answer({
      files: { [WEB.name]: SECONDS_5, [LOGIN.name]: '5:LoadFile,b.kb\n' },
    });
    const wrapper = await open();
    expect(lengthLine(wrapper)).toBe('5 s of input · 1 event');
    await pick(wrapper, LOGIN.name);
    expect(lengthLine(wrapper)).toBe('');
  });

  it('is not that of a recording that is no longer selected', async () => {
    const slow = Promise.withResolvers();
    const next = Promise.withResolvers();
    answer({
      files: { [WEB.name]: slow.promise, [LOGIN.name]: next.promise },
    });
    const wrapper = await open();
    await pick(wrapper, LOGIN.name);
    slow.resolve(SECONDS_5);
    await flushPromises();
    expect(lengthLine(wrapper)).toBe('');
    next.resolve(SECONDS_5.repeat(2));
    await flushPromises();
    expect(lengthLine(wrapper)).toBe('10 s of input · 2 events');
  });
});

describe('the VMs', () => {
  it('are those of the experiment by name, with no external node', async () => {
    const wrapper = await open();
    const group = wrapper.find('[role="group"]');
    expect(
      textOf(document.getElementById(group.attributes('aria-labelledby'))),
    ).toBe('Replay on');
    expect(rows(wrapper)).toEqual([
      ['db', 'Paused', 'not running'],
      ['historian', 'Running', 'compute2'],
      ['plc', 'Running', 'compute2'],
      ['web', 'Running', 'compute1'],
    ]);
    expect(checked(wrapper)).toEqual([]);
    expect(replayButton(wrapper)).toBe('Replay (disabled)');
  });

  // each row also has what the rules after it rule out
  it.each([
    ['not permitted', { running: false, busy: true }, true, true],
    ['not running', { running: false, busy: true }, true, false],
    ['busy', { busy: true }, true, false],
    ['already replaying', {}, true, false],
    ['compute1', {}, false, false],
  ])('say "%s"', async (note, fields, replays, denied) => {
    if (denied) {
      rbac.allowed = denyOnly(['vms/playback', 'create', 'demo/web']);
    }
    answer({
      vms: [vm({ name: 'web', host: 'compute1', ...fields })],
      playbacks: replays ? [{ vm: 'web', path: WEB.path, paused: true }] : [],
    });
    const wrapper = await open({ vms: ['web'] });
    const free = note === 'compute1';
    expect(rows(wrapper)[0][2]).toBe(note);
    expect(box(wrapper, 'web').attributes('disabled')).toBe(
      free ? undefined : '',
    );
    // the caller cannot check a VM that cannot replay
    expect(checked(wrapper)).toEqual(free ? ['web'] : []);
    // the keyboard reaches the box to scroll it in each case
    expect(wrapper.find('[role="group"]').attributes('tabindex')).toBe(
      free ? undefined : '0',
    );
  });

  it('keep their checks when the filter hides them', async () => {
    const wrapper = await open({ vms: ['web'] });
    await filterBy(wrapper, ' HIST');
    expect(rows(wrapper).map(([name]) => name)).toEqual(['historian']);
    await box(wrapper, 'historian').setValue(true);
    expect(replayButton(wrapper)).toBe('Replay on 2 VMs');
    await filterBy(wrapper, 'x');
    expect(rows(wrapper)).toEqual([]);
    expect(textOf(wrapper)).toContain('No VM matches the filter.');
    expect(buttons(wrapper)).toEqual([
      'Select all (disabled)',
      'Cancel',
      'Replay on 2 VMs',
    ]);
    await filterBy(wrapper, '');
    expect(checked(wrapper)).toEqual(['historian', 'web']);
    await box(wrapper, 'web').setValue(false);
    expect(replayButton(wrapper)).toBe('Replay on 1 VM');
  });

  it('are checked and unchecked together, those that the filter shows', async () => {
    const wrapper = await open({ vms: ['plc'] });
    await filterBy(wrapper, 'b');
    await press(wrapper, 'Select all');
    // db does not run
    await filterBy(wrapper, '');
    expect(checked(wrapper)).toEqual(['plc', 'web']);

    await press(wrapper, 'Select all');
    expect(checked(wrapper)).toEqual(['historian', 'plc', 'web']);
    await filterBy(wrapper, 'web');
    await press(wrapper, 'Clear all');
    await filterBy(wrapper, '');
    expect(checked(wrapper)).toEqual(['historian', 'plc']);
    await press(wrapper, 'Select all');
    await press(wrapper, 'Clear all');
    expect(checked(wrapper)).toEqual([]);
    expect(replayButton(wrapper)).toBe('Replay (disabled)');
  });

  it('can be none', async () => {
    answer({ vms: [] });
    expect(textOf(await open())).toContain('There is no VM to replay on.');
  });

  it('cannot be checked when minimega cannot replay', async () => {
    const reason = 'requires minimega 3.4.0 or later; the head node runs 3.3.0';
    answer({ support: { available: false, reason } });
    const wrapper = await open({ vms: ['web'] });
    expect(textOf(wrapper.find('.replay-unavailable'))).toBe(
      `Cannot replay a recording: ${reason}`,
    );
    expect(checked(wrapper)).toEqual([]);
    for (const name of ['db', 'historian', 'plc', 'web']) {
      expect(box(wrapper, name).attributes('disabled')).toBe('');
    }
    expect(buttons(wrapper)).toEqual([
      'Select all (disabled)',
      'Cancel',
      'Replay (disabled)',
    ]);
  });
});

describe('the load', () => {
  it('waits for the recordings and the VMs', async () => {
    const calls = {};
    axios.get.mockImplementation((url) => {
      calls[url] = Promise.withResolvers();
      return calls[url].promise;
    });
    const wrapper = await open({ vms: ['web'] });
    expect(Object.keys(calls)).toEqual([LIST_URL, VMS_URL]);
    calls[VMS_URL].resolve({ data: { vms: VMS } });
    await flushPromises();
    expect(textOf(wrapper.find('[role="status"]'))).toBe('Loading…');
    expect(buttons(wrapper)).toEqual(['Cancel', 'Replay (disabled)']);
    calls[LIST_URL].resolve({ data: { recordings: [LOGIN], playbacks: [] } });
    await flushPromises();
    expect(textOf(wrapper)).not.toContain('Loading…');
    // with a support that is not known, the server decides
    expect(replayButton(wrapper)).toBe('Replay on 1 VM');
  });

  it.each([
    [[LIST_URL], ['Could not load the recordings: no answer: compute4']],
    [[VMS_URL], ['Could not load the VMs: no answer: compute4']],
    [
      [LIST_URL, VMS_URL],
      [
        'Could not load the recordings: no answer: compute4',
        'Could not load the VMs: no answer: compute4',
      ],
    ],
  ])('says that %j failed', async (failing, texts) => {
    const good = axios.get.getMockImplementation();
    axios.get.mockImplementation(async (url) => {
      if (failing.includes(url)) {
        throw httpError(502, { message: 'no answer', cause: 'compute4' });
      }
      return good(url);
    });
    const wrapper = await open({ vms: ['web'] });
    expect(wrapper.findAll('[role="alert"]').map(textOf)).toEqual(texts);
    expect(buttons(wrapper)).toEqual(['Cancel', 'Replay (disabled)']);
  });
});

describe('the start', () => {
  const VMS_REPLAYED = ['historian', 'web'];
  const JOB = [
    'experiments/demo/vms/actions',
    { action: 'replay', vms: VMS_REPLAYED, path: LOGIN.path },
  ];

  it('sends the recording and the VMs one time, then closes', async () => {
    const job = Promise.withResolvers();
    axios.post.mockReturnValue(job.promise);
    const wrapper = await open({ path: LOGIN.path, vms: ['web', 'historian'] });
    await press(wrapper, 'Replay on 2 VMs');
    await press(wrapper, 'Replay on 2 VMs');
    expect(axios.post.mock.calls).toEqual([JOB]);
    expect(replayButton(wrapper)).toBe('Replay on 2 VMs (spinning)');
    expect(wrapper.emitted('close')).toBeUndefined();

    const data = {
      id: 'job1',
      status: 'succeeded',
      revision: 1,
      items: VMS_REPLAYED.map((name) => ({ name, status: 'succeeded' })),
    };
    axios.get.mockResolvedValue({ data });
    job.resolve({ data });
    await flushPromises();
    expect(toasts()).toEqual([
      { text: 'Started the replay on 2 VMs', type: 'is-success' },
    ]);
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  it('stays open when the server refuses the request', async () => {
    const refused = httpError(400, { message: 'not a keyboard recording' });
    axios.post.mockRejectedValue(refused);
    const wrapper = await open({ path: LOGIN.path, vms: VMS_REPLAYED });
    await press(wrapper, 'Replay on 2 VMs');
    expect(notify.error.mock.calls).toEqual([[refused]]);
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(replayButton(wrapper)).toBe('Replay on 2 VMs');
    await press(wrapper, 'Replay on 2 VMs');
    expect(axios.post.mock.calls).toEqual([JOB, JOB]);
  });

  it('does not come from Enter in the filter', async () => {
    const wrapper = await open({ vms: ['web'] });
    const submit = new Event('submit', { cancelable: true });
    wrapper.element.dispatchEvent(submit);
    await flushPromises();
    expect(submit.defaultPrevented).toBe(true);
    expect(axios.post).not.toHaveBeenCalled();
  });

  it('is not needed: Cancel closes the dialog', async () => {
    const wrapper = await open({ vms: ['web'] });
    await press(wrapper, 'Cancel');
    expect(wrapper.emitted('close')).toHaveLength(1);
    expect(axios.post).not.toHaveBeenCalled();
  });
});
