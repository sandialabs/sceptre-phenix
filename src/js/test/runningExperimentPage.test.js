// The running experiment page: the experiment it loads, its VMs over the
// websocket, what it reloads on reconnect, and traffic that is not its own.
import { flushPromises, RouterLinkStub } from '@vue/test-utils';
import fc from 'fast-check';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { nextTick } from 'vue';

const {
  axios,
  capturing,
  loaderSpy,
  modules,
  noticeText,
  notify,
  rbac,
  resetMocks,
  ws,
} = await vi.hoisted(() => import('./helpers/mocks.js'));
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/errorNotif.js', modules.errorNotif);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/websocket', modules.websocket);
vi.mock('@/utils/notify.js', modules.notify);
// the options the page gives its loader, and the loader's load()
vi.mock('@/utils/pageLoader.js', capturing);

// the two properties mount the page 8 times each, which can take over 5s with coverage
vi.setConfig({ testTimeout: 30_000 });

import { TAB } from '@/components/experiment/experimentTabs.js';
import { cachedPage, clearPageCache } from '@/utils/pageCache.js';
import { experimentKey } from '@/utils/pageData.js';
import RunningExperiment from '@/views/experiment/RunningExperiment.vue';
import { EXPERIMENT_PROGRESS } from '@/components/experiment/headerProgress.js';
import { httpError, vm, wsMsg } from './helpers/fixtures.js';
import { allowAll, denyOnly } from './helpers/permissions.js';
import {
  byLabel,
  confirmDialog,
  dialogs,
  mountPage,
  tableRows,
  textOf,
  toasts,
} from './helpers/mount.js';

// the page on exp1, with this state; its links do not resolve once it leaves
const openPage = (data) =>
  mountPage(RunningExperiment, {
    route: '/experiment/exp1',
    data,
    stubs: { RouterLink: RouterLinkStub },
  });

const running = (vms) => ({ name: 'exp1', running: true, vm_count: 2, vms });

// the VM list requests and screenshot sizes the page sent
const vmLists = () =>
  ws.sent.filter((msg) => msg.resource.type == 'experiment/vms');
const screenshotSizes = () =>
  ws.sent
    .filter((msg) => msg.resource.type == 'metadata/screenshot')
    .map((msg) => msg.request.size);

// the server's answer to a VM list request
const vmList = (name, vms) =>
  wsMsg('experiment/vms', name, 'list', { vms, total: vms.length });

// gives the page the experiment its loader fetched, and waits for it to draw
async function apply(experiment) {
  loaderSpy.options.apply(experiment);
  await flushPromises();
}

// passes a websocket message to the page, and waits for it to draw
async function handle(msg) {
  for (const handler of ws.handlers) handler(msg);
  await flushPromises();
}

// the name in each row of the VM table
const names = (page) =>
  tableRows(page).map((cells) => textOf(cells.Node.find('.tag')));

// what the VM table says when it has no rows
const emptyText = (page) => textOf(page.find('.table tbody'));

beforeEach(() => {
  setActivePinia(createPinia());
  // the timer that gives up waiting for screenshots
  vi.useFakeTimers();
  resetMocks({ store: { token: 't', features: [], role: null } });
  axios.get.mockRejectedValue(new Error('no netflow'));
});

afterEach(() => {
  vi.useRealTimers();
  clearPageCache();
});

describe('loading', () => {
  it('lists the VMs once for the cached and the fresh experiment', async () => {
    const page = await openPage();

    // each list has the server ask minimega for every VM
    await apply(running([{ name: 'vm1' }]));
    expect(textOf(page)).not.toContain('Paginate');
    // the fresh one counts more VMs than a page holds
    await apply({ ...running([{ name: 'vm1' }]), vm_count: 11 });

    expect(vmLists()).toHaveLength(1);
    expect(names(page)).toEqual(['vm1']);
    expect(textOf(page)).toContain('Paginate');
  });

  it.each([
    ['says why', 'minimega could not list the VMs', true],
    ['says nothing', '', false],
  ])('%s when its start could not resume', async (_, interrupted, shown) => {
    const page = await openPage();
    await apply({ ...running([]), interrupted });

    const notice = page.find('.start-interrupted');
    expect(notice.exists()).toBe(shown);
    if (shown) expect(textOf(notice)).toContain(interrupted);
  });

  it('lists the VMs again when the header refreshes the page', async () => {
    await openPage();
    await apply(running([]));

    loaderSpy.options.refresh();
    expect(vmLists()).toHaveLength(2);
    expect(loaderSpy.load).toHaveBeenCalled();
  });

  it('keeps the websocket rows once they have arrived', async () => {
    const page = await openPage();
    await handle(vmList('exp1', [{ name: 'live' }]));

    await apply(running([]));
    expect(names(page)).toEqual(['live']);
  });

  it('says the VMs are loading until the websocket lists them', async () => {
    const page = await openPage();
    await apply(running([]));
    expect(emptyText(page)).toBe('Loading VMs…');

    await handle(vmList('exp1', []));
    expect(emptyText(page)).toBe('This experiment has no VMs');
    await page.find('.autocomplete input').setValue('web');
    expect(emptyText(page)).toBe('No VMs match your search');
  });

  it('hands over to the stopped view when the experiment has stopped', async () => {
    const page = await openPage();
    await apply({ name: 'exp1', running: false });

    expect(page.emitted('running')).toEqual([[false]]);
    expect(vmLists()).toHaveLength(0);
  });
});

describe('after the websocket reconnects', () => {
  it.each([
    [
      'the zoomed screenshot size and the VM list',
      { activeTab: 'vnc', vncZoom: 8 },
      ['400'],
    ],
    ['only the VM list at the default screenshot size', {}, []],
  ])('asks again for %s', async (_, { vncZoom, ...data }, sizes) => {
    const page = await openPage(data);
    // the zoom is view state the page keeps for the user, not data
    if (vncZoom) page.vm.vncZoom = vncZoom;
    await apply(running([]));
    ws.sent.length = 0;

    ws.reconnect.forEach((f) => f());
    expect(screenshotSizes()).toEqual(sizes);
    expect(vmLists()).toHaveLength(1);
  });

  it('lists no VMs while its tab is hidden, leaving that to its return', async () => {
    await openPage();
    await apply(running([]));
    ws.sent.length = 0;
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    try {
      ws.reconnect.forEach((f) => f());
      expect(vmLists()).toHaveLength(0);

      hidden.mockReturnValue(false);
      document.dispatchEvent(new Event('visibilitychange'));
      expect(vmLists()).toHaveLength(1);
    } finally {
      hidden.mockRestore();
    }
  });

  it('lists no VMs before the experiment has loaded', async () => {
    await openPage();

    ws.reconnect.forEach((f) => f());
    expect(vmLists()).toHaveLength(0);
  });
});

