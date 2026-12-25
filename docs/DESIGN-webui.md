# Design: web UI and server

Status: built. User guide: [web-ui.md](web-ui.md).

## Goal

The web UI is a browser front end for what the CLI does. One person can run it with
`gitopsify ui`, and a team can run it with `gitopsify server` or the Helm chart.

It should be possible for an enterprise to adopt it. This requires:

* Single sign-on
* Roles per cluster and tool
* An audit log
* High availability
* Isolation between teams, so that no team can reach the clusters, repositories or
  Secrets of another team

## Decisions

### W1. One binary

The server is `internal/server` in the gitopsify binary. The UI (`ui/`, built with
Nuxt 4 and Nuxt UI 4) is a static single-page app. It is built into `web/dist` and
embedded in the binary, so Node is not needed at runtime.

The server therefore has the same release, image and version as the CLI. The API is the
only interface between the UI and the server.

### W2. Same engine and files as the CLI

Runs call `pkg/pipeline`, `pkg/iac` and `pkg/provider`. What a user configures in the UI
is a `Migration` or `Export` resource, which the CLI and CI can run unchanged.

This keeps the UI and the CLI from drifting apart. A migration that was configured in the
browser is also available as code.

### W3. Runs are background jobs

There are three types of run: scan, migrate and export. Each one runs as a background job.
The log is streamed over server-sent events, and the output is persisted and can be
downloaded or pushed.

Scans and Helm resolution take minutes, so people need to be able to leave and come back
later.

### W4. Sign-in

* Users sign in with the OIDC code flow with PKCE, state and nonce.
* Sessions are cookies sealed with AES-GCM. They are valid while their record exists in
  the store, so each session can be revoked.
* Requests that change something need a CSRF header.
* API tokens for CI are stored as SHA-256 hashes.
* Local mode uses a single-use link on localhost.

This works with every identity provider and across replicas. The store only holds who is
signed in, from where and until when. It never holds anything that can be used to sign in.

### W5. Roles

The roles are viewer, operator and admin. They are bound to users and groups, per cluster
and per tool, and bindings accept globs. Actions that affect the whole server need a
binding without limits.

This matches how teams work: teams own clusters and tools, and platform admins own the
server.

### W6. Users cannot choose the server's access

Clusters and tools are picked by name, and their credentials come from the configuration.
A submitted resource cannot name files, kubeconfigs or tokens. Without this, operators
could reach the server's files or other clusters through a YAML field.

Clusters can optionally be read as the signed-in person. This uses impersonation, and
`system:` identities are never impersonated.

### W7. Git remotes are restricted

Git is the most dangerous part of the server's interface to other systems:

* A remote URL can be a command (`--upload-pack=`).
* A checkout can redirect writes through symbolic links.
* Shared credentials can write to the GitOps repository of another team.

For this reason:

* Remotes can only use https or ssh, and they are validated before use.
* Git runs with protocol allowlists, stall timeouts and a context. Hooks and symbolic
  links are disabled.
* `git.repositories` sets which repositories the runs of each cluster and tool may use
  with the server's credentials.

### W8. Secret values stay out of runs

Secret values are kept out of runs unless an admin allows them with `allowSecretValues`.
Every viewer of the cluster can download a run. A migration is also code that the operator
writes, so every field that decides where values go must be controlled by the server.

* Strategies that store values are not allowed.
* Transforms that can move or test data are not allowed. These are the jsonPatch operations
  copy, move and test, kind changes, and renaming encrypted Secrets. The values of Secrets
  come out of transforms unchanged.
* SOPS uses the default regex. It only encrypts to recipients that an admin approved,
  unless the cluster uses impersonation.
* Sealing is strict and uses the controller that the server configures for each cluster.
* Helm values that look like credentials are redacted.

The target is out of scope, because pushing to its repository is the same as deploying to
it.

### W9. Storage behind an interface

There are two implementations, with the same code above them:

