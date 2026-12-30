<!-- Every VM of an experiment, as GET /experiments/{name}/soh/vms lists it:
its state, its check counts and when it was last checked, a page at a time.
The name of each VM opens its State of Health card. -->
<template>
  <div class="soh-vm-table">
    <div class="soh-vm-table-tools">
      <b-switch
        class="soh-vm-table-filter"
        :model-value="failingOnly"
        type="is-light"
        size="is-small"
        @update:model-value="(on) => $emit('update:failingOnly', on)">
        Only VMs with problems
      </b-switch>
    </div>
    <p v-if="error" class="notification is-danger soh-vm-table-error">
      {{ error }}
    </p>
    <b-table
      :data="shown"
      :caption="`VMs of experiment ${experiment}`"
      :paginated="shown.length > table.perPage"
      :per-page="table.perPage"
      v-model:current-page="table.currentPage"
      :pagination-simple="table.isPaginationSimple"
      :pagination-size="table.paginationSize"
      default-sort="name"
      narrowed>
      <template #empty>
        <p class="soh-vm-table-empty">{{ emptyText }}</p>
      </template>

      <b-table-column
        v-slot="props"
        field="name"
        label="Node"
        sortable
        header-class="sort-inline">
        <button
          type="button"
          class="plain-button link-button soh-vm-open"
          :aria-label="`Open State of Health of ${props.row.name}`"
          @click="
            (event) => $emit('open', props.row.name, event.currentTarget)
          ">
          {{ props.row.name }}
        </button>
      </b-table-column>

      <b-table-column
        v-slot="props"
        field="state"
        label="State"
        sortable
        :custom-sort="sortByState"
        header-class="sort-inline">
        <b-tag
          :type="stateOf(props.row).type"
          rounded
          class="soh-vm-table-state">
          <b-icon :icon="stateOf(props.row).icon" size="is-small" />
          <span>{{ stateOf(props.row).label }}</span>
        </b-tag>
      </b-table-column>

      <b-table-column v-slot="props" label="Checks">
        <span v-if="checked(props.row)" class="num">
          {{ props.row.checks.passing }}/{{ props.row.checks.total }}
          <span class="is-sr-only">passing</span>
        </span>
        <span v-else class="dash" :title="healthOf(props.row).label">
          —{{ ' '
          }}<span class="is-sr-only">{{ healthOf(props.row).label }}</span>
        </span>
      </b-table-column>

      <b-table-column
        v-slot="props"
        field="failing"
        label="Failing"
        sortable
        :custom-sort="sortByFailing"
        header-class="sort-inline">
        <span v-if="failing(props.row) > 0" class="soh-vm-table-failing">
          <b-icon icon="exclamation-triangle" size="is-small" />
          <b class="t-warn">{{ failing(props.row) }}</b>{{ ' ' }}
          <span v-if="kinds(props.row)" class="soh-vm-table-kinds">
            {{ kinds(props.row) }}
          </span>
        </span>
        <span v-else-if="checked(props.row)" class="num">0</span>
        <span v-else class="dash">—</span>
      </b-table-column>

      <b-table-column
        v-slot="props"
        field="last_checked"
        label="Last checked"
        sortable
        header-class="sort-inline">
        <template v-if="clockTime(props.row.last_checked)">
          <span class="num" :title="props.row.last_checked">
            {{ clockTime(props.row.last_checked) }}
          </span>
          <span class="sub">{{ ago(props.row.last_checked) }}</span>
        </template>
        <span v-else class="dash">—</span>
      </b-table-column>
    </b-table>
  </div>
</template>

<script>
  import { relativeTime } from '@/utils/relativeTime.js';
  import { healthOf, vmStateInfo } from '@/utils/soh/vmHealth.js';
  import { clockTime, filterVmRows } from '@/utils/sohOverview.js';
  import { useTable } from '@/utils/useTable.js';

  // VMs listed on each page
  export const VMS_PER_PAGE = 25;

  const failingOf = (row) => row?.checks?.failing ?? 0;

  export default {
    name: 'SohVmTable',
    props: {
      experiment: { type: String, default: '' },
      // the rows of GET /experiments/{name}/soh/vms
      rows: { type: Array, default: () => [] },
      loading: { type: Boolean, default: false },
      error: { type: String, default: '' },
      failingOnly: { type: Boolean, default: false },
    },
    emits: ['update:failingOnly', 'open'],
    setup() {
      return useTable({ fields: { perPage: VMS_PER_PAGE } });
    },
    computed: {
      shown() {
        return filterVmRows(this.rows, this.failingOnly);
      },
      emptyText() {
        if (this.loading) return 'Loading VMs…';
        if (this.error) return '';
        return this.failingOnly && this.rows.length
          ? 'No VMs with problems'
          : 'No VMs';
      },
    },
    watch: {
      failingOnly() {
        this.table.currentPage = 1;
      },
    },
    methods: {
      clockTime,
      healthOf,
      ago(time) {
        return relativeTime(time);
      },
      stateOf(row) {
        return vmStateInfo(row.state);
      },
      checked(row) {
        return row.checked !== false && (row.checks?.total ?? 0) > 0;
      },
      failing: failingOf,
      kinds(row) {
        return (row.failing_kinds ?? []).join(', ');
      },
      sortByState(a, b, asc) {
        const diff =
          this.stateOf(a).label.localeCompare(this.stateOf(b).label) ||
          a.name.localeCompare(b.name);
        return asc ? diff : -diff;
      },
      sortByFailing(a, b, asc) {
        const diff =
          failingOf(a) - failingOf(b) || a.name.localeCompare(b.name);
        return asc ? diff : -diff;
      },
    },
  };
</script>

<style scoped>
  .soh-vm-table-tools {
    display: flex;
    justify-content: flex-end;
    margin-bottom: 0.5rem;
  }

  /* the caption names the table for screen readers; the open row above says
     whose VMs these are */
  .soh-vm-table :deep(caption) {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }

  .soh-vm-table-error {
    margin-bottom: 0.5rem !important;
    padding: 0.5rem 0.75rem;
  }

  .soh-vm-table :deep(.table) {
    background: transparent;
    font-size: 0.86rem;
  }

  .soh-vm-table :deep(.table th),
  .soh-vm-table :deep(.table td) {
    color: #eee;
  }

  .soh-vm-table-state {
    font-weight: 600;
  }

  /* the icon and text centered in a tag */
  :deep(.soh-vm-table-state > span) {
    display: inline-flex;
    align-items: center;
    gap: 0.35em;
    line-height: 1;
  }

  .soh-vm-table-state .icon {
    margin: 0 !important;
    width: 1em;
    height: 1em;
  }

  .soh-vm-table-failing {
    display: inline-flex;
    align-items: center;
    gap: 0.35em;
  }

  /* 7:1 or more on the dark detail row, as on the overview */
  .t-warn {
    color: #ffe59c;
  }

  .num {
    font-variant-numeric: tabular-nums;
  }

  .sub {
    margin-left: 0.4em;
    font-size: 0.76rem;
    color: #e6e6e6;
  }

  .dash {
    color: #e6e6e6;
  }

  .soh-vm-table-empty {
    padding: 0.75rem 0;
    color: #e6e6e6;
    text-align: center;
  }
</style>
