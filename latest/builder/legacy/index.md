# Legacy Builder

Earlier phēnix releases had a different graphical editor, also named Builder, built on mxGraph. It opened at `/builder` in a new browser tab. This release doesn't include it, but you can convert its diagrams.

## What Changed

|                              | Legacy Builder                                                                    | Builder                                                                                                 |
| ---------------------------- | --------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------- |
| Where phēnix keeps a diagram | XML in the `builder-xml` annotation of the topology                               | A draft on the phēnix server. `Publish` stores the diagram and names it in the `builder-doc` annotation |
| What writes the topology     | `Save to phēnix`                                                                  | `Publish` (see [Publishing](https://phenix.sceptre.dev/latest/builder/publishing/index.md))             |
| Tag on the `Configs` page    | `builder legacy`                                                                  | `builder`                                                                                               |
| REST routes                  | `POST /builder/save`, `/api/v1/builder/topologies`, `/api/v1/experiments/builder` | Removed (see [REST API](https://phenix.sceptre.dev/latest/builder/details/administration/#api))         |

Legacy topologies still run, since phēnix never read the diagram to run an experiment. Convert one only if you want to edit it as a diagram.

Warning

On the `Configs` page, the annotation shows as `builder-xml: <SNIPPED>`. phēnix keeps the diagram as long as that line is unchanged. If you delete the line, phēnix deletes the diagram.

## Converting a Stored Topology

`Import` converts the diagram of a stored topology that has `builder-xml` and no `builder-doc`:

1. Click `Import`, choose the topology in `Source Name`, where its name ends in "(legacy Builder diagram)", and click `Import`. If the dialog lists warnings, click `Continue to editor`.
1. Edit the draft as needed.
1. Click `Publish`, and enter the name of the topology in `Topology Name`.
1. Click `Update topology`, and click it again to confirm.

On the `Configs` page, the `builder legacy` tag and the viewer's `Import into Builder` button open the same dialog.

The draft takes its nodes from the topology. The old diagram supplies only each node's position and icon (matched by hostname), the switches, the VLAN IDs, the notes and the groups.

Nothing changes on the server until you publish. Publishing deletes `builder-xml`, writes `builder-doc`, and changes the tag to `builder`. To keep a copy of the old diagram, download the topology from the `Configs` page before you publish: the file holds the XML, and `Upload` can convert it again. To open the old editor, use phēnix 1.0.0 or an earlier release.

Only the draft imported from the topology itself can replace its legacy diagram. Any other draft has to publish under a new name. If the topology or its legacy diagram changes after the import, publishing is refused (see [When the source config changed](https://phenix.sceptre.dev/latest/builder/publishing/#when-the-source-config-changed)).

## Converting a File

`Upload` converts a legacy diagram in a file. Under `Source`, choose `Legacy Builder diagram or Topology`.

The file is one of these:

- An XML file from `Save to Disk` in the legacy Builder. Its root element is `mxGraphModel` (or a bare `root`). draw.io files (`mxfile`) and compressed or base64-encoded diagrams don't convert.
- A Topology config, as YAML or JSON, with the `builder-xml` annotation, such as one downloaded from the `Configs` page.

A diagram file without its topology has only the node settings that the diagram itself holds. A draft converted from a file always publishes a new topology, even if a stored one has the same name.

## What Is Converted

Devices, switches, connections, text (as notes) and rectangles or containers around nodes (as groups) carry over, at twice their old spacing. A line between two devices was a direct connection, so Builder adds a switch for its network. A VLAN ID becomes the network's `VLAN Alias` when it's a number from 1 to 4094.

For a diagram without a topology, a placeholder such as `$DEFAULT_VCPU` takes the diagram's variable, else the legacy default (`DEFAULT_MEMORY` 2048, `DEFAULT_VCPU` 1, `DEFAULT_VM_IMAGE` `ubuntu.qc2`, `DEFAULT_ROUTER_IMAGE` `vyos.qc2`).

Styling (colors, fonts, shapes, arrows), connection labels, waypoints, layers (merged into one), page settings, tooltips, links, images, shapes without text, and lines that don't join a device to a network are left out.

## Warnings

The dialog lists warnings before it makes the draft. Most of them only say what was left out or what Builder placed for you. These are worth a look:

| Warning                                                                       | What it means                                                                                    |
| ----------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------ |
| "Could not read the legacy diagram of topology NAME …"                        | Publishing deletes the old diagram anyway, so [keep a copy](#converting-a-stored-topology) first |
| "1 node of the legacy diagram is not in the topology and was not imported: …" | The topology changed after the diagram was last saved, and the draft follows the topology        |
| "Used the legacy defaults for variables the diagram does not define: …"       | Check the values in the Inspector                                                                |
| "1 placeholder has no value in the diagram and was kept as text: $NAME."      | Replace the text in the Inspector before you publish                                             |

## See Also

- [Import, Upload and Download](https://phenix.sceptre.dev/latest/builder/import-upload-download/index.md): the other ways to bring a topology into Builder.
- [Troubleshooting](https://phenix.sceptre.dev/latest/builder/troubleshooting/index.md): permission, saving and publishing problems.
- [Configuration Files](https://phenix.sceptre.dev/latest/configuration/index.md): Topology configs and their annotations.
