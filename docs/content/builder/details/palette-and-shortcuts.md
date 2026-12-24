# Command Palette and Shortcuts: Details

These are the search rules of the command palette and the rules for your
own shortcuts. [The Editor](../editor.md#command-palette) shows how to open
the palette, and the [Reference](../reference.md#keyboard-shortcuts) has
the default keys.

## Command Palette

The palette also works on the drafts page.

- Some commands also match other words. For example, `export` finds each
  download format.
- Without a prefix, the palette also shows up to three matching templates,
  collections and icons.
- A list shows at most 50 choices, so enter more text to see the others.

`Select nodes on layer`, `Select devices on network`,
`Select devices using image` and `Select devices with label` select by one
layer, network, disk image or label. A device is on a network through a
connection to one of its switches or, with no connection, through a `VLAN`
that names the network.

### Finding Nodes

`@` puts a match on the name first, then a match on another field, in the
order that the palette lists the fields.

![The command palette with @10.10.20: seven nodes, each with the matched address underlined on its second line.](../../images/builder/command-palette-search.png){ width="592" }

- <kbd>Shift</kbd>+<kbd>Enter</kbd> changes the selection and keeps the
  palette open.
- `Select all 7 matches`, above the nodes, selects each match, even the
  ones that the list doesn't show.
- If the zoom is below 60%, going to a node zooms the canvas to 100%, or to
  your `Zoom When a Diagram Opens` percentage, whichever is larger. From
  60% up, the canvas only moves the node into view. `Go to network` and
  `Go to` in the checks work the same way.

`l:` lists the labels of your devices, such as `role=plc`, with the number
of devices that have each one. A key that has several values is also listed
alone, for any value.

### Finding Templates, Collections and Icons

`t:`, `c:` and `i:` find node templates, template collections and custom
icons. A template or a collection is also found by its source, such as
`Library` or `Server`.

In the editor, a template adds a device. On the drafts page, it opens in
the template editor. A collection opens on the `Node Templates` tab, and an
icon on the `Icons` tab. From the editor, either one closes the editor
first.

## Keyboard Shortcuts

<kbd>N</kbd> adds a plain device in the visible part of the canvas, and
moves focus to it. Some commands, such as `Reset view`, have no keys until
you [set some](#customizing-shortcuts).

### Keys on the Canvas

The diagram is one <kbd>Tab</kbd> stop. The canvas keys of the
[Reference](../reference.md#keyboard-shortcuts) work on the canvas, its
nodes and its connections, but not on the zoom buttons.

- While the connections are hidden, the arrow keys go only to nodes, and
  <kbd>PgDn</kbd> and <kbd>PgUp</kbd> tell you the keys that show the
  connections.
- In a published diagram, you can select and copy items, but not change
  them.

For screen reader use, see
[Accessibility](../../accessibility.md#screen-readers).

### Single-Key Shortcuts

Some keys work without <kbd>Ctrl</kbd> or <kbd>⌘</kbd>, such as
<kbd>?</kbd> and <kbd>N</kbd>. To turn them off, switch off
`Single-key shortcuts` in the shortcuts sheet or in Settings. The palette
and the buttons still run those commands.

### Customizing Shortcuts

You can give any command other keys, or no keys. In the shortcuts sheet,
click `Change shortcuts`, then `Change` on the row of a command. Press the
new keys, then click `Keep`.

- If another command already uses the keys, the row says so. `Use for` and
  the command name moves the keys to this command.
- You can't choose keys that the browser keeps for itself, such as
  <kbd>Ctrl</kbd>+<kbd>T</kbd>.
- `Remove` leaves a command with no keys, and `Reset` gives it its default
  keys. `Reset all shortcuts` resets each command.
- Your keys belong to this browser, and stay after you log out.

![The Change Keyboard Shortcuts sheet filtered by reset view: the Reset view row shows Alt+Shift+R, with Keep and Cancel.](../../images/builder/shortcuts-customize.png)

## See Also

- [The Editor: Details](editor.md): the parts of the editor that these
  commands act on.
- [Templates and Icons](../templates.md): node templates, collections and
  custom icons.
