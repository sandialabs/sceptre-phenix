<!--
The Hosts component presents an information table containing
the mesh host info. It includes the hostname, number of CPUs,
the vCPUs and RAM committed to VMs, general top load report, RAM
used and total RAM, disk usage, network rates, the number of VMs,
host uptime, and the QEMU version. A host's row opens to list its
running VMs.
 -->

<template>
  <div class="content hosts-page">
    <div class="level hosts-toolbar">
      <div class="level-left">
        <stat-strip
          label="Host totals"
          :stats="totalsShown"
          @select="selectTotal" />
      </div>
      <div class="level-right">
        <div class="level-item">
          <b-field grouped position="is-right">
            <div
              v-if="paginationNeeded"
              class="control is-flex is-align-items-center">
              <b-switch
                v-model="table.isPaginated"
                size="is-small"
                type="is-light"
                >Paginate</b-switch
              >
            </div>
            <div v-if="roleAllowed('vms', 'list')" class="control">
              <button
                type="button"
                class="button is-light"
                :disabled="!openable.length"
                :title="openable.length ? undefined : NO_ROWS_TIP"
                :aria-expanded="allOpen ? 'true' : 'false'"
                :aria-label="`${allOpen ? 'Collapse' : 'Expand'} all VM lists`"
                @click="toggleAll">
                <b-icon :icon="allOpen ? 'chevron-up' : 'chevron-down'" />
                <span>{{ allOpen ? 'Collapse all' : 'Expand all' }}</span>
              </button>
            </div>
            <b-field :addons="false" class="has-addons">
              <b-autocomplete
                v-model="search"
                aria-label="Find a Host"
                placeholder="Find a Host"
                icon="search"
                :data="filteredHosts.map((host) => host.name)">
              </b-autocomplete>
              <p v-if="search || problemsOnly" class="control">
                <button
                  class="button input-button"
                  :aria-label="
                    problemsOnly
                      ? 'Clear the host search and the problems filter'
                      : 'Clear host search'
                  "
                  @click="clearFilters">
                  <b-icon icon="window-close"></b-icon>
                </button>
              </p>
            </b-field>
          </b-field>
        </div>
      </div>
    </div>
    <!-- the Interfaces heading shows its tooltip while it has focus -->
    <div
      @focusin="headerTip($event, true)"
      @focusout="headerTip($event, false)">
      <b-table
        :data="filteredHosts"
        custom-row-key="name"
        detailed
        detail-key="name"
        v-model:opened-detailed="opened"
        :show-detail-icon="false"
        :paginated="table.isPaginated && paginationNeeded"
        aria-next-label="Next page"
        aria-previous-label="Previous page"
        aria-page-label="Page"
        aria-current-label="Current page"
        :per-page="table.perPage"
        v-model:current-page="table.currentPage"
        :pagination-simple="table.isPaginationSimple"
        :pagination-size="table.paginationSize"
        :default-sort-direction="table.defaultSortDirection"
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
          label="Name"
          sortable
          header-class="sort-inline"
          v-slot="props">
          <div class="host-cell">
            <button
              v-if="canOpen(props.row)"
              type="button"
              class="plain-button vms-toggle"
              :aria-expanded="
                opened.includes(props.row.name) ? 'true' : 'false'
              "
              :aria-label="`VMs on ${props.row.name}`"
              @click="toggleVms(props.row.name)">
              <b-icon
                icon="angle-right"
                :class="{ 'is-expanded': opened.includes(props.row.name) }" />
            </button>
            <span v-else class="vms-toggle" aria-hidden="true"></span>
            <span class="host-name">{{ props.row.name }}</span>
            <template v-if="props.row.qemu">
              {{ ' ' }}
              <span class="th-sub host-qemu">QEMU {{ props.row.qemu }}</span>
            </template>
            <!-- spaces between the name and tags, for screen readers -->
            {{ ' ' }}
            <span class="host-tags">
              <template v-if="props.row.headnode">
                <span class="tag is-info">Head node</span>
                {{ ' ' }}
              </template>
              <span v-if="props.row.schedulable" class="tag">Schedulable</span>
              <template v-else>
                <b-tooltip
                  :label="NOT_SCHEDULABLE_TIP"
                  type="is-dark"
                  position="is-right"
                  multilined
                  append-to-body>
                  <button
                    type="button"
                    class="tag is-warning schedule-tag"
                    :aria-describedby="`${uid}-unschedulable-${props.index}`">
                    Not schedulable
                  </button>
                </b-tooltip>
                <span
                  :id="`${uid}-unschedulable-${props.index}`"
                  class="is-sr-only"
                  >{{ NOT_SCHEDULABLE_TIP }}</span
                >
              </template>
            </span>
          </div>
        </b-table-column>
        <b-table-column
          field="cpus"
          label="CPUs"
          sortable
          :custom-sort="sorts.cpus"
          header-class="sort-inline"
          centered
          v-slot="props">
          {{ props.row.cpus }}
        </b-table-column>
        <b-table-column
          field="cpucommit"
          label="CPU Commit"
          sortable
          :custom-sort="sorts.cpuCommit"
          header-class="sort-inline"
          centered
          v-slot="props">
          <span class="tag" :class="cpuCommit(props.row).tone">
            {{ cpuCommit(props.row).amount
            }}{{ percentText(cpuCommit(props.row)) }}
          </span>
        </b-table-column>
        <b-table-column
          field="load"
          label="Load"
          sortable
          :custom-sort="sorts.load"
          header-class="sort-inline"
          centered
          v-slot="props">
          <span
            class="load"
            title="Load average over the last 1, 5 and 15 minutes">
            <span
              v-for="(value, i) in props.row.load"
              :key="i"
              class="load-avg">
              <span
                class="tag"
                :class="usageTone(usageShare(value, props.row.cpus))">
                {{ value }}
              </span>
              <small class="load-span">{{ loadSpans[i] }}</small>
            </span>
          </span>
        </b-table-column>
        <b-table-column
          field="memused"
          label="RAM"
          sortable
          :custom-sort="sorts.ram"
          header-class="sort-inline"
          centered
          v-slot="props">
          <span class="nowrap">
            <span class="tag" :class="usageTone(memShare(props.row))">
              {{ formatRAM(props.row.memused) }}
            </span>
            / {{ formatRAM(props.row.memtotal) }}
          </span>
        </b-table-column>
        <b-table-column
          field="memcommit"
          label="RAM Commit"
          sortable
          :custom-sort="sorts.ramCommit"
          header-class="sort-inline"
          centered
          v-slot="props">
          <span class="tag" :class="ramCommit(props.row).tone">
            {{ formatRAM(ramCommit(props.row).amount)
            }}{{ percentText(ramCommit(props.row)) }}
          </span>
        </b-table-column>
        <b-table-column
          field="disk_used"
          label="Disk Used"
          sortable
          :custom-sort="sorts.disk"
          header-class="sort-inline"
          centered>
          <template #header="{ column }">
            <span class="nowrap"
              >Disk Used
              <b-icon
                icon="arrow-up"
                both
                size="is-small"
                class="sort-icon"
                :class="sortIconClass(column)"
            /></span>
            <span class="th-sub">phenix / minimega base</span>
          </template>
          <template #default="props">
            <span class="nowrap">
              <span
                class="tag"
                :class="usageTone(diskShare(props.row, 'diskphenix'))">
                {{ percentOf(props.row.diskusage?.diskphenix) }}
              </span>
              /
              <span
                class="tag"
                :class="usageTone(diskShare(props.row, 'diskminimega'))">
                {{ percentOf(props.row.diskusage?.diskminimega) }}
              </span>
            </span>
          </template>
        </b-table-column>
        <b-table-column
          field="network"
          label="Network"
          sortable
          :custom-sort="sorts.network"
          header-class="sort-inline"
          centered>
          <template #header="{ column }">
            <span class="nowrap"
              >Network
              <b-icon
                icon="arrow-up"
                both
                size="is-small"
                class="sort-icon"
                :class="sortIconClass(column)"
            /></span>
            <span class="th-sub">Rx / Tx MB/s</span>
          </template>
          <template #default="props">
            <span class="nowrap">
              {{ rateText(props.row.rx) }} / {{ rateText(props.row.tx) }}
            </span>
          </template>
        </b-table-column>
        <b-table-column
          field="netcommit"
          label="Interfaces"
          sortable
          :custom-sort="sorts.netcommit"
          header-class="sort-inline net-header"
          centered>
          <template #header="{ column }">
            <b-tooltip
              ref="netTip"
              :label="NET_INTERFACES_TIP"
              type="is-dark"
              position="is-bottom"
              append-to-body>
              Interfaces
            </b-tooltip>
            <span class="is-sr-only">({{ NET_INTERFACES_TIP }})</span>
            <b-icon
              icon="arrow-up"
              both
              size="is-small"
              class="sort-icon"
              :class="sortIconClass(column)" />
          </template>
          <template #default="props">
            {{ props.row.netcommit }}
          </template>
        </b-table-column>
        <b-table-column
          field="vms"
          label="VMs"
          sortable
          :custom-sort="sorts.vms"
          header-class="sort-inline"
          centered
          v-slot="props">
          {{ props.row.vms }}
        </b-table-column>
        <b-table-column
          field="uptime"
          label="Uptime"
          sortable
          :custom-sort="sorts.uptime"
          header-class="sort-inline"
          v-slot="props">
          <span class="nowrap">{{ formatUptime(props.row.uptime) }}</span>
        </b-table-column>

        <template #detail="props">
          <div class="host-vms">
            <p v-if="vmState === 'loading'" class="vm-note">Loading VMs…</p>
            <p v-else-if="vmState === 'failed'" class="vm-error">
              <span>Could not load the VMs.</span>
              <button
                type="button"
                class="button is-small is-light"
                @click="loadVms()">
                Retry
              </button>
            </p>
            <template v-else-if="vmState === 'loaded'">
              <section
                v-for="group in groupsOf(props.row)"
                :key="group.experiment"
                class="vm-group">
                <h4 class="vm-group-head">
                  <router-link
                    v-if="roleAllowed('experiments', 'get', group.experiment)"
                    :to="{
                      name: 'experiment',
                      params: { id: group.experiment },
                    }"
                    >{{ group.experiment }}</router-link
                  >
                  <span v-else>{{ group.experiment }}</span>
                  <span class="vm-count">{{
                    ` ${plural(group.vms.length, 'VM')}`
                  }}</span>
                </h4>
                <table class="host-vm-table">
                  <caption class="is-sr-only">
                    {{
                      `VMs of ${group.experiment} on ${props.row.name}`
                    }}
                  </caption>
                  <thead>
                    <tr>
                      <th scope="col">VM</th>
                      <th scope="col">State</th>
                      <th scope="col">vCPUs</th>
                      <th scope="col">RAM</th>
                      <th scope="col">Uptime</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="vm in group.vms" :key="vm.name">
                      <td>
                        <router-link
                          v-if="
                            roleAllowed('experiments', 'get', group.experiment)
                          "
                          :to="vmDetailsRoute(group.experiment, vm.name)"
                          >{{ vm.name }}</router-link
                        >
                        <template v-else>{{ vm.name }}</template>
                      </td>
                      <td>{{ vm.state }}</td>
                      <td>{{ vm.cpus }}</td>
                      <td>{{ formatRAM(vm.ram) }}</td>
                      <td>{{ formatUptime(vm.uptime) }}</td>
                    </tr>
                  </tbody>
                </table>
              </section>
              <p v-if="notListed(props.row)" class="vm-note">
                {{ notListedText(notListed(props.row)) }}
              </p>
            </template>
          </div>
        </template>
      </b-table>
    </div>
  </div>
