<!-- The State of Health of one VM, as GET /experiments/{name}/soh/vms/{vm}
gives it: a status line, the bar of a run that checks it, its counts, what the
soh app is set to check, and a table of checks for each kind. It shows what
it is given and asks for nothing. -->
<template>
  <div class="soh-vm-sections">
    <p v-if="error" class="notification is-danger soh-vm-error">
      {{ error }}
    </p>
    <p v-else-if="loading && !detail" class="soh-vm-loading">
      Reading the State of Health of the VM…
    </p>

    <template v-if="detail">
      <p class="soh-vm-status">
        <span class="soh-vm-status-text">
          <b-icon :icon="status.icon" size="is-small" />
          <span>{{ status.text }}</span>
        </span>
        <span v-if="checkedAt" class="soh-vm-checked">
          Last checked <TimeWithAge :time="checkedAt" />
        </span>
      </p>

      <ExperimentProgress
        v-if="progressShown"
        class="soh-vm-progress"
        :name="experiment"
        :progress="progress"
        :failure="failure" />

      <StatStrip
        class="soh-vm-stats"
        :label="`Check counts of VM ${detail.name || ''}`.trim()"
        :stats="stats" />

      <div v-if="configuration.length" class="soh-vm-config">
        <component :is="heading" class="soh-vm-heading">
          Configuration
        </component>
        <dl class="soh-vm-config-list">
          <div
            v-for="item in configuration"
            :key="item.label"
            class="soh-vm-config-item">
            <dt>{{ item.label }}</dt>
            <dd>
              <ul v-if="Array.isArray(item.value)">
                <li v-for="(line, index) in item.value" :key="index">
                  {{ line }}
                </li>
              </ul>
              <template v-else>{{ item.value }}</template>
            </dd>
          </div>
        </dl>
      </div>

      <div
        v-for="kind in kinds"
        :key="kind.key"
        :class="['soh-vm-kind', `soh-vm-kind-${kind.key}`]">
        <component :is="heading" class="soh-vm-heading">
          {{ kind.label }}
          <span class="soh-vm-kind-count"
            >{{ kind.passing }}/{{ kind.total }}</span
          >
          <span class="is-sr-only">{{ ' passing' }}</span>
        </component>
        <b-table
          class="soh-vm-table"
          :data="kind.rows"
          :caption="`${kind.label} checks of VM ${detail.name || ''}`.trim()"
          default-sort="time"
          default-sort-direction="desc"
          narrowed>
          <b-table-column
            v-slot="props"
            field="target"
            label="Target"
            sortable
            header-class="sort-inline">
            <span class="soh-vm-target">{{ props.row.target }}</span>
          </b-table-column>
          <b-table-column
            v-if="kind.key === 'reachability'"
            v-slot="props"
            field="source"
            label="Source"
            sortable
            header-class="sort-inline">
            {{ props.row.source }}
          </b-table-column>
          <b-table-column
            v-slot="props"
            field="result"
            label="Result"
            sortable
            header-class="sort-inline">
            <span :class="['soh-vm-result', `is-${props.row.result}`]">
              <b-icon :icon="RESULTS[props.row.result].icon" size="is-small" />
              <span>{{ RESULTS[props.row.result].label }}</span>
            </span>
          </b-table-column>
          <b-table-column
            v-slot="props"
            field="text"
            label="Detail"
            sortable
            header-class="sort-inline">
            <span class="soh-vm-detail">{{ props.row.text }}</span>
          </b-table-column>
          <b-table-column
            v-slot="props"
            field="time"
            label="Checked"
            sortable
            header-class="sort-inline">
            <TimeWithAge :time="props.row.time" fallback="" />
          </b-table-column>
        </b-table>
      </div>
    </template>
  </div>
</template>

