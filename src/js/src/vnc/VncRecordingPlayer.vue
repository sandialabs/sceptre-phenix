<!-- The viewer of a framebuffer (screen) VNC recording, opened as a modal card
     from the Recordings panel of the console. It reads the stopped recording
     (GET vnc/recordings/{id}?inline=true) and plays it on a canvas at the
     speed it was recorded, decoding it as it plays: Play or Pause, Restart,
     and the time played. A recording that it cannot read further stops
     where it can, and says why. -->
<script setup>
  import { computed, markRaw, onBeforeUnmount, onMounted, ref } from 'vue';

  import { getVncRecording } from '@/api/vncRecordings.js';
  import { useErrorNotification } from '@/utils/errorNotif';
  import {
    RecordingError,
    canvasSize,
    openRecording,
    readUpdates,
  } from './fbRecording.js';

  const props = defineProps({
    experiment: { type: String, required: true },
    vm: { type: String, required: true },
    // the recording, as GET vnc/recordings lists it
    recording: { type: Object, required: true },
  });

  const emit = defineEmits(['close']);

  const canvas = ref(null);
  // loading, playing, paused, ended or failed
  const state = ref('loading');
  const message = ref('');
  // how far it has played, in ms of the recording
  const played = ref(0);
  const size = ref({ width: 0, height: 0 });

  let bytes = null;
  let session = null;
  let timer = null;
  let stopped = false;

  const label = computed(() => `Screen recording of ${props.vm}`);

  // m:ss of ms
  const clock = (ms) => {
    const seconds = Math.floor(ms / 1000);
    return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
  };

  function clearTimer() {
    clearTimeout(timer);
    timer = null;
  }

  // draws the rectangles of one update, growing the canvas first
  function draw(rects) {
    const el = canvas.value;
    if (!el) return;
    const next = canvasSize(size.value, rects);
    if (next.width !== el.width || next.height !== el.height) {
      // a new size clears the canvas, so keep what it shows
      const ctx = el.getContext('2d');
      const kept =
        ctx && el.width && el.height
          ? ctx.getImageData(0, 0, el.width, el.height)
          : null;
      el.width = next.width;
      el.height = next.height;
      if (kept) el.getContext('2d')?.putImageData(kept, 0, 0);
    }
    size.value = next;
    const ctx = el.getContext('2d');
    if (!ctx) return;
    for (const rect of rects) {
      if (!rect.pixels || !rect.width || !rect.height) continue;
      ctx.putImageData(
        new ImageData(rect.pixels, rect.width, rect.height),
        rect.x,
        rect.y,
      );
    }
  }

  // Starts the recording from its beginning. Each update shows when its
  // time comes, counted from the first update and from when Play was last
  // pressed.
  function start() {
    if (!bytes) return;
    session?.close();
    clearTimer();
    message.value = '';
    played.value = 0;
    size.value = { width: 0, height: 0 };
    if (canvas.value) {
      canvas.value.width = 0;
      canvas.value.height = 0;
    }
    const opened = openRecording(bytes);
    session = markRaw({
      ...opened,
      updates: readUpdates(opened.reader),
      first: null,
      origin: null,
      offset: 0,
      lastFrame: 0,
      reading: false,
      next: null,
    });
    state.value = 'playing';
    step(session);
  }

  async function step(mine) {
    if (
      stopped ||
      mine !== session ||
      state.value !== 'playing' ||
      mine.reading
    ) {
      return;
    }
    try {
      if (!mine.next) {
        mine.reading = true;
        try {
          mine.next = await mine.updates.next();
        } catch (err) {
          mine.next = { error: err };
        } finally {
          mine.reading = false;
        }
      }
      if (stopped || mine !== session || state.value !== 'playing') return;
      if (mine.next.error) throw mine.next.error;
      if (mine.next.done) {
        played.value = mine.lastFrame;
        state.value = 'ended';
        return;
      }
      const update = mine.next.value;
      if (mine.first === null) {
        mine.first = update.elapsed;
        mine.origin = performance.now();
      }
      const at = (update.elapsed - mine.first) / 1e6;
      const wait = at - (performance.now() - mine.origin);
      if (wait > 0) {
        timer = setTimeout(() => step(mine), Math.min(wait, 1000));
        return;
      }
      mine.next = null;
      played.value = at;
      mine.lastFrame = at;
      draw(update.rects);
      // let the page paint between updates without moving the clock origin
      timer = setTimeout(() => step(mine), 0);
    } catch (err) {
      if (stopped || mine !== session) return;
      state.value = 'failed';
      message.value =
        err instanceof RecordingError
          ? `The viewer stopped: ${err.message}.`
          : 'The viewer could not read the recording.';
      if (!(err instanceof RecordingError)) console.warn(err);
    }
  }

  function toggle() {
    if (state.value === 'playing') {
      clearTimer();
      session.offset =
        session.origin === null ? 0 : performance.now() - session.origin;
      played.value = session.offset;
      state.value = 'paused';
    } else if (state.value === 'paused') {
      if (session.origin !== null) {
        session.origin = performance.now() - session.offset;
      }
      state.value = 'playing';
      step(session);
    } else if (state.value === 'ended' || state.value === 'failed') {
      start();
    }
  }

  onMounted(async () => {
    try {
      const { data } = await getVncRecording(
        props.experiment,
        props.vm,
        props.recording.id,
        { inline: true },
      );
      if (stopped) return;
      bytes = data;
      start();
    } catch (err) {
      if (stopped) return;
      state.value = 'failed';
      message.value = 'The recording could not be read.';
      useErrorNotification(err);
    }
  });

  onBeforeUnmount(() => {
    stopped = true;
    clearTimer();
    session?.close();
  });