describe('websocket traffic', () => {
  it("lists only its own experiment's VMs, and caches the list", async () => {
    const page = await openPage();
    await apply(running([]));

    await handle(vmList('exp2', [{ name: 'other-vm' }]));
    expect(names(page)).toEqual([]);
    expect(emptyText(page)).toBe('Loading VMs…');

    await handle(vmList('exp1', [{ name: 'web' }]));
    expect(names(page)).toEqual(['web']);
    expect(
      cachedPage(experimentKey('exp1')).data.vms.map((vm) => vm.name),
    ).toEqual(['web']);
  });

  it.each([
    [
      'shows the stopped view',
      'stopped',
      'stop',
      '/experiment/exp1',
      [[false]],
    ],
    ['leaves the page', 'deleted', 'delete', '/experiments', undefined],
  ])(
    '%s when its experiment is %s elsewhere',
    async (_, done, action, where, emitted) => {
      const page = await openPage();
      const path = () => page.router.currentRoute.value.path;
      const message = (name, act) => wsMsg('experiment', name, act);

      // another experiment, or a message that does not end this one
      await handle(message('exp2', action));
      await handle(message('exp1', 'stopping'));
      expect(path()).toBe('/experiment/exp1');
      expect(page.emitted('running')).toBeUndefined();

      await handle(message('exp1', action));
      expect(path()).toBe(where);
      expect(page.emitted('running')).toEqual(emitted);
      expect(toasts()).toEqual([
        { text: `The exp1 experiment was ${done} elsewhere.`, type: 'is-info' },
      ]);
    },
  );

  it('shows a VM failure as an error that stays, and its progress as a toast', async () => {
    await openPage();
    await handle(vmList('exp1', [{ name: 'vm1' }]));

    await handle(
      wsMsg('experiment/vm', 'exp1/vm1', 'error', { error: 'boom' }),
    );
    expect(notify.show).toHaveBeenCalledWith('boom');
    expect(toasts()).toEqual([]);

    await handle(wsMsg('experiment/vm/snapshot', 'exp1/vm1', 'creating', {}));
    expect(toasts()).toEqual([
      {
        text: 'phēnix is creating a snapshot for the vm1 VM.',
        type: 'is-warning',
      },
    ]);
  });

  it('stops after asking, spinning its button rather than covering the page, then shows the stopped view', async () => {
    const stop = Promise.withResolvers();
    axios.post.mockReturnValue(stop.promise);
    const page = await openPage();
    await apply(running([]));
    const button = () => byLabel(page, 'Stop experiment');

    await button().trigger('click');
    expect(axios.post).not.toHaveBeenCalled();
    expect(textOf(dialogs()[0].querySelector('header'))).toBe(
      'Stop the Experiment',
    );
    await confirmDialog();
    expect(axios.post.mock.calls).toEqual([['experiments/exp1/stop']]);
    expect(button().classes()).toContain('is-loading');
    expect(page.find('.loading-overlay').exists()).toBe(false);

    // a second press while stopping, such as Enter, asks nothing more
    await button().trigger('click');
    expect(dialogs()).toEqual([]);
    expect(axios.post).toHaveBeenCalledTimes(1);

    // the server tells every window of the stop, this one too
    await handle(wsMsg('experiment', 'exp1', 'stop'));
    expect(toasts()).toEqual([]);
    expect(page.emitted('running')).toBeUndefined();

    stop.resolve({});
    await flushPromises();
    expect(page.emitted('running')).toEqual([[false]]);
    expect(page.router.currentRoute.value.path).toBe('/experiment/exp1');
    // a late copy of the message changes nothing
    await handle(wsMsg('experiment', 'exp1', 'stop'));
    expect(page.emitted('running')).toEqual([[false]]);
    expect(toasts()).toEqual([]);
  });

  it('leaves the page when the experiment is deleted elsewhere while it stops', async () => {
    axios.post.mockReturnValue(new Promise(() => {}));
    const page = await openPage();
    await apply(running([]));

    await byLabel(page, 'Stop experiment').trigger('click');
    await confirmDialog();
    await handle(wsMsg('experiment', 'exp1', 'delete'));
    expect(page.router.currentRoute.value.path).toBe('/experiments');
    expect(toasts()).toEqual([
      { text: 'The exp1 experiment was deleted elsewhere.', type: 'is-info' },
    ]);
  });

  it('offers to force a stop whose VMs survived, then shows the stopped view', async () => {
    axios.post
      .mockRejectedValueOnce(
        httpError(400, { message: 'unable', metadata: { retry: 'force' } }),
      )
      .mockResolvedValue({});
    const page = await openPage();
    await apply(running([]));
    const button = () => byLabel(page, 'Stop experiment');

    await button().trigger('click');
    await confirmDialog();
    expect(notify.error).toHaveBeenCalledTimes(1);
    expect(button().classes()).not.toContain('is-loading');
    expect(page.emitted('running')).toBeUndefined();

    const dialog = dialogs().at(-1);
    expect(textOf(dialog.querySelector('header'))).toBe('Force the Stop');
    await confirmDialog();
    expect(axios.post.mock.calls).toEqual([
      ['experiments/exp1/stop'],
      ['experiments/exp1/stop', null, { params: { force: true } }],
    ]);
    expect(page.emitted('running')).toEqual([[false]]);
    expect(page.router.currentRoute.value.path).toBe('/experiment/exp1');
  });

  it.each([
    ['answers', () => axios.post.mockResolvedValue({}), ['begin stop', 'done']],
    [
      'fails',
      () => axios.post.mockRejectedValue(httpError(500, { message: 'boom' })),
      ['begin stop', 'undo'],
    ],
  ])(
    "shows the header's bar from the click, and settles it when the server %s",
    async (_, answer, want) => {
      answer();
      const calls = [];
      const progressTracker = {
        state: {},
        begin: (operation) => {
          calls.push(`begin ${operation}`);
          return {
            done: () => calls.push('done'),
            undo: () => calls.push('undo'),
          };
        },
      };
      const page = await mountPage(RunningExperiment, {
        route: '/experiment/exp1',
        stubs: { RouterLink: RouterLinkStub },
        provide: { [EXPERIMENT_PROGRESS]: progressTracker },
      });
      await apply(running([]));

      await byLabel(page, 'Stop experiment').trigger('click');
      expect(calls).toEqual([]);
      await confirmDialog();
      expect(calls).toEqual(want);
    },
  );

  it('stays on the running view when the stop fails', async () => {
    axios.post.mockRejectedValue(httpError(500, { message: 'boom' }));
    const page = await openPage();
    await apply(running([]));

    await byLabel(page, 'Stop experiment').trigger('click');
    await confirmDialog();
    expect(notify.error).toHaveBeenCalledTimes(1);
    // nothing to force
    expect(dialogs()).toEqual([]);
    expect(page.emitted('running')).toBeUndefined();

    // a stop from elsewhere is told of again
    await handle(wsMsg('experiment', 'exp1', 'stop'));
    expect(page.emitted('running')).toEqual([[false]]);
  });
});

