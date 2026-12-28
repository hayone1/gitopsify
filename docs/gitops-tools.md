# GitOps tools

gitopsify can generate repositories for Argo CD, Flux or plain Kustomize. Use `--tool`
to choose one. The manifests under `apps/` are the same for all of them.

## Plain Kustomize (`--tool none`)

Use this if you have another deployment tool, or want to apply the manifests yourself.

Each app is a Kustomization in `apps/<app>/envs/<env>`. Helm apps contain their values
and a `helmCharts:` entry. The `apply-<env>.sh` script applies all apps in order:

```sh
./gitops/apply-uat.sh --context uat --dry-run   # server-side dry run first
./gitops/apply-uat.sh --context uat
```

The script:

- Applies manifests with `kubectl` and server-side apply.
- Installs Helm apps with `helm upgrade --install` (Helm 3 or 4).
- Waits for CRDs, operators and webhooks to be available before it applies the apps that
  need them.
- Passes `--context` and `--kubeconfig` to both tools.

If you do a dry run on an empty cluster, some waves fail because they need objects from
earlier waves. The script reports these and continues.

## Argo CD (`--tool argocd`)

```text
argocd/bootstrap/        the pinned Argo CD install, plus the settings the apps rely on
argocd/<env>/root.yaml   the one Application you apply
argocd/<env>/apps/       what root.yaml syncs: an AppProject and the apps
```

Use `--pattern` to choose how the Applications are generated:

| Pattern | Generates | Good for |
|---|---|---|
| `app-of-apps` (default) | One Application per app, ordered with sync waves | Most migrations |
| `applicationset` | One ApplicationSet per environment over `argocd/<env>/config/*.json`, ordered with progressive syncs | Many similar apps, central control |
| `single` | One Application over every app | Small clusters |

With `single`, Helm apps are rendered by the Helm support in Kustomize. If the templates
of a chart do not set a namespace, the rendered objects have no namespace, and the
Application has no destination namespace either. For such charts, use `app-of-apps`, or
set `helm.mode: manifests` for them.

Helm apps are multi-source Applications that take the chart from its repository and the
values from Git. Applications are named `<env>-<app>`, so that one Argo CD can manage
several environments. The AppProject is called `gitopsify-<env>` unless you set
`--project`.

Applications use server-side apply, automated sync with self-heal, and retries with
backoff. `CreateNamespace` is only set if the Namespace is not exported.

The generated Argo CD install changes two default settings:

- It restores the health check for `Application` objects, which Argo CD removed in 1.8.
  Without it, sync waves have no effect with the app-of-apps pattern.
- It uses annotation-based resource tracking, so that the
  `app.kubernetes.io/instance` labels set by charts do not confuse Argo CD.

## Flux (`--tool flux`)

```text
clusters/<env>/flux-system/   the pinned Flux install, GitRepository and root Kustomization
clusters/<env>/apps/          one Kustomization per app, with dependsOn
apps/<app>/base/              for Helm apps: HelmRelease, HelmRepository/OCIRepository, values
```

The order of the apps is written as `dependsOn`. An app depends on its inferred
dependencies and on the apps of the previous wave. Apps that others depend on have
`wait: true`.

Helm values are stored in ConfigMaps that are generated from `values.yaml`. Each
environment can have an additional overlay.

## Bootstrapping

Use `gitopsify bootstrap` to install Argo CD or Flux in an environment and connect it to
your repository:

```sh
gitopsify bootstrap --env uat --git-token "$TOKEN" --wait              # HTTPS
gitopsify bootstrap --env uat --ssh-key deploy --known-hosts known_hosts --wait   # SSH
```

If there is no `gitopsify.yaml` in the current directory, add
`-c gitops/gitopsify.yaml` to use the copy that `generate` saved in the repository.

`bootstrap` does the following:

1. Installs the version that the generated repository pins. To choose another version,
   pass `--argocd-version` or `--flux-version` to `generate`.
2. Applies the settings that gitopsify needs, without taking over the fields of the
   upstream install.
3. Stores the credentials for the repository.
4. Applies the root object.
5. With `--wait`, waits until every app is synced and healthy.

