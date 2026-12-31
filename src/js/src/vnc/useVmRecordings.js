// What phēnix records of the VM of one console pane or of the VM details
// window, and the replay that runs on it, for the tags, the buttons, and the
// toasts of the console. A role that may not list the recordings of the VM gets
// them from the VNC session, which has no replay and no RecordingSupport.
import { ToastProgrammatic as Toast } from 'buefy';
import {
  computed,
  getCurrentInstance,
  getCurrentScope,
  onBeforeUnmount,
  onScopeDispose,
  ref,
  shallowRef,
  watch,
} from 'vue';

import { listVmRecordings } from '@/api/recordings.js';
import { getVncSession } from '@/api/vnc.js';
import {
  RECORDING_TYPES,
  recordingSummary,
  recordingToast,
  sessionRecordings,
} from '@/recordings/recordings.js';
import { escapeHTML } from '@/utils/escapeHTML.js';
import { inForeground } from '@/utils/foreground.js';
import { RESOURCES, startPoll } from '@/utils/freshness.js';
import { roleAllowed } from '@/utils/rbac.js';
import {
  addWsHandler,
  onWsReconnect,
  removeWsHandler,
} from '@/utils/websocket';

/**
 * The `notify` of useVmRecordings on a page.
 *
 * @param {string} text plain text
 */
export function showRecordingToast(text) {
  new Toast().open({ message: escapeHTML(text), type: 'is-success' });
}

/**
 * The recordings and the replay of `experiment`/`vm`. It reads them each time
 * the VNC session connects, on the events of the server, and on a timer. Call
 * it in setup or in an effect scope.
 *
 * @param {string} experiment
 * @param {string} vm
 * @param {object} options
 * @param {ReturnType<typeof import('./useVncSession.js').useVncSession>}
 *   options.session
 * @param {(text: string) => void} options.notify shows one toast; the text is
 *   plain text, which it escapes
 * @returns {{ recording: import('vue').ShallowRef<object|null>,
 *   replay: import('vue').ShallowRef<object|null>,
 *   support: import('vue').ShallowRef<object|null>,
 *   readAt: import('vue').Ref<number|null>,
 *   reload: (options?: { quiet?: boolean }) => Promise<void>,
 *   dispose: () => void }} `recording` is a recordingSummary, or null while it
 *   is not known. `readAt` is when the state arrived (ms).
 */
