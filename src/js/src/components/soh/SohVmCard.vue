<!-- The State of Health window of one VM, opened from the overview and the
graph: a head marked by the VM's health, its notes and checks, and in the foot
"Run checks" for it alone, the page's own actions, VNC and Close. It loads the
VM's detail itself and follows its runs over the websocket. -->
<template>
  <div class="modal-card soh-vm-card">
    <header
      class="modal-card-head soh-vm-card-head"
      :class="`has-health-${health.key}`">
      <div class="soh-vm-card-heading">
        <div class="soh-vm-card-title-row">
          <h2
            ref="title"
            class="modal-card-title soh-vm-card-title"
            tabindex="-1">
            {{ vm }}
          </h2>
          <b-tag
            :type="state.type"
            rounded
            class="soh-vm-card-tag soh-vm-state-tag">
            <b-icon :icon="state.icon" size="is-small" />
            <span class="is-sr-only">State: </span>
            <span>{{ state.label }}</span>
          </b-tag>
          <b-tag
            v-if="kind"
            class="soh-vm-card-tag soh-vm-kind-tag"
            title="Kind or operating system">
            <b-icon :icon="kind.icon" size="is-small" />
            <span class="is-sr-only">Kind: </span>
            <span>{{ kind.label }}</span>
          </b-tag>
          <b-tag rounded class="soh-vm-card-tag soh-vm-health-tag">
            <b-icon :icon="health.icon" size="is-small" />
            <span class="is-sr-only">Health: </span>
            <span>{{ health.label }}</span>
          </b-tag>
        </div>
        <div class="soh-vm-card-meta">
          <span v-if="host" class="soh-vm-card-host" title="Host">
            <b-icon icon="server" size="is-small" />
            <span class="is-sr-only">Host: </span>
            <span>{{ host }}</span>
          </span>
          <span v-if="ips.length" class="soh-vm-card-ips" title="IP addresses">
            <b-icon icon="network-wired" size="is-small" />
            <span class="is-sr-only">IP addresses: </span>
            <span>{{ ips.join(', ') }}</span>
          </span>
          <span v-if="networks.length" class="soh-vm-card-vlans" title="VLANs">
            <b-icon icon="circle-nodes" size="is-small" />
            <span class="is-sr-only">VLANs: </span>
            <span>{{ networks.join(', ') }}</span>
          </span>
        </div>
      </div>
      <!-- tooltips on the page body, which the card would clip -->
      <div class="soh-vm-card-links">
        <b-tooltip
          v-if="canViewExperiment"
          label="go to experiment VM"
          type="is-dark"
          position="is-bottom"
          append-to-body>
          <router-link
            class="button is-light is-small soh-vm-card-experiment"
            :aria-label="`Go to VM ${vm} of experiment ${experiment}`"
            :to="{
              name: 'experiment',
              params: { id: experiment },
              query: { vm },
            }">
            <b-icon icon="flask" />
          </router-link>
        </b-tooltip>
        <b-tooltip
          label="State of Health documentation"
          type="is-dark"
          position="is-left"
          append-to-body>
          <a
            class="button is-light is-small soh-vm-card-docs"
            aria-label="State of Health documentation"
            :href="docsPage('state-of-health')"
            target="_blank"
            rel="noopener">
            <b-icon icon="book" />
          </a>
        </b-tooltip>
      </div>
    </header>

    <section class="modal-card-body soh-vm-card-body">
      <div v-if="notes.length" class="soh-vm-card-notes">
        <h3 class="soh-vm-card-section-title">Notes</h3>
        <ul>
          <li v-for="note in notes" :key="note.key" class="soh-vm-card-note">
            {{ note.text }}
          </li>
        </ul>
      </div>
      <SohVmSections
        :experiment="experiment"
        :detail="detail"
        :progress="progress"
        :failure="failure"
        :loading="loading"
        :error="error"
        :heading-level="3" />
    </section>

    <footer class="modal-card-foot soh-vm-card-foot">
      <div v-if="canTrigger" class="soh-vm-card-run">
        <b-button
          class="soh-vm-run"
          type="is-primary"
          icon-left="play"
          :loading="pending"
          :aria-disabled="runReason ? 'true' : undefined"
          :aria-describedby="runReason ? reasonId : undefined"
          @click="runReason || run()">
          Run checks
        </b-button>
        <p v-if="runReason" :id="reasonId" class="soh-vm-run-reason">
          {{ runReason }}
        </p>
      </div>
      <div class="buttons soh-vm-card-actions">
        <slot name="actions" />
        <a
          v-if="vmRunning"
          class="button is-success soh-vm-vnc"
          :href="consoleHref($router, [consoleKey])"
          :aria-label="`Open VNC console for VM ${vm} (opens in new tab)`"
          @click="(event) => handleConsoleLinkClick(event, [consoleKey])">
          <b-icon icon="tv" />
          <span>VNC</span>
        </a>
        <b-button v-else class="soh-vm-vnc-off" icon-left="tv" disabled>
          VNC is only available on a running VM
        </b-button>
        <b-button class="soh-vm-close" @click="$emit('close')">Close</b-button>
      </div>
    </footer>
  </div>
</template>

