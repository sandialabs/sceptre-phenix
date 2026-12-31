<!-- The dialog that replays a keyboard recording on the VMs that the user
     checks. It reads the recordings and the VMs of the experiment when it
     opens. A notice of the app tells how the start went on each VM. -->
<script setup>
  import { computed, getCurrentInstance, ref, shallowRef, watch } from 'vue';

  import { getExperimentFile } from '@/api/experimentFiles.js';
  import { listExperimentRecordings } from '@/api/recordings.js';
  import { listVms } from '@/api/vms.js';
  import { vmStateInfo } from '@/components/experiment/vmActions.js';
  import { errorLine } from '@/utils/operations.js';
  import { plural } from '@/utils/plural.js';
  import { roleAllowed } from '@/utils/rbac.js';
  import { keyboardSummary, summaryText } from './keyboardSummary.js';
  import { runRecordingJob } from './recordingJobs.js';
  import { isActiveRecording, isKeyboardFile } from './recordings.js';

  const props = defineProps({
    experiment: { type: String, required: true },
    // the path of the recording that is selected at the start
    path: { type: String, default: '' },
    // the names of the VMs that are checked at the start
    vms: { type: Array, default: () => [] },
  });
  const emit = defineEmits(['close']);

  // the largest file that is read for its length; the server shows no larger one
  const MAX_SUMMARY_BYTES = 10 * 1024 ** 2;

  const { $buefy } = getCurrentInstance().proxy;
  const loading = ref(true);
  const errors = ref([]);
  // the recordings to pick, the newest first
  const recordings = shallowRef([]);
  const vmRows = shallowRef([]);
  // the RecordingSupport of the server, null when it is not known
  const support = shallowRef(null);
  const selected = ref('');
  const lengthText = ref('');
  const filter = ref('');
  const checked = ref([]);
  const starting = ref(false);

  const unavailable = computed(() => support.value?.available === false);
  // the VMs that the filter shows, and the names of those that can replay
  const shown = computed(() => {
    const part = filter.value.trim().toLowerCase();
    return vmRows.value.filter((vm) => vm.name.toLowerCase().includes(part));
  });
  const pickable = computed(() =>
    shown.value.filter((vm) => !vm.disabled).map((vm) => vm.name),
  );
  const allChecked = computed(
    () =>
      pickable.value.length > 0 &&
      pickable.value.every((name) => checked.value.includes(name)),
  );
  // the VMs to replay on, in the order of the rows
  const targets = computed(() =>
    vmRows.value
      .map((vm) => vm.name)
      .filter((name) => checked.value.includes(name)),
  );
  const ready = computed(() => !!selected.value && targets.value.length > 0);

  // a recording with no known time has '' for `started`, so it comes last
  const byNewest = (a, b) =>
    b.started.localeCompare(a.started) || a.name.localeCompare(b.name);

  // why the VM cannot replay now, or null
  function blockedReason(vm, replaying) {
    const name = `${props.experiment}/${vm.name}`;
    if (!roleAllowed('vms/playback', 'create', name)) return 'not permitted';
    if (!vm.running) return 'not running';
    if (vm.busy) return 'busy';
    return replaying.has(vm.name) ? 'already replaying' : null;
  }

  function show(list, vms) {
    support.value = list.support ?? null;
    recordings.value = (list.recordings ?? [])
      .filter((row) => isKeyboardFile(row.path) && !isActiveRecording(row))
      .sort(byNewest);
    const first =
      recordings.value.find((row) => row.path === props.path) ??
      recordings.value[0];
    selected.value = first?.path ?? '';

    const replaying = new Set((list.playbacks ?? []).map(({ vm }) => vm));
    vmRows.value = vms
      .filter((vm) => !vm.external)
      .sort((a, b) => a.name.localeCompare(b.name))
      .map((vm) => {
        const reason = blockedReason(vm, replaying);
        return {
          name: vm.name,
          state: vmStateInfo(vm).label,
          note: reason ?? vm.host,
          disabled: !!reason || unavailable.value,
        };
      });
    checked.value = pickable.value.filter((name) => props.vms.includes(name));
  }

  async function load() {
    const [list, vms] = await Promise.allSettled([
      listExperimentRecordings(props.experiment),
      listVms(props.experiment),
    ]);
    errors.value = [
      ['recordings', list],
      ['VMs', vms],
    ]
      .filter(([, answer]) => answer.status === 'rejected')
      .map(
        ([what, { reason }]) =>
          `Could not load the ${what}: ${errorLine(reason)}`,
      );
    if (!errors.value.length) show(list.value.data, vms.value.data?.vms ?? []);
    loading.value = false;
  }
  load();

  watch(selected, async (path, _, onCleanup) => {
    lengthText.value = '';
    const { name, size } = recordings.value.find((row) => row.path === path);
    if (size > MAX_SUMMARY_BYTES) return;
    let current = true;
    onCleanup(() => (current = false));
    try {
      const { data } = await getExperimentFile(props.experiment, {
        name,
        path,
      });
      if (!current) return;
      const summary = keyboardSummary(data);
      if (summary) lengthText.value = summaryText(summary);
    } catch {
      // the dialog works without the length
    }
  });

  // checks the VMs that the filter shows, or unchecks them when all are checked
  function toggleShown() {
    const others = checked.value.filter(
      (name) => !pickable.value.includes(name),
    );
    checked.value = allChecked.value ? others : [...others, ...pickable.value];
  }

  async function start() {
    if (!ready.value || starting.value) return;
    starting.value = true;
    const done = await runRecordingJob($buefy, {
      experiment: props.experiment,
      action: 'replay',
      vms: targets.value,
      params: { path: selected.value },
    });
    starting.value = false;
    if (done) emit('close');
  }
