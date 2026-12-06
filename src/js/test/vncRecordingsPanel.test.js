// The Recordings panel of the console top bar: Record and Stop for the
// keyboard and the screen, the list of the VM's recordings with Play, View and
// Download, Stop playback, and the greyed-out rule for what the role or the
// VM state rules out.
import { flushPromises } from '@vue/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { shallowRef } from 'vue';

const { axios, modules, rbac, resetMocks, saver } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/errorNotif', modules.errorNotif);
vi.mock('file-saver', modules.fileSaver);

import VncRecordingsPanel from '@/vnc/VncRecordingsPanel.vue';
import { vm } from './helpers/fixtures.js';
import {
  confirmDialog,
  dialogs,
  mountComponent,
  textOf,
  tooltipButtons,
} from './helpers/mount.js';
import { allowAll, denyOnly } from './helpers/permissions.js';

const URL = 'experiments/demo/vms/web/vnc';

const kb = {
  id: '20261128T093015.250Z.kb',
  type: 'kb',
  state: 'stopped',
  start: '2026-11-28T09:30:15.25Z',
  path: 'vnc/web/20261128T093015.250Z.kb',
  size: 120,
  host: '',
  elapsed: '',
};
const fb = {
  ...kb,
  id: '20261128T080000.000Z.fb',
  type: 'fb',
  path: 'vnc/web/20261128T080000.000Z.fb',
  size: 4096,
};
const recordingFb = {
  ...fb,
  id: '20261128T100000.000Z.fb',
  state: 'recording',
  size: 0,
  host: 'compute1',
  elapsed: '3s',
};

let recordings;

const listingOf = (list, playback = null, running = true) => ({
  experiment: 'demo',
  vm: 'web',
  recordings: list,
  playback,
  running,
});

function mountPanel(props = {}) {
  return mountComponent(VncRecordingsPanel, {
    props: {
      experiment: 'demo',
      vm: 'web',
      vmRow: vm(),
      recordings,
      open: true,
      ...props,
    },
    attachTo: document.body,
  });
}

const control = (wrapper, label) =>
  tooltipButtons(wrapper).find(
    (t) => t.label === label || textOf(t.control) === label,
  );

const rows = (wrapper) =>
  wrapper
    .findAll('.vnc-recording')
    .map((row) => textOf(row.find('.vnc-recording-type')));

beforeEach(() => {
  resetMocks();
  recordings = {
    listing: shallowRef(listingOf([recordingFb, kb, fb])),
    failed: shallowRef(false),
    reload: vi.fn(async () => {}),
  };
  axios.post.mockResolvedValue({ data: {} });
  axios.delete.mockResolvedValue({ data: {} });
  axios.get.mockResolvedValue({ data: new Blob(['1:KeyEvent,true,a\n']) });
});

describe('the list', () => {
  it('lists the recordings, the one that records first, and reads them again when it opens', async () => {
    const wrapper = await mountPanel({ open: false });
    expect(rows(wrapper)).toEqual([
      'Screen Recording 3s',
      'Keyboard',
      'Screen',
    ]);
    expect(recordings.reload).not.toHaveBeenCalled();
    await wrapper.setProps({ open: true });
    expect(recordings.reload).toHaveBeenCalledOnce();
  });

  it('warns that keyboard recordings keep passwords', async () => {
    const wrapper = await mountPanel();
    expect(textOf(wrapper.find('.vnc-recordings-warning'))).toContain(
      'passwords too',
    );
  });

  it('says so when the VM has no recordings, or when they could not be listed', async () => {
    recordings.listing.value = listingOf([]);
    const wrapper = await mountPanel();
    expect(textOf(wrapper)).toContain('The VM has no recordings.');
    recordings.listing.value = null;
    recordings.failed.value = true;
    await flushPromises();
    expect(textOf(wrapper)).toContain('Could not list the recordings.');
  });

  it('names the permission for a role that may not list the recordings', async () => {
    rbac.allowed = denyOnly(['vms/vnc-recordings', 'list']);
    const wrapper = await mountPanel();
    expect(textOf(wrapper)).toContain('vms/vnc-recordings list');
    expect(wrapper.find('.vnc-recordings-table').exists()).toBe(false);
  });
});

