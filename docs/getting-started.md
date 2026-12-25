# Getting started

In this guide you will migrate a `test` cluster that was set up by hand to a new
`uat` cluster managed by Argo CD. It takes about 30 minutes.

gitopsify only reads from the source cluster. The target cluster is not changed
until step 7.

To use Flux instead of Argo CD, replace `--tool argocd` with `--tool flux`. The
other steps are the same.

## 1. Install and check access

```sh
curl -fsSL https://raw.githubusercontent.com/hayone1/gitopsify/main/install.sh | sh
gitopsify doctor --context test --env uat=uat
```

`doctor` connects to both clusters and shows which user you are authenticated as
and whether you have the required permissions. You need read access to all resources
in `test`, and cluster-admin in `uat` to install Argo CD. If a check fails, see
[Cluster access](authentication.md).

## 2. Create a configuration file

You can pass all options as flags, but we recommend a `gitopsify.yaml` so that you
can review the options and run the migration again. `gitopsify init` creates one for
you:

![gitopsify init](images/init.gif)

You can also write it by hand:

```yaml
apiVersion: gitopsify.io/v1alpha1
kind: Migration
metadata:
  name: shop
spec:
  source:
    context: test
  scope:
    namespaces: [shop, payments]      # leave out to take the whole cluster
  secrets:
    strategy: sealed-secrets
  output:
    tool: argocd
    repo:
      url: https://github.com/acme/platform-gitops.git
  environments:
    - name: uat
      cluster: {context: uat}
      transforms:
        - {type: replace, from: test.acme.io, to: uat.acme.io}
```

Every command reads `gitopsify.yaml` from the current directory, and flags
override it. [Configuration](configuration.md) lists every field.

## 3. Scan the cluster

```sh
gitopsify scan --show-excluded
```

`scan` reads the cluster and shows:

- **Apps**: the units Argo CD will sync, one per namespace and one per Helm
  release by default, with their sync wave.
- **Helm releases**: the chart, version, and where the chart is pulled from.
- **Excluded objects**: everything left out, with the rule and the reason.
  Pods owned by ReplicaSets, `kube-system`, finished Jobs, the default
  ServiceAccount and so on. `gitopsify rules` explains each rule.
- **Warnings**: things to look at, such as an object someone edited after
  `helm install`, or a workload pinned to a node that won't exist in `uat`.

Adjust `gitopsify.yaml` and scan again until you are happy with the result. See
[Concepts](concepts.md) for how gitopsify decides what to include.

## 4. Generate the repository

```sh
gitopsify generate
```

This writes `./gitops`:

```text
gitops/
├── MIGRATION_REPORT.md        what happened, and what needs your attention
├── README.md                  how to use this repository
├── gitopsify.yaml             the configuration, to regenerate it
├── apps/
│   ├── shop/base/…            clean manifests
│   ├── shop/envs/uat/…        what differs in uat
│   └── podinfo/base/values.yaml   a Helm release as chart values
└── argocd/
    ├── bootstrap/             the pinned Argo CD install and its settings
    └── uat/
        ├── root.yaml          the one object you apply
        └── apps/*.yaml        one Application per app, in sync waves
```

Read `MIGRATION_REPORT.md` before you continue. It lists the Secrets you need to
create, all warnings and all excluded objects. You can change `gitopsify.yaml` and
run `generate` as often as you like. Files that you added to `gitops/` yourself are
kept.

## 5. Push the repository

Create an empty repository on your Git host, then run:

```sh
gitopsify generate --push
```

gitopsify uses your own Git credentials to push. You need to create the
repository, branch protection and a read-only deploy key yourself. The `gitopsify-git-remote`
[agent skill](ai-agents.md) has the commands for GitHub, GitLab, Azure DevOps,
Bitbucket and others.

## 6. Check the target cluster

```sh
gitopsify check --env uat
gitopsify diff --env uat
```

`check` verifies that `uat` has the API versions, StorageClasses, IngressClasses and
Secret controllers that the apps need, and lists objects that already exist. Fix all
errors before you continue.

`diff` dry-runs every object against `uat` and shows what the first sync would
create or change. On a new cluster it is mostly `+`; on a cluster that already
runs these apps it should be nearly empty.

## 7. Install Argo CD

```sh
gitopsify bootstrap --env uat --ssh-key deploy-key --known-hosts known_hosts --wait
```

This installs the pinned Argo CD version in `uat`, registers your repository
with the key, applies `argocd/uat/root.yaml` and waits until every Application
is synced and healthy. For an HTTPS repository use `--git-token` instead of
`--ssh-key`. If your organization already runs Argo CD, skip `bootstrap` and
apply `root.yaml` to it yourself.

## 8. Check the status

```sh
gitopsify status --env uat
```

From now on you make changes in Git. To add a `prod` cluster, add it to
`environments`, run `generate` again and repeat steps 6 to 8.

## Tips

- `gitopsify migrate` runs `generate`, `check` and `bootstrap` in one command. Add
  `--push` to push the repository as well.
- `gitopsify generate -i` lets you pick apps from a list.
- `--tool none` generates Kustomize apps and an `apply-<env>.sh` script, for use with
  other deployment tools.
- `gitopsify scan --from-file dump.yaml` works on `kubectl get -A -o yaml`
  output when you can't reach the cluster.
