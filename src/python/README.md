# phenix-apps

[![License](https://img.shields.io/badge/License-GPLv3-blue.svg)](../../LICENSE)

A collection of standard applications and Scorch components designed for use with [phēnix](https://github.com/sandialabs/sceptre-phenix).

## 📖 Overview

This directory contains the source code for the official phēnix apps written in Python, as the Python package `phenix-apps`. The Go-based [mirror](../go/cmd/phenix-app-mirror) app is part of the phēnix Go module. These apps adhere to the phēnix App Contract:

1. Accept the **stage** as a single command-line argument.
2. Accept the **experiment JSON** over `STDIN`.
3. Return the updated **experiment JSON** over `STDOUT`.
4. Write structured **JSON logs** to `stderr` (or the file specified by `PHENIX_LOG_FILE`).

## 🚀 Getting Started

### Prerequisites

* Python 3.12+
* `make`

### Installation

To install the Python apps and development dependencies in editable mode, run this command in this directory:

```bash
make install-dev
```

An app outside this repository can depend on the package with this requirement:

```text
phenix-apps @ git+https://github.com/sandialabs/sceptre-phenix.git#subdirectory=src/python
```

Each [phēnix release](https://github.com/sandialabs/sceptre-phenix/releases) also attaches the `phenix-apps` wheel.

## 🛠️ Development

This directory contains a `Makefile` to standardize development tasks.

```bash
# Development
make all          # Run all tools (format, lint, and test)
make check        # Run linters without fixing (for CI)
make format       # Format code (ruff)
make lint         # Lint code and fix issues (ruff, codespell)
make test         # Run unit tests
make coverage     # Run unit tests with coverage report

# Installation & Cleanup
make install-dev  # Install package with dev dependencies
make install      # Install package in editable mode
make clean        # Clean build artifacts
```

## Apps

| Application | Description |
| :--- | :--- |
| [caldera](phenix_apps/apps/caldera) | Runs operations and retrieves reports from a Caldera C2 server. |
| [harden](phenix_apps/apps/harden) | Sets passwords, removes accounts, and configures SSH or autologon on VMs booted from passwordless images. |
| [helics](phenix_apps/apps/helics) | Configures and manages HELICS (Hierarchical Engine for Large-scale Infrastructure Co-Simulation) federates. |
| [ignition](phenix_apps/apps/ignition) | Configures an Ignition Gateway SCADA master from discovered DNP3 outstations or a hand-authored gateway backup. |
| [mgmt_tap](phenix_apps/apps/mgmt_tap) | Creates a host tap on the experiment's management network to copy files to and from VMs. |
| [mirror](../go/cmd/phenix-app-mirror) | Configures cluster-wide packet mirroring to a target node using GRE or ERSPAN tunnels. |
| [nsm](phenix_apps/apps/nsm) | Configures network security monitoring VMs that run Malcolm and parseus, from the `kali-purple` image. |
| [otsim](phenix_apps/apps/otsim) | Generates configuration files for OT-sim simulations. |
| [protonuke](phenix_apps/apps/protonuke) | Injects command-line arguments for the `protonuke` agent service. |
| [scale](phenix_apps/apps/scale) | Deploys large-scale infrastructure and applications using a plugin architecture. |
| [sceptre](phenix_apps/apps/sceptre) | An integration application for the SCEPTRE emulation platform. |
| [scorch](phenix_apps/apps/scorch) | Orchestrates sequences of actions (components) for automated testing and validation. |
| [wind_turbine](phenix_apps/apps/wind_turbine) | **(Deprecated)** Use the `wind_turbine` plugin within the `scale` app instead. |
| [wireguard](phenix_apps/apps/wireguard) | Configures WireGuard VPN tunnels between nodes. |

## Schedulers

| Scheduler | Description |
| :--- | :--- |
| [single-node](phenix_apps/schedulers/single_node) | Schedules the experiment VMs on one cluster host. |

## Scorch components

| Component | Description |
| :--- | :--- |
| [art](phenix_apps/apps/scorch/art) | Executes adversary emulation techniques using the Atomic Red Team (ART) framework. |
| [caldera](phenix_apps/apps/scorch/caldera) | Runs operations and retrieves reports from a Caldera C2 server. |
| [cc](phenix_apps/apps/scorch/cc) | Executes arbitrary shell commands on nodes via minimega's command and control. |
| [collector](phenix_apps/apps/scorch/collector) | Collects files from specified nodes for post-experiment analysis. |
| [disruption](phenix_apps/apps/scorch/disruption) | Simulates network disruptions like Denial of Service (DoS) attacks. |
| [erspan](phenix_apps/apps/scorch/erspan) | Mirrors traffic from an experiment's OVS bridge to a remote capture host via ERSPAN. |
| [ettercap](phenix_apps/apps/scorch/ettercap) | Runs the Ettercap suite for man-in-the-middle attacks. |
| [hoststats](phenix_apps/apps/scorch/hoststats) | Collects host performance statistics (CPU, memory, etc.). |
| [iperf](phenix_apps/apps/scorch/iperf) | Measures network performance between nodes using iperf. |
| [kafka](phenix_apps/apps/scorch/kafka) | Interacts with Apache Kafka topics. |
| [mm](phenix_apps/apps/scorch/mm) | Executes arbitrary minimega commands. |
| [opcexport](phenix_apps/apps/scorch/opcexport) | Exports data from an OPC-UA server. |
| [pcap](phenix_apps/apps/scorch/pcap) | Manages network packet captures (.pcap files) across the experiment. |
| [pipe](phenix_apps/apps/scorch/pipe) | Implements minimega 'pipe' API. |
| [providerdata](phenix_apps/apps/scorch/providerdata) | Collects and verifies data from pybennu providers, such as the RTDS or OPALRT. |
| [qos](phenix_apps/apps/scorch/qos) | Applies Quality of Service (QoS) rules (e.g., latency, packet loss) to interfaces. |
| [rtds](phenix_apps/apps/scorch/rtds) | Interacts with RTDS (Real Time Digital Simulator) systems. |
| [snort](phenix_apps/apps/scorch/snort) | Runs the Snort Intrusion Detection System on specified interfaces. |
| [ssh](phenix_apps/apps/scorch/ssh) | Executes commands on and copies files from a remote host over SSH. |
| [tcpdump](phenix_apps/apps/scorch/tcpdump) | Captures network traffic using tcpdump. |
| [trafficgen](phenix_apps/apps/scorch/trafficgen) | Generates network traffic between specified source and destination nodes. |
| [vmstats](phenix_apps/apps/scorch/vmstats) | Collects detailed VM statistics from minimega. |
