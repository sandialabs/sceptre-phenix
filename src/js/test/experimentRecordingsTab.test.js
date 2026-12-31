// The Recordings tab of the experiment pages: the recordings and the replays
// with their controls, the Upload button, the actions on all VMs, and the tab
// in both pages.
import { flushPromises } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { reactive } from 'vue';

const { axios, modules, notices, notify, rbac, resetMocks, saver } =
  await vi.hoisted(() => import('./helpers/mocks.js'));
vi.mock('@/utils/notify.js', modules.notify);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/errorNotif.js', modules.errorNotif);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/websocket', modules.websocket);
vi.mock('@/utils/pageLoader.js', modules.pageLoader);
vi.mock('file-saver', modules.fileSaver);

import ExperimentRecordingsTab from '@/components/experiment/ExperimentRecordingsTab.vue';
import RunningExperiment from '@/views/experiment/RunningExperiment.vue';
import StoppedExperiment from '@/views/experiment/StoppedExperiment.vue';
import { forgetServer } from '@/utils/freshness.js';
import { never } from './helpers/async.js';
import { httpError, vm } from './helpers/fixtures.js';
import {
  confirmDialog,
  dialogs,
  mountComponent,
  mountPage,
  tableRows,
  textOf,
  toasts,
} from './helpers/mount.js';
import { failModule, holdModule, importsDone } from './helpers/onDemand.js';
import { denyOnly } from './helpers/permissions.js';

const MIB = 1024 ** 2;
const OLD = 'requires minimega 3.4.0 or later; the head node runs 3.3.0';
const NO_PAUSE = 'requires minimega 3.6.0 or later; the head node runs 3.4.0';
const SUPPORTED = { available: true, pause: true, version: '3.6.0' };
const WITHOUT_PAUSE = {
  available: true,
  pause: false,
  pauseReason: NO_PAUSE,
  version: '3.4.0',
};

// a recording as the list gives it, in a file named for its VM
const recording = (vmName, type, state, fields = {}) => {
  const name = `${vmName}-20260929-153012.${type === 'screen' ? 'fb' : 'kb'}`;
  return {
    path: `recordings/${name}`,
    name,
    vm: vmName,
    type,
    state,
    started: '2026-09-29T15:30:12Z',
    host: 'compute1',
    ...fields,
  };
};

// the rows of the accepted mockup
const BOARD = [
  recording('web', 'screen', 'recording', {
    size: 148 * MIB,
    elapsedSeconds: 133,
  }),
  recording('web', 'keyboard', 'recording', {
    size: 6246,
    elapsedSeconds: 133,
  }),
  recording('plc', 'screen', 'paused', {
    size: 31 * MIB,
    durationSeconds: 75,
  }),
  recording('hmi', 'screen', 'full', {
    size: 10240 * MIB,
    durationSeconds: 3725,
  }),
  recording('db', 'screen', 'stopped', {
    size: 48.2 * MIB,
    durationSeconds: 268,
  }),
  recording('', 'keyboard', 'stopped', {
    path: 'recordings/login-setup.kb',
    name: 'login-setup.kb',
    started: '',
    size: 1229,
  }),
];

const replay = (vmName, fields = {}) => ({
  vm: vmName,
  path: 'recordings/login-setup.kb',
  paused: false,
  remainingSeconds: 70,
  host: 'compute1',
  ...fields,
});
const REPLAYS = [
  replay('plc'),
  replay('historian', { paused: true, remainingSeconds: undefined }),
];

// a result of useExperimentRecordings
const listOf = (fields = {}) =>
  reactive({
    recordings: BOARD,
    playbacks: [],
    support: SUPPORTED,
    maxSizeMiB: 10240,
    readAt: Date.now(),
    loaded: true,
    error: '',
    shown: true,
    reload: vi.fn(),
    ...fields,
  });

const mountTab = (
  list = listOf(),
  { tab = ExperimentRecordingsTab, ...props } = {},
) =>
  mountComponent(tab, {
    props: { experiment: 'demo', running: true, list, ...props },
    attachTo: document.body,
  });

// a button or link by its aria-label, or else by its text
const control = (wrapper, name) =>
  wrapper
    .findAll('button, a')
    .find((el) => (el.attributes('aria-label') ?? textOf(el)) === name);

const click = async (wrapper, name) => {
  await control(wrapper, name).trigger('click');
  await flushPromises();
};

// Why a control is greyed out, or null when it is not. The tooltip and the
// description for a screen reader give the same reason.
function reasonOf(wrapper, name) {
  const button = control(wrapper, name);
  const id = button.attributes('aria-describedby');
  if (button.attributes('aria-disabled') !== 'true') {
    expect(id).toBeUndefined();
    return null;
  }
  // reached by the keyboard, unlike a disabled button
  expect(button.attributes('disabled')).toBeUndefined();
  const reason = textOf(document.getElementById(id));
  const tooltip = wrapper
    .findAllComponents({ name: 'BTooltip' })
    .find((t) => t.element.contains(button.element));
  expect(tooltip.props('active')).toBe(true);
  expect(textOf(tooltip.vm.$refs.content)).toBe(reason);
  return reason;
}

// the labels of the buttons and links in the Actions cell of each row
const rowControls = (wrapper) =>
  tableRows(wrapper).map((row) =>
    row.Actions.findAll('a, button').map((el) => el.attributes('aria-label')),
  );

const sent = () =>
  ['post', 'patch', 'delete'].flatMap((method) =>
    axios[method].mock.calls.map((args) => [method, ...args]),
  );

