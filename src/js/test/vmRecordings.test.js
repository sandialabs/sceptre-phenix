// The recordings and the replay of the VM of one console pane: where they are
// read from, when they are read again, and the toasts that tell of a change.
import { flushPromises } from '@vue/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { effectScope, ref, shallowRef } from 'vue';

const { axios, modules, rbac, resetMocks, ws } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/websocket', modules.websocket);

import { useVmRecordings } from '@/vnc/useVmRecordings.js';
import { deferredGets } from './helpers/async.js';
import { httpError, wsMsg } from './helpers/fixtures.js';
import { denyOnly } from './helpers/permissions.js';

const LIST = 'experiments/demo/vms/web/recordings';
const VNC = 'experiments/demo/vms/web/vnc';
const SUPPORT = { available: true, pause: true, version: '3.6.0' };
const REPLAY = {
  vm: 'web',
  path: 'recordings/login.kb',
  paused: false,
  remainingSeconds: 60,
  host: 'compute-01',
};

const BOTH_FOUND = 'web is being recorded: screen and keyboard.';
const BOTH_STARTED = 'Recording the screen and the keyboard of web.';

const row = (type, state = 'recording', elapsedSeconds = 5) => ({
  vm: 'web',
  type,
  state,
  started: '2026-09-29T15:30:12Z',
  ...(state === 'recording' && { elapsedSeconds }),
});
const BOTH = [row('screen'), row('keyboard')];
const list = (recordings = [], playbacks = []) => ({
  recordings,
  playbacks,
  support: SUPPORT,
});

const summary = (types, fields = {}) => ({
  types,
  paused: false,
  anyPaused: false,
  elapsedSeconds: types.length ? 5 : null,
  started: types.length ? '2026-09-29T15:30:12Z' : '',
  ...fields,
});

let scope;
let session;
let notify;

const answerWith = (data) => axios.get.mockResolvedValue({ data });
const send = (type, action, result, name = 'demo/web') =>
  ws.handlers.forEach((handle) => handle(wsMsg(type, name, action, result)));
const recordingEvent = (action, types) =>
  send('experiment/vm/recording', action, types && { types });

// the requests and the toasts since the last call
const requests = () => axios.get.mock.calls.splice(0);
const toasts = () => notify.mock.calls.splice(0).map(([text]) => text);

async function pass(ms) {
  await vi.advanceTimersByTimeAsync(ms);
  await flushPromises();
}

// the session gets a new answer of the server, and connects
async function connect(info = {}) {
  session.info.value = { recording: [], ...info };
  session.connection.value = { url: 'ws://phenix.test/vnc', attempt: 1 };
  session.state.value = 'connecting';
  await flushPromises();
}

// the state of a pane whose session still loads
function start() {
  scope = effectScope();
  return scope.run(() => useVmRecordings('demo', 'web', { session, notify }));
}

// the state of a pane that connected and read `data`, with its toasts told
async function open(data = list()) {
  answerWith(data);
  const recordings = start();
  await connect();
  requests();
  toasts();
  return recordings;
}

// a role that may list the recordings of other VMs only
const denyList = () =>
  (rbac.allowed = denyOnly(['vms/recordings', 'list', 'demo/web']));

