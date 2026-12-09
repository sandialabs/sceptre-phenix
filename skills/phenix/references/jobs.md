# phenix Background Jobs

`phenix ui` runs long operations as background jobs: the request that starts
one answers `202 Accepted` with the job and `Location: /api/v1/jobs/{id}`
(under `--base-path`, if set), and the job runs on in the server. Jobs live in
the server's memory; a restart loses them. See [`cli.md`](cli.md) for shutdown
behavior.
User docs: `docs/content/jobs.md`.
Code: `src/go/api/job` (registry), `src/go/web/jobs.go` (routes).

## Model

- `status`: `queued` -> `running` -> `succeeded` | `partial` (some items
  succeeded) | `failed` (none did, or the job failed; see `error`) |
  `canceled`.
- `items[]`: `{name, status, error, retryable, result}`, status `pending`,
  `running`, `succeeded`, `failed`, `skipped` (e.g. `you do not have
  permission`) or `canceled`. `retryable` marks failures worth retrying later:
  a held VM/experiment lock (`... is locked with status ...`), a timeout.
- `progress`: `{done, total, bytes, bytesTotal}`; `artifact`: `{name, size,
  incomplete}` for a file to download.
- `revision` increases on every change; keep the highest.
- Limits: 4 running jobs per user, 16 in all, the rest `queued` FIFO; at
  most 32 queued per user and 256 in all, beyond which starting a job that
  would queue answers `429` with `Retry-After`. A
  finished job is kept 1 h, at most 200; `DELETE` dismisses it at once.

## Routes

| Route | Answers |
|---|---|
| `GET /jobs?experiment=&kind=&active=true` | `{"jobs": [...]}`, newest first, without item `result`s; `400` for an unknown `kind` or an `active` other than a boolean |
| `GET /jobs/{id}` | the job, every item with its result |
| `POST /jobs/{id}/cancel` | `202` + job (`cancelRequested`); `409` finished or not cancelable |
| `DELETE /jobs/{id}` | `204`; `409` while queued or running |
| `GET/HEAD /jobs/{id}/artifact` | the file, resumable with `Range`; `404` when there is none; `403` (audited) for an archive once the role may not `get` its experiment's files |

The first three are also served on the unix socket (as `global-admin`), which
`phenix job list|get|cancel|wait` uses (see [`cli.md`](cli.md)); the CLI
cannot start jobs. Their `-o` takes `table`, `json` or `yaml`, and JSON and
YAML have the field names of the routes. `phenix job cancel --dry-run` gets
the job and requests nothing.
Websocket (`/ws`) messages: `{"resource": {"type": "job", "name": <id>,
"action": "update"|"remove"}, "result": <job>}`, throttled to 4/s per job
while running, without item `result`s and with at most 500 items
(`itemsOmitted` counts the rest).

`POST .../vms/actions`, `POST .../files/archive` and `POST /disks/clone/jobs`
take `Idempotency-Key` (1 to 255 printable ASCII): a retry with the same key,
body and query, by the same user to the same path, replays the first `202`,
`Location` and body with `Idempotent-Replayed: true` and starts nothing; the
same key with another body or query is `422`, and one whose first request is
still being answered `409`. Only `202`s are kept, in memory, for 1 h, at most
1000 keys (`src/go/web/idempotency`).

## Kinds

| Kind | Started by | Items | Cancel |
|---|---|---|---|
| `vms.action` | `POST /experiments/{exp}/vms/actions` (`{"action", "vms"}`; each VM checked as its single-VM route: `vms/start`, `vms/stop` (pause), `vms/restart`, `vms/shutdown`, `vms/reset` (resetDisk) `update`, or `vms` `delete` (kill); 403 if none allowed) | the VMs; `result` is the VM | stops dispatching; the 4 VMs in progress finish, except those whose minimega commands still wait for the shared connection, which are withdrawn unsent and end `canceled`. Forbidden VMs `skipped`, locked VMs `failed` + `retryable` |
| `files.archive` | `POST /experiments/{name}/files/archive` (`{"paths"}`; checks and limits as `/files/download`; `experiments/files` `get`) | the files | stops at once; no archive. Artifact `<exp>-files.zip`, or `<exp>-files-incomplete.zip` (`artifact.incomplete`, job `partial`) with `MISSING.txt` listing files left out. A file that grows after the request is archived as its first planned bytes (an item that succeeds, audited as archived) and listed in `MISSING.txt` as changed while archiving; the archive is still `-files-incomplete.zip`. Logs `archived file` when built and `downloaded file` on the artifact's first GET |
| `disk.clone` | `POST /disks/clone/jobs?disk=&new=` (checks as `/disks/clone`; `disks` `create` on the new name and `get` on the source) | the new image's file name | stops at once; the hidden `.<new>.partial-<hex>` copy is removed (and swept on startup) |
| `experiments.start` | `POST /experiments/all/start` (optional start options body; each stopped experiment the role may start, `403` if none) | the experiments, sorted by name and started at the same time; an item's `result` tells what its start reported, and a failed start does not stop the others | not cancelable (`409`): all its starts begin at once; a running experiment is skipped |
| `experiments.stop` | `POST /experiments/all/stop?force=&keepInjectionSnapshots=` (each running experiment the role may stop, `403` if none) | the experiments, sorted by name and stopped at the same time; an item's `result` holds the warnings of its stop, and a failed stop does not stop the others | not cancelable (`409`): all its stops begin at once; an experiment that does not run is skipped |
| `experiments.restart` | `POST /experiments/all/restart` (optional restart options body; each running experiment the role may stop and start, `403` if none) | the experiments, sorted by name and restarted at the same time; an item's `result` holds the warnings of its restart and its `periodicJob`, and a failed restart does not stop the others | not cancelable (`409`): all its restarts begin at once; an experiment that does not run is skipped |
| `experiments.trigger` | `POST /experiments/all/trigger?stage=&apps=` (each experiment the role may trigger, `403` if none) | the experiments; one without the apps, or where the stage does not apply, is skipped | stops the apps that run, and the job before its next experiment |
| `experiments.periodic` | every start through `phenix ui` that is not a dry run, when the scenario has a `runPeriodically` app or the body has `honorRunPeriodically: true`; `false` starts none | none; runs the apps' `running` stage on their schedule | ends the scheduled runs; also ends when the experiment stops, on `DELETE /experiments/{name}/trigger` without `apps`, or when a later start replaces it (one per experiment). Does not count against the running-job limits |

## RBAC

A job belongs to the user who started it. Other users need resource `jobs`
with `list`/`get`/`update`/`delete` (see / download, cancel, dismiss) on the
job's experiment as resource name; a job of no experiment (disk clone) needs
resource `jobs/global` with the same verbs instead, which no `jobs` resource
name reaches, not even `*`. The `experiments.start`, `experiments.stop`,
`experiments.restart` and `experiments.trigger` jobs of `all` also have no
experiment. Everyone else gets `404`. Experiment Admin has
`jobs` on its experiments (added to stored roles on startup); Global Admin
matches both through `*` and `*/*`.
Starting a job needs only the operation's own permission.
