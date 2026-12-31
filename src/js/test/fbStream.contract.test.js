// The gzip stream and the chunks of a .fb file. The screens of the recordings
// that minimega made are in rfbFrames.contract.test.js.
import { randomBytes } from 'node:crypto';
import { queryObjects } from 'node:v8';
import { gzipSync } from 'node:zlib';
import { describe, expect, it } from 'vitest';

import { FbReader } from '@/recordings/fbStream.js';
import { blocks, chunk, joined } from './helpers/fbFile.js';

const text = (string) => new TextEncoder().encode(string);
const readerOf = (...parts) =>
  new FbReader(blocks(new Uint8Array(gzipSync(joined(...parts)))));

async function readAll(reader, size) {
  const bytes = [];
  for (;;) {
    const part = await reader.read(size);
    if (!part) return bytes;
    bytes.push(...part);
  }
}

describe('the chunks', () => {
  it('gives the bytes across chunks, with the time of the last one', async () => {
    const reader = readerOf(
      chunk(10, [1, 2, 3]),
      chunk(5, []),
      chunk(0.5, [4, 5]),
    );
    expect([...(await reader.read(3))]).toEqual([1, 2, 3]);
    expect(reader.elapsed).toBe(10);
    expect([...(await reader.read(2))]).toEqual([4, 5]);
    expect(reader.elapsed).toBe(15.5);
    expect(await reader.read(1)).toBeNull();
    expect(reader.cut).toBe(false);
  });

  it('gives the bytes of the file in blocks of any size', async () => {
    const pixels = Uint8Array.from({ length: 20000 }, (_, i) => (i * i) % 251);
    const file = new Uint8Array(
      gzipSync(
        joined(chunk(1, pixels.slice(0, 9000)), chunk(1, pixels.slice(9000))),
      ),
    );
    for (const size of [7, 1000, file.length]) {
      const reader = new FbReader(blocks(file, size));
      expect(await readAll(reader, 5000)).toEqual([...pixels]);
      expect(reader.position).toBe(file.length);
      expect(reader.length).toBe(file.length);
    }
  });

  it.each([
    ['in a header', chunk(1, [1, 2]), text('12')],
    ['in the bytes', chunk(1, [1, 2]), text('5 4\r\nab')],
    ['before the line end', chunk(1, [1, 2]), text('5 2\r\nab')],
    ['in the line end', chunk(1, [1, 2]), text('5 2\r\nab\r')],
  ])('is cut when a complete gzip stream ends %s', async (_, ...parts) => {
    const reader = readerOf(...parts);
    await readAll(reader, 1);
    expect(reader.cut).toBe(true);
  });
});

describe('a file that is not valid', () => {
  it.each([
    ['a header without a number', '5 x\r\n', 'a chunk header is not valid'],
    ['a header with one number', '5\r\n', 'a chunk header is not valid'],
    ['a header without \\r', '5 1\na\r\n', 'a chunk header is not valid'],
    [
      'a header of 41 characters',
      `${'0'.repeat(37)} 1\r\na\r\n`,
      'a chunk header is not valid',
    ],
    ['a length of 1 MiB + 1', '5 1048577\r\n', 'a chunk is larger than 1 MiB'],
    ['a chunk longer than its length', '5 1\r\nabc', 'a chunk has no line end'],
  ])('%s', async (_, file, reason) => {
    await expect(readAll(readerOf(text(file)), 1)).rejects.toThrow(reason);
  });

  // longer than the queue of Node's stream, which finds an error later than
  // the browsers do
  it('is not gzip', async () => {
    const reader = new FbReader(blocks(text('0 0\r\n\r\n'.repeat(30000))));
    await expect(reader.read(1)).rejects.toThrow(
      'the compressed data is not valid',
    );
  });
});

it('keeps nothing in memory for the reads that are done', async () => {
  // random, so that the gunzip gives one part for each write
  const file = new Uint8Array(gzipSync(chunk(1, randomBytes(1 << 20))));
  const reader = new FbReader(blocks(file));
  const livePromises = () => queryObjects(Promise, { format: 'count' });
  await reader.read(1);
  const before = livePromises();
  for (let part = 0; part < 200; part++) await reader.read(4096);
  expect(livePromises() - before).toBeLessThan(50);
  reader.cancel();
});

it('gives the bytes before an error of the source, and then the error', async () => {
  const file = new Uint8Array(gzipSync(chunk(1, [1, 2, 3])));
  const reader = new FbReader(
    (async function* () {
      yield { bytes: file, length: file.length * 2 };
      throw new Error('the server does not answer');
    })(),
  );
  expect([...(await reader.read(3))]).toEqual([1, 2, 3]);
  await expect(reader.read(1)).rejects.toThrow('the server does not answer');
});
