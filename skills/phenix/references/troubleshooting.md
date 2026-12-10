# phenix troubleshooting

Run `phenix doctor` first: it checks the settings, the host, minimega, and the
stored configs, and gives a fix for each problem it finds. Then find the
message in the tables below. The user documentation has more cases, by
symptom, at <https://phenix.sceptre.dev/latest/troubleshooting/>.

## Contents

- [Configs and settings](#configs-and-settings)
- [Experiments](#experiments)
- [Web API](#web-api)
- [`phenix workflow apply`](#phenix-workflow-apply)

## Configs and settings

| Message or symptom | Cause and fix |
|---|---|
| `expects the configuration kind to be one of [...]` | The kind in `<kind>/<name>` is wrong. The kinds are `topology`, `scenario`, `experiment`, `image`, `user`, and `role`, and `all` where the command allows it. |
| `Unable to create configuration from <path>` | The file cannot be read, is not valid YAML or JSON, or fails the schema. For a schema failure, the lines that follow name the item and its line. `--skip-validation` separates a schema failure from a parse error. |
| `There are no configurations available`, or `no experiments available`, when some exist | The command uses another `store.endpoint` than the server. |
| `configuration not updated` after `phenix config edit` | The editor saved no change. This is not an error. |
| `phenix ui is not running (no socket at <path>), and ...` | The command needs the running server. Start `phenix ui`, or give the socket of the server with `--unix-socket`. |
| `phenix settings set` changes nothing | A flag or a `PHENIX_*` environment variable has the same setting and wins. Remove it. `phenix doctor` warns about each such variable. |
| `phenix ui` exits at startup, serves HTTP when TLS is set, or has no first user | Run `phenix doctor --skip minimega` as the same user with the same settings. Its `auth`, `tls`, and `socket` checks find a TLS pair that is half set, a bad `ui.users` entry, a `ui.jwt-lifetime` with no unit, a bad `dev\|<user>\|<role>` key, and a socket directory that the server cannot use. |

## Experiments

| Message or symptom | Cause and fix |
|---|---|
| `create` works, but `start` boots no VMs | Run `phenix experiment start --dry-run <exp>` to see the minimega commands. Check `phenix vm info <exp>`. Ask minimega directly with `phenix mm <command>`. Check that the disk images of the topology exist with `phenix disk list`. |
| `unable to start the <exp> experiment: qemu cannot open N disks on M VMs` | A disk image, a file in its backing chain, or a CD-ROM image is missing on the head node, or qemu cannot open it. phenix checks this before minimega launches anything, so the experiment stays stopped. Restore the file that the error names, or change the topology. For a file that is only on the compute nodes, set `experiment.disk-check: warn`. The REST API answers 400 with the code `broken_disks`. See <https://phenix.sceptre.dev/latest/experiments/#disk-check-before-a-start> and <https://phenix.sceptre.dev/latest/disks/#image-format-versions>. |
| `external user app phenix-app-<name> does not exist in your path` | The executable of a scenario app is not on the `PATH` of the phenix process. See [apps.md](apps.md#writing-a-user-app). |

## Web API

| Message or symptom | Cause and fix |
|---|---|
| Every call answers 403 | The request has no token. Send `X-Phenix-Auth-Token: Bearer <jwt>`. The server ignores the `Authorization` header. See [web-api.md](web-api.md). |
| 401 | The token is malformed, expired, or signed out. Log in again. |
| 500 `internal server error` | The cause is only in the server log: `phenix logs`. |

## `phenix workflow apply`

Nothing has changed after each of these, unless the message says
`already changed:` or `the phenix server may have received the request`.

| Message | Cause and fix |
|---|---|
| The command refuses the server | The server does not report `workflow-dry-run` or `workflow-variables` in `GET /options`. Use the same release for `phenix ui` and the CLI. |
| `phenix server unreachable` | Nothing answers on `--unix-socket`. `phenix ui` is not running, or it listens on another socket. |
| `connect: permission denied; run phenix as the user that runs phenix ui` | Your user cannot write to the socket. Run the command as the user that runs `phenix ui` (through `docker exec`, for Docker), or start `phenix ui` with `--unix-socket-gid` set to a group of yours. |
| `nothing to apply` | The directory has no `phenix-injects/` or `phenix.yml`, and `phenix-configs/` is missing or holds no visible `.json`, `.yaml`, or `.yml` file. Check the path or the name. |
| `invalid branch name` | The branch name comes from `-b` or the directory name. It must start with a letter or digit and have only letters, digits, `.`, `_`, and `-`. |
| `variable problems; nothing was changed` | A `${NAME}` placeholder has no value and no default, a value has a line break, or no file uses a `-e` variable. The records before the error name the variable, the file, and the line. Set the variable with `-e` or an env file, write `${NAME:default}`, or write `$${NAME}` to keep the text. `phenix workflow render` shows the result. |
| `<file> and <file> both define <Kind>/<name>` | Two files in `phenix-configs/` name the same config. Rename or remove one. |
| `re-run with -f` | The plan restarts a running experiment. Run the command again with `-f` to allow that. |
| `unable to restart experiment <exp>, which is still running` | The start after the restart would fail the disk check (see Experiments), so the server did not stop the experiment. |
| `already changed: ...; fix the cause and run the command again` | The run failed after it staged injects or stored configs. Fix the cause and run the command again: it stages and stores everything again. |
