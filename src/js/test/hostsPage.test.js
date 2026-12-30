// The Hosts page: its columns, tags and QEMU versions, commit colors, the
// totals and the Problems filter, the search, the sorts, and the VM list each
// row opens.
import { flushPromises } from '@vue/test-utils';
import { nextTick } from 'vue';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { axios, modules, rbac, resetMocks } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/errorNotif.js', modules.errorNotif);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/websocket', modules.websocket);

import {
  cachePage,
  clearPageCache,
  invalidatePages,
} from '@/utils/pageCache.js';
import { forgetServer, RESOURCES } from '@/utils/freshness.js';
import Hosts from '@/views/Hosts.vue';
import { deferredGets } from './helpers/async.js';
import { httpError } from './helpers/fixtures.js';
import {
  buttons,
  byLabel,
  mountPage,
  tableRows,
  textOf,
  tooltipButtons,
} from './helpers/mount.js';
import { allowAll, denyOnly } from './helpers/permissions.js';

// a host as GET /hosts gives it, under 65% on every usage
const host = (name, fields = {}) => ({
  name,
  cpus: 8,
  cpucommit: 4,
  load: ['1.00', '1.00', '1.00'],
  memused: 1024,
  memtotal: 8192,
  memcommit: 2048,
  tx: 1.5,
  rx: 2.5,
  bandwidth: 'rx: 2.5 / tx: 1.5',
  diskusage: { diskphenix: 10, diskminimega: 20 },
  netcommit: 3,
  vms: 0,
  uptime: 3600,
  schedulable: true,
  headnode: false,
  ...fields,
});

// a running VM as GET /vms gives it
const vm = (host, experiment, name, fields = {}) => ({
  host,
  experiment,
  name,
  state: 'RUNNING',
  running: true,
  cpus: 2,
  ram: 4096,
  uptime: 90,
  ...fields,
});

const requests = () => axios.get.mock.calls.map(([url]) => url);
const vmRequests = () => requests().filter((url) => url === 'vms');

// answers GET /hosts with hosts and GET /vms with vms
function serve(hosts, vms = []) {
  axios.get.mockImplementation(async (url) => {
    if (url === 'hosts') return { data: { hosts } };
    if (url === 'vms') return { data: { vms, total: vms.length } };
    throw new Error(`unexpected GET ${url}`);
  });
}

// the page once it shows hosts (and has the VMs vms to list)
async function page(hosts, vms = []) {
  serve(hosts, vms);
  return mountPage(Hosts, { route: '/hosts', attachTo: document.body });
}

beforeEach(() => {
  resetMocks({ store: { token: 't', features: [], role: null } });
  clearPageCache();
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
});

