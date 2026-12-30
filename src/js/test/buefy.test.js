// installBuefy registers only the Buefy components in use, so every b-* tag is
// checked, rendered or not: prod leaves an unknown one blank (dev only warns).
import { readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { createApp } from 'vue';
import { babelParse, parse } from 'vue/compiler-sfc';
import { flushPromises } from '@vue/test-utils';
import { expect, test, vi } from 'vitest';

import { installBuefy } from '@/utils/buefy.js';

import { dialogs, mountComponent, textOf } from './helpers/mount.js';

const SRC = join(import.meta.dirname, '..', 'src');

const vueFiles = (dir) =>
  readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return vueFiles(path);
    return entry.name.endsWith('.vue') ? [path] : [];
  });

const pascal = (tag) =>
  tag.replace(/(?:^|-)([a-z])/g, (_, c) => c.toUpperCase());

// the component names of the b-* elements in a template
function buefyTags(node, tags = new Set()) {
  const ELEMENT = 1;
  if (node.type == ELEMENT && node.tag.startsWith('b-')) {
    tags.add(pascal(node.tag));
  }
  for (const child of node.children ?? []) buefyTags(child, tags);
  return tags;
}

// the component names a script imports from buefy
const buefyImports = (script) =>
  babelParse(script?.content ?? '', { sourceType: 'module' })
    .program.body.filter(
      (node) =>
        node.type == 'ImportDeclaration' && node.source.value == 'buefy',
    )
    .flatMap((node) => node.specifiers.map((s) => s.local.name));

// the components installBuefy registers for every view
const app = createApp({});
installBuefy(app);
const GLOBAL = new Set(Object.keys(app._context.components));

const FILES = vueFiles(SRC);

// the b-* components a view uses that are neither registered nor imported
function unregistered(file) {
  const { descriptor } = parse(readFileSync(file, 'utf8'), { filename: file });
  if (!descriptor.template) return [];
  const local = new Set(
    buefyImports(descriptor.script ?? descriptor.scriptSetup),
  );
  return [...buefyTags(descriptor.template.ast)].filter(
    (name) => !GLOBAL.has(name) && !local.has(name),
  );
}

test('finds the views and the b-* tags in their templates', () => {
  expect(FILES.length).toBeGreaterThan(0);
  const disks = FILES.find(
    (f) => relative(SRC, f) == join('views', 'Disks.vue'),
  );
  const { descriptor } = parse(readFileSync(disks, 'utf8'));
  expect([...buefyTags(descriptor.template.ast)]).toContain('BTable');
});

test('every view uses only b-* tags that are registered or imported', () => {
  const missing = Object.fromEntries(
    FILES.map((file) => [relative(SRC, file), unregistered(file)]).filter(
      ([, tags]) => tags.length > 0,
    ),
  );
  expect(missing).toEqual({});
});

test('names the modal close button Close', async () => {
  const modal = await mountComponent({
    template: '<b-modal :model-value="true"><p>x</p></b-modal>',
  });
  const close = modal.findAll('button.modal-close');
  expect(close.map((b) => b.attributes('aria-label'))).toEqual(['Close']);
});

// Main bug: clicks on the State of Health layout buttons left each tooltip
// open after the pointer had left.
test('keeps a delayed tooltip closed once the pointer leaves after a click', async () => {
  vi.useFakeTimers();
  try {
    const wrapper = await mountComponent({
      template:
        '<b-tooltip label="Tip" :delay="300"><button>b</button></b-tooltip>',
    });
    const trigger = wrapper.find('.tooltip-trigger');
    const content = wrapper.find('.tooltip-content');
    const shown = () => content.element.style.display !== 'none';
    await trigger.trigger('mouseenter');
    await wrapper.find('button').trigger('focus');
    await trigger.trigger('mouseleave');
    await vi.advanceTimersByTimeAsync(1000);
    expect(shown()).toBe(false);
    await trigger.trigger('mouseenter');
    await vi.advanceTimersByTimeAsync(1000);
    expect(shown()).toBe(true);
  } finally {
    vi.useRealTimers();
  }
});

