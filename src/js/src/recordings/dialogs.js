// The upload dialog and the replay dialog. The code of each one loads when the
// user first opens it, so the pages, which every visit prefetches, do not
// carry it.
// Loads with the page: a retry cannot fetch again a file that a dialog shares.
import '@/recordings/recordingJobs.js';
import { loadInPage } from '@/utils/staleChunk.js';

// Chromium answers another import() of a file that did not load with the same
// error and no request, so this asks for the file under a new URL.
function importAgain(err) {
  const [file] = /https?:\S+\.js$/.exec(err.message) ?? [];
  if (!file) throw err;
  return import(/* @vite-ignore */ `${file}?again=${Date.now()}`);
}

// Returns a function that resolves to the component of a dialog and loads it
// one time. A load that fails rejects with an error for the user, and the next
// call loads the code again.
function onDemand(load) {
  let loading = null;
  return () => {
    loading ??= loadInPage(() => load().catch(importAgain)).then(
      (module) => module.default,
      (cause) => {
        loading = null;
        throw new Error(
          'Could not load the dialog. Try again, or reload the page if phēnix was updated on the server.',
          { cause },
        );
      },
    );
    return loading;
  };
}

export const loadReplayModal = onDemand(() => import('./ReplayModal.vue'));
export const loadUploadModal = onDemand(() => import('./UploadModal.vue'));
