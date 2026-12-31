// The typed text of a .kb file, for the keys panel of the recording player.
// A line of the file is `<delay>:<event>`.

// Milliseconds without a key after which the next key starts a new line, so
// that the time of a line stays near each of its keys.
const LINE_GAP_MS = 5000;

// Characters after which the next key starts a new line, so that a held key
// does not make a line without an end.
const LINE_CHARS = 200;

// The part of the button mask that starts a new line: the left, middle, and
// right buttons, not the wheel.
const CLICK_BUTTONS = 7;

// A Unicode keysym is this number plus the code point.
const UNICODE_KEYSYM = 0x1000000;

// The characters of the keysym names that are not the character itself. Names
// such as udiaeresis are not here: the keys panel shows them as [udiaeresis].
const CHARACTERS = new Map([
  ['space', ' '],
  ['exclam', '!'],
  ['quotedbl', '"'],
  ['numbersign', '#'],
  ['dollar', '$'],
  ['percent', '%'],
  ['ampersand', '&'],
  ['apostrophe', "'"],
  ['quoteright', "'"],
  ['parenleft', '('],
  ['parenright', ')'],
  ['asterisk', '*'],
  ['plus', '+'],
  ['comma', ','],
  ['minus', '-'],
  ['period', '.'],
  ['slash', '/'],
  ['colon', ':'],
  ['semicolon', ';'],
  ['less', '<'],
  ['equal', '='],
  ['greater', '>'],
  ['question', '?'],
  ['at', '@'],
  ['bracketleft', '['],
  ['backslash', '\\'],
  ['bracketright', ']'],
  ['asciicircum', '^'],
  ['underscore', '_'],
  ['grave', '`'],
  ['quoteleft', '`'],
  ['braceleft', '{'],
  ['bar', '|'],
  ['braceright', '}'],
  ['asciitilde', '~'],
  ['KP_Space', ' '],
  ['KP_Multiply', '*'],
  ['KP_Add', '+'],
  ['KP_Separator', ','],
  ['KP_Subtract', '-'],
  ['KP_Decimal', '.'],
  ['KP_Divide', '/'],
  ['KP_Equal', '='],
]);

// The keys whose keysym name is not the name on the keyboard.
const KEY_NAMES = new Map([
  ['Escape', 'Esc'],
  ['Delete', 'Del'],
  ['BackSpace', 'Backspace'],
  ['Print', 'Print Screen'],
  ['Prior', 'Page Up'],
  ['Next', 'Page Down'],
  ['ISO_Left_Tab', 'Tab'],
]);

const MODIFIERS = new Map([
  ['Control_L', 'Ctrl'],
  ['Control_R', 'Ctrl'],
  ['Alt_L', 'Alt'],
  ['Alt_R', 'Alt'],
  ['Meta_L', 'Alt'],
  ['Meta_R', 'Alt'],
  ['Super_L', 'Win'],
  ['Super_R', 'Win'],
  ['Hyper_L', 'Win'],
  ['Hyper_R', 'Win'],
  ['Shift_L', 'Shift'],
  ['Shift_R', 'Shift'],
]);

// The order of the modifiers in a combination.
const MODIFIER_ORDER = ['Ctrl', 'Alt', 'Win', 'Shift'];

// The keys that show nothing: they only change what the next key types.
const LAYOUT_KEYS = new Set([
  'Caps_Lock',
  'Num_Lock',
  'Shift_Lock',
  'ISO_Level3_Shift',
  'Mode_switch',
]);

// Milliseconds in each unit of a Go duration.
const UNIT_MS = new Map([
  ['ns', 1e-6],
  ['us', 1e-3],
  ['µs', 1e-3],
  ['μs', 1e-3],
  ['ms', 1],
  ['s', 1e3],
  ['m', 6e4],
  ['h', 3.6e6],
]);

// ms, or null when the text is not whole nanoseconds or a Go duration
function delayMs(text) {
  if (/^\d+$/.test(text)) return Number(text) / 1e6;
  if (!/^((\d+(\.\d*)?|\.\d+)(ns|us|µs|μs|ms|s|m|h))+$/.test(text)) return null;
  let ms = 0;
  for (const [, count, unit] of text.matchAll(/([\d.]+)([^\d.]+)/g))
    ms += Number(count) * UNIT_MS.get(unit);
  return ms;
}

