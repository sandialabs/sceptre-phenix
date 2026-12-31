// The RFB server messages of a recording, and the screen that they draw. The
// recorder asks for Raw pixels and size changes only.
import { RecordingError } from './fbStream.js';

// Pixels on one side of the screen. A damaged file can ask for 65535, which
// needs 16 GiB of memory.
const MAX_SIDE = 8192;

// Pixels that the rectangles of one update can draw: one full screen of the
// largest size, the limit of rfbplay too.
const MAX_UPDATE_PIXELS = MAX_SIDE * MAX_SIDE;

// Pixels of the screens that one update can make. Each one is a copy, and an
// update of a recorder changes the size one or two times.
const MAX_RESIZE_PIXELS = 4 * MAX_UPDATE_PIXELS;

// Pixels that each row of a new screen counts more. The copy has a cost for
// each row, so a narrow screen takes far more time than its pixels tell.
const ROW_PIXELS = 64;

// The message types and the encodings of the RFB protocol.
const FRAMEBUFFER_UPDATE = 0;
const BELL = 2;
const SERVER_CUT_TEXT = 3;
const RAW = 0;
const DESKTOP_SIZE = -223;

// Bytes in one read of pixels or of skipped text, in whole pixels, so that a
// full screen needs no buffer of its own.
const PIECE_BYTES = 65536;

// a pixel in a Uint32Array on a little-endian machine, as each browser has
const BLACK = 0xff000000;

const u16 = (bytes, at) => (bytes[at] << 8) | bytes[at + 1];

/**
 * The recorded screen. It has no size before the first update. The memory of
 * `pixels` is R, G, B, A, as in an `ImageData`.
 */
export class Screen {
  width = 0;
  height = 0;
  pixels = new Uint32Array(0);

  /**
   * Keeps the pixels that fit and makes the others black. It gives false when
   * the screen has this size already.
   *
   * @param {number} width
   * @param {number} height
   */
  resize(width, height) {
    if (!width || !height || width > MAX_SIDE || height > MAX_SIDE)
      throw new RecordingError(
        `the screen size ${width}×${height} is not supported`,
      );
    if (width === this.width && height === this.height) return false;
    const pixels = new Uint32Array(width * height).fill(BLACK);
    const kept = Math.min(width, this.width);
    for (let y = 0; y < Math.min(height, this.height); y++) {
      const from = y * this.width;
      pixels.set(this.pixels.subarray(from, from + kept), y * width);
    }
    Object.assign(this, { width, height, pixels });
    return true;
  }
}

async function skip(reader, bytes) {
  for (let left = bytes; left > 0; left -= PIECE_BYTES)
    if (!(await reader.read(Math.min(left, PIECE_BYTES)))) return false;
  return true;
}

/**
 * Reads to the type byte of the next FramebufferUpdate, and skips a Bell and a
 * ServerCutText. `readUpdate` reads the rest, when the update is due.
 *
 * @param {import('./fbStream.js').FbReader} reader
 * @returns {Promise<number|null>} its time in ms, or null at the end
 */
export async function nextUpdate(reader) {
  for (;;) {
    const type = await reader.read(1);
    if (!type) return null;
    const time = reader.elapsed;
    if (type[0] === FRAMEBUFFER_UPDATE) return time;
    if (type[0] === BELL) continue;
    if (type[0] !== SERVER_CUT_TEXT)
      throw new RecordingError(`message type ${type[0]} is not known`);
    const head = await reader.read(7);
    if (!head) return null;
    const length = new DataView(head.buffer, head.byteOffset).getUint32(3);
    if (!(await skip(reader, length))) return null;
  }
}

/**
 * Draws the rest of the update. The first update makes the screen as large as
 * its rectangles, and after that only a DesktopSize changes the size.
 *
 * `box` is `[left, top, right, bottom]`, all inclusive, of the pixels that got
 * a new value, or null.
 *
 * @param {import('./fbStream.js').FbReader} reader
 * @param {Screen} screen
 * @returns {Promise<{ box: number[]|null, resized: boolean }|null>} null when
 *   the file ends in the update
 */
export async function readUpdate(reader, screen) {
  const head = await reader.read(3);
  if (!head) return null;
  const change = { box: null, resized: false };
  const first = screen.width === 0;
  let drawnPixels = 0;
  let resizedPixels = 0;
  const resize = (width, height) => {
    if (!screen.resize(width, height)) return;
    change.resized = true;
    resizedPixels += (width + ROW_PIXELS) * height;
    if (resizedPixels > MAX_RESIZE_PIXELS)
      throw new RecordingError('an update changes the screen size too often');
  };
  for (let n = u16(head, 1); n > 0; n--) {
    const rect = await reader.read(12);
    if (!rect) return null;
    const [x, y, w, h] = [0, 2, 4, 6].map((at) => u16(rect, at));
    const encoding = (u16(rect, 8) << 16) | u16(rect, 10);
    if (encoding === DESKTOP_SIZE) {
      resize(w, h);
      continue;
    }
    if (encoding !== RAW)
      throw new RecordingError(`encoding ${encoding} is not known`);
    if (x + w > screen.width || y + h > screen.height) {
      if (!first) throw new RecordingError('a rectangle is outside the screen');
      resize(Math.max(screen.width, x + w), Math.max(screen.height, y + h));
    }
    drawnPixels += w * h;
    if (drawnPixels > MAX_UPDATE_PIXELS)
      throw new RecordingError('an update draws too many pixels');
    if (!(await readRaw(reader, screen, { x, y, w, h }, change))) return null;
  }
  return change;
}

async function readRaw(reader, { width, pixels }, { x, y, w, h }, change) {
  let [left, top, right, bottom] = change.box ?? [Infinity, Infinity, -1, -1];
  let [col, row] = [x, y];
  for (let bytes = w * h * 4; bytes > 0;) {
    const b = await reader.read(Math.min(bytes, PIECE_BYTES));
    if (!b) return false;
    bytes -= b.length;
    let at = row * width + col;
    for (let i = 0; i < b.length; i += 4) {
      // the file has B, G, R, X
      const pixel = (BLACK | (b[i] << 16) | (b[i + 1] << 8) | b[i + 2]) >>> 0;
      if (pixels[at] !== pixel) {
        pixels[at] = pixel;
        if (col < left) left = col;
        if (col > right) right = col;
        if (row < top) top = row;
        if (row > bottom) bottom = row;
      }
      at++;
      if (++col === x + w) {
        col = x;
        row++;
        at += width - w;
      }
    }
  }
  change.box = right < 0 ? null : [left, top, right, bottom];
  return true;
}
