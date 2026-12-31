// The sound of one console pane: how it starts on its own or with a user
// action, the worker of its connection, the retries, and how it follows the
// console. vncSoundConnection.test.js tests what the worker does.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';
import { effectScope, nextTick, ref, shallowRef } from 'vue';

const { modules, notify, resetMocks } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/websocket', modules.websocket);
vi.mock('@/utils/errorNotif', modules.errorNotif);

import { STABLE_MS } from '@/vnc/useVncSession.js';
import { BLOCKED_AFTER_MS, useVncSound } from '@/vnc/useVncSound.js';
import { never } from './helpers/async.js';
import { fakeBrowser, soundUrls } from './helpers/fakeSound.js';

const WEBSOCKET = 'experiments/demo/vms/web/audio/ws';
const HDA = { device: 'hda', reason: '', websocket: WEBSOCKET };
const NO_DEVICE = { device: '', reason: 'noDevice', websocket: WEBSOCKET };

let scope;
let session;
let volume;

// the sound of a pane, once the browser said what it can decode and a player
// that can load did
async function startSound(
  browser = fakeBrowser(),
  { state = 'connected', info = HDA } = {},
) {
  scope = effectScope();
  session = { state: ref(state), info: shallowRef({ sound: info }) };
  volume = ref(100);
  const sound = scope.run(() => useVncSound({ session, volume, browser }));
  await flushPromises();
  return { browser, sound };
}

// the sound of a page that had no user action yet
async function blockedSound() {
  const started = await startSound(
    fakeBrowser({ contextState: 'suspended', resume: never }),
  );
  vi.advanceTimersByTime(BLOCKED_AFTER_MS);
  return started;
}

// the sound once the server's settings arrive
async function readySound(browser) {
  const started = await startSound(browser);
  started.browser.workers[0].post('ready');
  return started;
}

// the sound while it plays
async function playingSound(browser) {
  const started = await readySound(browser);
  started.browser.workers[0].post('playing');
  return started;
}

beforeEach(() => {
  resetMocks();
  vi.spyOn(console, 'warn').mockImplementation(() => {});
  // fake timers leave setImmediate, which flushPromises waits on
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
});

