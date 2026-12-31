// The VNC recordings and the replays of one experiment, for its Recordings
// tab, the count on the tab, and the VM table.
import { debounce } from 'lodash-es';
import {
  computed,
  onBeforeUnmount,
  reactive,
  ref,
  shallowRef,
  watch,
} from 'vue';

import { listExperimentRecordings } from '@/api/recordings.js';
import { inForeground } from '@/utils/foreground.js';
import { RESOURCES, startPoll } from '@/utils/freshness.js';
import { errorLine } from '@/utils/operations.js';
import { roleAllowed } from '@/utils/rbac.js';
import {
  addWsHandler,
  onWsReconnect,
  removeWsHandler,
} from '@/utils/websocket';
import { isActiveRecording, recordingSummary } from './recordings.js';

// a bulk job sends one event for each VM: they share one read this long after
// the last of them, or this long after the first
const EVENT_WAIT_MS = 250;
const EVENT_MAX_WAIT_MS = 2000;

// how the reason of the support ends until minimega gives the server its
// version (requireVersion in src/go/util/mm/version.go)
const NO_VERSION_YET = 'minimega did not answer';

const RECORDING_EVENTS = new Set([
  'experiment/vm/recording',
  'experiment/vm/playback',
]);

/**
 * The recording list of `experiment`, read again on the events of the server
 * and on a timer. Call it in a component's setup. A role that may not list
 * the files of the experiment sends no request.
 *
 * @param {string} experiment
 * @param {{ lazy?: boolean }} [options] lazy: nothing is read until the first
 *   setShown(true) or reload()
 */
export function useExperimentRecordings(experiment, { lazy = false } = {}) {
  // the lists of the last good answer, in the order of the server
  const recordings = shallowRef([]);
  const playbacks = shallowRef([]);
  // the RecordingSupport of the server, null before the first good answer
  const support = shallowRef(null);
  // the size limit of a recording, 0 for no limit and null for not known
  const maxSizeMiB = ref(null);
  // when the last good answer arrived (ms), null before it
  const readAt = ref(null);
  // whether an answer or an error arrived
  const loaded = ref(false);
  const loading = ref(false);
  // the error of the last request, '' after a good answer
  const error = ref('');
  const shown = ref(false);

  // whether the list has been asked for, so that events read it again
  let started = false;
  let running = null;
  let again = false;
  let disposed = false;

  const activeCount = computed(
    () => recordings.value.filter(isActiveRecording).length,
  );
  const somethingRuns = computed(
    () => activeCount.value > 0 || playbacks.value.length > 0,
  );
  // the last read failed, or minimega had not told the server its version yet
  const unsure = computed(
    () =>
      error.value !== '' ||
      (support.value?.available === false &&
        support.value.reason?.endsWith(NO_VERSION_YET)),
  );

  async function read() {
    try {
      const { data } = await listExperimentRecordings(experiment);
      if (disposed) return;
      recordings.value = data.recordings ?? [];
      playbacks.value = data.playbacks ?? [];
      support.value = data.support ?? null;
      maxSizeMiB.value = data.maxSizeMiB ?? null;
      readAt.value = Date.now();
      error.value = '';
    } catch (err) {
      if (disposed) return;
      error.value = errorLine(err);
    }
    loaded.value = true;
  }

  async function readUntilCurrent() {
    loading.value = true;
    do {
      again = false;
      await read();
    } while (again && !disposed);
    running = null;
    loading.value = false;
  }

  // Reads the list now. During a request it asks for one more read after it,
  // and each caller waits for the last read.
  function reload() {
    if (disposed || !roleAllowed('experiments/files', 'list', experiment)) {
      return Promise.resolve();
    }
    started = true;
    if (running) again = true;
    else running = readUntilCurrent();
    return running;
  }

  // Tells whether the Recordings tab shows. Opening it reads the list, unless
  // a request already runs.
  function setShown(on) {
    shown.value = on;
    if (on && !running) reload();
  }

  const reloadSoon = debounce(reload, EVENT_WAIT_MS, {
    maxWait: EVENT_MAX_WAIT_MS,
  });

  function handleWsMessage(msg) {
    const { type, name } = msg?.resource ?? {};
    if (!started || !name?.startsWith(`${experiment}/`)) return;
    // minimega ends the recordings of a VM that stops, with no event of its
    // own; a read that runs can answer with the state before
    const mayEnd = type === 'experiment/vm' && (running || somethingRuns.value);
    if (RECORDING_EVENTS.has(type) || mayEnd) reloadSoon();
  }

  const pollMs = computed(() => {
    if (shown.value) return RESOURCES.recordings.pollMs;
    return somethingRuns.value || unsure.value
      ? RESOURCES.recordingCount.pollMs
      : null;
  });
  let stopPoll = null;
  watch(pollMs, (ms) => {
    stopPoll?.();
    stopPoll = ms
      ? startPoll(reload, ms, { when: () => inForeground() && !loading.value })
      : null;
  });

  const rowsByVm = computed(() => {
    const rows = new Map();
    for (const row of recordings.value) {
      if (rows.has(row.vm)) rows.get(row.vm).push(row);
      else rows.set(row.vm, [row]);
    }
    return rows;
  });
  const replayingVms = computed(
    () => new Set(playbacks.value.map((playback) => playback.vm)),
  );

  /**
   * A copy of a VM row with the fields that the recording actions read (see
   * vmActions.js): `recording`, `recordingSupport`, and `replaying`. The server
   * leaves out the VMs whose recordings the role may not list, so for those
   * `recording` and `replaying` are undefined: not known.
   */
  function withRecording(vm) {
    const known =
      support.value !== null &&
      roleAllowed('vms/recordings', 'list', `${experiment}/${vm.name}`);
    return {
      ...vm,
      recording: known
        ? recordingSummary(rowsByVm.value.get(vm.name) ?? [])
        : undefined,
      recordingSupport: support.value,
      replaying: known ? replayingVms.value.has(vm.name) : undefined,
    };
  }

  addWsHandler(handleWsMessage);
  const stopReconnect = onWsReconnect(
    () => {
      if (started) reload();
    },
    { spread: true },
  );
  if (!lazy) reload();

  onBeforeUnmount(() => {
    disposed = true;
    removeWsHandler(handleWsMessage);
    stopReconnect();
    stopPoll?.();
    reloadSoon.cancel();
  });

  return reactive({
    recordings,
    playbacks,
    support,
    maxSizeMiB,
    readAt,
    loaded,
    loading,
    error,
    // whether the Recordings tab shows
    shown,
    activeCount,
    withRecording,
    reload,
    setShown,
  });
}
