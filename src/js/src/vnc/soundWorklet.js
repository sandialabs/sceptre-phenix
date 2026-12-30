// The AudioWorklet processor that plays the sound of a VM. The browser runs
// this file as it is, so it imports nothing. useVncSound.js posts the decoded
// samples as { left, right }. What waits in the queue is delay, and it is also
// what plays while the next sound is late. So the player keeps FLOOR of sound
// in the queue, and more after sound that came late in the last two minutes.

const samplesIn = (ms) => Math.round((ms * sampleRate) / 1000);

// the queue that the player keeps while the sound comes evenly
const FLOOR = samplesIn(120);
// the longest queue that it keeps for sound that comes late
const CEILING = samplesIn(500);
// the longest queue that the player holds: a full one drops to the queue to
// keep
const MOST = 2 * CEILING;
// how often the player looks at how late the sound came
const WINDOW = samplesIn(1000);
// how many windows it remembers
const MEMORY = 120;
// after this long with no sound, as in a longer stall, the next sound is a
// new one
const QUIET = samplesIn(1000);
// How long a new sound says nothing about how late the sound comes: the page
// or the connection can start with it, and then give its start in one burst.
const SETTLE = samplesIn(1000);
// the queue to keep, as a multiple of how late the sound came
const ROOM = 1.5;
// how far the queue can be from the queue to keep
const SLACK = samplesIn(15);
// how much faster or slower the player goes to change the queue: a change
// of pitch that is hard to hear
const NUDGE = 0.005;
// the samples that the player holds, more than MOST
const SIZE = 2 ** 17;

const queueFor = (late) =>
  Math.min(CEILING, Math.max(FLOOR, Math.round(late * ROOM)));

// The value between samples `at` and `at + 1` of `side`, `part` of the way,
// on a curve through the four samples around it.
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
    // how many samples came, and which one plays next
    this.came = 0;
    this.at = 0;
    // how far `at` moves for each sample of output, and what that is to be
    this.step = 1;
    this.goal = 1;
    this.playing = false;
    // samples that went by since the last chunk, while the player is stopped
    this.waited = 0;
    // the clock: samples of output since the start
    this.now = 0;
    // when the last chunk came, and when the sound that it is part of began
    this.last = -Infinity;
    this.began = 0;
    this.keep = FLOOR;
    this.windows = [];
    this.windowEnd = WINDOW;
    this.startWindow();
    this.port.onmessage = ({ data }) => this.add(data);
  }

  startWindow() {
    // the least and the most that the sound was ahead of the clock
    this.low = Infinity;
    this.high = -Infinity;
    // the most that it caught up
    this.rise = 0;
    // the longest queue, and whether the player played all the time
    this.top = 0;
    this.steady = this.playing;
  }

  add({ left, right }) {
    if (this.now - this.last > QUIET) this.began = this.now;
    this.last = this.now;
    // Sound that is late falls behind the clock, and catches up when it
    // comes. A silent VM falls behind too, and never catches up.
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

    // how much the sound caught up, in one window or from one to a later one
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

  // Plays into the output, which the browser gives full of zeros, and returns
  // false when the queue ran dry.
  play([left, right]) {
    for (let i = 0; i < left.length; i++) {
      const at = Math.floor(this.at);
      const part = this.at - at;
      // a value between two samples needs the two samples after it
      if (at + (part ? 2 : 0) >= this.came) return false;
      left[i] = part ? between(this.left, at, part) : this.left[at % SIZE];
      right[i] = part ? between(this.right, at, part) : this.right[at % SIZE];
      this.at += this.step;
      // back to the speed of the sound, at a whole sample
      if (this.step !== this.goal && this.at - Math.floor(this.at) < NUDGE) {
        this.at = Math.floor(this.at);
        this.step = 1;
      }
    }
    return true;
  }

  // Drops all but the newest samples of the queue to keep.
  skip() {
    this.at = this.came - this.keep;
    this.step = this.goal = 1;
  }

  process(_, [output]) {
    this.now += output[0].length;
    if (this.now >= this.windowEnd) this.endWindow();
    // a sound that starts with much more than the queue to keep waited
    // through a stall of seconds, and only its end is new
    const starts = this.now - this.began < SETTLE;
    const held = this.came - this.at;
    const much = Math.max(CEILING, this.keep + FLOOR);
    if (held > much && (starts || held >= MOST)) this.skip();
    if (!this.playing) {
      const queued = this.came - this.at;
      if (!queued) return true;
      this.waited += output[0].length;
      // the end of a short sound never fills the queue, so it plays after a wait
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
