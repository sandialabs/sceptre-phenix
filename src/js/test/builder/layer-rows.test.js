// @vitest-environment happy-dom
// The rows of the layers editor (LayerRows), used as a user does: a layer's
// fields, color and icon, Add layer and Remove, and its node matchers. What
// Save and Done do with typed text is in layers-dialog-flush.test.js.

import { afterEach, describe, expect, test, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { shallowRef } from 'vue';

import {
  INSPECTOR_ICON_LIBRARY,
  INSPECTOR_ICONS,
} from '@/components/builder/inspector/control.js';
import LayerName from '@/components/builder/layers/LayerName.vue';
import LayerRows from '@/components/builder/layers/LayerRows.vue';

import { iconLibrary } from '@/builder/iconLibrary.js';
import { MAX_LAYER_MATCHERS } from '@/builder/layerMatchers.js';
import {
  MAX_LAYERS,
  withLayerAdded,
  withLayerRemoved,
  withLayerRenumbered,
  withLayerUpdated,
} from '@/builder/model.js';

import { type } from './inspector-mount.js';
import { ICON_DATA } from './png.js';

afterEach(() => document.body.replaceChildren());

// Past the wait for Tab to move focus (see afterTab in LayerRows).
async function settled() {
  await new Promise((resolve) => setTimeout(resolve));
  await flushPromises();
}

// The rows of `layers`. Each change is applied, as the layers editor does,
// unless `refuse` is true, as while a conflict is resolved.
function openRows(layers, { refuse = false, readOnly = false } = {}) {
  const current = shallowRef(layers);
  const change = (next, message) => {
    if (refuse || !next) {
      return '';
    }

    current.value = next;

    return message;
  };
  const ops = {
    add: vi.fn(() => {
      const added = refuse ? null : withLayerAdded(current.value);

      if (added) {
        current.value = added.layers;
      }

      return added && { layer: added.layer, message: 'Added a layer.' };
    }),
    renumber: vi.fn((from, to) =>
      change(withLayerRenumbered(current.value, from, to), 'Renumbered.'),
    ),
    update: vi.fn((id, changes) =>
      change(withLayerUpdated(current.value, id, changes), 'Changed.'),
    ),
    remove: vi.fn((id) =>
      change(withLayerRemoved(current.value, id), 'Removed.'),
    ),
  };
  const icons = { plc: { data: ICON_DATA }, rtu: { data: ICON_DATA } };
  const said = [];
  const wrapper = mount(
    {
      components: { LayerRows },
      setup: () => ({ current, ops, readOnly, say: (text) => said.push(text) }),
      template:
        '<layer-rows ref="rows" :layers="current" :ops="ops" :read-only="readOnly" @status="say" />',
    },
    {
      attachTo: document.body,
      global: {
        provide: {
          [INSPECTOR_ICON_LIBRARY]: iconLibrary,
          [INSPECTOR_ICONS]: {
            entry: (name) => icons[name] && { name, ...icons[name] },
            diagram: () =>
              Object.entries(icons).map(([name, icon]) => ({ name, ...icon })),
          },
        },
      },
    },
  );
  const row = (id) => wrapper.get(`[data-layer-id="${id}"]`);
  const all = (id, testid) => row(id).findAll(`[data-testid="${testid}"]`);

  return {
    wrapper,
    ops,
    said,
    layers: () => current.value,
    layer: (id) => current.value.find((layer) => layer.id === id),
    row,
    all,
    field: (id, testid) => row(id).get(`[data-testid="${testid}"]`),
    add: () => wrapper.get('[data-testid="layer-add"]'),
    flush: () => wrapper.findComponent(LayerRows).vm.flush(),
  };
}

const LAYERS = [
  { id: 2, label: 'Control' },
  { id: 1, label: 'Field' },
];

async function press(button) {
  button.element.focus();
  await button.trigger('click');
  await flushPromises();
}

describe('a layer', () => {
  test('its label takes no edit for the same text with spaces around it', async () => {
    const { ops, field } = openRows(LAYERS);
    const label = field(2, 'layer-label');

    await label.setValue(' Control ');
    expect(ops.update).not.toHaveBeenCalled();
    expect(label.element.value).toBe('Control');
  });

  test('its color comes from the picker, and Remove takes it away', async () => {
    const { layer, row } = openRows(LAYERS);
    const picker = row(2).get('input[type="color"]');

    picker.element.value = '#1F7A5A';
    await picker.trigger('change');
    expect(layer(2).color).toBe('#1f7a5a');

    await row(2).get('[aria-label="Remove color of layer 2"]').trigger('click');
    expect(layer(2).color).toBeUndefined();
  });

  test('its icon is a built-in icon, a custom icon or none', async () => {
    const { wrapper, ops, layer, field, row } = openRows(LAYERS);
    const button = () => field(2, 'layer-icon');
    const choose = async (id) => {
      await press(button());
      await press(row(2).get(`[data-testid="layer-icon-item-${id}"]`));
    };
    const use = async (name) => {
      await choose('custom-icon');
      await press(
        wrapper.get(`[data-icon="${name}"] [data-testid="icon-use"]`),
      );
    };
    const name = () => button().attributes('aria-label');

    expect(name()).toBe('Icon of layer 2: No icon');
    await choose('router');
    expect(layer(2).iconKey).toBe('router');
    expect(name()).toBe('Icon of layer 2: Router');

    await use('plc');
    expect(layer(2)).toEqual({ id: 2, label: 'Control', icon: 'plc' });
    expect(name()).toBe('Icon of layer 2: plc (custom icon)');

    // Closing the dialog, or the icon that the layer has already, makes no
    // edit.
    const edits = ops.update.mock.calls.length;

    await choose('custom-icon');
    await press(wrapper.get('[data-testid="icon-close"]'));
    expect(wrapper.find('[data-testid="icon-dialog"]').exists()).toBe(false);
    await use('plc');
    expect(ops.update).toHaveBeenCalledTimes(edits);
    await choose('none');
    await choose('none');
    expect(ops.update).toHaveBeenCalledTimes(edits + 1);
    expect(layer(2)).toEqual({ id: 2, label: 'Control' });
  });

  test('a custom icon that is nowhere says so', () => {
    const { field } = openRows([{ id: 2, label: 'Control', icon: 'gone' }]);

    expect(field(2, 'layer-icon').attributes('aria-label')).toBe(
      'Icon of layer 2: gone (custom icon not found)',
    );
  });

  test('a new one with the ID of a removed one starts with no typed text or error', async () => {
    const { row, field, add } = openRows(LAYERS);

    await type(field(2, 'layer-id'), 'x');
    await field(2, 'layer-label').setValue('');
    expect(field(2, 'layer-label').attributes('aria-invalid')).toBe('true');

    await press(field(2, 'layer-remove'));
    expect(document.activeElement).toBe(field(1, 'layer-remove').element);
    await press(add());
    expect(row(2).exists()).toBe(true);
    expect(field(2, 'layer-label').element.value).not.toBe('');
    expect(field(2, 'layer-label').attributes('aria-invalid')).toBeUndefined();
    expect(field(2, 'layer-id').element.value).toBe('2');
  });

  test('none is added past the most, and the reason is said', async () => {
    const full = Array.from({ length: MAX_LAYERS }, (_, id) => ({
      id,
      label: `L${id}`,
    }));
    const { ops, add, said } = openRows(full);

    expect(add().attributes('aria-disabled')).toBe('true');
    await press(add());
    expect(ops.add).not.toHaveBeenCalled();
    expect(said).toEqual([`You can have at most ${MAX_LAYERS} layers.`]);
  });
});

describe('a node matcher', () => {
  const MATCHED = [
    {
      id: 2,
      label: 'Control',
      matchers: { 'general.hostname': '^plc-', type: 'Router' },
    },
    { id: 1, label: 'Field' },
  ];

  test('Remove takes one that is written away, with focus on the next, then on Add', async () => {
    const { layer, all, field } = openRows(MATCHED);

    await press(all(2, 'layer-matcher-remove')[0]);
    expect(layer(2).matchers).toEqual({ type: 'Router' });
    expect(document.activeElement).toBe(
      field(2, 'layer-matcher-remove').element,
    );

    await press(field(2, 'layer-matcher-remove'));
    expect(layer(2).matchers).toBeUndefined();
    expect(document.activeElement).toBe(field(2, 'layer-matcher-add').element);
  });

  test('a field that another matcher of the layer has is refused, and its own field typed again is no edit', async () => {
    const { ops, all } = openRows(MATCHED);
    const [path] = all(2, 'layer-matcher-path');

    await path.setValue('type');
    await settled();
    expect(path.attributes('aria-invalid')).toBe('true');
    expect(all(2, 'layer-matcher-path-error')[0].text()).toBe(
      'Layer 2 has a node matcher for type already. Enter a different field.',
    );

    await path.setValue(' general.hostname ');
    await settled();
    expect(path.attributes('aria-invalid')).toBeUndefined();
    expect(path.element.value).toBe('general.hostname');
    expect(ops.update).not.toHaveBeenCalled();
  });

  test('none is added past the most, and the reason is said', async () => {
    const matchers = Object.fromEntries(
      Array.from({ length: MAX_LAYER_MATCHERS }, (_, at) => [
        `labels.l${at}`,
        'x',
      ]),
    );
    const { field, all, said } = openRows([
      { id: 2, label: 'Control', matchers },
    ]);

    await press(field(2, 'layer-matcher-add'));
    expect(all(2, 'layer-matcher')).toHaveLength(MAX_LAYER_MATCHERS);
    expect(said).toEqual([
      `A layer can have at most ${MAX_LAYER_MATCHERS} node matchers.`,
    ]);
  });

  test('one typed as its layer goes leaves nothing behind', async () => {
    const { field, all, flush } = openRows(LAYERS);

    await press(field(2, 'layer-matcher-add'));
    await type(field(2, 'layer-matcher-path'), 'type');
    field(2, 'layer-matcher-pattern').element.value = 'Router';
    field(2, 'layer-matcher-pattern').element.dispatchEvent(
      new Event('change'),
    );
    field(2, 'layer-remove').element.click();
    await settled();
    expect(all(1, 'layer-matcher')).toEqual([]);
    expect(await flush()).toBe(false);
  });
});

// As while a conflict is resolved.
test('a change that is refused leaves the layers, and typed text of a matcher stays', async () => {
  const layers = [{ ...LAYERS[0], matchers: { type: 'Router' } }, LAYERS[1]];
  const {
    wrapper,
    layers: now,
    field,
    add,
    said,
  } = openRows(layers, {
    refuse: true,
  });

  await field(1, 'layer-id').setValue('7');
  await settled();
  expect(field(1, 'layer-id').element.value).toBe('1');

  await field(2, 'layer-matcher-pattern').setValue('Switch');
  await settled();
  expect(field(2, 'layer-matcher-pattern').element.value).toBe('Switch');

  await press(field(2, 'layer-matcher-remove'));
  await press(field(2, 'layer-remove'));
  await press(add());
  expect(wrapper.findAll('[data-testid="layer-row"]')).toHaveLength(2);
  expect(wrapper.findAll('[data-testid="layer-matcher"]')).toHaveLength(1);
  expect(now()).toBe(layers);
  expect(said).toEqual([]);
});

test('read-only rows show their matchers with no button to change them, and have nothing to write', async () => {
  const { wrapper, all, ops, flush } = openRows(
    [{ ...LAYERS[0], matchers: { type: 'Router' }, color: '#1f7a5a' }],
    { readOnly: true },
  );

  expect(all(2, 'layer-matcher')).toHaveLength(1);
  expect(
    wrapper.findAll('button').map((button) => button.attributes('data-testid')),
  ).toEqual(['layer-icon']);
  expect(await flush()).toBe(false);
  expect(ops.update).not.toHaveBeenCalled();
});

test('typed text that no change event wrote is written by flush', async () => {
  const { layer, field, flush } = openRows(LAYERS);

  await type(field(2, 'layer-label'), 'Operations');
  expect(layer(2).label).toBe('Control');
  expect(await flush()).toBe(false);
  expect(layer(2).label).toBe('Operations');
});

test('the name of a layer shows its custom icon from the diagram, and none without a library to find it in', () => {
  const icon = (icons) =>
    mount(LayerName, {
      props: { layer: { id: 1, label: 'Field', icon: 'plc' }, icons },
    }).find('[data-testid="layer-name-icon"]');

  expect(icon({ plc: { data: ICON_DATA } }).attributes('src')).toContain(
    ICON_DATA,
  );
  expect(icon(null).exists()).toBe(false);
});
