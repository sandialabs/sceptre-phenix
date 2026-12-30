<template>
  <div>
    <b-modal
      :model-value="card.active"
      has-modal-card
      trap-focus
      width="96rem"
      :aria-label="`State of Health of VM ${card.vm}`"
      @close="closeCard">
      <soh-vm-card
        v-if="card.active"
        ref="vmCard"
        :experiment="$route.params.id"
        :vm="card.vm"
        :node="cardNode"
        @close="closeCard">
        <template v-if="canPatchVm(card.vm)" #actions>
          <b-tooltip
            label="edit notes/labels"
            type="is-light"
            position="is-left"
            :delay="400">
            <b-button
              aria-label="Edit notes and labels"
              class="button is-light"
              icon-left="tag"
              @click="editTags" />
          </b-tooltip>
          <b-tooltip
            label="customize style"
            type="is-light"
            position="is-left"
            :delay="400">
            <b-button
              aria-label="Customize style"
              class="button is-light soh-style-button"
              icon-left="paintbrush"
              @click="
                (event) => showStyleModal(card.vm, event.currentTarget)
              " />
          </b-tooltip>
        </template>
      </soh-vm-card>
    </b-modal>
    <b-modal
      :model-value="styleModal.active"
      has-modal-card
      trap-focus
      @close="closeStyleModal">
      <div class="modal-card">
        <header class="modal-card-head">
          <h2 class="modal-card-title">{{ styleModal.vm }} Style</h2>
        </header>
        <section class="modal-card-body">
          <div class="columns is-vcentered">
            <div class="column is-three-quarters">
              <h3 class="title is-6 mb-2">Fill Color</h3>
              <b-field grouped>
                <b-switch :left-label="true" v-model="styleModal.overrideFill"
                  >Override</b-switch
                >
                <b-colorpicker
                  :append-to-body="true"
                  :disabled="!styleModal.overrideFill"
                  v-model="styleModal.fill" />
              </b-field>

              <h3 class="title is-6 mb-2">Stroke Color</h3>
              <b-field grouped>
                <b-switch :left-label="true" v-model="styleModal.overrideStroke"
                  >Override</b-switch
                >
                <b-colorpicker
                  :append-to-body="true"
                  :disabled="!styleModal.overrideStroke"
                  v-model="styleModal.stroke" />
              </b-field>

              <h3 class="title is-6 mb-2">Stroke Style</h3>
              <b-field grouped>
                <b-switch :left-label="true" v-model="styleModal.overrideDash"
                  >Override</b-switch
                >
                <b-select
                  aria-label="Stroke style"
                  :disabled="!styleModal.overrideDash"
                  v-model="styleModal.dash">
                  <option value="solid">Solid</option>
                  <option value="dashed">Dashed</option>
                  <option value="dotted">Dotted</option>
                </b-select>
              </b-field>
            </div>
            <div class="column has-text-centered">
              <p>Preview:</p>
              <div
                class="soh-style-preview"
                :class="{ 'is-simple': legendMode === 'simple' }"
                :style="stylePreview"
                aria-hidden="true">
                <span
                  v-if="legendMode === 'simple'"
                  class="soh-style-preview-circle">
                  <img
                    v-if="stylePreviewIcon"
                    class="soh-style-preview-icon"
                    :src="stylePreviewIcon"
                    alt="" />
                </span>
                <span class="soh-style-preview-name">{{ styleModal.vm }}</span>
              </div>
            </div>
          </div>
        </section>
        <footer class="modal-card-foot buttons is-right">
          <b-button label="Close" @click="closeStyleModal()" />
          <b-button
            v-if="canPatchVm(styleModal.vm)"
            label="Save"
            type="is-primary"
            @click="saveStyle()" />
        </footer>
      </div>
    </b-modal>
    <div class="soh-header">
      <div class="buttons soh-nav">
        <router-link class="button is-dark" :to="{ name: 'sohoverview' }">
          <b-icon icon="arrow-left" />
          <span>Back to State of Health</span>
        </router-link>
        <router-link
          class="button is-dark"
          :to="{
            name: 'experiment',
            params: { id: $route.params.id },
            state: { running: running },
          }">
          <b-icon icon="flask" />
          <span>Go to experiment</span>
        </router-link>
      </div>
      <span class="soh-title"
        >State of Health for Experiment: {{ $route.params.id }}</span
      >
    </div>
    <div>
      <!-- the tab bar only appears when there is a second tab to switch to -->
      <b-tabs :class="{ 'single-tab': !flows }">
        <b-tab-item label="Topology Graph">
          <div class="soh-topology">
            <div class="soh-graph-head">
              <div class="soh-counts" aria-live="polite">
                <span class="soh-count" title="VMs shown by the current filter">
                  <b>{{ vmCount }}</b> {{ pluralWord(vmCount, 'VM') }}
                </span>
                <span
                  class="soh-count"
                  title="VLANs shown by the current filter">
                  <b>{{ vlanCount }}</b>
                  {{ pluralWord(vlanCount, 'VLAN') }}
                </span>
              </div>
              <div class="soh-controls">
                <div
                  class="soh-filter"
                  role="radiogroup"
                  aria-label="Which VMs the graph shows">
                  <b-radio
                    v-model="radioButton"
                    name="soh-filter"
                    native-value="all"
                    type="is-light"
                    >All</b-radio
                  >
                  <b-radio
                    v-model="radioButton"
                    name="soh-filter"
                    native-value="running"
                    type="is-light"
                    >Running</b-radio
                  >
                  <b-radio
                    v-model="radioButton"
                    name="soh-filter"
                    native-value="notrunning"
                    type="is-light"
                    >Not running</b-radio
                  >
                  <b-radio
                    v-model="radioButton"
                    name="soh-filter"
                    native-value="notboot"
                    type="is-light"
                    >Not booted</b-radio
                  >
                  <b-radio
                    v-model="radioButton"
                    name="soh-filter"
                    native-value="notdeploy"
                    type="is-light"
                    >Not deployed</b-radio
                  >
                  <b-radio
                    v-model="radioButton"
                    name="soh-filter"
                    native-value="external"
                    type="is-light"
                    >External / HIL</b-radio
                  >
                </div>
                <div class="soh-actions">
                  <div class="buttons">
                    <b-button
                      @click="reload"
                      type="is-light"
                      :loading="pageStatus.loading"
                      :disabled="pageStatus.loading"
                      >Refresh Network</b-button
                    >
                    <b-button
                      v-if="!canRunSoh"
                      type="is-light"
                      disabled
                      :aria-describedby="sohNote ? 'soh-run-note' : null"
                      >{{ sohState }}</b-button
                    >
                    <b-button
                      v-else-if="canTriggerSoh"
                      @click="execSoH"
                      type="is-light"
                      :aria-describedby="sohNote ? 'soh-run-note' : null"
                      >Run SOH</b-button
                    >
                  </div>
                  <experiment-progress
                    v-if="sohBarShown"
                    class="soh-progress"
                    :name="$route.params.id"
                    :progress="sohProgress"
                    :failure="sohFailure" />
                </div>
              </div>
              <div class="soh-links">
                <b-tooltip
                  label="State of Health documentation"
                  type="is-light"
                  position="is-left"
                  :delay="500">
                  <a
                    class="button is-light soh-docs-link"
                    :href="docsPage('state-of-health')"
                    target="_blank"
                    rel="noopener"
                    aria-label="State of Health documentation">
                    <b-icon icon="book" />
                  </a>
                </b-tooltip>
                <b-tooltip
                  v-if="roleAllowed('experiments', 'get', $route.params.id)"
                  label="view SCORCH runs"
                  type="is-light"
                  position="is-left"
                  :delay="500">
                  <router-link
                    class="button is-light scorch-link"
                    :aria-label="`View SCORCH runs for experiment ${$route.params.id}`"
                    :to="{
                      name: 'scorchruns',
                      params: { id: $route.params.id },
                    }">
                    <b-icon icon="fire" />
                  </router-link>
                </b-tooltip>
              </div>
              <p v-if="sohNote" id="soh-run-note" class="soh-run-note">
                {{ sohNote }}
              </p>
            </div>
            <ul
              class="soh-legend"
              :class="{ 'is-simple': legendMode === 'simple' }"
              aria-label="Legend">
              <li>
                <img :src="vlanIcon" alt="" />
                <span>VLAN segment</span>
              </li>
              <li v-for="item in legend" :key="item.label">
                <span
                  class="soh-legend-swatch"
                  :style="{ '--swatch': item.color }"
                  aria-hidden="true" />
                <span>{{ item.label }}</span>
              </li>
              <li>
                <span class="soh-legend-swatch is-failing" aria-hidden="true" />
                <span>Checks failing</span>
              </li>
            </ul>
            <div class="soh-graph-box">
              <div class="soh-graph-bar">
                <soh-layout-select
                  :model-value="layoutDrawn"
                  :options="layoutChoices"
                  :busy="layoutBusy"
                  :disabled="noNodes"
                  @update:model-value="pickLayout" />
                <soh-node-mode-select v-model="nodeMode" :disabled="noNodes" />
                <span v-if="layoutOffNote" class="soh-layout-note">
                  {{ layoutOffNote }}
                </span>
                <div class="soh-graph-bar-end">
                  <b-autocomplete
                    v-model="findText"
                    class="soh-find"
                    size="is-small"
                    icon="search"
                    placeholder="Find a node"
                    aria-label="Find a node"
                    field="text"
                    keep-first
                    :data="findMatches"
                    :disabled="drawn == null"
                    @select="pickNode"
                    @keydown.esc="highlight = null">
                    <template #empty>No node has this name</template>
                  </b-autocomplete>
                  <b-tooltip label="Zoom in" type="is-dark" :delay="400">
                    <b-button
                      type="is-light"
                      icon-left="plus"
                      aria-label="Zoom in"
                      :disabled="drawn == null"
                      @click="$refs.flow?.zoomIn()" />
                  </b-tooltip>
                  <b-tooltip label="Zoom out" type="is-dark" :delay="400">
                    <b-button
                      type="is-light"
                      icon-left="minus"
                      aria-label="Zoom out"
                      :disabled="drawn == null"
                      @click="$refs.flow?.zoomOut()" />
                  </b-tooltip>
                  <b-tooltip
                    label="Fit the whole graph in view"
                    type="is-dark"
                    :delay="400">
                    <b-button
                      type="is-light"
                      icon-left="expand"
                      :disabled="drawn == null || layoutBusy"
                      @click="$refs.flow?.fit(true)"
                      >Fit</b-button
                    >
                  </b-tooltip>
                  <soh-download-menu
                    :disabled="drawn == null || layoutBusy"
                    :busy="exporting"
                    @download="download" />
                </div>
              </div>
              <div
                v-if="layoutStale"
                class="soh-stale notification is-warning mb-0"
                role="alert">
                <span>{{ updatedMessage }}</span>
                <b-button type="is-dark" size="is-small" @click="reloadPage"
                  >Reload</b-button
                >
              </div>
              <!-- sized to the room left in the window (fitGraphView) -->
              <div ref="graphView" class="soh-graph-view">
                <div v-if="noNodes" class="soh-graph-empty">
                  <h2 class="title">
                    There are no nodes matching your filter criteria!
                  </h2>
                </div>
                <soh-flow-graph
                  v-else-if="drawn"
                  ref="flow"
                  :nodes="drawn.nodes"
                  :edges="drawn.edges"
                  :layout="drawn.layout"
                  :running="running"
                  :vlan-ids="vlanIds"
                  :highlight="highlight"
                  :mode="drawn.mode"
                  :fit-key="`${drawn.layoutId} ${drawn.mode} ${drawn.filter}`"
                  :label="`Topology graph for experiment ${$route.params.id}`"
                  @open="openCard" />
              </div>
            </div>
          </div>
        </b-tab-item>
        <b-tab-item v-if="flows" label="Network Volume">
          <div
            style="
              margin-top: 10px;
              border: 2px solid whitesmoke;
              background: #333;
            ">
            <div id="chord" ref="chord"></div>
          </div>
        </b-tab-item>
      </b-tabs>
    </div>
  </div>