afterEach(() => {
  scope?.stop();
  scope = null;
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the sound of a pane that opens', () => {
  it('is on, and connects with no user action when its output runs', async () => {
    const { browser, sound } = await startSound();
    expect(sound.on.value).toBe(true);
    expect(sound.reason.value).toBeNull();
    expect(sound.state.value).toBe('connecting');
    expect(browser.contexts).toHaveLength(1);
    expect(browser.contexts[0].options.sampleRate).toBe(48000);
    expect(soundUrls(browser)).toEqual([
      `ws://phenix.test/api/v1/${WEBSOCKET}?token=t`,
    ]);
    expect(browser.listeners).toEqual([]);
  });

  it('connects only when the player is there', async () => {
    const load = Promise.withResolvers();
    const { browser, sound } = await startSound(
      fakeBrowser({ addModule: () => load.promise }),
    );
    expect(sound.state.value).toBe('connecting');
    expect(browser.contexts).toHaveLength(1);
    expect(browser.workers).toEqual([]);
    load.resolve();
    await flushPromises();
    expect(browser.players).toHaveLength(1);
    expect(browser.workers).toHaveLength(1);
  });

  it.each([
    ['the page is not secure', { isSecureContext: false }, HDA, 'needs HTTPS'],
    [
      'the browser cannot decode Opus',
      { isConfigSupported: async () => ({ supported: false }) },
      HDA,
      'cannot decode Opus',
    ],
    ['the VM has no sound device', {}, NO_DEVICE, 'no sound device'],
  ])(
    'turns itself off, tells why, and opens nothing when %s',
    async (_, options, info, why) => {
      const { browser, sound } = await startSound(fakeBrowser(options), {
        info,
      });
      expect(sound.on.value).toBe(false);
      expect(sound.state.value).toBe('off');
      expect(sound.reason.value).toContain(why);
      sound.toggle();
      expect(sound.on.value).toBe(false);
      expect(browser.contexts).toEqual([]);
      expect(browser.workers).toEqual([]);
    },
  );

  it.each([
    ['the check of the browser runs', { isConfigSupported: never }, undefined],
    ['the console is not connected', {}, { state: 'connecting' }],
  ])('stays on, and opens nothing, while %s', async (_, options, pane) => {
    const { browser, sound } = await startSound(fakeBrowser(options), pane);
    expect(sound.on.value).toBe(true);
    expect(sound.state.value).toBe('waiting');
    expect(sound.reason.value).not.toBeNull();
    expect(browser.contexts).toEqual([]);
    expect(browser.workers).toEqual([]);
  });

  it('starts when the console connects', async () => {
    const { browser } = await startSound(fakeBrowser(), {
      state: 'connecting',
    });
    session.state.value = 'connected';
    await flushPromises();
    expect(browser.workers).toHaveLength(1);
  });

  describe.each([
    [
      'the player does not load',
      () => fakeBrowser({ addModule: () => Promise.reject(new Error('404')) }),
    ],
    [
      'the browser gives no AudioContext',
      () => ({
        ...fakeBrowser(),
        AudioContext: class {
          constructor() {
            throw new Error('no audio device');
          }
        },
      }),
    ],
  ])('when %s', (_, makeBrowser) => {
    it('turns off with only a warning in the browser console', async () => {
      const { browser, sound } = await startSound(makeBrowser());
      expect(sound.on.value).toBe(false);
      expect(sound.state.value).toBe('off');
      expect(sound.reason.value).toBeNull();
      expect(browser.workers).toEqual([]);
      expect(browser.listeners).toEqual([]);
      expect(console.warn).toHaveBeenCalledOnce();
      expect(notify.show).not.toHaveBeenCalled();
    });

    it('tells the user, who turned it on again', async () => {
      const { sound } = await startSound(makeBrowser());
      sound.toggle();
      await flushPromises();
      expect(sound.on.value).toBe(false);
      expect(sound.state.value).toBe('off');
      expect(notify.show).toHaveBeenCalledExactlyOnceWith(
        'The browser could not start its sound output',
        'Reload the page to try again.',
      );
    });
  });

  it('shows no error when the user turns it off before the player fails to load', async () => {
    const loads = [];
    const { sound } = await startSound(
      fakeBrowser({
        addModule: () => {
          loads.push(Promise.withResolvers());
          return loads.at(-1).promise;
        },
      }),
    );
    // off, on by the click that would show the error, and off
    for (let i = 0; i < 3; i++) sound.toggle();
    for (const load of loads) load.reject(new Error('closed'));
    await flushPromises();
    expect(loads).toHaveLength(2);
    expect(sound.state.value).toBe('off');
    expect(notify.show).not.toHaveBeenCalled();
  });

  it('makes no player for an earlier output that loads last', async () => {
    const loads = [];
    const { browser, sound } = await startSound(
      fakeBrowser({
        addModule: () => {
          loads.push(Promise.withResolvers());
          return loads.at(-1).promise;
        },
      }),
    );
    sound.toggle();
    sound.toggle();
    loads[1].resolve();
    await flushPromises();
    loads[0].resolve();
    await flushPromises();
    expect(browser.players).toHaveLength(1);
    expect(browser.players[0].context).toBe(browser.contexts[1]);
  });

  it('gives the player no input and one stereo output', async () => {
    const { browser } = await readySound();
    expect(browser.players[0].options).toEqual({
      numberOfInputs: 0,
      numberOfOutputs: 1,
      outputChannelCount: [2],
    });
  });
});

