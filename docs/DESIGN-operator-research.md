# Research: how Argo CD and Argo Workflows are built

These are notes for a possible gitopsify operator, which would consist of CRDs, a
controller and a CLI that talks to the server. They were gathered from the
documentation and source code of both projects on 2026-11-09. The decision was still
open at that time, see HANDOFF.md.

## Argo CD (v3.6.1)

### Components

| Component | Notes |
|---|---|
| argocd-server | Serves gRPC, REST (through grpc-gateway) and grpc-web on one port. Swagger is at `/swagger-ui` |
| repo-server | |
| application-controller | A StatefulSet that shards clusters. It does not use leader election |
| applicationset-controller | Uses leader election |
| redis | A disposable cache |
| dex | |
| notifications | |

All components are built into one multicall binary and image. The binary picks the
component from `argv[0]`, or from `ARGOCD_BINARY_NAME`. By default it acts as the
CLI.

### CRDs and storage

* The CRDs are Application, ApplicationSet and AppProject. They are namespaced, and
  by default they only work in the argocd namespace. Apps in any namespace are
  opt-in, through `--application-namespaces` and `AppProject.sourceNamespaces`.
* An Application has a `spec` and a `status`. The status contains `sync`, `health`,
  `resources`, `history` (`revisionHistoryLimit` defaults to 10), `operationState`
  and `conditions`.
* An Application also has a top-level `operation` field. An imperative sync is done
  by writing `.operation`.
* There is no status subresource.
* There is no database. Everything is stored as Kubernetes objects. The server
  writes custom resources with its own ServiceAccount, after its Casbin RBAC check.
* Logs are not stored. They are streamed from the pods.

### Access control

* RBAC is configured in `policy.csv` in `argocd-rbac-cm`, with `p` and `g` lines. A
  deny rule wins. The built-in roles are `role:readonly` and `role:admin`.
* An AppProject restricts `sourceRepos`, destinations, and resources through allow
  and deny lists. It also has `syncWindows` and `destinationServiceAccounts` (sync
  impersonation, beta in 3.5).
* An AppProject can define roles with JWTs. The tokens are created with
  `proj role create-token` and can be revoked.
* "Anyone who can create Applications in argocd ns is an admin."

### CLI

* `argocd login` signs in to a server. With `--sso` it uses an OAuth callback on
  localhost port 8085.
* With `--core` the CLI talks to Kubernetes directly and starts a local API server.
* Contexts are stored in `~/.config/argocd/config`.
* `argocd account generate-token` creates tokens for accounts with the `apiKey`
  capability.

### Declarative setup

* Settings are in ConfigMaps such as `argocd-cm` and `argocd-rbac-cm`.
* Repositories and clusters are Secrets with the label
  `argocd.argoproj.io/secret-type: repository|repo-creds|cluster`. Write credentials
  for the source hydrator use `repository-write` and `repo-write-creds`.
* Argo CD can manage its own configuration.
* The Source Hydrator is the closest analogue to a gitopsify operator. It writes rendered
  manifests to Git, supports a `hydrateTo` branch, and keeps write credentials
  separate.

### Packaging

* The manifests are `install.yaml`, `namespace-install.yaml`, `core-install.yaml`
  (without the server and UI) and an HA variant.
* The Helm charts (argo-cd and argo-workflows) are maintained by the community in
  argo-helm. They are published as OCI artifacts in `ghcr.io/argoproj/argo-helm`,
  and are marked official and verified on Artifact Hub.
* The operator is a separate project, argocd-operator, which is now dormant. It has
  an ArgoCD custom resource and is on OperatorHub.

## Argo Workflows (v4.1.6)

### Components

* workflow-controller uses leader election. The recommendation is one replica with
  the Recreate strategy.
* argo-server is the CLI image with the `server` argument. It can be scaled.
* argoexec is the executor that runs in each pod.
* There is no operator.

### CRDs and storage

| CRD | Notes |
|---|---|
| Workflow | The live object, with `spec` and `status` |
| WorkflowTemplate | |
| ClusterWorkflowTemplate | Cluster-scoped |
| CronWorkflow | Has `successfulJobsHistoryLimit` and `failedJobsHistoryLimit` |
| WorkflowEventBinding | |
| WorkflowTaskResult | Internal |
| WorkflowTaskSet | |
| WorkflowArtifactGCTask | |

* Minimal CRDs or SSA are used because of the size of the CRDs.
* The 1 MB limit of etcd is handled with `compressedNodes` and by offloading to
  PostgreSQL or MySQL.
* Completed workflows can be stored in the workflow archive (PostgreSQL or MySQL).
* Logs are not archived. `archiveLogs` can optionally store them in the artifact
  repository. The recommendation is to use a logging stack and add links to the UI.

### Access control

* The server creates a Kubernetes client per request from the caller's identity. It
  only uses the database for the archive and offloading.
* There are three authentication modes:
  * `client` is the default. It forwards the caller's Kubernetes bearer token.
  * `server` uses the server's own ServiceAccount.
  * `sso` maps OIDC groups to a ServiceAccount through the annotation
    `workflows.argoproj.io/rbac-rule`, and Kubernetes RBAC enforces access. See also
    `SSO_DELEGATE_RBAC_TO_NAMESPACE`.
* Pods run as the ServiceAccount of the workflow. There is a managed namespace mode.
  `workflowRestrictions` can set `templateReferencing` to Strict or Secure.

### CLI and configuration

* `argo` talks to the Kubernetes API by default. `ARGO_SERVER` or `--argo-server`
  selects server mode, which uses gRPC over HTTP/2. `ARGO_HTTP1` switches to
  HTTP/1.
* `ARGO_TOKEN` contains `Bearer ...`, and `argo auth token` prints a token.
* The same binary has `argo server`.
* Configuration is in `workflow-controller-configmap`. There is also a ConfigMap
  with defaults per namespace (v4.2 and later) and an `artifact-repositories`
  ConfigMap.

## Suggestions from the research

* Add a custom resource similar to `Export`. Its `spec` would have the scope, target
  repository and schedule. Its `status` would have the last run and a capped
  history.
* Represent a run either as its own object or with an `.operation` field.
* Treat permission to create the custom resource as a high privilege. A Project
  custom resource could list the allowed source namespaces, kinds and target
  repositories, together with a ServiceAccount to impersonate.
* For server authentication, start with client mode (a Kubernetes token) or a
  mapping from OIDC to ServiceAccounts.
* Store credentials in labelled Secrets. Use `repository-write`, so that they
  interoperate with Argo CD's.
* Let the CLI use the Kubernetes API by default and add a `--server` mode. Store
  contexts in `~/.config/gitopsify/config`. `--sso` would use a localhost callback.
* REST with OpenAPI is good enough for the API.
* Package it as `install.yaml`, `namespace-install` and core manifests, and as a
  Helm chart. OLM has low priority.
