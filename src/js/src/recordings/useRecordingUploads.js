// The uploads of recordings to one experiment, for the dialog and the Upload
// button of its Recordings tab.
import {
  computed,
  markRaw,
  onBeforeUnmount,
  reactive,
  ref,
  shallowRef,
} from 'vue';

import { uploadRecording } from '@/api/recordings.js';
import { notPermittedReason } from '@/components/experiment/vmActions.js';
import { usePhenixStore } from '@/store.js';
import { errorLine, notifyOutcome } from '@/utils/operations.js';
import { FILE_EXISTS, tooLargeText, uploadPlan } from './uploadNames.js';

// the bytes of the files together: their size, or what is sent of them
const sum = (files, key) => files.reduce((total, file) => total + file[key], 0);

// Whether a file starts as a gzip file does. A file that the browser cannot
// read, such as a folder, does not.
async function startsAsGzip(file) {
  try {
    const head = new Uint8Array(await file.slice(0, 2).arrayBuffer());
    return head[0] === 0x1f && head[1] === 0x8b;
  } catch {
    return false;
  }
}

// why the server refused a file
function refusedText(err, maxSizeMiB) {
  switch (err.response?.status) {
    case 403:
      return notPermittedReason('experiments/files', 'create');
    case 409:
      return FILE_EXISTS;
    case 413:
      return maxSizeMiB > 0
        ? tooLargeText(maxSizeMiB)
        : 'The file is larger than the limit of the server.';
    default:
      return errorLine(err);
  }
}

/**
 * The files that a user chose to upload, and the batch that sends them one
 * after the other. Call it in the setup of the dialog, which lives as long as
 * the tab, so a batch goes on while the dialog is closed. A batch also goes on
 * after the tab is gone, and then tells its result in a notification. Once
 * another user or nobody is signed in, it sends no more files and tells nothing.
 *
 * @param {string} experiment
 * @param {object} options
 * @param {object} options.list the result of useExperimentRecordings
 * @param {object} options.buefy
 */
