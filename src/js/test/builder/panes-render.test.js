// @vitest-environment happy-dom
// The editor's side columns (BuilderPanes.vue): what ends a drag of a
// splitter, how widening, hiding and showing a column act on the other one,
// and where focus goes. happy-dom gives the layout no width, so a column that
// is resized takes its least width.

import { afterEach, describe, expect, test, vi } from 'vitest';
import { createPinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

import BuilderPanes from '@/components/builder/BuilderPanes.vue';
import { PANES_STORAGE_KEY } from '@/builder/panes.js';
import { useBuilderStore } from '@/builder/store.js';

const LEAST = { start: '176px', end: '240px' };

let wrapper;

afterEach(() => {
  wrapper.unmount();
  vi.unstubAllGlobals();
  document.head.innerHTML = '';
  document.body.innerHTML = '';
  localStorage.clear();
});

// Opens the columns as this browser stored them.
async function open(stored = {}) {
  localStorage.setItem(PANES_STORAGE_KEY, JSON.stringify(stored));

  const pinia = createPinia();

  wrapper = mount(BuilderPanes, {
    attachTo: document.body,
    global: { plugins: [pinia] },
    slots: {
      start: '<input id="in-start" />',
      default: '<div id="canvas" tabindex="0"></div>',
      end: '<input id="in-end" />',
    },
  });
  await flushPromises();

  const find = (id) => wrapper.get(`[data-testid="${id}"]`);

  return {
    find,
    store: useBuilderStore(pinia),
    // The width a column was given, or '' for the default one.
    width: (side) =>
      wrapper.element.style.getPropertyValue(`--builder-pane-${side}`),
    widened: (side) => find(`pane-toggle-${side}`).attributes('aria-pressed'),
    point: (side, type, init) =>
      find(`splitter-${side}`).trigger(type, {
        pointerId: 1,
        button: 0,
        clientX: 100,
        ...init,
      }),
  };
}

const storedNow = () => JSON.parse(localStorage.getItem(PANES_STORAGE_KEY));

describe('a drag of a splitter', () => {
  test('takes one pointer and the first button, once it moves', async () => {
    const { point, width } = await open({ start: 300 });

    await point('start', 'pointerdown', { button: 2 });
    await point('start', 'pointermove', { clientX: 150 });
    expect(width('start')).toBe('300px');

    await point('start', 'pointerdown');
    // A second finger does not start another drag.
    await point('start', 'pointerdown', { pointerId: 2, clientX: 0 });
    await point('start', 'pointermove', { clientX: 100.5 });
    expect(width('start')).toBe('300px');
    await point('start', 'pointermove', { clientX: 90 });
    expect(width('start')).toBe(LEAST.start);
    await point('start', 'pointerup');
    expect(storedNow()).toEqual({ start: 176 });
  });

  test.each([
    ['the default width', {}, ''],
    ['a chosen width', { end: 300 }, '300px'],
    ['a widened column', { end: 300, widened: { end: 260 } }, '300px'],
  ])('that is given up puts back %s', async (_, stored, before) => {
    const { point, width, widened, find } = await open(stored);
    const pressed = widened('end');
    const drag = async () => {
      await point('end', 'pointerdown');
      await point('end', 'pointermove', { clientX: 120 });
      expect(width('end')).toBe(LEAST.end);
      expect(widened('end')).toBe('false');
    };

    await drag();
    await find('splitter-end').trigger('keydown', { key: 'Escape' });
    expect(width('end')).toBe(before);
    expect(widened('end')).toBe(pressed);

    await drag();
    await point('end', 'pointercancel');
    expect(width('end')).toBe(before);
    // With no drag, it ends nothing.
    await point('end', 'pointercancel');
    expect(width('end')).toBe(before);
    expect(storedNow()).toEqual(stored);
  });
});

describe('the keys of a splitter', () => {
  test('are none with a modifier', async () => {
    const { find, width } = await open({ start: 300 });

    await find('splitter-start').trigger('keydown', {
      key: 'Home',
      ctrlKey: true,
    });
    expect(width('start')).toBe('300px');
    await find('splitter-start').trigger('keydown', { key: 'Home' });
    expect(width('start')).toBe(LEAST.start);
  });

  test('that leave the width as it is keep the column widened', async () => {
    const { find, widened } = await open({
      start: 176,
      widened: { start: null },
    });

    await find('splitter-start').trigger('keydown', { key: 'End' });

    expect(widened('start')).toBe('true');
  });
});

describe('a widened column', () => {
  test('goes back to the width it had', async () => {
    const { find, width, widened } = await open({
      start: 400,
      widened: { start: 200 },
    });

    await find('pane-toggle-start').trigger('click');

    expect(width('start')).toBe('200px');
    expect(widened('start')).toBe('false');
  });

  test('makes room for the other column as that shows again', async () => {
    const { find, width, widened } = await open({
      end: 900,
      widened: { end: 352 },
      hidden: ['start'],
    });

    await find('pane-hide-start').trigger('click');

    expect(width('end')).toBe(LEAST.end);
    expect(widened('end')).toBe('true');
    expect(storedNow()).toEqual({ end: 240, widened: { end: 352 } });
  });
});

describe('a column that hides', () => {
  test('gives the focus in it to the button that shows it', async () => {
    const { find, store } = await open();

    document.getElementById('in-end').focus();
    wrapper.vm.toggleHidden('end');
    await flushPromises();

    expect(document.activeElement).toBe(find('pane-hide-end').element);
    expect(document.activeElement.getAttribute('aria-label')).toBe(
      'Show Inspector',
    );
    expect(store.announcement).toBe('Inspector hidden.');
  });
});

describe('the stacked layout, which hides the splitters', () => {
  const stack = () =>
    document.head.insertAdjacentHTML(
      'beforeend',
      '<style>.builder-layout__gutter { display: none; }</style>',
    );

  test('shows every column, so showing one brings nothing into view', async () => {
    stack();

    const { store } = await open({ hidden: ['end'] });

    expect(wrapper.vm.show('end')).toBe(false);
    expect(store.announcement).not.toMatch(/shown/);
    expect(storedNow()).toBeNull();
  });

  test('gives the focus a splitter loses to the canvas', async () => {
    const { find } = await open();
    const splitter = find('splitter-start').element;

    splitter.focus();
    stack();
    splitter.blur();
    await new Promise((resolve) => setTimeout(resolve));

    expect(document.activeElement.id).toBe('canvas');
  });

  // Firefox keeps focus on a control that is no longer shown.
  test('hides a column again as it ends, which takes only the focus in it', async () => {
    let resized;

    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback) {
          resized = callback;
        }
        observe() {}
        disconnect() {}
      },
    );

    const { store } = await open({ hidden: ['end'] });
    const outside = document.body.appendChild(document.createElement('button'));
    const widen = () => {
      stack();
      resized();
      document.getElementById('in-end').focus();
      document.head.innerHTML = '';
    };

    widen();
    outside.focus();
    resized();
    expect(document.activeElement).toBe(outside);
    expect(store.announcement).not.toBe('Inspector hidden.');

    widen();
    resized();
    expect(document.activeElement.id).not.toBe('in-end');
    expect(store.announcement).toBe('Inspector hidden.');
  });
});
