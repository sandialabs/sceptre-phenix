// Reads the framebuffer recordings that minimega writes (`vnc record fb`), as
// minimega's rfbplay does: a gzip stream of chunks, each a header line
// "<nanoseconds since the previous chunk> <length>\r\n", the bytes that the
// VM's VNC server sent, and "\r\n". The bytes are RFB FramebufferUpdate
// messages in the pixel format minimega's recorder asks for (32 bits per
// pixel, little endian, red at bit 16, green at 8, blue at 0) with the Raw
// and DesktopSize encodings. The chunk limit is rfbplay's; the desktop limit
// is tighter than rfbplay's 8192, as the guest sets its screen size and the
// browser holds the canvas and an update's pixels in memory.

// the largest chunk, in bytes; the recorder writes at most 4096
export const MAX_CHUNK = 1 << 20;
// the largest x + width and y + height of a rectangle: 4096 × 4096 RGBA, the
// canvas and one update are at most 64 MiB each
export const MAX_RECT_DIM = 4096;
// the most pixels of the rectangles of one update: one full desktop
const MAX_UPDATE_PIXELS = MAX_RECT_DIM * MAX_RECT_DIM;
// the longest chunk header line: two 64-bit numbers and a space
const MAX_HEADER = 64;

export const RAW_ENCODING = 0;
export const DESKTOP_SIZE_ENCODING = -223;

/** An error of a recording that the viewer cannot read further. */
export class RecordingError extends Error {
  constructor(message) {
    super(message);
    this.name = 'RecordingError';
  }
}

/**
 * Reads exact counts of bytes, and lines, from an async source of
 * Uint8Arrays (a ReadableStream reader's read results, or any async
 * iterator).
 */
class ByteReader {
  constructor(next) {
    // next() resolves { value, done } as a stream reader's read does
    this.next = next;
    this.chunks = [];
    this.length = 0;
    this.done = false;
  }

  // reads one more source chunk; false at the end
  async fill() {
    if (this.done) return false;
    const { value, done } = await this.next();
    if (done) {
      this.done = true;
      return false;
    }
    if (value?.length) {
      this.chunks.push(value);
      this.length += value.length;
    }
    return true;
  }

  // resolves true once n bytes are buffered, false if the source ends first
  async want(n) {
    while (this.length < n) {
      if (!(await this.fill())) return false;
    }
    return true;
  }

  // takes n buffered bytes as one Uint8Array
  take(n) {
    const out = new Uint8Array(n);
    let at = 0;
    while (at < n) {
      const head = this.chunks[0];
      const used = Math.min(head.length, n - at);
      out.set(head.subarray(0, used), at);
      at += used;
      if (used === head.length) this.chunks.shift();
      else this.chunks[0] = head.subarray(used);
    }
    this.length -= n;
    return out;
  }

  /** Resolves n bytes, or null when the source ends before any of them. */
  async read(n) {
    if (!(await this.want(n))) {
      if (this.length === 0) return null;
      throw new RecordingError(
        `the recording ends ${this.length} bytes into a ${n} byte field`,
      );
    }
    return this.take(n);
  }

  /** Resolves the next line without "\r\n", or null at the end. */
  async readLine(max) {
    for (;;) {
      const all = this.peekAll();
      const end = all.indexOf(0x0a);
      if (end >= 0) {
        if (end > max + 1) {
          throw new RecordingError('a chunk header line is too long');
        }
        const line = this.take(end + 1);
        const text = new TextDecoder().decode(line.subarray(0, end));
        return text.endsWith('\r') ? text.slice(0, -1) : text;
      }
      if (all.length > max + 1) {
        throw new RecordingError('a chunk header line is too long');
      }
      if (!(await this.fill())) {
        if (this.length === 0) return null;
        throw new RecordingError('the recording ends in a chunk header');
      }
    }
  }

  // the buffered bytes, joined into the first chunk
  peekAll() {
    if (this.chunks.length > 1) {
      const all = this.take(this.length);
      this.chunks = [all];
      this.length = all.length;
    }
    return this.chunks[0] ?? new Uint8Array(0);
  }
}

/**
 * Reads the server bytes of a recording's chunks. `elapsed` is the sum of
 * the chunk delays, in nanoseconds, up to the last chunk read: the recording
 * time of the next byte, as rfbplay counts it.
 */
export class RecordingReader {
  constructor(next) {
    this.file = new ByteReader(next);
    this.data = new ByteReader(() => this.nextChunk());
    this.elapsed = 0;
  }

