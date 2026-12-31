<template>
  <div class="experiment-recordings">
    <b-notification
      v-if="running && list.support?.available === false"
      class="recordings-unavailable"
      type="is-warning"
      :closable="false"
      role="status">
      {{ unavailableText }}
    </b-notification>

    <div class="recordings-bar">
      <div class="recordings-buttons">
        <b-tooltip
          :label="uploadReason ?? ''"
          :active="!!uploadReason"
          type="is-dark"
          position="is-left"
          multilined>
          <b-button
            type="is-light"
            icon-left="upload"
            :loading="!!pending.upload"
            :aria-describedby="
              uploadReason ? 'recordings-upload-reason' : undefined
            "
            :aria-disabled="uploadReason ? 'true' : undefined"
            @click="uploadReason || openUpload()">
            {{
              uploadPercent === null ? 'Upload' : `Uploading ${uploadPercent}%`
            }}
          </b-button>
          <span
            v-if="uploadReason"
            id="recordings-upload-reason"
            class="is-sr-only">
            {{ uploadReason }}
          </span>
        </b-tooltip>
        <div v-if="running" class="recordings-bulk">
          <b-tooltip
            v-for="action in bulkActions"
            :key="action.name"
            :label="action.reason ?? ''"
            :active="!!action.reason"
            type="is-dark"
            position="is-left"
            multilined>
            <b-button
              :type="action.type"
              :icon-left="action.icon"
              :loading="bulk === action.name"
              :aria-describedby="
                action.reason ? `recordings-${action.name}-reason` : undefined
              "
              :aria-disabled="action.reason ? 'true' : undefined"
              @click="runBulk(action)">
              {{ action.text }}
            </b-button>
            <span
              v-if="action.reason"
              :id="`recordings-${action.name}-reason`"
              class="is-sr-only">
              {{ action.reason }}
            </span>
          </b-tooltip>
        </div>
      </div>
    </div>

    <component
      :is="uploadModal"
      v-if="uploadModal"
      ref="uploadDialog"
      :experiment="experiment"
      :list="list"
      @progress="(percent) => (uploadPercent = percent)" />

    <p v-if="list.error" class="help is-danger recordings-error" role="alert">
      Could not read the recordings: {{ list.error }}
    </p>

    <div
      v-if="running && list.playbacks.length"
      class="recording-replays"
      role="group"
      aria-labelledby="recording-replays-title">
      <b id="recording-replays-title">Replays</b>
      <b-icon icon="forward" size="is-small" />
      <div
        v-for="playbacks in replays"
        :key="playbacks[0].path"
        class="recording-replay-file">
        <span class="is-family-monospace">
          {{ playbackName(playbacks[0]) }}
        </span>
        <span
          v-for="playback in playbacks"
          :key="playback.vm"
          class="recording-replay">
          <b>{{ playback.vm }}</b>
          <span class="recording-replay-time">{{ replayTime(playback) }}</span>
          <b-tooltip
            v-for="action in replayActions(playback)"
            :key="action.name"
            :label="action.reason ?? action.label"
            type="is-dark"
            :multilined="!!action.reason">
            <b-button
              size="is-small"
              :type="action.type"
              :icon-left="action.icon"
              :loading="!!pending[action.id]"
              :aria-label="action.label"
              :aria-describedby="
                action.reason
                  ? `replay-${playback.vm}-${action.name}-reason`
                  : undefined
              "
              :aria-disabled="action.reason ? 'true' : undefined"
              @click="action.reason || action.run()" />
            <span
              v-if="action.reason"
              :id="`replay-${playback.vm}-${action.name}-reason`"
              class="is-sr-only">
              {{ action.reason }}
            </span>
          </b-tooltip>
        </span>
      </div>
    </div>

    <b-table :data="rows" custom-row-key="key">
      <template #empty>
        <section class="section">
          <div class="content has-text-white has-text-centered">
            {{ emptyText }}
          </div>
        </section>
      </template>
      <b-table-column field="vm" label="VM" v-slot="props">
        <b v-if="props.row.vm">{{ props.row.vm }}</b>
        <template v-else>
          <span aria-hidden="true">—</span><span class="is-sr-only">None</span>
        </template>
      </b-table-column>
      <b-table-column field="type" label="Type" v-slot="props">
        {{ typeText(props.row.type) }}
      </b-table-column>
      <b-table-column field="name" label="File" v-slot="props">
        <span class="is-family-monospace">{{ props.row.name }}</span>
      </b-table-column>
      <b-table-column field="state" label="Status" v-slot="props">
        <b-tag :type="statusType(props.row)">{{ statusText(props.row) }}</b-tag>
      </b-table-column>
      <b-table-column field="started" label="Started" v-slot="props">
        <time-with-age v-if="props.row.started" :time="props.row.started" />
        <template v-else>
          <span aria-hidden="true">—</span><span class="is-sr-only">None</span>
        </template>
      </b-table-column>
      <b-table-column
        field="duration"
        label="Duration"
        cell-class="recording-duration nowrap-cell"
        numeric
        v-slot="props">
        <template v-if="durationText(props.row)">
          {{ durationText(props.row) }}
        </template>
        <template v-else>
          <span aria-hidden="true">—</span
          ><span class="is-sr-only">Unknown</span>
        </template>
      </b-table-column>
      <b-table-column
        field="size"
        label="Size"
        cell-class="nowrap-cell"
        numeric
        v-slot="props">
        {{ props.row.size == null ? '' : bytesText(props.row.size) }}
      </b-table-column>
      <b-table-column
        field="actions"
        label="Actions"
        cell-class="nowrap-cell"
        v-slot="props">
        <div class="recording-actions">
          <b-tooltip
            v-for="action in rowActions(props.row)"
            :key="action.name"
            :class="`recording-action-${action.column}`"
            :label="action.reason ?? ''"
            :active="!!action.reason"
            type="is-dark"
            position="is-left"
            multilined>
            <b-button
              size="is-small"
              :type="action.type"
              :icon-left="action.icon"
              :loading="!!pending[action.id]"
              :aria-label="`${action.text} ${props.row.name}`"
              :aria-describedby="
                action.reason
                  ? `recording-${props.index}-${action.name}-reason`
                  : undefined
              "
              :aria-disabled="action.reason ? 'true' : undefined"
              v-bind="action.link"
              @click="action.reason || action.run?.()">
              {{ action.text }}
            </b-button>
            <span
              v-if="action.reason"
              :id="`recording-${props.index}-${action.name}-reason`"
              class="is-sr-only">
              {{ action.reason }}
            </span>
          </b-tooltip>
        </div>
      </b-table-column>
    </b-table>
  </div>
