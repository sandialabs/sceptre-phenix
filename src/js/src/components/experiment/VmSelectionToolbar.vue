<template>
  <b-field
    class="vm-selection-toolbar"
    position="is-center"
    grouped
    group-multiline>
    <b-field v-for="button in buttons" :key="button.action">
      <b-tooltip
        :label="button.reason ?? button.tooltip"
        type="is-light"
        multilined>
        <b-button
          :aria-label="button.label"
          :aria-disabled="button.reason ? 'true' : undefined"
          :class="['button', button.type]"
          :icon-left="button.icon"
          @click="button.reason || click(button.action)">
        </b-button>
      </b-tooltip>
    </b-field>
    <b-field v-if="!modifyOpen">
      <!-- not a modal in a narrow window: a pick can take the toolbar away
           before Buefy lets the page scroll again -->
      <b-dropdown
        ref="recordingMenu"
        class="vm-recording-menu"
        aria-role="menu"
        position="is-bottom-left"
        :mobile-modal="false"
        :trigger-tabindex="-1">
        <template #trigger>
          <b-button
            type="is-light"
            icon-left="video"
            icon-right="caret-down"
            aria-label="Recording of selected VMs">
            Recording
          </b-button>
        </template>
        <b-dropdown-item
          v-for="item in recordingItems"
          :key="item.action"
          class="vm-recording-item"
          aria-role="menuitem"
          :aria-label="item.label"
          :aria-description="item.reason ?? undefined"
          :disabled="!!item.reason"
          :aria-disabled="item.reason ? 'true' : undefined"
          @click="click(item.action)"
          @keydown.enter.prevent="$event.currentTarget.click()"
          @keydown.space.prevent="$event.currentTarget.click()"
          @focus="showReason(item, true)"
          @blur="showReason(item, false)">
          <b-tooltip
            :ref="`reason-${item.action}`"
            :label="item.reason ?? ''"
            :active="!!item.reason"
            type="is-light"
            position="is-left"
            multilined
            append-to-body
            class="vm-recording-tip">
            <b-icon :icon="item.icon" size="is-small" />
            <span>{{ item.text }}</span>
          </b-tooltip>
        </b-dropdown-item>
      </b-dropdown>
    </b-field>
    <hr style="width: 1px; height: 100%; margin: 0" />
  </b-field>
</template>

