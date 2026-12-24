// @vitest-environment happy-dom
// Draft History compares two ticked snapshots: what it reads and shows, and
// what a failed read, a changed tick and a delete do.

import { beforeEach, describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { markRaw } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';

import { makeCounter, scaffold } from './arbitraries.js';
import HistoryDialog from '@/components/builder/dialogs/HistoryDialog.vue';
import { formatTimestamp } from '@/builder/format.js';
import { addNode, setScenarios } from '@/builder/model.js';
import { useBuilderStore } from '@/builder/store.js';
import { deepCopy } from '@/builder/values.js';

const api = vi.hoisted(() => ({ getSnapshot: vi.fn() }));

vi.mock('@/builder/api.js', async (importOriginal) => {
  const actual = await importOriginal();

  return { ...actual, builderApi: { ...actual.builderApi, ...api } };
});

const counter = makeCounter();
const FIRST = scaffold(counter);
const SECOND = addNode(FIRST, {
  id: counter.id(),
  kind: 'device',
  hostname: 'plc',
  position: { x: 900, y: 0 },
}).doc;
// As an older version could store it: with a stale switch label.
const STALE = deepCopy(SECOND);

STALE.nodes.find((node) => node.kind === 'switch').label = 'old name';

const DOCUMENTS = {
  s1: FIRST,
  s2: SECOND,
  s3: setScenarios(SECOND, ['ntp']),
  s4: STALE,
};
const HISTORY = [
  { id: 's1', createdAt: '2026-10-26T10:01:00Z' },
  { id: 's2', summary: 'Added device', createdAt: '2026-10-26T10:02:00Z' },
  { id: 's3', summary: 'Updated scenarios', createdAt: '2026-10-26T10:03:00Z' },
  {
    id: 's4',
    summary: 'Removed scenarios',
    createdAt: '2026-10-26T10:04:00Z',
    current: true,
  },
];
const NAMES = Object.fromEntries(
  HISTORY.map(({ id, summary = 'Draft created', createdAt }) => [
    id,
    `${summary}, ${formatTimestamp(createdAt, { seconds: true })}`,
  ]),
);

let pinia;
let store;

beforeEach(() => {
  pinia = createPinia();
  store = useBuilderStore(pinia);
  vi.spyOn(store, 'fetchHistory').mockResolvedValue();
  store.autosave = markRaw({});
  store.draftId = 'd1';
  store.serverHistory = HISTORY;
  api.getSnapshot.mockReset().mockImplementation(async (_, id) => ({
    document: deepCopy(DOCUMENTS[id]),
  }));
});

function open() {
  const wrapper = mount(HistoryDialog, {
    attachTo: document.body,
    global: { plugins: [pinia] },
  });
  const part = (id) => wrapper.find(`[data-testid="history-${id}"]`);

  return {
    wrapper,
    compare: part('compare'),
    // The checkbox of a snapshot, found by the name that its label gives it.
    box: (id) =>
      wrapper
        .findAll('label')
        .find((label) => label.text() === `Compare ${NAMES[id]}`)
        .get('input'),
    changes: () =>
      part('changes').exists()
        ? {
            title: part('changes').get('h3').text(),
            lines: part('changes')
              .findAll('li, p')
              .map((line) => line.text()),
          }
        : null,
    said: () => part('compare-status').text(),
    problem: () => part('compare-problem').text(),
    refused: () => (part('problem').exists() ? part('problem').text() : ''),
  };
}

async function press(...controls) {
  for (const control of controls) {
    await control.trigger('click');
  }

  await flushPromises();
}

// Makes the reads of snapshots wait; each returned function answers one, and
// its `fail` refuses it.
function heldReads() {
  const answer = {};

  api.getSnapshot.mockImplementation(
    (_, id) =>
      new Promise((resolve, reject) => {
        answer[id] = () => resolve({ document: deepCopy(DOCUMENTS[id]) });
        answer[id].fail = () => reject(new Error('offline'));
      }),
  );

  return answer;
}

const readIds = () => api.getSnapshot.mock.calls.map(([, id]) => id);
const disabled = (control) => control.attributes('aria-disabled');

describe('comparing two snapshots in Draft History', () => {
  test.each([
    ['the older first', ['s1', 's3']],
    ['the newer first', ['s3', 's1']],
  ])('ticked %s, shows the changes from the older one', async (_, ids) => {
    const { compare, box, changes, said } = open();

    await press(...ids.map(box), compare);

    expect(changes()).toEqual({
      title: `Changes from ${NAMES.s1} to ${NAMES.s3}`,
      lines: ['1 node added', 'Scenarios changed'],
    });
    expect(said()).toBe(
      `Changes from ${NAMES.s1} to ${NAMES.s3}. 1 node added. Scenarios changed.`,
    );
  });

  test('says when nothing changed, also where only a stale switch label differs', async () => {
    const { compare, box, changes, said } = open();

    await press(box('s2'), box('s4'), compare);

    expect(changes().lines).toEqual(['Nothing changed.']);
    expect(said()).toMatch(/\. Nothing changed\.$/);
  });

  test('needs two ticks, and takes no third', async () => {
    const { compare, box, wrapper } = open();
    const hint = document.getElementById(
      compare.attributes('aria-describedby'),
    );

    expect(hint.textContent).toMatch(/^\s*Tick two snapshots/);

    await press(box('s1'), compare);
    expect(disabled(compare)).toBe('true');
    expect(api.getSnapshot).not.toHaveBeenCalled();

    await press(box('s2'));
    expect(disabled(compare)).toBeUndefined();
    expect(disabled(box('s3'))).toBe('true');
    expect(box('s3').attributes('aria-describedby')).toBe(hint.id);
    expect(disabled(box('s1'))).toBeUndefined();

    await press(box('s3'));
    expect(box('s3').element.checked).toBe(false);

    await press(box('s1'), box('s3'));
    expect(
      wrapper
        .findAll('input:checked')
        .map((input) => input.element.closest('label').textContent.trim()),
    ).toEqual([`Compare ${NAMES.s3}`, `Compare ${NAMES.s2}`]);
  });

  test('reads each snapshot once while it is open, and a changed tick clears the result', async () => {
    const { compare, box, changes, said } = open();

    await press(box('s1'), box('s2'), compare);
    const first = changes();

    await press(box('s2'));
    expect(changes()).toBeNull();
    expect(said()).toBe('');

    await press(box('s2'), compare);
    expect(changes()).toEqual(first);

    await press(box('s1'), box('s3'), compare);
    expect(changes().title).toContain(NAMES.s3);
    expect(readIds()).toEqual(['s1', 's2', 's3']);
  });

  test('drops the answer when the ticks change meanwhile', async () => {
    const answer = heldReads();
    const { compare, box, changes, said } = open();

    await press(box('s1'), box('s2'), compare);
    expect(compare.attributes('aria-busy')).toBe('true');
    expect(said()).toBe('Comparing the snapshots…');

    await press(box('s1'), box('s3'));
    expect(compare.attributes('aria-busy')).toBeUndefined();
    answer.s1();
    answer.s2();
    await flushPromises();
    expect(changes()).toBeNull();
    expect(said()).toBe('');

    await press(compare);
    answer.s3();
    await flushPromises();
    expect(changes()).toEqual({
      title: `Changes from ${NAMES.s2} to ${NAMES.s3}`,
      lines: ['Scenarios changed'],
    });
    expect(readIds()).toEqual(['s1', 's2', 's3']);
  });

  test('says which snapshot could not be read, and reads only that one again', async () => {
    const { compare, box, changes, said, problem } = open();

    api.getSnapshot.mockImplementationOnce(async () => {
      throw Object.assign(new Error('gone'), {
        response: {
          status: 404,
          data: { message: 'phenix cannot find snapshot' },
        },
      });
    });
    await press(box('s2'), box('s1'), compare);

    expect(problem()).toBe(
      `${NAMES.s1}: That snapshot is no longer in the draft history. Open Draft History again to see the current list.`,
    );
    expect(changes()).toBeNull();
    expect(said()).toBe('');
    expect(store.error).toBe('');

    await press(compare);
    expect(problem()).toBe('');
    expect(changes().lines).toEqual(['1 node added']);
    expect(readIds()).toEqual(['s1', 's2', 's1']);
  });

  test('a changed tick clears the reason that a snapshot could not be read', async () => {
    const { compare, box, problem } = open();

    api.getSnapshot.mockRejectedValueOnce(new Error('offline'));
    await press(box('s1'), box('s2'), compare);
    expect(problem()).toContain(NAMES.s1);

    await press(box('s1'));
    expect(problem()).toBe('');
  });

  test('does not compare a snapshot that the Builder cannot read', async () => {
    const { compare, box, changes, problem } = open();

    api.getSnapshot.mockResolvedValueOnce({
      document: { ...deepCopy(FIRST), revision: 99 },
    });
    await press(box('s1'), box('s2'), compare);

    expect(changes()).toBeNull();
    expect(problem()).toMatch(
      new RegExp(`^${NAMES.s1}: Could not read the snapshot\\.`),
    );
  });

  test.each([
    ['answers', (read) => read()],
    ['fails', (read) => read.fail()],
  ])(
    'shows nothing when a read %s after another draft opened',
    async (_, settle) => {
      const answer = heldReads();
      const { compare, box, changes, problem } = open();

      await press(box('s1'), box('s2'), compare);
      store.draftId = 'd2';
      settle(answer.s1);
      settle(answer.s2);
      await flushPromises();

      expect(changes()).toBeNull();
      expect(problem()).toBe('');
    },
  );

  test('a failed read leaves the reason that a delete was refused', async () => {
    const answer = heldReads();
    const { compare, box, problem, refused, wrapper } = open();

    vi.spyOn(store, 'deleteSnapshot').mockResolvedValue({
      deleted: false,
      message: 'This draft changed on the server.',
    });
    await press(box('s1'), box('s2'), compare);
    await press(wrapper.get(`[aria-label="Delete ${NAMES.s3}"]`));
    await press(wrapper.get('[data-testid="confirm-accept"]'));
    answer.s1.fail();
    answer.s2();
    await flushPromises();

    expect(refused()).toBe('This draft changed on the server.');
    expect(problem()).toContain(NAMES.s1);
  });

  test('waits for a delete, which takes the tick of its snapshot and the result', async () => {
    let done;

    vi.spyOn(store, 'deleteSnapshot').mockImplementation(
      () =>
        new Promise((resolve) => {
          done = () => {
            store.serverHistory = HISTORY.filter(({ id }) => id !== 's2');
            resolve({ deleted: true, message: '' });
          };
        }),
    );
    const { compare, box, changes, wrapper } = open();

    await press(box('s1'), box('s2'), compare);
    await press(wrapper.get(`[aria-label="Delete ${NAMES.s2}"]`));
    await press(wrapper.get('[data-testid="confirm-accept"]'));
    expect(disabled(compare)).toBe('true');

    done();
    await flushPromises();

    expect(changes()).toBeNull();
    expect(disabled(compare)).toBe('true');
    expect(disabled(box('s3'))).toBeUndefined();

    await press(box('s3'), compare);
    expect(changes().title).toBe(`Changes from ${NAMES.s1} to ${NAMES.s3}`);
  });
});
