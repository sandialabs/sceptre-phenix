// Stand-ins for the browser classes that play the sound of a VM, for the
// `browser` argument of useVncSound, openSoundConnection and canDecodeOpus:
//
//   const browser = fakeBrowser();
//   useVncSound({ session, volume, browser });
//
// Each class but EncodedAudioChunk and MessageChannel, which is the real one,
// adds its instances to a list on the browser, oldest first, and each instance
// records what the code under test gave it. A Worker runs no script: the test
// sends what the script would post.
// The browser also stands in for the window: `listeners` has its listeners.
import fixture from './vncSoundFixture.json';

/** The first message of a sound websocket, and the binary ones after it. */
export const SETTINGS = fixture.settings;
export const packets = () =>
  fixture.messages.map((message) => {
    const bytes = Uint8Array.from(atob(message), (c) => c.charCodeAt(0));
    return bytes.buffer;
  });

/** The URL of each sound websocket that the page asked a worker for. */
export const soundUrls = (browser) =>
  browser.workers.map(({ posted }) => posted[0].message.url);

/**
 * A browser that can play sound, minus what the options take away.
 *
 * @param {object} [options]
 * @param {boolean} [options.isSecureContext]
 * @param {() => Promise<{ supported: boolean }>} [options.isConfigSupported]
 * @param {'running'|'suspended'} [options.contextState] the state of a new
 *   AudioContext: suspended in a page that had no user action
 * @param {() => Promise<void>} [options.resume] AudioContext.resume(), which
 *   does not change the state: the test does, with change()
 * @param {() => Promise<void>} [options.addModule] AudioWorklet.addModule()
 */
export function fakeBrowser({
  isSecureContext = true,
  isConfigSupported = async () => ({ supported: true }),
  contextState = 'running',
  resume = async () => {},
  addModule = async () => {},
} = {}) {
  const workers = [];
  const sockets = [];
  const contexts = [];
  const players = [];
  const decoders = [];
  // the listeners of the window: { type, listener, capture }
  const listeners = [];
  const listenerAt = (type, listener, capture) =>
    listeners.findIndex(
      (l) =>
        l.type === type && l.listener === listener && l.capture === capture,
    );

  class Worker {
    constructor(url, options) {
      Object.assign(this, { url, options });
      this.posted = [];
      this.terminated = false;
      workers.push(this);
    }

    postMessage(message, transfer) {
      this.posted.push({ message, transfer });
    }

    terminate() {
      this.terminated = true;
    }

    /** The script of the worker posts one message. */
    post(data) {
      this.onmessage({ data });
    }

    /** The script doesn't load, or it throws. */
    fail() {
      this.onerror(new Event('error'));
    }
  }

  class WebSocket {
    constructor(url) {
      this.url = url;
      sockets.push(this);
    }

    /** The server sends one message. */
    receive(data) {
      this.onmessage({ data });
    }

    /** The server closes the connection. */
    drop() {
      this.onclose({ code: 1000 });
    }
  }

  class EncodedAudioChunk {
    constructor(init) {
      Object.assign(this, init);
    }
  }

  class AudioDecoder {
    static isConfigSupported = isConfigSupported;

    constructor({ output, error }) {
      this.output = output;
      this.error = error;
      this.chunks = [];
      decoders.push(this);
    }

    configure(config) {
      this.config = config;
    }

    decode(chunk) {
      this.chunks.push(chunk);
    }

    /**
     * Gives one frame of output. Each sample of plane n is n + 1.
     *
     * @returns {object} the frame, whose `closed` says if it was closed
     */
    give({ numberOfChannels = 2 } = {}) {
      const audio = {
        numberOfFrames: 480,
        numberOfChannels,
        closed: false,
        copyTo(target, { planeIndex, format }) {
          if (format !== 'f32-planar' || planeIndex >= numberOfChannels) {
            throw new RangeError('no such plane');
          }
          target.fill(planeIndex + 1);
        },
        close() {
          this.closed = true;
        },
      };
      this.output(audio);
      return audio;
    }

    /** Fails, as with a packet that it cannot decode. */
    fail() {
      this.error(new Error('decoding failed'));
    }
  }

  class AudioContext {
    constructor(options) {
      this.options = options;
      this.state = contextState;
      this.onstatechange = null;
      this.destination = { name: 'speakers' };
      this.gain = null;
      this.modules = [];
      this.resumed = 0;
      this.closed = false;
      this.audioWorklet = {
        addModule: (url) => {
          this.modules.push(url);
          return addModule();
        },
      };
      contexts.push(this);
    }

    createGain() {
      this.gain = {
        gain: { value: 1 },
        connect: (to) => (this.gain.to = to),
      };
      return this.gain;
    }

    resume() {
      this.resumed += 1;
      return resume();
    }

    // a real context fires its events later, so the test sends them
    async close() {
      this.closed = true;
    }

    /** The browser starts, stops or closes the output. */
    change(state) {
      this.state = state;
      this.onstatechange?.(new Event('statechange'));
    }
  }

  class AudioWorkletNode {
    constructor(context, name, options) {
      Object.assign(this, { context, name, options });
      this.posted = [];
      this.port = {
        postMessage: (message, transfer) =>
          this.posted.push({ message, transfer }),
      };
      players.push(this);
    }

    connect(to) {
      this.to = to;
    }
  }

  return {
    isSecureContext,
    MessageChannel,
    Worker,
    WebSocket,
    EncodedAudioChunk,
    AudioDecoder,
    AudioContext,
    AudioWorkletNode,
    addEventListener(type, listener, capture = false) {
      if (listenerAt(type, listener, capture) >= 0) return;
      listeners.push({ type, listener, capture });
    },
    removeEventListener(type, listener, capture = false) {
      const at = listenerAt(type, listener, capture);
      if (at >= 0) listeners.splice(at, 1);
    },
    /**
     * One event of a user action in the page: pointerdown and pointerup of a
     * click, touchend of a tap, or keydown.
     */
    act(type) {
      for (const l of listeners.filter((each) => each.type === type)) {
        l.listener(new Event(type));
      }
    },
    workers,
    sockets,
    contexts,
    players,
    decoders,
    listeners,
  };
}
