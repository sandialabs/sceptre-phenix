// The State of Health of one VM: its checks by kind, the target each check
// looked at, how its health and state are told (by icon and text, never by
// color alone), and why its checks cannot run now. A VM's detail is the body
// of GET /experiments/{name}/soh/vms/{vm}; its results are a HostState.

// Each check kind in display order: its HostState key, its key in the
// detail's `configured` (null when only the Configuration list shows it),
// its labels, its name in the summary's failing_kinds, and whether results
// merge with the configured targets.
export const CHECK_KINDS = Object.freeze(
  [
    ['networking', null, 'Networking', 'Net', 'network', false],
    ['reachability', null, 'Reachability', 'Reach', 'reachability', false],
    ['files', 'files', 'Files', 'Files', 'file', true],
    [
      'filesAbsent',
      'files_absent',
      'Files absent',
      'Absent',
      'file absent',
      true,
    ],
    ['services', 'services', 'Services', 'Svc', 'service', true],
    ['processes', 'processes', 'Processes', 'Proc', 'process', true],
    ['listeners', 'ports', 'Listening ports', 'Ports', 'listener', true],
    ['containers', 'containers', 'Containers', 'Ctr', 'container', true],
    [
      'customTests',
      'custom_tests',
      'Custom tests',
      'Custom',
      'custom test',
      true,
    ],
  ].map(([key, configured, label, short, summary, merge]) =>
    Object.freeze({ key, configured, label, short, summary, merge }),
  ),
);

// the metadata keys a check's target is read from, in order (Go checkTarget)
const TARGET_KEYS = [
  'target',
  'path',
  'service',
  'container',
  'proc',
  'port',
  'test',
  'ip',
];

const isObject = (value) => typeof value === 'object' && value !== null;
const list = (value) => (Array.isArray(value) ? value : []);
const failed = (state) => !!state?.error;

// What a check looked at, from the metadata the soh app records with it: the
// same text as checkTarget in src/go/api/soh/summary.go, for the kind's
// summary name. A reachability check reads "host (ip) proto/port".
export function targetOf(kind, metadata) {
  const str = (key) => {
    const value = isObject(metadata) ? metadata[key] : undefined;
    return value === undefined || value === null ? '' : String(value);
  };

  if (kind === 'reachability') {
    let target = str('target');
    const ip = str('ip');
    if (target !== '' && ip !== '' && target !== ip) {
      target = `${target} (${ip})`;
    } else if (target === '') {
      target = ip;
    }
    const port = str('port');
    return port === '' ? target : `${target} ${str('proto')}/${port}`;
  }

  for (const key of TARGET_KEYS) {
    const value = str(key);
    if (value !== '') return value;
  }
  return '';
}

// { total, passing, failing } of a list of check results
const tallyOf = (states) => {
  const failing = states.filter(failed).length;
  return { total: states.length, passing: states.length - failing, failing };
};

// The counts of each kind with results, in display order:
// [{ key, label, short, total, passing, failing }].
export function kindTally(hostState) {
  return CHECK_KINDS.map(({ key, label, short }) => ({
    key,
    label,
    short,
    ...tallyOf(list(hostState?.[key])),
  })).filter((kind) => kind.total > 0);
}

// The counts of every check of a VM: { total, passing, failing }.
export function totalTally(hostState) {
  return CHECK_KINDS.reduce(
    (sum, { key }) => {
      const { total, passing, failing } = tallyOf(list(hostState?.[key]));
      return {
        total: sum.total + total,
        passing: sum.passing + passing,
        failing: sum.failing + failing,
      };
    },
    { total: 0, passing: 0, failing: 0 },
  );
}

// The targets the detail configures for a kind, once each, in order.
function configuredTargets(detail, kind) {
  if (!kind.configured) return [];
  const targets = list(detail?.configured?.[kind.configured]).map((item) =>
    kind.configured === 'custom_tests' ? item?.name : item,
  );
  return [...new Set(targets.filter((t) => typeof t === 'string'))];
}

