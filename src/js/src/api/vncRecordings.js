// The VNC recordings of a VM and the keyboard playback to it. Each request
// encodes the experiment and VM names.
import axiosInstance from '@/utils/axios.js';

const vmURL = (exp, vm) =>
  `experiments/${encodeURIComponent(exp)}/vms/${encodeURIComponent(vm)}/vnc`;

/**
 * GET /experiments/{exp}/vms/{vm}/vnc/recordings: `recordings` (those that
 * minimega writes first, then newest first; each with `id`, `type` kb or fb,
 * `state` recording or stopped, `start`, `path`, `size`, `host` and
 * `elapsed`), `playback` (`state`, `remaining`, `path`, or null) and
 * `running`.
 */
export function listVncRecordings(exp, vm) {
  return axiosInstance.get(`${vmURL(exp, vm)}/recordings`);
}

/** POST /experiments/{exp}/vms/{vm}/vnc/recordings: 201 with the recording. */
export function startVncRecording(exp, vm, type) {
  return axiosInstance.post(`${vmURL(exp, vm)}/recordings`, { type });
}

/**
 * DELETE /experiments/{exp}/vms/{vm}/vnc/recordings?type=: stops the
 * recording of the type, or each one without a type; answers `stopped`.
 */
export function stopVncRecordings(exp, vm, type) {
  return axiosInstance.delete(
    `${vmURL(exp, vm)}/recordings`,
    type ? { params: { type } } : {},
  );
}

/**
 * GET /experiments/{exp}/vms/{vm}/vnc/recordings/{id}: the stopped
 * recording's bytes, as a Blob to save or, with `inline`, as an ArrayBuffer
 * for the framebuffer viewer.
 */
export function getVncRecording(exp, vm, id, { inline = false } = {}) {
  return axiosInstance.get(
    `${vmURL(exp, vm)}/recordings/${encodeURIComponent(id)}`,
    inline
      ? { params: { inline: true }, responseType: 'arraybuffer' }
      : { responseType: 'blob' },
  );
}

/**
 * DELETE /experiments/{exp}/vms/{vm}/vnc/recordings/{id}: deletes the
 * stopped recording from every node; 204.
 */
export function deleteVncRecording(exp, vm, id) {
  return axiosInstance.delete(
    `${vmURL(exp, vm)}/recordings/${encodeURIComponent(id)}`,
  );
}

/**
 * Where the stopped recording downloads from, for the browser's own download
 * of a large file, the token, when there is one, in the query.
 */
export function vncRecordingURL(exp, vm, id, token) {
  const query = token ? `?${new URLSearchParams({ token })}` : '';
  return `${import.meta.env.BASE_URL}api/v1/${vmURL(exp, vm)}/recordings/${encodeURIComponent(id)}${query}`;
}

/**
 * POST /experiments/{exp}/vms/{vm}/vnc/playback: plays the keyboard
 * recording `recording` of the VM `source` (the VM itself by default) to it.
 */
export function playVncRecording(exp, vm, recording, source = vm) {
  return axiosInstance.post(`${vmURL(exp, vm)}/playback`, {
    recording,
    vm: source,
  });
}

/** DELETE /experiments/{exp}/vms/{vm}/vnc/playback */
export function stopVncPlayback(exp, vm) {
  return axiosInstance.delete(`${vmURL(exp, vm)}/playback`);
}
