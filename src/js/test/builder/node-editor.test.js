// @vitest-environment happy-dom
// The Node Editor host (nodeEditor.js) and its dialog (NodeEditorDialog.vue),
// including the status region that records the store's announcements.

import { afterEach, describe, expect, test, vi } from 'vitest';
import { createSSRApp, h } from 'vue';
import { renderToString } from 'vue/server-renderer';
import { createPinia, setActivePinia } from 'pinia';
import { flushPromises, mount } from '@vue/test-utils';

import NodeEditorDialog from '@/components/builder/dialogs/NodeEditorDialog.vue';
import { applyFormData, inspectorTarget } from '@/builder/adapters/forms.js';
import { unsaidPart } from '@/builder/announce.js';
import { addNode, findNode } from '@/builder/model.js';
import { nodeEditorHost } from '@/builder/nodeEditor.js';
import { useBuilderStore } from '@/builder/store.js';

import { sampleDocument, tags, textOf } from './fixtures.js';

// A Builder store on the sample diagram.
function sampleStore() {
  const pinia = createPinia();

  setActivePinia(pinia);

  const store = useBuilderStore(pinia);
  const sample = sampleDocument();

  // The draft as loaded, so an undo goes back to it.
  store.commit(sample.doc, '');

  return { pinia, store, ...sample };
}

// Renders the dialog for the node nodeId picks. prepare changes the store
// first, and what it returns joins the sample's nodes.
async function renderDialog(nodeId, prepare = () => ({})) {
  const { pinia, store, ...sample } = sampleStore();
  const nodes = { ...sample, ...prepare(store, sample) };

  const app = createSSRApp({
    render: () => h(NodeEditorDialog, { nodeId: nodeId(nodes) }),
  });

  app.use(pinia);

  return { html: await renderToString(app), store };
}

describe('the Node Editor’s host', () => {
  test('reads the store, and keeps the node it opened for', () => {
    const { store, alpha, bravo } = sampleStore();
    const said = [];
    const host = nodeEditorHost(store, alpha.id, {
      announce: (message) => said.push(message),
    });

    expect(host.doc).toBe(store.doc);
    expect(host.schema).toBe(store.schema);
    expect(host.inspectorSelection).toEqual({ type: 'node', id: alpha.id });

    store.select({ nodes: [bravo.id], edges: [] });
    store.readOnly = true;

    expect(host.inspectorSelection).toEqual({ type: 'node', id: alpha.id });
    expect(host.readOnly).toBe(true);

    host.announce('Unapplied changes.');
    expect(said).toEqual(['Unapplied changes.']);
  });

  test('changes the node through the store', () => {
    const { store, bravo } = sampleStore();
    const host = nodeEditorHost(store, bravo.id, { announce: () => {} });
    const names = () =>
      findNode(store.doc, bravo.id).device.interfaces.map(({ name }) => name);

    host.addInterface(bravo.id);
    expect(names()).toEqual(['eth0', 'eth1']);
    expect(host.canRedo).toBe(false);

    host.removeInterface(bravo.id, bravo.device.interfaces[0].id);
    expect(names()).toEqual(['eth1']);

    host.remove({ nodes: [bravo.id], edges: [] });
    expect(findNode(store.doc, bravo.id)).toBeUndefined();

    store.undo();
    expect(host.canRedo).toBe(true);
  });

  test('a commit is one undo step of the store', () => {
    const { store, alpha } = sampleStore();
    const host = nodeEditorHost(store, alpha.id, { announce: () => {} });
    const selection = host.inspectorSelection;
    const data = inspectorTarget(store.doc, selection).data;
    const next = applyFormData(store.doc, selection, {
      ...data,
      hostname: 'alpha-2',
    });

    expect(host.commit(next, 'Applied changes to Device alpha')).toBeTruthy();
    expect(host.doc).toBe(store.doc);
    expect(findNode(store.doc, alpha.id).device.hostname).toBe('alpha-2');
    expect(store.history.undoLabel()).toBe('Applied changes to Device alpha');
    expect(store.announcement).toMatch(/^Applied changes to Device alpha/);

    store.undo();

    expect(findNode(store.doc, alpha.id).device.hostname).toBe('alpha');
  });

  test('the actions that act at once are the store’s', () => {
    const { store, alpha } = sampleStore();
    const host = nodeEditorHost(store, alpha.id, { announce: () => {} });
    const before = findNode(store.doc, alpha.id).device.interfaces?.length;

    host.moveNodes([{ id: alpha.id, position: { x: 40, y: 80 } }]);
    host.setNodeLayer(alpha.id, 2);

    const node = findNode(store.doc, alpha.id);

    expect(node.position).toEqual({ x: 40, y: 80 });
    expect(node.device.layer).toBe(2);
    expect(node.device.interfaces?.length).toBe(before);
    expect(store.history.undoLabel()).toBe(
      'Changed the layer of Device alpha to Layer 2',
    );
  });
});

