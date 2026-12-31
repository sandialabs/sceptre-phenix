// Mermaid flowchart export of the State of Health graph.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  CARD_ACCENTS,
  SOH_ERROR_COLOR,
  STATUS_COLORS,
  VLAN_COLOR,
} from '@/utils/soh/graph.js';
import { buildMermaid, mermaidLabel } from '@/utils/soh/mermaid.js';
import { sohFixture } from './helpers/sohFixture.js';

// control characters and line breaks, which a label shows as one space
// eslint-disable-next-line no-control-regex
const LINE_BREAKS = /[\u0000-\u001F\u007F\u2028\u2029]+/g;

// Reads a quoted label as Mermaid shows it: its #name; and #code; entities
// become characters.
const NAMED = { quot: '"', lt: '<', gt: '>', amp: '&' };
function readLabel(quoted) {
  expect(quoted).toMatch(/^"[^"\n]*"$/);
  return quoted
    .slice(1, -1)
    .replace(/#(\w+);/g, (_, code) =>
      /^\d+$/.test(code) ? String.fromCodePoint(Number(code)) : NAMED[code],
    );
}

// node lines: id, shape opening, label, shape closing
const NODE = /^ {2}(n\d+)(\(\[|\{\{|\{|\()("[^"]*")(\]\)|\}\}|\}|\))$/;
const nodeLines = (text) =>
  text
    .split('\n')
    .map((l) => NODE.exec(l))
    .filter(Boolean)
    .map(([, id, open, label, close]) => ({
      id,
      open,
      close,
      label: readLabel(label),
    }));

// the classes each node id is given by class lines
const classesOf = (text) => {
  const out = new Map();
  for (const [, ids, cls] of text.matchAll(/^ {2}class (\S+) (\w+)$/gm)) {
    for (const id of ids.split(',')) {
      out.set(id, [...(out.get(id) ?? []), cls]);
    }
  }
  return out;
};

const classDefs = (text) =>
  Object.fromEntries(
    [...text.matchAll(/^ {2}classDef (\w+) (\S+)$/gm)].map(([, cls, css]) => [
      cls,
      Object.fromEntries(css.split(',').map((p) => p.split(':'))),
    ]),
  );

describe('Mermaid export', () => {
  const soh = sohFixture();
  const dmz0 = soh.nodes.find((n) => n.label === 'dmz-0');
  dmz0.label = 'dmz-0 "web" [a|b] {c} #1; <i>x</i> & ü 漢 `md`';
  dmz0.status = 'running';
  dmz0.soh = { errors: true };
  const custom = soh.nodes.find((n) => n.label === 'corp-0');
  custom.tags = { __sohStyle: 'fill: #ff0000' };
  const text = buildMermaid({
    experiment: 'demo',
    nodes: soh.nodes,
    edges: soh.edges,
    running: true,
    layout: 'Layered',
    filter: 'All',
    now: new Date('2026-09-30T12:00:00Z'),
  });
  const nodes = nodeLines(text);
  const idOf = new Map(soh.nodes.map((n, i) => [n.id, nodes[i].id]));

  it('is a flowchart with a comment that says what it shows', () => {
    const [comment, header] = text.split('\n');
    expect(comment).toBe(
      '%% State of health topology of phenix experiment demo: 19 VMs and 4 VLANs, ' +
        'filter: All, layout: Layered, experiment running. Exported 2026-09-30T12:00:00.000Z.',
    );
    expect(header).toBe('flowchart TB');
  });

  it('keeps an experiment name of two lines on the comment line', () => {
    const lines = buildMermaid({ experiment: 'demo\nend' }).split('\n');
    expect(lines[0]).toContain('phenix experiment demo end: 0 VMs');
    expect(lines[1]).toBe('flowchart TB');
  });

  it('declares each node once with a generated id and its label', () => {
    expect(nodes.map((n) => n.label)).toEqual(soh.nodes.map((n) => n.label));
    expect(nodes.map((n) => n.id)).toEqual(soh.nodes.map((_, i) => `n${i}`));
  });

  it('gives VMs, routers, firewalls and VLANs each their own shape', () => {
    const shape = (label) => {
      const n = nodes.find((x) => x.label === label);
      return n.open + n.close;
    };
    const shapes = ['dmz-1', 'rtr', 'fw', 'dmz'].map(shape);
    expect(new Set(shapes).size).toBe(4);
    expect(shape('dmz-2')).toBe(shapes[0]);
  });

  it('links each VM to its VLANs with an undirected edge', () => {
    const links = [...text.matchAll(/^ {2}(n\d+) --- (n\d+)$/gm)].map(
      ([, a, b]) => [a, b],
    );
    expect(links).toEqual(
      soh.edges.map((e) => [idOf.get(e.source), idOf.get(e.target)]),
    );
  });

  it('colors the nodes by status with classes, and rings SOH errors', () => {
    const defs = classDefs(text);
    const classes = classesOf(text);
    const fillOf = (n) => {
      const cls = classes.get(idOf.get(n.id)).find((c) => c !== 'sohErrors');
      return defs[cls].fill;
    };
    const rtr = soh.nodes.find((n) => n.label === 'rtr');
    expect(fillOf(rtr)).toBe(STATUS_COLORS.running.toLowerCase());
    const vlan = soh.nodes.find((n) => n.label === 'dmz');
    expect(fillOf(vlan)).toBe(VLAN_COLOR);
    const notboot = soh.nodes.find((n) => n.status === 'notboot');
    expect(defs[classes.get(idOf.get(notboot.id))[0]]).toEqual({
      fill: CARD_ACCENTS.notboot,
      color: '#000000',
    });

    expect(defs.sohErrors.stroke).toBe(SOH_ERROR_COLOR);
    expect(classes.get(idOf.get(dmz0.id))).toContain('sohErrors');
    // the fixture's historian fails a check too
    const failing = soh.nodes.filter((n) => n.soh?.errors);
    expect(failing.map((n) => n.label)).toContain('historian');
    expect(
      [...classes].filter(([, c]) => c.includes('sohErrors')).map(([id]) => id),
    ).toEqual(failing.map((n) => idOf.get(n.id)));
  });

  it('keeps a custom fill as a style line for that node', () => {
    expect(text).toContain(
      `  style ${idOf.get(custom.id)} fill:#ff0000,color:#000000\n`,
    );
    // and the fixture's corp-5 has a style of its own
    const styled = soh.nodes.find((n) => n.label === 'corp-5');
    expect(text).toContain(
      `  style ${idOf.get(styled.id)} fill:#123456,color:#ffffff\n`,
    );
    expect(text.match(/^ {2}style /gm)).toHaveLength(2);
  });

  it('shows no status colors while the experiment is stopped', () => {
    const stopped = buildMermaid({
      experiment: 'demo',
      nodes: soh.nodes,
      edges: soh.edges,
    });
    const defs = classDefs(stopped);
    expect(defs.running.fill).toBe('#000000');
    expect(defs.notboot.fill).toBe('#000000');
    expect(defs.external.fill).toBe(STATUS_COLORS.external);
    expect(defs.vlan.fill).toBe(VLAN_COLOR);
  });

  it('leaves no markup Mermaid reads in a label, and reads back as given', () => {
    const label = fc.string({
      unit: fc.oneof(
        fc.constantFrom(
          '"',
          '#',
          ';',
          ':',
          '&',
          '<',
          '>',
          '`',
          '[',
          ']',
          '(',
          ')',
          '{',
          '}',
          '|',
          'ﬂ',
          '¶',
          'ß',
          '°',
          ' ',
        ),
        fc.string({ unit: 'grapheme', minLength: 1, maxLength: 1 }),
      ),
      minLength: 1,
    });
    fc.assert(
      fc.property(label, (text) => {
        const quoted = mermaidLabel(text);
        // one line, no quote inside, no # that does not start an entity,
        // nothing Mermaid treats as HTML, markdown or its own entity marks
        expect(quoted).not.toMatch(/[\n\r\u2028\u2029]/);
        expect(quoted.slice(1, -1)).not.toMatch(/["<>&`:ﬂ¶]|#(?!\w+;)/);
        const shown = readLabel(quoted);
        const oneLine = text.replace(LINE_BREAKS, ' ');
        expect(shown).toBe(oneLine.trim() ? oneLine : ' ');
      }),
      { numRuns: 200, examples: [[''], ['\n']] },
    );
  });
});
