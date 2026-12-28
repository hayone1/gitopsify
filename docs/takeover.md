# Taking over a running cluster

This guide explains how to manage an existing cluster with Argo CD or Flux, without
downtime. The goal is that the first sync does not change anything, except for changes
you have reviewed.

## 1. Generate with `--adopt`

```sh
gitopsify generate --context prod --env prod=prod --tool argocd --adopt --repo-url ...
```

`--adopt` changes the output in these ways:

- Automated pruning in Argo CD is turned off, so that objects missing from the export are
  not deleted. Pruning stays on for Flux, because Flux only prunes objects that it applied
  itself.
- Objects are applied with server-side apply and `ClientSideApplyMigration=false`, so that
  the first sync does not remove fields that are owned by `kubectl apply` and other tools.
- PVCs, PVs, Namespaces and CRDs are never pruned or deleted. You can change this list in
  `adopt.protectKinds`.
- With Flux, objects have the annotation `kustomize.toolkit.fluxcd.io/ssa: Merge`, for the
  same reason. Fields that you later remove from Git stay in the cluster until you also
  remove this annotation.
- Helm drift detection in Flux is set to `warn`.
- Portability warnings are skipped, because the environment does not change.

## 2. Review the diff

`generate` saves the options you used in `gitops/gitopsify.yaml`. Pass this file to the
commands that follow. The only connection settings in it are contexts, so pass flags such
as `--kubeconfig` again:

```sh
gitopsify diff -c gitops/gitopsify.yaml --env prod
```

`diff` does a server-side dry-run of every generated object against the cluster. It uses
a new field manager, in the same way as the first sync.

Check every `~` line. The most common cause is Helm drift, where someone changed an object
of a chart by hand and the sync would reset it. To keep the change, add it to the values.

Repeat this until the diff only shows changes that you expect. In CI, use `--exit-code`
to fail if anything would change.

## 3. Remove old Helm records

Argo CD renders charts itself and does not update Helm's release records. If someone
later runs `helm upgrade`, it would conflict with Argo CD. To prevent this, back up
and delete the records:

```sh
gitopsify adopt -c gitops/gitopsify.yaml --env prod --dry-run
# backs up to .gitopsify-backup/ first
gitopsify adopt -c gitops/gitopsify.yaml --env prod --helm-records backup-delete
```

Flux HelmReleases continue to use the records, so `adopt` does not change them.

## 4. Bootstrap and verify

If the cluster already has Argo CD or Flux, read
[Clusters that already have Argo CD or Flux](gitops-tools.md#clusters-that-already-have-argo-cd-or-flux)
first.

Save the pod UIDs, run `bootstrap`, and compare the UIDs afterwards:

```sh
kubectl get pods -A -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name,UID:.metadata.uid --no-headers | sort > before.txt
gitopsify bootstrap -c gitops/gitopsify.yaml --env prod --wait
kubectl get pods -A -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name,UID:.metadata.uid --no-headers | sort > after.txt
diff before.txt after.txt
```

Only the workloads that you agreed to change should be different, for example a Helm
release with drift that was reset. The gitopsify tests do the same comparison on kind and
k3s.

Do not use the `generation` of Deployments for this check. In Kubernetes 1.37 it increases
when Argo CD adds its tracking annotation, even though nothing is rolled out.

## 5. Turn on pruning

For Argo CD, `--adopt` turns automated pruning off. When the apps have synced without
problems for a while, set `prune: true` in the files in `argocd/<env>/apps/`, review the
change and push it. For Flux, pruning is already on.

Do not generate the repository again for this. Objects that Argo CD or Flux manages are
skipped by default, so the apps would be missing from the output. `generate` stops with an
error if it would remove them. See
[Clusters that Argo CD or Flux already manage](scheduled-sync.md#clusters-that-argo-cd-or-flux-already-manage).

From then on, deleting a file from Git deletes the object from the cluster.

## Rolling back

The takeover does not delete any workloads, so you only need to stop the GitOps tool. For
Argo CD, run `argocd app set <app> --sync-policy none`. For Flux, run
`flux suspend kustomization --all`.

To manage a release with Helm again, restore its records from
`.gitopsify-backup/helm-records` with `kubectl apply -f`.
