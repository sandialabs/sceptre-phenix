// @vitest-environment node
// The VM sound player: how long its queue is (that's the delay it adds) and
// what it plays when sound comes late. The file runs the way the browser runs
// it: as a plain script in a scope that has the AudioWorklet globals.
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';

import { describe, expect, it } from 'vitest';

const RATE = 48_000;
const BLOCK = 128;
const CHUNK = 480;
const ms = (count) => (count * RATE) / 1000;
const inMs = (samples) => (samples * 1000) / RATE;

const source = readFileSync(
  new URL('../src/vnc/soundWorklet.js', import.meta.url),
  'utf8',
);

function newPlayer() {
  const registered = {};
  class AudioWorkletProcessor {
    port = { onmessage: null };
  }
  runInNewContext(source, {
    AudioWorkletProcessor,
    sampleRate: RATE,
    registerProcessor: (name, type) => (registered[name] = type),
  });
  const player = new registered['phenix-vnc-sound']();
  const postTo =
    (port) =>
    (count, left = 1, right = left) =>
      port.onmessage({
        data: {
          left: new Float32Array(count).fill(left),
          right: new Float32Array(count).fill(right),
        },
      });

  return {
    // the player gets `count` samples, one value per side
    post: postTo(player.port),
    // The page posts the port of a new connection. Returns the post() of its
    // other end, which does nothing once the player closed the port.
    connect(forget = false) {
      const port = {
        close() {
          this.onmessage = () => {};
        },
      };
      player.port.onmessage({ data: { port, forget } });
      return postTo(port);
    },
    // the player gets one chunk whose samples are their own numbers, negated on
    // the right side
    postNumbered(first) {
      const left = Float32Array.from({ length: CHUNK }, (_, i) => first + i);
      player.port.onmessage({ data: { left, right: left.map((n) => -n) } });
    },
    // the player gets one chunk with each sample's number on the right side and
    // `tone` of that number on the left
    postTone(first, tone) {
      const right = Float32Array.from({ length: CHUNK }, (_, i) => first + i);
      player.port.onmessage({ data: { left: right.map(tone), right } });
    },
    // One block of output per side, as the browser asks for it. It's Float64,
    // wider than a browser's output, so a value between two samples shows
    // exactly.
    block() {
      const output = [new Float64Array(BLOCK), new Float64Array(BLOCK)];
      expect(player.process([], [output])).toBe(true);
      return { left: [...output[0]], right: [...output[1]] };
    },
  };
}

// the left side of the next `count` blocks
const blocks = (player, count) =>
  Array.from({ length: count }, () => player.block().left).flat();
const silent = (samples) => samples.every((sample) => sample === 0);

// The player gets a 10 ms chunk for each value, 10 ms apart, the way sound
// arrives when it comes evenly. Returns what plays in that time. The right
// side gets the negated value.
function evenly(player, values) {
  const played = { left: [], right: [] };
  values.forEach((value, i) => {
    player.post(ms(10), value, -value);
    while (played.left.length < (i + 1) * CHUNK) {
      const { left, right } = player.block();
      played.left.push(...left);
      played.right.push(...right);
    }
  });
  return played;
}

// How late a chunk arrives when nothing arrives for `length` ms from `start`,
// as when the network or the worker stalls. `each` repeats the stall.
const stall =
  (start, length, each = Infinity) =>
  (at) => {
    const into = at < start ? -1 : (at - start) % each;
    return into >= 0 && into < length ? length - into : 0;
  };

/**
 * Plays `seconds` of sound from a VM that makes a 10 ms chunk every 10 ms.
 * Each sample is its own number, from 1, so the output shows which sample
 * plays when.
 *
 * @param {ReturnType<typeof newPlayer>} player
 * @param {number} seconds
 * @param {object} [how]
 * @param {(at: number) => number} [how.late] how many ms late the chunk of
 *   `at` ms arrives. Chunks arrive in order, so a late chunk holds back the
 *   ones after it.
 * @param {number} [how.speed] the VM's clock relative to the output's clock
 * @param {(at: number) => boolean} [how.sound] false while the VM is silent
 * @returns the gaps and the cuts inside a sound, in ms, the range of the
 *   speed, the delay in each second that had sound, and the last samples
 */