test('keeps a delayed tooltip closed after an Escape in the delay of its next opening', async () => {
  vi.useFakeTimers();
  try {
    const wrapper = await mountComponent(
      {
        template:
          '<b-tooltip label="Tip" :delay="500"><button>b</button></b-tooltip>',
      },
      { attachTo: document.body },
    );
    await wrapper.find('.tooltip-trigger').trigger('mouseenter');
    await vi.advanceTimersByTimeAsync(500);
    expect(tipShown(wrapper)).toBe(true);
    const button = wrapper.find('button').element;
    button.focus();
    await pressEscape(button);
    expect(tipShown(wrapper)).toBe(false);
    await vi.advanceTimersByTimeAsync(500);
    expect(tipShown(wrapper)).toBe(false);
  } finally {
    vi.useRealTimers();
  }
});

// Presses Escape on `el` as a user does, and gives the events of the press
// that reached the document (none when the press was stopped).
async function pressEscape(el) {
  const reached = [];
  const note = (event) => reached.push(event.type);
  document.addEventListener('keydown', note);
  document.addEventListener('keyup', note);
  try {
    for (const type of ['keydown', 'keyup']) {
      el.dispatchEvent(
        new KeyboardEvent(type, {
          key: 'Escape',
          bubbles: true,
          cancelable: true,
        }),
      );
      await flushPromises();
    }
  } finally {
    document.removeEventListener('keydown', note);
    document.removeEventListener('keyup', note);
  }
  return reached;
}

// whether the tooltip of this BTooltip wrapper shows
const tipShown = (tip) =>
  tip.find('.tooltip-content').element.style.display !== 'none';

test('closes a tooltip opened by focus on Escape, and keeps the focus on its control', async () => {
  const wrapper = await mountComponent(
    { template: '<b-tooltip label="Tip"><button>b</button></b-tooltip>' },
    { attachTo: document.body },
  );
  const button = wrapper.find('button').element;
  button.focus();
  await flushPromises();
  expect(tipShown(wrapper)).toBe(true);
  expect(await pressEscape(button)).toEqual([]);
  expect(tipShown(wrapper)).toBe(false);
  expect(document.activeElement).toBe(button);
});

test('closes a tooltip opened by hover on Escape, with the focus elsewhere', async () => {
  const wrapper = await mountComponent(
    {
      template: `<div>
        <input class="field" />
        <b-tooltip label="Tip"><span>hover me</span></b-tooltip>
      </div>`,
    },
    { attachTo: document.body },
  );
  const field = wrapper.find('.field').element;
  const tip = wrapper.findComponent({ name: 'BTooltip' });
  field.focus();
  await tip.find('.tooltip-trigger').trigger('mouseenter');
  expect(tipShown(tip)).toBe(true);
  expect(await pressEscape(field)).toEqual([]);
  expect(tipShown(tip)).toBe(false);
  expect(document.activeElement).toBe(field);
});

test('stops only the Escape that closes a tooltip: the next one closes the modal around it', async () => {
  const wrapper = await mountComponent(
    {
      template: `<b-modal :model-value="on" @update:model-value="(v) => (on = v)">
        <b-tooltip label="Tip"><button class="tipped">b</button></b-tooltip>
      </b-modal>`,
      data: () => ({ on: true }),
    },
    { attachTo: document.body },
  );
  const button = wrapper.find('.tipped').element;
  button.focus();
  await flushPromises();
  const tip = wrapper.findComponent({ name: 'BTooltip' });
  expect(tipShown(tip)).toBe(true);
  expect(await pressEscape(button)).toEqual([]);
  expect([tipShown(tip), wrapper.vm.on]).toEqual([false, true]);
  expect(document.activeElement).toBe(button);
  expect(await pressEscape(button)).toEqual(['keydown', 'keyup']);
  expect(wrapper.vm.on).toBe(false);
});

test('keeps a tooltip shown always, or kept open by its autoClose, on Escape', async () => {
  const wrapper = await mountComponent(
    {
      template: `<div>
        <b-tooltip label="Always" always><span>a</span></b-tooltip>
        <b-tooltip label="Kept" :auto-close="['outside']">
          <button class="kept">k</button>
        </b-tooltip>
        <b-tooltip label="Tip"><button class="tipped">b</button></b-tooltip>
      </div>`,
    },
    { attachTo: document.body },
  );
  const [always, kept, tipped] = wrapper.findAllComponents({
    name: 'BTooltip',
  });
  wrapper.find('.kept').element.focus();
  const button = wrapper.find('.tipped').element;
  button.focus();
  await flushPromises();
  expect([always, kept, tipped].map(tipShown)).toEqual([true, true, true]);
  expect(await pressEscape(button)).toEqual([]);
  expect([always, kept, tipped].map(tipShown)).toEqual([true, true, false]);
  expect(await pressEscape(button)).toEqual(['keydown', 'keyup']);
  expect([always, kept, tipped].map(tipShown)).toEqual([true, true, false]);
});