export function useVmRecordings(experiment, vm, { session, notify }) {
  const recording = shallowRef(null);
  const replay = shallowRef(null);
  const support = shallowRef(null);
  const readAt = ref(null);

  // the types of recording that the user knows of, from a toast
  let announced = new Set();
  let running = null;
  let again = false;
  // whether each reload() that the next answer is for was quiet
  let quiet = true;
  // whether a change came while the session loaded, so that its answer can be
  // older than the change
  let sessionOutdated = false;
  let disposed = false;

  const target = `${experiment}/${vm}`;
  const mayList = () => roleAllowed('vms/recordings', 'list', target);
  const isActive = () =>
    recording.value?.types.length > 0 || replay.value !== null;

  // Each of these gives the fields that change: a field that it leaves out
  // stays as it is.
  function fromSession(info) {
    const rows = sessionRecordings(info.recording);
    return rows ? { recording: recordingSummary(rows) } : {};
  }

  async function request() {
    if (!mayList()) {
      return fromSession((await getVncSession(experiment, vm)).data);
    }
    const { data } = await listVmRecordings(experiment, vm);
    return {
      recording: recordingSummary(data.recordings ?? []),
      replay: data.playbacks?.[0] ?? null,
      support: data.support ?? null,
    };
  }

  function fromError(err) {
    switch (err?.response?.status) {
      case 403:
        return { recording: null, replay: null, support: null };
      // the VM or its experiment does not run, or is gone
      case 404:
      case 409:
        return { recording: recordingSummary([]), replay: null };
    }
    console.warn(`failed to read the recordings of ${target}`, err);
    return {};
  }

  // Tells of the active types that no toast named yet. A quiet read leaves
  // them to the event of the user's own start.
  function announceFound(types, isQuiet) {
    if (isQuiet) {
      announced = new Set(types.filter((type) => announced.has(type)));
      return;
    }
    const isNew = types.some((type) => !announced.has(type));
    announced = new Set(types);
    if (isNew) notify(recordingToast('found', vm, types));
  }

  function apply(state, isQuiet = false) {
    if ('replay' in state) replay.value = state.replay;
    if ('support' in state) support.value = state.support;
    // readAt goes with the seconds of recording and replay
    if (!('recording' in state)) return;
    recording.value = state.recording;
    readAt.value = Date.now();
    if (state.recording) announceFound(state.recording.types, isQuiet);
  }

  async function readUntilCurrent() {
    let state;
    do {
      again = false;
      state = await request().catch(fromError);
    } while (again && !disposed);
    running = null;
    if (!disposed) apply(state, quiet);
  }

  /**
   * Reads the state now. A request that runs can be older than the change that
   * asks for this read, so its answer is dropped and the state is read again.
   * With `quiet`, a recording that the read finds shows no toast.
   */
  function reload({ quiet: isQuiet = false } = {}) {
    if (disposed) return Promise.resolve();
    if (['loading', 'checking'].includes(session.state.value)) {
      sessionOutdated = true;
    }
    if (running) {
      again = true;
      quiet &&= isQuiet;
    } else {
      quiet = isQuiet;
      running = readUntilCurrent();
    }
    return running;
  }

  // a new session tells what records: with no read or change pending, only a
  // role that may list sends a request
  function onSession(info) {
    if (!info) return;
    const outdated = sessionOutdated;
    sessionOutdated = false;
    if (running || outdated || mayList()) reload();
    else apply(fromSession(info));
  }

  function onRecordingEvent(action, types) {
    switch (action) {
      case 'start': {
        const isNew = types.some((type) => !announced.has(type));
        for (const type of types) announced.add(type);
        if (isNew) notify(recordingToast('start', vm, types));
        break;
      }
      case 'resume':
        notify(recordingToast('resume', vm, types));
        break;
      case 'stop':
        for (const type of types) announced.delete(type);
        notify(recordingToast('stop', vm, types));
        break;
    }
  }

  function handleWsMessage(msg) {
    const { type, name, action } = msg?.resource ?? {};
    // the stop of an experiment sends no event for each of its VMs
    const stopped =
      type === 'experiment' && name === experiment && action === 'stop';
    if (name !== target && !stopped) return;
    switch (type) {
      case 'experiment/vm/recording': {
        const types = msg.result?.types;
        onRecordingEvent(action, types?.length ? types : RECORDING_TYPES);
        reload();
        break;
      }
      case 'experiment/vm/playback':
        reload();
        break;
      // minimega ends the recordings and the replay of a VM that stops
      case 'experiment/vm':
      case 'experiment':
        if (running || isActive()) reload();
        break;
    }
  }

  const pollMs = computed(() =>
    isActive()
      ? RESOURCES.vmRecordings.pollMs
      : RESOURCES.vmRecordingCheck.pollMs,
  );
  let stopPoll = null;
  const stopPollWatch = watch(
    pollMs,
    (ms) => {
      stopPoll?.();
      stopPoll = startPoll(reload, ms, {
        when: () =>
          inForeground() && !running && session.connection.value !== null,
      });
    },
    { immediate: true },
  );
  const stopSessionWatch = watch(session.info, onSession, { immediate: true });

  addWsHandler(handleWsMessage);
  const stopReconnect = onWsReconnect(reload, { spread: true });

  function dispose() {
    if (disposed) return;
    disposed = true;
    stopPollWatch();
    stopSessionWatch();
    stopPoll();
    removeWsHandler(handleWsMessage);
    stopReconnect();
  }

  if (getCurrentInstance()) onBeforeUnmount(dispose);
  else if (getCurrentScope()) onScopeDispose(dispose);

  return { recording, replay, support, readAt, reload, dispose };
}