</template>
<script>
  import { defineAsyncComponent, markRaw, toRef } from 'vue';
  import { LONG_TOAST_DURATION } from '@/utils/toast.js';
  import { BColorpicker } from 'buefy';
  import FileSaver from 'file-saver';
  import { roleAllowed } from '@/utils/rbac.js';
  import * as d3 from 'd3';
  import ExperimentProgress from '@/components/ExperimentProgress.vue';
  import VmLabelsModal from '@/components/VMLabelsModal.vue';
  import SohDownloadMenu from '@/components/soh/SohDownloadMenu.vue';
  import SohFlowGraph from '@/components/soh/SohFlowGraph.vue';
  import SohLayoutSelect from '@/components/soh/SohLayoutSelect.vue';
  import SohNodeModeSelect from '@/components/soh/SohNodeModeSelect.vue';
  import {
    CARD_ACCENTS,
    DEFAULT_NODE_MODE,
    NODE_MODES,
    SOH_STYLE_LABEL_KEY,
    STATUS_LABELS,
    cardAccent,
    countVlans,
    countVms,
    dotCenters,
    isVlan,
    layoutInput,
    parseNodeStyle,
  } from '@/utils/soh/graph.js';
  import {
    cardDefaults,
    cardStyle,
    osIconKey,
    simpleLook,
  } from '@/utils/soh/flowModel.js';
  import {
    FALLBACK_LAYOUT,
    clearLayoutPref,
    findLayout,
    hasLayoutPref,
    layoutNote,
    layoutOptions,
    readLayoutPref,
    resolveLayout,
    runLayout,
    saveLayoutPref,
  } from '@/utils/soh/layouts.js';
  import { NODE_ICONS } from '@/utils/soh/nodeIcons.js';
  import { UPDATED_MESSAGE, isChunkLoadError } from '@/utils/staleChunk.js';
  import {
    SOH_POLL_MS,
    isSending,
    mergeProgress,
    progressActive,
    sendingProgress,
    sohAfterMessage,
  } from '@/utils/experimentProgress.js';

  import * as experimentsApi from '@/api/experiments.js';
  import * as vlansApi from '@/api/vlans.js';
  import * as vmsApi from '@/api/vms.js';
  import { showError, useErrorNotification } from '@/utils/errorNotif';
  import { inForeground } from '@/utils/foreground.js';
  import { startPoll } from '@/utils/freshness.js';
  import { createPageLoader, pageStatus } from '@/utils/pageLoader.js';
  import { usePhenixStore } from '@/store.js';
  import { useViewPrefs } from '@/utils/viewPrefs.js';
  import {
    addWsHandler,
    onWsReconnect,
    removeWsHandler,
  } from '@/utils/websocket';
  import { docsPage } from '@/utils/docs.js';
  import { plural, pluralWord } from '@/utils/plural.js';
  import { roomInWindow } from '@/utils/viewportFit.js';

  // the saved stroke-dasharray of each line style; the old circle nodes set
  // these numbers, and saved styles keep them
  const DASH_CSS = {
    solid: 'stroke-dasharray: 0; ',
    dashed: 'stroke-dasharray: 3 2.236; ',
    dotted: 'stroke-dasharray: 0 2.094; stroke-linecap: round; ',
  };

  // the experiment/vm actions that change a VM's status on the graph
  const VM_STATUS = {
    start: 'running',
    stop: 'notrunning',
    shutdown: 'notrunning',
    delete: 'notdeploy',
  };

  // What a load of the graph shares with the one drawn when the layout can
  // stay: the same nodes, with the names that its group boxes show, and the
  // same edges.
  const graphKey = (nodes, edges) =>
    `${(nodes ?? []).map((n) => `${n.id}:${n.label}`).join(',')}|` +
    (edges ?? []).map((e) => `${e.id}:${e.source}-${e.target}`).join(',');

  const isObject = (value) => typeof value === 'object' && value !== null;

  export default {
    components: {
      BColorpicker,
      ExperimentProgress,
      SohDownloadMenu,
      SohFlowGraph,
      SohLayoutSelect,
      SohNodeModeSelect,
      SohVmCard: defineAsyncComponent(
        () => import('@/components/soh/SohVmCard.vue'),
      ),
    },
    setup() {
      // the status filter and the node display are the user's choice for
      // every experiment
      const { prefs } = useViewPrefs(
        'soh-graph',
        usePhenixStore().username,
        { filter: 'all', nodes: DEFAULT_NODE_MODE },
        {
          rules: {
            filter: ['all', ...Object.keys(STATUS_LABELS)],
            nodes: NODE_MODES,
          },
        },
      );
      return {
        radioButton: toRef(prefs, 'filter'),
        nodeMode: toRef(prefs, 'nodes'),
        roleAllowed,
        // the page's load state, for the Refresh Network button
        pageStatus,
        docsPage,
        pluralWord,
        updatedMessage: UPDATED_MESSAGE,
        vlanIcon: NODE_ICONS.vlan,
      };
    },
    mounted() {
      window.addEventListener('resize', this.fitGraphView);
      this.fitGraphView();
    },
    beforeUnmount() {
      window.removeEventListener('resize', this.fitGraphView);
      removeWsHandler(this.handleWs);
      this.offWsReconnect?.();
      this.stopPoll?.();
      this.tagsRequest?.abort();
      // a layout still computing must not draw into the next page
      this.graphGen = (this.graphGen ?? 0) + 1;
      this.loader.stop();
    },

    async created() {
      addWsHandler(this.handleWs);
      // the end of a run, or a start or stop, may have been missed
      this.offWsReconnect = onWsReconnect(() => this.reloadWithVlans(), {
        spread: true,
      });
      this.statusFilter = this.radioButton === 'all' ? '' : this.radioButton;
      // not cached: the graph is laid out again on a load with new nodes
      this.loader = createPageLoader({
        fetch: async (signal) => {
          return (
            await experimentsApi.getSoh(
              this.$route.params.id,
              this.statusFilter,
              signal,
            )
          ).data;
        },
        apply: (state) => {
          this.applyNetwork(state);
          this.loaded = true;
          // the graph and chord containers render with the new data
          this.$nextTick(() => {
            // a Network Volume tab can appear and push the graph down
            this.fitGraphView();
            this.generateGraph();
            if (this.flows) this.generateChord();
            this.loadVlanIds();
          });
        },
      });
      await this.loader.start();
    },

    methods: {
      handleWs(msg) {
        switch (msg.resource.type) {
          case 'experiment': {
            if (msg.resource.name != this.$route.params.id) {
              return;
            }

            switch (msg.resource.action) {
              case 'stop':
              case 'start': {
                this.reloadWithVlans();
                break;
              }
            }

            break;
          }

          // the broker announces app runs as `apps/<app>`: start, progress,
          // then success, error, or canceled
          case 'apps/soh': {
            if (msg.resource.name != this.$route.params.id) {
              return;
            }
            this.handleSoh(msg.resource.action, msg.result);
            break;
          }

          case 'experiment/vm': {
            // exp_name/vm_name
            const [expName, vmName] = msg.resource.name.split('/');

            // Ignore this broadcast if it's not for this experiment, or
            // arrives before the graph does.
            if (expName != this.$route.params.id || !this.nodes) {
              return;
            }
            const status = VM_STATUS[msg.resource.action];
            if (status) this.setNodeStatus(vmName, status);
          }
        }
      },

      // a SOH run's bar and button follow its apps/soh messages
      handleSoh(action, body) {
        const next = sohAfterMessage(
          { progress: this.sohProgress, failure: this.sohFailure },
          action,
          body,
        );
        this.sohProgress = next.progress ?? null;
        this.sohFailure = next.failure ?? null;

        switch (action) {
          case 'start':
          case 'progress': {
            this.sohRunning = true;
            break;
          }

          case 'success':
          case 'canceled': {
            this.reload();
            this.sohRunning = false;
            break;
          }

          case 'error': {
            showError('Could not trigger the State of Health update.');
            this.reload();
            this.sohRunning = false;
            break;
          }
        }
      },

      // gives one VM a new status; the graph keeps every node where it is
      setNodeStatus(vmName, status) {
        if (!this.nodes.some((n) => n.label == vmName)) return;
        this.nodes = this.nodes.map((n) =>
          n.label == vmName ? { ...n, status } : n,
        );
        if (this.drawn) this.drawn = { ...this.drawn, nodes: this.nodes };
      },

      // The experiment's VLAN ID of each alias, by alias in lower case, read
      // once for each start and stop of the experiment, so the VLAN group
      // headings link to the VLANs page. The graph does not wait for it: the
      // headings change when the IDs come.
      async loadVlanIds() {
        const name = this.$route.params.id;
        if (this.vlanIds !== null || !roleAllowed('vlans', 'get', name)) return;
        this.vlanIds = {};
        const request = (this.vlansRequest = Symbol('vlans'));
        try {
          const { data } = await vlansApi.getExperimentVlans(name);
          if (request !== this.vlansRequest) return;
          const ids = {};
          for (const a of data?.experiment?.aliases ?? []) {
            const id = a.live || a.pinned;
            if (id) ids[String(a.alias).toLowerCase()] = id;
          }
          this.vlanIds = ids;
        } catch {
          // the headings stay plain text
        }
      },

      // reloads the network, then redraws the graph and chord diagram
      async updateNetwork(filter = '') {
        this.statusFilter = filter;
        await this.loader.load();
      },

      applyNetwork(state) {
        this.running = state.started;
        this.sohDisabled = Boolean(state.soh_disabled);
        this.sohInitialized = state.soh_initialized;
        this.sohRunning = state.soh_running;
        // the stored progress of a run in progress, as at its last phase
        if (state.soh_running && isObject(state.soh_progress)) {
          this.sohProgress =
            mergeProgress(this.sohProgress, {
              ...state.soh_progress,
              operation: 'soh',
            }) ?? null;
        } else if (!state.soh_running && !isSending(this.sohProgress)) {
          this.sohProgress = null;
        }

        this.nodes = state.nodes;
        this.edges = state.edges;

        // the server sends an empty matrix when the soh app recorded no flows
        this.flows = (state.host_flows?.length ?? 0) > 0;
        this.volume = this.flows
          ? Object.assign(state.host_flows, { names: state.hosts })
          : [];
      },

      // Lays out the graph with the chosen layout, for the boxes of the
      // chosen node display. Layouts load on demand and may take a moment,
      // so a newer call (a reload, another layout or display) supersedes one
      // still computing. A load with the same nodes and edges keeps the
      // layout drawn, and so every node where it is.
      async generateGraph() {
        const gen = (this.graphGen = (this.graphGen ?? 0) + 1);
        if (!this.nodes?.length) {
          this.drawn = null;
          this.layoutBusy = false;
          return;
        }

        const { id, notice } = resolveLayout(this.layout, this.nodes.length);
        // the default falls back quietly; a layout the user picked says why
        if (notice && this.layoutPicked && notice !== this.layoutNotice) {
          this.$buefy.toast.open({
            message: notice,
            type: 'is-warning',
            duration: LONG_TOAST_DURATION,
          });
        }
        this.layoutNotice = notice;

        const edges = this.edges ?? [];
        const key = graphKey(this.nodes, edges);
        const mode = this.nodeMode;
        const filter = this.statusFilter;
        if (
          this.drawn?.key === key &&
          this.drawn.layoutId === id &&
          this.drawn.mode === mode
        ) {
          this.drawn = { ...this.drawn, filter, nodes: this.nodes, edges };
          // an older call still computing no longer clears it
          this.layoutBusy = false;
          return;
        }

        const input = layoutInput(this.nodes, edges, mode);
        this.layoutBusy = true;
        let run;
        try {
          // let the spinner paint before a layout takes the page
          await this.$nextTick();
          await new Promise((resolve) => setTimeout(resolve, 20));
          if (gen !== this.graphGen) return;
          run = await runLayout(id, input, {
            onError: (err) => this.layoutFailed(err, id),
          });
        } catch (err) {
          useErrorNotification(err);
          return;
        } finally {
          if (gen === this.graphGen) this.layoutBusy = false;
        }
        if (gen !== this.graphGen) return;
        this.drawn = {
          key,
          layoutId: run.id,
          mode,
          filter,
          nodes: this.nodes,
          edges,
          // kept out of deep reactivity: Maps of every node's position
          layout: markRaw(run.result),
        };
      },

      layoutFailed(err, id) {
        // the server was updated while the page was open: a reload fixes it
        if (isChunkLoadError(err)) {
          this.layoutStale = true;
        } else {
          const label = findLayout(id)?.label ?? id;
          useErrorNotification(
            new Error(
              `The ${label} layout failed, so the graph uses the Force layout: ${err?.message ?? err}`,
            ),
          );
          // a pick that fails this way would fail again on the next visit
          if (this.layoutPicked) {
            clearLayoutPref();
            this.layoutPicked = false;
          }
        }
        this.layout = FALLBACK_LAYOUT;
      },

      // a layout the user picks is kept for the next visit
      pickLayout(id) {
        saveLayoutPref(id);
        this.layoutPicked = true;
        this.layout = id;
      },

      reloadPage() {
        window.location.reload();
      },

      // Sizes the graph to the room left in the window, so the whole page
      // fits without scrolling.
      fitGraphView() {
        const view = this.$refs.graphView;
        const room = roomInWindow(view);
        if (room == null) return;
        view.style.height = `${Math.max(Math.floor(room), 240)}px`;
      },

      // rings a node the user found and focuses its name button
      async pickNode(option) {
        if (!option) return;
        this.highlight = option.id;
        await this.$nextTick();
        await this.$refs.flow?.focusNode(option.id);
      },

      // opens the State of Health card of a VM; focus goes back to opener
      openCard(node, opener) {
        this.card = { active: true, vm: node.label, opener };
      },

      // closes the card and gives focus back to what opened it, or to Find
      // a node when that is gone, never to the page body
      closeCard() {
        const { opener } = this.card;
        this.tagsRequest?.abort();
        this.card = { active: false, vm: '', opener: null };
        this.$nextTick(() => {
          const target = opener?.isConnected ? opener : this.findInput();
          target?.focus();
        });
      },

      findInput() {
        return this.$el.querySelector('.soh-find input');
      },

      canPatchVm(vm) {
        return roleAllowed('vms', 'patch', `${this.$route.params.id}/${vm}`);
      },

      generateChord() {
        const names =
          this.volume.names === undefined
            ? d3.range(this.volume.length)
            : this.volume.names;

        const tickStep = d3.tickStep(0, d3.sum(this.volume.flat()), 100);
        const formatValue = d3.format('.1~%');

        const height = 400;
        const width = 600;

        const innerRadius = Math.min(width, height) * 0.35;
        const outerRadius = innerRadius * 1.018;

        const chord = d3
          .chord()
          .padAngle(10 / innerRadius)
          .sortSubgroups(d3.descending)
          .sortChords(d3.descending);

        const arc = d3.arc().innerRadius(innerRadius).outerRadius(outerRadius);

        const ribbon = d3
          .ribbon()
          .radius(innerRadius - 1)
          .padAngle(1 / innerRadius);

        const color = d3.scaleOrdinal(d3.schemeCategory10);

        function ticks(startAngle, endAngle, value) {
          const k = (endAngle - startAngle) / value;
          return d3.range(0, value, tickStep).map((value) => {
            return { value, angle: value * k + startAngle };
          });
        }

        d3.select(this.$refs.chord).select('svg').remove();

        const svg = d3
          .select(this.$refs.chord)
          .append('svg')
          .attr('viewBox', [-width / 2, -height / 2, width, height]);

        const chords = chord(this.volume);

        const group = svg
          .append('g')
          .attr('font-size', 10)
          .attr('font-family', 'sans-serif')
          .selectAll('g')
          .data(chords.groups)
          .join('g');

        group
          .append('path')
          .attr('fill', (d) => color(names[d.index]))
          .attr('stroke', (d) => color(names[d.index]))
          .attr('d', arc);

        group
          .append('text')
          .each((d) => {
            d.angle = (d.startAngle + d.endAngle) / 2;
          })
          .attr('dy', '.35em')
          .attr(
            'transform',
            (d) => `
          rotate(${(d.angle * 180) / Math.PI - 90})
          translate(${innerRadius + 18})
          ${d.angle > Math.PI ? 'rotate(180)' : ''}`,
          )
          .attr('text-anchor', (d) => (d.angle > Math.PI ? 'end' : null))
          .text(
            (d) => `${names[d.index]}
          ${formatValue(d.value)}`,
          );

        const groupTick = group
          .append('g')
          .selectAll('g')
          .data(ticks)
          .join('g')
          .attr(
            'transform',
            (d) =>
              `rotate(${(d.angle * 180) / Math.PI - 90}) translate(${outerRadius},0)`,
          );

        groupTick.append('line').attr('stroke', 'currentColor').attr('x2', 6);

        groupTick
          .append('text')
          .attr('x', 8)
          .attr('dy', '0.35em')
          .attr('fill', 'whitesmoke')
          .attr('transform', (d) =>
            d.angle > Math.PI ? 'rotate(180) translate(-16)' : null,
          )
          .attr('text-anchor', (d) => (d.angle > Math.PI ? 'end' : null))
          .text((d) => formatValue(d.value));

        group
          .select('text')
          .attr('font-weight', 'bold')
          .attr('fill', 'whitesmoke')
          .text(function (d) {
            return this.getAttribute('text-anchor') === 'end'
              ? `↑ ${names[d.index]}`
              : `${names[d.index]} ↓`;
          });

        svg
          .append('g')
          .attr('fill-opacity', 0.8)
          .selectAll('path')
          .data(chords)
          .join('path')
          .style('mix-blend-mode', 'multiply')
          .attr('stroke', (d) => d3.rgb(color(names[d.source.index])).darker()) // might want to drop
          .attr('fill', (d) => color(names[d.source.index]))
          .attr('d', ribbon)
          .append('title')
          .text(
            (d) =>
              `${names[d.target.index]} \t➔\t ${names[d.source.index]} \t ${d3.format('.5s')(d.source.value)}${d.source.index === d.target.index ? '' : `\n${names[d.source.index]} \t➔\t ${names[d.target.index]} \t ${d3.format('.5s')(d.target.value)}`}`,
          );
      },

      // Downloads the graph: PNG, JPEG or SVG of the whole graph at 1:1,
      // drawn from the model with the nodes as shown, or GEXF, draw.io or
      // Mermaid.
      async download(format) {
        const drawn = this.drawn;
        const flow = this.$refs.flow;
        if (!drawn || !flow) return;
        const exp = this.$route.params.id;
        const layout = findLayout(drawn.layoutId);
        const now = new Date();
        const filter = this.filterLabel;
        this.exporting = true;
        try {
          // loaded on first use, so the page (and the idle prefetch of it)
          // doesn't carry the exporters
          const [
            { composeSvg, exportFileName, imageDataUrls, svgToJpeg, svgToPng },
            { graphSvg },
            { buildGexf },
            { DRAWIO_MIME, buildDrawio },
            { MERMAID_MIME, buildMermaid },
          ] = await Promise.all([
            import('@/utils/soh/exportImage.js'),
            import('@/utils/soh/cardSvg.js'),
            import('@/utils/soh/gexf.js'),
            import('@/utils/soh/drawio.js'),
            import('@/utils/soh/mermaid.js'),
          ]);
          const name = exportFileName(exp, drawn.layoutId, format, now);
          const save = (data, type) =>
            FileSaver.saveAs(new Blob([data], { type }), name);
          const nodes = this.nodes ?? [];
          const edges = this.edges ?? [];
          const centers = flow.centers();
          const image = async () => {
            const keys = new Set(nodes.map(osIconKey).filter(Boolean));
            const icons = await imageDataUrls(
              Object.fromEntries([...keys].map((k) => [k, NODE_ICONS[k]])),
            );
            const drawing = graphSvg({
              nodes,
              edges,
              centers,
              groups: drawn.layout?.groups,
              faintEdges: drawn.layout?.faintEdges,
              running: this.running,
              vlanIds: this.vlanIds,
              icons,
              mode: drawn.mode,
            });
            return composeSvg({
              ...drawing,
              transform: { k: 1, x: 0, y: 0 },
              scale: 1,
              title: `State of Health: ${exp}`,
              subtitle:
                `${plural(this.vmCount, 'VM')} · ${plural(this.vlanCount, 'VLAN')} · ` +
                `filter: ${filter} · ` +
                `layout: ${layout?.label ?? drawn.layoutId} · ${now.toLocaleString()}`,
            });
          };
          switch (format) {
            case 'gexf':
              save(
                buildGexf({
                  experiment: exp,
                  nodes,
                  edges,
                  positions: dotCenters(centers, drawn.mode),
                  running: this.running,
                  vms: await this.fetchVms(),
                  hosts: this.flows ? this.volume.names : null,
                  flows: this.flows ? this.volume : null,
                  layout: layout?.label,
                  filter,
                  now,
                }),
                'application/xml;charset=utf-8',
              );
              break;
            case 'drawio':
              save(
                buildDrawio({
                  experiment: exp,
                  nodes,
                  edges,
                  positions: dotCenters(centers, drawn.mode),
                  running: this.running,
                }),
                DRAWIO_MIME,
              );
              break;
            case 'mermaid':
              save(
                buildMermaid({
                  experiment: exp,
                  nodes,
                  edges,
                  running: this.running,
                  layout: layout?.label,
                  filter,
                  now,
                }),
                MERMAID_MIME,
              );
              break;
            case 'svg':
              save((await image()).svg, 'image/svg+xml;charset=utf-8');
              break;
            case 'png': {
              const out = await image();
              FileSaver.saveAs(
                await svgToPng(out.svg, out.width, out.height, 2),
                name,
              );
              break;
            }
            case 'jpeg': {
              const out = await image();
              FileSaver.saveAs(
                await svgToJpeg(out.svg, out.width, out.height, 2),
                name,
              );
              break;
            }
            default:
              throw new Error(`unknown download format ${format}`);
          }
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.exporting = false;
        }
      },

      // The experiment's VMs (host, addresses, CPUs, memory, disk) for the
      // GEXF export; null when the user may not list them.
      async fetchVms() {
        try {
          return (
            (await vmsApi.listVms(this.$route.params.id)).data?.vms ?? null
          );
        } catch {
          return null;
        }
      },

      // reloads the network, keeping the chosen filter
      reload() {
        return this.loader.load();
      },

      // reloads the network and its VLAN IDs, which change when the
      // experiment starts or stops; an earlier read of the IDs is dropped
      reloadWithVlans() {
        this.vlansRequest = null;
        this.vlanIds = null;
        return this.reload();
      },

      // Starts a run of every VM's checks; the bar says the request is on
      // its way until the server answers or the run reports.
      execSoH() {
        this.sohFailure = null;
        this.sohProgress = sendingProgress('soh');
        experimentsApi.triggerApps(this.$route.params.id, 'soh').then(
          () => {
            if (isSending(this.sohProgress)) {
              this.sohProgress = { operation: 'soh', percent: 0, phase: '' };
            }
          },
          (err) => {
            if (isSending(this.sohProgress)) this.sohProgress = null;
            useErrorNotification(err);
          },
        );
      },

      // Edits the labels of the card's VM. The status filter can drop the VM
      // from the graph: its labels are then read first, because the modal
      // replaces them all.
      async editTags() {
        const { vm } = this.card;
        if (this.cardNode) {
          this.showTagsModal(vm, this.cardNode.tags ?? {});
          return;
        }
        this.tagsRequest?.abort();
        const request = (this.tagsRequest = new AbortController());
        try {
          const { data } = await experimentsApi.getSohVm(
            this.$route.params.id,
            vm,
            request.signal,
          );
          if (!request.signal.aborted) this.showTagsModal(vm, data.tags ?? {});
        } catch (err) {
          if (!request.signal.aborted) useErrorNotification(err);
        }
      },

      // the card and the graph change once the labels are saved
      showTagsModal(vm, tags) {
        const self = this;
        this.$buefy.modal.open({
          component: VmLabelsModal,
          trapFocus: true,
          hasModalCard: true,
          props: {
            vmName: vm,
            experiment: this.$route.params.id,
            tags: tags,
          },
          events: {
            saved() {
              self.reload();
              self.$refs.vmCard?.reload();
            },
          },
        });
      },

      // STYLE MODAL: each value starts from the VM's saved style, else from
      // how its card is drawn
      showStyleModal(vm, opener) {
        const node = (this.nodes ?? []).find((n) => n.label === vm);
        if (!node) return;
        const base = cardDefaults(node, this.running);
        const saved = parseNodeStyle(node.tags?.[SOH_STYLE_LABEL_KEY]);
        this.styleModal = {
          active: true,
          vm,
          fill: saved.fill ?? base.fill,
          stroke: saved.stroke ?? base.stroke,
          dash: saved.dash ?? base.dash,
          overrideFill: saved.fill != null,
          overrideStroke: saved.stroke != null,
          overrideDash: saved.dash != null,
          opener,
        };
      },

      saveStyle() {
        const update = {
          tag_update_mode: 'ADD',
          tags: { [SOH_STYLE_LABEL_KEY]: this.styleModalCustomStyle },
        };

        vmsApi.updateVm(this.$route.params.id, this.styleModal.vm, update).then(
          () => {
            this.closeStyleModal();
            this.reload();
            this.$refs.vmCard?.reload();
          },
          (err) => useErrorNotification(err),
        );
      },

      // closes the style modal and gives focus back to its button, or to
      // the card's title when the button is gone
      closeStyleModal() {
        const { opener } = this.styleModal;
        this.styleModal = { ...this.styleModal, active: false, opener: null };
        this.$nextTick(() => {
          const target = opener?.isConnected
            ? opener
            : this.$el.querySelector('.soh-vm-card-title');
          target?.focus();
        });
      },
    },

    watch: {
      radioButton(filter) {
        this.updateNetwork(filter === 'all' ? '' : filter);
      },

      layout() {
        if (this.loaded) this.generateGraph();
      },

      nodeMode() {
        if (this.loaded) this.generateGraph();
      },

      sohInProgress(on) {
        this.stopPoll?.();
        this.stopPoll = on
          ? startPoll(() => this.loader.load({ poll: true }), SOH_POLL_MS, {
              when: () => inForeground() && !this.loader.loading,
            })
          : null;
      },
    },

    data() {
      return {
        // VLAN IDs by alias in lower case, null until read (loadVlanIds)
        vlanIds: null,
        running: false,
        sohDisabled: false, // the scenario disables the soh app
        sohInitialized: false,
        sohRunning: false,
        // the bar of a SOH run, and why the last one failed
        sohProgress: null,
        sohFailure: null,
        flows: false,
        nodes: [],
        edges: [],
        volume: [],
        loaded: false, // false until the first load arrives
        layout: readLayoutPref(), // the chosen layout, kept across visits
        layoutPicked: hasLayoutPref(), // the user picked the layout
        layoutBusy: false, // a layout is loading or computing
        layoutStale: false, // a layout's file is gone after a server update
        exporting: false,
        // what the graph draws: {key, layoutId, mode, filter, nodes, edges,
        // layout}
        drawn: null,
        // the id of the node Find a node picked
        highlight: null,
        findText: '',
        card: { active: false, vm: '', opener: null },
        styleModal: {
          active: false,
          vm: '',
          fill: '',
          stroke: '',
          dash: 'solid',
          overrideFill: false,
          overrideStroke: false,
          overrideDash: false,
          opener: null,
        },
      };
    },
    computed: {
      // VMs (not VLAN segments) that the current filter shows
      vmCount() {
        return countVms(this.nodes);
      },

      vlanCount() {
        return countVlans(this.nodes);
      },

      // the node display the legend matches: the one drawn, else the chosen
      legendMode() {
        return this.drawn?.mode ?? this.nodeMode;
      },

      // the accent of each status, stacked beside the graph
      legend() {
        return Object.entries(STATUS_LABELS).map(([status, label]) => ({
          label,
          color: CARD_ACCENTS[status],
        }));
      },

      layoutChoices() {
        return layoutOptions(this.nodes?.length ?? 0);
      },

      // the layout drawn, which is not the chosen one for a graph too big for it
      layoutDrawn() {
        return resolveLayout(this.layout, this.nodes?.length ?? 0).id;
      },

      layoutOffNote() {
        return layoutNote(this.layout, this.nodes?.length ?? 0);
      },

      // whether the role may start the soh app with Run SOH
      canTriggerSoh() {
        return roleAllowed(
          'experiments/trigger',
          'create',
          this.$route.params.id,
        );
      },

      filterLabel() {
        return this.radioButton === 'all'
          ? 'all'
          : (STATUS_LABELS[this.radioButton] ?? this.radioButton);
      },

      // a disabled soh app never runs at post-start, so the user starts it
      canRunSoh() {
        return (
          this.loaded &&
          this.running &&
          !this.sohRunning &&
          (this.sohInitialized || this.sohDisabled)
        );
      },

      // what the disabled SOH button says
      sohState() {
        if (!this.loaded) return 'Loading…';
        if (!this.running) return 'Experiment Not Running';
        if (this.sohRunning) {
          return this.sohInitialized ? 'SOH Is Running' : 'SOH Is Initializing';
        }
        return 'Waiting for First Run';
      },

      // why SOH has no results yet, beside the SOH button
      sohNote() {
        if (!this.loaded || !this.running || this.sohInitialized) return '';
        if (this.sohRunning) return 'SOH is running its first checks.';
        if (this.sohDisabled) {
          const note =
            'The soh app is disabled in the scenario and has not run.';
          return this.canTriggerSoh
            ? `${note} Run SOH starts it manually.`
            : note;
        }
        return 'SOH is waiting for its first run, which starts after post-start.';
      },

      sohBarShown() {
        return progressActive(this.sohProgress) || Boolean(this.sohFailure);
      },

      // whether a SOH run is in progress or was asked for
      sohInProgress() {
        return this.sohRunning || progressActive(this.sohProgress);
      },

      // whether the load gave no node, as for a filter that matches no VM
      noNodes() {
        return this.loaded && !this.nodes?.length;
      },

      // the graph node of the VM whose card is open
      cardNode() {
        return (this.nodes ?? []).find((n) => n.label === this.card.vm) ?? null;
      },

      // the VMs and VLANs Find a node offers
      findOptions() {
        return (this.drawn?.nodes ?? []).map((n) => ({
          id: String(n.id),
          text: isVlan(n) ? `${n.label} (VLAN)` : String(n.label),
        }));
      },

      findMatches() {
        const text = this.findText.trim().toLowerCase();
        const matches = text
          ? this.findOptions.filter((o) => o.text.toLowerCase().includes(text))
          : this.findOptions;
        return matches.slice(0, 50);
      },

      styleModalCustomStyle() {
        const { fill, stroke, dash } = this.styleModal;
        let css = '';
        if (this.styleModal.overrideFill) css += `fill: ${fill}; `;
        if (this.styleModal.overrideStroke) css += `stroke: ${stroke}; `;
        if (this.styleModal.overrideDash) css += DASH_CSS[dash] ?? '';
        return css;
      },

      // the Simple node look of the styled VM with the modal's style
      stylePreviewLook() {
        return simpleLook(
          {
            ...this.cardNode,
            tags: { [SOH_STYLE_LABEL_KEY]: this.styleModalCustomStyle },
          },
          this.running,
        );
      },

      stylePreviewIcon() {
        const look = this.stylePreviewLook;
        return look.showIcon ? (NODE_ICONS[look.icon] ?? null) : null;
      },

      // the preview card or round node, drawn with the variables of the graph
      stylePreview() {
        const node = this.cardNode ?? {};
        if (this.legendMode === 'simple') {
          const look = this.stylePreviewLook;
          return {
            '--soh-simple-fill': look.fill,
            '--soh-simple-stroke': look.stroke,
            '--soh-simple-width': `${look.strokeWidth}px`,
            '--soh-simple-dash': look.dash,
          };
        }
        return {
          '--soh-status-accent':
            cardAccent(node.status, this.running) ?? 'transparent',
          ...cardStyle({
            image: 'linux',
            tags: { [SOH_STYLE_LABEL_KEY]: this.styleModalCustomStyle },
          }),
        };
      },
    },
  };
