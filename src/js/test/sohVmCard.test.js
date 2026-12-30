// The State of Health window of one VM (components/soh/SohVmCard.vue): its
// head, the link to the VM, Run checks, VNC and Close.
import { flushPromises } from '@vue/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { axios, modules, rbac, resetMocks, ws } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/errorNotif', modules.errorNotif);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/websocket', modules.websocket);

import SohVmCard from '@/components/soh/SohVmCard.vue';
import { never } from './helpers/async.js';
import { httpError, sohVmDetail, wsMsg } from './helpers/fixtures.js';
import { buttons, byLabel, mountComponent, textOf } from './helpers/mount.js';
import { allowAll, allowOnly, denyOnly } from './helpers/permissions.js';

// the graph node of web, as GET experiments/demo/soh gives it
const node = {
  id: 0,
  label: 'web',
  image: 'linux',
  status: 'running',
  tags: { __notes_0: 'from the graph' },
  ips: ['10.0.0.1'],
  soh: null,
};

// the card on demo's VM web, once its detail has loaded
async function open({ detail = sohVmDetail(), slots, attachTo } = {}) {
  axios.get.mockResolvedValue({ data: detail });
  const wrapper = await mountComponent(SohVmCard, {
    props: { experiment: 'demo', vm: 'web', node },
    slots,
    attachTo,
  });
  await flushPromises();
  return wrapper;
}

// each tag of the head: its text and its icon
const headTags = (wrapper) =>
  wrapper
    .findAll('.soh-vm-card-head .tag')
    .map((tag) => [
      textOf(tag),
      tag.find('[data-icon]').attributes('data-icon'),
    ]);
const runButton = (wrapper) => wrapper.find('.soh-vm-run');

beforeEach(() => resetMocks());

describe('the head', () => {
  it('tags the state, the OS and the health, each with an icon', async () => {
    const wrapper = await open();
    expect(textOf(wrapper.find('h2'))).toBe('web');
    expect(headTags(wrapper)).toEqual([
      ['State: Running', 'play-circle'],
      ['Kind: Linux', 'linux'],
      ['Health: 1 failing', 'exclamation-triangle'],
    ]);
    expect(wrapper.find('.soh-vm-card-head').classes()).toContain(
      'has-health-failing',
    );
    expect(wrapper.findAll('.soh-vm-card-meta > span').map(textOf)).toEqual([
      'Host: node1',
      'IP addresses: 10.0.0.1',
      'VLANs: EXP-1',
    ]);
  });

  it.each([
    [
      'host',
      {},
      ['Kind: Linux', 'linux'],
      ['Health: Not checked yet', 'question-circle'],
    ],
    [
      'failing firewall',
      { image: 'Firewall', soh: { services: [{ error: 'down' }] } },
      ['Kind: Firewall', 'fire'],
      ['Health: 1 failing', 'exclamation-triangle'],
    ],
  ])(
    'shows the graph node of a %s until the detail loads',
    async (_, fields, kind, health) => {
      axios.get.mockImplementation(never);
      const wrapper = await mountComponent(SohVmCard, {
        props: { experiment: 'demo', vm: 'web', node: { ...node, ...fields } },
      });
      expect(headTags(wrapper)).toEqual([
        ['State: Running', 'play-circle'],
        kind,
        health,
      ]);
      expect(wrapper.findAll('.soh-vm-card-meta > span').map(textOf)).toEqual([
        'IP addresses: 10.0.0.1',
      ]);
      expect(wrapper.findAll('.soh-vm-card-note').map(textOf)).toEqual([
        'from the graph',
      ]);
    },
  );

  it('names a router by its kind', async () => {
    const wrapper = await open({
      detail: sohVmDetail({ kind: 'router', os_type: 'vyatta' }),
    });
    expect(headTags(wrapper)[1]).toEqual(['Kind: Router', 'route']);
  });

  it.each([
    ['may get the experiment', allowAll, true],
    ['may not', denyOnly(['experiments', 'get']), false],
  ])(
    'links to the VM in the experiment when the role %s',
    async (_, role, shown) => {
      rbac.allowed = role;
      const wrapper = await open();
      const link = byLabel(wrapper, 'Go to VM web of experiment demo');
      expect(link.exists()).toBe(shown);
      if (shown)
        expect(link.attributes('href')).toBe('/experiment/demo?vm=web');
    },
  );

  it('takes the focus to the title as it opens', async () => {
    const wrapper = await open({ attachTo: document.body });
    expect(document.activeElement).toBe(wrapper.find('h2').element);
  });
});

