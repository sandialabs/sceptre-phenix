// The AudioWorklet processor that plays the sound of a VM. The browser loads
// this file as is, so it can't import anything. useVncSound.js posts a
// { port, forget } for each connection, and soundConnection.js posts the
// decoded samples on that port as { left, right }. The player's own port takes
// such samples too. Queued sound is delay, but it's also what plays while the
// next chunk is late, so the player keeps FLOOR of it, and more when sound came
// late in the last two minutes. `forget` ends that memory.

const samplesIn = (ms) => Math.round((ms * sampleRate) / 1000);

// the queue to keep while sound arrives evenly
const FLOOR = samplesIn(120);
// the longest queue to keep when sound arrives late
const CEILING = samplesIn(500);
// the longest queue of all: a full one is cut back to the queue to keep
const MOST = 2 * CEILING;
// how often the player measures how late the sound came
const WINDOW = samplesIn(1000);
// how many windows it remembers
const MEMORY = 120;
// after a gap this long (silence or a stall), the next sound is a new one
const QUIET = samplesIn(1000);
// A new sound isn't measured for this long: the connection can start with it,
// and then deliver its start in one burst.
const SETTLE = samplesIn(1000);
// the queue to keep, as a multiple of how late the sound came
const ROOM = 1.5;
// how far the queue can drift from the queue to keep
const SLACK = samplesIn(15);
// how much the player speeds up or slows down to correct the queue: a pitch
// change that is hard to hear
const NUDGE = 0.005;
// the size of the ring buffer in samples, which must be more than MOST
const SIZE = 2 ** 17;

const queueFor = (late) =>
  Math.min(CEILING, Math.max(FLOOR, Math.round(late * ROOM)));

// The value `part` of the way from sample `at` to `at + 1` of `side`, on the
// Catmull-Rom curve between the two, shaped by the sample on each side.
function between(side, at, part) {
  const a = side[(at - 1 + SIZE) % SIZE];
  const b = side[at % SIZE];
  const c = side[(at + 1) % SIZE];
  const d = side[(at + 2) % SIZE];
  const bend = 2 * a - 5 * b + 4 * c - d + part * (3 * (b - c) + d - a);
  return b + 0.5 * part * (c - a + part * bend);
}

class VncSoundPlayer extends AudioWorkletProcessor {
  constructor() {
    super();
    this.left = new Float32Array(SIZE);
    this.right = new Float32Array(SIZE);
    // how many samples have arrived, and which one plays next
    this.came = 0;
    this.at = 0;
    // how far `at` moves per output sample, and the speed the window asks for
    this.step = 1;
    this.goal = 1;
    this.playing = false;
    // output samples since the last chunk, while the player is stopped
    this.waited = 0;
    // the clock: samples of output since the start
    this.now = 0;
    // when the last chunk arrived, and when its sound began
    this.last = -Infinity;
    this.began = 0;
    this.keep = FLOOR;
    this.windows = [];
    this.windowEnd = WINDOW;
    this.startWindow();
    // the port of the connection that it plays
    this.source = null;
    this.port.onmessage = ({ data }) =>
      data.port ? this.listen(data) : this.add(data);
  }

  listen({ port, forget }) {
    // Sound that came while the output was stopped looks late, but it wasn't.
    // The clock stood still too, so the next sound is a new one.
    if (forget) {
      this.windows = [];
      this.startWindow();
      this.keep = FLOOR;
      this.last = -Infinity;
    }
    this.source?.close();
    this.source = port;
    port.onmessage = ({ data }) => this.add(data);
  }

  startWindow() {
    // the least and the most the sound was ahead of the clock
    this.low = Infinity;
    this.high = -Infinity;
    // the most it caught up
    this.rise = 0;
    // the longest queue, and whether the player played the whole window
    this.top = 0;
    this.steady = this.playing;
  }

  add({ left, right }) {
    if (this.now - this.last > QUIET) this.began = this.now;
    this.last = this.now;
    // Late sound falls behind the clock, then catches up when it arrives. A
    // silent VM falls behind too, but never catches up.
    const ahead = this.came - this.now;
    if (this.now - this.began >= SETTLE) {
      this.low = Math.min(this.low, ahead);
      this.high = Math.max(this.high, ahead + left.length);
      this.rise = Math.max(this.rise, ahead + left.length - this.low);
      this.keep = Math.max(this.keep, queueFor(this.rise));
    }

    const start = this.came % SIZE;
    const fits = Math.min(left.length, SIZE - start);
    this.left.set(left.subarray(0, fits), start);
    this.left.set(left.subarray(fits), 0);
    this.right.set(right.subarray(0, fits), start);
    this.right.set(right.subarray(fits), 0);
    this.came += left.length;
    this.waited = 0;

    if (this.came - this.at > MOST) this.at = this.came - MOST;
    this.top = Math.max(this.top, this.came - this.at);
  }

  endWindow() {
    this.windowEnd += WINDOW;
    this.windows.push({ low: this.low, high: this.high, rise: this.rise });
    if (this.windows.length > MEMORY) this.windows.shift();

    // the most the sound caught up, in one window or from one to a later one
    let late = 0;
    let low = Infinity;
    for (const window of this.windows) {
      late = Math.max(late, window.rise, window.high - low);
      low = Math.min(low, window.low);
    }
    this.keep = queueFor(late);

    this.goal = 1;
    if (this.steady && this.top > this.keep + SLACK) this.goal = 1 + NUDGE;
    if (this.steady && this.top < this.keep - SLACK) this.goal = 1 - NUDGE;
    if (this.goal !== 1) this.step = this.goal;
    this.startWindow();
  }

  // Fills the output, which the browser hands over zeroed, and returns false
  // when the queue runs dry.
  play([left, right]) {
    for (let i = 0; i < left.length; i++) {
      const at = Math.floor(this.at);
      const part = this.at - at;
      // a value between two samples needs the two samples after it
      if (at + (part ? 2 : 0) >= this.came) return false;
      left[i] = part ? between(this.left, at, part) : this.left[at % SIZE];
      right[i] = part ? between(this.right, at, part) : this.right[at % SIZE];
      this.at += this.step;
      // back to normal speed, snapped to a whole sample
      if (this.step !== this.goal && this.at - Math.floor(this.at) < NUDGE) {
        this.at = Math.floor(this.at);
        this.step = 1;
      }
    }
    return true;
  }

  // Drops everything but the newest `keep` samples.
  skip() {
    this.at = this.came - this.keep;
    this.step = this.goal = 1;
  }

  process(_, [output]) {
    this.now += output[0].length;
    if (this.now >= this.windowEnd) this.endWindow();
    // a sound that starts with far more than the queue to keep sat through a
    // stall of seconds, so only its end is new
    const starts = this.now - this.began < SETTLE;
    const held = this.came - this.at;
    const much = Math.max(CEILING, this.keep + FLOOR);
    if (held > much && (starts || held >= MOST)) this.skip();
    if (!this.playing) {
      const queued = this.came - this.at;
      if (!queued) return true;
      this.waited += output[0].length;
      // a short sound's end never fills the queue, so it plays after a wait
      if (queued < this.keep && this.waited < this.keep) return true;
      this.playing = true;
    }
    if (!this.play(output)) {
      this.playing = false;
      this.steady = false;
      this.at = this.came;
      this.step = this.goal = 1;
    }
    return true;
  }
}

registerProcessor('phenix-vnc-sound', VncSoundPlayer);