describe('the Node Editor dialog', () => {
  test('is named for the node, and holds its form, Cancel and Apply', async () => {
    const { html } = await renderDialog(({ alpha }) => alpha.id);
    const [dialog] = tags(html, 'dialog');

    expect(dialog).toContain('aria-labelledby="node-editor-title"');
    expect(html).toMatch(
      /<h2 id="node-editor-title"[^>]*>Edit Device alpha<\/h2>/,
    );
    expect(html).toContain('builder-inspector--editor');
    expect(html).toContain('aria-labelledby="node-editor-title"');
    expect(html).toContain('data-testid="node-editor-cancel"');
    expect(html).toContain('data-testid="node-editor-apply"');
    expect(textOf(html)).toContain('Cancel Apply');
    // Its own status region, which the page's cannot replace in a modal
    // dialog, and its error region, both there from the start.
    expect(html).toMatch(/<p class="builder-visually-hidden" role="status"/);
    expect(html).toContain('id="node-editor-error"');
    // The question it asks before dropping changes is there, not shown.
    expect(html).toContain('Discard changes to this node?');
  });

  // A device's form has Expand all, Collapse all and a table of contents,
  // which the browser fills once the form is drawn.
  test("a device's sections have Expand all, Collapse all and a table of contents", async () => {
    const { html } = await renderDialog(({ alpha }) => alpha.id);
    const [toggle] = tags(html, 'button').filter((tag) =>
      tag.includes('data-testid="node-editor-toc-toggle"'),
    );

    expect(toggle).toContain('aria-controls="node-editor-toc"');
    expect(toggle).toContain('aria-expanded="false"');
    expect(html).toMatch(
      /<nav id="node-editor-toc"[^>]*aria-label="Table of contents"/,
    );
    expect(html).toMatch(
      /data-testid="node-editor-expand-all"[^>]*>\s*Expand all\s*</,
    );
    expect(html).toMatch(
      /data-testid="node-editor-collapse-all"[^>]*>\s*Collapse all\s*</,
    );
    // Before the fields, after the title.
    expect(html.indexOf('node-editor-collapse-all')).toBeLessThan(
      html.indexOf('builder-inspector--editor'),
    );

    const { html: network } = await renderDialog(({ sw }) => sw.id);

    expect(network).not.toContain('node-editor-toc');
    expect(network).not.toContain('node-editor-expand-all');
  });

  // Search fields, left of Expand all, for any node. Its count shows only
  // while it holds a search.
  test('has a search of the fields before Expand all', async () => {
    const { html } = await renderDialog(({ alpha }) => alpha.id);
    const [search] = tags(html, 'input').filter((tag) =>
      tag.includes('data-testid="node-editor-search"'),
    );

    expect(search).toContain('type="search"');
    expect(search).toContain('aria-label="Search fields"');
    expect(search).toContain('placeholder="Field name or path"');
    expect(search).not.toContain('aria-describedby');
    expect(html.indexOf('node-editor-toc-toggle')).toBeLessThan(
      html.indexOf('node-editor-search'),
    );
    expect(html.indexOf('node-editor-search')).toBeLessThan(
      html.indexOf('node-editor-expand-all'),
    );
    expect(html).not.toContain('node-editor-search-results');
    expect(html).not.toContain('is-searching');

    const { html: network } = await renderDialog(({ sw }) => sw.id);

    expect(network).toContain('data-testid="node-editor-search"');
  });

  // The kinds of node the Inspector edits, besides a device, and what the
  // dialog's title calls each.
  const KINDS = [
    { spec: { kind: 'switch' }, title: 'Edit Network EXP' },
    { spec: { kind: 'group', title: 'Rack' }, title: 'Edit Group Rack' },
    { spec: { kind: 'note', text: 'Check the PLCs' }, title: 'Edit Note' },
    { spec: { kind: 'shape', label: 'DMZ' }, title: 'Edit Rectangle DMZ' },
    { spec: { kind: 'icon', label: 'Internet' }, title: 'Edit Icon Internet' },
    {
      spec: {
        kind: 'line',
        label: 'uplink',
        points: [
          { x: 0, y: 0 },
          { x: 80, y: 10 },
        ],
      },
      title: 'Edit Line uplink',
    },
  ];

  test.each(KINDS)(
    'opens for the $spec.kind, named for it, with its form and Apply',
    async ({ spec, title }) => {
      const { html } = await renderDialog(
        ({ sw, added }) => (spec.kind === 'switch' ? sw.id : added.id),
        (store) => {
          if (spec.kind === 'switch') {
            return {};
          }

          const { doc, node } = addNode(store.doc, {
            ...spec,
            position: { x: 400, y: 400 },
          });

          store.commit(doc, '');

          return { added: node };
        },
      );

      expect(html).toContain(`>${title}</h2>`);
      expect(html).toContain('builder-inspector--editor');
      expect(html).toContain('<form');
      expect(html).toContain('data-testid="node-editor-apply"');
      expect(html).not.toContain('data-testid="node-editor-gone"');
    },
  );

  test('a read-only draft opens it read only, with Close only', async () => {
    const { html } = await renderDialog(
      ({ alpha }) => alpha.id,
      (store) => {
        store.readOnly = true;
      },
    );

    expect(html).toContain('>Device alpha</h2>');
    expect(html).not.toContain('data-testid="node-editor-apply"');
    expect(textOf(tags(html, 'button').join(''))).not.toContain('Apply');
    expect(html).toMatch(/data-testid="node-editor-cancel"[^>]*>\s*Close\s*</);
  });

  test('a device of an included topology opens read only, as the Inspector’s lock says', async () => {
    const { html } = await renderDialog(
      ({ alpha }) => alpha.id,
      (store, { alpha }) => {
        const doc = JSON.parse(JSON.stringify(store.doc));

        findNode(doc, alpha.id).device.includedFrom = 'plant-base';
        store.commit(doc, '');

        return {};
      },
    );

    expect(html).toContain('>Device alpha</h2>');
    expect(html).not.toContain('data-testid="node-editor-apply"');
    expect(html).toMatch(/data-testid="node-editor-cancel"[^>]*>\s*Close\s*</);
    expect(html).toMatch(
      /id="node-editor-included-note"[^>]*>\s*This device comes from included topology plant-base,/,
    );
  });

  test('a node that is gone says so', async () => {
    const { html } = await renderDialog(() => 'no-such-node');

    expect(html).toContain('data-testid="node-editor-gone"');
    expect(html).not.toContain('builder-inspector--editor');
    expect(html).not.toContain('data-testid="node-editor-apply"');
  });
});

