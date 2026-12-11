// The VNC recordings of a console pane's VM: listed when the pane opens, on a
// recording event or a change of the VM, after a reconnect, and again while
// minimega records or plays; nothing for a role that may not list them.
import { flushPromises } from '@vue/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { effectScope } from 'vue';

const { axios, modules, rbac, resetMocks, ws } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/websocket', modules.websocket);

import { getVncRecording, vncRecordingURL } from '@/api/vncRecordings.js';
import { RESOURCES } from '@/utils/freshness.js';
import {
  VNC_RECORDING_EVENT,
  useVncRecordings,
} from '@/vnc/useVncRecordings.js';
import { denyOnly } from './helpers/permissions.js';

const URL = 'experiments/demo/vms/web/vnc/recordings';

const listing = (recordings, playback = null) => ({
  experiment: 'demo',
  vm: 'web',
  recordings,
  playback,
  running: true,
});
const recording = (type, state) => ({ id: `x.${type}`, type, state });

let scope;

function use() {
  scope = effectScope();
  return scope.run(() => useVncRecordings('demo', 'web'));
}

const send = (type, name = 'demo/web', action = 'start') =>
  ws.handlers.forEach((h) => h({ resource: { type, name, action } }));

beforeEach(() => {
  resetMocks();
  vi.useFakeTimers();
  axios.get.mockResolvedValue({ data: listing([]) });
});

afterEach(() => {
  scope?.stop();
  vi.useRealTimers();
});

describe('useVncRecordings', () => {
  it('lists the recordings when it starts, and names the types that record', async () => {
    axios.get.mockResolvedValue({
      data: listing([
        recording('fb', 'recording'),
        recording('kb', 'recording'),
        recording('kb', 'stopped'),
      ]),
    });
    const { listing: got, recording: types } = use();
    await flushPromises();
    expect(axios.get).toHaveBeenCalledWith(URL);
    expect(got.value.recordings).toHaveLength(3);
    expect(types.value).toEqual(['kb', 'fb']);
  });

  it('lists them again on a recording event or a change of its VM, and after a reconnect', async () => {
    use();
    await flushPromises();
    send(VNC_RECORDING_EVENT);
    send('experiment/vm', 'demo/web', 'update');
    send(VNC_RECORDING_EVENT, 'demo/db');
    send('experiment/vm/screenshot');
    ws.reconnect.forEach((f) => f());
    await flushPromises();
    expect(axios.get).toHaveBeenCalledTimes(4);
  });

  it('lists them again while minimega records or plays, and stops when it does not', async () => {
    axios.get.mockResolvedValueOnce({
      data: listing([], { state: 'playing', remaining: '1s remaining' }),
    });
    use();
    await flushPromises();
    await vi.advanceTimersByTimeAsync(RESOURCES.vncRecordings.pollMs);
    expect(axios.get).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(3 * RESOURCES.vncRecordings.pollMs);
    expect(axios.get).toHaveBeenCalledTimes(2);
  });

  it('sends nothing for a role that may not list the recordings', async () => {
    rbac.allowed = denyOnly(['vms/vnc-recordings', 'list']);
    const { listing: got } = use();
    send(VNC_RECORDING_EVENT);
    await flushPromises();
    expect(axios.get).not.toHaveBeenCalled();
    expect(got.value).toBeNull();
  });

  it('keeps nothing after a 404, and stops listening when disposed', async () => {
    axios.get.mockRejectedValue({ response: { status: 404 } });
    const { listing: got, failed, dispose } = use();
    await flushPromises();
    expect(got.value).toBeNull();
    expect(failed.value).toBe(true);
    dispose();
    expect(ws.handlers).toHaveLength(0);
    expect(ws.reconnect).toHaveLength(0);
  });
});

describe('the recording routes', () => {
  it('reads a recording inline for the viewer, and links to one with the token', () => {
    axios.get.mockResolvedValue({ data: new ArrayBuffer(0) });
    getVncRecording('my exp', 'web/1', 'a.fb', { inline: true });
    expect(axios.get).toHaveBeenCalledWith(
      'experiments/my%20exp/vms/web%2F1/vnc/recordings/a.fb',
      { params: { inline: true }, responseType: 'arraybuffer' },
    );
    expect(vncRecordingURL('demo', 'web', 'a.kb', 't k')).toBe(
      `${import.meta.env.BASE_URL}api/v1/experiments/demo/vms/web/vnc/recordings/a.kb?token=t+k`,
    );
  });
});
