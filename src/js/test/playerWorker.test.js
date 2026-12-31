// @vitest-environment node
// The messages of the recording player, with the recordings of minimega.
import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';

const MIB = 1024 * 1024;

let scope;
let messages;

// longer than the default, for a machine that is busy
const until = (check) => vi.waitFor(check, { timeout: 10_000 });

const send = (type, fields = {}) =>
  scope.dispatchEvent(
    new MessageEvent('message', { data: { type, ...fields } }),
  );
const ofType = (type) => messages.filter((message) => message.type === type);

// two events, the last one without a line end
const SPLIT = '0:KeyEvent,true,a\n0:KeyEvent,true,b';

// answers with the recording that the URL names, or a 404
async function serve(url, { headers }) {
  if (url === '/large.kb')
    return new Response('5:KeyEvent,true,a\n', {
      status: 206,
      headers: { 'Content-Range': `bytes 0-17/${64 * MIB + 1}` },
    });
  if (url === '/long.kb')
    return new Response(
      '0:KeyEvent,true,Control_L\n' + '0:KeyEvent,true,a\n'.repeat(20_002),
    );
  if (url === '/split.kb') {
    const from = Number(/\d+/.exec(headers.Range)[0]);
    // the first answer ends in the first event
    const part = from ? SPLIT.slice(from) : SPLIT.slice(0, 10);
    return new Response(part, {
      status: 206,
      headers: {
        'Content-Range': `bytes ${from}-${from + part.length - 1}/${SPLIT.length}`,
      },
    });
  }
  try {
    const file = new URL(`./fixtures/recordings${url}`, import.meta.url);
    return new Response(readFileSync(file));
  } catch {
    return Response.json({ message: 'no such file' }, { status: 404 });
  }
}

beforeEach(async () => {
  messages = [];
  scope = new EventTarget();
  scope.postMessage = (message) => {
    messages.push(message);
    if (message.type === 'frame') queueMicrotask(() => send('drawn'));
  };
  vi.stubGlobal('self', scope);
  vi.stubGlobal('fetch', vi.fn(serve));
  vi.resetModules();
  await import('@/recordings/playerWorker.js');
});

afterEach(() => {
  // no page ends this worker, and it must not post in the next test
  send('pause');
  vi.unstubAllGlobals();
});

it('plays a file to its end', async () => {
  send('speed', { speed: 8 });
  send('open', { url: '/3.6.0-full.fb', token: 'abc' });
  await until(() =>
    expect(messages.at(-1)).toMatchObject({ state: 'ended', cut: false }),
  );
  const [first, ...more] = ofType('frame');
  expect(first).toMatchObject({ width: 64, height: 48, w: 64, h: 48 });
  expect([...new Uint8Array(first.pixels, 0, 4)]).toEqual([
    0x20, 0x50, 0x80, 0xff,
  ]);
  expect(more.length).toBeGreaterThan(0);
  const [[, { headers, signal }]] = fetch.mock.calls;
  expect(headers['X-phenix-auth-token']).toBe('bearer abc');
  expect(signal).toBeInstanceOf(AbortSignal);
});

it.each([
  ['play', {}, 'play', []],
  ['pause', {}, 'pause', []],
  ['restart', {}, 'restart', []],
  ['drawn', {}, 'drawn', []],
  ['step', { ms: -5000 }, 'step', [-5000]],
  ['seek', { time: 0 }, 'seek', [{ time: 0 }]],
  ['seek', { fraction: 0.5 }, 'seek', [{ fraction: 0.5 }]],
  ['speed', { speed: 2 }, 'setSpeed', [2]],
  ['skipIdle', { on: false }, 'setSkipIdle', [false]],
])('takes %s %j', async (type, fields, method, args) => {
  const { Player } = await import('@/recordings/player.js');
  const call = vi.spyOn(Player.prototype, method).mockReturnValue();
  send(type, fields);
  expect(call.mock.calls).toEqual([args]);
});

it('gives the typed keys', async () => {
  send('keys', { url: '/3.6.0.kb', token: 'abc' });
  await until(() => expect(messages).toHaveLength(1));
  const [{ type, lines }] = messages;
  expect(type).toBe('keys');
  expect(lines[0]).toEqual({ time: expect.any(Number), text: 'admin ⏎' });
  expect(lines.at(-1).text).toBe('ls ⏎');
  const [[, { headers }]] = fetch.mock.calls;
  expect(headers['X-phenix-auth-token']).toBe('bearer abc');
});

it('gives the keys of a file in two blocks without a last line end', async () => {
  send('keys', { url: '/split.kb' });
  await until(() =>
    expect(messages).toEqual([
      { type: 'keys', lines: [{ time: 0, text: 'ab' }] },
    ]),
  );
});

it.each([
  ['/gone.kb', { status: 404, message: 'no such file' }],
  [
    '/large.kb',
    { status: undefined, message: 'the file is larger than 64 MiB' },
  ],
  [
    '/long.kb',
    {
      status: undefined,
      message: 'the file has more than 20000 lines of keys',
    },
  ],
])('says why it has no keys: %s', async (url, error) => {
  send('keys', { url });
  await until(() =>
    expect(messages).toEqual([{ type: 'keysError', ...error }]),
  );
});
