# Import, Upload and Download: Details

The examples on this page use the [example lab](https://phenix.sceptre.dev/latest/builder/tutorial/#the-example-lab).

## Importing a Topology or Experiment

The phēnix server converts the config, so the diagram holds what phēnix reads from the config. A config file must name its config in `metadata.name`.

### Importing an Experiment

The import removes what phēnix added to the nodes when it created the experiment, so the devices read like topology nodes:

- Each empty or null field, except one that a topology must have, such as the `interfaces` of a network or the `vlan` of an interface. A 0 or false goes too, except in a field that can be unset, such as `snapshot` or the `cost` of a route.
- Each value equal to the phēnix default, also one that the topology set: `vm_type` kvm, `snapshot` true, `do_not_boot` false, `cpu` Broadwell, `vcpus` 1 and `memory` 512. External nodes keep these values, and `os_type` always stays.
- `bridge_set_in_topo`, and each interface bridge that phēnix set to the experiment's default bridge because the topology set none. A bridge that you change in the draft then stays in an experiment that phēnix creates from the published topology.

### Import Options

An Experiment has no import options. `Combine into one new topology` doesn't combine an included topology that you can't read, or that phēnix doesn't store: the draft keeps that include. With `Create a new topology as a copy`, included nodes stay read-only (see [Making Included Devices Editable](https://phenix.sceptre.dev/latest/builder/details/scenarios/#making-included-devices-editable)).

A copy or a combined draft links to no config, so later changes to the source topology, or to the combined topologies, don't reach the draft. It gets a diagram note that names the source, such as "Copied from riverside-water". `New Topology Name` follows the [config name rule](https://phenix.sceptre.dev/latest/builder/details/publishing/#publishing-a-topology), is at most 512 bytes, and can't be the name of an existing topology.

### From the Configs Page

| Topology                                     | Tag              | Viewer button         | What opens                                                                                              |
| -------------------------------------------- | ---------------- | --------------------- | ------------------------------------------------------------------------------------------------------- |
| Has a Builder diagram (`builder-doc`)        | `builder`        | `Open in Builder`     | The diagram, in a [draft](https://phenix.sceptre.dev/latest/builder/drafts/#the-published-diagrams-tab) |
| Has a legacy Builder diagram (`builder-xml`) | `builder legacy` | `Import into Builder` | The `Import` dialog, set to the topology                                                                |
| Has no diagram                               | None             | `Import into Builder` | The `Import` dialog, set to the topology                                                                |

The edit button of a `builder` topology, and `Edit` in its viewer, also open Builder, so a role that can't use Builder can't edit that topology. Other topologies, `builder legacy` ones included, open in the text editor.

### What an Import Keeps

- The devices of each included topology come after those of the config. Publishing writes the nodes in this order, which is the order in which phēnix starts the VMs.
- An interface without a VLAN, or with white space in its VLAN, isn't connected, because a network name can't contain white space.
- The annotation `phenix/vm-defaults`, and those whose names start with `builder-`, aren't kept. A draft keeps at most 100 annotations and 256 KiB of them, and the import warns about the rest.

## Uploading a Builder Document

A Builder document keeps everything, so a download and an upload give the same diagram. The `Published diagram` source opens the same draft as [`Edit as a draft`](https://phenix.sceptre.dev/latest/builder/drafts/#the-published-diagrams-tab). For the `Legacy Builder diagram or Topology` source, see [Converting a File](https://phenix.sceptre.dev/latest/builder/legacy/#converting-a-file).

## Downloading

`Download` works in every draft that you can open, read-only drafts and published diagrams included. For the file of each format, see [Download Formats](https://phenix.sceptre.dev/latest/builder/reference/#download-formats).

### Builder JSON and YAML

Builder JSON and Builder YAML hold the whole Builder document: everything on the canvas with its settings, position and look, the networks' `subnet` and `gateway`, the `scenarios`, the source of an import, the `metadata`, the `layers` and their `layerSet`, the device `templates`, and a copy of each custom icon that the diagram names (`icons`).

The `metadata` object is required. It holds only `id` (which each document needs), `name`, `description`, `notes`, and `createdBy`, `createdAt`, `updatedBy` and `updatedAt`. The server refuses a document with one of these fields outside `metadata`, or with another field in it. Publish writes no metadata to a config.

The server, never the editor, writes the last four fields. A new draft keeps the `createdBy` and `createdAt` that its document names, each save sets `updatedBy` and `updatedAt`, and Publish stores all four with the published diagram.

Note

Anyone who uploads a document or writes a Builder file can put any name in these fields, so trust them only as much as you trust those people.

### Topology YAML

`Topology YAML` is the Topology config that `Publish` writes for the diagram (see [What a Diagram Is](https://phenix.sceptre.dev/latest/builder/diagrams/#what-a-diagram-is)). The server makes and checks it the same way, but stores nothing. In the file, `metadata.name` is the name that the Publish dialog proposes, and the metadata has no annotations. `nodes` leaves out the devices of included topologies, which `includeTopologies` names.

If phēnix can't accept the config at all, the dialog shows the error and saves nothing. To store the topology with its diagram without a publish, name the Builder file in the config (see [A Builder File Beside a Topology](https://phenix.sceptre.dev/latest/builder/administration/#a-builder-file-beside-a-topology)).

### PNG and SVG

`PNG` and `SVG` draw the whole diagram on the background of the theme in use, with the longer side at most 4096 pixels. They leave out the selection, connection points, handles, warning marks and tooltips, and a custom icon whose image Builder can't read. The SVG holds the diagram as HTML in `foreignObject` elements, so only web browsers show all of it.

### draw.io

The file has one page, and changes in [draw.io](https://www.drawio.com/) don't come back to the diagram. Groups are containers whose nodes move with them, and connections keep their labels, colors, line styles and layout routes. The file includes the custom icons, and `Show node icons`, `Show node descriptions` and `Node Icon Size` apply.

Each device holds `hostname`, `type`, `os_type`, `image` (the first disk image), `vcpus`, `memory` and `interfaces` as data (in draw.io, `Edit` > `Edit Data`). The file holds no other settings, and no secrets.

### Gephi (GEXF)

`Gephi (GEXF)` saves the network as a graph for [Gephi](https://gephi.org/) and other tools that read GEXF 1.3:

- A node for each device and each network. All the switches of a network are one node, and notes, groups and drawings aren't nodes.
- An edge from each device to its network for each connection, labeled with the interface and its address, such as "eth0 10.10.30.20/24".
- The diagram's positions and colors. A device has its fill color, else its outline color, else the color of its type, and a network has its `Edge Color`. A color name such as `red` is dropped.

The settings of each device, network and interface become columns, such as `Hostname`, `IP address` and `Label: zone`. `VLANs (text)` holds the VLANs of a device with `|` between them, such as `INTERNET|DMZ|CORP`. The `Scenario apps` columns list the apps of the diagram's scenarios that run on each device. If the download can't read a scenario, the file has no app columns.

### Mermaid

`Mermaid` saves a [Mermaid](https://mermaid.js.org/) flowchart, which is text. To show it on a Markdown page, for example on GitHub or GitLab, paste the file into a `mermaid` code block.

A connection is labeled with the interface and the network, such as "eth0: CORP", or with its own label in place of the network. It is dotted unless its line style is solid. Mermaid places the nodes itself, so positions aren't in the file, and neither are colors, icons, notes, shapes and lines.

With its default limits, Mermaid 11 refuses a diagram of more than 500 connections or 50,000 characters. Builder saves the file anyway.

## Moving a Diagram With a Builder Package

### Downloading a Package

Nothing under `Builder Package` is checked at first. The file's `requirements` always list the diagram's `scenarios`, `topologies`, `templates` and `icons`, the `apps` of its scenarios, and the `files` that its devices and packaged configs name. `Disk-image requirements` adds the disk `images` that the devices boot from, each with its devices in `usedBy`. For an example, see [pump-station.package.yaml](https://phenix.sceptre.dev/latest/builder/examples/pump-station.package.yaml), with `Scenario configs` and `Disk-image requirements` checked.

The package lists, but doesn't carry, a config that doesn't exist or that your role can't read, and an included topology that names a file. A carried config has no creation and update times, and no `builder-*` annotations. The server refuses a package whose configs have such annotations.

### Uploading a Package

Each entry that the diagram needs has a status:

- `Present`: the server has it. For a config or an icon that the package carries, the server has one of that name with the same content. For a drive image, a server image has the same file name, in any path.
- `Missing`: the server doesn't have it. A disk image or an app that your role can't see also shows `Missing`.
- `Different`: the server has a config or an icon of that name with other content. Builder doesn't change it.
- `Not checked`: the server can't check it, for example because your role can't read that config, or can't list disk images or apps. With minimega not running, or with a listing that takes more than 10 seconds, the server checks no disk images. Files are never checked.

Builder creates the checked configs one at a time, and adds the missing custom icons to the server's icon library. If a config or an icon fails, it still creates the others, then names each failure before it opens the diagram. `Cancel` at that point opens nothing, but the created configs stay. The diagram names its scenarios and topologies as the file does, even the ones that you didn't create.

## Builder Documents and phenix config create

A Builder document isn't a config. `phenix config create`, `phenix config apply` and `phenix config diff` refuse one, and also a template file, a Builder package and a layer set file. The error names where the file goes:

```console
$ phenix config create pump-station.builder.json
Error: pump-station.builder.json is a Builder document, not a configuration. Upload it in Builder or send it to the Builder REST API (/api/v1/builder/drafts). Then publish it to create its topology
```

A shell pattern such as `examples/*` gives these commands each file of a directory, so use a pattern that leaves out the Builder files, such as `examples/*.topology.yaml`. From a script, use the Builder [REST API](https://phenix.sceptre.dev/latest/builder/details/administration/#api).

## See Also

- [File Formats](https://phenix.sceptre.dev/latest/builder/reference/#file-formats): each Builder file, its size limit and its JSON Schema.
- [Layer Set Files](https://phenix.sceptre.dev/latest/builder/details/layers/#layer-set-files): the file of a layer set.
- [Builder Documents in Files](https://phenix.sceptre.dev/latest/builder/details/administration/#builder-documents-in-files): topologies whose diagram phēnix reads from a Builder file.
- [Configuration](https://phenix.sceptre.dev/latest/configuration/#topology): the Topology config that an import reads and publishing writes.
