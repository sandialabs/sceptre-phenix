# Threat Model

This page is for reviewers of phēnix code, people and AI agents. It names the
parties that phēnix trusts and does not trust, and the findings that are
security defects. Use it to give each finding one label: security defect,
reliability defect, hardening, documented design, or out of scope.

phēnix runs on minimega. Read the
[threat model of minimega](https://sandia-minimega.github.io/minimega/articles/developer/threat-model/)
also: this page uses the same labels, and it does not repeat the rules for the
interfaces of minimega. [User administration](user-administration.md)
describes the authentication modes and the roles for an operator.

## The Model in Short

phēnix defines cyber experiments and runs them on minimega, for more than one
user. An experiment is a namespace of minimega. phēnix trusts the host, the
people who run it, and a Global Admin. It gives each other phēnix user what
the role permits and no more, and it does not trust a guest.

1. The phēnix host, its operator, root, and the members of the `minimega` and
   `docker` groups are trusted, and so are the members of the group that
   `ui.unix-socket-gid` names. phēnix usually runs as root.
2. minimega, each mesh node, and the management network are trusted, as in the
   threat model of minimega.
3. A Global Admin is trusted the same as the host, because the role can send
   each minimega command.
4. With authentication off, which is the default, each web client is a Global
   Admin.
5. Each other user has a limited role. This user is trusted with what the role
   permits, and with no more. Some permissions reach the host by design: see
   [Reach by Design](#reach-by-design).
6. No guest is trusted, and no user in a guest, root included: malware or a
   red team can work in a guest. A guest is a VM or a container of an
   experiment.
7. A web client with no login, a page of another site, and the content of an
   uploaded file are not trusted. A disk image or a container file system, an
   uploaded one included, is trusted until a guest starts from it, as in the
   threat model of minimega.
8. The other users of the host are not trusted.
9. A finding that needs a trusted party as the attacker is not a security
   defect.

## Trusted Parties

| Party | Why it is trusted |
|---|---|
| The operator, root, the members of the `minimega` and `docker` groups, and the members of the group that `ui.unix-socket-gid` names | Each of them can open the store, the UNIX socket, the minimega socket, or the Docker socket, where the host has one. Each of these gives the Global Admin role or root on the cluster, with no token. |
| minimega, a mesh node, and a host of the management network | phēnix is a client of the minimega command socket. See the threat model of minimega. |
| A Global Admin | The role holds `minimega/commands` and the minimega console, which send each minimega command, `shell` included. It also manages users, roles, and tokens. |
| Each web client of a server with authentication off | Each request acts as `global-admin`. |
| The reverse proxy of the proxy mode, and the network between it and phēnix | phēnix takes the user name from a header of the request. It does not check where the request came from. |
| The programs that phēnix starts: user apps (`phenix-app-*`), SCORCH components, schedulers, `vmdb2`, `qemu-img`, `filebeat` | The operator installed them on the host. They run as the user of phēnix. Their input can carry guest data. |
| Operator input: flags, the config file, `PHENIX_*` variables, the users file, the store, the files that the operator puts below the base folder, Image configs with their scripts and overlays, and each new disk image or container file system | It is the same as an operator command. |

A value keeps the trust of the party that made it. A guest value in an answer
of minimega stays a guest value. A value that a user with a limited role wrote
into a stored experiment stays a value of that user. A file below the base
folder that a user uploaded or a guest made keeps the trust of that party,
except a new disk image or container file system that a user uploaded.

minimega trusts each command of phēnix, so phēnix must check the values of its
own users before it puts them into a command.

## Untrusted Parties

| Party | Input that it controls | Code that reads the input (examples) |
|---|---|---|
| A guest and each user in it, root included | The values of `vm info` that a guest sets, the host name of the agent, the output of `cc` commands and of State of Health tests, files and file names in a mounted guest file system, the screen, the VNC stream with its clipboard text, packets, and flows. | `src/go/util/mm`, `src/go/api/soh`, `src/go/api/vm`, `src/go/web/mount.go`, `src/go/web/vnc.go`, `src/go/api/experiment/netflow.go`, `src/go/api/livecapture`, `src/js/src/vnc` |
| A web client with no login, on a server with authentication on. Sign-up is open, so judge a user with the `Disabled` role as this party. | Each part of a request to a route that needs no token: login, sign-up, health, version, features, the API description, the files of the UI, the tunneler downloads, and the capture links. Also a request with a false token. | `src/go/web/middleware/auth.go`, `src/go/web/auth.go`, `src/go/web/server.go`, `src/go/web/capability` |
| A user with a limited role | Each part of a request, and each name and value that the role lets the user write. | `src/go/web`, `src/go/web/rbac`, `src/go/web/broker` |
| A page of another site in the browser of a user | The requests and the WebSocket connections that the browser sends for that page. | `src/go/web/server.go`, `src/go/web/broker`, `src/go/web/fileserver.go` |
| The content of an upload, and of a used disk image | The files that a user uploads, other than disk images: experiment files, and the documents of a Builder import. The content of a disk image or a container file system that a guest has started from, also in a snapshot, a commit, or a copy of it, and the names of its backing files. Packet captures and memory dumps. | `src/go/api/disk`, `src/go/util/diskchain`, `src/go/util/partition`, `src/go/web/disk.go`, `src/go/web/fileserver.go`, `src/go/api/builder`, `src/go/api/livecapture` |
| Another user of the host | The files that this user can make in a shared folder such as `/tmp`, each phēnix file and socket that this user can open, the process list, and the ports on the loopback address. | `src/go/web/server.go`, `src/go/store`, `src/go/tmpl`, and each code that writes a temporary file |
| The author of a pull request from a fork, or of an issue | The content of the pull request, and the title and body of an issue or a pull request, which the repository workflows read. | `.github/workflows/` |

Judge a web client as untrusted on the management network too: the web port
is often open to more networks.

## Security Defects

When an untrusted party gets one of these effects, and no entry of "Findings
That Are Not Security Defects" gives it a different label, the finding is a
security defect. Fix it.

- **Login.** With authentication on, a client with no token that phēnix
  accepts gets more than the routes that need no token. A client makes a token
  that phēnix accepts, or acts as a different user. phēnix accepts a token
  after its logout, or after the delete of its user.
- **Permissions.** A user does an action, or gets data, that no policy of the
  role permits. Examples are a route or a WebSocket message with no check, a
  check of the wrong resource or name, and a list that shows names outside the
  patterns of the role. REST and WebSocket routes for one action must check
  the same permission. The table `rbacExempt` in
  `src/go/web/contract_rbac_test.go` lists each route of the API router that a
  role with no permission can call. A route with no check that the table does
  not list is a security defect.
- **Roles and users.** A user gives a user, a role, or a token more than the
  user holds. A user who is not a Global Admin changes a role.
- **Other experiments.** A user whose role names some experiments or VMs reads
  or changes a different one. A name from input, such as `..`, selects a
  folder that it must not select.
- **Host commands.** Text from an untrusted party changes the meaning of a
  minimega command, a host command, or a script. Each value from a guest is in
  this class. A value from a user is in this class too, outside the reach that
  the permissions of the user give.
- **Host files.** An untrusted party reads or writes a host file outside the
  folder that phēnix gives to the action. Examples are a path in a request
  that leaves the files folder of the experiment, and a link in a mounted
  guest file system.
- **Other VMs.** Data from a guest makes phēnix run a command on a different
  VM, or changes what phēnix records for a different VM.
- **Experiment networks.** phēnix connects a guest to a VLAN, a bridge, a tap,
  or a host port that the configs did not ask for. Examples are a VLAN that
  two experiments share by a defect, and a rule of the `tap` or `vrouter` app
  that opens more than its config says.
- **The browser of a web user.** Text from a guest, from a file, or from a
  user with fewer permissions runs as script in the browser. An example is a
  name in the `message` of a Buefy dialog, toast, or notification without
  `escapeHTML`. With authentication on, a request or a WebSocket connection
  from another site uses the login of a user.
- **The terminal of the operator.** Guest text that the `phenix` command
  prints makes that terminal act, for example through a control sequence. The
  output of `phenix vm exec` is the exception: it is guest text by request.
- **Secrets.** phēnix gives a secret that it handles to a party that must not
  have it: a password or a token of a user, the signing key, or a value of the
  server environment. Examples are an API answer, a WebSocket message, an
  error, a log that a role can read, the report of `phenix doctor`, and a file
  below the images folder, which each guest can read. A secret of a config is
  in this class only when phēnix copies it to a place that the operator did
  not choose, where a party that cannot read the config can read it. See
  "Secrets of the operator".
- **Denial of service.** A guest, a web client with no login, or another user
  of the host stops phēnix, makes it hang, or blocks an action on a different
  experiment. Examples are a request or guest data that makes phēnix panic,
  and guest output or sign-up requests that fill the store or the log with no
  limit. A guest that uses the CPU, memory, disk, and capture size of its
  experiment is not a defect, and a flood of correct requests is hardening.
  For a user with a role other than `Disabled`, the same effect is a
  reliability defect. Use of the CPU, the memory, the disk space, and the
  processes of the host that each user has is out of scope.
- **Rights on the host.** Another user of the host gets the rights of phēnix,
  or reads or changes experiment data, through a file, a folder, or a socket
  that phēnix makes or writes, or that another user can make first. Examples
  are a socket, a store, or a log that each user can open, and a file, a
  folder, or a socket in a shared folder such as `/tmp` that another user can
  make first. The mode that the operator or minimega gives to a file is not in
  this class.
- **Build and release.** A pull request from a fork gets a secret or a write
  token of the repository, or changes a published image, package, docs site,
  or skill. A repository workflow runs text of an issue or a pull request as a
  command.

A change under review must not add a weakness of these kinds. When a review
finds one in the change, also one of low severity, fix it in the same pull
request.

Findings in the Builder have a low priority.

## Findings That Are Not Security Defects

The first three entries are documented design. Each other entry is out of
scope, unless it names a different label.

**Documented design.** The phēnix docs describe these, or this page states
them:

- With authentication off, each request acts as a Global Admin. This includes
  a request that another site makes in a browser, and the minimega console
  that the Compose file turns on.
- The `phenix` command and the UNIX socket of `phenix ui` need no token and
  have no roles. File permissions are the only control on the socket, and
  `ui.unix-socket-gid` opens it to a group. A UNIX socket that each user of
  the host can open is in the class Rights on the host.
- In the proxy mode, phēnix trusts the header with the user name. With the key
  `proxy-jwt`, it also does not check the signature of the token, because the
  proxy made it. The operator must make sure that only the proxy can reach
  phēnix, and that the proxy replaces the user header and, with `proxy-jwt`,
  the token header of each request.
- With a development key (`dev|<user>|<role>`), no client signs in: each
  request to the web port or to the file server acts as that user, with that
  role. Judge each web client as a user with that role. A request that gets
  more than the role permits is still in the class Permissions.
- With authentication on, each visitor can sign up. The new user has the
  `Disabled` role until an administrator gives it a different role.
- With no `ui.users`, phēnix makes the user `admin@foo.com` with a public
  password at each start that finds no such user, also with authentication
  off. The user stays in the store when the operator turns authentication on.
  The operator must change the password of that user, or set `ui.users` before
  the first start. With authentication on, `phenix doctor` reports an empty
  `ui.users`.
- phēnix uses TLS only with a certificate and a key. A token can be in the
  `token` parameter of a URL, and the browser keeps it in session storage, or
  in local storage with "Remember me".
- The file server (`ui.file-server-endpoint`, off by default) has no TLS, and
  its cookie holds the token. The operator keeps it on the loopback address or
  on a trusted network.
- The metadata of a Scenario holds passwords as plain text.

### Reach by Design

A permission gives its holder each effect that its fields and routes have by
design. A finding that a holder uses this reach is not a security defect. A
finding that a user without the permission gets the reach is in the class
Permissions.

| Permission | Reach by design |
|---|---|
| `configs` create or update for a Topology, a Scenario, or an Experiment. The built-in Builder role has them. | The fields of a node: `advanced` (each `vm config` key of minimega), `overrides`, `commands`, the source of an injection (each host file), and the image of a drive (each host path). The files that a Topology includes by path. The app names, the SCORCH components, and the State of Health tests of a Scenario, which select and run programs on the phēnix host. The holder can thus run programs as root on the cluster hosts, so a missing check of a different field of the same config is hardening for this holder. The effect comes at the create or the start of the experiment: judge a value for the user who wrote it. |
| `experiments` create | The configure stage of the apps of a stored Scenario, on the phēnix host. `POST /experiments` does not check the name patterns of the role, and it can use each stored Topology and Scenario. |
| `experiments/start` | The apps of the experiment run on the phēnix host. |
| `experiments/trigger` | The terminal of a SCORCH `break` component is a shell on the phēnix host. A trigger also runs one stage of the apps of the experiment, which the request selects. It also starts a SCORCH run, whose components are programs on the phēnix host. |
| `experiments/schedule` | Selects and runs a scheduler program (`phenix-scheduler-*`) on the phēnix host. |
| `experiments` get | The output of each SCORCH terminal of the experiment, the host shell of a `break` component included. |
| `workflow` create | An apply creates the experiment that the request names, and it changes, starts, and restarts an experiment that the branch marks, from each stored Topology and Scenario. For an apply, the `experiments` permissions and the name patterns of the role do not apply. A dry run shows the existence of a host file. |
| `configs` create or update for an Image | The scripts and overlays of an image build, which runs as root. Only the `phenix image` command builds an image. |
| `configs` create or update for a User, and update for the `disabled` Role. The pattern `*/*` includes them. | Each role and each permission, because a User config holds its role. The escalation check of the `users` and `roles` routes does not apply. A change of the `disabled` Role changes each user with no role. |
| `runtimeSettings` update | Each option of the server that no flag and no `PHENIX_` variable sets. The log options, `experiment.disk-check`, and `minimega.read-connections` apply at once. The others apply at the next start: new users or roles through `ui.users`, the signing key, and the folders. The holder is trusted the same as a Global Admin. |
| `minimega/commands` and `miniconsole` | Each minimega command. |
| `vms` patch, `vms/redeploy`, `vms/cdrom`, and `vms/memorySnapshot`. The built-in Experiment User, Experiment Admin, and VM Admin roles have some or all of them. | The disk and the ISO of a VM can be each host path, and a memory dump can go to each `.elf` path on the head node. A guest of the holder can thus read each host file. |
| `vms/forwards` | A port forward reaches each address that the VM can reach. With the destination `VNC`, it reaches the console of the VM. A user with `get` can use a forward that a different user made. |
| `vms/vnc` get | The screen of the guest, and keyboard and pointer input to it. The Viewer roles have it. |
| `logs` get | The logs of phēnix and of minimega for each experiment, which can hold commands as given. The Global Viewer role has it. |
| `disks` | A name matches a file name in each folder of the minimega files folder, so the permission covers the images of each experiment. |
| `disks` upload | An uploaded image can name each host file as its backing file, and it replaces an image of the same name in the top folder of the files folder, so a guest that boots it reads that host file. |

**Other intended behavior.**

- Each user with `builder use` can read and change each draft, template,
  layer set, and icon of the Builder.
- The `phenix` command, and the config files below the base folder, replace
  `${VAR}` with values of the environment. The REST routes that create or
  update a config take no value from the environment except
  `${BRANCH_NAME}`. A file on the host that a
  Topology includes by path gets the full replacement, also through a route.
  A value of the environment that a user gets from a file that the same user
  put there through phēnix is a security defect.
- A capture link holds its token in the path of the URL.
- A guest can read each file below the files folder of minimega, which is the
  images folder of phēnix. The files of each experiment are below it.
- The cluster port of a port forward, the VNC port of a VM, and the NetFlow
  listener have no login. The NetFlow listener listens on each IPv4 address of
  the host. The operator keeps these ports on the management network.
- The ports that are open by design are open to another user of the host too,
  on the loopback address. With authentication off, that user is a web client,
  and thus a Global Admin.
- `phenix` reads `config.yaml` and `users.yaml` from the working directory
  first, and each user of the host can read the flags of a running `phenix`.
  On a host with other users, the operator runs `phenix` from a folder that
  only trusted users can write, and gives secrets in a `PHENIX_` variable or
  in a config file that only trusted users can read, not in a flag.
- A token is good until its end time, the logout with it, the delete of its
  user, or a change of the signing key. A password change ends no token, a
  token can have each lifetime, and login has no limit of attempts. A finding
  about these is hardening.
- phēnix sends the token in a header or in the URL, not in a cookie, so a page
  of another site has no login to send. The exceptions are the cookie of the
  file server, and a proxy that adds the token to each request. A missing
  header (CSP, frame options, HSTS) or origin check with no such path is
  hardening.

**A trusted party as the attacker.** A finding that needs the operator, root,
a member of a trusted group, a Global Admin, minimega, a mesh node, or the
proxy as the attacker is not a security defect. When phēnix does what that
party told it, the finding is out of scope: examples are a token that only
root can read in the store, and a command that a Global Admin sends. When
phēnix fails on the input of that party, report a reliability defect.

**The containers of phēnix.** The Compose file in `docker/` and the pod file
in `podman/` run phēnix privileged, on the host network, with authentication
off. They are not a security boundary. A finding about their isolation is
hardening. So is a finding about the Elasticsearch and Kibana services of the
Compose file, which have no login and are on the host network. The exception
is a folder of phēnix or minimega data that these files make or mount and
that each user of the host can open: it is in the class Rights on the host.

**Apps and components.** A user app, a SCORCH component, and a scheduler are
programs that the operator installed. phēnix gives them the experiment and
uses their answer. A finding in a program of a different repository, such as
`sceptre-phenix-apps`, belongs to that repository: use the parties of this
page to judge it. The apps in `src/go/app` are part of phēnix.

**Secrets of the operator.** A secret in a Topology, Scenario, Experiment, or
Image config, or in a file of an injection, is the operator's to protect. A
finding that a user who can read the config can read the secret is out of
scope, and a review does not search configs for secrets. A copy that phēnix
makes in a different place is judged by the class Secrets, except for a file
of an injection (see Injections). A secret in a minimega command, also one
that came from a config, is the operator's to protect: the logs hold the
command as given.

**Injections.** A finding about a file injection of an experiment is out of
scope. This includes its source on the host, its destination in the VM, its
permissions, and its content. minimega does the write with `disk inject`: when
a link in a disk image moves the write to the host, judge the finding by the
threat model of minimega.

**Inside a guest.** What phēnix runs in a guest through miniccc is part of the
experiment. A finding that a user of the guest who is not root gets root
through it, and not through the socket, the pipes, or the files of the agent,
is hardening. For a file that phēnix injects, see Injections. The agents are
judged by the threat model of minimega.

**Guests on one network.** What a guest does to a different guest on a network
that the experiment connected both to is part of the experiment. A guest also
uses what the experiment gave it: a tap with external access gives the guest
an address on the host, so it reaches each open port of the host. With
authentication off, such a guest acts as a Global Admin. An effect on phēnix
or on the host that goes past this access stays a security defect.

**The machine of a tunneler user.** `phenix-tunneler` runs on the machine of a
user. Its local listeners and its control socket trust that machine and its
network. A finding about them is hardening.

**Dependencies.** A vulnerability in a Go module, an npm package, or a package
of the container image gets an update, not a finding: the `security` workflow
and Dependabot report them. The same applies to the programs that phēnix
uses, such as minimega, QEMU, `vmdb2`, and WebShark. How phēnix starts such a
program, for example as root with no sandbox, is hardening. An effect of
untrusted input to such a program stays in its class of security defects.
Examples are untrusted text in its arguments, and a backing file name of a
used image that `qemu-img` follows.

**Hardening.** A change that adds protection but closes no path from an
untrusted party is hardening. Open an issue for it. Do not make it a
condition for the pull request under review.

## Reliability Defects

A defect that is not a security defect can still lose data or stop an
experiment. Examples are a defect that needs a trusted party, and an effect
of an untrusted party that is not in the list of security defects. A missing
audit record, and a record that text from an untrusted party makes false, are
reliability defects too. Report a reliability defect with no security label
and with the same detail as other defects: the input, the code, and the
effect.

## Judge a Finding

1. Name the party that controls the input. Follow the value back to where it
   enters phēnix: a request, a config, a file, an answer of minimega, or a
   command. For a leak or a missing permission check, the party is the one
   that gets the data or does the action.
2. If an entry of "Findings That Are Not Security Defects", or an exception
   in a class, covers the finding, it gives the label, or says how to judge
   the finding.
3. If step 2 gives no label, the party is not trusted, and the effect is in
   the list of security defects, report a security defect with the party, the
   entry point (`file:line`), the path of the value, and the effect.
4. If no step gave a label, the finding is not a security defect. If it is
   still a defect, report a reliability defect or hardening. If the list
   misses a class, propose the class to a maintainer.

When two parties can control the same value, judge the finding for the party
with less trust: a Global Admin sets a VM name in a config, and a user with a
limited role sets it in a request.

## Report and Fix a Security Defect

phēnix has no private channel for reports. Report a security defect in a
normal bug report, or fix it in a normal pull request, with a test that fails
without the fix.

## See Also

- [API](api.md#authentication): sign in to the API with a token.
- [AI Agents](ai-agents.md#give-an-agent-safe-access): what an agent on the phēnix host can reach.
- [Audited Actions](logging.md#audited-actions): what the audit log records for each user.
