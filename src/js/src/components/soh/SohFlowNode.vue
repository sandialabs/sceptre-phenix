<!--
  A VM card of the State of Health graph: its icon, name, state, addresses,
  a chip for each kind of check and how many fail, failing kinds first and a
  '+N' chip for the kinds that do not fit. The state and the health
  are text with an icon, never color alone. The name is a button that opens
  the VM's card; below COMPACT_ZOOM the card shows only its icon, name, state
  and health. Vue Flow's wrapper takes no focus (see SohFlowGraph.vue).
-->
<template>
  <div
    class="soh-flow-node"
    :class="classes"
    :style="cssVars"
    :data-node-id="id">
    <Handle
      type="target"
      :position="Position.Top"
      :connectable="false"
      class="soh-handle"
      aria-hidden="true" />
    <Handle
      type="source"
      :position="Position.Bottom"
      :connectable="false"
      class="soh-handle"
      aria-hidden="true" />
    <div class="soh-flow-node-head">
      <img v-if="icon" class="soh-flow-node-icon" :src="icon" alt="" />
      <button
        type="button"
        class="soh-flow-node-name nodrag"
        :aria-label="nameLabel"
        @click.stop="openCard">
        {{ node.label }}
      </button>
    </div>
    <div class="soh-flow-node-row">
      <span class="soh-flow-node-status">
        <b-icon :icon="state.icon" size="is-small" />
        <span>{{ state.label }}</span>
      </span>
      <span class="soh-flow-node-badge" :class="`is-${health.key}`">
        <b-icon :icon="health.icon" size="is-small" />
        <span>{{ health.label }}</span>
      </span>
    </div>
    <template v-if="!compact">
      <p v-if="ips.length" class="soh-flow-node-ips" :title="ips.join(', ')">
        <span class="is-sr-only">IP addresses: </span>{{ ipText }}
      </p>
      <ul v-if="chips.shown.length || more" class="soh-flow-node-tally">
        <li
          v-for="kind in chips.shown"
          :key="kind.key"
          class="soh-flow-node-chip"
          :class="{ 'is-failing': kind.failing > 0 }"
          :title="`${kind.label}: ${kind.passing} of ${kind.total} passing`">
          <b-icon
            v-if="kind.failing > 0"
            icon="exclamation-triangle"
            size="is-small" />
          <span aria-hidden="true">{{ chipText(kind) }}</span>
          <span class="is-sr-only"
            >{{ kind.label }}: {{ kind.passing }} of
            {{ kind.total }} passing</span
          >
        </li>
        <li
          v-if="more"
          class="soh-flow-node-chip is-more"
          :class="{ 'is-failing': more.failing }"
          :title="more.title">
          <span aria-hidden="true">+{{ more.count }}</span>
          <span class="is-sr-only">{{ more.spoken }}</span>
        </li>
      </ul>
    </template>
  </div>
</template>

<script setup>
  import { computed, inject } from 'vue';
  import { Handle, Position, useVueFlow } from '@vue-flow/core';

  import {
    COMPACT_ZOOM,
    SOH_OPEN,
    cardChips,
    cardHealth,
    cardState,
    chipText,
    nodeName,
    osIconKey,
  } from '@/utils/soh/flowModel.js';
  import { cardAccent } from '@/utils/soh/graph.js';
  import { NODE_ICONS } from '@/utils/soh/nodeIcons.js';

  defineOptions({ inheritAttrs: false });

  const props = defineProps({
    id: { type: String, required: true },
    // {node, kind, box, style, running, highlighted} (toFlowNodes)
    data: { type: Object, required: true },
  });

  const open = inject(SOH_OPEN, () => {});
  const { viewport } = useVueFlow();

  const node = computed(() => props.data.node ?? {});
  const compact = computed(() => viewport.value.zoom < COMPACT_ZOOM);
  const state = computed(() => cardState(node.value, props.data.running));
  const health = computed(() => cardHealth(node.value));
  const icon = computed(() => NODE_ICONS[osIconKey(node.value)] ?? null);
  const chips = computed(() => cardChips(node.value.soh));
  // the '+N' chip of the kinds that do not fit, with each one in its title
  const more = computed(() => {
    const { hidden } = chips.value;
    if (!hidden.length) return null;
    const count = hidden.length;
    const failing = hidden.filter((k) => k.failing > 0).length;
    return {
      count,
      failing: failing > 0,
      title: hidden
        .map((k) => `${k.label}: ${k.passing} of ${k.total} passing`)
        .join('\n'),
      spoken:
        `${count} more ${count === 1 ? 'kind' : 'kinds'} of checks` +
        (failing ? `, ${failing} failing` : ''),
    };
  });
  const ips = computed(() =>
    (node.value.ips ?? []).filter((ip) => typeof ip === 'string' && ip),
  );
  const ipText = computed(() => {
    const shown = ips.value.slice(0, 2).join(', ');
    const more = ips.value.length - 2;
    return more > 0 ? `${shown} +${more}` : shown;
  });
  const nameLabel = computed(() => nodeName(node.value, props.data.running));
  const classes = computed(() => [
    `is-${String(node.value.status ?? '').toLowerCase()}`,
    {
      'has-failures': health.value.key === 'failing',
      'has-errors': Boolean(node.value.soh?.errors),
      'is-highlighted': props.data.highlighted,
      'is-compact': compact.value,
    },
  ]);
  const cssVars = computed(() => ({
    ...props.data.style,
    '--soh-status-accent':
      cardAccent(node.value.status, props.data.running) ?? 'transparent',
  }));

  function openCard(event) {
    open(node.value, event.currentTarget);
  }
