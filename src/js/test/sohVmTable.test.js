// The VM list of the State of Health overview (components/soh/SohVmTable.vue):
// its rows, the problems filter, its pages, the open event and its hidden
// caption.
import { describe, expect, it } from 'vitest';

import SohVmTable, { VMS_PER_PAGE } from '@/components/soh/SohVmTable.vue';
import { clockTime } from '@/utils/sohOverview.js';
import { componentDeclarations } from './helpers/css.js';
import { sohVmRow, sohVmRows } from './helpers/fixtures.js';
import {
  mountComponent,
  tableHeader,
  tableRows,
  textOf,
} from './helpers/mount.js';

const table = (props) =>
  mountComponent(SohVmTable, {
    props: { experiment: 'demo', rows: [], ...props },
  });

// the rows of a mounted table
const rows = [
  sohVmRow(),
  sohVmRow({
    name: 'db',
    checks: { total: 3, passing: 3, failing: 0 },
    failing_kinds: [],
  }),
  sohVmRow({
    name: 'plc',
    state: 'notrunning',
    checks: { total: 0, passing: 0, failing: 0 },
    failing_kinds: [],
    last_checked: undefined,
  }),
  sohVmRow({
    name: 'ext',
    state: 'external',
    checked: false,
    checks: { total: 0, passing: 0, failing: 0 },
    failing_kinds: [],
    last_checked: undefined,
  }),
];

const names = (wrapper) =>
  tableRows(wrapper).map((cells) => textOf(cells.Node));

