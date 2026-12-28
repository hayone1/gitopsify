---
name: gitopsify-migrate
description: Migrate a running Kubernetes cluster to a GitOps repository for Argo CD, Flux or plain Kustomize with the gitopsify CLI, from start to finish. Use when someone wants to gitopsify a cluster, put ClickOps or helm-installed apps into Git, copy an environment (test to uat or prod), rebuild a cluster from Git, or have Argo CD or Flux take over a running cluster. Also covers the steps around the CLI, such as choosing the setup, creating and pushing the Git repository, preparing the target cluster, Secrets, bootstrap and verification.
---

# Migrate a cluster to GitOps with gitopsify

gitopsify reads a running cluster and writes a GitOps repository. The repository
contains cleaned manifests, Helm releases as charts, apps in the right order, and
Argo CD or Flux configuration. Secrets are not written to Git in plain text. gitopsify
can also check the target cluster, show what the first sync will change, and install
Argo CD or Flux.

You run the migration together with the person. The CLI reads the cluster and
generates the files. You do the steps that need a decision, credentials or other
tools. These are choosing the setup, creating the remote repository, installing
prerequisites, handling Secrets, reviewing the report and verifying the result.

To export Grafana or another tool outside Kubernetes, use the `gitopsify-export`
skill.

## Ground rules

- Ask before every change. `scan`, `generate`, `check`, `diff`, `status` and
  `doctor` never change a cluster. `bootstrap`, `migrate`, `adopt`, `kubectl
  apply` and anything that creates repositories or keys make changes. Say exactly what
  will change and get a clear yes first, every time.
- Never change the source cluster. gitopsify only reads it. Don't "clean up" the
  source, because it is the rollback.
- Never print Secret values, never paste them into chat, and never commit `.secrets/`
  or a plain Secret. Use sealing or a secret manager if possible, and delete local
  copies when you are done.
- Use the least privilege. gitopsify needs read-only access to the source. The GitOps
  tool needs a deploy key or read-only token for a single repository.
- Migrate one environment at a time, and start with the least important one.
- When a step needs something that only the person can provide, such as a login, an
  approval or a password manager, stop and ask. Don't work around it.

## 1. Make sure the tools are there

```sh
gitopsify version || curl -fsSL https://raw.githubusercontent.com/hayone1/gitopsify/main/install.sh | sh
```

These tools are used for some steps:

- `git` to push the repository
- `helm` to render Helm apps, so that `diff` is exact for them
- `kubectl` to run the plain apply script
- `sops` and `age`, or `kubeseal`, only for those Secret strategies

## 2. Agree on the setup

Look up what you can first:

- The clusters and what runs in them, with `kubectl config get-contexts`,
  `kubectl get ns` and `helm list -A`
- Whether Argo CD (`kubectl get ns argocd`) or Flux (`kubectl get ns flux-system`)
  already runs in the target
- Which Git host the team uses, with `git remote -v` in their other repositories

Only ask what you can't find out. Ask it in one short round and include your
recommendation.

| Decision | Recommended | Alternatives and when |
|---|---|---|
| What to migrate | The namespaces of one team or product (`-n shop -n payments`) | The whole cluster, for disaster recovery or rebuilds. One app and what it needs (`-r deployment/shop/web`). Objects with a label (`-l app.kubernetes.io/part-of=shop`) |
| New cluster or takeover | New environment (uat or prod built from Git) | In-place takeover of the same cluster. See the `gitopsify-takeover` skill |
| GitOps tool | The one the team already runs. Otherwise, Argo CD for teams who want a UI, or Flux for platform teams who prefer Git and the CLI | `--tool none` writes Kustomize apps for any other tool (Rancher Fleet, Config Sync, their own pipelines) |
| Argo CD pattern | `app-of-apps` | `applicationset` for many similar apps with central control, `single` for very small clusters |
| Environments and layout | `folder-per-env`, which uses one repository with `apps/<app>/base` and `envs/<env>` | `repo-per-env` when environments have different owners or access rules |
| Secrets | `sealed-secrets`, which works everywhere and needs no external service | `external-secrets` when a cloud secret manager or Vault exists, `sops` for Flux teams that already use age or KMS, `local` to create them by hand, `skip` to recreate them yourself. See the `gitopsify-secrets` skill |
| Git hosting | A private repository on the host that the team uses for code | Any other host. The `gitopsify-git-remote` skill covers GitHub, GitLab, Azure DevOps, Bitbucket, Gitea/Forgejo and CodeCommit |

