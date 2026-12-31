// The lines of typed text of a .kb file. minimega wrote the files in
// test/fixtures/recordings.
import { readFileSync } from 'node:fs';
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import { KeyLines } from '@/recordings/kbEvents.js';

function linesOf(events) {
  const keys = new KeyLines();
  for (const event of events) keys.add(event);
  return keys.lines;
}

const down = (...names) => names.map((name) => `0:KeyEvent,true,${name}`);
const up = (...names) => names.map((name) => `0:KeyEvent,false,${name}`);
const tap = (...names) => names.flatMap((n) => [...down(n), ...up(n)]);
const held = (modifier, events) => [
  ...down(modifier),
  ...events,
  ...up(modifier),
];
const texts = (events) => linesOf(events).map(({ text }) => text);

describe('the recordings of minimega', () => {
  it.each(['3.6.0.kb', '3.4.0.kb'])('%s', (name) => {
    const file = readFileSync(
      new URL(`./fixtures/recordings/${name}`, import.meta.url),
      'utf8',
    );
    const lines = linesOf(file.split('\n'));
    expect(lines.map(({ text }) => text)).toEqual([
      'admin ⏎',
      'Pw1[Backspace ×2]! ⏎',
      '[Ctrl+Alt+Del]',
      '[Win+R]',
      '[Win]',
      'ls ⏎',
    ]);
    expect(lines[0].time).toBeGreaterThan(250);
    expect(lines[0].time).toBeLessThan(550);
    expect(lines.at(-1).time).toBeGreaterThan(3500);
    expect(lines.at(-1).time).toBeLessThan(4300);
  });

  it('has a pause with Shift down in 3.6.0.kb', () => {
    const file = readFileSync(
      new URL('./fixtures/recordings/3.6.0.kb', import.meta.url),
      'utf8',
    );
    expect(file).toContain('KeyEvent,false,Shift_L\n0:KeyEvent,true,Shift_L\n');
  });
});

describe('keys', () => {
  it.each([
    ['a digit and letters', tap('1', 'a', 'B'), ['1aB']],
    ['Shift with a character', held('Shift_L', tap('A', 'exclam')), ['A!']],
    [
      'the keypad',
      tap('KP_7', 'KP_Decimal', 'KP_0', 'KP_Add', 'KP_Divide'),
      ['7.0+/'],
    ],
    ['Unicode keysyms', tap('U+10020AC', 'U+101F600'), ['€😀']],
    ['the same emoji again', tap('U+101F600', 'U+101F600'), ['😀😀']],
    ['a control character', tap('U+1000007'), ['[U+1000007]']],
    ['Enter', tap('l', 's', 'Return', 'KP_Enter'), ['ls ⏎', '⏎']],
    ['Shift with Enter', held('Shift_L', tap('A', 'Return')), ['A ⏎']],
    [
      'keys without a character',
      tap(
        'Tab',
        'Escape',
        'Up',
        'F5',
        'Page_Up',
        'KP_Page_Down',
        'Scroll_Lock',
      ),
      ['[Tab][Esc][Up][F5][Page Up][Page Down][Scroll Lock]'],
    ],
    ['the same key again', tap('a', 'Up', 'Up', 'Up', 'b'), ['a[Up ×3]b']],
    ['two keys in turn', tap('Up', 'Tab', 'Up'), ['[Up][Tab][Up]']],
    ['Shift with a key', held('Shift_L', tap('Tab')), ['[Shift+Tab]']],
    ['the keysym of Shift+Tab', tap('ISO_Left_Tab'), ['[Shift+Tab]']],
    ['a name that is not translated', tap('adiaeresis'), ['[adiaeresis]']],
    ['a name of an object member', tap('constructor'), ['[constructor]']],
    [
      'the keys that change the layout',
      tap(
        'Shift_L',
        'Caps_Lock',
        'Num_Lock',
        'Shift_Lock',
        'ISO_Level3_Shift',
        'Mode_switch',
      ),
      [],
    ],
  ])('%s', (_, events, expected) => {
    expect(texts(events)).toEqual(expected);
  });
});

it.each(['1', 't', 'T', 'TRUE', 'True'])('takes %s as a press', (value) => {
  expect(texts([`0:KeyEvent,${value},a`])).toEqual(['a']);
});