<script>
  import { useId } from 'vue';

  import { osTypeInfo } from '@/components/experiment/osType.js';
  import SohVmSections from '@/components/soh/SohVmSections.vue';
  import { docsPage } from '@/utils/docs.js';
  import { roleAllowed } from '@/utils/rbac.js';
  import { useSohVm } from '@/utils/soh/useSohVm.js';
  import { healthOf, vmStateInfo } from '@/utils/soh/vmHealth.js';
  import { consoleHref } from '@/vnc/consoleUrl.js';
  import { handleConsoleLinkClick } from '@/vnc/openConsole.js';

  // the kinds of node that are not shown by their operating system
  const KINDS = {
    router: { label: 'Router', icon: 'route' },
    firewall: { label: 'Firewall', icon: 'fire' },
  };

  const strings = (value) =>
    Array.isArray(value) ? value.filter((v) => typeof v === 'string' && v) : [];

  export default {
    name: 'SohVmCard',
    components: { SohVmSections },
    props: {
      experiment: { type: String, required: true },
      vm: { type: String, required: true },
      // the graph node of the VM, shown until the detail loads
      node: { type: Object, default: null },
    },
    emits: ['close'],
    expose: ['reload'],
    setup(props) {
      return {
        ...useSohVm(
          () => props.experiment,
          () => props.vm,
        ),
        reasonId: useId(),
        consoleHref,
        docsPage,
        handleConsoleLinkClick,
      };
    },
    computed: {
      state() {
        return vmStateInfo(this.detail?.state ?? this.node?.status);
      },
      vmRunning() {
        return (this.detail?.state ?? this.node?.status) === 'running';
      },
      health() {
        return healthOf(this.detail ?? this.node);
      },
      kind() {
        const kind = String(
          this.detail?.kind ?? this.node?.image ?? '',
        ).toLowerCase();
        if (Object.hasOwn(KINDS, kind)) return KINDS[kind];
        const os = osTypeInfo(this.detail ? this.detail.os_type : kind);
        return os && { label: os.label, icon: os.icon };
      },
      host() {
        return this.detail?.host ?? '';
      },
      ips() {
        return strings(this.detail?.ips ?? this.node?.ips);
      },
      networks() {
        return strings(this.detail?.networks);
      },
      notes() {
        const tags = this.detail?.tags ?? this.node?.tags ?? {};
        return Object.keys(tags)
          .filter((key) => key.startsWith('__notes_'))
          .map((key) => ({ key, text: String(tags[key] ?? '') }));
      },
      canViewExperiment() {
        return roleAllowed('experiments', 'get', this.experiment);
      },
      canTrigger() {
        return roleAllowed('experiments/trigger', 'create', this.experiment);
      },
      consoleKey() {
        return `${this.experiment}/${this.vm}`;
      },
    },
    mounted() {
      this.$nextTick(() => this.$refs.title?.focus());
    },
  };
</script>

<style scoped>
  .soh-vm-card {
    width: min(96rem, 95vw);
  }

  .soh-vm-card-head {
    align-items: flex-start;
    gap: 1rem;
    border-top: 6px solid #8a8a8a;
    background-color: #4f4f4f;
    /* room for the modal's close X on the head's corner */
    padding-right: 3.5rem;
  }

  .soh-vm-card-head.has-health-passing {
    border-top-color: hsl(141, 53%, 53%);
  }
  .soh-vm-card-head.has-health-failing {
    border-top-color: hsl(348, 86%, 61%);
  }
  .soh-vm-card-head.has-health-none {
    border-top-color: hsl(48, 100%, 67%);
  }

  .soh-vm-card-heading {
    flex: 1;
    min-width: 0;
  }

  .soh-vm-card-title-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
  }

  /* !important: the heading reset in _general.scss sets weight 400 */
  .soh-vm-card-title {
    margin: 0 !important;
    flex: 0 1 auto;
    font-weight: 600 !important;
    overflow-wrap: anywhere;
  }

  .soh-vm-card-tag {
    font-weight: 600;
  }

  /* the icon and text centered in a tag */
  :deep(.soh-vm-card-tag > span) {
    display: inline-flex;
    align-items: center;
    gap: 0.35em;
    line-height: 1;
  }

  .soh-vm-card-tag .icon {
    margin: 0 !important;
    width: 1em;
    height: 1em;
  }

  /* 7.1:1 */
  .soh-vm-kind-tag {
    border-radius: 4px;
    background-color: #2f5d7c;
    color: #ffffff;
  }

  .soh-vm-card-links {
    display: flex;
    flex: none;
    gap: 0.4rem;
  }

  .soh-vm-card-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem 1.25rem;
    margin-top: 0.5rem;
    /* 7.2:1 on the head */
    color: #f0f0f0;
    font-size: 0.9rem;
  }

  .soh-vm-card-meta > span {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .soh-vm-card-body {
    padding-top: 1rem;
  }

  .soh-vm-card-notes {
    margin-bottom: 1rem;
  }

  .soh-vm-card-section-title {
    margin: 0 0 0.4rem !important;
    font-size: 0.75rem;
    font-weight: 700;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: #e6e6e6;
  }

  .soh-vm-card-notes ul {
    list-style: none;
    margin: 0 !important;
  }

  .soh-vm-card-note {
    white-space: pre-line;
    overflow-wrap: anywhere;
  }

  .soh-vm-card-foot {
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 0.5rem 1rem;
  }

  .soh-vm-card-run {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem 0.75rem;
  }

  /* a run that cannot start now: no fill and a dashed outline; the text
     beside it says why. :not() outranks the colored hover in _general.scss */
  .soh-vm-run[aria-disabled='true']:not(.is-inverted) {
    border: 1px dashed #9a9a9a;
    background-color: transparent;
    box-shadow: none;
    color: #e6e6e6;
    cursor: not-allowed;
  }

  .soh-vm-run-reason {
    margin: 0;
    font-size: 0.875rem;
  }

  .soh-vm-card-actions {
    margin: 0 0 0 auto;
  }

  .soh-vm-card-actions :deep(.button) {
    margin-bottom: 0;
  }
</style>
