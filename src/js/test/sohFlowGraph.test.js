// When the State of Health graph (components/soh/SohFlowGraph.vue) fits its
// view. Vue Flow is a stand-in that records each fit: happy-dom has no layout.
import { flushPromises } from '@vue/test-utils';
import { beforeEach, expect, it, vi } from 'vitest';

const flow = vi.hoisted(() => ({}));
vi.mock('@vue-flow/core', async (importOriginal) => {
  const { ref } = await import('vue');
  Object.assign(flow, {
    nodes: ref([]),
    dimensions: ref({ width: 800, height: 600 }),
    viewport: ref({ x: 0, y: 0, zoom: 1 }),
    viewportHelper: ref({ viewportInitialized: true }),
    setNodes: (nodes) => (flow.nodes.value = nodes),
    setEdges: () => {},
    fitBounds: vi.fn(async () => true),
  });
  return {
    ...(await importOriginal()),
    VueFlow: { name: 'VueFlow', emits: ['move'], render: () => null },
    useVueFlow: () => flow,
  };
});

import SohFlowGraph from '@/components/soh/SohFlowGraph.vue';
import { mountComponent } from './helpers/mount.js';

const nodes = () => [{ id: 1, label: 'web', image: 'linux', tags: {} }];
const layout = (x) => ({ positions: new Map([[1, { x, y: 0 }]]) });

// The graph, fitted at first, and the count of fits after it gets new props.
async function drawn() {
  const graph = await mountComponent(SohFlowGraph, {
    props: { nodes: nodes(), edges: [], layout: layout(0), fitKey: 'force' },
  });
  await flushPromises();
  expect(flow.fitBounds).toHaveBeenCalledTimes(1);
  const fits = async (props) => {
    flow.fitBounds.mockClear();
    await graph.setProps(props);
    await flushPromises();
    return flow.fitBounds.mock.calls.length;
  };
  // a move with no source event comes from a fit or a zoom button
  const zoom = (sourceEvent = new Event('wheel')) =>
    graph
      .findComponent({ name: 'VueFlow' })
      .vm.$emit('move', { event: { sourceEvent } });
  return { graph, fits, zoom };
}

beforeEach(() => flow.fitBounds.mockClear());

it('keeps the view of a user who zoomed until the user picks what the graph shows', async () => {
  const { fits, zoom } = await drawn();
  zoom(null);
  expect(await fits({ layout: layout(10) })).toBe(1);

  zoom();
  expect(await fits({ nodes: nodes() })).toBe(0);
  expect(await fits({ layout: layout(20) })).toBe(0);
  expect(await fits({ layout: layout(30), fitKey: 'layered' })).toBe(1);
  expect(await fits({ layout: layout(40) })).toBe(1);

  // a pick that keeps the layout, as a filter that shows the same VMs
  zoom();
  expect(await fits({ nodes: nodes(), fitKey: 'layered running' })).toBe(0);
  expect(await fits({ layout: layout(50) })).toBe(0);
});

it('fits new layouts again once the user clicks Fit after a zoom', async () => {
  const { graph, fits, zoom } = await drawn();
  zoom();
  expect(await fits({ layout: layout(10) })).toBe(0);
  await graph.vm.fit(true);
  expect(await fits({ layout: layout(20) })).toBe(1);
});
