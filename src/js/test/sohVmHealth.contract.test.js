// The State of Health of one VM (utils/soh/vmHealth.js): the target of each
// check as the server names it, the rows of each kind's table, the counts,
// and how health, state and a blocked run are told.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  CHECK_KINDS,
  VM_STATES,
  checkRows,
  healthOf,
  kindTally,
  lastChecked,
  runBlockedReason,
  targetOf,
  totalTally,
  vmStateInfo,
} from '@/utils/soh/vmHealth.js';
import { sohVmDetail, sohVmRow } from './helpers/fixtures.js';

const MERGE_KINDS = CHECK_KINDS.filter((kind) => kind.merge);

describe('targetOf', () => {
  // the examples of TestSummarizeFailingCheckTargets in summary_test.go
  it.each([
    [
      'reachability of a named target',
      'reachability',
      { target: 'rtu', ip: '10.0.0.3' },
      'rtu (10.0.0.3)',
    ],
    [
      'reachability of a target named by its address',
      'reachability',
      { target: '10.0.0.3', ip: '10.0.0.3' },
      '10.0.0.3',
    ],
    [
      'reachability of a port',
      'reachability',
      { ip: '10.0.0.3', port: 502, proto: 'tcp' },
      '10.0.0.3 tcp/502',
    ],
    ['file', 'file', { host: 'a', path: '/etc/x' }, '/etc/x'],
    ['service', 'service', { service: 'PIArchiveSS' }, 'PIArchiveSS'],
    [
      'custom test',
      'custom test',
      { test: 'ladder-logic-hash' },
      'ladder-logic-hash',
    ],
    ['network', 'network', null, ''],
    // the example of TestSummarize
    ['a process', 'process', { proc: 'modbusd' }, 'modbusd'],
    ['a listener', 'listener', { port: 'tcp/502' }, 'tcp/502'],
    [
      'reachability of a named port',
      'reachability',
      { target: 'plc', ip: '10.20.1.12', proto: 'udp', port: 161 },
      'plc (10.20.1.12) udp/161',
    ],
    [
      'the first key with a value',
      'file',
      { target: '', path: '/a', ip: 'x' },
      '/a',
    ],
    ['a container', 'container', { container: 'web', host: 'h' }, 'web'],
    ['no key it knows', 'file', { host: 'h' }, ''],
    ['a null value', 'service', { service: null, ip: '10.0.0.9' }, '10.0.0.9'],
  ])('names %s', (_, kind, metadata, want) => {
    expect(targetOf(kind, metadata)).toBe(want);
  });
});

