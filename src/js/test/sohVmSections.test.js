// The State of Health sections of one VM (components/soh/SohVmSections.vue):
// the status line, the bar, the counts, the configuration and the tables.
import { describe, expect, it } from 'vitest';
import { defineComponent, h } from 'vue';

import SohVmSections from '@/components/soh/SohVmSections.vue';
import { sohProgress, sohVmDetail } from './helpers/fixtures.js';
import { mountComponent, tableRows, textOf } from './helpers/mount.js';

const render = (props) =>
  mountComponent(SohVmSections, { props: { experiment: 'demo', ...props } });

const status = (wrapper) => textOf(wrapper.find('.soh-vm-status-text'));
const statusIcon = (wrapper) =>
  wrapper.find('.soh-vm-status-text [data-icon]').attributes('data-icon');
// the heading of each kind's table, in order
const kindHeadings = (wrapper) =>
  wrapper.findAll('.soh-vm-kind .soh-vm-heading').map(textOf);
// each row of a kind's table as its cells' text
const rowsOf = (wrapper, key) =>
  tableRows(wrapper.find(`.soh-vm-kind-${key}`)).map((cells) =>
    Object.fromEntries(
      Object.entries(cells).map(([label, cell]) => [label, textOf(cell)]),
    ),
  );
const stats = (wrapper) =>
  wrapper
    .findAll('.stat')
    .map((s) => [textOf(s.find('dt')), textOf(s.find('dd'))]);
const configuration = (wrapper) =>
  wrapper
    .findAll('.soh-vm-config-item')
    .map((item) => [textOf(item.find('dt')), textOf(item.find('dd'))]);

describe('the status line', () => {
  it.each([
    ['failing checks', sohVmDetail(), '1 failing', 'exclamation-triangle'],
    [
      'passing checks',
      sohVmDetail({
        results: { files: [{ timestamp: 't', success: 'ok', error: '' }] },
      }),
      'All passing',
      'check-circle',
    ],
    [
      'no results yet',
      sohVmDetail({ results: null }),
      'Not checked yet',
      'question-circle',
    ],
    [
      'a VM the soh app skips',
      sohVmDetail({
        results: null,
        configured: { checked: false, skip_reason: 'listed in skipHosts' },
      }),
      'The soh app does not check this VM: listed in skipHosts.',
      'ban',
    ],
    [
      'a configuration that cannot be read',
      sohVmDetail({
        results: null,
        configured: { checked: false, error: 'expected a list' },
      }),
      'The soh app configuration cannot be read: expected a list',
      'exclamation-triangle',
    ],
  ])('tells %s with an icon and text', async (_, detail, text, icon) => {
    const wrapper = await render({ detail });
    expect(status(wrapper)).toBe(text);
    expect(statusIcon(wrapper)).toBe(icon);
  });

  it('gives the last check time', async () => {
    const wrapper = await render({ detail: sohVmDetail() });
    expect(wrapper.find('.soh-vm-checked time').attributes('datetime')).toBe(
      '2026-12-01T14:03:40Z',
    );
  });

  it('says it is loading, or why it could not load', async () => {
    const loading = await render({ detail: null, loading: true });
    expect(textOf(loading)).toBe('Reading the State of Health of the VM…');

    const failed = await render({ detail: null, error: 'Not Found: no VM' });
    expect(textOf(failed.find('.notification.is-danger'))).toBe(
      'Not Found: no VM',
    );
  });
});

describe('the counts', () => {
  it('tile the checks, passing, failing and CPU load', async () => {
    const wrapper = await render({ detail: sohVmDetail() });
    expect(stats(wrapper)).toEqual([
      ['Checks', '5'],
      ['Passing', '4'],
      ['Failing', '1'],
      ['CPU load', '0.15'],
    ]);

    await wrapper.setProps({ detail: sohVmDetail({ results: null }) });
    expect(stats(wrapper).at(-1)).toEqual(['CPU load', 'None']);
  });
});

describe('the bar', () => {
  it('shows only while a run is active', async () => {
    const wrapper = await render({ detail: sohVmDetail(), progress: null });
    expect(wrapper.find('progress').exists()).toBe(false);

    await wrapper.setProps({ progress: sohProgress() });
    expect(wrapper.find('progress').attributes('aria-label')).toBe(
      'Progress of the State of Health checks of experiment demo',
    );

    await wrapper.setProps({ progress: sohProgress({ phase: 'done' }) });
    expect(wrapper.find('progress').exists()).toBe(false);
  });

  it('gives way to the failure', async () => {
    const wrapper = await render({
      detail: sohVmDetail(),
      failure: { operation: 'soh', phase: 'files', error: 'no C2' },
    });
    expect(textOf(wrapper.find('.exp-progress-failure'))).toBe(
      'Failed at Files: no C2',
    );
  });
});

