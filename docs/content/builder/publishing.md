# Publishing

Publishing turns a draft into a Topology config, and optionally an
Experiment config with one of the scenarios that the diagram lists. The
Topology config holds the devices and their interfaces, and
[the rest of the diagram](diagrams.md#what-a-diagram-is) stays in Builder.
Builder publishes the last saved snapshot, and the server checks it again
before it writes anything.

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
4. Set `Topology Name` to `riverside-water`, the topology that this draft
   can update.
5. Read `Checks`. It says what is ready to publish.
6. Click `Update topology`. Builder asks before it replaces the topology.
7. Click `Update topology` again.
8. Click `Close`.

![The question Replace Topology riverside-water?, which says that you cannot undo this, with Cancel and Update topology.](../images/builder/quickstart-publish-confirm.png)

### Create or Update

The dialog says whether publishing
[creates or updates](reference.md#publish-hints-and-buttons) the topology,
and `What Publishing Changes`, above the buttons, previews the effect on the
server.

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
experiment, and
[limits the name](details/publishing.md#publishing-a-topology-and-an-experiment)
of a new experiment.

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
- a `Machine Type` or `VGA` that differs from the `Advanced Settings` of the
  device

Under `Checks`, click `Go to` beside an issue to fix it. Here, a
[copy of `historian-01`](details/publishing.md#what-blocks-publishing)
has an interface with no VLAN.

phēnix also refuses some `advanced` settings, such as a value with a line break
or a `$`. The dialog lists them under `What Publishing Changes`, not under
`Checks`.

![The Publish Diagram dialog: 1 error blocks publishing, because eth0 of historian-01-2 has no VLAN. Create topology is not available.](../images/builder/publish-blocked.png)

## Publish Again

After each set of edits, publish again with the same names. Builder refuses
after another draft published the topology, or after someone changed it
outside Builder (with `phenix config edit`, for example). If another draft
published it, open [that draft](drafts.md#the-published-diagrams-tab). If it
changed outside Builder,
[import the topology](import-upload-download.md#import-a-stored-topology)
again.

### When the Source Config Changed

If the config a draft comes from changed after Builder made the draft,
Publish refuses the draft under any name, and the dialog shows a warning at
the top. To keep your work:

1. [Import the config](import-upload-download.md) again, to make a draft of
   it as it is now.
2. In the new draft, delete the devices that you changed in the old one.
3. In the same browser tab, copy those devices from the old draft and paste
   them into the new draft.
4. Connect the pasted devices again. A pasted device keeps its settings but
   not its connections.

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
