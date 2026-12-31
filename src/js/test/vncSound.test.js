// The sound of one console pane: how it starts on its own or with a user
// action, its websocket's messages, the retries, and how it follows the
// console.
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
import { SETTINGS, fakeBrowser, packets } from './helpers/fakeSound.js';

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
  started.browser.sockets[0].receive(SETTINGS);
  return started;
}

// the sound while it plays
async function playingSound(browser) {
  const started = await readySound(browser);
  started.browser.sockets[0].receive(packets()[0]);
  started.browser.decoders[0].give();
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
    expect(browser.sockets.map((s) => s.url)).toEqual([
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
    expect(browser.sockets).toEqual([]);
    load.resolve();
    await flushPromises();
    expect(browser.players).toHaveLength(1);
    expect(browser.sockets).toHaveLength(1);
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
      expect(browser.sockets).toEqual([]);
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
    expect(browser.sockets).toEqual([]);
  });

  it('starts when the console connects', async () => {
    const { browser } = await startSound(fakeBrowser(), {
      state: 'connecting',
    });
    session.state.value = 'connected';
    await flushPromises();
    expect(browser.sockets).toHaveLength(1);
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
      expect(browser.sockets).toEqual([]);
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
      expect(browser.sockets).toEqual([]);
      context.change('running');
      expect(sound.state.value).toBe('connecting');
      expect(browser.sockets).toHaveLength(1);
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
    expect(browser.sockets).toHaveLength(1);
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
    expect(browser.sockets).toEqual([]);
    load.resolve();
    await flushPromises();
    expect(browser.sockets).toHaveLength(1);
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
    expect(browser.sockets).toEqual([]);
  });

  it('never counts as blocked when it runs soon after the player has loaded', async () => {
    const { browser, sound } = await startSound(
      fakeBrowser({ contextState: 'suspended' }),
    );
    vi.advanceTimersByTime(BLOCKED_AFTER_MS - 1);
    browser.contexts[0].change('running');
    vi.advanceTimersByTime(BLOCKED_AFTER_MS);
    expect(sound.state.value).toBe('connecting');
    expect(browser.sockets).toHaveLength(1);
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
      expect(browser.sockets[0].closed).toBe(true);
      expect(browser.decoders[0].give().closed).toBe(true);
      expect(browser.players[0].posted).toHaveLength(1);

      browser.act('pointerdown');
      expect(context.resumed).toBe(2);
      context.change('running');
      expect(browser.sockets).toHaveLength(2);
      expect(browser.contexts).toHaveLength(1);
      expect(browser.listeners).toEqual([]);
    },
  );

  it('ends the retry of a connection that was lost just before', async () => {
    const { browser, sound } = await playingSound();
    browser.sockets[0].drop();
    browser.contexts[0].change('suspended');
    vi.advanceTimersByTime(60_000);
    expect(browser.sockets).toHaveLength(1);
    expect(sound.state.value).toBe('blocked');
  });

  // the event comes after the state, so the sound can connect before it
  it('changes nothing when its start is told late, while connected or before a retry', async () => {
    const { browser, sound } = await playingSound();
    browser.contexts[0].change('running');
    expect(sound.state.value).toBe('playing');
    expect(browser.sockets).toHaveLength(1);
    browser.sockets[0].drop();
    browser.contexts[0].change('running');
    expect(sound.state.value).toBe('waiting');
    expect(browser.sockets).toHaveLength(1);
    vi.advanceTimersByTime(1000);
    expect(browser.sockets).toHaveLength(2);
  });
});

