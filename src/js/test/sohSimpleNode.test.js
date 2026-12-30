// A round node of the State of Health graph's Simple display
// (components/soh/SohSimpleNode.vue): its circle colors, its image, its
// name, the button that opens the VM's card with the state and the health in
// its name and its tip, and a VLAN with no button.
import { describe, expect, it, vi } from 'vitest';

import SohSimpleNode from '@/components/soh/SohSimpleNode.vue';
import { SOH_OPEN, toFlowNodes } from '@/utils/soh/flowModel.js';
import {
  CARD_ACCENTS,
  CARD_BACKGROUND,
  CARD_BORDER,
  SOH_ERROR_COLOR,
  VLAN_COLOR,
} from '@/utils/soh/graph.js';
import { mountComponent, textOf } from './helpers/mount.js';
import { sohFixture } from './helpers/sohFixture.js';

const { nodes } = sohFixture();
const byLabel = (label) => nodes.find((n) => n.label === label);

// The Simple node of a fixture node, as the graph draws it, and the function
// that opens VM cards.
async function simple(node, { running = true, highlight, vlanIds } = {}) {
  const [flow] = toFlowNodes([node], new Map([[node.id, { x: 0, y: 0 }]]), {
    running,
    highlight,
    vlanIds,
    mode: 'simple',
  });
  const open = vi.fn();
  const wrapper = await mountComponent(SohSimpleNode, {
    props: { id: flow.id, data: flow.data },
    stubs: { Handle: true },
    provide: { [SOH_OPEN]: open },
  });
  return Object.assign(wrapper, { open });
}

// the circle's custom properties, as the style attribute sets them
const circleVars = (wrapper) =>
  Object.fromEntries(
    (wrapper.attributes('style') ?? '')
      .split(';')
      .map((d) => d.split(':').map((p) => p.trim()))
      .filter(([k]) => k?.startsWith('--soh-simple')),
  );

describe('a Simple VM node', () => {
  it.each([
    [
      'a VM that fails a check',
      'historian',
      {},
      'historian, Running, 1 failing check. Open State of Health details',
      ['historian', 'Running · 1 failing'],
    ],
    [
      'a VM not booted, with no results',
      'corp-2',
      {},
      'corp-2, Not booted, no results. Open State of Health details',
      ['corp-2', 'Not booted · No results'],
    ],
    [
      'a VM of a stopped experiment',
      'corp-0',
      { running: false },
      'corp-0, Experiment stopped, all checks passing. Open State of Health details',
      ['corp-0', 'Experiment stopped · All passing'],
    ],
  ])(
    'says the state and health of %s in its name and its tip',
    async (_, label, options, name, tip) => {
      const wrapper = await simple(byLabel(label), options);
      const button = wrapper.find('button.soh-simple-node-button');
      expect(button.attributes('aria-label')).toBe(name);
      expect(textOf(button.find('.soh-simple-node-label'))).toBe(label);
      // the tip is beside the button, so the button shows only the name
      expect(button.find('.soh-simple-node-tip').exists()).toBe(false);
      const shown = wrapper.find('.soh-simple-node-tip');
      expect(shown.attributes('aria-hidden')).toBe('true');
      expect(shown.findAll('b, span').map((el) => textOf(el))).toEqual(tip);
    },
  );

  it('fills the circle with the status color, and a light edge', async () => {
    const wrapper = await simple(byLabel('corp-0'));
    expect(circleVars(wrapper)).toEqual({
      '--soh-simple-fill': CARD_ACCENTS.running,
      '--soh-simple-stroke': CARD_BORDER,
      '--soh-simple-width': '2px',
      '--soh-simple-dash': 'solid',
    });
    expect(wrapper.classes()).not.toContain('shows-icon');
    // the image shows on hover and on focus only
    expect(wrapper.find('img').attributes('alt')).toBe('');
  });

  it('shows the image in a dark circle while the experiment is stopped', async () => {
    const wrapper = await simple(byLabel('corp-0'), { running: false });
    expect(circleVars(wrapper)['--soh-simple-fill']).toBe(CARD_BACKGROUND);
    expect(wrapper.classes()).toContain('shows-icon');
    expect(wrapper.find('img').attributes('src')).toContain('linux');
  });

  it('draws failing checks as an orange edge', async () => {
    const wrapper = await simple(byLabel('historian'));
    expect(wrapper.classes()).toContain('has-errors');
    expect(circleVars(wrapper)).toMatchObject({
      '--soh-simple-stroke': SOH_ERROR_COLOR,
      '--soh-simple-width': '3px',
    });
  });

  it('draws a custom style on the circle', async () => {
    const wrapper = await simple(byLabel('corp-5'));
    expect(circleVars(wrapper)).toEqual({
      '--soh-simple-fill': '#123456',
      '--soh-simple-stroke': '#abcdef',
      '--soh-simple-width': '2px',
      '--soh-simple-dash': 'dashed',
    });
  });

  it('rings the node that Find a node picked', async () => {
    const node = byLabel('corp-0');
    const picked = await simple(node, { highlight: String(node.id) });
    expect(picked.classes()).toContain('is-highlighted');
    const other = await simple(node, { highlight: '999' });
    expect(other.classes()).not.toContain('is-highlighted');
  });

  it('opens the VM card from its button, with the button as the opener', async () => {
    const node = byLabel('corp-0');
    const wrapper = await simple(node);
    const button = wrapper.find('button.soh-simple-node-button');
    await button.trigger('click');
    expect(wrapper.open).toHaveBeenCalledWith(node, button.element);
    // the whole node is the button, so a drag on it moves the node
    expect(button.classes()).not.toContain('nodrag');
  });

  it('hides its tip on Escape until the focus or the pointer leaves', async () => {
    const wrapper = await simple(byLabel('corp-0'));
    const button = wrapper.find('button.soh-simple-node-button');
    await button.trigger('keydown', { key: 'Escape' });
    expect(button.classes()).toContain('is-tip-hidden');
    await button.trigger('blur');
    expect(button.classes()).not.toContain('is-tip-hidden');
    await button.trigger('keydown', { key: 'Escape' });
    await button.trigger('mouseleave');
    expect(button.classes()).not.toContain('is-tip-hidden');
  });
});

describe('a Simple VLAN node', () => {
  it('is the VLAN icon in a circle with its alias, and no button', async () => {
    const vlan = byLabel('corp');
    const wrapper = await simple(vlan, { vlanIds: { corp: 202 } });
    expect(wrapper.find('button').exists()).toBe(false);
    expect(wrapper.classes()).toEqual(
      expect.arrayContaining(['is-vlan', 'shows-icon']),
    );
    expect(wrapper.find('img').attributes('src')).toContain('vlan');
    expect(textOf(wrapper.find('.soh-simple-node-label'))).toBe(
      'VLAN segment corp, VLAN 202',
    );
    expect(circleVars(wrapper)).toMatchObject({
      '--soh-simple-fill': CARD_BACKGROUND,
      '--soh-simple-stroke': VLAN_COLOR,
    });
  });
});
