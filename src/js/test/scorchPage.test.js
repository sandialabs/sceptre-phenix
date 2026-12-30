// The SCORCH page: rows for experiments created while open, the run button
// that waits for the server's report, and rows kept current by the websocket.
import { flushPromises } from '@vue/test-utils';
import fc from 'fast-check';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { axios, modules, notify, rbac, resetMocks, ws } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/rbac.js', modules.rbac);
vi.mock('@/utils/axios.js', modules.axios);
vi.mock('@/utils/errorNotif.js', modules.errorNotif);
vi.mock('@/utils/websocket', modules.websocket);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/pageLoader.js', modules.pageLoader);
// its terminal needs a browser
vi.mock('@/components/MiniTerminal.vue', modules.stub);

import { nextTick } from 'vue';

import { scorchTotals } from '@/utils/pageTotals.js';
import Scorch from '@/views/Scorch.vue';
import { never } from './helpers/async.js';
import { httpError, wsMsg } from './helpers/fixtures.js';
import {
  byLabel,
  confirmDialog,
  dialogs,
  mountPage,
  tableRows,
  textOf,
  toasts,
} from './helpers/mount.js';
import { denyOnly } from './helpers/permissions.js';

// the page, listing these rows and holding these terminals
const page = (experiments = [], terminals = {}) =>
  mountPage(Scorch, { route: '/scorch', data: { experiments, terminals } });

// a started experiment whose SCORCH pipeline has two named runs
const row = (scorch = {}, extra = {}) => ({
  name: 'exp1',
  running: true,
  status: 'started',
  scorch: { running: false, run: -1, runs: ['first', 'second'], ...scorch },
  terminal: false,
  ...extra,
});

const scorchMsg = (action, run = 0, result) =>
  wsMsg('apps/scorch', `exp1/${run}`, action, result);
const expMsg = (action, result) => wsMsg('experiment', 'exp1', action, result);

// passes a websocket message to the page, and waits for it to draw
async function handle(msg) {
  for (const handler of ws.handlers) handler(msg);
  await flushPromises();
}

// what each row shows: its name, both statuses and the SCORCH button
const shown = (wrapper) =>
  tableRows(wrapper).map((cells) => {
    const button = cells['SCORCH Status'].find('button');
    return {
      name: textOf(cells.Experiment.find('a')),
      status: textOf(cells['Experiment Status'].find('.tag')),
      scorch: textOf(cells['SCORCH Status'].find('.tag')),
      button: button.exists() ? button.attributes('aria-label') : null,
      spinning: button.exists() && button.classes('is-loading'),
      terminal: cells.Terminal.find('button').exists(),
    };
  });

beforeEach(() => resetMocks({ store: {} }));

afterEach(() => vi.useRealTimers());

describe('a created experiment', () => {
  const created = { name: 'exp1', apps: ['scorch'], running: false };

  it('is added as stopped, with its run names', async () => {
    axios.get.mockResolvedValue({
      data: { app_running: false, running: -1, pipelines: [{ name: 'first' }] },
    });
    const wrapper = await page();

    await handle(expMsg('create', created));

    expect(axios.get.mock.calls[0][0]).toBe(
      'experiments/exp1/scorch/pipelines',
    );
    expect(shown(wrapper)).toEqual([
      {
        name: 'exp1',
        status: 'stopped',
        scorch: 'stopped',
        button: 'Start first',
        spinning: false,
        terminal: false,
      },
    ]);
    expect(byLabel(wrapper, 'Start experiment exp1').exists()).toBe(true);
    expect(toasts().map((t) => t.text)).toEqual([
      'The exp1 experiment has been created.',
    ]);
  });

  it('is left out when the SCORCH list would not show it', async () => {
    const wrapper = await page();
    await handle(expMsg('create', { name: 'b', apps: ['soh'] }));

    rbac.allowed = denyOnly(['experiments/apps']);
    await handle(expMsg('create', created));

    expect(axios.get).not.toHaveBeenCalled();
    expect(tableRows(wrapper)).toEqual([]);
  });
});

