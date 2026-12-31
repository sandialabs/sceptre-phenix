<template>
  <div class="content soh-overview">
    <div class="level soh-toolbar">
      <div class="level-left">
        <stat-strip label="State of Health totals" :stats="totalsShown" />
      </div>
      <div class="level-right">
        <div class="level-item">
          <b-field grouped position="is-right">
            <p class="control">
              <button
                type="button"
                class="button is-light soh-expand-all"
                :disabled="expandableShown.length === 0"
                :title="expandAllTitle"
                :aria-label="
                  allExpanded
                    ? 'Collapse all experiment details'
                    : 'Expand all experiment details'
                "
                :aria-expanded="allExpanded ? 'true' : 'false'"
                @click="toggleAll">
                <b-icon :icon="allExpanded ? 'chevron-up' : 'chevron-down'" />
                <span>{{ allExpanded ? 'Collapse all' : 'Expand all' }}</span>
              </button>
            </p>
            <b-field :addons="false" class="has-addons">
              <b-autocomplete
                placeholder="Find an Experiment"
                v-model="searchName"
                icon="search"
                :data="searchSuggestions"
                @select="(option) => (searchName = option ?? searchName)">
                <template #empty> No results found </template>
              </b-autocomplete>
              <p v-if="searchName" class="control">
                <button
                  class="button input-button"
                  aria-label="Clear search"
                  @click="searchName = ''">
                  <b-icon icon="window-close"></b-icon>
                </button>
              </p>
            </b-field>
          </b-field>
        </div>
      </div>
    </div>

    <b-table
      :data="rows"
      detailed
      detail-key="name"
      v-model:opened-detailed="opened"
      :show-detail-icon="false"
      :row-class="rowClass"
      :paginated="table.isPaginated"
      :per-page="table.perPage"
      v-model:current-page="table.currentPage"
      :pagination-simple="table.isPaginationSimple"
      :pagination-size="table.paginationSize"
      :default-sort="[table.sortColumn, table.sortOrder]"
      scrollable
      @sort="saveSort">
      <template #empty>
        <section class="section">
          <div class="content has-text-white has-text-centered">
            {{ emptyText }}
          </div>
        </section>
      </template>

      <b-table-column
        field="name"
        label="Experiment"
        header-class="sort-inline"
        sortable
        v-slot="props">
        <div class="exp-cell">
          <button
            v-if="expandable(props.row)"
            type="button"
            class="plain-button problems-toggle"
            :data-soh-toggle="props.row.name"
            :aria-expanded="opened.includes(props.row.name) ? 'true' : 'false'"
            :aria-label="`${detailName(props.row, true)} of ${props.row.name}`"
            @click="toggleProblems(props.row.name)">
            <b-icon
              icon="angle-right"
              :class="{ 'is-expanded': opened.includes(props.row.name) }" />
          </button>
          <span v-else class="problems-toggle" aria-hidden="true"></span>
          <div class="exp-name">
            <router-link :to="{ name: 'soh', params: { id: props.row.name } }">
              {{ props.row.name }}
            </router-link>
            <div class="sub">
              {{ props.row.scenario || 'no scenario' }} ·
              {{ props.row.vms.total }}
              {{ pluralWord(props.row.vms.total, 'VM') }}
            </div>
          </div>
        </div>
      </b-table-column>

      <b-table-column
        field="status"
        label="Experiment Status"
        header-class="sort-inline"
        sortable
        centered
        v-slot="props">
        <experiment-progress
          v-if="progressShown(props.row)"
          class="starting"
          :name="props.row.name"
          :progress="listedProgress(props.row)" />
        <template v-else>
          <span
            class="tag is-medium status-width"
            :class="statusDecorator(props.row.status)">
            {{ props.row.status }}
          </span>
          <experiment-progress
            v-if="failures[props.row.name]"
            class="starting status-failure"
            :name="props.row.name"
            :failure="failures[props.row.name]" />
        </template>
      </b-table-column>

      <b-table-column
        field="verdict"
        label="SoH"
        header-class="sort-inline"
        sortable
        centered
        :custom-sort="sortByVerdict"
        v-slot="props">
        <button
          v-if="expandable(props.row)"
          type="button"
          class="tag is-medium verdict"
          :class="verdictInfo(props.row).type"
          :title="verdictTitle(props.row)"
          :aria-expanded="opened.includes(props.row.name) ? 'true' : 'false'"
          :aria-label="`${verdictLabel(props.row)}: ${detailName(props.row)} of ${props.row.name}`"
          @click="toggleProblems(props.row.name)">
          <b-icon :icon="verdictInfo(props.row).icon" size="is-small" />
          <span>{{ verdictLabel(props.row) }}</span>
        </button>
        <span
          v-else
          class="tag is-medium verdict"
          :class="verdictInfo(props.row).type"
          :title="verdictTitle(props.row)">
          <b-icon :icon="verdictInfo(props.row).icon" size="is-small" />
          <span>{{ verdictLabel(props.row) }}</span>
        </span>
      </b-table-column>

      <b-table-column label="VM Health" v-slot="props">
        <div class="health-cell">
          <template v-if="segments(props.row).length">
            <div
              class="health-bar"
              role="img"
              :aria-label="healthCaption(props.row)">
              <span
                v-for="seg in segments(props.row)"
                :key="seg.key"
                :style="{ flexGrow: seg.count, background: seg.color }"
                :title="`${seg.count} ${seg.label}`"></span>
            </div>
            <div class="sub health-caption">
              <span v-for="(seg, i) in segments(props.row)" :key="seg.key"
                ><template v-if="i > 0"> · </template
                ><b :class="`seg-${seg.key}`">{{ seg.count }}</b>
                {{ seg.label }}</span
              >
            </div>
            <div
              v-if="props.row.vms_stale"
              class="sub vms-stale"
              :title="staleTitle(props.row)">
              states may be out of date
            </div>
          </template>
          <template v-else>
            <div class="health-bar is-empty"></div>
            <div class="sub">{{ healthCaption(props.row) }}</div>
          </template>
        </div>
      </b-table-column>

      <b-table-column
        field="checks"
        label="Checks"
        sortable
        :custom-sort="sortByFailing"
        v-slot="props">
        <template v-if="active(props.row)">
          <div class="big" :class="toneClass(props.row)">
            {{ props.row.checks.passing }}
            <span class="of">/ {{ props.row.checks.total }}</span>
          </div>
          <div class="sub">
            {{
              props.row.checks.failing
                ? `${props.row.checks.failing} failing`
                : 'all passing'
            }}
          </div>
        </template>
        <span v-else class="dash">—</span>
      </b-table-column>

      <b-table-column label="Reachability" v-slot="props">
        <template
          v-if="active(props.row) && reachabilityShare(props.row) !== null">
          <div
            class="big"
            :class="{
              't-bad': reachabilityShare(props.row) < healthyReachability,
            }">
            {{ Math.floor(reachabilityShare(props.row) * 100) }}%
          </div>
          <div class="sub">
            {{ props.row.reachability.passing }}/{{
              props.row.reachability.total
            }}
            pairs
          </div>
        </template>
        <span
          v-else-if="active(props.row)"
          class="sub"
          title="The soh app is not testing reachability">
          not tested
        </span>
        <span v-else class="dash">—</span>
      </b-table-column>

      <b-table-column
        :label="`Failing, last ${trendRuns} runs`"
        header-class="trend-head"
        v-slot="props">
        <svg
          v-if="active(props.row) && trend(props.row).length > 1"
          class="sparkline"
          :width="spark.width"
          :height="spark.height"
          :viewBox="`0 0 ${spark.width} ${spark.height}`"
          role="img"
          :aria-label="trendLabel(props.row)">
          <title>{{ trendLabel(props.row) }}</title>
          <polygon
            :points="sparkArea(props.row)"
            :fill="toneColor(props.row)"
            fill-opacity="0.25" />
          <polyline
            :points="sparkLine(props.row)"
            fill="none"
            :stroke="toneColor(props.row)"
            stroke-width="1.5"
            stroke-linejoin="round" />
          <circle
            :cx="sparkLast(props.row)[0]"
            :cy="sparkLast(props.row)[1]"
            r="2.5"
            :fill="toneColor(props.row)" />
        </svg>
        <span
          v-else-if="active(props.row)"
          class="sub"
          title="The trend shows once the soh app has run twice">
          after next run
        </span>
        <span v-else class="dash">—</span>
      </b-table-column>

      <b-table-column
        field="last_run"
        label="Last Check"
        sortable
        v-slot="props">
        <template v-if="active(props.row) && props.row.last_run">
          <div class="num" :title="props.row.last_run">
            {{ clockTime(props.row.last_run) }}
          </div>
          <experiment-progress
            v-if="sohBarShown(props.row)"
            class="soh-progress"
            :name="props.row.name"
            :progress="props.row.soh_progress" />
          <div v-else class="sub">
            <span v-if="props.row.soh_running" class="t-warn"
              >running now…</span
            >
            <template v-else>{{ ago(props.row.last_run) }}</template>
          </div>
        </template>
        <experiment-progress
          v-else-if="sohBarShown(props.row)"
          class="soh-progress"
          :name="props.row.name"
          :progress="props.row.soh_progress" />
        <div v-else class="sub note">{{ lastCheckNote(props.row) }}</div>
      </b-table-column>

      <b-table-column label="Actions" centered v-slot="props">
        <div class="actions">
          <b-tooltip
            :label="runLabel(props.row)"
            type="is-dark"
            position="is-left">
            <button
              class="button is-light is-small"
              :class="{ 'is-loading': props.row.pending }"
              :disabled="!!runBlocked(props.row)"
              :aria-label="runLabel(props.row)"
              @click="runSoh(props.row)">
              <b-icon icon="play" />
            </button>
          </b-tooltip>
          <b-tooltip
            label="View topology graph"
            type="is-dark"
            position="is-left">
            <router-link
              class="button is-light is-small"
              aria-label="View topology graph"
              :to="{ name: 'soh', params: { id: props.row.name } }">
              <b-icon icon="heartbeat" />
            </router-link>
          </b-tooltip>
          <b-tooltip
            v-if="roleAllowed('experiments', 'get', props.row.name)"
            label="Go to experiment"
            type="is-dark"
            position="is-left">
            <router-link
              class="button is-light is-small"
              :aria-label="`Go to experiment ${props.row.name}`"
              :to="{ name: 'experiment', params: { id: props.row.name } }">
              <b-icon icon="flask" />
            </router-link>
          </b-tooltip>
        </div>
      </b-table-column>

      <template #detail="props">
        <div class="detail-head">
          <h4>
            {{ problemCount(props.row) || 'No' }}
            {{ pluralWord(problemCount(props.row), 'problem') }} in
            {{ props.row.name }}
          </h4>
          <div class="buttons mb-0">
            <router-link
              class="button is-light is-small"
              :to="{ name: 'soh', params: { id: props.row.name } }">
              <b-icon icon="heartbeat" size="is-small" />
              <span>Open topology graph</span>
            </router-link>
            <button
              class="button is-light is-small"
              :disabled="!!runBlocked(props.row)"
              :title="runLabel(props.row)"
              @click="runSoh(props.row)">
              <b-icon icon="play" size="is-small" />
              <span>Run SOH</span>
            </button>
          </div>
        </div>
        <b-tabs
          class="detail-tabs"
          :animated="false"
          :model-value="openTab(props.row)"
          @update:model-value="(tab) => pickTab(props.row, tab)">
          <b-tab-item
            v-if="problemCount(props.row) > 0"
            value="problems"
            :label="`Problems (${problemCount(props.row)})`">
            <table class="problems">
              <thead>
                <tr>
                  <th>Node</th>
                  <th>Check</th>
                  <th>Target</th>
                  <th>Result</th>
                  <th class="has-text-right">Checked</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="p in shownProblems(props.row)" :key="p.id">
                  <td>
                    <button
                      type="button"
                      class="plain-button link-button problem-node"
                      :aria-label="`Open State of Health of ${p.host}`"
                      @click="
                        (event) =>
                          openCard(props.row.name, p.host, event.currentTarget)
                      ">
                      <b>{{ p.host }}</b>
                    </button>
                  </td>
                  <td>
                    <span class="kind">{{ p.check }}</span>
                  </td>
                  <td class="mono">{{ p.target || '—' }}</td>
                  <td class="result">{{ p.error }}</td>
                  <td class="has-text-right num">
                    {{ p.time ? clockTime(p.time) : 'live' }}
                  </td>
                </tr>
              </tbody>
            </table>
            <div class="hint mt-2">
              <template v-if="hiddenProblems(props.row) > 0">
                <button
                  type="button"
                  class="plain-button link-button"
                  @click="showAll[props.row.name] = true">
                  Show all {{ problems(props.row).length }} problems
                </button>
                ·
              </template>
              failing checks first, newest first, then VMs that are down
              <template v-if="truncated(props.row)">
                · this list stops at the newest
                {{ props.row.failing_checks.length }} failing checks; the
                topology graph has them all
              </template>
            </div>
          </b-tab-item>
          <b-tab-item
            v-if="props.row.running"
            value="vms"
            :label="`All VMs (${props.row.vms?.total ?? 0})`">
            <p v-if="vmsNote(props.row.name)" class="hint vms-stale mb-2">
              {{ vmsNote(props.row.name) }}
            </p>
            <soh-vm-table
              :experiment="props.row.name"
              :rows="vmList(props.row.name).rows"
              :loading="vmList(props.row.name).loading"
              :error="vmList(props.row.name).error"
              :failing-only="vmList(props.row.name).failingOnly"
              @update:failing-only="(on) => setFailingOnly(props.row.name, on)"
              @open="(vm, opener) => openCard(props.row.name, vm, opener)" />
          </b-tab-item>
        </b-tabs>
      </template>
    </b-table>

    <b-modal
      :model-value="card.active"
      has-modal-card
      trap-focus
      width="96rem"
      :aria-label="`State of Health of VM ${card.vm}`"
      @close="closeCard">
      <soh-vm-card
        v-if="card.active"
        :experiment="card.experiment"
        :vm="card.vm"
        @close="closeCard" />
    </b-modal>

    <div v-if="rows.length" class="legend" aria-label="VM health colors">
      <span v-for="item in legend" :key="item.label">
        <i :style="{ background: item.color }"></i>{{ item.label }}
      </span>
    </div>
  </div>