// answers a bulk action with a job that succeeded for each VM, and the list
// of the experiment's VMs with `vms`
function answerJobs(vms = []) {
  let job;
  axios.post.mockImplementation(async (_, body) => {
    job = {
      id: 'job1',
      status: 'succeeded',
      revision: 1,
      items: body.vms.map((name) => ({ name, status: 'succeeded' })),
    };
    return { data: job };
  });
  axios.get.mockImplementation(async (url) => ({
    data: url === 'experiments/demo/vms' ? { vms } : job,
  }));
}
const jobOf = (action, ...vms) => [
  'post',
  'experiments/demo/vms/actions',
  { action, vms },
];

beforeEach(() => {
  resetMocks();
  setActivePinia(createPinia());
});

afterEach(() => {
  forgetServer();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the recordings', () => {
  const cells = (wrapper) =>
    tableRows(wrapper).map((row) =>
      ['VM', 'Type', 'File', 'Status', 'Started', 'Duration', 'Size'].map(
        (label) =>
          // the age of a recording changes with the clock
          textOf(row[label]).replace(/ \(.* ago\)$/, ''),
      ),
    );

  // the buttons of each row, as the kind of each and its column
  const columns = (wrapper) =>
    tableRows(wrapper).map((row) =>
      row.Actions.findAll('.recording-actions > *').map((slot) => [
        slot.find('a, button').attributes('aria-label').split(' ')[0],
        Number(
          slot
            .classes()
            .join(' ')
            .match(/recording-action-(\d)/)[1],
        ),
      ]),
    );

  it('shows each with its state, time, size, and the actions for it', async () => {
    const wrapper = await mountTab();
    const time = '2026-09-29T15:30:12Z';
    const [web, keys, plc, hmi, db] = BOARD.map((row) => row.name);
    expect(cells(wrapper)).toEqual([
      ['web', 'Screen', web, 'Recording', time, '02:13', '148.0 MiB'],
      ['web', 'Keyboard', keys, 'Recording', time, '02:13', '6.1 KiB'],
      ['plc', 'Screen', plc, 'Paused', time, '01:15', '31.0 MiB'],
      ['hmi', 'Screen', hmi, 'Full', time, '1:02:05', '10.0 GiB'],
      ['db', 'Screen', db, 'Stopped', time, '04:28', '48.2 MiB'],
      [
        '—None',
        'Keyboard',
        'login-setup.kb',
        'Stopped',
        '—None',
        '—Unknown',
        '1.2 KiB',
      ],
    ]);
    expect(tableRows(wrapper)[3].Status.find('.tag').classes()).toContain(
      'is-warning',
    );
    expect(rowControls(wrapper)).toEqual([
      ['Pause web-20260929-153012.fb', 'Stop web-20260929-153012.fb'],
      ['Pause web-20260929-153012.kb', 'Stop web-20260929-153012.kb'],
      ['Resume plc-20260929-153012.fb', 'Stop plc-20260929-153012.fb'],
      [
        'Play hmi-20260929-153012.fb',
        'Download hmi-20260929-153012.fb',
        'Stop hmi-20260929-153012.fb',
      ],
      [
        'Play db-20260929-153012.fb',
        'Download db-20260929-153012.fb',
        'Delete db-20260929-153012.fb',
      ],
      [
        'Replay login-setup.kb',
        'Download login-setup.kb',
        'Delete login-setup.kb',
      ],
    ]);
  });

  it('counts up the time of a recording, and takes that of a file from the server', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
    const durations = (wrapper) => cells(wrapper).map((row) => row[5]);
    // without a start, whose age has a timer of its own
    const rows = (...indexes) =>
      indexes.map((index) => ({ ...BOARD[index], started: '' }));
    // minimega gives no time for a paused recording, and the server gives
    // none for the uploaded file
    const list = listOf({ recordings: rows(0, 2, 5) });
    const wrapper = await mountTab(list);
    expect(durations(wrapper)).toEqual(['02:13', '01:15', '—Unknown']);

    await vi.advanceTimersByTimeAsync(3000);
    expect(durations(wrapper)).toEqual(['02:16', '01:15', '—Unknown']);

    // the clock stops with the last recording that counts up
    list.recordings = rows(2, 4);
    await flushPromises();
    expect(vi.getTimerCount()).toBe(0);
    expect(durations(wrapper)).toEqual(['01:15', '04:28']);
  });

  it.each([
    [
      true,
      [
        [
          ['Pause', 1],
          ['Stop', 3],
        ],
        [
          ['Pause', 1],
          ['Stop', 3],
        ],
        [
          ['Resume', 1],
          ['Stop', 3],
        ],
        [
          ['Play', 1],
          ['Download', 2],
          ['Stop', 3],
        ],
        [
          ['Play', 1],
          ['Download', 2],
          ['Delete', 3],
        ],
        [
          ['Replay', 1],
          ['Download', 2],
          ['Delete', 3],
        ],
      ],
    ],
    [
      false,
      [
        [],
        [],
        [],
        [
          ['Play', 1],
          ['Download', 2],
        ],
        [
          ['Play', 1],
          ['Download', 2],
          ['Delete', 3],
        ],
        // no Replay: Download and Delete stay in their columns
        [
          ['Download', 2],
          ['Delete', 3],
        ],
      ],
    ],
  ])(
    'keeps each kind of button in its column (running: %s)',
    async (running, expected) => {
      expect(columns(await mountTab(listOf(), { running }))).toEqual(expected);
    },
  );

  it('controls no recording and no replay of a stopped experiment', async () => {
    const wrapper = await mountTab(
      listOf({
        playbacks: REPLAYS,
        support: { available: false, reason: OLD },
      }),
      { running: false },
    );
    expect(rowControls(wrapper)).toEqual([
      [],
      [],
      [],
      ['Play hmi-20260929-153012.fb', 'Download hmi-20260929-153012.fb'],
      [
        'Play db-20260929-153012.fb',
        'Download db-20260929-153012.fb',
        'Delete db-20260929-153012.fb',
      ],
      ['Download login-setup.kb', 'Delete login-setup.kb'],
    ]);
    for (const name of ['Record all VMs', 'Pause all', 'Stop all']) {
      expect(control(wrapper, name)).toBeUndefined();
    }
    expect(wrapper.find('.recording-replays').exists()).toBe(false);
    expect(wrapper.find('.recordings-unavailable').exists()).toBe(false);
  });

  it('shows no size, and offers no file, when the server gives none', async () => {
    const wrapper = await mountTab(
      listOf({
        recordings: [
          recording('web', 'screen', 'recording'),
          recording('plc', 'screen', 'full', { path: '' }),
          recording('db', 'screen', 'stopped', { path: '' }),
        ],
      }),
    );
    expect(textOf(tableRows(wrapper)[0].Size)).toBe('');
    expect(rowControls(wrapper).slice(1)).toEqual([
      ['Stop plc-20260929-153012.fb'],
      [],
    ]);
  });

  it('plays no file outside recordings/, which the player refuses', async () => {
    const wrapper = await mountTab(
      listOf({
        recordings: [
          recording('db', 'screen', 'stopped', { path: 'x.fb', name: 'x.fb' }),
        ],
      }),
    );
    expect(rowControls(wrapper)).toEqual([['Download x.fb', 'Delete x.fb']]);
  });

  it('opens the player in a new window that gets the session', async () => {
    const wrapper = await mountTab(listOf(), { experiment: 'a&b' });
    expect(
      control(wrapper, 'Play db-20260929-153012.fb').attributes(),
    ).toMatchObject({
      href: '/recording?exp=a%26b&path=recordings%2Fdb-20260929-153012.fb',
      target: '_blank',
      rel: 'opener',
    });
  });

  it.each([
    ['get', ['Delete db-20260929-153012.fb']],
    [
      'delete',
      ['Play db-20260929-153012.fb', 'Download db-20260929-153012.fb'],
    ],
  ])('leaves out what needs experiments/files %s', async (verb, want) => {
    rbac.allowed = denyOnly(['experiments/files', verb, 'demo']);
    expect(rowControls(await mountTab())[4]).toEqual(want);
  });

  it.each([
    [{ loaded: false }, 'Loading recordings…'],
    [{}, 'This experiment has no recordings'],
    [
      { error: 'compute4 did not answer', readAt: null },
      'The list of recordings is not available',
    ],
  ])('with no rows and %j says %s', async (fields, text) => {
    const wrapper = await mountTab(listOf({ recordings: [], ...fields }));
    expect(textOf(wrapper.find('tbody'))).toBe(text);
  });

  it('keeps the rows and says why the list could not be read', async () => {
    const wrapper = await mountTab(
      listOf({ error: 'compute4 did not answer' }),
    );
    const error = wrapper.find('[role="alert"]');
    expect(textOf(error)).toBe(
      'Could not read the recordings: compute4 did not answer',
    );
    expect(tableRows(wrapper)).toHaveLength(BOARD.length);
  });

  it('says that minimega cannot record', async () => {
    const wrapper = await mountTab(
      listOf({ support: { available: false, reason: OLD, pause: false } }),
    );
    expect(textOf(wrapper.find('.recordings-unavailable'))).toBe(
      'VNC recordings are not available. Requires minimega 3.4.0 or later; the head node runs 3.3.0.',
    );
  });

  // Buefy keys the rows by their index unless told otherwise.
  it('gives the focus to no other recording when a row comes first', async () => {
    const list = listOf({ recordings: [BOARD[4]] });
    const wrapper = await mountTab(list);
    control(wrapper, 'Delete db-20260929-153012.fb').element.focus();
    list.recordings = [recording('aux', 'screen', 'stopped'), BOARD[4]];
    await flushPromises();
    expect(rowControls(wrapper)).toHaveLength(2);
    expect(document.activeElement.getAttribute('aria-label')).not.toBe(
      'Delete aux-20260929-153012.fb',
    );
  });
});

