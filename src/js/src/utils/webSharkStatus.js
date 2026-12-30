// The state of a live capture on the WebShark page, from the events of its
// /webshark/watch: whether it still grows, how fast, and whether the watch
// still hears from the server. The page feeds each event to reduceWatch with
// the time it came, and reads watchState for the time now.

/** A live capture that has not grown for this long is Stalled. */
export const STALL_MS = 30_000;

/** The growth rate is the mean over this long. */
export const RATE_WINDOW_MS = 30_000;

/**
 * A capture this large is slow to refresh, as WebShark downloads all of it
 * each time (the WebShark docs page says hundreds of megabytes are slow).
 */
export const LARGE_CAPTURE_BYTES = 100 * 1024 ** 2;

/** The names of the states, as the page shows them. */
export const WATCH_STATES = Object.freeze({
  connecting: 'Connecting',
  following: 'Following',
  stalled: 'Stalled',
  ended: 'Ended',
  reconnecting: 'Reconnecting',
});

/**
 * A watch that opened at now and has heard nothing yet.
 *
 * `phase` is `connecting` until an event comes on the connection, then
 * `open`; `ended` once the server says the capture stopped, and `lost` once
 * the browser gives up on the connection.
 *
 * @param {number} now milliseconds since the epoch
 */
export const initialWatch = (now) => ({
  phase: 'connecting',
  // whether any event came, on this connection or an earlier one
  heard: false,
  openedAt: now,
  firstAt: null,
  lastEventAt: null,
  lastGrowthAt: null,
  size: null,
  interval: null,
  heartbeat: null,
  failed: false,
  // { t, size } at each size the watch told, the oldest at or before the
  // rate window's start
  samples: [],
});

const finite = (value) => (Number.isFinite(value) ? value : null);
const positive = (value) =>
  Number.isFinite(value) && value > 0 ? value : null;

// the event's data as an object, {} for data that is not JSON
function parsed(data) {
  if (data && typeof data === 'object') return data;
  try {
    const value = JSON.parse(data);
    return value && typeof value === 'object' ? value : {};
  } catch {
    return {};
  }
}

// the samples with one more, keeping those the rate needs at now
function withSample(samples, sample) {
  const start = sample.t - RATE_WINDOW_MS;
  const kept = [...samples, sample];
  let first = 0;
  while (first + 1 < kept.length && kept[first + 1].t <= start) first += 1;
  return kept.slice(first);
}

// status after the watch told size at now
function sized(status, size, now) {
  if (size === null) return status;
  const grew = status.size !== null && size > status.size;
  return {
    ...status,
    size,
    lastGrowthAt: grew ? now : status.lastGrowthAt,
    samples:
      status.size === size
        ? status.samples
        : withSample(status.samples, { t: now, size }),
  };
}

/**
 * The watch's status after an event.
 *
 * - `changed`: a capture-changed event, with its `data`.
 * - `heartbeat`: a heartbeat event.
 * - `ended`: a capture-ended event, with its `data`.
 * - `error`: the EventSource's error event; `closed` when the browser does
 *   not try again.
 * - `reopen`: the page opened a new EventSource in place of a silent one.
 *
 * @param {ReturnType<typeof initialWatch>} status
 * @param {{ type: string, now: number, data?: unknown, closed?: boolean }} event
 */
export function reduceWatch(status, event) {
  const { now } = event;
  const done = status.phase === 'ended' || status.phase === 'lost';
  switch (event.type) {
    case 'changed': {
      if (done) return status;
      const data = parsed(event.data);
      return {
        ...sized(status, finite(data.size), now),
        phase: 'open',
        heard: true,
        firstAt: status.firstAt ?? now,
        lastEventAt: now,
        interval: positive(data.interval) ?? status.interval,
        heartbeat: positive(data.heartbeat) ?? status.heartbeat,
      };
    }
    case 'heartbeat':
      if (done) return status;
      return {
        ...status,
        phase: 'open',
        heard: true,
        firstAt: status.firstAt ?? now,
        lastEventAt: now,
      };
    case 'ended': {
      if (done) return status;
      const data = parsed(event.data);
      return {
        ...sized(status, finite(data.size), now),
        phase: 'ended',
        heard: true,
        lastEventAt: now,
        failed: data.failed === true,
      };
    }
    case 'error':
      if (done) return status;
      return { ...status, phase: event.closed ? 'lost' : 'connecting' };
    case 'reopen':
      if (done) return status;
      return { ...status, phase: 'connecting', openedAt: now };
    default:
      return status;
  }
}

/**
 * Whether the watch has heard nothing for twice the server's heartbeat
 * period, so the page opens it again. The period is known once an event
 * gave it.
 *
 * @param {ReturnType<typeof initialWatch>} status
 * @param {number} now
 */
export function watchSilent(status, now) {
  if (status.phase !== 'open' && status.phase !== 'connecting') return false;
  if (!status.heartbeat || !status.heard) return false;
  const since = Math.max(status.lastEventAt ?? 0, status.openedAt);
  return now - since > 2 * status.heartbeat;
}

/**
 * The state of the watch at now, a key of WATCH_STATES.
 *
 * @param {ReturnType<typeof initialWatch>} status
 * @param {number} now
 * @returns {'connecting'|'following'|'stalled'|'ended'|'reconnecting'}
 */
export function watchState(status, now) {
  if (status.phase === 'ended' || status.phase === 'lost') return 'ended';
  if (status.phase === 'connecting') {
    return status.heard ? 'reconnecting' : 'connecting';
  }
  if (watchSilent(status, now)) return 'reconnecting';
  const since = status.lastGrowthAt ?? status.firstAt ?? now;
  return now - since >= STALL_MS ? 'stalled' : 'following';
}

/**
 * The mean growth of the capture, in bytes per second, over the last
 * RATE_WINDOW_MS, or since the first sample when it is newer. Null until
 * the samples cover a second.
 *
 * @param {{ t: number, size: number }[]} samples oldest first
 * @param {number} now
 * @returns {number | null}
 */
export function growthRate(samples, now) {
  if (!samples.length) return null;
  const start = now - RATE_WINDOW_MS;
  let base = samples[0];
  for (const s of samples) if (s.t <= start) base = s;
  const elapsed = now - Math.max(base.t, start);
  if (elapsed < 1000) return null;
  const grown = samples[samples.length - 1].size - base.size;
  return Math.max(0, grown) / (elapsed / 1000);
}

/**
 * A short text for a time span: `12 s`, `3 min` or `2 h`.
 *
 * @param {number} ms
 */
export function spanText(ms) {
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min`;
  return `${Math.floor(s / 3600)} h`;
}
