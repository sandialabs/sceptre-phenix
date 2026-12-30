// The Web Worker of the recording player. It reads the files and decodes them,
// and the page draws the frames. The page ends it when it closes the file.
import { readRecordingFile } from '@/api/recordingFile.js';
import { KeyLines } from './kbEvents.js';
import { Player } from './player.js';

// Bytes of a .kb file. A person types far less, and a larger file would fill
// the memory of the page with lines.
const KEYS_MAX_BYTES = 64 * 1024 * 1024;

// Lines of the keys panel. Each one is a button, and far more of them would
// stop the page.
const KEYS_MAX_LINES = 20_000;

let file = null;

const post = (message, transfer = []) => self.postMessage(message, transfer);

const player = new Player({
  open: (signal) => readRecordingFile({ ...file, signal }),
  post,
});

async function readKeys({ url, token }) {
  const decoder = new TextDecoder();
  const keys = new KeyLines();
  let rest = '';
  for await (const { bytes, length } of readRecordingFile({ url, token })) {
    if (length > KEYS_MAX_BYTES)
      throw new Error('the file is larger than 64 MiB');
    const lines = (rest + decoder.decode(bytes, { stream: true })).split('\n');
    rest = lines.pop();
    for (const line of lines) keys.add(line);
    if (keys.lines.length > KEYS_MAX_LINES)
      throw new Error('the file has more than 20000 lines of keys');
  }
  keys.add(rest);
  return keys.lines;
}

const HANDLERS = {
  open({ url, token }) {
    file = { url, token };
    player.start();
  },
  play: () => player.play(),
  pause: () => player.pause(),
  restart: () => player.restart(),
  step: ({ ms }) => player.step(ms),
  seek: ({ time, fraction }) =>
    player.seek(time === undefined ? { fraction } : { time }),
  speed: ({ speed }) => player.setSpeed(speed),
  skipIdle: ({ on }) => player.setSkipIdle(on),
  drawn: () => player.drawn(),
  keys: (request) =>
    readKeys(request).then(
      (lines) => post({ type: 'keys', lines }),
      ({ status, message }) => post({ type: 'keysError', status, message }),
    ),
};

self.addEventListener('message', ({ data }) => HANDLERS[data.type](data));
