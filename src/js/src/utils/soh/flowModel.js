// The State of Health graph as Vue Flow nodes and edges: a card for each VM, a
// pill for each VLAN, or a round node for each in the Simple display, and a
// box for each VLAN group, placed at the centers a layout gives. Pure:
// SohFlowGraph.vue draws what these return.
import {
  CARD_BACKGROUND,
  CARD_BORDER,
  DEFAULT_NODE_MODE,
  GROUPS_MAX_NODES,
  NODE_BOX,
  SOH_ERROR_COLOR,
  VLAN_COLOR,
  boundsOf,
  cardAccent,
  isVlan,
  nodeBox,
  parseNodeStyle,
  SOH_STYLE_LABEL_KEY,
} from './graph.js';
import { healthOf, kindTally, totalTally, vmStateInfo } from './vmHealth.js';

// Below this zoom a card shows only its icon, name, status and failing badge.
// Simple nodes do not change with the zoom.
export const COMPACT_ZOOM = 0.55;

// Above this many nodes the graph renders only the nodes in view.
export const VIRTUALIZE_ABOVE = GROUPS_MAX_NODES;

// The provide/inject key of the function that opens a VM's card.
export const SOH_OPEN = Symbol('sohOpen');

// Room around the member boxes of a group box.
const GROUP_PADDING = 16;

// Vue Flow spreads these over its node and edge wrappers: undefined removes
// its role description, and a line is hidden from screen readers.
const NODE_ATTRIBUTES = Object.freeze({ 'aria-roledescription': undefined });
const EDGE_ATTRIBUTES = Object.freeze({
  'aria-hidden': 'true',
  'aria-roledescription': undefined,
});

// What a node is drawn as: 'vm', 'router', 'firewall' or 'vlan'.
export function nodeKind(node) {
  if (isVlan(node)) return 'vlan';
  const image = String(node?.image ?? '').toLowerCase();
  return image === 'router' || image === 'firewall' ? image : 'vm';
}

const OS_ICONS = ['linux', 'centos', 'rhel', 'windows'];

// The key of the icon a node shows, or null for an OS the graph has no icon
// for.
export function osIconKey(node) {
  const kind = nodeKind(node);
  if (kind !== 'vm') return kind;
  const image = String(node?.image ?? '').toLowerCase();
  return OS_ICONS.includes(image) ? image : null;
}

// The center of every box that has one, and the middle of those for the
// rest, so a node the layout left out is still drawn.
function centerOf(centers, id, fallback) {
  const p = centers.get(id);
  return Number.isFinite(p?.x) && Number.isFinite(p?.y) ? p : fallback;
}

function middleOf(centers) {
  const b = boundsOf(centers.values());
  return b ? { x: (b.x0 + b.x1) / 2, y: (b.y0 + b.y1) / 2 } : { x: 0, y: 0 };
}

// The CSS variables of a VM's custom style tag, or {} for none.
export function cardStyle(node) {
  if (isVlan(node)) return {};
  const { fill, stroke, dash } = parseNodeStyle(
    node?.tags?.[SOH_STYLE_LABEL_KEY],
  );
  return {
    ...(fill && { '--soh-accent': fill }),
    ...(stroke && { '--soh-border': stroke }),
    ...(dash && { '--soh-border-style': dash }),
  };
}

// How a Simple node is drawn: the circle's fill, its edge color, width and
// style, whether its checks fail, the icon key, and whether the circle shows
// the icon. As the old graph: the status color, or the custom fill, fills
// the circle; with no status color, as while the experiment is stopped, the
// circle shows the image. An orange edge marks failing checks.
export function simpleLook(node, running) {
  const icon = osIconKey(node);
  if (isVlan(node)) {
    return {
      fill: CARD_BACKGROUND,
      stroke: VLAN_COLOR,
      strokeWidth: 2,
      dash: 'solid',
      failing: false,
      icon,
      showIcon: true,
    };
  }
  const custom = parseNodeStyle(node?.tags?.[SOH_STYLE_LABEL_KEY]);
  const fill = custom.fill ?? cardAccent(node?.status, running);
  const failing = Boolean(node?.soh?.errors);
  return {
    fill: fill ?? CARD_BACKGROUND,
    stroke: failing ? SOH_ERROR_COLOR : (custom.stroke ?? CARD_BORDER),
    strokeWidth: failing ? 3 : 2,
    dash: failing ? 'solid' : (custom.dash ?? 'solid'),
    failing,
    icon,
    showIcon: fill == null,
  };
}

