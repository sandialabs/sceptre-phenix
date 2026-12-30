// The arguments that minimega splits a text into, as the server's Go code
// splits it (SplitArgs in util/mm/args.go).

import { isGoSpace } from './goCase.js';

const ESCAPES = new Map([
  ['r', '\r'],
  ['n', '\n'],
  ['t', '\t'],
  ['\\', '\\'],
  ['"', '"'],
  ["'", "'"],
  ['#', '#'],
]);

/**
 * White space separates arguments, single or double quotes group text, a
 * backslash escapes a character of ESCAPES, and a "#" outside quotes starts a
 * comment.
 * @param {string} text
 * @returns {string[]|null} null when minimega cannot split the text
 */
export function splitArgs(text) {
  const args = [];
  let content = '';
  let quote = '';
  let escaped = false;
  // A quoted empty text is an argument.
  let quoted = false;

  const endArgument = () => {
    if (content || quoted) {
      args.push(content);
    }

    content = '';
    quoted = false;
  };

  for (const ch of text) {
    if (escaped) {
      if (!ESCAPES.has(ch)) {
        return null;
      }

      content += ESCAPES.get(ch);
      escaped = false;
    } else if (ch === '\\') {
      escaped = true;
    } else if (quote) {
      if (ch === quote) {
        quote = '';
        quoted = true;
      } else {
        content += ch;
      }
    } else if (ch === '"' || ch === "'") {
      quote = ch;
    } else if (ch === '#') {
      break;
    } else if (isGoSpace(ch)) {
      endArgument();
    } else {
      content += ch;
    }
  }

  if (escaped || quote) {
    return null;
  }

  endArgument();

  return args;
}
