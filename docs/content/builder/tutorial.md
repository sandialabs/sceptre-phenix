# Tutorial

In about 10 minutes, you'll import a topology, arrange it, add a workstation,
fix a warning, and publish a topology and an experiment. The example is
Riverside Water, a small water utility with an internet edge, a DMZ, a
corporate network and an OT network behind a firewall.

## The Example Lab

You need a phēnix server and a role that can use Builder, such as
`Global Admin` or `Builder` (see [Administration](administration.md)).

Download these files:

- [corp-services.topology.yaml](examples/corp-services.topology.yaml)
- [riverside-water.topology.yaml](examples/riverside-water.topology.yaml)
- [riverside-water.scenario.yaml](examples/riverside-water.scenario.yaml)

Store the three configs and create the experiment `riverside` from them:

```bash
phenix config create corp-services.topology.yaml riverside-water.topology.yaml riverside-water.scenario.yaml
phenix experiment create riverside -t riverside-water -s riverside-water
```

Or, in the web UI, upload the three configs on the `Configs` page (see
[Create a Config](../configuration.md#create-a-config)), then create the
experiment `riverside` on the `Experiments` page with the topology and the
scenario `riverside-water` (see
[Create a New Experiment](../experiments.md#create-a-new-experiment)).

Other pages use a few more example files, which you don't need now:
[pump-station.topology.yaml](examples/pump-station.topology.yaml),
[pump-station.builder.json](examples/pump-station.builder.json),
[pump-station.package.yaml](examples/pump-station.package.yaml),
[riverside-water.builder.json](examples/riverside-water.builder.json),
[lakeside-treatment.builder.json](examples/lakeside-treatment.builder.json)
and [node-templates.yaml](examples/node-templates.yaml).

## Step 1: Import the Topology

1. Click `Builder` in the navigation bar. The drafts page opens.
2. Click `Import`.
3. In the `Import Topology or Experiment` dialog, select `riverside-water`
   under `Source Name`. Leave the other fields as they are.
4. Click `Import`. The dialog says "This import has 1 warning.": `dns-01` and
   `ntp-01` come from the included topology `corp-services` and are read only.
5. Click `Continue to editor`.

![The Import Topology or Experiment dialog with Stored config, Source Kind Topology and Source Name riverside-water selected.](../images/builder/quickstart-import-dialog.png)

A new draft named `riverside-water` opens in the editor. From now on Builder
saves every change, and the toolbar shows the save state, for example
`All changes saved`.

## Step 2: Arrange the Diagram

1. In the toolbar, open the layout menu (it says `Default`).
2. Select `ELK layered`. Each switch moves next to its devices.
3. Click `Auto-group`, then select `By network`. Builder puts each network in
   a group: CORP, DMZ, INTERNET and OT.
4. Click `Fit diagram to view` at the bottom left of the canvas.

![The riverside-water draft after ELK layered and Auto-group by network: the groups CORP, DMZ, INTERNET and OT fill the canvas.](../images/builder/tutorial-arranged.png)

The two devices with a dashed border, `dns-01` and `ntp-01`, come from
`corp-services`. You can move them, but you can't change them here.

## Step 3: Add a Workstation

1. Under `Templates` in the left column, click `Workstation`. A device named
   `workstation` appears on the canvas, and the Inspector on the right shows
   its settings.
2. In the Inspector, set `Hostname` to `ws-03` and `Description` to
   `Engineering workstation`.
3. Under `Network`, click `Add interface`. The new interface is `eth0`, with
   `Interface Kind` set to `Static or OSPF` and `Mask` set to `24`.
4. Enter `Address` `10.10.20.103`, `Gateway` `10.10.20.1` and `VLAN` `CORP`.
5. Click `Apply`.

![Interface eth0 of ws-03 in the Inspector with Address 10.10.20.103, Mask 24, Gateway 10.10.20.1 and VLAN CORP, and the Apply and Cancel buttons.](../images/builder/quickstart-ws03.png){ width="354" }

Because the VLAN names the CORP network, Builder connects `eth0` to the CORP
switch. The header now counts 13 devices and 16 connections and says
`No issues`. A server that lists its disk images can also warn about an
image it doesn't have, but that warning doesn't block publishing.

![The riverside-water draft with ws-03 connected to the CORP switch, and the header counting 13 devices and 16 connections.](../images/builder/tutorial-ws03-connected.png)

!!! tip
    You can also connect a device with the mouse: drag from the `+` handle
    under the device to a switch. Builder adds the interface and, when the
    network has a subnet, gives it the next free address.

## Step 4: Fix a Warning

1. Select `historian-01` on the canvas.
2. Press <kbd>Ctrl</kbd>+<kbd>D</kbd> (<kbd>⌘</kbd>+<kbd>D</kbd> on macOS). A
   copy named `historian-01-2` appears with an interface that isn't connected,
   and the header says `1 warning`.
3. Click `1 warning`. The `Diagram Checks` dialog says that `eth0` of
   `historian-01-2` has no VLAN.
4. Click `Go to` beside the warning. The canvas selects the copy.
5. Click `Delete` in the toolbar. The header says `No issues` again.

![The Diagram Checks dialog with 1 warning: eth0 of historian-01-2 has no VLAN, with its code and a Go to button.](../images/builder/tutorial-checks-warning.png)

A warning like this one blocks publishing, because the experiment would fail
or misbehave with it. Other warnings are only for your information (see
[The Editor](editor.md)).

## Step 5: Add the Scenario

To publish an experiment with a scenario, add the scenario to the diagram:

1. Click `Scenarios` in the toolbar.
2. Under `Scenarios of This Diagram`, check `riverside-water`.
3. Click `Save scenarios`.

![The Scenarios dialog with four scenarios, each with a checkbox, View and Edit.](../images/builder/scenario-dialog.png)

## Step 6: Publish

1. Click `Publish` in the toolbar. The `Publish Diagram` dialog opens.
2. Under `What to Publish`, select `Topology and an experiment`.
3. Keep `Topology Name` `riverside-water`. The hint says "A topology with this
   name exists. Publishing updates it."
4. Enter `Experiment Name` `riverside-lab`.
5. Keep `Experiment Scenario` `riverside-water`.
6. Read `Checks`. It says that 11 devices, 4 switches, 4 networks and 14
   connections are ready to publish. The two included devices aren't copied,
   because the topology includes `corp-services` by reference.
7. Click `Update topology and create experiment`. Builder asks "Replace
   Topology riverside-water?".
8. Click `Update topology and create experiment` again.
9. The dialog says "Published. Every stage succeeded." Click `Close`.

![The Publish Diagram dialog set to Topology and an experiment, with Topology Name riverside-water, Experiment Name riverside-lab and Experiment Scenario riverside-water.](../images/builder/publish-experiment.png)

![The Publish Diagram dialog after publishing: Published. Every stage succeeded, with the result of each stage, and Close.](../images/builder/tutorial-publish-result.png)

phēnix keeps no earlier version of a config, so Builder always asks before it
replaces one (see [Publishing](publishing.md)).

## Step 7: Open the Result

- The Topology config `riverside-water` now has `ws-03`. On the `Configs`
  page, its row has the tag `builder`, which opens the diagram in Builder
  again.
- The experiment `riverside-lab` is on the `Experiments` page, and `Exp` in
  the editor toolbar opens it. To start it, see
  [Experiments](../experiments.md).
- Publishing doesn't update experiments that you made outside Builder, such
  as `riverside`.

![The Configs page with the row of topology riverside-water, which has the tag builder.](../images/builder/tutorial-configs-tag.png)

## Step 8: Download a Picture

1. Click `Download` in the toolbar.
2. Click `PNG`. The browser saves `riverside-water.png`.
3. Click `Close`.

![The Download Diagram dialog with the formats Builder JSON, Builder YAML, Topology YAML, PNG, SVG, draw.io, Gephi (GEXF) and Mermaid, and the Builder Package options.](../images/builder/download-options.png){ width="480" }

The same dialog saves `Builder JSON`, which `Upload` opens again, and
`Topology YAML`, the Topology config that Publish would write. To move the
diagram to another phēnix server, download a `Builder package` (see
[Import, Upload and Download](import-upload-download.md)).

## Next Steps

- To publish later edits, click `Publish` again with the same names.
- To go back to an earlier version, use `Draft History` (see
  [Drafts](drafts.md)).
- To draw more, see [Diagrams](diagrams.md) and
  [Templates and Icons](templates.md).
- If something doesn't work as this page says, see
  [Troubleshooting](troubleshooting.md).

## More Detail

- [From a stored config](details/import-upload-download.md#from-a-stored-config)
- [Layouts](details/diagrams.md#layouts)
- [Type the VLAN in the Inspector](details/diagrams.md#type-the-vlan-in-the-inspector)
- [Publishing a topology and an experiment](details/publishing.md#publishing-a-topology-and-an-experiment)
- [Publish results](reference.md#publish-results)
