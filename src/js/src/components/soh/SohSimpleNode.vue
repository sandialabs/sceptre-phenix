<!--
  A round node of the State of Health graph's Simple display, as the graph
  drew its nodes before the cards: a circle filled with the VM's status color
  or custom fill, or with its image when it has neither, an orange edge for
  failing checks, and the name under it (simpleLook in flowModel.js). A VLAN
  is a circle with the VLAN icon and its alias. A VM's circle and name are
  one button that opens its card. Its accessible name, and a tip on hover and
  on focus, say the state and the health in text. Vue Flow's wrapper takes
  no focus (see SohFlowGraph.vue).
-->
<template>
  <div
    class="soh-simple-node"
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
    <div v-if="vlan" class="soh-simple-node-body">
      <span class="soh-simple-node-circle" aria-hidden="true">
        <img class="soh-simple-node-icon" :src="NODE_ICONS.vlan" alt="" />
      </span>
      <span class="soh-simple-node-label">
        <span class="is-sr-only">VLAN segment </span>{{ node.label
        }}<span v-if="data.vlanId != null" class="is-sr-only"
          >, VLAN {{ data.vlanId }}</span
        >
      </span>
    </div>
    <template v-else>
      <button
        type="button"
        class="soh-simple-node-body soh-simple-node-button"
        :class="{ 'is-tip-hidden': tipHidden }"
        :aria-label="name"
        @click.stop="openCard"
        @keydown.esc="tipHidden = true"
        @blur="tipHidden = false"
        @mouseleave="tipHidden = false">
        <span class="soh-simple-node-circle" aria-hidden="true">
          <img v-if="icon" class="soh-simple-node-icon" :src="icon" alt="" />
        </span>
        <span class="soh-simple-node-label">{{ node.label }}</span>
      </button>
      <!-- outside the button, so that its visible text is only the name (WCAG 2.5.3) -->
      <span class="soh-simple-node-tip" aria-hidden="true">
        <b>{{ node.label }}</b>
        <span>{{ state.label }} · {{ health.label }}</span>
      </span>
    </template>
  </div>
</template>

<script setup>
  import { computed, inject, ref } from 'vue';
  import { Handle, Position } from '@vue-flow/core';

  import {
    SOH_OPEN,
    cardHealth,
    cardState,
    nodeName,
  } from '@/utils/soh/flowModel.js';
  import { NODE_ICONS } from '@/utils/soh/nodeIcons.js';

  defineOptions({ inheritAttrs: false });

  const props = defineProps({
    id: { type: String, required: true },
    // {node, kind, box, look, running, highlighted, vlanId} (toFlowNodes)
    data: { type: Object, required: true },
  });

  const open = inject(SOH_OPEN, () => {});

  // Escape hides the tip until the pointer or the focus leaves (WCAG 1.4.13)
  const tipHidden = ref(false);

  const node = computed(() => props.data.node ?? {});
  const vlan = computed(() => props.data.kind === 'vlan');
  const look = computed(() => props.data.look ?? {});
  const icon = computed(() => NODE_ICONS[look.value.icon] ?? null);
  const state = computed(() => cardState(node.value, props.data.running));
  const health = computed(() => cardHealth(node.value));
  const name = computed(() => nodeName(node.value, props.data.running));
  const classes = computed(() => ({
    'is-vlan': vlan.value,
    'shows-icon': look.value.showIcon,
    'has-errors': look.value.failing,
    'is-highlighted': props.data.highlighted,
  }));
  const cssVars = computed(() => ({
    '--soh-simple-fill': look.value.fill,
    '--soh-simple-stroke': look.value.stroke,
    '--soh-simple-width': `${look.value.strokeWidth ?? 2}px`,
    '--soh-simple-dash': look.value.dash ?? 'solid',
  }));

  function openCard(event) {
    open(node.value, event.currentTarget);
  }
</script>

<style scoped>
  /* the box is NODE_BOXES.simple in graph.js, the circle SIMPLE_CIRCLE wide
     in its middle; only the circle and the name take the pointer */
  .soh-simple-node {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    box-sizing: border-box;
    width: 128px;
    height: 80px;
    padding-top: 24px;
    pointer-events: none;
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

  .soh-simple-node-body {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    /* SIMPLE_GAP */
    gap: 2px;
    max-width: 128px;
    margin: 0;
    padding: 0;
    border: 0;
    border-radius: 4px;
    background: none;
    color: #f5f5f5;
    font: inherit;
  }

  .soh-simple-node-button {
    pointer-events: auto;
    cursor: pointer;
  }

  .soh-simple-node.is-vlan .soh-simple-node-body {
    pointer-events: auto;
    cursor: grab;
  }

  .soh-simple-node-button:focus-visible {
    outline: 2px solid #ffffff;
    outline-offset: 2px;
  }

  .soh-simple-node-circle {
    display: flex;
    flex: none;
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

  .soh-simple-node-icon {
    display: none;
    width: 20px;
    height: 20px;
    object-fit: contain;
  }

  /* the image shows when there is no status color, and on hover and on
     focus, as the old graph showed it */
  .soh-simple-node.shows-icon .soh-simple-node-icon,
  .soh-simple-node-button:hover .soh-simple-node-icon,
  .soh-simple-node-button:focus-visible .soh-simple-node-icon {
    display: block;
  }

  .soh-simple-node-button:hover .soh-simple-node-circle,
  .soh-simple-node-button:focus-visible .soh-simple-node-circle {
    background: #262626;
  }

  .soh-simple-node.is-highlighted .soh-simple-node-circle {
    outline: 3px solid #ffdd57;
    outline-offset: 3px;
  }

  /* 7:1 on the graph and on a group box; SIMPLE_FONT and SIMPLE_LINE */
  .soh-simple-node-label {
    max-width: 128px;
    overflow: hidden;
    color: #f5f5f5;
    font-size: 18px;
    line-height: 22px;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  /* 6 px above the button, which starts at the 24 px padding of the node */
  .soh-simple-node-tip {
    position: absolute;
    bottom: calc(100% - 18px);
    left: 50%;
    display: none;
    flex-direction: column;
    padding: 4px 8px;
    border: 1px solid #b5b5b5;
    border-radius: 4px;
    background: #1f1f1f;
    color: #f5f5f5;
    font-size: 12px;
    line-height: 1.3;
    text-align: left;
    white-space: nowrap;
    transform: translateX(-50%);
  }

  .soh-simple-node-button:hover + .soh-simple-node-tip,
  .soh-simple-node-button:focus-visible + .soh-simple-node-tip {
    display: flex;
  }

  .soh-simple-node-button.is-tip-hidden + .soh-simple-node-tip {
    display: none;
  }
</style>
