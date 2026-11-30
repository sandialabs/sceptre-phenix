<!-- The Recordings panel of the console top bar: the VNC recordings of the VM
     and its keyboard playback (see useVncRecordings.js). It starts and stops
     a keyboard and mouse recording (kb) and a screen recording (fb), plays a
     stopped keyboard recording back to the VM, stops the playback, opens a
     stopped screen recording in the viewer, and downloads or deletes a
     stopped recording. An action that the role or the VM state rules out is greyed
     out with the reason in its tooltip. -->
<script setup>
  import FileSaver from 'file-saver';
  import { computed, getCurrentInstance, ref, watch } from 'vue';

  import {
    deleteVncRecording,
    getVncRecording,
    playVncRecording,
    startVncRecording,
    stopVncPlayback,
    stopVncRecordings,
    vncRecordingURL,
  } from '@/api/vncRecordings.js';
  import { notPermittedReason } from '@/components/experiment/vmActions.js';
  import { usePhenixStore } from '@/store.js';
  import { bytesText } from '@/utils/bytes.js';
  import { useErrorNotification } from '@/utils/errorNotif';
  import { escapeHTML } from '@/utils/escapeHTML.js';
  import { saveURL } from '@/utils/experimentFiles.js';
  import { confirmOperation } from '@/utils/operations.js';
  import { roleAllowed } from '@/utils/rbac.js';

  const props = defineProps({
    experiment: { type: String, required: true },
    vm: { type: String, required: true },
    // the VM row of the pane, or null
    vmRow: { type: Object, default: null },
    // the recordings of the VM (see useVncRecordings.js)
    recordings: { type: Object, required: true },
    // the panel is open: it lists the recordings again
    open: { type: Boolean, default: false },
  });

  // opening a dialog: the page leaves full screen and closes the panels
  const emit = defineEmits(['dialog']);

  const buefy = getCurrentInstance()?.proxy?.$buefy;

  // the actions that wait for the server, by key
  const pending = ref([]);

  // Files up to this size download through a request, which shows the
  // server's error; larger ones through the browser's own download.
  const BLOB_DOWNLOAD_MAX_BYTES = 256 * 1024 * 1024;

  // The viewer holds the whole compressed file in memory; a larger screen
  // recording only downloads, for minimega's rfbplay.
  const VIEW_MAX_BYTES = 256 * 1024 * 1024;

  const TYPES = {
    kb: {
      name: 'Keyboard',
      record: 'Record keyboard',
      what: 'keyboard and mouse',
    },
    fb: { name: 'Screen', record: 'Record screen', what: 'screen' },
  };

  const can = (resource, verb, vm = props.vm) =>
    roleAllowed(resource, verb, `${props.experiment}/${vm}`);

  const listing = computed(() => props.recordings.listing.value);
  const listReason = computed(() =>
    can('vms/vnc-recordings', 'list')
      ? null
      : notPermittedReason('vms/vnc-recordings', 'list'),
  );

  const recordingsShown = computed(() =>
    (listing.value?.recordings ?? []).filter((r) => r.id),
  );
  const active = (type) =>
    (listing.value?.recordings ?? []).find(
      (r) => r.type === type && r.state === 'recording',
    ) ?? null;

  // why the VM cannot be recorded or played to now, or null
  const stateReason = computed(() => {
    if (listing.value && !listing.value.running) {
      return 'the experiment is not running';
    }
    if (!props.vmRow) return 'the VM has not loaded';
    if (props.vmRow.busy) return 'the VM is busy';
    const state = (props.vmRow.state ?? '').toUpperCase();
    if (!props.vmRow.running && state !== 'PAUSED') {
      return 'the VM is not running';
    }
    return null;
  });

  // Record or Stop for each type: the stop of a running recording needs
  // update, the start create and a running VM
  const typeButtons = computed(() =>
    ['kb', 'fb'].map((type) => {
      const running = active(type);
      const verb = running ? 'update' : 'create';
      const label = running
        ? `Stop ${TYPES[type].name.toLowerCase()} recording`
        : TYPES[type].record;
      let reason = null;
      if (!can('vms/vnc-recordings', verb)) {
        reason = notPermittedReason('vms/vnc-recordings', verb);
      } else if (!running && stateReason.value) {
        reason = `Cannot record: ${stateReason.value}`;
      }
      return {
        type,
        key: `${verb}:${type}`,
        label,
        running,
        icon: running ? 'stop' : 'circle-dot',
        tip:
          reason ??
          (running
            ? `Stop the ${TYPES[type].what} recording, which saves it`
            : `Record the ${TYPES[type].what} of the VM`),
        reason,
      };
    }),
  );

  const playback = computed(() => listing.value?.playback ?? null);
  const stopPlaybackReason = computed(() =>
    can('vms/vnc-playback', 'delete')
      ? null
      : notPermittedReason('vms/vnc-playback', 'delete'),
  );

  // why a stopped recording cannot be played to the VM now, or null
  function playReason(r) {
    if (!can('vms/vnc-playback', 'create')) {
      return notPermittedReason('vms/vnc-playback', 'create');
    }
    if (!can('vms/vnc-recordings', 'get')) {
      return notPermittedReason('vms/vnc-recordings', 'get');
    }
    if (stateReason.value) return `Cannot play: ${stateReason.value}`;
    if (playback.value) return 'Cannot play: a playback already runs';
    if (r.state !== 'stopped') return 'Cannot play: it still records';
    return null;
  }

  function getReason(r) {
    if (!can('vms/vnc-recordings', 'get')) {
      return notPermittedReason('vms/vnc-recordings', 'get');
    }
    if (r.state !== 'stopped') return 'Stop the recording first';
    return null;
  }

  function viewReason(r) {
    const reason = getReason(r);
    if (reason) return reason;
    if (r.size > VIEW_MAX_BYTES) {
      return `Too large to view in the browser (over ${bytesText(VIEW_MAX_BYTES)}): download it and play it with rfbplay`;
    }
    return null;
  }

  function deleteReason(r) {
    if (!can('vms/vnc-recordings', 'delete')) {
      return notPermittedReason('vms/vnc-recordings', 'delete');
    }
    if (r.state !== 'stopped') return 'Stop the recording first';
    return null;
  }

  const startText = (r) => {
    const date = new Date(r.start);
    return Number.isNaN(date.getTime()) ? r.id : date.toLocaleString();
  };

  const isPending = (key) => pending.value.includes(key);

  async function run(key, action) {
    if (isPending(key)) return;
    pending.value = [...pending.value, key];
    try {
      await action();
    } catch (err) {
      useErrorNotification(err);
    } finally {
      pending.value = pending.value.filter((other) => other !== key);
      await props.recordings.reload();
    }
  }

  const toast = (message) =>
    buefy?.toast.open({ message: escapeHTML(message), type: 'is-success' });

  function toggleType(button) {
    if (button.reason) return;
    run(button.key, async () => {
      if (button.running) {
        await stopVncRecordings(props.experiment, props.vm, button.type);
        toast(
          `Stopped the ${TYPES[button.type].what} recording of the ${props.vm} VM`,
        );
      } else {
        await startVncRecording(props.experiment, props.vm, button.type);
        toast(`Recording the ${TYPES[button.type].what} of the ${props.vm} VM`);
      }
    });
  }

  async function play(r) {
    if (playReason(r)) return;
    emit('dialog');
    const ok = await confirmOperation(buefy, {
      title: `Play a keyboard recording to the ${props.vm} VM`,
      message: escapeHTML(
        `This will type the keys and move the mouse of the recording of ${startText(r)} on the ${props.vm} VM, as they were recorded.`,
      ),
      confirmText: 'Play',
      noun: 'VM',
    });
    if (!ok) return;
    run(`play:${r.id}`, async () => {
      await playVncRecording(props.experiment, props.vm, r.id);
      toast(`Playing the recording to the ${props.vm} VM`);
    });
  }

  function stopPlayback() {
    if (stopPlaybackReason.value) return;
    run('stopPlayback', async () => {
      await stopVncPlayback(props.experiment, props.vm);
      toast(`Stopped the playback to the ${props.vm} VM`);
    });
  }

  // the viewer loads when it first opens: the console page does not need it
  async function view(r) {
    if (viewReason(r)) return;
    emit('dialog');
    try {
      const { default: VncRecordingPlayer } =
        await import('./VncRecordingPlayer.vue');
      buefy?.modal.open({
        component: VncRecordingPlayer,
        trapFocus: true,
        hasModalCard: true,
        props: { experiment: props.experiment, vm: props.vm, recording: r },
      });
    } catch (err) {
      useErrorNotification(err);
    }
  }

  function download(r) {
    if (getReason(r)) return;
    const name = `${props.vm}_${r.id}`;
    run(`download:${r.id}`, async () => {
      if (r.size >= 0 && r.size <= BLOB_DOWNLOAD_MAX_BYTES) {
        const { data } = await getVncRecording(
          props.experiment,
          props.vm,
          r.id,
        );
        FileSaver.saveAs(data, name);
      } else {
        saveURL(
          vncRecordingURL(
            props.experiment,
            props.vm,
            r.id,
            usePhenixStore().token,
          ),
          name,
        );
      }
    });
  }

  async function remove(r) {
    if (deleteReason(r)) return;
    emit('dialog');
    const ok = await confirmOperation(buefy, {
      title: `Delete a recording of the ${props.vm} VM`,
      message: escapeHTML(
        `This will delete the ${TYPES[r.type]?.what ?? r.type} recording of ${startText(r)} from every node. It cannot be undone.`,
      ),
      confirmText: 'Delete',
      type: 'is-danger',
      noun: 'recording',
    });
    if (!ok) return;
    run(`delete:${r.id}`, async () => {
      await deleteVncRecording(props.experiment, props.vm, r.id);
      toast(`Deleted the recording of the ${props.vm} VM`);
    });
  }

  watch(
    () => props.open,
    (open) => open && props.recordings.reload(),
  );
