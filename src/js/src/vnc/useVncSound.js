// Sound for one console pane: opens the VM's sound websocket, decodes the Opus
// packets with WebCodecs, hands the samples to the player in soundWorklet.js,
// and reconnects when the connection drops. On from the start, until the user
// turns it off or its output doesn't start. Off while it can't play here.
import { computed, markRaw, onScopeDispose, ref, watch } from 'vue';

import { showError } from '@/utils/errorNotif';
import { canDecodeOpus, cannotPlay, soundReason } from './soundSupport.js';
import workletUrl from './soundWorklet.js?url&no-inline';
import { STABLE_MS, retryDelayMs, vncWsUrl } from './useVncSession.js';

// a non-empty binary message starts with the timestamp of its Opus packet
const TIMESTAMP_BYTES = 8;
// the events after which a browser lets a page start its sound output:
// pointerdown only for a mouse, pointerup and touchend for a finger or a pen
const USER_ACTIONS = ['pointerdown', 'pointerup', 'touchend', 'keydown'];
/**
 * How long an output that doesn't run counts as starting, in milliseconds.
 * One that may play also runs only some 20 ms after its player loads.
 */
export const BLOCKED_AFTER_MS = 250;

/**
 * @typedef {'off'|'waiting'|'blocked'|'connecting'|'ready'|'playing'} SoundState
 *
 * - off: the user turned the sound off, its output didn't start, or it can't
 *   play here (cannotPlay).
 * - waiting: on, but `reason` stops it or a retry is pending.
 * - blocked: on, but the sound output doesn't run BLOCKED_AFTER_MS after its
 *   player loaded. Most browsers hold it back until the user clicks or
 *   presses a key in the page.
 * - connecting: the player is loading or the websocket is opening.
 * - ready: the settings arrived, but the decoder has no output yet.
 * - playing: the decoder gave output on this connection.
 */

/**
 * Plays the sound of one console's VM, from the start. Call it in an effect
 * scope: it cleans up when the scope stops.
 *
 * @param {object} options
 * @param {ReturnType<import('./useVncSession.js').useVncSession>} options.session
 * @param {import('vue').Ref<number>} options.volume 0 to 100
 * @param {typeof globalThis} [options.browser] where the WebSocket, WebCodecs
 *   and Web Audio classes come from
 */
export function useVncSound({ session, volume, browser = globalThis }) {
  // false once the user turned the sound off or its output didn't start
  const wanted = ref(true);
  /** @type {import('vue').Ref<SoundState>} */
  const state = ref('waiting');
  const opus = ref(null);
  canDecodeOpus(browser).then((can) => (opus.value = can));

  const support = () => ({
    secure: browser.isSecureContext,
    opus: opus.value,
    sessionState: session.state.value,
    sound: session.info.value?.sound,
  });
  /** Whether the sound is on: it plays, or it starts as soon as it can. */
  const on = computed(() => wanted.value && !cannotPlay(support()));
  /** Why the VM has no sound now, or null. */
  const reason = computed(() => soundReason(support()));

  // each connection and each close makes the events of older ones stale
  let generation = 0;
  let failures = 0;
  let retryTimer = null;
  let stableTimer = null;
  let blockedTimer = null;
  let socket = null;
  let decoder = null;
  let context = null;
  let gain = null;
  let player = null;

  function closeConnection() {
    generation += 1;
    clearTimeout(retryTimer);
    retryTimer = null;
    clearTimeout(stableTimer);
    socket?.close();
    socket = null;
    // a failed decoder is already closed, and close() would throw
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
    player.port.postMessage({ left, right }, [left.buffer, right.buffer]);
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

  const resume = () => context.resume().catch(() => {});

  // in the capture phase: the console keeps its keys from the page
  function resumeOnUserAction(wait) {
    for (const type of USER_ACTIONS) {
      if (wait) browser.addEventListener(type, resume, true);
      else browser.removeEventListener(type, resume, true);
    }
  }

  function stopBlockedTimer() {
    clearTimeout(blockedTimer);
    blockedTimer = null;
  }

  // Opens, keeps or closes the connection. It is open only while the output
  // runs: the player takes sound that comes to a stopped one for late sound.
  function follow() {
    const runs = context.state === 'running';
    resumeOnUserAction(!runs);
    // a new output doesn't run yet, so it isn't held back before the player
    const held = !reason.value && player && !runs;
    if (!held) stopBlockedTimer();
    if (reason.value || !runs || !player) {
      closeConnection();
      if (reason.value) state.value = 'waiting';
      else if (!held) state.value = 'connecting';
      else if (state.value !== 'blocked') {
        state.value = 'connecting';
        blockedTimer ??= setTimeout(() => {
          blockedTimer = null;
          state.value = 'blocked';
        }, BLOCKED_AFTER_MS);
      }
    } else if (!socket && !retryTimer) {
      failures = 0;
      connect();
    }
  }

  // After a click on a sound button, the part before the await runs in the
  // click. With no sound device, resume() and addModule() can stay pending.
  async function openOutput({ clicked = false } = {}) {
    let mine = null;
    try {
      mine = new browser.AudioContext({
        sampleRate: 48_000,
        latencyHint: 'interactive',
      });
      context = mine;
      mine.onstatechange = follow;
      gain = mine.createGain();
      gain.gain.value = volume.value / 100;
      gain.connect(mine.destination);
      resume();
      follow();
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
      if (clicked) {
        showError(
          'The browser could not start its sound output',
          'Reload the page to try again.',
        );
      }
      return;
    }
    follow();
  }

  function close() {
    state.value = 'off';
    failures = 0;
    closeConnection();
    stopBlockedTimer();
    resumeOnUserAction(false);
    if (context) {
      context.onstatechange = null;
      context.close().catch(() => {});
    }
    context = null;
    gain = null;
    player = null;
  }

  /** Turns the sound off, until toggle() turns it on again. */
  function turnOff() {
    wanted.value = false;
    close();
  }

  /** Turns the sound on or off. Call it in the handler of a user action. */
  function toggle() {
    if (on.value) return turnOff();
    if (reason.value) return;
    wanted.value = true;
    openOutput({ clicked: true });
  }

  /**
   * Starts a sound that the browser holds back. Call it in the handler of a
   * user action.
   */
  function start() {
    if (context && context.state !== 'running') resume();
  }

  // The sound follows the console: it starts, stops and comes back with it.
  watch(
    [on, reason],
    ([isOn, why]) => {
      if (!isOn) close();
      else if (context) follow();
      else if (why) state.value = 'waiting';
      else openOutput();
    },
    { immediate: true },
  );
  watch(volume, (value) => {
    if (gain) gain.gain.value = value / 100;
  });

  onScopeDispose(turnOff);

  return { on, state, reason, toggle, start, turnOff, dispose: turnOff };
}
