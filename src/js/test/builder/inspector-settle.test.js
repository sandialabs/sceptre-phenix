// @vitest-environment happy-dom
// The Inspector's unapplied edits before Save now (settle) and before the
// diagram is left or read whole (saveUnapplied, see leave.js), mounted.

import { afterEach, describe, expect, test, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';

import {
  INSPECTOR_ICON_LIBRARY,
  INSPECTOR_ICONS,
} from '@/components/builder/inspector/control.js';
import { resetCollapsed } from '@/components/builder/inspector/collapse.js';

import { inspectorTarget } from '@/builder/adapters/forms.js';
import { savedAutomatically } from '@/builder/history.js';
import { iconLibrary } from '@/builder/iconLibrary.js';
import { indexIcons } from '@/builder/icons.js';
import { addNode, findNode, moveNodes, updateNode } from '@/builder/model.js';

import { experimentNodeSpec, sampleDocument } from './fixtures.js';
import {
  actionsShown,
  disclosureOf,
  fieldAt,
  formData,
  keydown,
  mountInspector,
  submitWithEnter,
  sendFormData,
  type,
} from './inspector-mount.js';
import { ICON_DATA } from './png.js';

afterEach(resetCollapsed);

// The Inspector mounted on `node` of `doc`. `edit` changes the form's data,
// which JSON Forms then sends, after `prepare` sets up the store.
async function openInspector(doc, node, edit, prepare = () => {}) {
  const { wrapper, store } = await mountInspector({ doc, element: node });

  prepare(store);
  await flushPromises();

  const selection = { type: node.sourceNodeId ? 'edge' : 'node', id: node.id };
  const data = JSON.parse(
    JSON.stringify(inspectorTarget(store.doc, selection).data),
  );

  edit(data);
  await sendFormData(wrapper, data);

  return {
    wrapper,
    store,
    settle: () => wrapper.vm.settle(),
    saveUnapplied: () => wrapper.vm.saveUnapplied(),
    errors: () => wrapper.vm.errors,
    spec: () => inspectorTarget(store.doc, selection)?.data.spec,
    // The custom icons that the Icon field's Custom icon… item and its
    // dialog work with.
    icons: wrapper.vm.$.provides[INSPECTOR_ICONS],
    library: wrapper.vm.$.provides[INSPECTOR_ICON_LIBRARY],
  };
}

// The Inspector open on the sample's alpha device, with an edit to its
// description made in the form and not applied.
async function editedInspector() {
  const { doc, alpha, bravo, sw } = sampleDocument();
  const opened = await openInspector(doc, alpha, (data) => {
    data.spec.general = { ...data.spec.general, description: 'Edited' };
  });

  return {
    ...opened,
    alpha,
    bravo,
    sw,
    description: () => opened.spec()?.general?.description,
  };
}

// Save now and leaving the diagram treat unapplied edits alike.
describe.each([
  ['settle', '', 'Applied changes to Device alpha', '1 field needs attention'],
  [
    'saveUnapplied',
    null,
    'Saved unapplied changes to Device alpha',
    { title: 'Device alpha', fields: ['Memory'] },
  ],
])('%s', (method, done, label, heldBack) => {
  test('applies valid edits as one edit, named in Undo', async () => {
    const opened = await editedInspector();
    const { store, description } = opened;
    const version = store.historyVersion;

    expect(opened[method]()).toBe(done);
    expect(description()).toBe('Edited');
    expect(store.historyVersion).toBe(version + 1);
    expect(store.history.undoLabel()).toBe(label);
    expect(savedAutomatically(label)).toBe(method === 'saveUnapplied');

    // Nothing is left to apply.
    expect(opened[method]()).toBe(done);
    expect(store.historyVersion).toBe(version + 1);
  });

  test('applies valid edits while a redo is pending, clearing Redo', async () => {
    const opened = await editedInspector();
    const { store, bravo, description } = opened;

    store.commit(
      updateNode(store.doc, bravo.id, { position: { x: 40, y: 200 } }),
      'Moved bravo',
    );
    store.undo();
    expect(store.canRedo).toBe(true);

    expect(opened[method]()).toBe(done);
    expect(description()).toBe('Edited');
    expect(store.history.undoLabel()).toBe(label);
    expect(store.canRedo).toBe(false);
  });

  // Rows a renderer keeps out of the working copy must not be lost unsaid:
  // Memory holds text it cannot read, which it does not commit.
  test('rows a renderer holds back keep the edits back until fixed', async () => {
    const opened = await editedInspector();
    const { wrapper, errors, description } = opened;
    const problem = {
      path: 'spec.hardware.memory',
      message: 'Memory must be a whole number',
    };
    const memory = fieldAt(wrapper, 'spec.hardware.memory');
    const shown = memory.element.value;

    await memory.setValue('lots');

    expect(opened[method]()).toEqual(heldBack);
    expect(description()).not.toBe('Edited');
    expect(errors()).toContainEqual(problem);

    await memory.setValue(shown);

    expect(errors()).toEqual([]);
    expect(opened[method]()).toBe(done);
    expect(description()).toBe('Edited');
  });
});

describe('settling unapplied edits before a save', () => {
  // Edits merge into the element as it is now, so what changed it meanwhile
  // stays.
  test('edits to an element changed since are merged into it', async () => {
    const { store, alpha, settle, description } = await editedInspector();

    store.commit(
      updateNode(store.doc, alpha.id, { device: { iconKey: 'router' } }),
      'Changed the icon of Device alpha to Router',
    );

    expect(settle()).toBe('');
    expect(description()).toBe('Edited');
    expect(findNode(store.doc, alpha.id).device.iconKey).toBe('router');
  });

  test('an interface added and connected since stays, with its connection', async () => {
    const { store, alpha, sw, settle, description } = await editedInspector();

    store.addInterface(alpha.id, {});
    const [, added] = findNode(store.doc, alpha.id).device.interfaces;
    store.connect({
      sourceNodeId: alpha.id,
      sourceHandleId: added.id,
      targetNodeId: sw.id,
    });
    const edges = store.doc.edges;

    expect(settle()).toBe('');
    expect(description()).toBe('Edited');
    expect(
      findNode(store.doc, alpha.id).device.interfaces.map((h) => h.name),
    ).toEqual(['eth0', 'eth1']);
    expect(store.doc.edges).toEqual(edges);
  });

  test('edits to an element no longer in the diagram say so', async () => {
    const { store, alpha, settle } = await editedInspector();

    store.doc = {
      ...store.doc,
      nodes: store.doc.nodes.filter((node) => node.id !== alpha.id),
    };

    expect(settle()).toBe('Device alpha is no longer in the diagram');
  });

  // So the fields that need attention show.
  test('the collapsed sections and entries with the errors expand', async () => {
    const { doc, alpha } = sampleDocument();
    const { wrapper, settle } = await openInspector(doc, alpha, (data) => {
      data.spec.network.interfaces[0].mac = 'zz';
    });
    const expanded = (path) =>
      disclosureOf(wrapper, path).attributes('aria-expanded');

    // Innermost first, as each stays clickable while what holds it is open.
    for (const path of [
      'spec.network.interfaces.0',
      'spec.network.interfaces',
      'spec.network',
      'spec.hardware',
    ]) {
      await disclosureOf(wrapper, path).trigger('click');
      expect(expanded(path)).toBe('false');
    }

    expect(settle()).toBe('1 field needs attention');
    await flushPromises();
    expect(expanded('spec.network')).toBe('true');
    expect(expanded('spec.network.interfaces')).toBe('true');
    expect(expanded('spec.network.interfaces.0')).toBe('true');
    expect(expanded('spec.hardware')).toBe('false');
  });

  // While a conflict is resolved, the store refuses every edit. The typed
  // values stay in the form until it is resolved.
  test('edits the store refuses stay unapplied, and it says why', async () => {
    const { store, settle, description } = await editedInspector();

    store.resolvingConflict = true;

    expect(settle()).toBe('the conflict is not resolved');
    expect(description()).not.toBe('Edited');

    store.resolvingConflict = false;

    expect(settle()).toBe('');
    expect(description()).toBe('Edited');
  });
});

// A device generated from a phenix experiment carries values the form's
// schema refuses. Only errors on fields an edit changes count.
describe('a device imported from a phenix experiment', () => {
  function imported() {
    const { doc } = sampleDocument();
    const added = addNode(doc, {
      kind: 'device',
      hostname: 'host-00',
      spec: experimentNodeSpec(),
      interfaces: [{ name: 'eth0' }],
    });

    return { doc: added.doc, node: added.node };
  }

  test('takes an edit, although fields it came with have errors', async () => {
    const { doc, node } = imported();
    const { settle, errors, spec } = await openInspector(doc, node, (data) => {
      data.spec.general.description = 'Imported';
    });

    expect(errors()).toEqual([]);
    expect(settle()).toBe('');
    expect(spec().general.description).toBe('Imported');
    // What it came with is kept as it was.
    expect(spec().advanced).toBeNull();
    expect(spec().network.interfaces[0]).toMatchObject({
      mac: '',
      gateway: '',
      ruleset_in: '',
    });
  });

  test('an error on a field the edit changed still counts', async () => {
    const { doc, node } = imported();
    const { wrapper, settle, errors, spec } = await openInspector(
      doc,
      node,
      (data) => {
        data.spec.network.interfaces[0].mac = 'zz';
      },
    );

    expect(errors().map((error) => error.message)).toEqual([
      'Interface 1: MAC Address must be a MAC address, such as 00:11:22:33:44:55',
    ]);
    expect(settle()).toBe('1 field needs attention');
    expect(spec().network.interfaces[0].mac).toBe('');

    const data = formData(wrapper);

    data.spec.hardware = { ...data.spec.hardware, vcpus: 0 };
    await sendFormData(wrapper, data);
    expect(settle()).toBe('2 fields need attention');
  });
});

describe('saving unapplied edits before leaving or reading the diagram', () => {
  test('nothing unapplied makes no edit', async () => {
    const { doc, alpha } = sampleDocument();
    const { store, saveUnapplied } = await openInspector(doc, alpha, () => {});
    const version = store.historyVersion;

    expect(saveUnapplied()).toBeNull();
    expect(store.historyVersion).toBe(version);
  });

  test('edits that fail their checks are kept, and their fields named', async () => {
    const { doc, alpha } = sampleDocument();
    const { store, saveUnapplied, errors, spec } = await openInspector(
      doc,
      alpha,
      (data) => {
        data.spec.network.interfaces[0].mac = 'zz';
        data.spec.general = { ...data.spec.general, description: 'Kept' };
      },
    );
    const version = store.historyVersion;

    expect(saveUnapplied()).toEqual({
      title: 'Device alpha',
      fields: ['MAC Address (Interface 1)'],
    });
    expect(store.historyVersion).toBe(version);
    expect(spec().general?.description).not.toBe('Kept');
    // Still in the form, to fix or cancel.
    expect(errors()).toHaveLength(1);
  });

  // A reload cannot wait for JSON Forms' next update, which sends the
  // change a field just committed.
  test('a change JSON Forms has not sent yet is saved too', async () => {
    const { doc, alpha } = sampleDocument();
    const { wrapper, store, saveUnapplied } = await openInspector(
      doc,
      alpha,
      () => {},
    );
    const selection = { type: 'node', id: alpha.id };
    const memory = fieldAt(wrapper, 'spec.hardware.memory').element;

    // Memory commits, and the reload comes before JSON Forms' next update.
    memory.value = '4096';
    memory.dispatchEvent(new Event('change', { bubbles: true }));

    expect(saveUnapplied()).toBeNull();
    expect(
      inspectorTarget(store.doc, selection).data.spec.hardware.memory,
    ).toBe(4096);
    expect(store.history.undoLabel()).toBe(
      'Saved unapplied changes to Device alpha',
    );
  });

  test('a position typed and not moved to is saved in the same edit', async () => {
    const { wrapper, store, alpha, saveUnapplied, description } =
      await editedInspector();
    const version = store.historyVersion;

    await wrapper.get('#inspector-position-x').setValue(' 40 ');
    await wrapper.get('#inspector-position-y').setValue('-12.6');

    expect(saveUnapplied()).toBeNull();
    expect(store.historyVersion).toBe(version + 1);
    expect(description()).toBe('Edited');
    expect(findNode(store.doc, alpha.id).position).toEqual({ x: 40, y: -13 });
  });

  test('a position alone is saved too, and Move with none typed moves nothing', async () => {
    const { doc, alpha } = sampleDocument();
    const { wrapper, store, saveUnapplied } = await openInspector(
      doc,
      alpha,
      () => {},
    );
    const steps = store.history.entries.length;

    await wrapper.get('[data-testid="inspector-move"]').trigger('click');
    expect(store.history.entries).toHaveLength(steps);

    await wrapper.get('#inspector-position-x').setValue('40');
    expect(saveUnapplied()).toBeNull();
    expect(store.history.entries).toHaveLength(steps + 1);
    expect(findNode(store.doc, alpha.id).position).toEqual({ x: 40, y: 0 });
  });

  test('a position that is no number is named, and the valid edits saved', async () => {
    const { wrapper, store, alpha, saveUnapplied, description } =
      await editedInspector();

    await wrapper.get('#inspector-position-x').setValue('4O');
    await wrapper.get('#inspector-position-y').setValue('0');

    expect(saveUnapplied()).toEqual({
      title: 'Device alpha',
      fields: ['Position X'],
    });
    expect(description()).toBe('Edited');
    expect(findNode(store.doc, alpha.id).position).toEqual({ x: 0, y: 0 });
  });

  test('a read-only draft saves nothing', async () => {
    const { wrapper, store, saveUnapplied, description } =
      await editedInspector();

    // Nor is a field named that cannot be saved.
    await wrapper.get('#inspector-position-x').setValue('4O');
    store.readOnly = true;

    expect(saveUnapplied()).toBeNull();
    expect(description()).not.toBe('Edited');
  });
});

// A device's look (icon, custom icon, outline and fill color) reaches the
// canvas at once, as an edit of its own, and is no unapplied edit for Apply.
describe("a device's look is applied without Apply", () => {
  const lookOf = (store, node) => {
    const { outlineColor, fillColor, iconKey } = findNode(
      store.doc,
      node.id,
    ).device;

    return { iconKey, outlineColor, fillColor };
  };

  // Each row is an edit of the form's data and the Undo step it makes. A
  // value of undefined empties the field, which then has no key in the form.
  const looks = [
    [
      { fillColor: '#1f7a5a' },
      'Changed the fill color of Device alpha to #1f7a5a',
    ],
    [
      { outlineColor: '#A3273F' },
      'Changed the outline color of Device alpha to #A3273F',
    ],
    [{ fillColor: undefined }, 'Removed the fill color of Device alpha'],
    [{ iconKey: 'router' }, 'Changed the icon of Device alpha to Router'],
    // The custom icon's copy leaves the document with it.
    [{ icon: undefined }, 'Removed the custom icon of Device alpha'],
    // The dialog's choice is a name (see InspectorIconControl), which the
    // icon library resolves, maybe later: the document carries no copy.
    [
      { icon: 'not-uploaded' },
      'Changed the custom icon of Device alpha to not-uploaded',
    ],
  ];

  test('each look field is on the device at once, as one Undo step named for it', async () => {
    const { doc, alpha } = sampleDocument();
    const styled = {
      ...updateNode(doc, alpha.id, {
        device: { fillColor: '#2f6fbf', icon: 'plc' },
      }),
      icons: { plc: { data: ICON_DATA } },
    };
    const { wrapper, store, settle } = await openInspector(
      styled,
      alpha,
      () => {},
    );
    const device = () => findNode(store.doc, alpha.id).device;
    const before = device();

    for (const [change, label] of looks) {
      const data = formData(wrapper);
      const step = store.history.index;

      for (const [key, value] of Object.entries(change)) {
        if (value === undefined) {
          delete data[key];
        } else {
          data[key] = value;
        }
      }
      await sendFormData(wrapper, data);

      for (const [key, value] of Object.entries(change)) {
        expect(device()[key], label).toBe(value);
        expect(key in device(), label).toBe(value !== undefined);
      }
      if ('icon' in change) {
        expect('icons' in store.doc, label).toBe(false);
      }
      expect(store.history.index, label).toBe(step + 1);
      expect(store.history.undoLabel()).toBe(label);
      expect(store.announcement).toBe(label);
      // Nothing is left for Apply or a save to apply.
      expect(actionsShown(wrapper), label).toBe(false);
      expect(settle(), label).toBe('');
      expect(store.history.index, label).toBe(step + 1);

      store.undo();
      expect(device(), label).toEqual(before);
      // Undo clears the selection.
      store.select({ nodes: [alpha.id] });
      await flushPromises();
    }
  });

  test('the field and the dialog see the diagram’s copies, then the icon library’s icons', async () => {
    const { doc, alpha } = sampleDocument();
    const { icons, library } = await openInspector(
      doc,
      alpha,
      () => {},
      (store) => {
        store.doc = { ...store.doc, icons: { plc: { data: ICON_DATA } } };
      },
    );

    expect(icons.diagram()).toEqual([{ name: 'plc', data: ICON_DATA }]);
    expect(icons.entry('plc')).toEqual({ name: 'plc', data: ICON_DATA });
    expect(icons.entry('rtu')).toBeUndefined();
    // Nothing of an object's own makes a name look known.
    expect(icons.entry('constructor')).toBeUndefined();

    // A name the server's icon library knows, by any of an icon's names.
    iconLibrary.state.index = indexIcons([
      { name: 'RTU', aliases: ['old-rtu'], data: ICON_DATA },
    ]);

    try {
      expect(icons.entry('old-rtu')).toMatchObject({ data: ICON_DATA });
      expect(icons.entry('rtu')).toMatchObject({ data: ICON_DATA });
    } finally {
      iconLibrary.state.index = indexIcons([]);
    }

    // The dialog's library is the server's.
    expect(library).toBe(iconLibrary);
  });

  // The field shows the error. The device keeps the color it has, and a
  // valid change of another look field made with it still goes through.
  test('a color that is no #rrggbb is not applied, and its field says why', async () => {
    const { doc, alpha } = sampleDocument();
    const filled = updateNode(doc, alpha.id, {
      device: { fillColor: '#2f6fbf' },
    });
    const { wrapper, store, errors, settle } = await openInspector(
      filled,
      alpha,
      (data) => {
        data.fillColor = 'red';
        data.iconKey = 'router';
      },
    );

    expect(lookOf(store, alpha)).toEqual({
      iconKey: 'router',
      outlineColor: undefined,
      fillColor: '#2f6fbf',
    });
    expect(store.history.undoLabel()).toBe(
      'Changed the icon of Device alpha to Router',
    );
    expect(errors().map((error) => error.message)).toEqual([
      'Fill Color must be a hex color, such as #2f6fbf',
    ]);
    // The bad color stays in the form as an unapplied edit, which a save
    // does not apply.
    expect(actionsShown(wrapper)).toBe(true);
    expect(settle()).toBe('1 field needs attention');
    expect(lookOf(store, alpha).fillColor).toBe('#2f6fbf');

    const short = await openInspector(doc, alpha, (data) => {
      data.outlineColor = '#abc';
    });

    expect('outlineColor' in findNode(short.store.doc, alpha.id).device).toBe(
      false,
    );
    expect(short.errors().map((error) => error.message)).toEqual([
      'Outline Color must be a hex color, such as #2f6fbf',
    ]);
  });

  test('other edits made with it stay unapplied until Apply or a save', async () => {
    const { doc, alpha } = sampleDocument();
    const { wrapper, store, settle, spec } = await openInspector(
      doc,
      alpha,
      (data) => {
        data.fillColor = '#1f7a5a';
        data.spec.general = { ...data.spec.general, description: 'Edited' };
      },
    );

    expect(lookOf(store, alpha).fillColor).toBe('#1f7a5a');
    expect(spec().general.description).not.toBe('Edited');
    expect(actionsShown(wrapper)).toBe(true);

    expect(settle()).toBe('');
    expect(spec().general.description).toBe('Edited');
    expect(lookOf(store, alpha).fillColor).toBe('#1f7a5a');
    expect(store.history.undoLabel()).toBe('Applied changes to Device alpha');
  });

  // Only the look fields a change of the form sets are applied, so a stale
  // color in the form is not put back by another edit or by Apply.
  test('a color changed elsewhere is not put back by an edit of another field', async () => {
    const { doc, alpha } = sampleDocument();
    const { wrapper, store, settle, spec } = await openInspector(
      doc,
      alpha,
      (data) => {
        data.fillColor = '#2f6fbf';
        data.spec.general = { ...data.spec.general, description: 'Edited' };
      },
    );
    const device = () => findNode(store.doc, alpha.id).device;
    const stale = formData(wrapper);

    expect(device().fillColor).toBe('#2f6fbf');
    store.commit(
      updateNode(store.doc, alpha.id, { device: { fillColor: '#ffd400' } }),
      'Changed elsewhere',
    );
    await flushPromises();

    const edited = formData(wrapper);

    expect(stale.fillColor).toBe('#2f6fbf');
    // The working copy moves onto the device as it is now.
    expect(edited.fillColor).toBe('#ffd400');
    edited.spec.general.description = 'Edited again';
    await sendFormData(wrapper, edited);

    expect(device().fillColor).toBe('#ffd400');
    expect(store.history.undoLabel()).toBe('Changed elsewhere');
    expect(settle()).toBe('');
    expect(spec().general.description).toBe('Edited again');
    expect(device().fillColor).toBe('#ffd400');
    await flushPromises();

    // A new icon chosen then is applied alone.
    await sendFormData(wrapper, { ...formData(wrapper), iconKey: 'router' });

    expect(device()).toMatchObject({ iconKey: 'router', fillColor: '#ffd400' });
    expect(store.history.undoLabel()).toBe(
      'Changed the icon of Device alpha to Router',
    );
  });

  // While a conflict is resolved, the look stays in the form as an unapplied
  // edit, for Apply once it is resolved.
  test('a look the store refuses stays unapplied', async () => {
    const { doc, alpha } = sampleDocument();
    const { wrapper, store, settle } = await openInspector(
      doc,
      alpha,
      (data) => {
        data.fillColor = '#2f6fbf';
      },
      (opened) => {
        opened.resolvingConflict = true;
      },
    );
    const device = () => findNode(store.doc, alpha.id).device;

    expect('fillColor' in device()).toBe(false);
    expect(actionsShown(wrapper)).toBe(true);
    expect(settle()).toBe('the conflict is not resolved');

    store.resolvingConflict = false;

    expect(settle()).toBe('');
    expect(device().fillColor).toBe('#2f6fbf');
  });

  // Keys change a closed select at each step, so a stepped choice waits.
  describe('a choice stepped to with keys', () => {
    async function openSize() {
      const { doc, alpha } = sampleDocument();
      const { wrapper, store } = await openInspector(doc, alpha, () => {});
      const steps = store.history.entries.length;
      const select = fieldAt(wrapper, 'iconSize');

      return {
        store,
        alpha,
        select,
        step: async (key, value) => {
          await select.trigger('keydown', { key });
          await select.setValue(value);
        },
        size: () => findNode(store.doc, alpha.id).device.iconSize,
        added: () => store.history.entries.length - steps,
      };
    }

    test('waits through a modifier, and Enter commits it; one stepped back makes no edit', async () => {
      const { select, step, size, added } = await openSize();

      await step('ArrowDown', 'large');
      await select.trigger('keydown', { key: 'Shift' });
      expect(added()).toBe(0);
      await select.trigger('keydown', { key: 'Enter' });
      expect(size()).toBe('large');
      expect(added()).toBe(1);

      await step('ArrowUp', 'medium');
      await step('ArrowDown', 'large');
      await select.trigger('keydown', { key: 'Enter' });
      expect(added()).toBe(1);
    });

    test('goes with a node deleted before it is made', async () => {
      const { store, alpha, step, added } = await openSize();

      await step('ArrowDown', 'large');
      store.remove({ nodes: [alpha.id], edges: [] });
      await flushPromises();
      expect(findNode(store.doc, alpha.id)).toBeUndefined();
      expect(added()).toBe(1);
    });
  });

  // The new node is selected before JSON Forms sends the color.
  test('a look chosen just before another node is added and selected stays on its own node', async () => {
    const { doc, alpha } = sampleDocument();
    const { wrapper, store } = await openInspector(doc, alpha, () => {});
    const { element } = fieldAt(wrapper, 'fillColor');
    const added = addNode(store.doc, { kind: 'device', hostname: 'new' });

    element.value = '#2f6fbf';
    element.dispatchEvent(new Event('input', { bubbles: true }));
    element.dispatchEvent(new Event('change', { bubbles: true }));
    store.commit(added.doc, 'Added a device');
    store.select({ nodes: [added.node.id] });
    await flushPromises();
    expect(lookOf(store, alpha).fillColor).toBe('#2f6fbf');
    expect(lookOf(store, added.node).fillColor).toBeUndefined();
  });

  test('a read-only draft takes no look', async () => {
    const { doc, alpha } = sampleDocument();
    const { store } = await openInspector(
      doc,
      alpha,
      (data) => {
        data.fillColor = '#2f6fbf';
      },
      (opened) => {
        opened.readOnly = true;
      },
    );

    expect('fillColor' in findNode(store.doc, alpha.id).device).toBe(false);
  });
});

// Every kind's look applies at once as one Undo step, named after the field.
// What the element is waits for Apply.
describe('the look of every kind is applied without Apply', () => {
  // The Inspector open on `node` of `doc`, with `change` made in the form.
  async function changed(doc, node, change) {
    const opened = await openInspector(doc, node, (data) => {
      Object.assign(data, change);
    });

    return { ...opened, label: () => opened.store.history.undoLabel() };
  }

  // The sample, with a node of `spec` added or its element `name` chosen.
  const added = (spec) => () => addNode(sampleDocument().doc, spec);
  const sample = (name) => () => {
    const opened = sampleDocument();

    return { doc: opened.doc, node: opened[name] };
  };
  const nodeOf = (kind) => (doc, node) => findNode(doc, node.id)[kind];
  const edgeOf = (doc, node) => doc.edges.find((entry) => entry.id === node.id);

  // Each row: an element, a change made in the form, what carries the look,
  // and what the change does there at once (look) and after Apply (waits).
  const kinds = [
    {
      what: "a switch's colors, its network's color and line style, and its icon size",
      make: sample('sw'),
      change: {
        fillColor: '#6b6f18',
        outlineColor: '#a3273f',
        color: '#123456',
        iconSize: 'large',
        lineStyle: 'dotted',
      },
      carrier: (doc, node) => ({
        switch: findNode(doc, node.id).switch,
        network: doc.networks[0],
      }),
      look: {
        switch: {
          outlineColor: '#a3273f',
          fillColor: '#6b6f18',
          iconSize: 'large',
        },
        network: { color: '#123456', lineStyle: 'dotted' },
      },
      // Nothing else is written onto the switch, such as the network's color.
      exact: (doc, node) => [
        findNode(doc, node.id).switch,
        {
          ...node.switch,
          outlineColor: '#a3273f',
          fillColor: '#6b6f18',
          iconSize: 'large',
        },
      ],
      label: 'Changed the edge color of Network EXP to #123456',
    },
    {
      what: "a switch's line style alone, with its name waiting",
      make: sample('sw'),
      change: { name: 'LAN', lineStyle: 'dash-dot' },
      carrier: (doc) => doc.networks[0],
      look: { lineStyle: 'dash-dot' },
      label: 'Changed the line style of Network EXP to Dash-dot',
      waits: { name: 'LAN' },
    },
    {
      what: "a connection's label",
      make: sample('edge'),
      change: { label: 'uplink' },
      carrier: edgeOf,
      look: { label: 'uplink' },
      label: /^Changed the label of Connection .* to "uplink"$/,
    },
    {
      what: "a connection's color and line style",
      make: sample('edge'),
      change: { color: '#a3273f', lineStyle: 'dashed' },
      carrier: edgeOf,
      look: { color: '#a3273f', lineStyle: 'dashed' },
      label: /^Changed the color of Connection /,
    },
    {
      what: "a line's label, color and line style, not its points",
      make: added({ kind: 'line', position: { x: 40, y: 40 } }),
      change: { label: 'Uplink', color: '#2f6fbf', lineStyle: 'dotted' },
      carrier: nodeOf('line'),
      look: { label: 'Uplink', color: '#2f6fbf', lineStyle: 'dotted' },
      label: 'Changed the label of Line to "Uplink"',
      kept: ['points'],
    },
    {
      what: "a group's color, border pattern, icon and icon size",
      make: added({ kind: 'group', title: 'Site', icon: 'plc' }),
      change: {
        title: 'Plant',
        color: '#2f6fbf',
        borderStyle: 'double',
        iconKey: 'firewall',
        icon: undefined,
        iconSize: 'large',
      },
      carrier: nodeOf('group'),
      look: {
        color: '#2f6fbf',
        borderStyle: 'double',
        iconKey: 'firewall',
        iconSize: 'large',
      },
      falsy: ['icon'],
      label: 'Changed the color of Group to #2f6fbf',
      waits: { title: 'Plant' },
    },
    {
      what: "a note's color",
      make: added({ kind: 'note', text: 'Hello' }),
      change: { color: '#fff3bf' },
      carrier: nodeOf('note'),
      look: { color: '#fff3bf' },
      label: 'Changed the color of Note to #fff3bf',
    },
    {
      what: "a shape's colors and border",
      make: added({ kind: 'shape' }),
      change: { fillColor: '#eef3fb', borderStyle: 'dashed', label: 'DMZ' },
      carrier: nodeOf('shape'),
      look: { fillColor: '#eef3fb', borderStyle: 'dashed' },
      label: 'Changed the fill color of Rectangle to #eef3fb',
      waits: { label: 'DMZ' },
    },
    // Exactly one icon: the custom one in place of the key.
    {
      what: "an icon drawing's custom icon",
      make: added({ kind: 'icon', iconKey: 'router' }),
      change: { icon: 'plc' },
      carrier: nodeOf('icon'),
      look: { icon: 'plc' },
      falsy: ['iconKey'],
      label: 'Changed the custom icon of Icon to plc',
    },
    // Choosing a built-in icon over a custom one changes both keys in one
    // change of the form's data (see InspectorIconControl).
    {
      what: "a device's built-in icon in place of its custom icon",
      make: () => {
        const { doc, alpha } = sampleDocument();
        const custom = updateNode(doc, alpha.id, {
          device: { iconKey: 'linux', icon: 'plc' },
        });

        return { doc: custom, node: alpha };
      },
      change: { iconKey: 'firewall', icon: undefined },
      carrier: nodeOf('device'),
      look: { iconKey: 'firewall' },
      falsy: ['icon'],
      label: 'Changed the icon of Device alpha to Firewall',
    },
  ];

  test.each(kinds)(
    '$what is one Undo step',
    async ({
      make,
      change,
      carrier,
      look,
      falsy = [],
      kept = [],
      label,
      waits,
      exact,
    }) => {
      const { doc, node } = make();
      const { wrapper, store, settle } = await changed(doc, node, change);
      const now = () => carrier(store.doc, node);
      const before = carrier(doc, node);
      const steps = waits ? 2 : 1;

      expect(now()).toMatchObject(look);
      if (exact) {
        const [actual, expected] = exact(store.doc, node);

        expect(actual).toEqual(expected);
      }
      for (const key of falsy) {
        expect(now()[key], key).toBeFalsy();
      }
      if (label instanceof RegExp) {
        expect(store.history.undoLabel()).toMatch(label);
      } else {
        expect(store.history.undoLabel()).toBe(label);
      }
      const applied = store.history.index;

      expect(actionsShown(wrapper)).toBe(Boolean(waits));
      for (const key of [...kept, ...Object.keys(waits ?? {})]) {
        expect(now()[key], key).toEqual(before[key]);
      }

      expect(settle()).toBe('');
      expect(now()).toMatchObject({ ...look, ...waits });
      expect(store.history.index).toBe(applied + steps - 1);

      for (let step = 0; step < steps; step++) {
        store.undo();
      }
      // What is left to undo is the draft as it was loaded.
      expect(store.history.undoLabel()).toBe('');
      expect(now()).toEqual(before);
    },
  );

  // A Line Style or Border Pattern stepped to with keys is held, as Icon Size
  // is (see icon-size.test.js), and applied as one step once the choice is made.
  test.each([
    [
      "a connection's line style",
      sample('edge'),
      edgeOf,
      'lineStyle',
      ['dashed', 'dotted'],
      /^Changed the line style of Connection .* to Dotted$/,
    ],
    [
      "a switch's line style",
      sample('sw'),
      (doc) => doc.networks[0],
      'lineStyle',
      ['solid', 'dashed'],
      /^Changed the line style of Network EXP to Dashed$/,
    ],
    [
      "a group's border pattern",
      added({ kind: 'group', title: 'Site' }),
      nodeOf('group'),
      'borderStyle',
      ['dashed', 'dotted'],
      /^Changed the border pattern of Group to Dotted$/,
    ],
  ])(
    '%s stepped to with keys is applied on Enter',
    async (_, make, carrier, path, steps, named) => {
      const { doc, node } = make();
      const { wrapper, store, label } = await changed(doc, node, {});
      const select = fieldAt(wrapper, path);
      const styled = () => carrier(store.doc, node);
      const before = styled();

      for (const step of steps) {
        await select.trigger('keydown', { key: 'ArrowDown' });
        await select.setValue(step);
      }
      expect(styled()[path]).toBe(before[path]);
      expect(actionsShown(wrapper)).toBe(false);

      await select.trigger('keydown', { key: 'Enter' });
      expect(styled()[path]).toBe(steps.at(-1));
      expect(label()).toMatch(named);

      store.undo();
      expect(styled()).toEqual(before);
    },
  );

  test("a line's color that is no #rrggbb has an error, and waits", async () => {
    const { doc, node } = added({ kind: 'line', position: { x: 40, y: 40 } })();
    const { wrapper, store } = await changed(doc, node, { color: 'red' });

    expect('color' in findNode(store.doc, node.id).line).toBe(false);
    expect(actionsShown(wrapper)).toBe(true);
  });

  // Text typed in a look field brings up no Apply. Escape puts back the text
  // committed last, and is the field's own.
  test('text typed in a label shows no Apply, and Escape puts it back', async () => {
    const { doc, edge, sw } = sampleDocument();
    const { wrapper } = await changed(doc, edge, {});
    const field = fieldAt(wrapper, 'label');
    const reached = vi.fn();

    field.element.focus();
    await field.setValue('uplink');
    await type(field, 'uplink 2');
    expect(wrapper.vm.typing).toBe(true);
    expect(wrapper.vm.typingInstant).toBe(true);
    expect(actionsShown(wrapper)).toBe(false);

    document.addEventListener('keydown', reached);

    try {
      const escape = keydown(field, 'Escape');

      await flushPromises();
      expect(field.element.value).toBe('uplink');
      expect(wrapper.vm.typing).toBe(false);
      expect(escape.defaultPrevented).toBe(true);
      expect(reached).not.toHaveBeenCalled();

      // With nothing typed, Escape is the Inspector's own, as before.
      keydown(field, 'Escape');
      expect(reached).toHaveBeenCalledTimes(1);
    } finally {
      document.removeEventListener('keydown', reached);
    }

    // Text typed in a field that waits for Apply brings up Apply.
    const named = await changed(doc, sw, {});
    const name = fieldAt(named.wrapper, 'name');

    name.element.focus();
    await type(name, 'eth9');
    expect(named.wrapper.vm.typingInstant).toBe(false);
    expect(actionsShown(named.wrapper)).toBe(true);
  });
});

// The form loads a changed element again only while it holds nothing of the
// user's. The document's watch sees each change made elsewhere.
describe('a document change while the form holds the user’s work', () => {
  async function typing() {
    const { doc, alpha } = sampleDocument();
    const opened = await openInspector(doc, alpha, () => {});
    const description = fieldAt(opened.wrapper, 'spec.general.description');

    return { ...opened, alpha, description, resets: opened.wrapper.vm.resets };
  }

  // Commits a change made elsewhere, and lets the Inspector see it.
  async function changeElsewhere({ store }, change, label) {
    store.commit(change(store.doc), label);
    await flushPromises();
  }

  // How often the form loaded the element's data (see reset), which no
  // element shows.
  const resetsOf = ({ wrapper }) => wrapper.vm.resets;
  const iconName = ({ wrapper }) =>
    wrapper.get('[data-testid="inspector-icon-name"]').text();

  test('text being typed is kept when a layout moves the node, and applying records it', async () => {
    const opened = await typing();
    const { wrapper, store, settle, spec, alpha, resets, description } = opened;

    // A field holds text it has not committed.
    description.element.focus();
    await type(description, 'Typed');
    await changeElsewhere(
      opened,
      (doc) => moveNodes(doc, [{ id: alpha.id, position: { x: 480, y: 320 } }]),
      'Applied ELK layered layout',
    );

    // The form was not loaded again, so the field keeps its text.
    expect(resetsOf(opened)).toBe(resets);
    expect(wrapper.vm.typing).toBe(true);
    expect(description.element.value).toBe('Typed');

    // The field commits its text as focus leaves it.
    await description.trigger('change');
    description.element.blur();
    await flushPromises();
    expect(wrapper.vm.typing).toBe(false);

    expect(settle()).toBe('');
    expect(spec().general.description).toBe('Typed');
    expect(findNode(store.doc, alpha.id).position).toEqual({ x: 480, y: 320 });
    expect(store.history.undoLabel()).toBe('Applied changes to Device alpha');
    store.undo();
    expect(spec().general?.description).not.toBe('Typed');
    expect(findNode(store.doc, alpha.id).position).toEqual({ x: 480, y: 320 });
  });

  test('a field changed elsewhere shows in the form, and applying keeps it', async () => {
    const opened = await typing();
    const { wrapper, store, settle, spec, alpha, resets, description } = opened;

    description.element.focus();
    await type(description, 'Typed');
    await changeElsewhere(
      opened,
      (doc) => updateNode(doc, alpha.id, { device: { iconKey: 'router' } }),
      'Changed the icon of Device alpha to Router',
    );

    expect(resetsOf(opened)).toBe(resets);
    expect(iconName(opened)).toBe('Router');
    expect(formData(wrapper).iconKey).toBe('router');
    expect(wrapper.vm.dirty).toBe(false);

    await description.trigger('change');

    expect(settle()).toBe('');
    expect(spec().general.description).toBe('Typed');
    expect(findNode(store.doc, alpha.id).device.iconKey).toBe('router');
  });

  // Text that commits to no change (Memory's default with a space) still
  // brought up Apply, which then holds focus.
  test('focus on Apply or Cancel keeps the working copy too', async () => {
    const opened = await typing();
    const { wrapper, alpha } = opened;
    const memory = fieldAt(wrapper, 'spec.hardware.memory');

    memory.element.focus();
    await type(memory, `${memory.element.value} `);
    expect(actionsShown(wrapper)).toBe(true);

    const apply = wrapper.get('[data-testid="inspector-apply"]');

    apply.element.focus();
    await flushPromises();
    expect(wrapper.vm.dirty).toBe(false);

    const resets = resetsOf(opened);

    await changeElsewhere(
      opened,
      (doc) => updateNode(doc, alpha.id, { device: { iconKey: 'router' } }),
      'Changed the icon of Device alpha to Router',
    );

    expect(resetsOf(opened)).toBe(resets);
    expect(wrapper.vm.held).toBe(true);
    expect(actionsShown(wrapper)).toBe(true);
    expect(document.activeElement).toBe(apply.element);
    expect(iconName(opened)).toBe('Router');
  });

  // Enter applies with focus still in the field. The form shows the value
  // as the document took it (a VLAN takes its network's name).
  test('a value Apply commits shows as the document took it, with focus still in its field', async () => {
    const { doc, bravo } = sampleDocument();
    const { wrapper, store, spec } = await openInspector(doc, bravo, () => {});
    const path = 'spec.network.interfaces.0.vlan';
    const field = fieldAt(wrapper, path);
    const vlan = () => formData(wrapper).spec.network.interfaces[0].vlan;

    field.element.focus();
    await type(field, 'exp');
    expect(actionsShown(wrapper)).toBe(true);
    await submitWithEnter(wrapper, field);

    expect(store.history.undoLabel()).toBe(
      'Updated device bravo and connected eth0 to network EXP',
    );
    expect(spec().network.interfaces[0].vlan).toBe('EXP');
    // The document change has reached the form, with focus in the field.
    expect(vlan()).toBe('EXP');
    expect(fieldAt(wrapper, path).element.value).toBe('EXP');
    expect(document.activeElement).toBe(fieldAt(wrapper, path).element);
    expect(actionsShown(wrapper)).toBe(false);

    // Undo takes the edit back, VLAN and connection.
    store.undo();

    expect(spec().network.interfaces[0].vlan ?? '').toBe('');
  });

  // Save now, and leaving or reading the diagram, apply the edits too.
  test('a value a save applies shows as the document took it too', async () => {
    for (const save of ['settle', 'saveUnapplied']) {
      const { doc, bravo } = sampleDocument();
      const opened = await openInspector(doc, bravo, () => {});
      const { wrapper, spec } = opened;
      const path = 'spec.network.interfaces.0.vlan';
      const field = fieldAt(wrapper, path);

      // The field commits as a save does first, with focus still in it.
      field.element.focus();
      await type(field, 'exp');
      await field.trigger('change');
      opened[save]();
      await flushPromises();

      expect(spec().network.interfaces[0].vlan, save).toBe('EXP');
      expect(formData(wrapper).spec.network.interfaces[0].vlan, save).toBe(
        'EXP',
      );
      expect(fieldAt(wrapper, path).element.value, save).toBe('EXP');
      expect(actionsShown(wrapper), save).toBe(false);
      wrapper.unmount();
    }
  });

  // A conflict met by an autosave can start to resolve before Apply is used.
  test('edits that Apply cannot commit stay in the form, with Apply', async () => {
    const { doc, alpha } = sampleDocument();
    const { wrapper, store, spec } = await openInspector(doc, alpha, (data) => {
      data.spec.general.description = 'Edited';
    });
    const apply = async () => {
      await wrapper.get('[data-testid="inspector-apply"]').trigger('click');
      await flushPromises();
    };

    store.resolvingConflict = true;
    await apply();
    expect(spec().general.description).not.toBe('Edited');
    expect(actionsShown(wrapper)).toBe(true);

    store.resolvingConflict = false;
    await apply();
    expect(spec().general.description).toBe('Edited');
    expect(actionsShown(wrapper)).toBe(false);
  });

  test('with nothing of the user’s in it, the form loads the element again', async () => {
    const opened = await typing();
    const { alpha, resets } = opened;

    await changeElsewhere(
      opened,
      (doc) => updateNode(doc, alpha.id, { device: { iconKey: 'router' } }),
      'Changed the icon of Device alpha to Router',
    );

    expect(resetsOf(opened)).toBe(resets + 1);
    expect(iconName(opened)).toBe('Router');
  });
});

// Position X and Y are text read as numbers.
describe('the Position fields', () => {
  test('take a number with spaces around it, and ArrowUp and ArrowDown step to the next whole pixel', async () => {
    const { doc, alpha } = sampleDocument();
    const { wrapper, store } = await openInspector(doc, alpha, () => {});
    const x = wrapper.get('#inspector-position-x');
    const y = wrapper.get('#inspector-position-y');
    const move = wrapper.get('[data-testid="inspector-move"]');
    const press = async (key, field = x) => {
      const event = keydown(field, key);

      await flushPromises();

      return event;
    };

    await x.setValue(' 3 ');
    await y.setValue('0');
    expect(move.attributes('aria-disabled')).toBe('false');
    expect(x.attributes('aria-valuenow')).toBe('3');

    // Text that is no number is not moved to, nor stepped.
    await x.setValue('3px');
    expect(move.attributes('aria-disabled')).toBe('true');
    expect(x.attributes('aria-valuenow')).toBeUndefined();
    expect((await press('ArrowUp')).defaultPrevented).toBe(false);
    expect(x.element.value).toBe('3px');

    await x.setValue(' 480.5 ');
    await y.setValue('');
    expect((await press('ArrowUp')).defaultPrevented).toBe(true);
    expect(x.element.value).toBe('481');
    expect((await press('ArrowDown')).defaultPrevented).toBe(true);
    await press('ArrowDown');
    expect(x.element.value).toBe('479');
    // An empty field steps from 0.
    await press('ArrowDown', y);
    expect(y.element.value).toBe('-1');

    // Move takes the node to the whole pixels typed.
    await x.setValue(' 3 ');
    await y.setValue('0');
    await move.trigger('click');
    expect(findNode(store.doc, alpha.id).position).toEqual({ x: 3, y: 0 });
  });
});

// Unapplied edits when another element is selected: applied where they were
// made, or discarded with a word about why.
describe('selecting another element with unapplied edits', () => {
  // The Inspector on alpha with `edit` made to its data, after `prepare`.
  async function leave(edit, prepare) {
    const { doc, alpha, bravo } = sampleDocument();
    const { store, spec } = await openInspector(doc, alpha, edit, prepare);
    const steps = store.history.entries.length;
    const announce = vi.spyOn(store, 'announce');

    return {
      store,
      alpha,
      spec,
      select: async () => {
        store.select({ nodes: [bravo.id] });
        await flushPromises();
      },
      said: () => announce.mock.calls.map(([message]) => message),
      added: () => store.history.entries.length - steps,
    };
  }

  test('edits with errors are discarded, and the message counts their fields', async () => {
    const one = await leave((data) => {
      data.spec.network.interfaces[0].mac = 'zz';
    });

    await one.select();
    expect(one.said()).toEqual([
      'Discarded unapplied changes to Device alpha: a field has errors.',
    ]);

    const two = await leave((data) => {
      data.spec.network.interfaces[0].mac = 'zz';
      data.spec.hardware.vcpus = 0;
    });

    await two.select();
    expect(two.said()).toEqual([
      'Discarded unapplied changes to Device alpha: fields have errors.',
    ]);
    expect(two.added()).toBe(0);
  });

  test('edits made after an undo are discarded, so Redo still works', async () => {
    const opened = await leave(
      (data) => {
        data.spec.general.description = 'Edited';
      },
      (store) => {
        const [node] = store.doc.nodes;

        store.moveNodes([{ id: node.id, position: { x: 9, y: 9 } }]);
        store.undo();
        store.select({ nodes: [store.doc.nodes[1].id] });
      },
    );

    await opened.select();
    expect(opened.said()).toEqual([
      'Discarded unapplied changes to Device alpha.',
    ]);
    expect(opened.spec().general.description).not.toBe('Edited');
    expect(opened.store.history.canRedo()).toBe(true);
  });

  test('edits to an element deleted with them go with it', async () => {
    const opened = await leave((data) => {
      data.spec.general.description = 'Edited';
    });

    opened.store.remove({ nodes: [opened.alpha.id], edges: [] });
    await flushPromises();
    expect(opened.added()).toBe(1);
    expect(opened.said()).toHaveLength(1);
    expect(opened.said()[0]).not.toContain('unapplied');
  });
});