describe('a control that cannot be used', () => {
  // clicks a control and checks that nothing came of it
  async function clickForNothing(wrapper, name) {
    await click(wrapper, name);
    expect(axios.get).not.toHaveBeenCalled();
    expect(sent()).toEqual([]);
    expect(dialogs()).toEqual([]);
    expect(document.querySelector('.modal')).toBe(null);
  }

  it.each([
    ['Upload', ['experiments/files', 'create', 'demo']],
    ['Record all VMs', ['vms', 'list']],
    ['Record all VMs', ['vms/recordings', 'create']],
    ['Pause all', ['vms/recordings', 'update']],
    ['Resume all', ['vms/recordings', 'update']],
    ['Stop all', ['vms/recordings', 'delete']],
    // the role may change recordings, but not those of a VM that has some
    ['Resume all', ['vms/recordings', 'update', 'demo/plc']],
    ['Pause web-20260929-153012.fb', ['vms/recordings', 'update', 'demo/web']],
    ['Resume plc-20260929-153012.fb', ['vms/recordings', 'update', 'demo/plc']],
    ['Stop web-20260929-153012.kb', ['vms/recordings', 'delete', 'demo/web']],
    ['Stop hmi-20260929-153012.fb', ['vms/recordings', 'delete', 'demo/hmi']],
    ['Pause the replay on plc', ['vms/playback', 'update', 'demo/plc']],
    [
      'Resume the replay on historian',
      ['vms/playback', 'update', 'demo/historian'],
    ],
    ['Stop the replay on plc', ['vms/playback', 'delete', 'demo/plc']],
    ['Replay login-setup.kb', ['vms/playback', 'create']],
    ['Replay login-setup.kb', ['experiments/files', 'get', 'demo']],
    ['Replay login-setup.kb', ['vms', 'list']],
  ])('%s names the permission %j', async (name, permission) => {
    const list = () => listOf({ playbacks: REPLAYS });
    expect(reasonOf(await mountTab(list()), name)).toBe(null);

    rbac.allowed = denyOnly(permission);
    const wrapper = await mountTab(list());
    expect(reasonOf(wrapper, name)).toBe(
      `Your role does not permit this action (${permission[0]} ${permission[1]})`,
    );
    await clickForNothing(wrapper, name);
  });

  it.each([
    [
      'Record all VMs',
      `Cannot record: ${OLD}`,
      { support: { available: false, reason: OLD, pause: false } },
    ],
    // nothing to pause comes before no support for it
    [
      'Pause all',
      'Cannot pause all: no recording is running',
      { recordings: BOARD.slice(3), support: WITHOUT_PAUSE },
    ],
    // each recording is paused
    [
      'Pause all',
      'Cannot pause all: no recording is running',
      { recordings: [BOARD[2]] },
    ],
    ['Pause all', `Cannot pause all: ${NO_PAUSE}`, { support: WITHOUT_PAUSE }],
    [
      'Resume all',
      'Cannot resume all: no recording is paused',
      { recordings: [BOARD[0], BOARD[3]] },
    ],
    [
      'Resume all',
      `Cannot resume all: ${NO_PAUSE}`,
      { support: WITHOUT_PAUSE },
    ],
    [
      'Stop all',
      'Cannot stop all: no VM is being recorded',
      { recordings: BOARD.slice(3) },
    ],
    [
      'Pause web-20260929-153012.fb',
      `Cannot pause: ${NO_PAUSE}`,
      { support: WITHOUT_PAUSE },
    ],
    [
      'Resume plc-20260929-153012.fb',
      `Cannot resume: ${NO_PAUSE}`,
      { support: WITHOUT_PAUSE },
    ],
    [
      'Replay login-setup.kb',
      `Cannot replay a recording: ${OLD}`,
      { support: { available: false, reason: OLD, pause: false } },
    ],
  ])('%s says "%s"', async (name, reason, fields) => {
    const wrapper = await mountTab(listOf(fields));
    expect(reasonOf(wrapper, name)).toBe(reason);
    await clickForNothing(wrapper, name);
  });

  it.each([
    ['vms/playback', 'create'],
    ['experiments/files', 'get'],
  ])('Replay names %s %s before the old minimega', async (...first) => {
    const files = ['experiments/files', 'get', 'demo'];
    rbac.allowed = denyOnly(first, files);
    const support = { available: false, reason: OLD, pause: false };
    const wrapper = await mountTab(listOf({ support }));
    expect(reasonOf(wrapper, 'Replay login-setup.kb')).toBe(
      `Your role does not permit this action (${first.join(' ')})`,
    );
  });

  it('is none while the support is not known', async () => {
    const wrapper = await mountTab(listOf({ support: null }));
    for (const name of [
      'Record all VMs',
      'Pause all',
      'Resume all',
      'Stop all',
      'Pause web-20260929-153012.fb',
      'Replay login-setup.kb',
    ]) {
      expect(reasonOf(wrapper, name)).toBe(null);
    }
  });
});

