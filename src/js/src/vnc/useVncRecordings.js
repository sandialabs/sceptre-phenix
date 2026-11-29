// The VNC recordings of one console pane's VM and its keyboard playback, for
// the recording tag of the top bar and the Recordings panel. It lists them
// (GET vnc/recordings) when the pane opens, on each recording event of the
// VM and change of the VM on the event stream, after a reconnect, and every
// RESOURCES.vncRecordings.pollMs while minimega records or plays: a VM whose
// QEMU exits ends its recordings without an event of its own. A role that
// may not list them gets nothing, and no request is sent.
import { computed, getCurrentScope, onScopeDispose, shallowRef } from 'vue';

import { listVncRecordings } from '@/api/vncRecordings.js';
import { RESOURCES } from '@/utils/freshness.js';
import { roleAllowed } from '@/utils/rbac.js';
import {
  addWsHandler,
  onWsReconnect,
  removeWsHandler,
} from '@/utils/websocket';

/** The websocket resource type of a change to a VM's recordings. */
export const VNC_RECORDING_EVENT = 'experiment/vm/vnc-recording';

/**
 * @param {string} experiment
 * @param {string} name the VM
 * @returns {{ listing: import('vue').ShallowRef<object|null>,
 *   failed: import('vue').ShallowRef<boolean>,
 *   recording: import('vue').ComputedRef<string[]>,
 *   reload: () => Promise<void>, dispose: () => void }}
 */
export function useVncRecordings(experiment, name) {
  const listing = shallowRef(null);
  const failed = shallowRef(false);
  const allowed = () =>
    roleAllowed('vms/vnc-recordings', 'list', `${experiment}/${name}`);

  let generation = 0;
  let disposed = false;
  let timer = null;

  // the types that minimega records now, kb before fb
  const recording = computed(() =>
    ['kb', 'fb'].filter((type) =>
      (listing.value?.recordings ?? []).some(
        (r) => r.type === type && r.state === 'recording',
      ),
    ),
  );

  const busy = () =>
    recording.value.length > 0 || Boolean(listing.value?.playback);

  function schedule() {
    clearTimeout(timer);
    timer = null;
    if (!disposed && busy()) {
      timer = setTimeout(reload, RESOURCES.vncRecordings.pollMs);
    }
  }

  async function reload() {
    if (disposed || !allowed()) return;
    const mine = ++generation;
    try {
      const { data } = await listVncRecordings(experiment, name);
      if (mine !== generation || disposed) return;
      listing.value = data;
      failed.value = false;
    } catch (err) {
      if (mine !== generation || disposed) return;
      failed.value = true;
      if (err?.response?.status === 404) listing.value = null;
      else console.warn(`failed to list the VNC recordings of ${name}`, err);
    } finally {
      if (mine === generation) schedule();
    }
  }

  function handleWsMessage(msg) {
    const resource = msg?.resource;
    if (resource?.name !== `${experiment}/${name}`) return;
    if (
      resource.type === VNC_RECORDING_EVENT ||
      resource.type === 'experiment/vm'
    ) {
      reload();
    }
  }

  addWsHandler(handleWsMessage);
  const stopReconnect = onWsReconnect(reload);
  reload();

  function dispose() {
    if (disposed) return;
    disposed = true;
    generation += 1;
    clearTimeout(timer);
    removeWsHandler(handleWsMessage);
    stopReconnect();
  }

  if (getCurrentScope()) onScopeDispose(dispose);

  return { listing, failed, recording, reload, dispose };
}
