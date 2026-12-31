// The lists the browser keeps for a user (utils/savedPages.js): what a
// reload reads back, and how full, blocked or stale storage is handled.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
  SAVE_DELAY_MS,
  SAVED_PAGE_MAX_AGE_MS,
  SAVED_PAGE_MAX_LENGTH,
  clearSavedPages,
  flushSavedPages,
  forgetSavedPage,
  restoreSavedPage,
  savePageSoon,
  savedPageText,
  writeSavedPage,
} from '@/utils/savedPages.js';
import { blockedStorage, memoryStorage } from './helpers/storage.js';

const KEY = 'phenix.cache.v1.alice.experiments';
const list = [{ name: 'a' }];

const useStorage = (storage) =>
  Object.defineProperty(globalThis, 'localStorage', {
    value: storage,
    configurable: true,
    writable: true,
  });

// what the storage holds, by key
const stored = () => Object.fromEntries(localStorage.entries);

beforeEach(() => clearSavedPages());

afterEach(() => {
  vi.useRealTimers();
});

describe('a saved list', () => {
  it('reads back for its user and key, and for no other', () => {
    const at = Date.now() - 1000;
    writeSavedPage('alice', 'experiments', list, at);

    expect(restoreSavedPage('alice', 'experiments')).toEqual({
      data: list,
      observedAt: at,
    });
    expect(restoreSavedPage('bob', 'experiments')).toBeUndefined();
    expect(restoreSavedPage('alice', 'hosts')).toBeUndefined();
    expect(restoreSavedPage(null, 'experiments')).toBeUndefined();
  });

  // Each row: why the copy is not valid, and the text stored under the key.
  it.each([
    [
      'is over a day old',
      () =>
        savedPageText('alice', list, Date.now() - SAVED_PAGE_MAX_AGE_MS - 1),
    ],
    [
      'is from the future',
      () => savedPageText('alice', list, Date.now() + 60000),
    ],
    ['names another user', () => savedPageText('bob', list, Date.now())],
    ['is no list', () => savedPageText('alice', { a: 1 }, Date.now())],
    ['is no JSON', () => '{'],
  ])('is removed and ignored when it %s', (_, text) => {
    localStorage.setItem(KEY, text());
    expect(restoreSavedPage('alice', 'experiments')).toBeUndefined();
    expect(localStorage.getItem(KEY)).toBeNull();
  });

  it('is never kept for a page that does not persist', () => {
    savePageSoon('alice', 'logs', () => ({ data: list, observedAt: 1 }));
    flushSavedPages();
    expect(stored()).toEqual({});

    const text = savedPageText('alice', list, Date.now());
    localStorage.setItem('phenix.cache.v1.alice.logs', text);
    expect(restoreSavedPage('alice', 'logs')).toBeUndefined();
  });

  it('removes the older copy for a list over the length limit', () => {
    writeSavedPage('alice', 'experiments', list, Date.now());
    const big = [{ name: 'x'.repeat(SAVED_PAGE_MAX_LENGTH) }];
    writeSavedPage('alice', 'experiments', big, Date.now());
    expect(localStorage.getItem(KEY)).toBeNull();
  });

  it('removes the older copy when the storage is full, without an error', () => {
    writeSavedPage('alice', 'experiments', list, Date.now());
    localStorage.setItem = () => {
      throw new DOMException('full', 'QuotaExceededError');
    };

    expect(() =>
      writeSavedPage('alice', 'experiments', [{ name: 'b' }], Date.now()),
    ).not.toThrow();
    expect(localStorage.getItem(KEY)).toBeNull();
  });

  it('keeps nothing, and throws nothing, when the storage is blocked', () => {
    useStorage(blockedStorage());
    expect(() => {
      writeSavedPage('alice', 'experiments', list, Date.now());
      forgetSavedPage('alice', 'experiments');
      clearSavedPages();
    }).not.toThrow();
    expect(restoreSavedPage('alice', 'experiments')).toBeUndefined();
  });
});

describe('saving a list', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(localStorage, 'setItem');
  });

  it('writes a burst of changes once, with the latest list', () => {
    for (const name of ['a', 'b', 'c']) {
      savePageSoon('alice', 'experiments', () => ({
        data: [{ name }],
        observedAt: Date.now(),
      }));
    }
    expect(localStorage.setItem).not.toHaveBeenCalled();

    vi.advanceTimersByTime(SAVE_DELAY_MS);
    expect(localStorage.setItem).toHaveBeenCalledOnce();
    expect(restoreSavedPage('alice', 'experiments').data).toEqual([
      { name: 'c' },
    ]);
  });

  it('writes at once as the page hides', () => {
    savePageSoon('alice', 'hosts', () => ({ data: list, observedAt: 1 }));
    window.dispatchEvent(new Event('pagehide'));
    expect(localStorage.setItem).toHaveBeenCalledOnce();
  });

  it('writes nothing for a list that turned out of date, or was forgotten', () => {
    savePageSoon('alice', 'hosts', () => undefined);
    savePageSoon('alice', 'disks', () => ({ data: list, observedAt: 1 }));
    forgetSavedPage('alice', 'disks');
    vi.advanceTimersByTime(SAVE_DELAY_MS);
    expect(localStorage.setItem).not.toHaveBeenCalled();
  });
});

describe('clearing the saved lists', () => {
  const saved = {
    'phenix.cache.v1.alice.experiments': '1',
    'phenix.cache.v1.alice.hosts': '1',
    'phenix.cache.v1.alice.x.hosts': '1',
    'phenix.cache.v1.bob.hosts': '1',
    'phenix.cache.v0.alice.hosts': '1',
    'phenix.paginate.hosts': 'true',
  };

  it("removes every user's lists and nothing else", () => {
    useStorage(memoryStorage(saved));
    clearSavedPages();
    expect(stored()).toEqual({ 'phenix.paginate.hosts': 'true' });
  });

  it("keeps only the one user's lists, of this format version", () => {
    useStorage(memoryStorage(saved));
    clearSavedPages('alice');
    expect(stored()).toEqual({
      'phenix.cache.v1.alice.experiments': '1',
      'phenix.cache.v1.alice.hosts': '1',
      'phenix.paginate.hosts': 'true',
    });
  });

  it("drops another user's pending saves", () => {
    vi.useFakeTimers();
    savePageSoon('bob', 'hosts', () => ({ data: list, observedAt: 1 }));
    savePageSoon('alice', 'disks', () => ({ data: list, observedAt: 1 }));
    clearSavedPages('alice');
    vi.advanceTimersByTime(SAVE_DELAY_MS);
    expect(Object.keys(stored())).toEqual(['phenix.cache.v1.alice.disks']);
  });
});
