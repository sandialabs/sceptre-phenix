// What changed between two snapshots of a draft, as counts for the History
// dialog. Items match by id. The functions are pure.

import { count } from './announce.js';
import { sameIgnoringUndefined } from './merge.js';
import { effectiveLayers } from './model.js';
import { isPlainObject } from './values.js';

function isEmpty(value) {
  return Object.keys(value ?? {}).length === 0;
}

// The maps in which phenix looks for a key, whatever its value is.
const KEYED = ['annotations', 'labels'];

// A JSON value without its empty parts: null, and a list or an object that
// holds nothing, are the same as no value. The entries of KEYED maps stay.
function withoutEmpty(value) {
  if (Array.isArray(value)) {
    return value.length > 0 ? value.map(withoutEmpty) : undefined;
  }

  if (!isPlainObject(value)) {
    return value ?? undefined;
  }

  const entries = Object.entries(value)
    .map(([key, part]) => [
      key,
      KEYED.includes(key) && !isEmpty(part) ? part : withoutEmpty(part),
    ])
    .filter(([, part]) => part !== undefined);

  return entries.length > 0 ? Object.fromEntries(entries) : undefined;
}

// How many items of a list were added and deleted, and the items that both
// lists have, as [before, after].
function matched(from = [], to = []) {
  const before = new Map(from.map((item) => [item.id, item]));
  const kept = to.filter((item) => before.has(item.id));

  return {
    added: to.length - kept.length,
    deleted: from.length - kept.length,
    pairs: kept.map((item) => [before.get(item.id), item]),
  };
}

// How many pairs differ in what `read` gives for an item.
function differing(pairs, read = (item) => item) {
  return pairs.filter(([a, b]) => !sameIgnoringUndefined(read(a), read(b)))
    .length;
}

// A node without what has a line of its own.
function nodeSettings(node) {
  return {
    ...node,
    position: undefined,
    size: undefined,
    parentId: undefined,
  };
}

// The changes of the whole diagram: each compares what it reads from the two
// documents. The source and the viewport have none, because they say where the
// diagram came from and how it is viewed.
const DIAGRAM_CHANGES = [
  {
    key: 'nameOrDescription',
    text: 'Diagram name or description changed',
    read: ({ metadata }) => [metadata?.name, metadata?.description],
  },
  {
    key: 'notesIconSizeOrGrid',
    text: 'Diagram notes, icon size or grid changed',
    read: ({ metadata, iconSize, grid }) => [metadata?.notes, iconSize, grid],
  },
  {
    key: 'layout',
    text: 'Layout changed',
    read: ({ layout }) => layout,
  },
  {
    key: 'layers',
    text: 'Layers changed',
    read: (doc) => [effectiveLayers(doc), doc.layerSet],
  },
  {
    key: 'scenarios',
    text: 'Scenarios changed',
    read: ({ scenarios = [] }) => [...scenarios].sort(),
  },
  {
    key: 'sound',
    text: 'Sound device changed',
    read: ({ sound }) => sound,
  },
  {
    key: 'templates',
    text: 'Templates changed',
    read: ({ templates = [] }) =>
      Object.fromEntries(templates.map((template) => [template.id, template])),
  },
  {
    key: 'icons',
    text: 'Custom icons changed',
    read: ({ icons }) => icons,
  },
];

/**
 * What changed between two documents, as {key, count, text} lines in a fixed
 * order, such as "4 nodes added". It is empty when nothing changed.
 */
export function compareDocuments(from, to) {
  const [before, after] = [from, to].map((doc) => withoutEmpty(doc) ?? {});
  const [nodes, networks, edges] = ['nodes', 'networks', 'edges'].map((key) =>
    matched(before[key], after[key]),
  );
  const counted = (key, noun, amount, what) => ({
    key,
    count: amount,
    text: `${count(amount, noun)} ${what}`,
  });
  const node = (key, amount, what) => counted(key, 'node', amount, what);
  const differ = (read) => differing(nodes.pairs, read);

  return [
    node('nodesAdded', nodes.added, 'added'),
    node('nodesDeleted', nodes.deleted, 'deleted'),
    node('nodesSettings', differ(nodeSettings), 'changed settings'),
    node(
      'nodesPosition',
      differ((item) => item.position),
      'changed position',
    ),
    node(
      'nodesSize',
      differ((item) => item.size),
      'resized',
    ),
    node(
      'nodesGroup',
      differ((item) => item.parentId),
      'moved to another group',
    ),
    ...[
      ['networks', 'network', networks],
      ['connections', 'connection', edges],
    ].flatMap(([key, noun, { added, deleted, pairs }]) => [
      counted(`${key}Added`, noun, added, 'added'),
      counted(`${key}Deleted`, noun, deleted, 'deleted'),
      counted(`${key}Changed`, noun, differing(pairs), 'changed'),
    ]),
    ...DIAGRAM_CHANGES.map(({ key, text, read }) => ({
      key,
      count: sameIgnoringUndefined(read(before), read(after)) ? 0 : 1,
      text,
    })),
  ].filter((line) => line.count > 0);
}
