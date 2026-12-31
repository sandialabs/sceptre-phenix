# State of Health

State of Health (SoH) is a [core (but not default) app](apps.md#additional-core-apps) meant to assist with
understanding the state of a running experiment. It has many [configuration options](#configuration-options), and relies on [minimega's command and control
infrastructure](https://sandia-minimega.github.io/minimega/training/miniclass/module-28/) (ie. the `miniccc` agent running in experiment VMs) to drive and
collect the experiment health state data. See the [command and control](#command-and-control) section for more details.

## User Interface

SoH information is presented in the UI in two places. The `SoH` tab in the
navbar [summarizes every experiment](#state-of-health-overview), and each
experiment has its own SoH page with its [topology graph](#topology-graph)
and, when SoH [packet capture](#packet-capture) is enabled, its
[network volume](#network-volume). To open an experiment's SoH page, click the
heartbeat button in the Experiments table or next to the `Running` status on
the experiment's page.

![The Actions column of the Experiments table, where each row has start, stop, restart, delete, State of Health heartbeat and SCORCH fire buttons, grayed out where they do not apply.](images/exps_soh.png){: width=236 .center}

From the command line, [`phenix exp soh`](cli/experiment.md#phenix-experiment-soh) shows the same summary. Give it an
experiment name to see each VM with its status and failing checks, and
`--status` (`running`, `notrunning`, `notboot`, `notdeploy` or `external`) to
see only the VMs with that status. Give it `--vm` to see the configured
checks and the latest results of one VM.

```bash
phenix exp soh
phenix exp soh my-exp --status notrunning
phenix exp soh my-exp --vm web
```

## State of Health Overview

The `SoH` tab in the navbar lists every experiment in one table, worst first,
so you can see which ones need attention without opening each one.

The totals above the table are `Experiments`, `SOH active`, `Nodes failing`
and `VMs down`. They count every experiment, also the experiments that the
search hides. `Nodes failing` counts the nodes of running experiments that
have a failing check.

![State of Health overview with its totals, the Expand all button, the search box and a table of five experiments with each one's status, SoH verdict, VM health bar, checks, reachability, a 12-run trend, last check time or the progress bar of a run, and actions.](images/soh_overview.png){: width=800 .center}

The `SoH` column holds one of these verdicts:

| Verdict | Meaning |
|---|---|
| `degraded` | a VM that should be up is down, at least 20% of the checked hosts have a failing check, or fewer than 90% of the reachability pairs pass |
| `checks failing` | at least one check is failing, but the experiment is not `degraded` |
| `waiting for start` | the `soh` app is configured, but the experiment is not running yet |
| `waiting for first run` | the experiment is running, but the app has no results yet |
| `first run in progress` | the experiment is running, and the app is running its first checks |
| `disabled, not run yet` | the experiment is running, but the scenario sets `disabled: true` on the app and nobody has started it |
| `healthy` | every check the app ran passed |
| `not configured` | the experiment's scenario does not include the `soh` app |

Expand a row to list the experiment's failing checks and the VMs that are
down, or click `Run SOH` to start a new run. A VM marked Do Not Boot, an
external device, or a VM still waiting for its delayed start doesn't count as
down.

You can expand the row of an experiment that has problems, and the row of a
running experiment that has VMs. The expanded row has two tabs:

* `Problems` lists the failing checks and the VMs that are down. It shows only
  when there are problems.
* `All VMs` lists each VM of a running experiment with its state, its passing
  and total checks, its failing checks and the time of its last check. Turn on
  `Only VMs with problems` to list only the VMs that have a failing check, are
  not running, or are not deployed.

Click the name of a VM in either tab to open its [VM details](#vm-details).

Click `Expand all` to expand each row that the search shows, on all pages of
the table. When all of these rows are expanded, the button changes to
`Collapse all`. Click `Collapse all` to collapse all rows.

![Expanded bennu row on its Problems (5) tab, which lists the problems by node, check type, target, result and check time, with the All VMs (11) tab and the Open topology graph and Run SOH buttons.](images/soh_overview_detail.png){: width=800 .center}

![Expanded bennu row on its All VMs (11) tab, with the Only VMs with problems switch and a table of the VMs with their state, passed checks of the total, the count and kind of failing checks, and the last check time.](images/soh_overview_vms.png){: width=800 .center}

While a run is in progress, the `Last Check` column of the experiment shows
a progress bar (see [Run Progress](#run-progress)).

## Topology Graph

This tab displays a network graph of the running experiment.

![State of Health topology graph of bennu in the VLANs layout, with the Back to State of Health and Go to experiment buttons, VM and VLAN counts, filter radio buttons, the Refresh Network and Run SOH buttons, a status legend, and a card for each VM in a box for each VLAN.](images/soh_graph.png){: width=800 .center}

`Back to State of Health` opens the [overview](#state-of-health-overview).
`Go to experiment` opens the page of the experiment.

Each VM is a card. The color of the band at the top of the card is based on
the condition of the corresponding VM, and the card also states it in text.
The condition could be:

* `Running`
* `Not running` (part of the experiment, but currently paused)
* `Not booted` (part of the experiment, but marked as Do Not Boot)
* `Not deployed` (part of the experiment, but flushed from minimega)
* `External / HIL` (an [external node](configuration.md#external-nodes), i.e.
  hardware in the loop, not deployed by minimega)

The legend and the filter name an external node `External / HIL`. Its card
reads `External`.

While the experiment is stopped, its VMs are drawn without a status color,
and their cards read `Experiment stopped`. External nodes keep their status.

It is also possible to filter the graph based on nodes that are either:

* `All` (the default)
* `Running`
* `Not running`
* `Not booted`
* `Not deployed`
* `External / HIL`

The `Refresh Network` button reloads the graph data from the server. It keeps
the filter you picked.

The `Run SOH` button triggers a new SoH run. To get the latest server-side SoH
data without a new run, use the `Refresh Network` button. While a run is in
progress, a progress bar shows next to the buttons (see
[Run Progress](#run-progress)).

Before the first SoH run, a note beside the buttons tells you why there are no
results:

* The soh app waits for its first run, which starts after post-start.
* The soh app is running its first checks.
* The scenario sets `disabled: true` on the soh app, so the app did not run at
  post-start. The `Run SOH` button is available. Use it to start the app
  manually.

The `SoH` tab shows the same information for each experiment in
its `Last Check` column and on its run buttons.

The graph opens in the `VLAN groups` layout (the `VLANs` button), which puts
the hosts in a box for each VLAN. Use the layout buttons above the graph to
select a different layout. The page remembers the layout that you select. The
graph uses the `Force` layout when the `VLAN groups` layout cannot draw it: the
graph has more than 300 nodes, or the layout fails. A note above the graph
tells you when the graph is too large for the layout. When a layout that you
selected fails, the page does not remember it.

Each VM card shows the following:

* an icon for the operating system of the node, or for a router or firewall
* the name of the VM
* the state of the VM, as text with an icon
* the health of the VM: `N failing`, `All passing` or `No results`
* the first two IP addresses of the VM, and `+N` for the others
* a chip for each kind of check that has results, with its passing and total
  checks, for example `Svc 2/2`. A chip with a failing check has a warning
  icon and comes first. When the chips do not fit on the card, a `+N` chip
  takes the place of the others.

An orange border around a card is indicative of the VM currently having health
issues (e.g., expected files, services, or processes are missing, or the node
cannot reach other nodes on the network). The legend calls it
`Checks failing`. Other virtual systems will also be represented accordingly
(e.g., a router or firewall).

Each VLAN is a pill with the VLAN name, and its VLAN ID when phēnix knows it.
When phēnix knows the VLAN ID, the heading of a VLAN box links to the VLAN on
the [VLANs](vlans.md) page.

When you zoom out below 55%, the cards show only the icon, the name, the
state and the health. The heading of a VLAN box is then not a link.

Use the `Nodes` toggle above the graph to select how the graph draws the
nodes:

* `Detailed` (the default): a card for each VM and a pill for each VLAN, as
  described above.
* `Simple`: a small round node for each VM, with its name under it. The
  circle has the status color, or the custom fill of the VM. While the
  experiment is stopped, the circle shows the icon of the operating system,
  router or firewall instead. An orange edge shows that the VM has health issues. Each VLAN is a round
  node with the VLAN icon and the VLAN name. Hover over a VM, or move the
  focus to it, to see its state and health. Use `Simple` for a large graph.

The page remembers the node display that you select, for all experiments.
When you change it, the page computes the layout again and fits the graph in
view.

![State of Health topology graph of bennu in the VLANs layout with the Simple node display: a round node in the status color for each VM, with its name under it, and a round node with the VLAN icon for each VLAN, in a box for each VLAN.](images/soh_graph_simple.png){: width=800 .center}

To open the [VM details](#vm-details) of a VM, click its card or its round
node. You can also press Tab until the name of the VM has the focus, then
press Enter.

Drag a card or a round node to move it. The box of its VLAN changes size to
hold it.

Use these controls above the graph:

* `Find a node`: type the name of a VM or a VLAN, then select it. The graph
  moves to the node. For a VM, it puts a yellow ring around the card or the
  round node and moves the focus to it. Press Escape in the box to remove the
  ring.
* The plus and minus buttons zoom in and out. The mouse wheel also zooms.

## Graph Layouts

Besides the default `VLAN groups`, the layouts are `Force` (a spring layout
that the page computes one time, so the cards do not move by themselves),
`Radial tree` (the most central router or firewall in the middle,
everything else in rings by hop distance), `Layered` (the core on top, VLANs
under their routers, hosts below) and `ELK layered` (tiers like `Layered`,
arranged by the ELK engine). The `Fit` button fits the whole graph in view.
While the page computes a layout, the hint reads `Computing layout…`.

![Layout picker with the Force, Radial, Layered, VLANs and ELK buttons, VLANs selected as the default, and the hint Hosts boxed by VLAN.](images/soh_layout_picker.png){: width=800 .center}

![State of Health graph in the Layered layout, with the router card at the top and VLAN segments grouping their VM cards in tiers below.](images/soh_layout_layered.png){: width=800 .center}

## Downloading the Graph

The `Download` menu saves the graph as drawn. It saves a PNG, a JPEG, an SVG,
a GEXF 1.3 file for [Gephi](https://gephi.org/) and Gephi Lite, a
[draw.io](https://www.drawio.com/) file, or a
[Mermaid](https://mermaid.js.org/) flowchart. The PNG, JPEG and SVG show the
whole graph with its cards, or its round nodes in the `Simple` display, at
full size, at any zoom of the page. They include
a title and the legend. The GEXF file holds each VM and VLAN node with its
status and SoH check results, an edge for each interface and, when
[network volume](#network-volume) data is available, the traffic flows as
weighted edges.

The draw.io file keeps the node positions and the status colors. VMs,
routers, firewalls and VLANs each have their own shape. Hover over a node in
draw.io to see its status and failed SoH checks. The Mermaid file (`.mmd`)
holds the nodes, the interface edges and the status colors. Mermaid arranges
the nodes itself, so it does not keep the positions shown.

![Graph Download menu offering PNG, JPEG, SVG, GEXF (for Gephi), draw.io and Mermaid files.](images/soh_download_menu.png){: width=800 .center}

## VM Details

Click a card in the graph, or the name of a VM in the overview, to open the
SoH details of the VM.

![SoH details of site-1-hmi: the head with its state, OS and health tags, host, IP addresses and VLANs; its notes; the check counts; the Configuration list; the Networking, Reachability, Services, Processes and Custom tests tables; and the Run checks, VNC and Close buttons.](images/soh_vm_card.png){: width=800 .center}

The head shows the VM name, its state, its operating system (or `Router` or
`Firewall`) and its health. Below them are the host that runs the VM, its IP
addresses and its VLANs. The flask button opens the VM on the experiment
page.

The body shows the following:

* `Notes`: the VM's notes. A VM with no notes has no `Notes` part.
* A status line with the health of the VM and the time of its last check. For
  a VM that the soh app does not check, the line tells why, for example
  `external node` or `listed in skipHosts`.
* A progress bar while a run checks the VM (see [Run Progress](#run-progress)).
  When the run fails, its error shows in place of the bar.
* The `Checks`, `Passing`, `Failing` and `CPU load` counts.
* `Configuration`: whether the network config check runs, the interfaces that
  it checks, the `Reachability` mode, the custom reachability checks from the
  VM, and the custom tests with their executors. The page never shows the
  script of a custom test or its validators.
* A table for each kind of check, with the passing and total checks in its
  heading. Each row has the `Target`, the `Result` (`Passed`, `Failed` or
  `Not checked yet`), the `Detail` and the time when it was `Checked`. The
  `Reachability` table also has the `Source` VM of each check. A configured
  target with no result is `Not checked yet`. The tables sort by the check
  time, newest first. Click a column heading to sort by that column.

`Run checks` runs the checks of this VM only (see
[Checking One VM](#checking-one-vm)). Only a role that can trigger the apps
of the experiment sees this button. When the checks cannot run, a note under
the button tells why. An example is
`Run the checks of the whole experiment first.`

On the graph page, if your role can change the VM, the tag button edits its
notes and labels, and the paintbrush button changes how the graph draws the
card (fill color, stroke color and stroke style). The fill color is the band
at the top of the card, and the stroke is its border. Turn on `Override` for
each value to change.

Note the green `VNC` button in the lower right corner; this will provide
access to the VNC for any running VM. When the VM is not running, the button
reads `VNC is only available on a running VM`, and access to the VNC is
disabled.

The [VM details card](vms.md#vm-details-card) on the experiment page has the
same SoH information in its `State of Health` section.

## External Devices

Experiments that include hardware-in-the-loop or other devices not deployed by
minimega can still represent them in the topology graph by adding them to the
topology as [external nodes](configuration.md#external-nodes) (`external:
true`). External nodes show up in the graph with the `External / HIL` status
color (see the legend above), and their cards still show which OS type/icon
was configured for them.

Because external nodes don't run `miniccc`, they're excluded from the
automated command-and-control-based checks described in [Command and
Control](#command-and-control) (network config, reachability, files, services,
listening ports, processes, Docker containers, custom tests, CPU load). An
external node's [VM details](#vm-details) will therefore show only the reachability tests
that other VMs ran to it, or say that the soh app does not check it when there are none, and the VNC button will
be disabled since phenix has no console access to it.

External nodes can still participate in reachability testing indirectly: their
IP address(es) are read from the topology configuration, so they can be used as
the `src` or `dst` in a
[`testCustomReachability`](#configuration-options) entry to verify connectivity
to/from the device from another VM in the experiment.

When `testReachability` is `sample` or `full`, the other VMs also ping the
addresses of external nodes. To stop these pings,
add the external node's hostname to `skipHosts`. Custom reachability tests can
still reach an external node in `skipHosts`.

!!! tip "Getting a line to draw to an external device"
    The topology graph only draws a line between two nodes when they share a
    common VLAN name on one of their network interfaces (the VLAN name becomes
    the shared switch node in the graph). To connect an external node to the
    rest of the topology in the graph, give it a `network.interfaces[].vlan`
    value that matches the VLAN used by the node(s) you want it connected to.
    Interfaces on the `MGMT` or `MIRROR` VLANs are always ignored when drawing
    these lines (for both external and internal nodes), and an external node
    with no `vlan` set on its interface(s) will appear in the graph as an
    isolated node with no connecting lines.

## Network Volume

This tab displays a chord graph that shows network flows between nodes using
flows from Packetbeat fed to Elasticsearch; connections represent the volume of
traffic between nodes.

!!! tip
    This information is only available if the packet capture option is enabled
    for SoH. The tab appears only after a run of the `flows` check has
    recorded flow data.

This is an example chord graph of a Protonuke server with two clients; one of
which is requesting content at a delayed interval (therefore less traffic flow).

![Network Volume chord diagram for the icmp-test experiment, where 192.168.100.100 carries almost all of the traffic.](images/chord.png){: width=800 .center}

If you hover over traffic flow, a tooltip will appear providing additional
details. (In this screenshot, the mouse is hovering over the traffic for IP
`192.168.100.1`.)

![Chord diagram tooltip giving the traffic volume in each direction between 192.168.100.1 and 192.168.100.100.](images/chord_tooltip.png){: width=800 .center}

## Configuration Options

Set these options in the `metadata` of the `soh` app in the
[Scenario](configuration.md#scenario). The app fails when it has no
`metadata`.

* `disabled`: Like any (non-default) phenix app, `soh` can be disabled at startup
  by setting `disabled: true`. In this case, health checks will not be run at experiment
  startup but can be triggered manually after the experiment is running through either
  the `phenix` cli or web UI (see [Running the Checks
  Again](#running-the-checks-again)). A disabled app also skips its configure
  and post-start stages, so it does not inject ICMP rules or deploy packet
  capture.

* `appMetadataProfileKey`: since the listeners and processes one might want to
  monitor could be highly dependent on other apps that are configured for an
  experiment, it's possible to specify the listeners, processes and custom
  tests to be monitored in the other apps themselves, in the `metadata` of a
  host of the app, under the key specified here. The key holds `listeners`,
  `processes` and `customTests` lists, which take the same values as
  `hostListeners`, `hostProcesses` and `hostCustomTests` for that host.
  The default key is `sohProfile`.

    ```yaml
    spec:
      apps:
      - name: my-app
        hosts:
        - hostname: server
          metadata:
            sohProfile:
              listeners:
              - :80
              processes:
              - nginx
              customTests:
              - name: web-check
                testScript: curl -s http://localhost/
                testStdout: Welcome
    ```

* `c2Timeout`: a [Golang duration
  string](https://golang.org/pkg/time/#ParseDuration) specifying how long to
  wait for the `miniccc` C2 client to become active in a VM. If it doesn't, SoH
  records the VM's remaining checks in that run as failed with the error
  `c2 not active on host`. The default is `5m`.

* `c2AppearGrace`: how long a C2 command can take to show up on the cluster
  host that has the VM's `miniccc` client before the check fails. `0s`
  disables this limit. The default is `30s`.

* `c2ClientGrace`: how long a VM's `miniccc` client can be absent while a
  check waits for its response before the check fails as if C2 were not
  active. `0s` disables this limit. The default is `90s`.

* `c2Concurrency`: the maximum number of C2 checks that one SoH run sends at a
  time. The wait doesn't count against `c2Timeout`. A value of `0` or less
  removes the limit. The default is `16`.

* `exitOnError`: a boolean representing whether the app should cause the entire
  experiment deployment to fail if it has any errors. The default is `false`.

* `startupDelay`: a [Golang duration
  string](https://golang.org/pkg/time/#ParseDuration) specifying how long to
  wait before initiating checks at the experiment starts. This can be useful
  when some processes are not healthy immediately at experiment start. This
  only delays SoH when it first runs at the experiment start. It will not delay
  SoH when run manually later by clicking the `Run SOH` button in the UI or
  running `phenix exp trigger <experiment-name> running` (or the deprecated
  `trigger-running` command) from the command line. The default is no delay.

* `hostCustomTests`: If present, a map of custom tests to run on the given
  hosts. Each test needs a `testScript` and at least one of `testStdout`,
  `testStderr`, `validateStdout` and `validateStderr`. SoH sends the script to
  the VM with `cc send`.

    * `name`: name of test. Used as script name to be sent to the host. The
      script name is `<host>-<name>`. SoH replaces each run of white space with
      one `_`. Then it replaces each character other than a letter, a digit,
      `-`, `_`, or `.` with `_`. If this changes the name, SoH adds `-` and an
      8-character hash, for example `web-db_check-420ef7c9`. Thus two test
      names on one host do not use the same script file.

    * `testScript`: the actual script (can be multiple lines) to be executed
      using the specified `executor`.

    * `executor`: the application to execute the `testScript` with (e.g. `bash`,
      `powershell`). The default is `bash`, or
      `powershell -NoProfile -ExecutionPolicy bypass -File` on a Windows VM.
      If the executor starts with `powershell`, SoH adds `.ps1` to the script
      name.

    * `testStdout`: a string to look for in STDOUT from the executed script. If
      found, the test passes. If not found, it fails.

    * `testStderr`: a string to look for in STDERR from the executed script. If
      found, the test passes. If not found, it fails.

    * `validateStdout`: a script to run that will be provided, via STDIN, the
      STDOUT from the executed script. If this validation script exits 0, the
      test passes. If it exits non-zero, the test fails. This validation script
      should always be a bash script, even if the host is a Windows host.
      phēnix runs it with `bash` on the phēnix server, not in the VM. When both
      are set, `validateStdout` is used in place of `testStdout`.

    * `validateStderr`: a script to run that will be provided, via STDIN, the
      STDERR from the executed script. If this validation script exits 0, the
      test passes. If it exits non-zero, the test fails. This validation script
      should always be a bash script, even if the host is a Windows host.
      phēnix runs it with `bash` on the phēnix server, not in the VM. When both
      are set, `validateStderr` is used in place of `testStderr`.

* `hostFiles`: a map of VMs, each specifying a list of file paths that should
  exist within the VM. Paths may target Linux or Windows VMs. Missing files are
  reported in the node's **Files** table in the [VM details](#vm-details) and
  mark the node as unhealthy. The default is `nil`.

    ```yaml
    hostFiles:
      linux-server:
      - /etc/phenix/startup/1_hostname-start.sh
      windows-client:
      - 'C:\ProgramData\phenix\ready.txt'
    ```

* `hostFilesAbsent`: a map of VMs, each specifying a list of file paths that
  must not exist within the VM. SoH uses the same command as for `hostFiles`.
  A file that exists is reported in the node's **Files absent** table in the
  [VM details](#vm-details) and marks the node as unhealthy. The default is `nil`.

    ```yaml
    hostFilesAbsent:
      linux-server:
      - /etc/phenix/startup/failed
    ```

* `hostServices`: a map of VMs, each specifying a list of service names that
  should be running within the VM. Linux VMs are checked via `systemctl`, and
  Windows VMs are checked via `Get-Service`. Services that aren't active are
  reported in the node's **Services** table in the [VM details](#vm-details)
  and mark the node as unhealthy. The default is `nil`.

    ```yaml
    hostServices:
      linux-server:
      - sshd
      windows-client:
      - Spooler
    ```

* `dockerContainers`: a map of VMs, each specifying a list of Docker container
  names/IDs that should be up and healthy within the VM. For each container, if
  it has a [Docker
  healthcheck](https://docs.docker.com/reference/dockerfile/#healthcheck)
  configured, its health status (`healthy`, `unhealthy`, or `starting`) is
  used to determine node health; otherwise, the container simply being in the
  `running` state is considered healthy. Requires the `docker` CLI to be
  available on the VM (Linux or Windows) and the VM's `miniccc` user to have
  permission to run it. Results are reported in the node's **Containers**
  table in the [VM details](#vm-details) and mark the node as unhealthy
  if a container is missing, not running, or unhealthy. The default is `nil`.

    ```yaml
    dockerContainers:
      linux-server:
      - nginx
      - redis
    ```

* `hostListeners`: a map of VMs, each specifying a list of listening ports to
  check for within the VM. If the port can be listening on any interface, the
  form `:80` can be used. If the port should be listening on a specific
  interface, the form `192.168.1.10:80` can be used. Each address and port can
  contain only letters, digits, and the characters `-_.%*/`. The default is
  `nil`.

* `hostProcesses`: a map of VMs, each specifying a list of process names to
  check for within the VM. On Linux, each entry is a `pgrep -f` pattern, which
  matches the full command line, for example `python3 server.py`. On Windows,
  each entry is a `Get-Process` name. The check passes when the VM returns one
  or more process IDs. Other output, for example a `pgrep` error, makes the
  check fail with an error. The default is `nil`.

* `hostsToUseUUIDForC2Active`: a list of topology hostnames to use the minimega
  VM UUID for when determining if their cc agent is active. This is useful for
  topology nodes that are configured with snapshots disabled, preventing their
  hostname from getting updated when booted. Note that this configuration option
  also supports being set to `all` (e.g., `hostsToUseUUIDForC2Active: all`) if a
  user wishes to use the minimega VM UUID for all topology nodes.

* `injectICMPAllow`: a boolean representing whether any existing firewall/router
  rulesets should have a rule added to allow ICMP between all nodes to
  facilitate reachability testing. See [Injecting ICMP
  Rules](#injecting-icmp-rules) for more details. If reachability tests are
  disabled, then this will be too, regardless of its setting here. The default
  is `false`.

* `packetCapture`: if present, and its `captureHosts` lists at least one VM, a partially hidden packet capture infrastructure
  based on Elasticsearch, Kibana, and Packetbeat will be deployed for the experiment.
  See [Packet Capture](#packet-capture) for more details. The default is `nil`.

    * `elasticImage`: path to the disk image to use for the Elastic/Kibana VM
      for packet capture. An `image/PHENIX-elasticsearch` config comes bundled with
      phenix and can be used to build an image to use here. There is no default
      for this setting; if packet capture is to be deployed it must be provided.

    * `packetBeatImage`: path to the disk image to use for the Packetbeat VM for
      packet capture. An `image/PHENIX-packetbeat` config comes bundled with phenix and
      can be used to build an image to use here. There is no default for this
      setting; if packet capture is to be deployed it must be provided.

    * `elasticServer`:

        * `hostname`: the hostname to use for the Elastic/Kibana server added to
          the experiment topology. There is no default for this setting; if
          packet capture is to be deployed it must be provided.

        * `vcpus`: the number of CPUs to assign to the Elastic/Kibana server VM.
          The default is 4.

        * `memory`: the amount of memory to assign to the Elastic/Kibana server
          VM. The default is 4096.

        * `ipAddress`: the IP address to use for the Elastic/Kibana server added
          to the experiment topology. The network interface this IP address is
          used for will be added to the `MGMT` VLAN. The
          IP address must be an IPv4 address in CIDR notation. There should also be
          sufficient IP addresses after the one specified here to be assigned to
          each of the Packetbeat monitor VMs that will be deployed, as the IP
          addresses assigned to them on the `MGMT` VLAN will
          increment up from this IP. There is no default for this setting; if
          packet capture is to be deployed it must be provided.

    * `captureHosts`: a map of VMs, each specifying a list of network interface
      names to monitor. One Packetbeat VM will be deployed for each listed VM
      that boots, and it monitors the interfaces listed for that VM. A listed
      VM that is not in the topology, is an external node, or will not boot
      gets no Packetbeat VM, and SoH logs a warning. The default is `nil`.

* `skipInitialNetworkConfigTests`: by default, a set of tests will be run on
  each VM to ensure the VM was assigned the correct IP address and can reach its
  default gateway (if specified). Setting this to true will skip these initial
  tests, but will also disable reachability testing (including
  `testCustomReachability`). The default is `false`. These tests skip
  interfaces on the `MGMT` VLAN and serial interfaces. For an interface that
  uses DHCP, SoH waits for minimega to report the VM's address instead.

* `skipHosts`: a list of VM hostnames and/or disk image names to skip health
  monitoring for. For disk image names, any host using the disk image as its
  primary image will be skipped. A disk image name ends in `.qc2`, `.qcow2`,
  or `.qcow`. An [external node](#external-devices) in the list is not a target
  of the ICMP reachability test. The default is `nil`.

* `testReachability`: reachability testing is the process of making sure each VM
  can reach other VMs within the experiment over the network. See [Network
  Reachability](#network-reachability) for more details. There are three options
  for this setting: `off`, `sample`, `full`.

    * `off`: reachability testing is disabled. This is the default.

    * `sample`: each VM in the experiment will attempt to ping a random VM in
      every experiment VLAN, its own VLAN included.

    * `full`: each VM in the experiment will attempt to ping every other VM in
      every experiment VLAN, its own VLAN included.

* `testCustomReachability`: if present, a list of custom reachability test
  settings.

    * `src`: hostname to conduct test from.

    * `dst`: hostname and interface name (e.g. `host-01|IF0`) to conduct test
      to. A value without `|`, for example an IP address, is used as it is.

    * `proto`: protocol to use for test. Currently the options are `tcp` and
      `udp`. If `udp` is used, the `udpPacketBase64` setting must be provided.

    * `port`: destination port to conduct test to.

    * `wait`: amount of time to wait for a response from the destination. If not
      provided, the default of `5s` is used.

    * `udpPacketBase64`: a base64-encoded packet to send when testing using
      `udp`. This is required to generate a response over UDP to determine if
      the remote server is up and reachable. The given packet must be valid
      enough to generate a response from the server.

### Network Reachability

Testing network reachability for a VM requires that the VM has minimega's
command and control (C2) layer active (ie., the `miniccc` agent is running in
the VM), has the correct IP address configured, and can ping its default route
if one is configured. If C2 is not active for a VM after the `c2Timeout`
duration has passed, then SoH does not run reachability tests from the VM.
Those tests, the VM's later checks and its CPU load are recorded as failed with
the error `c2 not active on host`.
Once C2 is up for a VM, the VM is queried to confirm its IP address is
configured and its gateway is reachable for a maximum of the `c2Timeout`
duration (5 minutes by default). Once all the
VMs with C2 detected have their IP address configured and their gateways are
reachable, reachability tests begin.

Reachability tests are run in the post-start stage and each time the running
stage is triggered. Given this, if for some reason a VM comes up with its C2
agent active, but its network has to be configured manually, it will not be
included in reachability tests during the post-start stage. Once the VM's
network settings have been configured manually, the running stage can be
triggered and the VM will be included in reachability tests this time around.

### Injecting ICMP Rules

The `injectICMPAllow` option can be used to add rules to routers/firewalls in
the topology to prevent reachability tests from failing due to ACLs. When
enabled, all rulesets present in the experiment (either in the topology or
scenario) will have a rule prepended to the list of existing rules allowing the
ICMP protocol to/from any address. To ensure this rule is applied before any
other rule, the SoH app attempts to inject it with an ID 10 less than the
lowest existing rule ID, or 1 if that is less than 1 (since Vyatta/VyOS
orders rules by ID). If a rule already exists with an ID of 1 then injecting
this rule will fail.

A check is done in the configure stage, which runs when an experiment is
created or reconfigured, to see if injecting ICMP
rules is enabled, and if not, any injected rules are removed from the
experiment. This means the setting can be changed between runs of an experiment
(e.g., using [`phenix config edit`](cli/config.md#phenix-config-edit)
`experiment/<name>`, then
[`phenix experiment reconfigure`](cli/experiment.md#phenix-experiment-reconfigure))
and the change will be
reflected accurately when the experiment is started again.

### Packet Capture

The SoH packet capture capability leverages minimega's tap mirroring to monitor
traffic on experiment VM interfaces with Packetbeat and feed network flow data
to Elasticsearch.

When enabled, an Elasticsearch/Kibana VM is added to the experiment's topology so it
can be accessed via the phenix UI. Packetbeat VMs are deployed in minimega for
each experiment VM that is configured to be monitored and boots, but are not
added to the experiment topology so they do not clutter the phenix UI.
The configure stage adds the Elasticsearch/Kibana VM, and the post-start stage
deploys the Packetbeat VMs.

This capability is separate from [experiment packet
captures](packet-captures.md) and [netflow](netflow.md), which minimega
records without extra VMs.

When packet capture is enabled, the experiment's SoH page will include a Network
Volume tab that uses network flow data queried from Elasticsearch to populate a
chord graph in an effort to depict how much traffic is flowing between VMs.
Users/Analysts can also access Kibana using
VNC via the phenix UI to do additional analysis on the network flow data that's
being captured.

## Sample SoH Scenario Config

```yaml
spec:
  apps:
  - name: soh
    disabled: false
    metadata:
      appMetadataProfileKey: sohProfile  # metadata key to look for in other apps
      c2Timeout: 5m
      exitOnError: false
      startupDelay: 5m  # only delays at experiment start (PostStart phase)
      hostCustomTests:
        host-00:
        - name: FooBarTest
          testScript: |
            cat /etc/passwd | grep root
          validateStdout: |
            count=$(wc -l)
            [[ $count -eq 1 ]] && exit 0 || exit 1
          executor: bash
        host-01:
        - name: SuckaTest
          testScript: |
            Get-Process miniccc -ErrorAction SilentlyContinue
          testStdout: miniccc
          executor: powershell -NoProfile -ExecutionPolicy bypass -File
      hostFiles:
        host-00:
        - /etc/phenix/startup/1_hostname-start.sh
        host-01:
        - 'C:\ProgramData\phenix\ready.txt'
      hostFilesAbsent:
        host-00:
        - /etc/phenix/startup/failed
      hostServices:
        host-00:
        - sshd
        host-01:
        - Spooler
      dockerContainers:
        host-00:
        - nginx
        - redis
      hostListeners:
        client:
        - :502
        server:
        - :80
        - :443
      hostProcesses:
        client:
        - miniccc
        server:
        - miniccc
      hostsToUseUUIDForC2Active:
      - host-02
      injectICMPAllow: true
      packetCapture:
        elasticImage: /phenix/images/elasticsearch.qc2
        packetBeatImage: /phenix/images/packetbeat.qc2
        elasticServer:
          hostname: soh-elasticsearch-server
          vcpus: 4
          memory: 4096
          ipAddress: 172.16.200.1/16  # on the MGMT VLAN
        captureHosts:
          client:
          - IF0  # interface to monitor on "client" node in topology
          server:
          - IF0  # interface to monitor on "server" node in topology
      skipInitialNetworkConfigTests: false  # if true, testReachability will be off
      skipHosts:
      - kali.qc2  # can be an image name, in which case any host using image will be skipped
      - foobar-host  # can be hostname from topology
      testReachability: full  # can be off, sample, or full
      testCustomReachability:
      - src: host-00
        dst: host-01|IF0
        proto: tcp
        port: 22
        wait: 30s
      - src: host-01
        dst: host-00|IF0
        proto: tcp
        port: 22
        wait: 30s
```

## Running the Checks Again

The `soh` app runs its checks in the post-start stage and each time its
running stage runs. To run them again on a running experiment:

* click `Run SOH` on the Topology Graph tab, or in the `SoH` tab;
* click `Run checks` in the [VM details](#vm-details) of a VM, to check only
  that VM (see [Checking One VM](#checking-one-vm));
* run `phenix experiment trigger <experiment-name> running soh` (see
  [phenix experiment trigger](cli/experiment.md#phenix-experiment-trigger));
* add a [`soh` Scorch component](scorch.md#soh-component);
* send `POST /api/v1/experiments/<experiment-name>/trigger?apps=soh` to the
  [API](api.md).

To repeat the running stage on a schedule, set `runPeriodically` (a duration
such as `5m`) on the app in the [Scenario](configuration.md#scenario). The
schedule is a [background job](jobs.md) of the phēnix server that the
experiment start creates (see
[Starting / Stopping Experiments](experiments.md#starting-stopping-experiments)),
and it ends when the experiment stops.

A Scorch component, or a query parameter of the API request, can change one
run: `checks` limits the run to the listed checks (`network-config`,
`reachability`, `custom-reachability`, `files`, `files-absent`, `services`,
`processes`, `ports`, `docker`, `custom`, `cpu-load` and `flows`), and
`c2Timeout` replaces the app's setting. The API request also takes
`c2AppearGrace`, `c2ClientGrace` and `c2Concurrency`. The reachability checks
run only together with `network-config`.

### Checking One VM

A run can check one VM, or a few VMs, in place of the whole experiment:

* click `Run checks` in the [VM details](#vm-details) of the VM;
* run `phenix experiment trigger <experiment-name> running soh --vm <vm>`.
  Repeat `--vm`, or separate the VM names with commas, to check more VMs;
* add `hosts=<vm>[,<vm>...]` to
  `POST /api/v1/experiments/<experiment-name>/trigger?apps=soh`.

Such a run needs one running experiment (not `all`), the `running` stage, and
the `soh` app only. Each VM must be a node of the topology that the soh app
checks: not an external node, not a VM that does not boot, and not in
`skipHosts`. The checks of the whole experiment must have run one time first.
Only one SoH run of an experiment can run at a time.

A run of some VMs runs every check that is configured for those VMs, except
`flows`. `checks` limits the run, as it limits a run of every VM. The ICMP
reachability checks run only from those VMs, to one address (`sample`) or to
every address (`full`) of each VLAN. The other VMs are targets at their static
addresses, and at the DHCP addresses that minimega reports for them. When
minimega reports no DHCP address for one of them, the run skips the checks to
that address and keeps the earlier results. The custom reachability checks run
only from the VMs of the run.

The run replaces the results of those VMs, other than the reachability
results. A reachability result belongs to the VM that it ran from. Thus, on
every VM, the run replaces the reachability results from those VMs and keeps
the reachability results from the other VMs. The other results of the other
VMs stay as they are. `lastRun`, `lastRunDuration` and the trend in the `SoH`
tab do not change.

### Run Progress

While a run is in progress, the `SoH` tab, the Topology Graph tab and the
[VM details](#vm-details) show a progress bar. The bar names the check that
runs and counts its commands, for example `Files 3/12`. `Network config` also
counts each wait for a DHCP address. The checks run in this order, and the bar
skips each check that the run does not do:

1. `Network config`
2. `Reachability`
3. `Files`
4. `Files absent`
5. `Services`
6. `Processes`
7. `Listening ports`
8. `Containers`
9. `Custom tests`
10. `CPU load`
11. `Flows`

The VM details show the bar only for a run that checks that VM. The `/ws`
websocket sends the progress as `apps/soh` messages (see
[App Progress](api.md#app-progress)).

`phenix experiment trigger` runs the checks in its own process, so the web UI
does not get the progress messages of that run. The pages show the progress
that the run stores at each new check. While a run is in progress, the `SoH`
tab, the topology graph and the VM details load it again every 15 seconds until
the run ends.

## Command and Control

As mentioned earlier, SoH relies on minimega's command and control infrastructure ([miniccc](https://sandia-minimega.github.io/minimega/training/miniclass/module-28/))
to drive and collect the experiment health state data. Under the hood, the SoH
app uses C2 to execute a test on a VM (`cc exec`), wait for the command to
complete (`cc commands`), grab the STDOUT/STDERR of the command (`cc
responses`), and compare it to an expected response.

Current tests executed on Linux VMs include the following:

* `ip addr`
* `ip route`
* `ping -c 1 <ip>`
* `stat -c present -- <path>`
* `systemctl is-active -- <service>`
* `pgrep -f -- <process>`
* `ss -lntu state all 'sport = <port>'`
* `docker inspect --format=<template> -- <container>`
* `cat /proc/loadavg`

Corresponding tests for Windows VMs include the following:

* `ipconfig /all`
* `route print`
* `ping -n 1 <ip>`
* `powershell -NoProfile -Command "if (Test-Path -LiteralPath '<path>' -PathType Leaf) { 'present' }"`
* `powershell -NoProfile -Command "if ((Get-Service -Name '<service>' -ErrorAction SilentlyContinue).Status -eq 'Running') { 'active' }"`
* `powershell -NoProfile -Command "Get-Process -Name '<process>' -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Id"`
* `powershell -NoProfile -Command "@(Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue; Get-NetUDPEndpoint -ErrorAction SilentlyContinue) | Where-Object LocalPort -eq <port> | Select-Object -First 1"`
* `powershell -NoProfile -Command "docker inspect --format='<template>' -- '<container>' 2>&1 | Where-Object -Property Exception -Not"`
* `powershell -command "Get-WmiObject Win32_Processor | Measure-Object -Property LoadPercentage -Average | Select -ExpandProperty Average"`

SoH quotes each value, so that the VM gets the value as one argument. A path,
service, container, or process value can contain spaces and quotes. minimega
expands environment variables in each `cc exec` argument, also in quoted text.
Thus, SoH does not send a check if its value has a `$` before a letter, a
digit, `_`, `{`, or one of `*#$@!?-` (for example, `$HOME`). Other uses of `$`
are permitted, for example at the end of a process pattern. minimega also
replaces a value that starts with `file:`, `http:`, `https:`, or `tar:`, so
SoH does not send that check. For each check that SoH does not send, the
check result shows an error.

Custom tests send their script with `cc send` and run it with `cc exec`.
Custom reachability tests use `cc test-conn`.

### SoH Run History

Besides the per-host results of its latest run, the `soh` app keeps a short
history in its app status:

* `lastRun`: when the last run finished
* `lastRunDuration`: how long it took, in seconds
* `history`: a summary of the last 20 runs, each with its `time`, `duration`,
  `total` checks, `failing` checks, and `hostsFailing` and `hostsDown` counts

A [run of some VMs](#checking-one-vm) adds a separate entry to `history`, with
those VMs in its `scope` list. Its counts cover only those VMs. The history
keeps the last 5 of these entries. The trend in the `SoH` tab and
`phenix exp soh` do not include them.

## See Also

* [Apps](apps.md#additional-core-apps): the other core apps.
* [Scenario](configuration.md#scenario): where the `soh` app and its metadata go.
* [phenix experiment soh](cli/experiment.md#phenix-experiment-soh): show the state of health from the command line.
* [phenix experiment trigger](cli/experiment.md#phenix-experiment-trigger): run a stage of the app by hand, or check some VMs with `--vm`.
* [VMs](vms.md#vm-details-card): the `State of Health` section of the VM details card.
* [API](api.md#app-progress): the progress messages of a run.
* [Scorch](scorch.md#soh-component): run the checks during a Scorch run.
* [Troubleshooting](troubleshooting.md#a-vm-has-no-miniccc-client): a VM that has no miniccc client.