describe('the messages of the server', () => {
  it('decodes each packet of the fixture with the settings and the time that came with it', async () => {
    const { browser, sound } = await readySound();
    expect(sound.state.value).toBe('ready');
    const [decoder] = browser.decoders;
    expect(decoder.config).toEqual({
      codec: 'opus',
      sampleRate: 48000,
      numberOfChannels: 2,
    });

    const [socket] = browser.sockets;
    expect(socket.binaryType).toBe('arraybuffer');
    const messages = packets();
    for (const message of messages) {
      socket.receive(message);
      socket.receive(new ArrayBuffer(0));
    }
    expect(decoder.chunks).toHaveLength(messages.length);
    const joined = decoder.chunks.map(({ type, timestamp, data }) => {
      expect(type).toBe('key');
      const time = new Uint8Array(8);
      new DataView(time.buffer).setBigUint64(0, BigInt(timestamp));
      return [...time, ...data];
    });
    expect(joined).toEqual(messages.map((m) => [...new Uint8Array(m)]));
    expect(browser.sockets).toHaveLength(1);
  });

  it('takes two packets with the same time', async () => {
    const { browser, sound } = await readySound();
    const [packet] = packets();
    browser.sockets[0].receive(packet);
    browser.sockets[0].receive(packet);
    browser.decoders[0].give();
    browser.decoders[0].give();
    expect(browser.decoders[0].chunks).toHaveLength(2);
    expect(browser.players[0].posted).toHaveLength(2);
    expect(sound.state.value).toBe('playing');
  });

  it('says that it plays only after the decoder gives sound', async () => {
    const { browser, sound } = await readySound();
    for (const message of packets()) browser.sockets[0].receive(message);
    expect(sound.state.value).toBe('ready');
    browser.decoders[0].give();
    expect(sound.state.value).toBe('playing');
  });

  it.each([
    ['both channels', 2, 1, 2],
    ['one channel to both sides', 1, 1, 1],
  ])(
    'gives the player %s, and lets go of the frame',
    async (_, channels, l, r) => {
      const { browser } = await readySound();
      const audio = browser.decoders[0].give({ numberOfChannels: channels });
      expect(audio.closed).toBe(true);
      const [player] = browser.players;
      expect(player.name).toBe('phenix-vnc-sound');
      const [{ message, transfer }] = player.posted;
      expect(message.left).toEqual(new Float32Array(480).fill(l));
      expect(message.right).toEqual(new Float32Array(480).fill(r));
      expect(transfer).toEqual([message.left.buffer, message.right.buffer]);
    },
  );
});

describe('a lost connection', () => {
  it.each([
    ['the server closes the websocket', ({ sockets }) => sockets.at(-1).drop()],
    ['the decoder fails', ({ decoders }) => decoders.at(-1).fail()],
    ['a message is not valid', ({ sockets }) => sockets.at(-1).receive('{')],
  ])(
    'connects again after 1 s and then 2 s when %s, and keeps the output',
    async (_, lose) => {
      const { browser, sound } = await playingSound();
      for (const [attempt, delay] of [
        [1, 1000],
        [2, 2000],
      ]) {
        lose(browser);
        expect(sound.state.value).toBe('waiting');
        expect(sound.on.value).toBe(true);
        expect(browser.decoders.at(-1).state).toBe('closed');
        vi.advanceTimersByTime(delay - 1);
        expect(browser.sockets).toHaveLength(attempt);
        vi.advanceTimersByTime(1);
        expect(browser.sockets).toHaveLength(attempt + 1);
        expect(sound.state.value).toBe('connecting');
        browser.sockets.at(-1).receive(SETTINGS);
      }
      expect(browser.contexts).toHaveLength(1);
      expect(browser.contexts[0].closed).toBe(false);
    },
  );

  it('starts at 1 s again after a connection that stayed up', async () => {
    const { browser } = await playingSound();
    browser.sockets[0].drop();
    vi.advanceTimersByTime(1000);
    browser.sockets[1].receive(SETTINGS);
    vi.advanceTimersByTime(STABLE_MS);
    browser.sockets[1].drop();
    vi.advanceTimersByTime(1000);
    expect(browser.sockets).toHaveLength(3);
  });

  it('keeps the longer delay when the connection did not stay up long enough', async () => {
    const { browser } = await playingSound();
    vi.advanceTimersByTime(STABLE_MS / 2);
    browser.sockets[0].drop();
    vi.advanceTimersByTime(STABLE_MS);
    browser.sockets[1].drop();
    vi.advanceTimersByTime(1000);
    expect(browser.sockets).toHaveLength(2);
    vi.advanceTimersByTime(1000);
    expect(browser.sockets).toHaveLength(3);
  });

  it('ignores the late events of the connection before', async () => {
    const { browser, sound } = await playingSound();
    browser.sockets[0].drop();
    vi.advanceTimersByTime(1000);
    browser.sockets[1].receive(SETTINGS);

    const late = browser.decoders[0].give();
    browser.sockets[0].receive(SETTINGS);
    browser.sockets[0].drop();
    browser.decoders[0].error(new Error('late'));
    expect(late.closed).toBe(true);
    expect(sound.state.value).toBe('ready');
    expect(browser.decoders).toHaveLength(2);
    expect(browser.sockets[1].closed).toBe(false);
    expect(browser.players[0].posted).toHaveLength(1);
  });
});

