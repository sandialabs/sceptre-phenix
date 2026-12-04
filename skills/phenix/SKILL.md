---
name: phenix
description: 'Guide for the phenix CLI and REST/web API used to build and run cyber ranges and experiments on minimega: Topology, Scenario, and Experiment configs, topology directories deployed with `phenix workflow apply`, disk images, SCORCH, writing phenix-app-<name> user apps, and API auth (X-Phenix-Auth-Token, 401s). This skill should be used when working with phenix, phēnix, SCEPTRE, cyber ranges or cyber experimentation, minimega VMs managed by phenix, or any `phenix` subcommand (config, experiment, vm, image, vlan, disk, host, logs, admin, mm, settings, ui, util, workflow, job).'
license: GPL-3.0-only
---

# phenix CLI and Web API

phēnix (`phenix`) is a Go/Cobra CLI (and matching REST API) for defining, deploying,
and managing emulated cyber experiments/ranges on top of minimega. It composes
three config resources — **Topology**, **Scenario**, **Experiment** — plus
supporting resources — **Image**, **User**, **Role** — all stored as
versioned YAML/JSON "configs" (`apiVersion`/`kind`/`metadata`/`spec`, Kubernetes-style).

Detailed references and examples, loaded only when needed:

| Need | Reference |
|---|---|
| Global flags, what each subcommand is for, and where the generated flag reference lives | [`references/cli.md`](references/cli.md) |
| REST auth modes, route gotchas, and where the route reference (`openapi.yml`) lives | [`references/web-api.md`](references/web-api.md) |
| Background jobs (bulk VM actions, file archives, disk clones): statuses, routes, RBAC, `phenix job` | [`references/jobs.md`](references/jobs.md) |
| Experiment captures (one merged capture of all hosts, no minimega version check): routes, mirror budget, `phenix experiment capture` | [`references/web-api.md`](references/web-api.md#experiment-captures), [`references/cli.md`](references/cli.md) |
| `runPeriodically`, `fromScenario`, app catalog | [`references/scenario.md`](references/scenario.md) |
| Node annotations read by the default apps | [`references/annotations.md`](references/annotations.md) |
| App environment variables | [`references/app-environment.md`](references/app-environment.md) |
| Deploying a topology directory with `phenix workflow apply`: layout, steps, workflow config, endpoints, gotchas, troubleshooting | [`references/workflow.md`](references/workflow.md) |
| Copyable Topology and Scenario configs | [`examples/topology.yaml`](examples/topology.yaml), [`examples/scenario.yaml`](examples/scenario.yaml) |
| Image build scripts, overlays, vmdb2 troubleshooting | sibling [`phenix-image`](../phenix-image/SKILL.md) skill |

## Core Concepts

### Config resource shape

Every phenix config (topology, scenario, experiment, image, user, role) is:

```yaml
apiVersion: phenix.sandia.gov/v1   # v2 for Scenario; no other version loads or validates
kind: Topology                     # Topology | Scenario | Experiment | Image | User | Role
metadata:
  name: my-topology
spec:
  ...
```

Configs are referenced everywhere as `<kind>/<name>` (lowercase kind), e.g.
`topology/foo`, `scenario/bar`, `experiment/foobar`.

### Topology

Defines the static network: a list of `nodes` (VMs, routers, firewalls, or
external/physical nodes) and their hardware, network interfaces, and boot
behavior. Key node fields (see [`examples/topology.yaml`](examples/topology.yaml)
for a complete, copyable two-node topology):

- `type`: `VirtualMachine | Firewall | Router | Switch`
- `general.hostname`, `general.vm_type` (`kvm` or `container`, default `kvm`),
  `general.do_not_boot`, `general.snapshot`
- `hardware.os_type`: `linux | windows | centos | rhel | minirouter | vyatta | vyos | other`
- `hardware.vcpus`, `hardware.memory`, `hardware.drives[].image` (disk image name/path)
- `network.interfaces[]`: `name`, `vlan`, `type: ethernet`, `proto: static|dhcp|manual`
  (router/firewall interfaces also accept `ospf`), `address`, `mask`, `gateway`, `bridge`
- `network.rulesets[]`: firewall rules with `action: accept|drop|reject`
- `injections[]` / `deletions[]`: files to inject into or remove from the disk image before boot;
  on `windows` nodes paths match regardless of case
- `delay`: boot delay (timer, user-ack, or C2/miniccc-based); a restarted
  `phenix ui` resumes pending timer and C2 starts, or marks the experiment's
  `status.interrupted` when it cannot
- `annotations`: free-form hints for apps; the ones the default apps read are in
  [`references/annotations.md`](references/annotations.md)
- An `external` node represents a physical/non-minimega host in the topology (not scheduled/booted).
- `includeTopologies`: a top-level (spec-level, not per-node) list of other topology
  configs to merge into this one — entries can be a stored config name or a file path
  (e.g. `includeTopologies: ["/phenix/topologies/foo.yml", "bar-from-store"]`). Useful
  for sharing common node blocks (e.g. a standard firewall/router) across topologies.

For the full topology field-by-field reference (defaults, required values, delay
start, NAT, external node schema, hostname constraints), pull in
[Sceptre Phenix Topology Configuration](https://phenix.sceptre.dev/latest/configuration/#topology)
as needed rather than relying on the summary above.

### Scenario

Assigns **apps** to run against hosts in a topology, without hardcoding the
topology itself — the same scenario can be reused across topologies. Structure
(see [`examples/scenario.yaml`](examples/scenario.yaml) for a complete one):

```yaml
apiVersion: phenix.sandia.gov/v2
kind: Scenario
metadata:
  name: my-scenario
spec:
  apps:
    - name: my-app          # built-in or user app name
      assetDir: /path        # optional dir of app-specific assets
      metadata: {...}         # app-wide config, app-defined schema
      hosts:                  # optional; omit if the app has no per-host config
        - hostname: node1
          metadata: {...}     # per-host app config
      runPeriodically: 30s    # optional; only honored by the UI/API or `start --honor-run-periodically`
      disabled: false
```

Built-in apps `ntp`, `serial`, `startup`, and `vrouter` always run; every
other app is listed explicitly in `apps` (`phenix experiment apps` shows what
is available). `runPeriodically` semantics, `fromScenario` inheritance, and
the optional app catalog are in [`references/scenario.md`](references/scenario.md).

### Experiment

Combines a Topology + (optional) Scenario into a runnable, stateful
experiment. `phenix experiment create` copies the referenced topology and
scenario specs into the experiment config, so later edits to the stored
topology/scenario do not affect an existing experiment. Spec fields, with the
`experiment create` flag or command that sets each:

```yaml
apiVersion: phenix.sandia.gov/v1
kind: Experiment
metadata:
  name: my-exp
spec:
  experimentName: my-exp
  baseDir: /phenix/experiments/my-exp   # -d/--base-dir; experiment working directory (REST: inside <base-dir.phenix>/experiments)
  defaultBridge: phenix                 # -b/--default-bridge; minimega bridge name
  topology: {...}                       # -t; embedded copy of the Topology spec
  scenario: {...}                       # -s; embedded copy of the Scenario spec
  vlans:
    aliases: {EXP-1: 101}               # phenix vlan alias
    min: 100                            # --vlan-min / phenix vlan range
    max: 200                            # --vlan-max
  schedules: {server-00: compute-01}    # phenix experiment schedule <exp> <algorithm>
  deployMode: all                       # inherited from --deploy-mode / config.yaml
  useGREMesh: false                     # inherited from --use-gre-mesh
```

Lifecycle: `create` → `schedule` (assign VMs to cluster hosts) → `start`
(deploy VMs via minimega) → `stop` → `restart`/`reconfigure` → `delete`.
An experiment also tracks runtime `status` (start time, per-VM schedule,
per-app state, allocated VLANs) once started. The same fields are editable
through `PATCH /api/v1/experiments/{name}` on a stopped experiment.

## CLI Overview

Command groups: `config` (stored configs), `experiment` (lifecycle, files,
netflow, state of health, captures), `vm`
(running VMs), `image` (vmdb2 disk images), `disk` (disk image files),
`vlan` (per-experiment VLAN
aliases/ranges, and the merged cluster view, blacklist and release),
`workflow` (topology directory deployment), `job` (background jobs), `host`
(cluster nodes), `logs` (server log), `admin` (users, roles, API tokens),
`doctor` (offline configuration checks), `healthcheck`
(the server's liveness and readiness), plus `mm`, `settings`, `ui`, `util`,
`completion`, and `version`. Every subcommand
accepts the persistent flags described in
[`references/cli.md`](references/cli.md), which also has the shared rules for
`-o` output formats, `--dry-run` and `-O/--output-file`, and links the
generated CLI reference that lists every command's flags.

A topology and scenario go from YAML to running VMs like this:

```bash
phenix config create topology.yaml scenario.yaml   # validates against the schema
phenix experiment create my-exp -t my-topology -s my-scenario
phenix experiment schedule my-exp round-robin      # assign VMs to cluster hosts
phenix experiment start my-exp                     # deploy via minimega
phenix vm info my-exp                              # verify VMs booted
phenix experiment trigger my-exp running           # re-fire a lifecycle stage on demand
phenix experiment stop my-exp
```

`phenix workflow apply <DIR|NAME>` deploys a topology directory through the
running `phenix ui`: it stages `phenix-injects/`, upserts the configs in
`phenix-configs/`, and applies the `phenix.yml` workflow config; `-n` is a dry
run that changes nothing. `-e`, `--env-file` and `<DIR>/.env` set the
variables for the `${NAME}` placeholders, and `phenix workflow render` prints
the result. See [`references/workflow.md`](references/workflow.md).

## Running phenix

**Docker (typical deployment):** phenix runs as the `phenix` container
alongside a `minimega` container (`docker/docker-compose.yml`). The `phenix ui`
process inside it is both the CLI binary and the web server, so CLI commands
are run with `docker exec` rather than a host-installed binary:

```bash
docker exec phenix phenix experiment list   # no -it for scripted/agentic use
docker exec phenix phenix healthcheck --ready  # is minimega, the store and disk OK?
docker exec phenix phenix doctor  # no server needed: versions/env header, each setting's source, config/env/settings/path checks (incl. which config file is read and written, store file format and owner), phenix ui startup checks (auth, tls, socket), a running phenix ui's version and modes (client only), minimega and its args (files dir, base, mesh), host tools (qemu-img, vmdb2, filebeat, apps, disk), optional features and the minimega log path, summary with hints; --report for bug reports (host names, addresses, users and secrets replaced with tokens); -p shows only warn/fail rows
```

For interactive human use, `make install-wrapper` installs
`scripts/phenix-wrapper.sh` as `/usr/local/bin/phenix` so shell completion and
TTY allocation work. See `README.md` ("Running with Docker").

**Local binary (development):** `make build` produces `bin/phenix`, which
also serves the API reference at `/docs/`; run any subcommand from it,
typically against a local `bolt://` store and a local `minimega`. See
`README.md` ("Local Development") for prerequisites and `make help` for
targets.

## Querying the Web API

`phenix ui` serves the web UI and REST API on one port, `0.0.0.0:3000` by
default, with every route under `/api/v1`. Auth is off unless
`--jwt-signing-key` is set (it is empty by default and in the bundled compose
file), in which case the server serves every request as `global-admin` and
plain `curl http://localhost:3000/api/v1/experiments` works. When a key is
set, log in and send the JWT in the custom `X-Phenix-Auth-Token` header as
`Bearer <jwt>`:

```bash
TOKEN=$(curl -s -u admin:password http://localhost:3000/api/v1/login | jq -r .token)
curl -H "X-Phenix-Auth-Token: Bearer $TOKEN" http://localhost:3000/api/v1/experiments
```

[`references/web-api.md`](references/web-api.md) points to the route reference
(`src/go/web/public/docs/openapi.yml`) and has the
`?token=` query-parameter alternative, proxy/dev auth modes, config revisions
(`ETag`/`If-Match`), the `X-Phenix-Seq` ordering and freshness headers, and
the JSON VNC session (`GET .../vms/{name}/vnc`) that the web UI's console uses.

## Gotchas

- **`phenix experiment create -t/-s` accept a stored config name or a file path.** When the
  value is a path (has a file extension), phenix runs `config create` with validation
  first, then uses the resulting config name — so a typo'd path silently becomes
  "config not found" further down the pipeline.
- **`vm_type` default is `kvm`, not `container`** — do not assume container semantics
  unless the topology explicitly sets `general.vm_type: container`.
- **Store endpoint changes the whole world.** `--store.endpoint` (a `bolt://` path) determines
  which configs/experiments are visible — commands against the wrong endpoint will report
  "no configs found" rather than an obvious connection error.
- **Deleting `config.yaml` while phenix is running breaks the file watcher** (hot-reload of
  `log.*`, `ui.logs.level`, `ui.users`, `experiment.disk-check` and `minimega.read-connections` stops working). `phenix settings unset <key>` rewrites the
  file in place and leaves the watcher intact; `phenix settings unset --all` deletes the
  file outright, so it has the same effect as removing it by hand and any running phenix
  process needs a restart afterwards.
- **Scenario `apiVersion` differs from Topology/Experiment** — Scenario currently uses
  `phenix.sandia.gov/v2` while Topology/Image typically use `v1`; mixing them up in a
  hand-written config causes schema validation failures.
- **`phenix config edit` on a running experiment's config requires `--force`** — edits are
  normally blocked once an experiment exists to avoid drift between the stored config and
  the deployed state.
- **`phenix experiment trigger` takes the experiment first** — use
  `phenix experiment trigger <exp> <lifecycle> [app ...]`. The old order
  (`trigger <lifecycle> <exp>`) and `trigger-running` are deprecated and warn
  on stderr.
- **Files go to `-O/--output-file`, not `-o`.** On `vm capture stream`,
  `vm screenshot`, `logs download`, `experiment files get|archive` and
  `experiment netflow download`, `-o` is not a file path. Binary data is
  refused on a terminal stdout, so give `-O` or redirect. `vm screenshot`
  is the exception: it then makes `<vm>-<UTC time>.png` in the current folder.
- **A start from the web UI or REST API runs the scenario's `runPeriodically`
  apps in an `experiments.periodic` job** that `phenix job list` shows. Cancel
  it with `phenix job cancel` or `phenix experiment trigger <exp> --cancel`.
- **phenix reads its settings files from the current directory first.** A
  `config.*` (`config.json`, `config.toml`, `config.yaml`, `config.yml` or
  another extension the settings library reads) or a `users.*` in a topology
  directory you did not write can change the settings of the run, such as
  `unix-socket` or `base-dir.topologies`. Run `phenix workflow apply <DIR>`
  from outside such a directory (`phenix workflow apply ./site`, not
  `phenix workflow apply .` inside it).

The other gotchas of `phenix workflow apply` are in
[`references/workflow.md`](references/workflow.md#gotchas).

## Troubleshooting

| Symptom | Likely cause / fix |
|---|---|
| `expects the configuration kind to be one of [...]` | Kind in `<kind>/<name>` is misspelled or unsupported. Kinds are case-insensitive but must be one of `topology, scenario, experiment, image, user, role` (plus `all` where supported). |
| `Unable to create configuration from <path>` | File isn't valid YAML/JSON, fails schema validation, or path doesn't exist. Schema failures are followed by explained lines naming the item, its hostname or name, and the line. Try `--skip-validation` to isolate schema vs. parse errors. |
| Experiment `create` succeeds but `start` fails to boot VMs | Re-run with `phenix experiment start --dry-run <exp>` to see what would be sent to minimega, check `phenix vm info <exp>` and minimega directly via `phenix mm <cmd>`, and verify the disk images referenced in the topology exist (`phenix image list` for image configs, `GET /api/v1/disks` for disk files present on the headnode). |
| `unable to start the <exp> experiment: qemu cannot open N disks on M VMs` | A VM disk image, a file in its qcow2 backing chain, or its CD-ROM image (`advanced.cdrom`) is missing on the head node, the chain loops, or qemu cannot open an image of the chain (old AES or LUKS encryption, an unknown qcow2 version or feature bit, a corrupt mark on an image a `snapshot: false` VM writes). phenix checks this before minimega launches anything, so the experiment stays stopped (a restart refuses before it stops). Restore the file the error names, point the image at a copy of it (`Rebase` with `Change reference only` on the Disks page, or minimega `disk set-backing`; a normal rebase must read the missing file and fails), or change the topology; for a file only on compute nodes, set `experiment.disk-check: warn` (`off` skips the check). REST answers 400 with code `broken_disks` and `details.disks`. A qcow version 1 image or a dirty qcow2 image only warns; qcow2 version 2 passes (`phenix doctor` `disk-formats` warns). Fixes per format: [Image Format Versions](https://phenix.sceptre.dev/latest/disks/#image-format-versions). See [Disk Check Before a Start](https://phenix.sceptre.dev/latest/experiments/#disk-check-before-a-start). |
| Web API calls return 401 | That server has a JWT signing key configured, so auth is on: send a current token as `X-Phenix-Auth-Token: Bearer <jwt>` (or `?token=`), not in `Authorization` — standard bearer-token tooling silently 401s. Re-login if the token expired. A server started without a signing key never returns 401. |
| `configuration not updated` after `phenix config edit` | No changes were saved in the editor — this is expected, not an error. |
| `phenix ui` exits at startup, serves HTTP despite a TLS setting, or lacks an initial user | Run `phenix doctor --skip minimega` with the same settings and user: the `auth`, `tls` and `socket` checks catch a half-set TLS pair, a malformed `ui.users` entry (skipped silently), a unitless `ui.jwt-lifetime`, a bad `dev\|<user>\|<role>` key, and a socket directory or `unix-socket-gid` phenix ui cannot use. |
| Settings changes via `phenix settings set` don't seem to apply | Command-line flags and `PHENIX_*` environment variables win over the config file; drop the flag or unset the variable (`phenix doctor` warns about each variable that overrides the file). |

Errors of `phenix workflow apply` and their fixes are in the troubleshooting
table of [`references/workflow.md`](references/workflow.md#troubleshooting).

## Writing phenix apps

A custom user app is an executable phenix shells out to. For phenix to find
it at all, it must meet three requirements (`src/go/app/doc.go`):

1. Be in `<base-dir.apps>/bin` (default `/phenix/apps/bin`, searched first,
   see [Adding Apps at Runtime](https://phenix.sceptre.dev/latest/apps/#adding-apps-at-runtime))
   or on the `PATH` of the process running phenix.
2. Be executable.
3. Be named `phenix-app-<name>`, where `<name>` is the app name used in the
   scenario's `apps[].name` field — a scenario app named `foo` resolves to the
   executable `phenix-app-foo`. A missing executable fails the stage with
   `external user app phenix-app-<name> does not exist in <base-dir.apps>/bin or in your path`.

Apps receive experiment JSON on stdin and one lifecycle argument, emit
experiment JSON on stdout and JSON logs on stderr, and exit 0 on success. A
non-zero exit fails the stage, except exit code 101, which reschedules the
experiment using the scheduler named on stdout and re-runs the app. Apps read
their configuration from the environment variables listed in
[`references/app-environment.md`](references/app-environment.md).

`phenix util app-json <exp>` prints the exact JSON a user app receives on stdin
for that experiment, which is the fastest way to test an app outside phenix:
`phenix util app-json my-exp | phenix-app-foo configure`. phenix runs the
program in `<base-dir.apps>/bin` first, then on `PATH`; to test a program that
is only in `<base-dir.apps>/bin`, give its full path. Over REST,
`GET /api/v1/experiments/{name}/apps/input` answers the same JSON (needs
`experiments` `get`, `configs` `get` on `Experiment/<exp>` and `vms` `list` on
each VM; `502` when minimega does not answer).
The `hosts` of a user app have no `diskusage`: phēnix does not measure the
disk usage for apps. Only a user scheduler gets `hosts[].diskusage`.
`phenix util scheduler-json <exp>` and
`phenix util scorch-json <exp> <component>` print the exact stdin of a user
scheduler and of a SCORCH user component (see
[`references/cli.md`](references/cli.md)). Over REST,
`GET /api/v1/experiments/{name}/schedule/input` and
`GET /api/v1/experiments/{name}/scorch/components/{cmp}/input` answer the
same JSON (see [`references/web-api.md`](references/web-api.md)). Runnable Go and
Python reference apps live in the repository's `examples/` directory
(`examples/go/main.go`, `examples/python/app.py`, with `examples/TUTORIAL.md`).

## Contributing

When changing this repository, read `AGENTS.md` at the repository root first;
its "Change Management" section sets branch, commit, and pull request
requirements (do not edit `CHANGELOG.md` — Releasaurus generates it from
Conventional Commits). Behavior changes must be reflected in this skill.
