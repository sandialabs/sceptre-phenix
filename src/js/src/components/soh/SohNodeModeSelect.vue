<!--
  The State of Health graph's node display toggle: Simple round nodes or
  Detailed cards, a segmented strip built as the layout picker
  (SohLayoutSelect.vue), with a tooltip for each choice.
-->
<template>
  <div class="soh-mode-select">
    <span class="soh-mode-caption" id="soh-mode-caption">Nodes</span>
    <div
      class="soh-mode-seg"
      role="radiogroup"
      aria-labelledby="soh-mode-caption">
      <b-tooltip
        v-for="opt in options"
        :key="opt.id"
        :label="opt.hint"
        type="is-dark"
        position="is-bottom"
        :delay="300">
        <b-radio-button
          :model-value="modelValue"
          :native-value="opt.id"
          :disabled="disabled"
          type=""
          size="is-small"
          :aria-label="opt.label"
          @update:model-value="$emit('update:modelValue', $event)">
          <svg
            class="soh-mode-glyph"
            width="17"
            height="17"
            viewBox="0 0 20 20"
            fill="none"
            stroke="currentColor"
            stroke-width="1.3"
            aria-hidden="true">
            <template v-if="opt.id === 'simple'">
              <circle cx="10" cy="7" r="4.5" class="f" />
              <line x1="5" y1="16" x2="15" y2="16" />
            </template>
            <template v-else>
              <rect x="2" y="3.5" width="16" height="13" rx="2" />
              <line x1="2" y1="6.5" x2="18" y2="6.5" />
              <line x1="5" y1="10" x2="13" y2="10" />
              <line x1="5" y1="13" x2="10" y2="13" />
            </template>
          </svg>
          <span>{{ opt.label }}</span>
        </b-radio-button>
      </b-tooltip>
    </div>
  </div>
</template>

<script>
  // label: the button; hint: its tooltip
  const OPTIONS = [
    { id: 'simple', label: 'Simple', hint: 'Round nodes with a label' },
    {
      id: 'detailed',
      label: 'Detailed',
      hint: 'Cards with state, health, and checks',
    },
  ];

  export default {
    name: 'SohNodeModeSelect',
    props: {
      // 'simple' or 'detailed'
      modelValue: { type: String, required: true },
      disabled: { type: Boolean, default: false },
    },
    emits: ['update:modelValue'],
    computed: {
      options: () => OPTIONS,
    },
  };
</script>

<style scoped>
  .soh-mode-select {
    display: flex;
    flex: none;
    align-items: center;
    gap: 0.75rem;
  }

  .soh-mode-caption {
    font-size: 0.8rem;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    color: #e6e6e6;
  }

  .soh-mode-seg {
    display: inline-flex;
    border: 1px solid #828282;
    border-radius: 4px;
    /* no overflow: hidden, it would clip the tooltips; round the ends */
  }

  .soh-mode-seg > :first-child :deep(.b-radio.radio.button) {
    border-radius: 3px 0 0 3px;
  }

  .soh-mode-seg > :last-child :deep(.b-radio.radio.button) {
    border-radius: 0 3px 3px 0;
  }

  .soh-mode-seg :deep(.control) {
    margin: 0;
  }

  .soh-mode-seg :deep(.b-radio.radio.button) {
    border: 0;
    border-radius: 0;
    margin: 0;
    height: 2.1em;
    padding: 0 0.6em;
    gap: 0.45em;
    font-size: 0.92rem;
    /* whitesmoke is 8.1:1 here and white 7.2:1 on the hovered #575757 */
    background: #4a4a4a;
    color: whitesmoke;
  }

  .soh-mode-seg > :not(:first-child) :deep(.b-radio.radio.button) {
    box-shadow: inset 1px 0 0 #828282;
  }

  .soh-mode-seg :deep(.b-radio.radio.button:not(.is-selected):hover) {
    background: #575757;
    color: white;
  }

  .soh-mode-seg :deep(.b-radio.radio.button.is-selected) {
    background: whitesmoke;
    color: #2b2b2b;
    font-weight: 600;
  }

  .soh-mode-seg :deep(.b-radio.radio.button.is-disabled) {
    opacity: 0.45;
    cursor: not-allowed;
  }

  .soh-mode-glyph {
    flex: none;
  }

  .soh-mode-glyph .f {
    fill: currentColor;
    stroke: none;
  }
</style>