describe('a change of one recording or replay', () => {
  it.each([
    [
      'Pause web-20260929-153012.fb',
      [
        'patch',
        'experiments/demo/vms/web/recordings',
        { paused: true },
        { params: { type: 'screen' } },
      ],
      'Paused the screen recording of web.',
    ],
    [
      'Resume plc-20260929-153012.fb',
      [
        'patch',
        'experiments/demo/vms/plc/recordings',
        { paused: false },
        { params: { type: 'screen' } },
      ],
      'Resumed the screen recording of plc.',
    ],
    [
      'Stop web-20260929-153012.kb',
      [
        'delete',
        'experiments/demo/vms/web/recordings',
        { params: { type: 'keyboard' } },
      ],
      'Stopped the keyboard recording of web.',
    ],
    [
      'Stop hmi-20260929-153012.fb',
      [
        'delete',
        'experiments/demo/vms/hmi/recordings',
        { params: { type: 'screen' } },
      ],
      'Stopped the screen recording of hmi.',
    ],
    [
      'Pause the replay on plc',
      ['patch', 'experiments/demo/vms/plc/playback', { paused: true }],
      'Paused the replay on plc.',
    ],
    [
      'Resume the replay on historian',
      ['patch', 'experiments/demo/vms/historian/playback', { paused: false }],
      'Resumed the replay on historian.',
    ],
    [
      'Stop the replay on plc',
      ['delete', 'experiments/demo/vms/plc/playback'],
      'Stopped the replay on plc.',
    ],
  ])('%s sends one request, then reads the list', async (name, call, done) => {
    const [method] = call;
    let answer = Promise.withResolvers();
    axios[method].mockImplementation(() => answer.promise);
    const list = listOf({ playbacks: REPLAYS });
    const wrapper = await mountTab(list);
    const spins = () => control(wrapper, name).classes('is-loading');

    await click(wrapper, name);
    await click(wrapper, name);
    expect(sent()).toEqual([call]);
    expect(spins()).toBe(true);
    expect(list.reload).not.toHaveBeenCalled();

    answer.resolve({});
    await flushPromises();
    expect(toasts()).toEqual([{ text: done, type: 'is-success' }]);
    expect(list.reload).toHaveBeenCalledTimes(1);
    expect(spins()).toBe(false);

    // the recording or the replay ended meanwhile
    answer = Promise.withResolvers();
    await click(wrapper, name);
    const gone = httpError(404, { message: 'not found' });
    answer.reject(gone);
    await flushPromises();
    expect(notify.error.mock.calls).toEqual([[gone]]);
    expect(toasts()).toHaveLength(1);
    expect(list.reload).toHaveBeenCalledTimes(2);
    expect(spins()).toBe(false);
  });

  it('shows no toast once the page is left', async () => {
    const answer = Promise.withResolvers();
    axios.delete.mockReturnValue(answer.promise);
    const list = listOf();
    const wrapper = await mountTab(list);
    await click(wrapper, 'Stop web-20260929-153012.fb');
    wrapper.unmount();
    answer.resolve({});
    await flushPromises();
    expect(toasts()).toEqual([]);
    expect(list.reload).not.toHaveBeenCalled();
  });

  it('shows a VM name in its toast as text', async () => {
    axios.delete.mockResolvedValue({});
    const wrapper = await mountTab(
      listOf({ recordings: [recording('<i>a</i>', 'screen', 'full')] }),
    );
    await click(wrapper, 'Stop <i>a</i>-20260929-153012.fb');
    expect(toasts()[0].text).toBe('Stopped the screen recording of <i>a</i>.');
  });
});