describe('the stop options and the restart', () => {
  const KEEP = 'Keep the injection snapshots';
  const ERRORS = 'Treat minimega errors as warnings';
  const survived = () =>
    httpError(502, { message: 'unable', metadata: { retry: 'force' } });
  const title = () => textOf(dialogs().at(-1).querySelector('header'));

  // checks the newest dialog's option with this label, as a user does
  async function pickOption(label) {
    const box = [...dialogs().at(-1).querySelectorAll('label.checkbox')].find(
      (el) => textOf(el) === label,
    );
    const input = box.querySelector('input');
    input.checked = true;
    input.dispatchEvent(new Event('change'));
    await flushPromises();
  }

  // the Stop and Restart buttons: whether each spins and is disabled
  const power = (page) =>
    ['Stop experiment', 'Restart experiment'].map((label) => {
      const button = byLabel(page, label);
      return [
        label,
        button.classes('is-loading'),
        button.attributes('disabled') !== undefined,
      ];
    });

  it.each([
    ['shows', allowAll, true],
    ['hides', denyOnly(['experiments/start', 'update', 'exp1']), false],
    ['hides', denyOnly(['experiments/stop', 'update', 'exp1']), false],
  ])(
    '%s Restart by the permissions to stop and start the experiment',
    async (_, role, shown) => {
      rbac.allowed = role;
      const page = await openPage();
      await apply(running([]));
      expect(byLabel(page, 'Restart experiment').exists()).toBe(shown);
    },
  );

  it('stops with the options picked, and tells of the VMs a forced stop left', async () => {
    axios.post.mockResolvedValue({
      data: { experiment: { name: 'exp1' }, warnings: ['clear them by hand'] },
    });
    const page = await openPage();
    await apply(running([]));

    await byLabel(page, 'Stop experiment').trigger('click');
    await pickOption(KEEP);
    await confirmDialog();
    expect(axios.post.mock.calls).toEqual([
      [
        'experiments/exp1/stop',
        null,
        { params: { keepInjectionSnapshots: true } },
      ],
    ]);
    expect(noticeText()).toContain(
      'Stopped the exp1 experiment with 1 warning',
    );
    expect(page.emitted('running')).toEqual([[false]]);
  });

  it('offers a forced stop that keeps the snapshots choice', async () => {
    axios.post.mockRejectedValueOnce(survived()).mockResolvedValue({});
    const page = await openPage();
    await apply(running([]));

    await byLabel(page, 'Stop experiment').trigger('click');
    await pickOption(KEEP);
    await confirmDialog();
    expect(title()).toBe('Force the Stop');
    await confirmDialog();
    expect(axios.post.mock.calls.at(-1)).toEqual([
      'experiments/exp1/stop',
      null,
      { params: { force: true, keepInjectionSnapshots: true } },
    ]);
  });

  it('restarts after asking, then follows the stop to the stopped view without a toast', async () => {
    const restart = Promise.withResolvers();
    axios.post.mockReturnValue(restart.promise);
    const page = await openPage();
    await apply(running([]));

    await byLabel(page, 'Restart experiment').trigger('click');
    expect(axios.post).not.toHaveBeenCalled();
    expect(title()).toBe('Restart the Experiment');
    await pickOption(ERRORS);
    await confirmDialog();
    expect(axios.post.mock.calls).toEqual([
      ['experiments/exp1/restart', { treatMinimegaErrorsAsWarnings: true }],
    ]);
    expect(power(page)).toEqual([
      ['Stop experiment', false, true],
      ['Restart experiment', true, false],
    ]);
    // a second press while restarting asks nothing more
    await byLabel(page, 'Restart experiment').trigger('click');
    expect(dialogs()).toEqual([]);

    await handle(wsMsg('experiment', 'exp1', 'stop'));
    expect(page.emitted('running')).toEqual([[false]]);
    expect(toasts()).toEqual([]);

    restart.resolve({
      data: { experiment: { name: 'exp1' }, warnings: ['vm1 failed'] },
    });
    await flushPromises();
    expect(noticeText()).toContain(
      'Restarted the exp1 experiment with 1 warning',
    );
    expect(page.emitted('running')).toEqual([[false]]);
  });

  it('offers to force a restart whose stop failed, with the same options', async () => {
    axios.post.mockRejectedValueOnce(survived()).mockResolvedValue({});
    const page = await openPage();
    await apply(running([]));

    await byLabel(page, 'Restart experiment').trigger('click');
    await confirmDialog();
    expect(notify.error).toHaveBeenCalledTimes(1);
    expect(power(page)).toEqual([
      ['Stop experiment', false, false],
      ['Restart experiment', false, false],
    ]);
    expect(title()).toBe('Force the Restart');
    await confirmDialog();
    expect(axios.post.mock.calls).toEqual([
      ['experiments/exp1/restart'],
      ['experiments/exp1/restart', { force: true }],
    ]);
  });

  it('ends on the stopped view when the start of the restart fails after the stop', async () => {
    const restart = Promise.withResolvers();
    axios.post.mockReturnValue(restart.promise);
    const page = await openPage();
    await apply(running([]));

    await byLabel(page, 'Restart experiment').trigger('click');
    await confirmDialog();
    await handle(wsMsg('experiment', 'exp1', 'stop'));
    const err = httpError(500, {
      message:
        'experiment exp1 is stopped: the restart stopped it, but its start failed',
      details: { warnings: [] },
    });
    restart.reject(err);
    await flushPromises();

    expect(page.emitted('running')).toEqual([[false]]);
    expect(notify.error.mock.calls).toEqual([[err]]);
    expect(dialogs()).toEqual([]);
  });

  it.each([409, 400])(
    'stays running with its buttons enabled when the restart is refused with %s',
    async (status) => {
      const err = httpError(status, { message: 'refused' });
      axios.post.mockRejectedValue(err);
      const page = await openPage();
      await apply(running([]));

      await byLabel(page, 'Restart experiment').trigger('click');
      await confirmDialog();
      expect(power(page)).toEqual([
        ['Stop experiment', false, false],
        ['Restart experiment', false, false],
      ]);
      expect(page.emitted('running')).toBeUndefined();
      expect(notify.error.mock.calls).toEqual([[err]]);
      expect(dialogs()).toEqual([]);
    },
  );

  it('settles the header bar when the restart answers or fails', async () => {
    const calls = [];
    const progressTracker = {
      state: {},
      begin: (operation) => {
        calls.push(`begin ${operation}`);
        return {
          done: () => calls.push('done'),
          undo: () => calls.push('undo'),
        };
      },
    };
    axios.post
      .mockResolvedValueOnce({})
      .mockRejectedValueOnce(httpError(500, { message: 'boom' }));
    const page = await mountPage(RunningExperiment, {
      route: '/experiment/exp1',
      stubs: { RouterLink: RouterLinkStub },
      provide: { [EXPERIMENT_PROGRESS]: progressTracker },
    });
    await apply(running([]));

    for (let i = 0; i < 2; i++) {
      await byLabel(page, 'Restart experiment').trigger('click');
      await confirmDialog();
    }
    expect(calls).toEqual(['begin stop', 'done', 'begin stop', 'undo']);
  });
});

