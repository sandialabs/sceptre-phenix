// The State of Health section of a VM's details card
// (components/soh/VmSohSection.vue): the VM's checks, Run checks and the link
// to the graph.
import { flushPromises } from '@vue/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { axios, modules, rbac, resetMocks } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/errorNotif', modules.errorNotif);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/websocket', modules.websocket);

import VmSohSection from '@/components/soh/VmSohSection.vue';
import { sohVmDetail } from './helpers/fixtures.js';
import { mountComponent, textOf } from './helpers/mount.js';
import { denyOnly } from './helpers/permissions.js';

async function render(detail = sohVmDetail()) {
  axios.get.mockResolvedValue({ data: detail });
  const wrapper = await mountComponent(VmSohSection, {
    props: { experiment: 'demo', vmName: 'web' },
  });
  await flushPromises();
  return wrapper;
}

beforeEach(() => resetMocks());

describe('the section', () => {
  it("loads the VM's checks and shows them under level 4 headings", async () => {
    const wrapper = await render();
    expect(axios.get.mock.calls[0][0]).toBe('experiments/demo/soh/vms/web');
    expect(textOf(wrapper.find('h3.vm-section-title'))).toBe('State of Health');
    expect(textOf(wrapper.find('.soh-vm-status-text'))).toBe('1 failing');
    expect(
      wrapper.findAll('h4.soh-vm-heading').map((h) => textOf(h)),
    ).toContain('Services 0/1 passing');
  });

  it("links to the experiment's State of Health graph", async () => {
    const wrapper = await render();
    const link = wrapper.find('.vm-soh-graph');
    expect(textOf(link)).toBe('Open State of Health graph');
    expect(link.attributes('href')).toBe('/soh/demo');
  });

  it('runs the checks of the VM', async () => {
    const wrapper = await render();
    axios.post.mockResolvedValue({ status: 204 });
    await wrapper.find('.vm-soh-run').trigger('click');
    await flushPromises();
    expect(axios.post.mock.calls).toEqual([
      [
        'experiments/demo/trigger',
        null,
        { params: { apps: 'soh', hosts: 'web' } },
      ],
    ]);
  });

  it('greys out Run checks, saying why, until the first full run', async () => {
    const wrapper = await render(sohVmDetail({ soh_initialized: false }));
    const button = wrapper.find('.vm-soh-run');
    expect(button.attributes('aria-disabled')).toBe('true');
    expect(
      textOf(wrapper.find(`#${button.attributes('aria-describedby')}`)),
    ).toBe('Run the checks of the whole experiment first.');
    await button.trigger('click');
    expect(axios.post).not.toHaveBeenCalled();
  });

  it('leaves out Run checks for a role that may not trigger', async () => {
    rbac.allowed = denyOnly(['experiments/trigger', 'create']);
    const wrapper = await render();
    expect(wrapper.find('.vm-soh-run').exists()).toBe(false);
    expect(wrapper.find('.vm-soh-graph').exists()).toBe(true);
  });
});