// The rows of a kind's table: [{ target, source, configured, result, text,
// time }], result 'passed', 'failed' or 'not-checked'. Every result is a
// row, also several with one target (a custom test can write up to four);
// then each configured target that no result matched is a not-checked row.
// Networking and reachability list their results only. source is the VM a
// reachability check ran from.
export function checkRows(detail, key) {
  const kind = CHECK_KINDS.find((k) => k.key === key);
  if (!kind) return [];
  const configured = configuredTargets(detail, kind);
  const results = list(detail?.results?.[key]).map((state) => {
    const target = targetOf(kind.summary, state?.metadata);
    return {
      target,
      source: key === 'reachability' ? String(state?.metadata?.host ?? '') : '',
      configured: configured.includes(target),
      result: failed(state) ? 'failed' : 'passed',
      text: String((failed(state) ? state.error : state?.success) ?? ''),
      time: String(state?.timestamp ?? ''),
    };
  });
  const matched = new Set(results.map((row) => row.target));
  const notChecked = configured
    .filter((target) => !matched.has(target))
    .map((target) => ({
      target,
      source: '',
      configured: true,
      result: 'not-checked',
      text: '',
      time: '',
    }));
  return [...results, ...notChecked];
}

// The newest check time of a VM (RFC 3339, as the server sent it), or ''.
export function lastChecked(hostState) {
  let newest = '';
  let newestMs = -Infinity;
  for (const { key } of CHECK_KINDS) {
    for (const state of list(hostState?.[key])) {
      const ms = Date.parse(state?.timestamp);
      if (Number.isFinite(ms) && ms > newestMs) {
        newestMs = ms;
        newest = state.timestamp;
      }
    }
  }
  return newest;
}

// How each VM state of the SOH routes is shown: { label, icon, type }, type
// the Bulma color of its tag (null for gray).
export const VM_STATES = Object.freeze({
  running: { label: 'Running', icon: 'play-circle', type: 'is-success' },
  notrunning: { label: 'Not running', icon: 'stop', type: 'is-danger' },
  notboot: { label: 'Not booted', icon: 'ban', type: null },
  notdeploy: {
    label: 'Not deployed',
    icon: 'exclamation-circle',
    type: 'is-warning',
  },
  external: { label: 'External', icon: 'plug', type: null },
  delayed: { label: 'Delayed start', icon: 'hourglass-half', type: 'is-info' },
  unknown: { label: 'Unknown', icon: 'question-circle', type: null },
  stopped: { label: 'Experiment stopped', icon: 'stop', type: null },
});

// The label, icon and tag color of a VM state, Unknown for one not listed.
export function vmStateInfo(state) {
  const key = typeof state === 'string' ? state : '';
  return {
    ...(Object.hasOwn(VM_STATES, key) ? VM_STATES[key] : VM_STATES.unknown),
  };
}

// How each health is shown, with the key the head's has-health-* class uses.
const HEALTH = {
  passing: { label: 'All passing', icon: 'check-circle' },
  none: { label: 'Not checked yet', icon: 'question-circle' },
  skipped: { label: 'Not checked by SOH', icon: 'ban' },
};

// The health of a VM, from its detail ({ configured, results }), its row of
// the VM list ({ checked, checks }) or its graph node ({ soh }):
// { key: 'failing'|'passing'|'none'|'skipped', label, icon }.
export function healthOf(detailOrRow) {
  const item = isObject(detailOrRow) ? detailOrRow : {};
  const row = isObject(item.checks);
  const skipped = row
    ? item.checked === false
    : isObject(item.configured) && item.configured.checked === false;
  const tally = row ? item.checks : totalTally(item.results ?? item.soh);
  const failing = Number(tally?.failing) || 0;
  const total = Number(tally?.total) || 0;
  if (failing > 0) {
    return {
      key: 'failing',
      label: `${failing} failing`,
      icon: 'exclamation-triangle',
    };
  }
  let key = 'none';
  if (total > 0) key = 'passing';
  else if (skipped) key = 'skipped';
  return { key, ...HEALTH[key] };
}

// Why the soh app does not check a VM, from the detail's skip_reason.
export const skipText = (detail) => {
  const reason = detail?.configured?.skip_reason;
  return reason
    ? `The soh app does not check this VM: ${reason}.`
    : 'The soh app does not check this VM.';
};

// Why "Run checks" cannot run now, or '' when it can: the role may not, the
// detail has not loaded, the experiment is not running, a run is under way,
// the soh app does not check the VM, or the experiment has had no full run.
export function runBlockedReason({ detail, canTrigger, pending }) {
  if (!canTrigger) {
    return 'Your role cannot run the State of Health checks of this experiment.';
  }
  if (!isObject(detail)) return 'The VM details have not loaded yet.';
  if (!detail.started || detail.state === 'stopped') {
    return 'The experiment is not running.';
  }
  if (pending || detail.soh_running) {
    return 'A State of Health run is in progress.';
  }
  if (detail.configured?.error) {
    return 'The soh app configuration cannot be read.';
  }
  if (detail.configured?.checked === false) return skipText(detail);
  if (!detail.soh_initialized) {
    return 'Run the checks of the whole experiment first.';
  }
  return '';
}
