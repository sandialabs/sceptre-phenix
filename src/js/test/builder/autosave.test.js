// The save queue (autosave.js) and what keeps its changes in this browser:
// idb.js's draft stores, the unload copies, and storage.js.

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import {
  appliedOperations,
  createAutosave,
  describeState,
  initialState,
  replayHistory,
  RETRY_DELAYS,
  saveAnnouncement,
  serverCopyOf,
  staleSaveMessage,
  stampOf,
} from '@/builder/autosave.js';
import {
  clearBuilderDatabase,
  createDraftStore,
  draftKey,
  mergeUnloadCopy,
  readUnloadCopy,
  staleUnloadCopy,
  tabRecordKey,
  unloadCopyKey,
  writeUnloadCopy,
} from '@/builder/idb.js';
import { setDocumentInfo, withStamp } from '@/builder/model.js';
import { followStorageKey, pageStorage } from '@/builder/storage.js';

import { memoryStorage } from '../helpers/storage.js';
import { sampleDocument } from './fixtures.js';
import { createMemoryStore } from './memory-store.js';

// The document renamed, which tells the snapshots of a test apart.
function named(doc, name) {
  return setDocumentInfo(doc, { name });
}

// The in-memory draft store. `written` lists every snapshot write, by commit
// id.
function memoryStore() {
  const store = createMemoryStore();
  const put = store.put;

  store.written = [];
  store.put = (record, changes = {}) => {
    store.written.push(...(changes.write || []).map((entry) => entry.id));

    return put(record, changes);
  };

  return store;
}

// A save answers with the draft alone, as the server does: its snapshot id,
// but no history.
function fakeApi(overrides = {}) {
  let revision = 1;

  return {
    appendSnapshot: vi.fn(async () => {
      revision += 1;

      return {
        draft: { id: 'd1', snapshotId: `s${revision}` },
        history: null,
        cursor: revision - 1,
        etag: `"${revision}"`,
      };
    }),
    moveCursor: vi.fn(async () => ({
      draft: { id: 'd1' },
      etag: `"${revision}"`,
    })),
    createDraft: vi.fn(async () => ({
      draft: { id: 'd2' },
      etag: '"1"',
    })),
    ...overrides,
  };
}

function conflict() {
  return Object.assign(new Error('conflict'), {
    response: { status: 412, data: {} },
  });
}

let doc;

beforeEach(() => {
  doc = sampleDocument().doc;
});

async function attached(options = {}) {
  const store = options.store || memoryStore();
  const api = options.api || fakeApi();
  const queue = createAutosave({
    api,
    store,
    actor: 'alice',
    setTimeout: options.setTimeout || (() => 0),
    clearTimeout: () => {},
    isOnline: options.isOnline || (() => true),
    ...options.extra,
  });

  await queue.attach({ draftId: 'd1', etag: '"1"' });

  return { queue, api, store };
}

describe('one commit, one snapshot', () => {
  test('each distinct commit posts its own snapshot in order', async () => {
    const { queue, api } = await attached();

    await queue.commit({ id: 'c1', label: 'Added a device', snapshot: doc });
    await queue.commit({ id: 'c2', label: 'Added a switch', snapshot: doc });
    await queue.commit({ id: 'c3', label: 'Connected nodes', snapshot: doc });

    expect(api.appendSnapshot).toHaveBeenCalledTimes(3);
    expect(
      api.appendSnapshot.mock.calls.map((call) => call[1].summary),
    ).toEqual(['Added a device', 'Added a switch', 'Connected nodes']);
  });

  test('commits are never coalesced, even back to back', async () => {
    const { queue, api } = await attached();

    await Promise.all([
      queue.commit({ id: 'c1', label: 'one', snapshot: doc }),
      queue.commit({ id: 'c2', label: 'two', snapshot: doc }),
      queue.commit({ id: 'c3', label: 'three', snapshot: doc }),
    ]);

    expect(api.appendSnapshot).toHaveBeenCalledTimes(3);
  });

  test('each snapshot carries the ETag returned by the previous one', async () => {
    const { queue, api } = await attached();

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    await queue.commit({ id: 'c2', label: 'two', snapshot: doc });

    expect(api.appendSnapshot.mock.calls[0][2]).toBe('"1"');
    expect(api.appendSnapshot.mock.calls[1][2]).toBe('"2"');
  });

  test('a cursor move is queued behind pending snapshots', async () => {
    const order = [];
    const api = fakeApi({
      appendSnapshot: vi.fn(async () => {
        order.push('snapshot');

        return {
          draft: { snapshotId: 'server-c1' },
          history: null,
          cursor: 0,
          etag: '"2"',
        };
      }),
      moveCursor: vi.fn(async () => {
        order.push('cursor');

        return { draft: {}, etag: '"3"' };
      }),
    });
    const { queue } = await attached({ api });

    const commit = queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    const cursor = queue.moveCursor({ commitId: 'c1' });

    await Promise.all([commit, cursor]);

    expect(order).toEqual(['snapshot', 'cursor']);
    expect(api.moveCursor.mock.calls[0][1]).toEqual({
      snapshotId: 'server-c1',
    });
  });

  test('the local ordered log is persisted before the server call', async () => {
    const store = memoryStore();
    const key = draftKey('alice', 'd1');
    const api = fakeApi({
      appendSnapshot: vi.fn(async () => {
        const record = await store.get(key);

        expect(record.queue).toHaveLength(1);
        expect(record.entries).toEqual([
          expect.objectContaining({ id: 'c1', snapshot: doc }),
        ]);

        return { draft: {}, etag: '"2"' };
      }),
    });
    const { queue } = await attached({ store, api });

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    // Once the queue drains, nothing is left on this device.
    expect(await store.all()).toEqual([]);
    expect(store.snapshots.size).toBe(0);
  });

  // An edit writes its own snapshot once, and the draft record keeps no
  // snapshot, however long the history is.
  test('each snapshot is stored once, apart from the draft record', async () => {
    const store = memoryStore();
    const { queue } = await attached({ store, isOnline: () => false });

    for (const id of ['c1', 'c2', 'c3']) {
      await queue.commit({ id, label: id, snapshot: named(doc, id) });
    }
    await queue.moveCursor({ commitId: 'c2' });

    expect(store.written).toEqual(['c1', 'c2', 'c3']);

    const [record] = await store.all();
    expect(record.queue).toHaveLength(4);
    expect(record.entries.map((entry) => entry.id)).toEqual(['c1', 'c2', 'c3']);
    expect(record.entries.some((entry) => 'snapshot' in entry)).toBe(false);
    expect(
      (await store.get(record.key)).entries.map(
        (entry) => entry.snapshot.metadata.name,
      ),
    ).toEqual(['c1', 'c2', 'c3']);
  });

  test('history is capped at the 50 snapshots the server keeps', async () => {
    const { queue } = await attached();

    for (let i = 0; i < 70; i += 1) {
      await queue.commit({ id: `c${i}`, label: `step ${i}`, snapshot: doc });
    }

    expect(queue.record.entries).toHaveLength(50);
    expect(queue.record.entries[0].id).toBe('c20');
  });
});

// A save answers with the server's creation and save stamps (withStamp in
// model.js). The queue's copy takes them, and no others.
describe('the stamp a save answers with', () => {
  const stamps = [
    {
      createdBy: 'alice',
      createdAt: '2026-10-01T15:04:05Z',
      updatedBy: 'alice',
      updatedAt: '2026-10-01T16:00:00Z',
    },
    {
      createdBy: 'alice',
      createdAt: '2026-10-01T15:04:05Z',
      updatedBy: 'alice',
      updatedAt: '2026-10-01T16:00:07Z',
    },
  ];

  function stampingApi() {
    let saves = 0;

    return fakeApi({
      appendSnapshot: vi.fn(async () => {
        saves += 1;

        return {
          draft: {
            id: 'd1',
            snapshotId: `s${saves}`,
            stamp: stamps[saves - 1],
          },
          history: null,
          cursor: saves,
          etag: `"${saves + 1}"`,
        };
      }),
    });
  }

  test('is read from a create or a save, and from nothing else', () => {
    expect(stampOf({ draft: { stamp: stamps[0] } })).toBe(stamps[0]);
    // A document that names no one answers with an empty stamp.
    expect(stampOf({ draft: { stamp: {} } })).toEqual({});
    expect(stampOf({ draft: { id: 'd1' } })).toBeNull();
    expect(stampOf({ draft: { stamp: 'alice' } })).toBeNull();
    expect(stampOf({ draft: { stamp: [stamps[0]] } })).toBeNull();
    expect(stampOf(null)).toBeNull();
  });

  test('goes into the entry the save stored, and is what the next page shows', async () => {
    const api = stampingApi();
    const seen = [];
    const { queue } = await attached({
      api,
      extra: { onDraft: (envelope, op) => seen.push([op.commitId, envelope]) },
    });
    const first = named(doc, 'first');

    await queue.commit({ id: 'c1', label: 'one', snapshot: first });

    const [entry] = queue.record.entries;

    // What was sent is what the editor held: the stamp is the server's.
    expect(api.appendSnapshot.mock.calls[0][1].document).toBe(first);
    expect(entry.snapshot.metadata).toMatchObject({
      name: 'first',
      ...stamps[0],
    });
    expect(Object.keys(entry.snapshot.metadata)).toEqual([
      'id',
      'name',
      'description',
      'createdBy',
      'createdAt',
      'updatedBy',
      'updatedAt',
    ]);
    // The document handed in is not changed under its owner.
    expect(first.metadata).not.toHaveProperty('updatedAt');
    expect(seen.map(([id, envelope]) => [id, stampOf(envelope)])).toEqual([
      ['c1', stamps[0]],
    ]);

    // The next edit is built from the stamped copy, and sends that stamp.
    // The server replaces it, and the entry takes the new one.
    await queue.commit({
      id: 'c2',
      label: 'two',
      snapshot: named(entry.snapshot, 'second'),
    });

    expect(
      api.appendSnapshot.mock.calls[1][1].document.metadata.updatedAt,
    ).toBe(stamps[0].updatedAt);
    expect(
      queue.record.entries.map((item) => item.snapshot.metadata.updatedAt),
    ).toEqual([stamps[0].updatedAt, stamps[1].updatedAt]);
  });

  test('a save without one leaves the entry as it was', async () => {
    const { queue } = await attached();

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(queue.record.entries[0].snapshot).toBe(doc);
  });

  // An entry a queued undo or redo still needs is written again once its
  // save is confirmed, so a reload shows who saved it.
  test('an entry the store keeps is stored again with its stamp', async () => {
    const store = memoryStore();
    const api = stampingApi();
    let online = false;
    const { queue } = await attached({ api, store, isOnline: () => online });

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    await queue.commit({ id: 'c2', label: 'two', snapshot: doc });
    await queue.moveCursor({ commitId: 'c1' });
    expect(store.written).toEqual(['c1', 'c2']);

    // The cursor move fails, so the queue keeps it, and c1 with it.
    api.moveCursor.mockRejectedValueOnce(new Error('offline'));
    online = true;
    await queue.flush();

    expect(queue.record.queue.map((op) => op.kind)).toEqual(['cursor']);
    // Not c2: nothing queued needs it once it is saved.
    expect(store.written).toEqual(['c1', 'c2', 'c1']);

    const kept = await queue.recover('d1');

    expect(kept.entries.map((entry) => entry.id)).toEqual(['c1']);
    expect(kept.entries[0].snapshot.metadata).toMatchObject(stamps[0]);
  });

  test('a fork gives each entry the stamp the new draft stored it with', async () => {
    const forked = [
      { ...stamps[0], updatedBy: 'bob', updatedAt: '2026-10-02T10:00:00Z' },
      { ...stamps[0], updatedBy: 'bob', updatedAt: '2026-10-02T10:00:01Z' },
      { ...stamps[0], updatedBy: 'bob', updatedAt: '2026-10-02T10:00:02Z' },
    ];
    let saves = 0;
    const api = fakeApi({
      createDraft: vi.fn(async () => ({
        draft: { id: 'd2', snapshotId: 'f0', stamp: forked[0] },
        etag: '"f0"',
      })),
      appendSnapshot: vi.fn(async (id) => {
        saves += 1;

        return {
          draft: {
            id,
            snapshotId: `f${saves}`,
            stamp: forked[saves],
          },
          etag: `"f${saves}"`,
        };
      }),
    });
    const queue = createAutosave({ api, store: memoryStore(), actor: 'bob' });
    // The history as the editor holds it: each entry with the stamp of the
    // save that stored it in the draft it leaves.
    const held = withStamp(doc, stamps[0]);
    const history = [
      { id: 'base', label: 'initial', snapshot: held },
      { id: 'kept', label: 'Added device', snapshot: named(held, 'b') },
      { id: 'redo', label: 'Added switch', snapshot: named(held, 'c') },
    ];

    await queue.attach({ draftId: 'd1', etag: '"1"' });

    const created = await queue.forkLocalHistory({
      title: 'Copy',
      entries: history,
      index: 1,
    });

    // The new draft keeps the creator from the server. A fork sends no file
    // name.
    expect(api.createDraft.mock.calls[0][0].document.metadata).toMatchObject({
      createdBy: 'alice',
      createdAt: '2026-10-01T15:04:05Z',
    });
    expect(api.createDraft.mock.calls[0][0]).not.toHaveProperty('sourceFile');
    expect([...created.stamps]).toEqual([
      ['base', forked[0]],
      ['kept', forked[1]],
      ['redo', forked[2]],
    ]);
    expect(
      queue.record.entries.map((entry) => [
        entry.snapshot.metadata.updatedBy,
        entry.snapshot.metadata.updatedAt,
      ]),
    ).toEqual(forked.map((stamp) => [stamp.updatedBy, stamp.updatedAt]));
    // The entries handed in are the caller's to stamp.
    expect(history[1].snapshot.metadata.updatedBy).toBe('alice');
  });
});

