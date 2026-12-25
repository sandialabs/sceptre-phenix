// When a view reads the server's disk images (diskReads.js).

import { mount } from '@vue/test-utils';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { nextTick, ref } from 'vue';

import { useDiskReads } from '@/builder/diskReads.js';

let visibility;

beforeEach(() => {
  vi.useFakeTimers();
  visibility = vi
    .spyOn(document, 'visibilityState', 'get')
    .mockReturnValue('visible');
});

afterEach(() => {
  visibility.mockRestore();
  vi.useRealTimers();
});

function show(state) {
  visibility.mockReturnValue(state);
  document.dispatchEvent(new Event('visibilitychange'));
}

function mountReader(shown) {
  const fetchDisks = vi.fn();
  const wrapper = mount({
    setup() {
      useDiskReads({ fetchDisks }, shown);

      return () => null;
    },
  });

  return { fetchDisks, wrapper };
}

test('the images are read again only as an old page shows again, until the view closes', () => {
  const { fetchDisks, wrapper } = mountReader();

  expect(fetchDisks).toHaveBeenCalledTimes(1);

  show('hidden');
  show('visible');
  expect(fetchDisks, 'read a moment ago').toHaveBeenCalledTimes(1);

  vi.advanceTimersByTime(30_000);
  show('hidden');
  expect(fetchDisks, 'the page is hidden').toHaveBeenCalledTimes(1);
  show('visible');
  expect(fetchDisks).toHaveBeenCalledTimes(2);

  wrapper.unmount();
  vi.advanceTimersByTime(30_000);
  show('visible');
  expect(fetchDisks).toHaveBeenCalledTimes(2);
});

test('a view that is not shown reads nothing until it shows', async () => {
  const active = ref(false);
  const { fetchDisks } = mountReader(() => active.value);

  show('visible');
  expect(fetchDisks).not.toHaveBeenCalled();

  active.value = true;
  await nextTick();
  expect(fetchDisks).toHaveBeenCalledTimes(1);
});
