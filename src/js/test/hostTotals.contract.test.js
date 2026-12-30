// The Hosts page's model (utils/hostTotals.js): usage colors and the problem
// rule on the same thresholds, commit percents, sorts, totals, the search,
// and each host's VMs by experiment.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  CPU_COMMIT,
  DANGER_SHARE,
  HOST_SORTS,
  RAM_COMMIT,
  WARN_SHARE,
  commit,
  cpuCommit,
  diskShare,
  filterHosts,
  hasProblem,
  hostTotals,
  loadShare,
  memShare,
  notListedCount,
  notListedText,
  ramCommit,
  usageShare,
  usageTone,
  vmGroupsByHost,
} from '@/utils/hostTotals.js';

// a host as GET /hosts gives it, with nothing in use
const host = (fields = {}) => ({
  name: 'node',
  cpus: 8,
  cpucommit: 0,
  load: ['0.00', '0.00', '0.00'],
  memused: 0,
  memtotal: 1024,
  memcommit: 0,
  tx: 0,
  rx: 0,
  diskusage: { diskphenix: 0, diskminimega: 0 },
  netcommit: 0,
  vms: 0,
  uptime: 0,
  schedulable: true,
  headnode: false,
  ...fields,
});

// a number or what a server or a broken response may send instead
const looseNumber = fc.oneof(
  fc.double({ noNaN: false }),
  fc.integer({ min: -10, max: 1e6 }),
  fc.constantFrom(0, undefined, null, '', 'abc', Number.MAX_VALUE, Infinity),
);

// a share string as minimega writes a load average
const loadText = fc
  .double({ min: 0, max: 100, noNaN: true })
  .map((n) => n.toFixed(2));

const nameArb = fc.oneof(
  fc.string({ maxLength: 8 }),
  fc.constantFrom('node', 'NODE', 'Node', 'nöde', 'ノード', 'ǅ'),
);

const hostArb = fc.record({
  name: nameArb,
  cpus: looseNumber,
  cpucommit: looseNumber,
  load: fc.tuple(loadText, loadText, loadText),
  memused: looseNumber,
  memtotal: looseNumber,
  memcommit: looseNumber,
  tx: looseNumber,
  rx: looseNumber,
  diskusage: fc.record({ diskphenix: looseNumber, diskminimega: looseNumber }),
  netcommit: looseNumber,
  vms: looseNumber,
  uptime: looseNumber,
});

const OPTIONS = { numRuns: 200 };

describe('usage colors', () => {
  it.each([
    [0, 'is-success'],
    [0.6499, 'is-success'],
    [WARN_SHARE, 'is-warning'],
    [0.8499, 'is-warning'],
    [DANGER_SHARE, 'is-danger'],
    [3, 'is-danger'],
    [null, ''],
  ])('colors a share of %s %s', (share, tone) => {
    expect(usageTone(share)).toBe(tone);
  });

  it('has no share without a total above 0 or a used value', () => {
    expect(usageShare(4, 0)).toBeNull();
    expect(usageShare(4, undefined)).toBeNull();
    expect(usageShare(undefined, 4)).toBeNull();
    expect(usageShare('2.6', 4)).toBe(0.65);
  });
});

describe('the problem rule', () => {
  it.each([
    ['load', host({ cpus: 4, load: ['2.60', '0', '0'] })],
    ['RAM', host({ memused: 650, memtotal: 1000 })],
    ['phenix disk', host({ diskusage: { diskphenix: 65, diskminimega: 0 } })],
    ['minimega disk', host({ diskusage: { diskphenix: 0, diskminimega: 65 } })],
  ])('counts a host whose %s is at 65%%', (_, h) => {
    expect(hasProblem(h)).toBe(true);
  });

  it.each([
    ['load', host({ cpus: 4, load: ['2.59', '9', '9'] })],
    ['RAM', host({ memused: 649, memtotal: 1000 })],
    ['disks', host({ diskusage: { diskphenix: 64, diskminimega: 64 } })],
    ['commits', host({ cpucommit: 800, memcommit: 9999 })],
  ])('does not count a host whose %s is below 65%% or committed', (_, h) => {
    expect(hasProblem(h)).toBe(false);
  });

  it('counts a host as having a problem when a usage tag is not green', () => {
    fc.assert(
      fc.property(hostArb, (h) => {
        const tones = [
          usageTone(loadShare(h)),
          usageTone(memShare(h)),
          usageTone(diskShare(h, 'diskphenix')),
          usageTone(diskShare(h, 'diskminimega')),
        ];
        const colored = tones.some(
          (tone) => tone === 'is-warning' || tone === 'is-danger',
        );
        expect(hasProblem(h)).toBe(colored);
      }),
      OPTIONS,
    );
  });
});