describe('the run button', () => {
  // the SCORCH button of the only row, found again after each change
  const scorchButton = (wrapper) =>
    tableRows(wrapper)[0]['SCORCH Status'].find('button');

  it('spins until the server reports the run started, then stopped', async () => {
    axios.post.mockReturnValue(never());
    axios.delete.mockReturnValue(never());
    const wrapper = await page([row()]);
    expect(scorchButton(wrapper).attributes('aria-label')).toBe('Start first');

    await scorchButton(wrapper).trigger('click');
    expect(axios.post).toHaveBeenCalledWith(
      'experiments/exp1/scorch/pipelines/0',
    );
    expect(shown(wrapper)[0].spinning).toBe(true);
    // a second press while it spins does nothing, even past the disabled button
    const spinning = scorchButton(wrapper);
    expect(spinning.attributes('disabled')).toBeDefined();
    spinning.element.disabled = false;
    await spinning.trigger('click');
    expect(axios.post).toHaveBeenCalledTimes(1);

    await handle(scorchMsg('start', 1));
    expect(shown(wrapper)[0]).toMatchObject({
      scorch: 'running',
      button: 'Stop second',
      spinning: false,
    });

    await scorchButton(wrapper).trigger('click');
    expect(axios.delete).toHaveBeenCalledWith(
      'experiments/exp1/scorch/pipelines/1',
    );
    await handle(scorchMsg('success', 1));
    expect(shown(wrapper)[0]).toMatchObject({
      scorch: 'stopped',
      spinning: false,
    });
  });

  it('stops spinning when no report comes', async () => {
    axios.post.mockReturnValue(never());
    const wrapper = await page([row()]);
    vi.useFakeTimers();

    await scorchButton(wrapper).trigger('click');
    expect(shown(wrapper)[0].spinning).toBe(true);
    vi.runOnlyPendingTimers();
    await nextTick();
    expect(shown(wrapper)[0].spinning).toBe(false);
  });

  it('stops spinning and reports a request that fails', async () => {
    const err = new Error('forbidden');
    axios.post.mockRejectedValue(err);
    const wrapper = await page([row()]);

    await scorchButton(wrapper).trigger('click');
    await flushPromises();
    expect(shown(wrapper)[0].spinning).toBe(false);
    expect(notify.error).toHaveBeenCalledWith(err);
  });

  it('reports a failed run', async () => {
    const wrapper = await page([row({ running: true, run: 0 })]);
    await handle(scorchMsg('error', 0, { error: 'component cc failed' }));

    expect(shown(wrapper)[0].scorch).toBe('stopped');
    expect(notify.show).toHaveBeenCalledWith('component cc failed');
  });
});

describe('experiment messages', () => {
  it('keep the SCORCH state over a start, and end the run on a stop', async () => {
    const wrapper = await page(
      [row({ running: true, run: 0 }, { terminal: true })],
      { exp1: { name: 'cc' } },
    );

    await handle(expMsg('start', { name: 'exp1', running: true }));
    expect(shown(wrapper)).toEqual([
      {
        name: 'exp1',
        status: 'started',
        scorch: 'running',
        button: 'Stop first',
        spinning: false,
        terminal: true,
      },
    ]);

    await handle(expMsg('stop', { name: 'exp1', running: false }));
    expect(shown(wrapper)).toEqual([
      {
        name: 'exp1',
        status: 'stopped',
        scorch: 'stopped',
        button: 'Start first',
        spinning: false,
        terminal: false,
      },
    ]);
    expect(wrapper.vm.terminals).toEqual({});
  });

  it('drop the row of a deleted experiment', async () => {
    const wrapper = await page([row()]);
    await handle(expMsg('delete'));
    expect(tableRows(wrapper)).toEqual([]);
  });
});

