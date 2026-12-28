---
name: gitopsify-takeover
description: Have Argo CD or Flux take over a running Kubernetes cluster in place with gitopsify, without restarting or deleting anything. Covers generate --adopt, getting a clean diff, removing Helm release records, bootstrap, verifying that no pod restarted, and turning pruning on later. Use when the target of the migration is the cluster the objects already run in.
---

# In-place takeover

Use this skill when Argo CD or Flux should manage a cluster that already runs the
objects. The first sync should not delete anything or restart any pods. It should
only correct differences that the person has agreed to, for example drift on a Helm
release.

## 1. Generate with takeover settings

```sh
gitopsify generate --context prod --env prod=prod --tool argocd --adopt \
  --repo-url <url> --secrets sealed-secrets
```

`--adopt` changes the generated configuration as follows:

- Automated pruning is turned off for Argo CD. Flux keeps `prune: true`, because it
  only prunes objects that it applied itself.
- Objects are applied with server-side apply, without migrating client-side fields
  (`ClientSideApplyMigration=false`).
- PVCs, PVs, Namespaces and CRDs are never pruned or deleted
  (`adopt.protectKinds`).
- Flux Helm drift detection is set to `warn`.
- Portability warnings are skipped, because the environment stays the same.

The options are saved in `gitops/gitopsify.yaml`, which the following commands read.
Only leave out `-c` if your own `./gitopsify.yaml` contains the same options
(`output.tool`, `adopt.enabled`, `secrets.strategy` and `environments`). Kubeconfig
paths and tokens are not saved, so pass those flags again.

## 2. Prove the first sync is a no-op

```sh
gitopsify diff -c gitops/gitopsify.yaml --env prod
```

Find the reason for every change (`~`) and every object that is only in Git (`+`):

- Helm drift, when someone ran `kubectl edit` on an object from a chart. Add the live
  value to the Helm values to keep it, or accept that the value from Git is applied.
- Fields owned by a controller that were removed by the cleaner. Add the field
  manager to `clean.controllerManagers` or the field to a transform, then generate
  again.
- Objects that are only in Git (`+`). This is expected for generated SealedSecrets.
  For anything else, the export picked up something new.

Repeat this until the diff only shows changes that the person agreed to. In CI,
`gitopsify diff -c gitops/gitopsify.yaml --env prod --exit-code` fails if anything would change.

## 3. Record the baseline

Save the pod UIDs, so that you can check afterwards that nothing restarted:

```sh
kubectl --context prod get pods -A -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name,UID:.metadata.uid --no-headers | sort > pods-before.txt
```

Don't compare the `generation` of Deployments. Kubernetes 1.37 increases it when the
tracking annotation is added, even though there is no rollout.

## 4. Retire stale Helm release records (Argo CD and plain manifests)

Argo CD renders charts itself, so the Helm release records in the cluster become out
of date and a later `helm upgrade` would conflict with Argo CD. Keep the records if
you use Flux, because HelmReleases reuse them.

```sh
gitopsify adopt -c gitops/gitopsify.yaml --env prod --dry-run
gitopsify adopt -c gitops/gitopsify.yaml --env prod --helm-records backup-delete
```

The last command asks for confirmation and writes backups to `.gitopsify-backup/`.

## 5. Push, bootstrap, watch

Push the repository with the `gitopsify-git-remote` skill. Then, with the person's
go-ahead, run:

```sh
gitopsify bootstrap -c gitops/gitopsify.yaml --env prod --wait
gitopsify status -c gitops/gitopsify.yaml --env prod
```

If Argo CD already runs in the cluster, don't install a second instance: add the
repository to it and apply only `argocd/<env>/root.yaml`.

If Flux already runs in the cluster, generate with `--existing-flux` into a new output
directory and repository, then run `bootstrap`. It only adds the repository to that Flux.
Pass `--flux-namespace` if Flux is not in `flux-system`. Never apply
`clusters/<env>/flux-system` to such a cluster: Flux would switch to the new repository and
delete what it deployed from the old one. Never pass `--replace-existing` to `bootstrap` unless the
person asks for it.

## 6. Verify nothing restarted

```sh
kubectl --context prod get pods -A -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name,UID:.metadata.uid --no-headers | sort > pods-after.txt
diff pods-before.txt pods-after.txt   # only expected changes, such as a drifted Helm Deployment rolling back
```

## 7. Later: turn pruning on

Wait until the apps have synced without problems for a while and the person agrees.
Pruning deletes objects that are in the cluster but not in Git, so first check that
nothing important is missing from Git. Use the "orphaned resources" view of Argo CD or
`gitopsify scan` for this.

Then set `prune: true` in the files in `argocd/<env>/apps/`, review the change and push.
Flux already prunes.

Don't run `generate` again to do this. It skips objects that Argo CD or Flux manages, so it
would remove the apps from the repository, and the GitOps tool could then delete them.

## Rollback

You can undo a takeover because nothing was deleted. Suspend the GitOps tool with
`argocd app set <app> --sync-policy none` or `flux suspend kustomization --all`. If
Helm should manage a release again, restore its records from
`.gitopsify-backup/helm-records` with `kubectl apply -f`.
