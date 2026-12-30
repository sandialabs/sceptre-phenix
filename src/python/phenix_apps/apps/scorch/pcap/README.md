# pcap Component

Collects PCAPs from VMs via minimega's `capture pcap` API.

```
type:   pcap
exe:    phenix-scorch-component-pcap
stages: start, stop
```

| Stage | What it does |
|---|---|
| `start` | Stops any leftover captures on the listed VM interfaces, then starts a capture on each one with its own `filter` and `snaplen`. With `mode: namespace`, starts a single capture that covers all of the listed VMs instead. |
| `stop` | Stops the captures, checks that minimega did not report any errors and that every file is valid (using `capinfos`), optionally merges and de-duplicates them, writes `pcap_metadata.json`, and optionally converts the files to JSON. |

Capture happens in minimega's virtual switch, so the guests need nothing
installed.

## What you get

In the component's run folder
(`<files>/scorch/run-<run>/<component name>/loop-<loop>-count-<count>/`):

```
<hostname>-<index>.pcap    one per listed VM interface (moved to raw/ with create_merged_pcap)
merged.pcap                only with create_merged_pcap or mode: namespace
raw/                       only with create_merged_pcap: the per-interface captures
pcap_metadata.json         capinfos output for each capture, and for merged.pcap
*.jsonl                    only with convert_to_json
```

With `format: pcapng`, the files end in `.pcapng` instead.

- File names use the interface's index, never its name: `interface: eth0` on a
  VM where `eth0` is the second interface gives `<host>-1.pcap`.
- With minimega 3.4.0 or later, `pcap_metadata.json` also has what minimega
  reported for each capture: its state (`minimega_state`), how many packets it
  captured (`minimega_packets`) and how many the kernel dropped
  (`minimega_kdrops`). These are from right before the capture was stopped, or
  right after with `mode: namespace`. The file created by
  `create_merged_pcap` does not have them, since minimega did not capture it.
- The `collector` component copies the folder and puts `pcap_metadata.json` in
  its experiment record as `pcap_metadata`.
- Each `.jsonl` is written next to its source. With `create_merged_pcap` the
  originals are in `raw/`, so a Filebeat path of `*.jsonl` only finds
  `merged.jsonl`.

## Before you start

- The VMs exist in the topology and are running when `start` runs.
- The head node (the host running phenix) has `tshark`, `capinfos`, `editcap`
  and `mergecap` (the Wireshark command line tools). On Debian or Ubuntu:
  `sudo apt install -y tshark wireshark-common`.
- `format: pcapng` and `mode: namespace` require minimega 3.4.0 or later on every
  node, and version 3.4.0 or later of the `minimega` Python package on the head
  node. If either one is too old, these two options fail with an error.
  Everything else works with older versions of minimega.

## Metadata