// the character that the keysym types, or null
function character(keysym) {
  if (keysym.length === 1) return keysym;
  if (CHARACTERS.has(keysym)) return CHARACTERS.get(keysym);
  if (/^KP_\d$/.test(keysym)) return keysym.at(-1);
  const hex = /^U\+([0-9A-F]+)$/.exec(keysym);
  const point = hex ? parseInt(hex[1], 16) - UNICODE_KEYSYM : 0;
  return point >= 0x20 && point <= 0x10ffff
    ? String.fromCodePoint(point)
    : null;
}

function keyName(keysym) {
  const name = keysym.replace(/^KP_/, '');
  return KEY_NAMES.get(name) ?? name.replaceAll('_', ' ');
}

/**
 * Makes lines of typed text from the lines of a .kb file. A line ends with
 * Enter, and a combination such as `[Ctrl+C]` is a line of its own.
 */
export class KeyLines {
  /**
   * The lines, with the time in ms of the first key of each.
   *
   * @type {{ time: number, text: string }[]}
   */
  lines = [];
  #time = 0;
  #typed = 0; // the time of the last key in `lines`
  #held = new Map(); // the modifiers that are down: keysym name to its label
  #win = null; // the Win key that is down, until another key goes down
  #buttons = 0;
  #line = null; // the line that takes the next key
  #repeat = null; // the last key in brackets: { line, name, at, count, end }

  /** @param {string} text one line of the file, with or without its `\r` */
  add(text) {
    const colon = Math.max(0, text.indexOf(':'));
    const ms = delayMs(text.slice(0, colon));
    if (ms === null) return; // a comment too
    this.#time += ms;
    const event = text.slice(colon + 1).replace(/\r$/, '');
    const [kind, value, keysym] = event.split(',');
    if (kind === 'KeyEvent' && keysym) {
      // a press in each form that Go reads as true, as the replay does
      if (['1', 't', 'T', 'true', 'TRUE', 'True'].includes(value))
        this.#press(keysym);
      else this.#release(keysym);
    } else if (kind === 'PointerEvent') {
      const buttons = Number(value) & CLICK_BUTTONS;
      if (buttons & ~this.#buttons) this.#line = null;
      this.#buttons = buttons;
    }
  }

  #release(keysym) {
    this.#held.delete(keysym);
    if (this.#win === keysym) this.#combination(['Win']);
    this.#win = null;
  }

  #press(keysym) {
    if (LAYOUT_KEYS.has(keysym)) return;
    const modifier = MODIFIERS.get(keysym);
    if (modifier) {
      // a held key repeats, and the repeat is not another key
      if (this.#win !== keysym)
        this.#win = modifier === 'Win' && !this.#held.size ? keysym : null;
      this.#held.set(keysym, modifier);
      return;
    }
    this.#win = null;
    const enter = keysym === 'Return' || keysym === 'KP_Enter';
    const char = character(keysym);
    const held = new Set(this.#held.values());
    if (keysym === 'ISO_Left_Tab') held.add('Shift');
    if (held.has('Ctrl') || held.has('Alt') || held.has('Win')) {
      let name = char?.toUpperCase() ?? keyName(keysym);
      if (enter) name = 'Enter';
      if (char === ' ') name = 'Space';
      this.#combination([...MODIFIER_ORDER.filter((m) => held.has(m)), name]);
    } else if (enter) {
      const line = this.#open();
      line.text += line.text ? ' ⏎' : '⏎';
      this.#line = null;
    } else if (char !== null) {
      this.#open(LINE_CHARS).text += char;
    } else {
      this.#bracket(`${held.has('Shift') ? 'Shift+' : ''}${keyName(keysym)}`);
    }
  }

  #combination(keys) {
    this.lines.push({ time: this.#time, text: `[${keys.join('+')}]` });
    this.#line = null;
  }

  // the line for the next key: a new one when there is none, after a gap, or
  // when it has `limit` characters
  #open(limit = Infinity) {
    const gap = this.#time - this.#typed > LINE_GAP_MS;
    this.#typed = this.#time;
    if (!this.#line || gap || this.#line.text.length >= limit) {
      this.#line = { time: this.#time, text: '' };
      this.lines.push(this.#line);
    }
    return this.#line;
  }

  // the same key again changes [Backspace] to [Backspace ×2]
  #bracket(name) {
    const line = this.#open(LINE_CHARS);
    const last = this.#repeat;
    const again =
      last?.line === line &&
      last.name === name &&
      last.end === line.text.length;
    const at = again ? last.at : line.text.length;
    const count = again ? last.count + 1 : 1;
    line.text = `${line.text.slice(0, at)}[${name}${count > 1 ? ` ×${count}` : ''}]`;
    this.#repeat = { line, name, at, count, end: line.text.length };
  }
}