describe('an output that does not run', () => {
  const USER_ACTIONS = ['pointerdown', 'pointerup', 'touchend', 'keydown'];

  it.each(USER_ACTIONS)(
    'holds back the connection until a %s in the page starts it',
    async (action) => {
      const { browser, sound } = await blockedSound();
      const [context] = browser.contexts;
      expect(sound.on.value).toBe(true);
      expect(sound.state.value).toBe('blocked');
      // the console keeps its keys from listeners in the bubble phase
      expect(browser.listeners.map((l) => [l.type, l.capture])).toEqual(
        USER_ACTIONS.map((type) => [type, true]),
      );

      browser.act(action);
      expect(context.resumed).toBe(2);
      expect(sound.state.value).toBe('blocked');
      expect(browser.workers).toEqual([]);
      context.change('running');
      expect(sound.state.value).toBe('connecting');
      expect(browser.workers).toHaveLength(1);
      expect(browser.contexts).toHaveLength(1);
      expect(browser.listeners).toEqual([]);
    },
  );

  it('is asked again at each user action until it runs', async () => {
    const { browser } = await blockedSound();
    browser.act('keydown');
    browser.act('keydown');
    browser.act('pointerdown');
    expect(browser.contexts[0].resumed).toBe(4);
  });

  it('is asked to run by start(), which changes nothing else', async () => {
    const { browser, sound } = await blockedSound();
    sound.start();
    expect(browser.contexts[0].resumed).toBe(2);
    expect(sound.on.value).toBe(true);
    expect(sound.state.value).toBe('blocked');
    browser.contexts[0].change('running');
    expect(browser.workers).toHaveLength(1);
  });

  it.each([
    [
      'an output that runs',
      () => playingSound(),
      { on: true, state: 'playing', resumed: [1] },
    ],
    [
      'no output yet',
      () => startSound(fakeBrowser(), { state: 'connecting' }),
      { on: true, state: 'waiting', resumed: [] },
    ],
    [
      'a sound that the user turned off',
      async () => {
        const started = await blockedSound();
        started.sound.toggle();
        return started;
      },
      { on: false, state: 'off', resumed: [1] },
    ],
  ])('start() does nothing with %s', async (_, open, expected) => {
    const { browser, sound } = await open();
    sound.start();
    await flushPromises();
    expect({
      on: sound.on.value,
      state: sound.state.value,
      resumed: browser.contexts.map((c) => c.resumed),
    }).toEqual(expected);
  });

  it('turns off at once, also after user actions that did not start it', async () => {
    const { browser, sound } = await blockedSound();
    for (const type of USER_ACTIONS) browser.act(type);
    sound.toggle();
    expect(sound.on.value).toBe(false);
    expect(sound.state.value).toBe('off');
    expect(browser.contexts[0].closed).toBe(true);
  });

  it('connects after the player loads when it started before that', async () => {
    const load = Promise.withResolvers();
    const { browser, sound } = await startSound(
      fakeBrowser({ contextState: 'suspended', addModule: () => load.promise }),
    );
    browser.contexts[0].change('running');
    expect(sound.state.value).toBe('connecting');
    expect(browser.workers).toEqual([]);
    load.resolve();
    await flushPromises();
    expect(browser.workers).toHaveLength(1);
  });

  it('counts as blocked only some time after the player has loaded', async () => {
    const load = Promise.withResolvers();
    const { browser, sound } = await startSound(
      fakeBrowser({ contextState: 'suspended', addModule: () => load.promise }),
    );
    vi.advanceTimersByTime(BLOCKED_AFTER_MS);
    expect(sound.state.value).toBe('connecting');
    load.resolve();
    await flushPromises();
    // each new output starts suspended, also one that may play
    vi.advanceTimersByTime(BLOCKED_AFTER_MS - 1);
    expect(sound.state.value).toBe('connecting');
    vi.advanceTimersByTime(1);
    expect(sound.state.value).toBe('blocked');
    expect(browser.workers).toEqual([]);
  });

  it('never counts as blocked when it runs soon after the player has loaded', async () => {
    const { browser, sound } = await startSound(
      fakeBrowser({ contextState: 'suspended' }),
    );
    vi.advanceTimersByTime(BLOCKED_AFTER_MS - 1);
    browser.contexts[0].change('running');
    vi.advanceTimersByTime(BLOCKED_AFTER_MS);
    expect(sound.state.value).toBe('connecting');
    expect(browser.workers).toHaveLength(1);
  });

  it('does not count as blocked after the sound turned off', async () => {
    const { sound } = await startSound(
      fakeBrowser({ contextState: 'suspended' }),
    );
    sound.turnOff();
    vi.advanceTimersByTime(BLOCKED_AFTER_MS);
    expect(sound.state.value).toBe('off');
  });

  it.each(['suspended', 'interrupted'])(
    'closes the connection when it becomes %s later, until it runs again',
    async (stopped) => {
      const { browser, sound } = await playingSound();
      const [context] = browser.contexts;
      context.change(stopped);
      expect(sound.on.value).toBe(true);
      expect(sound.state.value).toBe('connecting');
      vi.advanceTimersByTime(BLOCKED_AFTER_MS);
      expect(sound.state.value).toBe('blocked');
      expect(browser.workers[0].terminated).toBe(true);

      browser.act('pointerdown');
      expect(context.resumed).toBe(2);
      context.change('running');
      expect(browser.workers).toHaveLength(2);
      expect(browser.contexts).toHaveLength(1);
      expect(browser.listeners).toEqual([]);
    },
  );

  // the player takes sound that comes while the output is stopped for late
  // sound, so it must forget that, but not what a lost connection showed
  const lose = ({ browser }) => {
    browser.workers.at(-1).post('lost');
    vi.advanceTimersByTime(1000);
  };
  const stop = ({ browser }) => browser.contexts.at(-1).change('suspended');
  const run = ({ browser }) => browser.contexts.at(-1).change('running');
  const toggle = async ({ sound }) => {
    sound.toggle();
    await flushPromises();
  };
  const consoleIs = (state) => async () => {
    session.state.value = state;
    await nextTick();
  };
  it.each([
    ['the output stopped', [stop, run], true],
    ['the connection was lost', [lose], false],
    ['the output stopped, and the next one was lost', [stop, run, lose], false],
    [
      'the connection was lost, then the output stopped',
      [({ browser }) => browser.workers.at(-1).post('lost'), stop, run],
      false,
    ],
    [
      'the console disconnected',
      [consoleIs('checking'), consoleIs('connected')],
      false,
    ],
    [
      'the output stopped, and the user turned the sound off and on',
      [stop, toggle, toggle],
      false,
    ],
  ])(
    'tells the player of the connection after %s whether to forget',
    async (_, steps, forget) => {
      const started = await playingSound();
      for (const step of steps) await step(started);
      const posted = started.browser.players.map((p) =>
        p.posted.map(({ message }) => message.forget),
      );
      expect(posted[0][0]).toBe(false);
      expect(posted.at(-1).at(-1)).toBe(forget);
      expect(started.browser.workers).toHaveLength(posted.flat().length);
      expect(posted.flat().length).toBeGreaterThan(1);
    },
  );

  it('ends the retry of a connection that was lost just before', async () => {
    const { browser, sound } = await playingSound();
    browser.workers[0].post('lost');
    browser.contexts[0].change('suspended');
    vi.advanceTimersByTime(60_000);
    expect(browser.workers).toHaveLength(1);
    expect(sound.state.value).toBe('blocked');
  });

  // the event comes after the state, so the sound can connect before it
  it('changes nothing when its start is told late, while connected or before a retry', async () => {
    const { browser, sound } = await playingSound();
    browser.contexts[0].change('running');
    expect(sound.state.value).toBe('playing');
    expect(browser.workers).toHaveLength(1);
    browser.workers[0].post('lost');
    browser.contexts[0].change('running');
    expect(sound.state.value).toBe('waiting');
    expect(browser.workers).toHaveLength(1);
    vi.advanceTimersByTime(1000);
    expect(browser.workers).toHaveLength(2);
  });
});

