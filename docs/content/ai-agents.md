# AI Agents

An AI coding agent, such as Claude Code, Codex, GitHub Copilot, Cursor or
Gemini CLI, can write phēnix configs, run experiments and find out why one
failed. The phēnix repository has two [agent skills](https://agentskills.io)
that teach an agent how: a skill is a folder of instructions that the agent
reads when your request matches its description.

| Skill | What it covers |
|---|---|
| [`phenix`](https://github.com/sandialabs/sceptre-phenix/tree/main/skills/phenix) | Topology, Scenario and Experiment configs, experiments and their VMs, `phenix workflow apply`, the REST API, user apps, and troubleshooting |
| [`phenix-image`](https://github.com/sandialabs/sceptre-phenix/tree/main/skills/phenix-image) | Image configs, build scripts and overlays, and failed image builds with `phenix image` |

The skills hold what the help and this documentation don't say, such as the
mistakes that give no error. For everything else they send the agent to
`phenix <command> --help` and to these pages.

## Install the Skills

Use the way that fits your agent. Each one gives the agent the same two
skills.

**GitHub CLI** (2.90 or later; `gh skill` is a preview) installs a skill for
any agent it knows. `--scope user` installs for all your projects, and
without it the skill goes into the current repository:

```bash
gh skill install sandialabs/sceptre-phenix phenix --agent claude-code --scope user
gh skill install sandialabs/sceptre-phenix phenix-image --agent claude-code --scope user
```

`gh skill install --help` lists the agents. `gh skill update` updates the
skills later, except a skill that you installed at a version.

**Claude Code** (2.1.275 or later) installs both skills as one plugin:

```text
/plugin install phenix --marketplace sandialabs/sceptre-phenix
```

**The `skills` CLI** (Node.js 22.20 or later) installs into the current
project, or for all your projects with `-g`. It sends anonymous usage data
unless you set `DISABLE_TELEMETRY=1`:

```bash
npx skills add sandialabs/sceptre-phenix
```

**By hand**, copy `skills/phenix` and `skills/phenix-image` from the
repository into the skills directory of your agent, such as
`~/.claude/skills/` for Claude Code.

### Match the Skills to Your phēnix

A skill describes the phēnix of the commit it comes from, so a skill that is
newer than your phēnix can name a flag that you don't have. `phenix version`
prints your release, such as `v2026.12.02`, or the branch and commit of your
build. Give that release or commit to the GitHub CLI:

```bash
gh skill install sandialabs/sceptre-phenix phenix@v2026.12.02 --agent claude-code --scope user
```

A skill that you install at a version stays at that version, so install it
again after you update phēnix. Without a version, the GitHub CLI installs the
skills of the newest release. The other ways install the skills of the `main`
branch. When a skill and `phenix <command> --help` disagree, the help is
right.

## Give an Agent Safe Access

!!! warning
    On the phēnix host, the `phenix` command needs no token and has no roles.
    Most commands read and write the store and call minimega directly, and the
    rest call the server on its unix socket as a Global Admin. An agent that
    can run `phenix` there can delete every experiment. It can also send
    minimega any command through [`phenix mm`](cli/mm.md), and minimega can
    run commands on the cluster hosts.

Watch an agent that works on the phēnix host, or approve each command that
changes something. Give an agent that works on its own no shell on the phēnix
host. Give it the [REST API](api.md), and the token of a user whose
[role](user-administration.md#roles) allows only what the task needs.

A role limits a token only when the server has authentication on, which is
the [`enabled` mode](user-administration.md#enabled-mode): `phenix ui` runs
with `ui.jwt-signing-key` set. When that setting is empty, which is the
default, every API request acts as a Global Admin, with or without a token.
With authentication on, create the user and the token on the phēnix host:

```bash
# A user that can see the lab-* experiments and control their VMs. The
# resource name of a VM is <experiment>/<vm>, and a * does not cross the /.
printf '%s\n' "$PASSWORD" | phenix admin user create agent --role experiment-user --resource-names 'lab-*,lab-*/*' --password-stdin
# A token for that user, valid for 12 hours
TOKEN=$(phenix admin token create agent --lifetime 12h --description "AI agent")
```

These habits make an agent safer and more accurate. The skills teach them,
and you can ask for them too:

* **Dry runs.** Most commands that delete something, or that stop or kill a
  VM, take `--dry-run`. It does the checks, prints a `would <action> <item>`
  line for each change, and changes nothing. Have the agent show you that
  output first. On `experiment start` and `image build`, `--dry-run` has
  another meaning, which their help gives.
* **JSON output.** `-o json` gives the agent data to read in place of a
  table, with no color codes.
* **`phenix doctor` first.** When something fails,
  [`phenix doctor -p -x -o json`](doctor.md) reports what is wrong with the
  settings, the store, minimega, the host tools and the images. It changes
  nothing.
* **The API reference of your server.** A running server has the OpenAPI
  document of its own build at `/docs/openapi.yml`, and no token is needed to
  read it. An agent that reads that file doesn't guess a route.

## This Documentation for Agents

This site follows the [llms.txt](https://llmstxt.org) convention:

* <https://phenix.sceptre.dev/llms.txt> is an index of the pages.
* Each page is also there as Markdown: add `index.md` to its address, such
  as <https://phenix.sceptre.dev/latest/doctor/index.md>.
* <https://phenix.sceptre.dev/latest/llms-full.txt> is every page in one
  file. It is large.