export function useRecordingUploads(experiment, { list, buefy }) {
  const open = ref(false);
  // the VM to file the recordings under, '' for none
  const vm = ref('');
  // { id, file, name, size, gzip, status, sent, percent, savedAs, error };
  // status: ready, uploading, uploaded, or refused by the server
  const entries = ref([]);
  // the time in the names that the dialog shows before the upload
  const time = shallowRef(new Date());
  // while a batch runs, what uploadPlan gave for each of its files, by id
  const batch = shallowRef(null);
  // { uploaded, total } of the last batch, null once the user changes the form
  const result = ref(null);

  let lastId = 0;
  // counts how many times the form was emptied
  let forms = 0;
  // the request that runs: { id, controller }
  let request = null;
  let gone = false;

  const taken = computed(
    () =>
      new Set([
        ...list.recordings
          .filter((row) => row.path === `recordings/${row.name}`)
          .map((row) => row.name),
        // the list may not have these yet
        ...entries.value.map((entry) => entry.savedAs).filter(Boolean),
      ]),
  );

  // what becomes of each file that is not in the batch, by id
  const plan = computed(() => {
    const ready = entries.value.filter(
      (entry) => entry.status === 'ready' && !batch.value?.has(entry.id),
    );
    const plans = uploadPlan(ready, {
      vm: vm.value,
      time: time.value,
      taken: taken.value,
      maxSizeMiB: list.maxSizeMiB,
    });
    return new Map(ready.map(({ id }, i) => [id, plans[i]]));
  });

  // the entries as the dialog shows them, each with its `saveAs` and `problem`
  const rows = computed(() =>
    entries.value.map((entry) => {
      const { saveAs = entry.savedAs, problem = '' } =
        batch.value?.get(entry.id) ?? plan.value.get(entry.id) ?? {};
      return {
        ...entry,
        saveAs,
        problem,
        status: problem ? 'refused' : entry.status,
      };
    }),
  );

  // the bytes sent of the files of the batch over their size
  const percent = computed(() => {
    const files = entries.value.filter(
      ({ id }) => batch.value?.get(id)?.problem === '',
    );
    const total = sum(files, 'size');
    return total ? Math.round((sum(files, 'sent') / total) * 100) : 0;
  });

  function reset() {
    entries.value = [];
    vm.value = '';
    result.value = null;
    forms += 1;
  }

  // Adds files to the form, once the first bytes of each .fb file are read.
  async function add(files) {
    const form = forms;
    const added = await Promise.all(
      [...files].map(async (file) => ({
        id: ++lastId,
        file: markRaw(file),
        name: file.name,
        size: file.size,
        gzip: file.name.endsWith('.fb') ? await startsAsGzip(file) : null,
        status: 'ready',
        sent: 0,
        percent: 0,
        savedAs: null,
        error: '',
      })),
    );
    // the user closed the dialog meanwhile
    if (form !== forms) return;
    entries.value.push(...added);
    time.value = new Date();
    result.value = null;
  }

  function pickVm(name) {
    vm.value = name;
    time.value = new Date();
    result.value = null;
  }

  const find = (id) => entries.value.find((entry) => entry.id === id);
  const drop = (id) => {
    entries.value = entries.value.filter((entry) => entry.id !== id);
  };

  // Takes a file that is not being sent off the list. The batch skips it.
  function remove(id) {
    if (find(id)?.status !== 'uploading') drop(id);
  }

  // Stops the request that sends a file, and takes the file off the list.
  function cancel(id) {
    if (request?.id !== id) return;
    request.controller.abort();
    drop(id);
  }

  // Sends one file of the batch, unless the user removed it.
  async function send(id, saveAs) {
    const entry = find(id);
    if (!entry) return;
    const controller = new AbortController();
    request = { id, controller };
    entry.status = 'uploading';
    try {
      await uploadRecording(experiment, entry.file, saveAs, {
        signal: controller.signal,
        // counts the bytes of the request, a few more than those of the file
        onUploadProgress: ({ loaded, total }) => {
          const part = Math.min(1, loaded / (total || entry.size || 1));
          entry.sent = part * entry.size;
          entry.percent = Math.round(part * 100);
        },
      });
      Object.assign(entry, { status: 'uploaded', savedAs: saveAs });
      list.reload();
    } catch (err) {
      if (err.code === 'ERR_CANCELED') return;
      const error = refusedText(err, list.maxSizeMiB);
      Object.assign(entry, { status: 'refused', error });
      if (err.response?.status === 409) list.reload();
    } finally {
      entry.sent = entry.size;
      request = null;
    }
  }

  // Sends the files with no problem, one after the other, under names with
  // the time of this call.
  async function start() {
    if (batch.value) return;
    time.value = new Date();
    const plans = plan.value;
    const toSend = [...plans].filter(([, { problem }]) => !problem);
    if (!toSend.length) return;

    result.value = null;
    batch.value = plans;
    const store = usePhenixStore();
    const user = store.username;
    for (const [id, { saveAs }] of toSend) {
      await send(id, saveAs);
      // the files that wait must not go out as another user or as nobody
      if (store.username !== user) return;
    }
    finish();
  }

  // Tells the result of the batch: in the dialog, or in a notification when
  // it does not show.
  function finish() {
    const items = rows.value
      .filter((row) => batch.value.has(row.id))
      .map(({ name, status, problem, error }) => ({
        name,
        status: status === 'uploaded' ? 'succeeded' : 'failed',
        error: problem || error || null,
        retryable: false,
      }));
    batch.value = null;
    if (open.value && !gone) {
      const uploaded = items.filter((item) => item.status === 'succeeded');
      result.value = items.length
        ? { uploaded: uploaded.length, total: items.length }
        : null;
      return;
    }
    reset();
    notifyOutcome(buefy, { verbPast: 'Uploaded', noun: 'file', items });
  }

  // Closes the dialog. The files of a batch that runs stay.
  function close() {
    open.value = false;
    if (!batch.value) reset();
  }

  onBeforeUnmount(() => {
    gone = true;
  });

  return reactive({
    open,
    vm,
    rows,
    uploading: computed(() => batch.value !== null),
    percent,
    result,
    maxSizeMiB: computed(() => list.maxSizeMiB),
    add,
    pickVm,
    remove,
    cancel,
    start,
    close,
  });
}