</script>

<template>
  <form class="modal-card replay-card" @submit.prevent>
    <header class="modal-card-head">
      <h2 class="modal-card-title">Replay a keyboard recording</h2>
    </header>
    <section class="modal-card-body">
      <div v-if="loading" role="status">Loading…</div>
      <template v-else-if="errors.length">
        <div v-for="error in errors" :key="error" role="alert">
          {{ error }}
        </div>
      </template>
      <template v-else>
        <div
          v-if="unavailable"
          class="notification is-warning replay-warning replay-unavailable">
          <b-icon icon="exclamation-triangle" size="is-small" />
          <span>Cannot replay a recording: {{ support.reason }}</span>
        </div>

        <div v-if="recordings.length">
          <label class="label" for="replay-dialog-recording">Recording</label>
          <b-select
            id="replay-dialog-recording"
            v-model="selected"
            class="replay-recording"
            :compat-fallthrough="false"
            expanded>
            <option v-for="row in recordings" :key="row.path" :value="row.path">
              {{ row.name }}
            </option>
          </b-select>
          <div class="replay-length" role="status">{{ lengthText }}</div>
        </div>
        <div v-else>
          <span class="label">Recording</span>
          <div class="replay-no-recording">
            This experiment has no keyboard recording to replay.
          </div>
        </div>

        <div>
          <span id="replay-dialog-vms" class="label">Replay on</span>
          <div class="replay-tools">
            <input
              v-model="filter"
              class="input"
              type="text"
              aria-label="Filter the VMs"
              placeholder="Filter the VMs"
              autocomplete="off"
              spellcheck="false" />
            <b-button :disabled="!pickable.length" @click="toggleShown">
              {{ allChecked ? 'Clear all' : 'Select all' }}
            </b-button>
          </div>
          <!-- with each checkbox disabled, the keyboard scrolls the box itself -->
          <div
            class="replay-vms"
            role="group"
            aria-labelledby="replay-dialog-vms"
            :tabindex="pickable.length ? undefined : 0">
            <b-checkbox
              v-for="vm in shown"
              :key="vm.name"
              v-model="checked"
              class="replay-vm"
              :native-value="vm.name"
              :disabled="vm.disabled">
              <b>{{ vm.name }}</b>
              <span>{{ vm.state }}</span>
              <span>{{ vm.note }}</span>
            </b-checkbox>
            <div v-if="!shown.length" class="replay-no-vm">
              {{
                vmRows.length
                  ? 'No VM matches the filter.'
                  : 'There is no VM to replay on.'
              }}
            </div>
          </div>
        </div>
      </template>

      <div class="notification is-warning replay-warning">
        <b-icon icon="exclamation-triangle" size="is-small" />
        <span>
          phēnix types the recorded input into each VM. Each VM needs a US
          keyboard layout and the screen layout of the recording.
        </span>
      </div>
    </section>
    <footer class="modal-card-foot buttons is-right">
      <b-button @click="emit('close')">Cancel</b-button>
      <b-button
        type="is-success"
        icon-left="forward"
        :disabled="!ready"
        :loading="starting"
        @click="start">
        {{ ready ? `Replay on ${plural(targets.length, 'VM')}` : 'Replay' }}
      </b-button>
    </footer>
  </form>
</template>

<style scoped>
  .replay-card {
    width: 36rem;
    max-width: 100%;
  }

  .replay-card .modal-card-body {
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
  }

  .replay-recording :deep(select) {
    font-family: monospace;
  }

  /* keeps its line while it is empty, so that nothing below it moves */
  .replay-length {
    min-height: 1.4em;
    margin-top: 0.5rem;
    font-size: 0.875rem;
    line-height: 1.4;
  }

  .replay-tools {
    display: flex;
    gap: 0.5rem;
    margin-bottom: 0.4rem;
  }

  .replay-vms {
    max-height: 14rem;
    overflow-y: auto;
    overscroll-behavior: contain;
    border: 1px solid #b1b1b1;
    border-radius: 4px;
  }

  .replay-vms .replay-vm.checkbox {
    display: flex;
    margin: 0;
    padding: 0.5rem 0.75rem;
  }

  .replay-vms .replay-vm + .replay-vm {
    border-top: 1px solid #b1b1b1;
  }

  .replay-vm :deep(.control-label) {
    display: grid;
    flex: 1 1 auto;
    grid-template-columns: minmax(0, 1fr) 7rem minmax(0, 1fr);
    gap: 0.75rem;
    overflow-wrap: anywhere;
  }

  /* a VM that cannot replay: its box faded, its reason readable */
  .replay-vms .replay-vm.checkbox[disabled] {
    opacity: 1;
    color: #e6e6e6;
  }

  .replay-vm[disabled] :deep(.check) {
    opacity: 0.5;
  }

  .replay-no-vm {
    padding: 0.5rem 0.75rem;
  }

  .replay-card .replay-warning {
    display: flex;
    gap: 0.6rem;
    margin: 0;
    padding: 0.75rem 0.9rem;
    font-size: 0.875rem;
    line-height: 1.45;
  }

  .replay-warning .icon {
    flex: none;
    margin-top: 0.15rem;
  }
</style>