describe('recovery', () => {
  test('a full local log with pending work is recovered', async () => {
    const store = memoryStore();
    const first = await attached({ store, isOnline: () => false });

    await first.queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    const second = await attached({ store, isOnline: () => false });
    const recovered = await second.queue.recover('d1');

    expect(recovered.entries).toHaveLength(1);
    expect(recovered.entries[0]).toMatchObject({ label: 'one', snapshot: doc });
    // Attaching again wrote nothing the store already held.
    expect(store.written).toEqual(['c1']);
  });

  // A session that never saw a save's answer (the tab closed, or another
  // draft was opened) finds the snapshot by its operation id.
  test('operations the server already holds are recognised by their id', () => {
    const queue = [
      { kind: 'snapshot', opId: 'c1', commitId: 'c1' },
      { kind: 'cursor', opId: 'cursor-c0-1', commitId: 'c0' },
      { kind: 'snapshot', opId: 'c2', commitId: 'c2' },
      { kind: 'snapshot', opId: 'c3', commitId: 'c3' },
    ];
    const history = [
      { id: 's1' },
      { id: 's2', opId: 'c1' },
      { id: 's3', opId: 'c2' },
    ];

    expect(appliedOperations(queue, history)).toEqual({
      count: 3,
      snapshotIds: new Map([
        ['c1', 's2'],
        ['c2', 's3'],
      ]),
    });
    expect(appliedOperations(queue, null).count).toBe(0);
  });

  // An edit undone before a later edit is on no branch the server keeps, so
  // the recovered history leaves it out.
  test('the recovered history follows the queue as the server does', () => {
    const base = { id: 'b', serverSnapshotId: 's1' };
    const entries = ['x', 'y', 'z'].map((id) => ({ id }));

    expect(
      replayHistory(
        [base],
        0,
        [
          { kind: 'snapshot', commitId: 'x' },
          { kind: 'cursor', snapshotId: 's1' },
          { kind: 'snapshot', commitId: 'y' },
          { kind: 'snapshot', commitId: 'z' },
          { kind: 'cursor', commitId: 'y' },
        ],
        entries,
      ),
    ).toEqual({ entries: [base, entries[1], entries[2]], index: 1 });

    // A refused snapshot a later edit replaces is skipped, as the queue
    // skips it.
    expect(
      replayHistory(
        [base],
        0,
        [
          { kind: 'snapshot', commitId: 'x', rejected: 'invalid' },
          { kind: 'snapshot', commitId: 'y' },
        ],
        entries,
      ),
    ).toEqual({ entries: [base, entries[1]], index: 1 });

    // An offline undo past the opened snapshot makes a held entry current,
    // with the opened snapshot to redo, as on the server.
    const older = { id: 'a', serverSnapshotId: 's0' };
    const opened = { id: 'b', serverSnapshotId: 's1' };

    expect(
      replayHistory(
        [base],
        0,
        [{ kind: 'cursor', snapshotId: 's0', commitId: 'a' }],
        [older, opened],
      ),
    ).toEqual({ entries: [older, base], index: 0 });

    // An offline redo to a held entry goes after the snapshot it follows,
    // and a move to an entry held nowhere changes nothing.
    const newer = { id: 'c', serverSnapshotId: 's2' };

    expect(
      replayHistory(
        [base],
        0,
        [
          { kind: 'cursor', snapshotId: 's2', commitId: 'c' },
          { kind: 'cursor', snapshotId: 'gone', commitId: 'gone' },
        ],
        [opened, newer],
      ),
    ).toEqual({ entries: [base, newer], index: 1 });
  });

  // An undo to the draft as opened, never saved from this device, stores it
  // first with the queue so a reload can show it.
  test('an undo to the draft as opened is stored with the queue', async () => {
    const store = memoryStore();
    const { queue } = await attached({ store, isOnline: () => false });

    await queue.commit({ id: 'c1', label: 'Added', snapshot: doc });
    await queue.moveCursor({
      snapshotId: 's1',
      commitId: 'opened',
      entry: {
        id: 'opened',
        label: 'Draft loaded',
        snapshot: doc,
        serverSnapshotId: 's1',
      },
    });

    const recovered = await queue.recover('d1');

    expect(recovered.entries.map((entry) => entry.id)).toEqual([
      'opened',
      'c1',
    ]);
    expect(store.written).toEqual(['c1', 'opened']);
  });

  describe('lifecycle', () => {
    test('dispose prevents an in-flight completion from emitting or retrying', async () => {
      let resolveRequest;
      const setTimeout = vi.fn();
      const onState = vi.fn();
      const onDraft = vi.fn();
      const api = fakeApi({
        appendSnapshot: vi.fn(
          () =>
            new Promise((resolve) => {
              resolveRequest = resolve;
            }),
        ),
      });
      const { queue } = await attached({
        api,
        setTimeout,
        extra: { onState, onDraft },
      });
      const pending = queue.commit({
        id: 'c1',
        label: 'one',
        snapshot: doc,
      });

      await vi.waitFor(() => expect(api.appendSnapshot).toHaveBeenCalled());
      queue.dispose();
      const stateCalls = onState.mock.calls.length;
      resolveRequest({
        draft: { snapshotId: 's2' },
        history: null,
        cursor: 0,
        etag: '"2"',
      });
      await pending;

      expect(onState).toHaveBeenCalledTimes(stateCalls);
      expect(onDraft).not.toHaveBeenCalled();
      expect(setTimeout).not.toHaveBeenCalled();
    });

    // The server stored the snapshot, so the device must not keep it queued
    // against the old ETag, or reopening the draft reports a conflict.
    test('a save that settles after dispose is still recorded', async () => {
      let resolveRequest;
      const store = memoryStore();
      const api = fakeApi({
        appendSnapshot: vi.fn(
          () =>
            new Promise((resolve) => {
              resolveRequest = resolve;
            }),
        ),
      });
      const { queue } = await attached({ api, store });
      const pending = queue.commit({ id: 'c1', label: 'one', snapshot: doc });

      await vi.waitFor(() => expect(api.appendSnapshot).toHaveBeenCalled());
      expect(api.appendSnapshot.mock.calls[0][1].opId).toBe('c1');
      expect(await store.all()).toHaveLength(1);

      queue.dispose();
      resolveRequest({ draft: { snapshotId: 's2' }, etag: '"2"' });
      await pending;

      expect(await store.all()).toEqual([]);
      expect(api.appendSnapshot).toHaveBeenCalledOnce();
    });

    test('a save that fails after dispose stays with this device, and is not tried again', async () => {
      const setTimeout = vi.fn();
      const onState = vi.fn();
      const api = fakeApi();
      const { queue, store } = await attached({
        api,
        setTimeout,
        extra: { onState },
      });

      api.appendSnapshot.mockImplementation(async () => {
        queue.dispose();
        onState.mockClear();
        throw new Error('network');
      });
      await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

      expect(onState).not.toHaveBeenCalled();
      expect(setTimeout).not.toHaveBeenCalled();
      expect((await store.all())[0].queue).toHaveLength(1);
    });

    test('dispose stops the queue after the save under way', async () => {
      const api = fakeApi();
      const { queue, store } = await attached({ api });
      const { appendSnapshot } = api;

      api.appendSnapshot = vi.fn(async () => {
        queue.dispose();

        return appendSnapshot();
      });

      const saving = queue.commit({ id: 'c1', label: 'one', snapshot: doc });
      await Promise.all([
        saving,
        queue.commit({ id: 'c2', label: 'two', snapshot: doc }),
      ]);

      expect(api.appendSnapshot).toHaveBeenCalledOnce();
      expect((await store.all())[0].queue.map((op) => op.opId)).toEqual(['c2']);
    });

    test('dispose while the draft is read again after a conflict still saves, and tells no one', async () => {
      const remote = serverDraft();
      const { queue, onDraft } = await attachedTo(remote);
      const { getDraft } = remote.api;

      remote.touch();
      remote.api.getDraft = async () => {
        queue.dispose();

        return getDraft();
      };
      await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

      expect(remote.server.snapshots).toBe(2);
      expect(onDraft).not.toHaveBeenCalled();
    });

    // The editor makes the queue before the draft is attached to it.
    test('without a draft, a queue keeps and sends nothing', async () => {
      const api = fakeApi();
      const store = memoryStore();
      const target = new EventTarget();
      const queue = createAutosave({ api, store, actor: 'alice' });
      const entry = { id: 'c1', label: 'one', snapshot: doc };

      for (const action of [
        () => queue.commit(entry),
        () => queue.moveCursor({ snapshotId: 's1', entry }),
        () => queue.rebase({ etag: '"2"', head: null, entries: [entry] }),
        () => queue.setETag('"2"'),
        () => queue.discardLocal(),
        () => queue.retry(),
      ]) {
        expect(await action()).toMatchObject({ status: 'idle', pending: 0 });
      }

      await expect(queue.forkLocalHistory()).rejects.toThrow(
        'There is no history to save.',
      );
      queue.listen(target);
      target.dispatchEvent(new Event('offline'));
      expect(describeState(queue.state)).toBe('Offline: no unsaved changes');
      // No other tab is known of.
      await queue.rescan();
      expect(await queue.tabOpen('B')).toBe(false);
      expect(await store.all()).toEqual([]);
      expect(api.appendSnapshot).not.toHaveBeenCalled();
      expect(api.createDraft).not.toHaveBeenCalled();
    });
  });

  test('records are scoped to the actor and the draft', async () => {
    const store = memoryStore();
    const offline = { isOnline: () => false };
    const mine = createAutosave({
      api: fakeApi(),
      store,
      actor: 'alice',
      ...offline,
    });
    const theirs = createAutosave({
      api: fakeApi(),
      store,
      actor: 'bob',
      ...offline,
    });

    await mine.attach({ draftId: 'd1', etag: '"1"' });
    await theirs.attach({ draftId: 'd1', etag: '"1"' });
    await mine.commit({ id: 'c1', label: 'one', snapshot: doc });
    await theirs.commit({ id: 'c2', label: 'two', snapshot: doc });

    expect((await store.all()).map((record) => record.key)).toEqual([
      draftKey('alice', 'd1'),
      draftKey('bob', 'd1'),
    ]);
  });
});