test('listens for Escape on the window only while a tooltip is open', async () => {
  const add = vi.spyOn(window, 'addEventListener');
  const remove = vi.spyOn(window, 'removeEventListener');
  const escapeListeners = () =>
    add.mock.calls.filter(([type]) => type === 'keydown').length -
    remove.mock.calls.filter(([type]) => type === 'keydown').length;
  try {
    const wrapper = await mountComponent(
      {
        template: `<div>
          <b-tooltip label="One"><span class="one">1</span></b-tooltip>
          <b-tooltip label="Two"><span class="two">2</span></b-tooltip>
        </div>`,
      },
      { attachTo: document.body },
    );
    const [one, two] = wrapper
      .findAllComponents({ name: 'BTooltip' })
      .map((tip) => tip.find('.tooltip-trigger'));
    expect(escapeListeners()).toBe(0);
    await one.trigger('mouseenter');
    await two.trigger('mouseenter');
    expect(escapeListeners()).toBe(1);
    await one.trigger('mouseleave');
    expect(escapeListeners()).toBe(1);
    await two.trigger('mouseleave');
    expect(escapeListeners()).toBe(0);
    await one.trigger('mouseenter');
    expect(escapeListeners()).toBe(1);
    wrapper.unmount();
    expect(escapeListeners()).toBe(0);
  } finally {
    add.mockRestore();
    remove.mockRestore();
  }
});

// Dispatches one key event on `el`, and gives the event and whether it reached
// the document.
async function key(el, type, init = {}) {
  let reached = false;
  const note = () => (reached = true);
  document.addEventListener(type, note);
  const event = new KeyboardEvent(type, {
    key: 'Escape',
    bubbles: true,
    cancelable: true,
    ...init,
  });
  try {
    el.dispatchEvent(event);
    await flushPromises();
  } finally {
    document.removeEventListener(type, note);
  }
  return { event, reached };
}

// a focused control with an open tooltip
async function focusedTip() {
  const wrapper = await mountComponent(
    { template: '<b-tooltip label="Tip"><button>b</button></b-tooltip>' },
    { attachTo: document.body },
  );
  const button = wrapper.find('button').element;
  button.focus();
  await flushPromises();
  expect(tipShown(wrapper)).toBe(true);
  return { wrapper, button };
}

test('stops a held Escape while the keyup of the one that closed a tooltip is due', async () => {
  const { wrapper, button } = await focusedTip();
  expect((await key(button, 'keydown')).reached).toBe(false);
  expect(tipShown(wrapper)).toBe(false);
  const held = await key(button, 'keydown', { repeat: true });
  expect([held.reached, held.event.defaultPrevented]).toEqual([false, true]);
  expect((await key(button, 'keyup')).reached).toBe(false);
  expect(await pressEscape(button)).toEqual(['keydown', 'keyup']);
});

test('keeps a tooltip open on an Escape that ends an IME composition', async () => {
  const { wrapper, button } = await focusedTip();
  const composing = await key(button, 'keydown', { isComposing: true });
  expect([composing.reached, composing.event.defaultPrevented]).toEqual([
    true,
    false,
  ]);
  expect(tipShown(wrapper)).toBe(true);
  expect((await key(button, 'keyup', { isComposing: true })).reached).toBe(
    true,
  );
});

test('prevents the default action only of an Escape that closes a tooltip', async () => {
  const { button } = await focusedTip();
  expect((await key(button, 'keydown')).event.defaultPrevented).toBe(true);
  await key(button, 'keyup');
  expect((await key(button, 'keydown')).event.defaultPrevented).toBe(false);
  await key(button, 'keyup');
});

test('lets an Escape through after another key replaces a keyup that never came', async () => {
  const { wrapper, button } = await focusedTip();
  expect((await key(button, 'keydown')).reached).toBe(false);
  expect(tipShown(wrapper)).toBe(false);
  expect((await key(button, 'keydown', { key: 'a' })).reached).toBe(true);
  expect(await pressEscape(button)).toEqual(['keydown', 'keyup']);
});

