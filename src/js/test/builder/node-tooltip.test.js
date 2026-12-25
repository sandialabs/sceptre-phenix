// @vitest-environment happy-dom
// When a node on the canvas shows its info tooltip and when it hides it
// (useNodeInfo in nodes/nodeTooltip.js), with the canvas's real tooltip.

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { defineComponent, h, nextTick, provide, ref } from 'vue';

import { useFixedTooltip } from '@/components/builder/fixedTooltip.js';
import {
  NODE_TIP,
  useNodeInfo,
} from '@/components/builder/nodes/nodeTooltip.js';

const wrapperOf = vi.hoisted(() => ({ nodeEl: null }));

// Vue Flow gives a node component its wrapper, the element of the node.
vi.mock('@vue-flow/core', () => ({
  useNode: () => ({ id: 'n1', nodeEl: wrapperOf.nodeEl }),
}));

const HOVER_DELAY_MS = 400;
const HIDE_DELAY_MS = 200;
const RECT = { left: 100, right: 300, top: 200, bottom: 260 };

let canvas = null;
let element = null;
let info = null;
let tooltip = null;
// How the browser shows focus: from the keyboard or from a click.
let focusVisible = true;

function nodeElement() {
  const node = document.createElement('div');

  node.tabIndex = -1;
  node.getBoundingClientRect = () => RECT;
  node.matches = (selector) =>
    selector === ':hover' ||
    (selector === ':focus-visible' &&
      focusVisible &&
      document.activeElement === node);
  document.body.append(node);

  return node;
}

const Node = defineComponent({
  setup() {
    const { infoId, infoText } = useNodeInfo(() => info.value);

    return () => h('span', { id: infoId }, infoText.value);
  },
});

const Canvas = defineComponent({
  props: { drawn: { type: Boolean, default: true } },
  setup(props) {
    tooltip = useFixedTooltip({ side: 'above', delay: HOVER_DELAY_MS });
    provide(NODE_TIP, tooltip);

    return () => (props.drawn ? h(Node) : null);
  },
});

beforeEach(() => {
  vi.useFakeTimers();
  focusVisible = true;
  element = nodeElement();
  wrapperOf.nodeEl = ref(element);
  info = ref({ text: 'eth0' });
  canvas = mount(Canvas);
});

afterEach(() => {
  canvas.unmount();
  vi.useRealTimers();
  document.body.innerHTML = '';
});

// The pointer comes onto the node, with these buttons down, and rests there.
function pointAt(buttons = 0) {
  const at = { clientX: 150, clientY: 230 };

  element.dispatchEvent(new MouseEvent('mouseenter', { ...at, buttons }));
  window.dispatchEvent(new PointerEvent('pointermove', at));
  vi.advanceTimersByTime(HOVER_DELAY_MS);
}

function leave() {
  window.dispatchEvent(
    new PointerEvent('pointermove', { clientX: 900, clientY: 600 }),
  );
  element.dispatchEvent(new MouseEvent('mouseleave'));
  vi.advanceTimersByTime(HIDE_DELAY_MS);
}

const shown = () => tooltip.tip.value?.text.text ?? null;

describe('the info tooltip of a node', () => {
  test('shows while the pointer rests on the node, and not for a drag onto it', () => {
    pointAt(1);
    expect(shown()).toBeNull();

    pointAt();
    expect(shown()).toBe('eth0');

    leave();
    expect(shown()).toBeNull();
  });

  test('shows for keyboard focus, until focus leaves, and not for a click', () => {
    focusVisible = false;
    element.focus();
    expect(shown()).toBeNull();
    element.blur();

    focusVisible = true;
    element.focus();
    expect(shown()).toBe('eth0');

    // The pointer that leaves the node takes nothing from focus.
    leave();
    expect(shown()).toBe('eth0');

    element.blur();
    expect(shown()).toBeNull();
  });

  test('follows an edit of its node, and another node keeps its own', async () => {
    element.focus();
    info.value = { text: 'eth0, eth1' };
    await nextTick();
    expect(shown()).toBe('eth0, eth1');

    const other = nodeElement();

    tooltip.showTip({ type: 'focus', currentTarget: other }, { text: 'other' });
    info.value = { text: 'eth2' };
    await nextTick();
    expect(shown()).toBe('other');

    element.blur();
    expect(shown()).toBe('other');
    leave();
    expect(shown()).toBe('other');

    // The node let go of it, and does not show its own once the other hides.
    tooltip.scheduleHide();
    vi.advanceTimersByTime(HIDE_DELAY_MS);
    expect(shown()).toBeNull();
  });

  test('goes with its node, and with the wrapper Vue Flow replaces', async () => {
    const before = element;

    element = nodeElement();
    wrapperOf.nodeEl.value = element;
    await nextTick();
    before.focus();
    expect(shown()).toBeNull();

    element.focus();
    expect(shown()).toBe('eth0');

    await canvas.setProps({ drawn: false });
    expect(shown()).toBeNull();
    // The element is listened to no more.
    element.blur();
    element.focus();
    expect(shown()).toBeNull();
  });
});