</template>

<script>
  import FileSaver from 'file-saver';
  import { groupBy } from 'lodash-es';
  import { markRaw } from 'vue';

  import TimeWithAge from '@/components/TimeWithAge.vue';
  import * as experimentFilesApi from '@/api/experimentFiles.js';
  import * as recordingsApi from '@/api/recordings.js';
  import { listVms } from '@/api/vms.js';
  import { loadReplayModal, loadUploadModal } from '@/recordings/dialogs.js';
  import { runRecordingJob } from '@/recordings/recordingJobs.js';
  import {
    clockText,
    elapsedAt,
    isActiveRecording,
    isKeyboardFile,
    isScreenFile,
    playbackName,
    playerHref,
    remainingAt,
    sizeLimitText,
    statusText,
    statusType,
    typeText,
  } from '@/recordings/recordings.js';
  import { usePhenixStore } from '@/store.js';
  import { bytesText } from '@/utils/bytes.js';
  import { useErrorNotification } from '@/utils/errorNotif.js';
  import { escapeHTML } from '@/utils/escapeHTML.js';
  import {
    downloadsAsBlob,
    experimentFileURL,
    saveURL,
  } from '@/utils/experimentFiles.js';
  import { confirmOperation } from '@/utils/operations.js';
  import { namedList, plural, upperFirst } from '@/utils/plural.js';
  import { roleAllowed } from '@/utils/rbac.js';
  import { useCountdownClock } from './delayCountdown.js';
  import { notPermittedReason } from './vmActions.js';

  // how long a download the browser takes over keeps its button spinning
  const LINK_DOWNLOAD_SPIN_MS = 1500;

  // "the web VM", "12 VMs"
  const vmsText = (vms) =>
    vms.length === 1 ? namedList(vms, 'VM') : plural(vms.length, 'VM');

  // the VMs of the rows, each one time
  const vmsOf = (rows) => [...new Set(rows.map((row) => row.vm))];

  // whether the time of a row counts up: minimega gives it while it records
  const hasLiveTime = (row) =>
    row.state === 'recording' && row.elapsedSeconds != null;

  // why minimega cannot pause a recording, after what that rules out, or null
  const pauseBlocked = (what, support) =>
    support?.pause === false ? `Cannot ${what}: ${support.pauseReason}` : null;

  // The Recordings tab of the running and the stopped experiment page: the VNC
  // recordings of the experiment with the actions on them, the upload of more,
  // and, while it runs, the replays and the buttons that act on all VMs. The
  // page owns the list (see useExperimentRecordings); this tab reads it again
  // after each change.
  export default {
    name: 'ExperimentRecordingsTab',
    components: { TimeWithAge },
    props: {
      experiment: { type: String, required: true },
      // whether the experiment runs
      running: { type: Boolean, default: false },
      // the result of useExperimentRecordings
      list: { type: Object, required: true },
    },
    setup(props) {
      return {
        clock: useCountdownClock(
          () =>
            props.list.playbacks.some(
              (p) => !p.paused && p.remainingSeconds != null,
            ) || props.list.recordings.some(hasLiveTime),
        ),
        bytesText,
        playbackName,
        statusText,
        statusType,
        typeText,
      };
    },
    data() {
      return {
        // the name of the bulk action at work, or null
        bulk: null,
        // the ids of the other actions that wait for the server
        pending: {},
        // whether a dialog opens, which first loads its code
        opening: false,
        // the component of the upload dialog, null until the user opens it; it
        // then stays, with the upload that runs
        uploadModal: null,
        // how much of the upload is sent, null when none runs
        uploadPercent: null,
      };
    },
    beforeUnmount() {
      this.left = true;
    },
    computed: {
      unavailableText() {
        const reason = upperFirst(this.list.support.reason.replace(/\.$/, ''));
        return `VNC recordings are not available. ${reason}.`;
      },

      emptyText() {
        if (!this.list.loaded) return 'Loading recordings…';
        if (this.list.readAt === null) {
          return 'The list of recordings is not available';
        }
        return 'This experiment has no recordings';
      },

      uploadReason() {
        return roleAllowed('experiments/files', 'create', this.experiment)
          ? null
          : notPermittedReason('experiments/files', 'create');
      },

      // why no recording can be replayed, or null
      replayReason() {
        const { support } = this.list;
        if (!roleAllowed('vms/playback', 'create')) {
          return notPermittedReason('vms/playback', 'create');
        }
        if (!roleAllowed('experiments/files', 'get', this.experiment)) {
          return notPermittedReason('experiments/files', 'get');
        }
        if (!roleAllowed('vms', 'list')) {
          return notPermittedReason('vms', 'list');
        }
        return support?.available === false
          ? `Cannot replay a recording: ${support.reason}`
          : null;
      },

      // the rows, each with a key of its own, so that a new first row does not
      // turn a button with the focus into that of another recording
      rows() {
        return this.list.recordings.map((row) => ({
          ...row,
          key: `${row.vm}/${row.type}/${row.path || row.name}`,
        }));
      },

      // the replays of each file
      replays() {
        return Object.values(groupBy(this.list.playbacks, 'path'));
      },

      // the actions on all VMs; one with a `reason` cannot be taken now
      bulkActions() {
        const { support } = this.list;
        return [
          {
            name: 'record',
            text: 'Record all VMs',
            icon: 'video',
            type: 'is-info',
            reason: this.recordReason(),
            run: this.recordAll,
          },
          {
            name: 'pause',
            text: 'Pause all',
            icon: 'circle-pause',
            type: 'is-light',
            reason:
              this.changeReason(
                'update',
                ['recording'],
                'Cannot pause all: no recording is running',
              ) ?? pauseBlocked('pause all', support),
            run: () =>
              this.runJob(
                'pauseRecording',
                vmsOf(this.rowsToChange('update', ['recording'])),
              ),
          },
          {
            name: 'resume',
            text: 'Resume all',
            icon: 'video',
            type: 'is-light',
            reason:
              this.changeReason(
                'update',
                ['paused'],
                'Cannot resume all: no recording is paused',
              ) ?? pauseBlocked('resume all', support),
            run: () =>
              this.runJob(
                'resumeRecording',
                vmsOf(this.rowsToChange('update', ['paused'])),
              ),
          },
          {
            name: 'stop',
            text: 'Stop all',
            icon: 'video-slash',
            type: 'is-danger',
            reason: this.changeReason(
              'delete',
              ['recording', 'paused'],
              'Cannot stop all: no VM is being recorded',
            ),
            run: this.stopAll,
          },
        ];
      },
    },
    methods: {
      // whether the role may take the verb on the recordings of a VM
      mayChange(verb, vm) {
        return roleAllowed('vms/recordings', verb, `${this.experiment}/${vm}`);
      },

      // the rows in one of the states, of the VMs that the role may change
      rowsToChange(verb, states) {
        return this.list.recordings.filter(
          (row) => states.includes(row.state) && this.mayChange(verb, row.vm),
        );
      },

      // Why all the rows in the states cannot be changed, or null: `none` when
      // there are none, or the permission when the role may change none of them.
      changeReason(verb, states, none) {
        const denied = notPermittedReason('vms/recordings', verb);
        if (!roleAllowed('vms/recordings', verb)) return denied;
        if (!this.list.recordings.some((row) => states.includes(row.state))) {
          return none;
        }
        return this.rowsToChange(verb, states).length ? null : denied;
      },

      recordReason() {
        const { support } = this.list;
        if (!roleAllowed('vms', 'list')) {
          return notPermittedReason('vms', 'list');
        }
        if (!roleAllowed('vms/recordings', 'create')) {
          return notPermittedReason('vms/recordings', 'create');
        }
        return support?.available === false
          ? `Cannot record: ${support.reason}`
          : null;
      },

      // takes one bulk action at a time, its button spinning meanwhile
      async runBulk(action) {
        if (action.reason || this.bulk) return;
        this.bulk = action.name;
        try {
          await action.run();
        } finally {
          this.bulk = null;
        }
      },

      // takes a recording action on the VMs in one job
      runJob(action, vms) {
        return runRecordingJob(this.$buefy, {
          experiment: this.experiment,
          action,
          vms,
          onDone: () => this.list.reload(),
        });
      },

      // Asks, then records each running VM that the role may record and that
      // records nothing. The list can miss such a VM, so it reads the VMs.
      async recordAll() {
        let listed;
        try {
          listed = (await listVms(this.experiment)).data?.vms ?? [];
        } catch (err) {
          useErrorNotification(err);
          return;
        }
        // no dialog over the page that shows now
        if (this.left) return;

        const active = vmsOf(this.list.recordings.filter(isActiveRecording));
        const vms = listed
          .filter((vm) => vm.running && !vm.busy && !vm.external)
          .map((vm) => vm.name)
          .filter((vm) => !active.includes(vm) && this.mayChange('create', vm));
        if (!vms.length) {
          this.$buefy.dialog.alert({
            title: 'No Action',
            message:
              'There is no VM to record. phēnix records the running VMs that ' +
              'your role may record and that it does not record yet.',
            confirmText: 'OK',
          });
          return;
        }

        const sure = await confirmOperation(this.$buefy, {
          title: `Record ${vmsText(vms)}`,
          message:
            'This records the screen and the keyboard of ' +
            `${escapeHTML(vmsText(vms))} until you stop the recordings.` +
            this.sizeLimitNote(),
          confirmText: 'Record',
          type: 'is-info',
          noun: 'VM',
        });
        if (sure) await this.runJob('record', vms);
      },

      // one more sentence on the size limit of a screen recording, or ''
      // when the limit is not known
      sizeLimitNote() {
        const { support, maxSizeMiB } = this.list;
        if (support?.pause === false || maxSizeMiB === 0) {
          return ' A screen recording has no size limit.';
        }
        if (!support || maxSizeMiB === null) return '';
        return ` A screen recording stops at ${sizeLimitText(maxSizeMiB)}.`;
      },

      // asks, then stops each recording that the role may stop
      async stopAll() {
        const rows = this.rowsToChange('delete', ['recording', 'paused']);
        const vms = vmsOf(rows);
        const count = plural(rows.length, 'recording');
        const sure = await confirmOperation(this.$buefy, {
          title: `Stop ${count}`,
          message:
            `This stops ${count} of ${escapeHTML(vmsText(vms))}. The files ` +
            'stay. A stopped recording cannot continue in the same file.',
          confirmText: 'Stop',
          type: 'is-danger',
          noun: 'VM',
        });
        if (sure) await this.runJob('stopRecording', vms);
      },

      // Marks an action as waiting for the server, or not.
      setFlag(id, on) {
        const { [id]: _, ...rest } = this.pending;
        this.pending = on ? { ...rest, [id]: true } : rest;
      },

      // Does the work of an action, its button spinning; the same action does
      // nothing meanwhile.
      async work(id, run) {
        if (this.pending[id]) return;
        this.setFlag(id, true);
        try {
          await run();
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.setFlag(id, false);
        }
      },

      // Loads the code of a dialog, the button of the action spinning, then
      // opens it. One dialog opens at a time.
      async openDialog(id, load, open) {
        if (this.opening) return;
        this.opening = true;
        await this.work(id, async () => {
          const component = await load();
          // no dialog over the page or the tab that shows now
          if (!this.left && this.list.shown) await open(component);
        });
        this.opening = false;
      },

      openUpload() {
        return this.openDialog('upload', loadUploadModal, async (component) => {
          this.uploadModal = markRaw(component);
          // the dialog takes the focus only when it opens after it is mounted
          await this.$nextTick();
          this.$refs.uploadDialog.open();
        });
      },

      // Sends one change, tells that it is `done`, and reads the list again,
      // also after an error.
      change(id, send, done) {
        return this.work(id, async () => {
          try {
            await send();
            if (this.left) return;
            this.$buefy.toast.open({
              message: escapeHTML(done),
              type: 'is-success',
            });
          } finally {
            if (!this.left) this.list.reload();
          }
        });
      },

      // How long a row recorded, as a clock: the time of minimega, which counts
      // up, while it records, else what the server gives from the file. ''
      // when neither is known.
      durationText(row) {
        if (hasLiveTime(row)) {
          const { readAt } = this.list;
          return clockText(elapsedAt(row.elapsedSeconds, readAt, this.clock));
        }
        return row.durationSeconds == null
          ? ''
          : clockText(row.durationSeconds);
      },

      // the time left of a replay, '' when the server gives none
      replayTime({ paused, remainingSeconds }) {
        if (paused) return 'paused';
        if (remainingSeconds == null) return '';
        const { readAt } = this.list;
        return `${clockText(remainingAt(remainingSeconds, readAt, this.clock))} left`;
      },

      replayActions({ vm, paused }) {
        const exp = this.experiment;
        const reasonFor = (verb) =>
          roleAllowed('vms/playback', verb, `${exp}/${vm}`)
            ? null
            : notPermittedReason('vms/playback', verb);
        const pauseId = `pause replay ${vm}`;
        const stopId = `stop replay ${vm}`;
        return [
          {
            name: 'pause',
            id: pauseId,
            label: `${paused ? 'Resume' : 'Pause'} the replay on ${vm}`,
            icon: paused ? 'forward' : 'circle-pause',
            type: 'is-light',
            reason: reasonFor('update'),
            run: () =>
              this.change(
                pauseId,
                () => recordingsApi.setVmReplayPaused(exp, vm, !paused),
                `${paused ? 'Resumed' : 'Paused'} the replay on ${vm}.`,
              ),
          },
          {
            name: 'stop',
            id: stopId,
            label: `Stop the replay on ${vm}`,
            icon: 'circle-stop',
            type: 'is-danger',
            reason: reasonFor('delete'),
            run: () =>
              this.change(
                stopId,
                () => recordingsApi.stopVmReplay(exp, vm),
                `Stopped the replay on ${vm}.`,
              ),
          },
        ];
      },

      // The buttons of a row, in order. The `column` of each is its place in
      // the row: 1 for Pause, Resume, Play, or Replay, 2 for Download, and 3
      // for Stop or Delete.
      rowActions(row) {
        const active = isActiveRecording(row);
        const stopped = row.state === 'stopped';
        return [
          ...(active && this.running ? [this.pauseAction(row)] : []),
          ...(active || !row.path ? [] : this.fileActions(row)),
          ...(!stopped && this.running ? [this.stopAction(row)] : []),
        ];
      },

      // pauses or resumes the one type of recording of a row
      pauseAction({ key, vm, type, state }) {
        const paused = state === 'paused';
        const text = paused ? 'Resume' : 'Pause';
        const id = `pause ${key}`;
        return {
          name: 'pause',
          column: 1,
          id,
          text,
          icon: paused ? 'video' : 'circle-pause',
          type: 'is-light',
          reason: this.mayChange('update', vm)
            ? pauseBlocked(text.toLowerCase(), this.list.support)
            : notPermittedReason('vms/recordings', 'update'),
          run: () =>
            this.change(
              id,
              () =>
                recordingsApi.setVmRecordingPaused(
                  this.experiment,
                  vm,
                  !paused,
                  type,
                ),
              `${paused ? 'Resumed' : 'Paused'} the ${type} recording of ${vm}.`,
            ),
        };
      },

      // stops the one type of recording of a row, or takes a full one out of
      // what minimega lists; the file stays
      stopAction({ key, vm, type }) {
        const id = `stop ${key}`;
        return {
          name: 'stop',
          column: 3,
          id,
          text: 'Stop',
          icon: 'video-slash',
          type: 'is-danger',
          reason: this.mayChange('delete', vm)
            ? null
            : notPermittedReason('vms/recordings', 'delete'),
          run: () =>
            this.change(
              id,
              () => recordingsApi.stopVmRecording(this.experiment, vm, type),
              `Stopped the ${type} recording of ${vm}.`,
            ),
        };
      },

      // The actions on the file of a row that is not recorded now. A `full`
      // row has no Delete: minimega still lists it.
      fileActions(row) {
        const allowed = (verb) =>
          roleAllowed('experiments/files', verb, this.experiment);
        const play = {
          name: 'play',
          column: 1,
          text: 'Play',
          icon: 'film',
          type: 'is-light',
          // `opener` copies the session token to the new window
          link: {
            tag: 'a',
            href: playerHref(this.experiment, row.path),
            target: '_blank',
            rel: 'opener',
          },
        };
        const replay = {
          name: 'replay',
          column: 1,
          id: `replay ${row.key}`,
          text: 'Replay',
          icon: 'forward',
          type: 'is-light',
          reason: this.replayReason,
          run: () => this.openReplay(row),
        };
        const download = {
          name: 'download',
          column: 2,
          id: `download ${row.key}`,
          text: 'Download',
          icon: 'file-download',
          type: 'is-light',
          run: () => this.download(row),
        };
        const remove = {
          name: 'delete',
          column: 3,
          id: `delete ${row.key}`,
          text: 'Delete',
          icon: 'trash',
          type: 'is-danger',
          run: () => this.confirmDelete(row),
        };
        return [
          ...(allowed('get') && isScreenFile(row.path) ? [play] : []),
          ...(this.running && isKeyboardFile(row.path) ? [replay] : []),
          ...(allowed('get') ? [download] : []),
          ...(allowed('delete') && row.state === 'stopped' ? [remove] : []),
        ];
      },

      // opens the dialog that picks the VMs to replay the file of a row on
      openReplay({ key, path }) {
        return this.openDialog(
          `replay ${key}`,
          loadReplayModal,
          (component) => {
            this.$buefy.modal.open({
              component,
              trapFocus: true,
              hasModalCard: true,
              props: { experiment: this.experiment, path },
            });
          },
        );
      },

      // Saves the file of a row as the Files tab does: through a request up to
      // 256 MiB, else through the browser's own download.
      download(file) {
        return this.work(`download ${file.key}`, async () => {
          if (downloadsAsBlob(file)) {
            const response = await experimentFilesApi.downloadExperimentFile(
              this.experiment,
              file,
            );
            FileSaver.saveAs(response.data, file.name);
            return;
          }
          saveURL(
            experimentFileURL(this.experiment, file, usePhenixStore().token),
            file.name,
          );
          await new Promise((done) => setTimeout(done, LINK_DOWNLOAD_SPIN_MS));
        });
      },

      // asks before deleting the file of a row, as the Files tab does
      confirmDelete(file) {
        this.$buefy.dialog.confirm({
          title: 'Delete File',
          message:
            `Delete <b>${escapeHTML(file.name)}</b>` +
            (file.path != file.name ? ` (${escapeHTML(file.path)})` : '') +
            ` from experiment ${escapeHTML(this.experiment)}?` +
            ' It is removed from every cluster node and cannot be recovered.',
          cancelText: 'Cancel',
          confirmText: 'Delete',
          type: 'is-danger',
          hasIcon: true,
          onConfirm: () =>
            this.change(
              `delete ${file.key}`,
              () =>
                experimentFilesApi.deleteExperimentFile(this.experiment, file),
              `Deleted ${file.name}`,
            ),
        });
      },
    },
  };