function listen(
  player,
  seconds,
  { late = () => 0, speed = 1, sound = () => true } = {},
) {
  const heard = { gaps: [], cuts: [], fastest: 1, slowest: 1, delay: [] };
  const coming = [];
  // the first sample of each sound after the first one
  const starts = [];
  let made = 0;
  let came = 0;
  let wasSilent = false;
  let last = 0;
  let zeros = 0;
  let sidesAgree = true;

  for (let now = 0; now < seconds * RATE; now += BLOCK) {
    for (; ((made + 1) * CHUNK) / speed <= now; made++) {
      const at = (made + 1) * 10;
      if (!sound(at)) {
        wasSilent = true;
        continue;
      }
      if (wasSilent) starts.push(made * CHUNK + 1);
      wasSilent = false;
      came = Math.max(came, ((made + 1) * CHUNK) / speed + ms(late(at)));
      coming.push({ came, first: made * CHUNK + 1 });
    }
    while (coming[0]?.came <= now) player.postNumbered(coming.shift().first);

    const { left, right } = player.block();
    sidesAgree &&= right.every((sample, i) => sample === -left[i]);
    heard.end = left;
    left.forEach((sample, i) => {
      if (!sample) return void (zeros += 1);
      let sameSound = last > 0;
      for (; starts[0] <= sample; starts.shift()) sameSound = false;
      if (sameSound && zeros) heard.gaps.push(Math.round(inMs(zeros)));
      if (sameSound && sample - last > 2) {
        heard.cuts.push(Math.round(inMs(sample - last - 1)));
      }
      if (sameSound && !zeros) {
        heard.fastest = Math.max(heard.fastest, sample - last);
        heard.slowest = Math.min(heard.slowest, sample - last);
      }
      // how long ago the VM made the sample that plays now
      if (i === 0 || !sameSound) {
        heard.delay[Math.floor(now / RATE)] ??= Math.round(
          inMs(now + i - (sample - 1) / speed),
        );
      }
      zeros = 0;
      last = sample;
    });
  }
  // the right side plays what the left side plays, at each speed
  expect(sidesAgree).toBe(true);
  return heard;
}

describe('the start of a sound', () => {
  it('plays nothing before the queue holds 120 ms', () => {
    const player = newPlayer();
    expect(silent(blocks(player, 100))).toBe(true);
    const first = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11];
    expect(silent(evenly(player, first).left)).toBe(true);
    player.post(ms(10), 12);
    expect(blocks(player, 1)).toEqual(Array(BLOCK).fill(1));
  });

  it('plays the end of a sound that is too short for the queue after 120 ms, not with the next sound', () => {
    const player = newPlayer();
    player.post(ms(10));
    const played = blocks(player, Math.ceil(ms(160) / BLOCK));
    expect(played.filter(Boolean)).toHaveLength(ms(10));
    expect(played.findIndex(Boolean)).toBeGreaterThanOrEqual(
      ms(120) - 2 * BLOCK,
    );
  });

  it('waits again at the next sound after one that was too short for the queue', () => {
    const player = newPlayer();
    player.post(ms(10));
    expect(silent(blocks(player, Math.ceil(ms(160) / BLOCK)))).toBe(false);
    player.post(ms(10));
    expect(silent(blocks(player, 1))).toBe(true);
  });

  it('fills with silence when the queue runs dry, and waits for 120 ms again', () => {
    const player = newPlayer();
    const played = [
      ...evenly(player, Array(12).fill(1)).left,
      ...blocks(player, 50),
    ];
    expect(played.filter(Boolean)).toHaveLength(ms(120));
    expect(silent(played.slice(-BLOCK))).toBe(true);
    player.post(ms(10), 2);
    expect(silent(blocks(player, 1))).toBe(true);
  });

  it('starts each sound of a VM that is silent between its sounds with 120 ms', () => {
    // a silent VM sends nothing, and that doesn't count as late sound
    const heard = listen(newPlayer(), 60, {
      sound: (at) => at % 2000 <= 300,
    });
    expect(heard.delay.at(-1)).toBeGreaterThanOrEqual(120);
    expect(heard.delay.at(-1)).toBeLessThan(145);
    expect(heard.gaps).toEqual([]);
  });
});

