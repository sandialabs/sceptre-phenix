// @vitest-environment happy-dom
// The picker of a color field (InspectorColorControl), alone and in the
// Inspector: its choices, its keys, and what closes it. Also the count of the
// suggestions that match (InspectorComboboxControl).

import { afterEach, describe, expect, test } from 'vitest';
import { flushPromises } from '@vue/test-utils';

import { resetCollapsed } from '@/components/builder/inspector/collapse.js';

import { COUNT_DELAY_MS } from '@/builder/announce.js';

import { DEFAULT_NETWORK_COLORS } from '@/builder/model.js';

import { sampleDocument } from './fixtures.js';
import {
  fieldAt,
  formData,
  keydown,
  mountControl,
  mountInspector,
  type,
} from './inspector-mount.js';

afterEach(resetCollapsed);

const DISKS = ['ubuntu.qc2', 'kali.qc2', 'ubuntu-22.qc2', 'win10.qc2'];

async function openAlpha() {
  const sample = sampleDocument();

  return mountInspector({
    doc: sample.doc,
    element: sample.alpha,
    prepare(store) {
      store.disks = DISKS;
    },
  });
}

// Records the keydowns that reach the page, past the Inspector.
function pageKeys() {
  const seen = [];
  const listener = (event) => seen.push(event.key);

  document.body.addEventListener('keydown', listener);

  return {
    seen,
    stop: () => document.body.removeEventListener('keydown', listener),
  };
}

describe('Escape in a color field', () => {
  async function openColor() {
    const opened = await openAlpha();
    const root = opened.wrapper.get('.inspector-color');
    const popup = () => root.find('[data-testid="inspector-color-popup"]');

    return {
      ...opened,
      trigger: root.get('[data-testid="inspector-color-picker"]'),
      text: root.get('input[type="text"]'),
      popup,
    };
  }

  test('with the picker open and focus in the text field, it closes the picker and goes no further', async () => {
    const { trigger, text, popup } = await openColor();
    const page = pageKeys();

    await trigger.trigger('click');
    await flushPromises();
    expect(popup().exists()).toBe(true);

    text.element.focus();

    const escape = keydown(text, 'Escape');

    await flushPromises();
    page.stop();

    expect(popup().exists()).toBe(false);
    expect(escape.defaultPrevented).toBe(true);
    expect(page.seen).toEqual([]);
    // Focus stays where the user was typing.
    expect(document.activeElement).toBe(text.element);
  });

  test('with focus in the picker, it closes the picker and gives focus to its button', async () => {
    const { trigger, popup } = await openColor();
    const page = pageKeys();

    await trigger.trigger('click');
    await flushPromises();

    const swatch = popup().get('.inspector-color__option');

    swatch.element.focus();
    keydown(swatch, 'Escape');
    await flushPromises();
    page.stop();

    expect(popup().exists()).toBe(false);
    expect(page.seen).toEqual([]);
    expect(document.activeElement).toBe(trigger.element);
  });

  test('with the picker closed, it goes on to the page', async () => {
    const { text, popup } = await openColor();
    const page = pageKeys();

    text.element.focus();
    keydown(text, 'Escape');
    await flushPromises();
    page.stop();

    expect(popup().exists()).toBe(false);
    expect(page.seen).toEqual(['Escape']);
  });
});

