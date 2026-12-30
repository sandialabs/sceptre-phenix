// The screens of a recording. minimega 3.4.0 and 3.6.0 wrote the files in
// test/fixtures/recordings; its README.md says what each one holds.
import { Buffer } from 'node:buffer';
import { readFileSync } from 'node:fs';
import { gunzipSync, gzipSync } from 'node:zlib';
import { describe, expect, it } from 'vitest';

import { FbReader } from '@/recordings/fbStream.js';
import { Screen, nextUpdate, readUpdate } from '@/recordings/rfbFrames.js';
import {
  blocks,
  chunk,
  joined,
  rawRect,
  sizeRect,
  update,
} from './helpers/fbFile.js';

const RED = [0xc0, 0x20, 0x20];
const BLUE = [0x20, 0x50, 0x80];

const fixture = (name) =>
  new Uint8Array(
    readFileSync(new URL(`./fixtures/recordings/${name}`, import.meta.url)),
  );
const zipped = (...parts) => new Uint8Array(gzipSync(joined(...parts)));

// A screen with a size and no pixels: one of the largest size needs 256 MiB.
class Sizes extends Screen {
  resize(width, height) {
    if (width === this.width && height === this.height) return false;
    Object.assign(this, { width, height });
    return true;
  }
}

// The updates of a file, each with a copy of the screen after it.
async function decode(file, screen = new Screen()) {
  const reader = new FbReader(blocks(file));
  const updates = [];
  for (;;) {
    const time = await nextUpdate(reader);
    const change = time === null ? null : await readUpdate(reader, screen);
    if (!change) break;
    const { width, height } = screen;
    const bytes = new Uint8Array(screen.pixels.slice().buffer);
    updates.push({ time, width, height, bytes, ...change });
  }
  return { updates, end: reader.elapsed, cut: reader.cut };
}

// Each read of the decoder in a file: its offset in the RFB stream, its length,
// and its bytes, or null for a read that the end of the file cuts.
async function readsOf(file) {
  const reads = [];
  let at = 0;
  class Reads extends FbReader {
    async read(n) {
      const bytes = await super.read(n);
      reads.push({ at, n, bytes: bytes && [...bytes] });
      at += n;
      return bytes;
    }
  }
  const reader = new Reads(blocks(file));
  const screen = new Screen();
  while ((await nextUpdate(reader)) !== null)
    if (!(await readUpdate(reader, screen))) break;
  return reads;
}

// the offsets in the RFB stream where the chunks of a file end
function chunkEnds(file) {
  const bytes = gunzipSync(file);
  const ends = [];
  for (let at = 0, end = 0; at < bytes.length;) {
    const start = bytes.indexOf('\n', at) + 1;
    const length = Number(bytes.toString('latin1', at, start).split(' ')[1]);
    end += length;
    ends.push(end);
    at = start + length + 2;
  }
  return ends;
}

// #rrggbb, or #rrggbbaa for a pixel that is not opaque
function pixel({ width, bytes }, x, y) {
  const at = (y * width + x) * 4;
  const rgba = Buffer.from(bytes.subarray(at, at + 4)).toString('hex');
  return `#${rgba.replace(/ff$/, '')}`;
}

// the colors of a part of the screen, each one time
function colors(shot, x = 0, y = 0, w = shot.width, h = shot.height) {
  const found = new Set();
  for (let row = y; row < y + h; row++)
    for (let col = x; col < x + w; col++) found.add(pixel(shot, col, row));
  return [...found];
}

function expectNear(time, ms) {
  expect(time).toBeGreaterThan(ms - 150);
  expect(time).toBeLessThan(ms + 150);
}

// The checks of the screens that both recorders saw.
const SHOTS = {
  blue: (shot) => {
    expect([shot.width, shot.height]).toEqual([64, 48]);
    expect(shot.resized).toBe(true);
    expect(colors(shot)).toEqual(['#205080']);
  },
  twoBoxes: (shot) => {
    expect(shot.box).toEqual([8, 8, 49, 35]);
    expect(colors(shot, 8, 8, 16, 8)).toEqual(['#c02020']);
    expect(colors(shot, 40, 30, 10, 6)).toEqual(['#20c040']);
    expect(pixel(shot, 0, 0)).toBe('#205080');
    expect(pixel(shot, 24, 8)).toBe('#205080');
  },
  larger: (shot) => {
    expect([shot.width, shot.height]).toEqual([80, 60]);
    expect(shot).toMatchObject({ resized: true, box: null });
    expect(pixel(shot, 0, 0)).toBe('#205080');
    expect(pixel(shot, 23, 15)).toBe('#c02020');
    expect(pixel(shot, 49, 35)).toBe('#20c040');
    expect(pixel(shot, 63, 47)).toBe('#205080');
    expect(colors(shot, 64, 0, 16, 60)).toEqual(['#000000']);
    expect(pixel(shot, 79, 59)).toBe('#000000');
  },
  gray: (shot) => {
    expect([shot.width, shot.height]).toEqual([80, 60]);
    expect(colors(shot)).toEqual(['#404040']);
  },
  white: (shot) => {
    expect([shot.width, shot.height]).toEqual([72, 40]);
    expect(shot.box).toEqual([0, 0, 71, 39]);
    expect(colors(shot)).toEqual(['#f0f0f0']);
  },
  redCorner: (shot) => {
    expect(shot.box).toEqual([0, 0, 3, 3]);
    expect(colors(shot, 0, 0, 4, 4)).toEqual(['#c02020']);
    expect(colors(shot, 4, 0, 68, 40)).toEqual(['#f0f0f0']);
  },
};

