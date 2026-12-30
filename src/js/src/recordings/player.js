// The clock of the recording player: it decodes a recording and posts each
// change of the screen when it is due. All times are ms of recording time.
import { FbReader, RecordingError } from './fbStream.js';
import { Screen, nextUpdate, readUpdate } from './rfbFrames.js';

// The recording time without activity that plays before skip idle jumps: long
// enough to read a screen that just changed.
const IDLE_MS = 2000;

// Real time between two status messages while the recording plays or seeks. A
// shorter seek does not show as `seeking`.
const TICK_MS = 250;

// Real time that an update can be late before the playhead goes back to it.
// Less than this is the normal jitter of timers and of the decoder.
const LATE_MS = 500;

// Real time of work after which the player lets messages in: shorter than a
// person notices between a click and its effect.
const BUSY_MS = 50;

// Pixels of the largest box that can be a blinking cursor. The cursor of a VGA
// text console has 9 by 16.
const CURSOR_PIXELS = 1024;

const nextTask = () => new Promise((resolve) => setTimeout(resolve));

function copyBox({ width, pixels }, [left, top, right, bottom]) {
  const w = right - left + 1;
  const copy = new Uint32Array(w * (bottom - top + 1));
  for (let y = top; y <= bottom; y++) {
    const at = y * width + left;
    copy.set(pixels.subarray(at, at + w), (y - top) * w);
  }
  return copy;
}

// Tells a change of the screen from a cursor that blinks: the same small box
// as the time before, with the pixels that it had two changes ago.
class Activity {
  #box = '';
  #last = null;
  #before = null;

  isIn(screen, { box, resized }) {
    if (resized) return true;
    if (!box) return false;
    const [left, top, right, bottom] = box;
    if ((right - left + 1) * (bottom - top + 1) > CURSOR_PIXELS) {
      this.#box = '';
      return true;
    }
    const same = box.join() === this.#box;
    const now = copyBox(screen, box);
    const blink = same && this.#before?.every((p, i) => p === now[i]);
    this.#before = same ? this.#last : null;
    this.#last = now;
    this.#box = box.join();
    return !blink;
  }
}

/**
 * Plays one recording. It starts to play at 1× with skip idle on.
 *
 * It posts `status` and `frame` messages. After a frame it waits for `drawn()`
 * before it posts the next one, which holds all that changed since.
 */
export class Player {
  #open;
  #post;
  #pass = null; // the AbortController of the newest decode loop
  #screen = new Screen();
  #shown = null; // the pixels after the last full update, or null before it
  #activity = new Activity();
  #playing = true;
  #speed = 1;
  #skipIdle = true;
  #target = null; // { time } or { fraction } during a seek
  #from = 0; // where the seek started, in the unit of the target
  #later = 0; // ms to step when a seek by fraction arrives
  #ended = false;
  #cut = false;
  #error = null;
  #base = 0; // the playhead at #since
  #since = null; // real time from which the clock runs, or null
  #decoded = 0; // the time of the newest update that the decoder started
  #active = 0; // the time of the last activity
  #position = 0; // bytes of the file up to the last complete update
  #length = 0;
  #dirty = null; // the box that changed since the last frame
  #drawing = false;
  #wake = () => {};
  #posted = -Infinity; // real time of the last status
  #rested = 0; // real time when messages could last come in

  /**
   * @param {object} options
   * @param {(signal: AbortSignal) => AsyncIterable<{ bytes: Uint8Array,
   *   length: number }>} options.open opens the file from its start
   * @param {(message: object, transfer?: Transferable[]) => void} options.post
   */
  constructor({ open, post }) {
    this.#open = open;
    this.#post = post;
  }

  /** Plays the file from its start. */
  start() {
    this.#begin(null);
  }

  /** Goes on, or starts again after the end or an error. */
  play() {
    this.#playing = true;
    if (this.#ended || this.#error) {
      this.start();
      return;
    }
    this.#setTime(this.#now());
    this.#changed();
  }

  /** Stops the clock. */
  pause() {
    const now = this.#now();
    this.#playing = false;
    this.#setTime(now);
    this.#changed();
  }

  /**
   * Goes to the start. It keeps playing or paused, but plays after the end or
   * an error.
   */
  restart() {
    this.seek({ time: 0 });
  }