describe('the cached copy of the page', () => {
  const shot = (name, screenshot) =>
    wsMsg('experiment/vm/screenshot', `exp1/${name}`, 'update', {
      screenshot,
    });
  const cachedRows = () => cachedPage(experimentKey('exp1'))?.data.vms;
  const hasShot = (row) => 'screenshot' in row;
  // the pictures the VM table draws
  const pictures = (page) =>
    page.findAll('.table img').map((img) => img.attributes('src'));

  it('keeps the VM rows without the screenshots the page shows', async () => {
    const page = await openPage();
    await apply(running([]));
    await handle(vmList('exp1', [vm({ screenshot: 'data:first' })]));
    expect(pictures(page)).toContain('data:first');
    expect(cachedRows().map((row) => row.name)).toEqual(['web']);
    expect(cachedRows().some(hasShot)).toBe(false);

    await handle(shot('web', 'data:next'));
    expect(pictures(page)).toContain('data:next');
    expect(cachedRows().some(hasShot)).toBe(false);

    // a later list keeps the screenshot on screen, and out of the cache
    await handle(vmList('exp1', [vm()]));
    expect(pictures(page)).toContain('data:next');
    expect(cachedRows().some(hasShot)).toBe(false);
  });

  it('reopens with the VM rows, waiting for their screenshots', async () => {
    const first = await openPage();
    await apply(running([]));
    await handle(vmList('exp1', [vm({ screenshot: 'data:first' })]));
    first.unmount();

    const page = await openPage();
    await apply(cachedPage(experimentKey('exp1')).data);
    expect(names(page)).toEqual(['web']);
    expect(page.find('.table img').attributes('alt')).toContain(
      'Loading the screenshot of VM web',
    );
  });

  it('never holds a screenshot, whatever messages arrive', async () => {
    const name = fc.constantFrom('web', 'db');
    const picture = fc.constantFrom('data:a', 'data:b', '');
    const step = fc.oneof(
      fc
        .uniqueArray(fc.record({ name, screenshot: picture }), {
          selector: (row) => row.name,
        })
        .map((rows) =>
          vmList(
            'exp1',
            rows.map((row) => vm(row)),
          ),
        ),
      fc.tuple(name, picture).map(([n, screenshot]) => shot(n, screenshot)),
      fc
        .tuple(name, picture, fc.constantFrom('update', 'start', 'stop'))
        .map(([n, screenshot, action]) =>
          wsMsg(
            'experiment/vm',
            `exp1/${n}`,
            action,
            vm({ name: n, screenshot, running: action !== 'stop' }),
          ),
        ),
    );

    await fc.assert(
      fc.asyncProperty(fc.array(step, { maxLength: 8 }), async (msgs) => {
        clearPageCache();
        const page = await openPage();
        await apply(running([]));
        try {
          for (const msg of msgs) {
            await handle(msg);
            expect((cachedRows() ?? []).some(hasShot)).toBe(false);
          }
        } finally {
          page.unmount();
        }
      }),
      { numRuns: 8 },
    );
  });
});

