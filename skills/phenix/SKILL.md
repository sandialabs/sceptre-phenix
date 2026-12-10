---
name: phenix
description: 'Operates phēnix (phenix), the CLI and web API that builds and runs cyber experiments and cyber ranges on minimega. Use when writing or debugging Topology, Scenario, or Experiment configs, when creating, starting, or troubleshooting an experiment or its VMs, when deploying a topology directory with `phenix workflow apply`, when calling the phenix REST API, when writing a `phenix-app-<name>` user app, or when running any `phenix` subcommand. Also use when the user mentions phenix, phēnix, or SCEPTRE.'
license: GPL-3.0-only
---

# phenix

phenix (phēnix in its documentation) defines, deploys, and manages cyber
experiments on minimega. One binary is the CLI and, as `phenix ui`, the server
of the web UI and the REST API.

This skill holds the model and the traps. The detail is in three places:

- `phenix <command> --help` is the authority for commands and flags.
- The user documentation is at `https://phenix.sceptre.dev/latest/<page>/`. In
  a phenix checkout, the same page is `docs/content/<page>.md`.
- A running server has the API reference at `/docs/` and the OpenAPI document
  at `/docs/openapi.yml`.

## Run commands

In the usual deployment, phenix runs in a container named `phenix`, beside a
`minimega` container:

```bash
docker exec phenix phenix experiment list      # no -it in a script
docker exec phenix phenix doctor               # check the setup; needs no server
docker exec phenix phenix healthcheck --ready  # are the server, minimega, and store ready?
```

A path in a command is a path inside the container. `/phenix` is the directory
that the container shares with the host and with minimega.

When something fails, run `phenix doctor` first. Then look up the message in
[references/troubleshooting.md](references/troubleshooting.md).

## Model

Everything is a config with `apiVersion`, `kind`, `metadata.name`, and `spec`.
Commands name a config as `<kind>/<name>`, such as `topology/foo`.

| Kind | `apiVersion` | Holds |
|---|---|---|
| `Topology` | `phenix.sandia.gov/v1` | Nodes (VMs, routers, external hosts) with their hardware, disk images, interfaces, VLAN aliases, and file injections |
| `Scenario` | `phenix.sandia.gov/v2` | Apps to run on a topology. `metadata.annotations.topology` names each topology that the scenario works with, separated by commas |
| `Experiment` | `phenix.sandia.gov/v1` | A copy of one topology and one optional scenario, with VLAN and schedule state. `phenix experiment create` writes it |
| `Image` | `phenix.sandia.gov/v1` | A disk image build (see the `phenix-image` skill) |
| `User`, `Role` | `phenix.sandia.gov/v1` | Accounts and permissions |

- A config with another `apiVersion` for its kind does not load.
- [examples/topology.yaml](examples/topology.yaml) and
  [examples/scenario.yaml](examples/scenario.yaml) are complete configs to
  copy. The fields are in `https://phenix.sceptre.dev/latest/configuration/`
  and `https://phenix.sceptre.dev/latest/schema/`.
- An experiment holds its own copy of the topology and the scenario. A later
  change to the stored topology or scenario does not change the experiment.
- The default apps `ntp`, `serial`, `startup`, and `vrouter` run for every
  experiment. A scenario lists every other app.

## Workflow

```bash
phenix config create topology.yaml scenario.yaml  # validate and store
phenix experiment create my-exp -t my-topology -s my-scenario
phenix experiment schedule my-exp round-robin     # assign VMs to cluster hosts
phenix experiment start my-exp                    # add --dry-run to see the minimega commands
phenix vm info my-exp
phenix experiment stop my-exp
phenix experiment delete my-exp
```

`phenix workflow apply <DIR|NAME>` does this for a topology directory
(`phenix-injects/`, `phenix-configs/`, and `phenix.yml`) through the running
`phenix ui` on the same host. `-n` is a dry run. `-e NAME=value` and
`--env-file` give values to the `${NAME}` placeholders, and `phenix workflow
render` prints the result. Read `https://phenix.sceptre.dev/latest/workflow/`
before the first use.

## Gotchas

- **`experiment create -t` and `-s` take a config name or a file.** A value
  with a file extension is a file: phenix validates and stores it, then uses
  it. A value with no extension is the name of a stored config.
- **A scenario works only with the topologies that it names.** `experiment
  create` refuses a scenario whose `topology` annotation, a comma list of
  topology names, does not include the topology.
- **`general.vm_type` is `kvm` when not set**, not `container`.
- **Another `--store.endpoint` is another world.** Commands then print `There
  are no configurations available` or `no experiments available`, not a
  connection error.
- **Do not delete `config.yaml` while phenix runs.** The server then stops
  reloading settings until it restarts. `phenix settings unset --all` also
  deletes the file. On a running server, remove each setting with
  `phenix settings unset <key>`.
- **A flag or a `PHENIX_*` environment variable wins over the config file.**
  A `phenix settings set` then seems to do nothing. `phenix doctor` warns
  about each such variable.
- **phenix reads `config.*` and `users.*` from the current directory first.**
  Run `phenix workflow apply ./site` from outside a topology directory that
  you did not write, not `phenix workflow apply .` inside it.
- **In Docker, `workflow apply` runs inside the container.** Keep the
  topology directory under `/phenix`, and give its absolute path or its name
  (by default, phenix looks up a name in `/phenix/topologies`). The shell
  variables of the host do not reach `docker exec`: give the variables with
  `-e NAME=value` or an env file.
- **`workflow apply` prints its plan and result as log lines.** With
  `log.level` above `info`, or `log.console` set to a file, use the exit
  status.
- **`phenix experiment trigger` takes the experiment first:**
  `phenix experiment trigger <exp> <stage> [app ...]`.
- **`-o` is the output format; `-O/--output-file` is the file.** A command
  that writes binary data refuses a terminal: give `-O` or redirect.
- **`runPeriodically` runs only after a start through the server (the web UI,
  the API, or `phenix workflow apply`), or from
  `phenix experiment start --honor-run-periodically`.** The server runs those
  apps in an `experiments.periodic` job. Stop the job with `phenix job cancel`
  or `phenix experiment trigger <exp> --cancel`.
- **`phenix config edit` needs `--force` for the Experiment config of a
  running experiment.**

## References

| Read | When |
|---|---|
| [references/cli.md](references/cli.md) | Before you script the CLI: how flags, environment variables, and settings relate, `-o` formats and exit codes, `--dry-run`, the commands that need the running server, VM selection with `--label`, and `phenix doctor` in a script |
| [references/web-api.md](references/web-api.md) | Before you call the REST API: when to use it, how to log in, how to find a route, and its traps |
| [references/apps.md](references/apps.md) | To choose or configure scenario apps (`runPeriodically`, `fromScenario`), or to write and test a `phenix-app-<name>` user app |
| [references/annotations.md](references/annotations.md) | To set a node annotation that the default apps read, or when one seems to be ignored |
| [references/troubleshooting.md](references/troubleshooting.md) | When a command or the API returns an error message |
| The `phenix-image` skill | To build or change a disk image with `phenix image` |

Documentation pages by topic, each at `https://phenix.sceptre.dev/latest/<page>/`:
`configuration` (config fields), `experiments`, `vms`, `disks`, `vlans`,
`packet-captures`, `workflow`, `apps`, `scorch`, `state-of-health`, `settings`,
`user-administration`, `jobs`, `doctor`, `troubleshooting`, and `cli/<command>`.
