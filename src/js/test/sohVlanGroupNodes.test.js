// The VLAN pills and group boxes of the State of Health graph
// (components/soh/SohVlanNode.vue and SohGroupNode.vue): a VLAN's ID shows,
// and a group heading links to the VLANs page, only when the ID is known
// and the graph is not zoomed far out.
import { VueFlowInjection } from '@vue-flow/core';
import { describe, expect, it } from 'vitest';
import { ref } from 'vue';

import SohGroupNode from '@/components/soh/SohGroupNode.vue';
import SohVlanNode from '@/components/soh/SohVlanNode.vue';
import { mountComponent, textOf } from './helpers/mount.js';

const vlan = (vlanId) =>
  mountComponent(SohVlanNode, {
    props: {
      id: '102',
      data: { node: { id: 102, label: 'corp', image: 'switch' }, vlanId },
    },
    stubs: { Handle: true },
  });

const group = (label, vlanId, zoom = 1) =>
  mountComponent(SohGroupNode, {
    props: { id: 'group-vlan-102', data: { label, vlanId, members: [102] } },
    provide: {
      [VueFlowInjection]: { id: 'test', viewport: ref({ x: 0, y: 0, zoom }) },
    },
  });

describe('a VLAN pill', () => {
  it('names the VLAN, and its ID when known, with no control in it', async () => {
    const known = await vlan(202);
    expect(textOf(known)).toBe('VLAN segment corp VLAN 202');
    expect(known.find('img').attributes('alt')).toBe('');
    expect(known.findAll('a, button, [tabindex]')).toHaveLength(0);

    const unknown = await vlan(null);
    expect(textOf(unknown)).toBe('VLAN segment corp');
  });
});

describe('a group box', () => {
  it('links its heading to the VLAN on the VLANs page when the ID is known', async () => {
    const box = await group('CORP', 202);
    const link = box.find('a');
    expect(textOf(link)).toBe('CORP (202)');
    expect(link.attributes('href')).toBe('/vlans?vlan=202');
  });

  // far out, the link would sit too close to the top card (WCAG 2.5.8)
  it('shows the heading as text when zoomed far out', async () => {
    const near = await group('CORP', 202, 0.55);
    expect(near.find('a').exists()).toBe(true);
    const far = await group('CORP', 202, 0.54);
    expect(far.find('a').exists()).toBe(false);
    expect(textOf(far)).toBe('CORP (202)');
  });

  it('shows the heading as text when the ID is not known', async () => {
    const box = await group('CORP', null);
    expect(box.find('a').exists()).toBe(false);
    expect(textOf(box)).toBe('CORP');
  });

  it('has no heading for a block of hosts under a VLAN pill', async () => {
    const box = await group(null, 202);
    expect(textOf(box)).toBe('');
    expect(box.find('a').exists()).toBe(false);
  });
});