describe('failure states', () => {
  test('a conflict stops the queue and keeps local work', async () => {
    const api = fakeApi({
      appendSnapshot: vi.fn(async () => {
        throw conflict();
      }),
    });
    const { queue } = await attached({ api });

    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state.status).toBe('conflict');
    expect(queue.record.queue).toHaveLength(1);
    expect(queue.record.entries).toHaveLength(1);

    // A blocked queue must not keep hammering the server.
    await queue.commit({ id: 'c2', label: 'two', snapshot: doc });

    expect(api.appendSnapshot).toHaveBeenCalledTimes(1);
  });

  test('a conflict can be resolved by forking local history into a new draft', async () => {
    const api = fakeApi({
      appendSnapshot: vi
        .fn()
        .mockRejectedValueOnce(conflict())
        .mockResolvedValue({ draft: { id: 'd2' }, etag: '"3"' }),
    });
    const { queue } = await attached({ api });

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    await queue.commit({ id: 'c2', label: 'two', snapshot: doc });

    const created = await queue.forkLocalHistory({ title: 'Recovered' });

    // The new draft forks the conflicting one, so the server gives it that
    // draft's source, and it may update what that draft published.
    expect(api.createDraft).toHaveBeenCalledWith(
      expect.objectContaining({
        title: 'Recovered',
        document: doc,
        forkOf: 'd1',
      }),
    );
    expect(created.draft.id).toBe('d2');
    expect(queue.record.draftId).toBe('d2');
    expect(queue.record.queue).toHaveLength(0);
    expect(queue.record.entries).toHaveLength(2);
  });

  // Without a title, the new draft takes the first document's name, else
  // it is a recovered diagram.
  test('a fork without a title takes the name of the first document', async () => {
    const forkTitle = async (first) => {
      const api = fakeApi({
        appendSnapshot: vi.fn(async () => {
          throw conflict();
        }),
      });
      const { queue } = await attached({ api });

      await queue.commit({ id: 'c1', label: 'one', snapshot: first });
      await queue.forkLocalHistory();

      return api.createDraft.mock.calls[0][0].title;
    };
    const { name, ...unnamed } = doc.metadata;

    expect(name).toBeTruthy();
    expect(await forkTitle(named(doc, 'Pump station'))).toBe('Pump station');
    expect(await forkTitle({ ...doc, metadata: unnamed })).toBe(
      'Recovered diagram',
    );
  });

  // Every entry learns its snapshot in the new draft, so undo there never
  // names the old draft's snapshots.
  test('a fork saves the history on screen, with its cursor on the entry shown', async () => {
    const store = memoryStore();
    let revision = 0;
    const api = fakeApi({
      createDraft: vi.fn(async () => ({
        draft: { id: 'd2', createdBy: 'alice', snapshotId: 'f0' },
        etag: '"f0"',
      })),
      appendSnapshot: vi.fn(async (id) => {
        if (id === 'd1') {
          throw conflict();
        }

        revision += 1;

        return {
          draft: { id, createdBy: 'alice', snapshotId: `f${revision}` },
          etag: `"f${revision}"`,
        };
      }),
      moveCursor: vi.fn(async (id, target) => ({
        draft: { id, snapshotId: target.snapshotId, digest: 'sha' },
        etag: '"moved"',
      })),
    });
    const queue = createAutosave({ api, store, actor: 'alice' });

    await queue.attach({ draftId: 'd1', etag: '"1"' });
    await queue.commit({ id: 'undone', label: 'undone', snapshot: doc });

    const history = [
      { id: 'base', label: 'initial', snapshot: doc, serverSnapshotId: 'b0' },
      { id: 'kept', label: 'Added device', snapshot: doc },
      { id: 'redo', label: 'Added switch', snapshot: doc },
    ];
    const created = await queue.forkLocalHistory({
      title: 'Copy',
      entries: history,
      index: 1,
    });

    expect(api.createDraft.mock.calls[0][0].forkOf).toBe('d1');
    expect(api.createDraft.mock.calls[0][0].summary).toBeUndefined();
    expect(
      api.appendSnapshot.mock.calls
        .filter((call) => call[0] === 'd2')
        .map((call) => [call[1].summary, call[2]]),
    ).toEqual([
      ['Added device', '"f0"'],
      ['Added switch', '"f1"'],
    ]);
    expect(api.moveCursor).toHaveBeenCalledWith(
      'd2',
      { snapshotId: 'f1' },
      '"f2"',
    );
    expect(created).toMatchObject({
      etag: '"moved"',
      draft: { id: 'd2', createdBy: 'alice', digest: 'sha' },
    });
    expect([...created.snapshotIds]).toEqual([
      ['base', 'f0'],
      ['kept', 'f1'],
      ['redo', 'f2'],
    ]);
    expect(queue.record).toMatchObject({ draftId: 'd2', cursor: 1 });
    // The conflicting draft's queue lives on in the fork only.
    expect(await store.all()).toEqual([]);
  });

  // A draft the server no longer has, or no longer lets this user read,
  // has no source to give: the history is saved as a draft of its own.
  test('a fork of a draft that is gone still saves the history', async () => {
    const missing = Object.assign(new Error('not found'), {
      response: { status: 404, data: {} },
    });
    const api = fakeApi({
      createDraft: vi
        .fn()
        .mockRejectedValueOnce(missing)
        .mockResolvedValue({
          draft: { id: 'd2' },
          etag: '"1"',
        }),
    });
    const { queue } = await attached({ api });

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    const created = await queue.forkLocalHistory({ title: 'Recovered' });

    expect(api.createDraft).toHaveBeenCalledTimes(2);
    expect(api.createDraft.mock.calls[0][0].forkOf).toBe('d1');
    expect(api.createDraft.mock.calls[1][0]).not.toHaveProperty('forkOf');
    expect(api.createDraft.mock.calls[1][0].title).toBe('Recovered');
    expect(created.draft.id).toBe('d2');

    // Any other refusal is the answer.
    api.createDraft.mockRejectedValueOnce(conflict());
    await expect(queue.forkLocalHistory({ title: 'Again' })).rejects.toThrow(
      'conflict',
    );
    expect(api.createDraft).toHaveBeenCalledTimes(3);
  });

  test('a fork the server answers without tags or an id keeps what it knows', async () => {
    const history = ['base', 'kept', 'redo'].map((id) => ({
      id,
      label: id,
      snapshot: doc,
    }));
    const api = fakeApi({
      appendSnapshot: vi.fn(async (id, payload) => ({
        draft: { id, snapshotId: `f-${payload.summary}` },
      })),
      moveCursor: vi.fn(async () => ({ draft: { id: 'd2' } })),
      deleteDraft: vi.fn(async () => true),
    });
    const { queue } = await attached({ api });
    const forked = await queue.forkLocalHistory({
      title: 'Copy',
      entries: history,
      index: 1,
    });

    // The tag of the create goes on.
    expect(forked.etag).toBe('"1"');
    expect(api.moveCursor).toHaveBeenCalledWith(
      'd2',
      { snapshotId: 'f-kept' },
      '"1"',
    );
    expect(queue.record).toMatchObject({ draftId: 'd2', etag: '"1"' });

    // A create that names no draft leaves none to delete.
    const refused = new Error('network');

    api.createDraft.mockResolvedValueOnce({ draft: {}, etag: '"1"' });
    api.appendSnapshot.mockRejectedValueOnce(refused);
    await expect(
      queue.forkLocalHistory({ title: 'Copy', entries: history }),
    ).rejects.toBe(refused);
    expect(api.deleteDraft).not.toHaveBeenCalled();
    expect(queue.record.draftId).toBe('d2');
  });

  // A part of the history would be a new draft that no one asked for.
  test('a fork that fails after the draft is made deletes that draft', async () => {
    const history = [
      { id: 'base', label: 'initial', snapshot: doc },
      { id: 'kept', label: 'Added device', snapshot: doc },
      { id: 'redo', label: 'Added switch', snapshot: doc },
    ];

    for (const fails of ['append', 'cursor']) {
      const refused = Object.assign(new Error('server error'), {
        response: { status: 500, data: {} },
      });
      const api = fakeApi({
        createDraft: vi.fn(async () => ({
          draft: { id: 'd2', snapshotId: 'f0' },
          etag: '"f0"',
        })),
        appendSnapshot: vi.fn(async (id, payload) => {
          if (fails === 'append' && payload.summary === 'Added switch') {
            throw refused;
          }

          return {
            draft: { id, snapshotId: `f-${payload.summary}` },
            etag: `"${payload.summary}"`,
          };
        }),
        moveCursor: vi.fn(async () => {
          throw refused;
        }),
        deleteDraft: vi.fn(async () => true),
      });
      const { queue } = await attached({ api });

      await expect(
        queue.forkLocalHistory({ title: 'Copy', entries: history, index: 1 }),
        fails,
      ).rejects.toBe(refused);
      expect(api.deleteDraft, fails).toHaveBeenCalledWith(
        'd2',
        fails === 'append' ? '"Added device"' : '"Added switch"',
      );
      // The queue stays on the conflicting draft.
      expect(queue.record.draftId, fails).toBe('d1');
    }

    // A failed delete does not hide why the fork failed.
    const refused = new Error('network');
    const api = fakeApi({
      appendSnapshot: vi.fn(async () => {
        throw refused;
      }),
      deleteDraft: vi.fn(async () => {
        throw new Error('delete failed');
      }),
    });
    const { queue } = await attached({ api });

    await expect(
      queue.forkLocalHistory({ title: 'Copy', entries: history }),
    ).rejects.toBe(refused);
    expect(api.deleteDraft).toHaveBeenCalledWith('d2', '"1"');
  });

  test('discarding local work is an explicit choice', async () => {
    const api = fakeApi({
      appendSnapshot: vi.fn(async () => {
        throw conflict();
      }),
    });
    const store = memoryStore();
    const { queue } = await attached({ api, store });

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    expect(await store.all()).toHaveLength(1);
    await queue.discardLocal();

    expect(queue.record.entries).toHaveLength(0);
    expect(queue.record.queue).toHaveLength(0);
    expect(await store.all()).toEqual([]);
    expect(store.snapshots.size).toBe(0);
  });

  // A publish holds the queue, so no save lands between it and the ETag it
  // answers with.
  test('a held queue keeps edits and sends them once released', async () => {
    const api = fakeApi();
    const { queue } = await attached({ api });
    const release = queue.hold();

    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state).toMatchObject({ status: 'idle', pending: 1 });
    expect(api.appendSnapshot).not.toHaveBeenCalled();
    expect(queue.sent).toBe(0);

    await queue.setETag('"published"');
    expect(await release()).toMatchObject({ status: 'saved', pending: 0 });
    expect(api.appendSnapshot.mock.calls[0][2]).toBe('"published"');
    expect(queue.sent).toBe(1);
    // Releasing twice does nothing more.
    release();
    expect(api.appendSnapshot).toHaveBeenCalledOnce();

    // Two requests can hold it at once: the last to end sends.
    const holds = [queue.hold(), queue.hold()];

    expect(await queue.flush()).toMatchObject({ status: 'saved', pending: 0 });
    await queue.commit({ id: 'c2', label: 'two', snapshot: doc });
    expect(await holds[0]()).toMatchObject({ status: 'idle', pending: 1 });
    expect(await holds[1]()).toMatchObject({ status: 'saved', pending: 0 });
  });

  test('a save answered without a tag keeps the tag it was sent with', async () => {
    const api = fakeApi({
      appendSnapshot: vi.fn(async () => ({
        draft: { id: 'd1', snapshotId: 's2' },
      })),
    });
    const { queue } = await attached({ api });

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    await queue.commit({ id: 'c2', label: 'two', snapshot: doc });

    expect(api.appendSnapshot.mock.calls.map((call) => call[2])).toEqual([
      '"1"',
      '"1"',
    ]);
  });

  // The Builder logs out after a 401 (see watchSession in api.js). The queue
  // keeps the change and schedules no retry.
  test('an ended session keeps the queue and stops sending', async () => {
    const timers = [];
    const api = fakeApi();
    api.appendSnapshot = vi.fn(api.appendSnapshot).mockRejectedValueOnce(
      Object.assign(new Error('unauthorized'), {
        response: { status: 401, data: 'invalid token' },
      }),
    );
    const { queue, store } = await attached({
      api,
      setTimeout: (fn) => timers.push(fn),
    });

    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state).toMatchObject({
      status: 'error',
      retryable: false,
      pending: 1,
    });
    expect(describeState(state)).toBe('Your session has ended. Log in again.');
    // The same credentials are refused every time: no timer retry.
    expect(timers).toHaveLength(0);
    expect((await store.all())[0].queue).toHaveLength(1);
  });

  test('offline work is retried and never lost', async () => {
    let online = false;
    const api = fakeApi();
    const timers = [];
    const { queue } = await attached({
      api,
      isOnline: () => online,
      setTimeout: (fn) => {
        timers.push(fn);

        return timers.length;
      },
    });

    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state.status).toBe('offline');
    expect(api.appendSnapshot).not.toHaveBeenCalled();
    expect(queue.record.queue).toHaveLength(1);

    online = true;
    await queue.flush();

    expect(api.appendSnapshot).toHaveBeenCalledTimes(1);
  });

  test('a server error schedules a retry with a backoff', async () => {
    const delays = [];
    const api = fakeApi({
      appendSnapshot: vi.fn(async () => {
        throw Object.assign(new Error('boom'), {
          response: { status: 500, data: {} },
        });
      }),
    });
    const { queue } = await attached({
      api,
      setTimeout: (_, ms) => {
        delays.push(ms);

        return delays.length;
      },
    });

    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state.status).toBe('error');
    expect(state.retryable).toBe(true);
    expect(delays[0]).toBe(RETRY_DELAYS[0]);
  });

  test('an explicit retry waits for the send already under way', async () => {
    let fail;
    const api = fakeApi();
    api.appendSnapshot = vi
      .fn(api.appendSnapshot)
      .mockImplementationOnce(async () => {
        throw Object.assign(new Error('boom'), {
          response: { status: 500, data: {} },
        });
      })
      .mockImplementationOnce(
        () =>
          new Promise((_, reject) => {
            fail = () =>
              reject(
                Object.assign(new Error('boom'), {
                  response: { status: 500, data: {} },
                }),
              );
          }),
      );
    const timers = [];
    const { queue } = await attached({
      api,
      setTimeout: (fn) => timers.push(fn),
    });
    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    // The automatic retry is sending when the user presses Retry saving.
    timers.shift()();
    await vi.waitFor(() => expect(fail).toBeTypeOf('function'));
    const retried = queue.retry();
    fail();

    const state = await retried;
    expect(api.appendSnapshot).toHaveBeenCalledTimes(3);
    expect(state.status).toBe('saved');
  });

  // Save now (and publish) flush while an edit is being sent: the state
  // they get is how saving ended, not "Saving 3 changes".
  test('a flush during a send waits for it, then sends what is left', async () => {
    const failing = () =>
      Object.assign(new Error('boom'), {
        response: { status: 500, data: {} },
      });
    let fail;
    const api = fakeApi();
    api.appendSnapshot = vi.fn(api.appendSnapshot).mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          fail = () => reject(failing());
        }),
    );
    const { queue } = await attached({ api });

    const edits = [queue.commit({ id: 'c1', label: 'one', snapshot: doc })];
    await vi.waitFor(() => expect(fail).toBeTypeOf('function'));
    edits.push(
      queue.commit({ id: 'c2', label: 'two', snapshot: doc }),
      queue.commit({ id: 'c3', label: 'three', snapshot: doc }),
    );
    let ended = false;
    const saved = queue.flush().then((state) => {
      ended = true;

      return state;
    });
    await new Promise((resolve) => setTimeout(resolve, 0));

    expect(ended).toBe(false);
    // A retry the timer starts leaves the send under way alone.
    expect((await queue.flush({ background: true })).status).toBe('saving');

    // The send fails. The flushes waiting for it try once more, together.
    fail();

    expect(await saved).toMatchObject({ status: 'saved', pending: 0 });
    await Promise.all(edits);
    expect(
      api.appendSnapshot.mock.calls.map((call) => call[1].summary),
    ).toEqual(['one', 'one', 'two', 'three']);

    // When that attempt fails too, every flush waiting says so, after one
    // request rather than one each.
    api.appendSnapshot.mockClear();
    api.appendSnapshot.mockImplementation(async () => {
      throw failing();
    });
    const again = [
      queue.commit({ id: 'c4', label: 'four', snapshot: doc }),
      queue.commit({ id: 'c5', label: 'five', snapshot: doc }),
      queue.flush(),
    ];

    for (const state of await Promise.all(again)) {
      expect(state.status).toBe('error');
    }
    expect(api.appendSnapshot).toHaveBeenCalledTimes(2);
  });

  test('a forbidden draft reports a visible state', async () => {
    const api = fakeApi({
      appendSnapshot: vi.fn(async () => {
        throw Object.assign(new Error('nope'), {
          response: { status: 403, data: {} },
        });
      }),
    });
    const { queue } = await attached({ api });
    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state.status).toBe('forbidden');
    expect(describeState(state)).toMatch(/cannot save|not allowed/i);
  });

  test('the offline and online events drive the queue until it is detached or disposed', async () => {
    const target = new EventTarget();
    const added = vi.spyOn(target, 'addEventListener');
    const handler = (name) =>
      added.mock.calls.findLast(([event]) => event === name)[1];
    let online = false;
    const api = fakeApi();
    const { queue } = await attached({ api, isOnline: () => online });
    const detach = queue.listen(target);

    // Listening again adds no listeners, and its detach does nothing.
    queue.listen(target)();
    expect(added).toHaveBeenCalledTimes(3);

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    expect(queue.state).toMatchObject({ status: 'offline', pending: 1 });

    online = true;
    target.dispatchEvent(new Event('online'));
    // The event starts a flush. The next flush waits for it.
    await queue.flush();

    expect(api.appendSnapshot).toHaveBeenCalledTimes(1);
    expect(queue.state).toMatchObject({ status: 'saved', pending: 0 });

    target.dispatchEvent(new Event('offline'));
    expect(queue.state).toMatchObject({ status: 'offline', online: false });

    // Detached, the events change nothing.
    detach();
    target.dispatchEvent(new Event('online'));
    expect(queue.state.status).toBe('offline');

    // Disposed, the queue stops listening, and a handler called late does
    // nothing.
    queue.listen(target);
    await queue.commit({ id: 'c2', label: 'two', snapshot: doc });
    queue.dispose();
    target.dispatchEvent(new Event('online'));
    handler('online')();
    handler('offline')();
    expect(queue.state).toMatchObject({ status: 'saved', online: true });
    expect(api.appendSnapshot).toHaveBeenCalledTimes(2);
  });
});

