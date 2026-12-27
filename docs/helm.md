# Helm releases

By default, gitopsify exports each Helm release as a chart with the same version and
values.

## What gitopsify reads

Helm stores a record of every release revision in the cluster. The record is a Secret,
or a ConfigMap if you use `HELM_DRIVER=configmap`. gitopsify reads the newest deployed
revision and gets the following from it:

- The name and version of the chart.
- The values that you set, as shown by `helm get values`. The default values of the chart
  are not included.
- The rendered manifest, which shows which objects belong to the release.
- The files in the `crds/` directory of the chart. Helm installs these but does not list
  them in the manifest.

If a release is exported, its objects are not exported separately.

## Where the chart comes from

Helm does not record which repository a chart was installed from. gitopsify looks for the
repository in this order:

1. Your configuration, in `helm.repositories` or `--helm-repo chart=url`. The URL can
   start with `https://` or `oci://`.
2. The Helm repositories on your machine that you added with `helm repo add`. The
   repository must have the same version of the chart.
3. Artifact Hub, if you pass `--artifacthub`.

`scan` and `MIGRATION_REPORT.md` show which repository was found for each release, and
how. Check that it is the repository that your team trusts. We recommend that you set the
repositories in `gitopsify.yaml`, so that the result does not depend on the machine that
gitopsify runs on:

```yaml
spec:
  helm:
    repositories:
      ingress-nginx: https://kubernetes.github.io/ingress-nginx
      redis: oci://registry-1.docker.io/bitnamicharts
```

## How each release is written

Set `helm.mode` to choose how releases are written:

| `helm.mode` | Result |
|---|---|
| `auto` (default) | Uses `chart` if the repository is known, otherwise `vendor`, otherwise `manifests` |
| `chart` | The chart is pulled from its repository. See below |
| `vendor` | The chart is rebuilt from the release, written to `apps/<app>/charts/` and deployed from Git. Use this for in-house charts that are not published |
| `manifests` | The objects of the release are written as plain manifests, without Helm |

With `chart`, the output depends on the GitOps tool:

- Argo CD: a multi-source Application, with the chart from its repository and the values
  from Git.
- Flux: a HelmRelease with a HelmRepository or OCIRepository.
- Plain Kustomize: a Kustomization with `helmCharts:`, and an `apply_helm` line in the
  apply script.

Charts with subcharts cannot be rebuilt from a release, because Helm does not store the
subcharts. If the repository of such a chart is not known, the release is written as
manifests. Hooks are not exported in `manifests` mode.

You can set the mode for each release, and override the chart details:

```yaml
spec:
  helm:
    mode: auto
    releases:
      tools/inhouse: {mode: vendor}
      shop/legacy: {skip: true}
      kube-system/metrics-server: {include: true}   # releases in system namespaces are skipped otherwise
      data/redis: {repo: "oci://registry.acme.io/charts", version: "19.6.4"}
```

Values are written to `apps/<app>/base/values.yaml`. Values that differ per environment
are written to `apps/<app>/envs/<env>/values.yaml`. See
[Environments and transforms](environments.md).

## Drift

The objects of a release are sometimes changed by hand, for example with `kubectl scale`,
`kubectl set env` or `kubectl edit`. gitopsify compares every object of a release with the
manifest of the release and reports the fields that are different:

```text
Helm release podinfo/podinfo: Deployment.apps/podinfo/podinfo differs from the
chart's manifest at spec.template.spec.containers[name=podinfod].env; the GitOps
tool will reset it to the chart's value
```

To keep a change, add it to the values, or use a `set` transform on `values.<path>`.
Otherwise, the GitOps tool resets it on the first sync.

## Credentials in values

Helm values are written to Git. gitopsify reports values whose keys look like
credentials, such as `password`, `token` or `apiKey`. Move them into a Secret that the
chart can reference. Most charts have an `existingSecret` value for this. Then export
that Secret with a [Secret strategy](secrets.md).

## After the migration

Argo CD renders charts itself and does not use Helm's release records. If you take over a
cluster with Argo CD, run
`gitopsify adopt -c gitops/gitopsify.yaml --env <env> --helm-records backup-delete`, so
that a later `helm upgrade` does not conflict with Argo CD. If you generated with
connection flags such as `--target-kubeconfig`, pass them again. See [Takeover](takeover.md).

Flux HelmReleases upgrade the existing release in place and keep its history. You do not
need to clean up anything.

If Helm is installed, `gitopsify diff` renders Helm apps with `helm template` and the
generated values, so that the diff matches what will be applied.
