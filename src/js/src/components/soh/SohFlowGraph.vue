<!--
  The State of Health graph on Vue Flow: a card for each VM, a pill for each
  VLAN, or a round node for each in the Simple display, the group boxes and
  the lines, at the centers of a layout. The page gives the nodes and the
  layout; this component draws them and keeps the positions that the user
  drags. Fit works from the model, not from measured nodes, so it also works
  when a big graph renders only the nodes in view.

  Keyboard: each card's name button, or each Simple node, is a Tab stop that
  opens the VM's card. Vue Flow's own keyboard handling is off and its
  wrappers take no focus, so a node is not a control inside a control.
-->
<template>
  <div
    ref="root"
    class="soh-flow"
    :class="{ 'is-relayout': relayout }"
    role="group"
    :aria-label="label">
    <VueFlow
      id="soh-graph"
      :node-types="nodeTypes"
      :edge-types="edgeTypes"
      :min-zoom="0.05"
      :max-zoom="2"
      :nodes-connectable="false"
      :elements-selectable="false"
      :nodes-focusable="false"
      :edges-focusable="false"
      :disable-keyboard-a11y="true"
      :zoom-on-double-click="false"
      :delete-key-code="null"
      :only-render-visible-elements="virtualized"
      @pane-ready="onPaneReady"
      @move="onMove"
      @move-end="onMoveEnd"
      @node-click="onNodeClick"
      @node-drag="onNodeDrag"
      @node-drag-stop="onNodeDragStop" />
  </div>
</template>

