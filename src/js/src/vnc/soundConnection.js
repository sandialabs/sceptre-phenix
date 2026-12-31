// One connection to the sound websocket of a VM. It decodes the Opus packets
// with WebCodecs and posts the samples straight to the player in
// soundWorklet.js. It runs in soundWorker.js, so in Chromium a busy page
// doesn't hold the sound back. Firefox and WebKit pass the messages of a
// worker's websocket through the page's main thread, so there the queue of the
// player covers a busy page.

// a non-empty binary message starts with the timestamp of its Opus packet
const TIMESTAMP_BYTES = 8;

/**
 * What a connection reports: 'ready' when the settings arrived, 'playing' at
 * the first decoded frame, and 'lost' one time when the connection or the
 * decoder ends or fails.
 *
 * @typedef {'ready'|'playing'|'lost'} SoundEvent
 */

/**
 * Opens a sound websocket and plays what it brings. It has no close: the page
 * ends a connection by ending its worker.
 *
 * @param {object} options
 * @param {string} options.url the websocket URL, with the user's token
 * @param {MessagePort} options.port gets the samples of each frame as
 *   { left, right }, two Float32Array whose buffers are transferred
 * @param {(event: SoundEvent) => void} options.report
 * @param {typeof globalThis} [options.browser] where the WebSocket and
 *   WebCodecs classes come from
 */
export function openSoundConnection({
  url,
  port,
  report,
  browser = globalThis,
}) {
  let ended = false;
  let decoder = null;

  function lost() {
    if (ended) return;
    ended = true;
    report('lost');
  }

  function play(audio) {
    const plane = (planeIndex) => {
      const samples = new Float32Array(audio.numberOfFrames);
      audio.copyTo(samples, { planeIndex, format: 'f32-planar' });
      return samples;
    };
    const left = plane(0);
    const right = plane(audio.numberOfChannels > 1 ? 1 : 0);
    audio.close();
    port.postMessage({ left, right }, [left.buffer, right.buffer]);
  }

  function startDecoder({ codec, sampleRate, channels }) {
    let playing = false;
    decoder = new browser.AudioDecoder({
      output: (audio) => {
        if (ended) return audio.close();
        play(audio);
        if (!playing) report('playing');
        playing = true;
      },
      error: lost,
    });
    decoder.configure({ codec, sampleRate, numberOfChannels: channels });
    report('ready');
  }

  function receive(data) {
    if (typeof data === 'string') return startDecoder(JSON.parse(data));
    // an empty message is the server's keepalive for a silent connection
    if (!data.byteLength) return;
    decoder.decode(
      new browser.EncodedAudioChunk({
        type: 'key',
        timestamp: Number(new DataView(data).getBigUint64(0)),
        data: new Uint8Array(data, TIMESTAMP_BYTES),
      }),
    );
  }

  const socket = new browser.WebSocket(url);
  socket.binaryType = 'arraybuffer';
  socket.onmessage = ({ data }) => {
    if (ended) return;
    try {
      receive(data);
    } catch (err) {
      console.warn('failed to read the sound of a VM', err);
      lost();
    }
  };
  socket.onclose = lost;
}
