// @vitest-environment node
// The reader of minimega's framebuffer recordings: what rfbplay reads, it
// reads the same, and what rfbplay refuses, it refuses with a RecordingError.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  DESKTOP_SIZE_ENCODING,
  MAX_CHUNK,
  MAX_RECT_DIM,
  RAW_ENCODING,
  RecordingError,
  RecordingReader,
  bgrxToRgba,
  canvasSize,
  openRecording,
  readUpdates,
} from '@/vnc/fbRecording.js';
import { encodeRecording, gzipped } from './helpers/fbRecording.js';

// the updates of a recording, read from its gzip file
async function decode(bytes) {
  const { reader } = openRecording(await gzipped(bytes));
  const updates = [];
  for await (const update of readUpdates(reader)) updates.push(update);
  return updates;
}

// a source of the chunks of an uncompressed recording
const sourceOf = (bytes) => {
  let done = false;
  return async () => {
    if (done) return { done: true };
    done = true;
    return { value: bytes, done: false };
  };
};

const text = (s) => new TextEncoder().encode(s);

const raw = (x, y, width, height, fill = 7) => ({
  x,
  y,
  width,
  height,
  encoding: RAW_ENCODING,
  pixels: new Uint8ClampedArray(width * height * 4).map((_, i) =>
    i % 4 === 3 ? 255 : (fill + i) % 256,
  ),
});

const resize = (width, height) => ({
  x: 0,
  y: 0,
  width,
  height,
  encoding: DESKTOP_SIZE_ENCODING,
  pixels: null,
});

// an RGBA rectangle with opaque pixels, as the reader gives one
const arbRect = fc.oneof(
  fc
    .record({
      x: fc.integer({ min: 0, max: 20 }),
      y: fc.integer({ min: 0, max: 20 }),
      width: fc.integer({ min: 0, max: 4 }),
      height: fc.integer({ min: 0, max: 4 }),
      seed: fc.integer({ min: 0, max: 255 }),
    })
    .map(({ x, y, width, height, seed }) => raw(x, y, width, height, seed)),
  fc
    .record({
      width: fc.integer({ min: 1, max: 2000 }),
      height: fc.integer({ min: 1, max: 2000 }),
    })
    .map(({ width, height }) => resize(width, height)),
);

const arbUpdates = fc.array(
  fc.record({
    delay: fc.integer({ min: 0, max: 5e9 }),
    rects: fc.array(arbRect, { maxLength: 3 }),
  }),
  { maxLength: 5 },
);

describe('the recording reader', () => {
  it('reads back each update, its rectangles and its time, whatever the chunks', async () => {
    await fc.assert(
      fc.asyncProperty(
        arbUpdates,
        fc.integer({ min: 1, max: 64 }),
        async (updates, chunkSize) => {
          const got = await decode(encodeRecording(updates, chunkSize));
          let elapsed = 0;
          const want = updates.map((u) => {
            elapsed += u.delay;
            return { elapsed, rects: u.rects };
          });
          expect(got).toEqual(want);
        },
      ),
      { numRuns: 60 },
    );
  });

  it('reads an empty recording as no updates', async () => {
    expect(await decode(new Uint8Array(0))).toEqual([]);
  });

  it('turns minimega pixels (B, G, R, unused) into opaque RGBA', () => {
    expect([
      ...bgrxToRgba(Uint8ClampedArray.of(1, 2, 3, 0, 9, 8, 7, 0)),
    ]).toEqual([3, 2, 1, 255, 7, 8, 9, 255]);
  });

  it('times an update by the chunk delays up to its first byte, as rfbplay does', async () => {
    const one = encodeRecording([{ delay: 5, rects: [raw(0, 0, 1, 1)] }]);
    const two = encodeRecording([{ delay: 7, rects: [raw(1, 1, 1, 1)] }]);
    // a delay of its own before the second update's first chunk, in an empty chunk
    const updates = await decode(
      Uint8Array.from([...one, ...text('100 0\r\n\r\n'), ...two]),
    );
    expect(updates.map((u) => u.elapsed)).toEqual([5, 112]);
  });
});

describe('what the reader refuses', () => {
  // every update of an uncompressed recording, or the error that stops it
  const readAll = async (reader) => {
    try {
      for await (const update of readUpdates(reader)) void update;
    } catch (err) {
      return err;
    }
    return null;
  };

  const refuses = async (bytes, message) => {
    const err = await readAll(new RecordingReader(sourceOf(bytes)));
    expect(err).toBeInstanceOf(RecordingError);
    expect(err.message).toContain(message);
  };

  it.each([
    ['a server message that is not an update', '0 1\r\n\x02\r\n', 'type 2'],
    ['a chunk header that is malformed', '12\r\n', 'malformed'],
    ['a chunk header that is too long', `${'1'.repeat(80)} 1\r\n`, 'too long'],
    ['a chunk without its line end', '0 1\r\n\x00..', '"\\r\\n"'],
    ['a recording that ends in an update', '0 2\r\n\x00\x00\r\n', 'ends'],
  ])('%s', async (_, data, message) => {
    await refuses(text(data), message);
  });

  it('refuses a chunk larger than rfbplay reads', async () => {
    await refuses(text(`0 ${MAX_CHUNK + 1}\r\n`), `limit is ${MAX_CHUNK}`);
  });

  it('keeps the canvas and one update within 64 MiB', () => {
    expect(MAX_RECT_DIM * MAX_RECT_DIM * 4).toBeLessThanOrEqual(
      64 * 1024 * 1024,
    );
  });

  it('refuses a rectangle outside the limit and an encoding other than Raw', async () => {
    await refuses(
      encodeRecording([
        {
          delay: 0,
          rects: [
            resize(MAX_RECT_DIM, 1),
            { ...resize(1, 1), x: MAX_RECT_DIM },
          ],
        },
      ]),
      'limit',
    );
    await refuses(
      encodeRecording([
        { delay: 0, rects: [{ ...resize(1, 1), encoding: 7 }] },
      ]),
      'encoding 7',
    );
  });

  it('refuses a file that is not gzip data', async () => {
    const { reader } = openRecording(text('0 1\r\n\x00\r\n'));
    expect(await readAll(reader)).toBeInstanceOf(RecordingError);
  });
});

describe('the canvas size', () => {
  it('follows a desktop size and grows to hold each rectangle', () => {
    expect(
      canvasSize({ width: 0, height: 0 }, [
        raw(10, 20, 4, 5),
        resize(800, 600),
      ]),
    ).toEqual({ width: 800, height: 600 });
    expect(
      canvasSize({ width: 800, height: 600 }, [raw(790, 590, 20, 20)]),
    ).toEqual({ width: 810, height: 610 });
    expect(canvasSize({ width: 800, height: 600 }, [resize(640, 480)])).toEqual(
      { width: 640, height: 480 },
    );
  });
});