</script>

<template>
  <div class="vnc-recordings">
    <h2 class="vnc-panel-title">Recordings</h2>
    <p v-if="listReason" class="vnc-panel-note">{{ listReason }}</p>
    <template v-else>
      <div class="vnc-recordings-actions" role="group" aria-label="Record">
        <b-tooltip
          v-for="button in typeButtons"
          :key="button.type"
          :label="button.tip"
          type="is-dark"
          position="is-bottom"
          multilined>
          <b-button
            size="is-small"
            :class="[
              'vnc-recording-toggle',
              `vnc-recording-toggle-${button.type}`,
            ]"
            :type="button.running ? 'is-danger' : undefined"
            :icon-left="button.icon"
            :loading="isPending(button.key)"
            :aria-disabled="button.reason ? 'true' : undefined"
            @click="toggleType(button)">
            {{ button.label }}
          </b-button>
        </b-tooltip>
      </div>
      <p class="vnc-panel-note vnc-recordings-warning">
        Keyboard recordings keep every key typed in the console, passwords too.
      </p>
      <p v-if="playback" class="vnc-recordings-playback">
        <span>
          {{
            playback.state === 'paused'
              ? 'Playback of a keyboard recording paused'
              : 'Playing a keyboard recording'
          }}
          <template v-if="playback.remaining">
            ({{ playback.remaining }})
          </template>
        </span>
        <b-tooltip
          :label="stopPlaybackReason || 'Stop the playback to the VM'"
          type="is-dark"
          position="is-bottom"
          multilined>
          <b-button
            size="is-small"
            class="vnc-recordings-stop-playback"
            icon-left="stop"
            :loading="isPending('stopPlayback')"
            :aria-disabled="stopPlaybackReason ? 'true' : undefined"
            @click="stopPlayback">
            Stop playback
          </b-button>
        </b-tooltip>
      </p>
      <p v-if="listing === null" class="vnc-panel-note">
        {{
          recordings.failed.value
            ? 'Could not list the recordings.'
            : 'Loading…'
        }}
      </p>
      <p v-else-if="!recordingsShown.length" class="vnc-panel-note">
        The VM has no recordings.
      </p>
      <div v-else class="vnc-recordings-scroll">
        <table class="vnc-recordings-table">
          <thead>
            <tr>
              <th scope="col">Type</th>
              <th scope="col">Started</th>
              <th scope="col">Size</th>
              <th scope="col"><span class="is-sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in recordingsShown" :key="r.id" class="vnc-recording">
              <td class="vnc-recording-type">
                {{ TYPES[r.type]?.name ?? r.type }}
                <span
                  v-if="r.state === 'recording'"
                  class="tag is-danger vnc-recording-live">
                  Recording {{ r.elapsed }}
                </span>
              </td>
              <td class="vnc-recording-start">{{ startText(r) }}</td>
              <td class="vnc-recording-size">
                {{ r.state === 'recording' ? '–' : bytesText(r.size) }}
              </td>
              <td class="vnc-recording-actions">
                <b-tooltip
                  v-if="r.type === 'kb'"
                  :label="playReason(r) || 'Play the recording to the VM'"
                  type="is-dark"
                  position="is-left"
                  multilined>
                  <b-button
                    size="is-small"
                    class="vnc-recording-play"
                    icon-left="play"
                    :aria-label="`Play the recording of ${startText(r)}`"
                    :loading="isPending(`play:${r.id}`)"
                    :aria-disabled="playReason(r) ? 'true' : undefined"
                    @click="play(r)" />
                </b-tooltip>
                <b-tooltip
                  v-else
                  :label="viewReason(r) || 'View the screen recording'"
                  type="is-dark"
                  position="is-left"
                  multilined>
                  <b-button
                    size="is-small"
                    class="vnc-recording-view"
                    icon-left="tv"
                    :aria-label="`View the recording of ${startText(r)}`"
                    :aria-disabled="viewReason(r) ? 'true' : undefined"
                    @click="view(r)" />
                </b-tooltip>
                <b-tooltip
                  :label="getReason(r) || 'Download the recording'"
                  type="is-dark"
                  position="is-left"
                  multilined>
                  <b-button
                    size="is-small"
                    class="vnc-recording-download"
                    icon-left="download"
                    :aria-label="`Download the recording of ${startText(r)}`"
                    :loading="isPending(`download:${r.id}`)"
                    :aria-disabled="getReason(r) ? 'true' : undefined"
                    @click="download(r)" />
                </b-tooltip>
                <b-tooltip
                  :label="deleteReason(r) || 'Delete the recording'"
                  type="is-dark"
                  position="is-left"
                  multilined>
                  <b-button
                    size="is-small"
                    class="vnc-recording-delete"
                    icon-left="trash"
                    :aria-label="`Delete the recording of ${startText(r)}`"
                    :loading="isPending(`delete:${r.id}`)"
                    :aria-disabled="deleteReason(r) ? 'true' : undefined"
                    @click="remove(r)" />
                </b-tooltip>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </div>
