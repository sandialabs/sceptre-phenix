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

  test('a restore that ends after the dialog closed does not close the next dialog', async () => {
    const pinia = createPinia();
    const store = useBuilderStore(pinia);
    let restored;

    vi.spyOn(store, 'fetchHistory').mockResolvedValue();
    vi.spyOn(store, 'restoreSnapshot').mockImplementation(
      () =>
        new Promise((resolve) => {
          restored = resolve;
        }),
    );
    store.serverHistory = [
      { id: 's1', summary: '', createdAt: '2026-09-27T10:00:00Z' },
    ];

    const onClose = vi.fn();
    const wrapper = mount(HistoryDialog, {
      props: { onClose },
      global: { plugins: [pinia] },
    });

    await wrapper.get('[data-testid="history-restore"]').trigger('click');
    wrapper.unmount();
    restored(true);
    await flushPromises();
    expect(onClose).not.toHaveBeenCalled();
  });
});

describe('deleting a snapshot in Draft History', () => {
  const at = (minute) => `2026-09-27T10:0${minute}:00Z`;
  const HISTORY = [
    { id: 's1', summary: '', createdAt: at(0) },
    { id: 's2', summary: '', createdAt: at(1) },
    { id: 's3', summary: 'Added device', createdAt: at(2), current: true },
  ];
  const without = (id) => HISTORY.filter((entry) => entry.id !== id);

  // The dialog over HISTORY. `answer` settles the delete under way, with the
  // history that the server then has.
  function open() {
    const pinia = createPinia();
    const store = useBuilderStore(pinia);
    let settle;

    vi.spyOn(store, 'fetchHistory').mockResolvedValue();
    const remove = vi.spyOn(store, 'deleteSnapshot').mockImplementation(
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
      wrapper,
      remove,
      part,
      button,
      async confirm(name) {
        button(name).element.focus();
        await button(name).trigger('click');
        await part('confirm-accept').trigger('click');
      },
      async answer(result, history = HISTORY) {
        store.serverHistory = history;
        settle(result);
        await flushPromises();
      },
    };
  }

  test('the current snapshot has no confirmation to open', async () => {
    const { part, button } = open();

    await button('Added device').trigger('click');
    expect(part('history-confirm').exists()).toBe(false);
    expect(part('confirm-accept').exists()).toBe(false);
  });

  test('two presses of the confirmation delete once, and focus moves to the next older snapshot', async () => {
    const { remove, part, button, answer } = open();

    await button('Saved snapshot').trigger('click');

    const accept = part('confirm-accept').element;

    accept.click();
    accept.click();
    await flushPromises();
    expect(remove).toHaveBeenCalledExactlyOnceWith('s2');
    expect(part('history-status').text()).toBe('Deleting the snapshot…');

    await answer({ deleted: true, message: '' }, without('s2'));
    expect(part('history-status').text()).toMatch(
      /^Deleted Saved snapshot, .+\. 2 snapshots, newest first\.$/,
    );
    expect(document.activeElement).toBe(button('Draft created').element);
  });

  test('a snapshot that another editor deleted leaves focus on the list', async () => {
    const { part, confirm, answer } = open();

    await confirm('Saved snapshot');
    await answer(
      { deleted: false, message: 'That snapshot is gone.' },
      without('s2'),
    );

    expect(part('history-problem').text()).toBe('That snapshot is gone.');
    expect(document.activeElement).toBe(part('history-table').element);
  });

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

  test('an answer about another draft says nothing', async () => {
    const { part, button, confirm, answer } = open();

    await confirm('Saved snapshot');
    await answer({ deleted: false, message: '' });

    expect(part('history-problem').exists()).toBe(false);
    expect(part('history-status').text()).toBe('3 snapshots, newest first.');
    expect(document.activeElement).toBe(button('Saved snapshot').element);
  });

  test('an answer after the dialog closed leaves focus where it is', async () => {
    const { wrapper, confirm, answer } = open();
    const elsewhere = document.createElement('button');

    await confirm('Saved snapshot');
    wrapper.unmount();
    document.body.append(elsewhere);
    elsewhere.focus();
    await answer({ deleted: true, message: '' }, without('s2'));

    expect(document.activeElement).toBe(elsewhere);
  });
});
