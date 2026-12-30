// The view state a page keeps for each user in this browser: when it is
// written, read back for the same user and no other, and how it copes with
// storage the browser refuses.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { effectScope } from 'vue';

import { useViewPrefs } from '@/utils/viewPrefs.js';
import { blockedStorage, memoryStorage } from './helpers/storage.js';

const DEFAULTS = { search: '', inUse: false };

// the scopes the test opened, ended after it
const scopes = [];

// the view state of `view` for `user`, in a scope the test can end
function open(user, view = 'disks', options) {
  const scope = effectScope();
  scopes.push(scope);
  const { prefs, flush } = scope.run(() =>
    useViewPrefs(view, user, DEFAULTS, options),
  );
  return { prefs, flush, close: () => scope.stop() };
}

let storage;
beforeEach(() => {
  storage = memoryStorage();
  vi.stubGlobal('localStorage', storage);
  vi.useFakeTimers();
});
afterEach(() => {
  for (const scope of scopes.splice(0)) scope.stop();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('a view state', () => {
  it('starts at the defaults for a user who kept none', () => {
    expect(open('alice').prefs).toEqual(DEFAULTS);
  });

  it('reads back what the user left, and nothing for another user', () => {
    const first = open('alice');
    first.prefs.search = 'web';
    first.prefs.inUse = true;
    first.close();

    expect(open('alice').prefs).toEqual({ search: 'web', inUse: true });
    expect(open('bob').prefs).toEqual(DEFAULTS);
    expect(open(null).prefs).toEqual(DEFAULTS);
    expect(open('alice', 'hosts').prefs).toEqual(DEFAULTS);
  });

  it('writes once, a moment after the last of several changes', () => {
    const setItem = vi.spyOn(storage, 'setItem');
    const { prefs } = open('alice');
    for (const text of ['w', 'we', 'web']) {
      prefs.search = text;
      vi.advanceTimersByTime(100);
    }
    expect(setItem).not.toHaveBeenCalled();
    vi.advanceTimersByTime(250);
    expect(setItem).toHaveBeenCalledTimes(1);
    expect(open('alice').prefs.search).toBe('web');
  });

  it.each([
    ['the scope ends', ({ close }) => close()],
    ['the page is hidden', () => window.dispatchEvent(new Event('pagehide'))],
    ['the page flushes it', ({ flush }) => flush()],
  ])('writes a change at once when %s', (_, act) => {
    const state = open('alice');
    state.prefs.search = 'web';
    act(state);
    expect(open('alice').prefs.search).toBe('web');
    expect(vi.getTimerCount()).toBe(0);
  });

  it('stops listening for the page to hide once the scope ends', () => {
    const remove = vi.spyOn(window, 'removeEventListener');
    open('alice').close();
    expect(remove).toHaveBeenCalledWith('pagehide', expect.any(Function));
  });

  it('forgets the state once each field is back at its default', () => {
    const first = open('alice');
    first.prefs.search = 'web';
    first.flush();
    first.prefs.search = '';
    first.close();
    expect(storage.length).toBe(0);
  });

  it('starts at the defaults, and still saves changes, when a link ignores it', () => {
    const first = open('alice');
    first.prefs.search = 'web';
    first.close();

    const linked = open('alice', 'disks', { ignoreSaved: true });
    expect(linked.prefs).toEqual(DEFAULTS);
    linked.close();
    expect(open('alice').prefs.search).toBe('web');

    const changed = open('alice', 'disks', { ignoreSaved: true });
    changed.prefs.inUse = true;
    changed.close();
    expect(open('alice').prefs).toEqual({ search: '', inUse: true });
  });

  it('lasts only for the visit when storage is blocked', () => {
    vi.stubGlobal('localStorage', blockedStorage());
    const state = open('alice');
    expect(state.prefs).toEqual(DEFAULTS);
    state.prefs.search = 'web';
    expect(state.prefs.search).toBe('web');
    expect(() => state.close()).not.toThrow();
    expect(open('alice').prefs).toEqual(DEFAULTS);
  });
});
