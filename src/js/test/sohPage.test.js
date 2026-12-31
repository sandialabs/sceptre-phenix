// The State of Health page: what surrounds the graph, its layout, the SOH runs
// it follows from `apps/soh` messages, the VM card, the style modal and the
// downloads. The Vue Flow graph is a stand-in (happy-dom has no layout): it
// shows the props the page gives it and opens a card as the graph does.
import { flushPromises } from '@vue/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { h } from 'vue';

const {
  axios,
  fetching,
  loaderSpy,
  modules,
  notify,
  rbac,
  resetMocks,
  saver,
  ws,
} = await vi.hoisted(() => import('./helpers/mocks.js'));
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/websocket', modules.websocket);
// a loader whose load() fetches as the real one does, without the cache
vi.mock('@/utils/pageLoader.js', fetching);
vi.mock('@/utils/errorNotif.js', modules.errorNotif);
vi.mock('file-saver', modules.fileSaver);

import {
  CARD_ACCENTS,
  CARD_BORDER,
  DOT_SCALE,
  DOT_SCALES,
  NODE_BOXES,
} from '@/utils/soh/graph.js';
import { DRAWIO_SCALE } from '@/utils/soh/drawio.js';
import {
  GROUPS_MAX_NODES,
  LAYOUT_STORAGE_KEY,
  runLayout,
} from '@/utils/soh/layouts.js';
import { layoutInput } from '@/utils/soh/graph.js';
import { SOH_POLL_MS } from '@/utils/experimentProgress.js';
import { UPDATED_MESSAGE } from '@/utils/staleChunk.js';
import VmLabelsModal from '@/components/VMLabelsModal.vue';
import StateOfHealth from '@/views/StateOfHealth.vue';
import { deferredGets } from './helpers/async.js';
import { sohVmDetail } from './helpers/fixtures.js';
import { buttons, mountComponent, textOf, toasts } from './helpers/mount.js';
import { denyOnly } from './helpers/permissions.js';
import { sohFixture } from './helpers/sohFixture.js';

// What the graph stand-in was asked to do: fit, zoomIn, zoomOut and
// focusNode calls, in order.
const flowCalls = [];

// The graph: a name button for each VM, which opens its card as a click on
// the card does, and the methods the page calls. centers() gives places that
// are not those of the layout, as after the user dragged every node.
const FlowStub = {
  name: 'SohFlowGraph',
  props: [
    'nodes',
    'edges',
    'layout',
    'running',
    'vlanIds',
    'highlight',
    'label',
    'mode',
    'fitKey',
  ],
  emits: ['open', 'moved'],
  methods: {
    fit(animate) {
      flowCalls.push(['fit', animate]);
    },
    zoomIn() {
      flowCalls.push(['zoomIn']);
    },
    zoomOut() {
      flowCalls.push(['zoomOut']);
    },
    focusNode(id) {
      flowCalls.push(['focusNode', id]);
      return Promise.resolve(null);
    },
    centers() {
      return new Map(
        [...this.layout.positions].map(([id, { x, y }]) => [
          id,
          { x: x + 300, y: y + 40 },
        ]),
      );
    },
  },
  render() {
    return h(
      'div',
      { class: 'flow-stub', role: 'group', 'aria-label': this.label },
      this.nodes
        .filter((n) => n.image !== 'switch')
        .map((n) =>
          h(
            'button',
            {
              type: 'button',
              class: 'soh-flow-node-name',
              'data-status': n.status,
              onClick: (event) => this.$emit('open', n, event.currentTarget),
            },
            n.label,
          ),
        ),
    );
  },
};

// The page on experiment demo with this state, the graph a stand-in.
const open = (state = {}, component = StateOfHealth, attachTo) =>
  mountComponent(component, {
    route: '/soh/demo',
    data: state,
    stubs: { SohFlowGraph: FlowStub },
    attachTo,
  });

// The page, attached to the document, given this load of GET
// experiments/demo/soh, once the graph is drawn.
async function drawnPage(more = {}, layout = 'layered') {
  localStorage.setItem(LAYOUT_STORAGE_KEY, layout);
  const page = await open(undefined, StateOfHealth, document.body);
  const state = { started: true, ...sohFixture(), ...more };
  loaderSpy.options.apply(state);
  await vi.waitFor(() => expect(graph(page)?.props('layout')).toBeTruthy(), {
    timeout: 5000,
  });
  return page;
}

// the graph stand-in, once the page draws one
const graph = (page) => {
  const flow = page.findComponent(FlowStub);
  return flow.exists() ? flow : null;
};

// the buttons beside the filters: Refresh Network and the SOH button
const actionButtons = (page) => buttons(page.find('.soh-actions'));

// the buttons of the bar above the graph
const barButtons = (page) => buttons(page.find('.soh-graph-bar-end'));

const big = Array.from({ length: GROUPS_MAX_NODES + 1 }, (_, id) => ({
  id,
  image: 'linux',
}));

// the radio button that picks this layout
const layoutButton = (page, label) => page.find(`[aria-label="${label}"]`);

// the layout buttons: the label of each, and whether it is chosen or off
const layoutButtons = (page) =>
  page.findAll('.soh-layout-seg .control').map((c) => ({
    label: c.attributes('aria-label'),
    chosen: c.find('label').classes('is-selected'),
    off: c.find('label').classes('is-disabled'),
  }));

// the line under the layout buttons: the chosen one's hint, or a spinner's
const layoutHint = (page) => page.find('.soh-layout-hint').text();

// the layout button shown as chosen
const chosenLayout = (page) => layoutButtons(page).find((b) => b.chosen).label;

// why the bar draws another layout than the one chosen, or undefined
const layoutNote = (page) => {
  const note = page.find('.soh-layout-note');
  return note.exists() ? note.text() : undefined;
};

// sends the page a websocket message
async function send(type, name, action, result) {
  for (const handler of [...ws.handlers]) {
    handler({ resource: { type, name, action }, result });
  }
  await flushPromises();
}

