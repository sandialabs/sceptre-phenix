# Layers: Details

## Layers

A device or a switch is at one layer: the one you pick for it or, for a
device, the one that its fields match (see [Node Matchers](#node-matchers)).
A layer you pick beats a matched one. A matched layer counts everywhere a
picked one does: in the [By layer](diagrams.md#by-layer) layout, the node
counts of each layer, `Select nodes on layer` and the layer outlines. For
the limits on layers, labels and matchers, see
[Limits](../reference.md#limits).

A diagram with no layers of its own shows 7 placeholder layers, IDs 0 to 6.
In the layers editor, a new `ID` for a layer moves its devices, switches and
templates to that ID. Removing a layer leaves its devices and switches at
its ID, which then shows as "Layer N" in the `Layer` list.

To set the layer of several nodes at once, select them and pick
`Set layer of selection` in the command palette. Devices from an included
topology don't change.

With `Color node outlines with the layer color` (off by default), a device
or a switch with no `Outline Color` of its own takes the color of its layer
(see [Colors](diagrams.md#colors)).

## Node Matchers

A node matcher puts a device at its layer by one of the device's fields. It
has a field and a pattern, and a layer has one matcher for each field:

- The field is a path into the device's phēnix spec (the fields of the Node
  Editor): keys of letters, digits, `_` or `-` joined by dots, such as
  `general.hostname` or `network.interfaces.0.vlan`. A key of digits is a
  list index, from 0. For a list at the end of the path, one matching entry
  is enough.
- The pattern is a regular expression that matches anywhere in the value,
  and letter case counts. Use `^` and `$` to anchor it, as in `^plc-`.

A number or boolean matches as its text, such as `10` or `true`. An object,
a null value or a missing field never matches. When the spec has no
hostname, `general.hostname` matches the device's hostname. A switch has no
spec, so you must pick its layer.

The server and the browser must read the pattern the same way, so the
editor refuses lookarounds (`(?=x)`, `(?<!x)`), backreferences (`\1`,
`\k<name>`), flags such as `(?i)`, `(?P<name>…)`, the escapes `\c`, `\u`,
`\p`, `\A`, `\z`, `\Q…\E` and `\x{41}`, `[[:alpha:]]`, the empty class
`[]`, a class escape that ends a range (`[a-\d]`), and nested repeats that
make more than 1000 copies (`(a{500}){500}`).

The editor and the server also refuse a pattern that can take the browser
a very long time to match:

- A repeated group that has a repeat or `|` in it, such as `(a+)+`,
  `(a|aa)*` or `(\d{1,3}\.){3}`. An optional group such as `(a+)?` is fine.
  To match an IPv4 address, write each part:
  `^\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}$`.
- More than 3 unbounded repeats (`*`, `+` and `{n,}`, groups included), such
  as `a*a*a*a*b`. Bounded repeats such as `{1,3}`, and `*` or `+` inside a
  class or after a `\`, don't count.

When more than one layer matches a device, `Match Conflict Rule` decides,
and the lowest layer ID wins by default.

## Layer Sets

A layer set is a list of layers, plus the two options, in the server's
library. A diagram holds its own copy of a set's layers and options,
linked to the set and the version it came from, so changing the diagram's
layers changes only the copy.

- When the set has a newer version, `Update from layer set` copies that
  version, replacing your changes.
- When you've changed the copy and the set has no newer version,
  `Save to layer set` saves your layers and options as the set's next
  version. It also adds the custom icons of the layers that the server's
  icon library doesn't have.

### The Layers Tab

![The Layers tab with the cards Purdue Model, which is built in, and Lakeside plant zones, which is the default set.](../../images/builder/drafts-layers-tab.png)

The `Layers` tab of the drafts page is the library. Each save of a set
there gives the set its next version, and any Builder user can change the
server's default set.

Each `Blank diagram` starts with a linked copy of the default set. With no
default set, it starts with the placeholder layers. An imported or uploaded
diagram never uses the default set: it has the layers of its file, or the
placeholders.

## Layer Set Files

A layer set file holds one layer set of the library, as YAML or JSON. A
diagram carries its own layers in its Builder document, not in a layer set
file. `Download` on the card of a set saves a YAML file named after the
set, such as `purdue-model.layers.yaml`. `Upload layer set…` adds a file as
a new set, and numbers a name that the library already has.

```yaml
$schema: https://phenix.sandia.gov/schemas/builder/layersets/v1
name: Plant layers
description: Layers of the plant network.
iconKey: plc
matchConflict: lowest
layerOutlines: true
layers:
  - id: 1
    label: Control
    iconKey: plc
    color: '#db2777'
    matchers:
      general.hostname: ^plc-
  - id: 0
    label: Field
    iconKey: transmission
    color: '#dc2626'
```

- `$schema` (required) names the format. Its JSON Schema is at
  `/api/v1/schemas/builder/layersets/v1`.
- `name` (required), `description`, `iconKey` (a built-in icon) and `icon`
  (a custom icon) describe the set. The file leaves out the set's ID,
  version, times and users.
- `matchConflict` (`lowest` or `highest`) picks the layer of a device that
  the matchers of more than one layer match.
- `layerOutlines: true` colors node outlines with the layer color.
- `layers` (required): each layer has an `id` and a `label`, and can have
  `iconKey`, `icon`, `color` (`#` and 6 hex digits) and `matchers`. A
  download lists the highest layer ID first.
- `icons` (optional) holds a copy of each custom icon that the set and its
  layers name, at most 50. An upload adds them to the server's icon library
  first. If an icon fails, the upload still adds the set.

## See Also

- [Diagrams](../diagrams.md#example-the-purdue-model): a diagram that uses
  the built-in `Purdue Model` set.
- [Limits](../reference.md#limits): every Builder limit in one table.
- [Icons](templates.md#icons): the custom icons a layer can use.
