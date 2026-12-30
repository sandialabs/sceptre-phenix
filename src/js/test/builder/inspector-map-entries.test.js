// @vitest-environment happy-dom
// A label's or an annotation's row in the Inspector: Go to a check about it
// focuses its value, the values of ntp-server and vrouter/enable-ssh suggest
// the names of the device's interfaces, and the rows follow the document. Also
// where Go to puts focus for a check about more or less than one field.

import { afterEach, describe, expect, test, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';

import { closeSections } from '@/components/builder/inspector/InspectorSectionRenderer.vue';

import { findNode, updateNode } from '@/builder/model.js';

import { sampleDocument } from './fixtures.js';
import { fieldAt, mountInspector } from './inspector-mount.js';

afterEach(closeSections);

// The Inspector on the sample's alpha device, with labels, annotations and
// advanced settings.
async function openAlpha() {
  const sample = sampleDocument();
  const { spec } = sample.alpha.device;
  const doc = updateNode(sample.doc, sample.alpha.id, {
    device: {
      spec: {
        ...spec,
        network: {
          interfaces: [
            ...spec.network.interfaces,
            { name: 'mgmt0', type: 'ethernet', proto: 'dhcp', vlan: 'EXP' },
          ],
        },
        labels: { 'disable-injects': 'true', 'ntp-server': 'eth9' },
        annotations: { 'vrouter/enable-ssh': 'eth0', note: 'x' },
        advanced: { 'qemu-append': '-vga "std' },
      },
    },
  });
  const opened = await mountInspector({ doc, element: sample.alpha });

  return { ...opened, ...sample };
}

// The value field of the row of `key` in the map at `path`.
function valueOf(wrapper, path, key) {
  return wrapper.get(`[data-entry-path="${path}.${key}"] input`);
}

describe('label and annotation rows', () => {
  test('Go to a check about a label focuses its value', async () => {
    const { wrapper, store, alpha } = await openAlpha();
    const announce = vi.spyOn(store, 'announce');

    expect(
      store.goToIssue({
        code: 'device.ntp-server.invalid',
        path: 'nodes[1].device.spec.labels.ntp-server',
        field: 'spec.labels.ntp-server',
        message: 'the ntp-server label names no interface',
        nodeId: alpha.id,
      }),
    ).toBe(true);
    await flushPromises();

    expect(document.activeElement).toBe(
      valueOf(wrapper, 'spec.labels', 'ntp-server').element,
    );
    expect(announce).toHaveBeenCalledWith(
      'ntp-server (Labels) in device alpha',
    );
  });

  test.each([
    [
      'a group of fields focuses its first field',
      'spec.hardware',
      (wrapper) => fieldAt(wrapper, 'spec.hardware.cpu').element,
      'CPU in device alpha',
    ],
    [
      'a field the form does not have focuses the Inspector’s heading',
      'spec.unknown',
      () => document.getElementById('inspector-title'),
      'Selected device alpha',
    ],
  ])('Go to a check about %s', async (_, field, focused, said) => {
    const { wrapper, store, alpha } = await openAlpha();
    const announce = vi.spyOn(store, 'announce');

    store.goToIssue({
      code: 'schema.invalid',
      path: `nodes[1].device.${field}`,
      field,
      message: 'is not valid',
      nodeId: alpha.id,
    });
    await flushPromises();

    expect(document.activeElement).toBe(focused(wrapper));
    expect(announce).toHaveBeenLastCalledWith(said);
  });

  test('rows changed elsewhere show, while a field holds an unapplied edit', async () => {
    const { wrapper, store, alpha } = await openAlpha();
    const description = () => fieldAt(wrapper, 'spec.general.description');
    const { spec } = findNode(store.doc, alpha.id).device;

    await description().setValue('Edited');
    store.commit(
      updateNode(store.doc, alpha.id, {
        device: { spec: { ...spec, labels: { 'ntp-server': 'eth0' } } },
      }),
      'Changed elsewhere',
    );
    await flushPromises();

    expect(valueOf(wrapper, 'spec.labels', 'ntp-server').element.value).toBe(
      'eth0',
    );
    expect(
      wrapper
        .get('[data-path="spec.labels"]')
        .findAll('[data-testid="inspector-map-row"]'),
    ).toHaveLength(1);
    expect(description().element.value).toBe('Edited');
  });

  test('Go to a check about qemu-append focuses its value', async () => {
    const { wrapper, store, alpha } = await openAlpha();

    store.goToIssue({
      code: 'device.hardware.conflict',
      path: 'nodes[1].device.spec.advanced.qemu-append',
      field: 'spec.advanced.qemu-append',
      message: 'minimega cannot split the qemu-append advanced setting',
      nodeId: alpha.id,
    });
    await flushPromises();

    expect(document.activeElement).toBe(
      valueOf(wrapper, 'spec.advanced', 'qemu-append').element,
    );
  });

  test('ntp-server and vrouter/enable-ssh suggest the interface names', async () => {
    const { wrapper } = await openAlpha();
    const suggested = (input) => {
      const id = input.attributes('list');

      return id
        ? [...document.getElementById(id).querySelectorAll('option')].map(
            (option) => option.value,
          )
        : null;
    };

    expect(suggested(valueOf(wrapper, 'spec.labels', 'ntp-server'))).toEqual([
      'eth0',
      'mgmt0',
    ]);
    expect(
      suggested(valueOf(wrapper, 'spec.annotations', 'vrouter/enable-ssh')),
    ).toEqual(['eth0', 'mgmt0']);
    expect(
      suggested(valueOf(wrapper, 'spec.labels', 'disable-injects')),
    ).toBeNull();
    expect(suggested(valueOf(wrapper, 'spec.annotations', 'note'))).toBeNull();
  });
});
