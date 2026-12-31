// The State of Health graph as SVG markup for the image exports: the group
// boxes, the lines between node centers, and a card for each VM and a pill
// for each VLAN, or a circle with its name for each in the Simple display,
// drawn from the model rather than from the page. Each icon is embedded once
// in the defs and each node points at it, and there is no foreignObject, so
// every browser can turn the SVG into a PNG or JPEG.
import {
  CARD_BACKGROUND,
  CARD_BORDER,
  DEFAULT_NODE_MODE,
  NODE_BOXES,
  SIMPLE_CIRCLE,
  SIMPLE_FONT,
  SIMPLE_GAP,
  SOH_ERROR_COLOR,
  VLAN_COLOR,
  cardAccent,
  isVlan,
  nodeBox,
} from './graph.js';
import {
  cardChips,
  cardHealth,
  cardState,
  cardStyle,
  chipText,
  groupBoxes,
  modelBounds,
  osIconKey,
  simpleLook,
} from './flowModel.js';
import { escapeXml } from './xml.js';

const ICON = 24;
const MARGIN = 12;
const TEXT = '#f5f5f5';
const MUTED = '#e6e6e6';
const DASHES = { dashed: '6 4', dotted: '1 4' };

// text cut to max characters, with an ellipsis when it is longer
export function fitText(text, max) {
  const chars = [...String(text ?? '')];
  if (chars.length <= max) return chars.join('');
  return `${chars.slice(0, Math.max(0, max - 1)).join('')}…`;
}

const n = (v) => Math.round(v * 100) / 100;

const text = (x, y, value, attrs = '') =>
  `<text x="${n(x)}" y="${n(y)}"${attrs}>${escapeXml(value)}</text>`;

// a <use> of an icon in the defs, or '' when the export has no data for it
function iconUse(key, x, y, icons, used) {
  if (!key || !icons?.[key]) return '';
  used.add(key);
  return `<use href="#soh-icon-${key}" x="${n(x)}" y="${n(y)}"/>`;
}

function groupMarkup({ group, x0, y0, x1, y1 }, vlanIds) {
  const id =
    group.label == null ? null : vlanIds?.[String(group.label).toLowerCase()];
  const heading =
    group.label == null
      ? ''
      : text(
          x0 + 8,
          y0 + 16,
          fitText(id ? `${group.label} (${id})` : group.label, 48),
          ` font-size="12" font-weight="600" fill="${MUTED}"`,
        );
  return (
    `<rect x="${n(x0)}" y="${n(y0)}" width="${n(x1 - x0)}" height="${n(y1 - y0)}" rx="8" ` +
    `fill="#ffffff" fill-opacity="0.05" stroke="${VLAN_COLOR}" stroke-dasharray="6 4"/>` +
    heading
  );
}

function cardMarkup(node, c, { running, icons, used }) {
  const { width, height } = nodeBox(node);
  const x = c.x - width / 2;
  const y = c.y - height / 2;
  const style = cardStyle(node);
  const accent = style['--soh-accent'] ?? cardAccent(node.status, running);
  const errors = Boolean(node.soh?.errors);
  const stroke = errors
    ? SOH_ERROR_COLOR
    : (style['--soh-border'] ?? CARD_BORDER);
  const dash = errors ? undefined : DASHES[style['--soh-border-style']];
  const state = cardState(node, running);
  const health = cardHealth(node);
  const ips = (node.ips ?? []).filter((ip) => typeof ip === 'string' && ip);
  const ipText = ips.length
    ? ips.slice(0, 2).join(', ') + (ips.length > 2 ? ` +${ips.length - 2}` : '')
    : '';
  const chips = cardChips(node.soh);
  const tally = [
    ...chips.shown.map(chipText),
    ...(chips.hidden.length ? [`+${chips.hidden.length}`] : []),
  ].join('  ');
  return (
    `<g class="soh-card">` +
    `<rect x="${n(x)}" y="${n(y)}" width="${width}" height="${height}" rx="6" ` +
    `fill="${CARD_BACKGROUND}" stroke="${stroke}" stroke-width="${errors ? 2 : 1}"` +
    (dash ? ` stroke-dasharray="${dash}"` : '') +
    `/>` +
    (accent
      ? `<rect x="${n(x)}" y="${n(y)}" width="${width}" height="6" rx="3" fill="${accent}"/>`
      : '') +
    iconUse(osIconKey(node), x + 8, y + 12, icons, used) +
    text(
      x + 40,
      y + 29,
      fitText(node.label, 22),
      ` font-size="14" font-weight="600" fill="${TEXT}"`,
    ) +
    text(x + 40, y + 46, state.label, ` font-size="11" fill="${MUTED}"`) +
    text(
      x + width - 8,
      y + 46,
      health.label,
      ` font-size="11" font-weight="600" fill="${errors || health.key === 'failing' ? SOH_ERROR_COLOR : MUTED}" text-anchor="end"`,
    ) +
    (ipText
      ? text(
          x + 8,
          y + 66,
          fitText(ipText, 32),
          ` font-size="11" fill="${MUTED}"`,
        )
      : '') +
    (tally
      ? text(
          x + 8,
          y + 86,
          fitText(tally, 36),
          ` font-size="11" fill="${MUTED}"`,
        )
      : '') +
    `</g>`
  );
}

