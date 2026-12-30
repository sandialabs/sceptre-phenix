# OT-sim App

This app, named `ot-sim` aids in the generation of config files for
[OT-sim](https://ot-sim.patsec.dev). It currently supports generating
configuration files for three different types of devices: a field device
(`fd-server`), a front-end processor (`fep`), and a client (`fd-client`). It
also supports generating a start script for a HELICS broker if needed.

Below is an example of all the options available in the app, with documentation
for each.

```
spec:
  scenario:
    apps:
    - name: ot-sim
      metadata:
        infrastructure: power-distribution # this is the default
        helics:
          # The broker setting has the following options:
          #   * address
          #   * hostname
          #   * base-fed-count
          # If both `hostname` and `address` are provided, `hostname`
          # takes precedence and the address for the broker will be pulled
          # from the topology. If `hostname` is provided it should include
          # the name of an interface in the topology to pull an IP from.
          # Otherwise, the first interface from the topology will be used.
          # If both `hostname` and `base-fed-count` are provided, an
          # inject will be generated and added to the topology for the
          # host to start the broker with the given number of federates
          # plus however many devices with I/O modules are configured. The
          # optional `log-level` and `log-file` options for the broker are
          # only used if a broker inject is created.
          broker:
            hostname: helics-broker|IF0
            base-fed-count: 2
            log-level: SUMMARY                   # this is the default
            log-file: /var/log/helics-broker.log # this is the default
          federate: OpenDSS # default federate to subscribe to; this is the default
          endpoint: updates # default endpoint to send updates to on default federate
                            # this is the default; set it to false to disable using
                            # endpoints for updates
          scan-rate: 5      # DNP3 master scan rate in seconds; FEPs default to 5 when
                            # `helics` is set, fd-clients only use it if set explicitly,
                            # otherwise the ot-sim default (30) applies
          # Both default to false, and nothing is written to the I/O module
          # config unless set. They need HELICS brokers that take late
          # federates (started with `--dynamic`, which the helics app does
          # not do) and a version of ot-sim whose I/O module knows the
          # options; older versions ignore them.
          reconnectable: true # take up the values of a federate that left the
                              # federation and joined again, instead of keeping
                              # the last value it published before it left
          reentrant: true     # let a restarted I/O module join the federation
                              # again under the same name
          step-time: 1           # I/O module HELICS period in seconds. Left out of the
                                 # config when not set, so ot-sim uses its default (1).
          full-status-steps: 60  # I/O module steps between resends of every value. Left
                                 # out when not set, so ot-sim uses its default (60).
                                 # Both need an ot-sim build whose I/O module supports
                                 # them. Older builds ignore them.
        message-bus:
          pull-endpoint: tcp://127.0.0.1:1234 # this is the default
          pub-endpoint: tcp://127.0.0.1:5678  # this is the default
        cpu-module:
          api-endpoint: 0.0.0.0:9101 # this is the default; can be set to null to disable globally
                                     # can also be set per device via host metadata
          api:                                # can also be set per device via host metadata
            endpoint: 0.0.0.0:9001            # this is the default if not provided
            tls-key: /path/to/tls.key         # must be provided or API will be started without TLS
            tls-certificate: /path/to/tls.crt # must be provided or API will be started without TLS
            ca-certificate: /path/to/ca.crt   # not required; only used for mTLS authentication
        ground-truth-module:
          elastic:
            endpoint: http://localhost:9200 # endpoint for ElasticSearch cluster
            index-base-name: ot-sim         # base name for index ground truth data is written to;
                                            # will be appended with current date stamp in the form
                                            # of "-YYYY.mm.dd"
        infrastructures:
          power-distribution:
            node:
              voltage:
                type: analog-read
                modbus:      # Device type variables support per-protocol configurations. Right now,
                  scaling: 2 # the Modbus protocol only looks for a single config: `scaling`. If not
                             # provided, the scaling defaults to 0. The DNP3 protocol looks for four
                             # configs: `sgvar`, `egvar`, `class`, and `sbo`.
            bus:
              voltage:
                type: analog-read
                modbus:
                  scaling: 2
            breaker:
              voltage: analog-read # will assume Modbus scaling of 0 if not specified
              current: analog-read
              freq: analog-read
              power: analog-read
              status: binary-read
              control: binary-read-write
            capacitor:
              voltage: analog-read
              current: analog-read
              freq: analog-read
              power: analog-read
              setpt: analog-read-write
              on_off_status: binary-read
            regulator:
              voltage: analog-read
              current: analog-read
              freq: analog-read
              power: analog-read
              setpt: analog-read-write
              on_off_status: binary-read
            load:
              voltage: analog-read
              current: analog-read
              active_power: analog-read
              reactive_power: analog-read
            line:
              from_voltage: analog-read
              from_current: analog-read
              from_active_power: analog-read
              from_reactive_power: analog-read
              to_voltage: analog-read
              to_current: analog-read
              to_active_power: analog-read
              to_reactive_power: analog-read
            transformer:
              from_voltage: analog-read
              from_current: analog-read
              from_active_power: analog-read
              from_reactive_power: analog-read
              to_voltage: analog-read
              to_current: analog-read
              to_active_power: analog-read
              to_reactive_power: analog-read
      hosts:
      - hostname: outstation
        metadata:
          type: fd-server
          infrastructure: power-distribution # will default to infrastructure in app metadata if not provided

          # The `message-bus`, `helics`, `cpu-module`, and `ground-truth-module`
          # keys available in the app metadata can be overridden on a per host
          # basis here. The only difference is for the `helics.federate`
          # setting, which when defined in the host metadata specifies the name
          # to use for the federate the device will be providing. If enabled
          # globally, the `ground-truth-module` can be disabled on a per host
          # basis by explicitly setting the value to null or false.

          helics:
            # Defaults to helics.broker in app metadata if not provided.
            # If provided for a host, and both `hostname` and
            # `base-fed-count` are provided, a separate inject is tracked
            # and generated for the given host in the topology file. Similar
            # to the app metadata, `log-level` and `log-file` can also be
            # specified.
            broker:
              address: helics-broker.other.network.test
            federate: # value can be a string or map; string value used directly as name for federate
              name: outstation-fed # name to use for this federate; defaults to hostname if not provided
              log-level: SUMMARY   # log level to pass to I/O module's init string; this is the default
            reconnectable: false # defaults to helics.reconnectable in app metadata if not set here
            reentrant: false     # defaults to helics.reentrant in app metadata if not set here
            step-time: 5           # overrides helics.step-time in app metadata for this host
            full-status-steps: 12  # overrides helics.full-status-steps in app metadata for this host

          # The `modbus` and `dnp3` sections can take two forms. The first
          # is an array of device name/type configs, in which case the app
          # will assume the host running the device should listen on the
          # first interface defined in the topology file for the protocol.
          # The second is a map containing the `interface` key and the
          # `devices` key. In this form, the `devices` value will be an
          # array of name/type configs like before and the `interface` value
          # will specify the interface the device should listen on for the
          # protocol. The interface can be specified as an actual IP:port
          # to listen on or it can be an interface name:port to listen on,
          # in which case the IP is pulled from the topology file. For
          # either, if no port is specified, the default port for the
          # protocol will be used. Instead of `interface`, the map can hold
          # a `serial` block to serve the protocol on a serial port; see
          # "Serial links" below.

          modbus:
          # Will default to listening on port 502 of the IP configured for
          # the first interface defined in the topology file.
          - name: OpenDSS/bus-01 # name of topic key from another federate to subscribe to
                                 # defaults to helics.federate in app metadata if 'OpenDSS/' (federate name) is left off
            type: bus            # type of device for topic key -- this determines values to publish and subscribe to based on infrastructure
            endpoint: updates    # endpoint to send updates to at federate being used for this topic
                                 # defaults to helics.endpoint in app metadata if not set here
                                 # set to false to disable using endpoints for this topic
          dnp3:
            interface: IF1:20000
            devices:
            - name: line-01-03
              type: branch
              endpoint: updates

          logic:
            period: 1s
            processUpdates: true
            program: |
              foo = bar
            variables:
              foo:
                tag: foo.bar
                value: 0
```

## Three phase variables

Set `phases: N` on an `analog-read` variable when its HELICS topic publishes a
vector with one value per phase. The I/O module subscribes to it as a `vector`
and ot-sim splits it into the tags `<device>.<var>_0` to `<device>.<var>_<N-1>`.
DNP3 and Modbus get one register per phase under those tags.

- The `vector` type needs an ot-sim build with vector subscription support
  ([patsec/ot-sim#18](https://github.com/patsec/ot-sim/pull/18)). Older builds do
  not know the type.
- A topic that publishes a double arrives as a vector of length 1. Only
  `<var>_0` gets a value and the other registers stay 0.
- A device type can't also have a variable named like one of those tags, such
  as `voltage_0` next to a three phase `voltage`.

```yaml
spec:
  scenario:
    apps:
    - name: ot-sim
      metadata:
        infrastructure: three-phase
        infrastructures:
          three-phase:
            bus:
              voltage_magnitude:
                type: analog-read
                phases: 3
      hosts:
      - hostname: outstation
        metadata:
          type: fd-server
          dnp3:
          - name: OpenDSS/bus-1
            type: bus
```

# Serial links

OT-sim does not create serial ports. Configure serial interfaces on both VMs
using the phēnix core `serial` app before starting OT-sim.

Set `serial` instead of `interface` in the server's `dnp3` or `modbus` metadata.
Polling FEPs and field clients use the same serial settings; an FEP's
downstream server remains on TCP unless configured separately. Match the device
and line settings to the serial interfaces.

| Field | Default | Meaning |
|---|---|---|
| `device` | required | Serial device the server opens, e.g. `/dev/ttyS1` |
| `client-device` | `device` | Serial device a client polling this host opens on its own VM |
| `baud-rate` | `115200` | Positive integer |
| `data-bits` | `8` | `5`, `6`, `7` or `8` |
| `stop-bits` | `1` | `1` or `2` |
| `parity` | `none` | `none`, `even` or `odd` |

## Serial example

An IED and RTU using `/dev/ttySER0` at 9600 baud:

```yaml
hosts:
- hostname: ied
  metadata:
    type: fd-server
    dnp3:
      serial:
        device: /dev/ttySER0
        baud-rate: 9600
      devices:
      - name: brkr-1
        type: breaker
- hostname: rtu
  metadata:
    type: fep
    upstream: [ied]
```

# Node-RED
[Node-RED](https://www.node-red.dev/) is a coding software that is
used for creating flows of data between systems.
[Node-RED](https://www.node-red.dev/) is particularly useful for
creating human machine interfaces (HMI's) that allow for users to
visualize metrics and data. [Node-RED](https://www.node-red.dev/)
can be added to front end processor (fep), field client devices
(fd-client), and field server devices (fd-server).

```
      - hostname: hmi
        metadata:
          type: fd-client
          node-red:
            flow: /phenix/injects/foobar/node-red-flow.json
            endpoint:
              host: 0.0.0.0
              port: 1880
            auth:
              editor:
                user: admin
                pass: admin
              ui:
                user: foo
                pass: bar
```

# Outstation point map

`phenix_apps.apps.otsim.points.Outstations` exposes, for any `fep` or `fd-server` host,
the DNP3 points its outstation serves (`AnalogInput 0` is `cap1.voltage` of a
`capacitor`, ...) and its listen endpoint, using the same register processing and
numbering as the generated config. Other apps (Ignition) build their point names from
it, so changes to how registers are collected or numbered here change those apps too.
