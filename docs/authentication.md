# Cluster access

gitopsify connects to two kinds of clusters:

- The source cluster, which it exports from.
- The environments, or target clusters, which `check`, `diff`, `adopt`, `status` and
  `bootstrap` work with.

It connects to both in the same way as kubectl. It uses the same `KUBECONFIG` or
`~/.kube/config`, the same contexts and the same credential plugins. If this command
works:

```sh
kubectl --context test get namespaces
```

then `gitopsify --context test ...` works too.

If you have problems connecting, run `gitopsify doctor`. It shows which server it
reached, how it authenticated, which user the server identified you as and what you are
allowed to do.

## Choosing clusters

```sh
gitopsify scan --context test                       # the source
gitopsify check --env uat=uat-context               # an environment, by context
gitopsify check --env uat --target-kubeconfig ~/.kube/uat.yaml
```

You can combine several kubeconfig files in the same way as in `KUBECONFIG`, for example
`--kubeconfig ~/.kube/test.yaml:~/.kube/uat.yaml`.

You can also set the clusters in `gitopsify.yaml`, so that you do not have to repeat the
flags. `source` and the `cluster` of each environment take the same settings:

```yaml
spec:
  source:
    context: test
  environments:
    - name: uat
      cluster:
        kubeconfig: ~/.kube/uat.yaml
        context: uat-admin
```

## Connection options

The flags for the source cluster are the same as in kubectl. The flags for the target
cluster have a `target-` prefix.

| Source flag | Target flag | `gitopsify.yaml` | |
|---|---|---|---|
| `--kubeconfig` | `--target-kubeconfig` | `kubeconfig` | One file, or several separated like in `KUBECONFIG` |
| `--context` | `--target-context`, `--env name=context` | `context` | |
| `--server` | `--target-server` | `apiServer` | API server URL. Without `--kubeconfig`/`--context`, the kubeconfig is ignored entirely |
| `--token` | `--target-token` | (never) | Also `$GITOPSIFY_TOKEN` / `$GITOPSIFY_TARGET_TOKEN` |
| `--token-file` | `--target-token-file` | `tokenFile` | Re-read when it changes, for projected tokens |
| `--client-certificate`, `--client-key` | `--target-client-certificate`, `--target-client-key` | `clientCertificate`, `clientKey` | |
| `--certificate-authority` | `--target-certificate-authority` | `certificateAuthority` | |
| `--insecure-skip-tls-verify` | `--target-insecure-skip-tls-verify` | `insecureSkipTLSVerify` | Throwaway clusters only |
| `--tls-server-name` | `--target-tls-server-name` | `tlsServerName` | When you reach the server by an address its certificate doesn't name |
| `--proxy-url` | `--target-proxy-url` | `proxyURL` | `http://`, `https://` or `socks5://` |
| `--as`, `--as-group`, `--as-uid` | `--target-as`, ... | `impersonate`, `impersonateGroups`, `impersonateUID` | |
| `--in-cluster` | `--target-in-cluster` | `inCluster` | The ServiceAccount of the pod gitopsify runs in |
| `--request-timeout` | `--target-request-timeout` | `timeout` | For example `30s` |

> **Warning:** Do not put tokens in `gitopsify.yaml`. `generate` copies the file into the
> repository, so a `token:` field is rejected. Use `tokenFile`, the flag or the
> environment variable instead.

Paths can start with `~/`.

## Kubernetes platforms

| Platform | Get a kubeconfig | Credentials |
|---|---|---|
| Amazon EKS | `aws eks update-kubeconfig --name prod --region eu-west-1` | `aws eks get-token`. Log in with `aws sso login` when it expires |
| Google GKE | `gcloud container clusters get-credentials prod --region europe-west1` | `gke-gcloud-auth-plugin` (`gcloud components install gke-gcloud-auth-plugin`) |
| Azure AKS | `az aks get-credentials -g rg -n prod`, then `kubelogin convert-kubeconfig -l azurecli` | `kubelogin`. Use `-l spn` or `-l workloadidentity` in CI |
| OpenShift | `oc login https://api.prod.example.com:6443` | A token that expires. Log in again when it does |
| Rancher | Download the kubeconfig from the cluster page | A Rancher token |
| k3s, RKE2 | Copy `/etc/rancher/k3s/k3s.yaml` and replace `127.0.0.1` with the server's address | Client certificate |
| kind, k3d, minikube | Created by the tool | Client certificate |
| Talos | `talosctl kubeconfig --nodes 10.0.0.2` | Client certificate |
| DigitalOcean | `doctl kubernetes cluster kubeconfig save prod` | `doctl` |
| Teleport | `tsh kube login prod` | `tsh` |
| OIDC (Dex, Keycloak, Okta, Entra ID) | `kubectl oidc-login setup` | `kubectl oidc-login get-token`. Older kubeconfigs with `auth-provider: oidc` work too |

