<!-- The dialog of the Recordings tab that uploads recordings: a drop area, the
     files with the state of each, and an optional VM to file them under. The
     tab keeps it mounted, so a batch goes on while the dialog is closed. -->
<script setup>
  import {
    computed,
    getCurrentInstance,
    nextTick,
    ref,
    shallowRef,
    useId,
    watch,
  } from 'vue';

  import { listVms } from '@/api/vms.js';
  import { notPermittedReason } from '@/components/experiment/vmActions.js';
  import { bytesText } from '@/utils/bytes.js';
  import { plural } from '@/utils/plural.js';
  import { roleAllowed } from '@/utils/rbac.js';
  import { sizeLimitText } from './recordings.js';
  import { useRecordingUploads } from './useRecordingUploads.js';

  const props = defineProps({
    experiment: { type: String, required: true },
    // the result of useExperimentRecordings
    list: { type: Object, required: true },
  });
  // progress: how much of the batch is sent, in percent, null when none runs
  const emit = defineEmits(['progress']);

  const STATUS = {
    ready: { text: 'Ready', type: null },
    uploading: { text: 'Uploading', type: 'is-info' },
    uploaded: { text: 'Uploaded', type: 'is-success' },
    refused: { text: 'Refused', type: 'is-danger' },
  };

  const uploads = useRecordingUploads(props.experiment, {
    list: props.list,
    buefy: getCurrentInstance().proxy.$buefy,
  });
  const uid = useId();
  const card = ref(null);
  // the files that the drop area gives
  const picked = shallowRef(null);
  // the names of the VMs that the user can pick
  const vms = ref([]);
  const vmsFailed = ref(false);

  const mayListVms = computed(() => roleAllowed('vms', 'list'));
  const readyCount = computed(
    () => uploads.rows.filter((row) => row.status === 'ready').length,
  );
  // whether the footer has the buttons of the form, and not only Close
  const isForm = computed(
    () => !uploads.uploading && (readyCount.value > 0 || !uploads.result),
  );
  const typesText = computed(() => {
    const { maxSizeMiB } = uploads;
    const limit = maxSizeMiB ? `, up to ${sizeLimitText(maxSizeMiB)} each` : '';
    return `(Valid file types are .kb and .fb${limit})`;
  });
  const footerText = computed(() => {
    const { uploading, result } = uploads;
    if (uploading) {
      return 'Closing this window does not stop the upload. The Upload button shows its progress.';
    }
    if (!result) return '';
    return `${result.uploaded} of ${plural(result.total, 'file')} uploaded.`;
  });

  // What the button at the end of a row does, or null for a row with none: a
  // file that is done, and a refused one until the form is back.
  function rowButton({ id, name, status }) {
    if (status === 'uploading') {
      return {
        label: `Cancel the upload of ${name}`,
        run: () => uploads.cancel(id),
      };
    }
    if (status === 'uploaded') return null;
    if (status === 'refused' && !isForm.value) return null;
    return {
      label: `Remove ${name} from the upload`,
      run: () => uploads.remove(id),
    };
  }

  const rows = computed(() =>
    uploads.rows.map((row) => ({ ...row, button: rowButton(row) })),
  );

  // Buefy clears its input when the value is null again, so that the same file
  // can be chosen a second time.
  watch(picked, async (files) => {
    if (!files) return;
    uploads.add(files);
    await nextTick();
    picked.value = null;
  });

  watch(
    () => (uploads.uploading ? uploads.percent : null),
    (percent) => emit('progress', percent),
  );

  async function loadVms() {
    if (!mayListVms.value) return;
    try {
      const { data } = await listVms(props.experiment);
      vms.value = (data?.vms ?? [])
        .filter((vm) => !vm.external)
        .map((vm) => vm.name)
        .sort();
      vmsFailed.value = false;
    } catch {
      vmsFailed.value = true;
    }
  }
  watch(
    () => uploads.open,
    (open) => open && loadVms(),
  );

  // Keeps the focus in the dialog when the button that has it goes away: to
  // the button of the next row, else the drop input, else the last button.
  watch([rows, isForm], async () => {
    // this runs before the dialog is drawn again
    const from = document.activeElement;
    if (!card.value?.contains(from)) return;
    const drawn = () => [...card.value.querySelectorAll('.upload-file')];
    const index = drawn().findIndex((row) => row.contains(from));
    await nextTick();
    if (from.isConnected || !uploads.open) return;

    const inRows = () =>
      drawn()
        .slice(index)
        .map((row) => row.querySelector('button'))
        .find(Boolean) ?? card.value.querySelector('input[type="file"]');
    const next =
      (index >= 0 && inRows()) ||
      card.value.querySelector('footer button:last-child');
    next.focus();
  });

  defineExpose({ open: () => (uploads.open = true) });
</script>

