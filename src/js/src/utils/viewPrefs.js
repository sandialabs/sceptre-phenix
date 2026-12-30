import { getCurrentScope, onScopeDispose, reactive, toRaw, watch } from 'vue';

import { readPref, removePref, writePref } from '@/utils/prefs.js';

// The view state that a page keeps for each user of this browser: its sort,
// filters, search text, view mode or tab. Each page keeps one JSON value
// { version, state } in localStorage (see prefs.js), so the state survives
// reloads and logout but never reaches the server. state holds only the
// fields that differ from their defaults.

// the format of the stored value; a value of another version is ignored
export const VIEW_PREFS_VERSION = 1;

// how long a change waits before it is written, so typing writes once
const WRITE_DELAY_MS = 250;

// the localStorage key of a page's view state for a user; view, such as
// 'disks', has no dots; user is 'global-admin' when auth is off and null only
// before a login
export const viewPrefsKey = (view, user) => `phenix.view.${view}.${user ?? ''}`;

const plainObject = (value) =>
  value !== null && typeof value === 'object' && !Array.isArray(value);

const PRIMITIVES = ['string', 'number', 'boolean'];

// whether a stored value can be a field with this default and rule
function fits(value, fallback, rule) {
  if (Array.isArray(rule)) return rule.includes(value);
  if (typeof rule === 'function') return rule(value) === true;
  if (Array.isArray(fallback)) {
    return (
      Array.isArray(value) && value.every((v) => PRIMITIVES.includes(typeof v))
    );
  }
  if (typeof fallback === 'number') return Number.isFinite(value);
  return fallback !== null && typeof value === typeof fallback;
}

const copy = (value) => (Array.isArray(value) ? [...value] : value);

const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

// The view state in a stored value. Each field of defaults (a string, number,
// boolean or array, or null with a rule) takes its stored value when
// rules[field], an allow list or a validator, accepts it, or with no rule when
// it has the default's type. Any other field, and a value that is not JSON or
// of another shape or version, gives the default.
export function parseViewPrefs(raw, defaults, rules = {}) {
  let stored = null;
  try {
    stored = JSON.parse(raw ?? 'null');
  } catch {
    // not JSON: the defaults
  }
  const state =
    plainObject(stored) &&
    stored.version === VIEW_PREFS_VERSION &&
    plainObject(stored.state)
      ? stored.state
      : {};
  return Object.fromEntries(
    Object.entries(defaults).map(([field, fallback]) => [
      field,
      copy(
        Object.hasOwn(state, field) &&
          fits(state[field], fallback, rules[field])
          ? state[field]
          : fallback,
      ),
    ]),
  );
}

// the value to store for a view state, or null when each field has its default
export function viewPrefsValue(prefs, defaults) {
  const changed = Object.keys(defaults)
    .filter((field) => !same(toRaw(prefs[field]), defaults[field]))
    .map((field) => [field, toRaw(prefs[field])]);
  if (!changed.length) return null;
  return JSON.stringify({
    version: VIEW_PREFS_VERSION,
    state: Object.fromEntries(changed),
  });
}

// A page's view state for a user as a reactive object (see parseViewPrefs). A
// change is written after a short wait, or at once when the scope ends or the
// page hides. ignoreSaved starts at the defaults, as for a link whose URL gives
// the state, and still saves the user's changes. Call it within setup() or an
// effect scope.
export function useViewPrefs(
  view,
  user,
  defaults,
  { rules = {}, ignoreSaved = false } = {},
) {
  const key = viewPrefsKey(view, user);
  const prefs = reactive(
    parseViewPrefs(ignoreSaved ? null : readPref(key), defaults, rules),
  );

  let timer = null;
  const write = () => {
    const value = viewPrefsValue(prefs, defaults);
    if (value === null) removePref(key);
    else writePref(key, value);
  };
  const flush = () => {
    if (timer === null) return;
    clearTimeout(timer);
    timer = null;
    write();
  };

  watch(
    prefs,
    () => {
      clearTimeout(timer);
      timer = setTimeout(() => {
        timer = null;
        write();
      }, WRITE_DELAY_MS);
    },
    { deep: true, flush: 'sync' },
  );

  globalThis.addEventListener?.('pagehide', flush);
  if (getCurrentScope()) {
    onScopeDispose(() => {
      globalThis.removeEventListener?.('pagehide', flush);
      flush();
    });
  }

  return { prefs, flush };
}
