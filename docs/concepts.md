# Concepts

This page explains how gitopsify decides which objects of a cluster to export, and
how it writes them.

```text
read ─► Helm releases ─► what to migrate ─► what it needs ─► clean ─► check portability
     ─► group into apps ─► transform ─► Secrets ─► order ─► write
```

## Reading the cluster

gitopsify asks the API server which kinds exist, and then lists all objects of each kind.
The lists are read in parallel and in pages. Kinds that are never configuration, such as
Events and metrics, are not listed.

Transient errors are retried. If a custom API does not work, for example because the
conversion webhook of a CRD is down, gitopsify skips that kind with a warning and
continues.

gitopsify never writes to the source cluster. If you do not have access to it, you
can pass the output of `kubectl get -A -o yaml` with `--from-file`.

## Cleaning

`kubectl get -o yaml` also returns fields that were set by Kubernetes. gitopsify
removes:

- Runtime metadata, such as `uid`, `resourceVersion`, `managedFields`, `status`,
  `creationTimestamp`, `last-applied-configuration` and revision annotations.
- Values that the cluster allocated. These are Service `clusterIP`s and allocated
  `nodePort`s, PVC `volumeName`, injected `caBundle`s, the replica count of workloads
  that are scaled by an HPA, and the UID ranges that OpenShift assigns to namespaces.
- Defaults that the API server filled in, such as `dnsPolicy: ClusterFirst`, probe
  timings, `terminationMessagePath`, `revisionHistoryLimit` and many more.

There are two ways to remove defaults. By default (`clean.strategy: auto`), gitopsify
chooses one for each object:

- If every client that wrote the object used server-side apply, the `managedFields` of
  the object show exactly which fields were set by a person. gitopsify keeps only those
  fields.
- Otherwise, gitopsify removes the values that match a built-in table of Kubernetes
  defaults.

Use `--clean managed-fields` or `--clean heuristic` to always use the first or the second
way.

## Excluded objects

Some objects in a cluster should not be in Git. gitopsify has built-in rules to
exclude them. The report shows which rule excluded an object, and you can turn a rule
off with `--disable-rule`:

| Rule | Excludes |
|---|---|
| `system-namespaces` | `kube-system` and the namespaces of distributions and cloud platforms (GKE, AKS, OpenShift, Rancher, CNIs) |
| `gitops-namespaces` | The source cluster's own Argo CD and Flux |
| `owned-by-controller`, `generated-kinds` | ReplicaSets, Pods, Jobs of CronJobs, Leases, operator-created objects |
| `platform-crds` | CRDs of the distribution, cloud provider or CNI (k3s, EKS, GKE, Cilium, Calico, ...) |
| `helm-release-storage` | Helm's release records. The releases are exported as charts |
| `completed-jobs`, `bare-pods`, `terminating` | One-off runs and objects being deleted |
| `system-rbac`, `system-component-rbac` | RBAC of Kubernetes and platform components |
| `addon-managed`, `system-served-registrations` | Objects the platform's addon manager applies (GKE, EKS, AKS, k3s add-ons), and APIServices and webhooks whose server runs in a system namespace |
| `default-serviceaccount`, `platform-serviceaccounts`, `legacy-token-secrets` | Accounts and tokens every cluster creates itself |
| `cert-manager-secrets` | TLS Secrets that cert-manager will issue again |
| `helm-hooks` | Objects left by Helm hooks (`helm.sh/hook`). The chart runs the hooks again |
| `already-gitops-managed` | Objects Argo CD, Flux or Config Sync already manage |

Run `gitopsify rules` to list all of them. You can add your own include and exclude
rules in `scope.rules`. They take precedence over the built-in rules.

## Dependencies

You can export a single app (`-r deployment/shop/web`), a label (`-l team=shop`) or
some namespaces (`-n shop`). gitopsify then follows references to find the other objects
that are needed:

- The ConfigMaps, Secrets and ServiceAccount that a Deployment uses, and the Roles and
  bindings of the ServiceAccount
- PVCs and StorageClasses
- The Services that select its pods, and the Ingresses and Gateway routes to those
  Services
- HPAs, PDBs, NetworkPolicies and ServiceMonitors
- The Namespace, and the CRDs of custom resources

Use `--no-deps` to turn this off.

## Portability checks

Some objects only work in the source cluster. gitopsify shows a warning for:

- Workloads that are pinned to node names
- `hostPath` and local volumes
- Images from a registry that only the source cluster can reach
- Statically provisioned PVs
- Fixed load balancer IPs
- Cloud workload identities (IRSA, GKE and Azure Workload Identity)

Each warning says what to change, usually with a [transform](environments.md).

gitopsify also warns about HPAs that scale on CPU or memory utilization when the
containers have no CPU or memory request. These HPAs cannot scale in any cluster, and
Argo CD reports them as Degraded.

## Apps

Objects are grouped into apps. Each app becomes one Argo CD Application or one Flux
Kustomization. By default, gitopsify creates:

- One app for each Helm release.
- One app for each namespace, with all other objects of the namespace. Use
  `--group-by label` to create one app for each label value instead, or
  `--group-by single` to put everything in one app.
- An app called `crds`, an app called `namespaces` and an app called `cluster`.
  `namespaces` contains the Namespace objects, so that their labels, such as the Pod
  Security levels, are kept. `cluster` contains the other cluster-wide objects.

To put specific objects into an app of your own, use `grouping.apps`.

## Order

If a GitOps tool applies everything at once, some objects fail, for example custom
resources whose CRD does not exist yet. To avoid this, each app is assigned a phase
and a wave:

| Phase | Wave | Apps |
|---|---|---|
| `crds` | -30 | CustomResourceDefinitions |
| `namespaces` | -20 | Namespaces |
| `cluster` | -10 | ClusterRoles, StorageClasses, ... |
| `platform` | -5 | Apps that install CRDs, webhooks, APIServices, IngressClasses, StorageClasses |
| `apps` | 0 | Everything else |
| `custom-resources` | 10 | Apps that only hold custom resources |

An app that contains custom resources also depends on the app that installs their CRD.
This includes the SealedSecrets and ExternalSecrets that gitopsify writes in place of
Secrets.

You can add your own constraints with `--wave app=N` and `--depends-on app=a,b`. The
order is written as sync waves for Argo CD, and as `dependsOn` and `wait` for Flux.

## Output

| `--tool` | You get |
|---|---|
| `none` | Kustomize apps (base and per-environment overlays), Helm values, and an `apply-<env>.sh` script that applies everything in order |
| `argocd` | The same, plus Applications (app of apps, ApplicationSet or a single Application), an AppProject and a pinned Argo CD install |
| `flux` | The same, plus Flux Kustomizations and HelmReleases with their sources, and a pinned Flux install |

Every output contains a `MIGRATION_REPORT.md` and the `gitopsify.yaml` that it was
generated with. See [GitOps tools](gitops-tools.md) for details.

## Regenerating into an existing repository

gitopsify records which files it wrote, and their checksums, in `.gitopsify/`. When you
run `generate` again, it rewrites the files it generated and removes the ones it no
longer produces. If an object was deleted from the cluster, its file is deleted too.
Files that you added are not changed.

### Files that you changed

These settings control what happens to your own changes. You can also set them in
`spec.output.merge` in `gitopsify.yaml`:

| Files | Default | Options |
|---|---|---|
| Generated files that were edited by hand | Overwritten, with a warning that lists them | `--edited keep` keeps them and warns each time. `--edited fail` stops the run before anything is written |
| Files of yours in a place where gitopsify needs to write | The run stops | `--unmanaged overwrite` (or `--force`) replaces them. `--unmanaged keep` leaves them |
| Paths passed with `--keep` | Never written or removed | |

`--keep` takes globs such as `apps/web/envs/prod` or `**/values.yaml`. `*` matches
within a directory, and `**/` matches any number of directories.

When a file is kept, it no longer gets updates from gitopsify. If you can, put your
changes in separate files, for example an extra patch in an overlay, so that the
generated files stay up to date.

Use `--dry-run` to see what would change. New files are marked with `+`, changed files
with `~`, removed files with `-` and kept files with `=`.

### When the run stops

`generate` also stops in these cases:

- The output directory contains an environment that is not in the current configuration.
  Use `--force` to remove the environment.
- The output was generated from another cluster. gitopsify identifies the source cluster
  by the UID of its `kube-system` namespace, and records it in the output. Use `--force`
  to replace the output.

### The configuration in the output

The `gitopsify.yaml` in the output is the configuration for the next run. You can edit
it. `gitopsify generate -c gitops/gitopsify.yaml` writes into `gitops/`.

The file does not include settings that are specific to one machine. These are
kubeconfig paths, tokens, `--in-cluster` and the output directory.

To write into another repository, use `-o` with the path of your checkout, and
`--repo-path` with the directory of the output inside that repository.

### Encrypted Secrets

Sealed Secrets and Secrets encrypted with SOPS keep their ciphertext as long as the
source Secret does not change. Generating again from an unchanged cluster therefore
changes nothing in Git. To detect changes, gitopsify records a fingerprint of the
Secret's identity, its resourceVersion and the settings. The fingerprint does not include
the values.

Secrets are encrypted again in these cases:

- Secrets that are read from files (`--from-file`) are encrypted again on every run.
- All sealed Secrets are encrypted again after the key of the controller changes. By
  default, this happens every 30 days.

## Objects that already exist in the target

By default, gitopsify generates all objects. If some of them already exist in the
cluster of the environment, the first sync takes them over. `check` lists these objects
and shows what manages them.

Use `--existing` (`spec.adopt.existing`) to leave existing objects out of an environment.
gitopsify then reads the cluster of each environment while it generates:

| `--existing` | Left out of the environment |
|---|---|
| `include` (default) | Nothing |
| `skip-owned` | Objects that another tool manages there, such as an Argo CD application, Flux, a Helm release, kapp, Config Sync or an operator (a controller owner reference) |
| `skip` | Every object that exists there, so Git only adds what is missing (`--tool argocd` or `flux`) |

An existing Secret also counts for the SealedSecret or ExternalSecret that would create
it.

Objects that are managed by the Argo CD or Flux apps of this migration are never left
out, so they are kept when you generate again after the first sync.

An object that is left out is removed from the overlay of that environment with a delete
patch. Other environments keep it. Objects that are rendered by a Helm chart cannot be
left out individually, and are listed in the report. `check` and `diff` apply the same
rule.

## Adoption levels

You do not have to use all of gitopsify. Common stopping points are:

1. Inventory. Use `scan` to list what is not in Git yet.
2. Manifests. Use `generate --tool none` to get manifests for any tool.
3. GitOps configuration. Use `generate --tool argocd|flux`.
4. Running GitOps tool. Use `bootstrap` or `migrate` to install the tool and start
   syncing.
5. Takeover. Use `--adopt` for the cluster that you exported from. See
   [Takeover](takeover.md).