</script>

<style scoped>
  .recordings-bar {
    display: flex;
    justify-content: flex-end;
    margin-bottom: 0.75rem;
  }

  /* a wider gap parts Upload from the actions on all VMs */
  .recordings-buttons {
    display: flex;
    flex-wrap: wrap;
    gap: 0.6rem 1.5rem;
  }

  .recordings-bulk {
    display: flex;
    flex-wrap: wrap;
    gap: 0.6rem;
  }

  .recording-replays,
  .recording-replay-file {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.6rem;
  }

  .recording-replays {
    margin-bottom: 0.75rem;
  }

  .recording-replay {
    display: inline-flex;
    align-items: center;
    gap: 0.5rem;
    padding: 0.2rem 0.4rem 0.2rem 0.75rem;
    border: 1px solid #8a8a8a;
    border-radius: 4px;
    background-color: #484848;
    white-space: nowrap;
  }

  /* the chip keeps its width while the time counts down */
  .recording-replay-time {
    font-variant-numeric: tabular-nums;
  }

  /* the clock keeps its width while it counts up */
  :deep(.recording-duration) {
    font-variant-numeric: tabular-nums;
  }

  /* Three columns of one width each, so that each kind of button is in line
     over the rows. A row leaves the column of a button that it lacks empty. */
  .recording-actions {
    display: inline-grid;
    grid-template-columns:
      minmax(5.75rem, max-content) minmax(6.5rem, max-content)
      minmax(5.25rem, max-content);
    gap: 5px;
  }

  .recording-action-1 {
    grid-column: 1;
  }

  .recording-action-2 {
    grid-column: 2;
  }

  .recording-action-3 {
    grid-column: 3;
  }

  .recording-actions :deep(.tooltip-trigger),
  .recording-actions :deep(.button) {
    width: 100%;
  }
</style>