test('lets an Escape through when only a tooltip that is not active has the focus', async () => {
  const wrapper = await mountComponent(
    {
      template:
        '<b-tooltip label="Off" :active="false"><button>b</button></b-tooltip>',
    },
    { attachTo: document.body },
  );
  const button = wrapper.find('button').element;
  button.focus();
  await flushPromises();
  const tip = wrapper.findComponent({ name: 'BTooltip' });
  expect([tip.vm.isActive, tipShown(tip)]).toEqual([true, false]);
  expect(await pressEscape(button)).toEqual(['keydown', 'keyup']);
});

test.each([
  ['a VM console', 'vnc-console'],
  ['a terminal', 'xterm'],
  ['the config editor', 'ace_editor'],
])(
  'closes a tooltip on an Escape typed into %s, which still gets the key',
  async (_, name) => {
    const wrapper = await mountComponent(
      {
        template: `<div>
        <div class="${name}" tabindex="0"><canvas class="screen" /></div>
        <b-tooltip label="Tip"><span>hover me</span></b-tooltip>
      </div>`,
      },
      { attachTo: document.body },
    );
    const screen = wrapper.find('.screen').element;
    wrapper.find(`.${name}`).element.focus();
    const tip = wrapper.findComponent({ name: 'BTooltip' });
    await tip.find('.tooltip-trigger').trigger('mouseenter');
    expect(tipShown(tip)).toBe(true);
    const down = await key(screen, 'keydown');
    expect([down.reached, down.event.defaultPrevented]).toEqual([true, false]);
    expect(tipShown(tip)).toBe(false);
    expect((await key(screen, 'keyup')).reached).toBe(true);
  },
);

test('gives a confirm dialog the alertdialog role, as a modal', async () => {
  const wrapper = await mountComponent({ template: '<p>x</p>' });
  wrapper.vm.$buefy.dialog.confirm({ message: 'Sure?' });
  await flushPromises();
  const [dialog] = dialogs();
  expect(['role', 'aria-modal'].map((a) => dialog.getAttribute(a))).toEqual([
    'alertdialog',
    'true',
  ]);
});

test('gives a modal the dialog role, as a modal', async () => {
  const modal = await mountComponent({
    template: '<b-modal :model-value="true"><p>x</p></b-modal>',
  });
  const root = modal.find('.modal');
  expect(['role', 'aria-modal'].map((a) => root.attributes(a))).toEqual([
    'dialog',
    'true',
  ]);
});

test('sorts a table from the keyboard and says how it is sorted', async () => {
  const table = await mountComponent({
    template: `<b-table :data="[{ n: 2 }, { n: 1 }]">
      <b-table-column field="n" label="N" sortable v-slot="p">{{ p.row.n }}</b-table-column>
      <b-table-column field="m" label="M" v-slot="p">{{ p.row.n }}</b-table-column>
    </b-table>`,
  });
  const [n, m] = table.findAll('th');
  const values = () => table.findAll('tbody td:first-child').map(textOf);
  expect([n.attributes('tabindex'), m.attributes('tabindex')]).toEqual([
    '0',
    undefined,
  ]);
  expect(n.attributes('aria-sort')).toBe('none');
  await n.trigger('keydown', { key: 'Enter' });
  expect([n.attributes('aria-sort'), values()]).toEqual([
    'ascending',
    ['1', '2'],
  ]);
  await n.trigger('keydown', { key: ' ' });
  expect([n.attributes('aria-sort'), values()]).toEqual([
    'descending',
    ['2', '1'],
  ]);
  expect(table.find('.table-mobile-sort').exists()).toBe(false);
});

test.each([
  [
    'modal',
    '<b-modal ref="overlay" :model-value="on" @update:model-value="(v) => (on = v)"><p>x</p></b-modal>',
    (vm, on) => (vm.on = on),
  ],
  [
    'dropdown',
    '<b-dropdown ref="overlay"><template #trigger><span /></template></b-dropdown>',
    // Buefy opens a dropdown after a timeout
    (vm) => {
      vm.$refs.overlay.toggle();
      return new Promise((done) => setTimeout(done));
    },
  ],
])('returns focus to its opener when a %s closes', async (_, inner, set) => {
  const wrapper = await mountComponent(
    {
      template: `<div><button class="opener">open</button>${inner}</div>`,
      data: () => ({ on: false }),
    },
    { attachTo: document.body },
  );
  const opener = wrapper.find('.opener').element;
  opener.focus();
  await set(wrapper.vm, true);
  await flushPromises();
  document.activeElement.blur();
  await set(wrapper.vm, false);
  await flushPromises();
  expect(document.activeElement).toBe(opener);
});

