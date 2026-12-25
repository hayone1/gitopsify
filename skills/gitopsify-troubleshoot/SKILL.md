---
name: gitopsify-troubleshoot
description: Diagnose and fix Argo CD Applications or Flux Kustomizations and HelmReleases that don't sync or aren't healthy after a gitopsify migration. Covers missing CRDs, webhooks that aren't ready, absent namespaces, StorageClasses or Secrets, immutable fields, chart pull and Git authentication errors. Use when gitopsify status, bootstrap --wait or the GitOps tool's UI shows failures.
---

# Troubleshooting a migration after bootstrap

Start with `gitopsify status`. It shows the resource that prevents an app from being
healthy, for example an HPA without metrics, an unbound PVC, an Ingress without an
address, or pods that are not ready. Then look at the objects of the GitOps tool with
`kubectl`.

With `--wait`, the command stops early if apps stay Degraded. If the cluster doesn't
have an ingress controller or metrics server, use `--wait-for synced`. It waits until
Argo CD has applied everything and doesn't check health.

`status` reads `gitopsify.yaml` from the current directory. If there is none, or the
repository was generated with other flags, add `-c <output>/gitopsify.yaml`
(`gitops/gitopsify.yaml` by default).

```sh
gitopsify status --env uat                    # all apps, with the first error
kubectl --context uat -n argocd get applications
kubectl --context uat -n argocd describe application <env>-<app>   # conditions, operation state
kubectl --context uat -n flux-system get kustomizations,helmreleases -A
kubectl --context uat -n flux-system describe kustomization <app>
kubectl --context uat get events -A --sort-by=.lastTimestamp | tail -30
```

If you can, fix the cause in `gitopsify.yaml` and generate again. Don't edit generated
files, because the next `generate` overwrites the changes. Files that the person adds
by hand are kept.

## Common failures

| Symptom | Cause | Fix |
|---|---|---|
| `no matches for kind X` / `the server could not find the requested resource` | The CRD isn't installed (yet) | If the operator is migrated, wait for its wave. Argo CD apps that need the CRDs of another app get `SkipDryRunOnMissingResource`. If it is not migrated, install the operator or include it (`-r helm/<ns>/<release>`) |
| `failed calling webhook ... connection refused` | The operator's webhook isn't ready | This usually resolves on its own, because apps retry with backoff. If it doesn't, check the pods of the operator and make sure that it is in an earlier wave (`--wave operator=-5`) |
| `namespaces "x" not found` | The Namespace isn't migrated and the app doesn't create it | Include the namespace, or check that the namespaces app has synced |
| `storageclass ... not found`, PVC `Pending` | The StorageClass names are different | Use `--storage-class old=new` (per environment in `transforms`), or create the class |
| Pods `CreateContainerConfigError` / `ImagePullBackOff` | A Secret or pull secret wasn't created | See "Secrets that need action" in the report, and use the `gitopsify-secrets` skill |
| `field is immutable` | An existing object has a different selector, Job template or PVC spec | In a new cluster, delete the conflicting object. In a takeover, change Git to match the live value |
| `metadata.annotations: Too long` | A large CRD was applied with client-side apply | Keep `serverSideApply` on, which is the default |
| Argo CD `ComparisonError ... authentication required` | The repository credentials are missing or wrong | Check the `gitopsify-repo` Secret, and use the `gitopsify-git-remote` skill |
| Argo CD Helm app: `chart not found` / 401 from an OCI registry | The chart repository is private | Add the repository and its credentials to Argo CD (`argocd repo add ... --type helm [--enable-oci]`) |
| Flux HelmRelease `install retries exhausted` | The chart fails with these values | Run `kubectl describe helmrelease`, and run `helm template` on the chart with `apps/<app>/.../values.yaml`. Then fix the values or transforms |
| Flux `dependency 'flux-system/x' is not ready` | An app that it depends on failed | Fix that app first. The apps that depend on it then continue |
| App `OutOfSync` forever with no error | A controller or webhook rewrites a field Git sets | Add an ignore rule in the tool, or remove the field from Git with a `remove` transform |
| Workloads run but traffic fails | DNS, certificates, load balancer IPs or firewalls | These are outside Kubernetes. Check the cutover tasks in `MIGRATION_REPORT.md` |

## When to stop and ask

Deleting objects, force-syncing with replace and turning pruning on can cause data
loss or outages. Explain what you want to run and why, and wait for a yes.
