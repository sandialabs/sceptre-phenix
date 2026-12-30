// One check result in the HostState shape, passed or failed.
const check = (metadata, error = '') => ({
  metadata,
  timestamp: '2026-12-01T14:03:40Z',
  success: error ? '' : 'ok',
  error,
});

// A small State of Health graph in the /soh response shape: a firewall and
// a router, four VLANs, single-homed hosts, one multi-homed host. Every VM
// has an address; corp-0 passes its checks, the historian fails one, and
// corp-5 has a custom style.
export function sohFixture() {
  const nodes = [
    {
      id: 0,
      label: 'fw',
      image: 'Firewall',
      tags: {},
      status: 'running',
      soh: null,
      ips: ['10.0.0.1', '10.0.1.1'],
    },
    {
      id: 1,
      label: 'rtr',
      image: 'Router',
      tags: {},
      status: 'running',
      soh: null,
      ips: ['10.0.1.2', '10.0.2.1', '10.0.3.1'],
    },
  ];
  const edges = [];
  const vlans = ['internet', 'dmz', 'corp', 'ot'];
  let id = 100;
  const vlanIds = {};
  for (const v of vlans) {
    vlanIds[v] = id;
    nodes.push({
      id: id++,
      label: v,
      image: 'switch',
      tags: {},
      status: 'ignore',
      soh: null,
      ips: [],
    });
  }
  const link = (s, t) =>
    edges.push({ id: edges.length, source: s, target: t, length: 150 });
  link(0, vlanIds.internet);
  link(0, vlanIds.dmz);
  link(1, vlanIds.dmz);
  link(1, vlanIds.corp);
  link(1, vlanIds.ot);
  const statuses = [
    'running',
    'notrunning',
    'notboot',
    'notdeploy',
    'external',
  ];
  let h = 2;
  for (const [v, n] of [
    ['dmz', 3],
    ['corp', 9],
    ['ot', 4],
  ]) {
    for (let i = 0; i < n; i++) {
      nodes.push({
        id: h,
        label: `${v}-${i}`,
        image: i % 2 ? 'windows' : 'linux',
        tags: {},
        status: statuses[h % statuses.length],
        soh: null,
        ips: [`10.1.${h}.10`],
      });
      link(h, vlanIds[v]);
      h++;
    }
  }
  // multi-homed historian between corp and ot
  nodes.push({
    id: h,
    label: 'historian',
    image: 'centos',
    tags: {},
    status: 'running',
    soh: {
      hostname: 'historian',
      cpuLoad: '0.12',
      errors: true,
      networking: [check({ ip: '10.1.18.10' })],
      services: [
        check({ service: 'historian' }),
        check({ service: 'opc' }, 'opc is not running'),
      ],
    },
    ips: ['10.1.18.10', '10.1.18.11'],
  });
  link(h, vlanIds.corp);
  link(h, vlanIds.ot);
  const byLabel = (label) => nodes.find((n) => n.label === label);
  byLabel('corp-0').soh = {
    hostname: 'corp-0',
    cpuLoad: '0.05',
    errors: false,
    files: [check({ path: '/etc/motd' }), check({ path: '/etc/hosts' })],
  };
  byLabel('corp-5').tags = {
    __sohStyle: 'fill: #123456; stroke: #abcdef; stroke-dasharray: 3 2.236; ',
  };
  return { nodes, edges };
}