beforeEach(() => {
  resetMocks();
  notify = vi.fn();
  session = {
    info: shallowRef(null),
    connection: shallowRef(null),
    state: ref('loading'),
  };
  vi.spyOn(console, 'warn').mockImplementation(() => {});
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

afterEach(() => {
  scope?.stop();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe('reading the state', () => {
  it('reads the list of the VM each time the session connects', async () => {
    answerWith(list(BOTH, [REPLAY]));
    const { recording, replay, support, readAt } = start();
    await flushPromises();
    expect(requests()).toEqual([]);
    expect([recording.value, replay.value, support.value]).toEqual([
      null,
      null,
      null,
    ]);

    vi.setSystemTime(1000);
    await connect();
    expect(requests()).toEqual([[LIST]]);
    expect(recording.value).toEqual(summary(['screen', 'keyboard']));
    expect(replay.value).toEqual(REPLAY);
    expect(support.value).toEqual(SUPPORT);
    expect(readAt.value).toBe(1000);

    await connect();
    expect(requests()).toEqual([[LIST]]);
  });

  it('takes the recordings of a new session for a role that may not list them', async () => {
    denyList();
    const { recording, replay, support, readAt } = start();
    vi.setSystemTime(1000);
    await connect({
      recording: [{ type: 'screen', paused: false, elapsedSeconds: 5 }],
    });
    expect(requests()).toEqual([]);
    expect(recording.value).toEqual(summary(['screen'], { started: '' }));
    expect(readAt.value).toBe(1000);
    expect([replay.value, support.value]).toEqual([null, null]);
  });

  it('reads the session again for that role, without the probe', async () => {
    denyList();
    const { recording, replay, support, reload } = start();
    await connect();
    answerWith({ recording: [{ type: 'keyboard', paused: true }] });
    await reload();
    expect(requests()).toEqual([[VNC, {}]]);
    expect(recording.value).toEqual(
      summary(['keyboard'], {
        paused: true,
        anyPaused: true,
        elapsedSeconds: null,
        started: '',
      }),
    );
    expect([replay.value, support.value]).toEqual([null, null]);
  });

  it('keeps the recordings and their time when the server could not read them', async () => {
    denyList();
    const { recording, readAt, reload } = start();
    vi.setSystemTime(1000);
    await connect({
      recording: [{ type: 'screen', paused: false, elapsedSeconds: 5 }],
    });
    const before = recording.value;

    vi.setSystemTime(9000);
    answerWith({ recording: null });
    await reload();
    await connect({ recording: null });
    expect(recording.value).toEqual(before);
    expect(readAt.value).toBe(1000);
  });

  it('does not know the recordings before the server could read them', async () => {
    denyList();
    const { recording } = start();
    await connect({ recording: null });
    expect(recording.value).toBe(null);
  });

  // the session can be older than a change that came while it loaded
  it.each(['loading', 'checking'])(
    'reads the session again when a change came while it was %s',
    async (state) => {
      denyList();
      const { recording } = start();
      await connect({ recording: [{ type: 'screen', paused: false }] });
      toasts();

      session.connection.value = null;
      session.state.value = state;
      answerWith({ recording: [] });
      recordingEvent('stop', ['screen']);
      await flushPromises();
      requests();

      await connect({ recording: [{ type: 'screen', paused: false }] });
      expect(requests()).toEqual([[VNC, {}]]);
      expect(recording.value.types).toEqual([]);
      expect(toasts()).toEqual(['Stopped the screen recording of web.']);

      // the next session is taken as it is again
      await connect({ recording: [{ type: 'keyboard', paused: false }] });
      expect(requests()).toEqual([]);
      expect(recording.value.types).toEqual(['keyboard']);
    },
  );

  it('reads the session again when a new one comes during a read of it', async () => {
    denyList();
    const { recording, reload } = start();
    await connect();
    const gets = deferredGets(axios.get);
    reload();
    await connect({ recording: [{ type: 'keyboard', paused: false }] });
    gets[0].resolve({
      data: { recording: [{ type: 'screen', paused: false }] },
    });
    await flushPromises();
    expect(gets).toHaveLength(2);
    gets[1].resolve({
      data: { recording: [{ type: 'keyboard', paused: false }] },
    });
    await flushPromises();
    expect(recording.value.types).toEqual(['keyboard']);
  });

  const before = {
    recording: summary(['screen', 'keyboard']),
    replay: REPLAY,
    support: SUPPORT,
  };
  const nothing = { recording: summary([]), replay: null, support: SUPPORT };
  it.each([
    [404, nothing, 0],
    [409, nothing, 0],
    [403, { recording: null, replay: null, support: null }, 0],
    [502, before, 1],
    [500, before, 1],
  ])('after a %i answer', async (status, want, warnings) => {
    const { recording, replay, support, reload } = await open(
      list(BOTH, [REPLAY]),
    );
    axios.get.mockRejectedValue(httpError(status, { message: 'no' }));
    await reload();
    expect({
      recording: recording.value,
      replay: replay.value,
      support: support.value,
    }).toEqual(want);
    expect(console.warn).toHaveBeenCalledTimes(warnings);
    expect(toasts()).toEqual([]);
  });

  it('drops the answer of a request when a newer one is asked for', async () => {
    const { recording, reload } = await open();
    const gets = deferredGets(axios.get);
    let resolved = 0;
    reload().then(() => resolved++);
    reload().then(() => resolved++);
    expect(gets).toHaveLength(1);

    gets[0].resolve({ data: list([row('screen')]) });
    await flushPromises();
    expect(gets).toHaveLength(2);
    expect(recording.value.types).toEqual([]);
    expect(resolved).toBe(0);

    gets[1].resolve({ data: list([row('keyboard')]) });
    await flushPromises();
    expect(gets).toHaveLength(2);
    expect(recording.value.types).toEqual(['keyboard']);
    expect(resolved).toBe(2);
  });

  it('reads the state after the websocket reconnects', async () => {
    await open();
    ws.reconnect.forEach((f) => f());
    expect(requests()).toEqual([[LIST]]);
  });

  it('leaves no timer, no handler, and no late answer behind', async () => {
    const { recording, reload, dispose } = await open(list(BOTH));
    const gets = deferredGets(axios.get);
    reload();
    // asks for one more read after the first
    reload();
    dispose();
    expect(ws.handlers).toEqual([]);
    expect(ws.reconnect).toEqual([]);
    expect(vi.getTimerCount()).toBe(0);

    gets[0].resolve({ data: list() });
    await flushPromises();
    expect(recording.value.types).toEqual(['screen', 'keyboard']);

    await reload();
    await connect();
    await pass(60_000);
    expect(gets).toHaveLength(1);
  });
});

describe('the timer', () => {
  it.each([
    ['10 s while something records', list(BOTH), 10_000],
    [
      '10 s while a recording is paused',
      list([row('screen', 'paused')]),
      10_000,
    ],
    ['10 s while a replay runs', list([], [REPLAY]), 10_000],
    ['30 s while nothing does', list([row('screen', 'full')]), 30_000],
  ])('reads each %s', async (_, data, ms) => {
    await open(data);
    await pass(ms - 1);
    expect(requests()).toEqual([]);
    await pass(1);
    expect(requests()).toEqual([[LIST]]);
    await pass(ms);
    expect(requests()).toEqual([[LIST]]);
  });

  it('takes no turn with no connection, in a hidden browser tab, or while a request runs', async () => {
    await open(list(BOTH));
    const { connection } = session;
    const connected = connection.value;
    connection.value = null;
    await pass(20_000);
    expect(requests()).toEqual([]);
    connection.value = connected;

    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    await pass(20_000);
    expect(requests()).toEqual([]);
    hidden.mockRestore();

    const gets = deferredGets(axios.get);
    await pass(40_000);
    gets[0].resolve({ data: list() });
    await flushPromises();
    expect(gets).toHaveLength(1);
  });
});

describe('the events', () => {
  it.each([
    ['a recording of the VM', 'experiment/vm/recording', 'demo/web', [], true],
    ['a replay on the VM', 'experiment/vm/playback', 'demo/web', [], true],
    ['the VM while something records', 'experiment/vm', 'demo/web', BOTH, true],
    ['the VM while nothing does', 'experiment/vm', 'demo/web', [], false],
    // the stop of an experiment sends no event for each VM
    [
      'the experiment while something records',
      'experiment',
      'demo',
      BOTH,
      true,
    ],
    ['the experiment while nothing does', 'experiment', 'demo', [], false],
    [
      'a recording of another VM',
      'experiment/vm/recording',
      'demo/web2',
      BOTH,
      false,
    ],
    ['a replay on another VM', 'experiment/vm/playback', 'demo/db', [], false],
    ['another VM', 'experiment/vm', 'demo/db', BOTH, false],
    ['another experiment', 'experiment', 'demo2', BOTH, false],
  ])('of %s', async (_, type, name, rows, reads) => {
    await open(list(rows));
    send(type, 'stop', undefined, name);
    await flushPromises();
    expect(requests()).toEqual(reads ? [[LIST]] : []);
  });

  it('of the experiment read nothing for its progress', async () => {
    await open(list(BOTH));
    send('experiment', 'progress', undefined, 'demo');
    expect(requests()).toEqual([]);
  });

  it('of the VM reads again while a replay runs', async () => {
    await open(list([], [REPLAY]));
    send('experiment/vm', 'shutdown');
    expect(requests()).toEqual([[LIST]]);
  });

  it('of the VM reads again when it comes during a request', async () => {
    answerWith(list());
    const { recording } = start();
    const gets = deferredGets(axios.get);
    await connect();
    send('experiment/vm', 'shutdown');
    gets[0].resolve({ data: list(BOTH) });
    await flushPromises();
    expect(gets).toHaveLength(2);
    expect(recording.value).toBe(null);
    gets[1].reject(httpError(409, { message: 'VM is not running' }));
    await flushPromises();
    expect(recording.value.types).toEqual([]);
  });
});

describe('the toasts', () => {
  it.each([
    ['start', ['screen', 'keyboard'], [], [BOTH_STARTED]],
    ['start', ['screen'], [], ['Recording the screen of web.']],
    // a kind that starts after the other one
    [
      'start',
      ['keyboard'],
      [row('screen')],
      ['Recording the keyboard of web.'],
    ],
    ['start', ['screen'], BOTH, []],
    [
      'resume',
      ['screen', 'keyboard'],
      BOTH,
      ['Resuming the recording of web.'],
    ],
    ['resume', ['keyboard'], BOTH, ['Resuming the keyboard recording of web.']],
    ['stop', ['screen', 'keyboard'], BOTH, ['Stopped the recording of web.']],
    ['stop', ['screen'], BOTH, ['Stopped the screen recording of web.']],
    ['pause', ['screen', 'keyboard'], BOTH, []],
    // no types counts as both
    ['start', undefined, [], [BOTH_STARTED]],
    ['stop', [], BOTH, ['Stopped the recording of web.']],
  ])('for the event %s of %s', async (action, types, rows, want) => {
    await open(list(rows));
    const gets = deferredGets(axios.get);
    recordingEvent(action, types);
    expect(toasts()).toEqual(want);
    expect(gets.map((get) => get.url)).toEqual([LIST]);
  });

  it('tell one time of a recording that the console finds', async () => {
    answerWith(list(BOTH));
    const { reload } = start();
    await connect();
    expect(toasts()).toEqual([BOTH_FOUND]);
    await reload();
    await connect();
    await pass(30_000);
    expect(toasts()).toEqual([]);
  });

  it('tell of a recording that a new session holds', async () => {
    denyList();
    start();
    await connect({ recording: [{ type: 'screen', paused: true }] });
    expect(toasts()).toEqual(['web is being recorded: screen.']);
  });

  it('tell of a start from the command line, with each active type', async () => {
    await open(list([row('keyboard')]));
    answerWith(list(BOTH));
    await pass(10_000);
    expect(toasts()).toEqual([BOTH_FOUND]);
  });

  it('tell nothing of a recording that ends by itself, and tell of its next start', async () => {
    const { recording } = await open(list([row('screen')]));
    answerWith(list([row('screen', 'full')]));
    await pass(10_000);
    expect(recording.value.types).toEqual([]);
    expect(toasts()).toEqual([]);

    answerWith(list([row('screen')]));
    await pass(30_000);
    expect(toasts()).toEqual(['web is being recorded: screen.']);
  });

  it('leave a quiet read to the event of the start', async () => {
    const { recording, reload } = await open();
    answerWith(list(BOTH));
    await reload({ quiet: true });
    expect(recording.value.types).toEqual(['screen', 'keyboard']);
    expect(toasts()).toEqual([]);

    recordingEvent('start', ['screen', 'keyboard']);
    await flushPromises();
    await pass(10_000);
    expect(toasts()).toEqual([BOTH_STARTED]);
  });

  it('forget a type that a quiet read no longer finds', async () => {
    const { reload } = await open(list(BOTH));
    answerWith(list([row('keyboard')]));
    await reload({ quiet: true });
    recordingEvent('start', ['screen']);
    expect(toasts()).toEqual(['Recording the screen of web.']);
  });

  // [the read that is dropped, the reads asked for during it, the toasts]
  it.each([
    [true, [true], []],
    [true, [true, false], [BOTH_FOUND]],
    [true, [false, true], [BOTH_FOUND]],
    [false, [true], [BOTH_FOUND]],
  ])(
    'after a dropped read (quiet: %s) and the reads during it (quiet: %s)',
    async (first, during, want) => {
      const { reload } = await open();
      const gets = deferredGets(axios.get);
      reload({ quiet: first });
      for (const quiet of during) reload({ quiet });
      gets[0].resolve({ data: list() });
      await flushPromises();
      expect(toasts()).toEqual([]);
      gets[1].resolve({ data: list(BOTH) });
      await flushPromises();
      expect(toasts()).toEqual(want);
    },
  );

  it('tell of a start that follows a stop before the next answer', async () => {
    await open(list(BOTH));
    deferredGets(axios.get);
    recordingEvent('stop', ['screen', 'keyboard']);
    recordingEvent('start', ['screen', 'keyboard']);
    expect(toasts()).toEqual(['Stopped the recording of web.', BOTH_STARTED]);
  });

  it('do not call a recording found when its stop came during the read', async () => {
    const { recording } = await open(list(BOTH));
    const gets = deferredGets(axios.get);
    await pass(10_000);
    expect(gets).toHaveLength(1);
    recordingEvent('stop', ['screen', 'keyboard']);
    expect(toasts()).toEqual(['Stopped the recording of web.']);

    gets[0].resolve({ data: list(BOTH) });
    await flushPromises();
    gets[1]?.resolve({ data: list() });
    await flushPromises();
    expect(toasts()).toEqual([]);
    expect(recording.value.types).toEqual([]);
  });

  it('do not tell of a start again when the timer found it before the event', async () => {
    await open();
    answerWith(list(BOTH));
    await pass(30_000);
    expect(toasts()).toEqual([BOTH_FOUND]);
    recordingEvent('start', ['screen', 'keyboard']);
    await flushPromises();
    expect(toasts()).toEqual([]);
  });
});
