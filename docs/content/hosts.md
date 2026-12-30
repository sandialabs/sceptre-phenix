# Hosts

The `Hosts` page (in the `Resources` menu) lists the nodes in the minimega
mesh and how busy each one is.

![Hosts page with the host totals, the Problems filter, the Expand all button and the search box above the table. Each row shows a node's name and QEMU version, tags, CPUs, commits, load, RAM, disk use, network rates, interfaces, VMs and uptime. The first row is open and lists its VMs by experiment.](images/hosts_table.png){: width=800 .center}

`Load`, `RAM` and `Disk Used` turn yellow at 65% and red at 85%. Load is
measured against the host's CPU count, so a load of 4 is green on an 8-CPU
host and red on a 4-CPU host. `Disk Used` is for the disks that hold the
phēnix and minimega base directories, and is measured at most once a minute.
The line under each host name is the QEMU version of the host's default `kvm`
binary. If the host's minimega does not report it, the page shows no line.

`CPU Commit` and `RAM Commit` show what the VMs on a host ask for: the sum of
their vCPUs or RAM, and that sum as a percent of the host's CPUs or RAM. A
host can commit more than it has, as VMs seldom use all of it at once.
`CPU Commit` turns yellow above 100% and red above 200%. `RAM Commit` turns
yellow above 85% and red above 100%.

`Network` shows the data that the host receives (Rx) and sends (Tx), in MB/s.
`Interfaces` counts the network interfaces of the VMs on the host.

Each host has a `Schedulable` or a `Not schedulable` tag, and the head node
has a `Head node` tag. The schedulers place no VMs on a host that is not
schedulable by default. An experiment with the deploy mode `all` or
`only-headnode` still runs VMs there.

## Totals and Filters

The totals above the table count every host: hosts, CPUs, RAM used of the
total, VMs and `Problems`. If the 1-minute load, the RAM or a disk of a host
is at 65% or above, the host has a problem. A commit never makes a problem. Click
`Problems` to show only the hosts with a problem, and click it again to show
all hosts.

`Find a Host` shows the hosts whose name contains the text, in any case. The
clear button beside it also turns off the `Problems` filter.

## VMs on a Host

Click the arrow beside a host's name to list its running VMs. The first row
that you open loads the list, and the other rows use it. While a row is open,
the list updates once a minute. The VMs are in one group for each experiment,
with links to the experiment and to each VM. If a host has no VMs, or your
role cannot list VMs, the arrow does not show. Click `Expand all` to open
every row that the table shows, on all its pages, and `Collapse all` to close
them.

The `VMs` column counts every minimega VM on the host. The list shows only
the running VMs of running experiments that your role can see. A line under
the list counts the VMs that it does not show.

## Command Line

`phenix host list` shows each node's CPUs, load, memory, VMs, network
traffic and QEMU version, and doesn't need a running `phenix ui`. See [phenix host](cli/host.md).

```shell
phenix host list

# Each node with the fields of GET /api/v1/hosts
phenix host list -o json
```

## See Also

* [minimega](minimega.md): how phēnix uses the minimega cluster.
* [Scheduling an Experiment](experiments.md#scheduling-an-experiment): choose which host runs each VM.
