# minimega (mm) Component

Runs minimega actions at chosen points of a SCORCH run: packet captures on a
bridge or on VM interfaces, starting and stopping VMs, and connecting or
disconnecting VM interfaces from VLANs. Use it to script changes to a running
experiment, such as cutting a link mid-run or capturing only during an attack.

```
type:   mm
exe:    phenix-scorch-component-mm
stages: configure, start, stop, cleanup
```

In each stage the component runs the top-level bridge commands for that stage,
in order, then each `vms` entry's commands for that stage, in order.

| Command | Where | What it does |
|---|---|---|
| `start_capture` | bridge | Starts a capture of everything on `capture.bridge`, written to `capture.filename` (default `<bridge>-<UTC time>.pcap`) |
| `stop_capture` | bridge | Stops the captures this component started on `capture.bridge` (or on every bridge, if set to `all`) and copies the capture files back to the head node; with `capture.convert`, converts them to JSON |
| `start_namespace_capture` | namespace | Starts a single capture of the experiment's traffic across all cluster hosts, saved to one file on the head node. Requires minimega 3.4.0 or later |
| `stop_namespace_capture` | namespace | Stops the namespace captures this component started; with `capture.convert`, converts them to JSON. Requires minimega 3.4.0 or later |
| `start` | VM | Starts the VM |
| `stop` | VM | Stops (pauses) the VM |
| `connect` | VM | Connects interface `connect.interface` to VLAN `connect.vlan` (on `connect.bridge`, or the bridge it was on). Moves an already connected interface |
| `disconnect` | VM | Disconnects interface `disconnect.interface` |
| `start_capture` | VM | Starts a capture on interface `capture.interface`, written to `capture.filename` (default `<hostname>-<interface>-<UTC time>.pcap`) |
| `stop_capture` | VM | Stops the capture on `capture.interface`, or every capture on the VM if that is not set, and copies the files back; with `capture.convert`, converts them |

## What you get

In the component's run folder
(`<files>/scorch/run-<run index>/<component name>/loop-<loop>-count-<count>/`):

```
<bridge>-<UTC time>.pcap               a bridge capture (or your filename)
<hostname>-<interface>-<UTC time>.pcap a VM interface capture (or your filename)
<name>.pcap.jsonl                      with convert: Elasticsearch bulk JSON (tshark -T ek)
<stage>-<UTC time>.json                the SCORCH status file (logs, and the error on failure)
```

`.pcap` is added to a filename that does not end in it (or `.pcapng`, when using
the `pcapng` format). Namespace captures are named
`<experiment>-namespace-<UTC time>.pcap` by default, and if that file already
exists, a number is added to the end of the name (`-2`, `-3`, and so on). The
captures exist from `start_capture` but are only complete, and only copied to
the head node, after the matching `stop_capture`.

## Before you start

- `convert` needs `tshark` on the host running phenix (the headnode).
- Namespace captures and `format: pcapng` require minimega 3.4.0 or later on
  every node, and version 3.4.0 or later of the `minimega` Python package on the
  head node. If either one is too old, a stage that needs them fails before
  running any commands. Everything else works with older versions of minimega.

## Metadata

Top level:

| Field | Type | Default | Meaning |
|---|---|---|---|
| `configure`, `start`, `stop`, `cleanup` | list of bridge commands | none | Bridge commands for that stage |
| `vms` | list | none | VMs with their own commands |
| `transfer_poll_interval` | seconds > 0 | `2` | With `convert`, how often to check that the captures reached the head node |
| `convert_timeout` | seconds > 0 | `600` | With `convert`, how long to wait for the captures to reach the head node, and the limit for each `tshark` conversion. On timeout the component logs an error and carries on |