describe('combinations', () => {
  const nested = (modifiers, events) =>
    modifiers.reduceRight((inner, m) => held(m, inner), events);

  it.each([
    [['Control_L'], 'c', '[Ctrl+C]'],
    [['Control_L', 'Alt_L'], 'Delete', '[Ctrl+Alt+Del]'],
    [['Alt_L', 'Control_R'], 'KP_Delete', '[Ctrl+Alt+Del]'],
    [['Super_L'], 'r', '[Win+R]'],
    [['Hyper_R'], 'r', '[Win+R]'],
    [['Shift_L', 'Control_L'], 'T', '[Ctrl+Shift+T]'],
    [['Alt_L'], 'Tab', '[Alt+Tab]'],
    [['Alt_L'], 'ISO_Left_Tab', '[Alt+Shift+Tab]'],
    [['Meta_L'], 'F4', '[Alt+F4]'],
    [['Alt_R'], 'Return', '[Alt+Enter]'],
    [['Control_L'], 'space', '[Ctrl+Space]'],
  ])('%j with %s', (modifiers, key, expected) => {
    const events = [...tap('a'), ...nested(modifiers, tap(key)), ...tap('b')];
    expect(texts(events)).toEqual(['a', expected, 'b']);
  });

  it.each([
    ['alone', tap('Super_L'), ['[Win]']],
    [
      'held until it repeats',
      [...down('Super_L', 'Super_L'), ...up('Super_L')],
      ['[Win]'],
    ],
    ['with a key', held('Super_L', tap('e')), ['[Win+E]']],
    ['with a modifier', held('Control_L', tap('Super_L')), []],
  ])('the Win key %s', (_, events, expected) => {
    expect(texts(events)).toEqual(expected);
  });
});

describe('where a line starts', () => {
  const click = (mask) => [
    `0:PointerEvent,${mask},5,5`,
    '0:PointerEvent,0,5,5',
  ];

  it.each([
    ['a click', click(1), ['a', 'b']],
    ['a right click', click(4), ['a', 'b']],
    ['the wheel', click(8), ['ab']],
    ['a move', click(0), ['ab']],
    ['a pause of 5 s', ['5s:PointerEvent,0,1,1'], ['ab']],
    ['a pause of more than 5 s', ['5001ms:PointerEvent,0,1,1'], ['a', 'b']],
  ])('%s', (_, between, expected) => {
    expect(texts([...tap('a'), ...between, ...tap('b')])).toEqual(expected);
  });

  it('a drag does not end the line two times', () => {
    const events = [
      '0:PointerEvent,1,5,5',
      ...tap('a'),
      '0:PointerEvent,1,6,6',
      ...tap('b'),
    ];
    expect(texts(events)).toEqual(['ab']);
  });

  it('after 200 characters, with Enter on the full line', () => {
    const events = [...tap(...'x'.repeat(400).split('')), ...tap('Return')];
    const full = 'x'.repeat(200);
    expect(texts(events)).toEqual([full, `${full} ⏎`]);
  });
});

describe('the time', () => {
  it.each([
    ['1500000:KeyEvent,true,a', 1.5],
    ['1m30s:KeyEvent,true,a', 90000],
    ['1.5h:KeyEvent,true,a', 5400000],
    ['2ms500us:KeyEvent,true,a\r', 2.5],
  ])('%j', (event, time) => {
    const [line] = linesOf([event]);
    expect(line.text).toBe('a');
    expect(line.time).toBeCloseTo(time, 6);
  });

  it('counts each line with a delay, but not a comment or a bad one', () => {
    const events = [
      '1s:PointerEvent,0,1,1',
      '1s:LoadFile,other.kb',
      '1s:WaitForIt,10s,a.png',
      '1s:KeyEvent,true',
      '#1s:KeyEvent,true,x',
      '1 s:KeyEvent,true,x',
      ':KeyEvent,true,x',
      'KeyEvent,true,x',
      '5',
      '',
      '1s:KeyEvent,true,a',
    ];
    expect(linesOf(events)).toEqual([{ time: 5000, text: 'a' }]);
  });

  it('takes no long time for a delay of many digits', () => {
    const started = performance.now();
    expect(linesOf([`${'1'.repeat(100_000)}x:KeyEvent,true,a`])).toEqual([]);
    expect(performance.now() - started).toBeLessThan(2000);
  });

  it('is the time of the first key of the line', () => {
    const events = ['2s:KeyEvent,true,a', '1s:KeyEvent,true,b'];
    expect(linesOf(events)).toEqual([{ time: 2000, text: 'ab' }]);
  });
});

// the keysym names of the ASCII characters from space to tilde
const ASCII_NAMES = [
  'space exclam quotedbl numbersign dollar percent ampersand apostrophe',
  'parenleft parenright asterisk plus comma minus period slash',
  ...'0123456789',
  'colon semicolon less equal greater question at',
  ...'ABCDEFGHIJKLMNOPQRSTUVWXYZ',
  'bracketleft backslash bracketright asciicircum underscore grave',
  ...'abcdefghijklmnopqrstuvwxyz',
  'braceleft bar braceright asciitilde',
].flatMap((names) => names.split(' '));

it('gives back typed lines of printable ASCII', () => {
  const typed = fc.string({ unit: 'grapheme-ascii', maxLength: 60 });
  fc.assert(
    fc.property(fc.array(typed, { maxLength: 5 }), (lines) => {
      const events = lines.flatMap((line) => [
        ...tap(...[...line].map((c) => ASCII_NAMES[c.charCodeAt(0) - 0x20])),
        ...tap('Return'),
      ]);
      expect(texts(events)).toEqual(
        lines.map((line) => (line ? `${line} ⏎` : '⏎')),
      );
    }),
  );
});
