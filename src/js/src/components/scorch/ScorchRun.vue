<template>
  <div class="content scorch-run">
    <div class="run-header">
      <div class="run-loop">
        <b-tooltip
          v-if="loop > 0"
          label="return to previous loop"
          type="is-light"
          position="is-right"
          :delay="1000">
          <button
            type="button"
            class="button is-dark"
            aria-label="Return to the previous loop"
            @click="rewinder(exp, run)">
            <b-icon icon="history" />
          </button>
        </b-tooltip>
      </div>
      <h2 class="run-title">{{ title }}</h2>
      <div class="run-status">
        <span class="tag is-medium" :class="statusDecorator">
          {{ status }}
        </span>
        <b-tooltip
          v-if="clearable"
          :label="
            canClear
              ? 'clear this run\'s status'
              : 'Cannot clear: the run is running or has no status'
          "
          type="is-light"
          position="is-left">
          <button
            class="button is-dark"
            :disabled="!canClear"
            @click="clearer(exp, run)">
            <b-icon icon="eraser" />
            <span>Clear</span>
          </button>
        </b-tooltip>
        <b-tooltip
          v-if="hasCleanup"
          :label="
            canCleanUp
              ? 'run only this run\'s cleanup stage'
              : 'Cannot clean up: a run is running or starting'
          "
          type="is-light"
          position="is-left">
          <button
            class="button is-dark"
            :disabled="!canCleanUp"
            @click="cleaner(exp, run)">
            <b-icon icon="broom" />
            <span>Cleanup</span>
          </button>
        </b-tooltip>
        <slot name="actions" />
        <b-tooltip :label="statusLabel" type="is-light" position="is-left">
          <button
            class="button is-dark"
            :class="{ 'is-loading': pending }"
            :disabled="pending"
            :aria-label="statusLabel"
            @click="controller(exp, run)">
            <b-icon :icon="running ? 'stop' : 'play'" />
          </button>
        </b-tooltip>
      </div>
    </div>
    <p v-if="description" class="run-description">{{ description }}</p>
    <!-- focusable, so the keyboard can scroll a wide pipeline -->
    <div
      class="run-pipeline"
      role="region"
      tabindex="0"
      :aria-label="`${title} pipeline`">
      <vue-pipeline :pipeline="nodes" @select="viewer" />
    </div>
  </div>
</template>

<script>
  import VuePipeline from '@/components/pipeline/Pipeline.vue';

  export default {
    components: {
      'vue-pipeline': VuePipeline,
    },

    props: {
      exp: {
        type: String,
      },
      run: {
        type: Number,
        default: 0,
      },
      name: {
        type: String,
      },
      // plain text from the run's metadata
      description: {
        type: String,
        default: '',
      },
      loop: {
        type: Number,
        default: 0,
      },
      running: {
        type: Boolean,
        default: false,
      },
      // a start or stop request is waiting on the server
      pending: {
        type: Boolean,
        default: false,
      },
      // whether the run defines cleanup components
      hasCleanup: {
        type: Boolean,
        default: false,
      },
      // false while any run of the experiment is busy
      canCleanUp: {
        type: Boolean,
        default: true,
      },
      // whether to offer clearing the run's status, and whether it can be
      // cleared now
      clearable: {
        type: Boolean,
        default: false,
      },
      canClear: {
        type: Boolean,
        default: false,
      },
      nodes: {
        type: Array,
        default: () => [],
      },
      viewer: {
        type: Function,
      },
      controller: {
        type: Function,
      },
      cleaner: {
        type: Function,
      },
      clearer: {
        type: Function,
      },
      rewinder: {
        type: Function,
      },
    },

    computed: {
      title() {
        const title = `Run: ${this.name || this.run}`;
        return this.loop == 0 ? title : `${title} (loop ${this.loop})`;
      },

      status() {
        return this.running ? 'running' : 'stopped';
      },

      statusLabel() {
        return this.running ? 'stop this run' : 'start this run';
      },

      statusDecorator() {
        return this.running ? 'is-success' : 'is-danger';
      },
    },
  };
</script>

<style scoped>
  /* a pipeline wider than the page scrolls inside its own box */
  .run-pipeline {
    margin-top: 10px;
    overflow-x: auto;
    border: 2px solid whitesmoke;
    background: #333;
  }

  .scorch-run {
    container-type: inline-size;
  }

  /* loop button left, run name centered, status and actions right */
  .run-header {
    display: grid;
    grid-template-columns: 1fr auto 1fr;
    grid-template-areas: 'loop title status';
    align-items: center;
    gap: 1rem;
  }

  .run-loop {
    grid-area: loop;
  }

  .run-title {
    grid-area: title;
    font-weight: bold;
    font-size: x-large;
  }

  /* the name is a heading, but keeps this look inside `.content` */
  .content .run-title {
    margin: 0;
    color: inherit;
    font-weight: bold;
    font-size: x-large;
    line-height: inherit;
  }

  /* too narrow for the controls beside a centered name: the name gets a row */
  @container (max-width: 80rem) {
    .run-header {
      grid-template-columns: auto 1fr;
      grid-template-areas: 'title title' 'loop status';
      row-gap: 0.5rem;
    }

    .run-title {
      justify-self: center;
      text-align: center;
    }
  }

  /* under the centered name; keeps the line breaks of the metadata */
  .content .run-description {
    margin: 0.5rem 0 0;
    text-align: center;
    white-space: pre-line;
    overflow-wrap: anywhere;
  }

  /* wraps instead of widening its track, which pushes the name off center */
  .run-status {
    grid-area: status;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: 0.5rem;
  }
</style>
