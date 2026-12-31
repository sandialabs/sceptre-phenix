// The Hosts page's model: usage colors, the problem rule, commit percents,
// sorts, the totals above the table, and each host's VMs by experiment.

import { compare } from './compare.js';
import { pluralWord } from './plural.js';

// the share of a host's capacity at which its usage turns yellow, and red
export const WARN_SHARE = 0.65;
export const DANGER_SHARE = 0.85;

const finite = (value) => {
  const n = typeof value === 'string' && value.trim() !== '' ? +value : value;
  return typeof n === 'number' && Number.isFinite(n) ? n : null;
};

// used as a share of total, or null when either is missing, total is not
// above 0, or the share overflows
export function usageShare(used, total) {
  const u = finite(used);
  const t = finite(total);
  if (u === null || t === null || t <= 0) return null;
  return finite(u / t);
}

// The Bulma color of a usage tag: green, then yellow from WARN_SHARE and red
// from DANGER_SHARE; no color when the share is unknown.
export function usageTone(share) {
  if (share === null) return '';
  if (share < WARN_SHARE) return 'is-success';
  if (share < DANGER_SHARE) return 'is-warning';
  return 'is-danger';
}

// the 1-minute load for each CPU
export const loadShare = (host) => usageShare(host?.load?.[0], host?.cpus);
export const memShare = (host) => usageShare(host?.memused, host?.memtotal);
// a disk use percent (diskphenix or diskminimega) as a share
export const diskShare = (host, disk) =>
  usageShare(host?.diskusage?.[disk], 100);

// the fuller of the two disks, or null when neither is known
function maxDiskShare(host) {
  const shares = [
    diskShare(host, 'diskphenix'),
    diskShare(host, 'diskminimega'),
  ].filter((share) => share !== null);
  return shares.length ? Math.max(...shares) : null;
}

// Whether a host has a problem: its load, RAM or one of its disks is at
// WARN_SHARE or above. Commits never count.
export function hasProblem(host) {
  return [
    loadShare(host),
    memShare(host),
    diskShare(host, 'diskphenix'),
    diskShare(host, 'diskminimega'),
  ].some((share) => share !== null && share >= WARN_SHARE);
}

// the percents above which a commit turns yellow, and red
export const CPU_COMMIT = { warnAbove: 100, dangerAbove: 200 };
export const RAM_COMMIT = { warnAbove: 85, dangerAbove: 100 };

// A commit against the host's total: the amount, its whole percent (null
// when the total is 0 or missing) and the Bulma color for limits.
export function commit(amount, total, limits) {
  const share = usageShare(amount ?? 0, total);
  const percent = share === null ? null : finite(Math.round(share * 100));
  let tone = '';
  if (percent !== null && percent > limits.dangerAbove) tone = 'is-danger';
  else if (percent !== null && percent > limits.warnAbove) tone = 'is-warning';
  return { amount: finite(amount) ?? 0, percent, tone };
}

export const cpuCommit = (host) =>
  commit(host?.cpucommit, host?.cpus, CPU_COMMIT);
export const ramCommit = (host) =>
  commit(host?.memcommit, host?.memtotal, RAM_COMMIT);

// received plus sent MB/s, or null when either is missing
function networkRate(host) {
  const rx = finite(host?.rx);
  const tx = finite(host?.tx);
  return rx === null || tx === null ? null : rx + tx;
}

// names A to Z, then by code point, so names that differ only by case keep
// one order
const byName = (a, b) =>
  String(a ?? '').localeCompare(String(b ?? '')) || compare(a ?? '', b ?? '');

// A Buefy custom-sort on key(host) in the direction asked: hosts without a
// value last either way, ties by name from A to Z.
function sortOn(key) {
  return (a, b, isAsc) => {
    const ka = key(a);
    const kb = key(b);
    if (ka === null || kb === null) {
      if (ka !== kb) return ka === null ? 1 : -1;
    } else {
      const diff = compare(ka, kb);
      if (diff) return isAsc ? diff : -diff;
    }
    return byName(a.name, b.name);
  };
}

const value = (field) => (host) => finite(host?.[field]);

// the table's sorts, by column
export const HOST_SORTS = {
  cpus: sortOn(value('cpus')),
  cpuCommit: sortOn((host) => cpuCommit(host).percent),
  load: sortOn(loadShare),
  ram: sortOn(memShare),
  ramCommit: sortOn((host) => ramCommit(host).percent),
  disk: sortOn(maxDiskShare),
  network: sortOn(networkRate),
  netcommit: sortOn(value('netcommit')),
  vms: sortOn(value('vms')),
  uptime: sortOn(value('uptime')),
};

// The counts above the table, of every host: hosts, CPUs, RAM used and in
// total (MiB), VMs, and hosts with a problem.
export function hostTotals(hosts) {
  const totals = { hosts: 0, cpus: 0, memused: 0, memtotal: 0, vms: 0 };
  let problems = 0;
  for (const host of hosts ?? []) {
    totals.hosts += 1;
    for (const field of ['cpus', 'memused', 'memtotal', 'vms']) {
      totals[field] += finite(host?.[field]) ?? 0;
    }
    if (hasProblem(host)) problems += 1;
  }
  return { ...totals, problems };
}

// The hosts the table shows: those whose name holds search, in any case, and
// only those with a problem when problemsOnly is set.
export function filterHosts(hosts, search = '', problemsOnly = false) {
  const text = search.toLowerCase();
  return (hosts ?? []).filter(
    (host) =>
      (!problemsOnly || hasProblem(host)) &&
      String(host?.name ?? '')
        .toLowerCase()
        .includes(text),
  );
}

// The VMs on each host, by host name: one group for each experiment, sorted
// by experiment name, its VMs sorted by name.
export function vmGroupsByHost(vms) {
  const hosts = new Map();
  for (const vm of vms ?? []) {
    if (!hosts.has(vm.host)) hosts.set(vm.host, new Map());
    const experiments = hosts.get(vm.host);
    if (!experiments.has(vm.experiment)) experiments.set(vm.experiment, []);
    experiments.get(vm.experiment).push(vm);
  }
  const groups = new Map();
  for (const [host, experiments] of hosts) {
    groups.set(
      host,
      [...experiments]
        .sort(([a], [b]) => byName(a, b))
        .map(([experiment, list]) => ({
          experiment,
          vms: list.sort((a, b) => byName(a.name, b.name)),
        })),
    );
  }
  return groups;
}

// how many of the host's VMs no group lists
export function notListedCount(host, groups) {
  const listed = (groups ?? []).reduce((n, group) => n + group.vms.length, 0);
  return Math.max(0, (finite(host?.vms) ?? 0) - listed);
}

// the line under a host's VM list for the count of VMs it does not list
export function notListedText(count) {
  const one = count === 1;
  return (
    `${count} more ${pluralWord(count, 'VM')} on this host ` +
    `${one ? 'is' : 'are'} not listed: ${one ? 'it does' : 'they do'} not ` +
    `run, ${one ? 'is' : 'are'} not part of a running experiment, or ` +
    `${one ? 'is' : 'are'} not visible to your role.`
  );
}
