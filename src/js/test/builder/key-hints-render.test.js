// Where buttons show their keys: the Shortcuts button's key cap and the
// descriptions of the toolbar's buttons, rendered on the server.

import { afterEach, beforeEach, describe, expect, test } from 'vitest';
import { createSSRApp, h } from 'vue';
import { renderToString } from 'vue/server-renderer';
import { createPinia } from 'pinia';

import BuilderHeaderButtons from '@/components/builder/BuilderHeaderButtons.vue';
import BuilderKeycaps from '@/components/builder/BuilderKeycaps.vue';
import BuilderToolbar from '@/components/builder/BuilderToolbar.vue';
import {
  loadShortcutSettings,
  setPlatform,
  setShortcut,
  setSingleKeyShortcuts,
} from '@/builder/keymap.js';
import { useBuilderStore } from '@/builder/store.js';

import { memoryStorage } from '../helpers/storage.js';
import { sampleDocument } from './fixtures.js';

beforeEach(() => {
  setPlatform('mac');
  loadShortcutSettings(memoryStorage());
});

afterEach(() => {
  setPlatform(null);
  loadShortcutSettings(memoryStorage());
});

describe('the header’s Shortcuts button', () => {
  const tip = { text: 'tip', description: 'keys', aria: '?' };

  function render(view = 'editor') {
    return renderToString(
      createSSRApp({
        render: () =>
          h(BuilderHeaderButtons, {
            view,
            shortcuts: view === 'editor',
            tipFor: () => ({}),
            themeButton: { icon: 'system', label: 'System', name: 'Theme' },
            tips: Object.fromEntries(
              [
                'commands',
                'theme',
                'shortcuts',
                'settings',
                'help',
                'focus',
              ].map((key) => [key, tip]),
            ),
          }),
      }),
    );
  }

  // The inside of a header button.
  function button(html, id) {
    return (
      html.match(
        new RegExp(`<button[^>]*data-testid="${id}"[^>]*>([^]*?)</button>`),
      )?.[1] ?? null
    );
  }

  // The key caps in a piece of markup, as text.
  function caps(html) {
    return [...html.matchAll(/<kbd[^>]*>([^<]*)<\/kbd>/g)].map(
      (match) => match[1],
    );
  }

  test('shows the key that opens the sheet, beside its label', async () => {
    const shortcuts = button(await render(), 'editor-shortcuts');

    expect(caps(shortcuts)).toEqual(['?']);
    // After the label and outside it, so it stays when a narrow header
    // hides its labels. Only a picture, as the description says the key.
    const [label, after] = shortcuts.split('</span>').slice(0, 2);

    expect(label).toMatch(/builder-header__label[^>]*>\s*Shortcuts\s*$/);
    expect(after).toMatch(/class="builder-keycaps"[^>]*aria-hidden="true"/);
    expect(caps(label)).toEqual([]);
  });

  test('shows the user’s key, and none while the sheet has no key', async () => {
    setShortcut('shortcuts.open', ['Mod+/'], memoryStorage());
    expect(caps(button(await render(), 'editor-shortcuts'))).toEqual([
      '⌘',
      '/',
    ]);

    // The default key is one character, which the single-key switch turns
    // off.
    loadShortcutSettings(memoryStorage());
    setSingleKeyShortcuts(false, memoryStorage());

    const off = button(await render(), 'editor-shortcuts');

    expect(caps(off)).toEqual([]);
    expect(off).not.toContain('builder-keycaps');
    expect(off).toMatch(/>\s*Shortcuts\s*</);
  });

  test('is the only other button with key caps, and the drafts page has none', async () => {
    const editor = await render();

    expect(caps(button(editor, 'editor-commands'))).toEqual(['⌘', 'K']);
    expect(caps(button(editor, 'editor-settings'))).toEqual([]);
    expect(caps(button(editor, 'editor-theme'))).toEqual([]);
    expect(button(await render('drafts'), 'drafts-shortcuts')).toBeNull();
  });
});

test('a shortcut that names no key draws no key caps', async () => {
  const html = await renderToString(
    createSSRApp({ render: () => h(BuilderKeycaps, { spec: 'Mod+' }) }),
  );

  expect(html).not.toContain('builder-keycaps');
});

describe('the toolbar’s menus', () => {
  async function tips(prepare = () => {}) {
    const pinia = createPinia();
    const app = createSSRApp({ render: () => h(BuilderToolbar) });

    app.use(pinia);

    const store = useBuilderStore(pinia);

    store.doc = sampleDocument().doc;
    prepare(store);

    const html = await renderToString(app);
    const tip = (key) =>
      html
        .match(
          new RegExp(`<span id="toolbar-tip-${key}"[^>]*>([^<]*)</span>`),
        )[1]
        .trim();

    return {
      layout: tip('layout'),
      autoGroup: tip('autoGroup'),
      all: [...html.matchAll(/id="toolbar-tip-[^>]*>([^<]*)</g)].map((match) =>
        match[1].trim(),
      ),
    };
  }

  // Only screen readers get the descriptions (the tooltips are aria-hidden),
  // so they name the keys in words, also on a Mac.
  test('say what their keys run, in words', async () => {
    const { all, ...mac } = await tips();

    expect(mac).toEqual({
      layout: 'Change layout (Option+Shift+L)',
      autoGroup: 'Group the ungrouped nodes (Option+Shift+G groups by network)',
    });
    expect(all).toContain('Shift+Command+Z');
    for (const text of all) {
      expect(text).not.toMatch(/[⌘⌥⇧⌃]/);
    }

    setPlatform('other');
    expect(await tips()).toMatchObject({
      layout: 'Change layout (Alt+Shift+L)',
      autoGroup: 'Group the ungrouped nodes (Alt+Shift+G groups by network)',
    });
  });

  test('follow the selection and the user’s keys', async () => {
    const { doc, alpha } = sampleDocument();
    const selected = await tips((store) => {
      store.doc = doc;
      store.selection = { nodes: [alpha.id], edges: [] };
    });

    expect(selected.autoGroup).toBe(
      'Group the selected nodes (Option+Shift+G groups by network)',
    );

    // Without keys, the tooltips say only what the menus do.
    setShortcut('structure.layout', [], memoryStorage());
    setShortcut('structure.autoGroup.network', [], memoryStorage());
    expect(await tips()).toMatchObject({
      layout: 'Change layout',
      autoGroup: 'Group the ungrouped nodes',
    });

    setShortcut(
      'structure.autoGroup.network',
      ['Mod+Shift+U'],
      memoryStorage(),
    );
    expect((await tips()).autoGroup).toBe(
      'Group the ungrouped nodes (Shift+Command+U groups by network)',
    );

    // The layout's description gives the user's keys for Auto layout.
    setShortcut('structure.layout', ['Mod+Shift+Y'], memoryStorage());
    expect((await tips()).layout).toBe('Change layout (Shift+Command+Y)');
  });
});
