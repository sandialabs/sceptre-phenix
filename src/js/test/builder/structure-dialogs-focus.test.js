// @vitest-environment happy-dom
// Add a Connection and Move to a Group, mounted with a real Builder store:
// where focus goes when a field is missing, and what a valid submit changes.

import { describe, expect, test } from 'vitest';
import { createPinia } from 'pinia';
import { mount } from '@vue/test-utils';

import ConnectDialog from '@/components/builder/dialogs/ConnectDialog.vue';
import RegroupDialog from '@/components/builder/dialogs/RegroupDialog.vue';
import { findNode, groupNodes } from '@/builder/model.js';
import { useBuilderStore } from '@/builder/store.js';

import { sampleDocument } from './fixtures.js';

// Opens `component` in the page over `doc`.
function open(component, doc) {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);

  store.doc = doc;

  const wrapper = mount(component, {
    attachTo: document.body,
    global: { plugins: [pinia] },
  });

  return { wrapper, store, before: store.doc };
}

describe('Add a Connection', () => {
  test('Connect with a field empty names it, marks it, and moves focus to it', async () => {
    const sample = sampleDocument();
    const { wrapper, store, before } = open(ConnectDialog, sample.doc);
    const device = wrapper.get('#connect-device');

    await wrapper.get('form').trigger('submit');

    expect(wrapper.get('[role="alert"]').text()).toBe(
      'Select a device and a switch.',
    );
    expect(device.attributes('aria-invalid')).toBe('true');
    expect(device.attributes('aria-describedby')).toBe('connect-error');
    expect(document.activeElement.id).toBe('connect-device');
    expect(store.doc).toBe(before);
    expect(wrapper.emitted('close')).toBeUndefined();
  });

  test('a connection the store refuses says why in the dialog, which stays with its fields', async () => {
    const sample = sampleDocument();
    const { wrapper, store, before } = open(ConnectDialog, sample.doc);

    await wrapper.get('#connect-device').setValue(sample.bravo.id);
    await wrapper.get('#connect-switch').setValue(sample.sw.id);
    store.resolvingConflict = true;
    await wrapper.get('form').trigger('submit');

    expect(wrapper.get('[role="alert"]').text()).toBe(
      'Not changed: the conflict is being resolved. Edit again in a moment.',
    );
    expect(wrapper.get('#connect-switch').element.value).toBe(sample.sw.id);
    expect(store.doc).toBe(before);
    expect(wrapper.emitted('close')).toBeUndefined();
  });

  test('a valid connection is made in the diagram, and the dialog closes', async () => {
    const sample = sampleDocument();
    const { wrapper, store } = open(ConnectDialog, sample.doc);
    const [bravoEth0] = sample.bravo.device.interfaces;

    await wrapper.get('#connect-device').setValue(sample.bravo.id);
    await wrapper.get('#connect-interface').setValue(bravoEth0.id);
    await wrapper.get('#connect-switch').setValue(sample.sw.id);
    await wrapper.get('[data-testid="connect-dialog-submit"]').trigger('click');

    expect(store.doc.edges).toHaveLength(sample.doc.edges.length + 1);
    expect(store.doc.edges).toContainEqual(
      expect.objectContaining({
        sourceNodeId: sample.bravo.id,
        sourceHandleId: bravoEth0.id,
        targetNodeId: sample.sw.id,
      }),
    );
    expect(wrapper.find('[data-testid="connect-error"]').exists()).toBe(false);
    expect(wrapper.emitted('close')).toHaveLength(1);
  });
});

describe('Move to a Group', () => {
  // The sample diagram with alpha in a group.
  function grouped() {
    const sample = sampleDocument();
    const { doc, group } = groupNodes(sample.doc, [sample.alpha.id], {
      title: 'Plant',
    });

    return { ...sample, doc, group };
  }

  test('Move with no node says so, marks Node, and moves focus to it', async () => {
    const { doc } = grouped();
    const { wrapper, store, before } = open(RegroupDialog, doc);
    const node = wrapper.get('#regroup-node');

    await wrapper.get('form').trigger('submit');

    expect(wrapper.get('[role="alert"]').text()).toBe('Select a node.');
    expect(node.attributes('aria-invalid')).toBe('true');
    expect(node.attributes('aria-describedby')).toBe('regroup-error');
    expect(document.activeElement.id).toBe('regroup-node');
    expect(store.doc).toBe(before);
    expect(wrapper.emitted('close')).toBeUndefined();
  });

  test('Group follows the chosen node, a move that changes nothing says so, and a valid one moves it and closes', async () => {
    const { doc, group, alpha, bravo } = grouped();
    const { wrapper, store, before } = open(RegroupDialog, doc);
    const groupField = wrapper.get('#regroup-group');

    await wrapper.get('#regroup-node').setValue(alpha.id);
    expect(groupField.element.value).toBe(group.id);

    await wrapper.get('form').trigger('submit');
    expect(wrapper.get('[role="alert"]').text()).toMatch(
      /^alpha.* is already in Plant\.$/,
    );
    expect(store.doc).toBe(before);

    await wrapper.get('#regroup-node').setValue(bravo.id);
    expect(groupField.element.value).toBe('');
    expect(wrapper.find('[data-testid="regroup-error"]').exists()).toBe(false);

    await groupField.setValue(group.id);
    await wrapper.get('[data-testid="regroup-dialog-submit"]').trigger('click');

    expect(findNode(store.doc, bravo.id).parentId).toBe(group.id);
    expect(wrapper.emitted('close')).toHaveLength(1);
  });
});

describe('either dialog', () => {
  test.each([
    ['Add a Connection', ConnectDialog],
    ['Move to a Group', RegroupDialog],
  ])(
    '%s closes from Cancel and from its Close button, and changes nothing',
    async (_, component) => {
      const { wrapper, store, before } = open(component, sampleDocument().doc);
      const cancel = wrapper
        .findAll('button')
        .find((button) => button.text() === 'Cancel');

      await cancel.trigger('click');
      await wrapper.get('[aria-label="Close dialog"]').trigger('click');
      expect(wrapper.emitted('close')).toHaveLength(2);
      expect(store.doc).toBe(before);
    },
  );
});