</template>

<script>
  import { defineAsyncComponent, toRefs } from 'vue';

  import * as experimentsApi from '@/api/experiments.js';
  import ExperimentProgress from '@/components/ExperimentProgress.vue';
  import StatStrip from '@/components/StatStrip.vue';
  import SohVmTable from '@/components/soh/SohVmTable.vue';
  import { debug } from '@/utils/debug.js';
  import {
    SOH_POLL_MS,
    afterMessage,
    failureLabel,
    isSending,
    listedProgress,
    mergeProgress,
    progressActive,
    sendingProgress,
    sohAfterMessage,
  } from '@/utils/experimentProgress.js';
  import { showError, useErrorNotification } from '@/utils/errorNotif.js';
  import { inForeground } from '@/utils/foreground.js';
  import { startPoll } from '@/utils/freshness.js';
  import { createLiveRows } from '@/utils/liveRows.js';
  import { errorLine } from '@/utils/operations.js';
  import { pageFetchers } from '@/utils/pageData.js';
  import { plural, pluralWord } from '@/utils/plural.js';
  import {
    createPageLoader,
    loadingText,
    stillLoading,
  } from '@/utils/pageLoader.js';
  import { roleAllowed } from '@/utils/rbac.js';
  import { relativeTime } from '@/utils/relativeTime.js';
  import {
    HEALTHY_REACHABILITY,
    VERDICTS,
    VM_COLORS,
    clockTime,
    expandable,
    overview,
    problemCount,
    problems,
    reachabilityShare,
    sohActive,
    sparkPoints,
    trend,
    verdict,
    verdictLabel,
    vmSegments,
  } from '@/utils/sohOverview.js';
  import { sohRunMessage } from '@/utils/soh/runMessage.js';
  import { usePhenixStore } from '@/store.js';
  import { useTable } from '@/utils/useTable.js';
  import { useViewPrefs } from '@/utils/viewPrefs.js';
  import {
    addWsHandler,
    onWsReconnect,
    removeWsHandler,
  } from '@/utils/websocket';

  // Several websocket messages often arrive together (a VM restarting, an
  // experiment starting); one summary request covers them.
  export const RELOAD_DELAY_MS = 750;
  // how long a Run SOH button spins waiting for the run to be reported
  const PENDING_TIMEOUT_MS = 15000;
  // problems listed in an expanded row before "Show all"
  export const PROBLEMS_SHOWN = 6;
  // VM lists read at the same time; the lists of other open rows wait their turn
  export const VM_LOADS_AT_ONCE = 4;
  // the apps/soh actions of a run
  const SOH_ACTIONS = new Set([
    'start',
    'progress',
    'success',
    'canceled',
    'error',
  ]);
  // VM actions that change a VM's state
  const VM_STATE_ACTIONS = new Set([
    'start',
    'stop',
    'redeployed',
    'reset',
    'shutdown',
    'delete',
    'update',
  ]);

  // lighter than Bulma's danger, warning and success so the marks and text
  // keep 4.5:1 contrast on the dark rows
  const TONES = {
    degraded: '#ff9aac',
    failing: '#ffad33',
    healthy: '#5fd3a0',
  };

  // a list of VMs not loaded yet
  const noVmList = () => ({
    rows: [],
    loading: false,
    error: '',
    // the vms_error, vms_stale and vms_observed_at of the last answer
    states: {},
    failingOnly: false,
  });

  export default {
    components: {
      ExperimentProgress,
      SohVmTable,
      StatStrip,
      // its own chunk, so the first visit to /soh stays small
      SohVmCard: defineAsyncComponent(
        () => import('@/components/soh/SohVmCard.vue'),
      ),
    },

    setup() {
      const user = usePhenixStore().username;
      const { prefs } = useViewPrefs('soh', user, { searchName: '' });
      return {
        ...useTable({
          name: 'soh',
          user,
          sort: 'verdict',
          sortFields: ['name', 'status', 'verdict', 'checks', 'last_run'],
        }),
        ...toRefs(prefs),
        listedProgress,
        pluralWord,
        roleAllowed,
      };
    },

    data() {
      return {
        experiments: [],
        loaded: false,
        opened: [],
        showAll: {},
        // the VM list of each open row of a running experiment, by name
        vmLists: {},
        // the detail tab picked in each open row, by name
        detailTab: {},
        // the State of Health card of one VM, and the control that opened it
        card: { active: false, experiment: '', vm: '', opener: null },
        // the last failed start or stop, by experiment name
        failures: {},
        healthyReachability: HEALTHY_REACHABILITY,
        trendRuns: 12,
        spark: { width: 110, height: 26 },
        legend: [
          { label: 'Running', color: VM_COLORS.ok },
          { label: 'Checks failing', color: VM_COLORS.failing },
          { label: 'Not running', color: VM_COLORS.down },
          { label: 'Not booted', color: VM_COLORS.notboot },
          { label: 'Delayed start', color: VM_COLORS.delayed },
          { label: 'External / HIL', color: VM_COLORS.external },
        ],
      };
    },

    created() {
      addWsHandler(this.handleWs);
      this.vmRequests = new Map();
      // the open rows whose VM list waits for a free request, first come first
      this.vmQueue = [];
      this.liveRows = createLiveRows();
      // a restarted server numbers its messages afresh
      this.offWsReconnect = onWsReconnect(() => this.liveRows.reset());
      this.loader = createPageLoader({
        key: 'soh',
        fetch: pageFetchers.soh,
        apply: (experiments, { seq }) => {
          const before = new Map(
            this.experiments.map((exp) => [exp.name, exp]),
          );
          const listed = new Set(experiments);
          // within one start, stop or soh run, the bar never goes back
          this.experiments = this.liveRows
            .merge(experiments, this.experiments, seq)
            .map((exp) => {
              const prev = before.get(exp.name);
              if (!listed.has(exp) || !prev) return exp;
              let next = exp;
              if (prev.progress) {
                const progress = mergeProgress(
                  prev.progress,
                  listedProgress(exp),
                );
                next = { ...next, progress };
              }
              if (prev.soh_progress) {
                const soh_progress = mergeProgress(
                  prev.soh_progress,
                  exp.soh_progress,
                );
                next = { ...next, soh_progress };
              }
              return next;
            });
          this.loaded = true;
          // a row that has nothing left to list closes
          const open = this.opened.filter((name) => {
            const row = this.find(name);
            return !!row && expandable(row);
          });
          if (open.length !== this.opened.length) this.opened = open;
        },
        // the header's refresh button lists the VMs again too
        refresh: () => this.reload(),
      });
      this.loader.start();
      this.stopPoll = startPoll(() => this.pollRunning(), SOH_POLL_MS);
      this.opened.forEach((name) => this.loadVms(name));
    },

    beforeUnmount() {
      this.leaving = true;
      removeWsHandler(this.handleWs);
      this.offWsReconnect?.();
      clearTimeout(this.reloadTimer);
      this.stopPoll?.();
      this.experiments.forEach((exp) => this.settle(exp));
      this.vmQueue = [];
      this.vmRequests.forEach((controller) => controller.abort());
      this.vmRequests.clear();
      this.loader.stop();
    },

    watch: {
      // each row that opens loads its VMs once; each row that closes drops them
      opened(now, before) {
        for (const name of before) {
          if (now.includes(name)) continue;
          this.vmRequests.get(name)?.abort();
          this.vmRequests.delete(name);
          delete this.vmLists[name];
          delete this.detailTab[name];
        }
        this.vmQueue = this.vmQueue.filter((name) => now.includes(name));
        this.nextVms();
        for (const name of now) {
          if (!before.includes(name)) this.loadVms(name);
        }
      },
    },

    computed: {
      // the counts above the table, of every experiment, not only those shown
      totalsShown() {
        const totals = overview(this.experiments);
        const loading = stillLoading(this.loaded, this.experiments);
        const value = (n) => (loading ? '…' : n);
        // a count of problems reads as good news only when it is zero
        const clear = (n) => (!loading && n === 0 ? 'success' : undefined);
        return [
          {
            key: 'experiments',
            label: 'Experiments',
            value: value(totals.total),
          },
          {
            key: 'active',
            label: 'SOH active',
            value: value(totals.active),
            tone: 'success',
          },
          {
            key: 'failing',
            label: 'Nodes failing',
            value: value(totals.hostsFailing),
            tone: clear(totals.hostsFailing),
          },
          {
            key: 'down',
            label: 'VMs down',
            value: value(totals.vmsDown),
            tone: clear(totals.vmsDown),
          },
        ];
      },

      // the rows the search shows that can open, on every page of the table
      expandableShown() {
        return this.rows.filter(expandable).map((exp) => exp.name);
      },

      allExpanded() {
        return (
          this.expandableShown.length > 0 &&
          this.expandableShown.every((name) => this.opened.includes(name))
        );
      },

      expandAllTitle() {
        return this.expandableShown.length
          ? null
          : 'Nothing to expand: no experiment shown has problems or running VMs';
      },

      // rows matching the search (a plain substring match)
      rows() {
        const search = this.searchName.toLowerCase();
        return this.experiments.filter((exp) =>
          exp.name.toLowerCase().includes(search),
        );
      },

      searchSuggestions() {
        return this.rows.map((exp) => exp.name);
      },

      emptyText() {
        if (stillLoading(this.loaded, this.experiments)) {
          return loadingText('state of health');
        }
        if (this.experiments.length === 0) return 'No experiments found';
        return 'No experiments match your search';
      },
    },

    methods: {
      toggleProblems(name) {
        this.opened = this.opened.includes(name)
          ? this.opened.filter((n) => n !== name)
          : [...this.opened, name];
      },

      // opens every row shown that can open, or closes every open row once
      // they all are
      toggleAll() {
        if (this.allExpanded) {
          this.opened = [];
          return;
        }
        const closed = this.expandableShown.filter(
          (name) => !this.opened.includes(name),
        );
        this.opened = [...this.opened, ...closed];
      },

      // what an open row lists first: its problems, else its VMs
      detailName(row, capital = false) {
        if (problemCount(row) === 0) return 'VMs';
        return capital ? 'Problems' : 'problems';
      },

      vmList(name) {
        return this.vmLists[name] ?? noVmList();
      },

      setFailingOnly(name, on) {
        this.vmLists[name] ??= noVmList();
        this.vmLists[name].failingOnly = on;
      },

      // the tabs an open row shows, in order
      detailTabs(row) {
        const tabs = [];
        if (problemCount(row) > 0) tabs.push('problems');
        if (row.running) tabs.push('vms');
        return tabs;
      },

      // The tab picked in an open row while that tab shows. Without one,
      // b-tabs shows the first tab.
      openTab(row) {
        const picked = this.detailTab[row.name];
        return this.detailTabs(row).includes(picked) ? picked : undefined;
      },

      pickTab(row, tab) {
        if (this.detailTabs(row).includes(tab)) this.detailTab[row.name] = tab;
        else delete this.detailTab[row.name];
      },

      // Loads the VMs of an open row of a running experiment, keeping the
      // rows it shows until the new ones come. With VM_LOADS_AT_ONCE reads
      // under way, the row waits in the queue and shows that it is loading.
      loadVms(name) {
        if (this.leaving || !this.find(name)?.running) return;
        this.vmLists[name] ??= noVmList();
        if (
          this.vmRequests.has(name) ||
          this.vmRequests.size < VM_LOADS_AT_ONCE
        ) {
          this.fetchVms(name);
          return;
        }
        this.vmLists[name].loading = true;
        if (!this.vmQueue.includes(name)) this.vmQueue.push(name);
      },

      // starts the queued reads that the free requests allow
      nextVms() {
        while (
          this.vmQueue.length &&
          this.vmRequests.size < VM_LOADS_AT_ONCE &&
          !this.leaving
        ) {
          const name = this.vmQueue.shift();
          if (!this.opened.includes(name)) continue;
          if (this.find(name)?.running) this.fetchVms(name);
          else if (this.vmLists[name]) this.vmLists[name].loading = false;
        }
      },

      async fetchVms(name) {
        this.vmRequests.get(name)?.abort();
        const controller = new AbortController();
        this.vmRequests.set(name, controller);
        this.vmLists[name] ??= noVmList();
        const list = this.vmLists[name];
        list.loading = true;
        try {
          const res = await experimentsApi.listSohVms(name, controller.signal);
          if (controller.signal.aborted) return;
          const { vms, ...states } = res?.data ?? {};
          list.rows = vms ?? [];
          list.states = states;
          list.error = '';
        } catch (err) {
          if (controller.signal.aborted || err?.code === 'ERR_CANCELED') {
            return;
          }
          list.error = `Could not load the VMs: ${errorLine(err)}`;
        } finally {
          if (this.vmRequests.get(name) === controller) {
            this.vmRequests.delete(name);
            list.loading = false;
            this.nextVms();
          }
        }
      },

      openCard(experiment, vm, opener) {
        this.card = { active: true, experiment, vm, opener };
      },

      // closes the card and gives focus back to what opened it, or to the
      // toggle of its row when that control is gone
      closeCard() {
        const { experiment, opener } = this.card;
        this.card = { active: false, experiment: '', vm: '', opener: null };
        this.$nextTick(() => {
          const target = opener?.isConnected
            ? opener
            : this.$el.querySelector(
                `[data-soh-toggle="${CSS.escape(experiment)}"]`,
              );
          target?.focus();
        });
      },

      // whether the Last Check column shows the bar of a soh run
      sohBarShown(row) {
        return (
          (!!row.soh_running || !!row.pending) &&
          progressActive(row.soh_progress)
        );
      },

      clockTime,
      expandable,
      problemCount,
      problems,
      reachabilityShare,
      trend(row) {
        return trend(row, this.trendRuns);
      },
      verdictLabel(row) {
        return verdictLabel(row);
      },
      active: sohActive,
      segments: vmSegments,

      verdictInfo(row) {
        return VERDICTS[verdict(row)];
      },

      verdictTitle(row) {
        if (row.error) return `Could not read the results: ${row.error}`;
        if (row.vms_error)
          return `VM states are not available: ${row.vms_error}`;
        return '';
      },

      sortByVerdict(a, b, asc) {
        const diff =
          VERDICTS[verdict(a)].rank - VERDICTS[verdict(b)].rank ||
          a.name.localeCompare(b.name);
        return asc ? diff : -diff;
      },

      sortByFailing(a, b, asc) {
        const failing = (row) => (sohActive(row) ? row.checks.failing : -1);
        const diff = failing(a) - failing(b) || a.name.localeCompare(b.name);
        return asc ? diff : -diff;
      },

      rowClass(row) {
        switch (verdict(row)) {
          case 'degraded':
            return 'row-attn';
          case 'failing':
            return 'row-warn';
          default:
            return '';
        }
      },

      statusDecorator(status) {
        switch (status) {
          case 'started':
            return 'is-success';
          case 'stopped':
            return 'is-danger';
          default:
            return 'is-warning';
        }
      },

      toneClass(row) {
        switch (verdict(row)) {
          case 'degraded':
            return 't-bad';
          case 'failing':
            return 't-warn';
          default:
            return '';
        }
      },

      toneColor(row) {
        return TONES[verdict(row)] ?? TONES.healthy;
      },

      // why a row's VM states may be out of date
      staleTitle(row) {
        const at = Date.parse(row.vms_observed_at);
        const when = Number.isFinite(at)
          ? ` read at ${new Date(at).toLocaleTimeString()}`
          : '';
        return `minimega was busy. Showing the VM states${when}`;
      },

      // why the VM states that an open row lists are missing or old, or ''
      vmsNote(name) {
        const { states } = this.vmList(name);
        if (states.vms_error) {
          return `VM states are not available: ${states.vms_error}`;
        }
        return states.vms_stale ? this.staleTitle(states) : '';
      },

      healthCaption(row) {
        const total = row.vms?.total ?? 0;
        const vms = plural(total, 'VM');
        if (!row.running) return `${vms}, not running`;
        if (row.status !== 'started') return `${vms}, ${row.status}`;
        if (!row.vms?.known) return `${vms}, states unavailable`;
        return vmSegments(row)
          .map((seg) => `${seg.count} ${seg.label}`)
          .join(', ');
      },

      trendLabel(row) {
        const values = this.trend(row);
        return `Failing checks over the last ${values.length} runs: ${values.join(', ')}`;
      },

      sparkLine(row) {
        return sparkPoints(this.trend(row), this.spark.width, this.spark.height)
          .map(([x, y]) => `${x},${y}`)
          .join(' ');
      },

      sparkArea(row) {
        const { width, height } = this.spark;
        return `0,${height} ${this.sparkLine(row)} ${width},${height}`;
      },

      sparkLast(row) {
        return sparkPoints(
          this.trend(row),
          this.spark.width,
          this.spark.height,
        ).at(-1);
      },

      ago(time) {
        return relativeTime(time);
      },

      lastCheckNote(row) {
        if (!row.configured) return 'soh app not in scenario';
        if (!row.running || row.status !== 'started') {
          return row.soh_disabled
            ? 'soh app disabled: runs only when started by hand'
            : 'starts after post-start';
        }
        if (row.soh_running) return 'first run in progress…';
        if (row.soh_initialized) return 'no results yet';
        return row.soh_disabled
          ? 'soh app disabled: not run yet'
          : 'waiting for the first run';
      },

      // why Run SOH is greyed out, or '' when it is not
      runBlocked(row) {
        const reason = this.runBlockedReason(row);
        return reason && `Cannot run SOH: ${reason}`;
      },

      runBlockedReason(row) {
        if (!roleAllowed('experiments/trigger', 'create', row.name)) {
          return 'your role cannot run it on this experiment';
        }
        if (!row.configured) return 'the soh app is not in the scenario';
        if (!row.running || row.status !== 'started') {
          return 'the experiment is not running';
        }
        if (row.soh_running && !row.soh_initialized) {
          return 'it is still running its first checks';
        }
        if (row.soh_running || row.pending) return 'it is running';
        if (!row.soh_initialized && !row.soh_disabled) {
          return 'it is waiting for the first run (starts after post-start)';
        }
        return '';
      },

      runLabel(row) {
        const blocked = this.runBlocked(row);
        if (blocked) return blocked;
        // a disabled soh app never runs at post-start, so the user starts it
        if (row.soh_disabled && !row.soh_initialized) {
          return `Run SOH on ${row.name}: the soh app is disabled in the scenario and has not run. Run SOH starts it manually.`;
        }
        return `Run SOH on ${row.name}`;
      },

      runSoh(row) {
        if (this.runBlocked(row)) return;

        row.pending = true;
        row.soh_progress = sendingProgress('soh');
        clearTimeout(row.pendingTimer);
        row.pendingTimer = setTimeout(
          () => this.settle(row),
          PENDING_TIMEOUT_MS,
        );
        this.liveRows.touch(row.name);

        experimentsApi.triggerApps(row.name, 'soh').catch((err) => {
          this.settle(row);
          useErrorNotification(err);
        });
      },

      // ends the wait for a run asked for, and its "Sending" bar
      settle(row) {
        clearTimeout(row.pendingTimer);
        row.pending = false;
        if (isSending(row.soh_progress)) row.soh_progress = undefined;
      },

      shownProblems(row) {
        const all = problems(row);
        return this.showAll[row.name] ? all : all.slice(0, PROBLEMS_SHOWN);
      },

      hiddenProblems(row) {
        return this.showAll[row.name]
          ? 0
          : Math.max(0, problems(row).length - PROBLEMS_SHOWN);
      },

      truncated(row) {
        return (row.checks?.failing ?? 0) > (row.failing_checks?.length ?? 0);
      },

      find(name) {
        return this.experiments.find((exp) => exp.name === name);
      },

      // Loads the summary, then the VMs of the open rows that it says run. A
      // poll lets a VM list that is still loading finish.
      async reload(options = {}) {
        await this.loader.load(options);
        for (const name of this.opened) {
          if (options.poll && this.vmRequests.has(name)) continue;
          this.loadVms(name);
        }
      },

      reloadSoon() {
        clearTimeout(this.reloadTimer);
        this.reloadTimer = setTimeout(
          () => this.reload({ force: true }),
          RELOAD_DELAY_MS,
        );
      },

      // keeps a running soh run's results coming in while someone watches
      pollRunning() {
        if (this.loader.loading || !inForeground()) return;
        if (this.experiments.some((exp) => exp.soh_running || exp.pending)) {
          this.reload({ poll: true });
        }
      },

      handleWs(msg) {
        const type = msg.resource?.type;
        const action = msg.resource?.action;

        if (type === 'experiment') {
          this.handleExperiment(msg.resource.name, action, msg.result, msg.seq);
          return;
        }

        const run = sohRunMessage(msg);
        if (run) {
          this.handleSoh(run.name, run.action, run.body, msg.seq);
          return;
        }

        if (type === 'experiment/vm' && VM_STATE_ACTIONS.has(action)) {
          const [expName] = msg.resource.name.split('/');
          if (this.find(expName)?.running) this.reloadSoon();
        }
      },

      // whether the row shows the bar in place of its status
      progressShown(row) {
        return (
          row.status === 'starting' ||
          row.status === 'stopping' ||
          progressActive(row.progress)
        );
      },

      handleExperiment(name, action, result, seq) {
        const exp = this.find(name);
        const next = afterMessage(
          {
            progress: exp && listedProgress(exp),
            failure: this.failures[name],
          },
          action,
          result,
        );
        if (next.failure) this.failures[name] = next.failure;
        else delete this.failures[name];

        switch (action) {
          case 'starting':
          case 'stopping':
            if (exp) {
              this.liveRows.touch(name, seq);
              exp.status = action;
              exp.progress = next.progress;
            }
            break;
          case 'progress':
            if (exp) exp.progress = next.progress;
            break;
          case 'errorStarting':
          case 'errorStopping':
            if (exp) {
              exp.progress = undefined;
              if (action === 'errorStarting') exp.running = false;
              exp.status = exp.running ? 'started' : 'stopped';
            }
            showError(
              `The ${name} experiment did not ${action === 'errorStarting' ? 'start' : 'stop'}`,
              next.failure && result ? failureLabel(result) : '',
            );
            this.reloadSoon();
            break;
          case 'start':
          case 'stop':
            if (exp) exp.progress = next.progress;
            this.reloadSoon();
            break;
          case 'create':
          case 'update':
          case 'delete':
            this.reloadSoon();
            break;
        }
      },

      handleSoh(name, action, result, seq) {
        const exp = this.find(name);
        if (!exp) return;
        if (!SOH_ACTIONS.has(action)) {
          debug('unhandled soh app message', action);
          return;
        }

        this.settle(exp);
        exp.soh_progress = sohAfterMessage(
          { progress: exp.soh_progress },
          action,
          result,
        ).progress;

        switch (action) {
          case 'start':
            this.liveRows.touch(name, seq);
            exp.soh_running = true;
            break;
          case 'progress':
            exp.soh_running = true;
            break;
          case 'success':
          case 'canceled':
            this.reloadSoon();
            break;
          case 'error':
            this.reloadSoon();
            showError(
              `State of Health run failed for ${name}`,
              result?.error ?? '',
            );
            break;
        }
      },
    },
  };
