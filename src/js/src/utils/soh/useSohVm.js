import {
  computed,
  onBeforeUnmount,
  onMounted,
  ref,
  shallowRef,
  toValue,
  watch,
} from 'vue';

import { getSohVm, triggerSohVm } from '@/api/experiments.js';
import { useErrorNotification } from '@/utils/errorNotif';
import {
  SOH_POLL_MS,
  isSending,
  mergeProgress,
  progressCovers,
  sendingProgress,
  sohAfterMessage,
} from '@/utils/experimentProgress.js';
import { inForeground } from '@/utils/foreground.js';
import { startPoll } from '@/utils/freshness.js';
import { errorLine } from '@/utils/operations.js';
import { roleAllowed } from '@/utils/rbac.js';
import { sohRunMessage } from '@/utils/soh/runMessage.js';
import { runBlockedReason } from '@/utils/soh/vmHealth.js';
import {
  addWsHandler,
  onWsReconnect,
  removeWsHandler,
} from '@/utils/websocket';

// the VM actions after which its State of Health details change
const VM_ACTIONS = new Set([
  'start',
  'stop',
  'shutdown',
  'reset',
  'redeployed',
  'update',
  'delete',
]);
// the apps/soh actions that end a run
const RUN_ENDS = new Set(['success', 'canceled', 'error']);

// The State of Health of one VM of an experiment, both given as refs or
// getters: its detail from the server, the bar of a run that checks it, and
// "Run checks" for it alone. Call it from setup(); it loads on mount, again
// when the VM changes, a run ends, the VM or the experiment changes state or
// the websocket reconnects, and at intervals while a run is in progress.
export function useSohVm(experiment, vm) {
  const detail = shallowRef(null);
  const loading = ref(false);
  const error = ref('');
  const progress = shallowRef(null);
  const failure = shallowRef(null);
  const pending = ref(false);
  // a run of the experiment is under way, as the websocket last told
  const running = ref(false);
  // the reducer state of every run, also of a run that does not check this VM
  let state = { progress: null, failure: null };
  // whether the last run heard of checks this VM
  let covered = true;
  let controller = null;
  let stopPoll = null;
  let stopReconnect = null;

  const exp = () => toValue(experiment);
  const name = () => toValue(vm);

  // the bar of a run, when the run checks this VM
  const shown = (next) => (next && progressCovers(next, name()) ? next : null);

  function setProgress(next) {
    state = { ...state, progress: next ?? null };
    progress.value = shown(state.progress);
  }

  async function reload() {
    const [e, v] = [exp(), name()];
    if (!e || !v) return;
    controller?.abort();
    const mine = new AbortController();
    controller = mine;
    loading.value = true;
    try {
      const { data } = await getSohVm(e, v, mine.signal);
      if (controller !== mine) return;
      detail.value = data ?? null;
      error.value = '';
      running.value = !!data?.soh_running;
      if (!isSending(state.progress)) {
        const stored = data?.soh_running ? data.soh_progress : null;
        if (stored) covered = progressCovers(stored, name());
        setProgress(
          stored
            ? mergeProgress(state.progress, { ...stored, operation: 'soh' })
            : null,
        );
      }
    } catch (err) {
      if (controller !== mine || err?.code === 'ERR_CANCELED') return;
      error.value = errorLine(err);
    } finally {
      if (controller === mine) loading.value = false;
    }
  }

  function handleWs(msg) {
    const run = sohRunMessage(msg);
    if (run) {
      if (run.name !== exp()) return;
      const { action, body } = run;
      // the next load tells whether the run checks this VM
      if (action === 'start' && !run.detailed) {
        running.value = true;
        return;
      }
      // ApplyApps follows a scoped start with a start that names no hosts
      if (
        action === 'start' &&
        !covered &&
        running.value &&
        !Array.isArray(body?.hosts)
      ) {
        return;
      }
      const next = sohAfterMessage(state, action, body);
      if (action === 'start' || action === 'progress') {
        running.value = true;
        if (next.progress) covered = progressCovers(next.progress, name());
      }
      state = {
        progress: next.progress ?? null,
        failure: next.failure ?? null,
      };
      progress.value = shown(state.progress);
      if (covered) failure.value = state.failure;
      if (RUN_ENDS.has(action)) {
        running.value = false;
        reload();
      }
      return;
    }
    const { type, name: resource, action } = msg?.resource ?? {};
    const changed =
      (type === 'experiment' &&
        resource === exp() &&
        ['start', 'stop'].includes(action)) ||
      (type === 'experiment/vm' &&
        resource === `${exp()}/${name()}` &&
        VM_ACTIONS.has(action));
    if (changed) reload();
  }

  const canTrigger = computed(() =>
    roleAllowed('experiments/trigger', 'create', exp()),
  );
  const runReason = computed(() =>
    runBlockedReason({
      detail: detail.value,
      canTrigger: canTrigger.value,
      pending: pending.value || running.value,
    }),
  );
  const canRun = computed(() => canTrigger.value && !runReason.value);

  // Runs the checks of this VM alone; the bar says the request is on its way
  // until the server answers, and a refusal is shown.
  async function run() {
    if (!canRun.value) return;
    const [e, v] = [exp(), name()];
    pending.value = true;
    failure.value = null;
    state = { ...state, failure: null };
    covered = true;
    setProgress(sendingProgress('soh'));
    try {
      await triggerSohVm(e, v);
      // else a message of the run came first, and it can be the last one
      if (isSending(state.progress)) {
        running.value = true;
        setProgress({ operation: 'soh', percent: 0, phase: '', hosts: [v] });
      }
    } catch (err) {
      if (isSending(state.progress)) setProgress(null);
      useErrorNotification(err);
    } finally {
      pending.value = false;
    }
  }

  watch([exp, name], () => {
    state = { progress: null, failure: null };
    progress.value = null;
    failure.value = null;
    detail.value = null;
    running.value = false;
    covered = true;
    reload();
  });

  watch(running, (on) => {
    stopPoll?.();
    stopPoll = on
      ? startPoll(reload, SOH_POLL_MS, {
          when: () => inForeground() && !loading.value,
        })
      : null;
  });

  onMounted(() => {
    addWsHandler(handleWs);
    stopReconnect = onWsReconnect(reload, { spread: true });
    reload();
  });

  onBeforeUnmount(() => {
    removeWsHandler(handleWs);
    stopReconnect?.();
    stopPoll?.();
    controller?.abort();
    controller = null;
  });

  return {
    detail,
    loading,
    error,
    progress,
    failure,
    pending,
    canRun,
    runReason,
    run,
    reload,
  };
}
