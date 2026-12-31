<template>
  <div class="experiment-captures">
    <b-notification
      v-if="!support.available"
      class="captures-unsupported"
      type="is-warning"
      :closable="false"
      role="status">
      {{ unsupportedText }}
    </b-notification>
    <b-notification
      v-for="(line, i) in banner"
      :key="i"
      class="captures-budget"
      :type="line.type"
      :closable="false"
      role="status">
      {{ line.text }}
    </b-notification>
    <b-notification
      v-if="budgetError"
      class="captures-budget-error"
      type="is-warning"
      :closable="false"
      role="status">
      The Open vSwitch mirrors cannot be counted: {{ budgetError }}
    </b-notification>

    <div class="captures-bar">
      <p class="captures-intro">
        Experiment captures merge the traffic of all hosts into one file on the
        head node. VM and VLAN captures each record one VM interface.
      </p>
      <b-tooltip
        v-if="canCreate"
        :label="unavailableLabel"
        :active="!support.available"
        type="is-dark"
        position="is-left"
        multilined>
        <b-button
          class="captures-new"
          type="is-info"
          :icon-left="captureIcon"
          :aria-describedby="
            support.available ? undefined : 'captures-new-reason'
          "
          :aria-disabled="support.available ? undefined : 'true'"
          @click="support.available && $emit('capture')">
          Capture all experiment traffic
        </b-button>
        <span
          v-if="!support.available"
          id="captures-new-reason"
          class="is-sr-only">
          {{ unavailableLabel }}
        </span>
      </b-tooltip>
    </div>

    <p v-if="error" class="help is-danger captures-error" role="alert">
      Could not read the captures: {{ error }}
    </p>

    <div class="captures-table-head">
      <h2 class="captures-heading">Experiment captures</h2>
      <b-button
        v-if="canStop"
        class="captures-stop-all"
        type="is-danger"
        size="is-small"
        icon-left="stop"
        aria-label="Stop all experiment captures"
        :title="expStopAllReason || 'Stop all experiment captures'"
        :aria-disabled="expStopAllReason ? 'true' : undefined"
        :aria-busy="stoppingAll.experiment ? 'true' : undefined"
        :loading="stoppingAll.experiment"
        @click="stopAll('experiment')">
        Stop all
      </b-button>
    </div>
    <b-table
      class="experiment-captures-table"
      :data="captures"
      detailed
      detail-key="id"
      :opened-detailed="opened"
      :show-detail-icon="false">
      <template #empty>
        <section class="section">
          <div class="content has-text-white has-text-centered">
            {{ emptyText }}
          </div>
        </section>
      </template>
      <b-table-column field="expand" label="Expand" v-slot="props">
        <button
          v-if="props.row.streams?.length"
          type="button"
          class="plain-button streams-toggle"
          :aria-expanded="opened.includes(props.row.id) ? 'true' : 'false'"
          :aria-label="`Hosts of capture ${props.row.id}`"
          @click="toggle(props.row.id)">
          <b-icon
            icon="angle-right"
            :class="{ 'is-expanded': opened.includes(props.row.id) }" />
        </button>
      </b-table-column>
      <b-table-column field="id" label="ID" v-slot="props">
        {{ props.row.id }}
      </b-table-column>
      <b-table-column field="state" label="Status" v-slot="props">
        <b-tag :type="statusType(props.row)" class="capture-state">
          {{ statusText(props.row) }}
        </b-tag>
      </b-table-column>
      <b-table-column field="scope" label="Scope" v-slot="props">
        <span v-if="props.row.state === 'failed' && props.row.error">
          {{ props.row.error }}
        </span>
        <span v-else>{{ captureScope(props.row) }}</span>
      </b-table-column>
      <b-table-column field="file" label="File" v-slot="props">
        <button
          v-if="fileDownloads(props.row)"
          type="button"
          class="plain-button link-button capture-file"
          :aria-label="`Download ${props.row.file}`"
          :title="`Download ${props.row.file}`"
          @click="download(props.row)">
          {{ props.row.file }}
        </button>
        <template v-else>{{ props.row.file }}</template>
      </b-table-column>
      <b-table-column field="start" label="Started" v-slot="props">
        <time-with-age :time="props.row.start" />
      </b-table-column>
      <b-table-column field="size" label="Size" numeric v-slot="props">
        {{ bytesText(Number(props.row.size ?? 0)) }}
      </b-table-column>
      <b-table-column field="packets" label="Packets" numeric v-slot="props">
        {{ countText(props.row.counters?.packets) }}
      </b-table-column>
      <b-table-column field="drops" label="Drops" numeric v-slot="props">
        {{ countText(captureDrops(props.row.counters)) }}
      </b-table-column>
      <b-table-column
        field="actions"
        label="Actions"
        cell-class="nowrap-cell"
        v-slot="props">
        <div class="capture-actions">
          <router-link
            v-if="webSharkLink(props.row)"
            class="button is-light is-small capture-webshark"
            :to="webSharkLink(props.row)">
            <b-icon :icon="captureIcon" size="is-small" />
            <span>Open in WebShark</span>
          </router-link>
          <b-button
            v-if="isRunning(props.row) && canStop"
            class="capture-stop"
            type="is-danger"
            size="is-small"
            icon-left="stop"
            :loading="!!stopping[props.row.id]"
            :disabled="stoppingAll.experiment"
            @click="stop(props.row)">
            Stop
          </b-button>
          <template v-if="!isRunning(props.row) && props.row.file">
            <b-button
              v-if="props.row.state !== 'failed' && canDownload"
              class="capture-download"
              type="is-light"
              size="is-small"
              icon-left="file-download"
              :loading="!!downloading[props.row.id]"
              @click="download(props.row)">
              Download
            </b-button>
            <b-button
              v-if="canDelete"
              class="capture-delete"
              type="is-danger"
              size="is-small"
              icon-left="trash"
              :loading="!!deleting[props.row.id]"
              @click="confirmDelete(props.row)">
              Delete
            </b-button>
          </template>
        </div>
      </b-table-column>

      <template #detail="props">
        <table class="table capture-streams">
          <caption class="is-sr-only">
            Hosts of capture
            {{
              props.row.id
            }}
          </caption>
          <thead>
            <tr>
              <th scope="col">Host</th>
              <th scope="col">Bridge</th>
              <th scope="col" class="has-text-right">Ports</th>
              <th scope="col" class="has-text-right">Packets</th>
              <th scope="col" class="has-text-right">Drops</th>
              <th scope="col" class="has-text-right">Lost</th>
              <th scope="col" class="has-text-right">Late</th>
              <th scope="col" class="has-text-right">Lag</th>
              <th scope="col" class="has-text-right">Skew</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in props.row.streams" :key="`${s.host}/${s.bridge}`">
              <td>{{ s.host }}</td>
              <td>{{ s.bridge }}</td>
              <td class="has-text-right">{{ countText(s.counters?.ports) }}</td>
              <td class="has-text-right">
                {{ countText(s.counters?.packets) }}
              </td>
              <td class="has-text-right">
                {{ countText(captureDrops(s.counters)) }}
              </td>
              <td class="has-text-right">{{ countText(s.counters?.lost) }}</td>
              <td class="has-text-right">{{ countText(s.counters?.late) }}</td>
              <td class="has-text-right">{{ msText(s.counters?.lagMs) }}</td>
              <td class="has-text-right stream-skew">
                <span v-if="s.skewWarning" class="skew-warning">
                  <b-icon icon="exclamation-triangle" size="is-small" />
                  {{ msText(s.counters?.skewMs, { signed: true }) }}
                  (warning: more than half the reorder window)
                </span>
                <template v-else>
                  {{ msText(s.counters?.skewMs, { signed: true }) }}
                </template>
              </td>
            </tr>
          </tbody>
        </table>
      </template>
    </b-table>

    <div class="captures-table-head">
      <h2 class="captures-heading">VM and VLAN captures</h2>
      <b-button
        v-if="vmStopAllShown"
        class="vm-captures-stop-all"
        type="is-danger"
        size="is-small"
        icon-left="stop"
        aria-label="Stop all VM and VLAN captures"
        :title="vmStopAllReason || 'Stop all VM and VLAN captures'"
        :aria-disabled="vmStopAllReason ? 'true' : undefined"
        :aria-busy="stoppingAll.vm ? 'true' : undefined"
        :loading="stoppingAll.vm"
        @click="stopAll('vm')">
        Stop all
      </b-button>
    </div>
    <p class="vm-captures-intro">
      Each row is one VM interface capture, started on the interface, on a VLAN,
      or in a subnet. A completed capture stays in the list until the experiment
      stops or the phēnix server restarts.
    </p>
    <b-table class="vm-captures-table" :data="vmRows" custom-row-key="key">
      <template #empty>
        <section class="section">
          <div class="content has-text-white has-text-centered">
            {{ vmEmptyText }}
          </div>
        </section>
      </template>
      <b-table-column
        field="vm"
        label="VM"
        cell-class="nowrap-cell"
        v-slot="props">
        {{ props.row.vm }}
      </b-table-column>
      <b-table-column field="iface" label="Interface" numeric v-slot="props">
        {{ props.row.iface }}
      </b-table-column>
      <b-table-column field="vlan" label="VLAN" v-slot="props">
        {{ props.row.vlan }}
      </b-table-column>
      <b-table-column field="kind" label="Kind" v-slot="props">
        {{ kindText(props.row.kind) }}
      </b-table-column>
      <b-table-column field="state" label="State" v-slot="props">
        <b-tag :type="vmCaptureStateType(props.row)" class="vm-capture-state">
          {{ vmCaptureStateText(props.row) }}
        </b-tag>
        <span v-if="props.row.error" class="vm-capture-error">
          {{ props.row.error }}
        </span>
      </b-table-column>
      <b-table-column field="file" label="File" v-slot="props">
        <button
          v-if="vmFileDownloads(props.row)"
          type="button"
          class="plain-button link-button vm-capture-file"
          :aria-label="`Download ${props.row.file}`"
          :title="`Download ${props.row.file}`"
          @click="downloadFile(props.row.key, props.row)">
          {{ props.row.file }}
        </button>
        <template v-else>{{ props.row.file }}</template>
      </b-table-column>
      <b-table-column
        field="size"
        label="Size"
        numeric
        cell-class="nowrap-cell"
        v-slot="props">
        {{ bytesText(props.row.size) }}
      </b-table-column>
      <b-table-column field="packets" label="Packets" numeric v-slot="props">
        {{ countText(props.row.packets) }}
      </b-table-column>
      <b-table-column field="start" label="Started" v-slot="props">
        <time-with-age :time="props.row.start" fallback="Unknown" />
      </b-table-column>
      <b-table-column field="stop" label="Stopped" v-slot="props">
        <time-with-age :time="props.row.stop" />
      </b-table-column>
      <b-table-column
        field="actions"
        label="Actions"
        cell-class="nowrap-cell"
        v-slot="props">
        <div class="capture-actions">
          <router-link
            v-if="vmWebSharkLink(props.row)"
            class="button is-light is-small vm-capture-webshark"
            :to="vmWebSharkLink(props.row)">
            <b-icon :icon="captureIcon" size="is-small" />
            <span>Open in WebShark</span>
          </router-link>
          <b-button
            v-if="props.row.running && canStopVm(props.row.vm)"
            class="vm-capture-stop"
            type="is-danger"
            size="is-small"
            icon-left="stop"
            :aria-label="`Stop the capture on interface ${props.row.iface} of ${props.row.vm}`"
            :loading="!!stopping[props.row.key]"
            :disabled="stoppingAll.vm"
            @click="stopVm(props.row)">
            Stop
          </b-button>
          <b-button
            v-if="!props.row.running && props.row.file && canDownload"
            class="vm-capture-download"
            type="is-light"
            size="is-small"
            icon-left="file-download"
            :aria-label="`Download ${props.row.file}`"
            :loading="!!downloading[props.row.key]"
            @click="downloadFile(props.row.key, props.row)">
            Download
          </b-button>
        </div>
      </b-table-column>
    </b-table>
  </div>