// The values the style modal starts from when a VM has no custom style.
export function cardDefaults(node, running) {
  return {
    fill: cardAccent(node?.status, running) ?? CARD_BORDER,
    stroke: CARD_BORDER,
    dash: 'solid',
  };
}

const FLOW_TYPES = {
  detailed: { vm: 'sohVm', vlan: 'sohVlan' },
  simple: { vm: 'sohSimpleVm', vlan: 'sohSimpleVlan' },
};

// The Vue Flow nodes of the VMs and VLANs, each box centered on its layout
// center, as cards and pills or, in the 'simple' mode, round nodes. vlanIds
// gives the VLAN ID of each alias in lower case.
export function toFlowNodes(
  nodes,
  centers,
  {
    running = false,
    highlight = null,
    vlanIds = null,
    mode = DEFAULT_NODE_MODE,
  } = {},
) {
  const middle = middleOf(centers);
  const simple = mode === 'simple';
  const types = FLOW_TYPES[simple ? 'simple' : 'detailed'];
  return (nodes ?? []).map((node) => {
    const box = nodeBox(node, mode);
    const kind = nodeKind(node);
    const c = centerOf(centers, node.id, middle);
    const id = String(node.id);
    const vlanId =
      kind === 'vlan'
        ? (vlanIds?.[String(node.label).toLowerCase()] ?? null)
        : null;
    return {
      id,
      type: kind === 'vlan' ? types.vlan : types.vm,
      position: { x: c.x - box.width / 2, y: c.y - box.height / 2 },
      data: {
        node,
        kind,
        box,
        style: cardStyle(node),
        running,
        highlighted: highlight != null && String(highlight) === id,
        vlanId,
        ...(simple && { look: simpleLook(node, running) }),
      },
      draggable: true,
      selectable: false,
      focusable: false,
      connectable: false,
      domAttributes: { ...NODE_ATTRIBUTES },
    };
  });
}

// The Vue Flow edges between the nodes given, center to center. A faint
// edge links a host packed in a VLAN block, which the block already shows.
export function toFlowEdges(edges, faintEdges, nodes) {
  const ids = new Set((nodes ?? []).map((n) => n.id));
  const faint = faintEdges ?? new Set();
  return (edges ?? [])
    .filter((e) => ids.has(e.source) && ids.has(e.target))
    .map((e) => ({
      id: `e${e.id}`,
      source: String(e.source),
      target: String(e.target),
      type: 'sohLine',
      class: faint.has(e.id) ? 'soh-edge soh-edge--faint' : 'soh-edge',
      ariaLabel: null,
      focusable: false,
      selectable: false,
      domAttributes: { ...EDGE_ATTRIBUTES },
    }));
}

// The box of a layout group: its member boxes and padding, as {x0, y0, x1,
// y1}, or null when no member has a center.
function groupBox(group, centers, boxes) {
  const corners = [];
  for (const id of group.members ?? []) {
    const c = centers.get(id);
    const box = boxes.get(id);
    if (!box || !Number.isFinite(c?.x) || !Number.isFinite(c?.y)) continue;
    corners.push(
      { x: c.x - box.width / 2, y: c.y - box.height / 2 },
      { x: c.x + box.width / 2, y: c.y + box.height / 2 },
    );
  }
  return boundsOf(corners, (group.padding ?? 0) + GROUP_PADDING);
}

const boxesByNode = (nodes, mode) =>
  new Map((nodes ?? []).map((n) => [n.id, nodeBox(n, mode)]));

// The box {group, x0, y0, x1, y1} of each layout group that has a member
// with a center, around the member boxes of the mode drawn.
export function groupBoxes(groups, centers, nodes, mode = DEFAULT_NODE_MODE) {
  const boxes = boxesByNode(nodes, mode);
  return (groups ?? []).flatMap((group) => {
    const b = groupBox(group, centers, boxes);
    return b ? [{ group, ...b }] : [];
  });
}

// The Vue Flow nodes of the group boxes a layout gives, behind the cards.
// A group with a label is a VLAN; vlanIds gives its ID by alias.
export function groupNodes(
  groups,
  centers,
  nodes,
  vlanIds = null,
  mode = DEFAULT_NODE_MODE,
) {
  const boxes = groupBoxes(groups, centers, nodes, mode);
  return boxes.map(({ group, x0, y0, x1, y1 }) => {
    const label = group.label ?? null;
    return {
      id: `group-${group.id}`,
      type: 'sohGroup',
      position: { x: x0, y: y0 },
      style: {
        width: `${x1 - x0}px`,
        height: `${y1 - y0}px`,
        pointerEvents: 'none',
      },
      zIndex: -1,
      data: {
        label,
        members: [...(group.members ?? [])],
        vlanId:
          label == null
            ? null
            : (vlanIds?.[String(label).toLowerCase()] ?? null),
      },
      draggable: false,
      selectable: false,
      focusable: false,
      connectable: false,
      domAttributes: { ...NODE_ATTRIBUTES },
    };
  });
}