describe('the body', () => {
  it('shows the notes as text, then the checks', async () => {
    const wrapper = await open({
      detail: sohVmDetail({ tags: { __notes_0: '<b>bold</b>', role: 'x' } }),
    });
    const notes = wrapper.find('.soh-vm-card-notes');
    expect(textOf(notes.find('h3'))).toBe('Notes');
    expect(notes.findAll('li').map(textOf)).toEqual(['<b>bold</b>']);
    expect(notes.find('b').exists()).toBe(false);
    expect(wrapper.findComponent({ name: 'SohVmSections' }).exists()).toBe(
      true,
    );
  });

  it('says why a run of the VM failed', async () => {
    const wrapper = await open();
    for (const [action, body] of [
      ['start', { hosts: ['web'] }],
      ['progress', { percent: 0.2, phase: 'services', hosts: ['web'] }],
      ['error', { error: 'no C2 for web' }],
    ]) {
      for (const handler of ws.handlers) {
        handler(wsMsg('apps/soh', 'demo', action, body));
      }
    }
    await flushPromises();
    expect(
      textOf(wrapper.find('.soh-vm-card-body .exp-progress-failure')),
    ).toBe('Failed at Services: no C2 for web');
  });

  it('says why the detail did not load', async () => {
    axios.get.mockRejectedValue(httpError(404, { message: 'no VM web' }));
    const wrapper = await mountComponent(SohVmCard, {
      props: { experiment: 'demo', vm: 'web' },
    });
    await flushPromises();
    expect(textOf(wrapper.find('.soh-vm-error'))).toContain('no VM web');
  });
});

describe('Run checks', () => {
  const trigger = ['experiments/trigger', 'create', 'demo'];

  it.each([
    ['a role that may trigger', allowOnly(trigger, ['experiments']), true],
    ['a role that may not', denyOnly(trigger), false],
  ])('shows to %s', async (_, role, shown) => {
    rbac.allowed = role;
    const wrapper = await open();
    expect(runButton(wrapper).exists()).toBe(shown);
  });

  it.each([
    [
      'the experiment is not running',
      sohVmDetail({ started: false, state: 'stopped' }),
      'The experiment is not running.',
    ],
    [
      'a run is in progress',
      sohVmDetail({ soh_running: true }),
      'A State of Health run is in progress.',
    ],
    [
      'the soh app does not check the VM',
      sohVmDetail({
        configured: { checked: false, skip_reason: 'do not boot' },
      }),
      'The soh app does not check this VM: do not boot.',
    ],
    [
      'the experiment has had no full run',
      sohVmDetail({ soh_initialized: false }),
      'Run the checks of the whole experiment first.',
    ],
  ])('is greyed out, saying why, when %s', async (_, detail, reason) => {
    const wrapper = await open({ detail });
    const button = runButton(wrapper);
    expect(button.attributes('aria-disabled')).toBe('true');
    const said = wrapper.find(`#${button.attributes('aria-describedby')}`);
    expect(textOf(said)).toBe(reason);

    await button.trigger('click');
    expect(axios.post).not.toHaveBeenCalled();
  });

  it('runs the checks of the VM, spinning while the server answers', async () => {
    const wrapper = await open();
    axios.post.mockImplementation(never);
    expect(runButton(wrapper).attributes('aria-disabled')).toBeUndefined();

    await runButton(wrapper).trigger('click');
    await flushPromises();

    expect(axios.post.mock.calls).toEqual([
      [
        'experiments/demo/trigger',
        null,
        { params: { apps: 'soh', hosts: 'web' } },
      ],
    ]);
    expect(runButton(wrapper).classes()).toContain('is-loading');
    expect(textOf(wrapper.find('.exp-progress-label'))).toBe(
      'Sending run request',
    );
  });
});

describe('the foot', () => {
  it('opens VNC on a running VM', async () => {
    const wrapper = await open();
    const vnc = byLabel(
      wrapper,
      'Open VNC console for VM web (opens in new tab)',
    );
    expect(vnc.element.tagName).toBe('A');
    expect(vnc.attributes('href')).toContain('demo/web');
  });

  it('says VNC needs a running VM', async () => {
    const wrapper = await open({
      detail: sohVmDetail({ state: 'notrunning' }),
    });
    expect(wrapper.find('.soh-vm-vnc').exists()).toBe(false);
    expect(buttons(wrapper)).toContain(
      'VNC is only available on a running VM (disabled)',
    );
  });

  it('puts the page actions before VNC, and Close last', async () => {
    const wrapper = await open({
      slots: { actions: '<button type="button">Edit labels</button>' },
    });
    expect(buttons(wrapper.find('.soh-vm-card-actions'))).toEqual([
      'Edit labels',
      'Close',
    ]);
    expect(
      textOf(wrapper.find('.soh-vm-card-actions')).indexOf('Edit labels'),
    ).toBeLessThan(textOf(wrapper.find('.soh-vm-card-actions')).indexOf('VNC'));
  });

  it('emits close from Close', async () => {
    const wrapper = await open();
    await wrapper.find('.soh-vm-close').trigger('click');
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  it('reloads when the page asks', async () => {
    const wrapper = await open();
    await wrapper.vm.reload();
    expect(axios.get).toHaveBeenCalledTimes(2);
  });
});
