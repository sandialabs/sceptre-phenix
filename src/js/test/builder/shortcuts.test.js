import { afterEach, beforeEach, describe, expect, test } from 'vitest';

import {
  COMMANDS,
  GROUPS,
  ariaShortcuts,
  canvasHints,
  commandKeys,
  isCustomizable,
  withShortcut,
} from '@/builder/commands.js';
import {
  SHORTCUTS_STORAGE_KEY,
  eventToKey,
  keymapState,
  loadShortcutSettings,
  setPlatform,
  setShortcut,
  setSingleKeyShortcuts,
  shortcutOverride,
} from '@/builder/keymap.js';
import {
  assignShortcut,
  characterKeyLabels,
  commandName,
  judgeShortcut,
  recorderMessage,
  removeShortcut,
  shortcutGroups,
  shortcutRow,
  singleKeyHint,
  spokenKeys,
  whereText,
} from '@/builder/shortcuts.js';

import { memoryStorage } from '../helpers/storage.js';

// The shortcut settings a Storage holds.
function saved(storage) {
  return JSON.parse(storage.getItem(SHORTCUTS_STORAGE_KEY) || 'null');
}

function titles(groups) {
  return groups.flatMap((group) => group.rows.map((row) => row.title));
}

// A key press, as the recorder gets it.
function press(key, { code = '', mod = false, ...rest } = {}) {
  return {
    key,
    code,
    metaKey: false,
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    ...rest,
    ...(mod ? { metaKey: true } : {}),
  };
}

beforeEach(() => {
  setPlatform('mac');
  loadShortcutSettings(memoryStorage());
});

afterEach(() => {
  setPlatform(null);
  loadShortcutSettings(memoryStorage());
});