describe('commits', () => {
  it('gives the amount and its percent of the host total', () => {
    expect(cpuCommit(host({ cpucommit: 48, cpus: 32 }))).toEqual({
      amount: 48,
      percent: 150,
      tone: 'is-warning',
    });
    expect(ramCommit(host({ memcommit: 98304, memtotal: 131072 }))).toEqual({
      amount: 98304,
      percent: 75,
      tone: '',
    });
  });

  it.each([
    [CPU_COMMIT, 100, ''],
    [CPU_COMMIT, 101, 'is-warning'],
    [CPU_COMMIT, 200, 'is-warning'],
    [CPU_COMMIT, 201, 'is-danger'],
    [RAM_COMMIT, 85, ''],
    [RAM_COMMIT, 86, 'is-warning'],
    [RAM_COMMIT, 100, 'is-warning'],
    [RAM_COMMIT, 101, 'is-danger'],
  ])('colors a commit (%o) of %i%% %s', (limits, percent, tone) => {
    expect(commit(percent, 100, limits).tone).toBe(tone);
  });

  it('has no percent or color without a total', () => {
    for (const total of [0, undefined, null, -4]) {
      expect(commit(12, total, CPU_COMMIT)).toEqual({
        amount: 12,
        percent: null,
        tone: '',
      });
    }
  });

  it('never gives NaN or Infinity, whatever the host sends', () => {
    fc.assert(
      fc.property(looseNumber, looseNumber, (amount, total) => {
        for (const limits of [CPU_COMMIT, RAM_COMMIT]) {
          const c = commit(amount, total, limits);
          expect(Number.isFinite(c.amount)).toBe(true);
          expect(c.percent === null || Number.isInteger(c.percent)).toBe(true);
          expect(['', 'is-warning', 'is-danger']).toContain(c.tone);
        }
      }),
      OPTIONS,
    );
  });
});

describe('the sorts', () => {
  const names = (hosts) => hosts.map((h) => h.name);
  const sorted = (hosts, sort, isAsc = true) =>
    [...hosts].sort((a, b) => sort(a, b, isAsc));

  it('sorts the load by the 1-minute load for each CPU', () => {
    const hosts = [
      host({ name: 'big', cpus: 64, load: ['8.00', '0', '0'] }),
      host({ name: 'small', cpus: 4, load: ['2.00', '0', '0'] }),
      host({ name: 'idle', cpus: 4, load: ['0.10', '9', '9'] }),
    ];
    expect(names(sorted(hosts, HOST_SORTS.load))).toEqual([
      'idle',
      'big',
      'small',
    ]);
  });

  it('sorts the disks by the fuller one', () => {
    const disk = (name, diskphenix, diskminimega) =>
      host({ name, diskusage: { diskphenix, diskminimega } });
    const hosts = [disk('a', 10, 90), disk('b', 50, 50), disk('c', 80, 0)];
    expect(names(sorted(hosts, HOST_SORTS.disk))).toEqual(['b', 'c', 'a']);
  });

  it('breaks ties by name from A to Z, in both directions', () => {
    const hosts = [host({ name: 'b' }), host({ name: 'a' })];
    expect(names(sorted(hosts, HOST_SORTS.cpus))).toEqual(['a', 'b']);
    expect(names(sorted(hosts, HOST_SORTS.cpus, false))).toEqual(['a', 'b']);
  });

  it('keeps each order total, with missing values last in either direction', () => {
    fc.assert(
      fc.property(
        fc.array(hostArb, { maxLength: 12 }),
        fc.constantFrom(...Object.keys(HOST_SORTS)),
        fc.boolean(),
        (hosts, column, isAsc) => {
          const sort = HOST_SORTS[column];
          for (const a of hosts) {
            for (const b of hosts) {
              expect(Math.sign(sort(a, b, isAsc))).toBe(
                -Math.sign(sort(b, a, isAsc)) || 0,
              );
            }
          }
          const order = sorted(hosts, sort, isAsc);
          // a host without the value never comes before one with it
          const rows = order.map((h) => ({ h, key: keyOf(column, h) }));
          const firstMissing = rows.findIndex((r) => r.key === null);
          if (firstMissing >= 0) {
            expect(rows.slice(firstMissing).every((r) => r.key === null)).toBe(
              true,
            );
          }
          const known = rows.filter((r) => r.key !== null).map((r) => r.key);
          for (let i = 1; i < known.length; i++) {
            if (isAsc) expect(known[i]).toBeGreaterThanOrEqual(known[i - 1]);
            else expect(known[i]).toBeLessThanOrEqual(known[i - 1]);
          }
        },
      ),
      OPTIONS,
    );
  });
});

// the value a column sorts on, as the page shows it, for the property above
function keyOf(column, h) {
  const n = (v) => {
    const x = typeof v === 'string' && v.trim() !== '' ? +v : v;
    return typeof x === 'number' && Number.isFinite(x) ? x : null;
  };
  switch (column) {
    case 'cpuCommit':
      return cpuCommit(h).percent;
    case 'ramCommit':
      return ramCommit(h).percent;
    case 'load':
      return loadShare(h);
    case 'ram':
      return memShare(h);
    case 'disk': {
      const shares = [
        diskShare(h, 'diskphenix'),
        diskShare(h, 'diskminimega'),
      ].filter((s) => s !== null);
      return shares.length ? Math.max(...shares) : null;
    }
    case 'network':
      return n(h.rx) === null || n(h.tx) === null ? null : n(h.rx) + n(h.tx);
    default:
      return n(h[column]);
  }
}

