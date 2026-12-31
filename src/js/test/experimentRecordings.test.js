// The recordings of an experiment: the bulk job that changes them, and the
// list that a page keeps current from the events of the server and a timer.
import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h } from 'vue';

const {
  axios,
  lastNotice,
  modules,
  notices,
  noticeText,
  notify,
  rbac,
  resetMocks,
  ws,
} = await vi.hoisted(() => import('./helpers/mocks.js'));
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/websocket', modules.websocket);
vi.mock('@/utils/errorNotif.js', modules.errorNotif);
vi.mock('@/utils/notify.js', modules.notify);

import { runRecordingJob } from '@/recordings/recordingJobs.js';
import { useExperimentRecordings } from '@/recordings/useExperimentRecordings.js';
import { deferredGets } from './helpers/async.js';
import { httpError, wsMsg } from './helpers/fixtures.js';
import { mountComponent } from './helpers/mount.js';
import { denyOnly } from './helpers/permissions.js';

const LIST = 'experiments/demo/recordings';
const SUPPORT = { available: true, pause: true, version: '3.6.0' };

const row = (vm, type, state, fields = {}) => ({
  path: `recordings/${vm}-20260929-153012.${type === 'screen' ? 'fb' : 'kb'}`,
  name: `${vm}-20260929-153012.${type === 'screen' ? 'fb' : 'kb'}`,
  vm,
  type,
  state,
  started: '2026-09-29T15:30:12Z',
  host: 'compute-01',
  ...fields,
});
const replayOn = (vm) => ({
  vm,
  path: 'recordings/login.kb',
  paused: false,
  remainingSeconds: 60,
  host: 'compute-01',
});
const list = (recordings = [], playbacks = []) => ({
  recordings,
  playbacks,
  support: SUPPORT,
  maxSizeMiB: 10240,
});

const answerWith = (data) => axios.get.mockResolvedValue({ data });
const send = (...args) =>
  ws.handlers.forEach((handle) => handle(wsMsg(...args)));

// lets the time pass, with the requests and the timers that it sets off
async function pass(ms) {
  await vi.advanceTimersByTimeAsync(ms);
  await flushPromises();
}

beforeEach(() => {
  resetMocks();
  setActivePinia(createPinia());
  vi.useFakeTimers({
    toFake: [
      'setTimeout',
      'clearTimeout',
      'setInterval',
      'clearInterval',
      'Date',
    ],
  });
});

afterEach(() => vi.useRealTimers());

