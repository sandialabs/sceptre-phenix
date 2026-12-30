<!--
  A line of the State of Health graph, straight from the center of one node
  box to the center of the other. It reads the node positions, not the
  handles, so a line to a node the graph does not render (it is out of view)
  still ends at that node's center. The cards cover the line ends.
-->
<template>
  <BaseEdge :id="id" :path="path" :interaction-width="0" />
</template>

<script setup>
  import { computed } from 'vue';
  import { BaseEdge } from '@vue-flow/core';

  defineOptions({ inheritAttrs: false });

  const props = defineProps({
    id: { type: String, required: true },
    sourceNode: { type: Object, required: true },
    targetNode: { type: Object, required: true },
  });

  // the center of a node's box: its position plus half its box
  const centerOf = (node) => {
    const { x, y } = node.computedPosition ?? node.position ?? { x: 0, y: 0 };
    const box = node.data?.box ?? { width: 0, height: 0 };
    return { x: x + box.width / 2, y: y + box.height / 2 };
  };

  const path = computed(() => {
    const a = centerOf(props.sourceNode);
    const b = centerOf(props.targetNode);
    return `M ${a.x},${a.y} L ${b.x},${b.y}`;
  });
</script>
