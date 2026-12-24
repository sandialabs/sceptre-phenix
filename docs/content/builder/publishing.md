# Publishing

Publishing turns a draft into a Topology config, and optionally an
Experiment config with one of the scenarios that the diagram lists. Builder
publishes the last saved snapshot, and the server checks it again before it
writes anything.

Before you publish, fix the errors, and the warnings that
[block publishing](#what-blocks-publishing). `Publish` applies and saves the
valid changes still open in the Inspector, and names the ones it can't
apply. It needs
[`configs` permissions](details/administration.md#what-each-task-needs) on
top of Builder.

## Publish a Topology

To update the topology `riverside-water` from the Riverside Water draft:

1. Open the draft.
2. Click `Publish`.
3. Under `What to Publish`, keep `Topology only`.
4. Below `Topology Name`, click `Use riverside-water`, the topology that
   this draft can update.
5. Read `Checks`. It says what is ready to publish.
6. Click `Update topology`. Builder asks before it replaces the topology.
7. Click `Update topology` again.
8. Click `Close`.

### What the Topology Holds

The Topology config holds the settings of each device, and the network of
each connected interface as its `vlan`.
[Everything else](diagrams.md#what-a-diagram-is) stays in Builder, including
the `Subnet` and `Gateway` of a network.

### Create or Update

The [hint](reference.md#publish-hints-and-buttons) under `Topology Name`
says whether publishing creates or updates that topology, and the button
names the action. `What Publishing Changes`, above the buttons, previews the
effect on the server.

![What Publishing Changes: Updates Topology config riverside-water, Keeps included topology corp-services, the scenario already names the topology, and the disk images that are still used.](../images/builder/publish-preview.png)

These drafts can update an existing topology: the draft that published it,
an import of it, a draft opened from its published diagram, and an upload of
a Builder document from such a draft. A copy, a combined import, or an
import of a config file can't, so the dialog refuses the name.

!!! warning
    You can't undo an update: phēnix keeps no earlier version of a config.
    To go back, restore an earlier snapshot in `Draft History` and publish
    again.

An update keeps the topology's other annotations and adds `builder-doc`.

### The Result

The dialog lists each
[stage and its result](reference.md#publish-results). If a stage fails, fix
the cause (stop a running experiment, for example), click `Back` and
publish again with the same names. Stages that are already done show
`skipped`, so nothing is written twice.

![The result dialog: Published. Every stage succeeded., with the document, topology, scenario and draft stages.](../images/builder/publish-result.png)

## Publish a Topology and an Experiment

To also create the experiment `riverside-lab`, follow the steps of
[Publish a Topology](#publish-a-topology) with these changes:

1. Under `What to Publish`, select `Topology and an experiment`.
2. In `Experiment Name`, enter `riverside-lab`.
3. Keep `Experiment Scenario` at `riverside-water`.

The button then says `Update topology and create experiment`.

![The Publish Diagram dialog set to Topology and an experiment, with the names, the scenario and What Publishing Changes.](../images/builder/publish-experiment.png)

Publish writes the `VLAN Alias` of each network to `vlans.aliases` of the
experiment. The
[name of a new experiment](details/publishing.md#publishing-a-topology-and-an-experiment) can't be
`all`, and on some servers it can have at most 15 characters.

A draft can only update the experiment it comes from, or the one it
published. Stop the experiment first, because Builder refuses to publish to
a running one. An update also removes the
[host pins](details/publishing.md#host-pins) of devices that are no longer
in the topology.

With or without an experiment, Publish adds the topology to the `topology`
annotation of each [listed scenario](details/publishing.md#scenarios). It
refuses a diagram that lists a scenario that doesn't exist or that you can't
read.

## What Blocks Publishing

Errors block publishing, for example two devices with one hostname. So do
these warnings, which the Publish dialog lists as errors:

- an interface with no network and no VLAN, on a device that isn't external
- two interfaces on one network with the same IP or MAC address
- a hostname that phēnix refuses: one character, `all`, all digits, or
  `phenix` on a Windows device
- an `ospf` interface on a `vyatta`, `vyos` or `linux` Router or Firewall
  with no `network.ospf`, or an `ntp-server` label that names no interface
  with an IP address
- a device that isn't external, with no drive

Under `Checks`, click `Go to` beside an issue to fix it. Here, a
[copy of `historian-01`](details/publishing.md#what-blocks-publishing)
has an interface with no VLAN.

![The Publish Diagram dialog: 1 error blocks publishing, because eth0 of historian-01-2 has no VLAN. Create topology is not available.](../images/builder/publish-blocked.png)

## Publish Again

After each set of edits, publish again with the same names. Builder refuses
after another draft published the topology, or after someone changed it
outside Builder (with `phenix config edit`, for example). The hint under
`Topology Name` says which. Either way, edit a
[draft of the topology as it is now](drafts.md#the-published-diagrams-tab),
or publish under another name.

### When the Source Config Changed

If the config a draft comes from changed after Builder made the draft,
Publish refuses the draft under any name, and the dialog shows a warning at
the top. To keep your work:

1. Make a draft of the config as it is now. Click the edit button of the
   topology on the `Configs` page, or import it again.
2. Copy the changed devices from the old draft, and paste them into the new
   draft.
3. Connect the pasted devices again. A pasted device keeps its settings but
   not its connections.

## Included Topologies

The published topology names an included topology, such as
`corp-services`, without copying its devices. A diagram imported with
`Combine into one new topology` publishes them as its own. Publish
[refuses a hostname](details/publishing.md#what-blocks-publishing) that both
the diagram and an included topology use.

## See Also

- [Publishing: Details](details/publishing.md): the rules and messages
  behind each step.
- [Publishing to a Topology That Names a Builder File](details/publishing.md#publishing-to-a-topology-that-names-a-builder-file):
  a topology whose diagram is a file on the server.
- [Converting a Stored Topology](legacy.md#converting-a-stored-topology):
  publishing back to a topology with a legacy Builder diagram replaces that
  diagram.
- [Experiments](../experiments.md#starting-stopping-experiments): start the
  experiment you published.
- [Configuration Files](../configuration.md#topology): the Topology config
  that Publish writes.
- [Troubleshooting](troubleshooting.md#publishing): what to do after a
  failed publish.
