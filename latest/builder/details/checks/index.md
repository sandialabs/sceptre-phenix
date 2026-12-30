# Checks and Preflight: Details

These are the rules of the diagram checks and of Preflight. [The Editor](https://phenix.sceptre.dev/latest/builder/editor/#checks-and-warnings) shows how to use them, and [Codes](https://phenix.sceptre.dev/latest/builder/reference/#codes) has the rule and the default severity of each code.

## Checks and Warnings

- Devices from included topologies get no warnings, because they belong to their own topology. A hostname that an included device also uses is still an error, and an address that it also uses is a warning.
- A drive image that the server doesn't have is a warning. If the server doesn't list its disk images, the checks skip the images.
- An issue about the whole diagram, or about a network with no switch, has no `Go to`.

### Rulesets and Addresses

phēnix accepts these settings, but they don't work the way the diagram shows them: a ruleset that the `vrouter` app doesn't apply (`device.rulesets.ignored`, `interface.ruleset.unknown`), an address outside the subnet of its network (`interface.ip.outside-subnet`), a gateway address that no interface has (`network.gateway.unowned`), and subnets that overlap (`network.subnet.overlap`). For the gateway address, the interfaces of external devices and of included topologies count.

None of these warnings blocks publishing. `Publish` and the Topology YAML download list them too.

### Device Settings

phēnix apps don't apply these device settings the way the diagram shows them. The Inspector shows these warnings at the field, and `Publish` and the Topology YAML download list them too. The four that stop the device or the experiment from starting also [block publishing](https://phenix.sceptre.dev/latest/builder/publishing/#what-blocks-publishing).

| Code                             | What happens                                                                                                                                                                                                                                                                                                         |
| -------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `device.drives.none`             | phēnix can't start the device.                                                                                                                                                                                                                                                                                       |
| `device.hardware.conflict`       | phēnix refuses the topology. `Machine Type` or `VGA` differs from the same setting in `Advanced Settings` (`machine`, `vga`, or `-machine` or `-vga` in `qemu-append`). Or the device has a `Machine Type` or `VGA`, and minimega can't split the `qemu-append` into arguments, for example when a quote has no end. |
| `device.router-os.unsupported`   | phēnix doesn't configure the routing or the firewall. It still configures `linux` as Vyatta, but this is deprecated.                                                                                                                                                                                                 |
| `device.interfaces.unconfigured` | phēnix doesn't configure the static interfaces. It does so only on a Router or Firewall, or for OS type `linux`, `rhel`, `centos` or `windows`.                                                                                                                                                                      |
| `device.serial.unconfigured`     | phēnix doesn't set up the serial interfaces.                                                                                                                                                                                                                                                                         |
| `device.injections.unapplied`    | phēnix doesn't apply the file injections or deletions.                                                                                                                                                                                                                                                               |
| `device.ospf.missing`            | The experiment doesn't start. A Vyatta or VyOS router has OS type `vyatta`, `vyos` or `linux`.                                                                                                                                                                                                                       |
| `interface.ospf.outside-area`    | The interface of the minirouter is in no OSPF area.                                                                                                                                                                                                                                                                  |
| `device.ospf-network.unused`     | minirouter doesn't advertise the area network.                                                                                                                                                                                                                                                                       |
| `device.ospf.unused`             | The minirouter has `network.ospf`, but no `ospf` interface.                                                                                                                                                                                                                                                          |
| `device.ntp-server.invalid`      | The experiment doesn't start.                                                                                                                                                                                                                                                                                        |
| `device.ntp-server.ignored`      | phēnix uses only the first device with the `ntp-server` label, in the order of the diagram.                                                                                                                                                                                                                          |
| `device.ntp-server.no-mgmt`      | The Vyatta and VyOS routers get no NTP server, unless an `ntp` app of the scenario names one. VLAN `mgmt` matches in any case.                                                                                                                                                                                       |
| `device.enable-ssh.invalid`      | phēnix doesn't enable SSH. Only Vyatta and VyOS routers read this annotation.                                                                                                                                                                                                                                        |
| `device.autotunnel.invalid`      | phēnix skips each bad entry, and opens no tunnel for a value that isn't a list of texts. Ports are 1 to 65535, and a `dport` of `VNC`, in any case, permits an empty host.                                                                                                                                           |
| `device.default-apps.invalid`    | phēnix runs its default apps. The text `"false"` isn't `false`.                                                                                                                                                                                                                                                      |
| `device.set-hostname.invalid`    | phēnix sets the hostname.                                                                                                                                                                                                                                                                                            |

Devices from included topologies and external devices get none of these warnings, but phēnix still reads the `ntp-server` label of an external device. A device whose `phenix/default-apps` annotation is `false` isn't configured by the phēnix apps, so it gets no warning about its OS type, interfaces, OSPF or `vrouter/enable-ssh`. It still gets the others. phēnix matches interface names in any case, so `ETH0` names `eth0`.

### Fixing an Issue in One Step

Three issues have a `Fix` button:

| Code                      | What Fix does                                                                                                                                                                    |
| ------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `node.hostname.duplicate` | Renames the device to the next free hostname, such as `web-01-2`. If the other device is from an included topology, Fix renames the one in this diagram.                         |
| `interface.ip.shared`     | Gives the interface the first free address of the subnet, by the rules of [Assign addresses](https://phenix.sceptre.dev/latest/builder/details/diagrams/#subnets-and-addresses). |
| `interface.mac.shared`    | Clears the MAC address of the interface, so phēnix makes one at the start of the experiment.                                                                                     |

A read-only draft has no `Fix`, and neither has a device from an included topology: that topology has to fix it. For an IP address, the interface must be on a network that has a subnet with a free address. A router keeps the gateway address, so its interface gets no `Fix`. If several routers have the gateway address, the first one keeps it, and Fix gives each other router a free address.

## Preflight

| Check           | What it compares                                                                                                                                                                                                                            |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Host capacity` | Each device that isn't external, against the free CPUs and memory of the schedulable cluster hosts. Unset values count as 1 vCPU and 512 MB.                                                                                                |
| `Networks`      | The VLANs and the VLAN aliases, against the VLAN range of the experiment that you name and the VLANs of the running experiments. The bridges, against those of the schedulable hosts: the default bridge is `phenix` without an experiment. |
| `Disk images`   | Each drive image, by file name and kind, against the disk images of the server. A new image can take up to 10 seconds to show up.                                                                                                           |
| `Scenario apps` | Each app that the scenarios of the diagram run, against the default apps, the built-in apps and the user apps on the `PATH` of the server. Disabled apps don't count.                                                                       |

Too few free CPUs and a missing bridge are only warnings: VMs can share CPUs, and minimega creates the bridge at the start of the experiment. The report stays until the diagram changes.

If a check is `Unavailable`, Builder still does the other checks. These are the causes:

- Your role doesn't have the permission that the check needs (see [What Each Task Needs](https://phenix.sceptre.dev/latest/builder/details/administration/#what-each-task-needs)).
- Builder can't connect to minimega.
- The server lists no disk images, or doesn't list them within 10 seconds.
- The check took longer than 20 seconds.

## See Also

- [Troubleshooting](https://phenix.sceptre.dev/latest/builder/troubleshooting/index.md): problems with Builder or with a publish, and their fixes.
- [Apps](https://phenix.sceptre.dev/latest/apps/index.md): the default apps that these warnings refer to.