</template>

<script>
  import { toRefs, useId } from 'vue';

  import StatStrip from '@/components/StatStrip.vue';
  import { vmDetailsRoute } from '@/components/experiment/experimentTabs.js';
  import { mebibytesText } from '@/utils/bytes.js';
  import { formattingMixin } from '@/utils/formattingMixin.js';
  import {
    HOST_SORTS,
    cpuCommit,
    diskShare,
    filterHosts,
    hostTotals,
    memShare,
    notListedCount,
    notListedText,
    ramCommit,
    usageShare,
    usageTone,
    vmGroupsByHost,
  } from '@/utils/hostTotals.js';
  import { useTable } from '@/utils/useTable.js';
  import { useViewPrefs } from '@/utils/viewPrefs.js';
  import { usePhenixStore } from '@/store';
  import {
    createPageLoader,
    loadingText,
    stillLoading,
  } from '@/utils/pageLoader.js';
  import { pageFetchers, runningVms } from '@/utils/pageData.js';
  import { inForeground } from '@/utils/foreground.js';
  import { RESOURCES, startPoll } from '@/utils/freshness.js';
  import { plural } from '@/utils/plural.js';
  import { roleAllowed } from '@/utils/rbac.js';

  const NOT_SCHEDULABLE_TIP =
    'The schedulers place no VMs on this host by default. An experiment ' +
    'with the deploy mode all or only-headnode still runs VMs here.';
  const NET_INTERFACES_TIP = 'Network interfaces of the VMs on this host';
  const NO_ROWS_TIP = 'No host in the table has VMs to list';

  // the columns a user can sort the table on
  const SORT_FIELDS = [
    'name',
    'cpus',
    'cpucommit',
    'load',
    'memused',
    'memcommit',
    'disk_used',
    'network',
    'netcommit',
    'vms',
    'uptime',
  ];

  export default {
    components: { StatStrip },
    mixins: [formattingMixin],
    setup() {
      const user = usePhenixStore().username;
      const { prefs } = useViewPrefs('hosts', user, {
        search: '',
        problemsOnly: false, // the Problems tile is pressed
      });
      return {
        ...useTable({
          name: 'hosts',
          user,
          sort: 'name',
          sortFields: SORT_FIELDS,
        }),
        ...toRefs(prefs),
        uid: useId(),
        sorts: HOST_SORTS,
        NOT_SCHEDULABLE_TIP,
        NET_INTERFACES_TIP,
        NO_ROWS_TIP,
      };
    },
    beforeUnmount() {
      this.left = true;
      this.stopPoll?.();
      this.stopVmPoll?.();
      this.loader.stop();
    },

    created() {
      this.loader = createPageLoader({
        key: 'hosts',
        fetch: pageFetchers.hosts,
        apply: (hosts) => {
          this.hosts = hosts;
          this.loaded = true;
          this.closeGoneRows();
        },
      });
      this.loader.start();
      this.periodicUpdateHosts();
    },

    methods: {
      cpuCommit,
      diskShare,
      memShare,
      notListedText,
      plural,
      ramCommit,
      roleAllowed,
      usageShare,
      usageTone,
      vmDetailsRoute,

      periodicUpdateHosts() {
        // every poll has the server ask minimega for host stats and disk
        // usage: skip it while the page is hidden, and while the last
        // poll is still waiting on the server
        this.stopPoll = startPoll(
          () => this.loader.load({ poll: true }),
          RESOURCES.hosts.pollMs,
          { when: () => inForeground() && !this.loader.loading },
        );
      },

      // the Problems tile shows only the hosts with a problem, or all again
      selectTotal(key) {
        if (key === 'problems') this.problemsOnly = !this.problemsOnly;
      },

      clearFilters() {
        this.search = '';
        this.problemsOnly = false;
      },

      // whether a host's row opens to list its VMs
      canOpen(host) {
        return host.vms > 0 && roleAllowed('vms', 'list');
      },

      toggleVms(name) {
        if (this.opened.includes(name)) {
          this.opened = this.opened.filter((n) => n !== name);
          if (!this.opened.length) this.stopVmPolling();
          return;
        }
        this.openRows([name]);
      },

      // Expand all opens each row the table shows that can open, on every
      // page; Collapse all closes every row
      toggleAll() {
        if (this.allOpen) {
          this.opened = [];
          this.stopVmPolling();
          return;
        }
        this.openRows(this.openable.filter((n) => !this.opened.includes(n)));
      },

      openRows(names) {
        if (!names.length) return;
        // the first open row reloads a list kept from rows closed earlier
        const first = this.opened.length === 0;
        this.opened = [...this.opened, ...names];
        if (first || this.vmState === 'idle' || this.vmState === 'failed') {
          this.loadVms();
        }
        this.stopVmPoll ??= startPoll(
          () => this.loadVms({ poll: true }),
          RESOURCES.vmtiles.pollMs,
          {
            when: () =>
              inForeground() && this.opened.length > 0 && !this.vmLoading,
          },
        );
      },

      // closes the rows of hosts that left the list or have no VMs now
      closeGoneRows() {
        if (!this.opened.length) return;
        const kept = this.opened.filter((n) => {
          const host = this.hosts.find((h) => h.name === n);
          return host && this.canOpen(host);
        });
        if (kept.length === this.opened.length) return;
        this.opened = kept;
        if (!kept.length) this.stopVmPolling();
      },

      stopVmPolling() {
        this.stopVmPoll?.();
        this.stopVmPoll = null;
      },

      // Loads every running VM once for all the rows, from a recent list if
      // there is one; a poll asks the server again and keeps the list it
      // has if that fails.
      async loadVms({ poll = false } = {}) {
        if (this.vmLoading) return;
        this.vmLoading = true;
        if (this.vmState !== 'loaded') this.vmState = 'loading';
        try {
          const vms = await runningVms({ fresh: poll });
          if (this.left) return;
          this.vmGroups = vmGroupsByHost(vms);
          this.vmState = 'loaded';
        } catch {
          if (!this.left && this.vmState !== 'loaded') {
            this.vmState = 'failed';
          }
        } finally {
          this.vmLoading = false;
        }
      },

      groupsOf(host) {
        return this.vmGroups.get(host.name) ?? [];
      },

      notListed(host) {
        return notListedCount(host, this.groupsOf(host));
      },

      // a commit's percent of the host's total, when it has one
      percentText(commit) {
        return commit.percent === null ? '' : ` (${commit.percent}%)`;
      },

      percentOf(value) {
        return value === undefined || value === null ? '—' : `${value}%`;
      },

      rateText(value) {
        return typeof value === 'number' && Number.isFinite(value)
          ? value.toFixed(1)
          : '—';
      },

      // the arrow a heading drawn by its own slot shows, as Buefy draws it
      sortIconClass(column) {
        const table = column.$table;
        return {
          'is-desc': !table?.isAsc,
          'is-invisible': table?.currentSortColumn !== column,
        };
      },

      headerTip(event, shown) {
        if (!event.target?.closest?.('th.net-header')) return;
        if (shown) this.$refs.netTip?.open();
        else this.$refs.netTip?.close();
      },
    },

    computed: {
      paginationNeeded() {
        return this.hosts.length > this.table.perPage;
      },

      filteredHosts() {
        return filterHosts(this.hosts, this.search, this.problemsOnly);
      },

      // the names of the hosts shown whose rows can open
      openable() {
        return this.filteredHosts.filter(this.canOpen).map((h) => h.name);
      },

      allOpen() {
        return (
          this.openable.length > 0 &&
          this.openable.every((n) => this.opened.includes(n))
        );
      },

      // the counts above the table, of every host, not only those shown
      totalsShown() {
        const totals = hostTotals(this.hosts);
        const loading = stillLoading(this.loaded, this.hosts);
        const value = (n) => (loading ? '…' : n);
        return [
          { key: 'hosts', label: 'Hosts', value: value(totals.hosts) },
          { key: 'cpus', label: 'CPUs', value: value(totals.cpus) },
          {
            key: 'ram',
            label: 'RAM',
            value: value(mebibytesText(totals.memused)),
            detail: loading ? '' : `of ${mebibytesText(totals.memtotal)}`,
          },
          { key: 'vms', label: 'VMs', value: value(totals.vms) },
          {
            key: 'problems',
            label: 'Problems',
            value: value(totals.problems),
            filter: this.problemsOnly
              ? 'Show all hosts'
              : 'Show only the hosts with a problem',
            active: this.problemsOnly,
          },
        ];
      },

      emptyText() {
        if (!this.loaded) return loadingText('hosts');
        if (this.hosts.length === 0) return 'No hosts found';
        if (this.problemsOnly) {
          return this.search
            ? 'No hosts with a problem match your search'
            : 'No hosts have a problem';
        }
        return 'No hosts match your search';
      },
    },

    data() {
      return {
        hosts: [],
        loaded: false,
        // what each of a host's three load averages covers
        loadSpans: ['1m', '5m', '15m'],
        opened: [], // the names of the hosts whose VMs show
        // the running VMs: 'idle' until a row opens, then 'loading',
        // 'loaded' or 'failed'
        vmState: 'idle',
        vmLoading: false,
        vmGroups: new Map(),
      };
    },
  };