describe('runRecordingJob', () => {
  const buefy = { toast: { open: vi.fn() } };
  const onStart = vi.fn();
  const onDone = vi.fn();

  // the server ends the job at once, with these items
  function finishWith(...items) {
    const job = { id: 'job1', status: 'succeeded', revision: 1, items };
    axios.post.mockResolvedValue({ data: job });
    answerWith(job);
  }
  const run = (options) =>
    runRecordingJob(buefy, {
      experiment: 'demo',
      vms: ['web', 'db'],
      onStart,
      onDone,
      ...options,
    });

  beforeEach(() => {
    buefy.toast.open.mockReset();
    onStart.mockReset();
    onDone.mockReset();
  });

  it.each([
    [
      'record',
      { types: ['screen'] },
      { types: ['screen'] },
      'Started recording 2 VMs',
    ],
    ['pauseRecording', undefined, {}, 'Paused the recordings of 2 VMs'],
    ['resumeRecording', undefined, {}, 'Resumed the recordings of 2 VMs'],
    ['stopRecording', undefined, {}, 'Stopped the recordings of 2 VMs'],
    [
      'replay',
      { path: 'recordings/login.kb' },
      { path: 'recordings/login.kb' },
      'Started the replay on 2 VMs',
    ],
  ])(
    'sends %s for the VMs and tells how it went',
    async (action, params, sent, message) => {
      finishWith(
        { name: 'web', status: 'succeeded' },
        { name: 'db', status: 'succeeded' },
      );
      expect(await run({ action, params })).toBe(true);
      expect(axios.post.mock.calls).toEqual([
        [
          'experiments/demo/vms/actions',
          { action, vms: ['web', 'db'], ...sent },
        ],
      ]);
      expect(buefy.toast.open.mock.calls).toEqual([
        [{ message, type: 'is-success' }],
      ]);
      expect(onDone.mock.calls).toEqual([[['web', 'db']]]);
    },
  );

  it('offers to send the VMs that failed again, with the same options', async () => {
    finishWith(
      { name: 'web', status: 'succeeded' },
      {
        name: 'db',
        status: 'failed',
        error: 'minimega did not answer',
        retryable: true,
      },
    );
    const params = { types: ['keyboard'] };
    expect(await run({ action: 'record', params })).toBe(true);
    expect(buefy.toast.open).not.toHaveBeenCalled();
    expect(noticeText()).toContain('Started recording 1 of 2 VMs: 1 failed');
    expect(noticeText()).toContain('db: minimega did not answer');

    finishWith({ name: 'db', status: 'succeeded' });
    const retry = mount(() => lastNotice().message).find('button');
    expect(retry.text()).toBe('Retry failed (1)');
    expect(onStart.mock.calls).toEqual([[['web', 'db']]]);
    await retry.trigger('click');
    // before the answer, so that a page can show the retry at work
    expect(onStart.mock.lastCall).toEqual([['db']]);
    expect(onDone).toHaveBeenCalledOnce();
    await flushPromises();
    expect(onStart).toHaveBeenCalledTimes(2);
    expect(axios.post.mock.lastCall).toEqual([
      'experiments/demo/vms/actions',
      { action: 'record', vms: ['db'], types: ['keyboard'] },
    ]);
    expect(onDone.mock.calls).toEqual([[['web', 'db']], [['db']]]);
  });

  it('shows the error of a refused request and resolves to false', async () => {
    const refused = httpError(400, { message: 'unknown field "type"' });
    axios.post.mockRejectedValue(refused);
    expect(await run({ action: 'record' })).toBe(false);
    expect(notify.error.mock.calls).toEqual([[refused]]);
    expect(buefy.toast.open).not.toHaveBeenCalled();
    expect(notices.open).not.toHaveBeenCalled();
    expect(onDone.mock.calls).toEqual([[['web', 'db']]]);
  });

  it('runs without onStart and onDone', async () => {
    finishWith({ name: 'web', status: 'succeeded' });
    expect(
      await run({ action: 'record', onStart: undefined, onDone: undefined }),
    ).toBe(true);
  });
});

