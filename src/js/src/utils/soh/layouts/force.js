// The fallback State of Health layout: a d3 force layout computed once, not a
// live simulation. Linked nodes pull together, all nodes push apart, and no
// two boxes overlap. It ticks in short batches and gives the page back the
// event loop between them, so a big graph does not freeze the page. Nodes
// with no links sit in rows under the rest, not pushed far away.
import {
  forceCenter,
  forceCollide,
  forceLink,
  forceManyBody,
  forceSimulation,
} from 'd3';

import { boxScale } from '../graph.js';

export const kind = 'static';

const TICKS = 300;
// ticks with only the collision force, after the others, to part boxes that
// still overlap
const SETTLE_TICKS = 60;
const BATCH_MS = 12;
const BUDGET_MS = 3000;
// the room between two nodes with no links, in their rows
const LONE_GAP = 24;

const yieldToPage = () => new Promise((resolve) => setTimeout(resolve, 0));

// Runs ticks of the simulation in batches of about batchMs, until it has run
// count ticks or the time is past deadline.
async function tickFor(sim, count, { batchMs, deadline, now }) {
  let done = 0;
  while (done < count && now() < deadline) {
    const end = Math.min(now() + batchMs, deadline);
    do {
      sim.tick();
      done += 1;
    } while (done < count && now() < end);
    if (done < count) await yieldToPage();
  }
}

// Puts the nodes with no links in centered rows under the linked nodes, each
// row as wide as the linked nodes or one node, with a box and a gap between
// two centers.
function placeLone(lone, linked, box) {
  let [x0, x1, y1] = [Infinity, -Infinity, -Infinity];
  for (const n of linked) {
    x0 = Math.min(x0, n.x);
    x1 = Math.max(x1, n.x);
    y1 = Math.max(y1, n.y);
  }
  const step = { x: box.width + LONE_GAP, y: box.height + LONE_GAP };
  const cols = Math.max(1, Math.floor((x1 - x0) / step.x) + 1);
  lone.forEach((n, i) => {
    const row = Math.floor(i / cols);
    const inRow = Math.min(cols, lone.length - row * cols);
    n.x = (x0 + x1) / 2 + ((i % cols) - (inRow - 1) / 2) * step.x;
    n.y = y1 + (row + 1) * step.y;
  });
}

// The positions of the nodes, the same for the same graph and tick count:
// d3 starts the nodes on a phyllotaxis spiral and uses a seeded random
// source. options are for tests: ticks, batchMs, budgetMs and now.
export async function compute(
  graph,
  {
    ticks = TICKS,
    batchMs = BATCH_MS,
    budgetMs = BUDGET_MS,
    now = () => performance.now(),
  } = {},
) {
  const all = graph.nodes.map((n) => ({
    id: n.id,
    r: Math.hypot(n.width, n.height) / 2 + 8,
  }));
  const ids = new Set(all.map((n) => n.id));
  const links = graph.edges
    .filter((e) => ids.has(e.source) && ids.has(e.target))
    .map((e) => ({ source: e.source, target: e.target }));
  // without any link, the simulation spreads all nodes
  const ends = new Set(links.flatMap((l) => [l.source, l.target]));
  const nodes = ends.size ? all.filter((n) => ends.has(n.id)) : all;
  const lone = ends.size ? all.filter((n) => !ends.has(n.id)) : [];

  // smaller boxes, as Simple nodes, pull closer and push less
  const scale = boxScale(graph);
  const collide = forceCollide((d) => d.r).iterations(2);
  const sim = forceSimulation(nodes)
    .force(
      'link',
      forceLink(links)
        .id((d) => d.id)
        .distance(240 * scale),
    )
    .force('charge', forceManyBody().strength(-1200 * scale))
    .force('collide', collide)
    .force('center', forceCenter(0, 0))
    .stop();

  const deadline = now() + budgetMs;
  const timing = { batchMs, deadline, now };
  await tickFor(sim, ticks, timing);
  // the rest of the budget parts what the other forces left overlapping
  sim
    .force('link', null)
    .force('charge', null)
    .force('center', null)
    .velocityDecay(0.6);
  collide.iterations(4);
  await tickFor(sim, SETTLE_TICKS, { ...timing, deadline: Infinity });
  if (lone.length) {
    const box = {
      width: Math.max(...graph.nodes.map((n) => n.width)),
      height: Math.max(...graph.nodes.map((n) => n.height)),
    };
    placeLone(lone, nodes, box);
  }

  return {
    positions: new Map(all.map((n) => [n.id, { x: n.x, y: n.y }])),
  };
}
