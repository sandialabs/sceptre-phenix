// State of health across experiments: the verdict for each experiment's
// summary (GET /soh) and the numbers the State of Health tab shows.

// An experiment is degraded, rather than only failing checks, when any VM
// that should be up is down, when at least this share of its checked hosts
// fail a check, or when fewer than this share of its reachability pairs pass.
const DEGRADED_HOST_SHARE = 0.2;
export const HEALTHY_REACHABILITY = 0.9;

// verdicts, worst first; rank orders the SoH column
export const VERDICTS = {
  degraded: {
    label: 'degraded',
    type: 'is-danger',
    icon: 'times-circle',
    rank: 0,
  },
  failing: {
    label: 'checks failing',
    type: 'is-warning',
    icon: 'exclamation-triangle',
    rank: 1,
  },
  waiting: {
    label: 'waiting for start',
    type: 'is-light',
    icon: 'hourglass-half',
    rank: 2,
  },
  healthy: {
    label: 'healthy',
    type: 'is-success',
    icon: 'check-circle',
    rank: 3,
  },
  unconfigured: {
    label: 'not configured',
    type: 'is-unconfigured',
    icon: 'ban',
    rank: 4,
  },
};

// VMs that should be running but are not (stopped or flushed); VMs that are
// not booted on purpose, external, or waiting for a delayed start are not down
export function vmsDown(summary) {
  const vms = summary?.vms;
  if (!vms?.known) return 0;
  return (vms.notrunning ?? 0) + (vms.notdeploy ?? 0);
}

// whether the experiment is up and its soh app has results to judge
export function sohActive(summary) {
  return (
    !!summary?.configured &&
    !!summary.running &&
    summary.status === 'started' &&
    (!!summary.soh_initialized || (summary.checks?.total ?? 0) > 0)
  );
}

// share of reachability pairs passing, from 0 to 1, or null with none tested
export function reachabilityShare(summary) {
  const reach = summary?.reachability;
  if (!reach?.total) return null;
  return reach.passing / reach.total;
}

// The experiment's verdict: one of the VERDICTS keys.
export function verdict(summary) {
  if (!summary?.configured) return 'unconfigured';
  if (!sohActive(summary)) return 'waiting';

  const hosts = summary.hosts ?? 0;
  const hostShare = hosts ? (summary.hosts_with_errors ?? 0) / hosts : 0;
  const reach = reachabilityShare(summary);

  if (
    vmsDown(summary) > 0 ||
    hostShare >= DEGRADED_HOST_SHARE ||
    (reach !== null && reach < HEALTHY_REACHABILITY)
  ) {
    return 'degraded';
  }

  if ((summary.checks?.failing ?? 0) > 0) return 'failing';
  return 'healthy';
}

// The verdict's label, naming why the experiment is waiting when it is.
export function verdictLabel(summary) {
  const key = verdict(summary);
  if (key === 'waiting' && summary?.running && summary.status === 'started') {
    if (summary.soh_running) return 'first run in progress';
    return summary.soh_disabled
      ? 'disabled, not run yet'
      : 'waiting for first run';
  }
  return VERDICTS[key].label;
}

// The totals above the table, of every experiment: how many there are, how
// many have SOH active, and the failing hosts and down VMs of running ones.
export function overview(summaries) {
  const running = summaries.filter((s) => s.running);
  return {
    active: summaries.filter(sohActive).length,
    total: summaries.length,
    hostsFailing: running.reduce((n, s) => n + (s.hosts_with_errors ?? 0), 0),
    vmsDown: running.reduce((n, s) => n + vmsDown(s), 0),
  };
}

// The VM health bar's segments, in drawing order, without empty ones. Colors
// come from the topology graph's legend, except that its yellow means not
// deployed there and delayed start here (not-deployed VMs count as down).
export const VM_COLORS = {
  ok: '#4F8F00',
  failing: '#FF9900',
  down: '#ff6b5b',
  notboot: '#000000',
  delayed: '#FFD479',
  external: '#4fa8f0',
};

export function vmSegments(summary) {
  const vms = summary?.vms;
  if (!summary?.running || !vms?.known) return [];

  const segments = [
    ['ok', (vms.running ?? 0) - (vms.failing ?? 0), 'ok'],
    ['failing', vms.failing ?? 0, 'failing'],
    ['down', vmsDown(summary), 'down'],
    ['delayed', vms.delayed ?? 0, 'delayed'],
    ['notboot', vms.notboot ?? 0, 'not booted'],
    ['external', vms.external ?? 0, 'ext'],
  ];

  return segments
    .filter(([, count]) => count > 0)
    .map(([key, count, label]) => ({
      key,
      count,
      label,
      color: VM_COLORS[key],
    }));
}

// The failing checks and down VMs to list for an experiment: failing checks
// first (newest first, as the server sends them), then VMs that are down.
export function problems(summary) {
  const checks = (summary?.failing_checks ?? []).map((c, i) => ({
    id: `check-${i}`,
    host: c.host,
    check: c.check,
    target: c.target,
    error: c.error,
    time: c.time,
  }));
  const down = (summary?.down_vms ?? []).map((name) => ({
    id: `vm-${name}`,
    host: name,
    check: 'vm',
    target: '',
    error: 'VM is not running',
    time: null,
  }));
  return [...checks, ...down];
}

// How many problems the experiment has in all, including any the summary
// left out of its lists.
export function problemCount(summary) {
  if (!summary?.running) return 0;
  return (summary.checks?.failing ?? 0) + vmsDown(summary);
}

// Whether an experiment's row opens: it has problems or running VMs to list.
// A stopped experiment has only a VM total and no VM states.
export function expandable(summary) {
  return (
    problemCount(summary) > 0 ||
    (!!summary?.running && (summary.vms?.total ?? 0) > 0)
  );
}

// the VM states of GET /experiments/{name}/soh/vms that count as down
const DOWN_STATES = new Set(['notrunning', 'notdeploy']);

// Whether a row of GET /experiments/{name}/soh/vms has a problem: a failing
// check, or a VM that should run and does not.
export function vmRowHasProblem(row) {
  return (row?.checks?.failing ?? 0) > 0 || DOWN_STATES.has(row?.state);
}

// The VM rows to list, in their order: all of them, or the ones with problems.
export function filterVmRows(rows, failingOnly) {
  const list = Array.isArray(rows) ? rows : [];
  return failingOnly ? list.filter(vmRowHasProblem) : list;
}

// The failing-check counts of the last `count` runs, oldest first.
export function trend(summary, count) {
  const history = summary?.history ?? [];
  return history
    .slice(Math.max(0, history.length - count))
    .map((run) => run.failing ?? 0);
}

// pixels a sparkline keeps clear above and below its line
const SPARK_PAD = 2;

// An SVG polyline's points for values in a width x height box, with
// SPARK_PAD pixels kept clear top and bottom. A flat line sits at the bottom.
export function sparkPoints(values, width, height) {
  if (values.length === 0) return [];
  const max = Math.max(...values);
  const step = values.length > 1 ? width / (values.length - 1) : 0;
  const bottom = height - SPARK_PAD;
  const span = height - 2 * SPARK_PAD;
  return values.map((v, i) => [
    Math.round(i * step * 10) / 10,
    Math.round((bottom - (max > 0 ? (v / max) * span : 0)) * 10) / 10,
  ]);
}

// "14:03:40": a time of day in the browser's zone, or '' for no time
export function clockTime(time) {
  if (!time) return '';
  const date = new Date(time);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleTimeString([], { hour12: false });
}