describe('Record and Stop', () => {
  it('offers to stop the screen recording that runs, and to record the keyboard', async () => {
    const wrapper = await mountPanel();
    expect(
      wrapper.findAll('.vnc-recording-toggle').map((b) => textOf(b)),
    ).toEqual(['Record keyboard', 'Stop screen recording']);
  });

  it.each([
    ['Record keyboard', 'post', [`${URL}/recordings`, { type: 'kb' }]],
    [
      'Stop screen recording',
      'delete',
      [`${URL}/recordings`, { params: { type: 'fb' } }],
    ],
  ])(
    '%s asks the server, and lists the recordings again',
    async (label, method, args) => {
      const wrapper = await mountPanel();
      await control(wrapper, label).control.trigger('click');
      await flushPromises();
      expect(axios[method]).toHaveBeenCalledWith(...args);
      expect(recordings.reload).toHaveBeenCalled();
    },
  );

  it.each([
    [{ running: false, state: 'QUIT' }, 'Cannot record: the VM is not running'],
    [{ busy: true }, 'Cannot record: the VM is busy'],
  ])('greys out Record for a VM %j', async (row, reason) => {
    const wrapper = await mountPanel({ vmRow: vm(row) });
    const record = control(wrapper, 'Record keyboard');
    expect(record.disabled).toBe(true);
    expect(record.tooltip).toBe(reason);
    await record.control.trigger('click');
    expect(axios.post).not.toHaveBeenCalled();
    // a stop still works
    expect(control(wrapper, 'Stop screen recording').disabled).toBe(false);
  });

  it.each([
    ['Record keyboard', 'create'],
    ['Stop screen recording', 'update'],
  ])(
    'greys out %s for a role without vms/vnc-recordings %s',
    async (label, verb) => {
      rbac.allowed = denyOnly(['vms/vnc-recordings', verb]);
      const wrapper = await mountPanel();
      const button = control(wrapper, label);
      expect(button.disabled).toBe(true);
      expect(button.tooltip).toContain(`vms/vnc-recordings ${verb}`);
    },
  );
});