<script>
  import ExperimentProgress from '@/components/ExperimentProgress.vue';
  import StatStrip from '@/components/StatStrip.vue';
  import TimeWithAge from '@/components/TimeWithAge.vue';
  import { progressActive } from '@/utils/experimentProgress.js';
  import {
    CHECK_KINDS,
    checkRows,
    healthOf,
    lastChecked,
    skipText,
    totalTally,
  } from '@/utils/soh/vmHealth.js';

  // how each result of a check is shown, with an icon and text
  const RESULTS = Object.freeze({
    passed: { label: 'Passed', icon: 'check-circle' },
    failed: { label: 'Failed', icon: 'exclamation-triangle' },
    'not-checked': { label: 'Not checked yet', icon: 'question-circle' },
  });

  const lines = (value) => (Array.isArray(value) ? value : []);

  export default {
    name: 'SohVmSections',
    components: { ExperimentProgress, StatStrip, TimeWithAge },
    props: {
      // the VM's State of Health detail, or null while it loads
      detail: { type: Object, default: null },
      // the bar of a run that checks the VM, and why a run failed
      progress: { type: Object, default: null },
      failure: { type: Object, default: null },
      loading: { type: Boolean, default: false },
      // why the detail could not load
      error: { type: String, default: '' },
      // the level of each heading, as the page around it needs
      headingLevel: { type: Number, default: 3 },
      // the experiment's name, for the bar's accessible name
      experiment: { type: String, default: '' },
    },
    setup() {
      return { RESULTS };
    },
    computed: {
      heading() {
        return `h${Math.min(6, Math.max(2, this.headingLevel))}`;
      },
      results() {
        return this.detail?.results ?? null;
      },
      configured() {
        return this.detail?.configured ?? {};
      },
      tally() {
        return totalTally(this.results);
      },
      checkedAt() {
        return lastChecked(this.results);
      },
      status() {
        if (this.configured.error) {
          return {
            icon: 'exclamation-triangle',
            text: `The soh app configuration cannot be read: ${this.configured.error}`,
          };
        }
        const health = healthOf(this.detail);
        if (health.key === 'skipped') {
          return { icon: health.icon, text: skipText(this.detail) };
        }
        return { icon: health.icon, text: health.label };
      },
      progressShown() {
        return !!this.failure || progressActive(this.progress);
      },
      stats() {
        return [
          { key: 'checks', label: 'Checks', value: String(this.tally.total) },
          {
            key: 'passing',
            label: 'Passing',
            value: String(this.tally.passing),
            tone: 'success',
          },
          {
            key: 'failing',
            label: 'Failing',
            value: String(this.tally.failing),
          },
          {
            key: 'cpu',
            label: 'CPU load',
            value: this.results?.cpuLoad || 'None',
          },
        ];
      },
      // What the soh app is set to check that the tables do not list.
      configuration() {
        const c = this.configured;
        if (!c.checked) return [];
        const items = [
          {
            label: 'Network config',
            value: c.network_config ? 'On' : 'Off',
          },
          {
            label: 'Interfaces',
            value: lines(c.interfaces).map((i) =>
              [i?.name, i?.vlan && `VLAN ${i.vlan}`, i?.address, i?.proto]
                .filter(Boolean)
                .join(', '),
            ),
          },
          { label: 'Reachability', value: c.reachability || 'off' },
          {
            label: 'Custom reachability',
            value: lines(c.custom_reachability).map(
              (r) => `${r?.dst ?? ''} ${r?.proto ?? ''}/${r?.port ?? ''}`,
            ),
          },
          {
            label: 'Custom tests',
            value: lines(c.custom_tests).map((t) =>
              t?.executor ? `${t?.name} (${t.executor})` : `${t?.name}`,
            ),
          },
        ];
        return items.filter(
          (item) => !Array.isArray(item.value) || item.value.length,
        );
      },
      kinds() {
        return CHECK_KINDS.map((kind) => {
          const rows = checkRows(this.detail, kind.key);
          return {
            key: kind.key,
            label: kind.label,
            rows,
            total: rows.length,
            passing: rows.filter((row) => row.result === 'passed').length,
          };
        }).filter((kind) => kind.rows.length);
      },
    },
  };
</script>

<style scoped>
  .soh-vm-error,
  .soh-vm-loading {
    margin-bottom: 0.75rem;
  }

  .soh-vm-status {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.25rem 1.25rem;
    margin-bottom: 0.75rem;
  }

  .soh-vm-status-text {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    font-weight: 600;
  }

  .soh-vm-progress,
  .soh-vm-stats {
    margin-bottom: 0.75rem;
  }

  .soh-vm-config,
  .soh-vm-kind {
    margin-bottom: 1rem;
  }

  /* !important: the heading reset in _general.scss sets its own margins */
  .soh-vm-heading {
    display: flex;
    align-items: baseline;
    gap: 0.5rem;
    margin: 0 0 0.4rem !important;
    font-size: 0.75rem;
    font-weight: 700;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: #e6e6e6;
  }

  .soh-vm-kind-count {
    font-variant-numeric: tabular-nums;
    letter-spacing: normal;
  }

  .soh-vm-config-list {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 0.25rem 1rem;
    margin: 0;
  }

  .soh-vm-config-item {
    display: contents;
  }

  .soh-vm-config-item dt {
    font-weight: 600;
  }

  .soh-vm-config-item dd {
    margin: 0;
    overflow-wrap: anywhere;
  }

  /* one line under another, not the two columns that _general.scss gives a list */
  .soh-vm-config-item ul {
    columns: auto;
    list-style: none;
    margin: 0 !important;
  }

  /* the caption names the table for screen readers; the heading shows it */
  .soh-vm-table :deep(caption) {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }

  .soh-vm-result {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    white-space: nowrap;
  }

  .soh-vm-target,
  .soh-vm-detail {
    overflow-wrap: anywhere;
  }
</style>
