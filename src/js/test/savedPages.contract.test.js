// The saved form of a list that the browser keeps for a user
// (utils/savedPages.js): what reads back, and what is refused.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import { RESOURCES } from '@/utils/freshness.js';
import {
  SAVED_PAGE_MAX_AGE_MS,
  SAVED_PAGE_MAX_LENGTH,
  savedPageData,
  savedPageText,
} from '@/utils/savedPages.js';

const NOW = Date.UTC(2026, 11, 1);
const rows = RESOURCES.experiments.persist;
const list = [{ name: 'a', running: true }];

// the list as savedPageData reads it back
const readBack = (text, user = 'alice', now = NOW, shape = rows) =>
  savedPageData(text, user, shape, now);

describe('a saved list', () => {
  it('reads back for its user while it is at most a day old', () => {
    fc.assert(
      fc.property(
        fc.string({ minLength: 1 }),
        fc.array(fc.dictionary(fc.string(), fc.jsonValue()), {
          maxLength: 5,
        }),
        fc.integer({ min: 0, max: SAVED_PAGE_MAX_AGE_MS }),
        (user, data, age) => {
          const text = savedPageText(user, data, NOW - age);
          expect(readBack(text, user)).toEqual({
            data: JSON.parse(JSON.stringify(data)),
            observedAt: NOW - age,
          });
        },
      ),
      { numRuns: 100 },
    );
  });

  // Each row: why the saved text is refused, and the text.
  const saved = (fields) =>
    JSON.stringify({
      v: 1,
      user: 'alice',
      observedAt: NOW,
      data: list,
      ...fields,
    });
  it.each([
    ['another format version', saved({ v: 2 })],
    ['no format version', saved({ v: undefined })],
    ['another user', saved({ user: 'bob' })],
    ['a user that only shares a prefix', saved({ user: 'alice.x' })],
    ['a time in the future', saved({ observedAt: NOW + 1 })],
    [
      'a time over a day ago',
      saved({ observedAt: NOW - SAVED_PAGE_MAX_AGE_MS - 1 }),
    ],
    ['a time that is no number', saved({ observedAt: String(NOW) })],
    ['data that is no list', saved({ data: { name: 'a' } })],
    ['rows that are no objects', saved({ data: ['a'] })],
    ['text that is no JSON', 'not json'],
    ['JSON null', 'null'],
  ])('is refused for %s', (_, text) => {
    expect(readBack(text)).toBeUndefined();
  });

  it('is refused for a page without a shape check', () => {
    const text = savedPageText('alice', list, NOW);
    expect(savedPageData(text, 'alice', rows, NOW)).toBeDefined();
    expect(savedPageData(text, 'alice', undefined, NOW)).toBeUndefined();
  });

  it('is not made for a list longer than the limit', () => {
    const row = { name: 'x'.repeat(1000) };
    const fits = (count) =>
      savedPageText('alice', Array(count).fill(row), NOW) !== undefined;
    const most = Math.floor(SAVED_PAGE_MAX_LENGTH / JSON.stringify(row).length);

    expect(fits(most - 1)).toBe(true);
    expect(fits(most + 1)).toBe(false);
  });
});

describe('the shapes of the saved lists', () => {
  // Each row: a key, a valid list, and one with a part missing.
  it.each([
    ['users', { users: [], roleNames: [] }, { users: [] }],
    [
      'vlans',
      { vlans: [], experiments: [], issues: [], minimega: { ok: true } },
      { vlans: [], experiments: [], issues: [], minimega: null },
    ],
    ['hosts', [{ name: 'h1' }], [null]],
  ])('%s keeps a whole list and refuses a broken one', (key, good, bad) => {
    const { persist } = RESOURCES[key];
    expect(persist(good)).toBe(true);
    expect(persist(bad)).toBe(false);
  });
});
