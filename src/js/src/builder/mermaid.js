// Mermaid: the diagram as a flowchart for Markdown pages and other tools
// that draw it (https://mermaid.js.org/syntax/flowchart.html). Notes, shapes,
// icons and lines are left out. Ids are generated, because a name can be a
// word of the syntax, such as "end".

import { networkStyle } from './adapters/vueflow.js';
import { token } from './gexf.js';
import {
  deviceHandles,
  edgeEndpoints,
  findNetwork,
  kindLabel,
  LINE_STYLES,
  nodeLabel,
} from './model.js';

export const MERMAID_MIME = 'text/vnd.mermaid';

// The default maxEdges and maxTextSize of Mermaid 11, which refuses a larger
// diagram. Mermaid 13 has the same text limit, but allows 5,000 connections.
const MAX_CONNECTIONS = 500;
const MAX_CHARACTERS = 50_000;

// What Mermaid reads inside a quoted label: quotes, entities, HTML, Markdown,
// style:, icons (fa:fa-x), directives (%%{}%%), line breaks (\n), math ($$).
const SYNTAX = /[#"<>&`:%\\$]/g;
const NAMED = { '"': 'quot', '&': 'amp', '<': 'lt', '>': 'gt' };

function escaped(name) {
  return token(name).replace(
    SYNTAX,
    (character) => `#${NAMED[character] ?? character.charCodeAt(0)};`,
  );
}

// An id for each node: n1, n2 for devices and switches, g1, g2 for groups.
function nodeIds(nodes) {
  const ids = new Map();
  const counts = { n: 0, g: 0 };

  for (const node of nodes) {
    const prefix = node.kind === 'group' ? 'g' : 'n';

    counts[prefix] += 1;
    ids.set(node, `${prefix}${counts[prefix]}`);
  }

  return ids;
}

function nodeLines(nodes, byId, ids) {
  const children = new Map(nodes.map((node) => [node, []]));
  const top = [];
  const lines = [];
  const written = new Set();

  for (const node of nodes) {
    const parent = byId.get(node.parentId);

    if (parent?.kind === 'group') {
      children.get(parent).push(node);
    } else {
      top.push(node);
    }
  }

  function write(node, depth) {
    if (written.has(node)) {
      return;
    }

    written.add(node);

    const indent = '  '.repeat(depth);
    const id = ids.get(node);
    const label = `"${escaped(nodeLabel(node)) || kindLabel(node)}"`;

    if (node.kind === 'switch') {
      lines.push(`${indent}${id}{{${label}}}`);
    } else if (node.kind === 'device') {
      lines.push(`${indent}${id}[${label}]`);
    } else {
      lines.push(`${indent}subgraph ${id}[${label}]`);
      for (const child of children.get(node)) {
        write(child, depth + 1);
      }
      lines.push(`${indent}end`);
    }
  }

  // The second pass writes groups that hold each other, which no top level
  // node leads to.
  for (const node of [...top, ...nodes]) {
    write(node, 1);
  }

  return lines;
}

// A connection between a device and a switch, or null for any other.
function connectionLine(doc, edge, byId, ids) {
  const ends = edgeEndpoints(doc, edge, (id) => byId.get(id));

  if (!ends) {
    return null;
  }

  const handle = deviceHandles(ends.device).find(
    (entry) => entry.id === ends.handleId,
  );
  const name = edge.label || findNetwork(doc, edge.networkId)?.name;
  const label = [handle?.name, name].map(escaped).filter(Boolean).join(': ');
  const pattern = LINE_STYLES.includes(edge.lineStyle)
    ? edge.lineStyle
    : networkStyle(doc, edge.networkId).pattern;
  const link = pattern === 'solid' ? '---' : '-.-';
  const source = ids.get(byId.get(edge.sourceNodeId));
  const target = ids.get(byId.get(edge.targetNodeId));

  return `  ${source} ${link}${label && `|"${label}"|`} ${target}`;
}

/**
 * The diagram as a Mermaid flowchart. The same document always gives the same
 * text. tooLarge is true when Mermaid can refuse it at its default limits.
 */
export function toMermaid(doc) {
  const nodes = (doc?.nodes || []).filter((node) =>
    ['device', 'switch', 'group'].includes(node.kind),
  );
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const ids = nodeIds(nodes);
  const title = token(doc?.metadata?.name);
  const connections = (doc?.edges || [])
    .map((edge) => connectionLine(doc, edge, byId, ids))
    .filter(Boolean);
  const lines = [
    // JSON's quoted string is also YAML's.
    ...(title ? ['---', `title: ${JSON.stringify(title)}`, '---'] : []),
    'flowchart LR',
    ...nodeLines(nodes, byId, ids),
    ...connections,
  ];
  const text = `${lines.join('\n')}\n`;
  const networks = nodes.map((node) => node.switch?.networkId).filter(Boolean);

  return {
    text,
    devices: nodes.filter((node) => node.kind === 'device').length,
    networks: new Set(networks).size,
    connections: connections.length,
    tooLarge:
      connections.length > MAX_CONNECTIONS || text.length > MAX_CHARACTERS,
  };
}