// Map(node id -> center) of the cards and pills of flow nodes: the inverse
// of toFlowNodes. Group boxes are left out.
export function centersOf(flowNodes) {
  const centers = new Map();
  for (const n of flowNodes ?? []) {
    if (n.type === 'sohGroup' || !n.data?.box) continue;
    centers.set(Number(n.id), {
      x: n.position.x + n.data.box.width / 2,
      y: n.position.y + n.data.box.height / 2,
    });
  }
  return centers;
}

// The box {x, y, width, height} that holds every node box of the mode drawn
// and every group box, or null when nothing has a center.
export function modelBounds(centers, nodes, groups, mode = DEFAULT_NODE_MODE) {
  const boxes = boxesByNode(nodes, mode);
  const corners = [];
  for (const [id, c] of centers) {
    const box = boxes.get(id);
    if (!box || !Number.isFinite(c?.x) || !Number.isFinite(c?.y)) continue;
    corners.push(
      { x: c.x - box.width / 2, y: c.y - box.height / 2 },
      { x: c.x + box.width / 2, y: c.y + box.height / 2 },
    );
  }
  for (const b of groupBoxes(groups, centers, nodes, mode)) {
    corners.push({ x: b.x0, y: b.y0 }, { x: b.x1, y: b.y1 });
  }
  const b = boundsOf(corners);
  return b && { x: b.x0, y: b.y0, width: b.x1 - b.x0, height: b.y1 - b.y0 };
}

// The state a card says: the VM's status while the experiment runs, else
// Experiment stopped, except for an external VM, which keeps its accent.
export function cardState(node, running) {
  const status = String(node?.status ?? '').toLowerCase();
  if (running || status === 'external') return vmStateInfo(status);
  return vmStateInfo('stopped');
}

// The health a card says, from the VM's results: {key, label, icon, spoken},
// key 'failing', 'passing' or 'none'; spoken is the phrase in its name.
export function cardHealth(node) {
  const health = healthOf({ soh: node?.soh ?? null });
  const { failing } = totalTally(node?.soh);
  const spoken = {
    failing: `${failing} failing ${failing === 1 ? 'check' : 'checks'}`,
    passing: 'all checks passing',
  };
  if (health.key in spoken) return { ...health, spoken: spoken[health.key] };
  return {
    key: 'none',
    label: 'No results',
    icon: 'question-circle',
    spoken: 'no results',
  };
}

// The accessible name of a VM's card or Simple node: its name, its state and
// its health, and what it opens.
export function nodeName(node, running) {
  return (
    `${node?.label}, ${cardState(node, running).label}, ` +
    `${cardHealth(node).spoken}. Open State of Health details`
  );
}

// The chip row of a card: its width inside the padding and the thickest
// border, and an estimate of each chip from its 11 px text, its padding and
// the gap after it, and the warning icon of a failing chip.
const CHIP_ROW = NODE_BOX.vm.width - 20;
const CHIP_CHAR = 6.2;
const CHIP_PAD = 11;
const CHIP_ICON = 13;

export const chipText = (kind) => `${kind.short} ${kind.passing}/${kind.total}`;

const chipWidth = (text, failing) =>
  CHIP_PAD + [...text].length * CHIP_CHAR + (failing ? CHIP_ICON : 0);

// The chips of a VM's check kinds (kindTally): the failing kinds first, then
// the others, each in display order. When they do not all fit in room px,
// the row ends with a '+N' chip for the N kinds in hidden.
export function cardChips(soh, room = CHIP_ROW) {
  const tally = kindTally(soh);
  const kinds = [
    ...tally.filter((k) => k.failing > 0),
    ...tally.filter((k) => k.failing === 0),
  ];
  const widths = kinds.map((k) => chipWidth(chipText(k), k.failing > 0));
  // the last chip has no gap after it
  const fits = (sum) => sum - (CHIP_PAD - 8) <= room;
  if (fits(widths.reduce((a, b) => a + b, 0))) {
    return { shown: kinds, hidden: [] };
  }
  let used = 0;
  let count = 0;
  while (count < kinds.length) {
    const more = chipWidth(`+${kinds.length - count - 1}`, false);
    if (!fits(used + widths[count] + more)) break;
    used += widths[count];
    count += 1;
  }
  return { shown: kinds.slice(0, count), hidden: kinds.slice(count) };
}