describe('withdrawing a queued cursor move', () => {
  test('withdraws nothing without a draft, a matching move, or while a send is under way', async () => {
    const idle = createAutosave({
      api: fakeApi(),
      store: memoryStore(),
      actor: 'alice',
    });
    expect(await idle.withdrawCursor('s1')).toBe(false);

    let release;
    const api = fakeApi();
    const send = api.appendSnapshot;
    api.appendSnapshot = vi.fn(send).mockImplementationOnce(
      (...args) =>
        new Promise((resolve) => {
          release = () => resolve(send(...args));
        }),
    );
    const { queue } = await attached({ api });
    expect(await queue.withdrawCursor('s1')).toBe(false);

    const sent = queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    await vi.waitFor(() => expect(release).toBeTypeOf('function'));
    const moved = queue.moveCursor({ snapshotId: 's1' });
    await new Promise((resolve) => setTimeout(resolve, 0));

    expect(await queue.withdrawCursor('s1')).toBe(false);

    release();
    await Promise.all([sent, moved]);
    expect(api.moveCursor).toHaveBeenCalledTimes(1);
  });

  test('an emptied queue is saved, and a conflict stays a conflict', async () => {
    const { queue, api } = await attached({ isOnline: () => false });

    await queue.moveCursor({ snapshotId: 's1' });
    expect(queue.state).toMatchObject({ status: 'offline', pending: 1 });
    expect(await queue.withdrawCursor('s1')).toBe(true);
    expect(queue.state).toMatchObject({ status: 'saved', pending: 0 });

    await queue.moveCursor({ snapshotId: 's2' });
    queue.conflict();
    expect(await queue.withdrawCursor('s2')).toBe(true);
    expect(queue.state).toMatchObject({ status: 'conflict', pending: 0 });
    expect(api.moveCursor).not.toHaveBeenCalled();
  });
});

// A server draft that checks If-Match: a publish bumps its revision only,
// an edit moves its head too.
function serverDraft() {
  const server = {
    revision: 1,
    snapshots: 1,
    lastModifiedBy: 'alice',
    gone: false,
  };
  const draft = () => ({
    id: 'd1',
    createdBy: 'alice',
    snapshotId: `s${server.snapshots}`,
    cursor: server.snapshots - 1,
    snapshots: server.snapshots,
    lastModifiedBy: server.lastModifiedBy,
  });
  const envelope = () => ({
    draft: draft(),
    history: null,
    cursor: server.snapshots - 1,
    etag: `"${server.revision}"`,
  });
  const refused = (status) =>
    Object.assign(new Error(`status ${status}`), {
      response: { status, data: {} },
    });
  const api = fakeApi({
    // The ETag is the third argument, after the id and the payload.
    appendSnapshot: vi.fn(async (...args) => {
      const etag = args[2];
      if (server.gone) {
        throw refused(404);
      }

      if (etag !== `"${server.revision}"`) {
        throw conflict();
      }

      server.revision += 1;
      server.snapshots += 1;

      return envelope();
    }),
    getDraft: vi.fn(async () => {
      if (server.gone) {
        throw refused(404);
      }

      return envelope();
    }),
  });

  return {
    server,
    api,
    head: () => ({
      snapshotId: `s${server.snapshots}`,
      cursor: server.snapshots - 1,
      snapshots: server.snapshots,
    }),
    // Bumps the revision alone, as a publish does.
    touch() {
      server.revision += 1;
    },
    edit(by) {
      server.revision += 1;
      server.snapshots += 1;
      server.lastModifiedBy = by;
    },
  };
}

async function attachedTo(remote, { store } = {}) {
  const onDraft = vi.fn();
  const queue = createAutosave({
    api: remote.api,
    store: store || memoryStore(),
    actor: 'alice',
    onDraft,
    setTimeout: () => 0,
    clearTimeout: () => {},
    isOnline: () => true,
  });

  await queue.attach({
    draftId: 'd1',
    etag: '"1"',
    serverHead: remote.head(),
  });

  return { queue, onDraft };
}

describe('a conflict with another save', () => {
  const base = sampleDocument().doc;
  const theirs = named(base, 'Theirs');
  const merged = named(base, 'Merged');
  const read = {
    draft: {
      id: 'd1',
      snapshotId: 's2',
      cursor: 1,
      snapshots: 2,
      lastModifiedBy: 'bob',
    },
    document: theirs,
    history: [{ id: 's1' }, { id: 's2' }],
    cursor: 1,
    etag: '"2"',
  };

  async function conflicted() {
    const api = fakeApi({
      appendSnapshot: vi
        .fn()
        .mockRejectedValueOnce(conflict())
        .mockResolvedValueOnce({
          draft: {
            id: 'd1',
            snapshotId: 's3',
            cursor: 2,
            snapshots: 3,
          },
          history: null,
          etag: '"3"',
        }),
      getDraft: vi.fn(async () => read),
    });
    const onConflict = vi.fn();
    const queue = createAutosave({
      api,
      store: memoryStore(),
      actor: 'alice',
      onConflict,
      setTimeout: () => 0,
      clearTimeout: () => {},
      isOnline: () => true,
    });

    await queue.attach({
      draftId: 'd1',
      etag: '"1"',
      serverHead: { snapshotId: 's1', cursor: 0, snapshots: 1 },
    });

    const state = await queue.commit({
      id: 'c1',
      label: 'one',
      snapshot: named(base, 'Mine'),
    });

    return { api, onConflict, queue, state };
  }

  test('hands the store the draft as read, which a merge goes on from', async () => {
    const { api, onConflict, queue, state } = await conflicted();
    const copy = {
      document: theirs,
      etag: '"2"',
      head: { snapshotId: 's2', cursor: 1, snapshots: 2 },
      lastModifiedBy: 'bob',
      draft: read.draft,
      history: read.history,
    };

    expect(state).toMatchObject({ status: 'conflict', lastModifiedBy: 'bob' });
    expect(onConflict).toHaveBeenCalledTimes(1);
    expect(onConflict).toHaveBeenCalledWith(copy);

    // The merge takes the queue's place, on top of the draft as read.
    expect(
      await queue.rebase({
        etag: copy.etag,
        head: copy.head,
        entries: [
          {
            id: 't',
            label: 'initial',
            snapshot: theirs,
            serverSnapshotId: 's2',
          },
          { id: 'm', label: 'Merged changes from bob', snapshot: merged },
        ],
      }),
    ).toMatchObject({ status: 'idle', pending: 1, lastModifiedBy: '' });
    expect(queue.record.queue).toEqual([
      {
        opId: 'm',
        kind: 'snapshot',
        commitId: 'm',
        label: 'Merged changes from bob',
      },
    ]);

    expect((await queue.flush()).status).toBe('saved');
    expect(api.appendSnapshot).toHaveBeenLastCalledWith(
      'd1',
      { document: merged, summary: 'Merged changes from bob', opId: 'm' },
      '"2"',
    );
    expect(queue.record.serverHead).toEqual({
      snapshotId: 's3',
      cursor: 2,
      snapshots: 3,
    });
  });

  test('ends with a discard, and hands nothing over without a server copy', async () => {
    const { queue } = await conflicted();

    expect(await queue.discardLocal()).toMatchObject({
      status: 'saved',
      pending: 0,
    });

    const onConflict = vi.fn();
    const plain = createAutosave({
      api: fakeApi(),
      store: memoryStore(),
      actor: 'alice',
      onConflict,
      isOnline: () => true,
    });

    await plain.attach({ draftId: 'd1', etag: '"1"' });
    expect(plain.conflict().status).toBe('conflict');
    expect(onConflict).not.toHaveBeenCalled();
  });
});

test('the server copy of a bare read has its document and tag alone', () => {
  const document = { metadata: { name: 'Lab' } };

  expect(serverCopyOf({ document, etag: '"2"' })).toEqual({
    document,
    etag: '"2"',
    head: null,
    lastModifiedBy: '',
    draft: null,
    history: null,
  });
  expect(serverCopyOf({ document })).toBeNull();
  expect(serverCopyOf({ etag: '"2"' })).toBeNull();
});

