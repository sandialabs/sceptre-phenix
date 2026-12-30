// The last data each page loaded, so returning to a page shows it straight
// away while a fresh copy loads, rather than a blank table under a spinner.
// Cleared on logout so one user never sees another's data.
import {
  FreshnessMeta,
  RESOURCES,
  mayDeleteRows,
  removesPages,
  resourceFor,
} from '@/utils/freshness.js';
import {
  clearSavedPages,
  forgetSavedPage,
  restoreSavedPage,
  savePageSoon,
} from '@/utils/savedPages.js';
import { usePhenixStore } from '@/store.js';

const cache = new Map();

// Requests whose results go into the cache, by cache key. They are shared, so
// a page opened while its data is still loading (from a preload, or from an
// earlier visit) waits on that request instead of starting another, and they
// outlive the page that started them.
const inflight = new Map();
// every request not yet settled, including ones a forced load replaced
const running = new Set();
// recent websocket messages that remove pages, so data read before one is not
// cached again
let removals = [];

// A request that has run this long is given up once no page is waiting on it,
// so a stuck server call does not linger in the background.
export const BACKGROUND_TIMEOUT_MS = 2 * 60 * 1000;

// the signed-in user, whose lists the browser saves; none before Pinia starts
function user() {
  try {
    return usePhenixStore().username;
  } catch {
    return null;
  }
}

// Returns { data, at, meta, invalidatedSeq, superseded, restored } or
// undefined: when it loaded (ms), how fresh (a FreshnessMeta), the seq of a
// websocket message that changed it since, whether a reload was forced while
// it loaded, and whether it is a saved list (see restore). saved: false reads
// memory only.
export function cachedPage(key, { saved = true } = {}) {
  if (saved && !cache.has(key)) restore(key);
  return cache.get(key);
}

// Puts the list saved for the user in memory as out of date, so the page
// shows it and loads it again. It has no seq: every live message is newer.
function restore(key) {
  const list = restoreSavedPage(user(), key);
  if (!list) return;
  cache.set(key, {
    data: list.data,
    at: list.observedAt,
    meta: Object.assign(new FreshnessMeta(), { observedAt: list.observedAt }),
    restored: true,
  });
}

// what savePageSoon saves of key: its data while it is up to date
const saveable = (key) => () => {
  const entry = cache.get(key);
  if (!entry || isInvalidated(entry)) return undefined;
  return { data: entry.data, observedAt: entry.meta.observedAt ?? entry.at };
};

// Caches data for key, with the freshness meta of the load that got it; data
// without one is taken as read now. A change announced after the load's seq
// keeps the entry invalidated, as does superseded.
export function cachePage(key, data, meta, { superseded = false } = {}) {
  if (removedSince(key, meta)) return;

  const fresh =
    meta ?? Object.assign(new FreshnessMeta(), { observedAt: Date.now() });
  const previous = cache.get(key);
  const invalidatedSeq =
    previous?.invalidatedSeq !== undefined &&
    fresh.seq !== undefined &&
    previous.invalidatedSeq > fresh.seq
      ? previous.invalidatedSeq
      : undefined;

  cache.set(key, {
    data,
    at: Date.now(),
    meta: fresh,
    invalidatedSeq,
    superseded,
  });
  savePageSoon(user(), key, saveable(key));
}

// Forgets the data cached for key, so the page's next visit shows none of it.
export function dropPage(key) {
  cache.delete(key);
  forgetSavedPage(user(), key);
}

// Whether a websocket message has changed the cached data since it loaded, or
// it is a saved list from an earlier visit.
export function isInvalidated(entry) {
  return (
    entry?.invalidatedSeq !== undefined ||
    !!entry?.superseded ||
    !!entry?.restored
  );
}

export function isLoadingPage(key) {
  return inflight.has(key);
}

// Starts fetch(signal, meta) for key, or joins the request already loading it,
// and caches the result; meta is a FreshnessMeta its requests fill in. Returns
// a handle with the result promise, start time, meta and release(), called when
// a page stops waiting. force never joins a running request: it queues one that
// starts once that settles, and the older result is cached as out of date.
export function fetchIntoCache(key, fetch, { force = false } = {}) {
  let entry = inflight.get(key);

  // an abandoned request that timed out is not worth joining
  if (!entry || entry.controller.signal.aborted) {
    entry = startRequest(key, fetch);
  } else if (force && entry.started) {
    entry.superseded = true;
    entry = startRequest(key, fetch, entry.promise);
  }

  entry.waiting++;

  let released = false;
  return {
    promise: entry.promise,
    key,
    seq: entry.seq,
    // when the request was sent, which may be before this call or, for one
    // still queued, later
    get startedAt() {
      return entry.startedAt;
    },
    meta: entry.meta,
    release() {
      if (released) return;
      released = true;
      entry.waiting--;
      // nobody is left waiting on a request that has already run too long
      if (entry.waiting === 0 && entry.expired) entry.controller.abort();
    },
  };
}

