# phenix web API

`phenix ui` serves the REST API below `/api/v1`, on port 3000 by default.

Prefer the CLI for everything that it can do. The CLI needs no token, and
many commands print JSON with `-o json`. Use the API in two cases:

- The caller is remote. The CLI runs on the phenix host.
- The CLI has no command for the task. Check `phenix <command> --help`
  first. One such task: `GET /topologies/{topo}/launchable-vm-names` lists
  the VMs that phenix launches for a topology.

## Contents

- [Find a route](#find-a-route)
- [Authenticate](#authenticate)
- [Traps](#traps)
- [Background jobs](#background-jobs)

## Find a route

The server has its own documentation. Neither URL needs a token.

- `/docs/` is the API reference. It gives the parameters, the request body,
  the permission, and the status codes of every route.
- `/docs/openapi.yml` is the OpenAPI document that the API reference comes
  from, for the build that the server runs.

Search the OpenAPI document for a path:

```bash
URL=http://localhost:3000
curl -s "$URL/docs/openapi.yml" -o openapi.yml
grep -n '^  "/' openapi.yml           # every path, with its line number
grep -n '^  "/.*vlans' openapi.yml    # the paths that have "vlans"
```

- A path is relative to `/api/v1`. A path that has its own `servers` entry,
  such as `/healthz`, is relative to the server root.
- Search for the last part of a path. The experiment is `{name}` in some
  paths and `{exp}` in others.
- Copy each path from the document. The names have no single style:
  `captureSubnet`, `pin-live`.
- A request body or a response names its schema, such as `StartOptions`.
  Find a schema with `grep -n '^    StartOptions:' openapi.yml`.
- The `Error` schema lists every error `code`.

<https://phenix.sceptre.dev/latest/api/> explains what the routes share:
authentication, status codes, errors, paging, query parameters, downloads,
revisions and conditional requests, freshness, streaming, background jobs,
and health. Read that page before the first call. It also links to a copy of
the API reference, for when no server runs.

## Authenticate

Send one request with no token. The status code shows what the server needs:

```bash
URL=http://localhost:3000
curl -s -o /dev/null -w '%{http_code}\n' "$URL/api/v1/experiments"
```

With 200, send no token and skip the login. `/login` fails on such a server.
With 403, log in, then send the token in the `X-Phenix-Auth-Token` header:

```bash
TOKEN=$(curl -s -u '<user>:<password>' "$URL/api/v1/login" | jq -r .token)
curl -s -H "X-Phenix-Auth-Token: Bearer $TOKEN" "$URL/api/v1/experiments"
```

- On the phenix host, `TOKEN=$(phenix admin token create <user>)` gets a
  token with no password.
- A token is valid for 24 hours by default.
- A token that is only in the `Authorization` header counts as no token:
  the request answers 403.
- 401: the token is malformed, expired, or signed out. Log in again.

One setting selects the authentication mode: `ui.jwt-signing-key`
(`phenix ui --jwt-signing-key`, `PHENIX_UI_JWT_SIGNING_KEY`).

- Empty, the default: authentication is off. Every request acts as the
  `global-admin` role.
- `dev|<user>|<role>`: every request acts as that user with that role, with
  no token.
- Another value that starts with `dev|`: every API route answers 500 with
  the message `dev auth key is not dev|<user>|<role>`.
- `proxy-jwt`: a reverse proxy in front of the server makes the token. A
  request with no token answers 400.
- Any other value: the secret that signs the tokens. A request with no token
  answers 403.

The modes, users, roles, and permissions are in
<https://phenix.sceptre.dev/latest/user-administration/>.

## Traps

- **A 200 with `Content-Type: text/html` is the web UI, not the API.** A
  path with no `/api/v1` prefix, such as `/experiments`, gets the UI page
  when the server has no other route for it. Check the URL for `/api/v1` and
  for the base path.
- **A 500 with the message `internal server error` has its cause only in
  the server log.** Read the log with `phenix logs` or `GET /logs`.
- **`POST /configs` also refuses a reserved experiment name.** The answer is
  400. The names are `all`, `minimega`, and `__phenix__` in any letter case,
  `.`, and `..`.
- **`GET /configs/{kind}/{name}` ignores `If-Match`.** To test a revision,
  send `If-None-Match`: 304 means that the config did not change.
- **The live log on the `/ws` websocket can skip lines.** The server drops
  them when it is busy. For every line, use `phenix logs` or `GET /logs`.
- **A stop of an experiment sends one capture message on `/ws`.** The
  `experiment/capture` resource has the action `stop` and the name
  `<experiment>/*`. No message follows for each capture.

## Background jobs

A route that starts a job answers 202 with the job and a `Location` header.
<https://phenix.sceptre.dev/latest/jobs/> has the job kinds, the statuses,
the routes, and the `phenix job` commands.

- At most 4 jobs of one user run at once, and 16 jobs in all. The other jobs
  wait in a queue.
- At most 32 jobs of one user wait in the queue, and 256 jobs in all.
- For a job that would wait past these limits, the route answers 429 with
  `Retry-After: 60` and starts nothing. Send the request again later.
