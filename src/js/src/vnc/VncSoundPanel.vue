<!-- The Sound panel of the console top bar: the state of the active pane's
     sound or why it has none, the button that turns it on or off, and the
     volume, which all panes share. -->
<script setup>
  import { computed } from 'vue';

  const props = defineProps({
    // the sound of the pane is on, also while it waits or is blocked
    on: { type: Boolean, default: false },
    // why the VM has no sound now, or null
    reason: { type: String, default: null },
    // the state of the sound, or the reason
    text: { type: String, required: true },
    // 0 to 100
    volume: { type: Number, required: true },
  });

  const emit = defineEmits(['toggle', 'update:volume']);

  const disabled = computed(() => Boolean(props.reason) && !props.on);
</script>

<template>
  <div class="vnc-sound">
    <p
      id="vnc-sound-state"
      class="vnc-panel-note vnc-sound-state"
      role="status">
      {{ text }}
    </p>
    <div class="vnc-panel-row">
      <b-button
        size="is-small"
        :aria-disabled="disabled ? 'true' : undefined"
        :aria-describedby="disabled ? 'vnc-sound-state' : undefined"
        @click="disabled || emit('toggle')">
        {{ on ? 'Turn sound off' : 'Turn sound on' }}
      </b-button>
    </div>
    <label class="vnc-panel-field">
      <span>Volume · {{ volume }}%</span>
      <input
        type="range"
        min="0"
        max="100"
        step="5"
        :value="volume"
        @input="emit('update:volume', Number($event.target.value))" />
    </label>
  </div>
</template>