describe('the sheet', () => {
  test('says where each scope and view works', () => {
    expect(whereText('palette.open')).toBe(
      'Editor and Drafts page, text fields too',
    );
    expect(whereText('shortcuts.open')).toBe(
      'Editor and Drafts page, not in text fields',
    );
    expect(whereText('draft.save')).toBe('Editor, text fields too');
    expect(whereText('edit.undo')).toBe('Editor, not in text fields');
    expect(whereText('drafts.blank')).toBe('Drafts page, not in text fields');
    expect(whereText('view.fit')).toBe('Canvas');
    expect(whereText('edit.delete')).toBe('Canvas');
  });

  test('lists the commands with keys, by group, in the registry order', () => {
    const groups = shortcutGroups();
    const order = groups.map((group) => group.group);

    expect(order).toEqual(GROUPS.filter((group) => order.includes(group)));
    expect(titles(groups)).toEqual(
      COMMANDS.filter(
        (command) => commandKeys(command, { all: true }).length,
      ).map((command) => command.title),
    );
    expect(titles(groups)).toContain('Delete selection');
    // Settings, the layout and the first Auto-group rule have keys.
    expect(titles(groups)).toEqual(
      expect.arrayContaining([
        'Settings…',
        'Auto-group by network',
        'Auto layout',
      ]),
    );
    expect(titles(groups)).not.toContain('Auto-group by name');
    expect(titles(groups)).not.toContain('Reset view');
    expect(titles(groups)).not.toContain('Snap to grid');
  });

  test('lists every command whose keys can change when customizing', () => {
    const rows = shortcutGroups({ customize: true }).flatMap(
      (group) => group.rows,
    );

    expect(rows.map((row) => row.id)).toEqual(
      COMMANDS.filter(isCustomizable).map((command) => command.id),
    );
    expect(rows.every((row) => row.customizable)).toBe(true);
    expect(rows.map((row) => row.id)).not.toContain('edit.rename');
    // A command without default keys can take some.
    expect(rows.find((row) => row.id === 'view.snapToGrid')).toMatchObject({
      title: 'Snap to grid',
      group: 'View',
      keys: [],
    });
    for (const platform of ['mac', 'other']) {
      expect(
        judgeShortcut('view.snapToGrid', 'Alt+Shift+J', { platform }).status,
        platform,
      ).toBe('free');
    }
  });

  test('shows the platform keys, as caps and words', () => {
    const redo = shortcutRow('edit.redo');

    expect(redo.keys.map((key) => key.caps)).toEqual([['⇧', '⌘', 'Z']]);
    expect(redo.keys.map((key) => key.spoken)).toEqual(['Shift+Command+Z']);

    setPlatform('other');
    expect(
      shortcutRow('edit.redo').keys.map((key) => [key.label, key.spoken]),
    ).toEqual([
      ['Ctrl+Shift+Z', 'Ctrl+Shift+Z'],
      ['Ctrl+Y', 'Ctrl+Y'],
    ]);
  });

  test('filters by a key for one character, by words otherwise', () => {
    expect(titles(shortcutGroups({ query: 'G' }))).toEqual([
      'Group selection',
      'Ungroup',
      'Auto-group by network',
    ]);
    expect(titles(shortcutGroups({ query: '?' }))).toEqual([
      'Keyboard shortcuts',
    ]);
    expect(titles(shortcutGroups({ query: '-' }))).toEqual(['Zoom out']);
    expect(titles(shortcutGroups({ query: 'undo' }))).toEqual(['Undo']);
    // Where it works, and the modifiers in words.
    expect(titles(shortcutGroups({ query: 'canvas f2' }))).toEqual(['Rename']);
    expect(titles(shortcutGroups({ query: 'cmd shift' }))).toEqual([
      'Redo',
      'Ungroup',
      'Go to node',
      'Focus mode',
    ]);
    expect(shortcutGroups({ query: 'no such thing' })).toEqual([]);
    // A command's aliases find it too: the words it also goes by.
    expect(
      titles(shortcutGroups({ query: 'export', customize: true })),
    ).toEqual([
      'Download…',
      'Download Builder JSON',
      'Download Builder YAML',
      'Download Topology YAML',
      'Download PNG',
      'Download SVG',
      'Download draw.io',
      'Download Gephi (GEXF)',
      'Download Mermaid',
    ]);
    // The command being recorded stays, whatever the filter.
    expect(
      titles(
        shortcutGroups({
          query: 'duplicate',
          customize: true,
          keep: 'view.reset',
        }),
      ),
    ).toEqual(['Duplicate', 'Reset view', 'Duplicate draft…']);
  });

  test('marks the one-character keys the switch has turned off', () => {
    expect(characterKeyLabels()).toEqual(['?', 'N', '=', '+', '−', '⇧1']);
    expect(singleKeyHint()).toMatch(
      /^\?, N, =, \+, − and ⇧1 work alone, without ⌘\./,
    );
    setPlatform('other');
    expect(characterKeyLabels()).toEqual(['?', 'N', '=', '+', '−', 'Shift+1']);
    expect(singleKeyHint()).toMatch(/without Ctrl\. Turn them off if speech/);

    setSingleKeyShortcuts(false, null);
    const zoom = shortcutRow('view.zoomIn');

    expect(zoom.keys.map((key) => [key.label, key.off])).toEqual([
      ['=', true],
      ['+', true],
    ]);
    expect(shortcutRow('edit.undo').keys[0].off).toBe(false);

    for (const command of COMMANDS.filter(isCustomizable)) {
      setShortcut(command.id, [], null);
    }
    expect(singleKeyHint()).toBe('No shortcut is a single key now.');
  });

  test('names commands without the dialog ellipsis', () => {
    expect(commandName('draft.download')).toBe('Download');
    expect(shortcutRow('draft.download')).toMatchObject({
      title: 'Download…',
      name: 'Download',
    });
  });
});

