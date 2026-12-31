<!-- The keys panel of the recording player: the typed text of the keyboard
     recording, one button for each line, which seeks to its time. -->
<script setup>
  import { computed, nextTick, ref, watch } from 'vue';

  import { clockText } from './recordings.js';

  const props = defineProps({
    // [{ time, text }] with the time in ms, or null while they load
    lines: { type: Array, default: null },
    // the text of the error, or ''
    error: { type: String, default: '' },
    // where the recording is, in ms
    time: { type: Number, required: true },
  });

  const emit = defineEmits(['seek']);

  const list = ref(null);
  const current = computed(
    () => props.lines?.findLastIndex((line) => line.time <= props.time) ?? -1,
  );
  const note = computed(() => {
    if (props.error) return props.error;
    if (!props.lines) return 'Loading…';
    return props.lines.length ? '' : 'No keys were typed.';
  });

  watch(
    current,
    async () => {
      await nextTick();
      list.value
        ?.querySelector('[aria-current]')
        ?.scrollIntoView({ block: 'nearest' });
    },
    { immediate: true },
  );
</script>

<template>
  <section class="recording-keys" aria-labelledby="recording-keys-title">
    <h2 id="recording-keys-title" class="recording-keys-title">Keys</h2>
    <p class="recording-keys-note" role="status">{{ note }}</p>
    <ol v-if="!note" ref="list" class="recording-keys-list">
      <li v-for="(line, i) in lines" :key="i">
        <button
          type="button"
          class="recording-key"
          :aria-current="i === current ? 'true' : undefined"
          @click="emit('seek', line.time)">
          <span>{{ clockText(Math.floor(line.time / 1000)) }}</span>
          {{ ' ' }}
          <span class="recording-key-text">{{ line.text }}</span>
        </button>
      </li>
    </ol>
  </section>
</template>