// a modal card with a title, opened and closed by its button and Done
const TITLED_MODAL = {
  template: `<div>
    <button class="opener" @click="on = true">open</button>
    <b-modal :model-value="on" @update:model-value="(v) => (on = v)" has-modal-card>
      <div class="modal-card">
        <header class="modal-card-head">
          <h2 v-if="title" class="modal-card-title">{{ title }}</h2>
        </header>
        <section class="modal-card-body">
          <button class="done" @click="on = false">Done</button>
        </section>
      </div>
    </b-modal>
  </div>`,
  data: () => ({ on: false, title: 'Edit thing' }),
};

async function openTitledModal() {
  const wrapper = await mountComponent(TITLED_MODAL, {
    attachTo: document.body,
  });
  const opener = wrapper.find('.opener');
  opener.element.focus();
  await opener.trigger('click');
  await flushPromises();
  return wrapper;
}

// the text of what names a modal or dialog through aria-labelledby
const nameOf = (el) =>
  el
    .getAttribute('aria-labelledby')
    ?.split(/\s+/)
    .map((id) => textOf(document.getElementById(id)))
    .join(' ');

test('names a modal with its title as it opens', async () => {
  const wrapper = await openTitledModal();
  expect(nameOf(wrapper.find('.modal').element)).toBe('Edit thing');
});

test('names a modal open from the start with its title', async () => {
  const wrapper = await mountComponent(TITLED_MODAL, {
    data: { on: true, title: 'Edit thing' },
    attachTo: document.body,
  });
  await flushPromises();
  expect(nameOf(wrapper.find('.modal').element)).toBe('Edit thing');
});

test('names a modal again when it opens with a new title', async () => {
  const wrapper = await openTitledModal();
  await wrapper.find('.done').trigger('click');
  wrapper.vm.title = null;
  await flushPromises();
  wrapper.vm.title = 'Rename thing';
  await wrapper.find('.opener').trigger('click');
  await flushPromises();
  expect(nameOf(wrapper.find('.modal').element)).toBe('Rename thing');
});

test('keeps the name a modal is given', async () => {
  const wrapper = await mountComponent({
    template: `<div>
      <b-modal :model-value="true" aria-label="Own name" has-modal-card>
        <div class="modal-card"><p class="modal-card-title">Title</p></div>
      </b-modal>
    </div>`,
  });
  await flushPromises();
  const modal = wrapper.find('.modal');
  expect(modal.attributes('aria-label')).toBe('Own name');
  expect(modal.attributes('aria-labelledby')).toBeUndefined();
});

test.each([
  ['its title', { title: 'Delete?', message: 'Delete it?' }, 'Delete?'],
  [
    'its message with no title',
    { message: 'Rename the disk?' },
    'Rename the disk?',
  ],
])('names a dialog with %s', async (_, options, name) => {
  const wrapper = await mountComponent({ template: '<p>x</p>' });
  wrapper.vm.$buefy.dialog.prompt(options);
  await flushPromises();
  const [dialog] = dialogs();
  expect(nameOf(dialog)).toBe(name);
});

test('returns focus to its opener when a modal closes on Escape', async () => {
  const wrapper = await openTitledModal();
  wrapper.find('.done').element.focus();
  document.dispatchEvent(new KeyboardEvent('keyup', { key: 'Escape' }));
  await flushPromises();
  expect(wrapper.vm.on).toBe(false);
  expect(document.activeElement).toBe(wrapper.find('.opener').element);
});

test('does not sort a table on other keys', async () => {
  const table = await mountComponent({
    template: `<b-table :data="[{ n: 2 }, { n: 1 }, { n: 3 }]">
      <b-table-column field="n" label="N" sortable v-slot="p">{{ p.row.n }}</b-table-column>
    </b-table>`,
  });
  const [n] = table.findAll('th');
  await n.trigger('keydown', { key: 'a' });
  expect(table.findAll('tbody td').map(textOf)).toEqual(['2', '1', '3']);
  expect(n.attributes('aria-sort')).toBe('none');
});
