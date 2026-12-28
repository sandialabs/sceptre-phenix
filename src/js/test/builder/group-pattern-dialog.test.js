// @vitest-environment happy-dom
// Auto-Group by Name Pattern, mounted and driven as a user would: what a
// refusal says, where focus goes, and what closing it stops. Its form is in
// counts-settings-render.test.js.

import { beforeEach, describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

import GroupPatternDialog from '@/components/builder/dialogs/GroupPatternDialog.vue';
import { useBuilderStore } from '@/builder/store.js';

import { sampleDocument } from './fixtures.js';

beforeEach(() => localStorage.clear());

function open() {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);

  store.doc = sampleDocument().doc;

  const onClose = vi.fn();
  const wrapper = mount(GroupPatternDialog, {
    attachTo: document.body,
    props: { onClose },
    global: { plugins: [pinia] },
  });
  const by = (testid) =>
    wrapper.find(`[data-testid="group-pattern-${testid}"]`);

  return {
    store,
    wrapper,
    onClose,
    by,
    async submit(pattern) {
      await by('field').setValue(pattern);
      by('submit').element.focus();
      await by('submit').trigger('click');
      await flushPromises();
    },
  };
}

describe('the Auto-Group by Name Pattern dialog', () => {
  test('a pattern that does not compile is marked, and another problem is not blamed on it; focus goes to the field for both', async () => {
    const { store, onClose, by, submit } = open();
    const before = store.doc;

    expect(document.activeElement).toBe(by('field').element);
    await submit('(');
    expect(by('error').text()).not.toBe('');
    expect(by('field').attributes('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(by('field').element);

    store.layoutRunning = true;
    await submit('^[a-z]+');
    expect(by('error').text()).toBe('Auto layout is still running.');
    expect(by('field').attributes('aria-invalid')).toBeUndefined();
    expect(by('field').attributes('aria-describedby')).toContain(
      'group-pattern-error',
    );
    expect(document.activeElement).toBe(by('field').element);
    expect(store.doc).toBe(before);
    expect(onClose).not.toHaveBeenCalled();
  });

  test('two submits run one pattern, which closing the dialog ends', async () => {
    const { store, wrapper, onClose, by, submit } = open();
    let settle;

    store.autoGroupByPattern = vi.fn(
      () =>
        new Promise((resolve) => {
          settle = resolve;
        }),
    );
    await submit('^web');
    await wrapper.get('form').trigger('submit');
    expect(store.autoGroupByPattern).toHaveBeenCalledOnce();
    expect(by('submit').attributes('aria-busy')).toBe('true');

    const [[pattern, { signal }]] = store.autoGroupByPattern.mock.calls;

    expect(pattern).toBe('^web');
    expect(signal.aborted).toBe(false);
    await by('cancel').trigger('click');
    expect(onClose).toHaveBeenCalledOnce();

    wrapper.unmount();
    expect(signal.aborted).toBe(true);
    settle({ groups: null, problem: '', invalid: false });
    await flushPromises();
    expect(onClose).toHaveBeenCalledOnce();
  });
});
