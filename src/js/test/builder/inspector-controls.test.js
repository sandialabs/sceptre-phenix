// @vitest-environment happy-dom
// The Inspector's own JSON Forms renderers (combobox, list, interface kind),
// used from the keyboard and the pointer, alone and once in the Inspector.

import { afterEach, describe, expect, test, vi } from 'vitest';
import { ref } from 'vue';
import { flushPromises } from '@vue/test-utils';

import {
  INSPECTOR_COLLAPSE,
  resetCollapsed,
  useCollapseState,
} from '@/components/builder/inspector/collapse.js';
import {
  INSPECTOR_ANNOUNCE,
  INSPECTOR_DEFAULTS,
  INSPECTOR_LOCKED,
  INSPECTOR_RANDOM_MAC,
  INSPECTOR_RESETS,
  INSPECTOR_SUGGESTIONS,
} from '@/components/builder/inspector/control.js';

import { addNode, findNode, updateNode } from '@/builder/model.js';
import {
  builderSchemaV1,
  MAP_KEYS_KEYWORD,
  MAP_KEYWORD,
  schemaForKind,
  SUGGESTIONS_KEYWORD,
} from '@/builder/schema.js';

import { sampleDocument } from './fixtures.js';
import {
  actionsShown,
  disclosureOf,
  fieldAt,
  formData,
  keydown,
  mountControl,
  mountInspector,
  type,
} from './inspector-mount.js';

afterEach(resetCollapsed);

const DISKS = ['ubuntu.qc2', 'kali.qc2', 'ubuntu-22.qc2', 'win10.qc2'];

// The Inspector on the sample's alpha device, the server's disk images known.
async function openAlpha() {
  const sample = sampleDocument();
  const opened = await mountInspector({
    doc: sample.doc,
    element: sample.alpha,
    prepare(store) {
      store.disks = DISKS;
    },
  });

  return { ...opened, ...sample };
}

// A choice from a select with the pointer: its press ends as its click does.
async function pick(select, value) {
  await select.trigger('pointerdown', { button: 0 });
  await select.setValue(value);
  await select.trigger('pointerup');
  await new Promise((resolve) => setTimeout(resolve));
  await flushPromises();
}

async function apply(wrapper) {
  await wrapper.get('[data-testid="inspector-apply"]').trigger('click');
  await flushPromises();
}

