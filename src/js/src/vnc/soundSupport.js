// Whether the console can play the sound of a VM, and the text of its sound
// controls.

/**
 * Whether the browser can decode Opus with WebCodecs and play it from an
 * AudioWorklet. Browsers only have these classes in a secure context.
 *
 * @param {typeof globalThis} [browser] where the classes come from
 * @returns {Promise<boolean>}
 */
export async function canDecodeOpus(browser = globalThis) {
  if (!browser.AudioWorkletNode || !browser.AudioDecoder) return false;
  try {
    const { supported } = await browser.AudioDecoder.isConfigSupported({
      codec: 'opus',
      sampleRate: 48_000,
      numberOfChannels: 2,
    });
    return supported === true;
  } catch {
    return false;
  }
}

/**
 * Why the VM has no sound in this console, or null.
 *
 * @param {object} options
 * @param {boolean} options.secure the page is in a secure context
 * @param {boolean|null} options.opus the canDecodeOpus result, null before it
 * @param {string} options.sessionState the state of useVncSession
 * @param {{ reason: string }} [options.sound] `sound` of the session JSON
 * @returns {string|null}
 */
export function soundReason({ secure, opus, sessionState, sound }) {
  if (!secure) return 'Sound needs HTTPS. Open phēnix at an https address.';
  if (opus === null) return 'Checking if this browser can play sound.';
  if (!opus) {
    return 'This browser cannot play the sound of a VM, because it cannot decode Opus with WebCodecs.';
  }
  if (sessionState !== 'connected') return 'The console is not connected.';
  switch (sound?.reason) {
    case '':
      return null;
    case 'noDevice':
      return 'This VM has no sound device. Set sound in the topology, for example to hda, and create the experiment again with Sound not set to Off.';
    case 'oldMinimega':
      return 'This minimega cannot give a VM a sound device. Update minimega.';
    default:
      return 'phēnix could not ask minimega for the sound device of this VM. Reload the page to ask again.';
  }
}

/**
 * Whether this console can't play the sound of the VM at all, so that it turns
 * off. True on a page that isn't secure and in a browser that can't decode
 * Opus, whatever the console does. Else false while the Opus check runs and
 * while the console isn't connected: the sound can still come.
 *
 * @param {Parameters<typeof soundReason>[0]} options as for soundReason
 * @returns {boolean}
 */
export function cannotPlay({ secure, opus, sessionState, sound }) {
  if (!secure || opus === false) return true;
  return opus !== null && sessionState === 'connected' && sound?.reason !== '';
}

const STATE_TEXT = {
  off: 'Off',
  waiting: 'The sound connection was lost. Connecting again.',
  blocked: 'On. Click or press a key in this page to start the sound.',
  connecting: 'Connecting',
  ready: 'On. No sound from the VM yet.',
  playing: 'Playing',
};

/**
 * The icon of the buttons for the sound of a pane.
 *
 * @param {{ on: boolean, blocked?: boolean }} sound blocked: the browser
 *   holds it back
 */
export function soundIcon({ on, blocked }) {
  if (blocked) return 'volume-off';
  return on ? 'volume-high' : 'volume-xmark';
}

/**
 * What the Sound panel says about the sound of a pane.
 *
 * @param {{ state: import('./useVncSound.js').SoundState,
 *   reason: string|null }} sound
 */
export function soundStateText({ state, reason }) {
  const stopped = state === 'off' || state === 'waiting';
  return (stopped && reason) || STATE_TEXT[state];
}
