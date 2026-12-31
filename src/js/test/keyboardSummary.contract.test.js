// The length of a .kb file and the line that tells it
// (recordings/keyboardSummary.js). minimega wrote the files in
// test/fixtures/recordings.
import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';

import { keyboardSummary, summaryText } from '@/recordings/keyboardSummary.js';

const SECOND = 1_000_000_000;
const KEY = 'KeyEvent,true,a';
const CLICK = 'PointerEvent,1,512,384';

describe('keyboardSummary', () => {
  it.each([
    [
      'adds the delays up',
      [`${2 * SECOND}:${KEY}`, `500000000:${CLICK}`, `${SECOND}:${KEY}`],
      { ms: 3500, events: 3 },
    ],
    [
      'skips comments and blank lines',
      ['# 5:KeyEvent,true,a', '', `${SECOND}:${KEY}`, '  ', '#', ''],
      { ms: 1000, events: 1 },
    ],
    ['takes no delay', [`0:${KEY}`], { ms: 0, events: 1 }],
  ])('%s', (_, lines, want) => {
    expect(keyboardSummary(lines.join('\n'))).toEqual(want);
    expect(keyboardSummary(lines.join('\r\n'))).toEqual(want);
  });

  it.each([
    ['LoadFile', `${SECOND}:LoadFile,login.kb`],
    ['WaitForIt', `${SECOND}:WaitForIt,30s,prompt.png`],
    ['a delay with a unit', `1s:${KEY}`],
    ['a line with no delay', KEY],
  ])('knows no length for %s', (_, line) => {
    expect(keyboardSummary(`${SECOND}:${KEY}\n${line}\n`)).toBe(null);
  });

  it.each(['', '\n', '# nothing\n'])('is null with no events: %j', (text) => {
    expect(keyboardSummary(text)).toBe(null);
  });

  it.each(['3.6.0.kb', '3.4.0.kb'])('reads %s of minimega', (name) => {
    const text = readFileSync(
      new URL(`./fixtures/recordings/${name}`, import.meta.url),
      'utf8',
    );
    const { ms, events } = keyboardSummary(text);
    expect(events).toBe(text.trimEnd().split('\n').length);
    expect(ms).toBeGreaterThan(3500);
    expect(ms).toBeLessThan(4500);
  });
});

describe('summaryText', () => {
  it.each([
    [28_000, 12, '28 s of input · 12 events'],
    [268_000, 1204, '4 min 28 s of input · 1,204 events'],
    [3_868_000, 1_000_000, '1 h 4 min 28 s of input · 1,000,000 events'],
    [3_600_000, 2, '1 h 0 min 0 s of input · 2 events'],
    [400, 1, '0 s of input · 1 event'],
    // rounds before it takes the minutes
    [59_500, 2, '1 min 0 s of input · 2 events'],
  ])('%i ms and %i events', (ms, events, want) => {
    expect(summaryText({ ms, events })).toBe(want);
  });
});