Interactive logins, such as SSO and device codes, can prompt you in the terminal. With
`--no-input` they fail instead of waiting for input, so log in before you run gitopsify.

## Least privilege

### Source cluster

gitopsify only needs to read the source cluster. The following commands create a
ServiceAccount that can read all resources, and use its token:

```sh
kubectl --context test create serviceaccount gitopsify-reader -n kube-system
kubectl --context test create clusterrole gitopsify-reader --verb=get,list --resource='*.*'
kubectl --context test create clusterrolebinding gitopsify-reader --clusterrole=gitopsify-reader \
  --serviceaccount=kube-system:gitopsify-reader
kubectl --context test -n kube-system create token gitopsify-reader --duration=8h > reader.token

gitopsify scan --server https://test.example.com:6443 --token-file reader.token --certificate-authority ca.pem
```

Delete the binding when you are done.

You can also use an account with fewer permissions. For example, the `view` role in
Kubernetes cannot read Secrets or RBAC. gitopsify then exports what the account can read,
and shows a warning for each kind that it could not read.

### Target clusters

`check` and `diff` need read access and permission to do server-side dry-runs.
`bootstrap` needs cluster-admin once, to install Argo CD or Flux. After that, the GitOps
tool uses its own ServiceAccount.

## Running in CI

- Always pass `--no-input`.
- Use short-lived credentials if you can. Federate the OIDC identity of your CI system to
  your cloud provider, and use the platform's command to get a kubeconfig.
- Otherwise, store a ServiceAccount token as a CI secret and pass it with
  `GITOPSIFY_TOKEN` or `GITOPSIFY_TARGET_TOKEN`. Do not pass it on the command line,
  where it is visible in process listings.
- In a Kubernetes Job, use `--in-cluster`, and `--target-in-cluster` if the target is the
  same cluster. In a pod without a kubeconfig, gitopsify uses the ServiceAccount of the
  pod automatically.

Flags take precedence over these environment variables, and the variables take precedence
over `gitopsify.yaml`. A flag also replaces a configured setting that it cannot be
combined with. For example, `--token` replaces `tokenFile`, and `--in-cluster` replaces
`context`.

```yaml
# GitHub Actions: report drift every night
- run: gitopsify diff --no-input --env prod --exit-code
  env:
    GITOPSIFY_TOKEN: ${{ secrets.TEST_CLUSTER_TOKEN }}
    GITOPSIFY_TARGET_TOKEN: ${{ secrets.PROD_CLUSTER_TOKEN }}
```

## Connection errors

gitopsify adds a hint to most connection errors. These are the common ones:

| Message | What to do |
|---|---|
| `no kubeconfig found` | Set `KUBECONFIG` or `--kubeconfig`, or use `--server` with `--token`/`--client-certificate`, or `--in-cluster` |
| `context "x" does not exist (contexts in the kubeconfig: ...)` | Use one of the listed contexts |
| `gets credentials by running "gke-gcloud-auth-plugin" ...` | Install the plugin named in the message |
| `The credential plugin "aws" failed: ...` | Log in again as the message says |
| `The API server rejected the credentials` | The token or certificate is wrong or has expired. Get a new one |
| `certificate isn't trusted` | Pass `--certificate-authority`. Use `--insecure-skip-tls-verify` only for test clusters |
| `doesn't name the address used to reach it` | Pass `--tls-server-name` with a name in the certificate |
| `Can't reach https://...` | Check your VPN, firewall and private endpoint, or use `--proxy-url` |
| `The gcp auth plugin has been removed` | Generate the kubeconfig again. The old built-in GKE and AKS logins were removed from Kubernetes |
| scan warns `not allowed to list secrets` | The account has no permission to read them, so those objects were not exported |