  /** @param {number} speed 1 is the speed of the recording */
  setSpeed(speed) {
    this.#setTime(this.#now());
    this.#speed = speed;
    this.#changed();
  }

  /** @param {boolean} on */
  setSkipIdle(on) {
    this.#skipIdle = on;
    this.#changed();
  }

  /**
   * Seeks from the playhead, or from the target of a seek that runs. During a
   * seek by fraction, the step waits until that seek arrives.
   *
   * @param {number} ms less than 0 to go back
   */
  step(ms) {
    if (this.#target && this.#target.time === undefined) {
      this.#later += ms;
      return;
    }
    const from = this.#target?.time ?? this.#now();
    this.seek({ time: Math.max(0, from + ms) });
  }

  /**
   * Seeks to a time or to a part of the file. A recording has no index, so a
   * seek back decodes the file again from its start.
   *
   * @param {{ time: number }|{ fraction: number }} target ms, or 0 to 1
   */
  seek(target) {
    this.#later = 0;
    const back =
      target.time === undefined
        ? target.fraction * this.#length < this.#position
        : target.time < this.#decoded;
    if (this.#ended && !back) {
      this.#status();
      return;
    }
    if (this.#ended || this.#error) this.#playing = true;
    if (back || this.#error) {
      this.#begin(target);
      return;
    }
    this.#from = this.#at(target);
    this.#target = target;
    this.#showLater(target);
    this.#wake();
  }

  /** The page drew the last frame. */
  drawn() {
    this.#drawing = false;
    if (!this.#target) this.#draw();
  }

  #begin(target) {
    this.#pass?.abort();
    this.#pass = new AbortController();
    this.#screen = new Screen();
    this.#shown = null;
    this.#activity = new Activity();
    this.#target = target;
    this.#from = 0;
    this.#ended = false;
    this.#cut = false;
    this.#error = null;
    this.#decoded = 0;
    this.#active = 0;
    this.#position = 0;
    this.#dirty = null;
    this.#setTime(0);
    this.#wake();
    if (target) this.#showLater(target);
    else this.#status();
    this.#run(this.#pass);
  }

  #now() {
    if (this.#since === null) return this.#base;
    return this.#base + (performance.now() - this.#since) * this.#speed;
  }

  // the clock runs only while the recording plays
  #setTime(time) {
    const runs = this.#playing && !this.#ended && !this.#error;
    this.#base = time;
    this.#since = runs ? performance.now() : null;
  }

