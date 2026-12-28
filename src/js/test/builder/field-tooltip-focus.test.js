// @vitest-environment happy-dom
// The field tooltip (fieldTooltip.js) and focus: a focus that focusQuietly
// gives, such as the Node Editor's first field as it opens, shows no
// tooltip. A later focus does. Escape hides it, and does nothing more for one
// that the pointer shows.

import { afterEach, describe, expect, test, vi } from 'vitest';
import { effectScope } from 'vue';

import {
  focusQuietly,
  useFieldTooltip,
} from '@/components/builder/inspector/fieldTooltip.js';

let scope;

afterEach(() => {
  scope?.stop();
  document.body.replaceChildren();
});

// A label and its text field. The field shows focus as the keyboard does.
function fieldWithTooltip() {
  scope = effectScope();

  const tooltip = scope.run(() =>
    useFieldTooltip(() => ({ path: 'general.hostname', text: 'The name.' })),
  );
  const label = document.createElement('label');
  const input = document.createElement('input');
  const other = document.createElement('button');
  const matches = input.matches.bind(input);

  input.matches = (selector) =>
    selector === ':focus-visible' ? true : matches(selector);
  input.addEventListener('focusin', (event) => tooltip.onFocusIn(event, label));
  document.body.append(label, input, other);

  return { tooltip, input, label, other };
}

describe('the field tooltip on focus', () => {
  test('a focus that focusQuietly gives shows no tooltip', () => {
    const { tooltip, input } = fieldWithTooltip();

    focusQuietly(input);

    expect(document.activeElement).toBe(input);
    expect(tooltip.tip.value).toBeNull();
  });

  test('a later focus of the same field shows it', () => {
    const { tooltip, input, other } = fieldWithTooltip();

    focusQuietly(input);
    other.focus();
    input.focus();

    expect(tooltip.tip.value?.text).toEqual({
      path: 'general.hostname',
      text: 'The name.',
    });
  });

  test('no element is no focus', () => {
    expect(() => focusQuietly(null)).not.toThrow();
  });
});

describe('Escape while the field tooltip shows', () => {
  function escape() {
    const event = new KeyboardEvent('keydown', {
      key: 'Escape',
      bubbles: true,
      cancelable: true,
    });
    const reached = vi.fn();

    document.body.addEventListener('keydown', reached);
    document.body.dispatchEvent(event);
    document.body.removeEventListener('keydown', reached);

    return reached.mock.calls.length > 0;
  }

  test('hides one the pointer shows and goes no further, and one that focus shows goes on', async () => {
    const { tooltip, input, label } = fieldWithTooltip();
    const at = { clientX: 5, clientY: 5 };

    label.matches = (selector) => selector === ':hover';
    label.getBoundingClientRect = () => new DOMRect(200, 200, 40, 20);
    label.addEventListener('mouseenter', (event) => tooltip.show(label, event));
    window.dispatchEvent(new PointerEvent('pointermove', at));
    label.dispatchEvent(new MouseEvent('mouseenter', at));
    await vi.waitFor(() => expect(tooltip.tip.value).not.toBeNull());
    expect(escape()).toBe(false);
    expect(tooltip.tip.value).toBeNull();

    input.focus();
    expect(tooltip.tip.value).not.toBeNull();
    expect(escape()).toBe(true);
    expect(tooltip.tip.value).toBeNull();
  });
});
