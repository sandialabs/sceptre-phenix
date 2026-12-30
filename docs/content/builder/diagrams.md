# Diagrams

This page shows how to draw a diagram, using the Riverside Water draft of
the [example lab](tutorial.md#the-example-lab). Keep one idea in mind: a
switch is one network, and a connection puts an interface on that network.

## What a Diagram Is

A diagram describes one Topology config, but publishing writes only some of
it:

| In the diagram | In the Topology config |
|---|---|
| A device | A node in `spec.nodes`, with its settings |
| A switch | A network, whose name is the VLAN of its interfaces |
| A connection | An interface with the network's name as its `vlan` |
| `Sound Device` of the diagram | `spec.sound` |
| A device from an included topology | Nothing. `includeTopologies` names that topology |
| Notes, groups, drawings, colors, icons, layers and templates | Nothing |

## Add Devices

Click an item under `Nodes & Objects`, in the left column, or drag it to the
canvas. `Device` has default settings, and the five
[built-in templates](reference.md#built-in-templates) under `Templates` fill
in more. An external device is hardware, such as a PLC: phēnix starts no VM
for it, and its interfaces say which VLANs the hardware is on (see
[External Nodes](../configuration.md#external-nodes)).

## Networks

To add a network, click `Switch` under `Nodes & Objects`, set its `Name` in
the Inspector, and click `Apply`. Renaming a network changes the VLAN of each
interface on it.

A network can also have a `Subnet`, a `Gateway`, and a `VLAN Alias` (1 to
4094) for a
[published experiment](publishing.md#publish-a-topology-and-an-experiment). A
new network gets a suggested subnet, which you can change or clear. With a
subnet, each static interface you connect gets the
[next free address](details/diagrams.md#subnets-and-addresses), and
`Assign addresses` fills in the ones that have none.

![Network CORP in the Inspector after you enter a Subnet and a Gateway, with the Assign addresses button.](../images/builder/inspector-network-subnet.png){ width="352" }

## Connect an Interface

To connect `ws-03` to CORP, use any of these:

- Drag from the `+` handle under `ws-03` (which adds a new interface), or
  from an unconnected connection point on its side, to the CORP switch.
- Select `ws-03`, click `Add connection` in the Inspector header, pick the
  switch `CORP (CORP)`, and click `Connect`.
- In the Inspector, click `Add interface` under `Network`, enter `Address`
  `10.10.20.103` and `VLAN` `CORP`, and click `Apply`.

![The Add a Connection dialog for ws-03, with Add a new interface and Switch CORP.](../images/builder/connect-dialog.png){ width="496" }

CORP has no subnet, so type the address of `eth0` yourself or give CORP a
subnet first. A typed VLAN never gives an address, and one that names no
network leaves the interface unconnected.

To disconnect an interface, click `Disconnect` next to it under
`Connection Points`, or select the connection and press <kbd>Delete</kbd>
(<kbd>⌫</kbd> on macOS). The interface stays with no VLAN, which blocks
publishing until you connect or remove it. To hide the connections on your
canvas only, turn off `Show connections` in `Settings`.

## Edit Device Settings

Change a device's fields in the
[Inspector or the Node Editor](editor.md#editing-a-node), then click `Apply`.
Changing an interface's `Interface Kind` clears the interface, so set the
kind first. `Routes` and `Firewall Rulesets` are under `Network`, and the
`vrouter` app applies them on a Router or Firewall at the start of the
experiment. Labels and annotations are under `More Settings`.

`Sound Device` in the `Diagram` section of the Inspector sets the
[sound device](../vms.md#sound) of the topology, and a device can have its own
under `Hardware`. Publishing writes both.

To duplicate a device, select it and press <kbd>Ctrl</kbd>+<kbd>D</kbd>
(<kbd>⌘</kbd>+<kbd>D</kbd> on macOS). The copy, such as `historian-01-2`,
keeps every setting but not its connections, so you'll get a warning until
you connect it and give it its own address.

## Groups

A group is a box with a title around nodes. Its nodes move with it, and
publishing ignores it. To group nodes, select them, then click `Group` in
the toolbar. `Ungroup` deletes the group and keeps its nodes. Dragging a
node onto a group doesn't put it in: use `Move to group` in the Inspector
header.

`Auto-group` in the toolbar makes groups for you: `By network`, `By name`
(hostnames that share a stem, such as `web-01` and `web-02`), or by a
[name pattern](details/diagrams.md#grouping-by-a-name-pattern) that you
enter.

![The open Auto-group menu of the riverside-water draft, with By network, By name and By name pattern….](../images/builder/auto-group-menu.png)

## Notes and Drawings

A note is text on the canvas. Rectangles, circles, icons and lines are
[drawings](details/diagrams.md#shapes-icons-and-lines), and they take no
connections. Publishing ignores them all. Add one under `Nodes & Objects`,
then set the `Text` of a note, or the `Label` and other fields of a drawing,
in the Inspector.

![The pump station with drawings: a labeled rectangle and circle, a Cell tower icon, and two labeled lines.](../images/builder/drawings.png)

## Colors, Line Styles and Icons

Most things on the canvas have
[color fields](details/diagrams.md#colors-and-line-styles) in the Inspector,
and a switch's `Edge Color` colors its whole network. A `Line Style` of
`Auto`, on a network or a single connection, picks a pattern from the
network's order in the diagram, so networks differ even without color.

![The Icon menu of edge-rtr, with the built-in icons and a check mark on Router.](../images/builder/icon-menu.png){ width="352" }

The [`Icon`](reference.md#built-in-icons) of a device, group or icon drawing
is only a picture and changes no setting. To use your own image, see
[Custom Icons](templates.md#custom-icons).
[`Icon Size`](details/templates.md#icon-size) in the `Diagram` section of the
Inspector draws icons `Small`, `Medium` or `Large`, and a device, switch or
group can have its own size.

## Layers

A layer has an ID from 0 to 99 and a label, and can have an icon, a color
and node matchers. Layers are only for the picture, and an import sets
none. To put a device or switch at a layer, select it and pick one under
`Layer` in the Inspector. A
[node matcher](details/layers.md#node-matchers) does this for you by the
device's fields, for example hostnames that start with `plc-`.
`Edit layers…` under `Layer` opens the layers editor.

![The layers editor of Lakeside Water Treatment, linked to a layer set, with a row for each of its layers.](../images/builder/layers-dialog.png){ width="752" }

A [layer set](details/layers.md#layer-sets) is a reusable list of layers in
the server's library. In the layers editor, `Use a Layer Set` gives the
diagram a linked copy of a set, and `Save to layer set` saves your changes
back as its next version.

### Example: The Purdue Model

The built-in set
[`Purdue Model`](reference.md#purdue-model-layer-set) has a layer for each
Purdue level. To use it, open the layers editor, pick
`Purdue Model (built-in)` under `Use a Layer Set`, and click `Apply`. To see
it in a full diagram, upload
[lakeside-treatment.builder.json](examples/lakeside-treatment.builder.json)
and pick `By layer` in the layout menu.

![Lakeside Water Treatment after By layer, with mail-01 at the top and the field devices at the bottom.](../images/builder/lakeside-by-layer.png){ width="476" }

## Layouts

![The layout button in the toolbar, set to ELK layered.](../images/builder/layout-button.png){ width="158" }

The layout menu in the toolbar arranges the whole diagram:

| Layout | What it does |
|---|---|
| `Network cards` | A card for each network, the devices in columns beside the switch. |
| `ELK layered` | Clusters each network's switch with its devices, left to right. |
| `By layer` | Puts the [layers](details/diagrams.md#by-layer) from top to bottom, highest ID first. |
| `Dagre` | Devices beside their switch, networks along the connections. |
| `Standard` | Every device in a row above the switches. |

`ELK layered` suits most diagrams. Layouts keep groups together, and right
after a layout runs, the menu offers `Restore previous layout`.

## Arrange by Hand

Drag a node or several selected nodes, press <kbd>Shift</kbd> with an arrow
key to move them 10 pixels, or enter `X` and `Y` under `Position` in the
Inspector and click `Move`. Turn on
[`Snap to grid`](details/diagrams.md#the-grid) (off by default) to put the
nodes you drag or add on the grid.

## Copy, Paste, Delete and Undo

`Copy` and `Paste` work between drafts opened in the same browser tab. A
connection is pasted only along with both of its nodes, so copy a device
together with its switch. Deleting a device also deletes its connections.

`Undo` and `Redo` only reach the changes since you opened the draft in this
tab. To go back further, use [Draft History](drafts.md#draft-history).

## Scenarios

A diagram lists up to 20 Scenario configs, and an
[experiment published](publishing.md#publish-a-topology-and-an-experiment)
with the topology uses one of them. To add the stored scenario
`riverside-water`:

1. Click `Scenarios` in the toolbar.
2. Under `Scenarios of This Diagram`, check `riverside-water`.
3. Click `Save scenarios`.

![The Scenarios dialog with four scenarios, each with a checkbox, View and Edit.](../images/builder/scenario-dialog.png)

Checking a scenario doesn't change it on the server. The same dialog can
also [edit, create and upload scenarios](details/scenarios.md#scenarios).
It writes those changes to the server right away, and `Cancel` doesn't undo
them.

## Included Topologies

`riverside-water` includes the topology `corp-services`, so the diagram
shows `dns-01` and `ntp-01` as included devices. You can move them, but you
can't edit, delete or connect them, or rename their network. To change
`dns-01`, change `corp-services` and import `riverside-water` again.

![dns-01 selected in the riverside-water draft, with its dashed border and the text Included from corp-services. The Inspector shows Combine into a new draft.](../images/builder/included-device.png)

To edit them in the diagram itself, select one and click
`Combine into a new draft` in the Inspector. That opens a
[new draft](details/scenarios.md#making-included-devices-editable) with them
as normal devices, which publishes as a new topology.

## See Also

- [Building a Diagram: Details](details/diagrams.md): addressing, drawings,
  colors and layouts in depth.
- [Layers: Details](details/layers.md): node matchers, layer sets and the
  layers editor.
- [Limits](reference.md#limits): the limits of layers, patterns, icons and
  scenarios.
- [Topology](../configuration.md#topology): the Topology config that
  publishing writes.
