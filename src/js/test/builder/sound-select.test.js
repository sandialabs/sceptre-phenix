// @vitest-environment happy-dom
// The Sound Device select of the topology, in the Diagram section, mounted and
// chosen from. Its markup and its held choice are those of Icon Size
// (icon-size-select.test.js).

import { describe, expect, test } from 'vitest';

import InspectorDiagram from '@/components/builder/inspector/InspectorDiagram.vue';

import { setSound } from '@/builder/model.js';

import { sampleDocument } from './fixtures.js';
import { mountInspector } from './inspector-mount.js';

const SELECT = '[data-testid="inspector-sound-select"]';

// The Diagram section on `doc`, and its Sound Device select.
async function openDiagram(doc, prepare) {
  const { wrapper, store } = await mountInspector({
    doc,
    prepare,
    component: InspectorDiagram,
  });

  return { wrapper, store, select: () => wrapper.get(SELECT) };
}

describe('the Inspector’s topology Sound Device', () => {
  test('chosen with the pointer applies at once, and Not set deletes the key', async () => {
    const { doc } = sampleDocument();
    const { wrapper, store, select } = await openDiagram(doc);
    const steps = store.history.entries.length;

    // A document without the key shows Not set, the choice of no device.
    const { options, selectedIndex } = select().element;
    expect(options[selectedIndex].text).toBe('Not set');
    const help = select().attributes('aria-describedby');
    expect(wrapper.find(`#${help}`).exists()).toBe(true);

    // A key that changes nothing does not hold the choice of the pointer.
    await select().trigger('keydown', { key: 'ArrowUp' });
    await select().trigger('pointerdown');
    await select().setValue('ac97');
    expect(store.doc.sound).toBe('ac97');
    expect(store.history.entries).toHaveLength(steps + 1);

    await select().trigger('pointerdown');
    await select().setValue('');
    expect(store.doc).not.toHaveProperty('sound');
    expect(store.history.entries).toHaveLength(steps + 2);
  });

  test('stepped to with keys applies as one step with Enter, or when focus leaves', async () => {
    const { doc } = sampleDocument();
    const { store, select } = await openDiagram(doc);
    const steps = store.history.entries.length;

    await select().trigger('keydown', { key: 'ArrowDown' });
    await select().setValue('hda');
    await select().trigger('keydown', { key: 'ArrowDown' });
    await select().setValue('ac97');
    expect(store.doc).not.toHaveProperty('sound');
    expect(store.history.entries).toHaveLength(steps);

    await select().trigger('keydown', { key: 'Enter' });
    expect(store.doc.sound).toBe('ac97');
    expect(store.history.entries).toHaveLength(steps + 1);

    await select().trigger('keydown', { key: 'ArrowDown' });
    await select().setValue('none');
    expect(store.doc.sound).toBe('ac97');
    await select().trigger('blur');
    expect(store.doc.sound).toBe('none');
    expect(store.history.entries).toHaveLength(steps + 2);
  });

  test('a held device applies when the section goes', async () => {
    const { doc } = sampleDocument();
    const { wrapper, store, select } = await openDiagram(doc);

    await select().trigger('keydown', { key: 'ArrowDown' });
    await select().setValue('hda');
    expect(store.doc).not.toHaveProperty('sound');

    wrapper.unmount();
    expect(store.doc.sound).toBe('hda');
  });

  test('a device the store refuses leaves the select showing the document’s', async () => {
    const { doc } = sampleDocument();
    const { store, select } = await openDiagram(setSound(doc, 'none'));

    store.resolvingConflict = true;
    await select().trigger('pointerdown');
    await select().setValue('hda');
    expect(store.doc.sound).toBe('none');
    expect(select().element.value).toBe('none');
  });

  test('a read-only draft shows the device as text', async () => {
    const { doc } = sampleDocument();
    const { wrapper } = await openDiagram(setSound(doc, 'hda'), (store) => {
      store.readOnly = true;
    });

    expect(wrapper.find(SELECT).exists()).toBe(false);
    expect(wrapper.get('[data-testid="inspector-sound-value"]').text()).toBe(
      'hda (Intel HD Audio)',
    );
  });
});
