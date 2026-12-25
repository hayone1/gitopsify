# Working through MIGRATION_REPORT.md

The report has these sections, in this order:

1. A summary
2. The Helm releases and how each one is migrated
3. The apps and their waves
4. The Secrets that need action
5. Warnings
6. Every excluded object, with the rule that excluded it

Go through each section with the person. For every warning, either change
`gitopsify.yaml` and generate again, or write it down as a manual task. Explain all
warnings to the person.

## Helm releases

| Report says | Meaning | What to do |
|---|---|---|
| Mode `chart`, resolved by `config`/`local`/`artifacthub` | The chart is pulled from that repository | Check that the team trusts this repository. Artifact Hub can return a chart from somebody else, and the team may use a mirror. Pin it with `helm.repositories.<chart>` |
| `chart repository unknown; the chart is vendored from the release` | The chart was rebuilt from what Helm stored in the cluster and written to `apps/<app>/charts/` | Find the real repository (`home` and `sources` in `Chart.yaml`, the team's docs, `helm repo list` on their machines) and set `helm.repositories.<chart>`. Vendoring is a fallback, meant for in-house charts |
| `... has subcharts, so it can't be rebuilt; migrated as plain manifests` | The repository is unknown and the chart can't be rebuilt | Set `helm.repositories.<chart>` to keep it as a Helm release. Otherwise accept the manifests. The hooks of the release are not migrated |
| `differs from the chart's manifest at <fields>` | Someone edited the object after `helm install` (`kubectl edit`, `kubectl scale`, `kubectl set image`) | Decide with the person. Keep the edit by adding it to the values or a `set` transform, or accept that the GitOps tool resets it |
| `values key <path> looks like a credential` | The Helm values contain a password or token, and they are written to Git | Move it to a Secret that the chart can reference (with a value like `existingSecret`), or encrypt it. Never commit it as it is |
| `no deployed revision; using revision N (failed)` or `revision N (failed) is newer than the deployed revision` | The last upgrade didn't finish | Confirm which version should run, and set `helm.releases.<ns>/<name>.version` if needed |
| `skipped: installed in system namespace kube-system` | Releases in system namespaces are treated as part of the platform | Leave it out, unless the person installed it (metrics-server or an ingress controller, for example). In that case, set `helm.releases["kube-system/<name>"].include: true` |

## Object warnings

| Warning | What to do |
|---|---|
| `references <object>, which does not exist in the source cluster` | A workload uses a ConfigMap, Secret, ServiceAccount or PVC that is missing. An operator may create it at runtime, or the workload is already broken. Ask the person, then create it or add it to the manual tasks |
| `depends on <object>, which belongs to Helm release <x> that is not migrated` | Include that release (`-r helm/<ns>/<name>`), or make sure that the target has it |
| `is pinned to node <n>`, `selects node ... by hostname`, `requires specific nodes by name` | Node names are different in the target. Use node labels instead, with a `set` or `remove` transform per environment or by changing the source |
| `mounts hostPath`, `is a hostPath/local volume` | The data is on one node. Plan how to move it (pv-migrate, `crane transfer-pvc`, Velero, application backup), or use a StorageClass in the target |
| `is a statically provisioned <type> volume` | The PV uses existing storage, such as an NFS export or a cloud disk. You can keep it if the target can reach the same storage, which works for NFS. Otherwise exclude the PV with `scope.rules`, let a StorageClass provision a new volume, and restore the data |
| `is created from VolumeSnapshot <x>` | Create the snapshot in the target first, or remove the `dataSource` |
| `runs image <x> from a registry local to the source cluster` | Push the image to a registry that the target can pull from, then add an `image` transform (`--image-registry localhost:5000=ghcr.io/acme`) |
| `requests load balancer IP`, `has externalIPs` | The addresses belong to the source network. Change them for each environment with a `set` transform, or remove them |
| `is bound to an AWS IAM role (IRSA)` / `a Google service account` / `an Azure managed identity` | Create the identity in the target account, then add an `annotations` transform for each environment with its ARN, email or client ID |
| `scales ... on cpu utilization, but its container ... requests no cpu` | The HPA can't work, and doesn't work in the source either. Argo CD will show the app as Degraded. Add requests in the source or with a `set` transform on `spec.template.spec.containers[name=x].resources.requests.cpu` |
| `Secret data is written unencrypted` | This only happens with `--secrets plain --allow-plain-secrets`. Confirm with the person that it is intended |

## Inventory warnings

| Warning | What to do |
|---|---|
| `not allowed to list <kind>` | The source credentials can't read that kind, so none of these objects were migrated. Use credentials with more read access, or confirm with the person that they can be left out |
| `listing <kind> failed, so none are migrated` | A custom API failed, often because of a broken conversion webhook or an unavailable aggregated API. Fix it in the source, or accept that the kind is missing |
| `API group <x> is unavailable and was skipped` | An aggregated API (metrics-server, custom metrics) is down. This is usually not a problem |
| `app <x> is pinned to wave N but depends on apps in a later wave` | A `--wave` conflicts with a dependency that gitopsify detected, so the later wave was used. Fix the `--wave` |
| `ordering.dependsOn: ... unknown app` | There is a typo in `ordering.dependsOn`. The app names are in the Apps table |

## Secrets that need action

Each line has the name of a Secret, its type and keys, and what was done with it:

- `skip` did nothing.
- `local` wrote the Secret to `.secrets/`.
- `external-secrets` wrote an ExternalSecret, and the values have to be loaded into
  the secret manager.

Follow the `gitopsify-secrets` skill. Start with the registry pull secrets
(`kubernetes.io/dockerconfigjson`), because images can't be pulled without them.

## Excluded objects

The excluded objects are grouped by rule. Run `gitopsify rules` for a description of
each rule. Check these with the person:

- `scope`: The objects are outside of the selected namespaces or resources. Ask whether
  this is intended.
- `already-gitops-managed`: Argo CD, Flux or Config Sync already manages the objects
  from Git. gitopsify doesn't convert between tools.
- `platform-crds`, `system-namespaces`, `addon-managed`: The objects belong to the
  distribution or cloud, including the packaged add-ons of k3s. The target platform has
  its own.
- `system-served-registrations`: These are APIServices and webhooks with a server that
  runs in a system namespace, such as metrics-server and CNI webhooks. Migrating them
  without the server would break the API of the target. The target needs its own
  server.
- `completed-jobs`, `bare-pods`: These are one-off runs. If someone depends on a bare
  Pod, change it to a Deployment or Job first.
- `default-storageclass`: The target has its own default. Map classes with
  `--storage-class` if the names are different.

You can disable a rule with `--disable-rule <name>`, or override it for some objects
with `scope.rules`, where the first match wins. Only do this if there is a reason to,
and add the reason to the configuration (`reason:`).