</template>

<style scoped>
  .vnc-recordings-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem;
    margin-bottom: 0.5rem;
  }

  .vnc-recordings-warning {
    max-width: 26rem;
    font-size: 0.8rem;
  }

  .vnc-recordings-playback {
    display: flex;
    gap: 0.5rem;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 0.5rem;
    font-size: 0.85rem;
    overflow-wrap: anywhere;
  }

  .vnc-recordings-scroll {
    max-height: min(50vh, 18rem);
    overflow-y: auto;
  }

  .vnc-recordings-table {
    width: 100%;
    font-size: 0.8rem;
    border-collapse: collapse;
  }

  .vnc-recordings-table th {
    position: sticky;
    top: 0;
    padding: 0 0.6rem 0.25rem 0;
    font-weight: 700;
    color: #e5e7eb;
    text-align: left;
    white-space: nowrap;
    background: #2b3038;
    border-bottom: 1px solid #6b7280;
  }

  .vnc-recordings-table td {
    padding: 0.3rem 0.6rem 0.3rem 0;
    vertical-align: middle;
    white-space: nowrap;
    border-bottom: 1px solid #3b414b;
  }

  .vnc-recording-live {
    margin-left: 0.3rem;
  }

  .vnc-recordings-table .vnc-recording-actions {
    display: flex;
    gap: 0.25rem;
    justify-content: flex-end;
    padding-right: 0;
  }
</style>