<template>
  <b-modal
    :model-value="uploads.open"
    has-modal-card
    trap-focus
    aria-role="dialog"
    aria-modal
    aria-label="Upload a Recording"
    close-button-aria-label="Close"
    @update:model-value="(on) => on || uploads.close()">
    <div ref="card" class="modal-card upload-card">
      <header class="modal-card-head">
        <h2 class="modal-card-title">Upload a Recording</h2>
      </header>
      <section class="modal-card-body">
        <b-upload
          v-if="!uploads.uploading"
          v-model="picked"
          multiple
          native
          drag-drop
          expanded>
          <div class="upload-drop" :class="{ 'is-compact': rows.length }">
            <b-icon
              icon="upload"
              :size="rows.length ? undefined : 'is-large'" />
            <span>Drop your recordings here or click to choose them</span>
            <span class="upload-small">{{ typesText }}</span>
          </div>
        </b-upload>

        <div v-if="!rows.length" class="upload-small">
          The files go to the <code>recordings/</code> folder of the experiment.
          An upload does not replace a file.
        </div>
        <!-- role="list": Safari drops a list's role along with its bullets. -->
        <ul
          v-else
          class="upload-files"
          role="list"
          aria-label="Files of this upload">
          <li v-for="row in rows" :key="row.id" class="upload-file">
            <div class="upload-line">
              <span class="upload-name">{{ row.name }}</span>
              <span class="upload-size">{{ bytesText(row.size) }}</span>
              <b-tag :type="STATUS[row.status].type">
                {{ STATUS[row.status].text }}
              </b-tag>
              <button
                v-if="row.button"
                type="button"
                class="delete is-medium"
                :aria-label="row.button.label"
                @click="row.button.run"></button>
            </div>
            <div v-if="row.problem || row.error" class="upload-small">
              {{ row.problem || row.error }}
            </div>
            <div v-else-if="row.saveAs !== row.name" class="upload-small">
              {{ row.status === 'uploaded' ? 'Saved as' : 'Saves as' }}
              <code>{{ row.saveAs }}</code>
            </div>
            <!-- not b-progress, which gives its label to a wrapper -->
            <div v-if="row.status === 'uploading'" class="upload-line">
              <progress
                class="progress is-small"
                max="100"
                :value="row.percent"
                :aria-label="`Upload of ${row.name}`"></progress>
              <span class="upload-percent">{{ row.percent }}%</span>
            </div>
          </li>
        </ul>

        <div>
          <label class="label" :for="`${uid}-vm`">VM (optional)</label>
          <b-select
            :id="`${uid}-vm`"
            :compat-fallthrough="false"
            :model-value="uploads.vm"
            :disabled="uploads.uploading || !mayListVms"
            :aria-describedby="uploads.uploading ? undefined : `${uid}-vm-help`"
            expanded
            @update:model-value="uploads.pickVm">
            <option value="">No VM: keep the file names</option>
            <option v-for="name in vms" :key="name" :value="name">
              {{ name }}
            </option>
          </b-select>
          <div
            v-if="!uploads.uploading"
            :id="`${uid}-vm-help`"
            class="upload-small upload-vm-help">
            <template v-if="!mayListVms">
              {{ notPermittedReason('vms', 'list') }}
            </template>
            <template v-else-if="vmsFailed">Could not list the VMs.</template>
            <template v-else-if="uploads.vm">
              phēnix saves each file as
              <code>{{ uploads.vm }}-&lt;upload time&gt;</code> and shows it
              under {{ uploads.vm }} in the list.
            </template>
            <template v-else>
              Pick a VM to show the files under it in the list. Without a VM,
              each file keeps its name.
            </template>
          </div>
        </div>
      </section>
      <footer class="modal-card-foot upload-foot">
        <div class="upload-small" role="status">{{ footerText }}</div>
        <div class="upload-buttons">
          <template v-if="isForm">
            <b-button @click="uploads.close()">Cancel</b-button>
            <b-button
              type="is-success"
              icon-left="upload"
              :disabled="!readyCount"
              @click="uploads.start()">
              {{
                readyCount ? `Upload ${plural(readyCount, 'file')}` : 'Upload'
              }}
            </b-button>
          </template>
          <b-button v-else @click="uploads.close()">Close</b-button>
        </div>
      </footer>
    </div>
  </b-modal>
</template>

<style scoped>
  .upload-card {
    width: 40rem;
  }

  .upload-card .modal-card-body {
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
  }

  .upload-card code {
    padding: 0;
    background: none;
    color: inherit;
    font-size: inherit;
  }

  .upload-drop {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.6rem;
    padding: 2.5rem 1.25rem;
    text-align: center;
  }

  .upload-drop.is-compact {
    gap: 0.3rem;
    padding: 0.75rem 1.25rem;
  }

  .upload-small {
    font-size: 0.875rem;
    line-height: 1.4;
  }

  .upload-files {
    margin: 0;
    border: 1px solid #b1b1b1;
    border-radius: 4px;
    list-style: none;
    columns: auto;
  }

  .upload-file {
    display: flex;
    flex-direction: column;
    gap: 0.4rem;
    margin: 0;
    padding: 0.6rem 0.75rem;
  }

  .upload-file + .upload-file {
    border-top: 1px solid #b1b1b1;
  }

  .upload-line {
    display: flex;
    align-items: center;
    gap: 0.6rem;
  }

  .upload-name {
    flex: 1 1 auto;
    font-family: monospace;
    overflow-wrap: anywhere;
  }

  .upload-size {
    font-size: 0.875rem;
    white-space: nowrap;
  }

  .upload-line .delete {
    flex: none;
  }

  /* Bulma's track is almost white, so an empty bar looks full. Firefox draws
     the track with the background of the element itself. */
  .upload-line .progress {
    flex: 1 1 auto;
    margin: 0;
    border: 1px solid #b1b1b1;
    background-color: #333;
  }

  .upload-line .progress::-webkit-progress-bar {
    background-color: #333;
  }

  /* the bar keeps its width while the number grows */
  .upload-percent {
    min-width: 2.75rem;
    font-size: 0.875rem;
    font-variant-numeric: tabular-nums;
    text-align: right;
  }

  .upload-vm-help {
    margin-top: 0.4rem;
  }

  .upload-foot {
    justify-content: space-between;
    gap: 0.75rem;
  }

  .upload-buttons {
    display: flex;
    flex: none;
  }
</style>
