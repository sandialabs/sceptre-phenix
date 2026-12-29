# Diagrams

This page shows how to draw a diagram, using the Riverside Water draft of the [example lab](https://phenix.sceptre.dev/latest/builder/tutorial/#the-example-lab). Keep one idea in mind: a switch is one network, and a connection puts an interface on that network.

## What a Diagram Is

A diagram describes one Topology config, but publishing writes only some of it:

| In the diagram                                               | In the Topology config                              |
| ------------------------------------------------------------ | --------------------------------------------------- |
| A device                                                     | A node in `spec.nodes`, with its settings           |
| A switch                                                     | A network, whose name is the VLAN of its interfaces |
| A connection                                                 | An interface with the network's name as its `vlan`  |
| A device from an included topology                           | Nothing. `includeTopologies` names that topology    |
| Notes, groups, drawings, colors, icons, layers and templates | Nothing                                             |

## Add Devices

Click an item under `Nodes & Objects`, in the left column, or drag it to the canvas. `Device` has default settings, and the five [built-in templates](https://phenix.sceptre.dev/latest/builder/reference/#built-in-templates) under `Templates` fill in more. An external device is hardware, such as a PLC: phēnix starts no VM for it, and its interfaces say which VLANs the hardware is on (see [External Nodes](https://phenix.sceptre.dev/latest/configuration/#external-nodes)).

## Networks

To add a network, click `Switch` under `Nodes & Objects`, set its `Name` in the Inspector, and click `Apply`. Renaming a network changes the VLAN of each interface on it.

A network can also have a `Subnet`, a `Gateway`, and a `VLAN Alias` (1 to 4094) for a [published experiment](https://phenix.sceptre.dev/latest/builder/publishing/#publish-a-topology-and-an-experiment). A new network gets a suggested subnet, which you can change or clear. With a subnet, each static interface you connect gets the [next free address](https://phenix.sceptre.dev/latest/builder/details/diagrams/#subnets-and-addresses), and `Assign addresses` fills in the ones that have none.

## Connect an Interface

To connect `ws-03` to CORP, use any of these:

- Drag from the `+` handle under `ws-03` (which adds a new interface), or from an unconnected connection point on its side, to the CORP switch.
- Select `ws-03`, click `Add connection` in the Inspector header, pick the switch `CORP (CORP)`, and click `Connect`.
- In the Inspector, click `Add interface` under `Network`, enter `Address` `10.10.20.103` and `VLAN` `CORP`, and click `Apply`.

CORP has no subnet, so type the address of `eth0` yourself or give CORP a subnet first. A typed VLAN never gives an address, and one that names no network leaves the interface unconnected.

To disconnect an interface, click `Disconnect` next to it under `Connection Points`, or select the connection and press `Delete` (`⌫` on macOS). The interface stays with no VLAN, which blocks publishing until you connect or remove it. To hide the connections on your canvas only, turn off `Show connections` in `Settings`.

## Edit Device Settings

Change a device's fields in the [Inspector or the Node Editor](https://phenix.sceptre.dev/latest/builder/editor/#editing-a-node), then click `Apply`. Changing an interface's `Interface Kind` clears the interface, so set the kind first. `Routes` and `Firewall Rulesets` are under `Network`, and the `vrouter` app applies them on a Router or Firewall at the start of the experiment. Labels and annotations are under `More Settings`.

To duplicate a device, select it and press `Ctrl`+`D` (`⌘`+`D` on macOS). The copy, such as `historian-01-2`, keeps every setting but not its connections, so you'll get a warning until you connect it and give it its own address.

## Groups

A group is a box with a title around nodes. Its nodes move with it, and publishing ignores it. To group nodes, select them, then click `Group` in the toolbar. `Ungroup` deletes the group and keeps its nodes. Dragging a node onto a group doesn't put it in: use `Move to group` in the Inspector header.

`Auto-group` in the toolbar makes groups for you: `By network`, `By name` (hostnames that share a stem, such as `web-01` and `web-02`), or by a [name pattern](https://phenix.sceptre.dev/latest/builder/details/diagrams/#grouping-by-a-name-pattern) that you enter.

## Notes and Drawings

A note is text on the canvas. Rectangles, circles, icons and lines are [drawings](https://phenix.sceptre.dev/latest/builder/details/diagrams/#shapes-icons-and-lines), and they take no connections. Publishing ignores them all. Add one under `Nodes & Objects`, then set the `Text` of a note, or the `Label` and other fields of a drawing, in the Inspector.

## Colors, Line Styles and Icons

Most things on the canvas have [color fields](https://phenix.sceptre.dev/latest/builder/details/diagrams/#colors-and-line-styles) in the Inspector, and a switch's `Edge Color` colors its whole network. A `Line Style` of `Auto`, on a network or a single connection, picks a pattern from the network's order in the diagram, so networks differ even without color.

The [`Icon`](https://phenix.sceptre.dev/latest/builder/reference/#built-in-icons) of a device, group or icon drawing is only a picture and changes no setting. To use your own image, see [Custom Icons](https://phenix.sceptre.dev/latest/builder/templates/#custom-icons). [`Icon Size`](https://phenix.sceptre.dev/latest/builder/details/templates/#icon-size) in the `Diagram` section of the Inspector draws icons `Small`, `Medium` or `Large`, and a device, switch or group can have its own size.

## Layers

A layer has an ID from 0 to 99 and a label, and can have an icon, a color and node matchers. Layers are only for the picture, and an import sets none. To put a device or switch at a layer, select it and pick one under `Layer` in the Inspector. A [node matcher](https://phenix.sceptre.dev/latest/builder/details/layers/#node-matchers) does this for you by the device's fields, for example hostnames that start with `plc-`. `Edit layers…` under `Layer` opens the layers editor.

A [layer set](https://phenix.sceptre.dev/latest/builder/details/layers/#layer-sets) is a reusable list of layers in the server's library. In the layers editor, `Use a Layer Set` gives the diagram a linked copy of a set, and `Save to layer set` saves your changes back as its next version.

### Example: The Purdue Model

The built-in set [`Purdue Model`](https://phenix.sceptre.dev/latest/builder/reference/#purdue-model-layer-set) has a layer for each Purdue level. To use it, open the layers editor, pick `Purdue Model (built-in)` under `Use a Layer Set`, and click `Apply`. To see it in a full diagram, upload [lakeside-treatment.builder.json](https://phenix.sceptre.dev/latest/builder/examples/lakeside-treatment.builder.json) and pick `By layer` in the layout menu.

## Layouts

The layout menu in the toolbar arranges the whole diagram:

| Layout          | What it does                                                                                                                  |
| --------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `Network cards` | A card for each network, the devices in columns beside the switch.                                                            |
| `ELK layered`   | Clusters each network's switch with its devices, left to right.                                                               |
| `By layer`      | Puts the [layers](https://phenix.sceptre.dev/latest/builder/details/diagrams/#by-layer) from top to bottom, highest ID first. |
| `Dagre`         | Devices beside their switch, networks along the connections.                                                                  |
| `Standard`      | Every device in a row above the switches.                                                                                     |

`ELK layered` suits most diagrams. Layouts keep groups together, and right after a layout runs, the menu offers `Restore previous layout`.

## Arrange by Hand

Drag a node or several selected nodes, press `Shift` with an arrow key to move them 10 pixels, or enter `X` and `Y` under `Position` in the Inspector and click `Move`. Turn on [`Snap to grid`](https://phenix.sceptre.dev/latest/builder/details/diagrams/#the-grid) (off by default) to put the nodes you drag or add on the grid.

## Copy, Paste, Delete and Undo

`Copy` and `Paste` work between drafts opened in the same browser tab. A connection is pasted only along with both of its nodes, so copy a device together with its switch. Deleting a device also deletes its connections.

`Undo` and `Redo` only reach the changes since you opened the draft in this tab. To go back further, use [Draft History](https://phenix.sceptre.dev/latest/builder/drafts/#draft-history).

## Scenarios

A diagram lists up to 20 Scenario configs, and an [experiment published](https://phenix.sceptre.dev/latest/builder/publishing/#publish-a-topology-and-an-experiment) with the topology uses one of them. To add the stored scenario `riverside-water`:

1. Click `Scenarios` in the toolbar.
1. Under `Scenarios of This Diagram`, check `riverside-water`.
1. Click `Save scenarios`.

Checking a scenario doesn't change it on the server. The same dialog can also [edit, create and upload scenarios](https://phenix.sceptre.dev/latest/builder/details/scenarios/#scenarios). It writes those changes to the server right away, and `Cancel` doesn't undo them.

## Included Topologies

`riverside-water` includes the topology `corp-services`, so the diagram shows `dns-01` and `ntp-01` as included devices. You can move them, but you can't edit, delete or connect them, or rename their network. To change `dns-01`, change `corp-services` and import `riverside-water` again.

To edit them in the diagram itself, select one and click `Combine into a new draft` in the Inspector. That opens a [new draft](https://phenix.sceptre.dev/latest/builder/details/scenarios/#making-included-devices-editable) with them as normal devices, which publishes as a new topology.

## See Also

- [Building a Diagram: Details](https://phenix.sceptre.dev/latest/builder/details/diagrams/index.md): addressing, drawings, colors and layouts in depth.
- [Layers: Details](https://phenix.sceptre.dev/latest/builder/details/layers/index.md): node matchers, layer sets and the layers editor.
- [Limits](https://phenix.sceptre.dev/latest/builder/reference/#limits): the limits of layers, patterns, icons and scenarios.
- [Topology](https://phenix.sceptre.dev/latest/configuration/#topology): the Topology config that publishing writes.