describe('a save the server stored, whose answer never came', () => {
  const stamp = {
    createdBy: 'alice',
    createdAt: '2026-10-10T12:20:57Z',
    updatedBy: 'alice',
    updatedAt: '2026-10-10T12:21:01Z',
  };

  // The draft as read after the refusal: the save of `opId` stored s2,
  // which is still its newest and current snapshot.
  function readAfter(opId, document) {
    return {
      draft: {
        id: 'd1',
        snapshotId: 's2',
        cursor: 1,
        snapshots: 2,
        lastModifiedBy: 'alice',
      },
      document,
      history: [
        { id: 's1', current: false },
        { id: 's2', opId, current: true },
      ],
      cursor: 1,
      etag: '"3"',
    };
  }

  // A queue at s1 whose next save is refused as already delivered. The read
  // after finds `read`, and the next save is s3.
  async function deliveredTwice(read, extra = {}) {
    const api = fakeApi({
      appendSnapshot: vi
        .fn(async () => ({
          draft: {
            id: 'd1',
            snapshotId: 's3',
            cursor: 2,
            snapshots: 3,
          },
          history: null,
          etag: '"5"',
        }))
        .mockRejectedValueOnce(conflict()),
      getDraft: vi.fn(async () => read),
      ...extra,
    });
    const onConflict = vi.fn();
    const onDraft = vi.fn();
    const queue = createAutosave({
      api,
      store: memoryStore(),
      actor: 'alice',
      onConflict,
      onDraft,
      setTimeout: () => 0,
      clearTimeout: () => {},
      isOnline: () => true,
    });

    await queue.attach({
      draftId: 'd1',
      etag: '"1"',
      serverHead: { snapshotId: 's1', cursor: 0, snapshots: 1 },
    });

    return { api, onConflict, onDraft, queue };
  }

  test('is saved: no conflict, no merge, and nothing sent again', async () => {
    const own = named(doc, 'Mine');
    const { api, onConflict, onDraft, queue } = await deliveredTwice(
      readAfter('c1', withStamp(own, stamp)),
    );

    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: own });

    expect(state).toMatchObject({ status: 'saved', pending: 0, etag: '"3"' });
    expect(onConflict).not.toHaveBeenCalled();
    expect(api.appendSnapshot).toHaveBeenCalledTimes(1);
    expect(api.getDraft).toHaveBeenCalledTimes(1);
    // The queue goes on from the draft as read, and its entry is the
    // snapshot the server stored, with the stamp it stored it with.
    expect(queue.record.etag).toBe('"3"');
    expect(queue.record.serverHead).toEqual({
      snapshotId: 's2',
      cursor: 1,
      snapshots: 2,
    });
    expect(queue.record.entries).toEqual([
      expect.objectContaining({
        id: 'c1',
        serverSnapshotId: 's2',
        snapshot: withStamp(own, stamp),
      }),
    ]);
    expect(onDraft).toHaveBeenCalledWith(
      expect.objectContaining({
        etag: '"3"',
        draft: expect.objectContaining({ stamp }),
      }),
      expect.objectContaining({ opId: 'c1', kind: 'snapshot' }),
    );

    // The next edit goes on from it.
    expect(
      (await queue.commit({ id: 'c2', label: 'two', snapshot: doc })).status,
    ).toBe('saved');
    expect(api.appendSnapshot).toHaveBeenLastCalledWith(
      'd1',
      expect.objectContaining({ opId: 'c2' }),
      '"3"',
    );
  });

  test('stands as a conflict once someone else saved after it', async () => {
    const read = readAfter('c1', doc);
    const { onConflict, queue } = await deliveredTwice({
      ...read,
      draft: {
        ...read.draft,
        snapshotId: 's3',
        cursor: 2,
        snapshots: 3,
        lastModifiedBy: 'bob',
      },
      history: [
        { id: 's1', current: false },
        { id: 's2', opId: 'c1', current: false },
        { id: 's3', opId: 'bob-1', current: true },
      ],
      cursor: 2,
    });

    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state).toMatchObject({ status: 'conflict', lastModifiedBy: 'bob' });
    expect(onConflict).toHaveBeenCalledTimes(1);
    expect(queue.record.queue).toHaveLength(1);
  });

  test('stands as a conflict when the newest snapshot is another save', async () => {
    const { onConflict, queue } = await deliveredTwice(readAfter('bob-1', doc));

    expect(
      (await queue.commit({ id: 'c1', label: 'one', snapshot: doc })).status,
    ).toBe('conflict');
    expect(onConflict).toHaveBeenCalledTimes(1);
  });

  test('an undo whose answer never came is saved too, unless the draft keeps other snapshots now', async () => {
    // The draft is at s2, and the undo goes back to s1.
    const undone = {
      draft: { id: 'd1', snapshotId: 's1', cursor: 0 },
      document: doc,
      history: [
        { id: 's1', current: true },
        { id: 's2', current: false },
      ],
      cursor: 0,
      etag: '"4"',
    };
    const undo = async (snapshots) => {
      const moveCursor = vi.fn().mockRejectedValueOnce(conflict());
      const { api, onConflict, queue } = await deliveredTwice(
        { ...undone, draft: { ...undone.draft, snapshots } },
        { moveCursor },
      );

      await queue.attach({
        draftId: 'd1',
        etag: '"3"',
        serverHead: { snapshotId: 's2', cursor: 1, snapshots: 2 },
      });

      const state = await queue.moveCursor({ snapshotId: 's1' });

      return { api, onConflict, queue, state };
    };

    const saved = await undo(2);

    expect(saved.state.status).toBe('saved');
    expect(saved.onConflict).not.toHaveBeenCalled();
    expect(saved.api.moveCursor).toHaveBeenCalledTimes(1);
    expect(saved.queue.record.etag).toBe('"4"');
    expect(saved.queue.record.serverHead).toEqual({
      snapshotId: 's1',
      cursor: 0,
      snapshots: 2,
    });

    // Someone saved a snapshot since: the draft is not what the undo left.
    const other = await undo(3);

    expect(other.state.status).toBe('conflict');
    expect(other.onConflict).toHaveBeenCalledTimes(1);
  });
});

describe('changes that leave the content as it was', () => {
  test('a conflict over the same content takes the new ETag and sends again', async () => {
    const remote = serverDraft();
    const { queue, onDraft } = await attachedTo(remote);

    remote.touch();
    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state.status).toBe('saved');
    expect(remote.api.appendSnapshot).toHaveBeenCalledTimes(2);
    expect(remote.api.appendSnapshot.mock.calls[1][2]).toBe('"2"');
    expect(queue.record.etag).toBe('"3"');
    // The head moves with every save the server confirms.
    expect(queue.record.serverHead).toEqual(remote.head());
    // The draft read again reaches the store, which keeps what it says.
    expect(onDraft).toHaveBeenCalledWith(
      expect.objectContaining({ etag: '"2"' }),
      null,
    );

    // Another change that leaves the content: sent again once more.
    remote.touch();
    await queue.commit({ id: 'c2', label: 'two', snapshot: doc });
    expect(queue.state.status).toBe('saved');
  });

  test('a conflict over another save stands, and names who saved', async () => {
    const remote = serverDraft();
    const { queue } = await attachedTo(remote);

    remote.edit('carol');
    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state).toMatchObject({
      status: 'conflict',
      lastModifiedBy: 'carol',
    });
    expect(remote.api.appendSnapshot).toHaveBeenCalledTimes(1);
    expect(queue.record.queue).toHaveLength(1);
    // Nothing else is sent until the user chooses.
    await queue.commit({ id: 'c2', label: 'two', snapshot: doc });
    expect(remote.api.appendSnapshot).toHaveBeenCalledTimes(1);
  });

  test('sending again stops after two tries in a row', async () => {
    const remote = serverDraft();
    const { queue } = await attachedTo(remote);

    remote.api.appendSnapshot.mockImplementation(async () => {
      throw conflict();
    });
    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state.status).toBe('conflict');
    expect(remote.api.appendSnapshot).toHaveBeenCalledTimes(3);
    expect(remote.api.getDraft).toHaveBeenCalledTimes(2);
  });

  test('a queue with no confirmed head never sends again', async () => {
    const remote = serverDraft();
    const queue = createAutosave({
      api: remote.api,
      store: memoryStore(),
      actor: 'alice',
      isOnline: () => true,
    });

    await queue.attach({ draftId: 'd1', etag: '"1"' });
    remote.touch();

    expect(
      (await queue.commit({ id: 'c1', label: 'one', snapshot: doc })).status,
    ).toBe('conflict');
    expect(remote.api.appendSnapshot).toHaveBeenCalledTimes(1);
  });

  test('the head a pending queue was based on is stored with it', async () => {
    const remote = serverDraft();
    const store = memoryStore();
    const { queue } = await attachedTo(remote, { store });
    const first = remote.head();
    const release = queue.hold();

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    const stored = await store.get(draftKey('alice', 'd1'));
    expect(stored.serverHead).toEqual(first);

    // Reopened on this device, the pending queue keeps the head it was
    // based on, not the one the draft opened with.
    const reopened = createAutosave({ api: remote.api, store, actor: 'alice' });
    await reopened.attach({
      draftId: 'd1',
      etag: '"9"',
      serverHead: { snapshotId: 's9', cursor: 8, snapshots: 9 },
    });
    expect(reopened.record.serverHead).toEqual(first);

    await release();
    expect(queue.record.serverHead).toEqual(remote.head());
    expect(queue.record.serverHead).not.toEqual(first);
  });

  test('a change of the same content, such as a publish, is adopted only over that content', async () => {
    const remote = serverDraft();
    const { queue } = await attachedTo(remote);

    remote.touch();
    expect(
      await queue.adoptIfSameHead({ ...remote.head(), id: 'd1' }, '"2"'),
    ).toBe(true);
    expect(queue.record.etag).toBe('"2"');
    expect(queue.state.etag).toBe('"2"');

    // Someone else saved meanwhile: their ETag is not taken, so the next
    // save meets the conflict rather than writing over them.
    remote.edit('carol');
    const { snapshotId, cursor, snapshots } = remote.head();
    expect(
      await queue.adoptIfSameHead({ snapshotId, cursor, snapshots }, '"3"'),
    ).toBe(false);
    expect(queue.record.etag).toBe('"2"');

    // Nor while the queue is blocked.
    queue.conflict();
    expect(
      await queue.adoptIfSameHead(
        { snapshotId: 's1', cursor: 0, snapshots: 1 },
        '"4"',
      ),
    ).toBe(false);
  });
});

describe('a draft someone deleted', () => {
  test('a save to it stops, says so, and is not retried on a timer', async () => {
    const remote = serverDraft();
    const { queue } = await attachedTo(remote);

    remote.server.gone = true;
    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state).toMatchObject({ status: 'error', retryable: false });
    expect(state.message).toMatch(/deleted this draft from the server/);
    expect(queue.record.queue).toHaveLength(1);
    expect(remote.api.getDraft).not.toHaveBeenCalled();
  });

  test('a conflict that finds it deleted says so too', async () => {
    const remote = serverDraft();
    const { queue } = await attachedTo(remote);

    remote.touch();
    remote.api.getDraft.mockRejectedValueOnce(
      Object.assign(new Error('gone'), { response: { status: 404 } }),
    );
    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state).toMatchObject({ status: 'error', retryable: false });
    expect(describeState(state)).toMatch(/deleted this draft from the server/);
  });
});