describe('a field that suggests values (a drive’s image)', () => {
  const IMAGE = 'spec.hardware.drives.0.image';

  // The field at `path`, its list and the list's options.
  function comboboxAt(wrapper, path) {
    const field = fieldAt(wrapper, path);
    const listbox = () =>
      wrapper.get(`[id="${field.attributes('aria-controls')}"]`);

    return {
      field,
      listbox,
      options: () => listbox().findAll('[role="option"]'),
      expanded: () => field.attributes('aria-expanded'),
    };
  }

  // The field alone, suggesting `disks`.
  async function openImage(disks = DISKS) {
    const { wrapper } = await mountControl({
      schema: {
        type: 'object',
        properties: {
          image: {
            type: 'string',
            title: 'Image',
            [SUGGESTIONS_KEYWORD]: 'disks',
          },
        },
      },
      provides: { [INSPECTOR_SUGGESTIONS]: ref({ disks }) },
    });

    return { wrapper, ...comboboxAt(wrapper, 'image') };
  }

  test('typing filters the suggestions, and the arrow keys move through them', async () => {
    const { field, listbox, options, expanded } = await openImage();
    const wanted = DISKS.filter((disk) => disk.startsWith('ub')).sort((a, b) =>
      a.localeCompare(b),
    );

    expect(field.attributes('role')).toBe('combobox');
    expect(expanded()).toBe('false');

    field.element.focus();
    await type(field, 'ub');
    expect(expanded()).toBe('true');
    expect(listbox().isVisible()).toBe(true);
    expect(options().map((option) => option.text())).toEqual(wanted);
    expect(field.attributes('aria-activedescendant')).toBeUndefined();

    const activeId = () => field.attributes('aria-activedescendant');
    const selected = () =>
      options()
        .filter((option) => option.attributes('aria-selected') === 'true')
        .map((option) => option.attributes('id'));

    expect(keydown(field, 'ArrowDown').defaultPrevented).toBe(true);
    await flushPromises();
    expect(activeId()).toBe(options()[0].attributes('id'));
    expect(selected()).toEqual([activeId()]);

    keydown(field, 'ArrowDown');
    await flushPromises();
    expect(activeId()).toBe(options()[1].attributes('id'));

    // The ends wrap around.
    keydown(field, 'ArrowDown');
    await flushPromises();
    expect(activeId()).toBe(options()[0].attributes('id'));
    keydown(field, 'ArrowUp');
    await flushPromises();
    expect(activeId()).toBe(options().at(-1).attributes('id'));
    expect(document.activeElement).toBe(field.element);
  });

  test('Enter takes the suggestion in view and closes the list; the edit waits for Apply', async () => {
    const { wrapper, store, alpha } = await openAlpha();
    const { field, expanded } = comboboxAt(wrapper, IMAGE);
    const image = () =>
      findNode(store.doc, alpha.id).device.spec.hardware?.drives?.[0]?.image;

    field.element.focus();
    await type(field, 'kal');
    keydown(field, 'ArrowDown');
    await flushPromises();

    const enter = keydown(field, 'Enter');

    await flushPromises();
    // Taken, not submitted: the form is not applied.
    expect(enter.defaultPrevented).toBe(true);
    expect(field.element.value).toBe('kali.qc2');
    expect(expanded()).toBe('false');
    expect(field.attributes('aria-activedescendant')).toBeUndefined();
    expect(formData(wrapper).spec.hardware.drives[0].image).toBe('kali.qc2');
    expect(actionsShown(wrapper)).toBe(true);
    expect(image()).not.toBe('kali.qc2');

    await apply(wrapper);
    expect(image()).toBe('kali.qc2');
  });

  test('a click takes a suggestion too', async () => {
    const { wrapper, field, options } = await openImage();

    field.element.focus();
    await type(field, 'win');
    await options()[0].trigger('click');

    expect(field.element.value).toBe('win10.qc2');
    expect(formData(wrapper).image).toBe('win10.qc2');
  });

  test('Escape closes the list, keeps the text typed, and goes no further', async () => {
    const { field, expanded } = await openImage();
    const reached = vi.fn();

    field.element.focus();
    await type(field, 'ub');
    keydown(field, 'ArrowDown');
    await flushPromises();
    document.addEventListener('keydown', reached);

    try {
      const escape = keydown(field, 'Escape');

      await flushPromises();
      expect(escape.defaultPrevented).toBe(true);
      expect(reached).not.toHaveBeenCalled();
      expect(expanded()).toBe('false');
      expect(field.attributes('aria-activedescendant')).toBeUndefined();
      expect(field.element.value).toBe('ub');

      // With the list closed, Escape is the dialog's or the view's.
      expect(keydown(field, 'Escape').defaultPrevented).toBe(false);
      expect(reached).toHaveBeenCalledTimes(1);
    } finally {
      document.removeEventListener('keydown', reached);
    }

    // Alt+Down Arrow opens it again, with no suggestion in view.
    field.element.dispatchEvent(
      new KeyboardEvent('keydown', {
        key: 'ArrowDown',
        altKey: true,
        bubbles: true,
        cancelable: true,
      }),
    );
    await flushPromises();
    expect(expanded()).toBe('true');
    expect(field.attributes('aria-activedescendant')).toBeUndefined();
  });

  test('the suggestion under the pointer is the one Enter takes', async () => {
    const { wrapper, field, options } = await openImage();

    field.element.focus();
    await type(field, 'ub');

    const [, second] = options();
    const name = second.text();

    await second.trigger('pointermove');
    expect(second.attributes('aria-selected')).toBe('true');
    keydown(field, 'Enter');
    await flushPromises();
    expect(formData(wrapper).image).toBe(name);
  });

  test('with no images known it is a plain text field', async () => {
    const { wrapper, field } = await openImage(null);

    expect(field.attributes('role')).toBeUndefined();
    expect(field.attributes('aria-expanded')).toBeUndefined();
    await type(field, 'ub');
    expect(wrapper.find('[role="listbox"]').exists()).toBe(false);
    // Its keys are the text field's own.
    expect(keydown(field, 'ArrowDown').defaultPrevented).toBe(false);
  });
});

