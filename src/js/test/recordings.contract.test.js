// What the pages show for the VNC recordings and replays of the server
// (recordings/recordings.js): the active rows, what a VM records, and texts.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  RECORDING_TYPES,
  clockText,
  elapsedAt,
  isActiveRecording,
  isKeyboardFile,
  isScreenFile,
  playbackName,
  playerHref,
  recordingSummary,
  recordingToast,
  remainingAt,
  sessionRecordings,
  sizeLimitText,
  statusText,
  statusType,
  typeText,
  typesText,
} from '@/recordings/recordings.js';

const BOTH = ['screen', 'keyboard'];
const EARLY = '2026-09-29T15:30:12Z';
const LATE = '2026-09-29T16:00:00Z';

// a row of the server's list
const row = (type, state, fields = {}) => ({
  type,
  state,
  started: '',
  ...fields,
});

describe('the state of a recording', () => {
  it.each([
    ['recording', true, 'Recording', 'is-success'],
    ['paused', true, 'Paused', 'is-info'],
    ['full', false, 'Full', 'is-warning'],
    ['stopped', false, 'Stopped', null],
  ])('%s: active %s, shown as %s in %s', (state, active, text, type) => {
    const recording = row('screen', state);
    expect(isActiveRecording(recording)).toBe(active);
    expect(statusText(recording)).toBe(text);
    expect(statusType(recording)).toBe(type);
  });
});

describe('the files to play and to replay', () => {
  it.each([
    ['recordings/web-20260929-153012.fb', true, false],
    ['recordings/web-20260929-153012.kb', false, true],
    ['recordings/old/web.kb', false, true],
    ['recordings/mm_vnc_1.kb', false, false],
    ['recordings/old/mm_vnc_1.kb', false, false],
    ['recordings/mm_vnc_1/web.kb', false, true],
    ['recordings/web.pcap', false, false],
    ['recordings/web.fb.txt', false, false],
    ['web.fb', false, false],
    ['web.kb', false, false],
    ['old/recordings/web.fb', false, false],
    ['old/recordings/web.kb', false, false],
    ['', false, false],
  ])('%j: a screen file %s, a keyboard file %s', (path, screen, keyboard) => {
    expect(isScreenFile(path)).toBe(screen);
    expect(isKeyboardFile(path)).toBe(keyboard);
  });
});

describe('recordingSummary', () => {
  const nothing = {
    types: [],
    paused: false,
    anyPaused: false,
    elapsedSeconds: null,
    started: '',
  };

  it.each([
    ['no rows', [], nothing],
    [
      'only full and stopped rows',
      [
        row('screen', 'full', { started: EARLY, elapsedSeconds: 9 }),
        row('keyboard', 'stopped', { started: EARLY }),
      ],
      nothing,
    ],
    [
      'both types',
      [
        row('keyboard', 'recording', { started: LATE, elapsedSeconds: 5 }),
        row('screen', 'recording', { started: EARLY, elapsedSeconds: 70 }),
      ],
      { ...nothing, types: BOTH, elapsedSeconds: 70, started: EARLY },
    ],
    [
      'one of two paused',
      [
        row('screen', 'paused', { started: EARLY, elapsedSeconds: 90 }),
        row('keyboard', 'recording', { started: EARLY, elapsedSeconds: 0 }),
      ],
      {
        types: BOTH,
        paused: false,
        anyPaused: true,
        elapsedSeconds: 0,
        started: EARLY,
      },
    ],
    [
      'each one paused',
      [row('screen', 'paused'), row('keyboard', 'paused', { started: LATE })],
      {
        types: BOTH,
        paused: true,
        anyPaused: true,
        elapsedSeconds: null,
        started: LATE,
      },
    ],
    [
      'a recording with no elapsed time',
      [row('keyboard', 'recording')],
      { ...nothing, types: ['keyboard'] },
    ],
  ])('sums up %s', (_, rows, want) => {
    expect(recordingSummary(rows)).toEqual(want);
  });

  const rowArb = (...states) =>
    fc.record(
      {
        type: fc.constantFrom(...RECORDING_TYPES),
        state: fc.constantFrom(...states),
        started: fc.constantFrom('', EARLY, LATE),
        elapsedSeconds: fc.nat(10_000),
      },
      { requiredKeys: ['type', 'state', 'started'] },
    );

  it('never changes for a full or stopped row', () => {
    fc.assert(
      fc.property(
        fc.array(rowArb('recording', 'paused'), { maxLength: 4 }),
        fc.array(rowArb('full', 'stopped'), { minLength: 1, maxLength: 4 }),
        fc.nat(4),
        (active, ended, at) => {
          const mixed = active.toSpliced(at, 0, ...ended);
          expect(recordingSummary(mixed)).toEqual(recordingSummary(active));
        },
      ),
    );
  });
});

