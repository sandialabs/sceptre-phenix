// Stand-ins for the browser classes that play the sound of a VM, for the
// `browser` argument of useVncSound and canDecodeOpus:
//
//   const browser = fakeBrowser();
//   useVncSound({ session, volume, browser });
//
// Each class but EncodedAudioChunk adds its instances to a list of the browser,
// oldest first, and each instance records what the code under test gave it.
import fixture from './vncSoundFixture.json';

/** The first message of a sound websocket, and the binary ones after it. */
export const SETTINGS = fixture.settings;
export const packets = () =>
  fixture.messages.map((message) => {
    const bytes = Uint8Array.from(atob(message), (c) => c.charCodeAt(0));
    return bytes.buffer;
  });

/**
 * A browser that can play sound, but for what the options take away.
 *
 * @param {object} [options]
 * @param {boolean} [options.isSecureContext]
 * @param {() => Promise<{ supported: boolean }>} [options.isConfigSupported]
 * @param {() => Promise<void>} [options.resume] AudioContext.resume()
 * @param {() => Promise<void>} [options.addModule] AudioWorklet.addModule()
 */
export function fakeBrowser({
  isSecureContext = true,
  isConfigSupported = async () => ({ supported: true }),
  resume = async () => {},
  addModule = async () => {},
} = {}) {
  const sockets = [];
  const contexts = [];
  const players = [];
  const decoders = [];

  class WebSocket {
    constructor(url) {
      this.url = url;
      this.closed = false;
      sockets.push(this);
    }

    // the events of a real one come later, so the test sends them
    close() {
      this.closed = true;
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
      this.state = 'unconfigured';
      this.chunks = [];
      decoders.push(this);
    }

    configure(config) {
      this.config = config;
      this.state = 'configured';
    }

    decode(chunk) {
      this.chunks.push(chunk);
    }

    close() {
      if (this.state === 'closed') throw new Error('the codec is closed');
      this.state = 'closed';
    }

    /**
     * Gives one frame of output. Each sample of plane n is n + 1.
     *
     * @returns {object} the frame, whose `closed` tells if it was let go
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

    /** Fails, which closes the decoder. */
    fail() {
      this.state = 'closed';
      this.error(new Error('decoding failed'));
    }
  }

  class AudioContext {
    constructor(options) {
      this.options = options;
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

    async close() {
      this.closed = true;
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
    WebSocket,
    EncodedAudioChunk,
    AudioDecoder,
    AudioContext,
    AudioWorkletNode,
    sockets,
    contexts,
    players,
    decoders,
  };
}