It does not need access to the source cluster.

`--known-hosts` is required for Flux over SSH. Argo CD already knows the host keys of
GitHub, GitLab, Bitbucket and Azure DevOps. For any other host, pass `--known-hosts`.

Each Argo CD and Flux release supports certain Kubernetes versions. Flux 2.10 supports
Kubernetes 1.35 to 1.37, and Argo CD 3.6 is tested by its maintainers on 1.34 to 1.37. The
gitopsify tests with both also pass on Kubernetes 1.38. On Kubernetes 1.34, use
`--flux-version v2.9.6`.

To update an Argo CD or Flux that `bootstrap` installed, read the release notes of the new
version, set it in `gitopsify.yaml` or with `--argocd-version` or `--flux-version`, run
`generate` and push the result. Flux updates itself from Git. For Argo CD, run `bootstrap`
again with the same options as the first time, including `--ssh-key` and `--known-hosts`.
Use an up-to-date copy of the repository: `bootstrap` installs the version in that copy,
even if the cluster has a newer one. Apps that were synced before the update count as
synced for `--wait`, so check in Argo CD that they are refreshed afterwards.

### Clusters that already have Argo CD or Flux

`bootstrap` fails without changing the cluster if it has an Argo CD or Flux that
`bootstrap` did not install. The exception is a Flux that already syncs the generated
repository.

To use an existing Argo CD:

1. Add the generated repository to it.
2. If its `argocd-cm` or `argocd-cmd-params-cm` is missing settings from
   `argocd/bootstrap/`, add them. The order of the apps depends on them. After you change
   `argocd-cmd-params-cm`, restart the `argocd-applicationset-controller` Deployment.
3. Apply `argocd/<env>/root.yaml`. If Argo CD is not in the namespace `argocd`, set
   `output.argocd.namespace` before you generate.

Adding the generated repository to an existing Flux is not supported yet. Do not apply
`clusters/<env>/flux-system/gotk-sync.yaml` to such a cluster. It contains a
`GitRepository` and a `Kustomization` named `flux-system`, which are also the names that
`flux bootstrap` uses. Flux would switch to the generated repository and delete the
objects that it deployed from the previous one.

Until this is supported, you can generate plain manifests with
`--tool none --helm-mode manifests`, copy the apps to the repository that Flux syncs, and
add a Flux `Kustomization` for each of them. Flux cannot build the Helm apps that
`--tool none` generates in the other Helm modes. In this mode, Helm apps are no longer
Helm releases, and you have to set the order of the apps yourself. For Secrets that are
encrypted with SOPS, add `spec.decryption` to the Kustomizations and create the Secret with
the key.

`--replace-existing` installs over an Argo CD or Flux in the same namespace, for example
one that you installed with the `kubectl` commands in the generated README. If that Flux
syncs another repository, it deletes the objects that it deployed from there. An
installation in another namespace is never replaced.

## Status

```sh
gitopsify status --env uat
gitopsify status --env uat --wait --timeout 15m   # in CI
```

As with `bootstrap`, add `-c gitops/gitopsify.yaml` if there is no `gitopsify.yaml` in the
current directory.

`status` lists all the Applications, or all the Kustomizations and HelmReleases, that are
in the generated repository. It shows the sync state, the health and the first error of
each one. Objects that do not exist yet are shown as Missing.

For an Argo CD app that is not healthy, `status` also shows which resource causes the
problem, for example an HPA without metrics, an unbound PVC, an Ingress without an address
or pods that are not ready.

Use `--wait` with `status` or `bootstrap` to wait until every app is synced and healthy.
It stops early if everything is synced but some apps stay Degraded.

In some clusters, not all resources can become healthy, for example because there is no
ingress controller. Use `--wait-for synced` there. gitopsify then waits until Argo CD has
applied everything, and reports the health without waiting for it.

## Regenerating

Run `generate` again after the source cluster or your `gitopsify.yaml` changes. Files that
gitopsify generated before and no longer produces are removed. Files that you added are
kept. See
[Regenerating into an existing repository](concepts.md#regenerating-into-an-existing-repository)
for details.

Commit the result like any other change. We recommend that you use a pull request.
