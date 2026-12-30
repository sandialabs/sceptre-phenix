// What the pages show for the VNC recordings and replays of the server: which
// rows are active, what one VM records, and the texts, times, and links.
import { mebibytesText } from '@/utils/bytes.js';
import { listText, upperFirst } from '@/utils/plural.js';

// the types of recording, in the order that each text and list has them
export const RECORDING_TYPES = ['screen', 'keyboard'];

const inOrder = (types) =>
  RECORDING_TYPES.filter((type) => types.includes(type));

const baseName = (path) => path.split('/').at(-1);

// whether minimega still writes the recording
export const isActiveRecording = (recording) =>
  recording.state === 'recording' || recording.state === 'paused';

// whether a path in the experiment files is a screen recording to play
export const isScreenFile = (path) =>
  path.startsWith('recordings/') && path.endsWith('.fb');

// whether a path in the experiment files is a keyboard recording to replay;
// minimega keeps the prefix mm_vnc_ for the pastes of a console
export const isKeyboardFile = (path) =>
  path.startsWith('recordings/') &&
  path.endsWith('.kb') &&
  !baseName(path).startsWith('mm_vnc_');

/**
 * What one VM records, from its rows. Only the active rows count.
 *
 * @param {object[]} rows
 * @returns {{
 *   types: string[],
 *   paused: boolean,
 *   anyPaused: boolean,
 *   elapsedSeconds: number | null,
 *   started: string,
 * }} `paused` when each active row is paused, the longest `elapsedSeconds` of
 *   the rows that are not paused, and the earliest `started`
 */
export function recordingSummary(rows) {
  const active = rows.filter(isActiveRecording);
  const isPaused = (row) => row.state === 'paused';
  const elapsed = active
    .filter((row) => !isPaused(row) && row.elapsedSeconds != null)
    .map((row) => row.elapsedSeconds);
  // RFC 3339 UTC times, which sort as text
  const starts = active.map((row) => row.started).filter(Boolean);
  return {
    types: inOrder(active.map((row) => row.type)),
    paused: active.length > 0 && active.every(isPaused),
    anyPaused: active.some(isPaused),
    elapsedSeconds: elapsed.length ? Math.max(...elapsed) : null,
    started: starts.sort()[0] ?? '',
  };
}

// the rows of the `recording` field of a VNC session, or null when the server
// could not read them
export function sessionRecordings(list) {
  if (!list) return null;
  return list.map(({ type, paused, elapsedSeconds }) => ({
    type,
    state: paused ? 'paused' : 'recording',
    elapsedSeconds,
    started: '',
  }));
}

export const statusText = (recording) => upperFirst(recording.state);

const STATUS_TYPES = {
  recording: 'is-success',
  paused: 'is-info',
  full: 'is-warning',
};

// the Bulma color type of a recording's state, null for gray
export const statusType = (recording) => STATUS_TYPES[recording.state] ?? null;

export const typeText = (type) => upperFirst(type);

// "the screen and the keyboard"
export const typesText = (types) =>
  listText(inOrder(types).map((type) => `the ${type}`));

const secondsBetween = (readAt, now) =>
  Math.max(0, Math.floor((now - readAt) / 1000));

// the recorded time at `now`, from the seconds read at `readAt` (both ms)
export const elapsedAt = (seconds, readAt, now) =>
  seconds + secondsBetween(readAt, now);

// the time left at `now`, from the seconds read at `readAt` (both ms)
export const remainingAt = (seconds, readAt, now) =>
  Math.max(0, seconds - secondsBetween(readAt, now));

// seconds as a clock: "02:13", and "1:02:13" from one hour on
export function clockText(seconds) {
  const hours = Math.floor(seconds / 3600);
  const rest = [Math.floor(seconds / 60) % 60, seconds % 60]
    .map((part) => String(part).padStart(2, '0'))
    .join(':');
  return hours ? `${hours}:${rest}` : rest;
}

// the file that a replay types
export const playbackName = (playback) =>
  baseName(playback.path) || 'a file outside the experiment';

// The text of the toast for a change of a VM's recordings, '' for a change
// that shows none. It is plain text: the caller escapes it.
export function recordingToast(event, vm, types) {
  const kinds = inOrder(types);
  const recording = kinds.length === 1 ? `${kinds[0]} recording` : 'recording';
  switch (event) {
    case 'start':
      return `Recording ${typesText(kinds)} of ${vm}.`;
    case 'found':
      return `${vm} is being recorded: ${listText(kinds)}.`;
    case 'resume':
      return `Resuming the ${recording} of ${vm}.`;
    case 'stop':
      return `Stopped the ${recording} of ${vm}.`;
    default:
      return '';
  }
}

// a size limit in MiB: "10 GiB", "1.5 GiB"
export const sizeLimitText = (mib) => mebibytesText(mib).replace('.0 ', ' ');

// the page that plays a recording
export const playerHref = (exp, path) =>
  `${import.meta.env.BASE_URL}recording?exp=${encodeURIComponent(exp)}&path=${encodeURIComponent(path)}`;
