<!-- The State of Health section of a running VM's details card: the VM's
checks, "Run checks" for it alone, and a link to the experiment's State of
Health graph. -->
<template>
  <div class="vm-section vm-soh">
    <h3 class="vm-section-title vm-soh-title">State of Health</h3>
    <SohVmSections
      :experiment="experiment"
      :detail="detail"
      :progress="progress"
      :failure="failure"
      :loading="loading"
      :error="error"
      :heading-level="4" />
    <div class="vm-soh-actions">
      <template v-if="canTrigger">
        <b-button
          class="vm-soh-run"
          type="is-primary"
          size="is-small"
          icon-left="play"
          :loading="pending"
          :aria-disabled="runReason ? 'true' : undefined"
          :aria-describedby="runReason ? reasonId : undefined"
          @click="runReason || run()">
          Run checks
        </b-button>
        <p v-if="runReason" :id="reasonId" class="vm-soh-reason">
          {{ runReason }}
        </p>
      </template>
      <router-link
        class="button is-light is-small vm-soh-graph"
        :to="{ name: 'soh', params: { id: experiment } }">
        <b-icon icon="heartbeat" size="is-small" />
        <span>Open State of Health graph</span>
      </router-link>
    </div>
  </div>
</template>

<script>
  import { useId } from 'vue';

  import SohVmSections from '@/components/soh/SohVmSections.vue';
  import { roleAllowed } from '@/utils/rbac.js';
  import { useSohVm } from '@/utils/soh/useSohVm.js';

  export default {
    name: 'VmSohSection',
    components: { SohVmSections },
    props: {
      experiment: { type: String, default: '' },
      vmName: { type: String, default: '' },
    },
    setup(props) {
      return {
        ...useSohVm(
          () => props.experiment,
          () => props.vmName,
        ),
        reasonId: useId(),
      };
    },
    computed: {
      canTrigger() {
        return roleAllowed('experiments/trigger', 'create', this.experiment);
      },
    },
  };
</script>

<style scoped>
  .vm-soh-title {
    margin: 0 0 0.5rem !important;
    font-size: 0.75rem;
    line-height: 1.5;
    font-weight: 700;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: #e6e6e6;
  }

  .vm-soh-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem 0.75rem;
  }

  .vm-soh-reason {
    margin: 0 !important;
    font-size: 0.875rem;
  }

  .vm-soh-graph {
    margin-left: auto;
  }

  .vm-soh-graph .icon {
    margin-right: 0.3rem;
  }

  /* a run that cannot start now: no fill and a dashed outline; the text
     beside it says why. :not() outranks the colored hover in _general.scss */
  .vm-soh-run[aria-disabled='true']:not(.is-inverted) {
    border: 1px dashed #9a9a9a;
    background-color: transparent;
    box-shadow: none;
    color: #e6e6e6;
    cursor: not-allowed;
  }
</style>