describe('checkRows', () => {
  it('lists every result and then each configured target not checked', () => {
    const detail = sohVmDetail();
    expect(checkRows(detail, 'services')).toEqual([
      {
        target: 'sshd',
        source: '',
        configured: true,
        result: 'failed',
        text: 'service not running',
        time: '2026-12-01T14:03:40Z',
      },
    ]);
    expect(checkRows(detail, 'listeners')).toEqual([
      {
        target: '22',
        source: '',
        configured: true,
        result: 'not-checked',
        text: '',
        time: '',
      },
    ]);
    expect(checkRows(detail, 'customTests').map((r) => r.result)).toEqual([
      'not-checked',
    ]);
  });

  it('lists reachability results with their source, and no configuration', () => {
    expect(checkRows(sohVmDetail(), 'reachability')).toEqual([
      {
        target: 'db (10.0.0.2)',
        source: 'web',
        configured: false,
        result: 'passed',
        text: 'reachable',
        time: '2026-12-01T14:03:10Z',
      },
      {
        target: 'db (10.0.0.2) tcp/5432',
        source: 'web',
        configured: false,
        result: 'passed',
        text: 'connected',
        time: '2026-12-01T14:03:12Z',
      },
    ]);
  });

  it('keeps each result of a custom test that writes several', () => {
    const state = (error) => ({
      timestamp: '2026-12-01T14:03:00Z',
      success: error ? '' : 'ok',
      error,
      metadata: { test: 'web-up' },
    });
    const detail = sohVmDetail({
      results: { customTests: [state(''), state('bad hash'), state('')] },
    });
    expect(
      checkRows(detail, 'customTests').map((r) => [r.target, r.result]),
    ).toEqual([
      ['web-up', 'passed'],
      ['web-up', 'failed'],
      ['web-up', 'passed'],
    ]);
  });

  it('gives no rows for an unknown kind or no detail', () => {
    expect(checkRows(sohVmDetail(), 'flows')).toEqual([]);
    expect(checkRows(null, 'files')).toEqual([]);
  });

  // results and configured targets drawn from a few names, so they overlap
  const nameArb = fc.constantFrom('a', 'b', 'c', 'd', '/etc/x');
  const resultArb = (summary) =>
    fc.record({
      timestamp: fc.constant('2026-12-01T14:00:00Z'),
      success: fc.string({ maxLength: 4 }),
      error: fc.constantFrom('', 'down'),
      metadata: nameArb.map((name) => ({
        [summary === 'custom test' ? 'test' : 'path']: name,
      })),
    });
  const caseArb = fc.constantFrom(...MERGE_KINDS).chain((kind) =>
    fc.record({
      kind: fc.constant(kind),
      results: fc.array(resultArb(kind.summary), { maxLength: 8 }),
      configured: fc.array(nameArb, { maxLength: 6 }),
    }),
  );

  it('has one row for each result and one for each configured target no result matched', () => {
    fc.assert(
      fc.property(caseArb, ({ kind, results, configured }) => {
        const detail = {
          configured: {
            checked: true,
            [kind.configured]:
              kind.configured === 'custom_tests'
                ? configured.map((name) => ({ name, executor: 'bash' }))
                : configured,
          },
          results: { [kind.key]: results },
        };
        const rows = checkRows(detail, kind.key);
        const checked = rows.filter((r) => r.result !== 'not-checked');
        const missing = rows.filter((r) => r.result === 'not-checked');

        expect(checked).toHaveLength(results.length);
        expect(checked.map((r) => r.target)).toEqual(
          results.map((r) => targetOf(kind.summary, r.metadata)),
        );
        expect(checked.map((r) => r.result)).toEqual(
          results.map((r) => (r.error ? 'failed' : 'passed')),
        );
        const targets = new Set(checked.map((r) => r.target));
        expect(missing.map((r) => r.target)).toEqual([
          ...new Set(configured.filter((name) => !targets.has(name))),
        ]);
        for (const row of rows) {
          expect(row.configured).toBe(configured.includes(row.target));
        }
      }),
      { numRuns: 200 },
    );
  });

  it('lists networking and reachability results only', () => {
    fc.assert(
      fc.property(
        fc.constantFrom('networking', 'reachability'),
        fc.array(resultArb('reachability'), { maxLength: 6 }),
        (key, results) => {
          const rows = checkRows(
            sohVmDetail({ results: { [key]: results } }),
            key,
          );
          expect(rows).toHaveLength(results.length);
          expect(rows.every((r) => !r.configured)).toBe(true);
        },
      ),
      { numRuns: 50 },
    );
  });
});

// a HostState with any number of passing and failing checks of each kind
const hostStateArb = fc.record(
  Object.fromEntries(
    CHECK_KINDS.map(({ key }) => [
      key,
      fc.array(
        fc.record({
          timestamp: fc.constant('2026-12-01T14:00:00Z'),
          success: fc.constant('ok'),
          error: fc.constantFrom('', 'down'),
        }),
        { maxLength: 4 },
      ),
    ]),
  ),
  { requiredKeys: [] },
);

describe('the counts', () => {
  it('count the checks of each kind with results, in display order', () => {
    expect(kindTally(sohVmDetail().results)).toEqual([
      {
        key: 'networking',
        label: 'Networking',
        short: 'Net',
        total: 1,
        passing: 1,
        failing: 0,
      },
      {
        key: 'reachability',
        label: 'Reachability',
        short: 'Reach',
        total: 2,
        passing: 2,
        failing: 0,
      },
      {
        key: 'files',
        label: 'Files',
        short: 'Files',
        total: 1,
        passing: 1,
        failing: 0,
      },
      {
        key: 'services',
        label: 'Services',
        short: 'Svc',
        total: 1,
        passing: 0,
        failing: 1,
      },
    ]);
    expect(totalTally(sohVmDetail().results)).toEqual({
      total: 5,
      passing: 4,
      failing: 1,
    });
    expect(totalTally(null)).toEqual({ total: 0, passing: 0, failing: 0 });
  });

  it('add up to the HostState lists', () => {
    fc.assert(
      fc.property(hostStateArb, (host) => {
        const all = CHECK_KINDS.flatMap(({ key }) => host[key] ?? []);
        const failing = all.filter((s) => s.error).length;
        const kinds = kindTally(host);
        const sum = (field) => kinds.reduce((n, k) => n + k[field], 0);

        expect(totalTally(host)).toEqual({
          total: all.length,
          passing: all.length - failing,
          failing,
        });
        expect([sum('total'), sum('passing'), sum('failing')]).toEqual([
          all.length,
          all.length - failing,
          failing,
        ]);
        expect(kinds.every((k) => k.total > 0)).toBe(true);
      }),
      { numRuns: 200 },
    );
  });

  it('take the newest check time', () => {
    const at = (timestamp) => ({ timestamp, error: '' });
    expect(
      lastChecked({
        files: [at('2026-12-01T14:00:00Z')],
        services: [at('2026-12-01T15:00:00+02:00'), at('not a time')],
        listeners: [at('2026-12-01T14:30:00Z')],
      }),
    ).toBe('2026-12-01T14:30:00Z');
    expect(lastChecked(null)).toBe('');
  });
});

