# phenix CLI conventions

`phenix <command> --help` is the authority for commands and flags. The same
text is at `https://phenix.sceptre.dev/latest/cli/<command>/`, where
`<command>` is the first word after `phenix`, such as `vm`. This file holds
only what the help does not give. Here, the server is a running `phenix ui`.
For `phenix image`, read the `phenix-image` skill.

## Contents

- [Settings](#settings)
- [Output and errors](#output-and-errors)
- [Dry runs](#dry-runs)
- [Commands that need the server](#commands-that-need-the-server)
- [Stored configs as YAML](#stored-configs-as-yaml)
- [Facts from a topology](#facts-from-a-topology)
- [VM selection by label](#vm-selection-by-label)
- [`phenix doctor`](#phenix-doctor)

## Settings

- `phenix --help` lists the global flags. Every command accepts them.
- Each global flag is also a setting, and the flag name is the setting key:
  `--log.level` sets `log.level`.
- A `phenix ui` flag sets the setting `ui.<flag name>`: `--listen-endpoint`
  sets `ui.listen-endpoint`. `--unbundled` and `--log-requests` are flags only.
- The environment variable of a setting is `PHENIX_`, then the key in upper
  case with `_` in place of each `.` and `-`: `log.system.max-size` is
  `PHENIX_LOG_SYSTEM_MAX_SIZE`.
- phenix takes the value of a setting from the first of these that has one:
  the flag, the environment variable (unless it is empty), the config file
  (`config.yaml`, with `users.yaml` merged over it), the default.
- `https://phenix.sceptre.dev/latest/settings/` lists the settings, the
  directories of the config file, and what the server reads only at its start.

## Output and errors

- stdout holds only the output of a command. Log lines go to stderr, unless
  `log.console` names another place.
- `-o/--output` sets the format. Most commands that list or show things take
  `table` (the default), `json`, or `yaml`.
- These commands print `text` by default and also take `json` and `yaml`:
  `version`, `experiment apps|schedulers`, `experiment files checksum`,
  `experiment netflow status`, and `experiment scorch --status`.
- In the usual Docker deployment, the `phenix` container has
  `PHENIX_COLOR=on`, so table and text output has color codes, even in a pipe.
  In a script, give `-o json`, which never has color, or `--color off`.
- A command that fails prints `Error: <message>` on stderr and exits with 1.
  `config diff`, `job wait`, and `vm exec` have more exit codes, in their help.
- When the message ends with `(search error logs for <uuid>)`, the cause is
  the `ERR` log line with `uuid=<uuid>`, which the command prints first.

## Dry runs

- `--dry-run` does the reads and the checks of a real run, and changes
  nothing. It exits with 0 when the checks find no error.
- For each change, it prints one line on stdout: `would <action> <item>`, such
  as `would delete experiment my-exp`.
- `--dry-run` has another meaning on `experiment start|restart` (everything
  except the calls to minimega), `image build` (everything except the call to
  vmdb2), and `workflow apply -n` (checks through the server, changes nothing).

## Commands that need the server

Most commands work without the server. These commands call it on its unix
socket (`--unix-socket`, `/tmp/phenix.sock` by default), as the user
`global-admin`:

- `job`, `logs`, `experiment netflow`, and `vm forward`: each subcommand
- `admin user|role create|update|delete` and `admin token create`, except
  `admin user|role delete --dry-run`, which reads the store only
- `workflow apply|delete` and `experiment trigger --cancel`
- `experiment scorch --status|--cancel|--cleanup|--clear`

Without the server, they fail with
`phenix ui is not running (no socket at <path>), and <reason>`.
`workflow apply|delete` fails with `phenix server unreachable` instead. Start
the server, or give `--unix-socket` the socket of the server.

## Stored configs as YAML

- `phenix config get <kind>/<name>` prints YAML that loads back as the stored
  config. Each string keeps its exact text, such as one that starts with a
  line break or a tab. `phenix config edit` opens the same YAML.
- `config create|apply|diff` fill in each `${NAME}` placeholder of a file. In
  a file from `config get`, first change the text `${NAME}`, such as a shell
  variable in a script, to `$${NAME}`.

## Facts from a topology

Do not work these out from the nodes of a topology. Both commands read the
store, need no server, and take `-o json`:

- `phenix topology launchable-vm-names <topology>` lists the VMs that phenix
  launches. Use it to wait for exactly the VMs of an experiment.
- `phenix topology network-segments <topology>` groups the interfaces by
  bridge and VLAN. It uses the bridge `phenix` for an interface with no
  bridge, not the `defaultBridge` of an experiment.

## VM selection by label

- `vm info`, `pause`, `resume`, `restart`, `shutdown`, `kill`, `reset-disk`,
  `redeploy`, and `set` take `-l/--label <pattern>` in place of the VM name.
- A pattern matches the label keys of a VM, not the label values:
  `--label role` selects each VM that has a `role` label.
- The match ignores letter case, and a pattern can have the wildcards `*`,
  `?`, and `[...]`. Quote a pattern with a wildcard in a shell.
- The pattern `all` selects every VM of the experiment.
- Repeat the flag, or separate patterns with commas: a VM needs one match.
- With no match, the command fails: `no VMs matched label(s): <patterns>`.
- `vm info --host <name>` keeps only the VMs on that cluster host. When none
  is left, it fails with `no VMs matched host(s): <names>`.

## `phenix doctor`

- `phenix doctor -o json` prints the report as JSON, with `schemaVersion: 1`.
- With `-p`, `checks` in the JSON report holds only the checks that warn or
  fail, and `hiddenChecks` counts the others. The top-level `status` and the
  exit code still come from every check.
