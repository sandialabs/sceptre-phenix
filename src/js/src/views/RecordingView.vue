<!-- The player of a screen recording, /recording?exp=<exp>&path=<path>, in its
     own window. A worker reads and decodes the file; this page draws the
     frames and sends the controls. -->
<script setup>
  import {
    computed,
    onBeforeUnmount,
    onMounted,
    ref,
    shallowRef,
    watch,
  } from 'vue';
  import { useRoute } from 'vue-router';

  import PlayerWorker from '@/recordings/playerWorker.js?worker';
  import RecordingKeys from '@/recordings/RecordingKeys.vue';
  import { parseRecordingQuery } from '@/recordings/recordingUrl.js';
  import { clockText } from '@/recordings/recordings.js';
  import { usePhenixStore } from '@/store.js';
  import { experimentFileURL, saveURL } from '@/utils/experimentFiles.js';
  import { pageTitle } from '@/utils/pageTitle.js';
  import { roleAllowed } from '@/utils/rbac.js';
  import { keepNoticesInFullscreen } from '@/vnc/fullscreen.js';
  import { detachOpener } from '@/vnc/openConsole.js';

  const SPEEDS = [0.5, 1, 2, 4, 8];

  // Milliseconds of recording time that Left and Right move the playhead.
  const STEP_MS = 5000;

  // Steps of the seek bar from the start to the end of the file.
  const SEEK_STEPS = 1000;

  // What the page shows until the worker posts its first status.
  const FIRST_STATUS = {
    state: 'loading',
    playing: true,
    time: 0,
    position: 0,
    progress: 0,
    cut: false,
    error: null,
  };

  const route = useRoute();
  const supported =
    typeof DecompressionStream === 'function' && typeof Worker === 'function';

  const recording = computed(() => parseRecordingQuery(route.query));
  const subject = computed(() => recording.value.vm || recording.value.name);
  const experimentLink = computed(() =>
    recording.value &&
    roleAllowed('experiments', 'get', recording.value.experiment)
      ? { name: 'experiment', params: { id: recording.value.experiment } }
      : null,
  );

  const page = ref(null);
  const canvas = ref(null);
  const drawn = ref(false);
  const status = shallowRef(FIRST_STATUS);
  const speed = ref(1);
  const skipIdle = ref(true);
  // the place of the thumb that the user drags, until a status replaces it
  const dragged = ref(null);
  const fullscreen = ref(false);
  const showKeys = ref(false);
  const keyLines = shallowRef(null);
  const keysError = ref('');

  let worker = null;
  let keysAsked = false;
  let dragging = false;
  let stopNotices = () => {};

  // without a worker, which an error ended, Play and Restart start a new one
  const send = (type, fields = {}) => {
    if (worker) worker.postMessage({ type, ...fields });
    else if (type === 'play' || type === 'restart') open();
  };

  const clock = computed(() => clockText(Math.floor(status.value.time / 1000)));
  const position = computed(
    () => dragged.value ?? Math.round(status.value.position * SEEK_STEPS),
  );
  const positionText = computed(
    () => `${clock.value}, ${Math.round(position.value / 10)}% of the file`,
  );
  const playing = computed(
    () =>
      status.value.playing && !['ended', 'error'].includes(status.value.state),
  );
  const percent = computed(() => `${Math.round(status.value.progress * 100)}%`);
  const note = computed(() => {
    switch (status.value.state) {
      case 'loading':
        return 'Loading…';
      case 'seeking':
        return 'Seeking…';
      case 'ended':
        return status.value.cut
          ? `The recording ends early at ${clock.value}`
          : `The recording ends at ${clock.value}`;
      default:
        return '';
    }
  });
  const problem = computed(() => {
    const { error } = status.value;
    if (!error) return '';
    if (error.kind === 'format') return 'This file is not a screen recording.';
    if (error.kind === 'damaged')
      return `The recording is damaged at ${clock.value}: ${error.reason}.`;
    return `Could not load the recording: ${error.reason}`;
  });

  function draw({ width, height, x, y, w, h, pixels }) {
    const el = canvas.value;
    if (el.width !== width || el.height !== height) {
      el.width = width;
      el.height = height;
    }
    el.getContext('2d').putImageData(
      new ImageData(new Uint8ClampedArray(pixels), w, h),
      x,
      y,
    );
    drawn.value = true;
    send('drawn');
  }

  function onMessage({ data }) {
    if (data.type === 'frame') {
      draw(data);
    } else if (data.type === 'status') {
      status.value = data;
      if (!dragging) dragged.value = null;
    } else if (data.type === 'keys') {
      keyLines.value = data.lines;
    } else {
      keysAsked = false;
      keysError.value =
        data.status === 404
          ? 'This recording has no keyboard recording.'
          : `Could not load the keys: ${data.message}`;
    }
  }

  const source = (name, path) => ({
    url: experimentFileURL(recording.value.experiment, { name, path }),
    token: usePhenixStore().token,
  });

  // one time for each file, and again after an error
  function askKeys() {
    if (keysAsked) return;
    keysAsked = true;
    keysError.value = '';
    const { name, keysPath } = recording.value;
    send('keys', source(name.replace(/\.fb$/, '.kb'), keysPath));
  }

  function close() {
    worker?.terminate();
    worker = null;
  }

  function open() {
    close();
    status.value = FIRST_STATUS;
    drawn.value = false;
    dragged.value = null;
    dragging = false;
    keyLines.value = null;
    keysError.value = '';
    keysAsked = false;
    if (!recording.value || !supported) return;
    const { name, path } = recording.value;
    worker = new PlayerWorker();
    worker.addEventListener('message', onMessage);
    worker.addEventListener('error', ({ target }) => {
      // of a file that the page closed
      if (target !== worker) return;
      status.value = {
        ...status.value,
        state: 'error',
        error: { kind: 'load', reason: 'the player did not start' },
      };
      close();
      if (!keyLines.value) {
        keysAsked = true;
        keysError.value = 'Could not load the keys: the player did not start';
      }
    });
    send('speed', { speed: speed.value });
    send('skipIdle', { on: skipIdle.value });
    send('open', source(name, path));
    if (showKeys.value) askKeys();
  }

  function toggleKeys() {
    showKeys.value = !showKeys.value;
    if (showKeys.value) askKeys();
  }

  const togglePlay = () => send(playing.value ? 'pause' : 'play');

  // from here to release, a status must not move the thumb
  function drag(event) {
    dragging = true;
    dragged.value = Number(event.target.value);
  }

  // pointerup too: a thumb that comes back to its start sends no change
  function release() {
    dragging = false;
  }

  function seekTo(event) {
    release();
    send('seek', { fraction: Number(event.target.value) / SEEK_STEPS });
  }

  function toggleFullscreen() {
    const change = document.fullscreenElement
      ? document.exitFullscreen()
      : page.value.requestFullscreen();
    // the browser refused: the page stays as it is
    change.catch(() => {});
  }

  function download() {
    const { experiment, name, path } = recording.value;
    saveURL(
      experimentFileURL(experiment, { name, path }, usePhenixStore().token),
      name,
    );
  }

  const KEYS = {
    ' ': (event) => event.repeat || togglePlay(),
    ArrowLeft: () => send('step', { ms: -STEP_MS }),
    ArrowRight: () => send('step', { ms: STEP_MS }),
    Home: () => send('restart'),
    f: (event) => event.repeat || toggleFullscreen(),
  };

  function onKeydown(event) {
    if (!recording.value || !supported) return;
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    if (event.target.closest('select')) return;
    const key = event.key.length === 1 ? event.key.toLowerCase() : event.key;
    if (key === ' ' && event.target.closest('button, a, [type="checkbox"]'))
      return;
    if (!Object.hasOwn(KEYS, key)) return;
    event.preventDefault();
    KEYS[key](event);
  }

  const followFullscreen = () => {
    fullscreen.value = Boolean(document.fullscreenElement);
  };

  // after each navigation: router.afterEach sets the title of the route first
  watch(
    () => route.fullPath,
    () => {
      if (!recording.value) return;
      const file = `${recording.value.experiment}/${subject.value}`;
      document.title = pageTitle(file, 'Recording');
    },
    { immediate: true, flush: 'post' },
  );
  // not on fullPath: the skip link adds #main to it
  watch([() => recording.value?.experiment, () => recording.value?.path], open);
  watch(speed, (value) => send('speed', { speed: value }));
  watch(skipIdle, (on) => send('skipIdle', { on }));

  onMounted(() => {
    detachOpener();
    stopNotices = keepNoticesInFullscreen();
    document.addEventListener('fullscreenchange', followFullscreen);
    page.value.focus({ preventScroll: true });
    open();
  });

  onBeforeUnmount(() => {
    stopNotices();
    document.removeEventListener('fullscreenchange', followFullscreen);
    close();
  });