describe('refused snapshots', () => {
  function refusing(isBad) {
    return fakeApi({
      appendSnapshot: vi.fn(async (...args) => {
        const body = args[1];
        if (isBad(body.document)) {
          throw Object.assign(new Error('refused'), {
            response: {
              status: 422,
              data: {
                message:
                  'unable to save Builder draft e11aa62f-3289-4051-a661-bc2fa63429ba',
                cause:
                  'builder: invalid request: document: nodes[1].device.hostname: duplicate hostname "node-2" (also nodes[0])',
              },
            },
          });
        }

        return {
          draft: { id: 'd1', snapshotId: 's9' },
          etag: '"9"',
        };
      }),
    });
  }

  test('a refused snapshot names the reason and is not retried on a timer', async () => {
    const timers = [];
    const api = refusing(() => true);
    const { queue } = await attached({
      api,
      setTimeout: (fn) => timers.push(fn),
    });

    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state.status).toBe('error');
    expect(describeState(state)).toBe(
      'Could not save your last change. Duplicate hostname "node-2". Saving resumes when you fix the diagram.',
    );
    expect(describeState(state)).not.toMatch(/e11aa62f/);
    // Sending it again cannot help, so Retry saving is not offered.
    expect(state.retryable).toBe(false);
    expect(timers).toHaveLength(0);

    // Nothing new to send: saving again does not ask the server again.
    await queue.flush();
    expect(api.appendSnapshot).toHaveBeenCalledTimes(1);
  });

  test('the next edit replaces a refused snapshot instead of queuing behind it', async () => {
    const bad = named(doc, 'bad');
    const api = refusing((document) => document.metadata.name === 'bad');
    const { queue } = await attached({ api });

    await queue.commit({ id: 'c1', label: 'bad', snapshot: bad });
    const state = await queue.commit({ id: 'c2', label: 'fix', snapshot: doc });

    expect(state.status).toBe('saved');
    expect(state.pending).toBe(0);
    expect(api.appendSnapshot).toHaveBeenCalledTimes(2);
    expect(api.appendSnapshot.mock.calls[1][1].summary).toBe('fix');
  });

  test('an oversized snapshot is not retried, and the next edit replaces it', async () => {
    const timers = [];
    const store = memoryStore();
    const big = named(doc, 'big');
    const api = fakeApi({
      appendSnapshot: vi.fn(async (...args) => {
        if (args[1].document.metadata.name === 'big') {
          throw Object.assign(new Error('too large'), {
            response: {
              status: 413,
              data: { message: 'This diagram is too large to save.' },
            },
          });
        }

        return {
          draft: { id: 'd1', snapshotId: 's9' },
          etag: '"9"',
        };
      }),
    });
    const { queue } = await attached({
      api,
      store,
      setTimeout: (fn) => timers.push(fn),
    });

    let state = await queue.commit({ id: 'c1', label: 'big', snapshot: big });

    expect(state.status).toBe('error');
    expect(state.retryable).toBe(false);
    expect(timers).toHaveLength(0);
    expect(describeState(state)).toMatch(/Delete part of the diagram/);

    // After a reload the queue still says why it is blocked, without asking
    // the server again.
    const reloaded = await attached({ api, store });
    state = await reloaded.queue.flush();

    expect(describeState(state)).toMatch(
      /too large.*Delete part of the diagram/,
    );
    expect(api.appendSnapshot).toHaveBeenCalledTimes(1);

    state = await queue.commit({ id: 'c2', label: 'smaller', snapshot: doc });

    expect(state.status).toBe('saved');
    expect(state.pending).toBe(0);
    expect(api.appendSnapshot).toHaveBeenCalledTimes(2);
    expect(api.appendSnapshot.mock.calls[1][1].summary).toBe('smaller');
  });

  test('Retry saving sends a refused snapshot again', async () => {
    let bad = true;
    const api = refusing(() => bad);
    const { queue } = await attached({ api });

    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    // The server accepts it now, such as after an update.
    bad = false;

    expect(await queue.retry()).toMatchObject({ status: 'saved', pending: 0 });
    expect(api.appendSnapshot).toHaveBeenCalledTimes(2);
  });

  test('the moves to a refused snapshot go with it, and the other moves are sent', async () => {
    const api = refusing((document) => document.metadata.name === 'bad');
    const { queue } = await attached({ api });
    const bad = { id: 'c1', label: 'bad', snapshot: named(doc, 'bad') };

    await queue.commit(bad);

    const release = queue.hold();

    await queue.moveCursor({ snapshotId: 's1', commitId: 'opened' });
    await queue.moveCursor({ commitId: 'c1', entry: bad });
    expect(await release()).toMatchObject({ status: 'saved', pending: 0 });
    expect(api.moveCursor).toHaveBeenCalledExactlyOnceWith(
      'd1',
      { snapshotId: 's1' },
      '"1"',
    );
  });

  // What an older version of the Builder, or a damaged database, left.
  test('a stored queue is read as far as it goes', async () => {
    const api = fakeApi();
    const store = memoryStore();
    const key = draftKey('alice', 'd1');
    const entry = { id: 'c1', label: 'Added device', snapshot: doc };
    const stored = async (op, entries) => {
      const record = { key, actor: 'alice', draftId: 'd1', etag: '"1"' };

      await store.put(
        { ...record, entries, queue: [{ kind: 'snapshot', ...op }] },
        { write: entries, drop: [] },
      );

      return attached({ api, store });
    };

    // A refusal for a reason that this version does not know.
    let { queue } = await stored(
      { opId: 'c1', commitId: 'c1', rejected: 'quota' },
      [entry],
    );
    expect(describeState(await queue.flush())).toBe(
      'Could not save your last change. The server refused it as invalid. Saving resumes when you fix the diagram.',
    );

    // A change whose diagram is gone is not sent, and stays in the queue.
    ({ queue } = await stored({ opId: 'c9', commitId: 'c9' }, []));
    expect(await queue.flush()).toMatchObject({ status: 'error', pending: 1 });
    expect(api.appendSnapshot).not.toHaveBeenCalled();

    // A change without a label takes the one of its entry.
    ({ queue } = await stored({ opId: 'c1', commitId: 'c1' }, [entry]));
    expect(await queue.flush()).toMatchObject({ status: 'saved' });
    expect(api.appendSnapshot.mock.calls[0][1].summary).toBe('Added device');

    // A record that names no tab, taken as another page's record.
    await store.put({ key, draftId: 'd1', entries: [], queue: [] }, {});
    expect(await queue.attach({ draftId: 'd1', key })).toMatchObject({
      status: 'saved',
      etag: null,
    });
    expect(queue.record.tab).toBe('');
  });

  // The server drops its oldest snapshots past its byte limit, so it may no
  // longer hold the one an undo goes back to.
  test('an undo to a snapshot the server no longer keeps does not block later edits', async () => {
    const api = fakeApi({
      moveCursor: vi.fn(async () => {
        throw Object.assign(new Error('not found'), {
          response: {
            status: 404,
            data: { message: 'builder: not found: snapshot s1' },
          },
        });
      }),
    });
    const { queue } = await attached({ api });

    let state = await queue.moveCursor({ snapshotId: 's1', commitId: 'c0' });

    expect(state.status).toBe('error');
    expect(state.retryable).toBe(false);
    expect(describeState(state)).toMatch(
      /the server no longer has that snapshot\. Your next change saves the diagram as shown\.$/,
    );

    state = await queue.commit({ id: 'c1', label: 'Added', snapshot: doc });

    expect(state.status).toBe('saved');
    expect(state.pending).toBe(0);
    expect(api.moveCursor).toHaveBeenCalledTimes(1);
    expect(api.appendSnapshot).toHaveBeenCalledTimes(1);
  });
});

describe('local storage', () => {
  test('a device that cannot store the queue never claims to keep it', async () => {
    const store = memoryStore();
    store.put = async () => {
      throw new Error('QuotaExceededError');
    };
    const { queue } = await attached({ store, isOnline: () => false });

    const state = await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(state.storageFailed).toBe(true);
    expect(describeState(state)).toMatch(/kept only in this tab/);
    expect(describeState(state)).not.toMatch(/kept in this browser/);
  });

  test('a device that can store again stores every queued edit, and says so', async () => {
    const store = memoryStore();
    const { put } = store;
    const { queue } = await attached({ store, isOnline: () => false });

    store.put = async () => {
      throw new Error('QuotaExceededError');
    };
    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    await queue.commit({ id: 'c2', label: 'two', snapshot: doc });
    expect(queue.state.storageFailed).toBe(true);
    expect(await store.all()).toEqual([]);

    store.put = put;
    await queue.commit({ id: 'c3', label: 'three', snapshot: doc });
    expect(queue.state.storageFailed).toBe(false);
    expect(describeState(queue.state)).toMatch(
      /3 changes kept in this browser/,
    );
    expect(
      (await store.get(draftKey('alice', 'd1'))).entries.map(({ id }) => id),
    ).toEqual(['c1', 'c2', 'c3']);
  });

  test('a retry the user did not start keeps the problem text steady', async () => {
    let online = false;
    const timers = [];
    const seen = [];
    const api = fakeApi({
      appendSnapshot: vi.fn(async () => {
        throw new Error('network');
      }),
    });
    const queue = createAutosave({
      api,
      store: memoryStore(),
      actor: 'alice',
      onState: (state) => seen.push(state.status),
      setTimeout: (fn) => timers.push(fn),
      clearTimeout: () => {},
      isOnline: () => online,
    });
    await queue.attach({ draftId: 'd1', etag: '"1"' });
    online = true;
    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    seen.length = 0;

    timers.shift()();
    await vi.waitFor(() => expect(api.appendSnapshot).toHaveBeenCalledTimes(2));
    await new Promise((resolve) => setTimeout(resolve, 0));

    expect(seen).not.toContain('saving');
    expect(seen.at(-1)).toBe('offline');
  });
});