describe('SohVmTable', () => {
  it('lists each VM by name with its state, checks and failures', async () => {
    const wrapper = await table({ rows });
    const shown = tableRows(wrapper).map((cells) => ({
      node: textOf(cells.Node),
      label: cells.Node.find('button').attributes('aria-label'),
      state: [
        textOf(cells.State),
        cells.State.find('[data-icon]').attributes('data-icon'),
      ],
      checks: textOf(cells.Checks),
      failing: textOf(cells.Failing),
    }));
    expect(shown).toEqual([
      {
        node: 'db',
        label: 'Open State of Health of db',
        state: ['Running', 'play-circle'],
        checks: '3/3 passing',
        failing: '0',
      },
      {
        node: 'ext',
        label: 'Open State of Health of ext',
        state: ['External', 'plug'],
        checks: '— Not checked by SOH',
        failing: '—',
      },
      {
        node: 'plc',
        label: 'Open State of Health of plc',
        state: ['Not running', 'stop'],
        checks: '— Not checked yet',
        failing: '—',
      },
      {
        node: 'web',
        label: 'Open State of Health of web',
        state: ['Running', 'play-circle'],
        checks: '4/5 passing',
        failing: '1 service',
      },
    ]);
    const web = tableRows(wrapper)[3];
    expect(textOf(web['Last checked'])).toContain(
      clockTime('2026-12-01T14:03:40Z'),
    );
    expect(textOf(tableRows(wrapper)[0]['Last checked'])).not.toBe('—');
    expect(textOf(tableRows(wrapper)[2]['Last checked'])).toBe('—');
  });

  it('shows a dash for a VM no longer checked, not its stored counts', async () => {
    const wrapper = await table({
      rows: [{ ...rows[1], checked: false }],
    });
    const [{ Checks, Failing }] = tableRows(wrapper);
    expect(Checks.find('.dash').exists()).toBe(true);
    expect(textOf(Checks)).not.toContain('3/3');
    expect(textOf(Failing)).toBe('—');
  });

  it('names the table for screen readers only, with no caption in view', async () => {
    const wrapper = await table({ rows });
    expect(textOf(wrapper.find('table caption'))).toBe(
      'VMs of experiment demo',
    );
    // happy-dom lays nothing out, so this reads the rule that hides it
    expect(
      componentDeclarations(
        'src/components/soh/SohVmTable.vue',
        '.soh-vm-table :deep(caption)',
      ),
    ).toEqual({
      position: 'absolute',
      width: '1px',
      height: '1px',
      overflow: 'hidden',
      'clip-path': 'inset(50%)',
      'white-space': 'nowrap',
    });
  });

  it('shows only the VMs with problems when asked, and says when there are none', async () => {
    const wrapper = await table({ rows, failingOnly: true });
    expect(names(wrapper)).toEqual(['plc', 'web']);

    await wrapper.setProps({ rows: [rows[1]] });
    expect(textOf(wrapper.find('tbody'))).toBe('No VMs with problems');
    await wrapper.setProps({ rows: [], failingOnly: false });
    expect(textOf(wrapper.find('tbody'))).toBe('No VMs');
  });

  it('asks for the filter from its switch', async () => {
    const wrapper = await table({ rows });
    const filter = wrapper.find('.soh-vm-table-filter');
    expect(textOf(filter)).toBe('Only VMs with problems');
    await filter.find('input').setValue(true);
    expect(wrapper.emitted('update:failingOnly')).toEqual([[true]]);
  });

  it.each([
    ['loading', { loading: true }, 'Loading VMs…'],
    ['with an error', { error: 'Could not load the VMs: boom' }, ''],
  ])('says nothing is listed while %s', async (_, props, text) => {
    const wrapper = await table(props);
    expect(textOf(wrapper.find('tbody'))).toBe(text);
    expect(wrapper.find('.soh-vm-table-error').exists()).toBe(!!props.error);
  });

  it(`pages more than ${VMS_PER_PAGE} VMs`, async () => {
    const one = await table({ rows: sohVmRows(VMS_PER_PAGE) });
    expect(tableRows(one)).toHaveLength(VMS_PER_PAGE);
    expect(one.find('.pagination').exists()).toBe(false);

    const more = await table({ rows: sohVmRows(VMS_PER_PAGE + 1) });
    expect(tableRows(more)).toHaveLength(VMS_PER_PAGE);
    expect(names(more)[0]).toBe('vm-01');
    await more.find('.pagination-next').trigger('click');
    expect(names(more)).toEqual([`vm-${VMS_PER_PAGE + 1}`]);
  });

  it('goes back to the first page when the filter changes', async () => {
    const list = sohVmRows(VMS_PER_PAGE + 1, {
      checks: { total: 1, passing: 0, failing: 1 },
    });
    const wrapper = await table({ rows: list });
    await wrapper.find('.pagination-next').trigger('click');
    await wrapper.setProps({ failingOnly: true });
    expect(names(wrapper)[0]).toBe('vm-01');
  });

  it('opens a VM from its name, with the button as the opener', async () => {
    const wrapper = await table({ rows });
    const button = tableRows(wrapper)[3].Node.find('button');
    await button.trigger('click');
    expect(wrapper.emitted('open')).toEqual([['web', button.element]]);
  });

  // a and b share a state, a and c and b and d a failing count
  const sortable = [
    sohVmRow({
      name: 'c',
      state: 'notrunning',
      checks: { total: 2, passing: 2, failing: 0 },
      last_checked: '2026-12-01T14:07:00Z',
    }),
    sohVmRow({
      name: 'b',
      checks: { total: 2, passing: 0, failing: 2 },
      last_checked: '2026-12-01T14:03:00Z',
    }),
    sohVmRow({
      name: 'd',
      state: 'external',
      checks: { total: 2, passing: 0, failing: 2 },
      last_checked: '2026-12-01T14:01:00Z',
    }),
    sohVmRow({
      name: 'a',
      checks: { total: 2, passing: 2, failing: 0 },
      last_checked: '2026-12-01T14:05:00Z',
    }),
  ];

  it.each([
    ['State', ['d', 'c', 'a', 'b'], ['b', 'a', 'c', 'd']],
    ['Failing', ['a', 'c', 'b', 'd'], ['d', 'b', 'c', 'a']],
    ['Last checked', ['d', 'b', 'a', 'c'], ['c', 'a', 'b', 'd']],
  ])(
    'sorts by %s, then by name, up and down',
    async (label, ascending, descending) => {
      const wrapper = await table({ rows: sortable });
      expect(names(wrapper)).toEqual(['a', 'b', 'c', 'd']);
      await tableHeader(wrapper, label).trigger('click');
      expect(names(wrapper)).toEqual(ascending);
      await tableHeader(wrapper, label).trigger('click');
      expect(names(wrapper)).toEqual(descending);
    },
  );

  it('sorts by name, A to Z first, and turns the order on a click', async () => {
    const wrapper = await table({ rows: sortable });
    await tableHeader(wrapper, 'Node').trigger('click');
    expect(names(wrapper)).toEqual(['d', 'c', 'b', 'a']);
    await tableHeader(wrapper, 'Node').trigger('click');
    expect(names(wrapper)).toEqual(['a', 'b', 'c', 'd']);
  });
});