describe('the recordings of minimega', () => {
  it('plays 3.6.0.fb to its stop marker, without its pause', async () => {
    const { updates, end, cut } = await decode(fixture('3.6.0.fb'));
    expect(updates).toHaveLength(7);
    const [first, boxes, larger, gray, white, corner, marker] = updates;
    SHOTS.blue(first);
    expectNear(first.time, 0);
    SHOTS.twoBoxes(boxes);
    expectNear(boxes.time, 400);
    SHOTS.larger(larger);
    SHOTS.gray(gray);
    expectNear(gray.time - larger.time, 125);
    expect(white.resized).toBe(true);
    SHOTS.white(white);
    SHOTS.redCorner(corner);
    expect(marker).toMatchObject({ box: null, resized: false });
    expect(marker.time).toBe(end);
    expect(end).toBeGreaterThan(4200);
    expect(end).toBeLessThan(4600);
    expect(cut).toBe(false);
  });

  it('plays 3.4.0.fb, which has other messages and cuts anywhere', async () => {
    const { updates, cut } = await decode(fixture('3.4.0.fb'));
    expect(updates.length).toBeGreaterThan(40);
    const changes = updates.filter(({ box, resized }) => box || resized);
    expect(changes).toHaveLength(7);
    const [first, boxes, larger, gray, smaller, white, corner] = changes;
    SHOTS.blue(first);
    SHOTS.twoBoxes(boxes);
    SHOTS.larger(larger);
    SHOTS.gray(gray);
    expect([smaller.width, smaller.height]).toEqual([72, 40]);
    expect(colors(smaller)).toEqual(['#404040']);
    SHOTS.white(white);
    SHOTS.redCorner(corner);
    expect(cut).toBe(false);
  });

  it('has a Bell, a ServerCutText, a split header, and a cut message in 3.4.0.fb', async () => {
    const file = fixture('3.4.0.fb');
    const reads = await readsOf(file);
    const types = reads
      .filter(({ n }) => n === 1)
      .map(({ bytes }) => bytes?.[0]);
    expect(types).toContain(2);
    expect(types).toContain(3);
    const ends = chunkEnds(file);
    const split = reads.filter(
      ({ at, n }) => n === 12 && ends.some((end) => end > at && end < at + n),
    );
    expect(split).not.toEqual([]);
    expect(reads.at(-1)).toMatchObject({ n: 72 * 40 * 4, bytes: null });
  });

  it('has partial rectangles in 3.6.0.fb', async () => {
    const reads = await readsOf(fixture('3.6.0.fb'));
    const rects = reads
      .filter(({ n }) => n === 12)
      .map(({ bytes }) => [1, 3, 5, 7].map((i) => bytes[i]));
    expect(rects).toContainEqual([8, 8, 16, 8]);
    expect(rects).toContainEqual([40, 30, 10, 6]);
  });

  it('plays 3.6.0-full.fb, which has no stop marker', async () => {
    const { updates, end, cut } = await decode(fixture('3.6.0-full.fb'));
    expect(updates).toHaveLength(5);
    expect(updates.at(-1).time).toBe(end);
    expect(cut).toBe(false);
  });

  it('plays a cut file as far as it goes', async () => {
    const file = fixture('3.6.0.fb').slice(0, 300);
    const { updates, cut } = await decode(file);
    expect(updates).toHaveLength(4);
    SHOTS.gray(updates.at(-1));
    expect(cut).toBe(true);
  });
});

