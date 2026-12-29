# AI Agents

An AI coding agent, such as Claude Code, Codex, GitHub Copilot, Cursor or Gemini CLI, can write phēnix configs, run experiments and find out why one failed. The phēnix repository has two [agent skills](https://agentskills.io) that teach an agent how: a skill is a folder of instructions that the agent reads when your request matches its description.

| Skill                                                                                        | What it covers                                                                                                                              |
| -------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------- |
| [`phenix`](https://github.com/sandialabs/sceptre-phenix/tree/main/skills/phenix)             | Topology, Scenario and Experiment configs, experiments and their VMs, `phenix workflow apply`, the REST API, user apps, and troubleshooting |
| [`phenix-image`](https://github.com/sandialabs/sceptre-phenix/tree/main/skills/phenix-image) | Image configs, build scripts and overlays, and failed image builds with `phenix image`                                                      |

The skills hold what the help and this documentation don't say, such as the mistakes that give no error. For everything else they send the agent to `phenix <command> --help` and to these pages.

## Install the Skills

Use the method that fits your agent. The methods can install different versions of the skills: see [Match the Skill Version to Your phēnix Version](#match-the-skill-version-to-your-phenix-version).

### GitHub CLI

The GitHub CLI (2.90 or later) installs a skill for any agent it knows. `gh skill` is a preview feature. `--scope user` installs for all your projects, and without it the skill goes into the current repository:

```bash
gh skill install sandialabs/sceptre-phenix phenix --agent claude-code --scope user
gh skill install sandialabs/sceptre-phenix phenix-image --agent claude-code --scope user
```

`gh skill install --help` lists the agents. `gh skill update` updates the skills later, except a skill that you installed with `--pin`.

### Claude Code Plugin

Claude Code (2.1.275 or later) installs both skills as one plugin:

```text
/plugin install phenix --marketplace sandialabs/sceptre-phenix
```

### The `skills` CLI

The `skills` CLI (Node.js 22.20 or later) installs into the current project, or for all your projects with `-g`. It sends anonymous usage data unless you set `DISABLE_TELEMETRY=1`:

```bash
npx skills add sandialabs/sceptre-phenix
```

### By Hand

Copy `skills/phenix` and `skills/phenix-image` from the repository into the skills directory of your agent, such as `~/.claude/skills/` for Claude Code.

### Match the Skill Version to Your phēnix Version

Each version of a skill describes the phēnix version of the same commit. A skill version that is newer than your phēnix version can name a flag that your phēnix version doesn't have. `phenix version` prints your release, such as `v2026.12.02`, or the branch and commit of your build. Releases from `v2026.08.26` on have the `phenix` skill, and releases from `v2026.10.02` on have the `phenix-image` skill. Give the GitHub CLI the release or the commit of your phēnix version with `--pin`:

```bash
gh skill install sandialabs/sceptre-phenix phenix --pin v2026.12.02 --agent claude-code --scope user
```

A skill that you install with `--pin` stays at that version, so install it again after you update phēnix. Without `--pin`, the GitHub CLI installs the skills of the newest release. The other methods install the skills of the `main` branch. When a skill and `phenix <command> --help` disagree, the help is right.

## Give an Agent Safe Access

Warning

On the phēnix host, the `phenix` command needs no token and has no roles. An agent that can run it can delete every experiment. It can also send minimega any command through [`phenix mm`](https://phenix.sceptre.dev/latest/cli/mm/index.md), and minimega can run commands on the cluster hosts. The phēnix Docker container is no boundary: it runs privileged.

Watch an agent that works on the phēnix host, or approve each command that changes something. Also:

- **Use a host that you can lose**, such as a test host or a VM.
- **Name the commands to ask about first.** Some reach past one experiment: `phenix mm`, `phenix config delete all`, and `all` in place of an experiment name, such as `phenix experiment stop all`.
- **Ask for a dry run.** Most commands that delete something or stop a VM take `--dry-run`, but `experiment stop` doesn't. On `experiment start`, `experiment restart`, and `image build` it has another meaning: a restart with it still stops the experiment.

Give an agent that works on its own the [REST API](https://phenix.sceptre.dev/latest/api/index.md), and no shell. Give it the token of a user whose [role](https://phenix.sceptre.dev/latest/user-administration/#roles) allows only what the task needs. Before you create the token:

- Set `ui.jwt-signing-key`, which is the [`enabled` mode](https://phenix.sceptre.dev/latest/user-administration/#enabled-mode). With the empty default, a role limits nothing: every API request acts as a Global Admin.
- Set `ui.tls-cert` and `ui.tls-key`, or the token crosses the network in clear text.
- Keep the minimega socket and the minimega mesh port (9000 by default) out of the reach of the agent. [minimega has no authentication](https://sandia-minimega.github.io/minimega/articles/ai-agents/#give-an-agent-safe-access).

Then create the user and the token on the phēnix host:

```bash
# A user with the Experiment User role for the lab-* experiments and their
# VMs. The resource name of a VM is <experiment>/<vm>, and a * does not
# cross the /.
printf '%s\n' "$PASSWORD" | phenix admin user create agent --role experiment-user --resource-names 'lab-*,lab-*/*' --password-stdin
# A token for that user, valid for 12 hours
TOKEN=$(phenix admin token create agent --lifetime 12h --description "AI agent")
```

## This Documentation for Agents

This site follows the [llms.txt](https://llmstxt.org) convention:

- <https://phenix.sceptre.dev/llms.txt> is an index of the pages.
- Each page is also there as Markdown: add `index.md` to its address, such as <https://phenix.sceptre.dev/latest/doctor/index.md>.
- <https://phenix.sceptre.dev/latest/llms-full.txt> is every page in one file. It is large.
