// How long the input of a .kb file takes, for the replay dialog. It reads the
// delays only: kbEvents.js reads the typed text.
import { pluralWord } from '@/utils/plural.js';

// a line is `<delay>:<event>`, with the ns since the event before it
const INPUT_LINE = /^(\d+):(?:KeyEvent|PointerEvent),/;

/**
 * The length of a .kb file and the number of its events.
 *
 * @param {string} text the file
 * @returns {{ ms: number, events: number } | null} null when the length is not
 *   known: a file with another event, such as LoadFile or WaitForIt, or none
 */
export function keyboardSummary(text) {
  let ns = 0;
  let events = 0;
  for (const line of text.split('\n')) {
    if (!line.trim() || line.startsWith('#')) continue;
    const input = INPUT_LINE.exec(line);
    if (!input) return null;
    ns += Number(input[1]);
    events += 1;
  }
  return events ? { ms: ns / 1e6, events } : null;
}

// ms as "28 s", "4 min 28 s", or "1 h 4 min 28 s"
function spanText(ms) {
  const seconds = Math.round(ms / 1000);
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds / 60) % 60;
  return [
    hours ? `${hours} h ` : '',
    seconds >= 60 ? `${minutes} min ` : '',
    `${seconds % 60} s`,
  ].join('');
}

// "4 min 28 s of input · 1,204 events"
export const summaryText = ({ ms, events }) =>
  `${spanText(ms)} of input · ${events.toLocaleString('en-US')} ${pluralWord(events, 'event')}`;
