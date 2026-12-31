// A VM card of the State of Health graph (components/soh/SohFlowNode.vue):
// its state and health as text with an icon, its name button, its chips and
// its compact form when the graph is zoomed far out.
import { VueFlowInjection } from '@vue-flow/core';
import fc from 'fast-check';
import { describe, expect, it, vi } from 'vitest';
import { ref } from 'vue';

import SohFlowNode from '@/components/soh/SohFlowNode.vue';
import { SOH_OPEN, toFlowNodes } from '@/utils/soh/flowModel.js';
import { mountComponent, textOf } from './helpers/mount.js';
import { sohFixture } from './helpers/sohFixture.js';

const { nodes } = sohFixture();
const byLabel = (label) => nodes.find((n) => n.label === label);

// The card of a fixture node, as the graph draws it at this zoom, and the
// function that opens VM cards.
async function card(node, { zoom = 1, running = true, highlight } = {}) {
  const [flow] = toFlowNodes([node], new Map([[node.id, { x: 0, y: 0 }]]), {
    running,
    highlight,
  });
  const open = vi.fn();
  const wrapper = await mountComponent(SohFlowNode, {
    props: { id: flow.id, data: flow.data },
    stubs: { Handle: true },
    provide: {
      [VueFlowInjection]: { id: 'test', viewport: ref({ x: 0, y: 0, zoom }) },
      [SOH_OPEN]: open,
    },
  });
  return Object.assign(wrapper, { open });
}

// [text, icon] of the state and the health
const tags = (wrapper) =>
  ['.soh-flow-node-status', '.soh-flow-node-badge'].map((at) => [
    textOf(wrapper.find(at)),
    wrapper.find(`${at} [data-icon]`).attributes('data-icon'),
  ]);

