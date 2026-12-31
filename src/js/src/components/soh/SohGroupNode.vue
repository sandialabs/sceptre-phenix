<!--
  A group box of the State of Health graph: the dashed box a layout draws
  around a VLAN and its hosts. Its heading links to the VLAN's ID on the VLANs
  page when the ID is known and the graph is not zoomed out below
  COMPACT_ZOOM, where the link and the cards are too close to be separate
  targets (WCAG 2.5.8). Only the link takes the pointer, so the cards and the
  pane under the box stay usable.
-->
<template>
  <div class="soh-group-node" :data-node-id="id">
    <template v-if="data.label != null">
      <router-link
        v-if="data.vlanId != null && !compact"
        class="soh-group-link"
        :to="{ name: 'vlans', query: { vlan: String(data.vlanId) } }"
        >{{ heading }}</router-link
      >
      <span v-else class="soh-group-heading">{{ heading }}</span>
    </template>
  </div>
</template>

<script setup>
  import { computed } from 'vue';
  import { useVueFlow } from '@vue-flow/core';

  import { COMPACT_ZOOM } from '@/utils/soh/flowModel.js';

  defineOptions({ inheritAttrs: false });

  const props = defineProps({
    id: { type: String, required: true },
    // {label, vlanId, members} (groupNodes)
    data: { type: Object, required: true },
  });

  const heading = computed(() =>
    props.data.vlanId == null
      ? props.data.label
      : `${props.data.label} (${props.data.vlanId})`,
  );

  const { viewport } = useVueFlow();
  const compact = computed(() => viewport.value.zoom < COMPACT_ZOOM);
</script>

<style scoped>
  .soh-group-node {
    box-sizing: border-box;
    width: 100%;
    height: 100%;
    padding: 4px 10px;
    border: 1px dashed #9aa7b5;
    border-radius: 8px;
    background: rgb(255 255 255 / 5%);
    pointer-events: none;
  }

  .soh-group-heading,
  .soh-group-link {
    font-size: 13px;
    font-weight: 600;
    color: #dfe6ee;
  }

  /* 7:1 on the graph */
  .soh-group-link {
    color: #d0ecf3;
    text-decoration: underline;
    pointer-events: auto;
  }

  .soh-group-link:focus-visible {
    outline: 2px solid #ffffff;
    outline-offset: 2px;
  }
</style>