describe('the file of a recording', () => {
  const NAME = 'db-20260929-153012.fb';
  const URL = `experiments/demo/files/${NAME}`;
  const params = { path: `recordings/${NAME}` };

  it('downloads through a request, spinning until it is saved', async () => {
    const answer = Promise.withResolvers();
    axios.get.mockReturnValue(answer.promise);
    const wrapper = await mountTab();
    await click(wrapper, `Download ${NAME}`);
    await click(wrapper, `Download ${NAME}`);
    expect(axios.get.mock.calls).toEqual([
      [URL, { params, responseType: 'blob' }],
    ]);
    expect(control(wrapper, `Download ${NAME}`).classes()).toContain(
      'is-loading',
    );
    answer.resolve({ data: 'the file' });
    await flushPromises();
    expect(saver.saveAs.mock.calls).toEqual([['the file', NAME]]);
    expect(control(wrapper, `Download ${NAME}`).classes()).not.toContain(
      'is-loading',
    );
  });

  it('says why a download failed', async () => {
    const refused = httpError(404, { message: 'no such file' });
    axios.get.mockRejectedValue(refused);
    await click(await mountTab(), `Download ${NAME}`);
    expect(notify.error.mock.calls).toEqual([[refused]]);
    expect(saver.saveAs).not.toHaveBeenCalled();
  });

  it('downloads through the browser when it is large', async () => {
    const saved = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(
      function () {
        saved.push([this.getAttribute('href'), this.download]);
      },
    );
    await click(await mountTab(), 'Download hmi-20260929-153012.fb');
    expect(axios.get).not.toHaveBeenCalled();
    expect(saved).toEqual([
      [
        '/api/v1/experiments/demo/files/hmi-20260929-153012.fb?path=recordings%2Fhmi-20260929-153012.fb&token=t',
        'hmi-20260929-153012.fb',
      ],
    ]);
  });

  it('is deleted once confirmed, then the list is read', async () => {
    axios.delete.mockResolvedValue({});
    const list = listOf();
    const wrapper = await mountTab(list);
    await click(wrapper, `Delete ${NAME}`);
    expect(textOf(dialogs()[0])).toContain(
      `Delete ${NAME} (recordings/${NAME}) from experiment demo? It is removed from every cluster node and cannot be recovered.`,
    );
    expect(axios.delete).not.toHaveBeenCalled();
    await confirmDialog();
    expect(axios.delete.mock.calls).toEqual([[URL, { params }]]);
    expect(toasts()).toEqual([{ text: `Deleted ${NAME}`, type: 'is-success' }]);
    expect(list.reload).toHaveBeenCalledTimes(1);
  });

  it('shows its name and path in the question as text', async () => {
    const name = '<i>x</i>.fb';
    const path = `recordings/${name}`;
    const wrapper = await mountTab(
      listOf({
        recordings: [recording('db', 'screen', 'stopped', { name, path })],
      }),
    );
    await click(wrapper, `Delete ${name}`);
    expect(textOf(dialogs()[0])).toContain(
      `Delete ${name} (${path}) from experiment demo?`,
    );
  });
});

// replayModal.test.js covers the dialog
describe('Replay', () => {
  it('opens its dialog with the recording of the row and no VM', async () => {
    const web = recording('web', 'keyboard', 'stopped');
    const recordings = [web, BOARD.at(-1)];
    axios.get.mockImplementation(async (url) => ({
      data: {
        'experiments/demo/recordings': { recordings, playbacks: [] },
        'experiments/demo/vms': { vms: [vm({ name: 'web' })] },
      }[url],
    }));
    await click(
      await mountTab(listOf({ recordings })),
      'Replay login-setup.kb',
    );
    await importsDone();
    const dialog = document.querySelector('.modal');
    expect(
      textOf(document.getElementById(dialog.getAttribute('aria-labelledby'))),
    ).toBe('Replay a keyboard recording');
    // not the newest one, which the dialog selects by itself
    expect(dialog.querySelector('select').value).toBe(
      'recordings/login-setup.kb',
    );
    expect(
      [...dialog.querySelectorAll('[type="checkbox"]')].map((b) => b.checked),
    ).toEqual([false]);
  });
});

// recordingUpload.test.js covers the dialog
describe('Upload', () => {
  it.each([true, false])(
    'opens its dialog when running is %s',
    async (running) => {
      answerJobs();
      const wrapper = await mountTab(listOf(), { running });
      const [first] = wrapper.findAll('.recordings-bar button');
      expect(textOf(first)).toBe('Upload');
      expect(wrapper.find('.modal').exists()).toBe(false);
      await click(wrapper, 'Upload');
      await importsDone();
      expect(wrapper.find('.modal').attributes('aria-label')).toBe(
        'Upload a Recording',
      );
      expect(sent()).toEqual([]);
    },
  );
});