function pillMarkup(node, c, { vlanIds, icons, used }) {
  const { width, height } = nodeBox(node);
  const x = c.x - width / 2;
  const y = c.y - height / 2;
  const id = vlanIds?.[String(node.label).toLowerCase()];
  return (
    `<g class="soh-vlan">` +
    `<rect x="${n(x)}" y="${n(y)}" width="${width}" height="${height}" rx="${height / 2}" ` +
    `fill="${CARD_BACKGROUND}" stroke="${VLAN_COLOR}"/>` +
    iconUse('vlan', x + 12, y + (height - ICON) / 2, icons, used) +
    text(
      x + 42,
      y + (id ? 19 : 27),
      fitText(node.label, 14),
      ` font-size="13" font-weight="600" fill="${TEXT}"`,
    ) +
    (id
      ? text(x + 42, y + 35, `VLAN ${id}`, ` font-size="11" fill="${MUTED}"`)
      : '') +
    `</g>`
  );
}

// The icon of a Simple node, SIMPLE_ICON wide, as in SohSimpleNode.vue.
const SIMPLE_ICON = 20;
// the characters of a name that fit in a Simple box, at about half an em each
const SIMPLE_CHARS = Math.floor(NODE_BOXES.simple.vm.width / (SIMPLE_FONT / 2));

// A Simple node: its circle, with the image when it has no status color,
// and its name under it, as SohSimpleNode.vue draws it at rest.
function simpleMarkup(node, c, { running, icons, used }) {
  const look = simpleLook(node, running);
  const r = SIMPLE_CIRCLE / 2;
  // the stroke is inside the circle, as the CSS border of the page
  const radius = r - look.strokeWidth / 2;
  const dash = DASHES[look.dash];
  let icon = '';
  if (look.showIcon && look.icon && icons?.[look.icon]) {
    used.add(look.icon);
    const at = `${n(c.x - SIMPLE_ICON / 2)},${n(c.y - SIMPLE_ICON / 2)}`;
    icon = `<use href="#soh-icon-${look.icon}" transform="translate(${at}) scale(${n(SIMPLE_ICON / ICON)})"/>`;
  }
  return (
    `<g class="${isVlan(node) ? 'soh-simple-vlan' : 'soh-simple'}">` +
    `<circle cx="${n(c.x)}" cy="${n(c.y)}" r="${n(radius)}" fill="${look.fill}" ` +
    `stroke="${look.stroke}" stroke-width="${look.strokeWidth}"` +
    (dash ? ` stroke-dasharray="${dash}"` : '') +
    `/>` +
    icon +
    text(
      c.x,
      c.y + r + SIMPLE_GAP + SIMPLE_FONT,
      fitText(node.label, SIMPLE_CHARS),
      ` font-size="${SIMPLE_FONT}" fill="${TEXT}" text-anchor="middle"`,
    ) +
    `</g>`
  );
}

// The graph as {graph, defs, bbox} for composeSvg, drawn at 1:1 in graph
// units: centers is Map(node id -> center), groups the layout's group boxes,
// faintEdges the ids of edges drawn faintly, vlanIds the VLAN ID of each
// alias in lower case, icons the data URL of each icon key, and mode the
// node display drawn, 'detailed' or 'simple'.
export function graphSvg({
  nodes,
  edges,
  centers,
  groups,
  faintEdges,
  running,
  vlanIds,
  icons,
  mode = DEFAULT_NODE_MODE,
}) {
  const list = (nodes ?? []).filter((node) => centers.has(node.id));
  const used = new Set();
  const faint = faintEdges ?? new Set();
  const parts = groupBoxes(groups, centers, list, mode).map((b) =>
    groupMarkup(b, vlanIds),
  );
  for (const e of edges ?? []) {
    const [a, b] = [centers.get(e.source), centers.get(e.target)];
    if (!a || !b) continue;
    parts.push(
      `<line x1="${n(a.x)}" y1="${n(a.y)}" x2="${n(b.x)}" y2="${n(b.y)}" ` +
        `stroke="#999999" stroke-opacity="${faint.has(e.id) ? 0.2 : 0.6}"/>`,
    );
  }
  const options = { running, vlanIds, icons, used };
  for (const node of list) {
    const c = centers.get(node.id);
    if (mode === 'simple') parts.push(simpleMarkup(node, c, options));
    else if (isVlan(node)) parts.push(pillMarkup(node, c, options));
    else parts.push(cardMarkup(node, c, options));
  }
  const defs = [...used]
    .sort()
    .map(
      (key) =>
        `<image id="soh-icon-${key}" href="${escapeXml(icons[key])}" width="${ICON}" height="${ICON}"/>`,
    )
    .join('');
  const b = modelBounds(centers, list, groups, mode) ?? {
    x: 0,
    y: 0,
    width: 0,
    height: 0,
  };
  return {
    graph: parts.join(''),
    defs,
    bbox: {
      x: b.x - MARGIN,
      y: b.y - MARGIN,
      width: b.width + 2 * MARGIN,
      height: b.height + 2 * MARGIN,
    },
  };
}
