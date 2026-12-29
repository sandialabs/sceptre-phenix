# Publishing

Publishing turns a draft into a Topology config, and optionally an Experiment config with one of the scenarios that the diagram lists. Builder publishes the last saved snapshot, and the server checks it again before it writes anything.

## Before You Publish

Fix the errors, and the warnings that [block publishing](#what-blocks-publishing). Publish applies and saves any valid changes still open in the Inspector, and names the ones it can't apply. You'll find `Publish` in the toolbar, in the command palette as `Publish…`, and on each card of the drafts page (for the permissions, see [What each task needs](https://phenix.sceptre.dev/latest/builder/details/administration/#what-each-task-needs)).

## Publish a Topology

To update the topology `riverside-water` from the Riverside Water draft:

1. Open the draft.
1. Click `Publish`.
1. Under `What to Publish`, keep `Topology only`.
1. Below `Topology Name`, click `Use riverside-water`. The hint says "A topology with this name exists. Publishing updates it."
1. Read `Checks`. It says what is ready to publish.
1. Click `Update topology`. Builder asks "Replace Topology riverside-water?".
1. Click `Update topology` again.
1. Click `Close`.

A config name can only hold letters, numbers, `_`, `@`, `.` and `-`.

### What the Topology Holds

The Topology config holds the settings of each device, and the network of each connected interface as its `vlan`. Everything else, such as positions, groups, notes, drawings, icons, layers, and the `Subnet` and `Gateway` of a network, stays in Builder.

### What Publishing Changes

`What Publishing Changes`, above the buttons, previews the effect on the server.

### Create or Update

The hint under `Topology Name` says whether publishing creates or updates that topology, and the button names the action (see [Publish hints and buttons](https://phenix.sceptre.dev/latest/builder/reference/#publish-hints-and-buttons)). A draft can update an existing topology when it published that topology, is an import of it, was opened from its published diagram, or is an upload of a Builder document from such a draft. A copy, a combined import, or an import of a config file can't, so the dialog refuses the name.

Warning

You can't undo an update: phēnix keeps no earlier version of a config. To go back, restore an earlier snapshot in `Draft History` and publish again.

An update keeps the topology's other annotations and adds `builder-doc`.

### The Result

The dialog lists each stage and its result (see [Publish results](https://phenix.sceptre.dev/latest/builder/reference/#publish-results)). If a stage fails, fix the cause (stop a running experiment, for example), click `Back` and publish again with the same names. Stages that are already done show `skipped`, so nothing is written twice.

## Publish a Topology and an Experiment

To update `riverside-water` and create the experiment `riverside-lab`:

1. Open the draft.
1. Click `Publish`.
1. Under `What to Publish`, select `Topology and an experiment`.
1. Below `Topology Name`, click `Use riverside-water`.
1. In `Experiment Name`, enter `riverside-lab`.
1. Keep `Experiment Scenario` at `riverside-water`.
1. Click `Update topology and create experiment`. Builder asks "Replace Topology riverside-water?".
1. Click `Update topology and create experiment` again.
1. Click `Close`.

Publish writes the `VLAN Alias` of each network to `vlans.aliases` of the experiment. A new experiment's name can't be `all`, and on some servers it can have at most 15 characters (see [Experiment names](https://phenix.sceptre.dev/latest/builder/details/publishing/#experiment-names)).

A draft can only update the experiment it comes from, or the one it published. Stop the experiment first, because an update runs the configure stage of the apps. An update also removes the host pins of devices that are no longer in the topology (see [Host pins](https://phenix.sceptre.dev/latest/builder/details/publishing/#host-pins)).

### Scenarios

Publish adds the topology to the `topology` annotation of each listed scenario, and refuses if a listed scenario doesn't exist or you can't read it (see [Scenarios](https://phenix.sceptre.dev/latest/builder/details/publishing/#scenarios)).

## What Blocks Publishing

Errors block publishing, for example two devices with one hostname. So do these warnings, which the Publish dialog lists as errors:

- an interface with no network and no VLAN, on a device that isn't external
- two interfaces on one network with the same IP or MAC address
- a hostname that phēnix refuses: one character, `all`, all digits, or `phenix` on a Windows device
- an `ospf` interface on a `vyatta`, `vyos` or `linux` Router or Firewall with no `network.ospf`, or an `ntp-server` label that names no interface with an IP address
- a device that isn't external, with no drive

Under `Checks`, click `Go to` beside an issue to fix it. Here, a copy of `historian-01` has an interface with no VLAN (see [Example: Riverside Water expansion](https://phenix.sceptre.dev/latest/builder/details/publishing/#example-riverside-water-expansion)).

Tip

`Download` > `Topology YAML` saves the topology that Publish would write, and lists every issue that blocks publishing.

## Publish Again

After each set of edits, publish again with the same names. Builder won't publish again if another draft published the topology since, or someone changed it outside Builder (with `phenix config edit`, for example). The hint under `Topology Name` says which. Either way, edit a draft of the topology as it is now (see [Edit a Published Topology](#edit-a-published-topology)), or publish under another name.

### When the Source Config Changed

If the config a draft comes from changed after Builder made the draft, Publish refuses the draft under any name, and the dialog shows a warning at the top. To keep your work:

1. Make a draft of the config as it is now. Click the edit button of the topology on the `Configs` page, or import it again.
1. Copy the changed devices from the old draft, and paste them into the new draft.
1. Connect the pasted devices again. A pasted device keeps its settings but not its connections.

## Included Topologies

The published topology names an included topology, such as `corp-services`, without copying its devices. A diagram imported with `Combine into one new topology` publishes them as its own. If the diagram and an included topology use the same hostname, Publish refuses (see [Included topologies](https://phenix.sceptre.dev/latest/builder/details/publishing/#included-topologies)).

## Edit a Published Topology

On the `Configs` page, click the `builder` tag in the topology's row, or click `Edit as a draft` on the `Published Diagrams` tab. Builder opens the draft that published it, or else a draft of the published diagram.

## Advanced

- A topology can name a Builder file as its diagram (see [Publishing to a topology that names a Builder file](https://phenix.sceptre.dev/latest/builder/details/publishing/#publishing-to-a-topology-that-names-a-builder-file)).
- A draft imported from a legacy Builder topology replaces the legacy diagram when it publishes back (see [Converting a stored topology](https://phenix.sceptre.dev/latest/builder/legacy/#converting-a-stored-topology)).
- The `Scenarios` dialog writes Scenario configs to the server at once, and `Cancel` doesn't undo them.

## See Also

- [Publishing: Details](https://phenix.sceptre.dev/latest/builder/details/publishing/index.md): the rules and messages behind each step.
- [Experiments](https://phenix.sceptre.dev/latest/experiments/#starting-stopping-experiments): start the experiment you published.
- [Configuration Files](https://phenix.sceptre.dev/latest/configuration/#topology): the Topology config that Publish writes.
- [Troubleshooting](https://phenix.sceptre.dev/latest/builder/troubleshooting/#publishing): what to do when a publish fails.
