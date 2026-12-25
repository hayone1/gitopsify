# gitopsify

gitopsify is a CLI tool that generates a GitOps repository for Argo CD, Flux or plain
Kustomize from a running Kubernetes cluster. It also exports other tools, such as
Grafana, to Terraform or Crossplane. When someone wants to move a cluster, an
environment or an app to GitOps, or manage one of those tools as code, use the
gitopsify skills:

- `gitopsify-migrate`: Run a migration from start to finish. Start here for a cluster.
- `gitopsify-cluster-access`: Connect to EKS, GKE, AKS, OpenShift, k3s and others.
- `gitopsify-git-remote`: Create and push the repository on any Git host.
- `gitopsify-secrets`: Migrate Secrets with Sealed Secrets, SOPS, External Secrets or
  by hand.
- `gitopsify-takeover`: Have Argo CD or Flux take over a running cluster in place.
- `gitopsify-troubleshoot`: Fix apps that don't sync after the bootstrap.
- `gitopsify-export`: Export Grafana and other tools to Terraform or Crossplane with
  `gitopsify export`.

The commands are `/gitopsify:migrate`, `/gitopsify:review`, `/gitopsify:remote` and
`/gitopsify:doctor`.

Never change a cluster or create repositories without the person's explicit go-ahead,
and never print Secret values.
