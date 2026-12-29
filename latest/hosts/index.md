# Hosts

The `Hosts` page (in the `Resources` menu) lists the nodes in the minimega mesh and how busy each one is.

`Load`, `RAM Used` and `Disk Used` turn yellow at 65% and red at 85%. Load is measured against the host's CPU count, so a load of 4 is green on an 8-CPU host and red on a 4-CPU host. `Disk Used` is for the disks that hold the phēnix and minimega base directories, and is measured at most once a minute. The line under each host name is the QEMU version of the host's default `kvm` binary. If the host's minimega does not report it, the page shows no line.

## Command Line

`phenix host list` shows each node's CPUs, load, memory, VMs, network traffic and QEMU version, and doesn't need a running `phenix ui`. See [phenix host](https://phenix.sceptre.dev/latest/cli/host/index.md).

```shell
phenix host list

# Each node with the fields of GET /api/v1/hosts
phenix host list -o json
```

## See Also

- [minimega](https://phenix.sceptre.dev/latest/minimega/index.md): how phēnix uses the minimega cluster.
- [Scheduling an Experiment](https://phenix.sceptre.dev/latest/experiments/#scheduling-an-experiment): choose which host runs each VM.