describe('a list', () => {
  const COMMANDS = 'spec.commands';

  // The fields of the items of the list at `path`.
  const fields = (wrapper, path = 'commands') =>
    wrapper.findAll(
      `[data-path="${path}"] > .array-list-item-wrapper :is(input, textarea)`,
    );
  // The list's items' values, as their fields show them.
  const values = (wrapper) =>
    fields(wrapper).map((field) => field.element.value);
  const button = (wrapper, label) => wrapper.get(`[aria-label="${label}"]`);
  const add = (wrapper, path = 'commands') =>
    wrapper.get(`[data-path="${path}"] > .array-list-add`);

  // The list alone, which announces with `announce` and collapses as the
  // Inspector's lists do.
  async function openList() {
    const announce = vi.fn();
    const { wrapper } = await mountControl({
      schema: {
        type: 'object',
        properties: {
          commands: {
            type: 'array',
            title: 'miniccc Commands',
            items: { type: 'string' },
          },
        },
      },
      provides: {
        [INSPECTOR_ANNOUNCE]: announce,
        [INSPECTOR_COLLAPSE]: useCollapseState('canvas', []),
      },
    });

    return { wrapper, announce };
  }

  // Adds a command for each text, typed into the field Add puts focus in.
  async function addCommands(wrapper, texts, path = 'commands') {
    for (const text of texts) {
      await add(wrapper, path).trigger('click');
      await flushPromises();

      const field = document.activeElement;

      field.value = text;
      field.dispatchEvent(new Event('input', { bubbles: true }));
      field.dispatchEvent(new Event('change', { bubbles: true }));
      await flushPromises();
    }
  }

  test('Add puts a new item at the end, with focus in its field, says so, and Apply takes the items after a move and a remove', async () => {
    const { wrapper, store, alpha } = await openAlpha();
    const announce = vi.spyOn(store, 'announce');

    expect(wrapper.get(`[data-path="${COMMANDS}"]`).text()).toContain(
      'No miniccc commands.',
    );
    await add(wrapper, COMMANDS).trigger('click');
    await flushPromises();

    const [field] = fields(wrapper, COMMANDS);

    expect(document.activeElement).toBe(field.element);
    expect(announce).toHaveBeenCalledWith('Added miniccc command 1.');
    expect(actionsShown(wrapper)).toBe(true);

    await field.setValue('one');
    await field.trigger('change');
    await addCommands(wrapper, ['two', 'three'], COMMANDS);
    await button(wrapper, 'Move miniccc command 3 up').trigger('click');
    await flushPromises();
    await button(wrapper, 'Remove miniccc command 1').trigger('click');
    await flushPromises();
    await apply(wrapper);
    expect(findNode(store.doc, alpha.id).device.spec.commands).toEqual([
      'three',
      'two',
    ]);
  });

  test('move up and down, and remove, change the items, and keep focus in the list', async () => {
    const { wrapper, announce } = await openList();

    await addCommands(wrapper, ['one', 'two', 'three']);
    expect(values(wrapper)).toEqual(['one', 'two', 'three']);

    // The first item cannot move up, the last cannot move down.
    expect(
      button(wrapper, 'Move miniccc command 1 up').attributes('disabled'),
    ).toBeDefined();
    expect(
      button(wrapper, 'Move miniccc command 3 down').attributes('disabled'),
    ).toBeDefined();

    await button(wrapper, 'Move miniccc command 3 up').trigger('click');
    await flushPromises();
    expect(values(wrapper)).toEqual(['one', 'three', 'two']);
    expect(announce).toHaveBeenCalledWith(
      'Moved miniccc command 3 up to position 2.',
    );
    expect(document.activeElement).toBe(
      button(wrapper, 'Move miniccc command 2 up').element,
    );

    await button(wrapper, 'Move miniccc command 1 down').trigger('click');
    await flushPromises();
    expect(values(wrapper)).toEqual(['three', 'one', 'two']);
    expect(document.activeElement).toBe(
      button(wrapper, 'Move miniccc command 2 down').element,
    );

    // Focus goes to the Remove button of the item now in its place.
    await button(wrapper, 'Remove miniccc command 2').trigger('click');
    await flushPromises();
    expect(values(wrapper)).toEqual(['three', 'two']);
    expect(announce).toHaveBeenCalledWith('Removed miniccc command 2.');
    expect(document.activeElement).toBe(
      button(wrapper, 'Remove miniccc command 2').element,
    );

    // The last item gone, focus goes to the one before it.
    await button(wrapper, 'Remove miniccc command 2').trigger('click');
    await flushPromises();
    expect(document.activeElement).toBe(
      button(wrapper, 'Remove miniccc command 1').element,
    );

    expect(formData(wrapper).commands).toEqual(['three']);
  });

  test('the last item removed leaves focus on Add', async () => {
    const { wrapper } = await openList();

    await addCommands(wrapper, ['one']);
    await button(wrapper, 'Remove miniccc command 1').trigger('click');
    await flushPromises();

    expect(values(wrapper)).toEqual([]);
    expect(document.activeElement).toBe(add(wrapper).element);
  });

  test('an item removed down to the fewest leaves focus on Add, as no item can go', async () => {
    const { wrapper } = await mountControl({
      schema: {
        type: 'object',
        properties: {
          commands: {
            type: 'array',
            title: 'Commands',
            minItems: 1,
            items: { type: 'string' },
          },
        },
      },
      data: { commands: ['one', 'two'] },
    });

    await button(wrapper, 'Remove command 2').trigger('click');
    await flushPromises();
    expect(formData(wrapper).commands).toEqual(['one']);
    expect(
      button(wrapper, 'Remove command 1').attributes('disabled'),
    ).toBeDefined();
    expect(document.activeElement).toBe(add(wrapper).element);
  });

  test('an item collapses and expands from its header, and keeps its buttons', async () => {
    const { wrapper } = await openList();

    await addCommands(wrapper, ['one']);

    const header = disclosureOf(wrapper, 'commands.0');
    const content = () =>
      wrapper.get('[data-collapse-path="commands.0"] .array-list-item-content');

    expect(header.attributes('aria-expanded')).toBe('true');
    await header.trigger('click');
    expect(header.attributes('aria-expanded')).toBe('false');
    expect(content().isVisible()).toBe(false);
    expect(button(wrapper, 'Remove miniccc command 1').isVisible()).toBe(true);

    await header.trigger('click');
    expect(header.attributes('aria-expanded')).toBe('true');
    expect(content().isVisible()).toBe(true);
  });

  test('a line’s points take a point inserted halfway after another', async () => {
    const { doc } = sampleDocument();
    const { doc: drawn, node } = addNode(doc, {
      kind: 'line',
      position: { x: 40, y: 40 },
    });
    const { wrapper, store } = await mountInspector({
      doc: drawn,
      element: node,
    });
    const announce = vi.spyOn(store, 'announce');
    const [first, second] = node.line.points;
    const points = () => findNode(store.doc, node.id).line.points;

    await button(wrapper, 'Insert point after point 1').trigger('click');
    await flushPromises();

    expect(announce).toHaveBeenCalledWith('Added point 2.');
    expect(
      wrapper
        .get('[data-collapse-path="points.1"]')
        .element.contains(document.activeElement),
    ).toBe(true);

    await apply(wrapper);
    expect(points()).toHaveLength(node.line.points.length + 1);
    expect(points()[1]).toEqual({
      x: (first.x + second.x) / 2,
      y: (first.y + second.y) / 2,
    });
  });
});