describe.each([
  ['Upload', '@/recordings/UploadModal.vue'],
  ['Replay login-setup.kb', '@/recordings/ReplayModal.vue'],
])('the code of the dialog of %s', (name, path) => {
  const modals = () => document.querySelectorAll('.modal');
  const spins = (wrapper, button) =>
    control(wrapper, button).classes('is-loading');

  // the tab before any dialog of it was opened
  async function freshTab(list) {
    vi.resetModules();
    const { default: tab } =
      await import('@/components/experiment/ExperimentRecordingsTab.vue');
    return mountTab(list, { tab });
  }

  beforeEach(() => axios.get.mockResolvedValue({ data: {} }));
  afterEach(() => vi.doUnmock(path));

  it('loads again on the next click when it did not load', async () => {
    failModule(path);
    const wrapper = await freshTab();
    await click(wrapper, name);
    await importsDone();
    expect(notify.error).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        message:
          'Could not load the dialog. Try again, or reload the page if phēnix was updated on the server.',
      }),
    );
    // the one notice, not also that of the app for a file that is gone
    expect(notices.open).not.toHaveBeenCalled();
    expect(modals()).toHaveLength(0);
    expect(spins(wrapper, name)).toBe(false);

    vi.doUnmock(path);
    await click(wrapper, name);
    await importsDone();
    expect(modals()).toHaveLength(1);
    expect(notify.error).toHaveBeenCalledOnce();
  });

  it('loads while the button spins, and opens one dialog that takes the focus', async () => {
    const release = holdModule(path);
    const wrapper = await freshTab();
    const button = control(wrapper, name);
    button.element.focus();
    await click(wrapper, name);
    expect(spins(wrapper, name)).toBe(true);
    // a second click, and one for the other dialog
    await click(wrapper, name);
    await click(wrapper, 'Upload');
    await click(wrapper, 'Replay login-setup.kb');
    expect(modals()).toHaveLength(0);

    release();
    await importsDone();
    expect(modals()).toHaveLength(1);
    // the stub of the transition around a modal takes the focus for it
    const dialog = modals()[0].closest('transition-stub') ?? modals()[0];
    expect(dialog.contains(document.activeElement)).toBe(true);
    expect(spins(wrapper, name)).toBe(false);

    document.dispatchEvent(new KeyboardEvent('keyup', { key: 'Escape' }));
    await vi.waitFor(() => expect(document.activeElement).toBe(button.element));
  });

  it.each([
    ['page', (wrapper) => wrapper.unmount()],
    ['tab', (_, list) => (list.shown = false)],
  ])('opens no dialog when the user left the %s', async (_, leave) => {
    const release = holdModule(path);
    const list = listOf();
    const wrapper = await freshTab(list);
    await click(wrapper, name);
    leave(wrapper, list);
    release();
    await importsDone();
    expect(modals()).toHaveLength(0);
    expect(notify.error).not.toHaveBeenCalled();
  });
});

describe('the replays', () => {
  const files = (wrapper) =>
    wrapper
      .findAll('.recording-replay-file')
      .map((file) => [
        textOf(file.find('.is-family-monospace')),
        ...file
          .findAll('.recording-replay')
          .map((chip) =>
            [chip.find('b'), chip.find('.recording-replay-time')]
              .map(textOf)
              .join(' '),
          ),
      ]);

  it('show each file one time, with its VMs and the time that is left', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
    const list = listOf({
      recordings: [],
      playbacks: [
        replay('plc'),
        replay('mail', { path: 'recordings/mail.kb', remainingSeconds: 3700 }),
        ...REPLAYS.slice(1),
        // the server gives no time
        replay('db', { remainingSeconds: undefined }),
      ],
    });
    const wrapper = await mountTab(list);
    expect(files(wrapper)).toEqual([
      ['login-setup.kb', 'plc 01:10 left', 'historian paused', 'db '],
      ['mail.kb', 'mail 1:01:40 left'],
    ]);

    await vi.advanceTimersByTimeAsync(3000);
    expect(files(wrapper)).toEqual([
      ['login-setup.kb', 'plc 01:07 left', 'historian paused', 'db '],
      ['mail.kb', 'mail 1:01:37 left'],
    ]);

    // the clock stops with the last replay that counts down
    list.playbacks = [REPLAYS[1]];
    await flushPromises();
    expect(vi.getTimerCount()).toBe(0);
    list.playbacks = [];
    await flushPromises();
    expect(wrapper.find('.recording-replays').exists()).toBe(false);
  });
});

