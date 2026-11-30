// The viewer of a screen recording: it reads the recording inline, plays it
// to its end, pauses and plays again, and says why when it cannot read it.
import { flushPromises } from '@vue/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { axios, modules, notify, resetMocks } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/errorNotif', modules.errorNotif);

vi.mock('@/vnc/fbRecording.js', async (importOriginal) => {
  const actual = await importOriginal();
  return { ...actual, readUpdates: vi.fn(actual.readUpdates) };
});

import { RAW_ENCODING, readUpdates } from '@/vnc/fbRecording.js';
import VncRecordingPlayer from '@/vnc/VncRecordingPlayer.vue';
import { encodeRecording, gzipped } from './helpers/fbRecording.js';
import { mountComponent, textOf } from './helpers/mount.js';

const recording = {
  id: '20261128T080000.000Z.fb',
  type: 'fb',
  state: 'stopped',
  start: '2026-11-28T08:00:00Z',
  path: 'vnc/web/20261128T080000.000Z.fb',
  size: 100,
};

const rect = (x) => ({
  x,
  y: 0,
  width: 1,
  height: 1,
  encoding: RAW_ENCODING,
  pixels: Uint8ClampedArray.of(1, 2, 3, 255),
});

const toggle = (wrapper) => wrapper.find('.vnc-recording-player-toggle');

// waits for the viewer to read and play, as its timers and streams take turns
async function settle(times = 20) {
  for (let i = 0; i < times; i++) {
    await flushPromises();
    await new Promise((done) => setTimeout(done, 1));
  }
}

function mountPlayer() {
  return mountComponent(VncRecordingPlayer, {
    props: { experiment: 'demo', vm: 'web', recording },
    attachTo: document.body,
  });
}

beforeEach(() => {
  resetMocks();
  vi.mocked(readUpdates).mockReset();
});

afterEach(() => {
  vi.useRealTimers();
  document.body.innerHTML = '';
});

describe('the viewer', () => {
  it('reads the recording inline and plays it to its end', async () => {
    const bytes = await gzipped(
      encodeRecording([
        { delay: 0, rects: [rect(0)] },
        { delay: 1e6, rects: [rect(1)] },
      ]),
    );
    axios.get.mockResolvedValue({ data: bytes.buffer });
    const wrapper = await mountPlayer();
    await settle();
    expect(axios.get).toHaveBeenCalledWith(
      `experiments/demo/vms/web/vnc/recordings/${recording.id}`,
      { params: { inline: true }, responseType: 'arraybuffer' },
    );
    expect(textOf(toggle(wrapper))).toBe('Play again');
    expect(textOf(wrapper.find('.vnc-recording-player-clock'))).toBe(
      '0:00 (end)',
    );
    expect(wrapper.find('.vnc-recording-player-error').exists()).toBe(false);
    expect(wrapper.find('canvas').attributes('aria-label')).toBe(
      'Screen recording of web, 0:00 played',
    );
  });

  it('pauses, and plays on from where it paused', async () => {
    const bytes = await gzipped(
      encodeRecording([
        { delay: 0, rects: [rect(0)] },
        { delay: 60e9, rects: [rect(1)] },
      ]),
    );
    axios.get.mockResolvedValue({ data: bytes.buffer });
    const wrapper = await mountPlayer();
    await settle();
    expect(textOf(toggle(wrapper))).toBe('Pause');
    await toggle(wrapper).trigger('click');
    expect(textOf(toggle(wrapper))).toBe('Play');
    await toggle(wrapper).trigger('click');
    expect(textOf(toggle(wrapper))).toBe('Pause');
  });

  it('keeps a pending decode paused and never starts a second read', async () => {
    const bytes = await gzipped(encodeRecording([]));
    axios.get.mockResolvedValue({ data: bytes.buffer });
    let release;
    const next = vi
      .fn()
      .mockImplementationOnce(() => new Promise((resolve) => { release = resolve; }))
      .mockResolvedValue({ done: true });
    vi.mocked(readUpdates).mockReturnValue({ next });
    const wrapper = await mountPlayer();
    await flushPromises();
    expect(next).toHaveBeenCalledTimes(1);
    await toggle(wrapper).trigger('click');
    await toggle(wrapper).trigger('click');
    expect(next).toHaveBeenCalledTimes(1);
    await toggle(wrapper).trigger('click');
    release({ done: false, value: { elapsed: 0, rects: [rect(0)] } });
    await flushPromises();
    expect(wrapper.find('canvas').element.width).toBe(0);
    expect(textOf(toggle(wrapper))).toBe('Play');
    await toggle(wrapper).trigger('click');
    await settle();
    expect(wrapper.find('canvas').element.width).toBe(1);
    expect(textOf(toggle(wrapper))).toBe('Play again');
    wrapper.unmount();
  });

  it('keeps frame timing anchored when a decode finishes late', async () => {
    const bytes = await gzipped(encodeRecording([]));
    axios.get.mockResolvedValue({ data: bytes.buffer });
    let release;
    const next = vi.fn()
      .mockResolvedValueOnce({ done: false, value: { elapsed: 0, rects: [rect(0)] } })
      .mockImplementationOnce(() => new Promise((resolve) => { release = resolve; }))
      .mockResolvedValueOnce({ done: false, value: { elapsed: 200e6, rects: [rect(2)] } })
      .mockResolvedValue({ done: true });
    vi.mocked(readUpdates).mockReturnValue({ next });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
    const wrapper = await mountPlayer();
    await flushPromises();
    await vi.advanceTimersByTimeAsync(150);
    expect(next).toHaveBeenCalledTimes(2);
    release({ done: false, value: { elapsed: 100e6, rects: [rect(1)] } });
    await vi.advanceTimersByTimeAsync(49);
    expect(wrapper.find('canvas').element.width).toBe(2);
    await vi.advanceTimersByTimeAsync(2);
    expect(wrapper.find('canvas').element.width).toBe(3);
    wrapper.unmount();
  });

  it('says why it stopped when it cannot read the recording further', async () => {
    const bytes = await gzipped(new TextEncoder().encode('0 1\r\n\x02\r\n'));
    axios.get.mockResolvedValue({ data: bytes.buffer });
    const wrapper = await mountPlayer();
    await settle();
    expect(textOf(wrapper.find('.vnc-recording-player-error'))).toContain(
      'The viewer stopped: the recording has a server message of type 2',
    );
    expect(textOf(toggle(wrapper))).toBe('Play again');
  });

  it('says so when the server does not give the recording', async () => {
    axios.get.mockRejectedValue(new Error('409'));
    const wrapper = await mountPlayer();
    await settle(3);
    expect(textOf(wrapper.find('.vnc-recording-player-error'))).toBe(
      'The recording could not be read.',
    );
    expect(notify.error).toHaveBeenCalled();
    expect(toggle(wrapper).attributes('disabled')).toBeDefined();
    expect(wrapper.find('.vnc-recording-player-restart').attributes('disabled')).toBeDefined();
  });

  it('closes', async () => {
    axios.get.mockReturnValue(new Promise(() => {}));
    const wrapper = await mountPlayer();
    const close = wrapper.findAll('button').find((b) => textOf(b) === 'Close');
    await close.trigger('click');
    expect(wrapper.emitted('close')).toHaveLength(1);
  });
});
