// @vitest-environment node
// The clock of the recording player, on files that are not compressed: a
// TransformStream has the queue rules of the browsers and needs no real time.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { FbReader } from '@/recordings/fbStream.js';
import { Player } from '@/recordings/player.js';
import {
  blocks,
  chunk,
  joined,
  rawRect,
  sizeRect,
  update,
} from './helpers/fbFile.js';

const RED = [255, 0, 0];
const GREEN = [0, 255, 0];
const BLACK = [0, 0, 0];

const stubStream = (transformer) =>
  vi.stubGlobal(
    'DecompressionStream',
    class {
      constructor() {
        return new TransformStream(transformer);
      }
    },
  );

// a file of [time in ms, message], in order
function fileOf(...messages) {
  let last = 0;
  return joined(
    ...messages.map(([time, message]) => {
      const bytes = chunk(time - last, message);
      last = time;
      return bytes;
    }),
  );
}

const box = (x, y, w, h, color = RED) => update(rawRect(x, y, w, h, color));
const FIRST = box(0, 0, 8, 8, BLACK);
const MARKER = update();

// `count` dots that go on one after the other, `every` ms apart
const dots = (count, every) =>
  Array.from({ length: count }, (_, i) => [
    (i + 1) * every,
    box(i % 8, Math.floor(i / 8) % 8, 1, 1, i % 128 < 64 ? RED : GREEN),
  ]);

// The player and its gunzip wait for a task now and then, and in a run of the
// fake timers such a wait takes 1 ms.
const TASKS = 5;

const advance = (ms) => vi.advanceTimersByTimeAsync(ms);

// A page with a player of `file`: the bytes, or a function that opens it. It
// draws each frame at once, unless `draws` is false.
function pageOf(file, { draws = true } = {}) {
  const started = performance.now();
  const page = { frames: [], statuses: [], transfers: [], opened: 0 };
  page.player = new Player({
    open(signal) {
      page.opened++;
      return typeof file === 'function'
        ? file(page.opened, signal)
        : blocks(file);
    },
    post({ type, ...message }, transfer) {
      const at = Math.round(performance.now() - started);
      if (type === 'status') {
        page.statuses.push({ at, ...message });
        return;
      }
      page.frames.push({ at, ...message });
      page.transfers.push(transfer);
      if (draws) queueMicrotask(() => page.player.drawn());
    },
  });
  page.status = () => page.statuses.at(-1);
  // when each frame came, in real ms
  page.times = () => page.frames.map(({ at }) => at);
  return page;
}

async function started(file, options) {
  const page = pageOf(file, options);
  page.player.start();
  await advance(0);
  return page;
}

const boxOf = ({ x, y, w, h }) => [x, y, w, h];