describe('the kind of an interface', () => {
  const INTERFACE = 'spec.network.interfaces.0';
  const { interfaces } = schemaForKind(builderSchemaV1, 'device').properties
    .spec.properties.network.properties;

  // The kind picker of the interface at `path`, and the question it asks.
  function kindAt(wrapper, path) {
    return {
      picker: () => wrapper.get(`.one-of > [data-path="${path}"] select`),
      confirm: () => wrapper.find('[data-testid="builder-confirm"]'),
    };
  }

  // A filled static interface alone.
  async function openKind() {
    const { wrapper } = await mountControl({
      schema: { type: 'object', properties: { iface: interfaces.items } },
      data: {
        iface: {
          name: 'eth0',
          type: 'ethernet',
          proto: 'static',
          vlan: 'EXP',
          address: '10.0.0.1',
          mask: 24,
        },
      },
    });

    return { wrapper, ...kindAt(wrapper, 'iface') };
  }

  test('switching a filled interface with the pointer asks first; Keep current value keeps it, with focus back on the picker', async () => {
    const { wrapper, picker, confirm } = await openKind();
    const before = formData(wrapper).iface;

    expect(picker().element.value).toBe('0');
    await pick(picker(), '2');
    await flushPromises();

    expect(confirm().exists()).toBe(true);
    expect(confirm().text()).toContain('Switch Interface Kind to Serial?');
    // The current kind shows until the switch is confirmed.
    expect(picker().element.value).toBe('0');

    await confirm().get('[data-testid="confirm-cancel"]').trigger('click');
    await flushPromises();

    expect(confirm().exists()).toBe(false);
    expect(picker().element.value).toBe('0');
    expect(document.activeElement).toBe(picker().element);
    expect(formData(wrapper).iface).toEqual(before);
  });

  test('Escape in the question keeps the kind too', async () => {
    const { wrapper, picker, confirm } = await openKind();
    const before = formData(wrapper).iface;

    await pick(picker(), '1');
    await flushPromises();
    await confirm().trigger('keydown', { key: 'Escape' });
    await flushPromises();

    expect(confirm().exists()).toBe(false);
    expect(document.activeElement).toBe(picker().element);
    expect(formData(wrapper).iface).toEqual(before);
  });

  test('Switch and clear switches the kind, and clears the values', async () => {
    const { wrapper, store, alpha } = await openAlpha();
    const { picker, confirm } = kindAt(wrapper, INTERFACE);
    const before = formData(wrapper).spec.network.interfaces[0];
    const kind = () =>
      findNode(store.doc, alpha.id).device.spec.network.interfaces[0].type;

    await pick(picker(), '2');
    await flushPromises();
    await confirm().get('[data-testid="confirm-accept"]').trigger('click');
    await flushPromises();

    expect(confirm().exists()).toBe(false);
    expect(picker().element.value).toBe('2');
    expect(before).toMatchObject({ name: 'eth0', vlan: 'EXP' });
    expect(formData(wrapper).spec.network.interfaces[0]).toMatchObject({
      type: 'serial',
      device: '/dev/ttyS0',
    });
    expect(formData(wrapper).spec.network.interfaces[0]).not.toHaveProperty(
      'name',
    );
    expect(formData(wrapper).spec.network.interfaces[0]).not.toHaveProperty(
      'vlan',
    );
    expect(actionsShown(wrapper)).toBe(true);

    // The name went with the other values, and Apply waits for one.
    await apply(wrapper);
    expect(kind()).toBe('ethernet');
    expect(wrapper.get('[data-testid="inspector-error-list"]').text()).toBe(
      'Interface 1: Name must have a value',
    );

    await fieldAt(wrapper, `${INTERFACE}.name`).setValue('serial0');
    await apply(wrapper);
    expect(kind()).toBe('serial');
  });

  test('a kind stepped to with keys asks once the choice is made', async () => {
    const { picker, confirm } = await openKind();

    await picker().trigger('keydown', { key: 'ArrowDown' });
    await picker().setValue('1');
    await picker().trigger('keydown', { key: 'Shift' });
    await new Promise((resolve) => setTimeout(resolve));
    await flushPromises();
    expect(confirm().exists()).toBe(false);

    // The choice is made once the key is done.
    await picker().trigger('keydown', { key: 'Enter' });
    await new Promise((resolve) => setTimeout(resolve));
    await flushPromises();
    expect(confirm().exists()).toBe(true);
    expect(confirm().text()).toContain(
      'Switch Interface Kind to DHCP or manual?',
    );
  });

  test('a kind stepped to and back asks nothing, and one left as the form closes neither', async () => {
    const { wrapper, picker, confirm } = await openKind();
    const step = async (key, value) => {
      await picker().trigger('keydown', { key });
      await picker().setValue(value);
    };

    await step('ArrowDown', '1');
    await step('ArrowUp', '0');
    await picker().trigger('blur');
    await new Promise((resolve) => setTimeout(resolve));
    await flushPromises();
    expect(confirm().exists()).toBe(false);

    await step('ArrowDown', '1');
    await picker().trigger('blur');
    wrapper.unmount();
    await new Promise((resolve) => setTimeout(resolve));
    await flushPromises();
    expect(document.querySelector('[data-testid="builder-confirm"]')).toBe(
      null,
    );
  });

  describe('of a field with no value', () => {
    const schema = {
      type: 'object',
      properties: {
        source: {
          title: 'Source',
          oneOf: [
            { type: 'string', title: 'Text' },
            {
              type: 'object',
              title: 'File',
              properties: { path: { type: 'string' } },
            },
          ],
        },
      },
    };
    const shown = (select) =>
      select.element.selectedOptions[0].textContent.trim();
    const open = async (options) => {
      const { wrapper } = await mountControl({ schema, ...options });

      return { wrapper, ...kindAt(wrapper, 'source') };
    };

    test('is Not set until one is chosen, which asks nothing, and stays through a reload that finds no value', async () => {
      const resets = ref(0);
      const { wrapper, picker, confirm } = await open({
        provides: { [INSPECTOR_RESETS]: resets },
      });

      expect(shown(picker())).toBe('Not set');
      expect(wrapper.find('[data-path="source.path"]').exists()).toBe(false);

      // "Not set" is no kind to switch to.
      await picker().trigger('change');
      expect(shown(picker())).toBe('Not set');

      await pick(picker(), '1');
      expect(confirm().exists()).toBe(false);
      expect(picker().element.value).toBe('1');
      expect(wrapper.find('[data-path="source.path"]').exists()).toBe(true);
      expect(formData(wrapper)).not.toHaveProperty('source');

      resets.value += 1;
      await flushPromises();
      expect(picker().element.value).toBe('1');
    });

    test('a locked one is text that says so', async () => {
      const { wrapper } = await open({
        provides: { [INSPECTOR_LOCKED]: ref(true) },
      });
      const field = wrapper.get('[data-path="source"] input');

      expect(field.element.value).toBe('Not set');
      expect(field.attributes('readonly')).toBeDefined();
      expect(wrapper.find('select').exists()).toBe(false);
    });
  });
});