* The data directory stores files and supports one replica. This is the pattern for demos
  and PVCs.
* PostgreSQL supports several replicas. This is the pattern for production.

With PostgreSQL:

* Logs are followed from the database.
* Runs are canceled through a flag.
* Outputs are archived and versioned. They are unpacked again when a push changed them.
* Pushes are locked across replicas with leases.
* Heartbeats use the time of the database.
* Updates are fenced by owner, and reaping is atomic.

### W10. Operability

These are the things a platform team asks about before running something in production:

* JSON logs with request IDs.
* An audit log for SIEMs, as JSON lines or a table.
* Prometheus metrics.
* OpenTelemetry traces, metrics and logs over OTLP/HTTP, configured with the standard
  `OTEL_*` variables. They are built in and off by default. The zero-code options were
  rejected because they need a privileged eBPF agent, or a build wrapper that has no routes
  or logs.
* Health probes.
* Rate limits that work behind trusted proxies.
* Webhooks for Slack, Teams and JSON.
* A hardened chart: non-root, read-only root file system, no capabilities, scoped RBAC,
  NetworkPolicy, ServiceMonitor and PDB.

### W11. Carbon's look

The UI uses IBM's open source Carbon Design System for colors, themes (White and Gray 100)
and type (IBM Plex, bundled). It is applied as Nuxt UI theme variables. Users can choose
light, dark or the setting of their system.

This gives the UI a recognizable enterprise design instead of the defaults of a framework.
No components have to be written, because the Nuxt UI components stay and only their tokens
change.

### W12. One CLI, local or remote

`gitopsify login` and `gitopsify run` talk to the server's REST API from the same binary, as
the CLI of Argo Workflows does. Users wanted remote administration in the style of Argo, and
periodic pull requests.

Sign-in reuses the server's OIDC client and callback:

1. The person confirms the sign-in on a page that shows a check code. The terminal shows the
   same code.
2. Only then does the browser get a code. It is sealed with the session key and bound to the
   CLI's PKCE challenge. The code is handed to 127.0.0.1 or shown for pasting.
3. The CLI exchanges the code for a bearer session (`gts_`). This has the contents of the
   cookie under another sealing purpose. It needs no CSRF header, because browsers never send
   it.

The codes are stateless, so they work on every replica.

There are no CRDs and no controller. Scheduled sync is a CronJob or CI job built from
`--push-branch`, `--exit-code` and stable output (docs/scheduled-sync.md).

Alternatives considered:

* A second binary would split the docs and releases.
* CRDs and a controller would add an API backed by etcd and leader election, for something a
  CronJob can do.

## Tests

The `internal/server` tests cover:

* Sign-in, refusals and forged cookies, with an in-process fake OIDC provider
* Roles, tokens and CSRF
* Runs and live events, cancel and restart
* Files and archives without secrets
* Exports through a fake provider, which is served by the test binary
* Notifications, headers and CSP, and rate limits
* The store conformance suite, on files and on PostgreSQL
* Two replicas on one database
* The attack cases from the review: remote URLs, symlinks, redirects, impersonation,
  unverified emails and proxies

`test/e2e/webui/run.sh` runs on a kind cluster that is seeded like the CLI's e2e suite. It
starts Keycloak and a Git server, and Playwright signs in as an operator, a viewer and an
admin. `chart.sh` repeats the browser tests in kind against the image and the chart, with two
replicas on PostgreSQL and impersonation.

## Not yet

* Redacting Helm values by more than key names, or writing them as encrypted values files
  that the HelmRelease references.
* Batching the writes of run logs, and resuming runs that a stopping replica had to
  interrupt.
* Editing the server configuration (clusters, tools and bindings) in the UI. It lives in Git
  and is deployed with the chart.
* Bootstrap and status of the target (`gitopsify bootstrap` and `gitopsify status`) from the
  UI. These change clusters, which runs deliberately never do yet.
