<template>
  <div v-if="!vm.external" class="row-actions">
    <b-tooltip
      v-for="action in actions"
      :key="buttonKey(action.name)"
      :label="action.reason || action.description || action.label"
      type="is-dark"
      position="is-left"
      multilined>
      <button
        :class="[
          'button',
          action.type || 'is-light',
          'is-small',
          `vm-row-${action.name}`,
          { 'is-loading': action.pending },
        ]"
        :aria-label="action.label"
        :aria-busy="action.pending"
        :aria-disabled="action.disabled || action.pending ? 'true' : undefined"
        @click="
          action.disabled || action.pending || $emit('action', action.name)
        ">
        <b-icon :icon="action.icon" />
      </button>
    </b-tooltip>
  </div>
</template>

<script>
  import { roleAllowed } from '@/utils/rbac.js';
  import {
    buttonKey,
    rowActionNames,
    rowSwapOf,
    vmButtonStates,
  } from './vmActions.js';

  // The VM table's Actions column: compact icon buttons, greyed out with the
  // reason in their tooltip when the role or the VM's state rules them out;
  // they stay focusable so the keyboard reaches it. They wrap onto more rows
  // rather than widen the column.
  export default {
    name: 'VmRowActions',
    props: {
      vm: { type: Object, required: true },
      // experiment/vm, the name RBAC checks this VM's permissions against
      fullName: { type: String, required: true },
      // the actions still running for this VM, shown as spinners
      pending: { type: Array, default: () => [] },
    },
    emits: ['action'],
    setup: () => ({ buttonKey }),
    computed: {
      actions() {
        return vmButtonStates(rowActionNames(this.vm), this.vm, {
          can: (resource, verb) => roleAllowed(resource, verb, this.fullName),
        }).map((action) => ({
          ...action,
          pending: [action.name, rowSwapOf(action.name)].some((name) =>
            this.pending.includes(name),
          ),
        }));
      },
    },
  };
</script>

<style scoped>
  /* three buttons to a row, centered, the rest wrapping below */
  .row-actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: 4px;
    max-width: calc(3 * 2.25rem + 2 * 4px);
    margin: 0 auto;
  }

  .row-actions :deep(.b-tooltip) {
    display: block;
  }

  .row-actions .button {
    width: 2.25rem;
  }
</style>
