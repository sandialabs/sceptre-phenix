# Builder

Builder is the graphical topology editor in the phēnix web UI. You draw devices, switches and connections on a canvas. When you publish, Builder writes the Topology config for you.

## What You Can Do

- [Draw a diagram](https://phenix.sceptre.dev/latest/builder/diagrams/index.md) with devices, switches (one network each), connections, groups, notes and drawings, and arrange it by hand or with an automatic layout.
- [Import](https://phenix.sceptre.dev/latest/builder/import-upload-download/index.md) a Topology or Experiment config as a new draft, or upload a diagram file, for example from another phēnix server.
- Add devices from [templates](https://phenix.sceptre.dev/latest/builder/templates/index.md), kept in the diagram or in a shared library.
- [Check](https://phenix.sceptre.dev/latest/builder/editor/#checks-and-warnings) the diagram as you work, for issues such as an interface with no VLAN or two devices with one hostname.
- [Publish](https://phenix.sceptre.dev/latest/builder/publishing/index.md) a Topology config, and optionally an Experiment config with one of its scenarios.
- Go back: Builder [saves each change](https://phenix.sceptre.dev/latest/builder/drafts/index.md), and `Draft History` restores an earlier snapshot.
- [Download](https://phenix.sceptre.dev/latest/builder/import-upload-download/#download) a PNG or SVG picture, or a draw.io, Gephi (GEXF), Mermaid or Topology YAML file.
- Work from the keyboard with a [command palette](https://phenix.sceptre.dev/latest/builder/editor/#command-palette) and shortcuts.

## How Builder Fits phēnix

A diagram lives in a draft on the phēnix server. A draft isn't a config: the `Configs` page doesn't list it, and it changes no Topology or Experiment config until you publish it.

A published topology names its diagram. On the `Configs` page it has the tag `builder`, which opens the diagram in Builder again. An experiment runs from the Topology config, not from the diagram.

Positions, groups, notes, colors, icons and layers live only in the diagram. Publishing leaves them out, but a Builder JSON download keeps them.

## Where to Start

Click `Builder` in the navigation bar, then do the [Tutorial](https://phenix.sceptre.dev/latest/builder/tutorial/index.md), which takes about 10 minutes and ends with a published topology and an experiment.

Note

Earlier phēnix releases had a different graphical editor, also named Builder. To convert its diagrams, see [Legacy Builder](https://phenix.sceptre.dev/latest/builder/legacy/index.md).

## See Also

- [Troubleshooting](https://phenix.sceptre.dev/latest/builder/troubleshooting/index.md) and [Reference](https://phenix.sceptre.dev/latest/builder/reference/index.md): messages, codes, shortcuts and limits.
- [Administration](https://phenix.sceptre.dev/latest/builder/administration/index.md): Builder permissions, libraries and storage.
- [Configuration](https://phenix.sceptre.dev/latest/configuration/index.md): the configs that Builder publishes.
- [Experiments](https://phenix.sceptre.dev/latest/experiments/index.md): create and start an experiment from a published topology.