describe('Record all VMs', () => {
  const VMS = [
    // being recorded
    vm({ name: 'web' }),
    vm({ name: 'plc' }),
    // a full or a stopped recording does not count
    vm({ name: 'hmi' }),
    vm({ name: 'db' }),
    vm({ name: 'off', running: false }),
    vm({ name: 'copying', busy: true }),
    vm({ name: 'sensor', external: true }),
    vm({ name: 'secret' }),
    vm({ name: 'mail' }),
  ];

  beforeEach(() => answerJobs(VMS));

  it('asks, then records the running VMs that the role may record', async () => {
    rbac.allowed = denyOnly(['vms/recordings', 'create', 'demo/secret']);
    const list = listOf();
    const wrapper = await mountTab(list);
    await click(wrapper, 'Record all VMs');
    expect(axios.get.mock.calls[0][0]).toBe('experiments/demo/vms');
    const dialog = dialogs()[0];
    expect(textOf(dialog.querySelector('.modal-card-title'))).toBe(
      'Record 3 VMs',
    );
    expect(textOf(dialog.querySelector('footer .is-info'))).toBe('Record');
    expect(sent()).toEqual([]);

    await confirmDialog();
    expect(sent()).toEqual([jobOf('record', 'hmi', 'db', 'mail')]);
    expect(toasts()).toEqual([
      { text: 'Started recording 3 VMs', type: 'is-success' },
    ]);
    expect(list.reload).toHaveBeenCalledTimes(1);
  });

  it.each([
    [{}, ' A screen recording stops at 10 GiB.'],
    [{ maxSizeMiB: 0 }, ' A screen recording has no size limit.'],
    [{ support: WITHOUT_PAUSE }, ' A screen recording has no size limit.'],
    [{ maxSizeMiB: null }, ''],
    [{ support: null }, ''],
  ])('with %j says so of the size limit: "%s"', async (fields, limit) => {
    answerJobs([vm({ name: 'db' }), vm({ name: 'mail' })]);
    await click(await mountTab(listOf(fields)), 'Record all VMs');
    expect(textOf(dialogs()[0].querySelector('.modal-card-body'))).toBe(
      `This records the screen and the keyboard of 2 VMs until you stop the recordings.${limit}`,
    );
  });

  it('names a single VM, as text', async () => {
    answerJobs([vm({ name: '<i>db</i>' })]);
    await click(await mountTab(), 'Record all VMs');
    const text = textOf(dialogs()[0]);
    expect(text).toContain('Record the <i>db</i> VM');
    expect(text).toContain('the keyboard of the <i>db</i> VM until you stop');
  });

  it('sends nothing when canceled, and can be asked again', async () => {
    const wrapper = await mountTab();
    for (let i = 0; i < 2; i++) {
      await click(wrapper, 'Record all VMs');
      dialogs().at(-1).querySelector('footer .button').click();
      await flushPromises();
    }
    expect(axios.get).toHaveBeenCalledTimes(2);
    expect(sent()).toEqual([]);
  });

  it('says that there is no VM to record', async () => {
    answerJobs(VMS.slice(0, 2));
    await click(await mountTab(), 'Record all VMs');
    const dialog = dialogs()[0];
    expect(textOf(dialog.querySelector('.modal-card-title'))).toBe('No Action');
    expect(textOf(dialog.querySelector('.modal-card-body'))).toBe(
      'There is no VM to record. phēnix records the running VMs that your role may record and that it does not record yet.',
    );
    await confirmDialog();
    expect(sent()).toEqual([]);
  });

  it('spins while it reads the VMs, and holds the other three', async () => {
    const answer = Promise.withResolvers();
    axios.get.mockReturnValue(answer.promise);
    const wrapper = await mountTab();
    await click(wrapper, 'Record all VMs');
    for (const name of ['Record all VMs', 'Pause all', 'Stop all']) {
      expect(control(wrapper, name).classes('is-loading')).toBe(
        name === 'Record all VMs',
      );
      await click(wrapper, name);
    }
    expect(axios.get).toHaveBeenCalledTimes(1);
    expect(sent()).toEqual([]);
    expect(dialogs()).toEqual([]);

    const refused = httpError(500, { message: 'no answer' });
    answer.reject(refused);
    await flushPromises();
    expect(notify.error.mock.calls).toEqual([[refused]]);
    expect(control(wrapper, 'Record all VMs').classes()).not.toContain(
      'is-loading',
    );
  });

  it('asks nothing once the page is left', async () => {
    const answer = Promise.withResolvers();
    axios.get.mockReturnValue(answer.promise);
    const wrapper = await mountTab();
    await click(wrapper, 'Record all VMs');
    wrapper.unmount();
    answer.resolve({ data: { vms: VMS } });
    await flushPromises();
    expect(dialogs()).toEqual([]);
  });
});

describe('Pause all, Resume all, and Stop all', () => {
  // VMs with both types, with one paused, with a full one, and one that the
  // role may not change
  const MIXED = [
    recording('web', 'screen', 'recording'),
    recording('web', 'keyboard', 'recording'),
    recording('plc', 'screen', 'paused'),
    recording('plc', 'keyboard', 'recording'),
    recording('hmi', 'screen', 'full'),
    recording('secret', 'screen', 'recording'),
    recording('secret', 'keyboard', 'paused'),
    recording('db', 'screen', 'stopped'),
  ];

  beforeEach(() => {
    answerJobs();
    rbac.allowed = denyOnly(
      ['vms/recordings', 'update', 'demo/secret'],
      ['vms/recordings', 'delete', 'demo/secret'],
    );
  });

  it.each([
    ['Pause all', jobOf('pauseRecording', 'web', 'plc')],
    ['Resume all', jobOf('resumeRecording', 'plc')],
  ])('%s sends the VMs at once', async (name, job) => {
    const list = listOf({ recordings: MIXED });
    await click(await mountTab(list), name);
    expect(dialogs()).toEqual([]);
    expect(sent()).toEqual([job]);
    expect(notify.error).not.toHaveBeenCalled();
    expect(list.reload).toHaveBeenCalledTimes(1);
  });

  it.each([
    [
      'several VMs',
      MIXED,
      'Stop 4 recordings',
      'This stops 4 recordings of 2 VMs.',
      ['web', 'plc'],
    ],
    [
      'one recording',
      [BOARD[2], BOARD[3]],
      'Stop 1 recording',
      'This stops 1 recording of the plc VM.',
      ['plc'],
    ],
    [
      'a VM name with markup',
      [recording('<i>a</i>', 'screen', 'recording')],
      'Stop 1 recording',
      'This stops 1 recording of the <i>a</i> VM.',
      ['<i>a</i>'],
    ],
  ])('Stop all asks, for %s', async (_, recordings, title, message, vms) => {
    const list = listOf({ recordings });
    const wrapper = await mountTab(list);
    await click(wrapper, 'Stop all');
    const dialog = dialogs()[0];
    expect(textOf(dialog.querySelector('.modal-card-title'))).toBe(title);
    expect(textOf(dialog.querySelector('.modal-card-body'))).toBe(
      `${message} The files stay. A stopped recording cannot continue in the same file.`,
    );
    expect(textOf(dialog.querySelector('footer .is-danger'))).toBe('Stop');
    expect(sent()).toEqual([]);

    await confirmDialog();
    expect(sent()).toEqual([jobOf('stopRecording', ...vms)]);
    expect(list.reload).toHaveBeenCalledTimes(1);
  });

  it('Stop all sends nothing when canceled', async () => {
    const list = listOf({ recordings: MIXED });
    const wrapper = await mountTab(list);
    await click(wrapper, 'Stop all');
    dialogs()[0]?.querySelector('footer .button').click();
    await flushPromises();
    expect(sent()).toEqual([]);
    expect(list.reload).not.toHaveBeenCalled();
    expect(control(wrapper, 'Stop all').classes()).not.toContain('is-loading');
  });
});