</script>

<style scoped>
  /* the box is NODE_BOX.vm in graph.js; the layouts space the cards by it */
  .soh-flow-node {
    position: relative;
    box-sizing: border-box;
    width: 208px;
    height: 100px;
    overflow: hidden;
    padding: 12px 8px 6px;
    border: 1px var(--soh-border-style, solid) var(--soh-border, #b5b5b5);
    border-radius: 6px;
    background: #262626;
    color: #f5f5f5;
    font-size: 12px;
    line-height: 1.3;
    cursor: pointer;
  }

  /* the status accent, or the custom fill */
  .soh-flow-node::before {
    content: '';
    position: absolute;
    inset: 0 0 auto;
    height: 6px;
    background: var(--soh-accent, var(--soh-status-accent));
  }

  .soh-flow-node.has-errors {
    border: 2px solid #ff9900;
  }

  .soh-flow-node.is-highlighted {
    outline: 3px solid #ffdd57;
    outline-offset: 3px;
  }

  .soh-handle {
    top: 50%;
    left: 50%;
    width: 1px;
    height: 1px;
    min-width: 0;
    min-height: 0;
    border: 0;
    opacity: 0;
    transform: translate(-50%, -50%);
    pointer-events: none;
  }

  .soh-flow-node-head {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }

  .soh-flow-node-icon {
    flex: none;
    width: 22px;
    height: 22px;
  }

  .soh-flow-node-name {
    min-width: 0;
    overflow: hidden;
    padding: 0 2px;
    border: 0;
    border-radius: 3px;
    background: none;
    color: #ffffff;
    font: inherit;
    font-size: 14px;
    font-weight: 600;
    text-align: left;
    text-overflow: ellipsis;
    white-space: nowrap;
    cursor: pointer;
  }

  .soh-flow-node-name:hover {
    text-decoration: underline;
  }

  .soh-flow-node-name:focus-visible {
    outline: 2px solid #ffffff;
    outline-offset: 1px;
  }

  .soh-flow-node-row {
    display: flex;
    justify-content: space-between;
    gap: 6px;
    margin-top: 3px;
    white-space: nowrap;
  }

  .soh-flow-node-status,
  .soh-flow-node-badge {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    min-width: 0;
    color: #e6e6e6;
  }

  .soh-flow-node-badge {
    font-weight: 600;
  }

  /* 7:1 on the card */
  .soh-flow-node-badge.is-failing {
    color: #ff9900;
  }

  .soh-flow-node-row :deep(.icon) {
    width: 1em;
    height: 1em;
  }

  .soh-flow-node-ips {
    margin: 2px 0 0;
    overflow: hidden;
    color: #e6e6e6;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .soh-flow-node-tally {
    display: flex;
    gap: 3px;
    margin: 3px 0 0;
    padding: 0;
    overflow: hidden;
    list-style: none;
  }

  .soh-flow-node-chip {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 2px;
    padding: 0 4px;
    border-radius: 3px;
    background: #3a3a3a;
    color: #f0f0f0;
    font-size: 11px;
    white-space: nowrap;
  }

  .soh-flow-node-chip.is-failing {
    background: #ffdd57;
    color: #1f1f1f;
  }

  .soh-flow-node-chip :deep(.icon) {
    width: 1em;
    height: 1em;
  }

  /* far out, a card shows its name and state large enough to read */
  .soh-flow-node.is-compact .soh-flow-node-icon {
    width: 30px;
    height: 30px;
  }

  .soh-flow-node.is-compact .soh-flow-node-name {
    font-size: 22px;
  }

  .soh-flow-node.is-compact .soh-flow-node-row {
    flex-direction: column;
    gap: 2px;
    font-size: 16px;
  }
</style>
