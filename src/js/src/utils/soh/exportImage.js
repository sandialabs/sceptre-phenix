// SVG, PNG and JPEG exports of the State of Health graph: the whole graph at
// 1:1 (see cardSvg.js), plus a title and a legend.
import {
  CARD_ACCENTS,
  CARD_BORDER,
  SOH_ERROR_COLOR,
  STATUS_LABELS,
  VLAN_COLOR,
} from './graph.js';
import { escapeXml } from './xml.js';

// yyyymmdd-hhmmss in local time, for file names
function exportTimestamp(date) {
  const p = (n) => String(n).padStart(2, '0');
  return (
    `${date.getFullYear()}${p(date.getMonth() + 1)}${p(date.getDate())}-` +
    `${p(date.getHours())}${p(date.getMinutes())}${p(date.getSeconds())}`
  );
}

// A file name part without path separators or characters that some file
// systems refuse.
function safeFilePart(text) {
  const s = String(text ?? '')
    .replace(/[^A-Za-z0-9._-]+/g, '_')
    .replace(/^[._]+|_+$/g, '');
  return s || 'experiment';
}

// The file extension of each download format.
const EXTENSIONS = {
  png: 'png',
  jpeg: 'jpg',
  svg: 'svg',
  gexf: 'gexf',
  drawio: 'drawio',
  mermaid: 'mmd',
};

export function exportFileName(experiment, layout, format, date) {
  if (!Object.hasOwn(EXTENSIONS, format)) {
    throw new Error(`unknown download format ${format}`);
  }
  return `${safeFilePart(experiment)}-soh-${safeFilePart(layout)}-${exportTimestamp(date)}.${EXTENSIONS[format]}`;
}

// The legend drawn under an exported graph: the accent of each status, the
// orange edge of a card whose checks fail, and the VLAN pill.
export const LEGEND = [
  { label: 'VLAN segment', fill: VLAN_COLOR, vlan: true },
  ...Object.entries(STATUS_LABELS).map(([k, label]) => ({
    label,
    fill: CARD_ACCENTS[k],
  })),
  { label: 'Checks failing', fill: 'none', stroke: SOH_ERROR_COLOR },
];

const HEAD = 56; // title and subtitle
const FOOT = 40; // legend
const PAD = 20;
const BACKGROUND = '#333';

// The area of the drawing that holds the graph, in the SVG's own units:
// the graph's bounding box moved through the zoom transform {k, x, y}.
function graphArea(bbox, transform) {
  const { k, x, y } = transform;
  return {
    x: bbox.x * k + x,
    y: bbox.y * k + y,
    width: bbox.width * k,
    height: bbox.height * k,
  };
}