<script>
  import { roleAllowed } from '@/utils/rbac.js';
  import {
    RECORDING_ACTIONS,
    VM_ACTIONS,
    notPermittedReason,
    vmActionState,
  } from './vmActions.js';

  // the toolbar's buttons, and those that take their place while the modify
  // state actions are open
  const MAIN_BAR = [
    {
      action: 'start',
      tooltip: 'start',
      label: 'Start selected VMs',
      type: 'is-success',
      icon: 'play',
    },
    {
      action: 'pause',
      tooltip: 'pause',
      label: 'Pause selected VMs',
      type: 'is-warning',
      icon: 'pause',
    },
    {
      action: 'memorySnapshot',
      tooltip: 'create memory snapshot',
      label: 'Create memory snapshots of selected VMs',
      type: 'is-light',
      icon: 'database',
    },
    {
      action: 'commit',
      tooltip: 'create backing image',
      label: 'Create backing images for selected VMs',
      type: 'is-light',
      icon: 'save',
    },
    {
      action: 'snapshot',
      tooltip: 'create VM snapshot',
      label: 'Create snapshots of selected VMs',
      type: 'is-light',
      icon: 'clone',
    },
    {
      action: 'modify',
      tooltip: 'modify state',
      label: 'Modify state of selected VMs',
      type: 'is-light',
      icon: 'edit',
    },
  ];
  // the items of the Recording menu, which is the last of the main buttons
  const RECORDING_MENU = [
    {
      action: 'record',
      label: 'Record selected VMs',
      text: 'Record',
      icon: 'video',
    },
    {
      action: 'pauseRecording',
      label: 'Pause recording of selected VMs',
      text: 'Pause recording',
      icon: 'circle-pause',
    },
    {
      action: 'resumeRecording',
      label: 'Resume recording of selected VMs',
      text: 'Resume recording',
      icon: 'video',
    },
    {
      action: 'stopRecording',
      label: 'Stop recording of selected VMs',
      text: 'Stop recording',
      icon: 'video-slash',
    },
  ];
  const STATE_BAR = [
    {
      action: 'redeploy',
      tooltip: 'redeploy',
      label: 'Redeploy selected VMs',
      type: 'is-success',
      icon: 'history',
    },
    {
      action: 'resetDisk',
      tooltip: 'reset disk state',
      label: 'Reset disk state of selected VMs',
      type: 'is-success',
      icon: 'undo-alt',
    },
    {
      action: 'restart',
      tooltip: 'restart',
      label: 'Restart selected VMs',
      type: 'is-success',
      icon: 'sync-alt',
    },
    {
      action: 'shutdown',
      tooltip: 'shutdown',
      label: 'Shut down selected VMs',
      type: 'is-danger',
      icon: 'power-off',
    },
    {
      action: 'kill',
      tooltip: 'kill',
      label: 'Kill selected VMs',
      type: 'is-danger',
      icon: 'skull-crossbones',
    },
    {
      action: 'close',
      tooltip: 'close toolbar',
      label: 'Close state actions',
      type: 'is-light',
      icon: 'window-close',
    },
  ];

  // The toolbar of actions on the VMs selected in the VM table. An action
  // that the role may not take on every one of them, or that minimega does not
  // support, is greyed out, with the reason in its tooltip. It asks the page,
  // by event, to take an action on the selection.
  export default {
    name: 'VmSelectionToolbar',
    props: {
      // the names of the selected VMs
      selected: { type: Array, required: true },
      // the experiment's name, which RBAC checks VM permissions under
      experiment: { type: String, default: '' },
      // whether the modify state actions are open
      modifyOpen: { type: Boolean, default: false },
      // the RecordingSupport of the recording list, null when it is not known
      recordingSupport: { type: Object, default: null },
    },
    emits: [
      // (action): a VM action (see vmActions.js) to take on the selection
      'act',
      'update:modifyOpen',
    ],

    computed: {
      // the buttons that show; one with a `reason` cannot be taken now
      buttons() {
        return this.withReasons(this.modifyOpen ? STATE_BAR : MAIN_BAR);
      },

      recordingItems() {
        return this.withReasons(RECORDING_MENU);
      },
    },

    // Buefy puts the menu role on an inner element, which gets its name here
    mounted() {
      this.nameRecordingMenu();
    },
    updated() {
      this.nameRecordingMenu();
    },

    methods: {
      // each action with the reason why it cannot be taken now, or null
      withReasons(actions) {
        return actions.map((action) => ({
          ...action,
          reason:
            this.deniedReason(action.action) ??
            this.unsupportedReason(action.action),
        }));
      },

      // Shows the reason of a greyed menu item while the item has the focus:
      // the tooltip is inside the item, so it gets no focus of its own.
      showReason({ action, reason }, on) {
        const tooltip = this.$refs[`reason-${action}`]?.[0];
        if (on && reason) tooltip?.open();
        else tooltip?.close();
      },

      // the menu is gone while the modify state actions are open
      nameRecordingMenu() {
        const menu =
          this.$refs.recordingMenu?.$el.querySelector('.dropdown-content');
        menu?.setAttribute('aria-label', 'Recording of selected VMs');
        // Buefy marks the menu as modal, which ARIA allows only for a dialog
        menu?.removeAttribute('aria-modal');
      },

      // Why the role may not take the action on the selection: the first
      // permission it lacks on one of the VMs, or null when it may.
      deniedReason(action) {
        const rbac = VM_ACTIONS[action]?.rbac ?? [];
        for (const vm of this.selected) {
          const missing = rbac.find(
            ([resource, verb]) =>
              !roleAllowed(resource, verb, `${this.experiment}/${vm}`),
          );
          if (missing) return notPermittedReason(...missing);
        }
        return null;
      },

      // Why minimega cannot take a recording action, as the rows say it for a
      // running VM of which no more is known, or null.
      unsupportedReason(action) {
        if (!RECORDING_ACTIONS.includes(action)) return null;
        const vm = { running: true, recordingSupport: this.recordingSupport };
        return vmActionState(action, vm, { can: () => true }).reason;
      },

      click(action) {
        if (action == 'modify') {
          this.$emit('update:modifyOpen', true);
        } else if (action == 'close') {
          this.$emit('update:modifyOpen', false);
        } else {
          this.$emit('act', action);
        }
      },
    },
  };
</script>

<style scoped>
  .vm-recording-item {
    white-space: nowrap;
  }

  /* the tooltip's trigger fills the row, so the whole row shows it */
  .vm-recording-item :deep(.vm-recording-tip),
  .vm-recording-item :deep(.vm-recording-tip .tooltip-trigger) {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    width: 100%;
  }
</style>
