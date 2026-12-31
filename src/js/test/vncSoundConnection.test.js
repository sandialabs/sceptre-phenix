// @vitest-environment node
// One sound connection: what it makes of the messages of the server and of the
// output of the decoder, and what it reports to the page.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { openSoundConnection } from '@/vnc/soundConnection.js';
import { SETTINGS, fakeBrowser, packets } from './helpers/fakeSound.js';

const url = 'ws://phenix.test/api/v1/experiments/demo/vms/web/audio/ws?token=t';

// a connection, and what it posted to the player and reported to the page
function openSound() {
  const browser = fakeBrowser();
  const { sockets, decoders } = browser;
  const played = [];
  const port = {
    postMessage: (message, transfer) => played.push({ message, transfer }),
  };
  const events = [];
  const report = (event) => events.push(event);
  openSoundConnection({ url, port, report, browser });
  return { socket: sockets[0], decoders, played, events };
}

// the connection once the server's settings arrive
function readySound() {
  const sound = openSound();
  sound.socket.receive(SETTINGS);
  return { ...sound, decoder: sound.decoders[0] };
}

beforeEach(() => {
  vi.spyOn(console, 'warn').mockImplementation(() => {});
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('the messages of the server', () => {
  it('come on the websocket at the URL, and are ready to decode with the settings', () => {
    const { socket, decoders, events } = openSound();
    expect(socket.url).toBe(url);
    expect(socket.binaryType).toBe('arraybuffer');
    expect(decoders).toEqual([]);
    expect(events).toEqual([]);
    socket.receive(SETTINGS);
    expect(decoders[0].config).toEqual({
      codec: 'opus',
      sampleRate: 48000,
      numberOfChannels: 2,
    });
    expect(events).toEqual(['ready']);
  });

  it('gives the decoder each packet of the fixture with its time, and no keepalive', () => {
    const { socket, decoder } = readySound();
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
  });

  it('takes two packets with the same time', () => {
    const { socket, decoder, played, events } = readySound();
    const [packet] = packets();
    socket.receive(packet);
    socket.receive(packet);
    decoder.give();
    decoder.give();
    expect(decoder.chunks).toHaveLength(2);
    expect(played).toHaveLength(2);
    expect(events).toEqual(['ready', 'playing']);
  });
});

describe('the output of the decoder', () => {
  it('counts as playing from the first frame, not from the first packet', () => {
    const { socket, decoder, events } = readySound();
    for (const message of packets()) socket.receive(message);
    expect(events).toEqual(['ready']);
    decoder.give();
    decoder.give();
    expect(events).toEqual(['ready', 'playing']);
  });

  it.each([
    ['both channels', 2, 1, 2],
    ['one channel to both sides', 1, 1, 1],
  ])(
    'gives the player %s, and lets go of the frame',
    (_, channels, left, right) => {
      const { decoder, played } = readySound();
      const audio = decoder.give({ numberOfChannels: channels });
      expect(audio.closed).toBe(true);
      const [{ message, transfer }] = played;
      expect(message.left).toEqual(new Float32Array(480).fill(left));
      expect(message.right).toEqual(new Float32Array(480).fill(right));
      expect(transfer).toEqual([message.left.buffer, message.right.buffer]);
    },
  );
});

describe('the end of a connection', () => {
  const ENDS = [
    ['the server closes the websocket', ({ socket }) => socket.drop()],
    ['the decoder fails', ({ decoders }) => decoders[0].fail()],
    ['a message is not valid', ({ socket }) => socket.receive('{')],
  ];

  it.each(ENDS)(
    'is told one time when %s, and nothing plays after it',
    (_, end) => {
      const sound = readySound();
      const { socket, decoder, played, events } = sound;
      decoder.give();
      end(sound);
      expect(events).toEqual(['ready', 'playing', 'lost']);

      for (const [, endAgain] of ENDS) endAgain(sound);
      socket.receive(packets()[0]);
      expect(decoder.chunks).toEqual([]);
      expect(decoder.give().closed).toBe(true);
      expect(played).toHaveLength(1);
      expect(events).toEqual(['ready', 'playing', 'lost']);
    },
  );

  it('is told when the websocket does not open', () => {
    const { socket, events } = openSound();
    socket.drop();
    expect(events).toEqual(['lost']);
  });
});

it('runs in the worker for the URL and the port that the page posts, and posts what it reports', async () => {
  const browser = fakeBrowser();
  for (const name of ['WebSocket', 'AudioDecoder', 'EncodedAudioChunk']) {
    vi.stubGlobal(name, browser[name]);
  }
  const events = [];
  const scope = Object.assign(new EventTarget(), {
    postMessage: (event) => events.push(event),
  });
  vi.stubGlobal('self', scope);
  await import('@/vnc/soundWorker.js');
  expect(browser.sockets).toEqual([]);

  const port = { postMessage: vi.fn() };
  scope.dispatchEvent(new MessageEvent('message', { data: { url, port } }));
  expect(browser.sockets.map((s) => s.url)).toEqual([url]);
  browser.sockets[0].receive(SETTINGS);
  browser.decoders[0].give();
  browser.sockets[0].drop();
  expect(port.postMessage).toHaveBeenCalledOnce();
  expect(events).toEqual(['ready', 'playing', 'lost']);
});