</script>

<template>
  <div ref="page" class="recording-page" tabindex="-1" @keydown="onKeydown">
    <section v-if="!recording" class="recording-message">
      <h1 class="title">No recording to play</h1>
      <p>Open one from the Recordings tab of an experiment.</p>
    </section>
    <template v-else>
      <header class="recording-bar">
        <span class="recording-brand">phēnix</span>
        <!-- `opener` copies the session token to the new tab -->
        <b-tooltip
          v-if="experimentLink"
          :label="`Open the page of experiment ${recording.experiment} in a new tab`"
          type="is-dark"
          position="is-bottom">
          <b-button
            tag="router-link"
            :to="experimentLink"
            target="_blank"
            rel="opener"
            size="is-small"
            icon-left="flask"
            :aria-label="`Experiment ${recording.experiment}`" />
        </b-tooltip>
        <h1 class="recording-title">
          <strong>{{ recording.experiment }} / {{ subject }}</strong>
          {{ ' ' }}
          <span v-if="recording.started"
            >Screen recording · {{ recording.started }}</span
          >
        </h1>
        <b-button
          v-if="supported"
          size="is-small"
          icon-left="keyboard"
          :type="showKeys ? 'is-info' : undefined"
          :aria-expanded="String(showKeys)"
          :aria-controls="showKeys ? 'recording-keys' : undefined"
          @click="toggleKeys"
          >Keys</b-button
        >
        <b-button size="is-small" icon-left="file-download" @click="download"
          >Download</b-button
        >
      </header>
      <p v-if="!supported" class="recording-message">
        This browser cannot play recordings. Use Firefox 113, Safari 16.4, or a
        current version of Chrome or Edge, or download the file.
      </p>
      <template v-else>
        <div class="recording-body">
          <div class="recording-stage">
            <canvas
              v-show="drawn"
              ref="canvas"
              role="img"
              :aria-label="
                recording.vm
                  ? `The recorded screen of VM ${recording.vm}`
                  : 'The recorded screen'
              " />
            <p :class="['recording-note', { 'is-shown': note }]" role="status">
              {{ note
              }}<span v-if="status.state === 'seeking'" aria-hidden="true">
                {{ ` ${percent}` }}</span
              >
            </p>
            <p v-if="problem" class="recording-note is-shown" role="alert">
              {{ problem }}
            </p>
          </div>
          <RecordingKeys
            v-if="showKeys"
            id="recording-keys"
            :lines="keyLines"
            :error="keysError"
            :time="status.time"
            @seek="send('seek', { time: $event })" />
        </div>
        <div
          class="recording-bar recording-controls"
          role="group"
          aria-label="Playback">
          <b-tooltip
            :label="playing ? 'Pause (Space)' : 'Play (Space)'"
            type="is-dark"
            position="is-right">
            <b-button
              :icon-left="playing ? 'pause' : 'play'"
              :aria-label="playing ? 'Pause' : 'Play'"
              @click="togglePlay" />
          </b-tooltip>
          <b-tooltip label="Restart (Home)" type="is-dark" position="is-top">
            <b-button
              icon-left="backward-step"
              aria-label="Restart"
              @click="send('restart')" />
          </b-tooltip>
          <span class="recording-clock">{{ clock }}</span>
          <input
            type="range"
            class="recording-seek"
            min="0"
            :max="SEEK_STEPS"
            :value="position"
            aria-label="Position in the recording"
            :aria-valuetext="positionText"
            @input="drag"
            @change="seekTo"
            @pointerup="release"
            @pointercancel="release" />
          <label class="recording-speed">
            <span>Speed</span>
            <b-select v-model="speed" size="is-small">
              <option v-for="n in SPEEDS" :key="n" :value="n">{{ n }}×</option>
            </b-select>
          </label>
          <b-checkbox v-model="skipIdle">Skip idle</b-checkbox>
          <b-tooltip
            :label="`${fullscreen ? 'Exit full screen' : 'Full screen'} (F)`"
            type="is-dark"
            position="is-left">
            <b-button
              :icon-left="fullscreen ? 'compress' : 'expand'"
              :aria-label="fullscreen ? 'Exit full screen' : 'Full screen'"
              @click="toggleFullscreen" />
          </b-tooltip>
        </div>
      </template>
    </template>
  </div>
