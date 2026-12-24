// @vitest-environment happy-dom
// Draft History while a snapshot is restored or deleted: a ring in place of
// its row's icon, the other actions wait, and what the dialog does after.

import { describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

import HistoryDialog from '@/components/builder/dialogs/HistoryDialog.vue';
import { useBuilderStore } from '@/builder/store.js';

describe('Draft History', () => {
  test('restoring a snapshot shows a ring on its Restore, which keeps its name and focus', async () => {
    const pinia = createPinia();
    const store = useBuilderStore(pinia);
    let restored;

    vi.spyOn(store, 'fetchHistory').mockResolvedValue();
    const restore = vi.spyOn(store, 'restoreSnapshot').mockImplementation(
      () =>
        new Promise((resolve) => {
          restored = resolve;
        }),
    );

    store.serverHistory = [
      { id: 's1', summary: '', createdAt: '2026-09-27T10:00:00Z' },
      {
        id: 's2',
        summary: 'Added device',
        createdAt: '2026-09-27T10:01:00Z',
        current: true,
      },
    ];

    const wrapper = mount(HistoryDialog, {
      attachTo: document.body,
      global: { plugins: [pinia] },
    });
    // Newest first: the current snapshot, then the first one.
    const [current, first] = wrapper.findAll('[data-testid="history-restore"]');
    const name = first.attributes('aria-label');

    first.element.focus();
    await first.trigger('click');

    expect(restore).toHaveBeenCalledExactlyOnceWith('s1');
    expect(first.attributes('aria-busy')).toBe('true');
    expect(first.find('[data-testid="builder-spinner"]').exists()).toBe(true);
    expect(first.find('.builder-icon--restore').exists()).toBe(false);
    expect(first.attributes('aria-label')).toBe(name);
    expect(document.activeElement).toBe(first.element);
    expect(current.attributes('aria-busy')).toBeUndefined();
    for (const other of wrapper.findAll('[data-testid="history-delete"]')) {
      expect(other.attributes('aria-disabled')).toBe('true');
    }
    expect(wrapper.get('[data-testid="history-status"]').text()).toBe(
      'Restoring the snapshot…',
    );

    // A second press restores nothing more.
    await first.trigger('click');
    expect(restore).toHaveBeenCalledOnce();

    restored(true);
    await flushPromises();
    expect(wrapper.emitted('close')).toHaveLength(1);
  });
});

describe('deleting a snapshot in Draft History', () => {
  const at = (minute) => `2026-09-27T10:0${minute}:00Z`;
  const HISTORY = [
    { id: 's1', summary: '', createdAt: at(0) },
    { id: 's2', summary: '', createdAt: at(1) },
    { id: 's3', summary: 'Added device', createdAt: at(2), current: true },
  ];

  // The dialog over HISTORY. `answer` settles the delete under way, with the
  // history that the server then has.
  function open() {
    const pinia = createPinia();
    const store = useBuilderStore(pinia);
    let settle;

    vi.spyOn(store, 'fetchHistory').mockResolvedValue();
    vi.spyOn(store, 'deleteSnapshot').mockImplementation(
      () =>
        new Promise((resolve) => {
          settle = resolve;
        }),
    );

    store.serverHistory = HISTORY;

    const wrapper = mount(HistoryDialog, {
      attachTo: document.body,
      global: { plugins: [pinia] },
    });
    const part = (id) => wrapper.find(`[data-testid="${id}"]`);
    // The Delete of the snapshot whose name starts with `name`.
    const button = (name) =>
      wrapper.get(
        `[data-testid="history-delete"][aria-label^="Delete ${name}"]`,
      );

    return {
      part,
      async confirm(name) {
        button(name).element.focus();
        await button(name).trigger('click');
        await part('confirm-accept').trigger('click');
      },
      async answer(result, history) {
        store.serverHistory = history;
        settle(result);
        await flushPromises();
      },
    };
  }

  test('a history that comes back empty says so and leaves focus on the dialog', async () => {
    const { part, confirm, answer } = open();

    await confirm('Saved snapshot');
    await answer({ deleted: false, message: 'That snapshot is gone.' }, []);

    expect(part('history-table').exists()).toBe(false);
    expect(part('history-status').text()).toBe(
      'This draft has no snapshots yet.',
    );
    expect(document.activeElement).toBe(part('history-dialog').element);
  });
});