describe('the totals', () => {
  it('adds up every host, and counts those with a problem', () => {
    const hosts = [
      host({ cpus: 8, memused: 512, memtotal: 1024, vms: 3 }),
      host({ cpus: 4, memused: 900, memtotal: 1000, vms: 0 }),
    ];
    expect(hostTotals(hosts)).toEqual({
      hosts: 2,
      cpus: 12,
      memused: 1412,
      memtotal: 2024,
      vms: 3,
      problems: 1,
    });
  });

  it('counts every host, with missing or broken numbers as 0', () => {
    fc.assert(
      fc.property(fc.array(hostArb, { maxLength: 20 }), (hosts) => {
        const totals = hostTotals(hosts);
        expect(totals.hosts).toBe(hosts.length);
        expect(totals.problems).toBe(hosts.filter(hasProblem).length);
        for (const field of ['cpus', 'memused', 'memtotal', 'vms']) {
          expect(Number.isNaN(totals[field])).toBe(false);
        }
      }),
      OPTIONS,
    );
  });
});

describe('the search and the Problems filter', () => {
  const hosts = [
    host({ name: 'Compute1' }),
    host({ name: 'compute2', memused: 1000 }),
    host({ name: 'nöde-Ü' }),
  ];
  const names = (list) => list.map((h) => h.name);

  it('finds a part of the name in any case, also beyond ASCII', () => {
    expect(names(filterHosts(hosts, 'COMPUTE'))).toEqual([
      'Compute1',
      'compute2',
    ]);
    expect(names(filterHosts(hosts, 'ü'))).toEqual(['nöde-Ü']);
  });

  it('shows only the hosts with a problem when asked', () => {
    expect(names(filterHosts(hosts, '', true))).toEqual(['compute2']);
    expect(names(filterHosts(hosts, 'compute1', true))).toEqual([]);
  });

  it('keeps exactly the hosts that match, in their order', () => {
    fc.assert(
      fc.property(
        fc.array(hostArb, { maxLength: 12 }),
        nameArb,
        fc.boolean(),
        (list, search, problemsOnly) => {
          const shown = filterHosts(list, search, problemsOnly);
          const expected = list.filter(
            (h) =>
              (!problemsOnly || hasProblem(h)) &&
              h.name.toLowerCase().includes(search.toLowerCase()),
          );
          expect(shown).toEqual(expected);
          expect(filterHosts(list)).toEqual(list);
        },
      ),
      OPTIONS,
    );
  });
});

describe('the VMs of each host', () => {
  const vm = (host, experiment, name) => ({ host, experiment, name });

  it('groups them by experiment, both sorted by name', () => {
    const groups = vmGroupsByHost([
      vm('h1', 'zeta', 'web'),
      vm('h1', 'alpha', 'db'),
      vm('h2', 'alpha', 'x'),
      vm('h1', 'alpha', 'app'),
    ]);
    expect(
      groups.get('h1').map((g) => [g.experiment, g.vms.map((v) => v.name)]),
    ).toEqual([
      ['alpha', ['app', 'db']],
      ['zeta', ['web']],
    ]);
    expect(groups.get('h2')).toHaveLength(1);
    expect(groups.get('H1')).toBeUndefined();
  });

  it('lists each VM once, under its own host and experiment', () => {
    const vmArb = fc.record({
      host: fc.constantFrom('h1', 'H1', 'hö'),
      experiment: nameArb,
      name: nameArb,
    });
    fc.assert(
      fc.property(fc.array(vmArb, { maxLength: 30 }), (vms) => {
        const groups = vmGroupsByHost(vms);
        const listed = [...groups].flatMap(([h, list]) =>
          list.flatMap((g) =>
            g.vms.map((v) => {
              expect([v.host, v.experiment]).toEqual([h, g.experiment]);
              return v;
            }),
          ),
        );
        expect(listed).toHaveLength(vms.length);
        expect(new Set(listed)).toEqual(new Set(vms));
        for (const list of groups.values()) {
          const exps = list.map((g) => g.experiment);
          expect(new Set(exps).size).toBe(exps.length);
        }
      }),
      OPTIONS,
    );
  });

  it('counts the VMs of a host that no group lists, never below 0', () => {
    const groups = vmGroupsByHost([vm('h', 'e', 'a'), vm('h', 'f', 'b')]).get(
      'h',
    );
    expect(notListedCount({ vms: 5 }, groups)).toBe(3);
    expect(notListedCount({ vms: 1 }, groups)).toBe(0);
    expect(notListedCount({ vms: 2 }, undefined)).toBe(2);
    expect(notListedCount({}, groups)).toBe(0);
  });

  it('says one VM in the singular', () => {
    expect(notListedText(1)).toMatch(
      /^1 more VM on this host is not listed: it does not run, is not/,
    );
    expect(notListedText(2)).toMatch(
      /^2 more VMs on this host are not listed: they do not run, are not/,
    );
  });
});