describe('the worker of a connection', () => {
  it('gets the URL and a port that ends at the player, so the samples do not pass through the page', async () => {
    const { browser } = await startSound();
    expect(browser.workers).toHaveLength(1);
    const [worker] = browser.workers;
    expect(worker.url).toContain('soundWorker');
    expect(worker.options).toEqual({ type: 'module' });
    const [{ message, transfer }] = worker.posted;
    expect(message.url).toBe(`ws://phenix.test/api/v1/${WEBSOCKET}?token=t`);
    expect(transfer).toEqual([message.port]);

    const [player] = browser.players;
    expect(player.name).toBe('phenix-vnc-sound');
    expect(player.posted).toHaveLength(1);
    const { port } = player.posted[0].message;
    expect(player.posted[0].transfer).toEqual([port]);
    const heard = new Promise((resolve) => (port.onmessage = resolve));
    message.port.postMessage('samples');
    expect((await heard).data).toBe('samples');
    port.close();
  });

  it('tells when the server answered, and when the sound plays', async () => {
    const { browser, sound } = await startSound();
    expect(sound.state.value).toBe('connecting');
    browser.workers[0].post('ready');
    expect(sound.state.value).toBe('ready');
    browser.workers[0].post('playing');
    expect(sound.state.value).toBe('playing');
    expect(browser.workers).toHaveLength(1);
    expect(browser.workers[0].terminated).toBe(false);
  });
});