describe('ordering VM lists against VM changes', () => {
  // the server's answer to a VM list request it read at seq
  const listAt = (seq, vms, extra = {}) => ({
    ...vmList('exp1', vms),
    seq,
    result: { vms, total: vms.length, ...extra },
  });
  const vmMsg = (action, vm, seq) =>
    wsMsg('experiment/vm', `exp1/${vm.name}`, action, vm, seq);

  // each VM's name and the color of its tag: running or shut down
  const COLORS = { 'is-success': 'RUNNING', 'is-danger': 'QUIT' };
  const states = (page) =>
    tableRows(page).map((cells) => {
      const tag = cells.Node.find('.tag');
      const color = tag.classes().find((c) => c in COLORS);
      return `${textOf(tag)}:${COLORS[color]}`;
    });

  async function withVms(vms) {
    const page = await openPage();
    await apply(running([]));
    await handle(listAt(5, vms));
    return page;
  }

  it('keeps a VM stopped when a list read before the stop arrives after it', async () => {
    const page = await withVms([{ name: 'vm1', state: 'RUNNING' }]);

    await handle(vmMsg('stop', { name: 'vm1', state: 'QUIT' }, 20));
    await handle(listAt(10, [{ name: 'vm1', state: 'RUNNING' }]));
    expect(states(page)).toEqual(['vm1:QUIT']);

    // a list read after the stop is taken as it is
    await handle(listAt(30, [{ name: 'vm1', state: 'RUNNING' }]));
    expect(states(page)).toEqual(['vm1:RUNNING']);
  });

  it('shows each VM as its latest news says, by sequence number', async () => {
    const VMS = ['vm1', 'vm2'];
    const state = fc.constantFrom('RUNNING', 'QUIT');
    // a change to one VM, or a list read up to `back` changes ago
    const step = fc.oneof(
      fc.record({ vm: fc.constantFrom(...VMS), state }),
      fc.record({ states: fc.tuple(state, state), back: fc.nat(3) }),
    );
    await fc.assert(
      fc.asyncProperty(fc.array(step, { maxLength: 6 }), async (steps) => {
        const page = await withVms(
          VMS.map((name) => ({ name, state: 'RUNNING' })),
        );
        // each VM's latest news: the seq it was read or sent at, and its state
        const news = new Map(
          VMS.map((vm) => [vm, { seq: 5, state: 'RUNNING' }]),
        );
        // changes arrive in order, and a list after the changes it read
        let seq = 5;
        let listSeq = 5;
        for (const { vm, state, states: listed, back } of steps) {
          if (vm) {
            news.set(vm, { seq: ++seq, state });
            const action = state == 'QUIT' ? 'stop' : 'start';
            await handle(vmMsg(action, { name: vm, state }, seq));
            continue;
          }
          listSeq = Math.max(listSeq, seq - back);
          VMS.forEach((name, i) => {
            if (listSeq >= news.get(name).seq) {
              news.set(name, { seq: listSeq, state: listed[i] });
            }
          });
          await handle(
            listAt(
              listSeq,
              VMS.map((name, i) => ({ name, state: listed[i] })),
            ),
          );
        }
        expect(states(page)).toEqual(
          VMS.map((vm) => `${vm}:${news.get(vm).state}`),
        );
        page.unmount();
      }),
      { numRuns: 8 },
    );
  });

  it('keeps a deleted VM out of a list read before the delete', async () => {
    const page = await withVms([{ name: 'vm1' }, { name: 'vm2' }]);

    await handle(vmMsg('delete', { name: 'vm1' }, 20));
    await handle(listAt(10, [{ name: 'vm1' }, { name: 'vm2' }]));
    expect(names(page)).toEqual(['vm2']);
  });

  it('forgets the changes it ordered by when the websocket reconnects', async () => {
    const page = await withVms([{ name: 'vm1', state: 'RUNNING' }]);
    await handle(vmMsg('stop', { name: 'vm1', state: 'QUIT' }, 20));

    // a restarted server numbers its messages afresh
    ws.reconnect.forEach((f) => f());
    await handle(listAt(3, [{ name: 'vm1', state: 'RUNNING' }]));
    expect(states(page)).toEqual(['vm1:RUNNING']);
  });

  it('says when minimega did not answer for the VMs', async () => {
    const page = await withVms([{ name: 'vm1' }]);
    const warning = () => page.find('.runtime-unknown');
    expect(warning().exists()).toBe(false);

    await handle(listAt(10, [{ name: 'vm1' }], { runtime_unknown: true }));
    expect(textOf(warning())).toBe(
      'minimega did not answer. Showing the VMs as configured.',
    );
  });
});

describe('searching', () => {
  const searchBox = (page) => page.find('.autocomplete input');

  it('lists nothing for a search typed just before the page closes', async () => {
    const page = await openPage();
    await apply(running([]));
    const lists = () => vmLists().filter((m) => m.resource.action == 'list');
    const before = lists().length;

    await searchBox(page).setValue('vm-1');
    page.unmount();
    await vi.runAllTimersAsync();
    expect(lists()).toHaveLength(before);
  });

  it('adds a search that found VMs to a full history in place of the oldest', async () => {
    // oldest first
    const full = ['zzzz', ...Array.from({ length: 9 }, (_, i) => `vm-${i}`)];
    const page = await openPage({ searchHistory: full });
    await apply(running([]));

    await searchBox(page).setValue('aaaa');
    await vi.runAllTimersAsync();
    await handle(vmList('exp1', [{ name: 'aaaa' }]));
    expect(page.vm.searchHistory.toSorted()).toEqual(
      ['aaaa', ...full.slice(1)].toSorted(),
    );
  });

  // the box lists past searches, not VMs, so it never says "No results found"
  // Main bug: the search box listed all past searches, not the matches.
  it('suggests the past searches that hold the text typed', async () => {
    const page = await openPage({ searchHistory: ['web-1', 'db-1', 'web-2'] });
    await apply(running([]));
    const box = page.findComponent({ name: 'BAutocomplete' });

    await searchBox(page).setValue('WEB');
    expect(box.props('data')).toEqual(['web-1', 'web-2']);
    await searchBox(page).setValue('dns');
    expect(box.props('data')).toEqual([]);
    expect(box.text()).not.toContain('No results found');
  });
});

describe('the header', () => {
  const tileText = (page) =>
    page.findAll('.app-tile').map((tile) => textOf(tile));

  it("shows each app as its own experiment's last message says", async () => {
    const page = await openPage();
    await apply({ ...running([]), apps: ['ntp', 'mine'] });
    expect(tileText(page)).toEqual(['ntp, Built-in', 'Trigger mine, User app']);

    await handle(wsMsg('apps/mine', 'exp1', 'start'));
    await handle(wsMsg('apps/ntp', 'exp2', 'error'));
    expect(tileText(page)).toEqual(['ntp, Built-in', 'Trigger mine, Running']);
  });

  it('shows the apps running when it opened', async () => {
    axios.get.mockImplementation((url) =>
      url === 'experiments/exp1/apps'
        ? Promise.resolve({ data: { mine: true, ntp: false } })
        : Promise.reject(new Error('no netflow')),
    );
    const page = await openPage();
    await apply({ ...running([]), apps: ['ntp', 'mine'] });

    expect(tileText(page)).toEqual(['ntp, Built-in', 'Trigger mine, Running']);
  });

  it('names every host that runs a VM, from the VM list, whatever the table filters', async () => {
    const page = await openPage();
    await apply(running([]));
    const hosts = () => page.findAll('.exp-fact-hosts dd').map(textOf);
    expect(hosts()).toEqual(['Loading…']);

    await handle(
      wsMsg('experiment/vms', 'exp1', 'list', {
        vms: [{ name: 'vm1', host: 'a' }],
        total: 1,
        hosts: ['a', 'b'],
      }),
    );
    expect(hosts()).toEqual(['2', 'a, b']);
  });

  it("opens the trigger dialog at the running stage with an app's tile picked", async () => {
    const page = await openPage();
    await apply({ ...running([]), apps: ['ntp', 'mine', 'other'] });

    await page.find('.app-tile button').trigger('click');
    const modal = page.findComponent({ name: 'TriggerAppsModal' });
    expect(modal.props()).toMatchObject({
      active: true,
      available: ['ntp', 'mine', 'other'],
      apps: ['mine'],
      stage: 'running',
    });
  });

  describe('triggering apps', () => {
    const modal = (page) => page.findComponent({ name: 'TriggerAppsModal' });
    // opens the dialog, picks the stage and the app, and triggers it
    async function trigger(page, stage, app) {
      await page.find('.app-tile button').trigger('click');
      await modal(page).find('select').setValue(stage);
      const box = modal(page)
        .findAll('label.b-checkbox')
        .find((label) => textOf(label) === app);
      await box.find('input').setValue(true);
      await modal(page)
        .findAll('footer button')
        .find((b) => textOf(b) === 'Trigger Apps')
        .trigger('click');
      await flushPromises();
    }

    it.each([
      ['running', 'mine', { apps: 'mine' }],
      // the tile picked mine; ntp is built in, offered only at other stages
      ['configure', 'ntp', { apps: 'mine,ntp', stage: 'configure' }],
      ['cleanup', 'mine', { apps: 'mine', stage: 'cleanup' }],
    ])(
      'triggers at the %s stage, then closes the dialog at the running stage',
      async (stage, app, params) => {
        axios.post.mockResolvedValue({});
        const page = await openPage();
        await apply({ ...running([]), apps: ['ntp', 'mine'] });

        await trigger(page, stage, app);
        expect(axios.post).toHaveBeenCalledWith(
          'experiments/exp1/trigger',
          null,
          {
            params,
          },
        );
        expect(modal(page).props()).toMatchObject({
          active: false,
          apps: [],
          stage: 'running',
        });
      },
    );

    it("shows the server's refusal and forgets the apps it triggered", async () => {
      const err = httpError(409, { message: 'experiment is not running' });
      axios.post.mockRejectedValue(err);
      const page = await openPage();
      await apply({ ...running([]), apps: ['mine'] });

      await trigger(page, 'post-start', 'mine');
      expect(notify.error).toHaveBeenCalledWith(err);
      // its later run says nothing
      await handle(wsMsg('apps/mine', 'exp1', 'success'));
      expect(toasts()).toEqual([]);
    });
  });
});

