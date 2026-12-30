// Mermaid flowchart export of the State of Health graph: its nodes, the
// VM-VLAN edges and the status colors. Mermaid lays the chart out itself,
// so the positions the graph shows are not kept.
import { nodeType } from './gexf.js';
import {
  displayColor,
  SOH_ERROR_COLOR,
  STATUS_COLORS,
  VLAN_COLOR,
} from './graph.js';

export const MERMAID_MIME = 'text/plain;charset=utf-8';

// Node shapes by type: VM stadium, router rhombus, firewall hexagon, VLAN
// rounded box.
const SHAPES = {
  vm: ['([', '])'],
  router: ['{', '}'],
  firewall: ['{{', '}}'],
  vlan: ['(', ')'],
};

// Characters Mermaid reads as markup in a quoted label, as #code; entities;
// its entity pass also rewrites ":" after "style", and its ﬂ and ¶ marks.
const ENTITY = {
  '"': '#quot;',
  '#': '#35;',
  '&': '#38;',
  '<': '#lt;',
  '>': '#gt;',
  '`': '#96;',
  ':': '#58;',
  ﬂ: '#64258;',
  '¶': '#182;',
};

// A label Mermaid reads back as the text given, on one line.
export function mermaidLabel(text) {
  const s = String(text ?? '')
    // eslint-disable-next-line no-control-regex
    .replace(/[\u0000-\u001F\u007F\u2028\u2029]+/g, ' ')
    .replace(/["#&<>`:ﬂ¶]/g, (c) => ENTITY[c]);
  return `"${s.trim() ? s : ' '}"`;
}

// Text a %% comment can hold: one line.
const commentText = (text) =>
  // eslint-disable-next-line no-control-regex
  String(text ?? '').replace(/[\u0000-\u001F\u007F\u2028\u2029]+/g, ' ');

// Black or white text, whichever has the higher contrast on the fill.
function textColor(hex) {
  const v = parseInt(hex.slice(1), 16);
  const lin = (c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
  const [r, g, b] = [16, 8, 0].map((sh) => lin(((v >> sh) & 255) / 255));
  const lum = 0.2126 * r + 0.7152 * g + 0.0722 * b;
  return (lum + 0.05) / 0.05 >= 1.05 / (lum + 0.05) ? '#000000' : '#ffffff';
}

const classOf = (n, type) =>
  type === 'vlan'
    ? 'vlan'
    : Object.hasOwn(STATUS_COLORS, n.status)
      ? n.status
      : 'unknown';

const classFill = (cls, running) =>
  cls === 'vlan'
    ? VLAN_COLOR
    : displayColor({ status: cls === 'unknown' ? '' : cls }, running);

// Builds the flowchart. Node ids are generated (n0, n1, ...), since the
// graph's ids and labels can hold anything.
export function buildMermaid({
  experiment,
  nodes = [],
  edges = [],
  running = false,
  layout = '',
  filter = '',
  now = new Date(),
}) {
  const ids = new Map(nodes.map((n, i) => [n.id, `n${i}`]));
  const out = [];
  const vlanCount = nodes.filter((n) => nodeType(n) === 'vlan').length;
  out.push(
    `%% ${commentText(
      `State of health topology of phenix experiment ${experiment}: ` +
        `${nodes.length - vlanCount} VMs and ${vlanCount} VLANs` +
        (filter ? `, filter: ${filter}` : '') +
        (layout ? `, layout: ${layout}` : '') +
        `, experiment ${running ? 'running' : 'not running'}. ` +
        `Exported ${now.toISOString()}.`,
    )}`,
  );
  out.push('flowchart TB');

  const classes = new Map();
  const styles = [];
  const failing = [];
  nodes.forEach((n, i) => {
    const type = nodeType(n);
    const [open, close] = SHAPES[type];
    const id = `n${i}`;
    out.push(`  ${id}${open}${mermaidLabel(n.label ?? n.id)}${close}`);
    const cls = classOf(n, type);
    if (!classes.has(cls)) classes.set(cls, []);
    classes.get(cls).push(id);
    const fill = displayColor(n, running);
    if (fill !== classFill(cls, running)) {
      styles.push(`  style ${id} fill:${fill},color:${textColor(fill)}`);
    }
    if (type !== 'vlan' && n.soh?.errors) failing.push(id);
  });

  edges.forEach((e) => {
    if (!ids.has(e.source) || !ids.has(e.target)) return;
    out.push(`  ${ids.get(e.source)} --- ${ids.get(e.target)}`);
  });

  for (const cls of classes.keys()) {
    const fill = classFill(cls, running);
    out.push(`  classDef ${cls} fill:${fill},color:${textColor(fill)}`);
  }
  if (failing.length) {
    out.push(`  classDef sohErrors stroke:${SOH_ERROR_COLOR},stroke-width:3px`);
  }
  for (const [cls, list] of classes) {
    out.push(`  class ${list.join(',')} ${cls}`);
  }
  if (failing.length) out.push(`  class ${failing.join(',')} sohErrors`);
  out.push(...styles);
  return out.join('\n') + '\n';
}