</script>

<style scoped>
  /* as on the Disks and Hosts pages: the controls drop below the counts
     together when both do not fit on one row */
  .level.soh-toolbar {
    flex-wrap: wrap;
    gap: 0.75rem;
    margin: 12px 0;
  }

  .soh-toolbar .level-right {
    margin-left: auto;
  }

  /* the text-on-dark red and yellow: 7:1 or more on the page and the rows */
  .t-bad {
    color: #fde0e5;
  }

  .t-warn {
    color: #ffe59c;
  }

  :deep(th) {
    white-space: nowrap;
  }

  :deep(td) {
    vertical-align: middle !important;
  }

  :deep(tr.row-attn td:first-child) {
    box-shadow: inset 3px 0 0 #ff9aac;
  }

  :deep(tr.row-warn td:first-child) {
    box-shadow: inset 3px 0 0 #ffad33;
  }

  .exp-cell {
    display: flex;
    align-items: center;
    gap: 0.25rem;
  }

  /* the toggle of a row's problem list, or the space it would take */
  .problems-toggle {
    flex: none;
    width: 1.5rem;
  }

  .problems-toggle .icon {
    transition: transform 0.15s;
  }

  .problems-toggle .icon.is-expanded {
    transform: rotate(90deg);
  }

  .exp-name a {
    font-weight: 600;
  }

  .sub {
    font-size: 0.76rem;
    color: #e6e6e6;
    white-space: nowrap;
  }

  .note {
    white-space: normal;
    max-width: 9rem;
  }

  .big {
    font-size: 1.05rem;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }

  .big .of {
    font-weight: 400;
    color: #e6e6e6;
  }

  .num {
    font-variant-numeric: tabular-nums;
  }

  .dash {
    color: #e6e6e6;
  }

  /* every status tag and progress bar has one width, so rows line up */
  .status-width {
    min-width: 7.5rem;
  }

  .starting {
    width: 7.5rem;
    margin-inline: auto;
  }

  .status-failure {
    margin-top: 0.25rem;
  }

  .soh-progress {
    width: 7.5rem;
    margin-top: 0.25rem;
  }

  .verdict {
    gap: 0.35em;
  }

  .tag.is-unconfigured {
    background: transparent;
    color: whitesmoke;
    border: 1px solid #9a9a9a;
  }

  .health-cell {
    width: 13rem;
  }

  .health-bar {
    display: flex;
    height: 10px;
    border-radius: 2px;
    overflow: hidden;
    background: #8a8a8a;
    margin-bottom: 0.3rem;
  }

  .health-bar span {
    flex-basis: 0;
    min-width: 3px;
  }

  .vms-stale {
    font-style: italic;
  }

  .health-caption b {
    color: whitesmoke;
  }

  .health-caption b.seg-failing {
    color: #ffe59c;
  }

  .health-caption b.seg-down {
    color: #fde0e5;
  }

  .sparkline {
    display: block;
    overflow: visible;
  }

  .actions {
    display: inline-flex;
    gap: 5px;
  }

  .detail-head {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem 1rem;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 0.5rem;
  }

  .detail-head h4 {
    margin: 0 !important;
    color: whitesmoke;
    font-size: 1rem;
  }

  /* beats Buefy's light detail row */
  .soh-overview :deep(.b-table .table tr.detail) {
    background: #3b3b3b;
    box-shadow: inset 0 2px 4px rgba(0, 0, 0, 0.35);
  }

  .soh-overview :deep(.b-table .table tr.detail .detail-container) {
    padding: 0.75rem 1rem 1rem 2.2rem;
  }

  .detail-tabs :deep(.tabs) {
    margin-bottom: 0.5rem;
  }

  .detail-tabs :deep(.tab-content) {
    padding: 0;
  }

  table.problems {
    width: 100%;
    font-size: 0.86rem;
    border-collapse: collapse;
    background: transparent !important;
    margin-bottom: 0;
  }

  table.problems th {
    color: #e6e6e6 !important;
    font-weight: 600;
    text-align: left;
    border-bottom: 1px solid #5f5f5f !important;
    padding: 0.3rem 0.6rem !important;
  }

  table.problems td {
    padding: 0.32rem 0.6rem !important;
    border-bottom: 1px solid #4a4a4a !important;
    color: #eee;
  }

  table.problems th.has-text-right {
    text-align: right;
  }

  .kind {
    display: inline-block;
    padding: 0 0.4em;
    border-radius: 3px;
    background: #555;
    color: #fff;
    font-size: 0.72rem;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    white-space: nowrap;
  }

  .mono {
    font-family: monospace;
  }

  .hint {
    font-size: 0.8rem;
    color: #e6e6e6;
  }

  .hint a {
    color: #d0ecf3;
  }

  .legend {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: 0.4rem 1.4rem;
    margin-top: 1rem;
    font-size: 1rem;
    color: whitesmoke;
  }

  .legend i {
    display: inline-block;
    width: 0.9em;
    height: 0.9em;
    margin-right: 0.45em;
    border-radius: 50%;
    border: 1px solid #777;
    vertical-align: -0.05em;
  }
</style>