Also ask what is different in each environment, such as hostnames, image registries,
storage and ingress classes, replica counts and cloud identities. Add a transform for
each difference. See [references/config-recipes.md](references/config-recipes.md).

## 3. Check access

```sh
gitopsify doctor --context <source> --env uat=<target-context> --tool argocd --repo-url <url>
```

Fix every ✗ before you continue. For connection and permission problems, use the
`gitopsify-cluster-access` skill. The remote repository can be missing at this point.
It is created in step 6.

## 4. Describe the migration

Create `gitopsify.yaml` in a working directory, outside of the output directory. Use
`gitopsify init --no-input <flags>` or write it by hand. The file records every
decision, so that you can repeat the run. Show it to the person.

```yaml
apiVersion: gitopsify.io/v1alpha1
kind: Migration
metadata:
  name: shop
spec:
  source: {context: test}
  scope: {namespaces: [shop, payments]}
  secrets: {strategy: sealed-secrets}
  output:
    tool: argocd
    repo: {url: https://github.com/acme/platform-gitops.git}
  environments:
    - name: uat
      cluster: {context: uat}
      transforms:
        - {type: replace, from: test.acme.io, to: uat.acme.io}
```

## 5. Scan, then refine

```sh
gitopsify scan --show-excluded
gitopsify scan --format yaml > scan.yaml   # for a closer look
```

Go through the result with the person:

- Apps and waves. Ask whether the grouping matches how they think of their apps. Change
  it with `grouping` and `ordering` (`--wave`, `--depends-on`).
- Helm releases. Each release should show a repository. If it shows `vendor` or
  `manifests`, find the real repository of the chart and set
  `helm.repositories.<chart>`. Look at `home` and `sources` in the chart, Artifact Hub
  and the team's docs.
- Excluded objects. Each one has a rule and a reason. Explain the ones that the person
  doesn't expect. Only disable a rule if there is a reason to.
- Warnings. These include Helm objects with drift, values that look like credentials,
  references to missing objects, and workloads pinned to nodes.

Change `gitopsify.yaml` and scan again until the result looks right.

## 6. Generate and review

```sh
gitopsify generate
```

Read all of `<output>/MIGRATION_REPORT.md` and work through it with
[references/report-warnings.md](references/report-warnings.md). Fix what you can in
the configuration, and write a short and specific list of manual tasks for the person
for the rest. Look at a few generated apps to check that they are readable and look
right.

Then create the remote repository and push to it. gitopsify only pushes to a remote
that exists, and uses the user's own Git credentials. Use the `gitopsify-git-remote`
skill to:

1. Create the repository on their host.
2. Push with `gitopsify generate --push` or `git push`.
3. Protect the default branch.
4. Create a read-only credential for the GitOps tool.

## 7. Prepare the target

```sh
gitopsify check --env uat
gitopsify diff --env uat
```

Fix the errors from `check` first. You often have to do the following. Get the
person's go-ahead for each one:

- Install what the report lists as missing. This can be an operator with CRDs that the
  apps need, an ingress controller, a CSI driver, the sealed-secrets controller or
  External Secrets Operator.
- Map StorageClasses and IngressClasses that don't exist in the target
  (`--storage-class standard=gp3`), or create them.
- Create the Secrets that the report lists, using the `gitopsify-secrets` skill.
- For a takeover, make sure that `diff` only shows changes that everyone expects.

