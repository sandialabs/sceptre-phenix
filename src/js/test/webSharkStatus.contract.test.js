// The state of a live capture on the WebShark page, from its watch events.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  RATE_WINDOW_MS,
  STALL_MS,
  growthRate,
  initialWatch,
  reduceWatch,
  spanText,
  watchSilent,
  watchState,
} from '@/utils/webSharkStatus.js';

const T0 = 1_000_000;
const HEARTBEAT = 15_000;

// the status after events, each [type, ms after T0, data]
function after(events) {
  return events.reduce(
    (status, [type, at, data]) =>
      reduceWatch(status, {
        type,
        now: T0 + at,
        data: data === undefined ? undefined : JSON.stringify(data),
        closed: data?.closed,
      }),
    initialWatch(T0),
  );
}

const init = (size = 100) => [
  'changed',
  0,
  { size, kind: 'init', interval: 1000, heartbeat: HEARTBEAT },
];

describe('watchState', () => {
  it.each([
    { when: 'nothing came yet', events: [], at: 5_000, want: 'connecting' },
    {
      when: 'the first event came',
      events: [init()],
      at: 1_000,
      want: 'following',
    },
    {
      when: 'it grew less than 30 s ago',
      events: [init(), ['changed', 20_000, { size: 200, kind: 'append' }]],
      at: 20_000 + STALL_MS - 1,
      want: 'following',
    },
    {
      when: 'it has not grown for 30 s and heartbeats come',
      events: [
        init(),
        ['changed', 1_000, { size: 200, kind: 'append' }],
        ['heartbeat', 15_000],
        ['heartbeat', 30_000],
      ],
      at: 1_000 + STALL_MS,
      want: 'stalled',
    },
    {
      when: 'it never grew in the 30 s since it opened',
      events: [init(), ['heartbeat', 15_000]],
      at: STALL_MS,
      want: 'stalled',
    },
    {
      when: 'no event came for twice the heartbeat period',
      events: [init(), ['heartbeat', 15_000]],
      at: 15_000 + 2 * HEARTBEAT + 1,
      want: 'reconnecting',
    },
    {
      when: 'the browser connects again after an error',
      events: [init(), ['error', 5_000, { closed: false }]],
      at: 5_000,
      want: 'reconnecting',
    },
    {
      when: 'the page opened the watch again',
      events: [init(), ['reopen', 31_000]],
      at: 31_000,
      want: 'reconnecting',
    },
    {
      when: 'the server said the capture ended',
      events: [init(), ['ended', 3_000, { size: 300, failed: false }]],
      at: 60_000,
      want: 'ended',
    },
    {
      when: 'the browser gave up on the connection',
      events: [init(), ['error', 3_000, { closed: true }]],
      at: 3_000,
      want: 'ended',
    },
  ])('is $want when $when', ({ events, at, want }) => {
    expect(watchState(after(events), T0 + at)).toBe(want);
  });

  it('does not wake an ended watch with later events', () => {
    const status = after([
      init(),
      ['ended', 1_000, { size: 100, failed: true }],
      ['changed', 2_000, { size: 900 }],
      ['heartbeat', 3_000],
      ['error', 4_000, { closed: false }],
      ['reopen', 5_000],
    ]);
    expect(watchState(status, T0 + 6_000)).toBe('ended');
    expect(status).toMatchObject({ size: 100, failed: true, phase: 'ended' });
  });

  it('keeps the interval and heartbeat the server gave, and the last size', () => {
    const status = after([
      init(),
      ['changed', 1_000, { size: 500, kind: 'append', interval: 2000 }],
      ['changed', 2_000, 'not json'],
    ]);
    expect(status).toMatchObject({
      size: 500,
      interval: 2000,
      heartbeat: HEARTBEAT,
      lastGrowthAt: T0 + 1_000,
    });
  });
});

describe('watchSilent', () => {
  it('needs the heartbeat period from the server', () => {
    const status = after([['heartbeat', 0]]);
    expect(watchSilent(status, T0 + 10 * HEARTBEAT)).toBe(false);
  });

  it('counts from the reopen, so it opens the watch again only once a period', () => {
    const status = after([init(), ['reopen', 40_000]]);
    expect(watchSilent(status, T0 + 40_000 + 2 * HEARTBEAT)).toBe(false);
    expect(watchSilent(status, T0 + 40_000 + 2 * HEARTBEAT + 1)).toBe(true);
  });
});

describe('growthRate', () => {
  it('is null until the samples cover a second', () => {
    expect(growthRate([], T0)).toBe(null);
    expect(growthRate([{ t: T0, size: 10 }], T0 + 999)).toBe(null);
  });

  it('is the growth since the first sample when the watch is new', () => {
    const status = after([
      init(1000),
      ['changed', 2_000, { size: 5000, kind: 'append' }],
    ]);
    expect(growthRate(status.samples, T0 + 4_000)).toBe(1000);
  });

  it('is the mean over the window, from the size at its start', () => {
    const status = after([
      init(0),
      ['changed', 10_000, { size: 10_000, kind: 'append' }],
      ['changed', 50_000, { size: 40_000, kind: 'append' }],
    ]);
    // at 60 s the window starts at 30 s, when the size was 10 000
    expect(growthRate(status.samples, T0 + 60_000)).toBe(1000);
    // a long quiet time brings it to 0
    expect(growthRate(status.samples, T0 + 50_000 + RATE_WINDOW_MS)).toBe(0);
  });

  it('keeps only the samples the window needs, oldest first', () => {
    fc.assert(
      fc.property(
        fc.array(fc.tuple(fc.integer({ min: 1, max: 20_000 }), fc.nat(1e6)), {
          maxLength: 60,
        }),
        (steps) => {
          let at = 0;
          let size = 24;
          const status = after([
            init(size),
            ...steps.map(([gap, grow]) => {
              at += gap;
              size += grow;
              return ['changed', at, { size, kind: 'append' }];
            }),
          ]);
          const { samples } = status;
          const start = samples[samples.length - 1].t - RATE_WINDOW_MS;
          expect(samples.filter((s) => s.t <= start).length).toBeLessThan(2);
          for (let i = 1; i < samples.length; i++) {
            expect(samples[i].t).toBeGreaterThan(samples[i - 1].t);
            expect(samples[i].size).toBeGreaterThan(samples[i - 1].size);
          }
          expect(growthRate(samples, T0 + at) ?? 0).toBeGreaterThanOrEqual(0);
        },
      ),
      { numRuns: 100 },
    );
  });
});

it.each([
  [0, '0 s'],
  [59_999, '59 s'],
  [60_000, '1 min'],
  [3_599_999, '59 min'],
  [7_200_000, '2 h'],
  [-5, '0 s'],
])('spanText(%i) is %s', (ms, want) => {
  expect(spanText(ms)).toBe(want);
});
