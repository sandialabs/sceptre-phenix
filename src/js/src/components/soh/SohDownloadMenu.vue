<!-- Download menu for the State of Health graph: PNG, JPEG, SVG, GEXF,
     draw.io or Mermaid. -->
<template>
  <b-dropdown
    class="soh-download"
    position="is-bottom-left"
    :disabled="disabled"
    aria-role="menu">
    <template #trigger>
      <b-button
        type="is-light"
        icon-left="download"
        icon-right="chevron-down"
        :loading="busy"
        :disabled="disabled">
        Download
      </b-button>
    </template>
    <b-dropdown-item
      v-for="f in formats"
      :key="f.id"
      class="soh-download-item"
      aria-role="menuitem"
      @click="$emit('download', f.id)">
      <b-icon :icon="f.icon" size="is-small" />
      <span>
        <b>{{ f.label }}</b>
        <small>{{ f.hint }}</small>
      </span>
    </b-dropdown-item>
  </b-dropdown>
</template>

<script>
  const DOWNLOAD_FORMATS = [
    {
      id: 'png',
      label: 'PNG',
      icon: 'image',
      hint: 'Image of the whole graph, 2× size',
    },
    {
      id: 'jpeg',
      label: 'JPEG',
      icon: 'camera',
      hint: 'Smaller image of the whole graph, 2× size',
    },
    {
      id: 'svg',
      label: 'SVG',
      icon: 'file-code',
      hint: 'Vector image of the whole graph',
    },
    {
      id: 'gexf',
      label: 'GEXF',
      icon: 'share-nodes',
      hint: 'Graph with VM and SOH data for Gephi',
    },
    {
      id: 'drawio',
      label: 'draw.io',
      icon: 'diagram-project',
      hint: 'Diagram to edit, with SOH tooltips',
    },
    {
      id: 'mermaid',
      label: 'Mermaid',
      icon: 'file-lines',
      hint: 'Flowchart text for Markdown',
    },
  ];

  export default {
    name: 'SohDownloadMenu',
    props: {
      disabled: { type: Boolean, default: false },
      busy: { type: Boolean, default: false },
    },
    emits: ['download'],
    computed: {
      formats: () => DOWNLOAD_FORMATS,
    },
  };
</script>

<style scoped>
  .soh-download :deep(.dropdown-menu) {
    min-width: 16rem;
  }

  .soh-download-item {
    display: flex !important;
    align-items: center;
    gap: 0.7rem;
    white-space: nowrap;
    padding-right: 1rem !important;
  }

  .soh-download-item > span:not(.icon) {
    display: flex;
    flex-direction: column;
    line-height: 1.2;
  }

  /* the menu is $scheme-main (#575757); only white has 7:1 on it */
  .soh-download-item small {
    color: #ffffff;
    font-size: 0.78rem;
  }
</style>