| Field | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `vms` | list | yes | | VMs to capture on, at least one. Each VM and interface once |
| `vms[].hostname` | hostname | yes | | VM in the topology: 2 to 63 letters, digits and interior hyphens |
| `vms[].interface` | index or name | no | `0` | Interface to capture on: an index into the VM's interfaces (`0` is the first, which may be `MGMT`) or a Linux interface name (at most 15 characters) |
| `vms[].filter` | string | no | `filter` | BPF filter for this VM only, overriding `filter` |
| `vms[].snaplen` | integer >= 0 | no | `snaplen` | Snaplen for this VM only, overriding `snaplen` |
| `filter` | string | no | | BPF filter ([syntax](https://biot.com/capstats/bpf.html)), as for tcpdump (`not port 22`), for every VM without its own. May not contain `'`, `"`, `\`, `#`, `$` or line breaks (minimega would misread them) |
| `snaplen` | integer >= 0 | no | | Bytes kept per packet ([snaplen](https://wiki.wireshark.org/SnapLen)), for every VM without its own. `0` or unset is minimega's 1600-byte default. With minimega 3.4.0 or later, any other value must be between 14 and 262144 (65535 with `mode: namespace`) |
| `format` | `pcap` or `pcapng` | no | `pcap` | File format to capture in. `pcapng` requires minimega 3.4.0 or later |
| `mode` | `per_vm` or `namespace` | no | `per_vm` | `per_vm` creates a separate capture for each VM interface, while `namespace` creates a single capture that covers all of the listed VMs. See [Namespace mode](#namespace-mode) |
| `vlans` | list of VLAN names | no | all VLANs except `MGMT` | Which VLANs to capture. Can only be used with `mode: namespace` |
| `create_merged_pcap` | bool | no | `false` | Merge all captures into `merged.pcap` with `mergecap`, moving the originals into `raw/` |
| `dedupe` | bool | no | `true` | Remove duplicate packets from `merged.pcap` with `editcap -d`. Only used with `create_merged_pcap` |
| `convert_to_json` | bool | no | `false` | Convert each capture to Elasticsearch bulk JSON (`tshark -T ek`), written next to it as `<name>.jsonl`. The old name `convertToJSON` still works but is deprecated and logs a warning |
| `merge_timeout` | seconds > 0 | no | `60` | How long `mergecap` and `editcap` may run |
| `tshark_timeout` | seconds > 0 | no | `120` | How long each `tshark` run may take when splitting DoS fragments |

### Namespace mode

By default, this component creates a separate capture for each VM interface.
With `mode: namespace`, it creates a single capture for all of the listed VMs
instead. Each packet is captured once, as it leaves the VM that sent it, so there
is nothing to merge or de-duplicate afterwards, and the special handling of DoS
traffic described below is not needed either. The result is written straight to
the head node as `merged.pcap` (or `merged.pcapng`), even if the VMs are spread
across several cluster hosts.

There are a few things to keep in mind when using it:

- Only traffic sent by the listed VMs is captured. If you need both sides of a
  conversation, list both VMs.
- All of the listed VMs' interfaces on the selected VLANs are captured, so
  `interface`, `filter` and `snaplen` cannot be set for individual VMs. Use
  `vlans` to narrow down the interfaces, and the top-level `filter` and
  `snaplen` for the whole capture.
- `MGMT` is left out by default. To capture it, set `vlans` and include `MGMT`
  in the list.
- `create_merged_pcap` and `dedupe` cannot be used, since there is only one file
  to begin with.

### Merging and duplicates

`editcap -d` compares each packet's length and MD5 hash with the previous four
packets and drops it if one matches, so the earliest copy is kept. Capturing
on both ends of a link sees each packet twice, which is what this removes.

When a `disruption` component in this run (its name is in one of the run's
stage lists, including `loop`) is running a `dos` or `cyber_physical`
disruption, its DoS targets get special handling, since a flood of identical
fragments would otherwise be collapsed. A disruption defined in the scenario
but not listed in this run is ignored. The first matching disruption is used.
For its targets:

1. The non-target captures are merged and de-duplicated.
2. Each target's capture is split into the fragmented (attack) packets and
   everything else. The rest is merged in and de-duplicated again.
3. The fragmented packets are merged in last, without de-duplication.

The `<name>_no_dos_fragments.pcap` files stay in `raw/` (not in
`pcap_metadata.json`, not converted to JSON) and the `<name>_fragmented.pcap`
files are deleted.

## Examples

Capture two RTUs and the SCADA server, leaving the files as they are.

```yaml
components:
  - name: pcap-plain
    type: pcap
    metadata:
      vms:
        - hostname: rtu-1        # interface 0
        - hostname: rtu-2
          interface: eth0
        - hostname: scada
          interface: 1
```

A filtered, truncated capture merged into one de-duplicated file and converted
to JSON, with the Filebeat input that ships the JSON to Elasticsearch. phenix
reads `filebeat.inputs` from the component metadata (this component ignores
it).

```yaml
components:
  - name: pcap-filebeat
    type: pcap
    metadata:
      filter: not port 22
      snaplen: 1500
      create_merged_pcap: true
      dedupe: true
      convert_to_json: true    # Filebeat needs the .jsonl files
      vms:
        - hostname: rtu-1
        - hostname: scada
          interface: 1
      filebeat.inputs:
        - type: log
          enabled: true
          paths:
            - "*.jsonl"
          processors:
            - decode_json_fields:
                fields:
                  - message
                target: scorch.pcap
            # tshark -T ek writes an index line before each packet; drop those
            - drop_event:
                when:
                  has_fields:
                    - scorch.pcap.index._type
            - drop_fields:
                fields: ["message"]
            - timestamp:
                field: scorch.pcap.timestamp
                layouts:
                  - UNIX_MS
```

Capture two VMs on every VLAN except `MGMT`, into a single pcapng file on the
head node. This requires minimega 3.4.0 or later.

```yaml
components:
  - name: pcap-namespace
    type: pcap
    metadata:
      mode: namespace
      format: pcapng
      filter: not port 22
      vms:
        - hostname: rtu-1
        - hostname: scada
```

To check a config before an experiment: `phenix-scorch-validate scenario.yaml`

## Troubleshooting

| Error | Cause and fix |
|---|---|
| `'tshark' is unavailable on this host, which is required for PCAP processing` | Also given for `capinfos`, `editcap` and `mergecap`. Install the Wireshark command-line tools. It fails every stage. |
| `vms: Field required` | The metadata has no `vms` list. Add one. |
| `failed to find node "X" (config=...)` | `X` is not a VM in the topology. Fix the hostname. |
| `interface eth9 does not exist on node X` | No interface of that name on the VM. Use an existing name or an index. |
| `PCAP file doesn't exist: <path>` | `stop` found no file for a listed VM. `start` did not run, another component cleared the capture, or the VM was not running. |
| `minimega cannot capture to '<path>': the path has a space, a quote, or one of \ # $; rename the component or the folder that has it` | The name of the component is part of the path its captures are saved to, and minimega cannot handle some characters there. Rename the component, sticking to letters, digits, `.`, `_` and `-`. If its name is already fine, the problem is one of the other folders in the path. |
| `minimega capture failed: <path>: failed: <error>` | minimega had to stop the capture early, for example because the disk filled up or the VM was removed. The file may be cut short. |
| `mode: namespace requires minimega 3.4.0 or later; the oldest node runs <version>` | At least one node is running a version of minimega that is too old. Upgrade minimega on every node, or remove the field. `format: pcapng` can fail with the same error. |
| `mode: namespace requires the minimega Python package 3.4.0 or later; the installed one is older` | The `minimega` Python package on the phenix host is too old. Upgrade it with `pip install --upgrade minimega`. `format: pcapng` can fail with the same error. |
| `snaplen <n> is not from 14 to 262144, the range minimega accepts for one capture` | minimega 3.4.0 and later only allow a `snaplen` in this range (up to 65535 with `mode: namespace`). Pick a value in the range, or use `0` for the default. |
| `no minimega capture writes <path>; 'start' did not run, or another command stopped it` | `stop` could not find the capture it was supposed to stop. Check that `start` ran, and that nothing else is stopping the capture. Only happens with minimega 3.4.0 or later. |
| warning `minimega namespace capture ... can miss frames of host <host> ...` | Something went wrong with the capture on one of the cluster hosts, so the file may be missing some of that host's traffic. The other hosts are not affected. The end of the warning has the error from minimega. |
| `the experiment has no VLAN besides MGMT to capture; set vlans` | There is nothing to capture, because `MGMT` is left out by default. If you do want to capture `MGMT`, list it in `vlans`. |
| `vms.<n>.interface: not used with mode: namespace ...` | Individual VMs cannot have their own `interface`, `filter` or `snaplen` with `mode: namespace`. Remove the field, or use `mode: per_vm`. |
| `failed validation of PCAP metadata for file <path>` | `capinfos` ran but the file is not a pcap. |
| `PCAP merge failed, output file '<path>' doesn't exist` | `mergecap` produced nothing. Check the status file's logs. |

## Limitations

- With minimega 3.4.0 or later, each capture gets its own filter and snaplen, so
  other captures in the experiment are not affected. A capture without a
  `filter` uses the one set for the namespace, if something else has set one.
  Before 3.4.0, minimega only had one filter and snaplen for the whole
  namespace, so with those versions `start` changes them for its own captures
  and resets them once those are running (the filter to `len >= 0`, which
  matches everything, because minimega drops an empty filter under a namespace).
- Bridge captures are not supported here; the [`mm` component](../mm/README.md)
  has them.
- `start` and `stop` end only the captures on the listed VM interfaces, never
  the namespace's other captures, so the `mm` component's bridge capture can run
  alongside `pcap`. With minimega 3.4.0 or later, other components can even
  capture on the same interfaces without being interrupted.
- Captures write for the whole time between `start` and `stop`. Use `filter`
  and `snaplen` for long runs; `create_merged_pcap` needs room for a second copy
  and `convert_to_json` output is many times larger than the capture.
- Index `0` may be the `MGMT` interface; check the VM's interface order.
- List `pcap` in `start` before the traffic you want and in `stop` after it
  ends, and before `collector` in `stop`. Both stages log a warning when the
  component is missing from a `start` or `stop` list, or a `collector` is listed
  ahead of it in `stop`.
