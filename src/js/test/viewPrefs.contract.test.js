// The view state a page keeps for each user: how a stored value is read
// back against the page's defaults, and what is stored.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  VIEW_PREFS_VERSION,
  parseViewPrefs,
  viewPrefsKey,
  viewPrefsValue,
} from '@/utils/viewPrefs.js';

const DEFAULTS = Object.freeze({
  search: '',
  inUse: false,
  zoom: 4,
  types: [],
  kind: null,
  order: 'asc',
});
const RULES = {
  kind: [null, 'Topology', 'Scenario'],
  order: ['asc', 'desc'],
  zoom: (zoom) => Number.isInteger(zoom) && zoom >= 2 && zoom <= 16,
};

// a stored value of this version and state
const stored = (state, version = VIEW_PREFS_VERSION) =>
  JSON.stringify({ version, state });

// a view state that each field's type or rule accepts
const validState = fc.record(
  {
    search: fc.string(),
    inUse: fc.boolean(),
    zoom: fc.integer({ min: 2, max: 16 }),
    types: fc.array(fc.constantFrom('AUDIT', 'SOH', 'HTTP')),
    kind: fc.constantFrom(...RULES.kind),
    order: fc.constantFrom(...RULES.order),
  },
  { requiredKeys: [] },
);

describe('a stored view state', () => {
  it('gives the defaults when nothing is stored', () => {
    expect(parseViewPrefs(null, DEFAULTS, RULES)).toEqual(DEFAULTS);
  });

  it.each([
    ['text that is not JSON', '{"version":1,'],
    ['a JSON array', '[1,2]'],
    ['a JSON string', '"search"'],
    ['a JSON number', '7'],
    ['null', 'null'],
    ['an object with no version', JSON.stringify({ state: { search: 'a' } })],
    ['another version', stored({ search: 'a' }, VIEW_PREFS_VERSION + 1)],
    ['a state that is an array', stored(['a'])],
    ['a state that is null', stored(null)],
  ])('gives the defaults for %s', (_, raw) => {
    expect(parseViewPrefs(raw, DEFAULTS, RULES)).toEqual(DEFAULTS);
  });

  it.each([
    ['a number for a string', { search: 3 }],
    ['a string for a boolean', { inUse: 'true' }],
    ['a value the rule refuses', { zoom: 40 }],
    ['a value of another type for a rule', { zoom: '8' }],
    ['a value not on the allow list', { kind: 'Image' }],
    ['an array of objects', { types: [{ a: 1 }] }],
    ['a string for an array', { types: 'AUDIT' }],
  ])('gives the default for a field with %s', (_, state) => {
    const field = Object.keys(state)[0];
    const got = parseViewPrefs(
      stored({ order: 'desc', ...state }),
      DEFAULTS,
      RULES,
    );
    expect(got[field]).toEqual(DEFAULTS[field]);
    // the other fields keep their stored values
    expect(got.order).toBe('desc');
  });

  it('drops the fields that the page does not have', () => {
    const got = parseViewPrefs(
      stored({ search: 'web', removed: true, constructor: 'x' }),
      DEFAULTS,
      RULES,
    );
    expect(Object.keys(got).toSorted()).toEqual(
      Object.keys(DEFAULTS).toSorted(),
    );
    expect(got.search).toBe('web');
  });

  it('never throws, whatever is stored', () => {
    fc.assert(
      fc.property(fc.oneof(fc.string(), fc.json()), (raw) => {
        expect(Object.keys(parseViewPrefs(raw, DEFAULTS, RULES))).toEqual(
          Object.keys(DEFAULTS),
        );
      }),
      { numRuns: 200 },
    );
  });

  it('reads back each valid state as it was kept', () => {
    fc.assert(
      fc.property(validState, (change) => {
        const state = { ...DEFAULTS, ...change };
        const value = viewPrefsValue(state, DEFAULTS);
        expect(parseViewPrefs(value, DEFAULTS, RULES)).toEqual(state);
      }),
      { numRuns: 200 },
    );
  });

  it('keeps nothing for a state of only defaults', () => {
    expect(viewPrefsValue({ ...DEFAULTS, types: [] }, DEFAULTS)).toBeNull();
  });

  it('keeps only the fields that differ from their defaults', () => {
    const value = viewPrefsValue(
      { ...DEFAULTS, search: 'web', other: 1 },
      DEFAULTS,
    );
    expect(JSON.parse(value).state).toEqual({ search: 'web' });
  });

  it('gives each user and each page a key of its own', () => {
    const view = fc.constantFrom('disks', 'hosts', 'table-disks');
    const user = fc.option(fc.string(), { nil: null });
    fc.assert(
      fc.property(view, user, view, user, (v1, u1, v2, u2) => {
        fc.pre(v1 !== v2 || (u1 ?? '') !== (u2 ?? ''));
        expect(viewPrefsKey(v1, u1)).not.toBe(viewPrefsKey(v2, u2));
      }),
      { numRuns: 200 },
    );
  });
});