describe('the recorder', () => {
  test('records a key press as a spec', () => {
    const spec = eventToKey(
      press('L', { code: 'KeyL', mod: true, shiftKey: true }),
    );

    expect(spec).toBe('Mod+Shift+L');
    expect(judgeShortcut('view.reset', spec)).toMatchObject({
      status: 'free',
      label: '⇧⌘L',
      spoken: 'Shift+Command+L',
      others: 0,
    });
  });

  test('refuses reserved keys, letters alone and Ctrl+Alt, with the reason', () => {
    expect(judgeShortcut('view.reset', 'Mod+T')).toMatchObject({
      status: 'refused',
      reason: 'Browsers keep ⌘T to open a new tab.',
    });
    expect(judgeShortcut('view.reset', 'Mod+0').reason).toMatch(
      /^Browsers use ⌘0 to zoom/,
    );
    expect(judgeShortcut('view.reset', 'Q').reason).toMatch(
      /^Letters without ⌘ are for typing/,
    );
    expect(judgeShortcut('view.reset', 'Enter').status).toBe('refused');

    setPlatform('other');
    expect(judgeShortcut('view.reset', 'Ctrl+Alt+L').reason).toMatch(
      /Ctrl\+Alt types characters/,
    );
    expect(judgeShortcut('view.reset', 'Ctrl+T').reason).toMatch(
      /^Browsers keep Ctrl\+T/,
    );
    expect(judgeShortcut('view.reset', 'Meta+Shift+L').reason).toBe(
      'Shift+Meta+L cannot be a shortcut: Windows and Linux reserve most shortcuts with the Windows key.',
    );
  });

  test('lets a command whose keys work only on the canvas take a letter alone, and no other command', () => {
    expect(judgeShortcut('add.device', 'M')).toMatchObject({
      status: 'free',
      reason: '',
    });
    // A zoom key works on the canvas only too.
    expect(judgeShortcut('view.zoomIn', 'K')).toMatchObject({
      status: 'free',
      reason: '',
    });
    // In the whole editor, and in text fields too, a letter alone is still
    // refused.
    for (const id of ['edit.undo', 'view.reset', 'palette.open']) {
      expect(judgeShortcut(id, 'K').reason, id).toMatch(
        /^Letters without ⌘ are for typing/,
      );
    }

    setPlatform('other');
    expect(judgeShortcut('add.device', 'M').status).toBe('free');
    expect(judgeShortcut('edit.undo', 'M').reason).toMatch(
      /^Letters without Ctrl are for typing/,
    );
  });

  test('names the commands a key would clash with, where both work', () => {
    const verdict = judgeShortcut('draft.download', 'Mod+D');

    expect(verdict.status).toBe('conflict');
    expect(verdict.conflicts.map((command) => command.id)).toEqual([
      'edit.duplicate',
    ]);

    // Mod+K works in text fields and on the landing too.
    expect(
      judgeShortcut('drafts.blank', 'Mod+K').conflicts.map(
        (command) => command.id,
      ),
    ).toEqual(['palette.open']);

    // A free key for a zoom command, which works on the canvas only.
    expect(judgeShortcut('view.fit', 'Shift+2').status).toBe('free');
  });

  test('refuses a key that types a character for a command that works in text fields', () => {
    expect(judgeShortcut('palette.open', '/')).toMatchObject({
      status: 'refused',
      reason:
        '/ types a character in text fields, and Command palette works there too, so the shortcut needs ⌘ or ⌃.',
    });
    expect(judgeShortcut('draft.save', 'Shift+1').status).toBe('refused');
    // With ⌘ or ⌃ it types nothing.
    expect(judgeShortcut('palette.open', 'Mod+/').status).toBe('free');
    expect(judgeShortcut('palette.open', 'Ctrl+/').status).toBe('free');
    // Commands that stay out of text fields may have one.
    expect(judgeShortcut('view.reset', '/').status).toBe('free');

    setPlatform('other');
    expect(judgeShortcut('palette.open', '.').reason).toBe(
      '. types a character in text fields, and Command palette works there too, so the shortcut needs Ctrl or Alt.',
    );
    expect(
      assignShortcut('palette.open', '/', { storage: memoryStorage() }).ok,
    ).toBe(false);
    expect(commandKeys('palette.open')).toEqual(['Mod+K']);
  });

  test('on macOS, refuses ⌥ without ⌘ or ⌃ for a command that works in text fields', () => {
    // Option types characters there: ⌥E is the acute accent's dead key,
    // ⌥/ types ÷ and ⌥⇧K the Apple logo.
    expect(judgeShortcut('palette.open', 'Alt+E')).toMatchObject({
      status: 'refused',
      reason:
        '⌥E types a character in text fields, and Command palette works there too, so the shortcut needs ⌘ or ⌃.',
    });
    expect(judgeShortcut('draft.save', 'Alt+/').status).toBe('refused');
    expect(judgeShortcut('palette.open', 'Alt+Shift+K').reason).toMatch(
      /^⌥⇧K types a character in text fields/,
    );
    expect(
      recorderMessage(judgeShortcut('palette.open', 'Alt+E'), 'Command palette')
        .spoken,
    ).toBe(
      'Option+E types a character in text fields, and Command palette works there too, so the shortcut needs ⌘ or ⌃. Press another shortcut.',
    );
    expect(
      assignShortcut('palette.open', 'Alt+E', { storage: memoryStorage() }).ok,
    ).toBe(false);
    expect(commandKeys('palette.open')).toEqual(['Mod+K']);

    // With ⌘ or ⌃ too it types nothing, and commands that stay out of text
    // fields may have it.
    expect(judgeShortcut('palette.open', 'Mod+Alt+E').status).toBe('free');
    expect(judgeShortcut('palette.open', 'Ctrl+Alt+E').status).toBe('free');
    expect(judgeShortcut('view.reset', 'Alt+E').status).toBe('free');

    // Alt types nothing on Windows and Linux. AltGr, their Ctrl+Alt, does,
    // and is refused for every command.
    setPlatform('other');
    expect(judgeShortcut('palette.open', 'Alt+E').status).toBe('free');
    expect(judgeShortcut('draft.save', 'Alt+/').status).toBe('free');
    expect(judgeShortcut('palette.open', 'Ctrl+Alt+E').reason).toMatch(
      /Ctrl\+Alt types characters/,
    );
  });

  test('refuses the keys the controls use, with any modifiers', () => {
    expect(judgeShortcut('view.reset', 'Mod+Backspace').status).toBe('refused');
    expect(judgeShortcut('view.reset', 'Alt+ArrowUp').status).toBe('refused');
    setPlatform('other');
    expect(judgeShortcut('view.reset', 'Mod+Enter').status).toBe('refused');
  });

  test('knows a key the command has already', () => {
    expect(judgeShortcut('edit.duplicate', 'Mod+D')).toMatchObject({
      status: 'same',
      others: 0,
    });

    setPlatform('other');
    expect(judgeShortcut('edit.redo', 'Mod+Y')).toMatchObject({
      status: 'same',
      others: 1,
    });
    expect(judgeShortcut('edit.redo', 'Mod+J').others).toBe(2);
  });

  test('keeps a single key, and says it waits for the switch', () => {
    setSingleKeyShortcuts(false, null);

    const verdict = judgeShortcut('view.reset', '1');

    expect(verdict).toMatchObject({ status: 'free', inactive: true });
    expect(recorderMessage(verdict, 'Reset view').spoken).toBe(
      '1 is free. Press Enter to keep it, or Escape to cancel. ' +
        'It will not work while single-key shortcuts are off.',
    );
  });

  // Keys that operate the Builder's controls: no command can take them, so no
  // verdict tells of a clash with a command whose keys cannot change.
  test('refuses each key of the commands whose keys cannot change', () => {
    const fixed = COMMANDS.filter((command) => !isCustomizable(command));

    expect(fixed.map((command) => command.id)).toContain('edit.rename');
    for (const platform of ['mac', 'other']) {
      for (const command of fixed) {
        for (const key of commandKeys(command, { platform, all: true })) {
          expect(
            judgeShortcut('add.device', key, { platform }).status,
            `${command.id} ${key} (${platform})`,
          ).toBe('refused');
        }
      }
    }
  });

  test('says what it found, with the key as caps and as words', () => {
    const refused = recorderMessage(
      judgeShortcut('view.reset', 'Mod+T'),
      'Reset view',
    );

    expect(refused.tone).toBe('error');
    expect(refused.parts).toEqual([
      { text: 'Browsers keep ' },
      { key: true },
      { text: ' to open a new tab.' },
      { text: ' Press another shortcut.' },
    ]);
    expect(refused.spoken).toBe(
      'Browsers keep Command+T to open a new tab. Press another shortcut.',
    );

    // A reason that does not name the key follows it.
    expect(
      recorderMessage(judgeShortcut('view.reset', 'Q'), 'Reset view').spoken,
    ).toMatch(/^Q: Letters without ⌘/);
    // The key is named once, as a word of its own: L is not the L of
    // "Letters", and '.' not the stop that ends the sentence.
    expect(
      recorderMessage(judgeShortcut('view.reset', 'L'), 'Reset view').parts[0],
    ).toEqual({ key: true });
    expect(
      recorderMessage(judgeShortcut('view.reset', 'L'), 'Reset view').spoken,
    ).toMatch(/^L: Letters without ⌘/);
    const dot = recorderMessage(
      judgeShortcut('palette.open', '.'),
      'Command palette',
    );
    expect(dot.parts.filter((part) => part.key)).toHaveLength(1);
    expect(dot.spoken).toBe(
      '. types a character in text fields, and Command palette works there too, so the shortcut needs ⌘ or ⌃. Press another shortcut.',
    );

    const conflict = recorderMessage(
      judgeShortcut('draft.download', 'Mod+D'),
      'Download',
    );
    expect(conflict.tone).toBe('warning');
    expect(conflict.spoken).toBe(
      'Command+D already runs Duplicate. Select Use for Download to move it, or press another shortcut.',
    );

    setPlatform('other');
    expect(
      recorderMessage(judgeShortcut('edit.redo', 'Mod+J'), 'Redo').spoken,
    ).toBe(
      'Ctrl+J is free. Press Enter to use it instead, or Escape to cancel.',
    );
    expect(
      recorderMessage(judgeShortcut('edit.redo', 'Mod+Y'), 'Redo').spoken,
    ).toBe(
      'Redo already uses Ctrl+Y. Press Enter to make it the only one, or press another shortcut.',
    );
    expect(
      recorderMessage(judgeShortcut('edit.duplicate', 'Mod+D'), 'Duplicate')
        .spoken,
    ).toBe(
      'Duplicate already uses Ctrl+D. Press Enter to keep it, or press another shortcut.',
    );
  });
});