describe('the port of a connection', () => {
  const SOUND = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12];

  it('brings its sound to the player', () => {
    const player = newPlayer();
    const post = player.connect();
    for (const value of SOUND) post(ms(10), value, -value);
    expect(player.block()).toEqual({
      left: Array(BLOCK).fill(1),
      right: Array(BLOCK).fill(-1),
    });
  });

  it('brings no more sound once the next connection gave its port', () => {
    const player = newPlayer();
    const before = player.connect();
    const post = player.connect();
    for (const value of SOUND) before(ms(10), 100 + value);
    expect(silent(blocks(player, 1))).toBe(true);
    for (const value of SOUND) post(ms(10), value);
    expect(blocks(player, 1)).toEqual(Array(BLOCK).fill(1));
  });

  // how many ms of sound the player wants before it plays, once its queue is
  // empty
  function wants(player, post) {
    while (!silent(blocks(player, 1)));
    let count = 0;
    do {
      post(ms(10));
      count += 10;
    } while (silent(blocks(player, Math.ceil(ms(10) / BLOCK))));
    return count;
  }

  // What it wants from a connection at its start and a second later. Before
  // that, 200 ms of sound came in no time, two times with a second between.
  function queuesAfterBursts(forget) {
    const player = newPlayer();
    const burst = () => {
      for (let i = 0; i < 20; i++) player.post(ms(10));
    };
    evenly(player, Array(200).fill(1));
    burst();
    evenly(player, Array(100).fill(1));
    burst();
    const post = player.connect(forget);
    const atStart = wants(player, post);
    blocks(player, ms(1000) / BLOCK);
    return [atStart, wants(player, post)];
  }

  it('keeps the longer queue of late sound for the next connection', () => {
    for (const queue of queuesAfterBursts(false)) {
      expect(queue).toBeGreaterThanOrEqual(1.5 * 200);
    }
  });

  it('goes back to 120 ms when the player is told to forget', () => {
    expect(queuesAfterBursts(true)).toEqual([120, 120]);
  });

  it('takes the next sound for a new one when it is told to forget, so its start burst is not late sound', () => {
    const player = newPlayer();
    evenly(player, Array(200).fill(1));
    const post = player.connect(true);
    blocks(player, Math.ceil(ms(100) / BLOCK));
    for (let i = 0; i < 20; i++) post(ms(10));
    blocks(player, ms(2000) / BLOCK);
    expect(wants(player, post)).toBe(120);
  });
});

describe('sound that comes late', () => {
  it('plays through a stall that is shorter than the queue', () => {
    const heard = listen(newPlayer(), 10, { late: stall(3000, 80) });
    expect(heard.gaps).toEqual([]);
    expect(heard.cuts).toEqual([]);
  });

  it('has one gap in a stall that is longer than the queue, and then plays all of the late sound', () => {
    const heard = listen(newPlayer(), 10, { late: stall(3000, 150) });
    expect(heard.gaps).toHaveLength(1);
    expect(heard.cuts).toEqual([]);
  });

  it('has no other gap when the stall repeats, with a queue of 1.5 times the stall', () => {
    const heard = listen(newPlayer(), 60, { late: stall(3000, 150, 2000) });
    expect(heard.gaps).toHaveLength(1);
    expect(heard.cuts).toEqual([]);
    expect(heard.delay.at(-1)).toBeGreaterThan(1.4 * 150);
    expect(heard.delay.at(-1)).toBeLessThan(1.5 * 150 + 50);
  });

  it('makes the queue longer for a stall that it played through, half a percent slower', () => {
    const heard = listen(newPlayer(), 60, { late: stall(3000, 90, 2000) });
    expect(heard.gaps).toEqual([]);
    expect(heard.delay.at(-1)).toBeGreaterThan(heard.delay[2] + 10);
    // half a percent slower, and less for the one sample at which it stops
    expect(heard.slowest).toBeLessThan(0.996);
    expect(heard.slowest).toBeGreaterThanOrEqual(0.99 - 1e-6);
  });

  it('counts late sound that catches up over some seconds', () => {
    // 300 ms late at 3 s, and on time again at 6 s
    const heard = listen(newPlayer(), 30, {
      late: (at) => (at < 3000 || at > 6000 ? 0 : (6000 - at) / 10),
    });
    expect(heard.delay.at(-1)).toBeGreaterThan(400);
  });

  it('keeps a queue of 500 ms at most', () => {
    const heard = listen(newPlayer(), 30, { late: stall(3000, 450) });
    expect(heard.gaps).toHaveLength(1);
    expect(heard.delay.at(-1)).toBeGreaterThan(480);
    expect(heard.delay.at(-1)).toBeLessThan(530);
  });

  it('goes back to 120 ms two minutes after the last stall, half a percent faster and without a cut', () => {
    const heard = listen(newPlayer(), 200, { late: stall(3000, 150) });
    expect(heard.gaps).toHaveLength(1);
    expect(heard.cuts).toEqual([]);
    expect(heard.delay[100]).toBeGreaterThan(200);
    expect(heard.delay.at(-1)).toBeLessThan(145);
    expect(heard.fastest).toBeGreaterThan(1.004);
    expect(heard.fastest).toBeLessThanOrEqual(1.005 + 1e-6);
    // back at the sound's own speed, the samples play unchanged
    expect(heard.end.every(Number.isInteger)).toBe(true);
  });

  it('never holds more than 1 s, and then plays the newest 500 ms', () => {
    const player = newPlayer();
    // 2 s into a sound, 1 s arrives in one burst, as when the output stalled
    evenly(player, Array(200).fill(1));
    for (let i = 1; i <= 100; i++) player.post(ms(10), 1000 + i);
    const played = blocks(player, Math.ceil(ms(1200) / BLOCK)).filter(Boolean);
    expect(played[0]).toBeGreaterThan(1001);
    expect(played.at(-1)).toBe(1100);
    expect(played.length).toBeLessThanOrEqual(ms(620));
    expect(played.length).toBeGreaterThanOrEqual(ms(500));
  });
});