</script>

<style scoped>
  label.radio:hover {
    color: whitesmoke;
  }

  /* the navigation buttons on the left, the title beside them */
  .soh-header {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.75rem 1.5rem;
    margin-bottom: 0.75rem;
  }

  .soh-nav {
    margin-bottom: 0;
  }

  .soh-nav :deep(.button) {
    margin-bottom: 0;
  }

  .soh-title {
    font-weight: bold;
    font-size: x-large;
  }

  /* legend left of the graph; counts, filters and links above it */
  .soh-topology {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    grid-template-areas:
      '. head'
      'legend graph';
    gap: 10px 1rem;
  }

  /* counts on the graph's left edge, links on its right */
  .soh-graph-head {
    grid-area: head;
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    align-items: center;
    gap: 1rem;
  }

  .soh-controls {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: center;
    gap: 0.5rem 1rem;
  }

  /* The filters count only their narrowest width when the row breaks, then
     grow into the rest: the buttons stay on their row whenever they fit. */
  .soh-filter {
    flex: 1 1 0;
    min-width: min-content;
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: 0.5rem 1rem;
  }

  .soh-actions {
    flex: none;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem 1rem;
  }

  .soh-actions .buttons {
    flex-wrap: nowrap;
    margin-bottom: 0;
  }

  .soh-progress {
    min-width: 16rem;
  }

  .soh-run-note {
    grid-column: 1 / -1;
    margin: 0;
    color: whitesmoke;
    text-align: center;
  }

  /* a layout's file is gone after a server update */
  .soh-stale {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    padding: 0.5rem 0.75rem;
    border-radius: 0;
    background: #ffd166;
    color: #20252b;
  }

  .soh-actions :deep(.button) {
    margin-bottom: 0;
  }

  .soh-controls :deep(.radio) {
    white-space: nowrap;
    margin: 0;
  }

  .soh-counts,
  .soh-links {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }

  /* how many VMs and VLANs the filter shows */
  .soh-count {
    display: inline-flex;
    align-items: baseline;
    gap: 0.3em;
    padding: 0.3em 0.75em;
    border: 1px solid #828282;
    border-radius: 4px;
    background: #484848;
    color: #e8e8e8;
    white-space: nowrap;
    font-size: 0.95rem;
  }

  .soh-count b {
    color: white;
    font-size: 1.1rem;
    font-variant-numeric: tabular-nums;
  }

  .soh-legend {
    grid-area: legend;
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    padding-top: 0.5rem;
    color: whitesmoke;
    white-space: nowrap;
  }

  .soh-legend li {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }

  .soh-legend img {
    width: 20px;
    height: 20px;
  }

  /* a small card: the status accent on top, the light card edge around */
  .soh-legend-swatch {
    box-sizing: border-box;
    width: 20px;
    height: 14px;
    border: 1px solid #b5b5b5;
    border-top: 5px solid var(--swatch);
    border-radius: 3px;
    background: #262626;
  }

  .soh-legend-swatch.is-failing {
    border: 2px solid #ff9900;
  }

  /* a Simple node: the circle filled with the status color, a light edge */
  .soh-legend.is-simple .soh-legend-swatch {
    width: 16px;
    height: 16px;
    border: 2px solid #b5b5b5;
    border-radius: 50%;
    background: var(--swatch);
  }

  .soh-legend.is-simple .soh-legend-swatch.is-failing {
    border: 3px solid #ff9900;
    background: transparent;
  }

  .soh-graph-box {
    grid-area: graph;
    border: 2px solid whitesmoke;
    background: #333;
  }

  .soh-graph-view {
    height: 600px;
  }

  .soh-graph-empty {
    display: flex;
    height: 100%;
    align-items: center;
    justify-content: center;
    padding: 1rem;
    text-align: center;
  }

  /* layout picker, search, zoom, fit and download, above the graph: one row
     at 1600 px, where the layout hint gives up room first (36rem holds the
     caption, the buttons and a short part of the hint) */
  .soh-graph-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem 0.75rem;
    padding: 0.45rem 0.6rem;
    background: #484848;
    border-bottom: 1px solid #6e6e6e;
  }

  .soh-graph-bar > .soh-layout-select {
    flex: 1 1 36rem;
    max-width: max-content;
  }

  /* why the chosen layout is not the one drawn */
  .soh-layout-note {
    font-size: 0.82rem;
    color: #e6e6e6;
  }

  .soh-graph-bar-end {
    margin-left: auto;
    display: flex;
    flex: none;
    align-items: center;
    gap: 0.4rem;
  }

  .soh-graph-bar-end :deep(.button) {
    font-size: 0.85rem;
    height: 2.1em;
  }

  .soh-find {
    width: 10.5rem;
  }

  /* the style modal's preview: a card as the graph draws it */
  .soh-style-preview {
    position: relative;
    box-sizing: border-box;
    width: 156px;
    height: 75px;
    margin: 0.5rem auto 0;
    overflow: hidden;
    padding: 14px 8px 6px;
    border: 2px var(--soh-border-style, solid) var(--soh-border, #b5b5b5);
    border-radius: 6px;
    background: #262626;
    color: #f5f5f5;
    font-weight: 600;
    text-align: left;
  }

  .soh-style-preview::before {
    content: '';
    position: absolute;
    inset: 0 0 auto;
    height: 6px;
    background: var(--soh-accent, var(--soh-status-accent));
  }

  .soh-style-preview-name {
    display: block;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  /* in the Simple display: a round node as SohSimpleNode.vue draws it */
  .soh-style-preview.is-simple {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
    width: 120px;
    height: auto;
    padding: 0;
    border: 0;
    background: none;
    font-size: 12px;
    font-weight: 400;
    text-align: center;
  }

  .soh-style-preview.is-simple::before {
    content: none;
  }

  .soh-style-preview-circle {
    display: flex;
    align-items: center;
    justify-content: center;
    box-sizing: border-box;
    width: 32px;
    height: 32px;
    border: var(--soh-simple-width) var(--soh-simple-dash)
      var(--soh-simple-stroke);
    border-radius: 50%;
    background: var(--soh-simple-fill);
  }

  .soh-style-preview-icon {
    width: 20px;
    height: 20px;
    object-fit: contain;
  }

  .soh-style-preview.is-simple .soh-style-preview-name {
    max-width: 120px;
  }

  .single-tab :deep(.tabs) {
    display: none;
  }

  .modal-card-title {
    color: whitesmoke;
  }
</style>
