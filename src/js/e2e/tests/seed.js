// The seeded data of the specs that scan or drive views with data: a
// topology, a scenario, a stopped experiment and a user, created through the
// REST API (no minimega needed) and deleted when the test ends.
const crypto = require('node:crypto');
const { test: base, expect } = require('@playwright/test');

// Based on the Topology and Scenario examples in docs/content/configuration.md.
function topologyConfig(name) {
  const node = (hostname, address) => ({
    type: 'VirtualMachine',
    general: { hostname, snapshot: true },
    hardware: { os_type: 'linux', drives: [{ image: 'ubuntu.qc2' }] },
    network: {
      interfaces: [
        {
          name: 'IF0',
          vlan: 'EXP-1',
          address,
          mask: 24,
          gateway: '192.168.10.254',
          proto: 'static',
          type: 'ethernet',
        },
      ],
    },
  });
  return {
    apiVersion: 'phenix.sandia.gov/v1',
    kind: 'Topology',
    metadata: { name },
    spec: {
      nodes: [node('host-00', '192.168.10.1'), node('host-01', '192.168.10.2')],
    },
  };
}

// The scenario has the soh app, so the State of Health views have a
// configuration to show: a file on host-00 and no reachability checks.
function scenarioConfig(name, topology) {
  return {
    apiVersion: 'phenix.sandia.gov/v2',
    kind: 'Scenario',
    metadata: { name, annotations: { topology } },
    spec: {
      apps: [
        {
          name: 'protonuke',
          hosts: [{ hostname: 'host-01', metadata: { args: '-http' } }],
        },
        {
          name: 'soh',
          metadata: {
            hostFiles: { 'host-00': ['/etc/hosts'] },
            testReachability: 'off',
          },
        },
      ],
    },
  };
}

async function post(request, url, data) {
  const response = await request.post(url, { data });
  expect(response.ok(), `POST ${url}: ${await response.text()}`).toBeTruthy();
}

// Random names keep retries and parallel workers and shards apart. The UI
// limits experiment names to 15 characters.
const test = base.extend({
  seed: async ({ request }, use) => {
    const id = crypto.randomBytes(4).toString('hex');
    const seed = {
      topology: `a11y-topo-${id}`,
      scenario: `a11y-scn-${id}`,
      experiment: `a11y-${id}`,
      user: `a11y-user-${id}`,
    };
    try {
      await post(request, '/api/v1/configs', topologyConfig(seed.topology));
      await post(
        request,
        '/api/v1/configs',
        scenarioConfig(seed.scenario, seed.topology),
      );
      await post(request, '/api/v1/experiments', {
        name: seed.experiment,
        topology: seed.topology,
        scenario: seed.scenario,
      });
      await post(request, '/api/v1/users', {
        username: seed.user,
        password: 'Testpass1!',
        first_name: 'Ada',
        last_name: 'Lovelace',
        role_name: 'Global Viewer',
      });
      await use(seed);
    } finally {
      // Deleting a stopped experiment without minimega can answer an error
      // after it removed the config, so a GET checks that each one is gone.
      const paths = [
        `/api/v1/experiments/${seed.experiment}`,
        `/api/v1/configs/scenario/${seed.scenario}`,
        `/api/v1/configs/topology/${seed.topology}`,
        `/api/v1/users/${seed.user}`,
      ];
      const leftovers = [];
      for (const path of paths) {
        await request.delete(path).catch(() => {});
        const response = await request.get(path).catch(() => null);
        if (!response || response.ok()) {
          leftovers.push(path);
        }
      }
      expect.soft(leftovers, 'seeded data that cleanup left').toEqual([]);
    }
  },
});

module.exports = { test, expect };