describe('a lost connection', () => {
  it.each([
    ['the worker tells that it is lost', (worker) => worker.post('lost')],
    ['the worker fails', (worker) => worker.fail()],
  ])(
    'ends its worker and connects again after 1 s and then 2 s when %s, and keeps the output',
    async (_, lose) => {
      const { browser, sound } = await playingSound();
      const { workers } = browser;
      for (const [attempt, delay] of [
        [1, 1000],
        [2, 2000],
      ]) {
        lose(workers.at(-1));
        expect(sound.state.value).toBe('waiting');
        expect(sound.on.value).toBe(true);
        expect(workers.at(-1).terminated).toBe(true);
        vi.advanceTimersByTime(delay - 1);
        expect(workers).toHaveLength(attempt);
        vi.advanceTimersByTime(1);
        expect(workers).toHaveLength(attempt + 1);
        expect(sound.state.value).toBe('connecting');
        workers.at(-1).post('ready');
      }
      expect(browser.contexts).toHaveLength(1);
      expect(browser.contexts[0].closed).toBe(false);
      const ports = browser.players[0].posted.map((p) => p.message.port);
      expect(new Set(ports).size).toBe(3);
    },
  );

  it('starts at 1 s again after a connection that stayed up', async () => {
    const { browser } = await playingSound();
    browser.workers[0].post('lost');
    vi.advanceTimersByTime(1000);
    browser.workers[1].post('ready');
    vi.advanceTimersByTime(STABLE_MS);
    browser.workers[1].post('lost');
    vi.advanceTimersByTime(1000);
    expect(browser.workers).toHaveLength(3);
  });

  it('keeps the longer delay when the connection did not stay up long enough', async () => {
    const { browser } = await playingSound();
    vi.advanceTimersByTime(STABLE_MS / 2);
    browser.workers[0].post('lost');
    vi.advanceTimersByTime(STABLE_MS);
    browser.workers[1].post('lost');
    vi.advanceTimersByTime(1000);
    expect(browser.workers).toHaveLength(2);
    vi.advanceTimersByTime(1000);
    expect(browser.workers).toHaveLength(3);
  });

  it.each([
    ['message', (worker) => worker.post('playing')],
    ['lost connection', (worker) => worker.post('lost')],
    ['failure', (worker) => worker.fail()],
  ])('ignores a late %s of the worker before', async (_, late) => {
    const { browser, sound } = await playingSound();
    browser.workers[0].post('lost');
    vi.advanceTimersByTime(1000);
    browser.workers[1].post('ready');
    late(browser.workers[0]);
    expect(sound.state.value).toBe('ready');
    expect(browser.workers.map((w) => w.terminated)).toEqual([true, false]);
  });
});

// as when the server has a newer phēnix, which doesn't have the script
describe('a worker that fails before it posts anything', () => {
  // fails the last worker, and waits for the retry
  function fail({ workers }) {
    workers.at(-1).fail();
    vi.advanceTimersByTime(30_000);
  }

  it('turns the sound off and tells the user when it is the third one in a row', async () => {
    const { browser, sound } = await startSound();
    fail(browser);
    fail(browser);
    expect(browser.workers).toHaveLength(3);
    expect(sound.on.value).toBe(true);
    expect(notify.show).not.toHaveBeenCalled();
    fail(browser);
    expect(sound.on.value).toBe(false);
    expect(sound.state.value).toBe('off');
    expect(browser.workers).toHaveLength(3);
    expect(browser.contexts[0].closed).toBe(true);
    expect(notify.show).toHaveBeenCalledExactlyOnceWith(
      'The browser could not start its sound output',
      'Reload the page to try again.',
    );
  });

  it('counts again after one that posted', async () => {
    const { browser, sound } = await startSound();
    fail(browser);
    fail(browser);
    browser.workers[2].post('ready');
    expect(sound.state.value).toBe('ready');
    browser.workers[2].post('lost');
    vi.advanceTimersByTime(30_000);
    fail(browser);
    fail(browser);
    expect(browser.workers).toHaveLength(6);
    expect(sound.on.value).toBe(true);
    expect(notify.show).not.toHaveBeenCalled();
    fail(browser);
    expect(sound.on.value).toBe(false);
    expect(notify.show).toHaveBeenCalledOnce();
  });

  it('counts again after the user turned the sound off and on', async () => {
    const { browser, sound } = await startSound();
    fail(browser);
    fail(browser);
    sound.toggle();
    sound.toggle();
    await flushPromises();
    fail(browser);
    fail(browser);
    expect(browser.workers).toHaveLength(6);
    expect(sound.on.value).toBe(true);
    expect(notify.show).not.toHaveBeenCalled();
  });

  it('does not count one that posted first, which is a lost connection', async () => {
    const { browser, sound } = await startSound();
    for (let i = 0; i < 3; i++) {
      browser.workers.at(-1).post('ready');
      fail(browser);
    }
    fail(browser);
    fail(browser);
    expect(browser.workers).toHaveLength(6);
    expect(sound.on.value).toBe(true);
    expect(notify.show).not.toHaveBeenCalled();
  });
});