describe('leaving the page', () => {
  // A store whose writes finish only when the test says: a reload cuts off
  // the ones left unfinished.
  function slowStore(storage) {
    const store = memoryStore();
    const put = store.put;
    const waiting = [];

    store.storage = storage;
    Object.assign(store, {
      keep: createMemoryStore({ storage }).keep,
      release: createMemoryStore({ storage }).release,
    });
    store.put = (record, changes) => {
      const cloned = structuredClone({ ...record, entries: record.entries });
      const written = structuredClone(changes);

      return new Promise((resolve) => {
        waiting.push(() => resolve(put(cloned, written)));
      });
    };
    // Finishes the writes asked for, the first `count` of them or every
    // one, and lets their callers go on.
    store.finish = async (count = Infinity) => {
      for (let left = count; waiting.length > 0 && left > 0; left -= 1) {
        waiting.shift()();
        await new Promise((resolve) => setTimeout(resolve, 0));
      }
    };

    return store;
  }

  // The store the next page opens: the database as the last page left it,
  // and the same localStorage.
  async function reopened(before, storage) {
    const store = createMemoryStore({ storage });

    for (const found of await before.all()) {
      const record = await before.get(found.key);

      if (!record.fromUnload) {
        await store.put(record, { write: record.entries });
      }
    }

    return store;
  }

  const key = draftKey('alice', 'd1');
  const unloadKey = unloadCopyKey(key);

  function storedCopy(storage) {
    return JSON.parse(storage.getItem(unloadKey));
  }

  async function offline(store) {
    const queue = createAutosave({
      api: fakeApi(),
      store,
      actor: 'alice',
      isOnline: () => false,
    });

    await queue.attach({ draftId: 'd1', etag: '"1"' });

    return queue;
  }

  test('an edit the database had not stored when the page was left is kept, and the next page recovers it', async () => {
    const storage = memoryStorage();
    const store = createMemoryStore({ storage });
    const first = await offline(store);
    const put = store.put;

    // The database never finishes this write: the reload cut it off.
    store.put = () => new Promise(() => {});
    first.commit({ id: 'c1', label: 'Saved unapplied changes', snapshot: doc });

    expect(first.keepForUnload()).toBe(true);
    expect(storedCopy(storage)).toMatchObject({
      key,
      etag: '"1"',
      queue: [{ opId: 'c1', kind: 'snapshot', commitId: 'c1' }],
      entries: [{ id: 'c1', label: 'Saved unapplied changes', snapshot: doc }],
    });
    expect(await store.all()).toMatchObject([{ key, queue: [{ opId: 'c1' }] }]);

    store.put = put;
    const next = await offline(await reopened(store, storage));

    expect(next.record).toMatchObject({
      etag: '"1"',
      queue: [{ opId: 'c1' }],
      entries: [{ id: 'c1', snapshot: doc }],
    });
    // Once the database holds it, the copy goes.
    expect(storage.entries.has(unloadKey)).toBe(false);
    expect(await next.recover('d1')).toMatchObject({
      queue: [{ opId: 'c1' }],
      entries: [{ id: 'c1', snapshot: doc }],
    });
  });

  test('only what the database may not hold is copied, and the copy merges into its record once', async () => {
    const storage = memoryStorage();
    const store = slowStore(storage);
    const first = await offline(store);
    const second = named(doc, 'second');

    first.commit({ id: 'c1', label: 'one', snapshot: doc });
    await store.finish();
    first.commit({ id: 'c2', label: 'two', snapshot: second });

    expect(first.keepForUnload()).toBe(true);
    // The queue, but only the snapshot the database may lack.
    expect(storedCopy(storage).queue.map((op) => op.opId)).toEqual([
      'c1',
      'c2',
    ]);
    expect(storedCopy(storage).entries).toEqual([
      { id: 'c1', label: 'one' },
      { id: 'c2', label: 'two', snapshot: second },
    ]);

    const next = await reopened(store, storage);
    const merged = await next.get(key);

    expect(merged.fromUnload).toBe(true);
    expect(merged.queue.map((op) => op.opId)).toEqual(['c1', 'c2']);
    expect(merged.entries).toEqual([
      { id: 'c1', label: 'one', snapshot: doc },
      { id: 'c2', label: 'two', snapshot: second },
    ]);
    expect(await next.all()).toMatchObject([
      { key, queue: [{ opId: 'c1' }, { opId: 'c2' }] },
    ]);
  });

  test('nothing is copied while the database holds every queued edit', async () => {
    const storage = memoryStorage();
    const queue = await offline(createMemoryStore({ storage }));

    expect(queue.keepForUnload()).toBe(true);
    await queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(queue.keepForUnload()).toBe(true);
    expect(storage.entries.size).toBe(0);
  });

  test('a copy made while the user stays goes once the database holds the edit', async () => {
    const storage = memoryStorage();
    const store = slowStore(storage);
    const queue = await offline(store);

    queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    queue.keepForUnload();
    expect(storage.entries.has(unloadKey)).toBe(true);

    await store.finish();

    expect(storage.entries.has(unloadKey)).toBe(false);
    expect((await store.get(key)).queue).toHaveLength(1);
  });

  test('a copy made while the user stays goes once the database holds what it copied, while newer edits are still being written', async () => {
    const storage = memoryStorage();
    const store = slowStore(storage);
    const queue = await offline(store);

    queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    queue.keepForUnload();
    queue.commit({ id: 'c2', label: 'two', snapshot: named(doc, 'two') });

    await store.finish(1);
    expect(storage.entries.has(unloadKey)).toBe(false);

    // Leaving again copies what the database lacks now.
    expect(queue.keepForUnload()).toBe(true);
    expect(storedCopy(storage).entries).toEqual([
      { id: 'c1', label: 'one' },
      { id: 'c2', label: 'two', snapshot: named(doc, 'two') },
    ]);

    await store.finish();
    expect(storage.entries.has(unloadKey)).toBe(false);
    expect((await store.get(key)).queue.map((op) => op.opId)).toEqual([
      'c1',
      'c2',
    ]);
  });

  test('a write for the draft before says nothing of what is stored for the next one', async () => {
    const storage = memoryStorage();
    const store = slowStore(storage);
    const queue = await offline(store);
    const entry = { id: 'c1', label: 'one', snapshot: doc };

    queue.commit(entry);

    const next = queue.attach({
      draftId: 'd2',
      etag: '"1"',
      entries: [entry],
      queue: [{ opId: 'c1', kind: 'snapshot', commitId: 'c1' }],
    });

    await vi.waitFor(() => expect(queue.record.draftId).toBe('d2'));
    await store.finish(1);
    expect(queue.keepForUnload()).toBe(true);
    expect(storage.entries.has(unloadCopyKey(draftKey('alice', 'd2')))).toBe(
      true,
    );
    await store.finish();
    await next;
  });

  test('a copy from one tab gives way to a later write to the database from another tab on the same draft', async () => {
    const storage = memoryStorage();
    // The database and localStorage both tabs share.
    const shared = createMemoryStore({ storage });
    let clock = Date.parse('2026-01-01T00:00:00.000Z');
    const now = () => new Date((clock += 1000)).toISOString();
    let cut = false;
    // Tab A's writes finish until its reload cuts them off.
    const tabA = {
      ...shared,
      put: (...args) => (cut ? new Promise(() => {}) : shared.put(...args)),
    };
    const tab = (store) =>
      createAutosave({
        api: fakeApi(),
        store,
        actor: 'alice',
        isOnline: () => false,
        now,
      });
    const a = tab(tabA);
    const b = tab(shared);
    const added = named(doc, 'added');

    await a.attach({ draftId: 'd1', etag: '"1"' });
    await b.attach({ draftId: 'd1', etag: '"1"' });

    cut = true;
    a.commit({ id: 'a1', label: 'Saved unapplied changes', snapshot: doc });
    expect(a.keepForUnload()).toBe(true);
    expect(storedCopy(storage).queue.map((op) => op.opId)).toEqual(['a1']);

    // Tab B, later: its edit reaches the database, which then holds it all.
    await b.commit({ id: 'b1', label: 'Added device', snapshot: added });
    expect(b.keepForUnload()).toBe(true);

    expect(await shared.all()).toMatchObject([
      { key, queue: [{ opId: 'b1' }] },
    ]);
    expect(storage.entries.has(unloadKey)).toBe(false);

    const next = await offline(shared);

    expect(next.record).toMatchObject({
      queue: [{ opId: 'b1' }],
      entries: [{ id: 'b1', snapshot: added }],
    });
  });

  test('a copy goes once the edit is sent', async () => {
    const storage = memoryStorage();
    const store = slowStore(storage);
    const api = fakeApi();
    let online = false;
    const queue = createAutosave({
      api,
      store,
      actor: 'alice',
      isOnline: () => online,
    });
    const attaching = queue.attach({
      draftId: 'd1',
      etag: '"1"',
    });

    await store.finish();
    await attaching;
    queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    queue.keepForUnload();
    online = true;
    const sending = queue.flush();

    await vi.waitFor(async () => {
      await store.finish();
      expect(api.appendSnapshot).toHaveBeenCalledOnce();
    });
    await store.finish();
    await sending;

    expect(storage.entries.has(unloadKey)).toBe(false);
    expect(await store.all()).toEqual([]);
  });

  test('a copy that does not fit is not kept, and says so', async () => {
    // A storage that refuses every write, as a browser does past its quota.
    const storage = memoryStorage();
    storage.setItem = () => {
      throw new DOMException('full', 'QuotaExceededError');
    };

    const store = slowStore(storage);
    const queue = await offline(store);

    queue.commit({ id: 'c1', label: 'one', snapshot: doc });

    expect(queue.keepForUnload()).toBe(false);
    expect(storage.entries.size).toBe(0);
  });

  test('a copy that no longer fits removes the older one, which would stand for less', () => {
    const storage = memoryStorage();
    const record = {
      key,
      queue: [{ opId: 'c1', kind: 'snapshot', commitId: 'c1' }],
      entries: [{ id: 'c1', label: 'one', snapshot: doc }],
    };

    expect(writeUnloadCopy(storage, record, record.entries)).toBe(true);
    storage.setItem = () => {
      throw new DOMException('full', 'QuotaExceededError');
    };

    expect(writeUnloadCopy(storage, record, record.entries)).toBe(false);
    expect(readUnloadCopy(storage, key)).toBeNull();
    expect(writeUnloadCopy(null, record)).toBe(false);
  });

  test('the page being hidden keeps the copy; a disposed queue keeps none', async () => {
    const storage = memoryStorage();
    const store = slowStore(storage);
    const queue = await offline(store);
    const page = new EventTarget();

    queue.listen(page);
    queue.commit({ id: 'c1', label: 'one', snapshot: doc });
    page.dispatchEvent(new Event('pagehide'));
    expect(storage.entries.has(unloadKey)).toBe(true);

    storage.entries.clear();
    queue.dispose();
    page.dispatchEvent(new Event('pagehide'));
    expect(queue.keepForUnload()).toBe(true);
    expect(storage.entries.size).toBe(0);
  });

  test('a copy merges into the database record: its queue replaces it, and each entry is kept once', () => {
    const stored = {
      key,
      etag: '"1"',
      queue: [
        { opId: 'c0', kind: 'snapshot', commitId: 'c0' },
        { opId: 'c1', kind: 'snapshot', commitId: 'c1' },
      ],
      entries: [
        { id: 'c0', label: 'zero', snapshot: { name: 'zero' } },
        { id: 'c1', label: 'one', snapshot: { name: 'one' } },
      ],
    };
    const copy = {
      key,
      etag: '"2"',
      queue: [
        { opId: 'c1', kind: 'snapshot', commitId: 'c1' },
        { opId: 'c2', kind: 'snapshot', commitId: 'c2' },
        { opId: 'c3', kind: 'snapshot', commitId: 'c3' },
      ],
      entries: [
        { id: 'c1', label: 'one' },
        { id: 'c2', label: 'two', snapshot: { name: 'two' } },
        { id: 'c3', label: 'three' },
      ],
    };

    // c0 was sent since the database stored it. The database never stored
    // c3's snapshot, which is left out, as a read of the database leaves it.
    expect(mergeUnloadCopy(stored, copy)).toEqual({
      key,
      etag: '"2"',
      queue: copy.queue,
      entries: [
        { id: 'c1', label: 'one', snapshot: { name: 'one' } },
        { id: 'c2', label: 'two', snapshot: { name: 'two' } },
      ],
      fromUnload: true,
    });
    expect(mergeUnloadCopy(stored, null)).toBe(stored);

    // A record written after the copy was taken is the newer one.
    const at = (second) => `2026-01-01T00:00:0${second}.000Z`;
    const later = { ...stored, updatedAt: at(2) };

    expect(staleUnloadCopy(later, { ...copy, updatedAt: at(1) })).toBe(true);
    expect(mergeUnloadCopy(later, { ...copy, updatedAt: at(1) })).toBe(later);
    // A copy taken as the record's write was asked for, or after, is not.
    // Nor is one with no time to compare.
    for (const updatedAt of [at(2), at(3), undefined]) {
      expect(staleUnloadCopy(later, { ...copy, updatedAt })).toBe(false);
      expect(mergeUnloadCopy(later, { ...copy, updatedAt }).fromUnload).toBe(
        true,
      );
    }
    expect(staleUnloadCopy(undefined, { ...copy, updatedAt: at(1) })).toBe(
      false,
    );
    expect(mergeUnloadCopy(undefined, copy).entries).toEqual([
      { id: 'c2', label: 'two', snapshot: { name: 'two' } },
    ]);
  });

  test('a copy older than the database record is set aside and removed, whether the draft is read or listed', async () => {
    const storage = memoryStorage();
    const store = createMemoryStore({ storage });
    const at = (second) => `2026-01-01T00:00:0${second}.000Z`;
    const copy = {
      key,
      updatedAt: at(1),
      queue: [{ opId: 'c1', kind: 'snapshot', commitId: 'c1' }],
      entries: [{ id: 'c1', label: 'one', snapshot: doc }],
    };
    // The user stayed and edited on, and the tab was killed after the
    // database held the newer record but before the copy was removed.
    const record = {
      key,
      updatedAt: at(2),
      queue: [...copy.queue, { opId: 'c2', kind: 'snapshot', commitId: 'c2' }],
      entries: [...copy.entries, { id: 'c2', label: 'two', snapshot: doc }],
    };

    await store.put(record, { write: record.entries });

    for (const read of [
      () => store.get(key),
      async () => (await store.all())[0],
    ]) {
      expect(store.keep(copy, { write: copy.entries })).toBe(true);

      const found = await read();

      expect(found.fromUnload).toBeUndefined();
      expect(found.queue.map((op) => op.opId)).toEqual(['c1', 'c2']);
      expect(storage.entries.has(unloadKey)).toBe(false);
    }
  });

  test('a copy that is not one is ignored, and removing a draft removes its copy', async () => {
    const storage = memoryStorage();
    const store = createMemoryStore({ storage });

    storage.setItem(unloadKey, '{not json');
    expect(await store.get(key)).toBeUndefined();
    storage.setItem(unloadKey, JSON.stringify({ key: 'other', queue: [] }));
    expect(await store.all()).toEqual([]);

    const record = {
      key,
      queue: [{ opId: 'c1', kind: 'snapshot', commitId: 'c1' }],
      entries: [{ id: 'c1', label: 'one', snapshot: doc }],
    };

    expect(store.keep(record, { write: record.entries })).toBe(true);
    await store.remove(key);
    expect(storage.entries.size).toBe(0);
  });
});

describe('state descriptions', () => {
  test('each state has accessible text', () => {
    expect(describeState(initialState())).toBeTruthy();
    expect(describeState({ status: 'saving', pending: 2 })).toMatch(/saving/i);
    expect(describeState({ status: 'conflict' })).toMatch(/conflict|changed/i);
    expect(describeState({ status: 'offline' })).toMatch(/offline|device/i);
    expect(describeState({ status: 'offline', pending: 1 })).toMatch(
      /^Offline: 1 change kept in this browser/,
    );
    expect(describeState({ status: 'offline', pending: 0 })).toBe(
      'Offline: no unsaved changes',
    );
    expect(describeState({ status: 'saving', pending: 1 })).toBe(
      'Saving changes',
    );
    expect(describeState({ status: 'saved' })).toBe('All changes saved');
    expect(describeState({ status: 'idle', pending: 1 })).toBe(
      '1 unsaved change',
    );
    expect(describeState({ status: 'error', message: '' })).toBe(
      'Could not save the changes',
    );
  });

  test('only a new problem, or the end of one, is announced', () => {
    const offline = { status: 'offline', pending: 1, message: 'x' };

    expect(saveAnnouncement(null, { status: 'saving', pending: 1 })).toBe('');
    expect(saveAnnouncement({ status: 'saved' }, { status: 'saved' })).toBe('');
    expect(saveAnnouncement({ status: 'saved' }, offline)).toMatch(
      /^Offline: 1 change/,
    );
    // The same problem again (a retry that failed the same way) is silent.
    expect(saveAnnouncement(offline, { ...offline, pending: 2 })).toBe('');
    expect(saveAnnouncement(offline, { status: 'saved' })).toBe(
      'All changes saved.',
    );
    // The conflict panel announces itself.
    expect(saveAnnouncement({ status: 'saved' }, { status: 'conflict' })).toBe(
      '',
    );
  });

  test('a waiting save message is stale once another state is settled', () => {
    expect(staleSaveMessage('offline', 'offline')).toBe(false);
    // A retry under way has no outcome yet.
    expect(staleSaveMessage('offline', 'saving')).toBe(false);
    expect(staleSaveMessage('offline', 'idle')).toBe(false);
    expect(staleSaveMessage('offline', 'conflict')).toBe(true);
    expect(staleSaveMessage('saved', 'error')).toBe(true);
  });
});

