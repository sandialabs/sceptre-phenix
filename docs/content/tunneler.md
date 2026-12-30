# Tunneler

The `phenix-tunneler` is a small application that runs on a user's local
machine to forward TCP traffic from VMs in a running experiment down to
local ports. This lets a user interact with a VM directly using command line tools, instead of having to go through noVNC in a browser. A common
example is using a real RDP client to connect to a Windows VM instead of
interacting with it through noVNC (which enables things like copy/paste
support that noVNC does not). For copy and paste in the web console, see
[Copy and Paste](vms.md#copy-and-paste).

Traffic is proxied through the phēnix UI server over a WebSocket
connection, so the local machine only needs network access to the phēnix
UI.

```mermaid
flowchart LR
    client[Local client, such as RDP] -->|source port| tunneler[phenix-tunneler]
    tunneler -->|WebSocket| ui[phēnix UI server]
    ui -->|TCP| host[minimega tunnel on the cluster host of the VM]
    host -->|miniccc| vm[miniccc agent in the VM]
    vm -->|destination port| dst[Destination host]
```

## Downloading the Tunneler

Click the `Tunneler` button near the right-hand end of the
banner at the top of the phēnix UI.

![The Tunneler page, opened from the Tunneler button in the banner, with the Tunneler Downloads table above the Quick Start, and the Tunneler Documentation button after the Quick Start text](images/tunneler_page.png)

This page lists the `phenix-tunneler` builds on the phēnix server, with a
`Download` link for each OS and architecture, and a `Quick Start` that sums up
the steps below. phēnix ships these builds:

| OS      | Architecture |
| ------- | ------------ |
| Linux   | amd64        |
| Linux   | arm64        |
| macOS   | arm64        |
| macOS   | amd64        |
| Windows | amd64        |
| Windows | arm64        |

Download the binary that matches your local machine and make it
executable (on Linux/macOS, `chmod +x phenix-tunneler-<os>-<arch>`).

!!! note
    The `Tunneler` button, and its downloads, are only available if the
    phēnix server has been configured to serve tunneler binaries (a
    `downloads/tunneler` directory must exist in the directory the phēnix
    server runs from when it starts). This will be the case if you have a typical deployment using the Docker image.

## Starting the Tunneler Server

Once downloaded, start the tunneler's local proxy server with the `serve`
subcommand, passing it the full URL to the phēnix UI:

```shell
phenix-tunneler serve https://phenix.example.com
```

If authentication is enabled in the phēnix UI, credentials must also be
provided via one of the following flags:

* `--username` (`-u`) -- the phēnix username to log in with. The tunneler
  will prompt for the corresponding password (input is hidden) and use it
  to log in to phēnix on your behalf.
* `--auth-token` (`-t`) -- an existing phēnix API/JWT auth token, used in
  place of a username/password login. The username is parsed directly out
  of the token, so a separate `--username` isn't needed.
* `--use-cookie` (`-c`) -- optional, only used alongside `--auth-token`.
  Sets the name of a cookie to send the auth token in, in addition to the
  `X-Phenix-Auth-Token` header, for phēnix deployments that expect the
  token as a cookie.

```shell
# log in interactively with a username/password
phenix-tunneler serve https://phenix.example.com --username jdoe

# use an existing auth token instead of logging in
phenix-tunneler serve https://phenix.example.com --auth-token <token>
```

The `serve` command keeps running in the foreground and needs to stay
running for as long as forwarded ports should remain reachable locally.
While it runs, it:

* Connects to phēnix over a WebSocket and listens for port forward
  create/delete events happening across the phēnix UI.
* Fetches the list of port forwards that already exist for the logged-in
  user and creates local listeners for each of them.
* Automatically creates a new local listener any time the logged-in user
  creates a new port forward for a VM in the phēnix UI (see below).
* Exposes a local Unix domain socket (at
  `$TMPDIR/phenix/tunneler.sock`) that the other `phenix-tunneler`
  subcommands (`list`, `activate`, `deactivate`, `move`) use to manage
  listeners while `serve` is running.

## Creating a Port Forward for a VM

With `phenix-tunneler serve` running locally, create a port forward for a
VM from the phēnix UI:

1. Open a running experiment and click on a VM's name in the VM table to
   open its details.
2. Click the `Port forward` button under `More actions`, or the `add` link
   beside the `Port forwards` section. Either one requires the VM to be
   running with an active miniccc agent; the button's tooltip says so when
   it is not.
3. Fill out the `Create New Port Forward` dialog:
    * `Source Port` -- the port to listen on locally.
    * `Destination Host` -- the host, reachable from the VM, to forward
      traffic to (typically the VM's own IP address).
    * `Destination Port` -- the port on the destination host to forward
      traffic to (e.g., `3389` for RDP).
4. Click `Create`.

If the port forward was created by the same user that's logged into the
running `phenix-tunneler serve` process, the local listener is activated
automatically -- no further action is needed. Port forwards created by
other users show up too, but must be activated manually (see
[`activate`](#activate-id) below) before they can be used locally.

Once a local port is listening, connect to it with whatever application
is appropriate (an RDP client, a database client, `ssh`, etc.) and
traffic will be forwarded through the phēnix UI server to the VM.

Existing port forwards for a VM are listed in the `Port forwards` section
of the same VM details, each with the user that created it, and can be
removed by clicking the trash icon next to a forward.

### Port Forward Status

`phenix ui` keeps each port forward until its owner removes it or the
experiment stops. When the tunnel of a port forward closes, phēnix opens it
again on the same port of the cluster host, or on a free port when another
program uses that port. Your tunneler keeps working.
A tunnel closes, for example, after a VM restart, reset, redeploy, kill and
start, or snapshot restore, and when the miniccc agent of the VM reconnects.
phēnix checks the port forwards every 10 seconds, and at once after a VM
action in the phēnix UI.

The `Port forwards` panel of the VM console and the VM details show the
status of each port forward:

* `Active`: the tunnel is open.
* `Waiting`: phēnix waits for the VM to run, or for its miniccc agent, before
  it opens the tunnel. A paused VM keeps its tunnel.
* `Retrying`: phēnix could not open the tunnel. The panel shows the error.
  phēnix tries again after 5 seconds, and doubles the delay after each
  failure, up to 2 minutes, until the experiment stops.

phēnix logs a warning at the first failure of a port forward, an error after
five failures in a row, and an info message when the tunnel is open again.
A running VM whose miniccc agent does not connect within 5 minutes also
counts as a failure.

When `phenix ui` restarts, it reads the `phenix/startup-autotunnel`
annotations of each running experiment again. It takes over the tunnels of
these port forwards that are still open, and opens the others. phēnix does
not know the port forwards that users created before the restart. Their
tunnels stay open in minimega until the experiment stops. Create these port
forwards again.

You can also manage port forwards from the phēnix server with
`phenix vm forward add`, `list` and `remove` (this needs a running
`phenix ui`). Forwards added this way are owned by `global-admin`, so other
users have to [`activate`](#activate-id) them in their tunneler.

```shell
phenix vm forward add my-exp my-vm 80 --host 10.0.0.5 --source-port 8080
phenix vm forward list my-exp my-vm
```

## Managing Listeners from the Local Web App

The `serve` command provides an option for also serving up a local web
application for listing and managing listeners. It is disabled by default, and
can be enabled with the `--web-listen 127.0.0.1:8080` flag (the address or
port can be changed if needed).

![phēnix tunneler page listing three port forwards with their VM, remote and local addresses, state, Enable or Disable buttons and a port field to move them.](images/tunneler_web_app.png)

## Managing Listeners from the Command Line

While `phenix-tunneler serve` is running, use the following subcommands
(in another terminal) to inspect and manage local listeners.

### `list`

Show a table of all known port forwards, including their local port and
whether or not they're currently listening (activated) locally.

```shell
phenix-tunneler list
```

### `activate <id>`

Start listening locally on the local port assigned to the given listener
ID. Used to manually activate a port forward that wasn't created by the
logged-in user (and therefore wasn't activated automatically).

```shell
phenix-tunneler activate <id>
```

### `deactivate <id>`

Stop listening locally for the given listener ID, without deleting the
port forward itself.

```shell
phenix-tunneler deactivate <id>
```

### `move <id> <port>`

Move an existing listener to a different local port.

```shell
phenix-tunneler move <id> <port>
```

Listener IDs used by `activate`, `deactivate`, and `move` can be found
in the output of `phenix-tunneler list`.

## See Also

* [phenix vm forward](cli/vm.md#phenix-vm-forward): manage port forwards from the phēnix server.