</template>

<script>
  import FileSaver from 'file-saver';

  import TimeWithAge from '@/components/TimeWithAge.vue';
  import * as experimentFilesApi from '@/api/experimentFiles.js';
  import * as experimentsApi from '@/api/experiments.js';
  import { usePhenixStore } from '@/store.js';
  import { bytesText } from '@/utils/bytes.js';
  import { showError, useErrorNotification } from '@/utils/errorNotif.js';
  import { escapeHTML } from '@/utils/escapeHTML.js';
  import {
    downloadsAsBlob,
    experimentFileURL,
    saveURL,
  } from '@/utils/experimentFiles.js';
  import { inForeground } from '@/utils/foreground.js';
  import { RESOURCES, startPoll } from '@/utils/freshness.js';
  import { confirmOperation, errorLine } from '@/utils/operations.js';
  import { plural } from '@/utils/plural.js';
  import { roleAllowed } from '@/utils/rbac.js';
  import * as vmsApi from '@/api/vms.js';
  import {
    fileTarget,
    liveTarget,
    webSharkInstalled,
  } from '@/utils/webshark.js';
  import {
    captureDrops,
    captureScope,
    countText,
    hasFinishedFile,
    isRunning,
    kindText,
    msText,
    statusText,
    statusType,
    unsupportedNotice,
    budgetBanner,
    settleLimited,
    vmCaptureRows,
    vmCaptureStateText,
    vmCaptureStateType,
    vmStopRequests,
  } from './experimentCaptures.js';
  import { CAPTURE_ICON } from './vmActions.js';

  // how long a download the browser takes over keeps its button spinning
  const LINK_DOWNLOAD_SPIN_MS = 1500;

  // the stop requests that a Stop all button sends at once
  const STOP_ALL_AT_ONCE = 4;

  // what each table's Stop all button stops, in its confirm and its notices
  const STOP_ALL = {
    experiment: {
      title: 'Stop All Experiment Captures',
      noun: 'experiment capture',
    },
    vm: {
      title: 'Stop All VM and VLAN Captures',
      noun: 'VM interface capture',
    },
  };

  // a capture's file as the experiment files API takes it; the size is
  // unknown (NaN) where minimega gives 0, so a large file is not a blob
  const fileOf = (capture) => {
    const size = Number(capture.size);
    return {
      name: capture.file.slice(capture.file.lastIndexOf('/') + 1),
      path: capture.file,
      size: Number.isFinite(size) && size > 0 ? size : NaN,
    };
  };

  // The Captures tab of the running experiment page: its experiment
  // captures, each one traffic capture of all hosts merged into one file on
  // the head node, with their per-host streams, the Open vSwitch mirror
  // budget, and the actions on them; then its VM interface captures, running
  // and completed, from VM, VLAN and subnet starts. The page owns the list;
  // this tab asks for it again every few seconds while it shows (`reload`),
  // and after it stops or deletes a capture.
  export default {
    name: 'ExperimentCapturesTab',
    components: { TimeWithAge },
    props: {
      experiment: { type: String, required: true },
      // whether the tab shows, which it polls only while it does
      active: { type: Boolean, default: false },
      captures: { type: Array, default: () => [] },
      // the running and the completed VM interface captures
      vmCaptures: { type: Array, default: () => [] },
      completedVmCaptures: { type: Array, default: () => [] },
      // the experiment's VMs, for the VLAN of a capture the server did not
      // record the start of
      vms: { type: Array, default: () => [] },
      budget: { type: Array, default: () => [] },
      budgetError: { type: String, default: '' },
      // { available, reason }: whether minimega supports experiment captures
      support: { type: Object, required: true },
      // why the list could not be read, if it could not
      error: { type: String, default: '' },
      loaded: { type: Boolean, default: false },
      loading: { type: Boolean, default: false },
    },
    // capture: open the capture dialog; reload: list the captures again;
    // stopping (id): the tab asks the server to stop the capture;
    // stopping-vms (requests, results): it asks for these stops of VM
    // interface captures (see vmStopRequests), with a promise of their results
    emits: ['capture', 'reload', 'stopping', 'stopping-vms'],
    setup() {
      return {
        bytesText,
        captureDrops,
        captureScope,
        countText,
        isRunning,
        kindText,
        msText,
        statusText,
        statusType,
        vmCaptureStateText,
        vmCaptureStateType,
        captureIcon: CAPTURE_ICON,
      };
    },
    data() {
      return {
        opened: [],
        stopping: {},
        downloading: {},
        deleting: {},
        // whether each table's Stop all runs
        stoppingAll: { experiment: false, vm: false },
      };
    },
    created() {
      if (this.active) this.startPolling();
    },
    beforeUnmount() {
      this.stopPolling();
      this.left = true;
    },
    watch: {
      // the tab polls only while it shows, and lists at once when shown
      active(on) {
        if (!on) {
          this.stopPolling();
          return;
        }
        this.$emit('reload');
        this.startPolling();
      },
    },
    computed: {
      canCreate() {
        return roleAllowed('experiments/captures', 'create', this.experiment);
      },
      canStop() {
        return roleAllowed('experiments/captures', 'delete', this.experiment);
      },
      canDownload() {
        return roleAllowed('experiments/files', 'get', this.experiment);
      },
      canDelete() {
        return roleAllowed('experiments/files', 'delete', this.experiment);
      },
      canOpenInWebShark() {
        return (
          webSharkInstalled(usePhenixStore().features) &&
          roleAllowed('experiments/captures', 'get', this.experiment) &&
          this.canDownload
        );
      },
      unavailableLabel() {
        return `Capture all experiment traffic is not available: ${this.support.reason}`;
      },
      unsupportedText() {
        return unsupportedNotice(this.support.reason);
      },
      banner() {
        return budgetBanner(this.budget, this.experiment);
      },
      emptyText() {
        if (!this.loaded) return 'Loading captures…';
        return 'This experiment has no experiment captures';
      },
      vmRows() {
        return vmCaptureRows(
          this.vmCaptures,
          this.completedVmCaptures,
          this.vms,
        );
      },
      vmEmptyText() {
        if (!this.loaded) return 'Loading captures…';
        return 'This experiment has no running or completed VM or VLAN captures';
      },
      // the running experiment captures that Stop all stops: not one that
      // its own Stop already stops
      expStopTargets() {
        if (!this.canStop) return [];
        return this.captures.filter(
          (c) => isRunning(c) && !this.stopping[c.id],
        );
      },
      // why the experiment captures' Stop all is greyed out, or ''
      expStopAllReason() {
        if (this.stoppingAll.experiment) return 'The captures are stopping.';
        if (this.expStopTargets.length) return '';
        if (this.captures.some(isRunning)) {
          return 'The running captures are stopping.';
        }
        return 'No experiment capture runs.';
      },
      vmRunningRows() {
        return this.vmRows.filter((r) => r.running);
      },
      // the running VM interface captures that the role can stop, and that
      // their own Stop does not already stop
      vmStopTargets() {
        return this.vmRunningRows.filter(
          (r) => this.canStopVm(r.vm) && !this.stopping[r.key],
        );
      },
      // whether the role can stop the captures of any VM of the experiment
      vmStopAllShown() {
        const names = [
          ...this.vms.map((v) => v.name),
          ...this.vmRows.map((r) => r.vm),
        ];
        return names.some((name) => this.canStopVm(name));
      },
      // why the VM and VLAN captures' Stop all is greyed out, or ''
      vmStopAllReason() {
        if (this.stoppingAll.vm) return 'The captures are stopping.';
        if (this.vmStopTargets.length) return '';
        if (this.vmRunningRows.some((r) => this.canStopVm(r.vm))) {
          return 'The running captures are stopping.';
        }
        if (this.vmRunningRows.length) {
          return 'You do not have permission to stop the running VM and VLAN captures.';
        }
        return 'No VM or VLAN capture runs.';
      },
    },
    methods: {
      startPolling() {
        this.stopPolling();
        this.stopPoll = startPoll(
          () => this.$emit('reload'),
          RESOURCES.captures.pollMs,
          // also without support: a later list can show that support started
          { when: () => inForeground() && !this.loading },
        );
      },

      stopPolling() {
        this.stopPoll?.();
        this.stopPoll = null;
      },

      // a capture's streams table opens and closes under its row
      toggle(id) {
        this.opened = this.opened.includes(id)
          ? this.opened.filter((o) => o !== id)
          : [...this.opened, id];
      },

      webSharkLink(capture) {
        if (!this.canOpenInWebShark || capture.state === 'failed') return null;
        if (!isRunning(capture) && !capture.file) return null;
        return {
          name: 'webshark',
          query: { exp: this.experiment, capture: capture.id },
        };
      },

      // a capture that still writes opens live; any other by its file
      vmWebSharkLink(row) {
        if (!webSharkInstalled(usePhenixStore().features)) return null;
        if (row.writing) {
          if (
            !roleAllowed('vms/captures', 'list', `${this.experiment}/${row.vm}`)
          ) {
            return null;
          }
          const { query } = liveTarget(row.vm, row.iface, row.vlan || null);
          return {
            name: 'webshark',
            query: { exp: this.experiment, ...query },
          };
        }
        if (!this.vmFileDownloads(row)) return null;
        return {
          name: 'webshark',
          query: { exp: this.experiment, ...fileTarget(row.file).query },
        };
      },

      canStopVm(vm) {
        return roleAllowed(
          'vms/captures',
          'delete',
          `${this.experiment}/${vm}`,
        );
      },

      // whether an experiment capture's file name downloads it, as its
      // Download action does
      fileDownloads(capture) {
        return (
          hasFinishedFile(capture) &&
          capture.state !== 'failed' &&
          this.canDownload
        );
      },

      vmFileDownloads(row) {
        return hasFinishedFile(row) && this.canDownload;
      },

      // Stops each running capture of a table that the role can stop, after
      // it asks: at most STOP_ALL_AT_ONCE requests at a time, one for each
      // experiment capture, and one for each VM, or VM interface, of the
      // VM and VLAN captures. Then one toast counts the captures stopped and
      // one notice the captures that failed, and the list loads again.
      async stopAll(table) {
        if (this.stoppingAll[table]) return;
        const experiment = table === 'experiment';
        const targets = experiment ? this.expStopTargets : this.vmStopTargets;
        if (!targets.length || this.askingStopAll) return;
        const { title, noun } = STOP_ALL[table];
        this.askingStopAll = true;
        const confirmed = await confirmOperation(this.$buefy, {
          title,
          message: escapeHTML(
            `This will stop ${plural(targets.length, noun)} of the ` +
              `${this.experiment} experiment. The files stay in the ` +
              'Files tab.',
          ),
          confirmText: 'Stop',
          type: 'is-danger',
        });
        this.askingStopAll = false;
        if (!confirmed || this.left || this.stoppingAll[table]) return;
        // the list can reload while the dialog is open
        const fresh = experiment ? this.expStopTargets : this.vmStopTargets;
        if (!fresh.length) return;

        this.stoppingAll = { ...this.stoppingAll, [table]: true };
        let requests;
        let send;
        if (experiment) {
          requests = fresh.map((c) => ({ id: c.id, count: 1 }));
          for (const { id } of requests) this.$emit('stopping', id);
          send = ({ id }) =>
            experimentsApi.stopExperimentCapture(this.experiment, id);
        } else {
          requests = vmStopRequests(fresh, this.vmRunningRows);
          send = ({ vm, iface }) =>
            iface === undefined
              ? vmsApi.deleteVmCaptures(this.experiment, vm)
              : vmsApi.deleteVmCapture(this.experiment, vm, iface);
        }
        const settled = settleLimited(requests, STOP_ALL_AT_ONCE, send);
        if (!experiment) this.$emit('stopping-vms', requests, settled);
        const results = await settled;
        if (this.left) return;
        this.stoppingAll = { ...this.stoppingAll, [table]: false };

        let stopped = 0;
        let failed = 0;
        let firstError = null;
        results.forEach((result, i) => {
          if (result.status === 'fulfilled') {
            stopped += requests[i].count;
            return;
          }
          failed += requests[i].count;
          firstError ??= result.reason;
        });
        if (stopped) {
          this.$buefy.toast.open({
            message: `Stopped ${plural(stopped, noun)}.`,
            type: 'is-success',
          });
        }
        if (failed) {
          showError(
            `Could not stop ${failed} of ${plural(stopped + failed, noun)}`,
            errorLine(firstError),
          );
        }
        this.$emit('reload');
      },

      // stops the capture on one VM interface, as the VM's network menu does;
      // the page's toast for the stop's websocket event tells of it
      async stopVm(row) {
        if (this.stopping[row.key] || this.stoppingAll.vm) return;
        this.setFlag('stopping', row.key, true);
        try {
          await vmsApi.deleteVmCapture(this.experiment, row.vm, row.iface);
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.setFlag('stopping', row.key, false);
          if (!this.left) this.$emit('reload');
        }
      },

      setFlag(name, id, on) {
        const { [id]: _, ...rest } = this[name];
        this[name] = on ? { ...rest, [id]: true } : rest;
      },

      // stops a capture at once: a capture stop asks nothing
      async stop(capture) {
        if (this.stopping[capture.id] || this.stoppingAll.experiment) return;
        this.setFlag('stopping', capture.id, true);
        this.$emit('stopping', capture.id);
        try {
          await experimentsApi.stopExperimentCapture(
            this.experiment,
            capture.id,
          );
          if (this.left) return;
          this.$buefy.toast.open({
            message: `Stopped experiment capture ${capture.id}.`,
            type: 'is-success',
          });
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.setFlag('stopping', capture.id, false);
          if (!this.left) this.$emit('reload');
        }
      },

      // Saves a capture's file as the Files tab does: through a request up
      // to 256 MiB, else through the browser's own download.
      download(capture) {
        return this.downloadFile(capture.id, capture);
      },

      // saves the file of capture, whose spinner is under id
      async downloadFile(id, capture) {
        if (this.downloading[id]) return;
        this.setFlag('downloading', id, true);
        const file = fileOf(capture);
        try {
          if (downloadsAsBlob(file)) {
            const response = await experimentFilesApi.downloadExperimentFile(
              this.experiment,
              file,
            );
            FileSaver.saveAs(response.data, file.name);
          } else {
            saveURL(
              experimentFileURL(this.experiment, file, usePhenixStore().token),
              file.name,
            );
            await new Promise((done) =>
              setTimeout(done, LINK_DOWNLOAD_SPIN_MS),
            );
          }
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.setFlag('downloading', id, false);
        }
      },

      // asks before deleting a capture's file, as the Files tab does
      confirmDelete(capture) {
        const file = fileOf(capture);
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
          onConfirm: () => this.deleteFile(capture),
        });
      },

      async deleteFile(capture) {
        if (this.deleting[capture.id]) return;
        this.setFlag('deleting', capture.id, true);
        const file = fileOf(capture);
        try {
          await experimentFilesApi.deleteExperimentFile(this.experiment, file);
          if (this.left) return;
          this.$buefy.toast.open({
            message: `Deleted ${file.name}`,
            type: 'is-success',
          });
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.setFlag('deleting', capture.id, false);
          if (!this.left) this.$emit('reload');
        }
      },
    },
  };
</script>

<style scoped>
  .captures-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem 1rem;
    margin-bottom: 0.75rem;
  }

  .captures-intro {
    margin: 0 !important;
  }

  .captures-table-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem 1rem;
    margin: 1.25rem 0 0.5rem;
  }

  .captures-heading {
    margin: 0;
    font-size: 1.1rem;
    font-weight: 600;
    color: white;
  }

  .vm-captures-intro {
    margin-bottom: 0.75rem;
  }

  .vm-capture-error {
    margin-left: 0.4rem;
  }

  .capture-actions {
    display: inline-flex;
    gap: 5px;
  }

  .streams-toggle .icon.is-expanded {
    transform: rotate(90deg);
  }

  .skew-warning {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
  }

  /* beats Buefy's light detail row, as the state of health overview does */
  .experiment-captures :deep(.b-table .table tr.detail) {
    background: #3b3b3b;
  }

  .capture-streams {
    width: 100%;
    margin-bottom: 0;
    background: transparent;
    font-size: 0.9rem;
  }

  .capture-streams th,
  .capture-streams td {
    color: white;
  }
</style>
