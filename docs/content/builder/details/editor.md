# The Editor: Details

These are the rules and limits of the editor that
[The Editor](../editor.md) leaves out. The examples use the Riverside Water
draft of the [example lab](../tutorial.md#the-example-lab).

## Header

Moving focus out of the name field renames the diagram, as
<kbd>Enter</kbd> does, and <kbd>Esc</kbd> keeps the old name. `Undo`
restores the old name.

### Selecting by Kind

A click on a count replaces the selection with every item of that kind. The
networks count selects the networks' switches. The layers count shows only
while a device or a switch is at a layer. It counts the placeholder layers
too, and selects each node that's at a layer, whether chosen for the node
or matched by its fields (see [Layers](layers.md)).

### Resource Totals

The vCPU and memory totals count each device that phēnix starts, as a VM or
a container. External devices don't count, but devices from an included
topology do, because the experiment starts them too. A device with no
`VCPUs` or `Memory`, or with a value that isn't a whole number above 0,
counts as 1 vCPU and 512 MB, as phēnix starts it. To compare the totals
with the free resources of the cluster, run the `Host capacity` check of
[Preflight](checks.md#preflight).

## Canvas

To resize the minimap, drag its top left corner.

With `Show coordinates` on in [Settings](#settings), a band on each ruler
marks the extent of the selected nodes. The `Position` of a node in a group
counts from the top left corner of the group, so it doesn't agree with the
rulers.

![The canvas with Show coordinates on: X and Y rulers, with a band on each ruler at the extent of edge-rtr.](../../images/builder/canvas-coordinates.png){ width="600" }

`Reset view` zooms to your `Zoom When a Diagram Opens` setting and shows
the minimap, unless `Show the minimap` is off. It gives the minimap and
both side columns their default sizes, expands the collapsed sections of
the Inspector, closes `More Settings`, and scrolls the columns to the top.

### Info Tooltips

The info tooltip of a device has its description, each interface with its
address (or `DHCP`), and its OS type. The tooltip of a switch has its
network, VLAN alias, description and connected devices with their
addresses. A description is cut to 80 characters, and a list to 8 entries.
Moving focus to the node also shows the tooltip, and <kbd>Esc</kbd> closes
it.

## Side Columns

Double-click the splitter beside a side column (`Nodes & Templates` or the
Inspector) to restore its default width. Selecting something on the canvas
shows a hidden Inspector. In a narrow window, or at a high browser zoom,
the columns stack and the page scrolls.

![The editor in an 820-pixel window: the header wraps, and the toolbar and Nodes & Templates stack above the canvas and the Inspector.](../../images/builder/narrow-layout.png)

## Inspector

Hover over the label of a field to see its help. For a field of the phēnix
spec, the help starts with its path in the topology YAML, such as
`hardware.vcpus`. An empty optional field shows the value that phēnix
uses, such as `Default (kvm)` for `VM Type`. `Memory` and `VCPUs` can hold
template text, such as `{{ .Memory }}`, until you enter a number.

When the diagram changes while you edit, the Inspector keeps your unapplied
changes. When you leave, publish or download the draft, Builder applies and
saves them.

A collapsed section, list or entry that holds a field with an error shows a
cross. If `Apply` or `Save now` stops because of the error, it expands.
Until you leave the page, sections stay collapsed for the next node. The
Inspector, the Node Editor and the template editor each keep their own.

The eye button beside `Description` hides the description of one device or
group on the canvas, and the diagram keeps that choice. The info tooltip
still shows the description, but PNG, SVG and draw.io downloads don't.
`Publish` and the checks aren't affected.

### The Inspector Header

With one node selected, the Inspector header names it, such as
`Device edge-rtr`, and has up to three buttons:

- `Add connection` connects a device to a switch without a drag. It shows
  for a device or a switch, but not for a device from an included topology.
- `Move to group` puts the node in a group, or takes it out of its group.
- `Open Node Editor` opens the [Node Editor](#node-editor).

The first two have no keys until you
[set some](palette-and-shortcuts.md#customizing-shortcuts), and a published
diagram doesn't show them.

### With Nothing Selected

![The Inspector with nothing selected, showing the Diagram section of Riverside Water.](../../images/builder/inspector-diagram.png){ width="352" }

The `Diagram` section has the fields of the diagram itself. `Notes` holds
text about the whole diagram: at most 100 notes of at most 4096 bytes each,
in UTF-8, with no control character other than a line break or a tab.
Leaving the box of a note saves the note, and an empty box removes it.
Builder JSON and YAML downloads keep the notes, but publishing doesn't
write them.

### Fields That Apply Immediately

Fields that only change how something looks apply immediately, without
`Apply`, and each change is one `Undo` step: each icon, icon size, color,
border pattern and line style field, and the `Label` of a line or a
connection. A text field such as `Label` applies on <kbd>Enter</kbd>, or as
you leave the field. `Layer`, and adding, disconnecting or removing a
connection point, work the same way.

In the Node Editor, `Cancel` doesn't discard these changes, so use `Undo`.
In the template editor, nothing is saved before `Save`.

## Node Editor

![The Node Editor of plc-01: Search fields, Expand all and Collapse all, the table of contents, and the fields in columns.](../../images/builder/node-editor.png)

Before the Node Editor opens, the Inspector applies its unapplied changes.
If one of them has an error, the Node Editor doesn't open. When you leave
or reload the draft, Builder applies and saves the unapplied changes of the
Node Editor.

### Searching the Fields

`Search fields` ignores letter case, and doesn't search the values. Part of
a path also matches, such as `interfaces.vlan`, and with two or more words,
each word must match. A section, list or entry whose name matches shows all
its fields. <kbd>Esc</kbd> empties the box, and closes the Node Editor from
an empty box.

## Settings

`Builder Settings` also opens from the drafts page. The dialog explains
each setting, but not these rules:

- A `Custom` percentage of `Zoom When a Diagram Opens` is rounded to a
  multiple of 5. `Reset view` uses this zoom too.
- `Reset to defaults` doesn't reset the layers of a diagram, the default
  layer set or your shortcut keys.
- `Clean up…` saves the open draft first. If that save fails, or a draft
  that it's about to delete has changes in this browser that the server
  doesn't have, it deletes nothing (see
  [Cleaning Up Storage](administration.md#cleaning-up-storage)).

!!! warning
    If `Clean up…` deletes the open draft, Builder doesn't save your next
    change. To keep a copy, click `Download` first.

## Layers Editor

`Edit layers…` opens `Layers of This Diagram`, which changes the layers of
the open diagram. Each change is one `Undo` step. A diagram with the
placeholder layers saves them with your first change, and a published
diagram shows its layers read-only. The rules of layers, node matchers and
layer sets are in [Layers](layers.md).

## Focus Mode

Focus mode also asks the browser for full screen. If the browser refuses,
focus mode fills only the window, and if you leave full screen from the
browser, focus mode stays on. It also stays on between the drafts page and
the editor. To end it, use its button or keys, or leave Builder.

## Themes

![The Builder editor in the light theme with the Riverside Water diagram.](../../images/builder/editor-light.png)

PNG and SVG downloads use the background of the theme in use, but a draw.io
download always has the colors of the light theme.

## See Also

- [Building a Diagram: Details](diagrams.md): addresses, colors, layouts and
  the grid.
- [Command Palette and Shortcuts: Details](palette-and-shortcuts.md): search
  prefixes and custom shortcuts.
- [Accessibility](../../accessibility.md#builder): Builder with a keyboard
  or a screen reader.
- [Reference](../reference.md): shortcuts, limits and codes in tables.
