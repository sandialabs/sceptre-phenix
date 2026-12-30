// The VNC recordings of an experiment and its VMs, and the replays that type a
// recorded input into a VM. Each request encodes the names in its path.
import axiosInstance from '@/utils/axios.js';

const experimentURL = (exp) =>
  `experiments/${encodeURIComponent(exp)}/recordings`;
const vmURL = (exp, vm) =>
  `experiments/${encodeURIComponent(exp)}/vms/${encodeURIComponent(vm)}`;

// The query of a change to one type of recording. The server answers 400 for
// an empty type, so no type sends no parameter: the change is for each type.
const typeConfig = (type) => (type ? { params: { type } } : {});

// GET /experiments/{exp}/recordings
export function listExperimentRecordings(exp) {
  return axiosInstance.get(experimentURL(exp));
}

// GET /experiments/{exp}/vms/{name}/recordings: only what minimega lists
export function listVmRecordings(exp, vm) {
  return axiosInstance.get(`${vmURL(exp, vm)}/recordings`);
}

// POST /experiments/{exp}/vms/{name}/recordings, with the types to start
export function startVmRecording(exp, vm, types) {
  return axiosInstance.post(`${vmURL(exp, vm)}/recordings`, { types });
}

// PATCH /experiments/{exp}/vms/{name}/recordings?type=
export function setVmRecordingPaused(exp, vm, paused, type) {
  return axiosInstance.patch(
    `${vmURL(exp, vm)}/recordings`,
    { paused },
    typeConfig(type),
  );
}

// DELETE /experiments/{exp}/vms/{name}/recordings?type=
export function stopVmRecording(exp, vm, type) {
  return axiosInstance.delete(`${vmURL(exp, vm)}/recordings`, typeConfig(type));
}

// POST /experiments/{exp}/vms/{name}/playback, with the path of a keyboard
// recording relative to the experiment's files
export function startVmReplay(exp, vm, path) {
  return axiosInstance.post(`${vmURL(exp, vm)}/playback`, { path });
}

// PATCH /experiments/{exp}/vms/{name}/playback
export function setVmReplayPaused(exp, vm, paused) {
  return axiosInstance.patch(`${vmURL(exp, vm)}/playback`, { paused });
}

// DELETE /experiments/{exp}/vms/{name}/playback
export function stopVmReplay(exp, vm) {
  return axiosInstance.delete(`${vmURL(exp, vm)}/playback`);
}

// POST /experiments/{exp}/recordings: one file, which the server saves under
// `name`; onUploadProgress gets axios progress events
export function uploadRecording(
  exp,
  file,
  name,
  { onUploadProgress, signal } = {},
) {
  const form = new FormData();
  form.append('files', file, name);
  return axiosInstance.post(experimentURL(exp), form, {
    headers: { 'Content-Type': 'multipart/form-data' },
    onUploadProgress,
    signal,
  });
}