describe('files made by hand', () => {
  it('does not depend on where the chunks start', async () => {
    const messages = joined(
      update(rawRect(0, 0, 2, 1, RED)),
      update(sizeRect(3, 1), rawRect(1, 0, 2, 1, BLUE)),
    );
    for (let at = 1; at <= 40; at++) {
      const { updates } = await decode(
        zipped(chunk(1, messages.slice(0, at)), chunk(1, messages.slice(at))),
      );
      expect(updates, `split at ${at}`).toHaveLength(2);
      const last = updates.at(-1);
      expect([last.width, last.height, last.resized]).toEqual([3, 1, true]);
      expect(last.box).toEqual([1, 0, 2, 0]);
      const row = [0, 1, 2].map((x) => pixel(last, x, 0));
      expect(row).toEqual(['#c02020', '#205080', '#205080']);
    }
  });

  it('takes the time of an update from its first byte', async () => {
    const message = update(rawRect(0, 0, 1, 1, RED));
    const { updates, end } = await decode(
      zipped(chunk(500, message.slice(0, 2)), chunk(1000, message.slice(2))),
    );
    expect(updates.map(({ time }) => time)).toEqual([500]);
    expect(end).toBe(1500);
  });

  it('skips a Bell and a ServerCutText of 65537 bytes', async () => {
    const { updates } = await decode(
      zipped(
        chunk(0, [2]),
        chunk(0, [3, 0, 0, 0, 0, 1, 0, 1, ...Array(65537).fill(97)]),
        chunk(0, update(rawRect(0, 0, 1, 1, RED))),
      ),
    );
    expect(updates).toHaveLength(1);
  });

  it('makes the screen as large as the rectangles of the first update', async () => {
    const { updates } = await decode(
      zipped(
        chunk(0, update(rawRect(0, 0, 2, 1, RED), rawRect(1, 2, 2, 1, BLUE))),
      ),
    );
    const [shot] = updates;
    expect([shot.width, shot.height]).toEqual([3, 3]);
    expect(shot).toMatchObject({ resized: true, box: [0, 0, 2, 2] });
    expect(pixel(shot, 1, 0)).toBe('#c02020');
    expect(pixel(shot, 1, 1)).toBe('#000000');
    expect(pixel(shot, 2, 2)).toBe('#205080');
  });

  // the largest screen, and the rectangles that draw each of its pixels one
  // time; the file ends before the pixels of the last one
  const rawHeader = (w, h) => sizeRect(w, h).fill(0, 8);
  const FULL = [
    sizeRect(8192, 8192),
    rawRect(0, 0, 8192, 1, RED),
    rawHeader(8192, 8191),
  ];

  it('makes a screen of 8192 pixels on a side', () => {
    const screen = new Screen();
    for (const [width, height] of [
      [8192, 1],
      [1, 8192],
    ]) {
      screen.resize(width, height);
      expect(screen).toMatchObject({ width, height });
      expect(screen.pixels).toHaveLength(8192);
    }
  });

  it('takes an update that draws one full screen of the largest size', async () => {
    const file = zipped(chunk(0, update(...FULL)));
    const { updates } = await decode(file, new Sizes());
    expect(updates).toEqual([]);
  });

  it.each([
    [
      'five screens of the largest size in one update',
      update(
        sizeRect(8192, 8192),
        sizeRect(8192, 8191),
        sizeRect(8192, 8192),
        sizeRect(8192, 8191),
        sizeRect(8192, 8192),
      ),
      'an update changes the screen size too often',
    ],
    [
      '600 screens of 1 pixel wide in one update',
      update(
        ...Array.from({ length: 600 }, (_, i) => sizeRect(1, 8192 - (i % 2))),
      ),
      'an update changes the screen size too often',
    ],
    [
      'an update with one pixel more than the largest screen',
      update(rawRect(0, 0, 1, 1, RED), ...FULL),
      'an update draws too many pixels',
    ],
  ])('refuses %s', async (_, message, reason) => {
    const file = zipped(chunk(0, message));
    await expect(decode(file, new Sizes())).rejects.toThrow(reason);
  });

  const withEncoding = (encoding) => {
    const rect = rawRect(0, 0, 1, 1, RED);
    rect[11] = encoding;
    return rect;
  };

  it.each([
    [
      'a rectangle outside the screen',
      [update(rawRect(0, 0, 2, 2, RED)), update(rawRect(1, 0, 2, 1, RED))],
      'a rectangle is outside the screen',
    ],
    [
      'an encoding that is not Raw or DesktopSize',
      [update(withEncoding(16))],
      'encoding 16 is not known',
    ],
    ['another message', [[5, 0, 0, 0]], 'message type 5 is not known'],
    [
      'a width of 8193 pixels',
      [update(sizeRect(8193, 10))],
      'the screen size 8193×10 is not supported',
    ],
    [
      'a width without a pixel',
      [update(sizeRect(0, 10))],
      'the screen size 0×10 is not supported',
    ],
    [
      'a height of 8193 pixels',
      [update(sizeRect(10, 8193))],
      'the screen size 10×8193 is not supported',
    ],
    [
      'a height without a pixel',
      [update(sizeRect(10, 0))],
      'the screen size 10×0 is not supported',
    ],
  ])('refuses %s', async (_, messages, reason) => {
    const file = zipped(...messages.map((message) => chunk(0, message)));
    await expect(decode(file)).rejects.toThrow(reason);
  });
});
