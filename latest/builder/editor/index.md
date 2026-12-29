# The Editor

The editor is where you draw and change a diagram. It has five areas: the header, the toolbar, `Nodes & Objects` on the left, the canvas, and the Inspector on the right.

## Header

Beside the diagram name, the header shows the vCPU and memory [totals](https://phenix.sceptre.dev/latest/builder/details/editor/#resource-totals) of the devices that phēnix starts, and a count of each kind of item. Click a count to [select everything of that kind](https://phenix.sceptre.dev/latest/builder/details/editor/#selecting-by-kind).

To rename the diagram:

1. Click `Edit diagram name` (the pencil).
1. Type the new name.
1. Press `Enter`.

The diagram name isn't the topology name, which you pick in the [Publish dialog](https://phenix.sceptre.dev/latest/builder/publishing/index.md).

## Toolbar

`Exp` opens the experiment that this diagram published, and shows only while that experiment exists. The [save state](https://phenix.sceptre.dev/latest/builder/drafts/#how-drafts-save) comes last.

## Canvas

- Click a node or a connection to select it. `Shift`+click adds a node to the selection or removes it. Click an empty spot to clear the selection.
- Drag a node to move it, or drag an empty spot to pan.
- Zoom with the mouse wheel or the zoom buttons at the bottom left.
- To [connect a device to a switch](https://phenix.sceptre.dev/latest/builder/diagrams/#connect-an-interface), drag from the device's connection point to the switch.

Hover over a device or a switch to see its [info tooltip](https://phenix.sceptre.dev/latest/builder/details/editor/#info-tooltips). `Reset view` in the header resets the zoom, the minimap and the side columns, and doesn't change the diagram.

## Side Columns

Click an item in `Nodes & Objects` to add it, or drag it onto the canvas. `Templates`, below the items, lists the [device templates](https://phenix.sceptre.dev/latest/builder/templates/index.md). The two toggles and the [splitter](https://phenix.sceptre.dev/latest/builder/details/editor/#side-columns) beside this column, and beside the Inspector, widen, hide and resize it.

## Inspector

The Inspector shows the fields of the selected node or connection. With nothing or several items selected, it shows the [diagram's own fields](https://phenix.sceptre.dev/latest/builder/details/editor/#with-nothing-selected), such as `Name`, `Description`, `Layers`, `Notes` and `Scenarios`.

### Editing a Node

A field marked * is required, and a field that isn't at its default has a `Default` button. To change fields:

1. Change one or more fields. A bar at the bottom says `Unapplied changes`.
1. Click `Apply`, or press `Enter` in a field. Builder changes the diagram and saves it.

If you select another node without applying, the Inspector applies your changes. It drops them all if one of them has an error, or if you can still `Redo`. `Icon`, the colors and `Layer` don't wait for `Apply`: they [take effect right away](https://phenix.sceptre.dev/latest/builder/details/editor/#fields-that-apply-immediately).

The fields of a device from an [included topology](https://phenix.sceptre.dev/latest/builder/diagrams/#included-topologies) are read-only, and so is everything in a published diagram.

## Node Editor

The Node Editor shows the fields of one node in a large dialog, along with the node's checks. To open it, double-click the node, or click `Open Node Editor` in the Inspector header.

[`Search fields`](https://phenix.sceptre.dev/latest/builder/details/editor/#searching-the-fields) finds a field by its label, such as `memory`, or by its YAML path in the Topology config, such as `network.interfaces[0].vlan`.

`Apply` applies all your changes as one `Undo` step and closes the Node Editor.

## Checks and Warnings

Builder checks the diagram as you edit it. Each node and connection with an issue gets a mark on the canvas: a cross for an error, or a triangle for warnings only. The checks button in the header counts the issues.

To fix an issue:

1. Click the checks button. The `Diagram Checks` dialog lists the errors, then the warnings.
1. Click `Go to` beside the issue. The canvas selects its node, and the Inspector shows it.
1. Fix the field.

You can't publish until you fix the errors and the [warnings that block publishing](https://phenix.sceptre.dev/latest/builder/publishing/#what-blocks-publishing). Some issues have a [`Fix` button](https://phenix.sceptre.dev/latest/builder/details/checks/#fixing-an-issue-in-one-step), and `Undo` reverts each fix.

Builder also warns about values that phēnix accepts but doesn't apply the way the diagram shows them: see [Rulesets and Addresses](https://phenix.sceptre.dev/latest/builder/details/checks/#rulesets-and-addresses) and [Device Settings](https://phenix.sceptre.dev/latest/builder/details/checks/#device-settings).

## Preflight

`Preflight`, at the bottom of `Diagram Checks`, asks the phēnix server to check the saved draft against the server and its cluster. Its four checks (`Host capacity`, `Networks`, `Disk images` and `Scenario apps`) write nothing and start no VMs or experiments.

To run Preflight:

1. Click the checks button in the header.
1. Under `Preflight`, select the checks to run.
1. Optional: in `Experiment (optional)`, enter the experiment whose VLAN range and default bridge the `Networks` check uses.
1. Click `Run`. Builder saves your latest changes first.

Each check shows `Passed`, `Failed` or `Unavailable`. `Unavailable` means that Builder couldn't do all of the check, for example because it couldn't connect to minimega. [Preflight](https://phenix.sceptre.dev/latest/builder/details/checks/#preflight) says what each check compares.

## Command Palette

The command palette runs commands and finds things. To open it, click `Commands` in the header, or press `Ctrl`+`K` (`⌘`+`K` on macOS).

Type words to find commands, for example `layout`. A prefix finds other things:

- `@` finds a [node](https://phenix.sceptre.dev/latest/builder/details/palette-and-shortcuts/#finding-nodes) by its hostname, address, VLAN, label or description.
- `#` finds a network by its name or VLAN alias.
- `l:` selects the devices with a label, for example `role=plc`.
- `t:`, `c:` and `i:` find device templates, template collections and custom icons.
- `?` lists all the prefixes.

## Keyboard Shortcuts

To see all the shortcuts, click `Shortcuts` in the header, or press `?` outside a text field. The [Reference](https://phenix.sceptre.dev/latest/builder/reference/#keyboard-shortcuts) lists the default keys, and `Change shortcuts` in the sheet [gives most commands other keys](https://phenix.sceptre.dev/latest/builder/details/palette-and-shortcuts/#customizing-shortcuts).

## Settings

To open `Builder Settings`, click `Settings` in the header, or press `Alt`+`Shift`+`S` (`⌥`+`⇧`+`S` on macOS). The [settings](https://phenix.sceptre.dev/latest/builder/details/editor/#settings) belong to your browser, not to the diagram.

Two more header buttons change only your view. `Focus mode` hides the phēnix navigation bar, so Builder fills the window (`Ctrl`+`Shift`+`F`, or `⇧`+`⌘`+`F` on macOS). The [theme](https://phenix.sceptre.dev/latest/builder/details/editor/#themes) button cycles through `System`, `Light` and `Dark`, and changes only Builder, not the rest of phēnix.

## See Also

- [The Editor: Details](https://phenix.sceptre.dev/latest/builder/details/editor/index.md): rules and limits of each part.
- [Checks and Preflight: Details](https://phenix.sceptre.dev/latest/builder/details/checks/index.md): each warning, fix and preflight check.
- [Command Palette and Shortcuts: Details](https://phenix.sceptre.dev/latest/builder/details/palette-and-shortcuts/index.md): search prefixes and custom shortcuts.
- [Diagrams](https://phenix.sceptre.dev/latest/builder/diagrams/index.md): add, connect, group and lay out nodes.
- [Accessibility](https://phenix.sceptre.dev/latest/accessibility/#builder): Builder with only a keyboard, or with a screen reader.
