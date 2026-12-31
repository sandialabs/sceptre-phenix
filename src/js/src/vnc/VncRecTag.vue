<!-- The tag that tells a user of the console that the VM is recorded: REC, or
     REC paused while each of its recordings is paused. It draws nothing for a
     VM that is not recorded, and while that is not known. -->
<script setup>
  import { computed } from 'vue';

  const props = defineProps({
    // what records of the VM (a recordingSummary), or null when not known
    recording: { type: Object, default: null },
    // in the corner of the screen, over it
    overlay: { type: Boolean, default: false },
  });

  const tag = computed(() => {
    if (!props.recording?.types.length) return null;
    return props.recording.paused
      ? { type: 'is-info', icon: 'circle-pause', text: 'REC paused' }
      : { type: 'is-danger', icon: 'video', text: 'REC' };
  });
</script>

<template>
  <span
    v-if="tag"
    :class="[
      'tag is-small vnc-rec-tag',
      tag.type,
      { 'vnc-rec-overlay': overlay },
    ]">
    <b-icon :icon="tag.icon" size="is-small" aria-hidden="true" />
    {{ tag.text }}
  </span>
</template>

<style lang="scss">
  // Not scoped: the REC and REPLAY tags of the console top bar and of the pane
  // headers have the same look.
  .tag.vnc-rec-tag,
  .tag.vnc-replay-tag {
    gap: 6px;
    // digits of one width: the bar does not move as the time counts
    font-variant-numeric: tabular-nums;

    // Bulma pulls the text over the only icon of a tag
    .icon:first-child:last-child {
      margin-right: 0;
    }
  }

  // over the screen, which keeps the pointer
  .vnc-rec-overlay {
    position: absolute;
    top: 8px;
    left: 8px;
    z-index: 1;
    pointer-events: none;
  }
</style>
