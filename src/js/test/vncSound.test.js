// The sound of one console pane: the click that starts it, its websocket's
// messages, the retries, and how it follows the console.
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
import { useVncSound } from '@/vnc/useVncSound.js';
import { never } from './helpers/async.js';
import { SETTINGS, fakeBrowser, packets } from './helpers/fakeSound.js';

const WEBSOCKET = 'experiments/demo/vms/web/audio/ws';
const HDA = { device: 'hda', reason: '', websocket: WEBSOCKET };
const NO_DEVICE = { device: '', reason: 'noDevice', websocket: WEBSOCKET };

let scope;
let session;
let volume;

// the sound of a connected console, once the browser said what it can decode
async function startSound(browser = fakeBrowser()) {
  scope = effectScope();
  session = { state: ref('connected'), info: shallowRef({ sound: HDA }) };
  volume = ref(100);
  const sound = scope.run(() => useVncSound({ session, volume, browser }));
  await flushPromises();
  return { browser, sound };
}

// the sound after a click, once the server's settings arrive
async function readySound(browser) {
  const started = await startSound(browser);
  started.sound.toggle();
  await flushPromises();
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

describe('turning the sound on', () => {
  it('is off, with no connection and no sound output, until the user acts', async () => {
    const { browser, sound } = await startSound();
    expect(sound.on.value).toBe(false);
    expect(sound.state.value).toBe('off');
    expect(sound.reason.value).toBeNull();
    expect(browser.sockets).toEqual([]);
    expect(browser.contexts).toEqual([]);
  });

  it('starts the output and the websocket in the click, and waits for neither resume() nor addModule()', async () => {
    const { browser, sound } = await startSound(
      fakeBrowser({ resume: never, addModule: never }),
    );
    sound.toggle();
    // no await: a browser only starts sound output during the click
    expect(browser.contexts).toHaveLength(1);
    expect(browser.contexts[0].options.sampleRate).toBe(48000);
    expect(browser.contexts[0].resumed).toBe(1);
    expect(browser.sockets.map((s) => s.url)).toEqual([
      `ws://phenix.test/api/v1/${WEBSOCKET}?token=t`,
    ]);
    expect(sound.state.value).toBe('connecting');

    await flushPromises();
    browser.sockets[0].receive(SETTINGS);
    browser.sockets[0].receive(packets()[0]);
    browser.decoders[0].give();
    expect(sound.state.value).toBe('playing');
    expect(browser.players).toEqual([]);
  });

  it.each([
    ['the page is not secure', { isSecureContext: false }, 'needs HTTPS'],
    [
      'the browser cannot decode Opus',
      { isConfigSupported: async () => ({ supported: false }) },
      'cannot decode Opus',
    ],
  ])('tells why and does nothing when %s', async (_, options, why) => {
    const { browser, sound } = await startSound(fakeBrowser(options));
    expect(sound.reason.value).toContain(why);
    sound.toggle();
    expect(sound.on.value).toBe(false);
    expect(browser.contexts).toEqual([]);
    expect(browser.sockets).toEqual([]);
  });

  it.each([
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
  ])('turns off and tells the user when %s', async (_, makeBrowser) => {
    const { browser, sound } = await startSound(makeBrowser());
    sound.toggle();
    await flushPromises();
    expect(sound.on.value).toBe(false);
    expect(sound.state.value).toBe('off');
    expect(browser.sockets[0].closed).toBe(true);
    expect(notify.show).toHaveBeenCalledExactlyOnceWith(
      'The browser could not start its sound output',
      'Reload the page, then turn the sound on again.',
    );
  });

  it('shows no error when the user turns it off before the player fails to load', async () => {
    const load = Promise.withResolvers();
    const { sound } = await startSound(
      fakeBrowser({ addModule: () => load.promise }),
    );
    sound.toggle();
    sound.toggle();
    load.reject(new Error('closed'));
    await flushPromises();
    expect(sound.state.value).toBe('off');
    expect(notify.show).not.toHaveBeenCalled();
  });

  it('makes no player for the output of an earlier click that loads last', async () => {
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

describe('sound that comes while the player loads', () => {
  // the sides of what each player got, one pair for each chunk
  const sides = (player) =>
    player.posted.map(({ message }) => [message.left[0], message.right[0]]);

  // the sound after a click, with settings, while the player file loads
  async function loadingSound() {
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
    await flushPromises();
    browser.sockets[0].receive(SETTINGS);
    return { browser, sound, loads };
  }

  it('goes to the player when it is ready, in order, with its buffers', async () => {
    const { browser, loads } = await loadingSound();
    browser.decoders[0].give();
    browser.decoders[0].give({ numberOfChannels: 1 });
    expect(browser.players).toEqual([]);
    loads[0].resolve();
    await flushPromises();
    expect(sides(browser.players[0])).toEqual([
      [1, 2],
      [1, 1],
    ]);
    const { message, transfer } = browser.players[0].posted[0];
    expect(transfer).toEqual([message.left.buffer, message.right.buffer]);
    // and the sound after it goes straight to the player
    browser.decoders[0].give();
    expect(sides(browser.players[0])).toHaveLength(3);
  });

  it('is cut to its newest 300 ms', async () => {
    const { browser, loads } = await loadingSound();
    for (let i = 0; i < 10; i++) {
      browser.decoders[0].give({ numberOfChannels: 1 });
    }
    for (let i = 0; i < 30; i++) browser.decoders[0].give();
    loads[0].resolve();
    await flushPromises();
    expect(sides(browser.players[0])).toEqual(Array(30).fill([1, 2]));
  });

  it.each([
    ['a connection that was lost', ({ browser }) => browser.sockets[0].drop()],
    [
      'a sound that the user turned off and on again',
      ({ sound }) => {
        sound.toggle();
        sound.toggle();
      },
    ],
  ])('does not go to the player from %s', async (_, end) => {
    const started = await loadingSound();
    started.browser.decoders[0].give();
    end(started);
    started.loads.at(-1).resolve();
    await flushPromises();
    expect(sides(started.browser.players[0])).toEqual([]);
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

  it('says why the VM has no sound when it comes back without a device', async () => {
    const { browser, sound } = await playingSound();
    session.state.value = 'loading';
    await nextTick();
    session.info.value = { sound: NO_DEVICE };
    session.state.value = 'connected';
    await nextTick();
    expect(sound.state.value).toBe('waiting');
    expect(sound.reason.value).toContain('no sound device');
    expect(browser.sockets).toHaveLength(1);
    sound.toggle();
    expect(sound.on.value).toBe(false);
  });

  it('opens nothing for a sound that is off', async () => {
    const { browser } = await startSound();
    session.state.value = 'checking';
    await nextTick();
    session.state.value = 'connected';
    await nextTick();
    expect(browser.sockets).toEqual([]);
  });
});

describe('turning the sound off', () => {
  it.each([
    ['the user turns it off', (sound) => sound.toggle()],
    ['its pane closes', () => scope.stop()],
  ])(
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
      vi.advanceTimersByTime(60_000);
      expect(sound.state.value).toBe('off');
      expect(browser.sockets).toHaveLength(1);
      expect(browser.players[0].posted).toHaveLength(1);
    },
  );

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
  volume.value = 40;
  await nextTick();
  sound.toggle();
  await flushPromises();
  const [context] = browser.contexts;
  expect(browser.players[0].to).toBe(context.gain);
  expect(context.gain.to).toBe(context.destination);
  expect(context.gain.gain.value).toBe(0.4);
  volume.value = 0;
  await nextTick();
  expect(context.gain.gain.value).toBe(0);
});
