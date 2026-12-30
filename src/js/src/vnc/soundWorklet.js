// The AudioWorklet processor that plays the sound of a VM. The browser runs
// this file as it is, so it imports nothing. useVncSound.js posts the decoded
// samples as { left, right }. What waits in the queue is delay, so the player
// keeps the queue near TARGET.

const samplesIn = (ms) => Math.round((ms * sampleRate) / 1000);

// the queue that a sound starts with
const TARGET = samplesIn(20);
// a longer queue, as after a stall of the network, drops to TARGET at once
const MAX = samplesIn(100);
// how often the player looks for samples that only add delay
const WINDOW = samplesIn(500);

class VncSoundPlayer extends AudioWorkletProcessor {
  constructor() {
    super();
    this.chunks = [];
    this.queued = 0;
    this.playing = false;
    // samples that went by since the last chunk, while the player is stopped
    this.waited = 0;
    this.startWindow();
    this.port.onmessage = ({ data }) => this.add(data);
  }

  startWindow() {
    this.lowest = Infinity;
    this.measured = 0;
  }

  add({ left, right }) {
    this.chunks.push({ left, right, at: 0 });
    this.queued += left.length;
    this.waited = 0;
    if (this.queued > MAX) this.take(this.queued - TARGET);
  }

  // Takes up to `count` of the oldest samples, into `output` when there is
  // one, and returns how many it took.
  take(count, output) {
    let taken = 0;
    while (taken < count && this.chunks.length) {
      const chunk = this.chunks[0];
      const end = Math.min(chunk.at + count - taken, chunk.left.length);
      output?.[0].set(chunk.left.subarray(chunk.at, end), taken);
      output?.[1].set(chunk.right.subarray(chunk.at, end), taken);
      taken += end - chunk.at;
      chunk.at = end;
      if (end === chunk.left.length) this.chunks.shift();
    }
    this.queued -= taken;
    return taken;
  }

  // The browser gives the output full of zeros.
  process(_, [output]) {
    const block = output[0].length;
    if (!this.playing) {
      if (!this.queued) return true;
      this.waited += block;
      // the end of a short sound never fills the queue, so it plays after a wait
      if (this.queued < TARGET && this.waited < TARGET) return true;
      this.playing = true;
      this.startWindow();
    }
    this.playing = this.take(block, output) === block;

    this.lowest = Math.min(this.lowest, this.queued);
    this.measured += block;
    if (this.measured >= WINDOW) {
      // the queue never went below `lowest`, so those samples were only delay
      if (this.lowest > TARGET) this.take(this.lowest - TARGET / 2);
      this.startWindow();
    }
    return true;
  }
}

registerProcessor('phenix-vnc-sound', VncSoundPlayer);