describe('useExperimentRecordings', () => {
  let wrapper;

  // the list as a page of the demo experiment uses it
  async function open(options) {
    let recordingList;
    const Host = defineComponent({
      setup() {
        recordingList = useExperimentRecordings('demo', options);
        return () => h('div');
      },
    });
    wrapper = await mountComponent(Host);
    await flushPromises();
    return recordingList;
  }
  // the requests since the last call
  const requests = () => axios.get.mock.calls.splice(0).map(([url]) => url);

  afterEach(() => wrapper?.unmount());

  describe('reading the list', () => {
    it('reads it at setup and gives the answer, the time, and the active rows', async () => {
      const recordings = [
        row('db', 'screen', 'paused'),
        row('web', 'keyboard', 'recording', { elapsedSeconds: 5 }),
        row('web', 'screen', 'full'),
        row('web', 'screen', 'stopped'),
      ];
      const playbacks = [replayOn('plc')];
      const gets = deferredGets(axios.get);
      const recordingList = await open();
      expect(gets.map((get) => get.url)).toEqual([LIST]);
      expect(recordingList).toMatchObject({
        recordings: [],
        playbacks: [],
        support: null,
        maxSizeMiB: null,
        readAt: null,
        loaded: false,
        loading: true,
        activeCount: 0,
      });

      vi.setSystemTime(1000);
      gets[0].resolve({ data: list(recordings, playbacks) });
      await flushPromises();
      expect(recordingList).toMatchObject({
        recordings,
        playbacks,
        support: SUPPORT,
        maxSizeMiB: 10240,
        readAt: 1000,
        loaded: true,
        loading: false,
        error: '',
        activeCount: 2,
      });
    });

    it('asks for nothing without experiments/files list', async () => {
      rbac.allowed = denyOnly(['experiments/files', 'list', 'demo']);
      const recordingList = await open();
      recordingList.setShown(true);
      await recordingList.reload();
      send('experiment/vm/recording', 'demo/web', 'start');
      await pass(60_000);
      expect(requests()).toEqual([]);
    });

    it.each([
      [0, 0],
      [undefined, null],
    ])('gives the limit %s of the server as %s', async (maxSizeMiB, want) => {
      answerWith({ ...list(), maxSizeMiB });
      expect((await open()).maxSizeMiB).toBe(want);
    });

    it('keeps the rows after an error, until the next good answer', async () => {
      const recordings = [row('web', 'screen', 'recording')];
      answerWith(list(recordings));
      const recordingList = await open();
      const { readAt } = recordingList;

      await pass(1000);
      axios.get.mockRejectedValue(
        httpError(502, {
          message: 'could not list recordings: compute-04 did not answer',
        }),
      );
      await recordingList.reload();
      expect(recordingList).toMatchObject({
        recordings,
        support: SUPPORT,
        maxSizeMiB: 10240,
        readAt,
        loading: false,
        error: 'could not list recordings: compute-04 did not answer',
      });

      answerWith(list());
      await recordingList.reload();
      expect(recordingList).toMatchObject({ recordings: [], error: '' });
    });

    it('is loaded after an error as the first answer', async () => {
      axios.get.mockRejectedValue(httpError(502, { message: 'no answer' }));
      expect(await open()).toMatchObject({
        loaded: true,
        support: null,
        error: 'no answer',
      });
    });

    it('sends one request at a time, and one more for the callers during it', async () => {
      const gets = deferredGets(axios.get);
      const recordingList = await open();
      let resolved = 0;
      recordingList.reload().then(() => resolved++);
      recordingList.reload().then(() => resolved++);
      expect(gets).toHaveLength(1);

      gets[0].resolve({ data: list([row('web', 'screen', 'recording')]) });
      await flushPromises();
      // the first answer shows, and the callers still wait
      expect(recordingList.activeCount).toBe(1);
      expect(recordingList.loading).toBe(true);
      expect(gets).toHaveLength(2);
      expect(resolved).toBe(0);

      gets[1].resolve({ data: list() });
      await flushPromises();
      expect(recordingList.activeCount).toBe(0);
      expect(recordingList.loading).toBe(false);
      expect(gets).toHaveLength(2);
      expect(resolved).toBe(2);
    });

    it('waits for the tab with lazy, whatever happens before', async () => {
      answerWith(list());
      const recordingList = await open({ lazy: true });
      send('experiment/vm/recording', 'demo/web', 'start');
      ws.reconnect.forEach((f) => f());
      await pass(60_000);
      expect(requests()).toEqual([]);

      recordingList.setShown(true);
      await flushPromises();
      expect(requests()).toEqual([LIST]);

      send('experiment/vm/recording', 'demo/web', 'start');
      await pass(1000);
      expect(requests()).toEqual([LIST]);
    });

    it('reads it when the tab opens, but not twice when a request runs already', async () => {
      const gets = deferredGets(axios.get);
      const recordingList = await open();
      recordingList.setShown(true);
      gets[0].resolve({ data: list() });
      await flushPromises();
      expect(gets).toHaveLength(1);

      recordingList.setShown(false);
      expect(recordingList.shown).toBe(false);
      recordingList.setShown(true);
      expect(recordingList.shown).toBe(true);
      expect(gets).toHaveLength(2);
    });
  });

  describe('the timer', () => {
    const active = [row('web', 'screen', 'recording')];

    it.each([
      ['5 s while the tab shows', list(), true, 5000],
      ['30 s while a recording runs', list(active), false, 30_000],
      [
        '30 s while a recording is paused',
        list([row('web', 'screen', 'paused')]),
        false,
        30_000,
      ],
      ['30 s while a replay runs', list([], [replayOn('web')]), false, 30_000],
    ])('reads each %s', async (_, data, shown, ms) => {
      answerWith(data);
      const recordingList = await open();
      if (shown) recordingList.setShown(true);
      await flushPromises();
      requests();

      await pass(ms - 1);
      expect(requests()).toEqual([]);
      await pass(1);
      expect(requests()).toEqual([LIST]);
      await pass(ms);
      expect(requests()).toEqual([LIST]);
    });

    it('stops while the tab is hidden and nothing records', async () => {
      answerWith(list([row('web', 'screen', 'full')]));
      const recordingList = await open();
      recordingList.setShown(true);
      await pass(5000);
      recordingList.setShown(false);
      await flushPromises();
      requests();
      await pass(120_000);
      expect(requests()).toEqual([]);
    });

    const oldMinimega = {
      available: false,
      reason: 'requires minimega 3.4.0 or later; the head node runs 3.3.0',
      version: '3.3.0',
    };
    it.each([
      ['a read that failed', null, SUPPORT],
      [
        'an answer from before minimega gave its version',
        {
          available: false,
          reason: 'requires minimega 3.4.0 or later; minimega did not answer',
        },
        oldMinimega,
      ],
    ])(
      'reads each 30 s after %s, until it knows more',
      async (_, support, known) => {
        if (support) answerWith({ ...list(), support });
        else axios.get.mockRejectedValue(httpError(502, { message: 'no' }));
        await open();
        requests();
        await pass(29_999);
        expect(requests()).toEqual([]);
        await pass(1);
        expect(requests()).toEqual([LIST]);

        answerWith({ ...list(), support: known });
        await pass(30_000);
        expect(requests()).toEqual([LIST]);
        await pass(120_000);
        expect(requests()).toEqual([]);
      },
    );

    it('does not run for a version that the server cannot read', async () => {
      const reason =
        'requires minimega 3.4.0 or later; cannot read the minimega version "minimega devel"';
      answerWith({ ...list(), support: { available: false, reason } });
      await open();
      requests();
      await pass(120_000);
      expect(requests()).toEqual([]);
    });

    it('takes no turn in a hidden browser tab or while a request runs', async () => {
      answerWith(list());
      const recordingList = await open();
      recordingList.setShown(true);
      await flushPromises();
      requests();

      const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
      await pass(20_000);
      expect(requests()).toEqual([]);
      hidden.mockRestore();

      const gets = deferredGets(axios.get);
      await pass(20_000);
      gets[0].resolve({ data: list() });
      await flushPromises();
      expect(gets).toHaveLength(1);
    });
  });

  describe('the events', () => {
    const recording = [row('web', 'screen', 'recording')];

    it.each([
      ['a recording', 'experiment/vm/recording', 'demo/web', [], true],
      ['a replay', 'experiment/vm/playback', 'demo/web', [], true],
      [
        'another experiment with the same prefix',
        'experiment/vm/recording',
        'demo2/web',
        recording,
        false,
      ],
      [
        'a VM while something records',
        'experiment/vm',
        'demo/db',
        recording,
        true,
      ],
      ['a VM while nothing records', 'experiment/vm', 'demo/db', [], false],
      [
        'a screenshot while something records',
        'experiment/vm/screenshot',
        'demo/web',
        recording,
        false,
      ],
    ])('for %s', async (_, type, name, rows, reads) => {
      answerWith(list(rows));
      await open();
      requests();
      send(type, name, 'stop');
      await pass(2000);
      expect(requests()).toEqual(reads ? [LIST] : []);
    });

    it('of a VM during a read, which can answer with the state before', async () => {
      const gets = deferredGets(axios.get);
      const recordingList = await open();
      gets[0].resolve({ data: list() });
      await flushPromises();
      send('experiment/vm/recording', 'demo/web', 'start');
      await pass(250);
      expect(gets).toHaveLength(2);

      send('experiment/vm', 'demo/web', 'shutdown');
      await pass(2000);
      gets[1].resolve({ data: list(recording) });
      await flushPromises();
      expect(gets).toHaveLength(3);
      gets[2].resolve({ data: list() });
      await flushPromises();
      expect(recordingList.activeCount).toBe(0);
    });

    it('share a request when a bulk job sends one for each VM', async () => {
      answerWith(list());
      await open();
      requests();

      // 3 s of events: one read after the longest wait, one after the last
      for (let i = 0; i < 20; i++) {
        send('experiment/vm/recording', `demo/vm-${i}`, 'start');
        await pass(150);
      }
      expect(requests()).toEqual([LIST]);
      await pass(5000);
      expect(requests()).toEqual([LIST]);
    });

    it('that a reconnect missed come from the list', async () => {
      answerWith(list());
      await open();
      requests();
      ws.reconnect.forEach((f) => f());
      expect(requests()).toEqual([LIST]);
    });
  });

  describe('withRecording', () => {
    const rows = [
      row('db', 'keyboard', 'paused'),
      row('web', 'keyboard', 'recording', { elapsedSeconds: 5 }),
      row('web', 'screen', 'recording', { elapsedSeconds: 7 }),
      row('web', 'screen', 'stopped'),
    ];
    const nothing = {
      types: [],
      paused: false,
      anyPaused: false,
      elapsedSeconds: null,
      started: '',
    };

    it.each([
      [
        'a VM with rows',
        'web',
        {
          recording: {
            types: ['screen', 'keyboard'],
            paused: false,
            anyPaused: false,
            elapsedSeconds: 7,
            started: '2026-09-29T15:30:12Z',
          },
          replaying: false,
        },
      ],
      [
        'a VM with a replay only',
        'plc',
        { recording: nothing, replaying: true },
      ],
      ['a VM with nothing', 'gw', { recording: nothing, replaying: false }],
      [
        'a VM whose recordings the role may not list',
        'hidden',
        { recording: undefined, replaying: undefined },
      ],
    ])('gives a copy of %s with its state', async (_, name, want) => {
      rbac.allowed = denyOnly(['vms/recordings', 'list', 'demo/hidden']);
      answerWith(list(rows, [replayOn('plc')]));
      const recordingList = await open();
      const vm = { name, running: true };
      expect(recordingList.withRecording(vm)).toEqual({
        name,
        running: true,
        recordingSupport: SUPPORT,
        ...want,
      });
      expect(vm).toEqual({ name, running: true });
    });

    it('knows nothing before the first answer', async () => {
      deferredGets(axios.get);
      const recordingList = await open();
      expect(recordingList.withRecording({ name: 'web' })).toStrictEqual({
        name: 'web',
        recording: undefined,
        recordingSupport: null,
        replaying: undefined,
      });
    });
  });

  it('leaves no timer, no handler, and no late answer behind', async () => {
    answerWith(list([row('web', 'screen', 'recording')]));
    const recordingList = await open();
    recordingList.setShown(true);
    // past the devtools timer that Vue sets at its first mount
    await pass(3000);

    const gets = deferredGets(axios.get);
    recordingList.reload();
    // asks for one more read after the first
    recordingList.reload();
    send('experiment/vm/recording', 'demo/web', 'stop');
    wrapper.unmount();
    expect(ws.handlers).toEqual([]);
    expect(ws.reconnect).toEqual([]);
    expect(vi.getTimerCount()).toBe(0);

    gets[0].resolve({ data: list() });
    await flushPromises();
    expect(recordingList.activeCount).toBe(1);
    await recordingList.reload();
    await pass(60_000);
    expect(gets).toHaveLength(1);
  });
});
