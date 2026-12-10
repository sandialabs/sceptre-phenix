# phenix apps

An app changes an experiment at each lifecycle stage: `configure`,
`pre-start`, `post-start`, `running`, and `cleanup`. The app documentation is
<https://phenix.sceptre.dev/latest/apps/>.

## Contents

- [Which apps run](#which-apps-run)
- [`runPeriodically`](#runperiodically)
- [`fromScenario`](#fromscenario)
- [Writing a user app](#writing-a-user-app)
- [Environment of an app](#environment-of-an-app)

## Which apps run

- **Default apps** run for every experiment, with no scenario entry: `ntp`,
  `serial`, `startup`, and `vrouter`. A scenario entry for one of them only
  adds metadata. A node with the annotation `phenix/default-apps: false` gets
  none of them.
- **Other built-in apps** run only when the scenario lists them: `scorch`,
  `soh`, and `tap`.
- **User apps** are executables named `phenix-app-<name>`. The
  [sceptre-phenix-apps](https://github.com/sandialabs/sceptre-phenix-apps)
  repository has many, such as `caldera`, `ot-sim`, `scale`, `sceptre`, and
  `wireguard`.

`phenix experiment apps` lists the apps that this phenix can run.

`vrouter` configures only `Router` and `Firewall` nodes whose
`hardware.os_type` is `vyatta`, `vyos`, or `minirouter`. The type `linux` still
gets a Vyatta config, but that use is deprecated. `vrouter` skips a node of
any other type with a warning.

## `runPeriodically`

`runPeriodically: <duration>` on a scenario app runs the `running` stage of
that app again at each interval.

- A start from the web UI, the REST API, or `phenix workflow apply` runs these
  apps in a server job of kind `experiments.periodic`. The job ends when the
  experiment stops, on `phenix job cancel <id>`, on
  `phenix experiment trigger <exp> --cancel`, or at the next start.
- `phenix experiment start` ignores `runPeriodically`. With
  `--honor-run-periodically`, the command stays in the foreground and runs the
  apps until you interrupt it.
- Default apps never run periodically.
- A duration that does not parse is logged and skipped. The start does not
  fail.

## `fromScenario`

`fromScenario` copies the `assetDir`, `metadata`, `hosts`, `disabled`, and
`runPeriodically` of an app from another stored scenario:

```yaml
spec:
  apps:
    - name: my-app
      fromScenario: base-scenario
```

The other scenario must have an app with the same `name`, and a `topology`
annotation that names the topology in use.

## Writing a user app

phenix finds a user app only when all of these are true:

1. The executable is named `phenix-app-<name>`, where `<name>` is the
   `apps[].name` of the scenario.
2. It is on the `PATH` of the phenix process (inside the container, for
   Docker).
3. It is executable.

Otherwise the stage fails with `external user app phenix-app-<name> does not
exist in your path`.

The contract:

- phenix gives the stage as the one argument and the experiment as JSON on
  stdin.
- The app prints the experiment JSON, changed or not, on stdout, and nothing
  else there. Logs go to stderr, one JSON object for each line.
- phenix keeps only `spec` from the output of `configure`, `pre-start`, and
  `cleanup`, and only `status.apps.<name>` from the output of `post-start`,
  `running`, and `cleanup`. It drops each other change with no error.
- Exit status 0 is success. Any other status fails the stage, except 101: the
  app then prints only the name of a scheduler on stdout, and phenix schedules
  the experiment with it and runs the app again for the same stage.

Test an app without a start. These commands print the exact stdin of a user
app, a user scheduler, and a SCORCH user component:

```bash
phenix util app-json my-exp | phenix-app-foo configure
phenix util scheduler-json my-exp
phenix util scorch-json my-exp <component>
```

The repository has a Go and a Python example app with a tutorial:
<https://github.com/sandialabs/sceptre-phenix/tree/main/examples>.

## Environment of an app

phenix sets these variables, and the app also inherits the environment of the
phenix process:

| Variable | Value | Set for |
|---|---|---|
| `PHENIX_DIR` | The `base-dir.phenix` setting | Apps, SCORCH components, schedulers |
| `PHENIX_FILES_DIR` | The files directory of the experiment | Apps, SCORCH components |
| `PHENIX_LOG_LEVEL` | The `PHENIX_LOG_LEVEL` of the phenix process, or `DEBUG` | Apps, SCORCH components (schedulers always get `DEBUG`) |
| `PHENIX_LOG_FILE` | `stderr` | Apps, SCORCH components, schedulers |
| `PHENIX_DRYRUN` | `true` or `false` | Apps, SCORCH components |
| `PHENIX_STORE_ENDPOINT` | The `store.endpoint` setting | Apps |
| `PHENIX_SCORCH_STARTTIME` | The start time of the run | SCORCH components |

An app gets everything else from the experiment JSON.

The Python library `phenix_apps` reads more variables (`PHENIX_TEMP_DIR`,
`MM_FILEPATH`, `MM_SOCKET_PATH`, log size, `cc` timing) from the inherited
environment. They are listed at
<https://phenix.sceptre.dev/latest/settings/#phenix-apps-environment-variables>.
They work only when they are set on the phenix process. To see what that
process has:

```bash
tr '\0' '\n' < /proc/$(pidof phenix)/environ
```
