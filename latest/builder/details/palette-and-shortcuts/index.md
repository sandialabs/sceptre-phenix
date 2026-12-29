# Command Palette and Shortcuts: Details

Info

This page goes deeper than the short guide: [The Editor](https://phenix.sceptre.dev/latest/builder/editor/#command-palette).

## Command Palette

The palette also works on the drafts page, and `Ctrl`+`K` (`⌘`+`K` on macOS) opens it even from a text field. When you open it, `Recent` shows your last commands, and the first group holds commands for the selected items. A command that doesn't apply says why, for example `Unavailable: There is no earlier layout to restore.`

- Some commands also match other words. For example, type `export` to see every download format. Each one opens the `Download Diagram` dialog and starts that download (see [Downloading](https://phenix.sceptre.dev/latest/builder/details/import-upload-download/#downloading)).
- A command marked `›` has a second step. For example, `Add device` then lists `Device` and each device template. In the empty field, press `Backspace` to go back a step.
- Without a prefix, the palette also shows up to three matching templates, collections and icons.
- On a node, `Shift`+`Enter` adds it to the selection, or removes it. On a label, it adds the label's devices. The palette stays open.

Some useful commands:

| Command                                 | Group          | What it does                                                                                                                                                                                                                    |
| --------------------------------------- | -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Open Node Editor`                      | Edit           | Opens the [Node Editor](https://phenix.sceptre.dev/latest/builder/details/editor/#node-editor) on the selected node.                                                                                                            |
| `Edit layers…`                          | General        | Opens the [layers editor](https://phenix.sceptre.dev/latest/builder/details/editor/#layers-editor). On the drafts page, it shows the `Layers` tab.                                                                              |
| `Set layer of selection`                | Structure      | Asks for a layer, or `No layer`, and puts each selected device and switch at it as one `Undo` step. A device with `No layer` goes to the layer that its fields match, if any. Nodes from included topologies keep their layers. |
| `Select nodes on layer`                 | Selection      | Selects each node at a layer, chosen for the node or matched by its fields.                                                                                                                                                     |
| `Select devices on network`             | Selection      | Selects each device with an interface on a network: connected to one of its switches, or, with no connection, naming the network in its VLAN.                                                                                   |
| `Select devices using image`            | Selection      | Selects each device with a drive of a disk image.                                                                                                                                                                               |
| `Select devices with label`             | Selection      | Selects each device with a label (see [Finding Devices by Label](#finding-devices-by-label)).                                                                                                                                   |
| `Assign addresses`                      | Structure      | Assigns addresses on a network with a subnet (see [Addresses of a Network](https://phenix.sceptre.dev/latest/builder/details/editor/#addresses-of-a-network)).                                                                  |
| `Add a connection…`, `Move to a group…` | Add, Structure | Opens the dialog of the [Inspector header](https://phenix.sceptre.dev/latest/builder/details/editor/#the-inspector-header).                                                                                                     |
| `Show or hide connections`              | View           | Hides or shows the connections on your canvas.                                                                                                                                                                                  |

### Finding Templates, Collections and Icons

The palette finds templates, collections and icons by name and by the fields below. When a field matches and the name doesn't, the second line shows the field, for example `Updated by: bob` or `In collection: Pumps`.

| Prefix | Finds                | Fields                                                                                                                                                                                                        |
| ------ | -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `t:`   | Node templates       | Description, icon, custom icon, layer, type, hostname, image, collection, who created or updated it, and its source (`Library`, `Server` or `Built-In`, or in the editor, its section in `Nodes & Templates`) |
| `c:`   | Template collections | Description, the names of its templates, who created or updated it, and its source (`Library collections` or `Server`)                                                                                        |
| `i:`   | Custom icons         | Other names, size, who created or updated it, and its source (the user who uploaded it, or `Server`)                                                                                                          |

In the editor, a template adds a device. On the drafts page, it opens in the template editor. A collection opens on the `Node Templates` tab, and an icon on the `Icons` tab; from the editor, either one closes the editor first.

### Finding Nodes

Type `@` and some text to find a node by its name, then by these fields, in this order: hostname, IP address, MAC address, VLAN or network (with its VLAN alias), annotation, label, description and image. When a field matches and the name doesn't, the second line shows it, for example `eth0 IP address 10.10.30.20` or `label role=historian`.

Selected nodes have a checkmark. When two or more nodes match, the line above them, for example `Select all 7 matches`, selects every one, even when the list shows only the first 50.

To find the historian by name:

1. Press `Ctrl`+`K` (`⌘`+`K` on macOS).
1. Type `@hist`. The palette shows historian-01 and the note that names it.
1. Press `Enter`. The canvas selects historian-01, and the Inspector shows it.

If the zoom is below 60% when you go to a node, the canvas zooms to 100%, or to your `Zoom When a Diagram Opens` percentage when that's larger. From 60% up, the zoom stays the same, and the canvas only moves the node into view. `Go to network` and `Go to` in the checks work the same way.

`Ctrl`+`Shift`+`O` (`⇧`+`⌘`+`O` on macOS) opens the palette at `Go to node`, which lists all nodes.

### Finding Devices by Label

Type `l:` to list the labels of your devices, for example `role=plc`, with the number of devices that have each one. When a key has several values, the key is also listed alone, for any value. Press `Enter` on a label to select its devices.

## Keyboard Shortcuts

The default shortcuts are in the [Reference](https://phenix.sceptre.dev/latest/builder/reference/#keyboard-shortcuts). In the shortcuts sheet, type in `Filter Shortcuts` to find an action or a key, such as `G`.

`N` on the canvas adds a plain device in the visible part of the canvas, and moves focus to it. Commands such as `Reset view` have no keys until you set some (see [Customizing Shortcuts](#customizing-shortcuts)).

### Keys on the Canvas

The diagram is one `Tab` stop. The canvas keys work on the canvas, its nodes and its connections, but not on the zoom buttons.

- From the canvas itself, the arrow keys go to the node nearest the middle of the view.
- When the focused node shows its [info tooltip](https://phenix.sceptre.dev/latest/builder/details/editor/#info-tooltips), the first `Esc` closes the tooltip, and the second clears the selection.
- `Delete` deletes the focused item, or the whole selection when the focused item is part of it.
- With `Alt`+`Shift` (`⌥`+`⇧` on macOS), `→` and `↓` make the selected item larger, and `←` and `↑` make it smaller.
- A second `Shift`+`1` restores the view from before the fit.
- While the connections are hidden, the arrow keys go only to nodes, and `PgDn` and `PgUp` say `Connections are hidden.` with the keys that show them.

In a published diagram, you can select and copy items, but not change them. For screen reader use, see [Accessibility](https://phenix.sceptre.dev/latest/accessibility/#screen-readers).

### Single-Key Shortcuts

`?`, `N`, `=`, `+`, `−` and `Shift`+`1` work without `Ctrl` or `⌘`. To turn them off, switch off `Single-key shortcuts` in the shortcuts sheet or in Settings. The palette and the buttons still run those commands. For when to turn them off, see [Accessibility](https://phenix.sceptre.dev/latest/accessibility/#builder).

### Customizing Shortcuts

You can give any command other keys, or no keys. For example, to run `Reset view` with `Alt`+`Shift`+`R` (`⌥`+`⇧`+`R` on macOS):

1. Click `Shortcuts` in the header.
1. Click `Change shortcuts`. The sheet changes to `Change Keyboard Shortcuts` and lists all commands.
1. In `Filter Shortcuts`, type `reset view`.
1. On the `Reset view` row, click `Change`. The row says `Press the new shortcut`.
1. Press `Alt`+`Shift`+`R`. The row shows the keys and says that they're free.
1. Press `Enter`, or click `Keep`.
1. Click `Done`, then close the sheet.

If another command already uses the keys, the row says so, for example that `Ctrl`+`G` already runs `Group selection`. Click `Use for` and the command name, such as `Use for Reset view`, to move the keys to this command, or press other keys. You can't choose keys that the browser keeps for itself, such as `Ctrl`+`T`.

Each changed row has `Remove` (no keys) and `Reset` (its default keys), and `Reset all shortcuts` resets every command. Your keys belong to this browser, and stay after you log out.

## See Also

- [Reference](https://phenix.sceptre.dev/latest/builder/reference/index.md): the default shortcuts, limits and codes.
- [The Editor: Details](https://phenix.sceptre.dev/latest/builder/details/editor/index.md): the parts of the editor that these commands act on.
- [Templates and Icons](https://phenix.sceptre.dev/latest/builder/templates/index.md): node templates, collections and custom icons.
