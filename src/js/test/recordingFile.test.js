// @vitest-environment node
// How the recording player reads a file of the server.
import { Buffer } from 'node:buffer';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { readRecordingFile } from '@/api/recordingFile.js';

const MIB = 1024 * 1024;
const URL_OF_FILE = 'http://phenix.test/api/v1/files/web.fb?path=web.fb';

afterEach(() => vi.unstubAllGlobals());

const headersOf = ([, { headers }]) => headers;

// A server with a file of `size` bytes that answers ranges as phenix does.
function serve(size, answer = {}) {
  const file = new Uint8Array(size);
  for (let at = 0; at < size; at += 65536) file[at] = at / 65536 + 1;
  const fetch = vi.fn(async (_, { headers, signal }) => {
    signal?.throwIfAborted();
    const call = fetch.mock.calls.length;
    if (answer[call]) return answer[call]();
    const [, from, to] = /^bytes=(\d+)-(\d+)$/.exec(headers.Range).map(Number);
    const last = Math.min(to, size - 1);
    return new Response(file.slice(from, last + 1), {
      status: 206,
      headers: {
        ETag: `"etag-${call}"`,
        'Content-Range': `bytes ${from}-${last}/${size}`,
      },
    });
  });
  vi.stubGlobal('fetch', fetch);
  return { fetch, file };
}

async function readAll(options) {
  const parts = [];
  const file = readRecordingFile({ url: URL_OF_FILE, ...options });
  for await (const part of file) parts.push(part);
  return parts;
}

describe('a file of 9 MiB', () => {
  it('comes in three ranges of the same version', async () => {
    const { fetch, file } = serve(9 * MIB);
    const parts = await readAll({ token: 'abc' });
    expect(parts.map(({ length }) => length)).toEqual(Array(3).fill(9 * MIB));
    expect(Buffer.concat(parts.map(({ bytes }) => bytes)).equals(file)).toBe(
      true,
    );
    const auth = { 'X-phenix-auth-token': 'bearer abc' };
    expect(fetch.mock.calls.map(headersOf)).toEqual([
      { ...auth, Range: `bytes=0-${4 * MIB - 1}` },
      {
        ...auth,
        Range: `bytes=${4 * MIB}-${8 * MIB - 1}`,
        'If-Range': '"etag-1"',
      },
      {
        ...auth,
        Range: `bytes=${8 * MIB}-${12 * MIB - 1}`,
        'If-Range': '"etag-2"',
      },
    ]);
    expect(fetch.mock.calls.every(([url]) => url === URL_OF_FILE)).toBe(true);
  });

  it('asks for the next block when it gives one, and not for more', async () => {
    const { fetch } = serve(9 * MIB);
    const file = readRecordingFile({ url: URL_OF_FILE });
    await file.next();
    await new Promise((resolve) => setTimeout(resolve));
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(headersOf(fetch.mock.calls[0])).not.toHaveProperty(
      'X-phenix-auth-token',
    );
  });

  it.each([
    [
      'the file changed on the server',
      () => new Response('new', { status: 200 }),
    ],
    [
      'the server sent no data',
      () =>
        new Response('', {
          status: 206,
          headers: { 'Content-Range': `bytes 4-3/${9 * MIB}` },
        }),
    ],
    [
      'the server does not answer',
      () => Promise.reject(new TypeError('Failed to fetch')),
    ],
    [
      'the server does not answer',
      () =>
        new Response(
          new ReadableStream({
            pull: (controller) => controller.error(new TypeError('lost')),
          }),
          { status: 206 },
        ),
    ],
  ])('gives the first block and then: %s', async (message, answer) => {
    serve(9 * MIB, { 2: answer });
    const file = readRecordingFile({ url: URL_OF_FILE });
    expect((await file.next()).value.bytes).toHaveLength(4 * MIB);
    // the error waits until the caller asks for the block
    await new Promise((resolve) => setTimeout(resolve));
    await expect(file.next()).rejects.toThrow(message);
  });
});

it.each([['some text'], ['']])(
  'takes a 200 with %j as the file',
  async (body) => {
    const { fetch } = serve(0, { 1: () => new Response(body) });
    const parts = await readAll();
    expect(parts).toHaveLength(1);
    expect(Buffer.from(parts[0].bytes).toString()).toBe(body);
    expect(parts[0].length).toBe(body.length);
    expect(fetch).toHaveBeenCalledOnce();
  },
);

it.each([
  [404, '{"message":"no file web.fb","code":"not_found"}', 'no file web.fb'],
  [502, '<h1>Bad Gateway</h1>', 'the server answered 502'],
])('an answer of %i has its status', async (status, body, message) => {
  serve(0, { 1: () => new Response(body, { status }) });
  await expect(readAll()).rejects.toMatchObject({ status, message });
});

it('a refused connection has no status', async () => {
  const refused = () => Promise.reject(new TypeError('Failed to fetch'));
  serve(0, { 1: refused });
  const error = await readAll().catch((err) => err);
  expect(error.message).toBe('the server does not answer');
  expect(error).not.toHaveProperty('status');
});

it('an abort goes through as it is', async () => {
  serve(9 * MIB);
  const abort = new AbortController();
  const file = readRecordingFile({ url: URL_OF_FILE, signal: abort.signal });
  abort.abort();
  await expect(file.next()).rejects.toMatchObject({ name: 'AbortError' });
});
