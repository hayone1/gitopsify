# gitopsify

[gitopsify](https://github.com/hayone1/gitopsify) generates GitOps repositories
and Terraform from infrastructure that is already running, such as Kubernetes
clusters and Grafana. This chart installs its web UI and API server.

Features:

* Single sign-on with OpenID Connect
* Viewer, operator and admin roles per cluster and tool
* Scans, migrations and exports with live logs
* Pushing the result to Git
* Audit log, Prometheus metrics and OpenTelemetry
* High availability with PostgreSQL

The server only reads the clusters it is configured with. It is not an operator
and does not install any CRDs.

## Install

```sh
helm install gitopsify oci://ghcr.io/hayone1/charts/gitopsify \
  --namespace gitopsify --create-namespace -f values.yaml
```

A minimal `values.yaml`:

```yaml
server:
  externalURL: https://gitopsify.example.com
  auth:
    oidc:
      issuer: https://keycloak.example.com/realms/acme
      clientID: gitopsify
  rbac:
    bindings:
      - role: admin
        groups: [platform-team]
      - role: operator
        groups: [shop-team]
        clusters: [in-cluster, staging-*]
secrets:
  oidcClientSecret: "..."          # or secrets.existingSecret
ingress:
  enabled: true
  className: nginx
  host: gitopsify.example.com
  tls: [{secretName: gitopsify-tls, hosts: [gitopsify.example.com]}]
```

At your identity provider, register
`https://gitopsify.example.com/api/v1/auth/callback` as the redirect URL of the
client.

## What it runs

The chart runs one replica by default. The pod runs as a non-root user with a
read-only root file system, no capabilities and the RuntimeDefault seccomp profile.

The cluster that gitopsify runs in is available as `in-cluster`. The ServiceAccount
can list and watch every resource but cannot write anything (`rbac.clusterReader`).
If you set `inCluster.impersonate`, the cluster is read as the signed-in person
instead.

Runs and the audit log are stored in a PersistentVolumeClaim. To use a `replicaCount`
above 1, set `storage.type: postgres`.

## Main values

| Value | Default | Description |
|---|---|---|
| `server.externalURL` | `""` | URL that users open gitopsify at. Required with OIDC |
| `server.auth.oidc.issuer`, `.clientID` | `""`, `gitopsify` | Identity provider and client ID |
| `server.rbac.bindings` | `[]` | Roles for groups and users, per cluster and tool |
| `server.clusters` | `[]` | Other clusters. Mount their credentials with `extraVolumes` |
| `server.git.repositories`, `.credentials` | `[]` | Repositories that runs may push to, and the tokens for them |
| `server.trustedProxies` | `[]` | Addresses of the ingress controller. Needed to record client addresses in the audit log |
| `secrets.sessionKey`, `.oidcClientSecret`, `.existingSecret` | generated, `""`, `""` | Session key and OIDC client secret. Set the session key if you deploy with Argo CD or Flux |
| `storage.type` | `file` | `file` (one replica) or `postgres` (high availability) |
| `storage.postgres.existingSecret`, `.url` | `""` | Connection string of the database |
| `replicaCount` | `1` | Number of replicas. More than one needs `storage.type: postgres` |
| `inCluster.enabled`, `.impersonate` | `true`, `false` | Use this cluster as a source, and read it as the signed-in person instead of the ServiceAccount |
| `ingress.enabled` | `false` | Create an Ingress for `ingress.host` |
| `metrics.serviceMonitor.enabled` | `false` | Create a ServiceMonitor for the Prometheus Operator |
| `opentelemetry.endpoint` | `""` | URL of an OTLP/HTTP collector for traces, metrics and logs |
| `networkPolicy.enabled` | `false` | Only allow ingress traffic from `networkPolicy.ingressNamespaces` |
| `persistence.size` | `10Gi` | Size of the data volume |

See `values.yaml` for all values.

## Documentation

* [Web UI and server guide](https://github.com/hayone1/gitopsify/blob/main/docs/web-ui.md) for configuration, roles, clusters, security and high availability
* [Observability](https://github.com/hayone1/gitopsify/blob/main/docs/observability.md)
* [gitopsify](https://github.com/hayone1/gitopsify#readme) for the CLI and what it generates