// The schema can come from a newer server (see schema.js).
describe('a field whose title is empty', () => {
  const open = async (property, options = {}) =>
    (
      await mountControl({
        schema: { type: 'object', properties: property },
        ...options,
      })
    ).wrapper;
  const names = (wrapper) =>
    wrapper
      .findAll('label, legend, [aria-label]')
      .map((element) => element.attributes('aria-label') || element.text());

  test.each([
    ['text', { a: { type: 'string', title: '' } }, {}, 'Value'],
    ['a color', { color: { type: 'string', title: '' } }, {}, 'Choose color'],
    [
      'a field with suggestions',
      { a: { type: 'string', title: '', [SUGGESTIONS_KEYWORD]: 'disks' } },
      { provides: { [INSPECTOR_SUGGESTIONS]: ref({ disks: DISKS }) } },
      'Suggestions for the value',
    ],
    [
      'a field with a default',
      { a: { type: 'integer', title: '' } },
      {
        data: { a: 3 },
        provides: {
          [INSPECTOR_DEFAULTS]: ref(() => ({ value: 1, note: 'The default' })),
        },
      },
      'Reset Value to the default, 1',
    ],
    [
      'a list',
      { a: { type: 'array', title: '', items: { type: 'string' } } },
      {},
      'Items',
    ],
    [
      'a map',
      { a: { type: 'object', title: '', [MAP_KEYWORD]: 'text' } },
      {},
      'Entries',
    ],
  ])('%s still has a name', async (_, property, options, name) => {
    expect(names(await open(property, options))).toContain(name);
  });

  test('a color’s picker, and a kind’s question, name it too', async () => {
    const color = await open({ color: { type: 'string', title: '' } });

    await color.get('[data-testid="inspector-color-picker"]').trigger('click');
    expect(
      color
        .get('[data-testid="inspector-color-popup"]')
        .attributes('aria-label'),
    ).toBe('Color picker');

    const kind = await open(
      {
        a: {
          title: '',
          oneOf: [
            { type: 'string', title: 'Text' },
            { type: 'object', title: 'File', properties: {} },
          ],
        },
      },
      { data: { a: 'x' } },
    );

    await pick(kind.get('select'), '1');
    expect(kind.get('[data-testid="builder-confirm"]').text()).toContain(
      'Switch This Field to File?',
    );
  });
});