describe('sessionRecordings', () => {
  it.each([
    ['null', null, null],
    ['undefined', undefined, null],
    ['no recording', [], []],
    [
      'a running and a paused recording',
      [
        { type: 'screen', paused: false, elapsedSeconds: 12 },
        { type: 'keyboard', paused: true },
      ],
      [
        row('screen', 'recording', { elapsedSeconds: 12 }),
        row('keyboard', 'paused'),
      ],
    ],
  ])('reads %s', (_, list, want) => {
    expect(sessionRecordings(list)).toEqual(want);
  });
});

describe('the names of the types', () => {
  it.each([
    ['screen', 'Screen'],
    ['keyboard', 'Keyboard'],
  ])('writes %s as %s', (type, want) => {
    expect(typeText(type)).toBe(want);
  });

  it.each([
    [BOTH, 'the screen and the keyboard'],
    [['keyboard', 'screen'], 'the screen and the keyboard'],
    [['screen'], 'the screen'],
    [['keyboard'], 'the keyboard'],
  ])('writes %j as %s', (types, want) => {
    expect(typesText(types)).toBe(want);
  });
});

describe('the times', () => {
  // [seconds, ms since the read, elapsed, remaining]
  it.each([
    [100, 0, 100, 100],
    [100, 999, 100, 100],
    [100, 1000, 101, 99],
    [100, 2500, 102, 98],
    [100, 200_000, 300, 0],
    // a browser clock that was set back
    [100, -5000, 100, 100],
  ])('%d s read %d ms ago: %d s elapsed, %d s left', (s, ms, up, left) => {
    const readAt = 1_790_000_000_000;
    expect(elapsedAt(s, readAt, readAt + ms)).toBe(up);
    expect(remainingAt(s, readAt, readAt + ms)).toBe(left);
  });

  it.each([
    [0, '00:00'],
    [133, '02:13'],
    [3599, '59:59'],
    [3600, '1:00:00'],
    [3733, '1:02:13'],
    [360_000, '100:00:00'],
  ])('writes %d s as %s', (seconds, want) => {
    expect(clockText(seconds)).toBe(want);
  });

  it('writes a clock that reads back to the same seconds', () => {
    fc.assert(
      fc.property(fc.nat(1_000_000), (seconds) => {
        const text = clockText(seconds);
        expect(text).toMatch(/^(?:[1-9]\d*:)?[0-5]\d:[0-5]\d$/);
        const back = text.split(':').reduce((sum, n) => sum * 60 + +n, 0);
        expect(back).toBe(seconds);
      }),
    );
  });
});

describe('recordingToast', () => {
  it.each([
    ['start', BOTH, 'Recording the screen and the keyboard of web.'],
    ['start', ['screen'], 'Recording the screen of web.'],
    ['start', ['keyboard'], 'Recording the keyboard of web.'],
    ['found', BOTH, 'web is being recorded: screen and keyboard.'],
    ['found', ['screen'], 'web is being recorded: screen.'],
    ['found', ['keyboard'], 'web is being recorded: keyboard.'],
    ['resume', BOTH, 'Resuming the recording of web.'],
    ['resume', ['screen'], 'Resuming the screen recording of web.'],
    ['resume', ['keyboard'], 'Resuming the keyboard recording of web.'],
    ['stop', BOTH, 'Stopped the recording of web.'],
    ['stop', ['screen'], 'Stopped the screen recording of web.'],
    ['stop', ['keyboard'], 'Stopped the keyboard recording of web.'],
    ['pause', BOTH, ''],
    ['', ['screen'], ''],
  ])('%s of %j: %j', (event, types, want) => {
    expect(recordingToast(event, 'web', types)).toBe(want);
    expect(recordingToast(event, 'web', types.toReversed())).toBe(want);
  });
});

it.each([
  ['recordings/web-20260929-153012.kb', 'web-20260929-153012.kb'],
  ['recordings/old/web.kb', 'web.kb'],
  ['', 'a file outside the experiment'],
])('names the replay of %j as %s', (path, want) => {
  expect(playbackName({ path })).toBe(want);
});

it.each([
  [10240, '10 GiB'],
  [512, '512 MiB'],
  [1536, '1.5 GiB'],
  [1, '1 MiB'],
])('writes a limit of %d MiB as %s', (mib, want) => {
  expect(sizeLimitText(mib)).toBe(want);
});

describe('playerHref', () => {
  it('links the player with the experiment and the path encoded', () => {
    expect(playerHref('demo', 'recordings/web-20260929-153012.fb')).toBe(
      '/recording?exp=demo&path=recordings%2Fweb-20260929-153012.fb',
    );
  });

  it('reads back to any experiment and path', () => {
    const anyName = fc.string({ unit: 'grapheme', maxLength: 12 });
    fc.assert(
      fc.property(anyName, anyName, (exp, path) => {
        const [page, query, ...rest] = playerHref(exp, path).split('?');
        expect(rest).toEqual([]);
        expect(page).toBe('/recording');
        expect([...new URLSearchParams(query)]).toEqual([
          ['exp', exp],
          ['path', path],
        ]);
      }),
      { examples: [['a&b=c#d%e f', 'recordings/a+b?c.fb']] },
    );
  });
});
