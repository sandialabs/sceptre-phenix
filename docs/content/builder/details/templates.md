# Templates and Icons: Details

These are the rules of node templates and icons that
[Templates and Icons](../templates.md) leaves out. For each limit of
templates, collections, template files and icons, see
[Limits](../reference.md#limits).

## Templates in the Editor

![Nodes & Objects with the Templates sections This Diagram, Riverside lab and Server: Example Plant Templates, and the menu of a template open.](../../images/builder/palette-templates.png){ width="240" }

A device made from a template also:

- Has an empty VLAN on each interface whose VLAN names a network of the
  diagram. Other VLAN text stays.
- Uses the template's icon size, or else the diagram's (see
  [Icon Size](#icon-size)).
- Shows a layer that the diagram doesn't have as "Layer N" (see
  [Layers](layers.md#layers)).
- Doesn't take the `Template Description`, and has no link to the
  template.

The linked copy that a library or server template adds goes in with the
device as one change. Builder adds no copy for a built-in template, to a
diagram that already has the copy, or to a diagram that already holds 50
templates.

Builder reads the library again each time it reads the drafts lists, a
draft opens, you come back to the editor's window, or you change the
library, so another user's change shows up then. If a read fails,
`Templates` still lists the templates of the last read that worked. A
library that a newer version of phēnix saved can't be read: open it with
the phēnix version that saved it.

## Diagram Templates

A template made from a device empties the VLAN of each interface, and takes
in the Inspector changes that you haven't applied yet. A template made with
no device selected starts from a plain device (hostname `device`, image
`ubuntu.qc2`) with no name. A diagram holds at most 50 templates.

For a template with a custom icon, `Save to library` first sends the
diagram's own copy of the icon to the server's icon library (see
[The Diagram and Its Icons](#the-diagram-and-its-icons)). If that fails,
Builder still saves the template and tells you why.

Diagram templates are part of the Builder document, so a Builder file holds
them, and a linked template keeps its link in `source` (see
[Builder JSON and YAML](import-upload-download.md#builder-json-and-yaml)).
Publishing never writes them to a Topology config.

### The Template Editor

![The New Device Template editor made from ws-01: the template fields on the left, the Node Fields on the right, and Save to diagram.](../../images/builder/template-editor.png)

- `Template Name` and `Template Description` are one line each: a pasted
  line break or tab becomes a space. Two templates can share a name.
- `Node Fields` has the Inspector's fields, with the same checks.
  `Hostname` is the name that new devices start from.
- `Icon Size` `Diagram default` uses the size of the diagram that the
  device goes into.
- `Layer` offers the diagram's layers for a diagram template. For a library
  template it offers the server's default layer set, or the placeholder
  layers on a server with no default set.

## Linked Templates

Adding a device from a library or server template gives the diagram a
linked template, and so does `Save to library`. Each time a draft opens or
Builder reads the library, it compares the linked template with its source,
and marks a template whose source changed or is gone.

![Templates with the section This Diagram (2): Workstation and Server, each with the mark Update available and an Update button.](../../images/builder/palette-template-update.png){ width="240" }

![The Template Updates notice in the Inspector, with an Update button for Workstation and for Server, and Update all.](../../images/builder/inspector-template-updates.png){ width="352" }

An update gives the diagram template the name, the description and the
device fields of its source, as one change that `Undo` can reverse.
`Unlink` doesn't ask first, and is also one change. You can change a linked
template in the diagram and keep the link.

## The Template Library

The server keeps one template library, which no user owns: at most 200
templates in at most 50 collections. Each Builder user sees the same
templates and collections, and can add, change and delete them (see
[The Libraries](../administration.md#the-libraries)). Only the built-in
templates and the server collections are read-only, for administrators
too. A device made from a built-in template adds no template to the
diagram.

Scripts use the library through the [REST API](administration.md#api). Each
template and collection names the user who added it (`createdBy`) and the
user who last changed it (`updatedBy`).

- If someone changed a template after you opened it, the template editor
  tells you. Click `Save` again to replace their version, or `Cancel` to
  keep it.
- `Delete` also takes the template out of each collection. If someone
  changed the library after the tab read it, `Delete`, `Delete collection`
  and `Delete selected` delete nothing, and the tab shows the library as it
  is now. Look at it, then delete again.

The tab compares each template's drive images with the server's disk images
by file name, with the same case, as the drive image check of a diagram
does. Built-in and server templates get the warning too, but
`Templates with missing images` lists only library templates. If your role
can't list disk images, or the server lists none, no card shows the
warning.

## Downloading and Importing Templates

A download writes the format that `Import templates` and the phēnix server
read, so you can import the file on another server, or put it in the
template directory of a server (see [Server Collections](#server-collections)).

Each download is a YAML file of one collection, named after the template,
the list (such as "Library") or the collection that you download. The file
name comes from that name, such as `plant-floor.templates.yaml`. Template
names in a file must differ in more than case. For a library that holds
"PLC" and "plc", the download keeps the first and numbers the others, such
as "plc (2)".

The example file [node-templates.yaml](../examples/node-templates.yaml)
has three templates and no icons. A template file has these keys:

- `$schema` (required) names the format.
- `name` (required) and `description` describe the collection, each on one
  line.
- `templates` (required): each has a `name`, an optional `description`, and
  a `device` with the fields that the template fills in. Templates have no
  IDs: the place that keeps a template gives it one.
- `icons` (optional) holds copies of custom icons by name, each a PNG in
  base64. A download puts in a copy of each custom icon that its templates
  name and the server has. A template can also name an icon that the file
  doesn't carry, which the server's icon library must then hold.

YAML anchors and aliases (`&name`, `*name`) aren't allowed.

An import puts the file's custom icons in the server's icon library first.
If an icon can't go there, the import continues, and the dialog tells you
what happened. The new collection takes the name in the
file, with a number added for a name that the library already has, such as
"Plant floor (2)". The server refuses an import into a library that already
holds 50 collections, and an import that takes the library past 200
templates.

## Server Collections

phēnix reads each template file in the server's template directory at
startup, as one collection (see
[Template Files on the Server](administration.md#template-files-on-the-server)).
After an administrator changes a template file and restarts the server, the
linked copies of its templates show `Update available`.

Here the template directory holds the example file
[node-templates.yaml](../examples/node-templates.yaml):

![The Node Templates tab showing the read-only server collection Example Plant Templates and its cards PLC, HMI and Plant router.](../../images/builder/templates-server.png)

## Icons

### Icon Size

A new diagram uses `Small`. Nodes stay the same size whatever the icon
size, so text that doesn't fit ends with an ellipsis. Downloads draw icons
at their sizes, or at your `Node Icon Size` setting.

![Three devices with a Small, a Medium and a Large icon. Long text ends with an ellipsis.](../../images/builder/icon-sizes.png)

### Custom Icons

A switch or a note can't show a custom icon. All users of the server share
one icon library of up to 2,000 custom icons, and the built-in icons don't
count.

![The Custom Icons dialog with Upload icon…, Filter Icons, and the server icons plc, pump and valve, each with Use and Rename.](../../images/builder/custom-icons-dialog.png){ width="624" }

A node stores only the name of its custom icon, and shows the server's icon
of that name. If the server has none, because someone deleted it or the
diagram came from another server, the node shows its built-in icon.

On the `Icons` tab, a built-in icon downloads as a 96 by 96 pixel PNG named
after its key, such as `router.png`: a dark icon on a clear background,
meant for light backgrounds. A server icon downloads as the server stores
it.

### Uploading an Icon

`Upload icon…` takes a PNG, JPEG, GIF, WebP or SVG file of up to 5 MiB. The
browser converts it to a PNG of at most 96 by 96 pixels, and keeps its
proportions. Small pictures aren't enlarged, but an SVG is drawn as large
as an icon can be. Builder doesn't load style sheets, images or fonts from
outside an SVG file, so those parts are missing from the icon.

A name is unique on the server regardless of case, and the first upload of
a name keeps it. The server refuses a name that it already has for a
different image, and names the uploader.

### The Diagram and Its Icons

A draft normally only names its icons. A Builder JSON or YAML download
carries a copy of each icon that the diagram names (up to 50), so the file
shows its icons on another phēnix server. An icon that the server doesn't
have is left out, and the download says so.

An upload of a file that carries icons adds each icon that the server
doesn't have to the library, as uploaded by you. So does `Edit as a draft`
on the diagram of a topology that was read from its Builder file. A copy of
an image that the server already has under that name is dropped. If the
server has a different image under that name, or couldn't take the icon,
the draft keeps its own copy and tells you. `Add to server` in the
`Custom Icons` dialog adds a kept copy later.

Copy and paste carry the diagram's copies of the nodes' icons, even into
another diagram in the same browser tab.

### Renaming and Deleting Icons

Icons that the server added from a template file can't be renamed or
deleted (see [The Libraries](../administration.md#the-libraries)).

A renamed icon keeps its old name as another name, so diagrams and
templates that use the old name still show it. An icon keeps at most 16 old
names. Past that, the server refuses a new name, so upload the image under
the new name instead. Renaming back to an old name still works.

!!! warning
    Deleting an icon also deletes its old names. Diagrams, templates and
    layer sets that use it, by any name, no longer show it, except diagrams
    with their own copy. The nodes keep the name, so uploading an icon
    under that name brings it back.

## See Also

- [Import, Upload and Download: Details](import-upload-download.md): the
  files that carry templates and icons between servers.
- [Schema](../../schema.md): the node spec that a template's device holds.
