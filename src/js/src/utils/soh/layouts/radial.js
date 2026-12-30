// Radial tree: a breadth-first spanning tree from the graph center (the most
// central router), laid out with d3.tree and bent onto rings, so each ring is
// one hop further from the core. Extra links of multi-homed hosts are drawn
// as chords. The rings are far enough apart for the boxes, and wide enough
// that neighbors on a ring do not touch.
import { stratify, tree } from 'd3';

import { NODE_BOX, adjacency, bfs, boxScale, chooseRoot } from '../graph.js';

export const kind = 'static';

// the distance between rings, as a multiple of the tallest box
const RING_FACTOR = 2.4;
// the least room between neighbors on a ring, past the widest card; smaller
// boxes, as Simple nodes, get less (boxScale)
const RING_GAP = 24;

// The ring distance at which neighbors on every ring are at least `apart`
// from center to center: ring k has radius k * ring, and two neighbors
// `gap` radians apart are 2 r sin(gap / 2) apart.
function ringFor(rings, base, apart) {
  let ring = base;
  for (const [k, angles] of rings) {
    if (k < 1 || angles.length < 2) continue;
    const sorted = [...angles].sort((a, b) => a - b);
    let gap = 2 * Math.PI - (sorted.at(-1) - sorted[0]);
    for (let i = 1; i < sorted.length; i++) {
      gap = Math.min(gap, sorted[i] - sorted[i - 1]);
    }
    if (gap <= 0) continue;
    ring = Math.max(
      ring,
      apart / (2 * k * Math.sin(Math.min(gap, Math.PI) / 2)),
    );
  }
  return ring;
}

export function compute(graph) {
  const positions = new Map();
  if (!graph.nodes.length) return { positions };

  const adj = adjacency(graph);
  const byId = new Map(graph.nodes.map((n) => [n.id, n]));
  const root = chooseRoot(graph, adj);
  const { parent } = bfs(adj, root);
  // each component the root does not reach is a tree from its first node,
  // hung off the root so it gets a ring of its own instead of the center
  for (const n of graph.nodes) {
    if (parent.has(n.id)) continue;
    for (const [k, v] of bfs(adj, n.id).parent) parent.set(k, v ?? root);
  }

  // the real root hangs off a virtual one
  const rows = [{ id: '__root', parent: null }];
  for (const n of graph.nodes) {
    const p = parent.get(n.id);
    rows.push({ id: String(n.id), parent: p === null ? '__root' : String(p) });
  }
  const h = stratify()
    .id((d) => d.id)
    .parentId((d) => d.parent)(rows);

  // leaves before subtrees so hosts spread evenly, then by label
  h.sort(
    (a, b) =>
      a.height - b.height ||
      String(byId.get(Number(a.id))?.label ?? '').localeCompare(
        String(byId.get(Number(b.id))?.label ?? ''),
      ),
  );

  // the angle of each node; its ring is its depth under the real root
  tree()
    .size([2 * Math.PI, 1])
    .separation(
      (a, b) => (a.parent === b.parent ? 1 : 2) / Math.max(1, a.depth),
    )(h);

  // d3.tree puts the first and last leaves at 0 and 2 pi, the same angle:
  // a gap about one leaf wide keeps them apart
  const wrap = 1 - 1 / Math.max(2, h.leaves().length);
  const angle = (d) => d.x * wrap;
  const rings = new Map();
  for (const d of h.descendants()) {
    if (d.id === '__root') continue;
    const k = d.depth - 1;
    if (!rings.has(k)) rings.set(k, []);
    rings.get(k).push(angle(d));
  }
  // the rings are spaced for the boxes of the mode drawn
  const vm = (graph.boxes ?? NODE_BOX).vm;
  const ring = ringFor(
    rings,
    RING_FACTOR * vm.height,
    vm.width + RING_GAP * boxScale(graph),
  );

  for (const d of h.descendants()) {
    if (d.id === '__root') continue;
    const r = (d.depth - 1) * ring;
    const a = angle(d) - Math.PI / 2;
    positions.set(Number(d.id), { x: r * Math.cos(a), y: r * Math.sin(a) });
  }
  return { positions };
}
