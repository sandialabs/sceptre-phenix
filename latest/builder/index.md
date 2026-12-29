# Builder

Builder is the graphical topology editor in the phēnix web UI. You draw devices, switches and connections on a canvas, and when you publish, Builder writes the Topology config for you.

## What You Can Do

- [Draw a diagram](https://phenix.sceptre.dev/latest/builder/diagrams/index.md) with devices, switches (one network each), connections, groups, notes and drawings, and arrange it by hand or with one of five automatic layouts.
- [Import](https://phenix.sceptre.dev/latest/builder/import-upload-download/index.md) a Topology or Experiment config as a new draft, or upload a diagram file, for example from another phēnix server.
- Add devices from [templates](https://phenix.sceptre.dev/latest/builder/templates/index.md), kept in the diagram or in a shared library.
- [Check](https://phenix.sceptre.dev/latest/builder/editor/index.md) the diagram as you work, for issues such as an interface with no VLAN or two devices with one hostname.
- [Publish](https://phenix.sceptre.dev/latest/builder/publishing/index.md) a Topology config, and optionally an Experiment config with one of its scenarios.
- Go back: Builder [saves each change](https://phenix.sceptre.dev/latest/builder/drafts/index.md), and `Draft History` restores an earlier snapshot.
- [Download](https://phenix.sceptre.dev/latest/builder/import-upload-download/index.md) a PNG or SVG picture, a draw.io file, a Gephi (GEXF) file, a Mermaid flowchart, or a Topology YAML file.
- Work from the keyboard with a [command palette](https://phenix.sceptre.dev/latest/builder/editor/index.md) and shortcuts.

## How Builder Fits phēnix

A diagram lives in a draft on the phēnix server. Drafts aren't configs: the `Configs` page doesn't list them, and editing one writes nothing. Only `Publish` writes a Topology or Experiment config, so until then you can change as much as you want.

A published topology names its diagram. On the `Configs` page it has the tag `builder`, which opens the diagram in Builder again. An experiment runs from the Topology config, not from the diagram.

Positions, groups, notes, colors, icons and layers live only in the diagram. Publishing leaves them out, but a Builder JSON download keeps them.

## Where to Start

Click `Builder` in the navigation bar to open it.

1. Do the [Tutorial](https://phenix.sceptre.dev/latest/builder/tutorial/index.md). It takes about 10 minutes and ends with a published topology and an experiment.
1. Read the page for the feature you need. Each one links to a details page with the rules and limits.
1. When something doesn't work, see [Troubleshooting](https://phenix.sceptre.dev/latest/builder/troubleshooting/index.md). Messages, codes, shortcuts and limits are in the [Reference](https://phenix.sceptre.dev/latest/builder/reference/index.md).

Note

Earlier phēnix releases had a different graphical editor, also named Builder. Builder converts its diagrams when you import or upload them (see [Legacy Builder](https://phenix.sceptre.dev/latest/builder/legacy/index.md)).

## See Also

- [Administration](https://phenix.sceptre.dev/latest/builder/administration/index.md): Builder permissions, libraries and storage.
- [Configuration](https://phenix.sceptre.dev/latest/configuration/index.md): the configs that Builder publishes.
- [Experiments](https://phenix.sceptre.dev/latest/experiments/index.md): create and start an experiment from a published topology.
