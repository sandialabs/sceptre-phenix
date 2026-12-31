// draw.io (diagrams.net) export of the State of Health graph: one page,
// uncompressed, with the nodes where the graph shows them, the colors it
// draws, and the status and failed SOH checks of each VM as its tooltip.
import { failureText, nodeType, summarizeSoh } from './gexf.js';
import {
  displayColor,
  SOH_ERROR_COLOR,
  STATUS_LABELS,
  VLAN_COLOR,
} from './graph.js';
import { xmlAttrs } from './xml.js';

export const DRAWIO_MIME = 'application/vnd.jgraph.mxfile';

// draw.io units per graph unit: the graph draws 10-unit nodes with 6-unit text
export const DRAWIO_SCALE = 3;

const ROOT_ID = '0';
const LAYER_ID = '1';

const SHAPES = {
  vm: { style: 'ellipse', size: 30 },
  router: { style: 'rhombus', size: 36 },
  firewall: {
    style: 'shape=hexagon;perimeter=hexagonPerimeter2;size=0.25',
    size: 36,
  },
  vlan: { style: 'rounded=1', size: 24 },
};

const round = (v) => Math.round(v * 100) / 100;

// What the cell's tooltip says: the VM's status and what its SOH checks found.
function tooltip(n, type) {
  if (type === 'vlan') return 'VLAN segment';
  const lines = [`Status: ${STATUS_LABELS[n.status] ?? n.status ?? 'unknown'}`];
  if (n.soh) {
    const s = summarizeSoh(n.soh);
    if (s.failed) {
      lines.push(`Failed SOH checks (${s.failed}): ${failureText(s.failures)}`);
    } else if (n.soh.errors) {
      lines.push('SOH errors');
    } else {
      lines.push('SOH checks passed');
    }
  }
  return lines.join('\n');
}

function style(n, type, running) {
  const errors = type !== 'vlan' && Boolean(n.soh?.errors);
  return [
    SHAPES[type].style,
    'whiteSpace=wrap',
    `fillColor=${displayColor(n, running)}`,
    `strokeColor=${errors ? SOH_ERROR_COLOR : '#333333'}`,
    `strokeWidth=${errors ? 3 : 1}`,
    'verticalLabelPosition=bottom',
    'verticalAlign=top',
    'fontColor=#1b2330',
    'fontSize=11',
  ].join(';');
}

// Builds the draw.io file. positions maps node id to the {x, y} center the
// graph shows; a node without one goes in a row under the others.
export function buildDrawio({
  experiment,
  nodes = [],
  edges = [],
  positions = new Map(),
  running = false,
}) {
  const ids = new Map(nodes.map((n, i) => [n.id, `n${i}`]));
  const placed = (p) => p && Number.isFinite(p.x) && Number.isFinite(p.y);
  let bottom = 0;
  for (const n of nodes) {
    const p = positions.get(n.id);
    if (placed(p)) bottom = Math.max(bottom, p.y * DRAWIO_SCALE);
  }
  let spare = 0;

  const cells = [];
  for (const n of nodes) {
    const type = nodeType(n);
    const { size } = SHAPES[type];
    const p = positions.get(n.id);
    const [cx, cy] = placed(p)
      ? [p.x * DRAWIO_SCALE, p.y * DRAWIO_SCALE]
      : [spare++ * 2 * SHAPES.vm.size, bottom + 4 * SHAPES.vm.size];
    cells.push(
      `        <UserObject${xmlAttrs({
        id: ids.get(n.id),
        label: String(n.label ?? n.id),
        tooltip: tooltip(n, type),
      })}>`,
      `          <mxCell${xmlAttrs({ style: style(n, type, running), vertex: '1', parent: LAYER_ID })}>`,
      `            <mxGeometry${xmlAttrs({
        x: String(round(cx - size / 2)),
        y: String(round(cy - size / 2)),
        width: String(size),
        height: String(size),
        as: 'geometry',
      })}/>`,
      '          </mxCell>',
      '        </UserObject>',
    );
  }
  edges.forEach((e, i) => {
    if (!ids.has(e.source) || !ids.has(e.target)) return;
    cells.push(
      `        <mxCell${xmlAttrs({
        id: `e${i}`,
        style: `endArrow=none;strokeColor=${VLAN_COLOR}`,
        edge: '1',
        parent: LAYER_ID,
        source: ids.get(e.source),
        target: ids.get(e.target),
      })}>`,
      '          <mxGeometry relative="1" as="geometry"/>',
      '        </mxCell>',
    );
  });

  return (
    [
      '<mxfile host="phenix" type="device">',
      `  <diagram${xmlAttrs({ id: 'soh', name: `State of Health: ${experiment}` })}>`,
      '    <mxGraphModel dx="0" dy="0" grid="1" gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="0" pageScale="1" pageWidth="850" pageHeight="1100" math="0" shadow="0">',
      '      <root>',
      `        <mxCell id="${ROOT_ID}"/>`,
      `        <mxCell id="${LAYER_ID}" parent="${ROOT_ID}"/>`,
      ...cells,
      '      </root>',
      '    </mxGraphModel>',
      '  </diagram>',
      '</mxfile>',
    ].join('\n') + '\n'
  );
}