describe('a sound that starts in one burst', () => {
  // a burst at the start can just be the connection starting up,
  // so it says nothing about how late the sound will be after that
  it.each([
    ['first sound', 0],
    ['next sound, after 3 s of silence,', 8000],
  ])(
    'plays all of the burst in which the %s starts, and goes back to 120 ms',
    (_, start) => {
      const heard = listen(newPlayer(), 70, {
        sound: (at) => at <= 5000 || at > 8000,
        late: stall(start, 200),
      });
      expect(heard.gaps).toEqual([]);
      expect(heard.cuts).toEqual([]);
      expect(heard.delay[start / 1000]).toBeGreaterThan(190);
      expect(heard.delay.at(-1)).toBeLessThan(145);
    },
  );

  it('plays only the newest 120 ms of a start of more than 500 ms, as after a stall of seconds', () => {
    const player = newPlayer();
    for (let i = 1; i <= 51; i++) player.post(ms(10), i);
    expect(blocks(player, 1)[0]).toBe(40);
  });

  it('leaves a start of up to 500 ms alone', () => {
    const player = newPlayer();
    for (let i = 1; i <= 50; i++) player.post(ms(10), i);
    expect(blocks(player, 1)[0]).toBe(1);
  });

  it('does not cut the start of a sound while the queue is 500 ms', () => {
    const heard = listen(newPlayer(), 15, {
      sound: (at) => at <= 6000 || at > 9000,
      late: stall(3000, 450),
    });
    expect(heard.delay.at(-1)).toBeGreaterThan(480);
    expect(heard.cuts).toEqual([]);
  });

  it('is back at 120 ms at once after a stall of 2 s', () => {
    const heard = listen(newPlayer(), 12, { late: stall(3000, 2000) });
    expect(heard.cuts).toHaveLength(1);
    expect(heard.delay[6]).toBeLessThan(145);
    expect(heard.delay.at(-1)).toBeLessThan(145);
  });

  it('does not take a stall in the first second of a sound for late sound', () => {
    const heard = listen(newPlayer(), 40, { late: stall(600, 200) });
    expect(heard.cuts).toEqual([]);
    expect(heard.delay.at(-1)).toBeLessThan(145);
  });

  it('takes a stall for late sound from one second after the start', () => {
    const heard = listen(newPlayer(), 30, { late: stall(1100, 200) });
    expect(heard.gaps).toHaveLength(1);
    expect(heard.delay.at(-1)).toBeGreaterThan(1.4 * 200);
  });
});

describe('a VM whose clock is not the clock of the output', () => {
  it.each([
    ['fast', 1.001],
    ['slow', 0.999],
  ])('plays a VM that is 0.1 percent %s without a gap or a cut', (_, speed) => {
    const heard = listen(newPlayer(), 300, { speed });
    expect(heard.gaps).toEqual([]);
    expect(heard.cuts).toEqual([]);
    expect(Math.max(...heard.delay.filter(Boolean))).toBeLessThan(260);
    expect(Math.min(...heard.delay.filter(Boolean))).toBeGreaterThan(40);
  });
});

it('plays a curve between two samples at a changed speed, not a straight line', () => {
  const player = newPlayer();
  // a tone of 3 kHz
  const tone = (number) => Math.sin((2 * Math.PI * number) / 16);
  // the sound starts with a 300 ms burst, so the player speeds up
  let made = 0;
  for (; made < 30; made++) player.postTone(made * CHUNK + 1, tone);
  let betweenSamples = 0;
  let off = 0;
  for (let now = 0; now < 4 * RATE; now += BLOCK) {
    for (; (made - 29) * CHUNK <= now; made++) {
      player.postTone(made * CHUNK + 1, tone);
    }
    const { left, right } = player.block();
    right.forEach((number, i) => {
      if (Number.isInteger(number)) return;
      betweenSamples += 1;
      off = Math.max(off, Math.abs(left[i] - tone(number)));
    });
  }
  expect(betweenSamples).toBeGreaterThan(RATE);
  // a straight line is up to 0.019 off this tone
  expect(off).toBeLessThan(0.003);
});

it('keeps left and right apart, in order, across chunks', () => {
  const player = newPlayer();
  const { left, right } = evenly(
    player,
    Array.from({ length: 16 }, (_, i) => i + 1),
  );
  const start = left.findIndex(Boolean);
  const chunk = (value) => Array(ms(10)).fill(value);
  expect(left.slice(start, start + ms(30))).toEqual([1, 2, 3].flatMap(chunk));
  expect(right.slice(start, start + ms(30))).toEqual(
    [-1, -2, -3].flatMap(chunk),
  );
});