describe('the console', () => {
  it('stops the sound when it disconnects, and brings it back with its connection', async () => {
    const { browser, sound } = await playingSound();
    session.state.value = 'checking';
    await nextTick();
    expect(browser.workers[0].terminated).toBe(true);
    expect(sound.on.value).toBe(true);
    expect(sound.state.value).toBe('waiting');
    expect(sound.reason.value).toContain('not connected');
    vi.advanceTimersByTime(60_000);
    expect(browser.workers).toHaveLength(1);

    session.state.value = 'connected';
    await nextTick();
    expect(browser.workers).toHaveLength(2);
    expect(sound.state.value).toBe('connecting');
    expect(browser.contexts).toHaveLength(1);
  });

  it('is still held back by the browser when it comes back with no user action', async () => {
    const { browser, sound } = await blockedSound();
    session.state.value = 'checking';
    await nextTick();
    expect(sound.state.value).toBe('waiting');
    session.state.value = 'connected';
    await nextTick();
    vi.advanceTimersByTime(BLOCKED_AFTER_MS);
    expect(sound.state.value).toBe('blocked');
    expect(browser.workers).toEqual([]);
  });

  it('brings the sound with it after a user action while it was disconnected', async () => {
    const { browser, sound } = await blockedSound();
    session.state.value = 'checking';
    await nextTick();
    browser.act('pointerdown');
    expect(browser.contexts[0].resumed).toBe(2);
    browser.contexts[0].change('running');
    expect(sound.state.value).toBe('waiting');
    expect(browser.workers).toEqual([]);
    session.state.value = 'connected';
    await nextTick();
    expect(browser.workers).toHaveLength(1);
  });

  it('ends the retry of a sound that was lost just before the console', async () => {
    const { browser } = await playingSound();
    browser.workers[0].post('lost');
    session.state.value = 'checking';
    await nextTick();
    vi.advanceTimersByTime(60_000);
    expect(browser.workers).toHaveLength(1);
  });

  it('starts the retries at 1 s again when it comes back after lost connections', async () => {
    const { browser } = await playingSound();
    browser.workers[0].post('lost');
    vi.advanceTimersByTime(1000);
    browser.workers[1].post('lost');
    session.state.value = 'checking';
    await nextTick();
    session.state.value = 'connected';
    await nextTick();
    expect(browser.workers).toHaveLength(3);
    browser.workers[2].post('lost');
    vi.advanceTimersByTime(1000);
    expect(browser.workers).toHaveLength(4);
  });

  it('turns the sound off, and tells why, when it comes back without a device', async () => {
    const { browser, sound } = await playingSound();
    session.state.value = 'loading';
    await nextTick();
    session.info.value = { sound: NO_DEVICE };
    session.state.value = 'connected';
    await nextTick();
    expect(sound.on.value).toBe(false);
    expect(sound.state.value).toBe('off');
    expect(sound.reason.value).toContain('no sound device');
    expect(browser.workers).toHaveLength(1);
    expect(browser.contexts[0].closed).toBe(true);
    expect(browser.listeners).toEqual([]);
  });

  // the console connects again, with this answer of the server on the sound
  async function reconnect(info) {
    session.state.value = 'loading';
    await nextTick();
    session.info.value = { sound: info };
    session.state.value = 'connected';
    await flushPromises();
  }
  const UNKNOWN = { ...HDA, reason: 'unknown' };

  it('plays again with no click when it comes back without the reason that turned the sound off', async () => {
    const { browser, sound } = await playingSound();
    await reconnect(UNKNOWN);
    expect(sound.on.value).toBe(false);
    expect(sound.state.value).toBe('off');
    expect(sound.reason.value).toContain('could not ask minimega');
    await reconnect(HDA);
    expect(sound.on.value).toBe(true);
    expect(sound.state.value).toBe('connecting');
    expect(browser.workers.map((w) => w.terminated)).toEqual([true, false]);
    expect(browser.contexts.map((c) => c.closed)).toEqual([true, false]);
  });

  it('starts the sound when only its first answer had a reason against it', async () => {
    const { browser, sound } = await startSound(fakeBrowser(), {
      info: UNKNOWN,
    });
    session.state.value = 'loading';
    await nextTick();
    expect(sound.on.value).toBe(true);
    expect(sound.state.value).toBe('waiting');
    await reconnect(HDA);
    expect(sound.on.value).toBe(true);
    expect(browser.workers).toHaveLength(1);
  });

  it('leaves the sound off that the user turned off after the reason did', async () => {
    const { browser, sound } = await playingSound();
    await reconnect(UNKNOWN);
    session.state.value = 'loading';
    await nextTick();
    sound.toggle();
    await reconnect(HDA);
    expect(sound.on.value).toBe(false);
    expect(sound.state.value).toBe('off');
    expect(browser.workers).toHaveLength(1);
    expect(browser.contexts).toHaveLength(1);
  });

  it('leaves a sound off whose output did not start', async () => {
    const { browser, sound } = await startSound(
      fakeBrowser({ addModule: () => Promise.reject(new Error('404')) }),
    );
    await reconnect(HDA);
    expect(sound.state.value).toBe('off');
    expect(browser.contexts).toHaveLength(1);
  });

  it('opens nothing for a sound that is off', async () => {
    const { browser, sound } = await startSound();
    sound.toggle();
    session.state.value = 'checking';
    await nextTick();
    session.state.value = 'connected';
    await flushPromises();
    expect(browser.workers).toHaveLength(1);
    expect(browser.contexts).toHaveLength(1);
  });
});

