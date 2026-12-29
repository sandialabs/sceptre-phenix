# phenix topology

Every command on this page also accepts the [global flags](https://phenix.sceptre.dev/latest/cli/#options).

## phenix topology

Show what phenix derives from a stored topology

### Synopsis

```text
Show what phenix derives from a stored topology

  The commands read the Topology config from the phenix store, as
  phenix config get does, and do not need phenix ui to run. Use phenix config
  to create, edit, and delete topologies.
```

```text
phenix topology [flags]
```

### Options

```text
  -h, --help   help for topology
```

## phenix topology launchable-vm-names

Display a table of the VMs that phenix launches for a topology

### Synopsis

```text
Display a table of the VMs that phenix launches for a topology

  Lists the general.hostname of each node that phenix launches in minimega,
  in topology order. These are the minimega VM names of an experiment of the
  topology. External nodes and nodes marked general.do_not_boot are left
  out. -o json and -o yaml print the body of
  GET /topologies/{topo}/launchable-vm-names.
```

```text
phenix topology launchable-vm-names <topology name> [flags]
```

### Examples

```text
phenix topology launchable-vm-names water-plant
phenix topology launchable-vm-names water-plant -o json
```

### Options

```text
  -h, --help            help for launchable-vm-names
  -o, --output string   Output format (table, json, yaml) (default "table")
```

## phenix topology network-segments

Display a table of the layer-2 network segments of a topology

### Synopsis

```text
Display a table of the layer-2 network segments of a topology

  Groups the interfaces of the topology's nodes by effective bridge and VLAN,
  each segment and interface in first-seen topology and interface order. An
  interface without a bridge is on the phenix bridge, and one without a VLAN
  is on the segment with VLAN (none). External nodes are included. Launchable
  is false for external nodes and nodes marked general.do_not_boot. -o json
  and -o yaml print the body of GET /topologies/{topo}/network-segments.
```

```text
phenix topology network-segments <topology name> [flags]
```

### Examples

```text
phenix topology network-segments water-plant
phenix topology network-segments water-plant -o json
```

### Options

```text
  -h, --help            help for network-segments
  -o, --output string   Output format (table, json, yaml) (default "table")
```

## See Also

- [Topology](https://phenix.sceptre.dev/latest/configuration/#topology): how to write a topology and its node interfaces.
