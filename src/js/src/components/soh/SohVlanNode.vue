<!--
  A VLAN of the State of Health graph: a pill with the VLAN icon, its alias
  and its ID when known. It has no control: the VLAN links are on the VLAN
  group boxes (SohGroupNode.vue).
-->
<template>
  <div class="soh-vlan-node" :data-node-id="id">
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
    <img class="soh-vlan-node-icon" :src="NODE_ICONS.vlan" alt="" />
    <span class="soh-vlan-node-text">
      <span class="is-sr-only">VLAN segment </span>
      <span class="soh-vlan-node-alias">{{ data.node?.label }}</span>
      <span v-if="data.vlanId != null" class="soh-vlan-node-id">
        VLAN {{ data.vlanId }}
      </span>
    </span>
  </div>
</template>

<script setup>
  import { Handle, Position } from '@vue-flow/core';

  import { NODE_ICONS } from '@/utils/soh/nodeIcons.js';

  defineOptions({ inheritAttrs: false });

  defineProps({
    id: { type: String, required: true },
    // {node, vlanId} (toFlowNodes)
    data: { type: Object, required: true },
  });
</script>

<style scoped>
  /* the box is NODE_BOX.vlan in graph.js */
  .soh-vlan-node {
    display: flex;
    align-items: center;
    gap: 8px;
    box-sizing: border-box;
    width: 160px;
    height: 44px;
    padding: 0 14px 0 10px;
    border: 1px solid #9aa7b5;
    border-radius: 22px;
    background: #262626;
    color: #f5f5f5;
    font-size: 12px;
    line-height: 1.2;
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

  .soh-vlan-node-icon {
    flex: none;
    width: 24px;
    height: 24px;
  }

  .soh-vlan-node-text {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .soh-vlan-node-alias {
    overflow: hidden;
    font-size: 13px;
    font-weight: 600;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .soh-vlan-node-id {
    color: #e6e6e6;
  }
</style>
