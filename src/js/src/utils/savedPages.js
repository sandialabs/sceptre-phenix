// The lists that freshness.js marks persist, saved in localStorage for the
// signed-in user, so a reload or a new tab shows the last list at once while
// the page loads it again. Storage that is blocked or full keeps nothing, and
// the page cache works from memory only.
import { RESOURCES } from '@/utils/freshness.js';
import { readPref, removePref } from '@/utils/prefs.js';

const PREFIX = 'phenix.cache.';
const VERSION = 1;

// the longest saved list, as JSON text, for each key
export const SAVED_PAGE_MAX_LENGTH = 1024 * 1024;
// how old a saved list can be and still show
export const SAVED_PAGE_MAX_AGE_MS = 24 * 60 * 60 * 1000;
// how long a save waits, so a burst of changes writes once
export const SAVE_DELAY_MS = 2000;

const storageKey = (user, key) => `${PREFIX}v${VERSION}.${user}.${key}`;

// The saved form of a list that the server read at observedAt (ms), or
// undefined when it is longer than SAVED_PAGE_MAX_LENGTH.
export function savedPageText(user, data, observedAt) {
  const text = JSON.stringify({ v: VERSION, user, observedAt, data });
  return text.length > SAVED_PAGE_MAX_LENGTH ? undefined : text;
}

// The { data, observedAt } of a saved text, or undefined unless it has this
// format version, is the user's, was read at most SAVED_PAGE_MAX_AGE_MS
// before now and not after, and has the shape that shape(data) accepts.
export function savedPageData(text, user, shape, now) {
  let saved;
  try {
    saved = JSON.parse(text);
  } catch {
    return undefined;
  }
  const at = saved?.observedAt;
  const valid =
    saved?.v === VERSION &&
    saved.user === user &&
    Number.isFinite(at) &&
    at <= now &&
    now - at <= SAVED_PAGE_MAX_AGE_MS &&
    !!shape?.(saved.data);
  return valid ? { data: saved.data, observedAt: at } : undefined;
}

// The list saved for the user under a page cache key, if it is valid; a copy
// that is not valid is removed.
export function restoreSavedPage(user, key) {
  const shape = RESOURCES[key]?.persist;
  if (!user || !shape) return undefined;
  const name = storageKey(user, key);
  const text = readPref(name);
  if (text === null) return undefined;
  const saved = savedPageData(text, user, shape, Date.now());
  if (!saved) removePref(name);
  return saved;
}

// Saves a list for the user. A list over the length limit, or one that the
// storage refuses (full or blocked), removes the older copy instead.
export function writeSavedPage(user, key, data, observedAt) {
  const name = storageKey(user, key);
  try {
    const text = savedPageText(user, data, observedAt);
    if (text !== undefined) {
      // not writePref: it hides the error of a full storage
      globalThis.localStorage?.setItem(name, text);
      return;
    }
  } catch {
    // removed below
  }
  removePref(name);
}

// the saves not yet written, by key: { user, read }
const pending = new Map();
let timer = null;
globalThis.addEventListener?.('pagehide', flushSavedPages);

// Saves the list of a persisted key for the user within SAVE_DELAY_MS, or as
// the page hides: read() then gives { data, observedAt }, or undefined for a
// list not to save.
export function savePageSoon(user, key, read) {
  if (!user || !RESOURCES[key]?.persist) return;
  pending.set(key, { user, read });
  timer ??= setTimeout(flushSavedPages, SAVE_DELAY_MS);
}

export function flushSavedPages() {
  clearTimeout(timer);
  timer = null;
  const saves = [...pending];
  pending.clear();
  for (const [key, { user, read }] of saves) {
    const list = read();
    if (list) writeSavedPage(user, key, list.data, list.observedAt);
  }
}

// Removes the list saved for the user under key, and its pending save.
export function forgetSavedPage(user, key) {
  pending.delete(key);
  if (user) removePref(storageKey(user, key));
}

// Removes the lists saved for every user but keep (for every user without
// keep), and their pending saves.
export function clearSavedPages(keep) {
  for (const [key, save] of pending) {
    if (save.user !== keep) pending.delete(key);
  }
  const kept = new Set(
    Object.keys(RESOURCES)
      .filter((key) => keep && RESOURCES[key].persist)
      .map((key) => storageKey(keep, key)),
  );
  try {
    const storage = globalThis.localStorage;
    for (let i = storage.length - 1; i >= 0; i--) {
      const name = storage.key(i);
      if (name?.startsWith(PREFIX) && !kept.has(name)) {
        storage.removeItem(name);
      }
    }
  } catch {
    // nothing is stored
  }
}
