# Web UI

You can use the web UI to scan a cluster, select apps, generate a repository, review it
and push it. It can also export tools such as Grafana to Terraform or Crossplane.

There are two ways to run it:

| | `gitopsify ui` | `gitopsify server` (or the Helm chart) |
|---|---|---|
| Intended for | One person, on their own machine | A team |
| Sign-in | A single-use link in your terminal | OpenID Connect: Keycloak, Dex, Okta, Entra ID, Google and others |
| Clusters | The contexts in your kubeconfig | The clusters in the server's configuration. They can be read as the signed-in person |
| Permissions | You can do everything | Roles per cluster and tool, assigned to groups or users |
| Audit log | Yes | Yes |

Every run produces the same configuration file that the CLI uses, so you can also run it
in CI with `gitopsify generate --config ...` or
`gitopsify export --config ... --no-input`. The file uses the server's names for
clusters. In CI, set `--context` (or `context` in the file) to the name in your
kubeconfig.

## On your machine

```sh
gitopsify ui
```

This opens the web UI in your browser and signs you in. The sign-in link works once. To
get a new one, start `gitopsify ui` again.

Runs are stored in your cache directory. Use `--data-dir` to choose another directory.
The UI only listens on localhost. Like the CLI, it does not hide Secret values from you.
The protections described in [Security](#security) are for servers used by a team.

## For a team

### With Helm

```sh
helm install gitopsify oci://ghcr.io/hayone1/charts/gitopsify \
  --namespace gitopsify --create-namespace -f values.yaml
# (or ./charts/gitopsify from this repository)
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
      - role: viewer
        groups: [developers]
secrets:
  oidcClientSecret: "..."          # or secrets.existingSecret
ingress:
  enabled: true
  className: nginx
  host: gitopsify.example.com
  tls: [{secretName: gitopsify-tls, hosts: [gitopsify.example.com]}]
```

Register `https://gitopsify.example.com/api/v1/auth/callback` as the client's
redirect URL at your identity provider.

The chart runs one replica as a non-root user with a read-only root file system. Runs and
the audit log are stored in a PersistentVolumeClaim.

The cluster that the server runs in is available as `in-cluster` (`inCluster.*`). The
server reads it with a ServiceAccount that can list everything and write nothing
(`rbac.clusterReader`). To add other clusters, list them under `server.clusters` and
mount their credentials with `extraVolumes`.

If the server is behind an ingress, set `server.trustedProxies` to the ingress
controller's pod CIDR. The audit log and the rate limits then use the client's address.

### Without Kubernetes

```sh
gitopsify server --config server.yaml     # or GITOPSIFY_SERVER_CONFIG, default /etc/gitopsify/server.yaml
```

You can also run the server from the container image:
`docker run -p 8080:8080 -v ./server.yaml:/etc/gitopsify/server.yaml:ro hayone/gitopsify server`.

## Configuration

The server is configured with a `Server` resource. Like gitopsify's other files, it can be
YAML, JSON or HCL.

Secrets in the file must be references, either `{env: VARIABLE}` or `{file: /path}`. You
cannot write the values in the file. Whitespace around a referenced value is removed, such
as the newline at the end of a Secret that was created from a file.

There is a JSON Schema, [gitopsify-server.schema.json](gitopsify-server.schema.json), for
completion and validation in editors. The first line of the example enables it in VS Code's
YAML extension.

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/hayone1/gitopsify/main/docs/gitopsify-server.schema.json
apiVersion: gitopsify.io/v1alpha1
kind: Server
metadata:
  name: gitopsify
spec:
  listen: ":8080"
  externalURL: https://gitopsify.example.com
  dataDir: /var/lib/gitopsify
  storage:
    type: file                       # or postgres, for several replicas
    # postgres: {url: {env: DATABASE_URL}, maxConnections: 10}
  trustedProxies: [10.42.0.0/16]     # the ingress controller's pods only (see Requests and trusted proxies)
  metrics:
    token: {env: METRICS_TOKEN}      # /metrics needs "Authorization: Bearer <token>"
  auth:
    mode: oidc                       # or local (gitopsify ui)
    oidc:
      issuer: https://keycloak.example.com/realms/acme
      clientID: gitopsify
      clientSecret: {env: OIDC_CLIENT_SECRET}
      scopes: [profile, email]       # Dex: [profile, email, groups]
      groupsClaim: groups
      usernameClaim: email           # default: email, then preferred_username, then sub
      allowedDomains: [acme.io]      # optional; verified emails only
      trustUnverifiedEmail: false    # emails count only with email_verified: true
    sessionKey: {env: SESSION_KEY}   # 32+ random bytes; keep it stable
    sessionTTL: 12h
    tokens:                          # API tokens for CI (see below)
      - {name: ci, role: operator, sha256: "…", clusters: [staging-*]}
  rbac:
    defaultRole: viewer              # for anyone who signs in; empty: no access
    bindings:
      - {role: admin, groups: [platform-team]}
      - {role: operator, groups: [shop-team], clusters: [staging-*]}
      - {role: operator, groups: [observability], tools: [grafana-*]}
  clusters:
    - name: prod-eu
      description: Production, Frankfurt
      impersonate: true              # read as the signed-in person
      impersonateUserPrefix: "oidc:" # optional, like --oidc-username-prefix
      impersonateGroupPrefix: "oidc:"
      impersonateGroups: [shop-*, platform-team]  # optional: only these groups
      sealedSecrets:                 # where its sealed-secrets controller runs (these are the defaults)
        controllerNamespace: kube-system
        controllerName: sealed-secrets-controller
      access:
        apiServer: https://prod-eu.example.com:6443
        certificateAuthority: /etc/gitopsify/prod-eu/ca.crt
      token: {file: /etc/gitopsify/prod-eu/token}
  tools:
    - name: grafana-prod
      provider: grafana
      settings:
        url: https://grafana.example.com
        auth: {env: GRAFANA_AUTH}
  providers:
    dir: /var/lib/gitopsify/providers
    disableInstall: false            # admins install providers from the UI
    env: [AWS_*]                     # server variables providers may see (globs; see Providers)
  git:
    repositories:                    # what runs may check out and push to
      - {url: "https://github.com/acme/shop-*", clusters: [shop-*]}
      - {url: "https://github.com/acme/grafana-iac", tools: [grafana-*]}
    credentials:
      - host: github.com
        token: {env: GITHUB_TOKEN}   # sent as an Authorization header, never in URLs
      - host: gitlab.example.com
        sshKeyFile: /etc/gitopsify/git/id_ed25519
        knownHostsFile: /etc/gitopsify/git/known_hosts
  runs:
    concurrency: 2
    timeout: 30m
    retention: 720h
    allowSecretValues: false         # refuse what can put Secret values in runs (see Security)
    sopsRecipients: [age1...]        # recipients SOPS may encrypt to (see Security)
    maxQueuedPerUser: 10
  notifications:
    - name: platform-slack
      url: {env: SLACK_WEBHOOK}
      format: slack                  # slack, teams or json (the URL is checked at startup, never logged)
      events: [run.succeeded, run.failed]
  audit:
    stdout: true
    retention: 2160h
```

### Identity providers

| Provider | Issuer | Groups |
|---|---|---|
| Keycloak | `https://<host>/realms/<realm>` | Add a "Group Membership" mapper to the client, with the claim `groups` and full path off |
| Dex | Dex's issuer | Add `groups` to `scopes` |
| Okta | `https://<org>.okta.com/oauth2/default` | Add a `groups` claim to the authorization server |
| Microsoft Entra ID | `https://login.microsoftonline.com/<tenant>/v2.0` | Set `groupMembershipClaims` in the app manifest. Groups are sent as object IDs, so use the IDs in your bindings. Set `usernameClaim: oid`, because Entra does not send `email_verified` and users can change `email` |
| Google | `https://accounts.google.com` | Not available. Bind users by email |

The OIDC client must be confidential (it has a secret). The server uses the authorization
code flow with PKCE.

### Roles

| Role | Permissions |
|---|---|
| viewer | See clusters, tools and runs, see the logs and files of runs, and download them |
| operator | Everything a viewer can do, and scan, generate, export, cancel and push |
| admin | Everything an operator can do, and delete anyone's runs. Admins without cluster or tool limits can also read the audit log and install providers |

A binding without `clusters` and `tools` applies everywhere. A binding with only
`clusters` gives no access to tools, and a binding with only `tools` gives no access to
clusters. If several bindings match, the highest role is used.

`users` are compared with the username. This is the verified email, unless
`usernameClaim` sets another claim. Names are not case-sensitive, but globs such as
`team-*` are.

### Clusters and impersonation

With `impersonate: true`, the server uses Kubernetes impersonation to read a cluster as the
signed-in person and their groups. People can then only migrate what Kubernetes allows them
to read.

Some names are never impersonated:

* Usernames and groups that start with `system:`. Otherwise, a group named
  `system:masters` in the identity provider would become cluster-admin.
* Groups that start with `kubeadm:`, unless you set a group prefix. kubeadm binds
  `kubeadm:cluster-admins` to cluster-admin.

You can control which names are sent to the cluster with these options:

* `impersonateUserPrefix` and `impersonateGroupPrefix` add a prefix to names, like the API
  server's OIDC flags.
* `impersonateGroups` is a list of globs. Only the groups that match are sent.

Set a prefix or `impersonateGroups` if people can choose the names of their own groups in
the identity provider, for example with self-service groups or Dex's GitHub `org:team`
groups. Otherwise, someone can create a group with the same name as one in your RBAC
bindings and get its permissions.

The server's own identity needs the `impersonate` verb (`rbac.impersonate` in the chart).
This makes the identity highly privileged, so protect it.

API tokens are impersonated as the user `token:<name>`. To scan these clusters from CI,
bind that user in Kubernetes.

Without impersonation, the server reads the cluster with its own credentials and only
gitopsify's roles are checked. An operator can migrate everything that the server can read.

A migration that is submitted to the server cannot contain kubeconfigs, token files or
other paths. Clusters are selected by name, and the server adds the connection settings.

### API tokens

```sh
gitopsify server token --name ci --role operator --cluster 'staging-*'
```

This prints a token and the entry to add to `spec.auth.tokens`. The entry only contains the
token's SHA-256 hash. Send the token as `Authorization: Bearer <token>`.

## From the command line

You can use the `gitopsify` CLI to start runs on a server. They use the server's
credentials, check your roles and are recorded in the server's audit log.

```sh
gitopsify login gitopsify.acme.io            # single sign-on in your browser
gitopsify whoami                              # who you are, your roles per cluster and tool
gitopsify run start -c gitopsify.yaml --follow
gitopsify run list --status failed
gitopsify run logs -f <id>
gitopsify run download <id> -o ./out          # the files it wrote
gitopsify run publish <id> --branch gitopsify/update   # push, for a pull request
```

`run start` sends the Migration (or Export) in the file given with `-c`. The default is
`./gitopsify.yaml`.

* Set the source cluster with `--cluster`, or with `spec.source.context` in the file. Use
  the name that the cluster is registered under on the server.
* Environments refer to registered clusters by name in `cluster.context`.
* The file's other access settings (kubeconfig, tokens) are local, so they are not sent.
* `--wait` waits for the run and exits with 1 if the run or its push failed.
* `-q` prints only the run's ID.

See [scheduled sync](scheduled-sync.md) for jobs that open pull requests.

### Signing in

`gitopsify login` uses the server's OIDC client and callback, so you do not need to change
anything at the identity provider.

1. After single sign-on, a page in the browser asks you to confirm that you started
   `gitopsify login`. It shows a check code that must match the one in your terminal. This
   step is needed because anyone can send you a sign-in link, and single sign-on often
   completes without a prompt.
2. When you confirm, the server gives the browser a code, and the browser passes it to a
   listener on 127.0.0.1. The code is valid for 5 minutes. Only the `gitopsify login` that
   is waiting can use it, because it is bound to a secret that only that process has (PKCE).
   The browser does not get a session.

In SSH sessions and containers, use `--no-browser`. It prints the address to open, and the
page shows a code to paste into the terminal.

The session lasts for `sessionTTL`, like a browser session. It is saved in `servers.yaml`
in your configuration directory, and only you can read the file. The session is also listed
on your profile page with your browser sessions. `gitopsify logout` revokes it on the
server and removes it from your machine.

To sign in with an API token, use `gitopsify login <address> --token-stdin`. In CI, you do
not need `login`. Set `GITOPSIFY_REMOTE` to the server's address and
`GITOPSIFY_REMOTE_TOKEN` to the token. The token is only sent to that server.

If you use several servers:

* `--remote <name>` selects a server for one command.
* `gitopsify login <name>` switches to a server.
* `gitopsify whoami --all` lists them.

## API

The UI uses the API under `/api/v1`. You can call it with an API token, or with the session
cookie. Requests that change something with the session cookie also need an
`X-Gitopsify-CSRF` header.

| Endpoint | Description |
|---|---|
| `GET /api/v1/me` | Your identity and roles |
| `GET /api/v1/auth/sessions`, `DELETE /api/v1/auth/sessions/{id}` | List your sessions, or revoke one. Admins without cluster or tool limits can list everyone's with `?all=true` |
| `GET /api/v1/clusters`, `GET /api/v1/clusters/{name}/check`, `.../namespaces` | Clusters |
| `GET /api/v1/tools`, `GET /api/v1/tools/{name}/check`, `GET/POST /api/v1/providers` | Tools and providers |
| `POST /api/v1/runs` | Start a run: `{"type": "scan"\|"migrate", "cluster": "...", "migration": "<yaml>"}` or `{"type": "export", "tool": "...", "export": "<yaml>", "repo": {...}}`, optionally with `"publish": {"branch": "..."}` |
| `GET /api/v1/runs`, `GET /api/v1/runs/{id}` | Runs |
| `GET /api/v1/runs/{id}/events` | The live log and status, as server-sent events |
| `GET /api/v1/runs/{id}/files`, `.../files/{path}`, `.../archive` | The output |
| `POST /api/v1/runs/{id}/publish` | Push the output: `{"message": "...", "branch": "..."}`. Both fields are optional. Set `branch` to push to a branch for a pull request. Nothing is pushed if the output does not differ, and a branch that only has gitopsify's commits is replaced |
| `POST /api/v1/runs/{id}/cancel`, `DELETE /api/v1/runs/{id}` | Cancel or delete a run |
| `GET /api/v1/auth/login?cli_challenge=...&cli_state=...[&cli_port=...]`, `GET/POST /api/v1/auth/cli`, `POST /api/v1/auth/token` | Sign-in for the command line (`gitopsify login`): start, confirm in the browser, and exchange the code |
| `GET /api/v1/audit` | The audit log (admins) |

`/healthz`, `/readyz` and `/metrics` (Prometheus) do not require sign-in.

## Security

### What each role can access

Viewers can see the runs, logs and files of their clusters and tools.

Operators start runs that use the server's access to clusters and tools, and its Git
credentials. The sections below describe how to limit this.

Admins without cluster or tool limits can read the audit log. They can also install
providers, unless `providers.disableInstall` is set.

### Repositories

`git.repositories` lists the repositories that runs can check out and push to, per cluster
and tool. Without it, an operator of one cluster can push to another team's GitOps
repository with the server's token, and Argo CD or Flux would apply the changes. Only leave
it empty on a server that is used by one team.

Repository URLs must use https or ssh. You can allow http with `git.allowHTTP`. URLs cannot
contain options, local paths or passwords. Git runs with only those protocols, without hooks
or symbolic links, and is stopped if it stalls.

### Secret values

By default, Secret values are only written to runs if they are encrypted for keys that an
admin chose. An admin can turn this off with `runs.allowSecretValues`. Without that setting,
the server refuses:

* The `local` and `plain` strategies.
* The `copy`, `move` and `test` operations in jsonPatch transforms. They could copy a
  Secret's data into an annotation, which is not encrypted by sealing or SOPS.
* Transforms that turn a Secret into another kind.
* Transforms that move a Secret whose values are written encrypted to another namespace or
  name. Sealing binds to the namespace and name, so an operator could choose a namespace
  that they control in the target cluster.
* A custom `sops.encryptedRegex`.
* Sealing scopes wider than `strict`.

Other transforms do not change the values of such a Secret, even if they set, replace or
remove them. If the result depended on a value, it would show whether a guess was right.

Repositories that track `.secrets/` or `*.secrets.auto.tfvars` are refused, because
gitopsify writes unencrypted values to these files. This is checked before the output is
written into a checkout of the repository, and again before pushing.

Sealed Secrets are sealed with the controller that the server configures for the target
cluster (`clusters[].sealedSecrets`). A migration cannot choose another controller, because
it could be a service that belongs to the operator. This does not apply if
`runs.allowSecretValues` is set.

SOPS can only encrypt to recipients that are listed in `runs.sopsRecipients`. With their own
key, an operator could decrypt every Secret. The list is not used if the source cluster is
read with impersonation, because people can then only read what Kubernetes allows them to.
The recipients are checked even if `runs.allowSecretValues` is set.

> **Warning:** These protections keep Secret values out of the output of runs and out of
> downloads. They do not protect the target cluster. Anyone who can push to a target
> cluster's GitOps repository, which includes operators through runs, can deploy something
> that reads the Secrets migrated to that cluster. Anyone who can create SealedSecrets in a
> namespace of the target cluster can unseal what was sealed for that namespace. Protect
> target repositories with branch protection or reviews, and keep `git.repositories` as
> narrow as possible.

### Credentials in Helm values

Helm values are read from release Secrets and often contain passwords. Without
`runs.allowSecretValues`, values that look like credentials are replaced with
`<redacted by gitopsify: set from a Secret>`, and the run shows a warning for each one. This
also applies to the `values.yaml` of vendored charts.

The following values are replaced:

* Strings under keys such as `password`, `token`, `secret`, `apiKey`, `fernetKey`, `bindpw`
  or `pass`.
* Strings in maps, and in lists of maps, under keys whose last word is one of these, such as
  `secrets`, `extraSecrets`, `credentials` or `secureJsonData`.
* Numbers under keys that end in a credential word, such as `adminPin` or `apiKey`. Keys such
  as `passwordMinLength`, `tokenTTL` and `maxToken` are not affected.
* The value of environment variable pairs such as `{name: DB_PASSWORD, value: ...}`. Settings
  such as `TOKEN_TTL` or `TOKEN_URL` are not affected.
* Inline TLS private keys (`key` next to `cert`, `crt` or `certificate`, unless it is a file
  path), and PEM private keys anywhere.
* The password in URLs in any string, such as `postgres://app:<redacted>@db/app`, `--db=...`
  arguments and lists of hosts. `$(VAR)` references and templates are not affected.

The following strings are kept, even under the keys in the first two items:

* Names, such as the values of keys that end in `name`.
* References, such as `existingSecret`, `{name, key}`, GitLab's `{secret, key}`,
  `secretName`, `valueFrom` and pull secrets.
* Settings, such as `mountPath`, `token_url`, `tokenIssuer` and `annotations`.
* Templates (`{{ ... }}`).
* Switches (`on`, `off`).

Set the replaced values from a Secret before you sync, for example with Flux `valuesFrom` or
an encrypted values file.

Values are matched by their name and format. Secrets under other names, in query parameters
(`?password=`) or in connection strings (`Password=...;`) are written unchanged. The
warning lists the keys of the replaced values, so you can find any that were replaced by
mistake.

Releases with `helm.mode: manifests` do not write any values.

### Files with Secret values

The files that gitopsify writes unencrypted values to (`.secrets/` and
`*.secrets.auto.tfvars`, which are git-ignored) are never listed, served, stored in the
database or pushed. Other `*.secrets.*` files, such as a SOPS-encrypted values file tracked
by a repository, are not listed or served, but they are kept and pushed.

Exports never write the tool's credentials. The export file contains the names of environment
variables instead.

### Providers

Providers run with a minimal environment: `PATH`, `HOME`, proxies, certificates and the
variables listed in `providers.env`. For example, you can list `AWS_*` for the pod's cloud
identity. Listing `KUBERNETES_SERVICE_*` would let a provider use the server's
ServiceAccount.

Providers never get the server's own secrets: the session key, the client secret, the database
URL, Git and metrics tokens, webhook URLs and any `GITOPSIFY_*` variable. They also do not
get the settings of other tools. The settings of the tool that they read are sent in the
request.

> **Warning:** Providers are not isolated from the server. They run as the same user, so only
> install providers you trust.

### Sessions

Sessions are stored in cookies that are encrypted with AES-GCM and set to HttpOnly and
SameSite=Lax. They are also Secure behind HTTPS. Changes need a CSRF header that only the UI
knows. Sign-ins use PKCE, state and nonce checks. Unverified emails are not used to identify
anyone.

A session lasts for `sessionTTL`. Everyone can see and revoke their own sessions on their
profile page. Admins without cluster or tool limits can see and revoke everyone's sessions,
for example when someone leaves or loses a laptop.

A revoked session stops working immediately on every replica. If it has a live log open, the
log ends within 15 seconds. Someone who can still sign in at the identity provider can open a
new session, so remove them there first.

API tokens are not sessions. To revoke one, remove it from `spec.auth.tokens`. To sign
everyone out, change `sessionKey`.

### Browser

The UI is served with a strict Content-Security-Policy, which only allows scripts from the
server and inline scripts by hash. It also sets `X-Frame-Options: DENY`, and HSTS behind
HTTPS. Run logs and file contents are always shown as text and never as HTML.

### Requests and trusted proxies

Requests are rate limited per client, with a lower limit for sign-ins. Every request has an
`X-Request-Id` and is logged as JSON.

If the server is behind a proxy, add the proxy to `trustedProxies`. The client's address is
then the last `X-Forwarded-For` entry that is not a trusted proxy. Entries before it are
ignored, because the client can set them to anything. `trustedProxies` is empty by default,
and the client is then the address that connected.

List as few addresses as you can, such as the ingress controller's pod CIDR. If you list a
range that people connect from, such as a VPN's, they can choose the address that the audit
log and the rate limits use.

### Audit log

The audit log records sign-ins, runs, pushes, downloads, provider installs and refused
requests. It is written as JSON lines to `dataDir/audit`, and also to the server log if
`audit.stdout` is set, so you can send it to your SIEM.

## Storage and high availability

| `storage.type` | Where runs, logs, outputs, sessions and the audit log are stored | Replicas |
|---|---|---|
| `file` (default) | `dataDir` (the chart's PersistentVolumeClaim) | One |
| `postgres` | A PostgreSQL database, in tables named `gitopsify_*` that are created on start | Several |

### Using PostgreSQL

In the chart:

```yaml
storage:
  type: postgres
  postgres:
    existingSecret: gitopsify-db     # a Secret with key "url": postgres://...?sslmode=verify-full
replicaCount: 3                      # adds a PodDisruptionBudget
```

Use `sslmode=verify-full` in the URL, because outputs that are read from the database are
pushed to Git.

If you use PgBouncer, use session pooling. Transaction pooling breaks the lock that gitopsify
takes while it creates its tables at startup. It also breaks pgx's statement cache, unless the
URL sets `default_query_exec_mode=simple_protocol`.

`maxConnections` defaults to 4 or the number of CPUs, whichever is higher.

Without `existingSecret`, the chart stores `storage.postgres.url` in its own Secret
(`<release>-postgres`). This also works together with `secrets.existingSecret`.

With more than one replica, a provider installed from the UI would only be installed in one
pod. The chart therefore sets `server.providers.disableInstall: true`, unless you set it
yourself. Add providers to the image or to a shared volume (`server.providers.dir`) instead.

### How replicas work together

A run is executed by the replica that started it, and any replica can serve it. The other
replicas read its log from the database. They cancel it by setting a flag in the database
that the executing replica checks. When the run finishes, its output is archived in the
database, and other replicas unpack it to serve files or push. Unencrypted Secret files are
not stored in the database.

Two replicas never push the same run at the same time:

* A push takes a lock in the database. The lock is a two-minute lease that is renewed during
  the push, and it does not hold a connection.
* A replica that cannot renew the lock for a minute stops its push and does not store the
  output.
* Deleting and pruning a run wait for the lock.
* Each push starts from the commit of the last one. Local copies that are older than the
  stored output are unpacked again. Unused copies are removed after an hour.

If a replica dies during a run, another replica marks the run as failed and sends the
notifications. This takes up to about three and a half minutes: two minutes without a
heartbeat, measured with the database's clock, and the time until the next check. A replica
that comes back stops working on runs that it no longer owns. If the final update of a run
failed, the next check marks the run as failed.

Sessions work on every replica, because they are encrypted with the shared `sessionKey` and
recorded in the database. The database is checked on every signed-in request.

## Operating it

### Backups

Back up `dataDir` if you use file storage, or the database if you use PostgreSQL. The
configuration and its Secrets come from Git and your secret store.

### Running behind an ingress

* Set `server.trustedProxies`. Otherwise, all clients share the ingress controller's rate
  limits.
* Set `server.metrics.token`, because the ingress also serves `/metrics`. Set
  `metrics.serviceMonitor.tokenSecret` to the name of the Secret that Prometheus reads the
  token from.

### Monitoring

The server has these Prometheus metrics:

* `gitopsify_http_requests_total`
* `gitopsify_http_request_duration_seconds`
* `gitopsify_runs_total`
* `gitopsify_runs_active`
* `gitopsify_logins_total`

It can also send OpenTelemetry traces, metrics and logs to a collector. The traces have a
span for each API request, run and Kubernetes call. To enable this, set the `OTEL_*`
variables or `opentelemetry.endpoint` in the chart. See [observability](observability.md).

### Restarts and updates

When the server stops, for example for a restart or a rolling update, the runs it was working
on fail as "interrupted". Start them again afterwards. `/readyz` fails while the server is
stopping, so new requests go to other replicas.

If a server died during a run, the run is marked as failed when the server starts again (file
storage) or by another replica (PostgreSQL). With file storage, the server runs as one replica,
and the chart refuses more.

### Cluster permissions

The chart's ClusterRole can list and watch every resource, but it cannot get single objects.
`get` on `"*"` would also allow subresources such as `nodes/proxy` (the kubelet), `pods/log`
and `services/proxy`. A Role in the sealed-secrets controller's namespace allows fetching the
controller's certificate through the proxy of that one service (`inCluster.sealedSecrets`).

### Known limits

* A session keeps the groups that the person had when they signed in. Changes at the identity
  provider apply from the next sign-in. Revoke the session to force one.
* Without `git.repositories`, runs can use any https or ssh remote, including internal
  addresses, and Git's errors show whether an address answers. The server prints a warning at
  startup if roles are limited to clusters or tools but repositories are not.
* Without a verified email, the username is `preferred_username`, or the claim set in
  `usernameClaim`. Make sure that people cannot choose this value in the identity provider.
  Otherwise, it could match a binding by email.
* `maxQueuedPerUser` is checked before a run is created, so simultaneous requests can exceed
  it by a few runs.
* Run logs are written to the store one line at a time.

## Developing the UI

The UI is a Nuxt app (Vue, Nuxt UI) in `ui/`. `make ui build` builds it into `web/dist` and
embeds it in the binary.

For development, run `gitopsify ui --listen 127.0.0.1:8080` and `make ui-dev`, and open
http://localhost:3000. It proxies the API.

The end-to-end test uses Keycloak, kind, a Git server and a browser. Run
`test/e2e/webui/run.sh` on a throwaway machine. It saves every screenshot in the light and the
dark theme.

The design follows IBM's [Carbon Design System](https://carbondesignsystem.com) (Apache-2.0):

* Carbon's palettes are used as Nuxt UI colors, and its White and Gray 100 themes as Nuxt UI's
  variables. They are in `ui/app/assets/css/main.css` and `ui/app/app.config.ts`.
* Corners are square, and the font is IBM Plex (SIL OFL 1.1, with the license in the font
  files). The font is bundled, so nothing is downloaded.
* Text has a contrast of at least 4.5:1 in both themes, including on tinted badges.
* The color mode (System, Light, Dark) can be changed in the sidebar and on the sign-in page.
  It follows the system by default, and the browser remembers the choice.