describe('a field that takes one value or a list (DNS servers)', () => {
  const DNS = {
    title: 'DNS',
    anyOf: [
      { type: 'string', description: 'The DNS servers.' },
      { type: 'array', items: { type: 'string' } },
    ],
  };

  test('takes one value as text and several as a list, which stays a list', async () => {
    const { wrapper } = await mountControl({
      schema: { type: 'object', properties: { dns: DNS } },
    });
    const field = fieldAt(wrapper, 'dns');
    const typed = async (text) => {
      await field.setValue(text);
      await field.trigger('change');

      return formData(wrapper).dns;
    };

    expect(
      wrapper.get(`[id="${field.attributes('aria-describedby')}"]`).text(),
    ).toBe('The DNS servers.');
    expect(await typed(' 10.0.0.1 ')).toBe('10.0.0.1');
    expect(await typed('10.0.0.1 10.0.0.2,')).toEqual(['10.0.0.1', '10.0.0.2']);
    // The field shows the list it reads.
    expect(field.element.value).toBe('10.0.0.1, 10.0.0.2');
    expect(await typed('10.0.0.3')).toEqual(['10.0.0.3']);
    expect(await typed(' , ')).toBeUndefined();
  });

  test('a default that is a list names each value on its Default button', async () => {
    const { wrapper } = await mountControl({
      schema: { type: 'object', properties: { dns: DNS } },
      data: { dns: '10.0.0.1' },
      provides: {
        [INSPECTOR_DEFAULTS]: ref(() => ({
          value: ['1.1.1.1', '8.8.8.8'],
          note: 'The default',
        })),
      },
    });

    expect(
      wrapper
        .get('[data-testid="inspector-field-reset-default"]')
        .attributes('aria-label'),
    ).toBe('Reset DNS to the default, 1.1.1.1, 8.8.8.8');
  });
});

