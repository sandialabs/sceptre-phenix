// @vitest-environment node
// The player of the VM sound: how long its queue is, which is the delay that it
// adds, and what it plays. The file runs as in the browser: a plain script in a
// scope that has the names of an AudioWorklet.
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';

import { describe, expect, it } from 'vitest';

const RATE = 48_000;
const BLOCK = 128;
const ms = (count) => (count * RATE) / 1000;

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

  return {
    // the page posts `count` samples, all of one value for each side
    post(count, left = 1, right = left) {
      player.port.onmessage({
        data: {
          left: new Float32Array(count).fill(left),
          right: new Float32Array(count).fill(right),
        },
      });
    },
    // one block of output for each side, as the browser asks for it
    block() {
      const output = [new Float32Array(BLOCK), new Float32Array(BLOCK)];
      expect(player.process([], [output])).toBe(true);
      return { left: [...output[0]], right: [...output[1]] };
    },
  };
}

// the left side of the next `count` blocks
const blocks = (player, count) =>
  Array.from({ length: count }, () => player.block().left).flat();
const silent = (samples) => samples.every((sample) => sample === 0);

describe('the start of a sound', () => {
  it('plays nothing before the queue holds 20 ms', () => {
    const player = newPlayer();
    expect(silent(blocks(player, 100))).toBe(true);
    player.post(ms(10));
    expect(silent(blocks(player, 3))).toBe(true);
    player.post(ms(10));
    expect(blocks(player, 1)).toEqual(Array(BLOCK).fill(1));
  });

  it('plays the end of a sound that is too short for the queue after 20 ms, not with the next sound', () => {
    const player = newPlayer();
    player.post(ms(10));
    const played = blocks(player, Math.ceil(ms(40) / BLOCK));
    expect(played.filter(Boolean)).toHaveLength(ms(10));
    expect(played.findIndex(Boolean)).toBeGreaterThanOrEqual(
      ms(20) - 2 * BLOCK,
    );
  });

  it('waits again at the next sound after one that was too short for the queue', () => {
    const player = newPlayer();
    player.post(ms(10));
    expect(silent(blocks(player, Math.ceil(ms(40) / BLOCK)))).toBe(false);
    player.post(ms(10));
    expect(silent(blocks(player, 1))).toBe(true);
  });

  it('fills with silence when the queue runs dry, and waits for 20 ms again', () => {
    const player = newPlayer();
    player.post(ms(20));
    const played = blocks(player, 8);
    expect(played).toHaveLength(8 * BLOCK);
    expect(played.filter(Boolean)).toHaveLength(ms(20));
    expect(silent(played.slice(ms(20)))).toBe(true);
    player.post(ms(10), 2);
    expect(silent(blocks(player, 1))).toBe(true);
  });
});

describe('the delay', () => {
  it('stays near 20 ms in 60 s of sound that comes 1 percent too fast', () => {
    const player = newPlayer();
    let chunks = 0;
    const behind = [];
    for (let at = 0; at < 60 * RATE; at += BLOCK) {
      while ((chunks * ms(10)) / 1.01 <= at) player.post(ms(10), ++chunks);
      const playing = player.block().left[0];
      if (playing) behind.push(chunks - playing);
    }
    // chunks of 10 ms between the one that plays and the newest one
    expect(Math.max(...behind)).toBeLessThanOrEqual(4);
  });

  it('drops to 20 ms after a burst, and keeps the newest samples', () => {
    const player = newPlayer();
    for (let i = 1; i <= 11; i++) player.post(ms(10), i);
    expect(blocks(player, 8).slice(0, ms(20))).toEqual(
      [10, 11].flatMap((i) => Array(ms(10)).fill(i)),
    );
  });

  it('leaves a burst of up to 100 ms alone', () => {
    const player = newPlayer();
    for (let i = 1; i <= 10; i++) player.post(ms(10), i);
    expect(blocks(player, 1)[0]).toBe(1);
  });
});

it('keeps left and right apart, in order, across chunks', () => {
  const player = newPlayer();
  for (let i = 1; i <= 3; i++) player.post(ms(10), i, -i);
  const left = [];
  const right = [];
  for (let i = 0; i < 12; i++) {
    const block = player.block();
    left.push(...block.left);
    right.push(...block.right);
  }
  const chunk = (value) => Array(ms(10)).fill(value);
  expect(left.slice(0, ms(30))).toEqual([1, 2, 3].flatMap(chunk));
  expect(right.slice(0, ms(30))).toEqual([-1, -2, -3].flatMap(chunk));
});