describe('the console', () => {
  it('stops the sound when it disconnects, and brings it back with its connection', async () => {
    const { browser, sound } = await playingSound();
    session.state.value = 'checking';
    await nextTick();
    expect(browser.sockets[0].closed).toBe(true);
    expect(sound.on.value).toBe(true);
    expect(sound.state.value).toBe('waiting');
    expect(sound.reason.value).toContain('not connected');
    vi.advanceTimersByTime(60_000);
    expect(browser.sockets).toHaveLength(1);

    session.state.value = 'connected';
    await nextTick();
    expect(browser.sockets).toHaveLength(2);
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
    expect(browser.sockets).toEqual([]);
  });

  it('brings the sound with it after a user action while it was disconnected', async () => {
    const { browser, sound } = await blockedSound();
    session.state.value = 'checking';
    await nextTick();
    browser.act('pointerdown');
    expect(browser.contexts[0].resumed).toBe(2);
    browser.contexts[0].change('running');
    expect(sound.state.value).toBe('waiting');
    expect(browser.sockets).toEqual([]);
    session.state.value = 'connected';
    await nextTick();
    expect(browser.sockets).toHaveLength(1);
  });

  it('ends the retry of a sound that was lost just before the console', async () => {
    const { browser } = await playingSound();
    browser.sockets[0].drop();
    session.state.value = 'checking';
    await nextTick();
    vi.advanceTimersByTime(60_000);
    expect(browser.sockets).toHaveLength(1);
  });

  it('starts the retries at 1 s again when it comes back after lost connections', async () => {
    const { browser } = await playingSound();
    browser.sockets[0].drop();
    vi.advanceTimersByTime(1000);
    browser.sockets[1].drop();
    session.state.value = 'checking';
    await nextTick();
    session.state.value = 'connected';
    await nextTick();
    expect(browser.sockets).toHaveLength(3);
    browser.sockets[2].drop();
    vi.advanceTimersByTime(1000);
    expect(browser.sockets).toHaveLength(4);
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
    expect(browser.sockets).toHaveLength(1);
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
    expect(browser.sockets.map((s) => s.closed)).toEqual([true, false]);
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
    expect(browser.sockets).toHaveLength(1);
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
    expect(browser.sockets).toHaveLength(1);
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
    expect(browser.sockets).toHaveLength(1);
    expect(browser.contexts).toHaveLength(1);
  });
});

describe('turning the sound off', () => {
  const ENDS = [
    ['the user turns it off', (sound) => sound.toggle()],
    ['its pane closes', () => scope.stop()],
  ];
  it.each(ENDS)(
    'closes the connection, the decoder and the output when %s, and ignores what comes late',
    async (_, end) => {
      const { browser, sound } = await playingSound();
      end(sound);
      expect(sound.on.value).toBe(false);
      expect(sound.state.value).toBe('off');
      const [socket] = browser.sockets;
      const [decoder] = browser.decoders;
      expect(socket.closed).toBe(true);
      expect(decoder.state).toBe('closed');
      expect(browser.contexts[0].closed).toBe(true);

      expect(decoder.give().closed).toBe(true);
      socket.drop();
      browser.contexts[0].change('closed');
      vi.advanceTimersByTime(60_000);
      expect(sound.state.value).toBe('off');
      expect(browser.sockets).toHaveLength(1);
      expect(browser.players[0].posted).toHaveLength(1);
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
    expect(browser.sockets).toEqual([]);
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
    expect(browser.sockets.map((s) => s.closed)).toEqual([true, false]);
  });

  it('starts with a new output and no failures when it is turned on again', async () => {
    const { browser, sound } = await playingSound();
    browser.sockets[0].drop();
    vi.advanceTimersByTime(1000);
    browser.sockets[1].drop();
    sound.toggle();
    sound.toggle();
    await flushPromises();
    expect(browser.contexts.map((c) => c.closed)).toEqual([true, false]);
    expect(browser.players.at(-1).context).toBe(browser.contexts[1]);
    browser.sockets.at(-1).drop();
    vi.advanceTimersByTime(1000);
    expect(browser.sockets).toHaveLength(4);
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