describe.each([
  ['running', RunningExperiment, 1],
  ['stopped', StoppedExperiment, 0],
])('the page of a %s experiment', (state, view, readsAtOnce) => {
  const LIST_URL = 'experiments/demo/recordings';
  const reads = (url) =>
    axios.get.mock.calls.filter(([called]) => called === url).length;

  async function open(
    tab,
    recordings = state === 'running' ? BOARD : BOARD.slice(4),
  ) {
    axios.get.mockImplementation((url) =>
      url === LIST_URL
        ? Promise.resolve({
            data: {
              recordings,
              playbacks: [],
              support: SUPPORTED,
              maxSizeMiB: 10240,
            },
          })
        : never(),
    );
    return mountPage(view, {
      route: tab ? `/experiment/demo?tab=${tab}` : '/experiment/demo',
      data: { experiment: { name: 'demo', vms: [] } },
      attachTo: document.body,
    });
  }

  const tabNames = (page) =>
    page
      .findAll('.tabs li')
      .filter((li) => li.element.style.display !== 'none')
      .map(textOf);
  const entry = (page) =>
    page.findAll('.tabs li').find((li) => textOf(li).startsWith('Recordings'));
  const wait = async (ms) => {
    await vi.advanceTimersByTimeAsync(ms);
    await flushPromises();
  };

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
  });

  it('counts what is recorded in the tab entry', async () => {
    const page = await open();
    expect(tabNames(page).at(-1)).toBe(
      state === 'running' ? 'Recordings3, 3 recording or paused' : 'Recordings',
    );
    expect(reads(LIST_URL)).toBe(readsAtOnce);
  });

  it('has no count in the tab entry while nothing is recorded', async () => {
    const page = await open(undefined, BOARD.slice(4));
    expect(tabNames(page).at(-1)).toBe('Recordings');
  });

  it('has no tab without experiments/files list', async () => {
    rbac.allowed = denyOnly(['experiments/files', 'list']);
    const page = await open('recordings');
    expect(tabNames(page).join()).not.toContain('Recordings');
    expect(textOf(page.find('.tabs li.is-active'))).toBe('VMs');
    expect(reads(LIST_URL)).toBe(0);
  });

  it('opens the tab from a link, and reads it every 5 s until left', async () => {
    const page = await open('recordings');
    expect(textOf(page.find('.tabs li.is-active'))).toContain('Recordings');
    const tab = page.findComponent(ExperimentRecordingsTab);
    expect(tab.props('running')).toBe(state === 'running');
    expect(tableRows(tab)).toHaveLength(state === 'running' ? 6 : 2);
    // the tab has no search
    expect(page.find('.autocomplete').exists()).toBe(false);
    expect(reads(LIST_URL)).toBe(1);

    await wait(5000);
    expect(reads(LIST_URL)).toBe(2);
    await wait(5000);
    expect(reads(LIST_URL)).toBe(3);
    page.unmount();
    await wait(20_000);
    expect(reads(LIST_URL)).toBe(3);
  });

  it('stops the reads of each 5 s when another tab opens', async () => {
    const page = await open('recordings');
    await page
      .findAll('.tabs li')
      .find((li) => textOf(li) === 'VMs')
      .find('a')
      .trigger('click');
    await flushPromises();
    await wait(5000);
    expect(textOf(page.find('.tabs li.is-active'))).toBe('VMs');
    expect(reads(LIST_URL)).toBe(1);
  });

  it('reads the recordings, and not the files, when the tab opens', async () => {
    const page = await open();
    await entry(page).find('a').trigger('click');
    await flushPromises();
    expect(reads(LIST_URL)).toBe(readsAtOnce + 1);
    expect(page.router.currentRoute.value.query).toEqual({ tab: 'recordings' });
    expect(page.find('.autocomplete').exists()).toBe(false);

    // a link with a search, which the tab does not have
    await page.router.replace({ query: { tab: 'recordings', q: 'web' } });
    await flushPromises();
    await wait(250);
    expect(reads('experiments/demo/files')).toBe(0);
  });
});

it('loads none of the code of the two dialogs with an experiment page', async () => {
  const paths = [
    '@/recordings/UploadModal.vue',
    '@/recordings/ReplayModal.vue',
    '@/recordings/useRecordingUploads.js',
    '@/recordings/uploadNames.js',
    '@/recordings/keyboardSummary.js',
  ];
  const loaded = [];
  for (const path of paths) {
    vi.doMock(path, (original) => {
      loaded.push(path);
      return original();
    });
  }
  vi.resetModules();
  await import('@/views/experiment/RunningExperiment.vue');
  await import('@/views/experiment/StoppedExperiment.vue');
  expect(loaded).toEqual([]);
  paths.forEach((path) => vi.doUnmock(path));
});
