<template>
  <b-tooltip
    :label="text"
    type="is-dark"
    position="is-right"
    multilined
    :triggers="['hover', 'focus']">
    <button
      type="button"
      class="plain-button recording-mark"
      :aria-label="text">
      <b-icon icon="video" size="is-small" />
    </button>
  </b-tooltip>
</template>

<script setup>
  import { computed, onBeforeUnmount } from 'vue';

  import { typesText } from '@/recordings/recordings.js';
  import {
    now,
    relativeTime,
    rfc3339Ms,
    watchNow,
  } from '@/utils/relativeTime.js';

  // The mark beside the name of a VM that records: what it records and since
  // when, in a tooltip. It is a button only so that the keyboard reaches that.
  const props = defineProps({
    // a recordingSummary with at least one type
    recording: { type: Object, required: true },
  });

  onBeforeUnmount(watchNow());

  const text = computed(() => {
    const { types, paused, anyPaused, started } = props.recording;
    if (paused) return 'Recording paused';
    const note = anyPaused ? ' (one of the two is paused)' : '';
    const what = `Recording ${typesText(types)}${note}`;
    const since = rfc3339Ms(started);
    if (since === null) return what;
    // the clock of the server can be ahead of the browser's
    return `${what}, started ${relativeTime(since, Math.max(since, now.value))}`;
  });
</script>

<style scoped>
  /* 4.2:1 on the table's $background-bis; not a red dot, which marks a packet
     capture. At least 24px each way (WCAG 2.5.8). */
  .recording-mark {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 24px;
    min-height: 24px;
    margin-left: 0.25rem;
    color: #ff8fa3;
  }
</style>
