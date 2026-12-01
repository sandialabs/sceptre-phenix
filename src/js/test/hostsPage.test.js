// The Hosts page shows the QEMU version that minimega reports for each host
// on a line under the host name, and no line for a host without one.
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { modules, resetMocks } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/errorNotif.js', modules.errorNotif);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/websocket', modules.websocket);
vi.mock('@/utils/pageLoader.js', modules.pageLoader);

import Hosts from '@/views/Hosts.vue';
import { mountComponent, tableRows, textOf } from './helpers/mount.js';

beforeEach(() => resetMocks({ store: {} }));

const host = (name, fields) => ({
  name,
  cpus: 4,
  load: ['0.1', '0.2', '0.3'],
  memused: 1024,
  memtotal: 4096,
  diskusage: { diskphenix: 10, diskminimega: 20 },
  bandwidth: 'rx: 0.0 / tx: 0.0',
  vms: 0,
  uptime: 60,
  ...fields,
});

describe('the Hosts page', () => {
  it('shows the QEMU version of each host under its name', async () => {
    const hosts = [
      host('compute1', { qemu: '11.1.3' }),
      host('head', { qemu: '8.2.2', headnode: true }),
      // minimega could not read the version
      host('compute2', { qemu: '' }),
      // a minimega without the qemu column, as the server sent it before
      host('compute3', {}),
    ];
    const page = await mountComponent(Hosts, {
      route: '/hosts',
      data: { hosts, loaded: true },
    });

    const names = tableRows(page).map((row) => textOf(row.Name));
    expect(names).toEqual([
      'compute1 QEMU 11.1.3',
      'compute2',
      'compute3',
      'head (headnode) QEMU 8.2.2',
    ]);

    const headers = page.findAll('thead th').map(textOf);
    expect(headers).not.toContain('QEMU');
  });
});
