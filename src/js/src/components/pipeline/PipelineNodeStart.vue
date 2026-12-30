<template>
  <g class="pipeline-node-start">
    <rect
      rx="13"
      id="svg_1"
      height="26"
      width="40"
      y="-13"
      x="-20"
      stroke-width="1.5" />
    <text
      id="svg_2"
      x="0"
      y="0"
      text-anchor="middle"
      dominant-baseline="central"
      class="pipeline-node-start__text"
      >{{ label }}</text
    >
  </g>
</template>
<script>
  export default {
    props: {
      label: {
        type: String,
      },
    },
  };
</script>

<style lang="css">
  .pipeline-node-start {
    stroke: none;
    fill: #8cc04f;
  }

  .pipeline-node-start__text {
    stroke: none;
    fill: #1a1a1a;
    font-size: 14px;
    font-weight: bold;
  }
</style>