<script setup>
  import {
    computed,
    defineAsyncComponent,
    markRaw,
    nextTick,
    onBeforeUnmount,
    provide,
    ref,
    watch,
  } from 'vue';
  import { VueFlow, useVueFlow } from '@vue-flow/core';

  import '@vue-flow/core/dist/style.css';
  import '@vue-flow/core/dist/theme-default.css';

  import SohFlowEdge from './SohFlowEdge.vue';
  import SohFlowNode from './SohFlowNode.vue';
  import SohGroupNode from './SohGroupNode.vue';
  import SohVlanNode from './SohVlanNode.vue';
  import {
    SOH_OPEN,
    VIRTUALIZE_ABOVE,
    centersOf,
    groupNodes,
    modelBounds,
    toFlowEdges,
    toFlowNodes,
  } from '@/utils/soh/flowModel.js';

  const props = defineProps({
    // the nodes and edges of GET /experiments/{name}/soh
    nodes: { type: Array, default: () => [] },
    edges: { type: Array, default: () => [] },
    // {positions, groups, faintEdges} of a layout, or null
    layout: { type: Object, default: null },
    running: { type: Boolean, default: false },
    // the VLAN ID of each alias in lower case, or null
    vlanIds: { type: Object, default: null },
    // the id of the node to ring, or null
    highlight: { type: String, default: null },
    // the accessible name of the graph
    label: { type: String, default: '' },
    // how the nodes are drawn: 'detailed' or 'simple' (NODE_MODES)
    mode: { type: String, default: 'detailed' },
    // what the user chose to see: a new layout with a new value fits the
    // view again, also after the user zoomed
    fitKey: { type: String, default: '' },
  });

  const emit = defineEmits(['open', 'moved']);

  defineExpose({ fit, zoomIn, zoomOut, focusNode, centers });

  const RELAYOUT_MS = 650;
  const FIT_MS = 400;
  // how many animation frames focusNode waits for a card to render
  const FOCUS_FRAMES = 8;

  // the Simple display loads only when it is drawn
  const SohSimpleNode = markRaw(
    defineAsyncComponent(() => import('./SohSimpleNode.vue')),
  );
  const nodeTypes = {
    sohVm: markRaw(SohFlowNode),
    sohVlan: markRaw(SohVlanNode),
    sohSimpleVm: SohSimpleNode,
    sohSimpleVlan: SohSimpleNode,
    sohGroup: markRaw(SohGroupNode),
  };
  const edgeTypes = { sohLine: markRaw(SohFlowEdge) };

  const flow = useVueFlow('soh-graph');
  const root = ref(null);
  const relayout = ref(false);
  const virtualized = computed(() => props.nodes.length > VIRTUALIZE_ABOVE);

  // the user zoomed or panned since the last fit: a reload that gives a new
  // layout keeps the view
  let userMoved = false;
  // a fit asked for before the viewport could do it
  let pendingFit = null;
  // the view that the last fit gave
  let fittedView = null;
  // set by a drag, so the click that ends it does not open a card
  let dragged = false;
  let relayoutTimer = null;

  provide(SOH_OPEN, (node, opener) => emit('open', node, opener));

  const reducedMotion = () =>
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  // the centers drawn now: where the layout put each node, or where the
  // user dragged it
  function centers() {
    return centersOf(flow.nodes.value);
  }

  // The node data, at these centers, and the group boxes around them.
  function draw(at) {
    const options = {
      running: props.running,
      highlight: props.highlight,
      vlanIds: props.vlanIds,
      mode: props.mode,
    };
    flow.setNodes([
      ...groupNodes(
        props.layout?.groups,
        at,
        props.nodes,
        props.vlanIds,
        props.mode,
      ),
      ...toFlowNodes(props.nodes, at, options),
    ]);
    syncPositions(flow.nodes.value);
  }

  // Vue Flow moves the drawn place of a node only while it renders it, and a
  // big graph renders only the nodes in view: the rest move here, so their
  // lines and whether they are in view follow the new place.
  function syncPositions(nodes) {
    for (const n of nodes) {
      const at = n.computedPosition;
      if (at?.x !== n.position.x || at?.y !== n.position.y) {
        n.computedPosition = { z: at?.z ?? 0, ...n.position };
      }
    }
  }

  async function fit(animate = false) {
    const bounds = modelBounds(
      centers(),
      props.nodes,
      props.layout?.groups,
      props.mode,
    );
    if (!bounds) return false;
    if (!flow.viewportHelper.value.viewportInitialized) {
      pendingFit = animate;
      return false;
    }
    userMoved = false;
    const duration = animate && !reducedMotion() ? FIT_MS : 0;
    const done = await flow.fitBounds(bounds, { padding: 0.08, duration });
    fittedView = { ...flow.viewport.value };
    return done;
  }

  function zoomIn() {
    return flow.zoomIn({ duration: reducedMotion() ? 0 : 200 });
  }

  function zoomOut() {
    return flow.zoomOut({ duration: reducedMotion() ? 0 : 200 });
  }

  // the name button of a card, or the button of a Simple node, with this
  // id, while it is rendered
  const nameButton = (id) => {
    const at = `.vue-flow__node[data-id="${CSS.escape(String(id))}"]`;
    return (
      root.value?.querySelector(
        `${at} .soh-flow-node-name, ${at} .soh-simple-node-button`,
      ) ?? null
    );
  };

  const nextFrame = () =>
    new Promise((resolve) => requestAnimationFrame(() => resolve()));

  // Centers the view on a node, at zoom 1 or more, and focuses its name
  // button once it renders (a Simple node can take a moment to load).
  // Resolves to the button, or null for a VLAN.
  async function focusNode(id) {
    const c = centers().get(Number(id));
    if (!c) return null;
    const zoom = Math.max(1, flow.viewport.value.zoom);
    await flow.setCenter(c.x, c.y, {
      zoom,
      duration: reducedMotion() ? 0 : FIT_MS,
    });
    await nextTick();
    for (let i = 0; i <= FOCUS_FRAMES; i++) {
      const button = nameButton(id);
      if (button) {
        button.focus();
        return button;
      }
      if (i < FOCUS_FRAMES) await nextFrame();
    }
    return null;
  }

  function onPaneReady() {
    if (pendingFit === null) return;
    const animate = pendingFit;
    pendingFit = null;
    fit(animate);
  }

  // A fit also sends move, but has no source event. The move-end of a wheel
  // zoom comes too late: a new layout can come before it.
  function onMove({ event }) {
    if (event.sourceEvent) userMoved = true;
  }

  // only a zoom or pan by the user sends move-end
  function onMoveEnd() {
    emit('moved');
  }

  function onNodeClick({ node }) {
    if (dragged || !['sohVm', 'sohSimpleVm'].includes(node.type)) return;
    emit('open', node.data.node, nameButton(node.id));
  }

  // the group boxes that hold a node, by the node's id
  const groupsOf = computed(() => {
    const map = new Map();
    for (const g of props.layout?.groups ?? []) {
      for (const m of g.members ?? []) {
        if (!map.has(m)) map.set(m, []);
        map.get(m).push(g);
      }
    }
    return map;
  });

  // a drag moves the boxes of the groups that hold the dragged nodes
  function onNodeDrag({ nodes }) {
    dragged = true;
    const moved = new Set();
    for (const n of nodes ?? []) {
      for (const g of groupsOf.value.get(Number(n.id)) ?? []) moved.add(g);
    }
    if (!moved.size) return;
    const boxes = groupNodes(
      [...moved],
      centers(),
      props.nodes,
      props.vlanIds,
      props.mode,
    );
    for (const box of boxes) {
      flow.updateNode(box.id, { position: box.position, style: box.style });
    }
    syncPositions(boxes.map((box) => flow.findNode(box.id)).filter(Boolean));
  }

  function onNodeDragStop() {
    emit('moved');
    // the click that ends the drag comes after this
    setTimeout(() => {
      dragged = false;
    }, 0);
  }

  // Moves the nodes to their new places with a transition.
  function startRelayout() {
    if (reducedMotion()) return;
    relayout.value = true;
    clearTimeout(relayoutTimer);
    relayoutTimer = setTimeout(() => {
      relayout.value = false;
    }, RELAYOUT_MS);
  }

  // A new layout draws the nodes at its centers, moves them there when the
  // graph was drawn before, and fits the view. New node data with the same
  // layout (state, results, tags, highlight) keeps every node where it is.
  watch(
    () => [
      props.layout,
      props.fitKey,
      props.mode,
      props.nodes,
      props.edges,
      props.running,
      props.highlight,
      props.vlanIds,
    ],
    ([layout, fitKey], before) => {
      if (!layout) {
        flow.setNodes([]);
        flow.setEdges([]);
        return;
      }
      const newLayout = layout !== before?.[0];
      if (newLayout && fitKey !== before?.[1]) userMoved = false;
      const moves =
        newLayout && Boolean(before?.[0]) && flow.nodes.value.length > 0;
      if (moves) startRelayout();
      draw(
        newLayout
          ? layout.positions
          : new Map([...layout.positions, ...centers()]),
      );
      flow.setEdges(toFlowEdges(props.edges, layout.faintEdges, props.nodes));
      if (newLayout && !userMoved) nextTick(() => fit(moves));
    },
    { immediate: true },
  );

  // A new size of the graph fits it again, unless the view moved since the
  // last fit: the page around the graph can settle after the first fit.
  watch(
    () => [flow.dimensions.value.width, flow.dimensions.value.height],
    () => {
      const view = flow.viewport.value;
      const fitted =
        fittedView &&
        ['x', 'y', 'zoom'].every((k) => view[k] === fittedView[k]);
      if (props.layout && fitted) fit();
    },
  );

  onBeforeUnmount(() => {
    clearTimeout(relayoutTimer);
  });
