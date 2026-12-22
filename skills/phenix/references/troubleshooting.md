# phenix troubleshooting

The user documentation has more cases, by symptom, at
<https://phenix.sceptre.dev/latest/troubleshooting/>.

## Configs and settings

| Message or symptom | Cause and fix |
|---|---|
| `expects the configuration kind to be one of [...]` | The kind in `<kind>/<name>` is wrong. The kinds are `topology`, `scenario`, `experiment`, `image`, `user`, and `role`, and `all` where the command allows it. |
| `Unable to create configuration from <path>` | The file cannot be read, is not valid YAML or JSON, or fails the schema. For a schema failure, the lines that follow name the item and its line. `--skip-validation` separates a schema failure from a parse error. |
| `configuration not updated` after `phenix config edit` | The editor saved no change. This is not an error. |
| `phenix ui is not running (no socket at <path>), and ...` | The command needs the running server. Start `phenix ui`, or give the socket of the server with `--unix-socket`. |
| `phenix ui` exits at startup, serves HTTP when TLS is set, or has no first user | Run `phenix doctor --skip minimega` as the same user with the same settings. Its `auth`, `tls`, and `socket` checks find a TLS pair that is half set, a bad `ui.users` entry, a `ui.jwt-lifetime` with no unit, a bad `dev\|<user>\|<role>` key, and a socket directory that the server cannot use. |

## Experiments

| Message or symptom | Cause and fix |
|---|---|
| `create` works, but `start` boots no VMs | Read the minimega commands of the start in `/phenix/experiments/<exp>/mm_files/<exp>.mm`. Check `phenix vm info <exp>`. Ask minimega directly with `phenix mm <command>`. Check that the disk images of the topology exist with `phenix disk list`. |
| `unable to start the <exp> experiment: qemu cannot open N disks on M VMs` | A disk image, a file in its backing chain, or a CD-ROM image is missing on the head node, or qemu cannot open it. phenix checks this before minimega launches anything, so the experiment stays stopped. Restore the file that the error names, or change the topology. For a file that is only on the compute nodes, set `experiment.disk-check: warn`. The REST API answers 400 with the code `broken_disks`. See <https://phenix.sceptre.dev/latest/experiments/#disk-check-before-a-start> and <https://phenix.sceptre.dev/latest/disks/#image-format-versions>. |
| `external user app phenix-app-<name> does not exist in your path` | The executable of a scenario app is not on the `PATH` of the phenix process. See [apps.md](apps.md#writing-a-user-app). |

## `phenix workflow apply`

| Message | Cause and fix |
|---|---|
| `variable problems; nothing was changed` | A `${NAME}` placeholder has no value and no default, a value has a line break, or no file uses a `-e` variable. The records before the error name the variable, the file, and the line. Set the variable with `-e` or an env file, write `${NAME:default}`, or write `$${NAME}` to keep the text. `phenix workflow render` shows the result. |
| `unable to restart experiment <exp>, which is still running` | The start after the restart would fail the disk check (see Experiments), or the topology has a value or a VM schedule that phenix refuses to write into the minimega script, so the server did not stop the experiment. |