describe('a number field', () => {
  // A number, or the text of a template, as Memory and VCPUs take.
  const orText = (number) => ({
    title: 'Size',
    oneOf: [number, { type: 'string', description: 'Or a template.' }],
  });
  const open = async (size, options) => {
    const { wrapper } = await mountControl({
      schema: { type: 'object', properties: { size } },
      ...options,
    });

    return {
      wrapper,
      field: fieldAt(wrapper, 'size'),
      size: () => formData(wrapper).size,
    };
  };
  const commit = async (field, text) => {
    await field.setValue(text);
    await field.trigger('change');
  };

  test('the arrow keys step a whole number with no bounds, from 0 while empty, and leave other text alone', async () => {
    const { field, size } = await open({ type: 'integer', title: 'Size' });

    expect(keydown(field, 'ArrowDown').defaultPrevented).toBe(true);
    await flushPromises();
    expect(size()).toBe(-1);
    keydown(field, 'ArrowUp');
    keydown(field, 'ArrowUp');
    await flushPromises();
    expect(size()).toBe(1);

    await commit(field, 'many');
    expect(keydown(field, 'ArrowUp').defaultPrevented).toBe(false);
    expect(field.element.value).toBe('many');
    expect(size()).toBe(1);
    // The field has no description, so only its error describes it.
    expect(
      field.element.ownerDocument.getElementById(
        field.attributes('aria-describedby'),
      ).textContent,
    ).toContain('Size must be a whole number');
  });

  test('the error of a field in a list names its item, and one of a field with no title calls it Value', async () => {
    const { doc, alpha } = sampleDocument();
    const { spec } = alpha.device;
    const { wrapper } = await mountInspector({
      doc: updateNode(doc, alpha.id, {
        device: {
          spec: {
            ...spec,
            network: {
              interfaces: [
                {
                  name: 'eth0',
                  type: 'ethernet',
                  proto: 'static',
                  address: '10.0.0.1',
                  mask: 24,
                  vlan: 'EXP',
                },
              ],
            },
          },
        },
      }),
      element: alpha,
    });

    await commit(fieldAt(wrapper, 'spec.network.interfaces.0.mask'), 'wide');
    expect(wrapper.get('[data-testid="inspector-error-list"]').text()).toBe(
      'Interface 1: Mask must be a whole number',
    );

    const untitled = await open({ type: 'integer', title: '' });

    await commit(untitled.field, 'wide');
    expect(untitled.wrapper.text()).toContain('Value must be a whole number');
  });

  test('the text of a template stays text, and a number typed over it is a number', async () => {
    const { field, size } = await open(orText({ type: 'number' }), {
      data: { size: '{{ .Size }}' },
    });

    expect(field.attributes('type')).toBe('text');
    expect(field.element.value).toBe('{{ .Size }}');
    await commit(field, '{{ .Other }}');
    expect(size()).toBe('{{ .Other }}');
    await commit(field, '1.5');
    expect(size()).toBe(1.5);
    expect(field.element.isConnected).toBe(true);
    expect(field.attributes('type')).toBe('number');
  });

  test('is described by the alternative that has a description, or by none', async () => {
    const described = async (schema) => {
      const { wrapper, field } = await open(schema);
      const id = field.attributes('aria-describedby');

      return id && wrapper.get(`[id="${id}"]`).text();
    };

    expect(await described(orText({ type: 'integer' }))).toBe('Or a template.');
    expect(
      await described({
        title: 'Size',
        oneOf: [{ type: 'integer' }, { type: 'string' }],
      }),
    ).toBeUndefined();
  });
});

test('a locked checkbox can be read but not changed', async () => {
  const { wrapper } = await mountControl({
    schema: {
      type: 'object',
      properties: { snapshot: { type: 'boolean', title: 'Snapshot' } },
    },
    data: { snapshot: true },
    provides: { [INSPECTOR_LOCKED]: ref(true) },
  });
  const field = wrapper.get('input[type="checkbox"]');

  expect(field.attributes('aria-readonly')).toBe('true');
  expect(field.attributes('disabled')).toBeUndefined();
  field.element.click();
  await flushPromises();
  expect(field.element.checked).toBe(true);
  expect(formData(wrapper).snapshot).toBe(true);
});