describe('the picker of a color field', () => {
  // A color field beside another field, its picker open.
  async function openPicker(data = {}) {
    const { wrapper } = await mountControl({
      schema: {
        type: 'object',
        properties: { color: { type: 'string' }, name: { type: 'string' } },
      },
      data,
    });
    const popup = () => wrapper.find('[data-testid="inspector-color-popup"]');
    const trigger = wrapper.get('[data-testid="inspector-color-picker"]');

    await trigger.trigger('click');
    await flushPromises();
    expect(popup().exists()).toBe(true);

    return {
      trigger,
      popup,
      text: fieldAt(wrapper, 'color'),
      other: fieldAt(wrapper, 'name'),
      swatches: popup().findAll('.inspector-color__option'),
      color: () => formData(wrapper).color,
    };
  }

  test('offers each suggested color by a name', async () => {
    const { swatches } = await openPicker();

    expect(swatches).toHaveLength(DEFAULT_NETWORK_COLORS.length);
    swatches.forEach((swatch, index) => {
      expect(swatch.attributes('aria-label')).toMatch(
        new RegExp(`^[A-Z][a-z]+, ${DEFAULT_NETWORK_COLORS[index]}$`),
      );
    });
  });

  test('Down and Up move a row of four, and stop at the ends', async () => {
    const { swatches } = await openPicker();
    const at = () =>
      swatches.findIndex(({ element }) => element === document.activeElement);

    expect(at()).toBe(0);
    for (const [key, index] of [
      ['ArrowRight', 1],
      ['ArrowDown', 5],
      ['ArrowDown', swatches.length - 1],
      ['ArrowUp', swatches.length - 5],
      ['ArrowUp', 0],
    ]) {
      expect(keydown(swatches[at()], key).defaultPrevented, key).toBe(true);
      expect(at(), key).toBe(index);
    }

    // Another key is the button's own.
    expect(keydown(swatches[0], 'Enter').defaultPrevented).toBe(false);
  });

  test('a custom color, a suggested one and No color each go into the field, and close it', async () => {
    const { trigger, popup, text, color } = await openPicker();
    const choose = async (select, change) => {
      if (!popup().exists()) {
        await trigger.trigger('click');
      }
      await change(popup().get(select));
      await flushPromises();
      expect(popup().exists()).toBe(false);
      expect(document.activeElement).toBe(trigger.element);
    };

    await choose('input[type="color"]', async (input) => {
      input.element.value = '#123456';
      await input.trigger('change');
    });
    expect(color()).toBe('#123456');
    expect(text.element.value).toBe('#123456');

    // The color the field holds already changes nothing.
    await text.setValue(DEFAULT_NETWORK_COLORS[0]);
    await text.trigger('change');
    await choose('[aria-pressed="true"]', (swatch) => swatch.trigger('click'));
    expect(color()).toBe(DEFAULT_NETWORK_COLORS[0]);

    await choose('.inspector-color__none', (none) => none.trigger('click'));
    expect(color()).toBeUndefined();
    expect(text.element.value).toBe('');
  });

  test('its button, a press outside, and focus in another field close it; a press inside does not', async () => {
    const { trigger, popup, text, other } = await openPicker();
    const press = async (target) => {
      target.element.dispatchEvent(new Event('pointerdown', { bubbles: true }));
      await flushPromises();
    };

    await press(popup());
    expect(popup().exists()).toBe(true);
    await trigger.trigger('click');
    expect(popup().exists()).toBe(false);

    await trigger.trigger('click');
    text.element.focus();
    await flushPromises();
    expect(popup().exists()).toBe(true);
    await press(other);
    expect(popup().exists()).toBe(false);

    await trigger.trigger('click');
    other.element.focus();
    await flushPromises();
    expect(popup().exists()).toBe(false);
    expect(document.activeElement).toBe(other.element);
  });
});

describe('the count of matching suggestions', () => {
  const IMAGE = 'spec.hardware.drives.0.image';
  const pause = () =>
    new Promise((resolve) => setTimeout(resolve, COUNT_DELAY_MS + 50));

  test('says how many suggestions match once typing pauses, and nothing once the list closes', async () => {
    const { wrapper } = await openAlpha();
    const field = fieldAt(wrapper, IMAGE);
    const status = wrapper
      .get(`[data-path="${IMAGE}"]`)
      .get('[data-testid="inspector-combobox-count"]');

    expect(status.attributes('role')).toBe('status');
    expect(status.classes()).toContain('builder-visually-hidden');
    expect(status.text()).toBe('');

    field.element.focus();
    await type(field, 'ub');
    // Not for each letter: it waits.
    expect(status.text()).toBe('');
    await pause();
    expect(status.text()).toBe('2 suggestions');

    await type(field, 'kal');
    await pause();
    expect(status.text()).toBe('1 suggestion');

    await type(field, 'zzz');
    await pause();
    expect(field.attributes('aria-expanded')).toBe('false');
    expect(status.text()).toBe('No suggestions');

    await type(field, 'ub');
    keydown(field, 'Escape');
    await flushPromises();
    expect(status.text()).toBe('');
  });
});