</script>

<template>
  <div class="modal-card vnc-recording-player">
    <header class="modal-card-head">
      <h2 class="modal-card-title">{{ label }}</h2>
    </header>
    <section class="modal-card-body">
      <p class="vnc-recording-player-meta">
        {{ recording.start }} · {{ recording.path }}
      </p>
      <div class="vnc-recording-player-screen">
        <canvas
          ref="canvas"
          role="img"
          :aria-label="`${label}, ${clock(played)} played`"></canvas>
        <p v-if="state === 'loading'" class="vnc-recording-player-note">
          Loading…
        </p>
      </div>
      <p v-if="message" class="vnc-recording-player-error" role="alert">
        {{ message }}
      </p>
    </section>
    <footer class="modal-card-foot">
      <b-button
        size="is-small"
        class="vnc-recording-player-toggle"
        :icon-left="state === 'playing' ? 'pause' : 'play'"
        :disabled="state === 'loading' || !bytes"
        @click="toggle">
        {{
          state === 'playing'
            ? 'Pause'
            : state === 'paused'
              ? 'Play'
              : 'Play again'
        }}
      </b-button>
      <b-button
        size="is-small"
        class="vnc-recording-player-restart"
        icon-left="history"
        :disabled="state === 'loading' || !bytes"
        @click="start">
        Restart
      </b-button>
      <span class="vnc-recording-player-clock" aria-live="off">
        {{ clock(played) }}{{ state === 'ended' ? ' (end)' : '' }}
      </span>
      <span class="vnc-recording-player-fill"></span>
      <b-button size="is-small" @click="emit('close')">Close</b-button>
    </footer>
  </div>
</template>

<style scoped lang="scss">
  .vnc-recording-player {
    width: min(90vw, 1100px);
  }

  .vnc-recording-player-meta {
    margin-bottom: 0.5rem;
    color: #363636;
    font-size: 0.85rem;
    word-break: break-all;
  }

  .vnc-recording-player-screen {
    position: relative;
    display: flex;
    justify-content: center;
    min-height: 12rem;
    background: #000;

    canvas {
      max-width: 100%;
      max-height: 70vh;
      object-fit: contain;
    }
  }

  .vnc-recording-player-note {
    position: absolute;
    top: 45%;
    color: #fff;
  }

  .vnc-recording-player-error {
    margin-top: 0.5rem;
    color: #8b0000;
  }

  .vnc-recording-player-clock {
    margin-left: 0.5rem;
    font-variant-numeric: tabular-nums;
  }

  .vnc-recording-player-fill {
    flex: 1 1 auto;
  }
</style>
