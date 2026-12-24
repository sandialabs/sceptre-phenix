# Import, Upload and Download

Builder uses three words for three tasks:

- `Import` makes a draft from a Topology or Experiment config, stored in
  phēnix or in a file.
- `Upload` opens a file that is already a diagram as a new draft: a Builder
  document, a Builder package, a published diagram or a legacy Builder
  diagram.
- `Download` saves the open diagram as a file, in one of eight formats or as
  a Builder package.

None of these changes a config, apart from `Create on this server` in a
[Builder package](#move-a-diagram-with-a-builder-package) upload. To write a
config, [publish](publishing.md) the draft.

## Import a Stored Topology

1. On the drafts page, click `Import`.
2. In `Source Name`, select `riverside-water`.
3. Click `Import`. The dialog shows 1 warning: the 2 devices from the
   included topology `corp-services` are read-only.
4. Click `Continue to editor`.

![The Import dialog: Stored config, Source Kind Topology, Source Name riverside-water, and the import options.](../images/builder/quickstart-import-dialog.png)

The draft gets the name of the config. An import without warnings opens the
editor straight away.

## Import an Experiment

Set `Source Kind` to `Experiment`, and select the experiment (such as
`riverside`) in `Source Name`. For a role that can list it, the draft lists
the experiment's stored scenario, never the copy in the experiment. The
experiment's VLAN aliases become the `VLAN Alias` of each network.

The import warns about what it doesn't keep: the VLAN range, and experiment
fields such as `baseDir`. Without a warning, it leaves out the files that
experiment apps injected into VMs at start, and the
[values that phēnix added](details/import-upload-download.md#importing-an-experiment)
as it created the experiment. The topology's own injections stay.

## Import a Config File

To import a file, set `Source` to `Config file` and choose a Topology or
Experiment config, for example
[pump-station.topology.yaml](examples/pump-station.topology.yaml). A draft
from a config file can only publish a new topology. It can't update a stored
config, not even one with the same name.

!!! note
    Builder keeps each `${NAME}` and `${NAME:default}` in the file as
    written. Unlike `phenix config create`, it never fills them in from the
    server's environment, so edit such values in the draft before you
    publish.

## Import Options

For a topology that includes other topologies, the dialog offers
`Keep included nodes read-only` (the default) and
`Combine into one new topology`, which copies the included nodes into the
diagram as ordinary devices. For a stored topology that you don't combine,
it also offers `Create a new topology as a copy`.

A copy or a combined import proposes a `New Topology Name` ending in `-copy`
or `-combined`, and its draft can't update the source topology.

## From the Configs Page

On the `Configs` page, the tag `builder` marks a topology with a Builder
diagram and opens it in Builder. A topology with no diagram, or with the
tag `builder legacy`, has `Import into Builder` in its viewer, which opens
the `Import` dialog set to that topology.

## What an Import Keeps

An import keeps every node, as a device with all of its settings, in the
order of the config. Each VLAN becomes a network with a switch, and each
interface connects to the switch of its VLAN. The config's annotations show
in the Inspector with nothing selected, but publishing doesn't write them.

A config has no positions, subnets or gateways. The import puts the devices
in rows on a grid with the switches below them (the `Default` layout), and
the networks get no subnet. A warning names
[every other change](details/import-upload-download.md#what-an-import-keeps).

## Upload a Builder Document

A Builder document is the file that `Download` > `Builder JSON` or
`Builder YAML` saves. To open one as a new draft:

1. On the drafts page or in the editor toolbar, click `Upload`.
2. In `Builder Document File`, choose the file, for example
   [pump-station.builder.json](examples/pump-station.builder.json).
3. Click `Upload`. The new draft has the name in the document.

![The Upload Diagram dialog with Source File, and pump-station.builder.json chosen as the Builder Document File.](../images/builder/upload-dialog.png)

`Source` can also be `Paste text`, `Published diagram`, or
`Legacy Builder diagram or Topology`, which converts a diagram of the
[legacy Builder](legacy.md). `Upload` refuses a config, which `Import` takes,
and a file over 5 MiB.

## Download

`Download` in the editor toolbar saves the open diagram in the format that
you click.

![The Download Diagram dialog: the diagram bounds, eight format buttons, the Builder Package options, and the saved file.](../images/builder/download-dialog.png)

[Download Formats](reference.md#download-formats) says what each file holds,
what opens it, and how it's named. Builder itself can't open a draw.io,
Gephi (GEXF) or Mermaid file.

`Topology YAML` also saves a diagram that can't be published yet, and lists
each reason, so it's a quick way to see what blocks publishing.
`phenix config create` stores the file as a topology without its diagram. To
store both, publish the draft.

## Move a Diagram With a Builder Package

A Builder package moves a diagram to another phēnix server. It's one JSON or
YAML file with the diagram, the configs and icons that you select, and a list
of everything else that the diagram needs there. It names disk images, apps
and files, but never holds them.

To download a package, select what it carries under `Builder Package` in the
`Download Diagram` dialog, then click `Builder package`.

To upload it on the other server:

1. Click `Upload`.
2. In `Builder Document File`, choose the package file.
3. Click `Upload`. The dialog lists each item that the diagram needs as
   `Present`, `Missing`, `Different` or `Not checked`.
4. For each missing config that you want, select `Create on this server`.
   Builder never replaces a config that the server has.
5. Click `Continue to editor`. Builder creates the selected configs, adds
   the missing icons, and opens the diagram as a new draft.

![The Upload Diagram dialog for pump-station.package.yaml: a scenario is Missing and in the package, three disk images are Missing, and the app ntp is Present.](../images/builder/package-upload.png)

## See Also

- [Import, Upload and Download: Details](details/import-upload-download.md):
  the rules and the less common cases.
- [File Formats](reference.md#file-formats): each Builder file, its size
  limit and its JSON Schema.
- [A Builder File Beside a Topology](administration.md#a-builder-file-beside-a-topology):
  keeping a diagram in a repository next to its topology.
- [Troubleshooting](troubleshooting.md#other-problems): imports and
  uploads that don't work as expected.
- [Configuration](../configuration.md): `phenix config create` and the
  configs that an import reads.
