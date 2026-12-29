# CLI Reference

Every `phenix` command, generated from its source. Each top-level command has its own page, and the options of `phenix` itself are global flags that every command accepts.

## phenix

A cli application for phēnix

```text
phenix [flags]
```

### Options

```text
      --base-dir.builder-templates string   directory of the Builder template files phenix ui reads at start (default: <base-dir.phenix>/builder/templates)
      --base-dir.injects string             base directory for staged workflow injects (default: <base-dir.phenix>/injects; workflow apply and workflow delete use the server's value unless this flag is given)
      --base-dir.minimega string            base minimega directory (default "/tmp/minimega")
      --base-dir.phenix string              base phenix directory (default "/phenix")
      --base-dir.topologies string          base directory for topology directories (default: <base-dir.phenix>/topologies)
      --bridge-mode string                  bridge naming mode for experiments ('auto' uses experiment name for bridge; 'manual' uses user-specified bridge name, or 'phenix' if not specified; a phenix ui in 'auto' mode overrides it) (options: manual | auto) (default "manual")
      --color string                        when to color the output: 'auto' colors only a terminal, and not when NO_COLOR is set or TERM is dumb. JSON and YAML output never have color (options: auto | on | off) (default "auto")
      --deploy-mode string                  deploy mode for minimega VMs (options: all | no-headnode | only-headnode)
      --experiment.disk-check string        what a start does when a VM disk image or CD-ROM image is missing or its backing chain is broken ('error' refuses the start, 'warn' starts with a warning, 'off' does not check) (options: error | warn | off) (default "error")
  -h, --help                                help for phenix
      --hostname-suffixes string            hostname suffixes to strip (default "-minimega,-phenix")
      --log.console string                  output for console logs (text format) (stderr, stdout, or file path) (default "stderr")
      --log.level string                    level to log messages at (default "info")
      --log.system.max-age int              maximum number of days to retain old log files (default 90)
      --log.system.max-backups int          maximum number of old log files to retain (default 3)
      --log.system.max-size int             maximum size in megabytes of the log file before it gets rotated (default 100)
      --log.system.path string              path to system log (JSON format) (default: /var/log/phenix/phenix.log as root, $HOME/phenix_logs/phenix.log otherwise)
      --minimega.read-connections int       most read-only commands sent to minimega at once, 3 to 64; 2 are kept for reads of the head node (default 16)
      --mount-dir string                    base directory for VM filesystem mounts (default: <base-dir.phenix>/mounts)
      --store.endpoint string               BoltDB store endpoint (bolt://<path>) (default: bolt:///etc/phenix/store.bdb as root, bolt://$HOME/.phenix.bdb otherwise)
      --unix-socket string                  phēnix unix socket to listen on (ui subcommand) or connect to (default "/tmp/phenix.sock")
      --use-gre-mesh                        use GRE tunnels between mesh nodes for VLAN trunking
```

### Commands

- [phenix admin](https://phenix.sceptre.dev/latest/cli/admin/index.md) - Administration of users, roles and API tokens
- [phenix completion](https://phenix.sceptre.dev/latest/cli/completion/index.md) - Generate completion script
- [phenix config](https://phenix.sceptre.dev/latest/cli/config/index.md) - Configuration file management
- [phenix disk](https://phenix.sceptre.dev/latest/cli/disk/index.md) - Disk image file management
- [phenix doctor](https://phenix.sceptre.dev/latest/cli/doctor/index.md) - Check the phenix configuration without a running server
- [phenix experiment](https://phenix.sceptre.dev/latest/cli/experiment/index.md) - Experiment management
- [phenix healthcheck](https://phenix.sceptre.dev/latest/cli/healthcheck/index.md) - Check the health of the phenix UI server
- [phenix host](https://phenix.sceptre.dev/latest/cli/host/index.md) - Cluster host management
- [phenix image](https://phenix.sceptre.dev/latest/cli/image/index.md) - Virtual disk image management
- [phenix job](https://phenix.sceptre.dev/latest/cli/job/index.md) - Background job management
- [phenix logs](https://phenix.sceptre.dev/latest/cli/logs/index.md) - Show the log entries of the phenix server
- [phenix mm](https://phenix.sceptre.dev/latest/cli/mm/index.md) - Send commands, or attach, to minimega
- [phenix settings](https://phenix.sceptre.dev/latest/cli/settings/index.md) - View, list, or edit phenix system settings
- [phenix topology](https://phenix.sceptre.dev/latest/cli/topology/index.md) - Show what phenix derives from a stored topology
- [phenix ui](https://phenix.sceptre.dev/latest/cli/ui/index.md) - Run the phenix UI
- [phenix util](https://phenix.sceptre.dev/latest/cli/util/index.md) - Utility commands
- [phenix version](https://phenix.sceptre.dev/latest/cli/version/index.md) - Print version information
- [phenix vlan](https://phenix.sceptre.dev/latest/cli/vlan/index.md) - Used to manage VLANs
- [phenix vm](https://phenix.sceptre.dev/latest/cli/vm/index.md) - Virtual machine management
- [phenix workflow](https://phenix.sceptre.dev/latest/cli/workflow/index.md) - Workflow management
