// The query of the player page: /recording?exp=<exp>&path=<path>.
import { isScreenFile } from './recordings.js';

// the names that phenix gives: <vm>-<date>-<time>[_<n>].fb
const NAME = /^(.+)-(\d{4})(\d\d)(\d\d)-(\d\d)(\d\d)(\d\d)(?:_[1-9]\d?)?\.fb$/;

// the start time in UTC, or '' for a date that does not exist
function startedAt([year, month, day, hours, minutes, seconds]) {
  const text = `${year}-${month}-${day}T${hours}:${minutes}:${seconds}`;
  const date = new Date(`${text}Z`);
  const real =
    !Number.isNaN(date.getTime()) && date.toISOString().startsWith(text);
  return real ? `${text.replace('T', ' ')}Z` : '';
}

/**
 * The recording that the query of the player page names.
 *
 * @param {object} query the query of the route
 * @returns {{
 *   experiment: string,
 *   path: string,
 *   name: string,
 *   vm: string,
 *   started: string,
 *   keysPath: string,
 * } | null} null when the query does not name one screen recording. `vm` and
 *   `started` are '' for a file that phenix did not name.
 */
export function parseRecordingQuery({ exp, path }) {
  if (typeof exp !== 'string' || !exp) return null;
  if (typeof path !== 'string' || !isScreenFile(path)) return null;
  const name = path.slice(path.lastIndexOf('/') + 1);
  const [, vm, ...parts] = NAME.exec(name) ?? [];
  const started = vm ? startedAt(parts) : '';
  return {
    experiment: exp,
    path,
    name,
    vm: started ? vm : '',
    started,
    keysPath: path.replace(/\.fb$/, '.kb'),
  };
}