describe('the mounted Node Editor', () => {
  test('says and records what the store announces, but not save states', async () => {
    const { pinia, store, alpha } = sampleStore();

    const wrapper = mount(NodeEditorDialog, {
      attachTo: document.body,
      props: { nodeId: alpha.id },
      global: { plugins: [pinia] },
    });

    await flushPromises();

    store.announce('Moved alpha');
    const moved = { text: 'Moved alpha', seq: store.announcementSeq };

    await flushPromises();

    expect(wrapper.get('[data-testid="node-editor-status"]').text()).toBe(
      'Moved alpha',
    );
    expect(unsaidPart(moved, store.dialogSaid)).toBe('');

    store.announce('All changes saved.', { slot: 'save' });
    const saved = { text: 'All changes saved.', seq: store.announcementSeq };

    await flushPromises();

    expect(wrapper.get('[data-testid="node-editor-status"]').text()).toBe(
      'Moved alpha',
    );
    expect(unsaidPart(saved, store.dialogSaid)).toBe(saved.text);
  });
});

describe('leaving and applying the Node Editor', () => {
  // Opens the dialog in the page on the node that nodeId picks, after
  // prepare changed the store.
  async function open({
    nodeId = ({ alpha }) => alpha.id,
    prepare = () => {},
  } = {}) {
    const { pinia, ...sample } = sampleStore();

    prepare(sample.store, sample);

    const wrapper = mount(NodeEditorDialog, {
      attachTo: document.body,
      props: { nodeId: nodeId(sample) },
      global: { plugins: [pinia] },
    });
    const by = (testid) => wrapper.find(`[data-testid="${testid}"]`);

    await flushPromises();

    return {
      ...sample,
      wrapper,
      by,
      hostname: wrapper.find('[id="#/properties/hostname-input"]'),
      async click(testid, { focus = true } = {}) {
        if (focus) {
          by(testid).element.focus();
        }

        by(testid).element.click();
        await flushPromises();
      },
      hostnameInDocument: () =>
        findNode(sample.store.doc, sample.alpha.id).device.hostname,
    };
  }

  // Types without the change event, as before focus leaves the field.
  function type(field, text) {
    field.element.focus();
    field.element.value = text;
    field.element.dispatchEvent(new Event('input', { bubbles: true }));
  }

  const focused = () => document.activeElement;
  // The table of contents and the search read the form on the next frame.
  const nextFrames = async () => {
    await new Promise((resolve) => setTimeout(resolve, 40));
    await flushPromises();
  };

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  test('Escape on the question keeps editing, with focus back on the field, or on the first one', async () => {
    const { wrapper, by, click, hostname } = await open();
    const dialog = wrapper.get('dialog');
    const description = wrapper.get('[id="#/properties/description-input"]');

    type(description, 'Main PLC');
    await dialog.trigger('keydown', { key: 'Escape' });
    await flushPromises();
    expect(focused()).toBe(by('node-editor-keep').element);

    await dialog.trigger('keydown', { key: 'Escape' });
    await flushPromises();
    expect(focused()).toBe(description.element);

    // Asked from Cancel, which the question replaced.
    await click('node-editor-cancel');
    await click('node-editor-keep');
    expect(focused()).toBe(hostname.element);
    expect(description.element.value).toBe('Main PLC');
    expect(wrapper.emitted('close')).toBeUndefined();
  });

  test('Apply takes the text of the field being typed in', async () => {
    const { wrapper, click, hostname, hostnameInDocument } = await open();

    type(hostname, 'plc-07');
    // Safari does not move focus to a button that is clicked.
    await click('node-editor-apply', { focus: false });

    expect(hostnameInDocument()).toBe('plc-07');
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  test('Apply with an error ends the search and moves focus to the list of errors', async () => {
    const { wrapper, by, click, hostname, hostnameInDocument } = await open();

    await hostname.setValue('');
    await hostname.trigger('change');
    await by('node-editor-search').setValue('nameserver');
    await click('node-editor-apply');

    expect(by('node-editor-error').text()).toMatch(
      /^Could not apply the changes: /,
    );
    expect(by('node-editor-search').element.value).toBe('');
    expect(wrapper.find('[data-search]').exists()).toBe(false);
    expect(focused().className).toContain('builder-inspector__error-link');
    expect(hostnameInDocument()).toBe('alpha');
    expect(wrapper.emitted('close')).toBeUndefined();
  });

  test('a draft that becomes read-only applies and saves nothing', async () => {
    const { store, wrapper, click, hostname, hostnameInDocument } =
      await open();

    type(hostname, 'plc-07');
    store.readOnly = true;
    // Before the page takes Apply away.
    await click('node-editor-apply', { focus: false });

    expect(wrapper.emitted('close')).toBeUndefined();
    expect(hostnameInDocument()).toBe('alpha');
  });

  test('leaving the draft saves the edits, whatever has focus', async () => {
    const { wrapper, by, hostname, hostnameInDocument } = await open();

    type(hostname, 'plc-07');
    hostname.element.dispatchEvent(new Event('change', { bubbles: true }));
    by('node-editor-cancel').element.focus();

    expect(wrapper.vm.saveUnapplied()).toBeNull();
    expect(hostnameInDocument()).toBe('plc-07');
  });

  test('a node that is gone leaves focus on the text that says so', async () => {
    const { wrapper } = await open({ nodeId: () => 'no-such-node' });

    expect(focused()).toBe(wrapper.get('.builder-node-editor__body').element);
    expect(focused().textContent).toContain('no longer in the diagram');
  });

  test('Combine into a new draft of an included device goes to the page', async () => {
    const { wrapper, click } = await open({
      prepare(store, { alpha }) {
        const doc = JSON.parse(JSON.stringify(store.doc));

        findNode(doc, alpha.id).device.includedFrom = 'plant-base';
        store.commit(doc, '');
      },
    });

    await click('inspector-combine');
    expect(wrapper.emitted('combine')).toHaveLength(1);
  });

  test('a search keeps the field that an edit makes match no more', async () => {
    const { wrapper, by } = await open();
    const entry = () =>
      wrapper.get('[data-outline="spec.network.interfaces.0"]');

    await by('node-editor-search').setValue('eth0');
    expect(entry().attributes('data-search')).not.toBe('hidden');

    const name = entry().get('[data-path$=".name"] input');

    await name.element.focus();
    await name.setValue('lan');
    await name.trigger('change');
    await nextFrames();

    expect(entry().attributes('data-search')).toBe('holds');
    expect(focused()).toBe(name.element);
  });

  test('closed during a search, the sections stay collapsed for the next node', async () => {
    const first = await open();
    const collapsed = (wrapper) =>
      wrapper
        .get('[data-outline="spec.general"] [aria-expanded]')
        .attributes('aria-expanded') === 'false';

    await first.click('node-editor-collapse-all');
    expect(collapsed(first.wrapper)).toBe(true);
    await first.by('node-editor-search').setValue('memory');
    expect(collapsed(first.wrapper)).toBe(false);
    first.wrapper.unmount();

    const second = await open();

    expect(collapsed(second.wrapper)).toBe(true);
    await second.click('node-editor-expand-all');
  });

  test('closed as it opens, it watches nothing', async () => {
    const { pinia, alpha } = sampleStore();
    const observe = vi.spyOn(MutationObserver.prototype, 'observe');

    mount(NodeEditorDialog, {
      attachTo: document.body,
      props: { nodeId: alpha.id },
      global: { plugins: [pinia] },
    }).unmount();
    observe.mockClear();
    await flushPromises();

    expect(observe).not.toHaveBeenCalled();
    expect(focused()).toBe(document.body);
  });

  test('two scrolls in one frame read the layout once', async () => {
    const { wrapper } = await open();
    const body = wrapper.get('.builder-node-editor__body');

    await nextFrames();

    const read = vi.spyOn(body.element, 'getBoundingClientRect');

    await body.trigger('scroll');
    await body.trigger('scroll');
    await nextFrames();
    expect(read).toHaveBeenCalledOnce();
  });
});