describe('healthOf', () => {
  it.each([
    ['a failing detail', sohVmDetail(), 'failing', '1 failing'],
    [
      'a passing detail',
      sohVmDetail({ results: { files: [{ error: '' }] } }),
      'passing',
      'All passing',
    ],
    [
      'a detail with no results',
      sohVmDetail({ results: null }),
      'none',
      'Not checked yet',
    ],
    [
      'a VM the soh app skips',
      sohVmDetail({
        results: null,
        configured: { checked: false, skip_reason: 'external node' },
      }),
      'skipped',
      'Not checked by SOH',
    ],
    ['a failing row', sohVmRow(), 'failing', '1 failing'],
    [
      'a row not checked',
      sohVmRow({
        checked: false,
        checks: { total: 0, passing: 0, failing: 0 },
      }),
      'skipped',
      'Not checked by SOH',
    ],
    [
      'a graph node with results',
      { label: 'web', status: 'running', soh: { files: [{ error: '' }] } },
      'passing',
      'All passing',
    ],
    [
      'a graph node with none',
      { label: 'web', soh: null },
      'none',
      'Not checked yet',
    ],
  ])('tells %s', (_, item, key, label) => {
    const health = healthOf(item);
    expect([health.key, health.label]).toEqual([key, label]);
    expect(health.icon).toBeTruthy();
  });

  it('always gives a label and an icon', () => {
    fc.assert(
      fc.property(
        fc.oneof(
          hostStateArb.map((results) => ({ results })),
          hostStateArb.map((soh) => ({ soh })),
          fc.record({
            checked: fc.boolean(),
            checks: fc.record({
              total: fc.nat(9),
              passing: fc.nat(9),
              failing: fc.nat(9),
            }),
          }),
          fc.anything(),
        ),
        (item) => {
          const health = healthOf(item);
          expect(['failing', 'passing', 'none', 'skipped']).toContain(
            health.key,
          );
          expect(health.label.trim()).not.toBe('');
          expect(health.icon.trim()).not.toBe('');
        },
      ),
      { numRuns: 200 },
    );
  });
});

describe('vmStateInfo', () => {
  it('tells each state by an icon and a label', () => {
    for (const [state, info] of Object.entries(VM_STATES)) {
      expect(vmStateInfo(state), state).toEqual(info);
      expect(info.label && info.icon, state).toBeTruthy();
    }
  });

  it.each([['flushed'], [undefined], ['toString']])(
    'shows %s as Unknown',
    (state) => {
      expect(vmStateInfo(state)).toEqual(VM_STATES.unknown);
    },
  );
});

describe('runBlockedReason', () => {
  const ready = { detail: sohVmDetail(), canTrigger: true, pending: false };

  it.each([
    ['nothing for a VM that can run', {}, ''],
    [
      'the role',
      { canTrigger: false },
      'Your role cannot run the State of Health checks of this experiment.',
    ],
    [
      'the detail not loaded',
      { detail: null },
      'The VM details have not loaded yet.',
    ],
    [
      'a stopped experiment',
      { detail: sohVmDetail({ started: false, state: 'stopped' }) },
      'The experiment is not running.',
    ],
    [
      'this page waiting',
      { pending: true },
      'A State of Health run is in progress.',
    ],
    [
      'a run in progress',
      { detail: sohVmDetail({ soh_running: true }) },
      'A State of Health run is in progress.',
    ],
    [
      'a VM the soh app skips',
      {
        detail: sohVmDetail({
          configured: { checked: false, skip_reason: 'do not boot' },
        }),
      },
      'The soh app does not check this VM: do not boot.',
    ],
    [
      'settings that cannot be read',
      {
        detail: sohVmDetail({
          configured: { checked: false, error: 'bad yaml' },
        }),
      },
      'The soh app configuration cannot be read.',
    ],
    [
      'no full run yet',
      { detail: sohVmDetail({ soh_initialized: false }) },
      'Run the checks of the whole experiment first.',
    ],
  ])('tells %s', (_, change, want) => {
    expect(runBlockedReason({ ...ready, ...change })).toBe(want);
  });

  it('asks for a full run first while the experiment has had none', () => {
    fc.assert(
      fc.property(fc.anything(), fc.anything(), (lastRun, progress) => {
        const detail = sohVmDetail({
          soh_initialized: false,
          last_run: lastRun,
          soh_progress: progress,
        });
        expect(runBlockedReason({ ...ready, detail })).toBe(
          'Run the checks of the whole experiment first.',
        );
      }),
      { numRuns: 50 },
    );
  });
});