A bridge command:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `type` | `start_capture` or `stop_capture` | yes | |
| `capture.bridge` | bridge name (up to 15 characters) | yes | Bridge to capture on (the experiment's bridge is usually `phenix`) |
| `capture.filename` | file name | no | For `start_capture`; letters, digits and `. _ : + -` only, no directory |
| `capture.filter` | BPF filter | no | For `start_capture`, as for tcpdump (`port 80`); no quotes, backslashes, `#`, `$` or line breaks |
| `capture.snaplen` | integer >= 0 | no | For `start_capture`: bytes kept per packet (`0` means minimega's 1600-byte default). With minimega 3.4.0 or later, any other value must be between 14 and 262144 (65535 for namespace captures) |
| `capture.format` | `pcap` or `pcapng` | no | For `start_capture`: file format to capture in. If not set, it depends on the filename: `pcapng` if it ends in `.pcapng`, otherwise `pcap`. `pcapng` requires minimega 3.4.0 or later. With an older version, using a `.pcapng` filename without setting `format` gives you a regular `pcap` file named `<name>.pcapng.pcap` |
| `capture.convert` | bool | no (`false`) | For `stop_capture`: convert the captures to JSON |

A namespace command (`start_namespace_capture` or `stop_namespace_capture`):

| Field | Type | Required | Meaning |
|---|---|---|---|
| `capture.filename`, `capture.filter`, `capture.snaplen`, `capture.format` | | no | For `start_namespace_capture`: same as for a bridge capture, except the default filename is `<experiment>-namespace-<UTC time>.pcap` |
| `capture.vlans` | list of VLAN names | no | For `start_namespace_capture`: which VLANs to capture. Defaults to every VLAN in the experiment except `MGMT` |
| `capture.vms` | list of hostnames | no | For `start_namespace_capture`: only capture traffic sent by these VMs. Replies from a VM that is not listed will be missing from the capture, so list both sides if you need the whole conversation. Defaults to all VMs and host taps |
| `capture.bridges` | list of bridge names | no | For `start_namespace_capture`: only capture on these bridges. Defaults to every bridge the experiment uses |
| `capture.convert` | bool | no (`false`) | For `stop_namespace_capture`: convert the captures to JSON |

The `capture` block is optional for both commands.

A `vms` entry:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `hostname` | word (no whitespace, quotes, `#`, `$` or backslashes) | yes | VM in the experiment. `start`, `stop`, `connect` and `disconnect` also accept a minimega target that matches several VMs, such as `vm[1-3]` or `a,b`. Captures only work with the name of a single VM (or `all`, for `stop_capture`) |
| `configure`, `start`, `stop`, `cleanup` | list of VM commands | no | Commands for that stage |

A VM command:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `type` | `start`, `stop`, `connect`, `disconnect`, `start_capture` or `stop_capture` | yes | |
| `connect.interface`, `connect.vlan` | integer or word | for `connect` | Interface index (from `0`, in the topology's order) and the experiment's VLAN name or ID |
| `connect.bridge` | bridge name (up to 15 characters) | no | Bridge for the VLAN; defaults to the one the interface was on (minimega's default bridge if it was on none) |
| `disconnect.interface` | integer or word | for `disconnect` | Interface index |
| `capture.interface` | integer or word | for `start_capture` | Interface index to capture on |
| `capture.filename`, `capture.filter`, `capture.snaplen`, `capture.format` | | no | As for a bridge capture |
| `capture.interface` | integer or word | no | For `stop_capture`: stop only this interface's capture (default: all of the VM's captures) |
| `capture.convert` | bool | no (`false`) | For `stop_capture` |

## Examples

Capture the experiment bridge (minus SSH) for the whole run, and convert it for
Elasticsearch at the end.

```yaml
components:
  - name: bridge-capture
    type: mm
    metadata:
      start:
        - type: start_capture
          capture:
            bridge: phenix
            filter: not port 22
      stop:
        - type: stop_capture
          capture:
            bridge: phenix
            convert: true
```

Capture every VLAN except `MGMT`, across all of the cluster hosts, into a single
pcapng file on the head node, and convert it to JSON when the run stops. This
requires minimega 3.4.0 or later.

```yaml
components:
  - name: namespace-capture
    type: mm
    metadata:
      start:
        - type: start_namespace_capture
          capture:
            format: pcapng
            filter: not port 22
      stop:
        - type: stop_namespace_capture
          capture:
            convert: true
```

Cut an RTU off the network when the run starts and reconnect it when it stops,
capturing the SCADA server's first interface meanwhile.

```yaml
components:
  - name: rtu-outage
    type: mm
    metadata:
      vms:
        - hostname: rtu-1
          start:
            - type: disconnect
              disconnect:
                interface: 0
          stop:
            - type: connect
              connect:
                interface: 0
                vlan: ot
        - hostname: scada
          start:
            - type: start_capture
              capture:
                interface: 0
                filename: scada-outage.pcap
                snaplen: 1500
          stop:
            - type: stop_capture
```

To check a config before an experiment: `phenix-scorch-validate scenario.yaml`

## Troubleshooting

| Error | Cause and fix |
|---|---|
| `start.0: Input tag 'connect' found using 'type' does not match any of the expected tags: 'start_capture', 'stop_capture', 'start_namespace_capture', 'stop_namespace_capture'` | A VM command (`start`, `connect`, ...) was put in a top-level stage list. Move it under a `vms` entry. |
| `stop.0.stop_capture.capture.bridge: Field required` | A bridge capture without `capture.bridge`. |
| `vms.0.start.0.connect.connect: Field required` (or `disconnect.disconnect`, `start_capture.capture.interface`) | The command is missing its details block, or the interface. |
| `start.0.start_capture.capture.filename: String should match pattern '^[A-Za-z0-9._:+-]+$'` | A filename has a directory part or other characters. A word, or a `filter` (spaces allowed), with quotes fails the same way. |
| `default capture file name 'vm[1-3]-0-<time>.pcap' has characters outside letters, digits and . _ : + -; set capture.filename` | The default filename is based on `hostname`, which is a pattern here. Captures only work with a single VM, so setting `capture.filename` will not help. Add a separate `vms` entry for each VM instead. |
| `stop.0.stop_capture.capture.convert: Input should be a valid boolean, unable to interpret input` | `convert` must be `true` or `false`. |
| `format: pcapng requires minimega 3.4.0 or later; the oldest node runs <version>` | At least one node is running a version of minimega that is too old. Upgrade minimega on every node, or stop using `format: pcapng`. `start_namespace_capture` and `stop_namespace_capture` can fail with the same error. |
| `format: pcapng requires the minimega Python package 3.4.0 or later; the installed one is older` | The `minimega` Python package on the phenix host is too old. Upgrade it with `pip install --upgrade minimega`. `start_namespace_capture` and `stop_namespace_capture` can fail with the same error. |
| `format: pcapng, but filename ends in .pcap` | The format and the filename do not match. Change one of them, or remove `format` and let the filename decide. The same goes for `format: pcap` with a `.pcapng` filename. |
| `minimega cannot capture to '<path>': the path has a space, a quote, or one of \ # $; rename the component or the folder that has it` | The name of the component is part of the path its captures are saved to, and minimega cannot handle some characters there. Rename the component, sticking to letters, digits, `.`, `_` and `-`. If its name is already fine, the problem is one of the other folders in the path. |
| `unable to start pcap capture for bridge <bridge>: <minimega error>` | minimega refused the capture; the `<minimega error>` says why. Check the bridge name first. |
| `unable to start pcap capture for the namespace: <minimega error>` | minimega refused the capture, usually because a name in `vlans` is unknown or a bridge has no mirrors left. Double check `bridges` too: a typo there is not an error, it just leaves you with an empty file. |
| `node <vm> does not exist` | One of the names in `capture.vms` is not a VM in the topology. Fix the name. |
| `the experiment has no VLAN besides MGMT to capture; set vlans` | There is nothing to capture, because `MGMT` is left out by default. If you do want to capture `MGMT`, list it in `capture.vlans`. |
| `unable to stop pcap capture on bridge <bridge>: no pcap capture of this component on bridge <bridge>` | This component does not have a capture running on the bridge. Check there is a matching `start_capture`. |
| `unable to stop pcap capture(s) for the namespace: no namespace capture of this component is running` | This component does not have a namespace capture running. Check there is a matching `start_namespace_capture`. |
| `minimega capture failed: <path>: failed: <error>` | minimega had to stop the capture early, for example because the disk filled up. The file may be cut short. |
| warning `minimega namespace capture ... can miss frames of host <host> ...` | Something went wrong with the capture on one of the cluster hosts, so the file may be missing some of that host's traffic. The other hosts are not affected. The end of the warning has the error from minimega. |
| `unable to start pcap capture for interface <i> on <vm>: <minimega error>` | minimega refused it; check the VM name and the interface index. |
| `unable to connect interface <i> on <vm> to VLAN <vlan>: <minimega error>` | Check the VM name, the interface index and the VLAN. |
| `unable to start vm <vm>: <minimega error>` / `unable to stop vm ...` | Check the VM name or pattern. |
| `unable to stop pcap capture ...: <minimega error>` | Stopping the capture or copying the files back failed; the `<minimega error>` says why. If a file could not be copied (`unable to copy to the head node: <path>: ...`), the rest of them still were. Check there is a matching `start_capture`. |
| `PCAP --> JSON conversion of <file> failed` | `tshark` is missing on the phenix host, exited with an error, or ran past `convert_timeout`. No `.jsonl` is written for that capture, so the next `stop_capture` with `convert` tries it again. |
| `pcap transfer to head node not done after <n>s` | The captures did not reach the head node within `convert_timeout`; nothing was converted. Raise `convert_timeout`. |

## Limitations

- A `start_capture` with no later `stop_capture` for the same bridge or VM
  interface keeps running after the run; the component logs a warning when it
  sees this.
- A bridge capture sees everything on the bridge, management traffic included;
  use a `filter`.
- `filter` and `snaplen` apply only to the capture started by the same command.
  Before 3.4.0, minimega only had one filter and snaplen for the whole
  namespace, so with those versions the component sets them right before starting
  the capture and resets them right after (the filter to `len >= 0`, which
  matches everything).
- Bridge captures only run on the headnode's minimega instance (the one phenix
  connects to), not on other nodes in the cluster. To capture across the whole
  cluster, use `start_namespace_capture` instead. VM captures are written on
  the node running the VM.
- With minimega 3.4.0 or later, stopping a bridge or namespace capture leaves
  other components' captures alone, even if they are on the same bridge. Before
  3.4.0, stopping a bridge capture stops every capture the experiment has on that
  bridge.
- The same thing happens with 3.4.0 or later if the head node is not one of the
  experiment's hosts, which is the case on a cluster with the default
  `no-headnode` deploy mode. minimega does not list the head node's bridge
  captures in this setup, so the component cannot tell which ones it started, or
  if one of them failed. `convert` still works, since it uses the
  `start_capture` commands in the metadata to find the files.
- A VM `stop_capture` stops every capture on the VM, or on `capture.interface`
  if that is set, including any started by other components.
- Open vSwitch only supports 32 mirrors per bridge. Bridge and namespace captures
  count toward that limit, along with minimega's `tap mirror` command and
  anything else that sets up a mirror. Going over it is an error with minimega
  3.4.0 or later, but older versions will not tell you. VM captures do not use
  mirrors, so the limit does not apply to them.
