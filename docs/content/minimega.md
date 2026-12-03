# minimega Integration

phēnix uses [minimega](https://sandia-minimega.github.io/minimega/) as its underlying network and virtual machine emulation backend. The `phenix mm` command provides direct access to send commands to minimega or attach to minimega's interactive console from the phēnix host. For full details on minimega's command set and capabilities, consult the [minimega Documentation](https://sandia-minimega.github.io/minimega/) and the [minimega API Reference](https://sandia-minimega.github.io/minimega/reference/minimega/).

## Command Line Usage

```text
Send commands, or attach, to minimega

  Sends a command to minimega and prints the response, or attaches to the
  interactive minimega console. Exits non-zero if minimega reports an error.

  Flags must come before the minimega command. Everything after the first
  minimega argument, including arguments that start with "-", is passed to
  minimega unchanged, and arguments are quoted for minimega as needed. A
  single argument is sent as-is, so a whole command written in minimega's own
  syntax can be passed as one quoted string.

Usage:
  phenix mm <minimega args>... [flags]

Aliases:
  mm, minimega

Examples:

  phenix mm vm info
  phenix mm -n <experiment name> vm info
  phenix mm -n <experiment name> cc exec ls -a
  phenix mm -n <experiment name> "vm info"
  phenix minimega -a -n <experiment name>

Flags:
  -a, --attach             Attach to minimega console instead of sending commands
  -h, --help               help for mm
  -n, --namespace string   Default minimega namespace to use
```

!!! note
    For a list of global flags supported across all `phenix` subcommands, see [Global Flags](settings.md#global-flags).

## Sending Commands to minimega

You can execute non-interactive minimega commands directly through `phenix mm`.

```bash
# View minimega cluster host status
phenix mm host

# Display minimega VM information across all namespaces
phenix mm vm info

# List active VLANs in minimega
phenix mm vlans
```

`phenix mm` flags, and any [global flags](settings.md#global-flags), must come before the minimega command. Everything after the first minimega argument is passed to minimega unchanged, including arguments that start with `-`, so `phenix mm cc exec ls -a` runs `ls -a` rather than treating `-a` as the `--attach` flag.

phēnix quotes each argument for minimega as needed, so empty arguments and arguments containing spaces, quotes, or `#` arrive intact. A single argument is sent as-is instead, which lets you pass a whole command written in minimega's own syntax as one quoted string, such as `phenix mm "vm info"`.

If minimega errors or the minimega daemon is unreachable, `phenix mm` will exit with a non-zero status and record the error in the phēnix log.

You can also send a minimega command through the REST API with `POST /api/v1/minimega/commands`, just like `phenix mm`. Of the built-in roles, only `Global Admin` can do this, and each command is audited as `minimega-command`.

### Namespace Scoping

When working with experiment-specific VMs or VLANs, use the `--namespace` (`-n`) flag to target a specific minimega namespace. Each running experiment has a minimega namespace with the same name as the experiment.

```bash
# Execute minimega commands within the 'my-experiment' namespace
phenix mm --namespace my-experiment vm info

# Check the network connections of VMs in the 'my-experiment' namespace
phenix mm -n my-experiment .columns name,vlan,bridge,tap,ip vm info
```

With [shell completion](index.md#accessing-the-cli-shell-completion) enabled, `--namespace` completes the names of running experiments, and `phenix mm` completes minimega commands using suggestions from the running minimega.

!!! warning
    Specifying a namespace that does not exist will cause minimega to create it.

## Attaching to the minimega Console

The `--attach` (`-a`) flag opens an interactive minimega console session, allowing real-time interaction with the minimega shell.

```bash
# Attach to the global minimega console
phenix mm --attach

# Attach to the minimega console scoped to a specific experiment namespace
phenix mm -a -n my-experiment
```

To exit the attached console session, type `disconnect` or press `Ctrl+D`.

!!! warning
    Typing `quit` in the console stops the minimega daemon itself, not just the console session. minimega asks you to enter `quit` a second time to confirm.

### Web UI

If the phēnix server is started with `phenix ui --minimega-console` (or
`PHENIX_UI_MINIMEGA_CONSOLE=true`), `Console` in the `Admin` menu opens a
minimega console in the browser.

Your console keeps running while you visit other pages or reload. It ends when
you press `Ctrl+D` or type `disconnect`, when you log out, or shortly after
you close the last tab that has it open. Click `Start a new console` to get a
new one, or `Reconnect` if the connection was lost.

![Console page with its toolbar (Connected, the bennu namespace, Commands, Search, text size, Clear, Copy all and Download, with End console at the right) above a minimega session in the bennu namespace that shows the output of vm info with each VM's host, name, state and IP addresses.](images/console_tab.png){: width=800 .center}

The toolbar above the terminal has these controls:

* **State**: The connection state: Connecting, Connected, Ended, or Connection lost.
* **Namespace**: The experiment whose minimega namespace the console uses. "All (no namespace)" uses no namespace. Running experiments are first in the list. A change starts a new console in the namespace that you select, and then ends the old console. The page asks you to confirm first. If the new console does not start, the old console stays.
* **Commands**: A menu of common minimega commands, and a link to the [minimega API Reference](https://sandia-minimega.github.io/minimega/reference/minimega/). The page erases the text on the command line, and then types the command that you select. It also enters commands that only read data. You must enter commands that change data, such as `vm start`, yourself.
* **Search**: Finds text in the output. Press `Enter` for the next match and `Shift+Enter` for the previous match.
* **Text size**: Makes the text smaller or larger. The browser keeps the size for the next visit.
* **Clear**, **Copy all**, and **Download**: Clear the terminal, copy all of the output, or download the output as a text file. The terminal keeps approximately the last 10,000 lines of output. If the output has more lines, the page tells you that the copy or the file has only the last lines.
* **End console**: Ends your minimega command line after you confirm. minimega and its experiments continue to run.

Keyboard shortcuts:

| Action | Linux and Windows | macOS |
|---|---|---|
| Copy the selected text | `Ctrl+Shift+C` | `Cmd+C` |
| Paste | `Ctrl+Shift+V` | `Cmd+V` |
| Search the output | `Ctrl+F` | `Cmd+F` |
| Clear the terminal, as **Clear** does | `Ctrl+L` | `Ctrl+L` |
| Scroll the output up or down one page | `PageUp` or `PageDown` | `PageUp` or `PageDown` |
| Scroll to the top or bottom of the output | `Shift+Home` or `Shift+End` | `Shift+Home` or `Shift+End` |
| Show the previous or next command | `Up` or `Down` | `Up` or `Down` |
| Search the command history (reverse search) | `Ctrl+R` | `Ctrl+R` |
| Move the focus out of the terminal | `Ctrl+]`, then `Tab` or `Shift+Tab` | `Ctrl+]`, then `Tab` or `Shift+Tab` |

When you enter `quit`, the page shows a warning. The page does not stop the command, and minimega asks for a second `quit`. `quit` with a delay, such as `quit 10`, stops minimega with no second request.

If the connection to the console stops, the page tries to connect again after 1, 2, 4, 8, and 15 seconds. Select **Reconnect now** to try immediately, or **Cancel** to stop.

## minimega Command and Control (`miniccc`)

phēnix and its applications rely on minimega's command and control infrastructure ([miniccc](https://sandia-minimega.github.io/minimega/reference/minimega/)) running inside experiment VMs to execute commands, transfer files, and monitor VM health.

* **VM Execution**: phēnix apps run scripts and commands on VMs via `cc exec`.
* **File Operations**: Files are sent to VMs using `cc send`.
* **State of Health**: Health metrics are collected via C2 probes (e.g., `ip addr`, `systemctl`, `pgrep`).

phēnix sends each of these commands to one VM. With a minimega that has `cc with-filter`, the command names its VM itself (`cc with-filter uuid=<uuid> exec ...`), so these commands set no `cc filter` and any number of them can be posted at the same time. With an older minimega, phēnix sets the namespace's `cc filter`, posts the command and clears the filter, one command at a time for each experiment. phēnix reads the head node's `help cc` to tell the two apart, again each time it reconnects to minimega. If a compute node then rejects `cc with-filter` because it runs an older minimega than the head node, phēnix logs a warning and sets the filter for every command until it reconnects.

One part of phēnix sets `cc filter` on every minimega: the script of the `commands` of the topology nodes, which runs when an experiment starts. It sets `cc filter name=<vm>` for each node in turn and ends with `clear cc filter`.

A `cc filter` is shared by the programs that have not set one of their own. Each `phenix mm` or `minimega -e` command is a new connection to minimega, so a `cc filter` that you set with one of them is used by your next command only if nothing changed it in between: it can be replaced or cleared by a command that phēnix sends, and an unfiltered `cc exec` of yours can pick up a filter that phēnix has set. On a minimega with `cc with-filter` this happens only while the script of an experiment start runs; on an older minimega it happens with every command phēnix sends. Name the filter in the command (`phenix mm -n <experiment name> cc with-filter name=<vm> exec ...`) where minimega has it.

## Daemon Configuration and Socket Access

By default, phēnix connects to minimega via a UNIX domain socket.

| Setting | Default | Description |
| :--- | :--- | :--- |
| `--base-dir.minimega` | `/tmp/minimega` | Base directory for minimega runtime state. |
| `MM_SOCKET_PATH` | `/tmp/minimega/minimega` | Path to the minimega command socket. |
| `MM_FILEPATH` | `/phenix/images` | Base directory for minimega disk images. |
| `--deploy-mode` | — | Deploy mode for minimega VMs (`all`, `no-headnode`, `only-headnode`). |

## Common Workflows

### 1. Debugging Experiment VMs

When troubleshooting virtual machine or network deployment issues, use `phenix mm` to inspect minimega's internal state:

```bash
# Check detailed VM status and tap interface mappings
phenix mm -n my-experiment vm info

# Inspect recent minimega log entries (the log ring must first be enabled,
# for example with `phenix mm log ring 1000`)
phenix mm log ring
```

### 2. Monitoring Cluster Hosts

In multi-node minimega deployments, use `phenix mm` to verify cluster connectivity and host status:

```bash
# Verify health of all minimega headnodes and compute nodes
phenix mm host
```

## See Also

* [phenix mm](cli/mm.md): send commands to minimega through phēnix.
* [Hosts](hosts.md): the cluster hosts in the web UI.
* [Doctor](doctor.md): checks that phēnix can reach minimega.
* [Troubleshooting](troubleshooting.md#minimega-issues): fixes for minimega problems.
