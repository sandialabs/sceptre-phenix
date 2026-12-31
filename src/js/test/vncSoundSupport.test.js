// @vitest-environment node
// Whether the console page can play a VM's sound, the reason its controls give
// when it can't, and which reasons turn it off.
import { describe, expect, it } from 'vitest';

import {
  canDecodeOpus,
  cannotPlay,
  soundReason,
  soundStateText,
} from '@/vnc/soundSupport.js';
import { fakeBrowser } from './helpers/fakeSound.js';

const HDA = { device: 'hda', reason: '', websocket: 'ws' };
const none = (reason) => ({ device: '', reason, websocket: 'ws' });

// everything in order for a VM that has sound
const CAN = {
  secure: true,
  opus: true,
  sessionState: 'connected',
  sound: HDA,
};

describe('the reason that a VM has no sound', () => {
  it('is null when the browser, the console and the VM can play it', () => {
    expect(soundReason(CAN)).toBeNull();
  });

  // Each row also has every problem of the rows after it: the first one counts.
  const problems = [
    [{ secure: false }, 'Sound needs HTTPS. Open phēnix at an https address.'],
    [{ opus: null }, 'Checking if this browser can play sound.'],
    [
      { opus: false },
      'This browser cannot play the sound of a VM, because it cannot decode Opus with WebCodecs.',
    ],
    [{ sessionState: 'waiting' }, 'The console is not connected.'],
    [
      { sound: none('noDevice') },
      'This VM has no sound device. Set sound in the topology, for example to hda, and create the experiment again with Sound not set to Off.',
    ],
  ];
  it.each(problems.map((row, i) => [i, ...row]))(
    'gives problem %i, %o, before the ones after it',
    (i, problem, text) => {
      const later = Object.assign(
        {},
        ...problems.map(([change]) => change).slice(i),
      );
      expect(soundReason({ ...CAN, ...problem })).toBe(text);
      expect(soundReason({ ...CAN, ...later, ...problem })).toBe(text);
    },
  );

  const UNKNOWN =
    'phēnix could not ask minimega for the sound device of this VM. Reload the page to ask again.';
  it.each([
    [
      none('oldMinimega'),
      'This minimega cannot give a VM a sound device. Update minimega.',
    ],
    [none('unknown'), UNKNOWN],
    [none('newReason'), UNKNOWN],
    [undefined, UNKNOWN],
  ])('for the session member %o tells "%s"', (sound, text) => {
    expect(soundReason({ ...CAN, sound })).toBe(text);
  });
});

describe('cannotPlay', () => {
  it.each([
    ['the page is not secure', { secure: false }],
    [
      'the page is not secure, before the Opus check',
      { secure: false, opus: null },
    ],
    ['the browser cannot decode Opus', { opus: false }],
    [
      'the browser cannot decode Opus, while the console connects',
      { opus: false, sessionState: 'connecting' },
    ],
    ['the VM has no sound device', { sound: none('noDevice') }],
    ['minimega is old', { sound: none('oldMinimega') }],
    ['minimega did not answer', { sound: none('unknown') }],
    ['the session has no sound member', { sound: undefined }],
  ])('is true when %s', (_, change) => {
    expect(cannotPlay({ ...CAN, ...change })).toBe(true);
  });

  // a VM with no sound device, whose session JSON may be an old one
  const NO_DEVICE = { ...CAN, sound: none('noDevice') };
  it.each([
    ['the VM can play', CAN],
    ['the Opus check runs', { ...NO_DEVICE, opus: null }],
    ['the console connects', { ...NO_DEVICE, sessionState: 'connecting' }],
    ['the console waits', { ...NO_DEVICE, sessionState: 'waiting' }],
  ])('is false while %s', (_, options) => {
    expect(cannotPlay(options)).toBe(false);
  });
});

describe('the state text', () => {
  it.each([
    ['off', 'Off'],
    ['waiting', 'The sound connection was lost. Connecting again.'],
  ])(
    'while the state is %s is the reason, or "%s" without one',
    (state, text) => {
      expect(soundStateText({ state, reason: 'why' })).toBe('why');
      expect(soundStateText({ state, reason: null })).toBe(text);
    },
  );

  it.each([
    ['blocked', 'On. Click or press a key in this page to start the sound.'],
    ['connecting', 'Connecting'],
    ['ready', 'On. No sound from the VM yet.'],
    ['playing', 'Playing'],
  ])('while the state is %s is "%s", also with a reason', (state, text) => {
    expect(soundStateText({ state, reason: null })).toBe(text);
    expect(soundStateText({ state, reason: 'why' })).toBe(text);
  });
});

describe('canDecodeOpus', () => {
  it('asks the browser for stereo Opus at 48 kHz', async () => {
    const asked = [];
    const browser = fakeBrowser({
      isConfigSupported: async (config) => {
        asked.push(config);
        return { supported: true };
      },
    });
    expect(await canDecodeOpus(browser)).toBe(true);
    expect(asked).toEqual([
      { codec: 'opus', sampleRate: 48000, numberOfChannels: 2 },
    ]);
  });

  it.each([
    ['has no AudioDecoder', { AudioDecoder: undefined }],
    ['has no AudioWorkletNode', { AudioWorkletNode: undefined }],
    [
      'does not support the format',
      fakeBrowser({ isConfigSupported: async () => ({ supported: false }) }),
    ],
    [
      'refuses the question',
      fakeBrowser({
        isConfigSupported: async () => {
          throw new TypeError('bad config');
        },
      }),
    ],
  ])('is false in a browser that %s', async (_, change) => {
    expect(await canDecodeOpus({ ...fakeBrowser(), ...change })).toBe(false);
  });
});
