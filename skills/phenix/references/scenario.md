# Scenario Reference

Detail behind the Scenario summary in the [skill body](../SKILL.md): app
run scheduling, scenario inheritance, and the app catalog.

## `runPeriodically`

`runPeriodically: <duration>` on an app entry re-runs that app's `running`
stage on an interval. It is only honored when the experiment is started from
the web UI/API, or from the CLI with
`phenix experiment start --honor-run-periodically`; a bare
`phenix experiment start` parses the value and then ignores it.

After a start through `phenix ui` (web UI, REST, workflow apply), the server
runs the scheduled apps in a background job of kind `experiments.periodic`,
owned by the user who started it. The job ends when the experiment stops, on
`POST /jobs/{id}/cancel`, `phenix experiment trigger <exp> --cancel`, or a
later start. The start body `{"honorRunPeriodically": false}` starts no job,
and `true` starts one even without a scheduled app (see
[`jobs.md`](jobs.md)).

With that flag the CLI stays in the foreground re-running each app's
`running` stage on its interval until the process is interrupted
(SIGINT/SIGTERM), so it is not usable as a fire-and-forget start. Default apps
are never run periodically, and an unparsable duration is logged and skipped
rather than failing the start.

## `fromScenario`

`fromScenario` lets one scenario inherit an app's `assetDir`, `metadata`,
`hosts`, `disabled`, and `runPeriodically` from another stored scenario config
by name:

```yaml
spec:
  apps:
    - name: my-app
      fromScenario: base-scenario   # copy my-app's config from scenario/base-scenario
```

The referenced scenario must have a `topology` annotation matching the
topology this scenario is used with, and must contain an app with the same
`name`. This is how a shared "base" scenario can be layered under
per-experiment overrides without duplicating app config.

If the referencing scenario sets `disabled: true` or `--disabled-apps` names
the app, the app stays disabled. The referenced scenario cannot enable it.
A `runPeriodically` value on the referencing app also takes precedence over
the value of the referenced scenario.

## Apps

Built-in apps that always run for every experiment: `ntp`, `serial`,
`startup`, `vrouter`. A node opts out of them with the
`phenix/default-apps: false` annotation (see
[annotations.md](annotations.md)).

`vrouter` configures only `Router` and `Firewall` nodes. It writes the
router config for `hardware.os_type` `vyatta` or `vyos`, and the post-start
stage configures `minirouter`. It ignores other OS types with a warning. The
OS type `linux` still gets a Vyatta config, but it is deprecated
(`src/go/app/vrouter.go`). Where `vrouter` takes the IP address of one host,
it also takes `hostname|iface`, the address of that topology interface. The
keys are in
[Interface Addresses by Name](https://phenix.sceptre.dev/latest/apps/#interface-addresses-by-name).

Optional apps are added explicitly in the scenario's `apps` list. Examples:
`user-shell`, SCORCH, monitoring apps like `packetbeat`/`elasticsearch`,
`caldera`, `scale`, `wireguard`, `otsim`, `helics`. Many live in the companion
`sceptre-phenix-apps` repo (Python apps under `phenix_apps/apps/`). List the
apps a running phenix can see with `phenix experiment apps`.

For per-app metadata schemas and the SCORCH scenario format, pull in
[Sceptre Phenix Scenario Configuration](https://phenix.sceptre.dev/latest/configuration/#scenario)
and [Apps](https://phenix.sceptre.dev/latest/apps/) as needed.
