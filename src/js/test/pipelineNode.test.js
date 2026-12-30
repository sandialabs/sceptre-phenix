// @vitest-environment happy-dom
import fc from 'fast-check';
import { describe, expect, test, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import Pipeline from '@/components/pipeline/Pipeline.vue';
import PipelineNode from '@/components/pipeline/PipelineNode.vue';
import { componentDeclarations } from './helpers/css.js';

function mountNode(status, label = 'scan') {
  return mount(PipelineNode, {
    props: { index: 2, status, label, x: 0, y: 0, node: { id: 2 } },
  });
}

// where a node's label sits, and its text
const labelOf = (wrapper) => {
  const text = wrapper.find('text');
  return {
    x: text.attributes('x'),
    y: text.attributes('y'),
    anchor: text.attributes('text-anchor'),
    baseline: text.attributes('dominant-baseline'),
    text: text.text(),
  };
};

// Main bug: a label sat left of its node by a guess at its width.
describe('a node label', () => {
  test('is centered over a step, whatever its length', () => {
    fc.assert(
      fc.property(fc.string({ minLength: 1, maxLength: 30 }), (label) => {
        const shown =
          label.length > 14 ? `${label.substring(0, 14)}...` : label;
        expect(labelOf(mountNode('success', label))).toEqual({
          x: '0',
          y: '-20',
          anchor: 'middle',
          baseline: undefined,
          text: shown.trim(),
        });
      }),
      { numRuns: 8 },
    );
  });

  test.each([
    ['inside a start', 'start', '0', 'central'],
    ['above an end', 'end', '-20', undefined],
  ])('is centered %s marker', (_, status, y, baseline) => {
    expect(labelOf(mountNode(status, 'configure'))).toEqual({
      x: '0',
      y,
      anchor: 'middle',
      baseline,
      text: 'configure',
    });
  });
});

// Main bug: a narrow pipeline sat at the left of its box.
describe('a pipeline', () => {
  test('is centered in its box, with equal margins left and right', () => {
    expect(
      componentDeclarations(
        'src/components/pipeline/Pipeline.vue',
        '.pipeline',
      ),
    ).toMatchObject({ display: 'block', 'margin-inline': 'auto' });

    const nodes = ['configure', 'start', 'done'].map((name, i, all) => ({
      name,
      status: 'unknown',
      next: i < all.length - 1 ? [{ index: i + 1, weight: 0 }] : null,
    }));
    const wrapper = mount(Pipeline, { props: { pipeline: nodes } });
    const width = Number(wrapper.find('svg').attributes('width'));
    const xs = wrapper
      .findAll('g[transform]')
      .map((g) =>
        Number(/translate\(([-\d.]+),/.exec(g.attributes('transform'))[1]),
      );
    expect(Math.min(...xs)).toBe(width - Math.max(...xs));
  });
});

describe('PipelineNode', () => {
  test('a SCORCH step is a named button that Enter and Space open', async () => {
    const wrapper = mountNode('success');
    const root = wrapper.find('g');

    expect(root.attributes('tabindex')).toBe('0');
    expect(root.attributes('role')).toBe('button');
    expect(root.attributes('aria-label')).toBe('scan, status success');

    await root.trigger('keydown', { key: 'Enter' });
    await root.trigger('keydown', { key: ' ' });

    expect(wrapper.emitted('click')).toEqual([
      [2, { id: 2 }],
      [2, { id: 2 }],
    ]);
  });

  // happy-dom does not track :focus-visible, so each test sets its result.
  async function focusWith(focusVisible) {
    const wrapper = mountNode('running');
    const root = wrapper.find('g');
    const original = root.element.matches.bind(root.element);
    root.element.matches = vi.fn((selector) =>
      selector === ':focus-visible' ? focusVisible() : original(selector),
    );

    expect(wrapper.find('.pipeline-selection-highlight').exists()).toBe(false);
    await root.trigger('focus');
    expect(root.element.matches).toHaveBeenCalledWith(':focus-visible');
    return wrapper.find('.pipeline-selection-highlight').exists();
  }

  test('keyboard focus shows the selection ring', async () => {
    expect(await focusWith(() => true)).toBe(true);
  });

  test('focus from a mouse click does not show the selection ring', async () => {
    expect(await focusWith(() => false)).toBe(false);
  });

  test('focus shows the ring when the browser has no :focus-visible', async () => {
    const ring = await focusWith(() => {
      throw new SyntaxError('unknown pseudo-class');
    });
    expect(ring).toBe(true);
  });

  test('the start and end markers are not in the tab order', () => {
    for (const status of ['start', 'end']) {
      const root = mountNode(status).find('g');

      expect(root.attributes('tabindex')).toBeUndefined();
      expect(root.attributes('role')).toBeUndefined();
    }
  });
});