describe('keeping a key', () => {
  test('makes it the command’s only key, stored per browser', () => {
    const storage = memoryStorage();
    const result = assignShortcut('view.reset', 'Mod+Shift+L', {
      storage,
    });

    expect(result).toMatchObject({ ok: true, taken: [] });
    expect(commandKeys('view.reset')).toEqual(['Mod+Shift+L']);
    expect(saved(storage)).toEqual({
      keys: { 'view.reset': ['Mod+Shift+L'] },
      singleKeys: true,
    });

    // Everything written from the registry follows at once.
    expect(withShortcut('Reset view', 'view.reset')).toBe('Reset view (⇧⌘L)');
    expect(ariaShortcuts('view.reset')).toBe('Shift+Meta+L');
  });

  test('takes a key from another command only when told to', () => {
    const storage = memoryStorage();

    expect(assignShortcut('draft.download', 'Mod+D', { storage }).ok).toBe(
      false,
    );
    expect(commandKeys('edit.duplicate')).toEqual(['Mod+D']);
    expect(saved(storage)).toBe(null);

    const result = assignShortcut('draft.download', 'Mod+D', {
      take: true,
      storage,
    });

    expect(result.ok).toBe(true);
    expect(result.taken).toEqual([
      { id: 'edit.duplicate', name: 'Duplicate', keys: [] },
    ]);
    expect(commandKeys('draft.download')).toEqual(['Mod+D']);
    expect(commandKeys('edit.duplicate')).toEqual([]);
    expect(saved(storage).keys).toEqual({
      'edit.duplicate': [],
      'draft.download': ['Mod+D'],
    });
  });

  test('leaves the other keys of the command it takes one from', () => {
    setPlatform('other');
    expect(spokenKeys(commandKeys('edit.redo'))).toBe('Ctrl+Shift+Z or Ctrl+Y');

    const result = assignShortcut('view.reset', 'Mod+Y', {
      take: true,
      storage: null,
    });

    expect(result.taken).toEqual([
      { id: 'edit.redo', name: 'Redo', keys: ['Mod+Shift+Z'] },
    ]);
    expect(commandKeys('edit.redo')).toEqual(['Mod+Shift+Z']);
    expect(spokenKeys(commandKeys('edit.redo'))).toBe('Ctrl+Shift+Z');
  });

  test('never keeps a refused key, nor one for a fixed command', () => {
    expect(assignShortcut('view.reset', 'Mod+T', { take: true }).ok).toBe(
      false,
    );
    expect(assignShortcut('edit.rename', 'Mod+Shift+F', {}).ok).toBe(false);
    removeShortcut('edit.rename', { storage: null });
    expect(keymapState.overrides).toEqual({});
  });

  test('resets a command given its default keys back', () => {
    setShortcut('edit.duplicate', ['Mod+Shift+D'], null);
    expect(shortcutOverride('edit.duplicate')).toEqual(['Mod+Shift+D']);

    expect(
      assignShortcut('edit.duplicate', 'Mod+D', { storage: null }).ok,
    ).toBe(true);
    expect(shortcutOverride('edit.duplicate')).toBeUndefined();
    expect(shortcutRow('edit.duplicate').changed).toBe(false);
  });

  test('removes a command’s keys, or resets one that has none by default', () => {
    removeShortcut('edit.duplicate', { storage: null });
    expect(commandKeys('edit.duplicate')).toEqual([]);
    expect(shortcutRow('edit.duplicate')).toMatchObject({
      changed: true,
      defaults: [expect.objectContaining({ label: '⌘D' })],
    });

    setShortcut('view.reset', ['Mod+Shift+L'], null);
    removeShortcut('view.reset', { storage: null });
    expect(shortcutOverride('view.reset')).toBeUndefined();
  });

  test('turning single keys off updates the canvas’s hint', () => {
    expect(canvasHints({ readOnly: false }).canvas).toContain('? lists');

    setSingleKeyShortcuts(false, null);
    expect(canvasHints({ readOnly: false }).canvas).not.toContain('? lists');
    expect(canvasHints({ readOnly: false }).canvas).toContain(
      'Shortcuts in the header lists every shortcut.',
    );
    expect(ariaShortcuts('view.zoomIn')).toBeUndefined();
  });
});