</script>

<style scoped>
  .soh-flow {
    width: 100%;
    height: 100%;
  }

  .soh-flow :deep(.vue-flow__edge-path) {
    stroke: #9a9a9a;
    stroke-width: 1.5;
  }

  .soh-flow :deep(.vue-flow__edge.soh-edge--faint) {
    opacity: 0.2;
  }

  /* a Simple node's tip shows over the nodes drawn after it */
  .soh-flow :deep(.vue-flow__node-sohSimpleVm:hover),
  .soh-flow :deep(.vue-flow__node-sohSimpleVm:focus-within) {
    z-index: 1000 !important;
  }

  /* the blank room of a Simple box takes no pointer, as the pane under it */
  .soh-flow :deep(.vue-flow__node-sohSimpleVm),
  .soh-flow :deep(.vue-flow__node-sohSimpleVlan) {
    pointer-events: none !important;
  }

  .soh-flow.is-relayout :deep(.vue-flow__node) {
    transition: transform 650ms ease-in-out;
  }

  /* Chromium also moves the lines with the cards */
  .soh-flow.is-relayout :deep(.vue-flow__edge-path) {
    transition: d 650ms ease-in-out;
  }

  @media (prefers-reduced-motion: reduce) {
    .soh-flow.is-relayout :deep(.vue-flow__node),
    .soh-flow.is-relayout :deep(.vue-flow__edge-path) {
      transition: none;
    }
  }
</style>
