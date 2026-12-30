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
          :label="button.text"
          @click="button.reason || click(button.action)">
        </b-button>
      </b-tooltip>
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
    // with their text, as Record and Resume recording have the same icon
    {
      action: 'record',
      tooltip: 'record',
      label: 'Record selected VMs',
      text: 'Record',
      type: 'is-light',
      icon: 'video',
    },
    {
      action: 'pauseRecording',
      tooltip: 'pause recording',
      label: 'Pause recording of selected VMs',
      text: 'Pause recording',
      type: 'is-light',
      icon: 'circle-pause',
    },
    {
      action: 'resumeRecording',
      tooltip: 'resume recording',
      label: 'Resume recording of selected VMs',
      text: 'Resume recording',
      type: 'is-light',
      icon: 'video',
    },
    {
      action: 'stopRecording',
      tooltip: 'stop recording',
      label: 'Stop recording of selected VMs',
      text: 'Stop recording',
      type: 'is-danger',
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
        return (this.modifyOpen ? STATE_BAR : MAIN_BAR).map((button) => ({
          ...button,
          reason:
            this.deniedReason(button.action) ??
            this.unsupportedReason(button.action),
        }));
      },
    },

    methods: {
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