</script>

<style scoped>
  /* narrow cells, so the 11 columns fit a 1600 px window; a heading of two
     words, such as CPU Commit, can take two lines */
  .hosts-page :deep(.b-table .table > thead > tr > th),
  .hosts-page :deep(.b-table .table > tbody > tr:not(.detail) > td) {
    padding-inline: 0.4rem;
  }

  /* a smaller gap before the sort arrow, and the space that balances it */
  .hosts-page :deep(.b-table .table th.sort-inline .sort-icon) {
    margin-left: 0.25rem;
  }

  .hosts-page
    :deep(.b-table .table th.sort-inline .th-wrap.is-centered::before) {
    width: 1.25rem;
  }

  /* a heading's or a cell's detail, on a line of its own so the column stays narrow */
  .th-sub {
    display: block;
    font-size: 0.75rem;
    font-weight: normal;
    white-space: nowrap;
  }

  /* as on the Disks page: the controls drop below the counts together when
     both do not fit on one row */
  .level.hosts-toolbar {
    flex-wrap: wrap;
    gap: 0.75rem;
    margin: 12px 0;
  }

  .hosts-toolbar .level-right {
    margin-left: auto;
  }

  .nowrap {
    white-space: nowrap;
  }

  /* the tags go below the name, which keeps the column narrow */
  .host-cell {
    display: grid;
    grid-template-columns: 1.5rem auto;
    align-items: center;
    gap: 0.25rem;
  }

  /* the toggle of a row's VM list, or the space it would take */
  .vms-toggle {
    flex: none;
    width: 1.5rem;
  }

  .vms-toggle .icon {
    transition: transform 0.15s;
  }

  .vms-toggle .icon.is-expanded {
    transform: rotate(90deg);
  }

  .host-name {
    font-weight: 600;
    overflow-wrap: anywhere;
  }

  .host-qemu {
    grid-column: 2;
  }

  .host-tags {
    grid-column: 2;
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem;
  }

  .schedule-tag {
    cursor: help;
  }

  .load {
    display: inline-flex;
    gap: 0.25rem;
  }

  .load-avg {
    display: inline-flex;
    flex-direction: column;
    align-items: center;
  }

  .load-span {
    font-size: 0.7rem;
    opacity: 0.75;
  }

  /* beats Buefy's light detail row */
  .hosts-page :deep(.b-table .table tr.detail) {
    background: #3b3b3b;
    box-shadow: inset 0 2px 4px rgba(0, 0, 0, 0.35);
  }

  .hosts-page :deep(.b-table .table tr.detail .detail-container) {
    padding: 0.75rem 1rem 1rem 2.2rem;
  }

  /* in a narrow window the table scrolls sideways, and the VM list stays at
     the left of the visible part */
  .host-vms {
    position: sticky;
    left: 2.2rem;
    width: fit-content;
  }

  .vm-group + .vm-group {
    margin-top: 0.75rem;
  }

  /* whitesmoke on #3b3b3b is 10.3:1 */
  .vm-group-head {
    display: flex;
    align-items: baseline;
    gap: 0.75rem;
    margin: 0 0 0.25rem !important;
    color: whitesmoke;
    font-size: 1rem;
  }

  /* #e6e6e6 on #3b3b3b is 9:1 */
  .vm-count,
  .vm-note {
    color: #e6e6e6;
    font-size: 0.86rem;
    font-weight: normal;
  }

  .vm-note {
    margin: 0.5rem 0 0 !important;
  }

  /* #fde0e5 on #3b3b3b is 9:1 */
  .vm-error {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    margin: 0 !important;
    color: #fde0e5;
  }

  table.host-vm-table {
    width: auto;
    font-size: 0.86rem;
    border-collapse: collapse;
    background: transparent !important;
    margin-bottom: 0;
  }

  table.host-vm-table th {
    color: #e6e6e6 !important;
    font-weight: 600;
    text-align: left;
    border: 0 !important;
    border-bottom: 1px solid #5f5f5f !important;
    padding: 0.3rem 0.75rem !important;
  }

  /* #eee on #3b3b3b is 9.7:1 */
  table.host-vm-table td {
    color: #eee;
    border: 0 !important;
    border-bottom: 1px solid #4a4a4a !important;
    padding: 0.3rem 0.75rem !important;
  }
</style>
