# Tutorial

In about 10 minutes, you'll import a topology, arrange it, add a workstation, fix a warning, and publish a topology and an experiment. The example is Riverside Water, a small water utility with an internet edge, a DMZ, a corporate network and an OT network behind a firewall.

## The Example Lab

You need a phēnix server and a role that can use Builder, such as `Global Admin` or `Builder` (see [Administration](https://phenix.sceptre.dev/latest/builder/administration/index.md)).

Download these files:

- [corp-services.topology.yaml](https://phenix.sceptre.dev/latest/builder/examples/corp-services.topology.yaml)
- [riverside-water.topology.yaml](https://phenix.sceptre.dev/latest/builder/examples/riverside-water.topology.yaml)
- [riverside-water.scenario.yaml](https://phenix.sceptre.dev/latest/builder/examples/riverside-water.scenario.yaml)

Store the three configs and create the experiment `riverside` from them:

```bash
phenix config create corp-services.topology.yaml riverside-water.topology.yaml riverside-water.scenario.yaml
phenix experiment create riverside -t riverside-water -s riverside-water
```

Or, in the web UI, upload the three configs on the `Configs` page (see [Create a Config](https://phenix.sceptre.dev/latest/configuration/#create-a-config)), then create the experiment `riverside` on the `Experiments` page with the topology and the scenario `riverside-water` (see [Create a New Experiment](https://phenix.sceptre.dev/latest/experiments/#create-a-new-experiment)).

Other pages use a few more example files, which you don't need now: [pump-station.topology.yaml](https://phenix.sceptre.dev/latest/builder/examples/pump-station.topology.yaml), [pump-station.builder.json](https://phenix.sceptre.dev/latest/builder/examples/pump-station.builder.json), [pump-station.package.yaml](https://phenix.sceptre.dev/latest/builder/examples/pump-station.package.yaml), [riverside-water.builder.json](https://phenix.sceptre.dev/latest/builder/examples/riverside-water.builder.json), [lakeside-treatment.builder.json](https://phenix.sceptre.dev/latest/builder/examples/lakeside-treatment.builder.json) and [node-templates.yaml](https://phenix.sceptre.dev/latest/builder/examples/node-templates.yaml).

## Step 1: Import the Topology

1. Click `Builder` in the navigation bar. The drafts page opens.
1. Click `Import`.
1. In the `Import Topology or Experiment` dialog, select `riverside-water` under `Source Name`. Leave the other fields as they are.
1. Click `Import`. The dialog says "This import has 1 warning.": `dns-01` and `ntp-01` come from the included topology `corp-services` and are read only.
1. Click `Continue to editor`.

A new draft named `riverside-water` opens in the editor. From now on Builder saves every change, and the toolbar shows the save state, for example `All changes saved`.

## Step 2: Arrange the Diagram

1. In the toolbar, open the layout menu (it says `Default`).
1. Select `ELK layered`. Each switch moves next to its devices.
1. Click `Auto-group`, then select `By network`. Builder puts each network in a group: CORP, DMZ, INTERNET and OT.
1. Click `Fit diagram to view` at the bottom left of the canvas.

The two devices with a dashed border, `dns-01` and `ntp-01`, come from `corp-services`. You can move them, but you can't change them here.

## Step 3: Add a Workstation

1. Under `Templates` in the left column, click `Workstation`. A device named `workstation` appears on the canvas, and the Inspector on the right shows its settings.
1. In the Inspector, set `Hostname` to `ws-03` and `Description` to `Engineering workstation`.
1. Under `Network`, click `Add interface`. The new interface is `eth0`, with `Interface Kind` set to `Static or OSPF` and `Mask` set to `24`.
1. Enter `Address` `10.10.20.103`, `Gateway` `10.10.20.1` and `VLAN` `CORP`.
1. Click `Apply`.

Because the VLAN names the CORP network, Builder connects `eth0` to the CORP switch. The header now counts 13 devices and 16 connections and says `No issues`. A server that lists its disk images can also warn about an image it doesn't have, but that warning doesn't block publishing.

Tip

You can also connect a device with the mouse: drag from the `+` handle under the device to a switch. Builder adds the interface and, when the network has a subnet, gives it the next free address.

## Step 4: Fix a Warning

1. Select `historian-01` on the canvas.
1. Press `Ctrl`+`D` (`⌘`+`D` on macOS). A copy named `historian-01-2` appears with an interface that isn't connected, and the header says `1 warning`.
1. Click `1 warning`. The `Diagram Checks` dialog says that `eth0` of `historian-01-2` has no VLAN.
1. Click `Go to` beside the warning. The canvas selects the copy.
1. Click `Delete` in the toolbar. The header says `No issues` again.

A warning like this one blocks publishing, because the experiment would fail or misbehave with it. Other warnings are only for your information (see [The Editor](https://phenix.sceptre.dev/latest/builder/editor/index.md)).

## Step 5: Add the Scenario

To publish an experiment with a scenario, add the scenario to the diagram:

1. Click `Scenarios` in the toolbar.
1. Under `Scenarios of This Diagram`, check `riverside-water`.
1. Click `Save scenarios`.

## Step 6: Publish

1. Click `Publish` in the toolbar. The `Publish Diagram` dialog opens.
1. Under `What to Publish`, select `Topology and an experiment`.
1. Keep `Topology Name` `riverside-water`. The hint says "A topology with this name exists. Publishing updates it."
1. Enter `Experiment Name` `riverside-lab`.
1. Keep `Experiment Scenario` `riverside-water`.
1. Read `Checks`. It says that 11 devices, 4 switches, 4 networks and 14 connections are ready to publish. The two included devices aren't copied, because the topology includes `corp-services` by reference.
1. Click `Update topology and create experiment`. Builder asks "Replace Topology riverside-water?".
1. Click `Update topology and create experiment` again.
1. The dialog says "Published. Every stage succeeded." Click `Close`.

phēnix keeps no earlier version of a config, so Builder always asks before it replaces one (see [Publishing](https://phenix.sceptre.dev/latest/builder/publishing/index.md)).

## Step 7: Open the Result

- The Topology config `riverside-water` now has `ws-03`. On the `Configs` page, its row has the tag `builder`, which opens the diagram in Builder again.
- The experiment `riverside-lab` is on the `Experiments` page, and `Exp` in the editor toolbar opens it. To start it, see [Experiments](https://phenix.sceptre.dev/latest/experiments/index.md).
- Publishing doesn't update experiments that you made outside Builder, such as `riverside`.

## Step 8: Download a Picture

1. Click `Download` in the toolbar.
1. Click `PNG`. The browser saves `riverside-water.png`.
1. Click `Close`.

The same dialog saves `Builder JSON`, which `Upload` opens again, and `Topology YAML`, the Topology config that Publish would write. To move the diagram to another phēnix server, download a `Builder package` (see [Import, Upload and Download](https://phenix.sceptre.dev/latest/builder/import-upload-download/index.md)).

## Next Steps

- To publish later edits, click `Publish` again with the same names.
- To go back to an earlier version, use `Draft History` (see [Drafts](https://phenix.sceptre.dev/latest/builder/drafts/index.md)).
- To draw more, see [Diagrams](https://phenix.sceptre.dev/latest/builder/diagrams/index.md) and [Templates and Icons](https://phenix.sceptre.dev/latest/builder/templates/index.md).
- If something doesn't work as this page says, see [Troubleshooting](https://phenix.sceptre.dev/latest/builder/troubleshooting/index.md).

## More Detail

- [From a stored config](https://phenix.sceptre.dev/latest/builder/details/import-upload-download/#from-a-stored-config)
- [Layouts](https://phenix.sceptre.dev/latest/builder/details/diagrams/#layouts)
- [Type the VLAN in the Inspector](https://phenix.sceptre.dev/latest/builder/details/diagrams/#type-the-vlan-in-the-inspector)
- [Publishing a topology and an experiment](https://phenix.sceptre.dev/latest/builder/details/publishing/#publishing-a-topology-and-an-experiment)
- [Publish results](https://phenix.sceptre.dev/latest/builder/reference/#publish-results)