describe('filtering by label or host', () => {
  const web = { key: 'role', value: 'web' };
  const labelFilter = (page) => page.findComponent({ name: 'VmLabelFilter' });
  const hostFilter = (page) => page.findComponent({ name: 'VmHostFilter' });
  const lastList = () => vmLists().at(-1).request;
  // a VM list with the labels and hosts of the experiment's VMs, of total in all
  const list = (vms, { labels = [], hosts = [] } = {}, total = vms.length) =>
    wsMsg('experiment/vms', 'exp1', 'list', { vms, total, labels, hosts });
  const labelList = (vms, labels, total) => list(vms, { labels }, total);
  const hostList = (vms, hosts, total) => list(vms, { hosts }, total);

  it('offers the labels the server lists, then Paginate, left of the search box', async () => {
    const page = await openPage();
    await apply({ ...running([]), vm_count: 11 });
    await handle(labelList([{ name: 'vm1' }], [web], 11));

    // hosts, labels and Paginate, in that order, then the search box
    const html = page.find('.exp-toolbar').html();
    const at = (text) => html.indexOf(text);
    expect(at('vm-host-filter-trigger')).toBeGreaterThan(-1);
    expect(at('vm-host-filter-trigger')).toBeLessThan(
      at('vm-label-filter-trigger'),
    );
    expect(at('vm-label-filter-trigger')).toBeLessThan(at('Paginate'));
    expect(at('Paginate')).toBeLessThan(at('placeholder="Find a VM"'));
    expect(labelFilter(page).props('options')).toEqual([web]);
  });

  it('keeps Paginate beside the filter while the checked labels fit a page', async () => {
    const page = await openPage();
    await apply({ ...running([]), vm_count: 11 });
    await handle(labelList([{ name: 'vm1' }], [web], 11));

    labelFilter(page).vm.$emit('update:picked', [web]);
    await handle(labelList([{ name: 'vm1', tags: { role: 'web' } }], [web]));
    expect(textOf(page.find('.vm-table-filters'))).toContain('Paginate');
  });

  it('leaves the filters out with no labels or hosts and one page', async () => {
    const page = await openPage();
    await apply(running([]));
    await handle(labelList([{ name: 'vm1' }], []));
    expect(page.find('.vm-table-filters').exists()).toBe(false);
  });

  it('sorts the VMs by label count through the server', async () => {
    const page = await openPage();
    await apply(running([]));

    page.findComponent({ name: 'VmTable' }).vm.$emit('sort', 'labels', 'desc');
    expect(lastList()).toMatchObject({
      sort_column: 'labels',
      sort_asc: false,
    });
  });

  it('offers the hosts the server lists and those of the rows shown', async () => {
    const page = await openPage();
    await apply(running([]));
    await handle(hostList([vm({ name: 'vm1', host: 'node3' })], ['node2']));
    expect(hostFilter(page).props('options')).toEqual(['node2', 'node3']);
  });

  it('shows the filters only on the VMs tab', async () => {
    const page = await openPage();
    await apply(running([]));
    await handle(hostList([vm({ name: 'vm1' })], ['node1']));
    expect(page.find('.vm-table-filters').exists()).toBe(true);

    page.vm.activeTab = TAB.VNC;
    await nextTick();
    expect(page.find('.vm-table-filters').exists()).toBe(false);
  });

  const filters = {
    labels: { name: 'VmLabelFilter', picked: [web] },
    hosts: { name: 'VmHostFilter', picked: ['node1'] },
  };

  it.each([
    ['labels', 'hosts', 'No VMs have any of the checked labels'],
    ['hosts', 'labels', 'No VMs run on any of the checked hosts'],
  ])(
    'lists the VMs with the %s checked, from the first page, uncached, then with the %s too',
    async (kind, other, empty) => {
      const page = await openPage();
      const pick = (key) =>
        page
          .findComponent({ name: filters[key].name })
          .vm.$emit('update:picked', filters[key].picked);
      await apply({ ...running([]), vm_count: 30 });
      // paged, and on the third page
      Object.assign(page.vm.table, { isPaginated: true, currentPage: 3 });
      const one = vm({ name: 'vm1', host: 'node1', tags: { role: 'web' } });
      await handle(list([one], { labels: [web], hosts: ['node1'] }));
      clearPageCache();

      pick(kind);
      await flushPromises();
      expect(lastList()).toMatchObject({
        [kind]: filters[kind].picked,
        [other]: [],
        filter: '',
        page_number: 1,
      });

      await handle(list([], { labels: [web], hosts: ['node1'] }));
      expect(emptyText(page)).toBe(empty);
      expect(cachedPage(experimentKey('exp1'))).toBeUndefined();

      const search = page.find('.autocomplete input');
      await search.setValue('db');
      expect(emptyText(page)).toBe(
        `No VMs match your search and the checked ${kind}`,
      );

      pick(other);
      await flushPromises();
      expect(lastList()).toMatchObject({ labels: [web], hosts: ['node1'] });
      expect(emptyText(page)).toBe(
        'No VMs match your search and the checked labels and hosts',
      );

      await search.setValue('');
      expect(emptyText(page)).toBe('No VMs match the checked labels and hosts');
    },
  );

  it.each([
    [
      'labels',
      Array.from({ length: 60 }, (_, i) => ({
        key: `key-${i}`,
        value: 'v'.repeat(40),
      })),
      'vm-label-filter',
      'Uncheck a label to check another',
    ],
    [
      'hosts',
      Array.from({ length: 60 }, (_, i) => `host-${i}-${'h'.repeat(40)}`),
      'vm-host-filter',
      'Uncheck a host to check another',
    ],
  ])(
    'offers no more %s once the request would be too long for the server',
    async (kind, many, box, why) => {
      const page = await openPage();
      await apply({ ...running([]), vm_count: 30 });
      await handle(list([vm({ name: 'vm1' })], { [kind]: many }, 30));
      const boxes = () => page.findAll(`.${box}-list input`);
      expect(boxes().every((b) => !b.element.disabled)).toBe(true);

      // checks every one it still offers, in order
      for (let i = 0; i < many.length; i++) {
        const b = boxes()[i];
        if (!b.element.disabled) await b.setValue(true);
      }
      const disabled = boxes().filter((b) => b.element.disabled);
      expect(disabled.length).toBeGreaterThan(0);
      expect(lastList()[kind].length + disabled.length).toBe(many.length);
      expect(textOf(page.find(`.${box}`))).toContain(why);
      const bytes = (msg) =>
        new TextEncoder().encode(JSON.stringify(msg)).length;
      expect(vmLists().every((msg) => bytes(msg) <= 2048)).toBe(true);
    },
  );
});

