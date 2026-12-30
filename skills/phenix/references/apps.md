# phenix apps

An app changes an experiment at each lifecycle stage: `configure`,
`pre-start`, `post-launch`, `post-start`, `running`, and `cleanup`. The app
documentation is <https://phenix.sceptre.dev/latest/apps/>.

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
- **User apps** are executables named `phenix-app-<name>`. The phenix image has
  many, such as `caldera`, `ot-sim`, `scale`, `sceptre`, and `wireguard`. Most
  are Python apps, with their source in
  <https://github.com/sandialabs/sceptre-phenix/tree/main/src/python>.

`phenix experiment apps` lists the apps that a scenario can add.

`vrouter` configures only `Router` and `Firewall` nodes whose
`hardware.os_type` is `vyatta`, `vyos`, or `minirouter`. The type `linux` still
gets a Vyatta config, but that use is deprecated. `vrouter` skips a node of
any other type with a warning.

Where `vrouter` takes the IP address of one host, it also takes
`hostname|iface`, the address of that topology interface. The keys are in
<https://phenix.sceptre.dev/latest/apps/#interface-addresses-by-name>.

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
2. It is in `<base-dir.apps>/bin` (`/phenix/apps/bin` by default), which
   phenix searches first, or on the `PATH` of the phenix process (inside the
   container, for Docker).
3. It is executable.

Otherwise the stage fails with `external user app phenix-app-<name> does not
exist in <base-dir.apps>/bin or in your path`. To add an app to a running
phenix, see <https://phenix.sceptre.dev/latest/apps/#adding-apps-at-runtime>.

The contract:

- phenix gives the stage as the one argument and the experiment as JSON on
  stdin.
- The app prints the experiment JSON, changed or not, on stdout, and nothing
  else there. Logs go to stderr, one JSON object for each line.
- An app gets every stage. At a stage that it does not know, it prints the
  experiment unchanged and exits with 0.
- `post-launch` runs when the VMs are on their hosts and the VLANs have IDs,
  before the wait for delayed VMs. `post-start` runs after every delayed VM
  has started. Work that a delayed VM depends on goes in `post-launch`.
- phenix keeps only `spec` from the output of `configure`, `pre-start`, and
  `cleanup`, and only `status.apps.<name>` from the output of `post-launch`,
  `post-start`, `running`, and `cleanup`. It drops each other change with no
  error.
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

Your shell does not search `<base-dir.apps>/bin`: give the full path of a
program that is only there, or you test another copy.

The repository has a Go example app, and a tutorial that also uses the Python
app `protonuke`: <https://github.com/sandialabs/sceptre-phenix/tree/main/examples>.

## Environment of an app

phenix sets some variables for an app, and the app inherits the rest from the
phenix process, so set those there. Both are listed at
<https://phenix.sceptre.dev/latest/settings/#phenix-apps-environment-variables>.
To see what the process has:

```bash
tr '\0' '\n' < /proc/$(pidof phenix)/environ
```
