# Publishing: Details

## Publishing a Topology

`Topology Name` starts as the diagram name made into a config name. Config names can only use letters, numbers, `_`, `@`, `.` and `-`, with no spaces. The experiment name and the new topology name of an [import](https://phenix.sceptre.dev/latest/builder/details/import-upload-download/#import-options) follow the same rule. If the draft can update a topology, a `Use` button below the field fills in its name: the topology that the draft last published to, or else the one that the draft comes from. `Experiment Name` has the same button.

A draft can update a topology in the cases that the [guide](https://phenix.sceptre.dev/latest/builder/publishing/#create-or-update) lists, and also in these:

- You opened the draft from the Builder file that the topology names (see [Publishing to a Topology That Names a Builder File](#publishing-to-a-topology-that-names-a-builder-file)).
- You made the draft with `Save my history as a new draft` from a draft that can update the topology.
- The draft is an import of an experiment made from the topology, and the topology has no legacy Builder diagram.

After a failed publish, the button can say `Update` for a config that the failed attempt created. Closing the dialog doesn't stop a publish in progress.

A new topology gets only the `builder-doc` annotation, which names the published diagram (see [The builder-doc annotation](https://phenix.sceptre.dev/latest/builder/details/administration/#the-builder-doc-annotation)).

### What Publishing Changes

`What Publishing Changes` is a dry run on the server, with the last saved snapshot and the names in the form. It updates after each change of the form and after each save. It compares the included topologies and the disk images with the topology as it is now. If your role can list the server's disk images, each disk image line also says whether the server has the image.

Below the lists are the warnings that the publish gives, and the reasons for a refusal by the server that `Checks` doesn't list already, such as a hostname that an included topology also uses, or a scenario that doesn't exist. The server checks again at each publish, so the button stays available.

## Publishing a Topology and an Experiment

When Builder refuses to publish to a running experiment, it writes nothing. An update runs the configure stage of the apps, like any save of an Experiment config. If the configure stage fails, the experiment doesn't change.

The name of an experiment that Publish creates can't be `all`, in any letter case. On a server that names the bridge of each experiment after the experiment (auto bridge mode), the name can have at most 15 characters.

### Scenarios

Publish changes nothing in a scenario except its `topology` annotation. The annotation names topologies separated by commas, for example `topology: riverside-water,riverside-water-b`. Only an exact name counts: `riverside-water-old` doesn't name `riverside-water`.

Publish refuses before it writes anything in these cases: a listed scenario doesn't exist, you can't read it, or you can't update a scenario whose annotation needs the topology. [Troubleshooting](https://phenix.sceptre.dev/latest/builder/troubleshooting/#publishing) has the fixes.

### Host Pins

`spec.schedules` pins VMs to cluster hosts by hostname (see [Scheduling an Experiment](https://phenix.sceptre.dev/latest/experiments/#scheduling-an-experiment)). An update keeps each pin whose hostname exactly matches a device in the topology, so `PLC-2` doesn't pin `plc-2`. phēnix counts a stale pin toward its host as it places the VMs, so the update removes the other pins and warns `publish.experiment.pins-removed`.

The warning names each removed pin with its host, and the new hostname of a renamed device. If you can't read the experiment's schedule, the warning only counts the removed pins. To keep a renamed VM on its host, edit `spec.schedules`, or schedule the experiment again.

## What Blocks Publishing

phēnix stores most topologies that have one of the [warnings that block publishing](https://phenix.sceptre.dev/latest/builder/publishing/#what-blocks-publishing), but the experiment fails or runs incorrectly. The rules in more detail:

- An interface with no VLAN: at the start of the experiment, minimega refuses the interface.
- A shared IP or MAC address: two interfaces with the same VLAN (the connected network, or else the typed VLAN) and the same bridge are on the same network. A blank bridge and `phenix` are both the default bridge. Interfaces with no VLAN are compared with each other. IP addresses are compared without the prefix length, and MAC addresses in any letter case and with any separators. Blank values, the IP addresses of `dhcp` and `manual` interfaces, and the MAC addresses of external devices are ignored.
- A hostname that phēnix refuses: external devices aren't checked. Other casings of `all`, and `phenix` on a device that isn't Windows, only give warnings that don't block publishing.
- A device setting that stops the experiment: see [Device settings](https://phenix.sceptre.dev/latest/builder/details/checks/#device-settings).
- A device with no drive: phēnix refuses the topology.
- A `Machine Type` or `VGA` that differs from the `Advanced Settings`: phēnix refuses the topology. It also refuses a `qemu-append` that minimega can't split into arguments, when the device has a `Machine Type` or `VGA`.

For example, a copy of `historian-01` keeps the address 10.10.30.20, and its eth0 isn't connected. The interface with no VLAN blocks publishing, but the address isn't an error yet, because the copy is on no network.

If an included topology gets a hostname that the diagram also uses after the import, Publish refuses. Rename the node in the diagram or in the included topology.

## When the Source Config Changed

A draft comes from a config by import, by upload of a Builder document made from it, or from its published diagram. A change to that config [blocks the draft](https://phenix.sceptre.dev/latest/builder/publishing/#when-the-source-config-changed), except while the config still holds this draft's publication, or the published diagram that the draft comes from. If the config no longer exists, the draft publishes as a new diagram. The draft remembers what it published, even after that snapshot leaves `Draft History`.

## Publishing to a Topology That Names a Builder File

A draft made with `Edit as a draft` from the diagram of a [Builder file](https://phenix.sceptre.dev/latest/builder/details/drafts/#diagrams-read-from-a-file) can update the topology while two conditions hold: the file still has the diagram that the draft comes from, and the topology is still what that diagram publishes. Otherwise the server refuses the publish, although the hint under `Topology Name` says that publishing updates the topology. Publish under a new topology name instead. For a file that comes from an import of a config, the rule in [When the Source Config Changed](#when-the-source-config-changed) also applies.

After the publish, the topology shows the published diagram, not the file, and its card on `Published Diagrams` loses the `File` tag. To keep the file and the topology the same, [replace the file](https://phenix.sceptre.dev/latest/builder/administration/#a-builder-file-beside-a-topology) on the server.

## See Also

- [What each task needs](https://phenix.sceptre.dev/latest/builder/details/administration/#what-each-task-needs): the permissions behind each publish step.
- [Reference](https://phenix.sceptre.dev/latest/builder/reference/#error-codes): the codes in refusals and warnings.
- [Configuration Files](https://phenix.sceptre.dev/latest/configuration/#experiment): the Experiment config that Publish writes.