</template>

<style lang="scss">
  // Not scoped: the keys panel uses these rules too. Text is 7:1 or more on
  // each surface.
  $ground: #1a1d22;
  $bar: #20252b;
  $panel: #2b3038;
  $line: #6b7280;
  $ring: #62c0d7;

  .recording-page {
    display: flex;
    flex: 1 1 auto;
    flex-direction: column;
    min-width: 0;
    color: #fff;
    background: $ground;

    // it has focus for the keys only
    &[tabindex]:focus-visible {
      outline: none;
      box-shadow: none;
    }

    .recording-bar {
      display: flex;
      flex: none;
      flex-wrap: wrap;
      gap: 0.5rem 0.75rem;
      align-items: center;
      padding: 0.4rem 0.75rem;
      background: $bar;
    }

    .recording-controls {
      font-size: 0.875rem;
    }

    .recording-brand {
      font-weight: 700;
    }

    .recording-title {
      display: flex;
      flex: 1 1 auto;
      flex-wrap: wrap;
      gap: 0 0.75rem;
      min-width: 0;
      overflow-wrap: anywhere;

      strong {
        color: #fff;
      }
    }

    .recording-body {
      display: flex;
      flex: 1 1 auto;
      min-height: 0;
      border: solid $line;
      border-width: 1px 0;
    }

    .recording-stage {
      position: relative;
      flex: 1 1 auto;
      min-width: 0;
      min-height: 0;
      background: #000;

      canvas {
        position: absolute;
        width: 100%;
        height: 100%;
        object-fit: contain;
      }
    }

    .recording-note.is-shown {
      position: absolute;
      top: 1rem;
      left: 50%;
      max-width: calc(100% - 2rem);
      padding: 0.4rem 0.8rem;
      background: $panel;
      border: 1px solid $line;
      border-radius: 4px;
      transform: translateX(-50%);
    }

    .recording-message {
      margin: auto;
      padding: 2rem;
      text-align: center;
    }

    .recording-clock,
    .recording-key {
      font-family: monospace;
    }

    .recording-seek {
      flex: 1 1 8rem;
      min-width: 6rem;
      accent-color: $ring;
    }

    .recording-speed {
      display: inline-flex;
      gap: 0.4rem;
      align-items: center;
    }

    .recording-keys {
      display: flex;
      flex: 0 1 300px;
      flex-direction: column;
      min-width: 10rem;
      background: $panel;
      border-left: 1px solid $line;
    }

    .recording-keys-title {
      padding: 0.6rem 0.75rem 0.4rem;
      font-size: 0.75rem;
      font-weight: 700;
      text-transform: uppercase;
    }

    .recording-keys-note {
      padding: 0 0.75rem;
    }

    .recording-keys-list {
      flex: 1 1 auto;
      min-height: 0;
      overflow-y: auto;
      list-style: none;
    }

    .recording-key {
      display: flex;
      gap: 0.6rem;
      width: 100%;
      min-height: 1.5rem;
      padding: 0.3rem 0.6rem;
      color: #fff;
      text-align: left;
      cursor: pointer;
      background: transparent;
      border: 0;
      border-left: 3px solid transparent;

      &:hover,
      &[aria-current] {
        background: #3b414b;
      }

      &[aria-current] {
        border-left-color: $ring;
      }

      &:focus-visible {
        outline-offset: -3px;
      }
    }

    .recording-key-text {
      overflow-wrap: anywhere;
      white-space: pre-wrap;
    }
  }
</style>
