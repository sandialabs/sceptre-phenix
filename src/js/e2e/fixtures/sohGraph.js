// Generated State of Health graphs for the specs that stand in for the server
// with page.route: the bodies of GET /api/v1/experiments/{name}/soh (SoHNetwork)
// and GET /api/v1/experiments/{name}/soh/vms/{vm} (SoHVMDetail), as
// src/go/web/public/docs/openapi.yml gives them. The same arguments always
// give the same bodies.

const CHECKED_AT = '2026-12-01T14:03:40Z';

// The custom style one VM has: a fill, a stroke and a dashed line.
const STYLED = {
  fill: '#123456',
  stroke: '#abcdef',
  css: 'fill: #123456; stroke: #abcdef; stroke-dasharray: 3 2.236; ',
};

// The progress of a run in its files phase.
const PROGRESS = {
  operation: 'soh',
  percent: 0.42,
  phase: 'files',
  done: 3,
  total: 12,
  step: '',
};

const vmName = (i) => (i === 0 ? 'core' : `host-${String(i).padStart(3, '0')}`);
const vlanName = (v) => `VLAN-${v + 1}`;

// What the generator makes of VM i: its image, status and checks. VM 0 is a
// router on every VLAN, every fifth VM fails a service, VM 3 has the custom
// style and passes its checks.
function vmShape(i) {
  let status = 'running';
  if (i % 11 === 4) status = 'notrunning';
  else if (i % 13 === 6) status = 'notboot';
  const failing = i % 5 === 1;
  const checked = status === 'running' && i % 4 !== 2;
  return {
    image: i === 0 ? 'Router' : i % 3 === 2 ? 'windows' : 'linux',
    status,
    failing: checked && failing,
    checked,
    styled: i === 3,
  };
}

const state = (metadata, error = '') => ({
  metadata,
  timestamp: CHECKED_AT,
  success: error ? '' : 'ok',
  error,
});

// The HostState of VM i, or null when the generator gives it no results.
function hostState(i, ip) {
  const shape = vmShape(i);
  if (!shape.checked) return null;
  return {
    hostname: vmName(i),
    cpuLoad: '0.12',
    errors: shape.failing,
    networking: [state({ ip })],
    files: [state({ path: '/etc/hosts' }), state({ path: '/etc/motd' })],
    services: [
      state({ service: 'sshd' }),
      shape.failing
        ? state({ service: 'nginx' }, 'nginx is not running')
        : state({ service: 'cron' }),
    ],
  };
}

// The address of VM i on VLAN v.
const ipOf = (i, v) => `10.${v}.${Math.floor(i / 250)}.${(i % 250) + 1}`;

// The SoHNetwork of a running experiment with `vms` VMs on `vlans` VLANs:
// VM 0 is a router on every VLAN and each other VM is on one VLAN. With
// `running` set, soh_running is true and soh_progress is a run in progress.
function sohNetwork({ vms, vlans = 4, running = false }) {
  const nodes = [];
  const edges = [];
  const link = (source, target) =>
    edges.push({ id: edges.length, source, target, length: 150 });
  const vlanId = (v) => vms + 1 + v;
  for (let i = 0; i < vms; i++) {
    const shape = vmShape(i);
    const on = i === 0 ? [...Array(vlans).keys()] : [i % vlans];
    nodes.push({
      id: i,
      label: vmName(i),
      image: shape.image,
      tags: shape.styled ? { __sohStyle: STYLED.css } : {},
      status: shape.status,
      soh: hostState(i, ipOf(i, on[0])),
      ips: on.map((v) => ipOf(i, v)),
    });
    for (const v of on) link(i, vlanId(v));
  }
  for (let v = 0; v < vlans; v++) {
    nodes.push({
      id: vlanId(v),
      label: vlanName(v),
      image: 'switch',
      tags: {},
      status: 'ignore',
      soh: null,
      ips: [],
    });
  }
  return {
    started: true,
    soh_disabled: false,
    soh_initialized: true,
    soh_running: running,
    nodes,
    edges,
    hosts: [],
    host_flows: [],
    ...(running && { soh_progress: PROGRESS }),
  };
}

// The SoHVMDetail of the VM `name` of the network.
function sohVmDetail(network, name) {
  const node = network.nodes.find((n) => n.label === name);
  if (!node || node.image === 'switch') return null;
  const i = node.id;
  const shape = vmShape(i);
  const kind = node.image === 'Router' ? 'router' : 'vm';
  const networks = network.edges
    .filter((e) => e.source === i)
    .map((e) => network.nodes.find((n) => n.id === e.target).label);
  return {
    name,
    state: shape.status,
    kind,
    os_type: kind === 'vm' ? node.image : 'linux',
    host: 'compute1',
    ips: node.ips,
    networks,
    tags: node.tags,
    started: true,
    soh_disabled: false,
    soh_initialized: true,
    soh_running: network.soh_running,
    ...(network.soh_running && { soh_progress: network.soh_progress }),
    last_run: CHECKED_AT,
    configured: {
      checked: shape.status !== 'notboot',
      skip_reason: shape.status === 'notboot' ? 'do not boot' : '',
      interfaces: node.ips.map((address, n) => ({
        name: `eth${n}`,
        vlan: networks[n],
        address,
        proto: 'static',
      })),
      network_config: true,
      reachability: 'off',
      custom_reachability: [],
      files: ['/etc/hosts', '/etc/motd'],
      files_absent: [],
      services: ['sshd', shape.failing ? 'nginx' : 'cron'],
      processes: [],
      ports: [],
      containers: [],
      custom_tests: [],
      cpu_load: shape.status !== 'notboot',
    },
    results: node.soh,
  };
}

module.exports = { PROGRESS, STYLED, sohNetwork, sohVmDetail, vmName };
