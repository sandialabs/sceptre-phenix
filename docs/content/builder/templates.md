# Templates and Icons

A device template holds everything a new device starts with: its icon,
colors, layer and the whole node spec. A custom icon is an image of your own
on a device, a group or an icon drawing.

## Where Templates Live

| Place | What it is |
|---|---|
| `This Diagram` | Templates saved in the diagram, which go everywhere the diagram goes. |
| `Library` | One library on the phēnix server, shared by all its users. |
| `Built-In` | Five read-only templates (see [Built-in Templates](reference.md#built-in-templates)). |
| `Server` | Read-only collections from template files that an administrator put on the server. |

## Add a Device From a Template

Under `Templates` in `Nodes & Objects`, click a template or drag it onto the
canvas.

![Templates with the sections This Diagram, Riverside lab, Server: Example Plant Templates and Built-In, and the menu of a template open.](../images/builder/palette-templates.png){ width="240" }

The new device gets the template's hostname (with a number after a name that
is taken, such as `plc-2`), icon, icon size and layer, and a connection point
for each interface, but no connections. Later changes to the template don't
change the device. A library or server template also adds a linked copy of
itself to `This Diagram`.

## Make a Diagram Template

To save `ws-01` of Riverside Water as a template of the diagram:

1. Select `ws-01` on the canvas.
2. Click `New device template`, the `+` beside `Templates`.
3. Change `Template Name` from `ws-01` to `Engineering workstation`.
4. Enter `CORP workstation with CAD tools` in `Template Description`.
5. Click `Save to diagram`.

The template keeps everything of the device except its connections, and
`Undo` reverses the save. With no device, or several nodes, selected, it
starts from a plain device.

![The New Device Template editor made from ws-01, with its template fields, Node Fields and Save to diagram.](../images/builder/template-editor.png)

In the template's menu, `Save to library` adds a copy to the library and
links the template to it. `Delete` doesn't ask first, but `Undo` brings the
template back.

## Linked Templates

A linked template is a diagram template copied from a library or server
template. A mark under it, such as `Update available` or
`Deleted from library`, says that its source changed.

`Update` copies the newer version into the diagram template. It asks first,
because an update replaces your own changes to the template. Devices made
from the template don't change. `Unlink` ends the link and keeps the template
as it is.

## The Template Library

Click the `Node Templates` tab on the drafts page, or
`Node Templates library` beside `Templates` in the editor.

![The Node Templates tab with the collection Riverside lab and its five template cards.](../images/builder/node-templates-tab.png)

`Show` picks the list: all library templates, the ones with missing disk
images, a collection, the built-in templates, or a server collection. To
change a read-only template, `Duplicate` it into the library.

`Save` in the template editor sends the template to the server, so `Undo`
can't reverse it. `Delete` deletes the template for all users. Diagrams keep
their copies, which then show `Deleted from library`.

A collection is a named group of library templates, and a template can be in
several. To make one, click `New collection`. To fill it, select templates
under `All library templates`, then pick the collection in
`Add to collection`.
`Delete collection` keeps the templates.

## Template Files

A template file holds one collection of templates, as YAML or JSON, with a
copy of each custom icon that its templates name and the server has.
`Download` on a card, `Download selected` and `Download collection` each save
one, and `Import templates` on the `Node Templates` tab reads one.

![The Import Templates dialog with node-templates.yaml as the Template File, the description of the file, and Cancel and Import.](../images/builder/template-import.png){ width="592" }

The imported templates go into a new collection named after the `name` in
the file. For the format, see [File Formats](reference.md#file-formats) and
the example [node-templates.yaml](examples/node-templates.yaml).

Each template file in the
[template directory of the server](administration.md#template-files-on-the-server)
becomes a read-only collection, shown as `Server:` and its name.
`Duplicate collection` copies it into the library, where you can change it.

## Custom Icons

All users of the server share one icon library. To use a custom icon:

1. Select the device, the group or the icon drawing.
2. In the Inspector, click `Icon`.
3. Select `Custom icon…` at the end of the list.
4. In the `Custom Icons` dialog, click `Use` on a listed icon, or click
   `Upload icon…` and select an image file.
5. For an upload, enter the icon name, then click `Add icon`.

![The Custom Icons dialog with Upload icon… and five server icons, such as plc, pump and valve, each with Use and Rename.](../images/builder/custom-icons-dialog.png){ width="624" }

A custom icon keeps its own colors in both themes, so use an image that is
clear on light and dark backgrounds.
[Uploading an Icon](details/templates.md#uploading-an-icon) lists the files that
`Upload icon…` takes.

The `Icons` tab of the drafts page lists the built-in and server icons, and
deletes the ones that users uploaded. A renamed icon keeps working under its
old name. Deleting an icon changes no diagram: its nodes show their built-in
icon until someone uploads an icon of that name.

A Builder JSON or YAML download
[carries a copy](details/templates.md#the-diagram-and-its-icons) of each icon
that the diagram names, so it shows them on another server.

## See Also

- [Templates and Icons: Details](details/templates.md): the rules and the
  less common operations.
- [Limits](reference.md#limits): how many templates, collections and icons
  fit in a diagram, the library and a template file.
- [Diagrams](diagrams.md#add-devices): the other ways to add devices.
- [Disks](../disks.md): the disk images that templates boot from.