// Puts the serialized graph into a standalone SVG sized in CSS pixels: graph
// and defs are markup, bbox the graph's box in graph coordinates, transform the
// zoom {k, x, y}, and scale CSS pixels per SVG unit on screen. Returns
// { svg, width, height }.
export function composeSvg({
  graph,
  defs,
  bbox,
  transform,
  scale,
  title,
  subtitle,
}) {
  const area = graphArea(bbox, transform);
  const gw = Math.max(1, area.width * scale);
  const gh = Math.max(1, area.height * scale);
  // each entry: mark, gap, label (about 7 px per character at 12 px)
  const itemWidth = (item) => 30 + item.label.length * 7;
  const legendWidth = LEGEND.reduce((w, item) => w + itemWidth(item), 0);
  const width = Math.ceil(Math.max(gw + 2 * PAD, legendWidth + 2 * PAD, 480));
  const height = Math.ceil(gh + HEAD + FOOT + PAD);
  // screen transform: graph coordinates -> zoom -> on-screen units ->
  // pixels, shifted so the graph area starts under the title, centered
  const ox = (width - gw) / 2 - area.x * scale;
  const oy = HEAD - area.y * scale;
  const n = (v) => Math.round(v * 1000) / 1000;
  const k = transform.k * scale;
  const graphTransform = `translate(${n(ox + transform.x * scale)},${n(oy + transform.y * scale)}) scale(${n(k)})`;

  const ly = height - FOOT / 2;
  const lx0 = (width - legendWidth) / 2;
  const vlanIcon = /id="soh-icon-vlan"/.test(defs);
  let lx = lx0;
  const legendMarkup = LEGEND.map((item) => {
    const x = lx + 8;
    lx += itemWidth(item);
    // the VLAN icon when the graph's defs carry it, at half its size
    const mark = item.vlan
      ? vlanIcon
        ? `<use href="#soh-icon-vlan" transform="translate(${x - 6},${ly - 6}) scale(0.5)"/>`
        : `<rect x="${x - 6}" y="${ly - 6}" width="12" height="12" rx="2" fill="${item.fill}"/>`
      : `<circle cx="${x}" cy="${ly}" r="6" fill="${item.fill}" stroke="${item.stroke ?? CARD_BORDER}" stroke-width="${item.stroke ? 2 : 1}"/>`;
    return `${mark}<text x="${x + 12}" y="${ly + 4}" font-size="12" fill="whitesmoke">${escapeXml(item.label)}</text>`;
  }).join('');

  const svg =
    `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" ` +
    `width="${width}" height="${height}" viewBox="0 0 ${width} ${height}" ` +
    `font-family="system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif">` +
    `<title>${escapeXml(title)}</title>` +
    `<rect width="${width}" height="${height}" fill="${BACKGROUND}"/>` +
    (defs ? `<defs>${defs}</defs>` : '') +
    `<text x="${PAD}" y="26" font-size="18" font-weight="bold" fill="white">${escapeXml(title)}</text>` +
    `<text x="${PAD}" y="45" font-size="12" fill="#cfcfcf">${escapeXml(subtitle)}</text>` +
    `<g transform="${graphTransform}">${graph}</g>` +
    `<g class="legend">${legendMarkup}</g>` +
    `</svg>`;
  return { svg, width, height };
}

// Reads a URL as a data URL.
async function dataUrl(url) {
  const response = await fetch(url);
  if (!response.ok) throw new Error(`${url}: ${response.status}`);
  const blob = await response.blob();
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(r.result);
    r.onerror = () => reject(r.error);
    r.readAsDataURL(blob);
  });
}

// The images of urls (key -> URL) as data URLs, by the same keys, since a
// standalone SVG or a canvas cannot load them from the page. An image that
// cannot be read is left out.
export async function imageDataUrls(urls) {
  const entries = await Promise.all(
    Object.entries(urls ?? {}).map(async ([key, url]) => {
      try {
        return [key, await dataUrl(url)];
      } catch {
        return null;
      }
    }),
  );
  return Object.fromEntries(entries.filter(Boolean));
}

// Browsers cap canvas size; keep the PNG or JPEG within it.
const MAX_SIDE = 16384;
const MAX_AREA = 16384 * 16384 * 0.25;

export function pngScale(width, height, wanted) {
  let s = wanted;
  s = Math.min(s, MAX_SIDE / width, MAX_SIDE / height);
  s = Math.min(s, Math.sqrt(MAX_AREA / (width * height)));
  return Math.max(0.1, s);
}

// Renders an SVG string at `scale` times its size on an opaque background,
// since a JPEG has no transparency, and encodes it as type.
async function svgToBlob(svg, width, height, scale, type, quality) {
  const s = pngScale(width, height, scale);
  const img = new Image();
  img.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg);
  await img.decode();
  const canvas = document.createElement('canvas');
  canvas.width = Math.round(width * s);
  canvas.height = Math.round(height * s);
  const ctx = canvas.getContext('2d');
  ctx.fillStyle = BACKGROUND;
  ctx.fillRect(0, 0, canvas.width, canvas.height);
  ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
  return new Promise((resolve, reject) =>
    canvas.toBlob(
      (b) =>
        b
          ? resolve(b)
          : reject(
              new Error(`could not encode the ${type.slice(6).toUpperCase()}`),
            ),
      type,
      quality,
    ),
  );
}

export function svgToPng(svg, width, height, scale) {
  return svgToBlob(svg, width, height, scale, 'image/png');
}

export function svgToJpeg(svg, width, height, scale) {
  return svgToBlob(svg, width, height, scale, 'image/jpeg', 0.92);
}
