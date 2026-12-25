# AI agents

gitopsify includes skills for AI coding agents. With these, an agent can help you with
the whole migration, including the steps that gitopsify does not do itself, such as
creating the repository on your Git host, installing controllers and loading Secrets
into a secret manager.

## Skills

| Skill | The agent helps you... |
|---|---|
| `gitopsify-migrate` | run a whole migration. This includes choosing a setup (with recommended defaults and when to choose something else), checking access, scanning, generating, working through the report, pushing, preparing the target, bootstrapping and verifying |
| `gitopsify-git-remote` | create the repository on GitHub, GitLab, Azure DevOps, Bitbucket, Gitea/Forgejo, CodeCommit or a self-hosted server, push it, protect `main`, and set up a read-only deploy key or token |
| `gitopsify-cluster-access` | connect to EKS, GKE, AKS, OpenShift, Rancher, k3s and others, set up least-privilege ServiceAccounts, and fix connection errors |
| `gitopsify-secrets` | choose a Secret strategy and set it up. This includes installing Sealed Secrets, setting up SOPS keys, and loading values into AWS, Google, Azure or Vault |
| `gitopsify-takeover` | let Argo CD or Flux take over a running cluster with a clean diff and no restarts |
| `gitopsify-troubleshoot` | fix apps that do not sync after bootstrap |
| `gitopsify-export` | export Grafana (or another tool with a provider) to Terraform or Crossplane with `gitopsify export` |

The skills recommend a default for each decision and also cover the alternatives. They
instruct the agent to ask before it changes a cluster or creates repositories or keys,
to never print Secret values and to never change the source cluster.

## Installation

### Any agent

You can install the skills from the gitopsify binary. They match the version of the
binary.

```sh
gitopsify skills install                          # ~/.agents/skills and ~/.claude/skills
gitopsify skills install --agent copilot --project   # .github/skills in this repository
gitopsify skills install --dir ~/my-agent/skills
gitopsify skills list
```

Use `--agent` to choose the agent, and `--project` to install the skills in the current
project instead of your home directory:

| `--agent` | Directory (user / `--project`) | Read by |
|---|---|---|
| `agents` (also `codex`, `opencode`, `antigravity`) | `~/.agents/skills` / `.agents/skills` | Codex, Gemini CLI, Cursor, GitHub Copilot and others |
| `claude` | `~/.claude/skills` / `.claude/skills` | Claude Code (and Cursor, Copilot) |
| `copilot` | `~/.copilot/skills` / `.github/skills` | GitHub Copilot |
| `cursor` | `~/.cursor/skills` / `.cursor/skills` | Cursor |
| `gemini` | `~/.gemini/skills` / `.gemini/skills` | Gemini CLI |

If you run the command again, it replaces the gitopsify skills. Your other skills are not
changed.

### Claude Code plugin

```text
/plugin marketplace add hayone1/gitopsify
/plugin install gitopsify@gitopsify
```

### Gemini CLI extension

```sh
gemini extensions install https://github.com/hayone1/gitopsify
```

The extension also adds the `/gitopsify:migrate`, `/gitopsify:review`,
`/gitopsify:remote` and `/gitopsify:doctor` commands.

## Usage

Start a new session in an empty working directory and describe what you want to do. For
example:

> Move the shop and payments namespaces from the test cluster to uat with Argo CD.
> Our repositories are on Azure DevOps in the Platform project.

The agent asks for the information it cannot find itself and proposes a setup. It then
runs `gitopsify doctor` and `gitopsify scan`, and guides you through the remaining steps.

You can also call a skill by name, for example `/gitopsify:gitopsify-git-remote` in Claude
Code.

## Customizing the skills

The skills are Markdown files in the open Agent Skills format. You can find them in
[skills/](../skills). To adapt a skill to your organization, copy it to the skills
directory of your agent and edit it. For example, you can add your Git host, your secret
manager and your naming rules.