let requestSeq = 0;
const FORBIDDEN = new Set([401, 403]);

// Runs fetch for key now, or once the request after settles, as the request
// the inflight map shares.
function startRequest(key, fetch, after) {
  const controller = new AbortController();
  const meta = new FreshnessMeta();
  const entry = {
    controller,
    meta,
    seq: ++requestSeq,
    waiting: 0,
    expired: false,
    superseded: false,
    started: false,
    startedAt: undefined,
  };

  const run = () => {
    if (controller.signal.aborted)
      throw controller.signal.reason ?? new DOMException('', 'AbortError');
    entry.started = true;
    entry.startedAt = Date.now();
    entry.timer = setTimeout(() => {
      entry.expired = true;
      if (entry.waiting === 0) controller.abort();
    }, BACKGROUND_TIMEOUT_MS);
    return fetch(controller.signal, meta);
  };

  // the executor runs fetch now, turning a synchronous throw into a rejection
  entry.promise = (
    after ? after.then(run, run) : new Promise((resolve) => resolve(run()))
  )
    .then(
      (data) => {
        if (!controller.signal.aborted)
          cachePage(key, data, meta, { superseded: entry.superseded });
        return data;
      },
      (err) => {
        // a list the user may no longer see is not kept
        if (FORBIDDEN.has(err?.response?.status)) forgetSavedPage(user(), key);
        throw err;
      },
    )
    .finally(() => {
      clearTimeout(entry.timer);
      running.delete(entry);
      if (inflight.get(key) === entry) inflight.delete(key);
    });

  running.add(entry);
  inflight.set(key, entry);
  return entry;
}

// The data cached for key when it loaded within the key's reuse window in
// freshness.js, is not loading again, and has not changed since; otherwise
// the result of fetch into the cache, joining the request already running
// for key.
export async function recentPage(key, fetch) {
  const reuse = resourceFor(key)?.reuseMs ?? 0;
  const cached = cachedPage(key);
  if (
    cached &&
    !isLoadingPage(key) &&
    !isInvalidated(cached) &&
    Date.now() - cached.at < reuse
  ) {
    return cached.data;
  }

  const request = fetchIntoCache(key, fetch);
  try {
    return await request.promise;
  } finally {
    request.release();
  }
}

const removedBy = (msg, key) =>
  (resourceFor(key)?.removedBy ?? []).some((matches) => matches(msg, key));

// Whether a removal of key arrived within BACKGROUND_TIMEOUT_MS and a load
// with meta may have read its data before; only a later seq says it did not.
function removedSince(key, meta) {
  const now = Date.now();
  removals = removals.filter(({ at }) => now - at < BACKGROUND_TIMEOUT_MS);
  return removals.some(
    ({ msg }) =>
      removedBy(msg, key) &&
      !(meta?.seq !== undefined && msg.seq !== undefined && meta.seq > msg.seq),
  );
}

// Drops the pages msg removes (see removedBy in freshness.js); a request
// loading one runs on for its waiters but caches nothing read before msg.
function removePages(msg) {
  if (!removesPages(msg)) return;
  removals.push({
    msg: { resource: msg.resource, seq: msg.seq },
    at: Date.now(),
  });
  for (const key of cache.keys()) if (removedBy(msg, key)) cache.delete(key);
}

// Marks the cached pages a websocket message changed (see invalidatedBy in
// freshness.js) as out of date, so the next visit or reuse loads them again
// rather than trusting them. A message no newer than an entry's load changes
// nothing; one without a seq (an older server) always counts.
export function invalidatePages(msg) {
  removePages(msg);

  for (const [key, entry] of cache) {
    const rules = resourceFor(key)?.invalidatedBy ?? [];
    if (!rules.some((matches) => matches(msg, key))) continue;

    const seq = msg.seq ?? Infinity;
    if (entry.meta?.seq !== undefined && seq <= entry.meta.seq) continue;

    entry.invalidatedSeq = Math.max(entry.invalidatedSeq ?? -Infinity, seq);
  }

  // a deleted row must not show again from a saved list after a reload
  if (!mayDeleteRows(msg)) return;
  for (const [key, rules] of Object.entries(RESOURCES)) {
    if (rules.persist && rules.invalidatedBy?.some((m) => m(msg, key))) {
      forgetSavedPage(user(), key);
    }
  }
}

// Forgets every cached page, and the lists saved for every user.
export function clearPageCache() {
  for (const entry of running) entry.controller.abort();
  running.clear();
  inflight.clear();
  cache.clear();
  removals = [];
  clearSavedPages();
}
