import { startVmActionsJob } from '@/api/vms.js';
import { useErrorNotification } from '@/utils/errorNotif.js';
import { useJobStore } from '@/utils/jobs.js';
import { notifyOutcome, outcomeFromJob } from '@/utils/operations.js';

// what the outcome notice says was done, before the number of VMs
const DONE = {
  record: 'Started recording',
  pauseRecording: 'Paused the recordings of',
  resumeRecording: 'Resumed the recordings of',
  stopRecording: 'Stopped the recordings of',
  replay: 'Started the replay on',
};

/**
 * Takes a recording action or a replay on several VMs in one background job,
 * then shows how it went, with a retry of the VMs that can be tried again.
 *
 * @param {object} buefy
 * @param {object} options
 * @param {string} options.experiment
 * @param {'record'|'pauseRecording'|'resumeRecording'|'stopRecording'|'replay'}
 *   options.action
 * @param {string[]} options.vms the VM names
 * @param {{ types?: string[], path?: string }} [options.params] the types of
 *   recording for a recording action, or the path of the file for a replay
 * @param {(vms: string[]) => void} [options.onStart] called with the VM names
 *   before the job is asked for, and again with the names of each retry
 * @param {(vms: string[]) => void} [options.onDone] called with the VM names
 *   when the job ended or was refused, and again after each retry
 * @returns {Promise<boolean>} false when a request failed, which shows the
 *   error; true once the job ended, also when it failed for some VMs
 */
export async function runRecordingJob(buefy, options) {
  const { experiment, action, vms, params = {}, onStart, onDone } = options;
  onStart?.(vms);
  try {
    const job = await startVmActionsJob(experiment, action, vms, params);
    const done = await useJobStore().whenDone(job.id);
    notifyOutcome(buefy, {
      verbPast: DONE[action],
      noun: 'VM',
      items: outcomeFromJob(done),
      onRetry: (names) => runRecordingJob(buefy, { ...options, vms: names }),
    });
    return true;
  } catch (err) {
    useErrorNotification(err);
    return false;
  } finally {
    onDone?.(vms);
  }
}
