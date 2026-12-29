# phenix host

Every command on this page also accepts the [global flags](https://phenix.sceptre.dev/latest/cli/#options).

## phenix host

Cluster host management

### Synopsis

```text
Cluster host management

  Shows the cluster nodes that minimega reports, as the Hosts page of the web
  UI does. The commands ask minimega in the CLI process, and do not need
  phenix ui to run.
```

```text
phenix host [flags]
```

### Options

```text
  -h, --help   help for host
```

## phenix host list

Display a table of the cluster hosts

### Synopsis

```text
Display a table of the cluster hosts

  Shows each node with its CPUs, load, memory in MB, VMs and network traffic
  in MB/s. The commits are what the VMs on the node ask for. A node that is
  not schedulable gets no VMs from the schedulers. The QEMU column is empty
  when the minimega of the node does not report the QEMU version. -o json and
  -o yaml print each node with the fields of GET /hosts.
```

```text
phenix host list [flags]
```

### Options

```text
  -h, --help            help for list
  -o, --output string   Output format (table, json, yaml) (default "table")
```

## See Also

- [Hosts](https://phenix.sceptre.dev/latest/hosts/index.md): the Hosts page.
