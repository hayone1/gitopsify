---
name: gitopsify-cluster-access
description: Connect gitopsify to the source and target Kubernetes clusters with least privilege. Covers EKS, GKE, AKS, OpenShift, Rancher, k3s, kind, Talos, DigitalOcean, Teleport, OIDC logins, in-cluster ServiceAccounts and plain tokens. Use when gitopsify doctor, scan or bootstrap can't connect, is unauthorized or forbidden, or when setting up access for CI.
---

# Cluster access for gitopsify

gitopsify connects to clusters the same way kubectl does. It reads `KUBECONFIG`
or `~/.kube/config`, uses the current context, and runs the credential plugin
that the kubeconfig names. If `kubectl --context X get ns` works, `gitopsify
--context X` works too. Start with:

```sh
gitopsify doctor --context <source> --env uat=<target>
```

The output shows the server, how gitopsify authenticates and which user the API
server sees. It also shows whether that user can read everything in the source
cluster, and whether it can install Argo CD or Flux in the target cluster.

## Flags

The flags for the source cluster have the same names as in kubectl. The flags for
the environment that a command acts on have a `target-` prefix.

| Source | Target | |
|---|---|---|
| `--kubeconfig` (several files like KUBECONFIG) | `--target-kubeconfig` | |
| `--context` | `--target-context` or `--env uat=<context>` | |
| `--server` | `--target-server` | API server URL. If it is set on its own, the kubeconfig is ignored |
| `--token`, `$GITOPSIFY_TOKEN` | `--target-token`, `$GITOPSIFY_TARGET_TOKEN` | Never written to files |
| `--token-file` | `--target-token-file` | Read again when the file changes |
| `--client-certificate`, `--client-key` | `--target-client-*` | |
| `--certificate-authority`, `--insecure-skip-tls-verify`, `--tls-server-name` | `--target-*` | |
| `--as`, `--as-group`, `--as-uid` | `--target-as`, ... | Impersonation |
| `--proxy-url`, `--request-timeout` | `--target-*` | |
| `--in-cluster` | `--target-in-cluster` | The ServiceAccount of the pod |

In `gitopsify.yaml`, `source:` and `environments[].cluster:` accept the same
settings (`kubeconfig`, `context`, `apiServer`, `tokenFile`,
`certificateAuthority`, `impersonate`, ...). You can't put tokens in the file,
because it is copied into the repository.

## Getting a kubeconfig, per platform

| Platform | Command | Credential plugin |
|---|---|---|
| Amazon EKS | `aws eks update-kubeconfig --name <cluster> --region <r> [--alias src]` | `aws eks get-token` (AWS CLI v2). Refresh with `aws sso login` |
| Google GKE | `gcloud container clusters get-credentials <cluster> --region <r>` | `gke-gcloud-auth-plugin` (`gcloud components install gke-gcloud-auth-plugin`) |
| Azure AKS | `az aks get-credentials -g <rg> -n <cluster>` then `kubelogin convert-kubeconfig -l azurecli` | `kubelogin`. Use `-l spn` or `-l workloadidentity` in CI |
| OpenShift | `oc login --server=https://api.<cluster>:6443` | Token in the kubeconfig. Log in again when it expires |
| Rancher | Download the kubeconfig from the cluster page, or `rancher clusters kf <cluster>` | Rancher token |
| k3s / RKE2 | Copy `/etc/rancher/k3s/k3s.yaml` (`/etc/rancher/rke2/rke2.yaml`) and replace `127.0.0.1` with the server address | Client certificate |
| kind / k3d / minikube | Created automatically (`kind-<name>`, `k3d-<name>`, `minikube`) | Client certificate |
| Talos | `talosctl kubeconfig --nodes <ip>` | Client certificate |
| DigitalOcean | `doctl kubernetes cluster kubeconfig save <cluster>` | `doctl` |
| Teleport | `tsh kube login <cluster>` | `tsh` |
| OIDC (Dex, Keycloak, Okta, ...) | `kubectl oidc-login setup` (int128/kubelogin) | `kubectl oidc-login get-token`. Older kubeconfigs with `auth-provider: oidc` also work |

If the clusters are in different kubeconfig files, pass both with `--kubeconfig
a.yaml:b.yaml` or `KUBECONFIG=a.yaml:b.yaml`. Interactive logins such as SSO and
device codes can prompt on the terminal. With `--no-input` they fail, so log in
before you run gitopsify in CI.

## Least privilege

**Source:** gitopsify only needs read access. It uses `get` and `list` on the
objects that are migrated, including Secrets unless you use `--secrets skip`. To
create a separate ServiceAccount for it:

```sh
kubectl --context src create serviceaccount gitopsify-reader -n kube-system
kubectl --context src create clusterrolebinding gitopsify-reader --clusterrole=view --serviceaccount=kube-system:gitopsify-reader
# The view role excludes Secrets. Add a read rule for Secret strategies other than skip:
kubectl --context src create clusterrole gitopsify-secrets-reader --verb=get,list --resource=secrets
kubectl --context src create clusterrolebinding gitopsify-secrets-reader --clusterrole=gitopsify-secrets-reader --serviceaccount=kube-system:gitopsify-reader
kubectl --context src -n kube-system create token gitopsify-reader --duration=8h > source.token
gitopsify scan --server https://<api>:6443 --token-file source.token --certificate-authority ca.pem
```

The `view` role also excludes some other kinds, such as RBAC objects and custom
resources that are not aggregated to it. For a complete export, use a ClusterRole
with `get` and `list` on `*`
(`kubectl create clusterrole gitopsify-reader --verb=get,list --resource='*.*'`),
and remove the binding afterwards.

**Target:** `check` and `diff` need read access and server-side dry run
(`patch`). `bootstrap` needs cluster-admin once, to install CRDs and ClusterRoles.
After the bootstrap, the GitOps tool uses its own ServiceAccount, so nobody needs
to keep cluster-admin credentials.

## CI

- Use short-lived credentials if you can. Set up OIDC federation to the cloud
  (GitHub Actions to AWS, GCP or Azure), then run the kubeconfig command of the
  platform.
- Otherwise, store a ServiceAccount token from `kubectl create token` as a CI
  secret. Pass it with `GITOPSIFY_TOKEN` or `GITOPSIFY_TARGET_TOKEN`, and never on
  the command line.
- If gitopsify runs inside the cluster (in a Job), use `--in-cluster` for the
  source and `--target-in-cluster` for the target.
- Always pass `--no-input`.

## Errors and what they mean

| Error | Fix |
|---|---|
| `no kubeconfig found` | Set `KUBECONFIG` or `--kubeconfig`, or use `--server` with `--token` or `--client-certificate`, or use `--in-cluster` |
| `context "x" does not exist (contexts in the kubeconfig: ...)` | Use one of the listed contexts |
| `gets credentials by running "aws" ... install` | Install the plugin that the message names |
| `The credential plugin "..." failed` | Log in again with the command that the message names |
| `rejected the credentials` (401) | The token or certificate has expired. Log in again or issue a new token |
| `certificate isn't trusted` | Use `--certificate-authority`, or fix `certificate-authority-data`. Only use `--insecure-skip-tls-verify` for throwaway clusters |
| `doesn't name the address used to reach it` | `--tls-server-name <name in the certificate>` |
| `Can't reach ...` | Check the VPN, firewall and private endpoint, or use `--proxy-url` |
| `not allowed to list <kind>` (scan warning) | RBAC permissions are missing. See Least privilege |
| `The gcp/azure auth plugin has been removed` | The kubeconfig is old. Create it again with gcloud or `kubelogin convert-kubeconfig` |
