// The outer layers of a .fb file: one gzip stream, and in it the chunks
// `<ns> <length>\r\n<bytes>\r\n`, whose bytes are RFB server messages.

// Bytes in one chunk, the limit of rfbplay too. The recorders write 4096.
const MAX_CHUNK = 1 << 20;

// Characters in the header line of a chunk, with its line end. A time has 19
// digits at most and a length has 7, so a longer line is not a header.
const MAX_HEADER = 40;

// Bytes that go into the gunzip in one write, and the parts of the file that
// `position` can tell apart.
const MAX_SLICE = 16384;
const POSITIONS = 500;

// Bytes of the buffer for a read across chunks. A larger read makes it larger.
const SCRATCH_BYTES = 65536;

const BAD_GZIP = 'the compressed data is not valid';

/** The file is not one that the player can decode. The message says why. */
export class RecordingError extends Error {}

const nextTask = () => new Promise((resolve) => setTimeout(resolve));

class Gunzip {
  written = 0;
  length = 0;
  cut = false;
  #blocks;
  #writer;
  #reader;
  #feeding = false;
  #fed = false;
  #wake = () => {};
  #closing = false;
  #rest = null; // the output after the last write
  #failure = null;
  #stopped = false;

  constructor(blocks) {
    this.#blocks = blocks;
    const stream = new DecompressionStream('gzip');
    this.#writer = stream.writable.getWriter();
    this.#reader = stream.readable.getReader();
    this.#writer.closed.catch(() => {});
    this.#reader.closed.catch(() => {});
  }

  async #feed() {
    try {
      for await (const { bytes, length } of this.#blocks) {
        this.length = length;
        const part = Math.max(1, Math.ceil(length / POSITIONS));
        const size = Math.min(MAX_SLICE, part);
        for (let at = 0; at < bytes.length; at += size) {
          const slice = bytes.slice(at, at + size);
          await this.#writer.write(slice).catch(() => {
            throw new RecordingError(BAD_GZIP);
          });
          if (this.#stopped) return;
          this.written += slice.length;
        }
      }
    } catch (err) {
      this.#failure ??= err;
    }
    this.#fed = true;
    this.#wake();
  }

  // the next decompressed bytes, or null at the end of the file
  async read() {
    if (!this.#rest) {
      if (!this.#feeding) {
        this.#feeding = true;
        this.#feed();
      }
      const next = this.#reader.read().then(
        ({ done, value }) => (done ? null : value),
        () => this.#broken(),
      );
      // Promise.race with one promise of #feed would keep each read in memory
      // until the end of the file.
      if (!this.#fed)
        await new Promise((resolve) => {
          this.#wake = resolve;
          next.then(resolve);
        });
      if (this.#fed) this.#rest = await this.#drain();
      const bytes = await next;
      if (bytes) return bytes;
    }
    if (this.#rest?.length) return this.#rest.shift();
    if (this.#failure) throw this.#failure;
    return null;
  }

  // Reads all that is left before it closes the stream: a cut stream ends in
  // an error, and then the browsers drop the output that nothing has read.
  async #drain() {
    const rest = [];
    const all = (async () => {
      for (;;) {
        const { done, value } = await this.#reader.read();
        if (done) return;
        rest.push(value);
      }
    })().catch(() => this.#broken());
    await nextTask();
    this.#closing = true;
    this.#writer.close().catch(() => {});
    await all;
    return rest;
  }

  #broken() {
    if (this.#closing) this.cut = true;
    else this.#failure ??= new RecordingError(BAD_GZIP);
    return null;
  }

  cancel() {
    this.#stopped = true;
    this.#reader.cancel().catch(() => {});
    this.#writer.abort().catch(() => {});
  }
}

/**
 * Reads the RFB messages of a .fb file, whose blocks come from
 * `readRecordingFile`.
 */
export class FbReader {
  #gunzip;
  #bytes = new Uint8Array(0);
  #at = 0;
  #left = 0; // bytes of the current chunk that are not read
  #open = false; // the line end of the current chunk is not read
  #scratch = new Uint8Array(SCRATCH_BYTES);
  #ns = 0;
  #cut = false;

  /** @param {AsyncIterable<{ bytes: Uint8Array, length: number }>} blocks */
  constructor(blocks) {
    this.#gunzip = new Gunzip(blocks);
  }

  /** The time in ms of the chunk that holds the last byte that was read. */
  get elapsed() {
    return this.#ns / 1e6;
  }

  /** How many bytes of the file went into the gunzip. */
  get position() {
    return this.#gunzip.written;
  }

  /** The size of the file in bytes. */
  get length() {
    return this.#gunzip.length;
  }

  /** After a `null`: whether the gzip stream or a chunk is cut. */
  get cut() {
    return this.#cut || this.#gunzip.cut;
  }

  async #fill() {
    while (this.#at === this.#bytes.length) {
      const bytes = await this.#gunzip.read();
      if (!bytes) return false;
      this.#bytes = bytes;
      this.#at = 0;
    }
    return true;
  }

  // The next line with its line end, but `max` characters at most. It is ''
  // at the end of the file.
  async #line(max) {
    let line = '';
    while (line.length < max && !line.endsWith('\n')) {
      if (this.#at === this.#bytes.length && !(await this.#fill())) {
        if (line) this.#cut = true;
        return '';
      }
      line += String.fromCharCode(this.#bytes[this.#at++]);
    }
    return line;
  }

  // goes to the bytes of the next chunk, and gives false at the end of the file
  async #chunk() {
    if (this.#open) {
      const end = await this.#line(2);
      if (!end) {
        this.#cut = true;
        return false;
      }
      if (end !== '\r\n') throw new RecordingError('a chunk has no line end');
      this.#open = false;
    }
    const line = await this.#line(MAX_HEADER);
    if (!line) return false;
    const header = /^(\d+) (\d+)\r\n$/.exec(line);
    if (!header) throw new RecordingError('a chunk header is not valid');
    if (Number(header[2]) > MAX_CHUNK)
      throw new RecordingError('a chunk is larger than 1 MiB');
    this.#ns += Number(header[1]);
    this.#left = Number(header[2]);
    this.#open = true;
    return true;
  }

  /**
   * The next `n` bytes of the RFB stream, valid until the next `read`, or
   * `null` when the file ends before them. An error of `blocks` comes after
   * the bytes before it.
   *
   * @param {number} n
   * @returns {Promise<Uint8Array|null>}
   */
  async read(n) {
    if (n > this.#scratch.length) this.#scratch = new Uint8Array(n);
    let have = 0;
    while (have < n) {
      if (this.#left === 0) {
        if (!(await this.#chunk())) return null;
        continue;
      }
      if (this.#at === this.#bytes.length && !(await this.#fill())) {
        this.#cut = true;
        return null;
      }
      const take = Math.min(
        n - have,
        this.#left,
        this.#bytes.length - this.#at,
      );
      const part = this.#bytes.subarray(this.#at, this.#at + take);
      this.#at += take;
      this.#left -= take;
      if (take === n) return part;
      this.#scratch.set(part, have);
      have += take;
    }
    return this.#scratch.subarray(0, n);
  }

  /** Drops the stream. */
  cancel() {
    this.#gunzip.cancel();
  }
}
