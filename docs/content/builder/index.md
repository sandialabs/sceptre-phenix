# Builder

Builder is the graphical topology editor in the phēnix web UI. You draw
devices, switches and connections on a canvas. When you publish, Builder
writes the Topology config for you.

![The Builder editor with the Riverside Water diagram: header, toolbar, Nodes & Objects, the canvas with its groups, and the Inspector.](../images/builder/overview-editor.png)

## What You Can Do

- [Draw a diagram](diagrams.md) with devices, switches (one network each),
  connections, groups, notes and drawings, and arrange it by hand or with an
  automatic layout.
- [Import](import-upload-download.md) a Topology or Experiment config as a new
  draft, or upload a diagram file, for example from another phēnix server.
- Add devices from [templates](templates.md), kept in the diagram or in a
  shared library.
- [Check](editor.md#checks-and-warnings) the diagram as you work, for issues
  such as an interface with no VLAN or two devices with one hostname.
- [Publish](publishing.md) a Topology config, and optionally an Experiment
  config with one of its scenarios.
- Go back: Builder [saves each change](drafts.md), and `Draft History`
  restores an earlier snapshot.
- [Download](import-upload-download.md#download) a PNG or SVG picture, or a
  draw.io, Gephi (GEXF), Mermaid or Topology YAML file.
- Work from the keyboard with a [command palette](editor.md#command-palette)
  and shortcuts.

## How Builder Fits phēnix

A diagram lives in a draft on the phēnix server. A draft isn't a config: the
`Configs` page doesn't list it, and it changes no Topology or Experiment
config until you publish it.

A published topology names its diagram. On the `Configs` page it has the tag
`builder`, which opens the diagram in Builder again. An experiment runs from
the Topology config, not from the diagram.

![The Configs page with the row of topology riverside-water, which has the tag builder.](../images/builder/tutorial-configs-tag.png)

Positions, groups, notes, colors, icons and layers live only in the diagram.
Publishing leaves them out, but a Builder JSON download keeps them.

## Where to Start

Click `Builder` in the navigation bar, then do the [Tutorial](tutorial.md),
which takes about 10 minutes and ends with a published topology and an
experiment.

!!! note
    Earlier phēnix releases had a different graphical editor, also named
    Builder. To convert its diagrams, see [Legacy Builder](legacy.md).

## See Also

- [Troubleshooting](troubleshooting.md) and [Reference](reference.md):
  messages, codes, shortcuts and limits.
- [Administration](administration.md): Builder permissions, libraries and
  storage.
- [Configuration](../configuration.md): the configs that Builder publishes.
- [Experiments](../experiments.md): create and start an experiment from a
  published topology.