describe('the running count', () => {
  const vmsTile = (page) => textOf(page.find('.exp-fact-vms dd'));
  const vmMsg = (action, vm) =>
    wsMsg('experiment/vm', `exp1/${vm.name}`, action, vm);

  it('shows the VMs running of all, as listed and as their events change it', async () => {
    const page = await openPage();
    await apply({ ...running([]), vm_count: 3 });
    expect(vmsTile(page)).toBe('3');

    const vms = [
      vm({ name: 'vm1' }),
      vm({ name: 'vm2', running: false, state: 'QUIT' }),
    ];
    await handle(
      wsMsg('experiment/vms', 'exp1', 'list', { vms, total: 2, running: 2 }),
    );
    expect(vmsTile(page)).toBe('2 running of 3');

    await handle(
      vmMsg('shutdown', vm({ name: 'vm1', running: false, state: 'QUIT' })),
    );
    expect(vmsTile(page)).toBe('1 running of 3');
    await handle(vmMsg('start', vm({ name: 'vm2' })));
    expect(vmsTile(page)).toBe('2 running of 3');
    // a VM on another page, paused
    await handle(
      vmMsg('stop', vm({ name: 'vm3', running: false, state: 'PAUSED' })),
    );
    expect(vmsTile(page)).toBe('1 running of 3');
  });
});

describe('the delayed VMs', () => {
  const delayedTag = (page) => page.find('.exp-summary-delayed');
  const delayedTile = (page) => page.find('.exp-fact-delayed');
  const vmMsg = (action, vm) =>
    wsMsg('experiment/vm', `exp1/${vm.name}`, action, vm);

  it('shows the VMs that wait, as listed and as their events change it', async () => {
    const page = await openPage();
    await apply({ ...running([]), vm_count: 3 });
    expect(delayedTag(page).exists()).toBe(false);

    const vms = [
      vm({ name: 'vm1' }),
      vm({
        name: 'vm2',
        running: false,
        state: 'BUILDING',
        delayed_start: 'user',
      }),
    ];
    // vm3 waits on another page
    await handle(
      wsMsg('experiment/vms', 'exp1', 'list', {
        vms,
        total: 2,
        running: 1,
        delayed: ['vm2', 'vm3'],
      }),
    );
    expect(textOf(delayedTag(page))).toBe('2 delayed VMs waiting');
    expect(textOf(delayedTile(page))).toBe('2 delayed');

    // its timer started the VM on the other page
    await handle(vmMsg('start', vm({ name: 'vm3', state: 'RUNNING' })));
    expect(textOf(delayedTag(page))).toBe('1 delayed VM waiting');
    expect(textOf(delayedTile(page))).toBe('1 delayed');

    // a user started the VM shown
    await handle(
      vmMsg(
        'start',
        vm({ name: 'vm2', state: 'RUNNING', delayed_start: 'user' }),
      ),
    );
    expect(delayedTag(page).exists()).toBe(false);
    expect(delayedTile(page).exists()).toBe(false);
  });

  it('counts down to the start of the timer VMs in the summary, the table and the details', async () => {
    vi.setSystemTime(Date.parse('2026-01-01T10:00:00Z'));
    const page = await openPage();
    await apply({ ...running([]), vm_count: 3 });
    const late = vm({
      name: 'vm2',
      running: false,
      state: 'BUILDING',
      delayed_start: 'timer:5m',
    });
    const manual = vm({
      name: 'vm3',
      running: false,
      state: 'BUILDING',
      delayed_start: 'user',
    });
    await handle(
      wsMsg('experiment/vms', 'exp1', 'list', {
        vms: [vm({ name: 'vm1' }), late, manual],
        total: 3,
        running: 1,
        delayed: ['vm2', 'vm3'],
        delayed_due: { vm2: '2026-01-01T10:04:12Z' },
      }),
    );
    const delayOf = (name) =>
      textOf(tableRows(page).find((r) => textOf(r.Node).includes(name)).Delay);
    expect(textOf(delayedTag(page))).toBe(
      '2 delayed VMs waiting, next starts in 4m 12s',
    );
    expect(delayOf('vm2')).toBe('starts in 4m 12s');
    expect(delayOf('vm3')).toBe('user');

    await page.setData({ expModal: { active: true, vm: late } });
    await flushPromises();
    const card = page.findComponent({ name: 'VmDetailsCard' });
    expect(card.props('delayedDue')).toBe('2026-01-01T10:04:12Z');

    vi.advanceTimersByTime(2000);
    await flushPromises();
    expect(delayOf('vm2')).toBe('starts in 4m 10s');
    expect(textOf(delayedTag(page))).toBe(
      '2 delayed VMs waiting, next starts in 4m 10s',
    );

    // the timer started it: the user VM has no countdown
    await handle(
      vmMsg('start', vm({ name: 'vm2', state: 'RUNNING', running: true })),
    );
    expect(textOf(delayedTag(page))).toBe('1 delayed VM waiting');
  });

  it('shows no tag for a list without delayed VMs', async () => {
    const page = await openPage();
    await apply(running([]));
    await handle(vmList('exp1', [vm({ name: 'vm1' })]));
    expect(delayedTag(page).exists()).toBe(false);
  });
});

