# Node annotations

`annotations` on a topology node (`spec.nodes[].annotations`) is a free map of
hints for apps. This file lists the annotations that phenix itself reads, and
how it reads each value. What each one does is in
<https://phenix.sceptre.dev/latest/apps/>.

## Where to set one

- In the Topology config, for one node.
- For every VM of a new experiment:
  `phenix experiment create --node-annotation key=value`. A VM that already
  has the key keeps its value, and the Topology config does not change.
- For one VM of an existing experiment:
  `phenix vm set <exp> <vm> --annotation key=value`. Repeat the flag for each
  annotation: the command replaces them all. Apps read most annotations at
  the start, so a change to a running experiment works at its next start.

The last two check the value of five annotations only:

- `phenix/default-apps` must be a boolean.
- `phenix/startup-autotunnel` must be a list of strings.
- `phenix/startup-via-cc` must not be a blank string.
- `vrouter/vyos-password` and `vrouter/enable-ssh` must be strings.

They accept any value for each other annotation, such as
`phenix/startup-set-hostname=0`. A Topology config gets none of these checks.
For a value that phenix accepts, the app decides, as the table shows.

## Annotations and their values

| Annotation | Read by | Value | A wrong value in a Topology config |
|---|---|---|---|
| `phenix/default-apps` | All default apps | `false` turns off `ntp`, `serial`, `startup`, and `vrouter` for the node | Not a YAML boolean (`"false"`, `0`): ignored, the apps stay on |
| `phenix/startup-set-hostname` | `startup` | `false` keeps the hostname of the guest | Not a YAML boolean: ignored |
| `phenix/startup-via-cc` | `startup` | True sends the startup scripts through miniccc, not disk injection | A boolean, a number (always true, even `0`), or a string (`false` and `0` are false, and any other string is true) |
| `phenix/startup-autotunnel` | `startup` | A list of port forwards, each `sport`, `sport:dport`, or `sport:dhost:dport` | A bad entry is logged and skipped |
| `phenix/domain-controller` | `startup` (Windows) | `true` on a Windows domain controller: the script waits for its domain services | |
| `phenix/windows-rearm` | `startup` (Windows) | `true` stops the Windows licensing prompt and rearms the license | |
| `vrouter/vyos-password` | `vrouter` | The `vyos` login password | Not a string, empty, or with a single quote or control character: `pre-start` stops with an error |
| `vrouter/enable-ssh` | `vrouter` | An interface name or an IP address for SSH to listen on | |
| `vncBanner` | Web UI | A string, or a map with `topBanner` and `bottomBanner` | An unknown key or color is ignored with a logged warning |

- When the first drive of the node has `inject_partition: 0`,
  `phenix/startup-via-cc` is also on. A node with `do_not_boot` gets no
  delivery through miniccc.
- Through the REST API, `phenix/startup-autotunnel` needs the `create`
  permission on `vms/forwards` for the VMs. The CLI does not check it.

## Example

```yaml
spec:
  nodes:
    - type: VirtualMachine
      general:
        hostname: web-01
      annotations:
        phenix/startup-via-cc: true
        phenix/startup-autotunnel: ["8080:80"]
      # ...
    - type: Router
      general:
        hostname: rtr-01
      annotations:
        vrouter/enable-ssh: IF0
      # ...
```
