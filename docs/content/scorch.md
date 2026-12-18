# Scorch

Scorch (**SC**enario **ORCH**estration) is an automated scenario orchestration framework in phēnix. phēnix includes it as a [core app](apps.md#additional-core-apps). The need for rigorous experiments led to the development of Scorch. With Scorch, you can run many repeated scenarios on an experiment with consistency and minimal overhead. Scorch also captures experimental data efficiently for retrieval and analysis.

A phēnix [scenario](configuration.md#scenario) configuration file defines and configures the Scorch app for a topology. The Scorch app stages [Scorch components](#scorch-components) in sequence. The components run against a running experiment. When you apply the Scorch app to a topology, it appears in the [Scorch table](#scorch-table). There you can execute the app and observe it. In some cases, you can also manipulate it. You can review output from the available components for a given [stage](#stages) in the [Scorch pipeline](#scorch-pipeline).

The [configuration file](#example-configuration) and most screenshots in the rest of this document come from an example Scorch scenario, `scorch-demo`.

## Scorch Components

A Scorch component is an executable that the Scorch app can call within phēnix. The Scorch app expects a component to implement any or all of the [stages](#stages) in the [Scorch pipeline](#scorch-pipeline).

To be a Scorch component, an executable must meet these requirements:

1. Follow the `phenix-scorch-component-<type>` naming convention. Here, `<type>` is the component type that the Scorch app configuration uses. An example is `phenix-scorch-component-tcpdump`.
1. Be an executable file.
1. Be in the `PATH` of the user who runs phēnix.

Scorch runs the executable for each component type that is not a [built-in component](#built-in-components). If the executable is not in the `PATH`, the component fails. [phenix doctor](doctor.md#checks) lists the components in the `PATH` and warns when a scenario uses a component that is not installed.

When the Scorch app executes a Scorch component, it passes positional arguments to the component on the command line. It also sends the JSON representation of the experiment on STDIN. The component runs against this experiment. The positional arguments are:

1. run stage (`configure`, `start`, `stop`, or `cleanup`)
1. component name (the name given to the component type in the Scorch app configuration)
1. run ID (integer `>= 0`, the array index of the Scorch run in the app configuration that Scorch executes)
1. loop (integer `>= 0`, the run loop that Scorch currently executes)
1. count (integer `>= 0`, the loop count that Scorch currently executes)

Scorch also sets these environment variables for the component: `PHENIX_DIR`, `PHENIX_FILES_DIR` (the files directory of the experiment), `PHENIX_LOG_LEVEL`, `PHENIX_LOG_FILE` (`stderr`), `PHENIX_DRYRUN`, and `PHENIX_SCORCH_STARTTIME` (the start time of the run).

!!! tip
    To see the JSON that a component gets on STDIN, run [`phenix util scorch-json <exp-name> <component-name>`](cli/util.md#phenix-util-scorch-json). The command writes the arguments and the `PHENIX_*` environment variables of the component to STDERR (not with `-o json`). Use `--run`, `--loop`, `--stage`, and `--count` to select the point in the run. The command stores nothing. The REST API gives the same JSON at `GET /api/v1/experiments/<exp-name>/scorch/components/<component-name>/input`, with the query parameters `run`, `loop`, `stage`, `count`, `replace`, and `runtime`. During a run, the `tap` and `break` components can add taps to the experiment status that later components get. The command does not show these taps.

The Scorch app assumes that anything a component writes to STDOUT is for the user. Thus, when you run Scorch through the web UI, it streams anything written to STDOUT to the UI. A component can relay an error message to the user directly. Otherwise, it must write the message to the log file or to STDERR. Scorch writes what a component writes to STDERR to the phēnix log as `SCORCH` entries. A line that follows [the app contract](logging.md#the-app-contract) keeps its level.

The Scorch app expects a component to exit with the value `0` when it succeeds, and with any other value when it fails. If a component exits with a value other than `0`, Scorch halts the current stage. Scorch then jumps to the next appropriate stage to complete the Scorch run. In the `stop` and `cleanup` stages, Scorch still executes the other components of the stage (see [Stages](#stages)).

### Component and Run Settings

The configuration of the Scorch app is in the `metadata` of the `scorch` app in a [Scenario](configuration.md#scenario). Each item of `components` has these keys:

- `name`: the name that the runs use for the component.
- `type`: a [built-in component](#built-in-components), or the `<type>` of a `phenix-scorch-component-<type>` executable. It defaults to `name`.
- `background`: if `true`, a component in the `configure` or `start` stage runs in the background, and Scorch continues with the next component. Scorch stops it when the run executes the same component in the `cleanup` stage (for `configure`) or the `stop` stage (for `start`). `background` has no effect in the `stop` and `cleanup` stages, and no effect on the `break` and `tap` components.
- `metadata`: the settings of the component. Scorch applies the [replacements](#replace) to it before each execution.

Each item of `runs` has these keys:

- `name`: the name of the run in the web UI.
- `count`: the number of times to execute the run (default `1`). Each pass executes all the stages. If a pass fails, the run stops.
- `configure`, `start`, `stop` and `cleanup`: the names of the components to execute in that stage, in order.
- `loop`: a loop to execute after the `start` stage and before the `stop` stage (see [Stages](#stages)).
- `replace`: see [Replace](#replace).
- `filebeat`: see [Automated Component Data Collection](#automated-component-data-collection).

A `loop` has the same keys as a run, except `name` and `filebeat`. Its `count` is the number of times to execute the loop (default `1`).

### Automated Component Data Collection

The Scorch app can generate a configuration file for [Filebeat](https://www.elastic.co/beats/filebeat) and start an instance of Filebeat in the background before each Scorch run. Each Scorch component can generate and collect data as it runs. You can configure Filebeat to process this data automatically, so that [Elasticsearch](https://www.elastic.co/elasticsearch/) can index it. You must do at least the following:

1. Enable and configure Filebeat in the Scorch app configuration.
1. Configure a Filebeat input for each component that generates and collects data.
1. Install the `filebeat` executable in the `PATH` of the user who runs phēnix.

The `filebeat` block of the Scorch app has these keys:

- `enabled`: if `true`, Scorch starts Filebeat for each run that has at least one Filebeat input.
- `config`: the Filebeat configuration. Scorch adds its own settings to it: the `scorch.experiment`, `scorch.run_id`, `scorch.run_name` (when the run has a name), `scorch.runtime` and `scorch.start_time` fields, the logging (level `warning` unless `logging.level` is set), the registry, and the inputs.
- `expNameAsIndexName`: if `true`, Scorch sets the Elasticsearch index to `experiment-<experiment-name>`.

A run can have its own `filebeat` block, which replaces the block of the app for that run. Scorch starts Filebeat only if the block of the app has `enabled: true`.

The `filebeat.inputs` of a component are Filebeat inputs. Scorch uses only the file name of each path. It reads that file in each `loop-<loop>-count-<count>` directory of the component. Thus, a component must write its data to `scorch/run-<run>/<component-name>/loop-<loop>-count-<count>/` in the files of the experiment (`PHENIX_FILES_DIR`). Scorch sets `scan_frequency` to `5s`. It sets `close_inactive` to `5s` unless the input sets it. It also adds the `scorch.itername` and `scorch.output_file` fields. After the run, Scorch waits for Filebeat to finish reading the files, then stops it.

See the [example configuration](#example-configuration) below for examples of how to configure Filebeat and Filebeat inputs in the Scorch app configuration.

## Built-in Components

The following Scorch component types are `core` components. They are in the main phēnix repository, and Scorch app configurations can use them by default.

| Component                 | Description                                                                         |
|---------------------------|-------------------------------------------------------------------------------------|
| [break](#break-component) | pauses the run and gives users a shell on the phēnix server until a user exits it   |
| [pause](#pause-component) | pauses the run for a configured duration                                            |
| [soh](#soh-component)     | runs the [State of Health](state-of-health.md) app at this point of the run         |
| [tap](#tap-component)     | creates a minimega tap, with optional external network access, for other components |

### `break` Component

The `break` component works like a break point in a debugger. It pauses the current Scorch run until a user exits the break. While the component runs, users can use a shell on the server that runs phēnix. The shell runs as the user that runs phēnix.

The first user whose role can create `experiments/trigger` (the permission that starts a run) and who opens the shell in the terminal modal of the UI gets read-write access. This user can exit the break. Every other user whose role can get the experiment gets read-only access. These users see live updates while the user with read-write access uses the terminal.

The terminal has an `Exit` button for the user with read-write access. The button exits the terminal and ends the break. Users with read-only access have a `Close` button. The button closes the terminal window but does not exit the terminal. If `phenix ui` is not running, the run executes in the process of [phenix experiment scorch](cli/experiment.md#phenix-experiment-scorch). In this case, the shell opens in the terminal of that command.

You can configure the `break` component in the Scorch app configuration to create a minimega tap when the component runs. When the component exits, the tap goes away. You can also configure external network access (for example, Internet access). If the component has a tap, the shell runs in the network namespace of the tap.

| Option | Type | Default | Description |
| ------ | ---- | ------- | ----------- |
| `tap` | map | none | A tap to create while the break runs, with the options of the [`tap`](#tap-component) component. |
| `readme` | string | none | Markdown text that the terminal shows (with `/usr/local/bin/glow`) in place of a shell. |

The example below configures a `break` component that creates a tap and sets external network access in the `configure` stage. The `break` component can run in any stage.

```yaml
spec:
  apps:
  - name: scorch
    metadata:
      components:
      - name: break-tap
        type: break
        metadata:
          tap:
            bridge: phenix
            vlan: MGMT
            ip: 172.16.33.25/16
            internetAccess: true
      runs:
      - configure: ["break-tap"]
```

### `pause` Component

The `pause` component is like the [`break`](#break-component) component because it pauses the current Scorch run. It does not wait for a user. It waits for a configured duration, and then the run continues.

```yaml
spec:
  apps:
  - name: scorch
    metadata:
      components:
      - name: pause-1m
        type: pause
        metadata:
          duration: 1m
      runs:
      - start:
        - pause-1m
```

The `duration` field accepts Go duration strings (for example, `10s`, `1m30s`, `2h`). The default is `10s`.

| Option | Type | Default | Description |
| ------ | ---- | ------- | ----------- |
| `duration` | string | `10s` | How long to pause. |
| `failStages` | list of stages | none | The stages in which the component fails after the pause, for example to test how a run handles a failure. |

To use random durations, use the [replace](#replace) feature with a distribution specification:

```yaml
spec:
  apps:
  - name: scorch
    metadata:
      components:
      - name: pause-random
        type: pause
        metadata:
          duration: "{{PAUSE_DURATION}}s"
      runs:
      - name: random-pause-run
        replace:
          "{{PAUSE_DURATION}}":
            type: int
            uniform:
              minimum: 5
              maximum: 10
        start:
        - pause-random
```

### `soh` Component

The `soh` component runs the [State of Health](state-of-health.md) app at scheduled times during a Scorch run. This helps when other Scorch components can make nodes in the experiment misbehave or fail.

You can limit which health checks run. You can also make the component fail if any health check fails. You can also set the log level. The log level limits which logs go to the UI modal of the component while the component runs.

You must configure the State of Health app in the scenario. Before the component runs, the app must run after the experiment starts. If it does not, the component fails.

| Option | Type | Default | Description |
| ------ | ---- | ------- | ----------- |
| `checks` | list | all checks | The checks to run (see the example below). |
| `c2Timeout` | string | the `c2Timeout` of the soh app | The C2 timeout for this execution, as a Go duration string. |
| `failOnError` | bool | `false` | Fail the component if a check fails. |
| `logLevel` | string | `info` | The lowest level of the logs that the component shows: `debug`, `info`, `warn` or `error`. |

Each stage of the component writes its check results to `scorch/run-<run>/<component>/loop-<loop>-count-<count>/soh-<stage>.json` in the files of the experiment (for example, `soh-start.json`).

```yaml
spec:
  apps:
  - name: scorch
    metadata:
      components:
      - name: health-check
        type: soh
        metadata:
          c2Timeout: 5s # if provided, will update the C2 timeout setting when this component runs the state of health app
          checks:       # default is to run all the following checks
            - network-config       # Ensure all nodes still have network configured per the topology. Will use `skipInitialNetworkConfigTests` setting in soh app config.
            - reachability         # Basic ICMP-based reachability testing. Will use `testReachability` setting in soh app config.
            - custom-reachability  # IP-based reachability testing (TCP or UDP). Will use `testCustomReachability` setting in soh app config.
            - files                # Ensure expected files exist in nodes. Will use `hostFiles` setting in soh app config.
            - files-absent         # Ensure files do not exist in nodes. Will use `hostFilesAbsent` setting in soh app config.
            - services             # Ensure expected services are running in nodes. Will use `hostServices` setting in soh app config.
            - processes            # Ensure processes are running in nodes. Will use `hostProcesses` setting in soh app config.
            - ports                # Ensure listeners are running in nodes. Will use `hostListeners` setting in soh app config.
            - docker               # Ensure Docker containers are up/healthy in nodes. Will use `dockerContainers` setting in soh app config.
            - custom               # Run custom tests in nodes. Will use `hostCustomTests` setting in soh app config.
            - cpu-load             # Gather CPU load stats from nodes.
            - flows                # Gather packet flows from ElasticSearch server. Requires `packetCapture` setting to be configured in soh app config.
          failOnError: true # default is false
          logLevel: debug   # default is info
      runs:
      - start: ["health-check"]
```

### `tap` Component

The `tap` component does the same work as the [`break`](#break-component) component when it creates a minimega tap and, if configured, external network access. The difference is that the tap (and the external network access, if configured) stays in place while other components run. With the [`break`](#break-component) component, the tap exists only while that component runs.

| Option | Type | Default | Description |
| ------ | ---- | ------- | ----------- |
| `bridge` | string | the default bridge of the experiment | The bridge to add the tap to. |
| `vlan` | string | none (required) | The VLAN alias to tap. |
| `ip` | string | none | The IP address of the tap, in CIDR notation. Required for external access. |
| `externalAccess.enabled` | bool | `false` | Give the tapped VLAN external network access. |
| `internetAccess` | bool | `false` | The older name of `externalAccess.enabled`. |

The [tap app](apps.md#tap-app) section explains how phēnix creates a tap in a network namespace and gives it external network access.

The example below configures a `tap` component that creates a tap and gives it external network access. You can run the `tap` component in the `start` stage (create the tap) and the `stop` stage (delete the tap). You can also run it in the `cleanup` stage (delete the tap). If you configure the `tap` component in the `cleanup` stage, phēnix deletes the tap even if earlier stages or components fail or a user cancels the SCORCH run.

```yaml
spec:
  apps:
  - name: scorch
    metadata:
      components:
      - name: tap-inet
        type: tap
        metadata:
          bridge: phenix
          vlan: MGMT
          ip: 172.16.33.25/16
          internetAccess: true
      runs:
      - start: ["tap-inet"]
        stop: ["tap-inet"]
        cleanup: ["tap-inet"]
```

!!! note
    The [`tap`](#tap-component) component puts its tap in a Linux network namespace on the host that runs `minimega`. The [`break`](#break-component) component does the same when it creates a tap. The namespace has the same name as the tap. The name of a `tap` component tap is random and ends in `-tapcomp`. The name of a `break` component tap is random and ends in `-tapbrk`.

    To find the tap name, run `ip netns list`. To run a command on the tap, use `ip netns exec <tap-name> <command>`. The phenix Docker Compose file runs `minimega` with host networking and shares `/var/run/netns` with the host. Because of this, you can run these commands on the Docker host.

    To find the numerical ID of the VLAN that a VLAN alias in the component configuration uses, run [`phenix vlan alias <experiment-name> <VLAN-alias>`](cli/vlan.md#phenix-vlan-alias).

## User-defined Components

Developers wrote the following Scorch component types outside the main phenix repository. They are available in the [sceptre-phenix-apps](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch) repository. That repository also has README documentation for each component. Developers wrote most of the components in Python and used common helper classes that make user components easier to develop. The repository installs each component as a `phenix-scorch-component-<type>` executable. It also installs `phenix-scorch-validate`. Before you run a scenario file, `phenix-scorch-validate` checks the component metadata in that file.

If phenix runs in the `phenix` container from the phenix Docker Compose file, run `phenix-scorch-validate` in that container. Put the scenario file in `/phenix` on the host. The container shows that directory at the same path.

```shell
docker exec phenix phenix-scorch-validate /phenix/scenario.yaml
```

| Component | Description |
| --------- | ----------- |
| [art](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/art) | Runs Atomic Red Team attacks (MITRE ATT&CK techniques). |
| [caldera](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/caldera) | Executes operations in [MITRE Caldera](https://caldera.mitre.org/) via the REST API. |
| [cc](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/cc) | Runs commands and moves files on VMs through minimega Command and Control ([miniccc](https://sandia-minimega.github.io/minimega/training/miniclass/module-28/)). |
| [collector](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/collector) | Collects and processes data from cyber-physical experiments and Scorch components. |
| [disruption](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/disruption) | Orchestrates and executes disruption scenarios for cyber-physical experiments. |
| [erspan](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/erspan) | Mirrors the traffic of an experiment, live, to a capture machine outside phēnix through an ERSPAN tunnel. |
| [ettercap](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/ettercap) | Runs [Ettercap](https://github.com/Ettercap/ettercap). |
| [hoststats](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/hoststats) | Collects resource utilization statistics on minimega hosts. |
| [iperf](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/iperf) | Collects network performance measurements using [iperf3](https://github.com/esnet/iperf) or [rperf](https://github.com/opensource-3d-p/rperf). |
| [kafka](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/kafka) | Filters and exports Kafka data as a CSV or JSON file. |
| [mm](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/mm) | Runs minimega actions: packet captures, starting and stopping VMs, and connecting or disconnecting VM interfaces. |
| [opcexport](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/opcexport) | Exports data from an OPC server to Elasticsearch. |
| [pcap](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/pcap) | Collects PCAPs from VMs via minimega's `capture pcap` [API](https://sandia-minimega.github.io/minimega/training/miniclass/module-39/). |
| [pipe](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/pipe) | Implements minimega `pipe` [API](https://sandia-minimega.github.io/minimega/training/miniclass/module-29/). |
| [providerdata](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/providerdata) | Collects and verifies data from pybennu providers, such as the RTDS or OPALRT. |
| [qos](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/qos) | Apply Quality of Service ([QoS](https://sandia-minimega.github.io/minimega/reference/minimega/#qos)) effects on network interfaces, including dropping packets (loss), delaying packets (delay), or limiting bandwidth (rate). |
| [rtds](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/rtds) | Collects and verifies data from the Real-Time Dynamic Simulator (RTDS), and orchestrates the starting/stopping of RSCAD cases. |
| [snort](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/snort) | Configures and runs [Snort](https://www.snort.org/). |
| [ssh](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/ssh) | Executes commands on a remote host and copies files from it. |
| [tcpdump](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/tcpdump) | Executes and collects and processes data from `tcpdump`. |
| [trafficgen](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/trafficgen) | Network traffic generation. |
| [vmstats](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/vmstats) | Collects resource utilization statistics from Linux VMs in the experiment, using the `vmstat` command. |

## Replace

!!! warning
    The `replace` feature applies changes to the entire component metadata. Choose placeholder names carefully.

The `replace` feature substitutes values in component metadata at runtime. You define replacements for each run or loop. Scorch resolves them once at the start of each pass of the run or loop (see `count`). This keeps the values the same throughout that pass of the pipeline. You can use `replace` to parameterize components or to add controlled randomness to experiments.

You define replacements in the `replace` block of a run or loop. Each key is a placeholder string that Scorch replaces in component metadata. The type specifies how Scorch determines the replacement value. You can stack replacements, as in the example below. There, `{{RAND1}}` is defined at the run level and carries through to all subordinate loops. Each interior loop overrides `{{OVERRIDE}}`.

The value of a placeholder is one of these:

- A list of values. Scorch selects one value at random.
- A distribution, with exactly one of `uniform` (`minimum` and `maximum`, default `0` to `10`), `gaussian` (`mean` and `stddev`, default `10` and `2`) or `exponential` (`mean`, default `10`). With `type: int`, Scorch rounds the value to an integer. Otherwise, the value is a float.

If a metadata string is only the placeholder, the string becomes the value with its type (for example, a number). Otherwise, Scorch replaces the placeholder with the value as text.

This example shows a scorch run:

```yaml
- name: scorch
  metadata:
    components:
      - name: cc
        type: cc
        metadata:
          vms:
            - hostname: testy
              start:
                - type: exec
                  args: 'echo "We have picked RAND1: {{RAND1}}, RAND2: {{RAND2}}, RAND3: {{RAND3}}, override: {{OVERRIDE}}"'
    runs:
      - name: replacey
        replace:
          '{{RAND1}}': ['foo', 'bar', 'baz']
          '{{OVERRIDE}}': ['run']
        start: [ cc ]
        loop:
          count: 2
          replace:
            '{{RAND2}}':
              type: int
              uniform:
                minimum: 10
                maximum: 100
            '{{OVERRIDE}}': ['loop 1']
          start: [cc]
          loop:
            count: 3
            replace:
              '{{RAND3}}':
                type: float
                gaussian:
                  mean: 100.123
                  stddev: 10.456
              '{{OVERRIDE}}': ['loop 2']
            start: [cc]
```

This run results in the following commands:

```bash
echo "We have picked RAND1: bar, RAND2: {{RAND2}}, RAND3: {{RAND3}}, override: run"
echo "We have picked RAND1: bar, RAND2: 19, RAND3: {{RAND3}}, override: loop 1"
echo "We have picked RAND1: bar, RAND2: 19, RAND3: 86.97164992182161, override: loop 2"
echo "We have picked RAND1: bar, RAND2: 19, RAND3: 114.48324331867562, override: loop 2"
echo "We have picked RAND1: bar, RAND2: 19, RAND3: 95.97843337384487, override: loop 2"
echo "We have picked RAND1: bar, RAND2: 82, RAND3: {{RAND3}}, override: loop 1"
echo "We have picked RAND1: bar, RAND2: 82, RAND3: 91.0323724023587, override: loop 2"
echo "We have picked RAND1: bar, RAND2: 82, RAND3: 96.65899272237336, override: loop 2"
echo "We have picked RAND1: bar, RAND2: 82, RAND3: 94.85640056376343, override: loop 2"
```

Scorch uses the same resolved values in all stages (`configure`, `start`, `stop`, `cleanup`) and in all subordinate loop iterations, until a loop overrides them. Each new pass of a run or loop generates new replacement values. Each new run of the same scorch pipeline also generates new values. This makes the results vary between runs.

`phenix util scorch-json` selects the replacement values in the same way as a run, and writes them to STDERR (not with `-o json`). To set a value, use `--replace <key>=<value>`.

## Scorch Table

The Scorch table is one of the tabs in the phēnix UI. It lists every Scorch app that the experiments in phēnix make available. The table has these columns and functions:

- `Experiment`: the experiment name, with a link to the experiment's [runs page](#runs-page)
- `Experiment Status`: the status of the experiment. An experiment must be running before a Scorch app can start. The buttons next to it [start or stop the experiment](experiments.md#starting-stopping-experiments) and open the [experiment's page](experiments.md#the-running-experiment-page).
- `SCORCH Status`: the running or stopped status of the Scorch app itself. The buttons next to it start the first run or stop the run that is executing, and open the [runs page](#runs-page).
- `Terminal`: if the Scorch app reaches a break point, a terminal is available. When you click it, a terminal dialog opens. The terminal runs on the phēnix host system.
- `Find an Experiment`: a search field, as in other tables in the phēnix UI. You can filter experiment names by the terms you enter here.

The UI shows each button only if your role permits its action.

![SCORCH page with its Experiments, Runs and Running totals and a table of three experiments with their experiment and SCORCH status buttons.](images/scorch_table.png)

## Scorch Pipeline

You can open Scorch pipelines from the [Scorch table](#scorch-table) in the phēnix UI. The table is sorted by Experiment name by default. The table lists only the experiments that have the Scorch app configured in the [scenario](configuration.md#scenario) configuration. You can start or stop an experiment, and you can start or stop a Scorch run. If a running Scorch app reaches a break point and a terminal is available, you can open the terminal from the table.

The Scorch pipeline shows the Scorch app as a graphic. It includes the `configure`, `start`, `stop`, and `cleanup` stages. If the Scorch app provides output for a step or component, you can click the component to see the output. The output window opens as soon as you click the component. It shows a loading indicator until the output arrives.

If Scorch reaches a break point, click the component to open the terminal. As with the terminal access described above, a dialog shows a terminal that runs on the phēnix host system.

![The baseline run's header, with its stopped tag and its Clear, Download and start buttons, above a pipeline whose components are all uninitialized.](images/pipeline.png)

### Runs Page

To open an experiment's runs page, click its name in the
[Scorch table](#scorch-table). You can also click its fire button on the
Experiments table or on the experiment's page.

![SCORCH runs page of ics-water-plant with its run totals, the Start all, Stop all and Clear all buttons, and the baseline run's Clear, Cleanup and Download buttons above its pipeline.](images/scorch_runs_page.png)

`Start all` starts the runs one after another. `Stop all` stops the executing
run and drops the runs that wait to start. `Clear all` clears the status of
every run that is not running. Each run also has its own buttons:

- `Clear`: forgets the statuses of the run's components. The pipeline of the run then shows as never run.
- `Cleanup`: executes only the `cleanup` stage of this run, for example to tear down what a canceled run left behind. It shows only for a run that has `cleanup` components.
- `Download`: the archives of the run's artifacts. Each time a run finishes, Scorch archives what it wrote to `scorch-run-<run>_<start>.tgz` in the experiment's files. The archive also holds a `<experiment>-scorch-run-<run>-<start>.json` file with the run's name, start and end times, and the phēnix and minimega versions. From the command line, use [phenix experiment files get](cli/experiment.md#phenix-experiment-files-get).
- the start or stop button: starts the run, or stops it while it executes

### Stages

A Scorch pipeline has four stages of execution:

1. `configure`
1. `start`
1. `stop`
1. `cleanup`

A Scorch component can implement any or all of the stages. Scorch executes each stage inside the components in order. You can configure each component in the Scorch app scenario [configuration file](configuration.md#scenario) (see [Component and Run Settings](#component-and-run-settings)).

!!! note
    The UI shows an additional `done` stage after `cleanup` completes. It reports that all stages in the pipeline UI are complete. It shows as failed when a component fails or when Scorch fails to archive the run's data.

The component developer decides if and how the component implements and handles an execution stage. If the Scorch app is configured to run a component in a stage that the component does not implement, the Scorch app continues to the next component in the stage. But if the component returns an error when the stage is not implemented, the Scorch run fails.

![The baseline run stopped at the break point in its stop stage: the components before it succeeded, and cleanup and done are not reached yet.](images/stages.png)

The pipeline shows one of these indicators for each component of the Scorch app:

- Uninitialized: the component is not yet reached or initialized. Before any component runs, all components show as uninitialized.
- Running: the component is running and is not yet complete
- Success: the component completed successfully
- Break Point: Scorch reaches a break component. You can open a terminal by clicking the component.
- Backgrounded: a component is running in the background
- Failure: a component failed for some reason. If a report on the failure exists, click the component to see it.

![Legend of the component indicators: Uninitialized, Running, Success, Break Point, Backgrounded and Failure.](images/legend.png)

A Scorch app can also contain loops. You define loops in the configuration file. A loop supports looping through additional components within a given component. When a loop completes, Scorch executes the next component. The number of loops and their depth have no limit.

The Scorch pipeline UI gives access to each loop and shows the depth in the pipeline's title. The example below shows the first loop in the `scorch-demo` app. The return button returns the display one level up in the loop chain, or to the parent Scorch app. To open a loop, click the `loop` node in the pipeline. Scorch executes a loop after the `start` stage and before the `stop` stage.

![The baseline run's first loop, titled Run: baseline (loop 1), with every component of its start and stop stages succeeded and the return button at its top left.](images/loop.png)

A Scorch app also supports multi-run. Unlike loops, multi-run gives individual Scorch runs that each contain four separate stages. The runs are not nested in each other. They are independent runs. For example, you can use multi-run to execute multiple independent portions of an experiment against a topology, in any order. You can also use it to execute a run multiple times. The [configuration](#example-configuration) below shows two runs.

As described above, each component provides a modal (a pop-up window) for output. The output can be a straightforward report, nothing at all, or the logging output for the component in the stage. If the component is running, the window streams the output as it arrives. If the component finished running, the output is static.

If a component has no output, the window closes again and says so. If the window falls too far behind a running component, it stops streaming. Reopen it to see the full output.

![Output window of the snort component, showing the scorch-demo experiment, the baseline run, the configure stage, a completed status and the component's output.](images/output.png)

When Scorch reaches a break point component, a terminal modal is available from the Scorch table and from the Scorch pipeline. There are two types of terminal modals: read-write and read-only. If another user opens a terminal modal for a given component, it is read-only the next time a terminal is opened. The images below show an example of each.

In the first example, a read-only terminal, the user who views the modal only observes what another user executes. In the second example, a read-write terminal, the user ran two simple commands on the phenix host system. The terminal sends <kbd>Tab</kbd> to the shell. To move focus out of the terminal, press <kbd>Ctrl</kbd>+<kbd>]</kbd>, then <kbd>Tab</kbd> or <kbd>Shift</kbd>+<kbd>Tab</kbd> (see [Accessibility](accessibility.md#vm-consoles)).

![Terminal (scorch-demo) (read-only) showing the ls and pwd commands that another user ran.](images/read-only.png){: width=600 .center}

![Terminal (scorch-demo) after the ls and pwd commands, with the cursor at the prompt.](images/read-write.png){: width=600 .center}

If a component fails, the Scorch app skips the remaining components in the current execution stage. It then jumps to the next appropriate stage to complete the Scorch run. For example, if a component fails in the `Configure` stage, the Scorch app jumps to the `Cleanup` stage. If a component fails in the `Start` stage, Scorch jumps to the `Stop` stage. In both cases, Scorch skips any configured loops. If a component fails in the `stop` or `cleanup` stage, Scorch still executes the remaining components of that stage, and the run fails.

![A failed run: the configure stage and its trafficgen component show failure, and snort and the start stage are not reached.](images/failed.png){: width=300 .center}

### Command Line

`phenix exp scorch` starts a Scorch run (`--run`, 0 by default). It prints the progress of the run and exits with an error if the run fails. If [phenix ui](cli/ui.md#phenix-ui) is running, the server executes the run. The web UI then shows the run, and Ctrl+C cancels it. If `phenix ui` is not running, the run executes in the process of the command. The web UI does not show the run.

If `phenix ui` is running, you can use one of `--status`, `--cancel`, `--cleanup` (runs only the `cleanup` stage) or `--clear` to act on the run instead (see [phenix experiment scorch](cli/experiment.md#phenix-experiment-scorch)):

```bash
phenix exp scorch my-exp --run 1
phenix exp scorch my-exp --run 1 --status
phenix exp scorch my-exp --run 1 --status -o json
```

## Example Configuration

This example Scenario uses the [vmstats](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/vmstats), [hoststats](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/hoststats), [tcpdump](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/tcpdump), [trafficgen](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/trafficgen), [snort](https://github.com/sandialabs/sceptre-phenix-apps/tree/main/src/python/phenix_apps/apps/scorch/snort), and [`break`](#break-component) components.

```yaml
apiVersion: phenix.sandia.gov/v2
kind: Scenario
metadata:
  name: scorch-demo
spec:
  apps:
  - name: mirror
    metadata:
      directGRE:
        enabled: true
        mirrorBridge: phenix
        mirrorNet: 172.30.0.0/16
        mirrorVLAN: mirror
    hosts:
    - hostname: detector
      metadata:
        interface: IF0
        vlans:
        - EXP
  - name: scorch
    metadata:
      components:
      - name: vmstats
        type: vmstats
        metadata:
          filebeat.inputs:
          - enabled: true
            type: log
            json.add_error_key: true
            paths:
            - vm_stats.jsonl
            processors:
            - copy_fields:
                fields:
                - from: json
                  to: scorch.vmstats
            - drop_fields:
                fields:
                - json
            - timestamp:
                field: scorch.vmstats.UTC
                layouts:
                - '2006-01-02 15:04:05'
      - name: hoststats
        type: hoststats
        background: true
        metadata:
          filebeat.inputs:
          - enabled: true
            type: log
            json.add_error_key: true
            paths:
            - host_stats.jsonl
            processors:
            - copy_fields:
                fields:
                - from: json
                  to: scorch.hoststats
            - drop_fields:
                fields:
                - json
            - timestamp:
                field: scorch.hoststats.timestamp
                layouts:
                - UNIX_MS
      - name: trafficgen
        type: trafficgen
        metadata:
          scripts:
            backgroundGen: /phenix/topologies/scorch-demo/scripts/background-gen.py
            malwareGen: /phenix/topologies/scorch-demo/scripts/malware-gen.py
            trafficServer: /phenix/topologies/scorch-demo/scripts/traffic-server.py
          targets:
          - backgroundClient:
              hostname: background-gen
              probability: 0.01
              rate: 10000
            duration: 30
            hostname: traffic-server
            interface: IF0
            malwareClient:
              hostname: malware-gen
              probability: 1.25
              rate: 20
      - name: break
        type: break
        metadata: {}
      - name: tcpdump
        type: tcpdump
        metadata:
          convert_to_json: true
          filebeat.inputs:
          - enabled: true
            type: log
            json.add_error_key: true
            paths:
            - '*.pcap.jsonl'
            processors:
            - copy_fields:
                fields:
                - from: json
                  to: scorch.tcpdump
            - drop_fields:
                fields:
                - json
          vms:
          - hostname: detector
            iface: eth0
      - name: snort
        type: snort
        metadata:
          configs:
          - dst: /etc/snort/snort.conf
            name: snort
            src: /phenix/topologies/scorch-demo/configs/snort.conf
          - dst: /etc/snort/rules/emotet.rules
            name: emotet
            src: /phenix/topologies/scorch-demo/configs/emotet.rules
          filebeat.inputs:
          - enabled: true
            type: log
            json.add_error_key: true
            paths:
            - snort-stats.jsonl
            processors:
            - copy_fields:
                fields:
                - from: json
                  to: scorch.snort
            - drop_fields:
                fields:
                - json
            - timestamp:
                field: scorch.snort.time
                layouts:
                - UNIX
          hostname: detector
          scripts:
            configSnort:
              executor: bash
              script: /phenix/topologies/scorch-demo/scripts/configure-snort.sh
          interface: eth0
          waitDuration: 5
      runs:
      - name: baseline
        configure:
        - trafficgen
        - snort
        start:
        - hoststats
        - vmstats
        loop:
          configure: null
          start:
          - tcpdump
          - snort
          - trafficgen
          stop:
          - trafficgen
          - snort
          - tcpdump
          cleanup: null
        stop:
        - vmstats
        - hoststats
        - break
      - start:
        - tcpdump
        - trafficgen
        stop:
        - trafficgen
        - tcpdump
      filebeat:
        enabled: true
        config:
          output.elasticsearch:
            hosts:
            - es:9200
          setup.dashboards.enabled: true
          setup.kibana.host: http://kibana:5601
```

## See Also

- [phenix experiment scorch](cli/experiment.md#phenix-experiment-scorch): start, follow, cancel, or clean up a run.
- [phenix util scorch-json](cli/util.md#phenix-util-scorch-json): print the JSON that a component reads.
- [Scenario](configuration.md#scenario): the configuration that holds the Scorch app.
- [Apps](apps.md#additional-core-apps): Scorch and the other core apps.
- [State of Health](state-of-health.md): the app that the `soh` component runs.
- [Example Applications](examples.md): user apps that follow the same logging contract as a component.
- [Troubleshooting](troubleshooting.md#apps-or-a-scorch-run-stay-marked-as-running): what to read when a run stays marked as running.
