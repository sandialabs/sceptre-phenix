// The sound of one console pane: it opens the sound websocket of the VM,
// decodes the Opus packets with WebCodecs, gives the samples to the player in
// soundWorklet.js, and connects again after a lost connection. The sound is
// off until the user turns it on.
import { computed, markRaw, onScopeDispose, ref, watch } from 'vue';

import { showError } from '@/utils/errorNotif';
import { canDecodeOpus, soundReason } from './soundSupport.js';
import workletUrl from './soundWorklet.js?url&no-inline';
import { STABLE_MS, retryDelayMs, vncWsUrl } from './useVncSession.js';

// the bytes of a binary message before its Opus packet: the time of the packet
const TIMESTAMP_BYTES = 8;

/**
 * @typedef {'off'|'waiting'|'connecting'|'ready'|'playing'} SoundState
 *
 * - off: the user did not turn the sound on.
 * - waiting: on, but `reason` stops it, or a retry waits.
 * - connecting: the websocket opens.
 * - ready: the settings arrived, and the decoder gave no output yet.
 * - playing: the decoder gave output on this connection.
 */

/**
 * The sound of the VM of one console. Call it in an effect scope: it cleans up
 * when the scope stops.
 *
 * @param {object} options
 * @param {ReturnType<import('./useVncSession.js').useVncSession>} options.session
 * @param {import('vue').Ref<number>} options.volume 0 to 100
 * @param {typeof globalThis} [options.browser] where the websocket, WebCodecs
 *   and Web Audio classes come from
 */
export function useVncSound({ session, volume, browser = globalThis }) {
  /** Whether the user turned the sound on. */
  const on = ref(false);
  /** @type {import('vue').Ref<SoundState>} */
  const state = ref('off');
  const opus = ref(null);
  canDecodeOpus(browser).then((can) => (opus.value = can));

  /** Why the VM has no sound now, or null. */
  const reason = computed(() =>
    soundReason({
      secure: browser.isSecureContext,
      opus: opus.value,
      sessionState: session.state.value,
      sound: session.info.value?.sound,
    }),
  );

  // each connection and each close makes the events of older ones stale
  let generation = 0;
  let failures = 0;
  let retryTimer = null;
  let stableTimer = null;
  let socket = null;
  let decoder = null;
  let context = null;
  let gain = null;
  let player = null;

  function closeConnection() {
    generation += 1;
    clearTimeout(retryTimer);
    clearTimeout(stableTimer);
    socket?.close();
    socket = null;
    // a decoder that failed is closed, and close() then throws
    if (decoder && decoder.state !== 'closed') decoder.close();
    decoder = null;
  }

  function lost() {
    closeConnection();
    state.value = 'waiting';
    failures += 1;
    retryTimer = setTimeout(connect, retryDelayMs('fast', failures));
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
    state.value = 'playing';
    player?.port.postMessage({ left, right }, [left.buffer, right.buffer]);
  }

  function startDecoder({ codec, sampleRate, channels }) {
    const mine = generation;
    decoder = new browser.AudioDecoder({
      output: (audio) => (mine === generation ? play(audio) : audio.close()),
      error: () => mine === generation && lost(),
    });
    decoder.configure({ codec, sampleRate, numberOfChannels: channels });
    state.value = 'ready';
    stableTimer = setTimeout(() => (failures = 0), STABLE_MS);
  }

  function receive(data) {
    if (typeof data === 'string') return startDecoder(JSON.parse(data));
    // the server sends an empty message to keep a silent connection open
    if (!data.byteLength) return;
    decoder.decode(
      new browser.EncodedAudioChunk({
        type: 'key',
        timestamp: Number(new DataView(data).getBigUint64(0)),
        data: new Uint8Array(data, TIMESTAMP_BYTES),
      }),
    );
  }

  function connect() {
    closeConnection();
    const mine = generation;
    state.value = 'connecting';
    socket = markRaw(
      new browser.WebSocket(vncWsUrl(session.info.value.sound.websocket)),
    );
    socket.binaryType = 'arraybuffer';
    socket.onmessage = ({ data }) => {
      if (mine !== generation) return;
      try {
        receive(data);
      } catch (err) {
        console.warn('failed to read the sound of a VM', err);
        lost();
      }
    };
    socket.onclose = () => mine === generation && lost();
  }

  // The part before the await runs in the click, as browsers require. Without
  // a sound output, resume() and addModule() can stay pending.
  async function openOutput() {
    let mine = null;
    try {
      mine = new browser.AudioContext({
        sampleRate: 48_000,
        latencyHint: 'interactive',
      });
      context = mine;
      gain = mine.createGain();
      gain.gain.value = volume.value / 100;
      gain.connect(mine.destination);
      mine.resume().catch(() => {});
      await mine.audioWorklet.addModule(workletUrl);
      if (context !== mine) return;
      player = new browser.AudioWorkletNode(mine, 'phenix-vnc-sound', {
        numberOfInputs: 0,
        numberOfOutputs: 1,
        outputChannelCount: [2],
      });
      player.connect(gain);
    } catch (err) {
      if (context !== mine) return;
      console.warn('failed to start the sound output', err);
      turnOff();
      showError(
        'The browser could not start its sound output',
        'Reload the page, then turn the sound on again.',
      );
    }
  }

  function turnOff() {
    on.value = false;
    state.value = 'off';
    failures = 0;
    closeConnection();
    context?.close().catch(() => {});
    context = null;
    gain = null;
    player = null;
  }

  /** Turns the sound on or off. Call it in the handler of a user action. */
  function toggle() {
    if (on.value) return turnOff();
    if (reason.value) return;
    on.value = true;
    connect();
    openOutput();
  }

  // The sound follows the console: it stops with it, and comes back with it.
  watch(reason, (why) => {
    if (!on.value) return;
    if (why) {
      closeConnection();
      state.value = 'waiting';
    } else {
      failures = 0;
      connect();
    }
  });
  watch(volume, (value) => {
    if (gain) gain.gain.value = value / 100;
  });

  onScopeDispose(turnOff);

  return { on, state, reason, toggle, dispose: turnOff };
}