describe('the netflow capture', () => {
  class FakeWebSocket extends EventTarget {
    static instances = [];
    constructor(url) {
      super();
      this.url = url;
      FakeWebSocket.instances.push(this);
    }
    close() {}
    // the socket closes with this code
    closeWith(code, reason = '') {
      this.dispatchEvent(Object.assign(new Event('close'), { code, reason }));
    }
  }

  let freshness;
  beforeEach(async () => {
    FakeWebSocket.instances = [];
    vi.stubGlobal('WebSocket', FakeWebSocket);
    freshness = await import('@/utils/freshness.js');
    // a capture is running on the server, so the page joins it
    axios.get.mockImplementation(async (path) => {
      if (path.endsWith('/netflow')) return { data: {} };
      throw new Error('not found');
    });
  });

  afterEach(() => {
    freshness.setWsDown(false);
    vi.unstubAllGlobals();
  });

  // the page on the netflow tab, joined to the running capture
  async function capturing() {
    const page = await openPage({ activeTab: 'netflow' });
    await apply(running([]));
    const socket = FakeWebSocket.instances.at(-1);
    socket.dispatchEvent(new Event('open'));
    return { page, socket };
  }

  const markers = (page) => page.findAll('.netflow-marker td').map(textOf);
  const toggle = (page) =>
    page.find('button[aria-label$="netflow capture"]').attributes('aria-label');

  it.each([
    [
      'the server shutting down',
      1001,
      'Capture stopped: phēnix server shutting down',
      'Start netflow capture',
    ],
    [
      'a lost connection',
      1006,
      'Lost the connection to the phēnix server',
      'Stop netflow capture',
    ],
  ])(
    'says the capture stream ended after %s',
    async (_, code, marker, button) => {
      const { page, socket } = await capturing();
      expect(toggle(page)).toBe('Stop netflow capture');

      socket.closeWith(code);
      await flushPromises();
      expect(markers(page).filter((t) => t.includes('phēnix'))).toEqual([
        marker,
      ]);
      expect(toggle(page)).toBe(button);
    },
  );

  it('offers the recorded captures for download', async () => {
    axios.get.mockImplementation(async (path) => {
      if (path.endsWith('/netflow')) return { data: {} };
      if (path.endsWith('/netflow/captures')) return { data: { captures: [] } };
      throw new Error('not found');
    });
    const { page } = await capturing();
    const button = page
      .findAll('button')
      .find((b) => textOf(b) === 'Download captures');
    expect(button).toBeDefined();

    await button.trigger('click');
    await flushPromises();
    expect(axios.get).toHaveBeenCalledWith(
      expect.stringMatching(/^experiments\/[^/]+\/netflow\/captures$/),
    );
    expect(textOf(page.find('.netflow-captures .modal-card-body'))).toBe(
      'No captures recorded yet. Start a capture with the netflow button to record one.',
    );
  });

  it('says nothing of a stream the server ended normally', async () => {
    const { page, socket } = await capturing();
    socket.closeWith(1000, 'netflow stopped');
    await flushPromises();
    expect(markers(page).filter((t) => t.includes('phēnix'))).toEqual([]);
  });
});

describe('the view state kept for each user', () => {
  const activeTab = (page) => textOf(page.find('.tabs li.is-active'));
  const openTab = async (page, label) => {
    await page
      .findAll('.tabs li a')
      .find((a) => textOf(a) === label)
      .trigger('click');
    await flushPromises();
  };
  const openAt = (route) =>
    mountPage(RunningExperiment, {
      route,
      stubs: { RouterLink: RouterLinkStub },
    });

  it('opens a plain visit on the tab the user left, and a link on its own', async () => {
    const first = await openPage();
    await openTab(first, 'Files');
    first.unmount();

    const again = await openAt('/experiment/exp1');
    expect(activeTab(again)).toBe('Files');
    expect(again.router.currentRoute.value.query).toEqual({});
    again.unmount();

    const linked = await openAt('/experiment/exp1?vm=vm1');
    expect(activeTab(linked)).toBe('VMs');
    linked.unmount();
    // the plain URL, as after the VM's card closes and a reload
    const reloaded = await openAt('/experiment/exp1');
    expect(activeTab(reloaded)).toBe('VMs');
    reloaded.unmount();
    expect(activeTab(await openAt('/experiment/exp1?tab=vnc'))).toBe('VNC');

    resetMocks({ store: { token: 't', features: [], username: 'bob' } });
    expect(activeTab(await openAt('/experiment/exp1'))).toBe('VMs');
  });

  it('opens the VNC tab at the zoom the user left, asking for its screenshot size', async () => {
    const first = await openAt('/experiment/exp1?tab=vnc');
    await apply(running([]));
    await first.find('.vnc-tiles-zoom .b-slider-thumb').trigger('keydown', {
      key: 'End',
    });
    await flushPromises();
    expect(screenshotSizes()).toEqual(['800']);
    first.unmount();

    ws.sent.length = 0;
    await openAt('/experiment/exp1?tab=vnc');
    expect(screenshotSizes()).toEqual(['800']);
  });
});

describe('the VM card', () => {
  it.each([
    ['runs the soh app', ['ntp', 'soh'], true],
    ['does not', ['ntp'], false],
    ['lists no apps', undefined, false],
  ])(
    'gets the State of Health section when the experiment %s',
    async (_, apps, sohApp) => {
      const page = await openPage();
      await apply({ ...running([vm({ name: 'vm1' })]), apps });
      await page.setData({
        expModal: { active: true, vm: vm({ name: 'vm1' }) },
      });
      await flushPromises();
      expect(
        page.findComponent({ name: 'VmDetailsCard' }).props('sohApp'),
      ).toBe(sohApp);
    },
  );
});
