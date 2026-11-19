# Workflow Reference

`phenix workflow apply` deploys a topology directory through the running
`phenix ui`: it stages the directory's injects, upserts its configs, and
applies its workflow config. This file holds the command, its workflow config,
its REST endpoints, gotchas, and troubleshooting. The
[skill body](../SKILL.md) covers the Topology, Scenario, and Experiment
configs it deploys, and the
[Workflow docs page](https://phenix.sceptre.dev/latest/workflow/) has the
validation error format and the curl walkthrough.

## `phenix workflow` — deploy a topology directory through the running server

```bash
phenix workflow apply helloworld                 # look helloworld up under base-dir.topologies; works from any directory
phenix workflow apply helloworld -n              # --dry-run: validate everything, log the server's plan, change nothing
phenix workflow apply helloworld -f              # --force: allow restarting the running experiment
phenix workflow apply helloworld --follow-inject-symlinks # follow symlinks in phenix-injects/ and copy as regular files
phenix workflow apply ./site -b lab-a -c alt.yml # -b, --branch-name or --name: branch name (default: the directory's name; give one, or the same value); --config: workflow config, relative to DIR unless absolute
phenix workflow apply helloworld -e MEMORY=4096 -e SITE # -e, --env: set a variable. NAME alone copies it from the shell
phenix workflow apply helloworld --env-file a.env --env-file b.env # read these env files, not helloworld/.env. b.env overrides a.env
phenix workflow render helloworld -b lab-a -e MEMORY=4096 # print the configs with the variables and the branch name filled in, with no server
phenix workflow delete helloworld [-n] [-f]      # delete the experiment mapped to branch name helloworld and <base-dir.injects>/helloworld; -n shows "would ..." lines, -f stops a running experiment
```

`phenix workflow apply --help` lists more examples. The argument is required;
use `apply .` for the current directory. An existing path is used as given;
otherwise a bare `NAME` resolves to `<base-dir.topologies>/NAME`.

```text
helloworld/
├── .env                # optional variables, NAME=value lines. --env-file replaces it
├── phenix.yml          # workflow config; another file name needs -c
├── phenix-configs/     # configs, one document per .json, .yaml or .yml file; other and hidden files are skipped
│   ├── topology.yml
│   └── scenario.yml
└── phenix-injects/     # copied to <base-dir.injects>/<name>, e.g. /phenix/injects/helloworld
    └── motd
```

Every part of the directory is optional, and a step whose input is missing is
skipped. A directory with none of them is an error. Every file in
`phenix-configs/` holds one YAML or JSON document.

`<name>` is the workflow branch name: the directory's name unless `-b` sets
it. It must match `^[A-Za-z0-9][A-Za-z0-9._-]*$`. The server expands
`${BRANCH_NAME}` placeholders (for example
`/phenix/injects/${BRANCH_NAME}/motd`) to it, and only `-b` sets it. The CLI
checks every other `${VAR}` placeholder, and the server fills it in (see
[Variables](#variables)). Configs
that hard-code the injects directory need `-b` set to the name they use.

The branch name is not the experiment name. The experiment name is
`auto.create` in the workflow config. With `auto.create: ${BRANCH_NAME}`,
`-b` also names the experiment, and each branch name is a separate
deployment. A fixed `auto.create` ignores `-b`. The server reads
`auto.create` only when no experiment is mapped to the branch, so neither
`-b` nor a changed `auto.create` renames an experiment that exists.

## Variables

`phenix workflow apply` and `phenix workflow render` fill in the `${NAME}`
and `${NAME:default}` placeholders of each file in `phenix-configs/` and of
the workflow config. They do not change `phenix-injects/`. apply only checks
the result: it sends each file as written with the variables, and the server
fills them in, also in each topology file that `includeTopologies` names by a
path. The value comes from the first source that has the variable:

1. `-e NAME=value`, or `-e NAME` to copy the value from the shell. The last
   value of a repeated name is used.
2. The env files of `--env-file`, a later file over an earlier file. A
   relative path starts at the working directory. Without `--env-file`, the
   file is `<DIR>/.env`, if it exists.
3. The shell, without the variables whose names start with `PHENIX_`. Name
   one with `-e NAME` to use it.

apply sends only the shell variables whose names are valid variable names,
and stops when the variables are larger than 1 MiB as JSON.

The `preflight` step checks every variable before anything changes:

- A placeholder with no value and no default is an error. `${NAME:}` is the
  optional form.
- A `-e` variable that no file uses is an error. With a workflow config, a
  variable that only an included topology file uses counts: apply checks
  this in `plan`, against the `variables` of the apply dry run. `render`
  reads no included file, so there the variable is an error.
- A value or a default with a line break is an error.
- `BRANCH_NAME` in `-e` or in an env file is an error: use `-b`.
- A default that starts with `-` or `?` gives a warning. phenix does not have
  the Docker Compose forms `${NAME:-default}` and `${NAME:?error}`.

`$${NAME}` keeps the literal text `${NAME}`. Replacement is on the text of
the file, comments included, before the YAML or JSON is read. An env file
has `NAME=value` lines, an optional `export` prefix, optional quotes around
the value, `#` comment lines, and no expansion. The log names each variable
and its source, and shows values only at `--log.level debug`.

`phenix config create`, `config apply`, `config diff` and
`experiment create` (for a `-t` or `-s` file) take `-e` and `--env-file`
with the same rules, but they read no default `.env`, and `BRANCH_NAME` is an
ordinary variable for them. Of the REST API, only the two workflow endpoints
take variables (see [REST endpoints](#rest-endpoints)).

The server fills in an included topology file leniently: a placeholder that no
variable sets gets the server environment value (with a warning), else its
default, else an empty string (with a warning). Each warning names the file,
the line and the variable; the server logs it and the CLI logs it in `plan`.
A warning is for one file, variable and kind, with the first line and the
count of the other lines (`line 3 (and 2 other lines)`); a request gets at
most 50 warnings, then one that says how many the server left out.

`phenix workflow render <DIR|NAME>` takes `-b`, `-c`, `-e` and `--env-file`.
It prints each config in upsert order and then the workflow config, each
after a `# <path>` line, with `---` between files. The text has the
variables and `${BRANCH_NAME}` filled in, as the server has it after an
apply. It does not contact the server or read included topology files. Its
output can hold secrets.

The names `phenix.yml`, `phenix-configs` and `phenix-injects` are reserved, in
any letter case. The branch name cannot be one of them, and no entry of
`phenix-injects/` may have one of them at its top level or directly inside one
of its top-level directories.

The command runs these steps, named in the `step` field of its log lines, and
nothing changes before `injects`:

1. **`preflight`.** The server must answer on `--unix-socket`, and every
   config and the workflow config must parse.
2. **`plan`.** The server dry-runs each config and then the workflow config,
   and the plan is logged. `-n` stops here with exit status 0. Without `-n`,
   a `restart` plan fails unless `-f` is given, and nothing has changed.
3. **`injects`.** `phenix-injects/` is copied to `<base-dir.injects>/<name>`,
   replacing the previous copy (`--follow-inject-symlinks` follows symlinks
   and copies targets as regular files or directories). The server's
   `base-dir.injects` is used unless `--base-dir.injects` is given on the
   command line. Staging needs write access there, so run the command as the
   user that runs `phenix ui`.
4. **`configs`.** Each config is created or updated, topologies first.
5. **`apply`.** The workflow config is applied, with the tags
   `method=workflow`, `dir`, `branch`, `workflow_date` and, in a git work
   tree, `commit` (with `-dirty` for uncommitted changes). They are stored in
   the experiment's `phenix.workflow/tags` annotation.

Output goes through the phenix logger; there are no prompts. The exit status
is 0 on success or after a dry run, and non-zero otherwise.

`phenix workflow delete <NAME>` takes a branch name, not a directory. It
deletes the mapped experiment through the server, then removes
`<base-dir.injects>/<NAME>` and its `.<NAME>.tmp-*` and `.<NAME>.old-*`
leftovers. It does not delete stored configs. A server refusal (409: a running
experiment without `-f`, or more than one mapped experiment) removes nothing.
No mapped experiment and no files is exit 0. See
[The `phenix workflow delete` Command](https://phenix.sceptre.dev/latest/workflow/#the-phenix-workflow-delete-command).

Workflow config (`phenix.yml`) reference. It is validated against the
`Workflow` schema in `src/go/types/version/schemas/v0.yaml`, served at
`GET /schemas/workflow/v0`: an unknown or misspelled key (keys are
case-sensitive), a value of the wrong type, or a missing `spec` is rejected
with 400. `metadata` is not used today; it is accepted so a workflow config
has the same top-level keys as every other phenix config, and so a later
version can add a name or annotations without a breaking change.

```yaml
apiVersion: phenix.sandia.gov/v0   # required
kind: Workflow                     # required
metadata: {}
spec:                              # required; {} applies every default
  auto:
    create: ${BRANCH_NAME}         # experiment to create when none is mapped to the branch; omit to never create
    update: true                   # default true: update the mapped experiment
    restart: true                  # default true: restart it if running; start it after a create or update
  topology: ${BRANCH_NAME}         # topology config; needed to create, else defaults to the experiment's
  scenario: ${BRANCH_NAME}         # scenario config (optional)
  vlans:
    EXP: 101                       # VLAN alias -> VLAN ID
  schedules:
    host-01: compute1              # VM hostname -> cluster host
  deployMode: all                  # all, no-headnode or only-headnode; omit for the server's deploy-mode
  useGREMesh: false
  vlanRange:
    min: 100                       # 0 leaves that end of the range unset
    max: 200
  defaultBridge: phenix            # at most 15 of a-z A-Z 0-9 _ @ . - (the Linux interface-name limit)
```

Experiments are mapped to a branch by their `phenix.workflow/branch`
annotation. What apply does:

| Mapped experiments | Condition | Action |
|---|---|---|
| 0 | `auto.create` not set | `none` |
| 0 | `auto.create` isn't a valid experiment name | 400 |
| 0 | `auto.create` names an existing experiment that isn't mapped | 409 |
| 0 | `auto.create` set, `auto.restart` true / false | `createAndStart` / `create` |
| 1 | `auto.update` false | `none` |
| 1 | running, `auto.restart` false | `none` |
| 1 | running, `auto.restart` true | `restart` (needs `-f` in the CLI) |
| 1 | stopped, `auto.restart` true / false | `updateAndStart` / `update` |
| more than 1 | any | 409 |

A start or restart of the apply also starts the experiment's
`experiments.periodic` [job](jobs.md) when its scenario has a
`runPeriodically` app.

Before anything changes, the server checks the workflow config, the plan, and
the topology and scenario it would use, including the topology's nodes. A
failure is a 400 (409 for a plan conflict) and a running experiment keeps
running. Validation errors are explained one per line, as
`<item> "<hostname|name>" (line N): <what> (at <sub-path>)`; HTTP errors carry
these lines in `metadata.validation` and the validator's text in
`metadata.validation-raw`.

## REST endpoints

Paths are relative to the `/api/v1` base path; [`web-api.md`](web-api.md) has
the auth modes and points to the full route reference.

| Route | Notes |
|---|---|
| `POST /workflow/configs/{branch}[?dryRun=true]` | Create or update a config; `${BRANCH_NAME}` expands to `{branch}`, and with a plain JSON or YAML body every other placeholder is kept as written. A config's `kind` and `metadata.name` can use no placeholder but `${BRANCH_NAME}` and the request variables. The dry run stores nothing and returns JSON `{action, kind, name, dryRun, pending, variables?, warnings?}`. |
| `POST /workflow/apply/{branch}[?dryRun=true][&pending=<ref>][&expect=<action>][&tag=key=value]` | Returns JSON `{action, experiment, reason, dryRun, warnings?, variables?}`; `warnings` holds the variable warnings, then, for a dry run of a plan that starts the experiment, the disk check problems of that start (`the start would fail: ...` for those that would refuse it), and the CLI logs each as a warning. `pending`, only on a dry run, is a config dry run's `pending` value, url-encoded, and names a config the caller stores before the real apply. A plan other than `expect` is a 409 that changes nothing. |
| `DELETE /workflow/apply/{branch}[?dryRun=true][&force=true][&injects=<abs dir>]` | Deletes the mapped experiment (stops it first with `force`), and returns JSON `{branch, dryRun, experiment, stopped, injectsDir, injectsUsedBy}`. The server does not touch the injects; the client removes `injectsDir` and its `.<branch>.tmp-*` and `.<branch>.old-*` leftovers unless `injectsUsedBy` (other experiments with an absolute inject `src` in one of them or holding one; after the delete, also a new experiment with the deleted name) is not empty. 409 for a running experiment without `force` (dry run too) or more than one mapped experiment. Needs `workflow` `delete`. |
| `GET /options` | Server-side CLI defaults, plus `base-dir.injects`, `workflow-dry-run`, `workflow-variables` and `workflow-delete`. |

Both workflow routes also take `multipart/form-data` with exactly one `config`
part (`Content-Type` `application/json` or `application/x-yaml`) and exactly
one `variables` part (a JSON object of strings, at most 1 MiB, no
`BRANCH_NAME`). The server fills in the variables before it reads the config;
a placeholder with no variable gets its default or stays as written with a
warning. `variables` in the answer lists the used names. An unused variable is
not an error; a used value or a default with a line break is a 400. A config
or an included topology file can be at most 5 MiB after the server fills in
the variables and the branch name, else the answer is a 400. An apply dry run
reads each topology file that the
workflow's topology includes, at any depth and for every plan, so it reports a
line break in an included file. The audit
records name the used variables in `phenix.workflow.variables`, never values.

## Gotchas

- **`phenix workflow apply` only talks to a server on the same host.** It uses
  the unix socket, and it copies injects straight into the server's
  `base-dir.injects`. Under Docker, run it with `docker exec phenix ...` and
  pass a path under `/phenix` or a bare `NAME` from `/phenix/topologies`; a
  relative path resolves inside the container.
- **Shell variables do not always reach the command.** `sudo` removes most of
  the caller's environment, and under `docker exec` the shell is that of the
  container. Use `-e NAME=value`, an env file, or `docker exec -e`. An env
  file overrides the shell. `-e NAME` makes the shell value win.
- **Under `docker exec` the `commit=` tag is left out.** The command runs as
  root on a clone that a host user owns, so git refuses the repository; the
  command warns and applies without the tag. Add the directory to git's
  `safe.directory` for that user to keep it.
- **`-n` can't find every error.** It checks only the schema of an
  `Experiment` config, and it doesn't merge the topologies that a not yet
  stored topology includes. The real run can then fail after the injects are
  staged and the configs upserted, but before any experiment has changed.
- **Don't add an `Experiment` config named like the workflow's `auto.create`
  to `phenix-configs/`.** The real apply then finds an experiment that isn't
  mapped to the branch and refuses with 409. Let `auto.create` create it.
- **`workflow:create` lets a caller probe the server's files.** An apply dry
  run can show whether a path exists on the server. Grant the permission only
  to trusted roles; the default policies give it to Global Admin only.
- **`phenix workflow delete` keeps an injects directory that another
  experiment injects from.** It warns and names the experiments. Only absolute
  `src` paths in topologies count; an app or a script that reads the
  directory is not found.
- **Output of `workflow apply` is log lines, not stdout.** With `log.level`
  above `info` or `log.console` set to a file, the plan and result aren't on
  the console; use the exit status. The "would ..." lines of
  `workflow delete -n` go to stdout, and `log.level` does not change them.
- **Do not run `phenix workflow apply` and `phenix workflow delete` for the
  same branch name at the same time.** The delete removes the injects
  directory and the staging copies that the apply is writing.
- **How the dry run sees configs that aren't stored yet.** Each config's dry
  run returns a `pending` ref (`<Kind>/<name>`, plus the references the config
  makes). The apply dry run sends those refs, and the server plans as if the
  configs were stored. `preflight` refuses a server that doesn't report
  `workflow-dry-run` in `GET /options`, because it would store the configs
  during the dry run.

## Troubleshooting

| Symptom | Likely cause / fix |
|---|---|
| `phenix workflow apply` refuses the server | The server doesn't report `workflow-dry-run` or `workflow-variables` in `GET /options`, or answered with an action the command doesn't know; use the same release for `phenix ui` and the CLI. |
| `does not support workflow delete; upgrade the phenix server` | The server doesn't report `workflow-delete` in `GET /options`. Use the same release for `phenix ui` and the CLI. |
| `409 Conflict ... use force (the -f flag)` from `phenix workflow delete` | The mapped experiment runs. Nothing was deleted; run it again with `-f`. |
| `injects kept: other experiments inject files from them` | Delete or change the experiments the warning names, then run `phenix workflow delete <NAME>` again. |
| `unable to restart experiment <exp>, which is still running` (code `broken_disks`) | The restart's start would fail on a missing disk image or backing file, or an image qemu cannot open, so the server refused before it stopped anything. Fix the file the error names, or set `experiment.disk-check: warn`. |
| `re-run with -f` | The plan would restart a running experiment. Nothing has changed; re-run with `-f` to allow it. |
| `variable problems; nothing was changed` | A placeholder has no value and no default, a value has a line break, or no file uses a `-e` variable. The error records before it name the variable, the file and the line. Set the variable with `-e` or an env file, write `${NAME:default}`, or write `$${NAME}` to keep the text. `phenix workflow render` shows the result without the server. |
| `invalid branch name` | The branch name, from `-b` or the directory's name, must match `^[A-Za-z0-9][A-Za-z0-9._-]*$`. |
| `phenix server unreachable` | Nothing answered on `--unix-socket`: `phenix ui` isn't running, listens on another socket, or didn't answer in time. In `configs` or `apply`, check the experiment. |
| `connect: permission denied; run phenix as the user that runs phenix ui` | Your user may not write to the socket. Run the command as the user that runs `phenix ui`, usually root (or through `docker exec` with Compose), or start `phenix ui` with `--unix-socket-gid` set to the ID of a group you are in. Nothing was sent. |
| `nothing to apply` | The directory has none of `phenix-injects/`, `phenix-configs/` or `phenix.yml`, or only a `phenix-configs/` without a config file; check the path or name. |
| `<file> and <file> both define <Kind>/<name>` | Two files in `phenix-configs/` name the same config once the server fills in their placeholders. Rename or remove one. Nothing was changed. |
| `already changed: ...; fix the cause and run the command again` | The run failed after it staged injects or upserted configs. Fix the cause and run the command again; it stages and upserts everything again. |
