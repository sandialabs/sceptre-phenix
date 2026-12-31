// The State of Health page's links from the graph to the VLANs page, and the
// tag text its style modal saves. The Vue Flow graph is a stand-in that keeps
// the props the page gives it.
import { flushPromises } from '@vue/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { axios, loaderSpy, modules, rbac, resetMocks, capturing, ws } =
  await vi.hoisted(() => import('./helpers/mocks.js'));
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/websocket', modules.websocket);
vi.mock('@/utils/pageLoader.js', capturing);
vi.mock('@/utils/errorNotif.js', modules.errorNotif);

import { LAYOUT_STORAGE_KEY } from '@/utils/soh/layouts.js';
import StateOfHealth from '@/views/StateOfHealth.vue';
import { deferredGets } from './helpers/async.js';
import { wsMsg } from './helpers/fixtures.js';
import { mountComponent } from './helpers/mount.js';
import { denyOnly } from './helpers/permissions.js';
import { sohFixture } from './helpers/sohFixture.js';

const FlowStub = {
  name: 'SohFlowGraph',
  props: ['nodes', 'edges', 'layout', 'running', 'vlanIds', 'highlight'],
  render: () => null,
};

// the page with the fixture drawn, and the graph stand-in
async function drawn() {
  localStorage.setItem(LAYOUT_STORAGE_KEY, 'radial');
  const page = await mountComponent(StateOfHealth, {
    route: '/soh/demo',
    stubs: { SohFlowGraph: FlowStub },
  });
  loaderSpy.options.apply({ started: true, ...sohFixture() });
  await vi.waitFor(() =>
    expect(page.findComponent(FlowStub).exists()).toBe(true),
  );
  await flushPromises();
  return { page, flow: page.findComponent(FlowStub) };
}

beforeEach(() => {
  resetMocks({ store: { token: 't', features: [], role: null } });
});

describe('VLAN links', () => {
  it('gives the graph the VLAN ID of each alias once read, for its group headings', async () => {
    axios.get.mockResolvedValue({
      data: {
        experiment: {
          aliases: [
            { alias: 'CORP', live: 202 },
            { alias: 'ot', pinned: 303 },
            { alias: 'dmz' },
          ],
        },
      },
    });
    const { flow } = await drawn();
    expect(axios.get).toHaveBeenCalledWith(
      expect.stringMatching(/experiments\/demo\/vlans/),
      undefined,
    );
    expect(flow.props('vlanIds')).toEqual({ corp: 202, ot: 303 });

    // read once, not on each load
    loaderSpy.options.apply({ started: true, ...sohFixture() });
    await flushPromises();
    expect(axios.get).toHaveBeenCalledTimes(1);
  });

  it.each(['start', 'stop'])(
    'reads the VLAN IDs again after a %s, dropping an earlier answer',
    async (action) => {
      const reads = deferredGets(axios.get);
      const { flow } = await drawn();
      expect(reads).toHaveLength(1);
      const answer = async (read, alias) => {
        read.resolve({ data: { experiment: { aliases: [alias] } } });
        await flushPromises();
      };

      for (const handler of [...ws.handlers]) {
        handler(wsMsg('experiment', 'demo', action, {}));
      }
      expect(loaderSpy.load).toHaveBeenCalledTimes(1);
      await answer(reads[0], { alias: 'corp', live: 100 });
      loaderSpy.options.apply({ started: true, ...sohFixture() });
      await flushPromises();
      expect(reads).toHaveLength(2);
      expect(flow.props('vlanIds')).toEqual({});

      await answer(reads[1], { alias: 'corp', live: 202 });
      expect(flow.props('vlanIds')).toEqual({ corp: 202 });
    },
  );

  it('leaves the headings as text for a role that may not read VLANs', async () => {
    rbac.allowed = denyOnly(['vlans', 'get', 'demo']);
    const { flow } = await drawn();
    expect(axios.get).not.toHaveBeenCalled();
    expect(flow.props('vlanIds')).toBeNull();
  });
});

describe('style tags', () => {
  it.each([
    [
      'every override',
      { overrideFill: true, overrideStroke: true, overrideDash: true },
      'dashed',
      'fill: #123456; stroke: #abcdef; stroke-dasharray: 3 2.236; ',
    ],
    ['a solid line', { overrideDash: true }, 'solid', 'stroke-dasharray: 0; '],
    [
      'a dotted line',
      { overrideDash: true },
      'dotted',
      'stroke-dasharray: 0 2.094; stroke-linecap: round; ',
    ],
    ['nothing overridden', {}, 'dashed', ''],
  ])(
    'saves %s in the tag format of the old graph',
    async (_, on, dash, css) => {
      const { page } = await drawn();
      page.vm.styleModal = {
        ...page.vm.styleModal,
        overrideFill: false,
        overrideStroke: false,
        overrideDash: false,
        ...on,
        fill: '#123456',
        stroke: '#abcdef',
        dash,
      };
      expect(page.vm.styleModalCustomStyle).toBe(css);
    },
  );
});