beforeEach(() => {
  resetMocks({ store: { token: 't', features: [], role: null } });
  flowCalls.length = 0;
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('rendering', () => {
  const { nodes, edges } = sohFixture();

  it('goes back to the State of Health overview, or to the experiment', async () => {
    const page = await open({ nodes, edges });
    const links = page
      .findAll('.soh-nav a.button')
      .map((a) => [
        textOf(a),
        a.attributes('href'),
        a.find('[data-icon]').attributes('data-icon'),
      ]);
    expect(links).toEqual([
      ['Back to State of Health', '/soh', 'arrow-left'],
      ['Go to experiment', '/experiment/demo', 'flask'],
    ]);
  });

  it('counts the VMs and VLANs the filter shows', async () => {
    const counts = async (state) =>
      (await open(state))
        .findAll('.soh-count')
        .map((c) => c.text().replace(/\s+/g, ' '))
        .join(' ');

    expect(await counts({ nodes, edges })).toBe('19 VMs 4 VLANs');
    const one = [nodes[0], nodes.find((n) => n.image === 'switch')];
    expect(await counts({ nodes: one })).toBe('1 VM 1 VLAN');
  });

  it('shows each state of the legend by its card accent and its name', async () => {
    const page = await open({ nodes, edges });
    const items = page.findAll('.soh-legend li').map((li) => ({
      text: textOf(li),
      swatch: li.find('.soh-legend-swatch').exists()
        ? (li.find('.soh-legend-swatch').attributes('style') ?? '')
        : null,
    }));
    expect(items.map((i) => i.text)).toEqual([
      'VLAN segment',
      'Running',
      'Not running',
      'Not booted',
      'Not deployed',
      'External / HIL',
      'Checks failing',
    ]);
    // not booted is a light gray, which shows on the dark graph
    expect(items[3].swatch).toContain(CARD_ACCENTS.notboot);
  });

  it('offers each layout, starting with the one last chosen', async () => {
    localStorage.setItem(LAYOUT_STORAGE_KEY, 'elk');
    const page = await open({ nodes, edges });

    expect(layoutButtons(page)).toEqual(
      ['Force', 'Radial tree', 'Layered', 'VLAN groups', 'ELK layered'].map(
        (label) => ({ label, chosen: label == 'ELK layered', off: false }),
      ),
    );
    expect(page.text()).toContain('Top-down tiers with host blocks (ELK)');
  });

  it('turns VLAN groups off above its node cap, saying why', async () => {
    const page = await open({ nodes: big });

    expect(
      layoutButtons(page)
        .filter((b) => b.off)
        .map((b) => b.label),
    ).toEqual(['VLAN groups']);
    expect(page.text()).toContain('VLAN groups is off above 300 nodes');
  });

  // Main bug: the page looked for null, but the server sends an empty list.
  it('says that no node matches the filter, and holds the layouts, search, zoom, Fit and Download', async () => {
    const empty = 'There are no nodes matching your filter criteria!';
    const page = await open();
    expect(page.text()).not.toContain(empty);
    loaderSpy.options.apply({ started: true, ...sohFixture() });
    await vi.waitFor(() => expect(graph(page)).not.toBeNull(), {
      timeout: 5000,
    });
    expect(page.text()).not.toContain(empty);

    // as GET experiments/demo/soh?statusFilter=notboot answers for no match
    loaderSpy.options.apply({ started: false, nodes: [], edges: [] });
    await flushPromises();
    expect(page.text()).toContain(empty);
    expect(graph(page)).toBeNull();
    expect(layoutButtons(page).map((b) => b.off)).toEqual(Array(5).fill(true));
    expect(buttons(page)).toEqual([
      'Refresh Network',
      'Experiment Not Running (disabled)',
      'Zoom in (disabled)',
      'Zoom out (disabled)',
      'Fit (disabled)',
      'Download (disabled)',
    ]);
    expect(page.find('.soh-find input').attributes('disabled')).toBeDefined();
    expect(page.findAll('.soh-download-item b').map((b) => b.text())).toEqual([
      'PNG',
      'JPEG',
      'SVG',
      'GEXF',
      'draw.io',
      'Mermaid',
    ]);
  });

  it.each([
    ['says the page is loading', { loaded: false }, 'Loading…'],
    [
      'says the experiment is not running',
      { running: false },
      'Experiment Not Running',
    ],
    [
      'says the first run is under way',
      { running: true, sohRunning: true },
      'SOH Is Initializing',
      'SOH is running its first checks.',
    ],
    [
      'says a run is under way',
      { running: true, sohRunning: true, sohInitialized: true },
      'SOH Is Running',
    ],
    [
      'says SOH waits for its first run',
      { running: true },
      'Waiting for First Run',
      'SOH is waiting for its first run, which starts after post-start.',
    ],
  ])('holds the SOH button and %s', async (_, state, label, note) => {
    const page = await open({ nodes, loaded: true, ...state });
    expect(actionButtons(page)).toEqual([
      'Refresh Network',
      `${label} (disabled)`,
    ]);
    const shown = page.find('#soh-run-note');
    expect(shown.exists() ? shown.text() : undefined).toBe(note);
    if (note) {
      expect(
        page.findAll('.soh-actions button')[1].attributes('aria-describedby'),
      ).toBe('soh-run-note');
    }
  });

  // Main bug: a disabled soh app showed as initializing and could not run.
  it('offers Run SOH for a disabled soh app that has not run, saying so', async () => {
    axios.post.mockResolvedValue({});
    const page = await open({ nodes, loaded: true, running: true });
    // as GET experiments/demo/soh answers for such an app
    loaderSpy.options.apply({
      started: true,
      soh_disabled: true,
      soh_initialized: false,
      soh_running: false,
      nodes,
      edges: [],
    });
    await flushPromises();

    expect(actionButtons(page)).toEqual(['Refresh Network', 'Run SOH']);
    expect(page.find('#soh-run-note').text()).toBe(
      'The soh app is disabled in the scenario and has not run. Run SOH starts it manually.',
    );
    await page.findAll('.soh-actions button')[1].trigger('click');
    expect(axios.post).toHaveBeenCalledWith('experiments/demo/trigger', null, {
      params: { apps: 'soh' },
    });

    // its first run, under way, holds the button as any first run does
    loaderSpy.options.apply({
      started: true,
      soh_disabled: true,
      soh_initialized: false,
      soh_running: true,
      nodes,
      edges: [],
    });
    await flushPromises();
    expect(actionButtons(page)).toEqual([
      'Refresh Network',
      'SOH Is Initializing (disabled)',
    ]);
    expect(page.find('#soh-run-note').text()).toBe(
      'SOH is running its first checks.',
    );

    // once it has run, it is like any other
    loaderSpy.options.apply({
      started: true,
      soh_disabled: true,
      soh_initialized: true,
      nodes,
      edges: [],
    });
    await flushPromises();
    expect(actionButtons(page)[1]).toBe('Run SOH');
    expect(page.find('#soh-run-note').exists()).toBe(false);

    // a role that may not trigger apps has no Run SOH to start it with
    rbac.allowed = denyOnly(['experiments/trigger', 'create']);
    const viewer = await open({
      nodes,
      loaded: true,
      running: true,
      sohDisabled: true,
    });
    expect(actionButtons(viewer)).toEqual(['Refresh Network']);
    expect(viewer.find('#soh-run-note').text()).toBe(
      'The soh app is disabled in the scenario and has not run.',
    );
  });

  it.each([
    ['no flows', [], []],
    ['no flow matrix', null, null],
    [
      'flows',
      ['web', 'db'],
      [
        [0, 3],
        [2, 0],
      ],
      'Network Volume',
    ],
  ])('shows the tabs for a network with %s', async (_, hosts, flows, extra) => {
    const page = await open();
    // the network as GET experiments/demo/soh answers it
    loaderSpy.options.apply({ nodes, edges, hosts, host_flows: flows });
    await flushPromises();
    expect(page.findAll('.tabs li').map((li) => li.text().trim())).toEqual(
      ['Topology Graph', extra].filter(Boolean),
    );
  });

  it('reloads the network with the status filter picked', async () => {
    axios.get.mockResolvedValue({ data: {} });
    const page = await open({ nodes, edges });
    await page.find('input[type="radio"][value="notboot"]').setValue(true);
    await flushPromises();
    expect(axios.get).toHaveBeenCalledWith(
      'experiments/demo/soh?statusFilter=notboot',
      expect.anything(),
    );
  });
});

describe('SOH runs', () => {
  // the page, opened on a running experiment whose SOH has run before, and
  // a function that sends it an `apps/soh` message and gives its SOH button
  async function opened() {
    const page = await open({
      loaded: true,
      running: true,
      sohInitialized: true,
    });
    const soh = async (action, body, name = 'demo') => {
      await send('apps/soh', name, action, body);
      // it follows the Refresh Network button
      return actionButtons(page)[1];
    };
    return { page, soh };
  }

  // the progress bar beside Run SOH: its label, or its failure text
  const bar = (page) => {
    const el = page.find('.soh-actions .exp-progress');
    return el.exists() ? textOf(el) : null;
  };

  it('shows a run from start to success, then reloads the graph', async () => {
    axios.get.mockResolvedValue({ data: {} });
    const { page, soh } = await opened();
    expect(actionButtons(page)[1]).toBe('Run SOH');
    expect(bar(page)).toBeNull();

    expect(await soh('start')).toBe('SOH Is Running (disabled)');
    expect(axios.get).not.toHaveBeenCalled();

    await soh('progress', {
      operation: 'soh',
      percent: 0.42,
      phase: 'files',
      done: 3,
      total: 12,
      step: '',
    });
    expect(bar(page)).toContain('Files');
    expect(page.find('.soh-actions progress').attributes('value')).toBe('42');

    expect(await soh('success')).toBe('Run SOH');
    expect(bar(page)).toBeNull();
    expect(axios.get.mock.calls.map(([url]) => url)).toEqual([
      'experiments/demo/soh',
    ]);
  });

  it('keeps the bar of a run when another start comes during it', async () => {
    const { page, soh } = await opened();
    await soh('start');
    await soh('progress', {
      percent: 0.5,
      phase: 'services',
      done: 1,
      total: 2,
    });
    const before = bar(page);
    // a second trigger that the server skips still sends start
    await soh('start');
    expect(bar(page)).toBe(before);
    expect(page.find('.soh-actions progress').attributes('value')).toBe('50');
  });

  it('shows the stored progress of a run in progress when the page loads', async () => {
    const page = await open();
    loaderSpy.options.apply({
      started: true,
      soh_initialized: true,
      soh_running: true,
      soh_progress: {
        operation: 'soh',
        percent: 0.25,
        phase: 'reachability',
        done: 1,
        total: 4,
        step: '',
      },
      nodes: [],
      edges: [],
    });
    await flushPromises();
    expect(bar(page)).toContain('Reachability');
    expect(actionButtons(page)[1]).toBe('SOH Is Running (disabled)');
  });

  it('reports a failed run in the bar, reloads the graph and offers another', async () => {
    axios.get.mockResolvedValue({ data: {} });
    const { page, soh } = await opened();

    await soh('start');
    await soh('progress', { percent: 0.2, phase: 'files', done: 0, total: 3 });
    expect(await soh('error', { error: 'C2 timed out' })).toBe('Run SOH');
    expect(notify.show).toHaveBeenCalledWith(
      'Could not trigger the State of Health update.',
    );
    expect(bar(page)).toContain('C2 timed out');
    expect(toasts()).toEqual([]);
    expect(axios.get.mock.calls.map(([url]) => url)).toEqual([
      'experiments/demo/soh',
    ]);

    // the next run starts afresh
    await soh('start');
    expect(bar(page)).not.toContain('C2 timed out');
  });

  it('offers another run once one is canceled', async () => {
    axios.get.mockResolvedValue({ data: {} });
    const { page, soh } = await opened();

    await soh('start');
    expect(await soh('canceled')).toBe('Run SOH');
    expect(bar(page)).toBeNull();
    expect(notify.show).not.toHaveBeenCalled();
  });

  it('says a run request is on its way until the server answers', async () => {
    let answer;
    axios.post.mockReturnValue(new Promise((resolve) => (answer = resolve)));
    const { page } = await opened();

    await page.findAll('.soh-actions button')[1].trigger('click');
    expect(bar(page)).toContain('Sending run request');
    // a load of the network before the answer keeps the bar
    loaderSpy.options.apply({ started: true, nodes: [], edges: [] });
    await flushPromises();
    expect(bar(page)).toContain('Sending run request');
    answer({});
    await flushPromises();
    expect(bar(page)).not.toContain('Sending');
  });

  it('clears the request bar and shows the error when the server refuses a run', async () => {
    axios.post.mockRejectedValue(new Error('refused'));
    const { page } = await opened();

    await page.findAll('.soh-actions button')[1].trigger('click');
    await flushPromises();
    expect(bar(page)).toBeNull();
    expect(actionButtons(page)[1]).toBe('Run SOH');
    expect(notify.error).toHaveBeenCalledWith(
      expect.objectContaining({ message: 'refused' }),
    );
  });

  // no apps/soh message comes, as for a role that may not trigger the apps
  it('loads the network again at intervals while a run is in progress', async () => {
    vi.useFakeTimers();
    axios.get.mockResolvedValue({ data: {} });
    axios.post.mockResolvedValue({});
    const page = await open();
    const loads = async (ms) => {
      loaderSpy.load.mockClear();
      vi.advanceTimersByTime(ms);
      await flushPromises();
      return loaderSpy.load.mock.calls;
    };
    const apply = async (running) => {
      loaderSpy.options.apply({
        started: true,
        soh_initialized: true,
        soh_running: running,
        nodes: [],
        edges: [],
      });
      await flushPromises();
    };

    await apply(true);
    expect(await loads(SOH_POLL_MS)).toEqual([[{ poll: true }]]);
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    expect(await loads(SOH_POLL_MS)).toEqual([]);
    hidden.mockReturnValue(false);
    await apply(false);
    expect(await loads(2 * SOH_POLL_MS)).toEqual([]);

    // a run that the user asked for, which no message has reported yet
    await page.findAll('.soh-actions button')[1].trigger('click');
    await flushPromises();
    expect(await loads(SOH_POLL_MS)).toHaveLength(1);
    page.unmount();
    expect(await loads(2 * SOH_POLL_MS)).toEqual([]);
  });

  it('reloads the network after a reconnect, until the page closes', async () => {
    axios.get.mockResolvedValue({ data: {} });
    const { page } = await opened();
    for (const reconnected of [...ws.reconnect]) reconnected();
    await flushPromises();
    expect(axios.get.mock.calls.map(([url]) => url)).toEqual([
      'experiments/demo/soh',
    ]);
    page.unmount();
    expect(ws.reconnect).toHaveLength(0);
  });

  // the soh messages of a role that may not trigger the apps
  it('shows a viewer that a run starts, and reloads the graph when it ends', async () => {
    rbac.allowed = denyOnly(['experiments/trigger', 'create']);
    axios.get.mockResolvedValue({ data: {} });
    const { page } = await opened();

    await send('soh', 'other', 'start');
    expect(bar(page)).toBeNull();
    await send('soh', 'demo', 'start');
    expect(bar(page)).not.toBeNull();
    expect(axios.get).not.toHaveBeenCalled();

    await send('soh', 'demo', 'stop');
    expect(bar(page)).toBeNull();
    expect(axios.get.mock.calls.map(([url]) => url)).toEqual([
      'experiments/demo/soh',
    ]);
    expect(notify.show).not.toHaveBeenCalled();
  });

  it('ignores soh messages with a role that gets those of the app', async () => {
    const { page } = await opened();
    await send('soh', 'demo', 'start');
    expect(bar(page)).toBeNull();
    await send('soh', 'demo', 'stop');
    expect(axios.get).not.toHaveBeenCalled();
  });

  it('ignores runs in other experiments', async () => {
    const { page, soh } = await opened();

    await soh('start', undefined, 'other');
    expect(await soh('success', undefined, 'other')).toBe('Run SOH');
    expect(bar(page)).toBeNull();
    expect(axios.get).not.toHaveBeenCalled();
  });
});

describe('the graph drawn', () => {
  it('gives the graph the nodes, the layout and its accessible name', async () => {
    const page = await drawnPage();
    const flow = graph(page);
    const { nodes, edges } = sohFixture();
    expect(flow.props('nodes').map((n) => n.label)).toEqual(
      nodes.map((n) => n.label),
    );
    expect(flow.props('edges')).toHaveLength(edges.length);
    expect(flow.props('running')).toBe(true);
    expect(flow.props('label')).toBe('Topology graph for experiment demo');
    // where the layered layout puts each node
    const { result } = await runLayout('layered', layoutInput(nodes, edges));
    expect(flow.props('layout').positions).toEqual(result.positions);
  });

  it('keeps the layout, and so every position, on a reload with the same nodes', async () => {
    const page = await drawnPage();
    const layout = graph(page).props('layout');

    const again = { started: true, ...sohFixture() };
    again.nodes[0].status = 'notrunning';
    loaderSpy.options.apply(again);
    await flushPromises();
    await vi.waitFor(() =>
      expect(graph(page).props('nodes')[0].status).toBe('notrunning'),
    );
    expect(graph(page).props('layout')).toBe(layout);

    // new nodes are laid out again
    const more = sohFixture();
    more.nodes.push({
      id: 50,
      label: 'new',
      image: 'linux',
      status: 'running',
    });
    loaderSpy.options.apply({ started: true, ...more });
    await vi.waitFor(() =>
      expect(graph(page).props('layout')).not.toBe(layout),
    );
    expect(graph(page).props('layout').positions.has(50)).toBe(true);

    // and so are the same nodes when a VM moves to another VLAN
    const wider = graph(page).props('layout');
    const corp1 = more.nodes.find((n) => n.label === 'corp-1');
    const ot = more.nodes.find((n) => n.label === 'ot');
    loaderSpy.options.apply({
      started: true,
      nodes: more.nodes,
      edges: more.edges.map((e) =>
        e.source === corp1.id ? { ...e, target: ot.id } : e,
      ),
    });
    await vi.waitFor(
      () => expect(graph(page).props('layout')).not.toBe(wider),
      { timeout: 5000 },
    );
  });

  it('names a VLAN box again when a reload renames its VLAN under the same id', async () => {
    const { nodes, edges } = sohFixture();
    const [edge] = edges;
    const [vm, vlan] = [edge.source, edge.target].map((id) =>
      nodes.find((n) => n.id === id),
    );
    const page = await drawnPage(
      { nodes: [vm, vlan], edges: [edge] },
      'groups',
    );
    const names = () =>
      graph(page)
        .props('layout')
        .groups.map((g) => g.label);
    expect(names()).toEqual(['internet']);

    loaderSpy.options.apply({
      started: true,
      nodes: [vm, { ...vlan, label: 'wan' }],
      edges: [edge],
    });
    await vi.waitFor(() => expect(names()).toEqual(['wan']), {
      timeout: 5000,
    });
  });

  it('asks for a new fit when the user picks a layout or a filter, not on a reload', async () => {
    axios.get.mockResolvedValue({ data: {} });
    const page = await drawnPage();
    const first = graph(page).props('fitKey');
    const { nodes, edges } = sohFixture();
    const reload = async (shown) => {
      const { layout } = graph(page).props();
      loaderSpy.options.apply({ started: true, nodes: shown, edges });
      await vi.waitFor(
        () => expect(graph(page).props('layout')).not.toBe(layout),
        { timeout: 5000 },
      );
      return graph(page).props('fitKey');
    };
    expect(await reload(nodes.slice(1))).toBe(first);

    await page.find('input[type="radio"][value="running"]').setValue(true);
    const filtered = await reload(nodes.slice(2));
    expect(filtered).not.toBe(first);

    await layoutButton(page, 'Radial tree').find('input').setValue(true);
    await vi.waitFor(() => expect(page.vm.drawn.layoutId).toBe('radial'), {
      timeout: 5000,
    });
    expect(graph(page).props('fitKey')).not.toBe(filtered);
  });

  it('changes a VM status on the graph from its websocket message, in place', async () => {
    const page = await drawnPage();
    const layout = graph(page).props('layout');
    const status = () =>
      graph(page)
        .props('nodes')
        .find((n) => n.label === 'fw').status;

    await send('experiment/vm', 'demo/fw', 'stop');
    expect(status()).toBe('notrunning');
    await send('experiment/vm', 'demo/fw', 'start');
    expect(status()).toBe('running');
    await send('experiment/vm', 'demo/fw', 'start');
    await send('experiment/vm', 'demo/fw', 'shutdown');
    expect(status()).toBe('notrunning');
    await send('experiment/vm', 'demo/fw', 'delete');
    expect(status()).toBe('notdeploy');
    // another experiment's VM of the same name is not this one
    await send('experiment/vm', 'other/fw', 'start');
    expect(status()).toBe('notdeploy');
    expect(graph(page).props('layout')).toBe(layout);
  });

  it('fits, zooms in and zooms out from the bar', async () => {
    const page = await drawnPage();
    expect(barButtons(page)).toEqual([
      'Zoom in',
      'Zoom out',
      'Fit',
      'Download',
    ]);
    const click = (label) =>
      page
        .findAll('.soh-graph-bar-end button')
        .find((b) => (b.attributes('aria-label') ?? textOf(b)) === label)
        .trigger('click');
    await click('Zoom in');
    await click('Zoom out');
    await click('Fit');
    expect(flowCalls).toEqual([['zoomIn'], ['zoomOut'], ['fit', true]]);
  });

  it('finds a node by name, rings it and goes to it, until Escape', async () => {
    const page = await drawnPage();
    const input = page.find('.soh-find input');
    expect(input.attributes('aria-label')).toBe('Find a node');
    await input.setValue('histo');
    await flushPromises();
    const items = page.findAll('.soh-find .dropdown-item');
    expect(items.map((i) => textOf(i))).toEqual(['historian']);
    await items[0].trigger('click');
    await flushPromises();

    const historian = sohFixture().nodes.find((n) => n.label === 'historian');
    expect(graph(page).props('highlight')).toBe(String(historian.id));
    expect(flowCalls).toEqual([['focusNode', String(historian.id)]]);

    await input.trigger('keydown', { key: 'Escape' });
    expect(graph(page).props('highlight')).toBeNull();

    // VLANs are found too, and say so
    await input.setValue('cor');
    await flushPromises();
    expect(
      page.findAll('.soh-find .dropdown-item').map((i) => textOf(i)),
    ).toEqual([
      'corp (VLAN)',
      'corp-0',
      'corp-1',
      'corp-2',
      'corp-3',
      'corp-4',
      'corp-5',
      'corp-6',
      'corp-7',
      'corp-8',
    ]);
  });

  it('offers the first 50 nodes to find in a graph of more', async () => {
    const nodes = Array.from({ length: 60 }, (_, id) => ({
      id,
      label: `vm-${id}`,
      image: 'linux',
      status: 'running',
    }));
    const page = await drawnPage({ nodes, edges: [] });
    await page.find('.soh-find input').setValue('vm-');
    await flushPromises();
    expect(page.findAll('.soh-find .dropdown-item')).toHaveLength(50);
  });
});

describe('the VM card', () => {
  // the name button of a VM on the graph stand-in
  const nameButton = (page, label) =>
    page.findAll('.flow-stub button').find((b) => b.text() === label);

  async function withCard(label = 'corp-0') {
    axios.get.mockResolvedValue({ data: sohVmDetail({ name: label }) });
    const page = await drawnPage();
    const button = nameButton(page, label);
    button.element.focus();
    await button.trigger('click');
    await vi.waitFor(() =>
      expect(document.querySelector('.soh-vm-card')).not.toBeNull(),
    );
    await flushPromises();
    return { page, button };
  }

  it('opens the card of a VM, and gives focus back to its name on the graph', async () => {
    const { page, button } = await withCard();
    const card = page.find('.soh-vm-card');
    expect(textOf(card.find('h2'))).toBe('corp-0');
    expect(axios.get).toHaveBeenCalledWith(
      'experiments/demo/soh/vms/corp-0',
      expect.anything(),
    );
    // the page's own actions are in the card's foot
    expect(
      card
        .findAll('.soh-vm-card-actions button')
        .map((b) => b.attributes('aria-label')),
    ).toEqual(
      expect.arrayContaining(['Edit notes and labels', 'Customize style']),
    );

    await card.find('.soh-vm-close').trigger('click');
    await flushPromises();
    expect(page.find('.soh-vm-card').exists()).toBe(false);
    expect(document.activeElement).toBe(button.element);
  });

  it('edits the labels of the VM, then reloads the graph and the card', async () => {
    const { page } = await withCard();
    const modal = vi
      .spyOn(page.vm.$buefy.modal, 'open')
      .mockImplementation(() => ({ close() {} }));
    await page
      .find('.soh-vm-card-actions [aria-label="Edit notes and labels"]')
      .trigger('click');
    expect(modal).toHaveBeenCalledTimes(1);
    const [{ component, props, events }] = modal.mock.calls[0];
    expect(component).toBe(VmLabelsModal);
    expect(props).toMatchObject({ vmName: 'corp-0', experiment: 'demo' });

    axios.get.mockClear();
    events.saved();
    await flushPromises();
    expect(axios.get.mock.calls.map(([url]) => url).sort()).toEqual([
      'experiments/demo/soh',
      'experiments/demo/soh/vms/corp-0',
    ]);
  });

  describe('for a VM that the status filter drops from the graph', () => {
    const tags = { site: 'lab', __notes_0: 'keep', __sohStyle: 'fill: #123;' };

    // the card open over a graph without its VM, and the calls that open the
    // labels modal, which replaces every label of the VM
    async function dropped() {
      const { page } = await withCard();
      const { nodes, edges } = sohFixture();
      loaderSpy.options.apply({
        started: true,
        nodes: nodes.filter((n) => n.label !== 'corp-0'),
        edges,
      });
      await flushPromises();
      const modal = vi
        .spyOn(page.vm.$buefy.modal, 'open')
        .mockImplementation(() => ({ close() {} }));
      const edit = () =>
        page
          .find('.soh-vm-card-actions [aria-label="Edit notes and labels"]')
          .trigger('click');
      return { page, modal, edit };
    }

    it('edits the labels that the server has', async () => {
      const { modal, edit } = await dropped();
      axios.get.mockResolvedValue({
        data: sohVmDetail({ name: 'corp-0', tags }),
      });
      await edit();
      await flushPromises();
      expect(modal).toHaveBeenCalledTimes(1);
      expect(modal.mock.calls[0][0].props).toEqual({
        vmName: 'corp-0',
        experiment: 'demo',
        tags,
      });
    });

    it('opens no labels to edit when they cannot be read, or once the card closed', async () => {
      const { page, modal, edit } = await dropped();
      axios.get.mockRejectedValue(new Error('no VM corp-0'));
      await edit();
      await flushPromises();
      expect(notify.error).toHaveBeenCalledWith(
        expect.objectContaining({ message: 'no VM corp-0' }),
      );

      const reads = deferredGets(axios.get);
      await edit();
      await page.find('.soh-vm-close').trigger('click');
      reads[0].resolve({ data: sohVmDetail({ name: 'corp-0', tags }) });
      await flushPromises();
      expect(modal).not.toHaveBeenCalled();
    });
  });

  it('gives focus to Find a node when the name it opened from is gone', async () => {
    const { page, button } = await withCard();
    button.element.remove();
    await page.find('.soh-vm-close').trigger('click');
    await flushPromises();
    expect(document.activeElement).toBe(page.find('.soh-find input').element);
  });

  it('leaves out the label and style actions for a role that may not change the VM', async () => {
    rbac.allowed = denyOnly(['vms', 'patch', 'demo/corp-0']);
    const { page } = await withCard();
    expect(
      page
        .findAll('.soh-vm-card-actions [aria-label]')
        .map((b) => b.attributes('aria-label')),
    ).not.toContain('Customize style');
  });
});

describe('the style modal', () => {
  async function styleOf(label) {
    axios.get.mockResolvedValue({ data: sohVmDetail({ name: label }) });
    const page = await drawnPage();
    const name = page
      .findAll('.flow-stub button')
      .find((b) => b.text() === label);
    await name.trigger('click');
    await vi.waitFor(() =>
      expect(document.querySelector('.soh-style-button')).not.toBeNull(),
    );
    const paint = page.find('.soh-style-button');
    paint.element.focus();
    await paint.trigger('click');
    await flushPromises();
    return { page, paint };
  }

  // the style modal's overrides, its preview's variables and its title
  const modalState = (page) => {
    const modal = page
      .findAll('.modal-card')
      .find((m) => m.find('.soh-style-preview').exists());
    return {
      title: textOf(modal.find('h2')),
      overrides: modal
        .findAll('input[type="checkbox"]')
        .map((c) => c.element.checked),
      preview: modal.find('.soh-style-preview').attributes('style'),
      modal,
    };
  };

  it('opens over the VM card that opened it', async () => {
    const { page } = await styleOf('corp-0');
    const { modal } = modalState(page);
    const card = page.find('.soh-vm-card');
    expect(card.exists()).toBe(true);
    // modals of the same z-index stack in document order
    expect(
      card.element.compareDocumentPosition(modal.element) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it('starts from the card as drawn, and saves the style in the tag format', async () => {
    axios.patch.mockResolvedValue({});
    const { page, paint } = await styleOf('corp-0');
    const { title, overrides, preview, modal } = modalState(page);
    expect(title).toBe('corp-0 Style');
    expect(overrides).toEqual([false, false, false]);
    // the card-shaped preview has the accent of a running VM
    expect(preview).toContain(`--soh-status-accent: ${CARD_ACCENTS.running}`);
    expect(page.vm.styleModal).toMatchObject({
      fill: CARD_ACCENTS.running,
      stroke: CARD_BORDER,
      dash: 'solid',
    });

    // override the stroke style only
    await modal.findAll('input[type="checkbox"]')[2].setValue(true);
    await modal.find('select').setValue('dotted');
    expect(modalState(page).preview).toContain('--soh-border-style: dotted');
    axios.get.mockClear();
    await modal
      .findAll('footer button')
      .find((b) => b.text() === 'Save')
      .trigger('click');
    await flushPromises();
    // the graph and the open card show the new style
    expect(axios.get.mock.calls.map(([url]) => url).sort()).toEqual([
      'experiments/demo/soh',
      'experiments/demo/soh/vms/corp-0',
    ]);
    expect(axios.patch).toHaveBeenCalledWith('experiments/demo/vms/corp-0', {
      tag_update_mode: 'ADD',
      tags: {
        __sohStyle: 'stroke-dasharray: 0 2.094; stroke-linecap: round; ',
      },
    });
    expect(page.vm.styleModal.active).toBe(false);
    expect(document.activeElement).toBe(paint.element);
  });

  it('reads back a saved style, and saves it again unchanged', async () => {
    axios.patch.mockResolvedValue({});
    const { page } = await styleOf('corp-5');
    const { overrides, preview, modal } = modalState(page);
    expect(overrides).toEqual([true, true, true]);
    expect(preview).toContain('--soh-accent: #123456');
    expect(preview).toContain('--soh-border: #abcdef');
    expect(preview).toContain('--soh-border-style: dashed');
    await modal
      .findAll('footer button')
      .find((b) => b.text() === 'Save')
      .trigger('click');
    await flushPromises();
    expect(axios.patch.mock.calls[0][1].tags.__sohStyle).toBe(
      'fill: #123456; stroke: #abcdef; stroke-dasharray: 3 2.236; ',
    );
  });

  it('stays open and shows the error when the save fails', async () => {
    axios.patch.mockRejectedValue(new Error('denied'));
    const { page } = await styleOf('corp-0');
    axios.get.mockClear();
    await modalState(page)
      .modal.findAll('footer button')
      .find((b) => b.text() === 'Save')
      .trigger('click');
    await flushPromises();
    expect(notify.error).toHaveBeenCalledWith(
      expect.objectContaining({ message: 'denied' }),
    );
    expect(page.vm.styleModal.active).toBe(true);
    expect(axios.get).not.toHaveBeenCalled();
  });

  it('gives focus to the card title when its style button is gone', async () => {
    const { page, paint } = await styleOf('corp-0');
    paint.element.remove();
    await modalState(page)
      .modal.findAll('footer button')
      .find((b) => b.text() === 'Close')
      .trigger('click');
    await flushPromises();
    expect(page.vm.styleModal.active).toBe(false);
    expect(document.activeElement).toBe(
      page.find('.soh-vm-card-title').element,
    );
  });
});

describe('downloading the graph', () => {
  // The page with the fixture drawn in the layered layout, and a function
  // that downloads it in a format.
  async function drawn(state = {}) {
    const page = await drawnPage(state);
    const download = async (format) => {
      const item = page
        .findAll('.soh-download-item')
        .find((i) => i.find('b').text() == format);
      await item.trigger('click');
      // the exporters load on first use
      await vi.waitFor(() => expect(saver.saveAs).toHaveBeenCalled());
      return saver.saveAs.mock.calls[0];
    };
    return Object.assign(download, { page });
  }

  // the graph's centers, as the stand-in gives them to the page
  const centersOf = (page) => graph(page).vm.centers();

  it("saves the graph with the experiment's VMs and the positions shown, in dot units", async () => {
    vi.useFakeTimers({
      now: new Date(2026, 8, 30, 12, 0, 0),
      toFake: ['Date'],
    });
    const download = await drawn();
    axios.get.mockResolvedValue({
      data: { vms: [{ name: 'historian', host: 'compute7' }] },
    });

    const [blob, name] = await download('GEXF');
    expect(axios.get).toHaveBeenCalledWith('experiments/demo/vms', undefined);
    expect(name).toBe('demo-soh-layered-20260930-120000.gexf');
    const xml = await blob.text();
    expect(xml).toContain('experiment demo: 19 VMs and 4 VLANs');
    expect(xml).toContain('<attvalue for="host" value="compute7"/>');
    // where the graph shows each node, divided by DOT_SCALE, with Gephi's y
    // axis up
    const round = (v) => Math.round(v * 100) / 100;
    for (const [id, { x, y }] of centersOf(download.page)) {
      expect(xml).toMatch(
        new RegExp(
          `<node id="${id}"(?:(?!</node>)[^])*<viz:position x="${round(x / DOT_SCALE)}" y="${round(-y / DOT_SCALE)}" z="0"/>`,
        ),
      );
    }
  });

  it('saves it without VM details the user may not read', async () => {
    const download = await drawn();
    axios.get.mockRejectedValue(new Error('forbidden'));

    const [blob] = await download('GEXF');
    expect(await blob.text()).toContain(
      'VM details (host, addresses, CPUs, memory, disk) not available',
    );
  });

  it('saves an SVG of every card, titled with the experiment, the filter, the layout and the time', async () => {
    const now = new Date(2026, 8, 30, 12, 0, 0);
    vi.useFakeTimers({ now, toFake: ['Date'] });
    // the OS and VLAN icons the export embeds
    const fetch = vi.fn(async (url) => new Response(new Blob([url])));
    vi.stubGlobal('fetch', fetch);
    axios.get.mockImplementation(async (url) => ({
      data: url.endsWith('/vlans')
        ? { experiment: { aliases: [{ alias: 'corp', live: 101 }] } }
        : {},
    }));
    const download = await drawn();
    await download.page
      .find('input[type="radio"][value="running"]')
      .setValue(true);
    expect(axios.get).toHaveBeenCalledWith(
      'experiments/demo/soh?statusFilter=running',
      expect.anything(),
    );
    // the server sends only the nodes the filter shows
    const shown = sohFixture().nodes.filter(
      (n) => n.status === 'running' || n.image === 'switch',
    );
    loaderSpy.options.apply({ started: true, ...sohFixture(), nodes: shown });
    await vi.waitFor(() =>
      expect(graph(download.page).props('nodes')).toHaveLength(shown.length),
    );

    const [blob, name] = await download('SVG');
    expect(notify.error).not.toHaveBeenCalled();
    expect(name).toBe('demo-soh-layered-20260930-120000.svg');
    expect(blob.type).toBe('image/svg+xml;charset=utf-8');
    const svg = await blob.text();
    expect(svg).toContain('>State of Health: demo<');
    expect(svg).toContain(
      `>6 VMs · 4 VLANs · filter: Running · layout: Layered · ${now.toLocaleString()}<`,
    );
    // a card for each VM shown, and each icon once, as data
    expect(svg.match(/<g class="soh-card">/g)).toHaveLength(6);
    for (const vm of shown.filter((n) => n.image !== 'switch')) {
      expect(svg).toContain(`>${vm.label}<`);
    }
    expect(svg.match(/<image id="soh-icon-/g)).toHaveLength(
      new Set(fetch.mock.calls.map(([url]) => url)).size,
    );
    expect(svg).not.toContain('/src/assets/imgs/');
    expect(svg).not.toContain('foreignObject');
    // the VLAN ID on its pill, and the lines inside a block drawn faintly
    expect(svg).toContain('>VLAN 101<');
    expect(svg).toContain('stroke-opacity="0.2"');
    expect(svg).toContain('stroke-opacity="0.6"');
  });

  it('saves no file and shows the error for a format it does not know', async () => {
    const download = await drawn();
    await download.page.vm.download('gif');

    expect(notify.error).toHaveBeenCalledWith(
      expect.objectContaining({ message: 'unknown download format gif' }),
    );
    expect(saver.saveAs).not.toHaveBeenCalled();
    expect(download.page.vm.exporting).toBe(false);
  });

  it.each([
    ['PNG', 'png', 'image/png', undefined],
    ['JPEG', 'jpg', 'image/jpeg', 0.92],
  ])(
    'saves a %s of the same titled image, on a canvas with no transparent area',
    async (format, ext, type, quality) => {
      vi.useFakeTimers({
        now: new Date(2026, 8, 30, 12, 0, 0),
        toFake: ['Date'],
      });
      vi.stubGlobal(
        'fetch',
        vi.fn(async () => new Response(new Blob(['icon']))),
      );
      const download = await drawn();
      // happy-dom has no canvas: one that records the drawing and the encoding
      const steps = [];
      const canvas = {
        getContext: () => ({
          set fillStyle(v) {
            steps.push(['fill', v]);
          },
          fillRect: (...a) => steps.push(['fillRect', ...a]),
          drawImage: (img) => steps.push(['image', img.src]),
        }),
        toBlob: (done, as, q) => {
          steps.push(['encode', as, q]);
          done(new Blob(['image'], { type: as }));
        },
      };
      const create = document.createElement.bind(document);
      vi.spyOn(document, 'createElement').mockImplementation((tag, ...rest) =>
        tag === 'canvas' ? canvas : create(tag, ...rest),
      );
      vi.stubGlobal(
        'Image',
        class {
          decode() {
            return Promise.resolve();
          }
        },
      );

      const [blob, name] = await download(format);
      expect(notify.error).not.toHaveBeenCalled();
      expect(name).toBe(`demo-soh-layered-20260930-120000.${ext}`);
      expect(blob.type).toBe(type);
      const [fill, rect, image, encode] = steps;
      document.createElement.mockRestore();
      expect(fill).toEqual(['fill', '#333']);
      expect(rect).toEqual(['fillRect', 0, 0, canvas.width, canvas.height]);
      // the image is the composed SVG with its title, at twice its size
      const svg = decodeURIComponent(image[1].split(',').slice(1).join(','));
      expect(svg).toContain('>State of Health: demo<');
      expect(svg).toContain('<g class="soh-card">');
      const width = Number(/<svg [^>]*width="(\d+)"/.exec(svg)[1]);
      expect(canvas.width).toBe(2 * width);
      expect(encode).toEqual(['encode', type, quality]);
    },
  );

  it('saves a draw.io file with the positions shown, in dot units', async () => {
    vi.useFakeTimers({
      now: new Date(2026, 8, 30, 12, 0, 0),
      toFake: ['Date'],
    });

    const download = await drawn();
    const [blob, name] = await download('draw.io');
    expect(name).toBe('demo-soh-layered-20260930-120000.drawio');
    expect(blob.type).toBe('application/vnd.jgraph.mxfile');
    const doc = new DOMParser().parseFromString(
      await blob.text(),
      'application/xml',
    );
    expect(doc.querySelector('diagram').getAttribute('name')).toBe(
      'State of Health: demo',
    );
    // where the graph shows each node, at draw.io's scale of the dot units
    const { nodes, edges } = sohFixture();
    const centers = centersOf(download.page);
    const cells = [...doc.querySelectorAll('UserObject')];
    expect(cells).toHaveLength(nodes.length);
    for (const n of nodes) {
      const geo = cells
        .find((c) => c.getAttribute('label') === n.label)
        .querySelector('mxGeometry');
      const { x, y } = centers.get(n.id);
      const center = (at, size) =>
        Number(geo.getAttribute(at)) + Number(geo.getAttribute(size)) / 2;
      expect(center('x', 'width')).toBeCloseTo(
        (x / DOT_SCALE) * DRAWIO_SCALE,
        1,
      );
      expect(center('y', 'height')).toBeCloseTo(
        (y / DOT_SCALE) * DRAWIO_SCALE,
        1,
      );
    }
    expect(doc.querySelectorAll('mxCell[edge="1"]')).toHaveLength(edges.length);
  });

  it('saves a Mermaid flowchart of the nodes and edges shown', async () => {
    vi.useFakeTimers({
      now: new Date(2026, 8, 30, 12, 0, 0),
      toFake: ['Date'],
    });

    const download = await drawn();
    const [blob, name] = await download('Mermaid');
    expect(name).toBe('demo-soh-layered-20260930-120000.mmd');
    expect(blob.type).toBe('text/plain;charset=utf-8');
    const text = await blob.text();
    const { nodes, edges } = sohFixture();
    expect(text.split('\n')[1]).toBe('flowchart TB');
    expect(text).toContain('experiment demo: 19 VMs and 4 VLANs');
    expect(text).toContain('layout: Layered');
    expect(text.match(/^ {2}n\d+\W+"/gm)).toHaveLength(nodes.length);
    expect(text.match(/ --- /g)).toHaveLength(edges.length);
  });
});

describe('the layout drawn', () => {
  it('draws Force instead of VLAN groups for a graph too big for it, saying why once', async () => {
    localStorage.setItem(LAYOUT_STORAGE_KEY, 'groups');
    const page = await open();

    // two loads of the graph, one notice
    for (let i = 0; i < 2; i++) {
      loaderSpy.options.apply({ started: true, nodes: big, edges: [] });
      await flushPromises();
    }
    const notice =
      'VLAN groups is off above 300 nodes (this graph has 301): it would ' +
      'take many seconds to compute. Showing Force.';
    expect(toasts()).toEqual([{ text: notice, type: 'is-warning' }]);
    await vi.waitFor(() => expect(graph(page)).not.toBeNull(), {
      timeout: 5000,
    });
    expect(layoutHint(page)).not.toBe('Computing layout…');
    // the bar shows the layout drawn, and why
    expect(chosenLayout(page)).toBe('Force');
    expect(layoutNote(page)).toBe('VLAN groups is off above 300 nodes.');
    expect(localStorage.getItem(LAYOUT_STORAGE_KEY)).toBe('groups');
  });

  it('draws VLAN groups by default, and Force without a notice for a graph too big for it', async () => {
    const small = await open({ nodes: sohFixture().nodes });
    expect(layoutButtons(small).find((b) => b.chosen).label).toBe(
      'VLAN groups',
    );
    expect(layoutHint(small)).toBe('Hosts boxed by VLAN (cola.js, default)');
    expect(layoutNote(small)).toBeUndefined();

    const page = await open();
    loaderSpy.options.apply({ started: true, nodes: big, edges: [] });
    await vi.waitFor(() => expect(graph(page)).not.toBeNull(), {
      timeout: 5000,
    });
    expect(toasts()).toEqual([]);
    expect(chosenLayout(page)).toBe('Force');
    expect(layoutHint(page)).toBe('Computed spring layout');
    expect(layoutNote(page)).toBe('VLAN groups is off above 300 nodes.');
    // viewing the page picks nothing
    expect(localStorage.getItem(LAYOUT_STORAGE_KEY)).toBeNull();
  });

  // the page from modules loaded afresh, whose layout id fails to load with err
  async function failingLayout(id, err) {
    vi.resetModules();
    const { LAYOUTS } = await import('@/utils/soh/layouts.js');
    vi.spyOn(
      LAYOUTS.find((l) => l.id === id),
      'load',
    ).mockRejectedValue(err);
    const { default: fresh } = await import('@/views/StateOfHealth.vue');
    const { nodes, edges } = sohFixture();
    return open({ nodes, edges, loaded: true }, fresh);
  }

  // Main bug: an open tab could not load page files after a server update.
  it('offers a reload when a layout file is gone after a server update', async () => {
    const page = await failingLayout(
      'elk',
      new TypeError(
        'Failed to fetch dynamically imported module: https://h/igor/bb-8/phenix/assets/elk-1a2b.js',
      ),
    );
    await layoutButton(page, 'ELK layered').find('input').setValue(true);
    await vi.waitFor(() => expect(page.find('.soh-stale').exists()).toBe(true));

    expect(page.find('.soh-stale').text()).toContain(UPDATED_MESSAGE);
    expect(page.find('.soh-stale').attributes('role')).toBe('alert');
    expect(notify.error).not.toHaveBeenCalled();
    // the graph uses Force, and the user's pick is kept for the next visit
    expect(layoutButtons(page).find((b) => b.chosen).label).toBe('Force');
    expect(localStorage.getItem(LAYOUT_STORAGE_KEY)).toBe('elk');

    const reload = vi
      .spyOn(window.location, 'reload')
      .mockImplementation(() => {});
    await page.find('.soh-stale button').trigger('click');
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it('reports another layout failure and falls back to Force', async () => {
    const page = await failingLayout('radial', new Error('no core router'));
    await layoutButton(page, 'Radial tree').find('input').setValue(true);
    await vi.waitFor(() => expect(notify.error).toHaveBeenCalled());

    expect(notify.error.mock.calls[0][0].message).toBe(
      'The Radial tree layout failed, so the graph uses the Force layout: no core router',
    );
    expect(page.find('.soh-stale').exists()).toBe(false);
    expect(layoutButtons(page).find((b) => b.chosen).label).toBe('Force');
    // the next visit does not fail the same way again
    expect(localStorage.getItem(LAYOUT_STORAGE_KEY)).toBeNull();
  });

  // The page from modules loaded afresh, with the fixture drawn in Force and
  // a Radial tree layout that computes until the test answers it.
  async function slowRadial() {
    vi.resetModules();
    const { LAYOUTS } = await import('@/utils/soh/layouts.js');
    let answer;
    const compute = vi.fn(() => new Promise((resolve) => (answer = resolve)));
    vi.spyOn(
      LAYOUTS.find((l) => l.id === 'radial'),
      'load',
    ).mockResolvedValue({ kind: 'static', compute });
    const { default: fresh } = await import('@/views/StateOfHealth.vue');
    localStorage.setItem(LAYOUT_STORAGE_KEY, 'force');
    const page = await open(undefined, fresh);
    loaderSpy.options.apply({ started: true, ...sohFixture() });
    await vi.waitFor(() => expect(page.vm.drawn?.layoutId).toBe('force'));
    const pick = (label) =>
      layoutButton(page, label).find('input').setValue(true);
    return { page, compute, pick, answer: (result) => answer(result) };
  }

  it('drops a layout that ends after a newer one is drawn', async () => {
    const { page, compute, pick, answer } = await slowRadial();
    await pick('Radial tree');
    await vi.waitFor(() => expect(compute).toHaveBeenCalledTimes(1));
    expect(layoutHint(page)).toBe('Computing layout…');

    await pick('Layered');
    await vi.waitFor(() => expect(page.vm.drawn.layoutId).toBe('layered'));
    const layered = graph(page).props('layout');
    answer({ positions: new Map() });
    await flushPromises();
    expect(page.vm.drawn.layoutId).toBe('layered');
    expect(graph(page).props('layout')).toBe(layered);
    expect(page.vm.layoutBusy).toBe(false);
    expect(layoutHint(page)).toBe('Top-down tiers (dagre)');
  });

  it('computes no layout that a newer pick replaces before it starts', async () => {
    const { page, compute, pick } = await slowRadial();
    await pick('Radial tree');
    await pick('Layered');
    await vi.waitFor(() => expect(page.vm.drawn.layoutId).toBe('layered'));
    await flushPromises();
    expect(compute).not.toHaveBeenCalled();
    expect(page.vm.layoutBusy).toBe(false);
  });

  it('stops computing when the layout drawn is picked again during another', async () => {
    const { page, compute, pick } = await slowRadial();
    const force = page.vm.drawn.layout;
    await pick('Radial tree');
    await vi.waitFor(() => expect(compute).toHaveBeenCalledTimes(1));
    expect(page.vm.layoutBusy).toBe(true);

    await pick('Force');
    await flushPromises();
    expect(page.vm.layoutBusy).toBe(false);
    expect(layoutHint(page)).toBe('Computed spring layout');
    expect(graph(page).props('layout')).toBe(force);
    expect(barButtons(page)).toContain('Fit');
  });

  // The page from modules loaded afresh, and the layout libraries it has
  // loaded, in order: none has loaded yet, whichever tests ran before.
  async function freshPage(state) {
    vi.resetModules();
    const libraries = [];
    for (const [name, path] of [
      ['dagre', '@dagrejs/dagre'],
      ['webcola', 'webcola/dist/src/layout'],
      ['elkjs', 'elkjs/lib/elk.bundled.js'],
    ]) {
      // registering a mock again drops the copy an earlier test loaded
      vi.doMock(path, async (original) => {
        libraries.push(name);
        return original();
      });
    }
    const { default: fresh } = await import('@/views/StateOfHealth.vue');
    return { page: await open(state, fresh), libraries };
  }

  it("loads each layout's library only once that layout is picked", async () => {
    // a VM and its VLAN: the libraries load no faster for a bigger graph
    const { nodes, edges } = sohFixture();
    const [edge] = edges;
    const pair = nodes.filter((n) => [edge.source, edge.target].includes(n.id));
    // the last one picked before, so that picking each one changes it
    localStorage.setItem(LAYOUT_STORAGE_KEY, 'elk');
    const { page, libraries } = await freshPage({
      nodes: pair,
      edges: [edge],
      loaded: true,
    });

    // none with the page
    expect(libraries).toEqual([]);
    for (const [layout, loaded] of [
      ['Force', []],
      ['Radial tree', []],
      ['Layered', ['dagre']],
      ['VLAN groups', ['dagre', 'webcola']],
      ['ELK layered', ['dagre', 'webcola', 'elkjs']],
    ]) {
      await layoutButton(page, layout).find('input').setValue(true);
      await vi.waitFor(() =>
        expect(layoutHint(page)).not.toBe('Computing layout…'),
      );
      await flushPromises();
      expect(libraries, layout).toEqual(loaded);
    }
    // and each layout ran without falling back to Force
    expect(notify.error.mock.calls.map(([e]) => e.message)).toEqual([]);
    expect(layoutButtons(page).find((b) => b.chosen).label).toBe('ELK layered');
    expect(toasts()).toEqual([]);
  });
});

describe('the status filter kept for each user', () => {
  const { nodes, edges } = sohFixture();
  // a new user, whose page loads an empty network
  const user = (username) => {
    resetMocks({ store: { token: 't', features: [], role: null, username } });
    axios.get.mockResolvedValue({ data: {} });
  };

  // the value of the filter shown as picked
  const pickedFilter = (page) =>
    page
      .findAll('.soh-filter input[type="radio"]')
      .filter((input) => input.element.checked)
      .map((input) => input.attributes('value'));

  // the URL of the page's next load of the network
  async function nextLoad() {
    axios.get.mockClear();
    await loaderSpy.options.fetch(new AbortController().signal);
    return axios.get.mock.calls.map(([url]) => url);
  }

  async function pick(page, filter) {
    await page.find(`input[type="radio"][value="${filter}"]`).setValue(true);
    await flushPromises();
  }

  beforeEach(() => user('alice'));

  it('opens with the filter the user left, and All clears it', async () => {
    const first = await open({ nodes, edges });
    await pick(first, 'notboot');
    first.unmount();

    const again = await open({ nodes, edges });
    expect(pickedFilter(again)).toEqual(['notboot']);
    expect(await nextLoad()).toEqual([
      'experiments/demo/soh?statusFilter=notboot',
    ]);

    await pick(again, 'all');
    again.unmount();
    const cleared = await open({ nodes, edges });
    expect(pickedFilter(cleared)).toEqual(['all']);
    expect(await nextLoad()).toEqual(['experiments/demo/soh']);
  });

  it('shows another user every VM, and keeps the filter of the first', async () => {
    const first = await open({ nodes, edges });
    await pick(first, 'running');
    first.unmount();

    user('bob');
    const other = await open({ nodes, edges });
    expect(pickedFilter(other)).toEqual(['all']);
    expect(await nextLoad()).toEqual(['experiments/demo/soh']);
    other.unmount();

    user('alice');
    expect(pickedFilter(await open({ nodes, edges }))).toEqual(['running']);
  });

  it('ignores a saved filter that the page does not have', async () => {
    localStorage.setItem(
      'phenix.view.soh-graph.alice',
      JSON.stringify({ version: 1, state: { filter: 'bogus' } }),
    );
    const page = await open({ nodes, edges });
    expect(pickedFilter(page)).toEqual(['all']);
    expect(await nextLoad()).toEqual(['experiments/demo/soh']);
  });
});

describe('the node display kept for each user', () => {
  const KEY = 'phenix.view.soh-graph.alice';

  // the node display buttons: the label of each, and whether it is chosen
  const modeButtons = (page) =>
    page.findAll('.soh-mode-seg .control').map((c) => ({
      label: c.attributes('aria-label'),
      chosen: c.find('label').classes('is-selected'),
    }));
  const chosenMode = (page) => modeButtons(page).find((b) => b.chosen)?.label;

  async function pickMode(page, label) {
    await page
      .find(`.soh-mode-seg [aria-label="${label}"] input`)
      .setValue(true);
    await flushPromises();
  }

  // the page drawn in the layered layout, once its graph has this mode
  async function drawnIn(mode) {
    const page = await drawnPage();
    if (mode === 'simple') {
      await pickMode(page, 'Simple');
      await vi.waitFor(() => expect(graph(page).props('mode')).toBe('simple'));
    }
    return page;
  }

  beforeEach(() => {
    resetMocks({
      store: { token: 't', features: [], role: null, username: 'alice' },
    });
  });

  it('offers Simple and Detailed beside the layouts, Detailed first chosen', async () => {
    const page = await drawnPage();
    expect(page.find('#soh-mode-caption').text()).toBe('Nodes');
    expect(page.find('.soh-mode-seg').attributes('aria-labelledby')).toBe(
      'soh-mode-caption',
    );
    expect(page.find('.soh-mode-seg').attributes('role')).toBe('radiogroup');
    expect(modeButtons(page)).toEqual([
      { label: 'Simple', chosen: false },
      { label: 'Detailed', chosen: true },
    ]);
    expect(graph(page).props('mode')).toBe('detailed');
    // each choice says what it draws
    expect(
      page
        .findAll('.soh-mode-seg .b-tooltip')
        .map((t) => t.find('.tooltip-content').text()),
    ).toEqual([
      'Round nodes with a label',
      'Cards with state, health, and checks',
    ]);
  });

  it('lays the graph out again for the Simple boxes, and back for the cards', async () => {
    const page = await drawnPage();
    const cards = graph(page).props('layout');
    const { nodes, edges } = sohFixture();

    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    await pickMode(page, 'Simple');
    // until the new layout is drawn, the legend matches the cards
    expect(graph(page).props('mode')).toBe('detailed');
    expect(page.find('.soh-legend').classes()).not.toContain('is-simple');
    vi.runOnlyPendingTimers();
    vi.useRealTimers();
    await vi.waitFor(() => expect(graph(page).props('mode')).toBe('simple'));
    expect(chosenMode(page)).toBe('Simple');
    const small = graph(page).props('layout');
    expect(small).not.toBe(cards);
    const { result } = await runLayout(
      'layered',
      layoutInput(nodes, edges, 'simple'),
    );
    expect(small.positions).toEqual(result.positions);
    // the legend draws each state as a Simple node does
    expect(page.find('.soh-legend').classes()).toContain('is-simple');

    await pickMode(page, 'Detailed');
    await vi.waitFor(() => expect(graph(page).props('mode')).toBe('detailed'));
    const back = await runLayout('layered', layoutInput(nodes, edges));
    expect(graph(page).props('layout').positions).toEqual(
      back.result.positions,
    );
    expect(page.find('.soh-legend').classes()).not.toContain('is-simple');
  });

  it('keeps the Simple layout on a reload with the same nodes', async () => {
    const page = await drawnIn('simple');
    const layout = graph(page).props('layout');
    loaderSpy.options.apply({ started: true, ...sohFixture() });
    await flushPromises();
    expect(graph(page).props('layout')).toBe(layout);
    expect(graph(page).props('mode')).toBe('simple');
  });

  it('opens with the display the user left, for every experiment', async () => {
    const first = await drawnPage();
    await pickMode(first, 'Simple');
    first.unmount();
    expect(JSON.parse(localStorage.getItem(KEY)).state).toEqual({
      nodes: 'simple',
    });

    const again = await drawnPage();
    expect(chosenMode(again)).toBe('Simple');
    expect(graph(again).props('mode')).toBe('simple');

    // Detailed is the default, which the browser does not keep
    await pickMode(again, 'Detailed');
    again.unmount();
    expect(localStorage.getItem(KEY)).toBeNull();
  });

  it('shows another user the cards, and keeps the display of the first', async () => {
    const first = await drawnPage();
    await pickMode(first, 'Simple');
    first.unmount();

    resetMocks({
      store: { token: 't', features: [], role: null, username: 'bob' },
    });
    const other = await drawnPage();
    expect(chosenMode(other)).toBe('Detailed');
    expect(graph(other).props('mode')).toBe('detailed');
    other.unmount();
    expect(localStorage.getItem(KEY)).not.toBeNull();
  });

  it('ignores a saved display that the page does not have', async () => {
    localStorage.setItem(
      KEY,
      JSON.stringify({ version: 1, state: { nodes: 'round' } }),
    );
    const page = await drawnPage();
    expect(chosenMode(page)).toBe('Detailed');
    expect(graph(page).props('mode')).toBe('detailed');
  });

  it('previews a custom style as the round node that Simple draws', async () => {
    axios.get.mockResolvedValue({ data: sohVmDetail({ name: 'corp-5' }) });
    const page = await drawnIn('simple');
    await page
      .findAll('.flow-stub button')
      .find((b) => b.text() === 'corp-5')
      .trigger('click');
    await vi.waitFor(() =>
      expect(document.querySelector('.soh-style-button')).not.toBeNull(),
    );
    await page.find('.soh-style-button').trigger('click');
    await flushPromises();
    const modal = page
      .findAll('.modal-card')
      .find((m) => m.find('.soh-style-preview').exists());
    const preview = () => modal.find('.soh-style-preview');
    expect(preview().classes()).toContain('is-simple');
    expect(preview().find('.soh-style-preview-circle').exists()).toBe(true);
    expect(preview().attributes('style')).toContain(
      '--soh-simple-fill: #123456',
    );
    expect(preview().attributes('style')).toContain(
      '--soh-simple-stroke: #abcdef',
    );
    expect(preview().attributes('style')).toContain(
      '--soh-simple-dash: dashed',
    );
    expect(preview().attributes('style')).not.toContain('--soh-accent');

    // without the fill override, the status color fills the circle
    await modal.findAll('input[type="checkbox"]')[0].setValue(false);
    expect(preview().attributes('style')).toContain(
      `--soh-simple-fill: ${CARD_ACCENTS.running}`,
    );
  });

  it('holds the toggle when no node matches the filter', async () => {
    const page = await open({ nodes: [], loaded: true });
    expect(
      page
        .findAll('.soh-mode-seg .control label')
        .map((l) => l.classes('is-disabled')),
    ).toEqual([true, true]);
  });

  describe('downloads of the Simple display', () => {
    async function download(page, format) {
      const item = page
        .findAll('.soh-download-item')
        .find((i) => i.find('b').text() == format);
      await item.trigger('click');
      await vi.waitFor(() => expect(saver.saveAs).toHaveBeenCalled());
      return saver.saveAs.mock.calls[0];
    }

    it('saves an SVG of a circle and a name for each node', async () => {
      vi.stubGlobal(
        'fetch',
        vi.fn(async (url) => new Response(new Blob([url]))),
      );
      const page = await drawnIn('simple');
      const [blob] = await download(page, 'SVG');
      expect(notify.error).not.toHaveBeenCalled();
      const svg = await blob.text();
      const { nodes } = sohFixture();
      const vms = nodes.filter((n) => n.image !== 'switch');
      expect(svg.match(/<g class="soh-simple">/g)).toHaveLength(vms.length);
      expect(svg.match(/<g class="soh-simple-vlan">/g)).toHaveLength(
        nodes.length - vms.length,
      );
      expect(svg).not.toContain('<g class="soh-card">');
      expect(svg).toContain('>State of Health: demo<');
    });

    it('saves a GEXF file with the positions shown, in dot units', async () => {
      axios.get.mockResolvedValue({ data: { vms: [] } });
      const page = await drawnIn('simple');
      const [blob] = await download(page, 'GEXF');
      const xml = await blob.text();
      const round = (v) => Math.round(v * 100) / 100;
      const scale = DOT_SCALES.simple;
      for (const [id, { x, y }] of graph(page).vm.centers()) {
        expect(xml).toMatch(
          new RegExp(
            `<node id="${id}"(?:(?!</node>)[^])*<viz:position x="${round(x / scale)}" y="${round(-y / scale)}" z="0"/>`,
          ),
        );
      }
    });

    it('saves a draw.io file with the positions shown, in dot units', async () => {
      const page = await drawnIn('simple');
      const [blob] = await download(page, 'draw.io');
      const doc = new DOMParser().parseFromString(
        await blob.text(),
        'application/xml',
      );
      const centers = graph(page).vm.centers();
      const cells = [...doc.querySelectorAll('UserObject')];
      // the corp hosts are a box and a gap apart, as 42 old dot units
      const { nodes } = sohFixture();
      const xOf = (label) => {
        const geo = cells
          .find((c) => c.getAttribute('label') === label)
          .querySelector('mxGeometry');
        return (
          Number(geo.getAttribute('x')) + Number(geo.getAttribute('width')) / 2
        );
      };
      const [a, b] = ['corp-0', 'corp-1'].map((l) =>
        nodes.find((n) => n.label === l),
      );
      expect(centers.get(b.id).x - centers.get(a.id).x).toBeCloseTo(
        NODE_BOXES.simple.vm.width + 24,
        6,
      );
      expect(xOf('corp-1') - xOf('corp-0')).toBeCloseTo(42 * DRAWIO_SCALE, 1);
    });

    it('saves the same Mermaid flowchart as the cards', async () => {
      const page = await drawnIn('simple');
      const [simple] = await download(page, 'Mermaid');
      saver.saveAs.mockClear();
      await pickMode(page, 'Detailed');
      await vi.waitFor(() =>
        expect(graph(page).props('mode')).toBe('detailed'),
      );
      const [cards] = await download(page, 'Mermaid');
      // the same but for the time of the export
      const untimed = async (blob) =>
        (await blob.text()).replace(/Exported [^ ]+\.$/m, 'Exported');
      expect(await untimed(simple)).toBe(await untimed(cards));
      expect(await untimed(simple)).toContain('layout: Layered');
    });
  });
});