  #changed() {
    this.#wake();
    this.#status();
  }

  // posts `seeking` when the seek still runs after TICK_MS
  #showLater(target) {
    this.#posted = performance.now();
    setTimeout(() => {
      if (this.#target === target) this.#status();
    }, TICK_MS);
  }

  // where the decoder is, in the unit of the target
  #at(target) {
    return target.time === undefined
      ? this.#position / (this.#length || 1)
      : this.#decoded;
  }

  #state() {
    if (this.#error) return 'error';
    if (this.#ended) return 'ended';
    if (this.#target) return 'seeking';
    if (!this.#shown) return 'loading';
    return this.#playing ? 'playing' : 'paused';
  }

  #progress() {
    const goal = this.#target?.time ?? this.#target?.fraction;
    if (!goal) return 0;
    const done = this.#at(this.#target) - this.#from;
    return Math.min(1, done / (goal - this.#from || 1));
  }

  #status() {
    this.#posted = performance.now();
    this.#post({
      type: 'status',
      state: this.#state(),
      playing: this.#playing,
      time: this.#target ? this.#decoded : this.#now(),
      position: this.#length ? this.#position / this.#length : 0,
      progress: this.#progress(),
      cut: this.#cut,
      error: this.#error,
    });
  }

  #tick() {
    if (performance.now() - this.#posted >= TICK_MS) this.#status();
  }

  // The decode loop. A newer one replaces it, and from then on it must not
  // change anything, also when it waits for the server.
  async #run(pass) {
    const newest = () => pass === this.#pass;
    let reader = null;
    try {
      const blocks = await this.#open(pass.signal);
      if (!newest()) return;
      reader = new FbReader(blocks);
      for (;;) {
        const time = await nextUpdate(reader);
        if (!newest()) return;
        if (time === null) break;
        await this.#due(time, newest);
        if (!newest()) return;
        // before the update is complete, so that a seek back from it is one
        this.#decoded = time;
        const change = await readUpdate(reader, this.#screen);
        if (!newest()) return;
        if (!change) break;
        this.#take(change, reader);
        await this.#rest();
        if (!newest()) return;
      }
      if (!this.#shown) throw new RecordingError('it holds no screen');
      this.#ended = true;
      this.#cut = reader.cut;
      this.#position = this.#length;
      const later = this.#target?.fraction === undefined ? 0 : this.#later;
      this.#stop(reader.elapsed);
      // a step forward from the end has no effect
      if (later < 0) this.step(later);
    } catch (err) {
      if (!newest()) return;
      this.#error = { kind: this.#errorKind(err), reason: err.message };
      this.#stop(this.#decoded);
    } finally {
      reader?.cancel();
      pass.abort();
    }
  }

  // a full update is on the screen
  #take(change, reader) {
    this.#position = reader.position;
    this.#length = reader.length;
    if (this.#activity.isIn(this.#screen, change)) this.#active = this.#decoded;
    this.#mark(change);
    const first = !this.#shown && this.#screen.width > 0;
    if (this.#screen.width) this.#shown = this.#screen.pixels;
    if (this.#target) return;
    this.#draw();
    if (first) this.#status();
  }

  #stop(time) {
    this.#target = null;
    this.#setTime(time);
    this.#draw();
    this.#status();
  }

  #errorKind(err) {
    if (!(err instanceof RecordingError)) return 'load';
    return this.#shown ? 'damaged' : 'format';
  }

  // returns when the update at `time` can go on the screen
  async #due(time, newest) {
    while (newest()) {
      if (this.#target && this.#shown && this.#reached(time)) {
        this.#setTime(Math.max(this.#target.time ?? 0, this.#decoded));
        this.#active = this.#base;
        this.#target = null;
        this.#draw();
        this.#status();
        if (this.#later) {
          this.step(this.#later);
          continue;
        }
      }
      if (this.#target) return;
      if (!this.#shown) {
        this.#setTime(time);
        return;
      }
      if (!this.#playing) {
        await this.#sleep();
        continue;
      }
      const due = this.#skipIdle
        ? Math.min(time, this.#active + IDLE_MS)
        : time;
      const now = this.#now();
      if (now >= due) {
        const late = (now - time) / this.#speed;
        if (late < 0 || late > LATE_MS) this.#setTime(time);
        this.#tick();
        return;
      }
      this.#tick();
      await this.#sleep(Math.min((due - now) / this.#speed, TICK_MS));
    }
  }

  // whether the seek ends before the update at `time`
  #reached(time) {
    return this.#target.time === undefined
      ? this.#position >= this.#target.fraction * this.#length
      : time > this.#target.time;
  }

  // a control ends it, or the time in ms
  #sleep(ms) {
    return new Promise((resolve) => {
      const timer = ms === undefined ? undefined : setTimeout(resolve, ms);
      this.#wake = () => {
        clearTimeout(timer);
        resolve();
      };
    });
  }

  // lets messages in after BUSY_MS of work
  async #rest() {
    if (performance.now() - this.#rested < BUSY_MS) return;
    await nextTask();
    this.#rested = performance.now();
    if (this.#target) this.#tick();
  }

  #mark({ box, resized }) {
    const { width, height } = this.#screen;
    if (resized) {
      this.#dirty = [0, 0, width - 1, height - 1];
    } else if (box) {
      const dirty = this.#dirty ?? box;
      this.#dirty = [
        Math.min(dirty[0], box[0]),
        Math.min(dirty[1], box[1]),
        Math.max(dirty[2], box[2]),
        Math.max(dirty[3], box[3]),
      ];
    }
  }

  #draw() {
    if (this.#drawing || !this.#dirty) return;
    // an update that is not complete changed the size: the box is of the old one
    if (this.#screen.pixels !== this.#shown) return;
    const { width, height } = this.#screen;
    const [x, y, right, bottom] = this.#dirty;
    const [w, h] = [right - x + 1, bottom - y + 1];
    const pixels = copyBox(this.#screen, this.#dirty).buffer;
    this.#dirty = null;
    this.#drawing = true;
    this.#post({ type: 'frame', width, height, x, y, w, h, pixels }, [pixels]);
  }
}
