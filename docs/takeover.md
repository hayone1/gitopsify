# Taking over a running cluster

This guide explains how to manage an existing cluster with Argo CD or Flux, without
downtime. The goal is that the first sync does not change anything, except for changes
you have reviewed.

## 1. Generate with `--adopt`

```sh
gitopsify generate --context prod --env prod=prod --tool argocd --adopt --repo-url ...
```

`--adopt`:

- turns Argo CD's automated **pruning off**, so nothing the export missed gets
  deleted (Flux keeps pruning on: it only prunes what it applied itself);
- applies with server-side apply and `ClientSideApplyMigration=false`, so
  fields that `kubectl apply` and other tools own aren't removed on the first
  sync;
- never prunes or deletes PVCs, PVs, Namespaces and CRDs
  (`adopt.protectKinds`);
- puts Flux's Helm drift detection in `warn` mode;
- skips portability warnings, since the environment doesn't change.

## 2. Review the diff

```sh
gitopsify diff --env prod
```

`diff` server-side dry-runs every generated object against the cluster, as a
new field manager, exactly like the first sync will. Check every
`~` line. The most common cause is Helm drift, where someone changed an object of a
chart by hand and the sync would reset it. To keep the change, add it to the values.
Repeat until the diff only shows changes you expect. In CI,
`--exit-code` fails when anything would change.

## 3. Remove old Helm records

Argo CD renders charts itself and does not update Helm's release records. If someone
later runs `helm upgrade`, it would conflict with Argo CD. To prevent this, back up
and delete the records:

```sh
gitopsify adopt --env prod --dry-run
gitopsify adopt --env prod --helm-records backup-delete   # backs up to .gitopsify-backup/ first
```

With Flux, HelmReleases keep using the records; `adopt` leaves them alone.

## 4. Bootstrap and verify

Note the pod UIDs, bootstrap, and compare:

```sh
kubectl get pods -A -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name,UID:.metadata.uid --no-headers | sort > before.txt
gitopsify bootstrap --env prod --wait
kubectl get pods -A -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name,UID:.metadata.uid --no-headers | sort > after.txt
diff before.txt after.txt
```

Only the workloads you agreed to change (such as a drifted Helm release rolling
back) should differ. gitopsify's own tests check exactly this, on kind and on
k3s. Don't judge by Deployment `generation`: Kubernetes 1.37 bumps it when Argo
CD adds its tracking annotation, without rolling anything out.

## 5. Later: turn pruning on

After the apps have synced cleanly for a while, remove `--adopt` (or set
`output.argocd.prune: true`), regenerate, review the diff and push. From then
on, deleting a file from Git deletes the object.

## Rolling back

No workloads were deleted, so you only need to stop the GitOps tool
(`argocd app set <app> --sync-policy none`, or `flux suspend kustomization
--all`) and, if Helm should manage a release again, restore its records from
`.gitopsify-backup/helm-records` with `kubectl apply -f`.