describe('turning the sound off', () => {
  const ENDS = [
    ['the user turns it off', (sound) => sound.toggle()],
    ['its pane closes', () => scope.stop()],
  ];
  it.each(ENDS)(
    'ends the worker and closes the output when %s, and ignores what comes late',
    async (_, end) => {
      const { browser, sound } = await playingSound();
      end(sound);
      expect(sound.on.value).toBe(false);
      expect(sound.state.value).toBe('off');
      const [worker] = browser.workers;
      expect(worker.terminated).toBe(true);
      expect(browser.contexts[0].closed).toBe(true);

      worker.post('playing');
      worker.post('lost');
      browser.contexts[0].change('closed');
      vi.advanceTimersByTime(60_000);
      expect(sound.state.value).toBe('off');
      expect(browser.workers).toHaveLength(1);
      expect(browser.listeners).toEqual([]);
    },
  );

  it.each(ENDS)('stops waiting for a user action when %s', async (_, end) => {
    const { browser, sound } = await blockedSound();
    end(sound);
    const [context] = browser.contexts;
    expect(context.closed).toBe(true);
    expect(browser.listeners).toEqual([]);
    context.change('running');
    expect(sound.state.value).toBe('off');
    expect(browser.workers).toEqual([]);
  });

  it('opens a new output in the click that turns it on again', async () => {
    const { browser, sound } = await playingSound();
    sound.toggle();
    sound.toggle();
    // no await: the click lets the browser start the output
    expect(sound.on.value).toBe(true);
    expect(browser.contexts).toHaveLength(2);
    expect(browser.contexts[1].resumed).toBe(1);
    await flushPromises();
    expect(browser.workers.map((w) => w.terminated)).toEqual([true, false]);
  });

  it('starts with a new output and no failures when it is turned on again', async () => {
    const { browser, sound } = await playingSound();
    browser.workers[0].post('lost');
    vi.advanceTimersByTime(1000);
    browser.workers[1].post('lost');
    sound.toggle();
    sound.toggle();
    await flushPromises();
    expect(browser.contexts.map((c) => c.closed)).toEqual([true, false]);
    expect(browser.players.at(-1).context).toBe(browser.contexts[1]);
    browser.workers.at(-1).post('lost');
    vi.advanceTimersByTime(1000);
    expect(browser.workers).toHaveLength(4);
  });
});

it('gives the volume to the output at the start and at each change', async () => {
  const { browser, sound } = await startSound();
  sound.toggle();
  volume.value = 40;
  await nextTick();
  sound.toggle();
  await flushPromises();
  const context = browser.contexts[1];
  expect(browser.players[1].to).toBe(context.gain);
  expect(context.gain.to).toBe(context.destination);
  expect(context.gain.gain.value).toBe(0.4);
  volume.value = 0;
  await nextTick();
  expect(context.gain.gain.value).toBe(0);
});