## 8. Hand over to Argo CD or Flux

If the target has no GitOps tool yet:

```sh
gitopsify bootstrap --env uat --ssh-key deploy-key --known-hosts known_hosts --wait
# or: --git-token "$TOKEN" for HTTPS
```

If the target already runs Argo CD, don't install a second one. Add the repository to
the existing installation. After the person agrees, apply only `argocd/<env>/root.yaml`.

If the target already runs Flux, don't apply `clusters/<env>/flux-system`. Its objects have
the same names as those of `flux bootstrap`, so Flux would switch to the new repository
and delete what it deployed from the old one. gitopsify can't add its apps to
an existing Flux yet. Tell the person, and see
https://github.com/hayone1/gitopsify/blob/main/docs/gitops-tools.md#clusters-that-already-have-argo-cd-or-flux
for the alternatives.

`bootstrap` fails if it finds such an installation. Never pass `--replace-existing`
unless the person asks for it and knows that it replaces the installation.

If a hub Argo CD manages other clusters, register the cluster with `argocd cluster
add` and set `environments[].cluster.name` before you generate.

## 9. Verify

```sh
gitopsify status --env uat --wait
kubectl --context uat get pods -A | grep -v Running
```

Then check that the ingress hostnames respond, jobs have run and volumes are bound.
Compare the replica counts and images with the source. If something doesn't sync, use
the `gitopsify-troubleshoot` skill.

## 10. Finish

- Commit `MIGRATION_REPORT.md` and the configuration with the repository, and
  open a pull request (or write a summary) that lists the manual tasks left.
- Delete `.secrets/` and any key files from disk after they are loaded. Rotate
  credentials that were copied to a laptop.
- Suggest a CI job that builds every Kustomization, and a scheduled
  `gitopsify diff --env <env> --exit-code` to detect drift.
- For the next environment, add it to `environments`, generate again and repeat steps
  7 to 9.

## What gitopsify leaves to you on purpose

| Task | Why not the CLI | How |
|---|---|---|
| Create the remote repository, protect branches, add deploy keys | Each host is different, and it needs organization permissions | `gitopsify-git-remote` skill |
| Install operators, CSI drivers, ingress controllers in the target | This depends on the platform and is often managed by another team | Their Helm charts or the platform's add-on mechanism |
| Load Secret values into Vault or a cloud secret manager | It needs credentials for the secret manager, which gitopsify never has | `gitopsify-secrets` skill |
| Copy persistent volume data and images | gitopsify doesn't copy data | Use pv-migrate, `crane transfer-pvc` or Velero for volumes, and registry replication for images. Plan it with the person and do it before the cutover |
| DNS, certificates, load balancer IPs, firewall rules | These are outside Kubernetes | List them as cutover tasks |
| Enable pruning after a takeover | The person decides this after the first syncs have worked | `gitopsify-takeover` skill |

## Commands

| Command | Use |
|---|---|
| `gitopsify doctor` | Check that everything can be reached with enough permissions |
| `gitopsify init` | Create `gitopsify.yaml` |
| `gitopsify scan` | List what would be migrated, and what is skipped and why |
| `gitopsify rules` | List the built-in exclusion rules |
| `gitopsify generate [--push]` | Generate (and push) the repository |
| `gitopsify check --env E` | Check that the target is ready |
| `gitopsify diff --env E [--exit-code]` | Show what the first sync would change |
| `gitopsify adopt --env E` | Back up Helm release records before a takeover, and delete them with `--helm-records backup-delete` |
| `gitopsify bootstrap --env E [--wait]` | Install Argo CD or Flux and apply the root object |
| `gitopsify status --env E [--wait]` | Show the sync and health status of all apps |
| `gitopsify migrate` | Run generate, push, check and bootstrap in one command, for repeated runs |

Every command reads `./gitopsify.yaml` and accepts `--help`. Use `--no-input` to run
without prompts. The full documentation is at
https://github.com/hayone1/gitopsify/tree/main/docs.