describe('the experiment button', () => {
  it.each([
    [
      true,
      'Stop experiment a<b>',
      'Stop the Experiment',
      'Stop',
      'stop',
      ['.dialog-message', 'This will stop the a&lt;b&gt; experiment.'],
    ],
    [
      false,
      'Start experiment a<b>',
      'Start the Experiment',
      'Start',
      'start',
      ['.dialog-message', 'This will start the a&lt;b&gt; experiment.'],
    ],
  ])(
    'asks once, naming the experiment escaped, then sends the request (running: %s)',
    async (running, label, title, confirmText, path, [message, html]) => {
      axios.post.mockResolvedValue({});
      const wrapper = await page([row({}, { name: 'a<b>', running })]);

      await byLabel(wrapper, label).trigger('click');
      const [dialog] = dialogs();
      expect(textOf(dialog.querySelector('.modal-card-title'))).toBe(title);
      expect(textOf(dialog.querySelector('footer .button:last-child'))).toBe(
        confirmText,
      );
      expect(dialog.querySelector(message).innerHTML).toBe(html);
      await confirmDialog();
      expect(axios.post).toHaveBeenCalledWith(`experiments/a<b>/${path}`);
    },
  );

  it('sends nothing when canceled, and reports a refused request', async () => {
    const wrapper = await page([row()]);
    const button = byLabel(wrapper, 'Stop experiment exp1');

    await button.trigger('click');
    dialogs().at(-1).querySelector('footer .button:first-child').click();
    await flushPromises();
    expect(axios.post).not.toHaveBeenCalled();

    const err = new Error('forbidden');
    axios.post.mockRejectedValue(err);
    await button.trigger('click');
    await confirmDialog();
    expect(notify.error).toHaveBeenCalledWith(err);
  });

  it.each([
    ['its VMs survived', { retry: 'force' }, true],
    ['it failed otherwise', undefined, false],
  ])('offers to force a stop only when %s', async (_, metadata, offered) => {
    axios.post
      .mockRejectedValueOnce(httpError(400, { message: 'unable', metadata }))
      .mockResolvedValue({});
    const wrapper = await page([row()]);

    await byLabel(wrapper, 'Stop experiment exp1').trigger('click');
    await confirmDialog();
    expect(notify.error).toHaveBeenCalledTimes(1);

    const titles = dialogs().map((d) => textOf(d.querySelector('header')));
    expect(titles.includes('Force the Stop')).toBe(offered);
    if (!offered) return;

    await confirmDialog();
    expect(axios.post.mock.calls).toEqual([
      ['experiments/exp1/stop'],
      ['experiments/exp1/stop', null, { params: { force: true } }],
    ]);
  });
});

describe('the stop options', () => {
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

  it('sends the options picked, and keeps them in a forced stop', async () => {
    axios.post
      .mockRejectedValueOnce(
        httpError(502, { message: 'unable', metadata: { retry: 'force' } }),
      )
      .mockResolvedValue({});
    const wrapper = await page([row()]);
    // a restart is left to the Experiments page
    expect(byLabel(wrapper, 'Restart experiment exp1').exists()).toBe(false);

    await byLabel(wrapper, 'Stop experiment exp1').trigger('click');
    await pickOption('Keep the injection snapshots');
    await confirmDialog();
    await confirmDialog();
    expect(axios.post.mock.calls).toEqual([
      [
        'experiments/exp1/stop',
        null,
        { params: { keepInjectionSnapshots: true } },
      ],
      [
        'experiments/exp1/stop',
        null,
        { params: { force: true, keepInjectionSnapshots: true } },
      ],
    ]);
  });
});

describe('the links of a row', () => {
  it('show the experiment icon on the link to the experiment page only', async () => {
    const wrapper = await page([row()]);
    const go = byLabel(wrapper, 'Go to experiment exp1');
    expect(go.attributes('href')).toBe('/experiment/exp1');
    expect(go.find('[data-icon]').attributes('data-icon')).toBe('flask');
    const runs = byLabel(wrapper, 'Go to SCORCH runs of exp1');
    expect(runs.find('[data-icon]').attributes('data-icon')).toBe(
      'arrow-right',
    );
  });
});