afterEach(() => {
  forgetServer();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const names = (wrapper) =>
  tableRows(wrapper).map((cells) => textOf(cells.Name.find('.host-name')));
const headers = (wrapper) =>
  wrapper.findAll('.b-table thead th').map((th) => th);
const header = (wrapper, start) =>
  headers(wrapper).find((th) => textOf(th).startsWith(start));
const stat = (wrapper, key) => textOf(wrapper.find(`.stat-${key} dd`));
const problemsButton = (wrapper) => wrapper.find('.stat-problems button');
const toggle = (wrapper, name) => byLabel(wrapper, `VMs on ${name}`);

async function searchFor(wrapper, text) {
  await wrapper.find('input[aria-label="Find a Host"]').setValue(text);
  await nextTick();
}

async function open(wrapper, name) {
  await toggle(wrapper, name).trigger('click');
  await flushPromises();
}

const detail = (wrapper) => wrapper.findAll('tr.detail');

describe('the table', () => {
  it('shows the columns in order, with RAM and the network rates merged', async () => {
    const wrapper = await page([host('h1')]);
    expect(
      headers(wrapper).map((th) => textOf(th).replace(/ \(.*\)$/, '')),
    ).toEqual([
      'Name',
      'CPUs',
      'CPU Commit',
      'Load',
      'RAM',
      'RAM Commit',
      'Disk Used phenix / minimega base',
      'Network Rx / Tx MB/s',
      'Interfaces',
      'VMs',
      'Uptime',
    ]);
    const [cells] = tableRows(wrapper);
    expect(textOf(cells.RAM)).toBe('1.0 GiB / 8.0 GiB');
    expect(cells.RAM.find('.tag').classes()).toContain('is-success');
    expect(textOf(cells.Network)).toBe('2.5 / 1.5');
    expect(textOf(cells.Interfaces)).toBe('3');
    expect(textOf(cells['RAM Commit'])).toBe('2.0 GiB (25%)');
    expect(cells.Bandwidth).toBeUndefined();
  });

  it('explains Interfaces in its heading, also to screen readers', async () => {
    const wrapper = await page([host('h1')]);
    const th = header(wrapper, 'Interfaces');
    expect(textOf(th.find('.is-sr-only'))).toBe(
      '(Network interfaces of the VMs on this host)',
    );
    const tip = th.findComponent({ name: 'BTooltip' });
    expect(tip.props('label')).toBe(
      'Network interfaces of the VMs on this host',
    );
    expect(tip.vm.isActive).toBe(false);
    th.element.focus();
    await nextTick();
    expect(tip.vm.isActive).toBe(true);
    await th.trigger('keydown', { key: 'Escape' });
    await th.trigger('keyup', { key: 'Escape' });
    expect(tip.vm.isActive).toBe(false);
    th.element.blur();
    th.element.focus();
    await nextTick();
    expect(tip.vm.isActive).toBe(true);
    th.element.blur();
    await nextTick();
    expect(tip.vm.isActive).toBe(false);
  });

  it.each([
    [false, true, ['Schedulable']],
    [true, true, ['Head node', 'Schedulable']],
    [false, false, ['Not schedulable']],
    [true, false, ['Head node', 'Not schedulable']],
  ])(
    'tags a host (head node %s, schedulable %s) as %o',
    async (headnode, schedulable, tags) => {
      const wrapper = await page([host('h1', { headnode, schedulable })]);
      const [cells] = tableRows(wrapper);
      expect(cells.Name.findAll('.tag').map(textOf)).toEqual(tags);
      expect(textOf(cells.Name.find('.host-name'))).toBe('h1');
      // words apart, as a screen reader reads the cell
      const description = cells.Name.find('.is-sr-only');
      const said = description.exists() ? ` ${textOf(description)}` : '';
      expect(textOf(cells.Name)).toBe(['h1', ...tags].join(' ') + said);
    },
  );

  it('shows the QEMU version of each host under its name', async () => {
    const wrapper = await page([
      host('compute1', { qemu: '11.1.3' }),
      host('head', { qemu: '8.2.2', headnode: true }),
      // minimega could not read the version
      host('compute2', { qemu: '' }),
      // a minimega without the qemu column, as the server sent it before
      host('compute3'),
    ]);
    expect(
      tableRows(wrapper).map((cells) => {
        const qemu = cells.Name.find('.host-qemu');
        return qemu.exists() ? textOf(qemu) : null;
      }),
    ).toEqual(['QEMU 11.1.3', null, null, 'QEMU 8.2.2']);
    expect(names(wrapper)).toEqual([
      'compute1',
      'compute2',
      'compute3',
      'head',
    ]);
    // words apart, as a screen reader reads the cell
    expect(textOf(tableRows(wrapper)[0].Name)).toBe(
      'compute1 QEMU 11.1.3 Schedulable',
    );
    expect(headers(wrapper).map(textOf)).not.toContain('QEMU');
  });

  it('explains Not schedulable on hover, focus and to screen readers', async () => {
    const wrapper = await page([host('h1', { schedulable: false })]);
    const [tip] = tooltipButtons(wrapper);
    const text =
      'The schedulers place no VMs on this host by default. An experiment ' +
      'with the deploy mode all or only-headnode still runs VMs here.';
    expect(tip.tooltip).toBe(text);
    expect(textOf(tip.control)).toBe('Not schedulable');
    const id = tip.control.attributes('aria-describedby');
    expect(textOf(wrapper.find(`[id="${id}"]`))).toBe(text);

    const component = wrapper
      .findAllComponents({ name: 'BTooltip' })
      .find((t) => t.props('label') === text);
    tip.control.element.focus();
    await nextTick();
    expect(component.vm.isActive).toBe(true);
    await tip.control.trigger('keydown', { key: 'Escape' });
    await tip.control.trigger('keyup', { key: 'Escape' });
    expect(component.vm.isActive).toBe(false);
  });

  it.each([
    ['CPU Commit', { cpucommit: 8, cpus: 8 }, '8 (100%)', ''],
    ['CPU Commit', { cpucommit: 12, cpus: 8 }, '12 (150%)', 'is-warning'],
    ['CPU Commit', { cpucommit: 16, cpus: 8 }, '16 (200%)', 'is-warning'],
    ['CPU Commit', { cpucommit: 17, cpus: 8 }, '17 (213%)', 'is-danger'],
    ['CPU Commit', { cpucommit: 6, cpus: 0 }, '6', ''],
    ['RAM Commit', { memcommit: 850, memtotal: 1000 }, '850.0 MiB (85%)', ''],
    [
      'RAM Commit',
      { memcommit: 860, memtotal: 1000 },
      '860.0 MiB (86%)',
      'is-warning',
    ],
    [
      'RAM Commit',
      { memcommit: 1000, memtotal: 1000 },
      '1000.0 MiB (100%)',
      'is-warning',
    ],
    [
      'RAM Commit',
      { memcommit: 1010, memtotal: 1000 },
      '1010.0 MiB (101%)',
      'is-danger',
    ],
  ])('shows %s %o as %s, colored %s', async (column, fields, text, tone) => {
    const wrapper = await page([host('h1', fields)]);
    const tag = tableRows(wrapper)[0][column].find('.tag');
    expect(textOf(tag)).toBe(text);
    const tones = tag
      .classes()
      .filter((c) => ['is-warning', 'is-danger', 'is-success'].includes(c));
    expect(tones).toEqual(tone ? [tone] : []);
  });

  // by the raw 1-minute load the order is idle, busy, big
  it.each([
    ['Load', ['idle', 'big', 'busy']],
    ['Disk Used', ['idle', 'busy', 'big']],
  ])('sorts by %s after a click on its heading', async (column, order) => {
    const wrapper = await page([
      host('busy', {
        cpus: 2,
        load: ['1.50', '0', '0'],
        diskusage: { diskphenix: 10, diskminimega: 40 },
      }),
      host('idle', {
        cpus: 4,
        load: ['0.10', '9', '9'],
        diskusage: { diskphenix: 5, diskminimega: 5 },
      }),
      host('big', {
        cpus: 64,
        load: ['20.00', '0', '0'],
        diskusage: { diskphenix: 90, diskminimega: 0 },
      }),
    ]);
    await header(wrapper, column).trigger('click');
    await nextTick();
    expect(names(wrapper)).toEqual(order);
    await header(wrapper, column).trigger('click');
    await nextTick();
    expect(names(wrapper)).toEqual([...order].reverse());
  });

  it.each(['Disk Used', 'Network', 'Interfaces'])(
    'shows the sort arrow on the %s heading alone after a click on it',
    async (column) => {
      const wrapper = await page([host('h1'), host('h2')]);
      const arrows = () =>
        headers(wrapper)
          .map((th) => [th, th.find('.sort-icon:not(.is-invisible)')])
          .filter(([, icon]) => icon.exists())
          .map(([th, icon]) => [th.element, icon.classes('is-desc')]);
      const heading = header(wrapper, column);
      await heading.trigger('click');
      await nextTick();
      expect(arrows()).toEqual([[heading.element, false]]);
      await heading.trigger('click');
      await nextTick();
      expect(arrows()).toEqual([[heading.element, true]]);
    },
  );
});

describe('the totals and the filters', () => {
  const hosts = () => [
    host('compute1', { cpus: 8, memused: 7000, memtotal: 8192, vms: 3 }),
    host('compute2', { cpus: 16, vms: 2 }),
    host('storage', {
      cpus: 4,
      diskusage: { diskphenix: 70, diskminimega: 0 },
    }),
  ];

  it('counts every host, also while a search hides some', async () => {
    const wrapper = await page(hosts());
    await searchFor(wrapper, 'storage');
    expect(names(wrapper)).toEqual(['storage']);
    expect(stat(wrapper, 'hosts')).toBe('3');
    expect(stat(wrapper, 'cpus')).toBe('28');
    expect(stat(wrapper, 'ram')).toBe('8.8 GiB of 24.0 GiB');
    expect(stat(wrapper, 'vms')).toBe('5');
    expect(stat(wrapper, 'problems')).toBe('2');
  });

  it('shows only the hosts with a problem while Problems is pressed', async () => {
    const wrapper = await page(hosts());
    const button = problemsButton(wrapper);
    expect(button.attributes('aria-pressed')).toBe('false');
    expect(button.attributes('title')).toBe(
      'Show only the hosts with a problem',
    );
    await button.trigger('click');
    expect(problemsButton(wrapper).attributes('aria-pressed')).toBe('true');
    expect(names(wrapper)).toEqual(['compute1', 'storage']);
    await problemsButton(wrapper).trigger('click');
    expect(problemsButton(wrapper).attributes('aria-pressed')).toBe('false');
    expect(names(wrapper)).toEqual(['compute1', 'compute2', 'storage']);
  });

  it('finds hosts by a part of the name in any case', async () => {
    const wrapper = await page(hosts());
    await searchFor(wrapper, 'COMPUTE');
    expect(names(wrapper)).toEqual(['compute1', 'compute2']);
  });

  it('clears the search and the Problems filter together', async () => {
    const wrapper = await page(hosts());
    expect(byLabel(wrapper, 'Clear host search').exists()).toBe(false);
    await searchFor(wrapper, 'compute2');
    expect(byLabel(wrapper, 'Clear host search').exists()).toBe(true);
    await problemsButton(wrapper).trigger('click');
    const clear = byLabel(
      wrapper,
      'Clear the host search and the problems filter',
    );
    await clear.trigger('click');
    await nextTick();
    expect(names(wrapper)).toEqual(['compute1', 'compute2', 'storage']);
    expect(problemsButton(wrapper).attributes('aria-pressed')).toBe('false');
    expect(wrapper.find('input[aria-label="Find a Host"]').element.value).toBe(
      '',
    );
  });

  it.each([
    ['a search', 'nothing', false, 'No hosts match your search'],
    ['the filter', '', true, 'No hosts have a problem'],
    ['both', 'compute2', true, 'No hosts with a problem match your search'],
  ])('says when %s hides every host', async (_, search, filter, text) => {
    const wrapper = await page([host('compute2')]);
    if (search) await searchFor(wrapper, search);
    if (filter) await problemsButton(wrapper).trigger('click');
    expect(textOf(wrapper.find('.b-table tbody'))).toBe(text);
  });

  it('says so when the cluster has no hosts', async () => {
    const wrapper = await page([]);
    expect(textOf(wrapper.find('.b-table tbody'))).toBe('No hosts found');
  });

  it('shows … for each total before the hosts load', async () => {
    axios.get.mockReturnValue(new Promise(() => {}));
    const wrapper = await mountPage(Hosts, { route: '/hosts' });
    expect(stat(wrapper, 'hosts')).toBe('…');
    expect(stat(wrapper, 'problems')).toBe('…');
    expect(stat(wrapper, 'ram')).toBe('…');
  });
});

describe('the VMs of a host', () => {
  const hosts = () => [
    host('h1', { vms: 5 }),
    host('h2', { vms: 1 }),
    host('h3', { vms: 0 }),
  ];
  const vms = () => [
    vm('h1', 'zeta', 'web'),
    vm('h1', 'alpha', 'db', { cpus: 4, ram: 8192, uptime: 7200 }),
    vm('h1', 'alpha', 'app'),
    vm('h3', 'alpha', 'ghost'),
  ];

  it('asks only for the hosts as the page opens', async () => {
    await page(hosts(), vms());
    expect(requests()).toEqual(['hosts']);
  });

  it.each([
    ['with VMs and the vms list permission', 2, allowAll, true],
    ['without VMs', 0, allowAll, false],
    ['without the vms list permission', 2, denyOnly(['vms', 'list']), false],
  ])('offers a toggle on a host %s: %s', async (_, count, role, shown) => {
    rbac.allowed = role;
    const wrapper = await page([host('h1', { vms: count })]);
    expect(toggle(wrapper, 'h1').exists()).toBe(shown);
  });

  it('loads the VMs once, at the first row that opens', async () => {
    const wrapper = await page(hosts(), vms());
    await open(wrapper, 'h1');
    expect(vmRequests()).toHaveLength(1);
    await open(wrapper, 'h2');
    expect(vmRequests()).toHaveLength(1);
    expect(detail(wrapper)).toHaveLength(2);
  });

  it('opens from a recent VM tiles list without a request', async () => {
    cachePage('vmtiles', vms());
    const wrapper = await page(hosts());
    await open(wrapper, 'h1');
    expect(vmRequests()).toEqual([]);
    expect(textOf(detail(wrapper)[0])).toContain('web');
  });

  it.each([
    ['experiment', 'alpha'],
    ['experiment/vm', 'alpha/db'],
  ])('loads the VMs again after an %s message', async (type, name) => {
    cachePage('vmtiles', vms());
    invalidatePages({ resource: { type, name, action: 'stop' } });
    const wrapper = await page(hosts(), [vm('h1', 'zeta', 'web')]);
    await open(wrapper, 'h1');
    expect(vmRequests()).toHaveLength(1);
    expect(textOf(detail(wrapper)[0])).not.toContain('alpha');
  });

  it('keeps the focus on the toggle as the row opens and closes', async () => {
    const wrapper = await page(hosts(), vms());
    const button = toggle(wrapper, 'h1');
    button.element.focus();
    await open(wrapper, 'h1');
    expect(toggle(wrapper, 'h1').attributes('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(button.element);
    await open(wrapper, 'h1');
    expect(toggle(wrapper, 'h1').attributes('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(button.element);
  });

  it('moves the row of a host and its open VM list as the table sorts', async () => {
    const wrapper = await page(
      [host('a', { cpus: 16, vms: 1 }), host('b', { cpus: 4, vms: 1 })],
      [vm('a', 'e', 'x')],
    );
    await open(wrapper, 'a');
    const row = toggle(wrapper, 'a').element.closest('tr');
    const [list] = detail(wrapper);
    await header(wrapper, 'CPUs').trigger('click');
    await nextTick();
    expect(names(wrapper)).toEqual(['b', 'a']);
    expect(toggle(wrapper, 'a').element.closest('tr')).toBe(row);
    expect(detail(wrapper)[0].element).toBe(list.element);
  });

  it('lists the VMs by experiment, with links to each', async () => {
    rbac.allowed = denyOnly(['experiments', 'get', 'zeta']);
    const wrapper = await page(hosts(), vms());
    await open(wrapper, 'h1');
    const groups = detail(wrapper)[0].findAll('.vm-group');
    expect(groups.map((g) => textOf(g.find('.vm-group-head')))).toEqual([
      'alpha 2 VMs',
      'zeta 1 VM',
    ]);
    const [alpha, zeta] = groups;
    expect(alpha.find('.vm-group-head a').attributes('href')).toBe(
      '/experiment/alpha',
    );
    expect(zeta.find('.vm-group-head a').exists()).toBe(false);
    expect(textOf(alpha.find('caption'))).toBe('VMs of alpha on h1');
    expect(
      alpha.findAll('tbody tr').map((tr) => tr.findAll('td').map(textOf)),
    ).toEqual([
      ['app', 'RUNNING', '2', '4.0 GiB', '00:01:30'],
      ['db', 'RUNNING', '4', '8.0 GiB', '02:00:00'],
    ]);
    expect(alpha.findAll('tbody a').map((a) => a.attributes('href'))).toEqual([
      '/experiment/alpha?vm=app',
      '/experiment/alpha?vm=db',
    ]);
    expect(zeta.find('tbody a').exists()).toBe(false);
  });

  it('counts the VMs of the host that it does not list', async () => {
    const wrapper = await page(hosts(), vms());
    await open(wrapper, 'h1');
    expect(textOf(detail(wrapper)[0].find('.vm-note'))).toBe(
      '2 more VMs on this host are not listed: they do not run, are not ' +
        'part of a running experiment, or are not visible to your role.',
    );
  });

  it('shows only the not-listed line for a host with no listed VM', async () => {
    const wrapper = await page(hosts(), vms());
    await open(wrapper, 'h2');
    const row = detail(wrapper)[0];
    expect(row.find('.vm-group').exists()).toBe(false);
    expect(textOf(row)).toBe(
      '1 more VM on this host is not listed: it does not run, is not ' +
        'part of a running experiment, or is not visible to your role.',
    );
  });

  it('says it is loading, and offers a retry when the request fails', async () => {
    const wrapper = await page(hosts());
    const calls = deferredGets(axios.get);
    await toggle(wrapper, 'h1').trigger('click');
    await nextTick();
    expect(textOf(detail(wrapper)[0])).toBe('Loading VMs…');

    calls[0].reject(httpError(500, 'minimega is busy'));
    await flushPromises();
    expect(textOf(detail(wrapper)[0])).toBe('Could not load the VMs. Retry');
    // the host table stays
    expect(names(wrapper)).toEqual(['h1', 'h2', 'h3']);

    await detail(wrapper)[0]
      .findAll('button')
      .find((b) => textOf(b) === 'Retry')
      .trigger('click');
    await nextTick();
    expect(calls.map((c) => c.url)).toEqual(['vms', 'vms']);
    calls[1].resolve({ data: { vms: vms() } });
    await flushPromises();
    expect(buttons(detail(wrapper)[0])).not.toContain('Retry');
    expect(textOf(detail(wrapper)[0])).toContain('alpha 2 VMs');
  });
});

describe('the VM list while rows are open', () => {
  const pollMs = RESOURCES.vmtiles.pollMs;
  const hosts = () => [host('h1', { vms: 1 }), host('h2', { vms: 1 })];
  const vms = () => [vm('h1', 'e', 'a'), vm('h2', 'e', 'b')];

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
  });

  it('reloads at the VM tiles rate while a row is open, and stops when none is', async () => {
    const wrapper = await page(hosts(), vms());
    const timers = vi.getTimerCount();
    await open(wrapper, 'h1');
    expect(vmRequests()).toHaveLength(1);
    expect(vi.getTimerCount()).toBe(timers + 1);
    vi.advanceTimersByTime(pollMs);
    await flushPromises();
    expect(vmRequests()).toHaveLength(2);

    await open(wrapper, 'h1');
    // the poll's timer is gone, not only idle
    expect(vi.getTimerCount()).toBe(timers);
    vi.advanceTimersByTime(3 * pollMs);
    await flushPromises();
    expect(vmRequests()).toHaveLength(2);
  });

  it('asks the server again at a poll, also with a recent list', async () => {
    const wrapper = await page(hosts());
    const calls = deferredGets(axios.get);
    await toggle(wrapper, 'h1').trigger('click');
    vi.advanceTimersByTime(1000);
    calls[0].resolve({ data: { vms: vms() } });
    await flushPromises();
    // the list is under a minute old as the poll comes
    vi.advanceTimersByTime(pollMs - 1000 + 1);
    await flushPromises();
    expect(calls.filter((c) => c.url === 'vms')).toHaveLength(2);
  });

  it('keeps the list it shows when a poll fails', async () => {
    const wrapper = await page(hosts(), vms());
    await open(wrapper, 'h1');
    const calls = deferredGets(axios.get);
    vi.advanceTimersByTime(pollMs);
    await flushPromises();
    calls.find((c) => c.url === 'vms').reject(httpError(500, 'busy'));
    await flushPromises();
    expect(textOf(detail(wrapper)[0])).toContain('e 1 VM');
    expect(buttons(detail(wrapper)[0])).not.toContain('Retry');
  });

  it('shows nothing that loads after the page is left', async () => {
    const wrapper = await page(hosts());
    const calls = deferredGets(axios.get);
    await toggle(wrapper, 'h1').trigger('click');
    await nextTick();
    wrapper.unmount();
    calls[0].resolve({ data: { vms: vms() } });
    await flushPromises();
    expect(wrapper.vm.vmGroups.size).toBe(0);
    expect(wrapper.vm.vmState).toBe('loading');
  });

  it('loads the list again when a row opens after all were closed', async () => {
    const wrapper = await page(hosts(), vms());
    await open(wrapper, 'h1');
    await open(wrapper, 'h1');
    serve(hosts(), [...vms(), vm('h1', 'e', 'new')]);
    vi.advanceTimersByTime(10 * pollMs);
    await flushPromises();
    expect(vmRequests()).toHaveLength(1);
    await open(wrapper, 'h1');
    expect(vmRequests()).toHaveLength(2);
    expect(textOf(detail(wrapper)[0])).toContain('new');
  });

  it.each([
    ['has no VMs now', [host('h1', { vms: 0 }), host('h2', { vms: 1 })]],
    ['left the host list', [host('h2', { vms: 1 })]],
  ])('closes the row of a host that %s', async (_, later) => {
    const wrapper = await page(hosts(), vms());
    const timers = vi.getTimerCount();
    await open(wrapper, 'h1');
    serve(later, vms());
    vi.advanceTimersByTime(RESOURCES.hosts.pollMs);
    await flushPromises();
    expect(wrapper.vm.opened).toEqual([]);
    expect(detail(wrapper)).toHaveLength(0);
    expect(vi.getTimerCount()).toBe(timers);
    vi.advanceTimersByTime(3 * pollMs);
    await flushPromises();
    expect(vmRequests()).toHaveLength(1);
  });

  it('asks nothing while the page is hidden', async () => {
    const wrapper = await page(hosts(), vms());
    await open(wrapper, 'h1');
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    vi.advanceTimersByTime(3 * pollMs);
    await flushPromises();
    expect(vmRequests()).toHaveLength(1);
  });

  it('stops reloading once the page is left', async () => {
    const wrapper = await page(hosts(), vms());
    await open(wrapper, 'h1');
    wrapper.unmount();
    vi.advanceTimersByTime(3 * pollMs);
    await flushPromises();
    expect(vmRequests()).toHaveLength(1);
  });
});

describe('Expand all and Collapse all', () => {
  const pollMs = RESOURCES.vmtiles.pollMs;
  const hosts = () => [
    host('h1', { vms: 1 }),
    host('h2', { vms: 1, memused: 7900, memtotal: 8192 }),
    host('h3', { vms: 0 }),
  ];
  const vms = () => [vm('h1', 'e', 'a'), vm('h2', 'e', 'b')];
  const allButton = (wrapper) =>
    wrapper
      .findAll('.hosts-toolbar button')
      .find((b) => ['Expand all', 'Collapse all'].includes(textOf(b))) ??
    wrapper.find('.no-such-button');
  const expanded = (wrapper, name) =>
    toggle(wrapper, name).attributes('aria-expanded');

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
  });

  async function clickAll(wrapper) {
    await allButton(wrapper).trigger('click');
    await flushPromises();
  }

  it('opens every row that can open, with one VM list request', async () => {
    const wrapper = await page(hosts(), vms());
    const button = allButton(wrapper);
    expect(textOf(button)).toBe('Expand all');
    expect(button.attributes('aria-label')).toBe('Expand all VM lists');
    expect(button.attributes('aria-expanded')).toBe('false');
    button.element.focus();
    await clickAll(wrapper);
    expect(expanded(wrapper, 'h1')).toBe('true');
    expect(expanded(wrapper, 'h2')).toBe('true');
    expect(toggle(wrapper, 'h3').exists()).toBe(false);
    expect(detail(wrapper)).toHaveLength(2);
    expect(vmRequests()).toHaveLength(1);
    expect(document.activeElement).toBe(button.element);
  });

  it('opens the closed rows when only some are open', async () => {
    const wrapper = await page(hosts(), vms());
    await open(wrapper, 'h1');
    expect(textOf(allButton(wrapper))).toBe('Expand all');
    await clickAll(wrapper);
    expect(expanded(wrapper, 'h2')).toBe('true');
    expect(detail(wrapper)).toHaveLength(2);
    expect(vmRequests()).toHaveLength(1);
  });

  it('reads Collapse all once every row is open, and closes them and the poll', async () => {
    const wrapper = await page(hosts(), vms());
    const timers = vi.getTimerCount();
    await clickAll(wrapper);
    const button = allButton(wrapper);
    expect(textOf(button)).toBe('Collapse all');
    expect(button.attributes('aria-label')).toBe('Collapse all VM lists');
    expect(button.attributes('aria-expanded')).toBe('true');
    expect(vi.getTimerCount()).toBe(timers + 1);
    vi.advanceTimersByTime(pollMs);
    await flushPromises();
    expect(vmRequests()).toHaveLength(2);

    button.element.focus();
    await clickAll(wrapper);
    expect(expanded(wrapper, 'h1')).toBe('false');
    expect(expanded(wrapper, 'h2')).toBe('false');
    expect(detail(wrapper)).toHaveLength(0);
    expect(textOf(allButton(wrapper))).toBe('Expand all');
    expect(document.activeElement).toBe(button.element);
    expect(vi.getTimerCount()).toBe(timers);
    vi.advanceTimersByTime(3 * pollMs);
    await flushPromises();
    expect(vmRequests()).toHaveLength(2);
  });

  it('closes with Collapse all also the open rows that a search hides', async () => {
    const wrapper = await page(hosts(), vms());
    const timers = vi.getTimerCount();
    await open(wrapper, 'h1');
    await searchFor(wrapper, 'h2');
    await clickAll(wrapper);
    expect(textOf(allButton(wrapper))).toBe('Collapse all');
    await clickAll(wrapper);
    await byLabel(wrapper, 'Clear host search').trigger('click');
    await nextTick();
    expect(expanded(wrapper, 'h1')).toBe('false');
    expect(expanded(wrapper, 'h2')).toBe('false');
    expect(detail(wrapper)).toHaveLength(0);
    const sent = vmRequests().length;
    vi.advanceTimersByTime(3 * pollMs);
    await flushPromises();
    expect(vi.getTimerCount()).toBe(timers);
    expect(vmRequests()).toHaveLength(sent);
  });

  it.each([
    [
      'a search',
      (wrapper) => searchFor(wrapper, 'h1'),
      'Clear host search',
      'h1',
      'h2',
    ],
    [
      'the Problems filter',
      (wrapper) => problemsButton(wrapper).trigger('click'),
      'Clear the host search and the problems filter',
      'h2',
      'h1',
    ],
  ])(
    'opens only the rows that %s shows',
    async (_, filter, clear, shown, hidden) => {
      const wrapper = await page(hosts(), vms());
      await filter(wrapper);
      await clickAll(wrapper);
      expect(textOf(allButton(wrapper))).toBe('Collapse all');
      expect(detail(wrapper)).toHaveLength(1);
      await byLabel(wrapper, clear).trigger('click');
      await nextTick();
      expect(expanded(wrapper, shown)).toBe('true');
      expect(expanded(wrapper, hidden)).toBe('false');
      expect(textOf(allButton(wrapper))).toBe('Expand all');
    },
  );

  it.each([
    ['no host has VMs', [host('h1'), host('h2')]],
    ['the search shows no host with VMs', hosts(), 'h3'],
    ['the search shows no host', hosts(), 'nothing'],
  ])('is disabled when %s', async (_, list, search) => {
    const wrapper = await page(list, vms());
    if (search) await searchFor(wrapper, search);
    const button = allButton(wrapper);
    expect(button.attributes('disabled')).toBeDefined();
    expect(button.attributes('title')).toBe(
      'No host in the table has VMs to list',
    );
    await button.trigger('click');
    await flushPromises();
    expect(vmRequests()).toEqual([]);
  });

  it('has no title while it can open rows', async () => {
    const wrapper = await page(hosts(), vms());
    expect(allButton(wrapper).attributes('disabled')).toBeUndefined();
    expect(allButton(wrapper).attributes('title')).toBeUndefined();
  });

  it.each([
    ['with', allowAll, true],
    ['without', denyOnly(['vms', 'list']), false],
  ])(
    'shows only to a role %s the vms list permission',
    async (_, role, shown) => {
      rbac.allowed = role;
      const wrapper = await page(hosts(), vms());
      expect(allButton(wrapper).exists()).toBe(shown);
    },
  );

  it('opens the rows on the other pages of the table', async () => {
    const many = Array.from({ length: 12 }, (_, i) =>
      host(`h${String(i + 1).padStart(2, '0')}`, { vms: 1 }),
    );
    const wrapper = await page(
      many,
      many.map((h) => vm(h.name, 'e', `vm-${h.name}`)),
    );
    await wrapper.find('.switch input').setValue(true);
    await nextTick();
    expect(names(wrapper)).toHaveLength(10);
    await clickAll(wrapper);
    expect(detail(wrapper)).toHaveLength(10);
    await byLabel(wrapper, 'Next page').trigger('click');
    await nextTick();
    expect(names(wrapper)).toEqual(['h11', 'h12']);
    expect(expanded(wrapper, 'h11')).toBe('true');
    expect(expanded(wrapper, 'h12')).toBe('true');
    expect(textOf(detail(wrapper)[1])).toContain('vm-h12');
    expect(vmRequests()).toHaveLength(1);
  });
});

describe('the view state kept for each user', () => {
  const wrapperSearch = (wrapper) =>
    wrapper.find('input[aria-label="Find a Host"]').element.value;
  const hosts = () => [
    host('a', { cpus: 4, vms: 1 }),
    host('b', { cpus: 16, memused: 7900, memtotal: 8192 }),
    host('c', { cpus: 8, memused: 7900, memtotal: 8192 }),
  ];

  // searches, presses Problems and sorts by CPUs, most first, then leaves
  async function leaveFiltered() {
    const first = await page(hosts());
    await searchFor(first, 'b');
    await problemsButton(first).trigger('click');
    await header(first, 'CPUs').trigger('click');
    await header(first, 'CPUs').trigger('click');
    await nextTick();
    expect(names(first)).toEqual(['b']);
    first.unmount();
  }

  it('opens with the search, the Problems filter and the sort the user left', async () => {
    await leaveFiltered();
    const again = await page(hosts());
    expect(wrapperSearch(again)).toBe('b');
    expect(problemsButton(again).attributes('aria-pressed')).toBe('true');
    expect(names(again)).toEqual(['b']);
    expect(
      byLabel(again, 'Clear the host search and the problems filter').exists(),
    ).toBe(true);

    // cleared, the next visit shows every host again, by CPUs, most first
    await byLabel(
      again,
      'Clear the host search and the problems filter',
    ).trigger('click');
    again.unmount();
    const cleared = await page(hosts());
    expect(wrapperSearch(cleared)).toBe('');
    expect(problemsButton(cleared).attributes('aria-pressed')).toBe('false');
    expect(names(cleared)).toEqual(['b', 'c', 'a']);
  });

  it('shows another user the defaults', async () => {
    await leaveFiltered();
    resetMocks({ store: { token: 't', features: [], username: 'bob' } });
    const other = await page(hosts());
    expect(wrapperSearch(other)).toBe('');
    expect(problemsButton(other).attributes('aria-pressed')).toBe('false');
    expect(names(other)).toEqual(['a', 'b', 'c']);
  });
});