describe('a VM card', () => {
  it.each([
    [
      'a VM that fails a check',
      'historian',
      {},
      [
        ['Running', 'play-circle'],
        ['1 failing', 'exclamation-triangle'],
      ],
      'historian, Running, 1 failing check. Open State of Health details',
    ],
    [
      'a VM that passes its checks',
      'corp-0',
      {},
      [
        ['Running', 'play-circle'],
        ['All passing', 'check-circle'],
      ],
      'corp-0, Running, all checks passing. Open State of Health details',
    ],
    [
      'a VM not booted, with no results',
      'corp-2',
      {},
      [
        ['Not booted', 'ban'],
        ['No results', 'question-circle'],
      ],
      'corp-2, Not booted, no results. Open State of Health details',
    ],
    [
      'a VM of a stopped experiment',
      'corp-0',
      { running: false },
      [
        ['Experiment stopped', 'stop'],
        ['All passing', 'check-circle'],
      ],
      'corp-0, Experiment stopped, all checks passing. Open State of Health details',
    ],
  ])(
    'says the state and health of %s',
    async (_, label, options, want, name) => {
      const wrapper = await card(byLabel(label), options);
      expect(tags(wrapper)).toEqual(want);
      const button = wrapper.find('button.soh-flow-node-name');
      expect(textOf(button)).toBe(label);
      expect(button.attributes('aria-label')).toBe(name);
    },
  );

  it('shows the first two addresses and how many more', async () => {
    const wrapper = await card({
      ...byLabel('rtr'),
      ips: ['10.0.1.2', '10.0.2.1', '10.0.3.1'],
    });
    expect(textOf(wrapper.find('.soh-flow-node-ips'))).toBe(
      'IP addresses: 10.0.1.2, 10.0.2.1 +1',
    );
  });

  // the text, failing mark and icon of each chip
  const chipsOf = (wrapper) =>
    wrapper.findAll('.soh-flow-node-chip').map((chip) => ({
      text: textOf(chip),
      failing: chip.classes('is-failing'),
      icon: chip.find('[data-icon]').exists()
        ? chip.find('[data-icon]').attributes('data-icon')
        : null,
    }));

  it('gives each kind of check a chip, failing kinds first with an icon', async () => {
    const wrapper = await card(byLabel('historian'));
    expect(chipsOf(wrapper)).toEqual([
      {
        text: 'Svc 1/2Services: 1 of 2 passing',
        failing: true,
        icon: 'exclamation-triangle',
      },
      {
        text: 'Net 1/1Networking: 1 of 1 passing',
        failing: false,
        icon: null,
      },
    ]);
  });

  // Main bug: the last chip, the failing one, was cut at the card edge.
  it('ends a row that does not fit with a +N chip that names the rest', async () => {
    const ok = { error: '' };
    const wrapper = await card({
      ...byLabel('historian'),
      soh: {
        networking: [ok, ok],
        reachability: [ok, ok],
        services: [ok],
        processes: [ok, { error: 'down' }],
        customTests: [{ error: 'down' }],
      },
    });
    const chips = chipsOf(wrapper);
    expect(chips.map((c) => c.text)).toEqual([
      'Proc 1/2Processes: 1 of 2 passing',
      'Custom 0/1Custom tests: 0 of 1 passing',
      '+3' + '3 more kinds of checks',
    ]);
    const more = wrapper.find('.soh-flow-node-chip.is-more');
    expect(more.classes('is-failing')).toBe(false);
    expect(more.attributes('title')).toBe(
      'Networking: 2 of 2 passing\nReachability: 2 of 2 passing\n' +
        'Services: 1 of 1 passing',
    );
  });

  it('marks a +N chip that holds a failing kind, and says how many fail', async () => {
    const bad = { error: 'down' };
    const wrapper = await card({
      ...byLabel('historian'),
      soh: {
        filesAbsent: [bad],
        services: [bad],
        processes: [bad],
        listeners: [bad],
        customTests: [bad],
      },
    });
    const more = wrapper.find('.soh-flow-node-chip.is-more');
    expect(more.classes('is-failing')).toBe(true);
    expect(textOf(more.find('.is-sr-only'))).toMatch(
      /^\d more kinds of checks, \d failing$/,
    );
  });

  it('marks failing checks on the edge of the card, and says it in text', async () => {
    const failing = await card(byLabel('historian'));
    expect(failing.classes()).toEqual(
      expect.arrayContaining(['has-errors', 'has-failures', 'is-running']),
    );
    const passing = await card(byLabel('corp-0'));
    expect(passing.classes()).not.toContain('has-errors');
  });

  it('draws a custom style through the card variables', async () => {
    const wrapper = await card(byLabel('corp-5'));
    const style = wrapper.attributes('style');
    expect(style).toContain('--soh-accent: #123456');
    expect(style).toContain('--soh-border: #abcdef');
    expect(style).toContain('--soh-border-style: dashed');
  });

  it('gives a card no status color while the experiment is stopped', async () => {
    const running = await card(byLabel('corp-0'));
    expect(running.attributes('style')).toContain(
      '--soh-status-accent: #4F8F00',
    );
    const stopped = await card(byLabel('corp-0'), { running: false });
    expect(stopped.attributes('style')).toContain(
      '--soh-status-accent: transparent',
    );
  });

  it('rings the node that Find a node picked', async () => {
    const node = byLabel('corp-0');
    const picked = await card(node, { highlight: String(node.id) });
    expect(picked.classes()).toContain('is-highlighted');
    const other = await card(node, { highlight: '999' });
    expect(other.classes()).not.toContain('is-highlighted');
  });

  it('shows only the icon, name, state and health when zoomed far out', async () => {
    const node = byLabel('historian');
    const near = await card(node, { zoom: 0.55 });
    expect(near.classes()).not.toContain('is-compact');
    expect(near.find('.soh-flow-node-tally').exists()).toBe(true);

    const far = await card(node, { zoom: 0.54 });
    expect(far.classes()).toContain('is-compact');
    expect(far.find('.soh-flow-node-ips').exists()).toBe(false);
    expect(far.find('.soh-flow-node-tally').exists()).toBe(false);
    expect(tags(far)).toEqual(tags(near));
    expect(far.find('img').attributes('alt')).toBe('');
  });

  it('opens the VM card from its name, with the name button as the opener', async () => {
    const node = byLabel('corp-0');
    const wrapper = await card(node);
    const button = wrapper.find('button.soh-flow-node-name');
    await button.trigger('click');
    expect(wrapper.open).toHaveBeenCalledWith(node, button.element);
    // the name takes no drag, so a drag never ends in a click on it
    expect(button.classes()).toContain('nodrag');
  });

  it('names any VM by its label first, as its button shows it', async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.string({ minLength: 1, maxLength: 20 }),
        fc.constantFrom('running', 'notrunning', 'notdeploy', 'external'),
        async (label, status) => {
          const wrapper = await card({
            id: 1,
            label,
            image: 'linux',
            status,
            tags: {},
            soh: null,
            ips: [],
          });
          const button = wrapper.find('button.soh-flow-node-name');
          expect(button.text()).toBe(label.trim());
          expect(button.attributes('aria-label').startsWith(`${label}, `)).toBe(
            true,
          );
          wrapper.unmount();
        },
      ),
      { numRuns: 8 },
    );
  });
});