describe('the tables', () => {
  it('show each kind with results or targets, hiding the empty ones', async () => {
    const wrapper = await render({ detail: sohVmDetail() });
    expect(kindHeadings(wrapper)).toEqual([
      'Networking 1/1 passing',
      'Reachability 2/2 passing',
      'Files 1/1 passing',
      'Services 0/1 passing',
      'Listening ports 0/1 passing',
      'Custom tests 0/1 passing',
    ]);
    expect(
      wrapper.findAll('.soh-vm-kind caption').map((c) => textOf(c)),
    ).toContain('Services checks of VM web');
  });

  it('show each result with an icon and text, newest first', async () => {
    const wrapper = await render({ detail: sohVmDetail() });
    expect(rowsOf(wrapper, 'services')).toEqual([
      {
        Target: 'sshd',
        Result: 'Failed',
        Detail: 'service not running',
        Checked: expect.stringContaining('2026-12-01'),
      },
    ]);
    expect(
      wrapper
        .find('.soh-vm-kind-services .soh-vm-result [data-icon]')
        .attributes('data-icon'),
    ).toBe('exclamation-triangle');
    expect(rowsOf(wrapper, 'reachability').map((r) => r.Target)).toEqual([
      'db (10.0.0.2) tcp/5432',
      'db (10.0.0.2)',
    ]);
    expect(rowsOf(wrapper, 'reachability')[0].Source).toBe('web');
  });

  it('say Not checked yet for a target with no result', async () => {
    const wrapper = await render({ detail: sohVmDetail() });
    expect(rowsOf(wrapper, 'listeners')).toEqual([
      { Target: '22', Result: 'Not checked yet', Detail: '', Checked: '' },
    ]);
    expect(rowsOf(wrapper, 'customTests')[0].Result).toBe('Not checked yet');
  });

  it('use the heading level they are given', async () => {
    const wrapper = await render({ detail: sohVmDetail(), headingLevel: 4 });
    expect(wrapper.findAll('h4.soh-vm-heading').length).toBeGreaterThan(0);
    expect(wrapper.findAll('h3').length).toBe(0);
  });
});

describe('the configuration', () => {
  it('lists networking and reachability settings, which no table matches', async () => {
    const wrapper = await render({ detail: sohVmDetail() });
    expect(configuration(wrapper)).toEqual([
      ['Network config', 'On'],
      ['Interfaces', 'eth0, VLAN EXP-1, 10.0.0.1, static'],
      ['Reachability', 'sample'],
      ['Custom reachability', 'db|eth0 tcp/5432'],
      ['Custom tests', 'web-up (bash)'],
    ]);
    // the custom reachability entry is no row of the reachability table
    expect(rowsOf(wrapper, 'reachability')).toHaveLength(2);
  });

  it('says what is off and leaves out the empty lists', async () => {
    const wrapper = await render({
      detail: sohVmDetail({
        configured: {
          checked: true,
          network_config: false,
          interfaces: [],
          reachability: '',
          custom_reachability: [],
          custom_tests: [],
        },
      }),
    });
    expect(configuration(wrapper)).toEqual([
      ['Network config', 'Off'],
      ['Reachability', 'off'],
    ]);
  });

  it('is left out for a VM the soh app skips', async () => {
    const wrapper = await render({
      detail: sohVmDetail({
        results: null,
        configured: { checked: false, skip_reason: 'external node' },
      }),
    });
    expect(wrapper.find('.soh-vm-config').exists()).toBe(false);
    expect(wrapper.findAll('.soh-vm-kind')).toHaveLength(0);
  });
});

describe('user text', () => {
  it('shows names as text, and never reads a test script', async () => {
    const read = [];
    // records every key read from an object, at any depth
    const watched = (value) =>
      value && typeof value === 'object'
        ? new Proxy(value, {
            get(target, key, receiver) {
              read.push(key);
              return watched(Reflect.get(target, key, receiver));
            },
          })
        : value;
    const html = '<img src=x onerror=alert(1)>';
    const detail = sohVmDetail({
      tags: {},
      configured: {
        ...sohVmDetail().configured,
        files: [html],
        custom_tests: [
          { name: html, executor: 'bash', testScript: 'rm -rf /' },
        ],
      },
    });

    // from a parent, as test-utils reads every key of the props it mounts with
    const shown = watched(detail);
    const Parent = defineComponent({
      render: () => h(SohVmSections, { detail: shown, experiment: 'demo' }),
    });
    const wrapper = await mountComponent(Parent);

    expect(wrapper.find('img').exists()).toBe(false);
    expect(textOf(wrapper)).toContain(html);
    expect(textOf(wrapper)).not.toContain('rm -rf');
    expect(read).toContain('custom_tests');
    expect(read).not.toContain('testScript');
  });
});