test('Generate says so when no MAC address is free, and leaves the field as it is', async () => {
  const announce = vi.fn();
  const { wrapper } = await mountControl({
    schema: {
      type: 'object',
      properties: {
        network: {
          type: 'object',
          properties: {
            interfaces: {
              type: 'array',
              items: {
                type: 'object',
                properties: { mac: { type: 'string' } },
              },
            },
          },
        },
      },
    },
    data: { network: { interfaces: [{ mac: '00:00:00:00:00:01' }] } },
    provides: {
      [INSPECTOR_ANNOUNCE]: announce,
      [INSPECTOR_RANDOM_MAC]: () => '',
    },
  });

  await wrapper.get('[data-testid="inspector-generate-mac"]').trigger('click');
  expect(announce).toHaveBeenCalledWith(
    'Could not find a free MAC address. Try again.',
  );
  expect(formData(wrapper).network.interfaces[0].mac).toBe('00:00:00:00:00:01');
});

describe('a choice', () => {
  const open = async (kind, options) => {
    const { wrapper } = await mountControl({
      schema: { type: 'object', properties: { kind } },
      ...options,
    });

    return { wrapper, field: fieldAt(wrapper, 'kind') };
  };
  const labels = (field) =>
    field.findAll('option').map((option) => option.text());

  test('is named by its title, else its value', async () => {
    const { field } = await open({
      oneOf: [{ const: 'kvm', title: 'KVM' }, { const: 'container' }],
    });

    expect(labels(field)).toEqual(['Not set', 'KVM', 'container']);
    expect(labels((await open({ const: 'serial' })).field)).toEqual([
      'Not set',
      'serial',
    ]);
  });

  test('that stands for no value names a default outside the choices by its value', async () => {
    const { field } = await open(
      { enum: ['', 'a'] },
      {
        provides: {
          [INSPECTOR_DEFAULTS]: ref(() => ({ value: 'z', note: 'Set later' })),
        },
      },
    );

    expect(labels(field)).toEqual(['Default (z)', 'a']);
  });

  test('a change with nothing chosen keeps the value', async () => {
    const { wrapper, field } = await open(
      { enum: ['a', 'b'] },
      { data: { kind: 'b' } },
    );

    field.element.selectedIndex = -1;
    await field.trigger('change');
    expect(formData(wrapper).kind).toBe('b');
  });
});

describe('a map', () => {
  const open = async ({ schema, ...options } = {}) => {
    const { wrapper } = await mountControl({
      schema: {
        type: 'object',
        properties: {
          labels: {
            type: 'object',
            title: 'Labels',
            [MAP_KEYWORD]: 'text',
            ...schema,
          },
        },
      },
      ...options,
    });
    const rows = () => wrapper.findAll('[data-testid="inspector-map-row"]');

    return {
      wrapper,
      rows,
      name: (index) => rows()[index].findAll('input')[0],
      value: (index) => rows()[index].findAll('input')[1],
      add: () => wrapper.get('.array-list-add'),
    };
  };

  test('a row with a value waits for a name, and the last row removed leaves no map and focus on Add', async () => {
    const { wrapper, name, value, add, rows } = await open();

    await add().trigger('click');
    await flushPromises();
    expect(document.activeElement).toBe(name(0).element);
    await value(0).setValue('blue');
    await value(0).trigger('change');

    expect(name(0).attributes('aria-invalid')).toBe('true');
    expect(
      wrapper.get(`[id="${name(0).attributes('aria-describedby')}"]`).text(),
    ).toBe('Enter a name');
    expect(formData(wrapper)).not.toHaveProperty('labels');

    await name(0).setValue('team');
    await name(0).trigger('change');
    expect(name(0).attributes('aria-invalid')).toBeUndefined();
    expect(formData(wrapper).labels).toEqual({ team: 'blue' });

    await wrapper.get('[aria-label="Remove label 1"]').trigger('click');
    await flushPromises();
    expect(rows()).toHaveLength(0);
    expect(formData(wrapper)).not.toHaveProperty('labels');
    expect(document.activeElement).toBe(add().element);
  });

  // An uploaded topology can hold a label with no value.
  test('an entry that is null shows no value', async () => {
    const { name, value } = await open({ data: { labels: { team: null } } });

    expect(name(0).element.value).toBe('team');
    expect(value(0).element.value).toBe('');
  });

  test('a locked one shows its rows, with nothing to add, remove or suggest', async () => {
    const { wrapper, rows, name } = await open({
      schema: { [MAP_KEYS_KEYWORD]: ['team'] },
      data: { labels: { team: 'blue' } },
      provides: { [INSPECTOR_LOCKED]: ref(true) },
    });

    expect(rows()).toHaveLength(1);
    expect(name(0).attributes('readonly')).toBeDefined();
    expect(name(0).attributes('list')).toBeUndefined();
    expect(wrapper.find('datalist').exists()).toBe(false);
    expect(
      wrapper
        .findAll('button')
        .map((button) => button.attributes('data-testid')),
    ).toEqual(['inspector-disclosure']);
  });
});
