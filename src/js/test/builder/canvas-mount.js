// Mounts the real canvas (BuilderCanvas.vue) for the tests of what a key or a
// gesture on it does. It has no size here, as happy-dom draws nothing.
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';
import { VueFlow } from '@vue-flow/core';

import BuilderCanvas from '@/components/builder/BuilderCanvas.vue';
import { useBuilderStore } from '@/builder/store.js';

let wrapper = null;

// `provide` is what the view gives the canvas, such as its side columns.
export async function mountCanvas(doc, { props = {}, provide = {} } = {}) {
  const pinia = createPinia();
  const store = useBuilderStore(pinia);

  store.setDocument(doc);
  wrapper = mount(BuilderCanvas, {
    attachTo: document.body,
    props,
    global: { plugins: [pinia], provide },
  });
  await flushPromises();

  const canvas = wrapper.get('[data-testid="builder-canvas"]');
  const flow = wrapper.getComponent(VueFlow);

  return {
    wrapper,
    store,
    canvas,
    // The element of a node or a connection.
    item: (id) => canvas.get(`[data-id="${id}"]`),
    // An event as Vue Flow sends it, which needs no layout.
    emit: async (name, ...args) => {
      flow.vm.$emit(name, ...args);
      await flushPromises();
    },
    // A key where focus is. Tells whether the canvas took it.
    press: async (key, modifiers = {}) => {
      const event = new KeyboardEvent('keydown', {
        key,
        bubbles: true,
        cancelable: true,
        ...modifiers,
      });

      document.activeElement.dispatchEvent(event);
      await flushPromises();

      return event.defaultPrevented;
    },
  };
}

// The id of the node or connection with focus, or the canvas's own id.
export function focusedItem() {
  return document.activeElement.dataset.id ?? document.activeElement.id;
}

export function closeCanvas() {
  wrapper?.unmount();
  wrapper = null;
  document.body.innerHTML = '';
  localStorage.clear();
}