  async nextChunk() {
    const line = await this.file.readLine(MAX_HEADER);
    if (line === null) return { done: true };
    const match = /^(-?\d{1,19}) (\d{1,19})$/.exec(line);
    if (!match) throw new RecordingError('a chunk header is malformed');
    const length = Number(match[2]);
    if (length > MAX_CHUNK) {
      throw new RecordingError(
        `a chunk has ${length} bytes, the limit is ${MAX_CHUNK}`,
      );
    }
    this.elapsed += Number(match[1]);
    const bytes = length ? await this.file.read(length) : new Uint8Array(0);
    if (bytes === null) throw new RecordingError('a chunk has no data');
    const end = await this.file.read(2);
    if (end === null || end[0] !== 0x0d || end[1] !== 0x0a) {
      throw new RecordingError('a chunk does not end with "\\r\\n"');
    }
    return { value: bytes, done: false };
  }

  /** Resolves n server bytes, or null at the end of the recording. */
  read(n) {
    return this.data.read(n);
  }
}

const u16 = (b, at) => (b[at] << 8) | b[at + 1];
const i32 = (b, at) =>
  (b[at] << 24) | (b[at + 1] << 16) | (b[at + 2] << 8) | b[at + 3];

/**
 * Converts raw pixels in minimega's recording format (B, G, R, unused) to
 * RGBA, in place.
 */
export function bgrxToRgba(pixels) {
  for (let i = 0; i < pixels.length; i += 4) {
    const blue = pixels[i];
    pixels[i] = pixels[i + 2];
    pixels[i + 2] = blue;
    pixels[i + 3] = 255;
  }
  return pixels;
}

/**
 * Yields the FramebufferUpdates of a recording: `{ elapsed, rects }`, where
 * elapsed is in nanoseconds and each rect is `{ x, y, width, height,
 * encoding, pixels }`, pixels RGBA for Raw and null for DesktopSize. It
 * throws a RecordingError for data that rfbplay refuses too.
 *
 * @param {RecordingReader} reader
 */
export async function* readUpdates(reader) {
  for (;;) {
    const type = await reader.read(1);
    if (type === null) return;
    if (type[0] !== 0) {
      throw new RecordingError(
        `the recording has a server message of type ${type[0]}, not a framebuffer update`,
      );
    }
    const elapsed = reader.elapsed;
    const head = await reader.read(3);
    if (head === null) throw new RecordingError('an update has no header');
    const count = u16(head, 1);
    const rects = [];
    let pixels = MAX_UPDATE_PIXELS;
    for (let i = 0; i < count; i++) {
      const field = await reader.read(12);
      if (field === null) throw new RecordingError('a rectangle is missing');
      const rect = {
        x: u16(field, 0),
        y: u16(field, 2),
        width: u16(field, 4),
        height: u16(field, 6),
        encoding: i32(field, 8),
        pixels: null,
      };
      if (
        rect.x + rect.width > MAX_RECT_DIM ||
        rect.y + rect.height > MAX_RECT_DIM
      ) {
        throw new RecordingError(
          `a rectangle is outside the ${MAX_RECT_DIM} × ${MAX_RECT_DIM} limit`,
        );
      }
      if (rect.encoding === RAW_ENCODING) {
        const area = rect.width * rect.height;
        if (area > pixels) {
          throw new RecordingError('an update is larger than one desktop');
        }
        pixels -= area;
        const data = area ? await reader.read(area * 4) : new Uint8Array(0);
        if (data === null) throw new RecordingError('a rectangle has no data');
        rect.pixels = bgrxToRgba(new Uint8ClampedArray(data.buffer));
      } else if (rect.encoding !== DESKTOP_SIZE_ENCODING) {
        throw new RecordingError(
          `a rectangle has the encoding ${rect.encoding}, not Raw or DesktopSize`,
        );
      }
      rects.push(rect);
    }
    yield { elapsed, rects };
  }
}

/**
 * The reader of a gzip-compressed recording in `bytes` (an ArrayBuffer or
 * a Uint8Array), decompressed as it is read, and the function that stops
 * it.
 */
export function openRecording(bytes) {
  const stream = new Blob([bytes])
    .stream()
    .pipeThrough(new DecompressionStream('gzip'));
  const source = stream.getReader();
  return {
    reader: new RecordingReader(async () => {
      try {
        return await source.read();
      } catch (err) {
        throw new RecordingError(`the recording is not gzip data: ${err}`);
      }
    }),
    close: () => source.cancel().catch(() => {}),
  };
}

/**
 * The size of the canvas after an update: a DesktopSize sets it, and a
 * rectangle past it grows it, as rfbplay's canvas does.
 */
export function canvasSize(size, rects) {
  let { width, height } = size;
  for (const rect of rects) {
    if (rect.encoding === DESKTOP_SIZE_ENCODING) {
      ({ width, height } = rect);
    } else {
      width = Math.max(width, rect.x + rect.width);
      height = Math.max(height, rect.y + rect.height);
    }
  }
  return { width, height };
}