// The IndexedDB draft store, over a small IndexedDB of its own: two pages
// of one browser share the database and localStorage.
describe('the IndexedDB draft store', () => {
  // One origin's IndexedDB: write transactions run one at a time, requests
  // settle in order, and `failNext` aborts the next write. `refuseOpen` and
  // `refuseDelete` name how a request fails: 'throw', 'error' or 'blocked'.
  function fakeIndexedDB() {
    const stores = { drafts: new Map(), entries: new Map() };
    const waiting = [];
    let running = null;
    const fake = {
      failNext: false,
      stores,
      made: null,
      connections: [],
      deletions: 0,
      refuseOpen: '',
      refuseDelete: '',
    };

    const copy = (value) =>
      value === undefined ? undefined : structuredClone(value);
    const entryKey = (key) => JSON.stringify(key);

    function request(tx, action) {
      const made = { result: undefined, onsuccess: null, onerror: null };

      tx.requests.push({ made, action });

      return made;
    }

    function objectStore(tx, name) {
      const items = stores[name];
      const keyOf = (value) =>
        name === 'drafts' ? value.key : entryKey([value.draft, value.id]);
      const find = (key) => (name === 'drafts' ? key : entryKey(key));

      return {
        get: (key) => request(tx, () => copy(items.get(find(key)))),
        put: (value) =>
          request(tx, () => {
            items.set(keyOf(value), copy(value));
          }),
        delete: (key) =>
          request(tx, () => {
            items.delete(find(key));
          }),
        getAll: () => request(tx, () => [...items.values()].map(copy)),
        clear: () => request(tx, () => items.clear()),
        index: () => ({
          getAll: (draft) =>
            request(tx, () =>
              [...items.values()]
                .filter((value) => value.draft === draft)
                .map(copy),
            ),
          getAllKeys: (draft) =>
            request(tx, () =>
              [...items.values()]
                .filter((value) => value.draft === draft)
                .map((value) => [value.draft, value.id]),
            ),
        }),
      };
    }

    function start() {
      if (running || waiting.length === 0) {
        return;
      }

      running = waiting.shift();
      setTimeout(() => run(running), 0);
    }

    function run(tx) {
      const before = {
        drafts: new Map(stores.drafts),
        entries: new Map(stores.entries),
      };
      const fails = tx.mode === 'readwrite' && fake.failNext;

      if (fails) {
        fake.failNext = false;
      }

      // Requests made as one settles join the end.
      while (tx.requests.length > 0) {
        const { made, action } = tx.requests.shift();

        made.result = action();
        made.onsuccess?.({ target: made });
      }

      if (fails) {
        stores.drafts = before.drafts;
        stores.entries = before.entries;
      }

      running = null;
      start();
      setTimeout(() => (fails ? tx.onabort?.() : tx.oncomplete?.()), 0);
    }

    function connect() {
      const db = {
        closed: false,
        createObjectStore(name, { keyPath }) {
          fake.made[name] = { keyPath, indexes: {} };

          return {
            createIndex(index, path) {
              fake.made[name].indexes[index] = path;
            },
          };
        },
        close() {
          db.closed = true;
        },
        transaction(names, mode) {
          if (db.closed || !names.every((name) => name in fake.made)) {
            throw new DOMException('no such stores', 'InvalidStateError');
          }

          const tx = { mode, requests: [] };

          tx.objectStore = (name) => objectStore(tx, name);
          waiting.push(tx);
          start();

          return tx;
        },
      };

      fake.connections.push(db);

      return db;
    }

    // A request that succeeds, or fails as `refusal` says.
    function answer(refusal, succeed) {
      if (refusal === 'throw') {
        throw new DOMException('denied', 'SecurityError');
      }

      const asked = {};

      setTimeout(() => {
        if (refusal) {
          asked[`on${refusal}`]();

          return;
        }

        succeed(asked);
        asked.onsuccess();
      }, 0);

      return asked;
    }

    fake.open = () =>
      answer(fake.refuseOpen, (opening) => {
        opening.result = connect();

        if (!fake.made) {
          fake.made = {};
          opening.onupgradeneeded();
        }
      });
    fake.deleteDatabase = () =>
      answer(fake.refuseDelete, () => {
        fake.deletions += 1;
        fake.made = null;
        Object.values(stores).forEach((items) => items.clear());
      });

    return fake;
  }

  // One origin's localStorage.
  const BASE = draftKey('alice', 'd1');
  const edit = (id) => ({
    id,
    label: `Edit ${id}`,
    snapshot: { name: id, nodes: [], edges: [] },
  });

  // The queue a closed tab left, with its last change in an unload copy.
  async function closedTabQueue(factory, storage) {
    const store = createDraftStore({ factory, storage });
    const from = tabRecordKey(BASE, 'gone');
    const record = {
      key: from,
      tab: 'gone',
      actor: 'alice',
      draftId: 'd1',
      entries: [{ id: 'e1', label: 'Edit e1' }],
      queue: [{ opId: 'e1', kind: 'snapshot', commitId: 'e1' }],
    };

    await store.put(record, { write: [edit('e1')], drop: [] });
    store.keep(
      {
        ...record,
        entries: [{ id: 'e1', label: 'Edit e1' }, edit('e2')],
        queue: [
          ...record.queue,
          { opId: 'e2', kind: 'snapshot', commitId: 'e2' },
        ],
      },
      { write: [edit('e2')] },
    );

    return from;
  }

  const record = (id, entries = [edit(`${id}-1`)]) => ({
    key: draftKey('alice', id),
    draftId: id,
    entries,
    queue: entries.map((entry) => ({
      opId: entry.id,
      kind: 'snapshot',
      commitId: entry.id,
    })),
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  test('keeps drafts in the browser’s database, each snapshot in a record of its own', async () => {
    const factory = fakeIndexedDB();
    const first = record('d1');
    const second = record('d2');

    vi.stubGlobal('indexedDB', factory);
    // Other keys of the page are not copies of drafts.
    vi.stubGlobal('localStorage', memoryStorage({ 'phenix.token': 'x' }));

    const store = createDraftStore();

    await expect(
      store.put(first, { write: first.entries, drop: [] }),
    ).resolves.toBe(first.key);
    await store.put(second, { write: second.entries, drop: [] });

    expect(factory.made).toEqual({
      drafts: { keyPath: 'key', indexes: {} },
      entries: { keyPath: ['draft', 'id'], indexes: { draft: 'draft' } },
    });
    expect(factory.connections, 'one connection for both').toHaveLength(1);
    await expect(store.get(first.key)).resolves.toEqual(first);
    await expect(store.get('alice::gone')).resolves.toBeUndefined();
    expect(await store.all()).toEqual(
      [first, second].map((item) => ({
        ...item,
        entries: item.entries.map(({ snapshot: _, ...meta }) => meta),
      })),
    );

    await store.remove(first.key);
    expect([...factory.stores.drafts.keys()]).toEqual([second.key]);
    expect([...factory.stores.entries.values()]).toEqual([
      { draft: second.key, id: 'd2-1', snapshot: second.entries[0].snapshot },
    ]);

    // A record that names no entries is still a record.
    factory.stores.drafts.set('old', { key: 'old', queue: [] });
    await expect(store.get('old')).resolves.toEqual({
      key: 'old',
      queue: [],
      entries: [],
    });
  });

  test('closes its connection for another tab’s upgrade or delete, and opens another for the next use', async () => {
    const factory = fakeIndexedDB();
    const store = createDraftStore({ factory, storage: null });
    const kept = record('d1');

    await store.put(kept, { write: kept.entries, drop: [] });
    factory.connections[0].onversionchange();

    expect(factory.connections[0].closed).toBe(true);
    await expect(store.get(kept.key)).resolves.toEqual(kept);
    expect(factory.connections).toHaveLength(2);
  });

  test.each(['throw', 'error', 'blocked', 'none'])(
    'without a database it can open (%s), reads find nothing and a write says that it kept nothing',
    async (refusal) => {
      const factory = refusal === 'none' ? undefined : fakeIndexedDB();
      const kept = record('d1');

      if (factory) {
        factory.refuseOpen = refusal;
      }

      const store = createDraftStore({ factory, storage: null });

      expect(await store.all()).toEqual([]);
      expect(await store.get(kept.key)).toBeFalsy();
      await expect(
        store.put(kept, { write: kept.entries, drop: [] }),
      ).rejects.toThrow('This browser offers no local storage for drafts.');
    },
  );

  test('a read that the database refuses finds nothing', async () => {
    const factory = fakeIndexedDB();
    const store = createDraftStore({ factory, storage: null });

    await store.all();
    factory.connections[0].close();
    expect(await store.all()).toEqual([]);
    expect(await store.get(BASE)).toBeFalsy();
  });

  describe('clearing it, as logout does', () => {
    test('empties it, and a store made before can keep nothing more', async () => {
      const factory = fakeIndexedDB();
      const storage = memoryStorage();
      const kept = record('d1');
      const before = createDraftStore({ factory, storage });

      await before.put(kept, { write: kept.entries, drop: [] });
      await expect(clearBuilderDatabase({ factory })).resolves.toBe(true);

      expect(factory.stores.drafts.size + factory.stores.entries.size).toBe(0);
      expect(factory.connections.at(-1).closed).toBe(true);
      expect(factory.deletions).toBe(0);
      await expect(
        before.put(kept, { write: kept.entries, drop: [] }),
      ).rejects.toThrow('The drafts in this browser were cleared.');
      expect(before.keep(kept, { write: kept.entries })).toBe(false);
      expect(storage.entries.size).toBe(0);

      // The next user's store works.
      const after = createDraftStore({ factory, storage });

      await after.put(kept, { write: kept.entries, drop: [] });
      expect(await after.all()).toHaveLength(1);
    });

    test.each([
      ['', true],
      ['throw', false],
      ['error', false],
      ['blocked', false],
    ])(
      'deletes a database that it cannot open or empty, and says whether it did (%s)',
      async (refusal, done) => {
        const factory = fakeIndexedDB();
        const kept = record('d1');

        await createDraftStore({ factory, storage: null }).put(kept, {
          write: kept.entries,
          drop: [],
        });
        factory.refuseDelete = refusal;

        factory.failNext = true;
        await expect(clearBuilderDatabase({ factory })).resolves.toBe(done);
        factory.refuseOpen = 'error';
        await expect(clearBuilderDatabase({ factory })).resolves.toBe(done);

        expect(factory.deletions).toBe(done ? 2 : 0);
        expect(factory.stores.drafts.size).toBe(done ? 0 : 1);
      },
    );

    test('has nothing to do in a browser without IndexedDB', async () => {
      await expect(clearBuilderDatabase()).resolves.toBe(true);
    });
  });

  describe('taking the queue a closed tab left', () => {
    test('two pages taking it at once: one takes it, with its unload copy; the other finds nothing', async () => {
      const factory = fakeIndexedDB();
      const storage = memoryStorage();
      const from = await closedTabQueue(factory, storage);
      const pages = ['A', 'B'].map((tab) => ({
        tab,
        store: createDraftStore({ factory, storage }),
      }));

      const moved = await Promise.all(
        pages.map(({ tab, store }) =>
          store.rekey(from, tabRecordKey(BASE, tab), { tab }),
        ),
      );

      expect(moved.filter(Boolean)).toHaveLength(1);
      expect(moved[0]?.queue.map((op) => op.opId)).toEqual(['e1', 'e2']);
      expect([...factory.stores.drafts.keys()]).toEqual([
        tabRecordKey(BASE, 'A'),
      ]);
      expect(storage.entries.has(unloadCopyKey(from))).toBe(false);
    });

    test('a move that fails without an unload copy writes none', async () => {
      const factory = fakeIndexedDB();
      const storage = memoryStorage();
      const from = await closedTabQueue(factory, storage);
      const store = createDraftStore({ factory, storage });

      store.release(from);
      expect(storage.entries.size).toBe(0);
      factory.failNext = true;
      await expect(
        store.rekey(from, tabRecordKey(BASE, 'A'), { tab: 'A' }),
      ).rejects.toThrow('The browser did not store the local draft.');
      expect(storage.entries.size).toBe(0);
      expect([...factory.stores.drafts.keys()]).toEqual([from]);
    });

    test('a move that fails keeps the record and puts its unload copy back', async () => {
      const factory = fakeIndexedDB();
      const storage = memoryStorage();
      const from = await closedTabQueue(factory, storage);
      const copy = storage.getItem(unloadCopyKey(from));
      const store = createDraftStore({ factory, storage });

      factory.failNext = true;
      await expect(
        store.rekey(from, tabRecordKey(BASE, 'A'), { tab: 'A' }),
      ).rejects.toThrow();

      expect(JSON.parse(storage.getItem(unloadCopyKey(from)))).toEqual(
        JSON.parse(copy),
      );
      expect([...factory.stores.drafts.keys()]).toEqual([from]);
      expect((await store.get(from)).queue.map((op) => op.opId)).toEqual([
        'e1',
        'e2',
      ]);
    });
  });
});

// The page's localStorage and sessionStorage, which the stores and the
// preferences read through storage.js.
describe('page storage', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  test('pageStorage hands back the named storage', () => {
    const local = { getItem: () => null };
    const session = { getItem: () => null };
    vi.stubGlobal('localStorage', local);
    vi.stubGlobal('sessionStorage', session);

    expect(pageStorage()).toBe(local);
    expect(pageStorage('sessionStorage')).toBe(session);
  });

  test('pageStorage reads blocked site data as no storage', () => {
    const saved = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
    Object.defineProperty(globalThis, 'localStorage', {
      configurable: true,
      get() {
        throw new Error('SecurityError: access denied');
      },
    });
    try {
      expect(pageStorage()).toBeNull();
    } finally {
      if (saved) {
        Object.defineProperty(globalThis, 'localStorage', saved);
      } else {
        delete globalThis.localStorage;
      }
    }
  });

  test('followStorageKey reloads for its key and for cleared storage, until stopped', () => {
    const target = new EventTarget();
    const reload = vi.fn();
    const otherTab = (key) =>
      target.dispatchEvent(Object.assign(new Event('storage'), { key }));
    const stop = followStorageKey('phenix.builder.shortcuts', reload, target);

    otherTab('phenix.builder.theme');
    expect(reload).not.toHaveBeenCalled();
    otherTab('phenix.builder.shortcuts');
    otherTab(null);
    expect(reload).toHaveBeenCalledTimes(2);

    stop();
    otherTab('phenix.builder.shortcuts');
    expect(reload).toHaveBeenCalledTimes(2);
  });
});