beforeEach(() => {
  vi.useFakeTimers();
  stubStream();
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('the first screen', () => {
  const file = fileOf([3000, FIRST], [3400, box(0, 0, 1, 1)]);

  it('shows at once, and the clock starts at its time', async () => {
    const page = await started(file);
    expect(page.statuses[0]).toMatchObject({ state: 'loading', time: 0 });
    expect(page.frames).toMatchObject([
      { at: 0, width: 8, height: 8, x: 0, y: 0, w: 8, h: 8 },
    ]);
    expect(page.status()).toMatchObject({ state: 'playing', time: 3000 });
    await advance(399);
    expect(page.times()).toEqual([0]);
    await advance(1);
    expect(page.times()).toEqual([0, 400]);
  });

  it('shows when the user paused before it', async () => {
    const page = pageOf(file);
    page.player.start();
    page.player.pause();
    expect(page.status()).toMatchObject({ state: 'loading', playing: false });
    await advance(5000);
    expect(page.times()).toEqual([0]);
    expect(page.status()).toMatchObject({ state: 'paused', time: 3000 });
  });
});

describe('the clock', () => {
  const file = fileOf(
    [0, FIRST],
    [1000, box(0, 0, 1, 1)],
    [3000, box(1, 0, 1, 1)],
    [3500, MARKER],
  );

  it('plays at 1×, and changes the speed in the middle of a wait', async () => {
    const page = pageOf(file);
    page.player.setSkipIdle(false);
    page.player.start();
    await advance(500);
    page.player.setSpeed(2);
    expect(page.status()).toMatchObject({ state: 'playing', time: 500 });
    await advance(249);
    expect(page.times()).toEqual([0]);
    await advance(1);
    expect(page.times()).toEqual([0, 750]);
    await advance(1000);
    expect(page.times()).toEqual([0, 750, 1750]);
  });

  it('stops in a pause, also when the speed changes', async () => {
    const page = await started(file);
    await advance(400);
    page.player.pause();
    expect(page.status()).toMatchObject({ state: 'paused', time: 400 });
    page.player.setSpeed(4);
    await advance(10000);
    expect(page.times()).toEqual([0]);
    expect(page.status()).toMatchObject({ state: 'paused', time: 400 });
    page.player.play();
    await advance(149);
    expect(page.times()).toEqual([0]);
    await advance(1);
    expect(page.times()).toEqual([0, 10550]);
  });

  it('posts a status at most each 250 ms', async () => {
    const page = await started(
      fileOf([0, FIRST], ...dots(100, 10), [1000, MARKER]),
    );
    page.statuses.length = 0;
    await advance(999);
    const { length } = page.statuses;
    expect(length).toBeGreaterThanOrEqual(3);
    for (let i = 1; i < length; i++)
      expect(
        page.statuses[i].at - page.statuses[i - 1].at,
      ).toBeGreaterThanOrEqual(250);
    expect(page.statuses.map(({ time }) => time)).toEqual(
      page.statuses.map(({ at }) => at),
    );
  });

  // The file stops after the first update until `wait` ms.
  const slow = (wait) => {
    const file = fileOf(
      [0, FIRST],
      [1000, box(0, 0, 1, 1)],
      [1200, box(1, 0, 1, 1)],
    );
    const { length } = file;
    const at = chunk(0, FIRST).length;
    return async function* () {
      yield { bytes: file.slice(0, at), length };
      await new Promise((resolve) => setTimeout(resolve, wait));
      yield { bytes: file.slice(at), length };
    };
  };

  it('does not rush after the server was slow', async () => {
    const page = await started(slow(3000));
    await advance(4000);
    expect(page.times()).toEqual([0, 3000, 3200]);
    expect(page.status()).toMatchObject({ state: 'ended', time: 1200 });
  });

  it('catches up when an update is late by 500 ms or less', async () => {
    const page = await started(slow(1400));
    await advance(4000);
    expect(page.times()).toHaveLength(3);
    expect(page.times()[1]).toBe(1400);
    expect(page.times()[2]).toBeLessThan(1400 + TASKS);
  });
});

describe('skip idle', () => {
  const gap = fileOf(
    [0, FIRST],
    [10000, box(0, 0, 1, 1)],
    [10500, box(1, 0, 1, 1)],
  );

  it.each([
    [true, [0, 2000, 2500]],
    [false, [0, 10000, 10500]],
  ])('%j with a gap of 10 s', async (on, times) => {
    const page = pageOf(gap);
    page.player.setSkipIdle(on);
    page.player.start();
    await advance(11000);
    expect(page.times()).toEqual(times);
    expect(page.status()).toMatchObject({ state: 'ended', time: 10500 });
  });

  it('jumps when the user turns it on in the gap', async () => {
    const page = pageOf(gap);
    page.player.setSkipIdle(false);
    page.player.start();
    await advance(6000);
    page.player.setSkipIdle(true);
    await advance(0);
    expect(page.times()).toEqual([0, 6000]);
  });

  const each = (every, message) =>
    Array.from({ length: Math.floor(9900 / every) }, (_, i) => [
      (i + 1) * every,
      message(i),
    ]);
  const blink = (i) => box(2, 2, 2, 1, i % 2 ? BLACK : RED);
  const DONE = [10000, box(7, 7, 1, 1, GREEN)];
  const isDone = ({ x, y }) => x === 7 && y === 7;

  // The cursor counts as activity for its first two changes, at 0.5 and 1 s.
  it.each([
    ['equal full frames', each(100, () => FIRST), 2000],
    ['a cursor that blinks', each(500, blink), 3000],
    [
      'a cursor that blinks between equal full frames',
      each(500, blink).flatMap(([time, message]) => [
        [time, message],
        [time + 100, update()],
      ]),
      3000,
    ],
    ['typed text', each(500, (i) => box(i % 8, i >> 3, 1, 1)), 10000],
    [
      'a box that gets new colors',
      each(500, (i) => box(2, 2, 2, 1, [i + 1, 0, 0])),
      10000,
    ],
  ])('10 s of %s', async (_, updates, shown) => {
    const page = await started(fileOf([0, FIRST], ...updates, DONE));
    await advance(11000);
    const [done, ...more] = page.frames.filter(isDone);
    expect(more).toEqual([]);
    expect(done.at).toBeGreaterThanOrEqual(shown);
    expect(done.at).toBeLessThan(shown + TASKS);
  });

  it('jumps over a cursor of a text console that blinks', async () => {
    const cursor = (i) => box(0, 0, 9, 16, i % 2 ? BLACK : RED);
    const page = await started(
      fileOf([0, box(0, 0, 16, 16, BLACK)], ...each(500, cursor), [
        10000,
        box(15, 15, 1, 1, GREEN),
      ]),
    );
    await advance(3000 + TASKS);
    expect(page.status()).toMatchObject({ state: 'ended', time: 10000 });
  });

  it('takes a large box that blinks as activity', async () => {
    const large = (i) => box(0, 0, 33, 32, i % 2 ? BLACK : RED);
    const page = await started(
      fileOf([0, box(0, 0, 40, 40, BLACK)], ...each(500, large), [
        10000,
        FIRST,
      ]),
    );
    await advance(9000);
    expect(page.status().time).toBeLessThanOrEqual(9000);
  });
});

describe('a seek', () => {
  const file = fileOf([0, FIRST], ...dots(100, 100), [12000, MARKER]);

  // opens a file whose second half comes 1000 ms after the first
  const inHalves = (bytes) => {
    const { length } = bytes;
    const half = Math.ceil(length / 2);
    return async function* () {
      yield { bytes: bytes.slice(0, half), length };
      await new Promise((resolve) => setTimeout(resolve, 1000));
      yield { bytes: bytes.slice(half), length };
    };
  };

  it('goes forward with one frame, to the exact time', async () => {
    const page = await started(file);
    page.player.pause();
    page.player.seek({ time: 2550 });
    await advance(0);
    expect(page.frames).toHaveLength(2);
    expect(boxOf(page.frames[1])).toEqual([0, 0, 8, 4]);
    expect(page.status()).toMatchObject({ state: 'paused', time: 2550 });
    page.player.play();
    await advance(49);
    expect(page.frames).toHaveLength(2);
    await advance(1);
    expect(page.frames).toHaveLength(3);
    expect(page.opened).toBe(1);
  });

  it('goes to a part of the file, at the time of its last update', async () => {
    const page = await started(file);
    page.player.pause();
    page.player.seek({ fraction: 0.5 });
    await advance(0);
    const { position, time, state } = page.status();
    expect(state).toBe('paused');
    expect(position).toBeGreaterThanOrEqual(0.5);
    expect(position).toBeLessThan(0.52);
    expect(time % 100).toBe(0);
    expect(time).toBeGreaterThan(4500);
    expect(time).toBeLessThan(5500);
  });

  it('goes back to a part of the file', async () => {
    const page = await started(file);
    await advance(8050);
    page.player.pause();
    page.player.seek({ fraction: 0.2 });
    await advance(0);
    expect(page.opened).toBe(2);
    const { position, state } = page.status();
    expect(state).toBe('paused');
    expect(position).toBeGreaterThanOrEqual(0.2);
    expect(position).toBeLessThan(0.22);
  });

  it('goes back from the start of the file, one time for two steps', async () => {
    const page = await started(file);
    await advance(8050);
    page.player.pause();
    const { length } = page.frames;
    page.player.step(-3000);
    page.player.step(-3000);
    await advance(0);
    expect(page.opened).toBe(2);
    expect(page.frames).toHaveLength(length + 1);
    expect(boxOf(page.frames.at(-1))).toEqual([0, 0, 8, 8]);
    expect(page.status()).toMatchObject({ state: 'paused', time: 2050 });
    page.player.step(-1000);
    await advance(0);
    expect(page.opened).toBe(3);
    expect(page.status()).toMatchObject({ state: 'paused', time: 1050 });
  });

  it.each([
    [[1000], 10000],
    [[1000, -2000], 8000],
  ])('by fraction takes the steps %j from its target', async (steps, time) => {
    const page = await started(inHalves(file));
    page.player.pause();
    page.player.seek({ fraction: 0.9 });
    await advance(0);
    for (const ms of steps) page.player.step(ms);
    await advance(2000 + TASKS);
    expect(page.status()).toMatchObject({ state: 'paused', time });
  });

  it('to the end of the file takes a step back from there', async () => {
    const page = await started(inHalves(fileOf([0, FIRST], ...dots(100, 200))));
    page.player.pause();
    page.player.seek({ fraction: 1 });
    await advance(0);
    page.player.step(-5000);
    await advance(2000 + TASKS);
    expect(page.status()).toMatchObject({ state: 'playing', time: 15000 });
  });

  it('by fraction shows how far it is', async () => {
    const page = await started(inHalves(file));
    page.player.pause();
    page.player.seek({ fraction: 0.9 });
    await advance(250);
    const { progress, state } = page.status();
    expect(state).toBe('seeking');
    expect(progress).toBeGreaterThan(0.4);
    expect(progress).toBeLessThan(0.7);
  });

  it('ends when the target is after the end', async () => {
    const page = await started(file);
    page.player.pause();
    page.player.seek({ time: 60000 });
    await advance(TASKS);
    expect(page.frames).toHaveLength(2);
    expect(page.status()).toMatchObject({ state: 'ended', time: 12000 });
  });

  it('goes back from an update that is not complete', async () => {
    const slow = fileOf(
      [0, FIRST],
      [1000, box(0, 0, 1, 1)],
      [5000, box(0, 0, 8, 8, GREEN)],
    );
    const { length } = slow;
    const page = await started(async function* () {
      yield { bytes: slow.slice(0, -40), length };
      await new Promise((resolve) => setTimeout(resolve, 5000));
      yield { bytes: slow.slice(-40), length };
    });
    await advance(3100);
    page.player.pause();
    expect(page.status().time).toBe(5100);
    page.player.step(-2000);
    await advance(10000);
    expect(page.opened).toBe(2);
    expect(page.status()).toMatchObject({ state: 'paused', time: 3100 });
    const { pixels } = page.frames.at(-1);
    expect([...new Uint8Array(pixels, 0, 8)]).toEqual([
      ...RED,
      255,
      0,
      0,
      0,
      255,
    ]);
  });

  it('keeps the recording playing', async () => {
    const page = await started(file);
    await advance(2000);
    page.player.restart();
    await advance(150);
    expect(page.status()).toMatchObject({ state: 'playing', time: 0 });
    expect(page.frames.slice(-2)).toMatchObject([
      { at: 2000, w: 8, h: 8 },
      { at: 2100, w: 1, h: 1 },
    ]);
  });

  it('shows as seeking only when it takes longer than 250 ms', async () => {
    const page = await started(inHalves(file));
    page.player.pause();
    page.statuses.length = 0;
    page.player.seek({ time: 2000 });
    await advance(0);
    expect(page.statuses).toMatchObject([{ state: 'paused', time: 2000 }]);

    page.statuses.length = 0;
    page.player.seek({ time: 10000 });
    await advance(249);
    expect(page.statuses).toEqual([]);
    await advance(1);
    const [seeking] = page.statuses;
    expect(seeking).toMatchObject({ state: 'seeking', playing: false });
    expect(seeking.progress).toBeCloseTo((seeking.time - 2000) / 8000, 6);
    expect(seeking.time).toBeGreaterThan(4000);
    await advance(750 + TASKS);
    expect(page.status()).toMatchObject({
      state: 'paused',
      time: 10000,
      progress: 0,
    });
  });

  it('lets a message in after 50 ms of work', async () => {
    const long = fileOf([0, FIRST], ...dots(2000, 100));
    const page = pageOf(long);
    let clock = 0;
    vi.spyOn(performance, 'now').mockImplementation(() => (clock += 5));
    page.player.start();
    page.player.seek({ time: 1e9 });
    setTimeout(() => page.player.pause());
    await advance(0);
    const paused = page.statuses.find(({ playing }) => !playing);
    expect(paused).toMatchObject({ state: 'seeking' });
    expect(paused.time).toBeLessThan(5000);
  });
});

describe('the end', () => {
  const file = fileOf([0, FIRST], [500, box(0, 0, 1, 1)], [1500, MARKER]);

  it('is the time of the stop marker', async () => {
    const page = await started(file);
    await advance(1499);
    expect(page.status().state).toBe('playing');
    await advance(1 + TASKS);
    expect(page.status()).toMatchObject({
      state: 'ended',
      time: 1500,
      position: 1,
      cut: false,
      error: null,
    });
    const { length } = page.statuses;
    await advance(5000);
    expect(page.statuses).toHaveLength(length);
  });

  it('says that the file is cut', async () => {
    const page = await started(file.slice(0, -10));
    await advance(2000);
    expect(page.status()).toMatchObject({ state: 'ended', cut: true });
  });

  it.each([
    ['play', (player) => player.play(), 2, { state: 'playing', time: 0 }],
    ['restart', (player) => player.restart(), 2, { state: 'playing', time: 0 }],
    [
      'a step back',
      (player) => player.step(-1100),
      2,
      { state: 'playing', time: 400 },
    ],
    [
      'a step forward',
      (player) => player.step(1000),
      1,
      { state: 'ended', time: 1500 },
    ],
  ])('takes %s', async (_, control, opened, status) => {
    const page = await started(file);
    await advance(1500 + TASKS);
    page.player.pause();
    expect(page.status()).toMatchObject({ state: 'ended', playing: false });
    control(page.player);
    await advance(0);
    expect(page.opened).toBe(opened);
    expect(page.status()).toMatchObject(status);
  });
});

describe('an error', () => {
  const twoRects = rawRect(0, 0, 8, 8, RED);
  const badRect = rawRect(0, 0, 1, 1, RED).fill(9, 11, 12);

  it.each([
    [
      'before the first screen',
      [[0, [5]]],
      { kind: 'format', reason: 'message type 5 is not known' },
    ],
    [
      'in the first screen',
      [[0, update(twoRects, badRect)]],
      { kind: 'format', reason: 'encoding 9 is not known' },
    ],
    [
      'without a screen',
      [[700, MARKER]],
      { kind: 'format', reason: 'it holds no screen' },
    ],
    [
      'with a cut first screen',
      [[0, FIRST.slice(0, -4)]],
      { kind: 'format', reason: 'it holds no screen' },
    ],
  ])('%s', async (_, messages, error) => {
    const page = await started(fileOf(...messages));
    expect(page.frames).toEqual([]);
    expect(page.status()).toMatchObject({ state: 'error', error });
  });

  it('in the file keeps the last screen and its time', async () => {
    const page = await started(
      fileOf([0, FIRST], [500, box(0, 0, 1, 1)], [900, box(8, 0, 1, 1)]),
    );
    await advance(2000);
    expect(page.times()).toEqual([0, 500]);
    expect(page.status()).toMatchObject({
      at: 900,
      state: 'error',
      time: 900,
      error: { kind: 'damaged', reason: 'a rectangle is outside the screen' },
    });
    page.player.pause();
    page.player.step(-300);
    await advance(0);
    expect(page.status()).toMatchObject({
      state: 'playing',
      time: 600,
      error: null,
    });
  });

  it.each([
    ['play', (player) => player.play()],
    ['restart', (player) => player.restart()],
  ])(
    'of the server is a load error, and %s opens the file again',
    async (_, control) => {
      const file = fileOf([0, FIRST], [100, MARKER]);
      const page = await started((opened) => {
        if (opened === 1) throw new Error('the server answered 502');
        return blocks(file);
      });
      expect(page.status()).toMatchObject({
        state: 'error',
        error: { kind: 'load', reason: 'the server answered 502' },
      });
      control(page.player);
      await advance(100 + TASKS);
      expect(page.opened).toBe(2);
      expect(page.status()).toMatchObject({ state: 'ended', error: null });
    },
  );
});

it('aborts the request before a newer start, and posts nothing for its file', async () => {
  const opens = [];
  const signals = [];
  const page = pageOf((_, signal) => {
    const open = Promise.withResolvers();
    opens.push(open);
    signals.push(signal);
    return open.promise;
  });
  page.player.start();
  page.player.start();
  expect(signals.map(({ aborted }) => aborted)).toEqual([true, false]);
  opens[1].resolve(blocks(fileOf([0, FIRST], [100, MARKER])));
  await advance(100 + TASKS);
  expect(page.status()).toMatchObject({ state: 'ended', time: 100 });
  const posted = page.statuses.length + page.frames.length;
  opens[0].resolve(blocks(fileOf([0, box(0, 0, 4, 4)], [50, MARKER])));
  await advance(1000);
  expect(page.statuses.length + page.frames.length).toBe(posted);
});

describe('the frames', () => {
  it('wait for the page, and then hold all that changed', async () => {
    const page = await started(
      fileOf(
        [0, FIRST],
        [100, box(1, 2, 1, 1)],
        [200, box(5, 3, 2, 1, GREEN)],
        [300, update(sizeRect(6, 9))],
        [400, MARKER],
      ),
      { draws: false },
    );
    await advance(200);
    expect(page.frames).toHaveLength(1);
    page.player.drawn();
    expect(page.frames).toHaveLength(2);
    const [, frame] = page.frames;
    expect(boxOf(frame)).toEqual([1, 2, 6, 2]);
    expect(page.transfers[1]).toEqual([frame.pixels]);
    const row = (y) => [...new Uint8Array(frame.pixels, y * 24, 24)];
    const black = [0, 0, 0, 255];
    expect(row(0)).toEqual([...RED, 255, ...Array(5).fill(black).flat()]);
    expect(row(1)).toEqual([
      ...Array(4).fill(black).flat(),
      ...Array(2)
        .fill([...GREEN, 255])
        .flat(),
    ]);

    page.player.drawn();
    expect(page.frames).toHaveLength(2);
    await advance(100);
    expect(page.frames[2]).toMatchObject({ width: 6, height: 9 });
    expect(boxOf(page.frames[2])).toEqual([0, 0, 6, 9]);
  });

  it('do not mix a new size with a box of the old one', async () => {
    const file = fileOf(
      [0, FIRST],
      [100, box(7, 7, 1, 1)],
      [200, update(sizeRect(4, 4), rawRect(0, 0, 4, 4, GREEN))],
    );
    const { length } = file;
    const page = await started(
      async function* () {
        yield { bytes: file.slice(0, -20), length };
        await new Promise((resolve) => setTimeout(resolve, 1000));
        yield { bytes: file.slice(-20), length };
      },
      { draws: false },
    );
    await advance(500);
    page.player.drawn();
    expect(page.frames).toHaveLength(1);
    await advance(1000);
    expect(page.frames).toHaveLength(2);
    expect(page.frames[1]).toMatchObject({ width: 4, height: 4, w: 4, h: 4 });
  });
});

// A stream that ends in an error drops the output that nothing has read, as
// the browsers do. Node's own DecompressionStream keeps it.
it('reads all of a cut stream before it closes it', async () => {
  vi.useRealTimers();
  stubStream({
    transform(slice, controller) {
      for (let at = 0; at < slice.length; at += 10)
        controller.enqueue(slice.subarray(at, at + 10));
    },
    flush() {
      throw new TypeError('the stream is cut');
    },
  });
  const file = chunk(1, new Uint8Array(1080));
  const reader = new FbReader(
    (async function* () {
      // of a larger file, so that one write has 100 bytes
      yield { bytes: file, length: 50000 };
    })(),
  );
  let bytes = 0;
  for (let part; (part = await reader.read(10)); bytes += part.length)
    await new Promise((resolve) => setTimeout(resolve, 1));
  expect(bytes).toBe(1080);
  expect(reader.cut).toBe(true);
});
