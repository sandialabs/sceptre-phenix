# Building a Diagram: Details

These are the rules that [Diagrams](../diagrams.md) leaves out. The
examples use the Riverside Water draft of the
[example lab](../tutorial.md#the-example-lab).

## Adding Switches and Networks

A network can have more than one switch, after a paste for example.
`Remove network` in the command palette deletes a network with all its
switches and connections.

![The Inspector for network CORP, with VLAN Alias 120 not yet applied. A note says that CORP cannot be renamed.](../../images/builder/inspector-network.png){ width="352" }

Deleting the last switch of a network deletes the network too, unless an
unconnected interface still names it in its `VLAN`. The checks then warn
that the network has no switch. A diagram that you open or upload keeps all
its networks.

### Subnets and Addresses

A network's `Gateway` must be a host address of its `Subnet`, such as
`10.1.0.1` in `10.1.0.0/24`. Publishing writes neither field to the
topology. Builder uses them to give addresses to static interfaces
(`Interface Kind` `Static or OSPF`) that have none. It never changes an
existing address, or a device from an included topology.

An assigned address is the next free host address in the subnet: not the
gateway, and not used by another interface on the network. The interface
also gets the subnet's prefix length as its `Mask`, and an interface with
no `Gateway` of its own gets the network's gateway.

Routers (devices of type Router or Firewall) get their addresses first, and
never a `Gateway` of their own. The first router interface gets the
network's gateway address, unless another interface has it. On a network
with no gateway, the address that this interface gets becomes the network's
`Gateway` in the same step.

The suggested subnet of a new network is the first `10.N.M.0/24` that
overlaps no subnet and holds no address of the diagram, so in an empty
diagram it's `10.1.0.0/24`. A network that you import or upload keeps its
own subnet, or has none.

![The Inspector for network CORP with Subnet 10.10.20.0/24, Gateway 10.10.20.1 and the Assign addresses button.](../../images/builder/inspector-network-subnet.png){ width="352" }

Builder assigns addresses on connect, paste and duplicate, unless you turn
off `Assign addresses on connect` in [Settings](editor.md#settings).
`Assign addresses`, in a switch's Inspector or in the command palette,
fills in a whole network from its applied `Subnet`, as one `Undo` step. A
static interface without an address stops `Apply` of its device.

## Connecting Interfaces

Dragging from one device to another adds a switch between them, with a new
network and a suggested subnet. While the connections are hidden on your
canvas, you can still drag from a connection point to connect it.

Applying a network's name in an interface's `VLAN` connects the interface
to the first switch of that network:

- The VLAN matches a network name in any letter case, and the name of
  another network moves the connection.
- A renamed interface keeps its connection as long as its VLAN names the
  same network.
- If you remove one interface and add another in the same `Apply`, the new
  one doesn't inherit the old connection. Only a VLAN that names a network
  connects it.

## Device Settings

- The interfaces of an external device are always static.
- `Generate a random MAC address` writes a locally administered unicast
  address that no other interface in the diagram uses.
- The `vrouter` app configures the interfaces, routes and rulesets of a
  Router or Firewall only (see [vrouter App](../../apps.md#vrouter-app)).
  For a VyOS router such as `edge-rtr`, set `OS Type` to `vyos` and the
  drive's `Image` to `vyos.qc2`.

Builder reads an annotation value as YAML: `true`, `false` and numbers
become those values, and `["8080:80"]` is a list. Apps read annotations to
configure a node (see [Apps](../../apps.md)).

![The Labels and Annotations of web-01: the labels role web and zone dmz, and the annotation phenix/startup-autotunnel with 8080:80.](../../images/builder/inspector-labels.png)

## Groups

A group is never smaller than its members need. Auto-group has these
rules:

- It groups only devices and switches that are in no group. With a
  selection, it groups only the selected ones.
- A group needs at least two members.
- `By network` puts a device on several networks with the smallest one.
- `By name` leaves switches out.

Afterwards, Auto-group arranges the diagram with the draft's layout so the
groups don't overlap, and `Undo` removes the groups.

### Grouping by a Name Pattern

`By name pattern…` takes a JavaScript regular expression, and matches it
against each device hostname and switch name. The dialog explains how the
matched text makes the groups. Two more examples:

- `^(\w+)-(east|west)` groups by the part of the name before the site.
- `-(\d)\d$` groups by the tens digit of the number at the end.

The dialog remembers your last pattern in this browser until you log out.
The pattern isn't saved in the diagram or sent to the server. For the
limits of a pattern, see [Limits](../reference.md#limits).

## Shapes, Icons and Lines

![The pump station with drawings: a rectangle labeled Pump house, a circle labeled Reservoir, a Cell tower icon, and two labeled lines.](../../images/builder/drawings.png)

- A line joins no node or network, and has 2 to 64 `Points`.
- Rectangles, circles and lines always stay under devices and switches, so
  they never hide a device or its connection points.
- Layouts don't move a drawing. A drawing in a group moves with the group,
  and a layout that makes the group smaller keeps the drawing inside it.

To reshape a line, drag the handles on its ends and bends, and double-click
the line to add a bend. A clicked handle also moves with the arrow keys,
and <kbd>Delete</kbd> removes its point. Without a mouse, edit the `Points`
in the Inspector.

## Colors

- `Edge Color` of a switch colors the network: its connections, and the
  outline of its switches. The `Color` of a connection replaces it for that
  connection. These two, and the `Color` of a note or a group, take any CSS
  color.
- `Outline Color` and `Fill Color` (of a device, a switch, a rectangle or a
  circle) and the `Color` of a line take `#rrggbb` only: no color names,
  short forms or transparency.

A switch's `Outline Color` and `Fill Color` belong to that switch, so two
switches of one network can differ. The outline of a device or a switch
uses the first of these that applies: its own `Outline Color`, its layer's
color in a diagram that [colors outlines by layer](layers.md#layers) and,
for a switch, its network's color. A new network gets the suggested color
that the fewest networks use.

## Line Styles

On a connection, `Auto` follows its network. A pattern can repeat on
several networks, but a connection's label and switch still name its
network.

## Layouts

The layout menu shows the layout that last arranged the draft. Imported,
uploaded and blank drafts start at `Default`, and an import puts its
devices in rows on a grid, with the switches below them.

![The layout menu, with a check mark at ELK layered.](../../images/builder/layout-menu.png){ width="296" }

A layout gives the same result every time for the same diagram and
selection, and keeps other nodes out of a group. `Restore previous layout`
stays in the menu until you make another change. Publishing and a Topology
YAML download ignore positions and layouts.

Here's Metro Campus
([`metro-campus.topology.yaml`](../examples/metro-campus.topology.yaml)),
42 devices on 7 networks, after the import and then after `ELK layered`:

![Metro Campus as imported: devices in rows on a grid, the switches below them, and long connections across the diagram.](../../images/builder/metro-default.png)

![Metro Campus after ELK layered: each switch with its devices, in clusters from left to right.](../../images/builder/metro-elk.png)

### By Layer

`By layer` stacks the diagram by [layer](layers.md#layers), highest ID at
the top. Only IDs count, so an ID that isn't in the diagram's layer list
works too.

- A device or switch without a layer goes to the layer of the nearest
  connected node that has one, the higher one on a tie.
- A connected node that no layer reaches goes below every layer, and an
  unconnected node, such as a note, goes at the bottom.
- A group sits at the layer of its highest member, with its members in
  layer order inside it.

If no device or switch has a layer, and within a single layer, the layout
starts from a top node and puts every other node below the node that leads
to it. The top node is the selected device or switch, else a firewall, else
a router, else the switch with the most connections. Firewalls and routers
are found by icon or node type. Unless you select it, an external device
is never a top node, because hardware such as a PLC usually sits low in a
plant.

## The Grid

`Grid Size`, in the Inspector with nothing selected, belongs to the
diagram: a whole number of pixels from 4 to 200, 16 for a new diagram.
`Snap to grid` belongs to your browser, so each user has their own.

Nodes moved with <kbd>Shift</kbd> and an arrow key don't snap to the grid,
and holding the keys down makes one `Undo` step. A move by hand doesn't
change the layout shown in the layout menu.

## Copy, Paste, Duplicate and Delete

`Copy` and `Paste` use Builder's own clipboard, not the system clipboard,
and `Duplicate` leaves that clipboard as it is.

- A pasted device gets a free hostname, such as `server-2`, and keeps its
  addresses. The checks warn about a shared address once the copy is on the
  same network.
- `Duplicate` with only connections selected does nothing.
- Copying a group copies the nodes in it.

## Undo and Redo

Each change is a snapshot of the draft on the server, so `Undo` moves the
draft itself back. `Undo` and `Redo` don't reach past your last restore
from [Draft History](drafts.md#draft-history).

!!! warning
    After an undo, a new change deletes the snapshots that you undid,
    including any that other users saved after them (see
    [Draft History](../drafts.md#draft-history)).

## See Also

- [Checks and Preflight: Details](checks.md): the warnings and errors of a
  diagram.
- [Publishing: Details](publishing.md): what blocks publishing, and what a
  publish writes.
