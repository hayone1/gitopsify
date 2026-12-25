# Environments and transforms

You can generate multiple environments from one source cluster, for example `uat` and
`prod`. Shared manifests are written once, and each environment has an overlay with its
own hostnames, registries, storage classes and sizes.

## Defining environments

You can define environments with flags:

```sh
gitopsify generate --tool argocd --env uat=uat-context --env prod=prod-context --repo-url ...
```

or in `gitopsify.yaml`:

```yaml
spec:
  environments:
    - name: uat
      cluster: {context: uat}
    - name: prod
      cluster:
        context: prod
        server: https://kubernetes.default.svc   # where Argo CD deploys, as Argo CD sees it
```

If you do not define any, there is one environment called `default`.

The `cluster` settings tell gitopsify how to connect to the environment. They are used by
`check`, `diff`, `adopt`, `status` and `bootstrap`, and to fetch the Sealed Secrets
certificate. See [Cluster access](authentication.md) for all the settings.

`cluster.server` and `cluster.name` are different. They set the destination of the Argo
CD Applications. The default server is `https://kubernetes.default.svc`, which means that
Argo CD runs in the same cluster as the environment. If you have a central Argo CD that
manages several clusters, register the clusters with Argo CD and set `cluster.name`.

## Layouts

### Folder per environment

By default, all environments are in one repository:

```text
apps/web/base/                   shared manifests
apps/web/envs/uat/               a Kustomize overlay: the base plus uat's patches
apps/web/envs/prod/
apps/podinfo/base/values.yaml    Helm values every environment shares
apps/podinfo/envs/prod/values.yaml   only what prod changes
```

### Repository per environment

With `--layout repo-per-env`, gitopsify writes one self-contained directory for each
environment. Each directory is meant to be its own repository. Set the URLs in
`environments[].repoURL`. Use this layout if your environments have different owners or
access rules.

One branch per environment is not supported. The Argo CD and Flux maintainers
recommend against it.

## Transforms

Transforms change objects before they are written to the repository. Transforms in
`spec.transforms` apply to every environment and change the base. Transforms of an
environment are written as Kustomize patches or as a Helm values overlay for that
environment.

```yaml
spec:
  transforms:
    - {type: image, from: test.azurecr.io/, to: acme.azurecr.io/}
  environments:
    - name: prod
      transforms:
        - {type: replace, from: test.acme.io, to: acme.io}
        - {type: storageClass, map: {standard: premium-ssd}}
        - {type: ingressClass, map: {nginx: alb}}
        - {type: set, target: {kinds: [Deployment], names: [api]}, path: spec.replicas, value: 3}
        - {type: set, target: {apps: [redis]}, path: values.replica.replicaCount, value: 3}
```

| Type | Fields | What it does |
|---|---|---|
| `replace` | `from`, `to`, `regex` | Replaces text in every string value (except names), in Secret data and in Helm values |
| `image` | `from`, `to` | Rewrites image prefixes in pod specs and Helm values (including `registry:` keys) |
| `storageClass` | `map` | Changes PVCs, PVs, StatefulSet volume claim templates and Helm `storageClass`/`storageClassName` |
| `ingressClass` | `map` | Changes `ingressClassName`, the `kubernetes.io/ingress.class` annotation and Helm `className`/`ingressClassName` |
| `namespace` | `map` | Changes object namespaces, Namespace names, RBAC subjects, webhook and APIService references, `*.<ns>.svc` names and Helm release namespaces |
| `set` | `path`, `value` | Sets a field, for example `spec.replicas`, `spec.template.spec.containers[name=web].image` or `metadata.annotations["a/b"]`. Use `values.<path>` for Helm values |
| `remove` | `path` | Removes a field |
| `jsonPatch` | `patch` | Applies RFC 6902 operations |
| `labels`, `annotations` | `set`, `remove` | Edits metadata. `remove` takes globs |

Every transform can have a `target` with `kinds`, `namespaces`, `names`, `labelSelector`
and `apps`. Without a `target`, the transform applies to everything. Set
`helmValues: false` to keep `replace` and `image` from changing Helm values.

There are flags for the most common transforms: `--replace`, `--image-registry`,
`--storage-class`, `--ingress-class` and `--namespace-map`.

A Kustomize patch cannot change the name or namespace of an object. If a transform of an
environment does this, the overlay of that environment contains full copies of the app's
objects instead of patches.

## What to change per environment

These settings usually differ between environments. The
[portability warnings](concepts.md#portability-checks) in the report point out most of
them.

| Setting | Transform |
|---|---|
| Hostnames in Ingresses, routes, config and Helm values | `replace` |
| Image registries | `image` |
| StorageClass and IngressClass names | `storageClass`, `ingressClass` |
| Replica counts and resources | `set` |
| Cloud identities (`eks.amazonaws.com/role-arn`, `iam.gke.io/gcp-service-account`, `azure.workload.identity/client-id`) | `annotations` |
| Fixed load balancer IPs | `remove` or `set` on `spec.loadBalancerIP` |