describe('the SCORCH totals', () => {
  // the strip's stats, as "label: value"
  const totalsText = (wrapper) =>
    wrapper
      .findAll('[aria-label="SCORCH totals"] .stat')
      .map((s) => `${textOf(s.find('dt'))}: ${textOf(s.find('dd'))}`);

  it('counts the experiments, their pipelines and those running, whatever the search', async () => {
    const wrapper = await mountPage(Scorch, {
      route: '/scorch',
      data: {
        loaded: true,
        experiments: [
          row({ running: true, run: 1 }),
          row({ runs: ['only'] }, { name: 'exp2' }),
          row({ runs: [] }, { name: 'exp3' }),
        ],
      },
    });
    const want = ['Experiments: 3', 'Runs: 3', 'Running: 1'];
    expect(totalsText(wrapper)).toEqual(want);
    expect(
      wrapper.find('[aria-label="SCORCH totals"] .stat-running').classes(),
    ).toContain('is-success');

    await wrapper
      .find('input[placeholder="Find an Experiment"]')
      .setValue('exp2');
    expect(tableRows(wrapper)).toHaveLength(1);
    expect(totalsText(wrapper)).toEqual(want);
  });

  it('shows the counts as unknown before the list loads', async () => {
    const wrapper = await page();
    expect(totalsText(wrapper)).toEqual([
      'Experiments: …',
      'Runs: …',
      'Running: …',
    ]);
  });

  it('adds up any list of experiments', () => {
    const exp = fc.record({
      runs: fc.nat(5),
      running: fc.boolean(),
    });
    fc.assert(
      fc.property(fc.array(exp, { maxLength: 20 }), (exps) => {
        const got = scorchTotals(
          exps.map(({ runs, running }, i) =>
            row(
              { running, runs: Array.from({ length: runs }, () => 'r') },
              { name: `e${i}` },
            ),
          ),
        );
        expect(got.experiments).toBe(exps.length);
        expect(got.pipelines).toBe(exps.reduce((n, e) => n + e.runs, 0));
        expect(got.running).toBe(exps.filter((e) => e.running).length);
        expect(got.running).toBeLessThanOrEqual(got.experiments);
      }),
    );
  });
});

describe('the view state kept for each user', () => {
  const rows = () => [
    row({}, { name: 'alpha' }),
    row({}, { name: 'beta' }),
    row({}, { name: 'gamma' }),
  ];
  const search = (wrapper) =>
    wrapper.find('input[placeholder="Find an Experiment"]');
  const names = (wrapper) => shown(wrapper).map(({ name }) => name);
  const nameHeader = (wrapper) =>
    wrapper.findAll('thead th').find((th) => textOf(th) === 'Experiment');

  // searches and sorts by name, last first, then leaves
  async function leaveFiltered() {
    const first = await page(rows());
    await search(first).setValue('a');
    await nameHeader(first).trigger('click');
    expect(names(first)).toEqual(['gamma', 'beta', 'alpha']);
    await search(first).setValue('mm');
    first.unmount();
  }

  it('opens with the search and the sort the user left', async () => {
    await leaveFiltered();
    const again = await page(rows());
    expect(search(again).element.value).toBe('mm');
    expect(names(again)).toEqual(['gamma']);

    await byLabel(again, 'Clear experiment search').trigger('click');
    again.unmount();
    const cleared = await page(rows());
    expect(search(cleared).element.value).toBe('');
    expect(names(cleared)).toEqual(['gamma', 'beta', 'alpha']);
  });

  it('shows another user the defaults', async () => {
    await leaveFiltered();
    resetMocks({ store: { username: 'bob' } });
    const other = await page(rows());
    expect(search(other).element.value).toBe('');
    expect(names(other)).toEqual(['alpha', 'beta', 'gamma']);
  });
});