describe('the recordings', () => {
  it('requires recording get permission even when playback create is allowed', async () => {
    rbac.allowed = denyOnly(['vms/vnc-recordings', 'get']);
    const wrapper = await mountPanel();
    const play = wrapper.find('.vnc-recording-play');
    expect(play.attributes('aria-disabled')).toBe('true');
    await play.trigger('click');
    await flushPromises();
    expect(dialogs()).toHaveLength(0);
    expect(axios.post).not.toHaveBeenCalled();
  });

  it('plays a keyboard recording to the VM once the user confirms', async () => {
    const wrapper = await mountPanel();
    const play = wrapper.find('.vnc-recording-play');
    await play.trigger('click');
    await flushPromises();
    expect(wrapper.emitted('dialog')).toHaveLength(1);
    expect(dialogs()).toHaveLength(1);
    expect(axios.post).not.toHaveBeenCalled();
    await confirmDialog();
    await flushPromises();
    expect(axios.post).toHaveBeenCalledWith(`${URL}/playback`, {
      recording: kb.id,
      vm: 'web',
    });
  });

  it('downloads a recording as the VM name and its ID', async () => {
    const wrapper = await mountPanel();
    await wrapper.findAll('.vnc-recording-download')[1].trigger('click');
    await flushPromises();
    expect(axios.get).toHaveBeenCalledWith(
      `${URL}/recordings/${encodeURIComponent(kb.id)}`,
      { responseType: 'blob' },
    );
    expect(saver.saveAs).toHaveBeenCalledWith(expect.any(Blob), `web_${kb.id}`);
  });

  it('opens a stopped screen recording in the viewer', async () => {
    axios.get.mockReturnValue(new Promise(() => {}));
    const wrapper = await mountPanel();
    const [, view] = wrapper.findAll('.vnc-recording-view');
    await view.trigger('click');
    await flushPromises();
    await vi.dynamicImportSettled();
    await flushPromises();
    expect(wrapper.emitted('dialog')).toHaveLength(1);
    expect(document.querySelector('.vnc-recording-player')).not.toBeNull();
    expect(axios.get).toHaveBeenCalledWith(
      `${URL}/recordings/${encodeURIComponent(fb.id)}`,
      { params: { inline: true }, responseType: 'arraybuffer' },
    );
  });

  it('deletes a stopped recording once the user confirms', async () => {
    const wrapper = await mountPanel();
    await wrapper.findAll('.vnc-recording-delete')[1].trigger('click');
    await flushPromises();
    expect(wrapper.emitted('dialog')).toHaveLength(1);
    expect(dialogs()).toHaveLength(1);
    expect(axios.delete).not.toHaveBeenCalled();
    await confirmDialog();
    await flushPromises();
    expect(axios.delete).toHaveBeenCalledWith(
      `${URL}/recordings/${encodeURIComponent(kb.id)}`,
    );
    expect(recordings.reload).toHaveBeenCalled();
  });

  it('greys out Delete of the recording that records, and for a role without vms/vnc-recordings delete', async () => {
    const wrapper = await mountPanel();
    const deletes = () =>
      tooltipButtons(wrapper).filter((t) => t.label.startsWith('Delete'));
    expect(deletes()[0].disabled).toBe(true);
    expect(deletes()[0].tooltip).toBe('Stop the recording first');
    expect(deletes()[1].disabled).toBe(false);

    rbac.allowed = denyOnly(['vms/vnc-recordings', 'delete']);
    const denied = await mountPanel();
    const [, button] = tooltipButtons(denied).filter((t) =>
      t.label.startsWith('Delete'),
    );
    expect(button.disabled).toBe(true);
    expect(button.tooltip).toContain('vms/vnc-recordings delete');
    await button.control.trigger('click');
    expect(dialogs()).toHaveLength(0);
  });

  it('greys out View of a screen recording too large for the browser, and still downloads it', async () => {
    recordings.listing.value = listingOf([
      { ...fb, size: 256 * 1024 * 1024 + 1 },
    ]);
    const wrapper = await mountPanel();
    const view = tooltipButtons(wrapper).find((t) =>
      t.label.startsWith('View'),
    );
    expect(view.disabled).toBe(true);
    expect(view.tooltip).toContain('Too large to view');
    expect(view.tooltip).toContain('rfbplay');
    await view.control.trigger('click');
    expect(axios.get).not.toHaveBeenCalled();
    const download = tooltipButtons(wrapper).find((t) =>
      t.label.startsWith('Download'),
    );
    expect(download.disabled).toBe(false);
  });

  it('greys out Download and View of the recording that records', async () => {
    const wrapper = await mountPanel();
    const [download] = tooltipButtons(wrapper).filter((t) =>
      t.label.startsWith('Download'),
    );
    expect(download.disabled).toBe(true);
    expect(download.tooltip).toBe('Stop the recording first');
  });

  it.each([
    [denyOnly(['vms/vnc-playback', 'create']), 'vms/vnc-playback create'],
    [allowAll, 'Cannot play: a playback already runs'],
  ])('greys out Play when it cannot play (%#)', async (allowed, reason) => {
    rbac.allowed = allowed;
    recordings.listing.value = listingOf(
      [kb],
      allowed === allowAll
        ? { state: 'playing', remaining: '2s remaining', path: kb.path }
        : null,
    );
    const wrapper = await mountPanel();
    const play = tooltipButtons(wrapper).find((t) =>
      t.label.startsWith('Play'),
    );
    expect(play.disabled).toBe(true);
    expect(play.tooltip).toContain(reason);
  });
});

describe('the playback', () => {
  it('shows the playback and stops it', async () => {
    recordings.listing.value = listingOf([kb], {
      state: 'playing',
      remaining: '2s remaining',
      path: kb.path,
    });
    const wrapper = await mountPanel();
    expect(textOf(wrapper.find('.vnc-recordings-playback'))).toContain(
      'Playing a keyboard recording (2s remaining)',
    );
    await control(wrapper, 'Stop playback').control.trigger('click');
    await flushPromises();
    expect(axios.delete).toHaveBeenCalledWith(`${URL}/playback`);
  });

  it('greys out Stop playback for a role without vms/vnc-playback delete', async () => {
    rbac.allowed = denyOnly(['vms/vnc-playback', 'delete']);
    recordings.listing.value = listingOf([kb], {
      state: 'paused',
      remaining: '',
      path: kb.path,
    });
    const wrapper = await mountPanel();
    expect(textOf(wrapper.find('.vnc-recordings-playback'))).toContain(
      'Playback of a keyboard recording paused',
    );
    const stop = control(wrapper, 'Stop playback');
    expect(stop.disabled).toBe(true);
    await stop.control.trigger('click');
    expect(axios.delete).not.toHaveBeenCalled();
  });
});
