# The Editor

The editor is where you draw and change a diagram. It has five areas: the
header, the toolbar, `Nodes & Objects` on the left, the canvas, and the
Inspector on the right.

![The editor with the Riverside Water diagram, with a labeled box around each area: Header, Toolbar, Nodes & Objects, Canvas and Inspector.](../images/builder/overview-editor-areas.png)

## Header

![The editor header: Drafts, the name Riverside Water with its pencil, the resource totals, the counts, No issues, and the view buttons.](../images/builder/editor-header.png)

Beside the diagram name, the header shows the vCPU and memory
[totals](details/editor.md#resource-totals) of the devices that phēnix
starts, and a count of each kind of item. Click a count to
[select everything of that kind](details/editor.md#selecting-by-kind).

To rename the diagram:

1. Click `Edit diagram name` (the pencil).
2. Type the new name.
3. Press <kbd>Enter</kbd>.

The diagram name isn't the topology name, which you pick in the
[Publish dialog](publishing.md).

## Toolbar

![The editor toolbar from Undo to Draft History, with the layout menu set to ELK layered and the save state All changes saved.](../images/builder/editor-toolbar.png)

`Exp` opens the experiment that this diagram published, and shows only
while that experiment exists. The
[save state](drafts.md#how-drafts-save) comes last, for example
`All changes saved`, and `Retry saving` shows up next to it after a failed
save.

## Canvas

- Click a node or a connection to select it. <kbd>Shift</kbd>+click adds a
  node to the selection or removes it. Click an empty spot to clear the
  selection.
- Drag a node to move it, or drag an empty spot to pan.
- Zoom with the mouse wheel or the zoom buttons at the bottom left.
- To [connect a device to a switch](diagrams.md#connect-an-interface), drag
  from the device's connection point to the switch.

Hover over a device or a switch to see its
[info tooltip](details/editor.md#info-tooltips). `Reset view` in the header
resets the zoom, the minimap and the side columns, and doesn't change the
diagram.

## Side Columns

Click an item in `Nodes & Objects` to add it, or drag it onto the canvas.
`Templates`, below the items, lists the [device templates](templates.md).
You can [widen, hide or resize](details/editor.md#side-columns) this column
and the Inspector.

## Inspector

The Inspector shows the fields of the selected node or connection. With
nothing or several items selected, it shows the
[diagram's own fields](details/editor.md#with-nothing-selected), such as
`Name`, `Description`, `Layers`, `Notes` and `Scenarios`.

### Editing a Node

![The Inspector for the device edge-rtr: the header buttons, Hostname, Icon and colors, then the General and Hardware sections with Default buttons.](../images/builder/inspector-device.png){ width="352" }

A field marked \* is required, and a field that isn't at its default has a
`Default` button. To change fields:

1. Change one or more fields. A bar at the bottom says `Unapplied changes`.
2. Click `Apply`, or press <kbd>Enter</kbd> in a field. Builder changes the
   diagram and saves it.

If you select another node without applying, the Inspector applies your
changes, or drops them all if one of them has an error. `Icon`, the colors
and `Layer` don't wait for `Apply`: they
[take effect right away](details/editor.md#fields-that-apply-immediately).

You can move a device from an included topology, but you can't change it,
and nothing in a published diagram can change.

## Node Editor

The Node Editor shows the fields of one node in a large dialog, along with
the node's checks. To open it, double-click the node, or click
`Open Node Editor` in the Inspector header.

[`Search fields`](details/editor.md#searching-the-fields) finds a field by
its label, such as `memory`, or by its YAML path in the Topology config, such
as `network.interfaces[0].vlan`.

![The Node Editor of edge-rtr with vlan in Search fields: 3 fields match, and the Network section shows the VLAN field of each interface.](../images/builder/node-editor-search.png)

`Apply` applies all your changes as one `Undo` step and closes the Node
Editor.

## Checks and Warnings

Builder checks the diagram as you edit it. Each node and connection with an
issue gets a mark on the canvas: a cross for an error, or a triangle for
warnings only. The checks button in the header counts the issues.

![The Diagram Checks dialog with 1 warning about eth0 of historian-01-2, with its code and Go to, above the Preflight section.](../images/builder/checks-dialog.png)

To fix an issue:

1. Click the checks button. The `Diagram Checks` dialog lists the errors,
   then the warnings.
2. Click `Go to` beside the issue. The canvas selects its node, and the
   Inspector shows it.
3. Fix the field.

You can't publish until you fix the errors and the
[warnings that block publishing](publishing.md#what-blocks-publishing). Some
issues have a
[`Fix` button](details/checks.md#fixing-an-issue-in-one-step), and `Undo`
reverts each fix.

Builder also warns about values that phēnix accepts but doesn't apply the way
the diagram shows them: see
[Rulesets and Addresses](details/checks.md#rulesets-and-addresses) and
[Device Settings](details/checks.md#device-settings).

## Preflight

`Preflight`, at the bottom of `Diagram Checks`, asks the phēnix server to
check the saved draft against the server and its cluster. Its four checks
(`Host capacity`, `Networks`, `Disk images` and `Scenario apps`) write
nothing and start no VMs or experiments.

To run Preflight:

1. Click the checks button in the header.
2. Under `Preflight`, select the checks to run.
3. Optional: in `Experiment (optional)`, enter the experiment whose VLAN
   range and default bridge the `Networks` check uses.
4. Click `Run`. Builder saves your latest changes first.

Each check shows `Passed`, `Failed` or `Unavailable`. `Unavailable` means
that Builder couldn't do all of the check, for example because it couldn't
connect to minimega. [Preflight](details/checks.md#preflight) says what each
check compares.

## Command Palette

The command palette runs commands and finds things. To open it, click
`Commands` in the header, or press <kbd>Ctrl</kbd>+<kbd>K</kbd>
(<kbd>⌘</kbd>+<kbd>K</kbd> on macOS).

![The command palette with the filter layout: and its 5 layout results, with ELK layered marked as the current layout.](../images/builder/command-palette.png)

Type words to find commands, for example `layout`. A prefix finds other
things:

- `@` finds a [node](details/palette-and-shortcuts.md#finding-nodes) by its
  hostname, address, VLAN, label or description.
- `#` finds a network by its name or VLAN alias.
- `l:` selects the devices with a label, for example `role=plc`.
- `t:`, `c:` and `i:` find node templates, template collections and custom
  icons.
- `?` lists all the prefixes.

## Keyboard Shortcuts

![The Keyboard Shortcuts sheet with Single-key shortcuts on, Change shortcuts, Filter Shortcuts, and the shortcut groups in three columns with the keys of the platform.](../images/builder/shortcuts-sheet.png)

To see all the shortcuts, click `Shortcuts` in the header, or press
<kbd>?</kbd> outside a text field. The
[Reference](reference.md#keyboard-shortcuts) lists the default keys, and
`Change shortcuts` in the sheet
[gives any command other keys](details/palette-and-shortcuts.md#customizing-shortcuts).

<kbd>?</kbd>, <kbd>N</kbd> (add a device) and the zoom keys work without
<kbd>Ctrl</kbd> until you turn off
[`Single-key shortcuts`](details/palette-and-shortcuts.md#single-key-shortcuts).

## Settings

![The Builder Settings dialog with its Appearance, Canvas, Editing, Keyboard, Layers and Storage groups, and Reset to defaults and Done.](../images/builder/settings-dialog.png)

To open `Builder Settings`, click `Settings` in the header, or press
<kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>S</kbd>
(<kbd>⌥</kbd>+<kbd>⇧</kbd>+<kbd>S</kbd> on macOS). The
[settings](details/editor.md#settings) belong to your browser, not to the
diagram, and stay after you log out.

Two more header buttons change only your view. `Focus mode` hides the phēnix
navigation bar, so Builder fills the window
(<kbd>Ctrl</kbd>+<kbd>Shift</kbd>+<kbd>F</kbd>, or
<kbd>⇧</kbd>+<kbd>⌘</kbd>+<kbd>F</kbd> on macOS). The
[theme](details/editor.md#themes) button cycles through `System`, `Light` and
`Dark`, and changes only Builder, not the rest of phēnix.

## See Also

- [The Editor: Details](details/editor.md): rules and limits of each part.
- [Checks and Preflight: Details](details/checks.md): each warning, fix and
  preflight check.
- [Command Palette and Shortcuts: Details](details/palette-and-shortcuts.md):
  search prefixes and custom shortcuts.
- [Diagrams](diagrams.md): add, connect, group and lay out nodes.
- [Accessibility](../accessibility.md#builder): Builder with only a keyboard,
  or with a screen reader.
