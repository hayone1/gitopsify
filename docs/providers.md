# Providers

`gitopsify export` reads the configuration of tools such as Grafana and generates
Terraform (or OpenTofu) and Crossplane configuration for it. Support for each tool is
added by a provider.

```text
 Grafana, ... ──► provider ──► gitopsify export ──► terraform/  (one root module per organization)
                                                └─► crossplane/ (one Kustomization per organization)
```

The generated Terraform imports the existing objects, so the first plan does not
create or change them. Grafana contact points with secrets are an exception. See
[Secrets](#secrets).

## Installing a provider

A provider is a separate binary named `gitopsify-provider-<name>`:

```sh
gitopsify provider search                 # what the provider index lists
gitopsify provider install grafana        # latest release; or grafana@v0.1.0
gitopsify provider info grafana           # settings, kinds, outputs
gitopsify provider list                   # what's installed (and on your PATH)
```

`install` downloads the release for your platform from GitHub, verifies its checksum and checks
that it runs. The installed version is only replaced if this succeeds. For private repositories,
or if you hit GitHub's rate limits, set `GITHUB_TOKEN` or `GH_TOKEN`.

To install a provider that is not in the index, use its source:
`gitopsify provider install acme/keycloak`.

> **Warning:** Providers run with your permissions. Only install providers you trust.

| Provider | Reads | Repository |
|---|---|---|
| `grafana` | Organizations, folders, dashboards, library panels, data sources, teams, playlists, alerting (templates, mute timings, contact points, notification policies, rule groups) | [hayone1/gitopsify-provider-grafana](https://github.com/hayone1/gitopsify-provider-grafana) |

To add support for another tool, see [Writing a provider](writing-providers.md).

## A first export

Run `gitopsify export` in a terminal:

```sh
gitopsify export
```

It starts a wizard that asks for:

1. The provider, which it installs if needed.
2. The connection settings. It uses `GRAFANA_URL` and `GRAFANA_AUTH` if they are set, and then
   checks the connection.
3. The organizations and the kinds of objects to export.
4. The output format: Terraform, Crossplane or both.
5. Whether to adopt the objects or replicate them elsewhere. See
   [Adopt or replicate](#adopt-or-replicate).
6. Whether to pick individual objects.
7. The output directory.

The wizard shows what it will write before it writes the files. It then offers to save your
answers to `gitopsify-grafana.yaml`, so that you can run the same export in CI.

To run the same export without the wizard:

```sh
export GRAFANA_URL=https://grafana.example.com
export GRAFANA_AUTH=admin:...          # a server admin, to export every organization
gitopsify export grafana --no-input --to terraform,crossplane -o grafana
```

Then read `grafana/EXPORT_REPORT.md`. It lists:

* What was exported
* What was left out and why, such as provisioned dashboards and integrations that the provider
  does not support yet
* The secrets that you need to provide
* The next steps

## Generated files

```text
grafana/
  EXPORT_REPORT.md
  terraform/
    README.md
    default/main-org/        # <instance>/<organization>: one root module each
      versions.tf providers.tf
      folders.tf dashboards.tf data_sources.tf contact_points.tf ...
      dashboards/sre/kubernetes/kubernetes-overview.json
    default/team-a/
  crossplane/
    README.md
    setup/                   # the Provider package: apply first
    kustomization.yaml
    components/observe-only/
    default/main-org/        # namespace grafana-main-org, its ClusterProviderConfig, managed resources
  .gitopsify/export.json     # stable names; don't edit
  .gitignore                 # secrets, Terraform state
```

Each Grafana organization gets its own Terraform state, and its own Kustomization and namespace.
Other tools can be divided differently. A Keycloak provider would use realms, for example.
gitopsify calls these partitions.

Objects refer to each other. For example, a dashboard has `folder = grafana_folder.kubernetes.uid`
in Terraform and `folderRef: {name: kubernetes}` in Crossplane. Large JSON documents, such as
dashboards, are separate files that Terraform reads with `file()`.

### Terraform

You need Terraform 1.7 or OpenTofu 1.10, or later.

```sh
cd grafana/terraform/default/main-org
terraform init
GRAFANA_AUTH=admin:... terraform plan   # only imports
terraform apply
```

Every `<kind>.tf` file ends with `import` blocks for the objects that were read, so the first
apply adopts them. The state is stored locally unless you configure a backend. See
[CI and the export file](#ci-and-the-export-file).

### Crossplane

You need Crossplane 2.0 or later, because the output uses namespaced managed resources.

```sh
kubectl apply -k grafana/crossplane/setup
kubectl wait provider.pkg.crossplane.io/provider-grafana --for=condition=Healthy --timeout=10m
kubectl wait crd --all --for=condition=Established --timeout=5m
kubectl -n crossplane-system create secret generic grafana-default-credentials \
  --from-literal=credentials='{"url":"https://grafana.example.com","auth":"'"$GRAFANA_AUTH"'"}'
kubectl apply --server-side -k grafana/crossplane
kubectl get managed -A
```

When you adopt objects, `components/observe-only` sets every managed resource to only observe its
object. Crossplane then reads the objects and does not change them. Crossplane has no plan step,
so you can use this to check the mapping. When everything is Ready and Synced, remove the
component from `crossplane/kustomization.yaml` and apply again.

The managed resources never delete the objects that they adopted, because their management
policies do not include `Delete`. You can add it if you want Crossplane to delete them.

## Adopt or replicate

| | Adopt (default) | Replicate (`--no-adopt`) |
|---|---|---|
| Use it for | Managing the instance you read | Building the same objects in another instance |
| Terraform | `import` blocks | No imports: everything is created |
| Crossplane | `crossplane.io/external-name`, observe-only first, no `Delete` | Created, with `Delete` |

## Secrets

Secret values are never written to files that are tracked by Git.

Values that the tool returns, such as a Slack webhook URL or a webhook password, become sensitive
Terraform variables and Kubernetes Secrets that are referenced by `*SecretRef` fields. By default,
you set the values yourself with `TF_VAR_...`, and the report lists them. With
`--secret-values local`, the values are written to files that are ignored by Git:

* `*.secrets.auto.tfvars`, which Terraform loads automatically
* `.secrets/`

Values that the tool never returns, such as data source passwords, are left out and listed in the
report. The first plan then has no changes for them. Add the values if you want to manage them with
the configuration.

Grafana also does not return secret settings to Terraform. On the first plan, contact points with
secrets therefore show an in-place update with the same values.

## Choosing what to export

```sh
gitopsify export grafana --partition main-org --partition 'team-*'
gitopsify export grafana --kind Folder,Dashboard
gitopsify export grafana --include 'Dashboard/main-org/kubernetes-*'   # plus the folders they need
gitopsify export grafana --exclude 'Dashboard/*/scratch-*'
gitopsify export grafana --dry-run                                     # show, don't write
```

The address of an object is `<Kind>/<organization>/<name>`. Names are lowercase with dashes, as shown
by `--dry-run`. `--include` also exports the objects that the selected objects refer to, unless you
use `--no-deps`.

A selection does not remove objects from an earlier export. For example, if you export one dashboard
into a directory that already has others, the others stay. To stop managing the objects that are not
selected, use `--prune`. Terraform then forgets them (with `removed` blocks), and their Crossplane
files are deleted.

## Exporting again

Run the same export again to update the configuration with changes that were made in the tool.

* Names stay the same when an object is renamed, because they are stored in
  `.gitopsify/export.json`. A renamed dashboard does not become a new resource.
* Objects that are no longer exported, because they were deleted in the tool or are no longer
  selected, get a `removed { lifecycle { destroy = false } }` block. Terraform forgets them and never
  deletes them.
* An export only changes the files for what it read. Other organizations, kinds and formats are not
  changed. Objects that were exported before stay exported until they are deleted in the tool or you
  use `--prune`.
* If the provider cannot read something, for example because of an API error or a missing
  permission, the export fails with exit code 3 and does not treat the objects as deleted. Use
  `--allow-partial` to write the rest and keep the previous files of what could not be read.

If you edit a generated file, the next export overwrites your changes. It prints a warning for every
generated file that changed since it was written. Keep your own changes in separate files in the same
directories. gitopsify only changes the files that it wrote. If there is already a `.gitignore`, it
adds its lines to the file and does not replace it.

## CI and the export file

`gitopsify-<provider>.yaml` contains the settings of an export. Commit it, and use
`gitopsify export --no-input` to run the export anywhere.

Like gitopsify's other files, it is a resource in the Kubernetes style (`apiVersion`, `kind`,
`metadata`, `spec`). It is validated with [a JSON Schema](gitopsify-export.schema.json):

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/hayone1/gitopsify/main/docs/gitopsify-export.schema.json
apiVersion: gitopsify.io/v1alpha1
kind: Export
metadata:
  name: grafana
spec:
  provider:
    name: grafana
    source: hayone1/grafana
    version: v0.1.0             # another version is refused (at a terminal, a provider of your own on PATH only warns)
    checksums:                  # the release archive per platform, checked on install
      linux_amd64: 3f5c...
  instances:
    - name: ops
      settings:
        url: https://grafana-ops.example.com
        auth: {env: GRAFANA_OPS_AUTH}      # secrets: env or file, never values
    - name: edge
      settings:
        url: https://grafana-edge.example.com
        auth: {file: /run/secrets/grafana-edge}
  select:
    partitions: ["*"]           # names, IDs or globs
    kinds: [Folder, Dashboard, DataSource, ContactPoint, NotificationPolicy, RuleGroup]
    exclude: ["Dashboard/*/scratch-*"]
  output:
    dir: grafana
    formats: [terraform, crossplane]
    adopt: true
    secretValues: skip          # or local
    terraform:
      backend:                  # one state per workspace; {workspace} is e.g. ops/main-org
        type: s3
        settings: {bucket: my-state, key: "grafana/{workspace}.tfstate", region: eu-central-1}
    crossplane:
      namespacePrefix: grafana
      managementPolicies: [Observe, Create, Update]
```

You can also write the file in JSON or HCL. In HCL (`gitopsify-grafana.hcl`), use attributes as in the
JSON form:

```hcl
apiVersion = "gitopsify.io/v1alpha1"
kind       = "Export"
metadata   = { name = "grafana" }
spec = {
  provider  = { name = "grafana", version = "v0.1.0" }
  instances = [{ name = "ops", settings = { url = "https://grafana-ops.example.com", auth = { env = "GRAFANA_OPS_AUTH" } } }]
  output    = { formats = ["terraform"] }
}
```

Flags override the settings in the file.

### Multiple resources in one file

A file can contain several resources, for example the cluster migration and an export for each tool.
In YAML, separate the documents with `---`. In JSON, use an array or `kind: List`. In HCL, use
`items = [...]`. `gitopsify export <provider>` uses the export of that provider.

You can save an export with `--save` or from the wizard. If the YAML file contains other resources,
only the document of that export is replaced. The other documents and their comments are not changed.
JSON and HCL files that contain other resources are not changed. The export is then saved to
`gitopsify-<provider>.yaml`, and gitopsify prints a warning.

### GitHub Actions

```yaml
- run: curl -fsSL https://raw.githubusercontent.com/hayone1/gitopsify/main/install.sh | sh
- run: gitopsify export --no-input --install      # installs the pinned provider
  env:
    GRAFANA_OPS_AUTH: ${{ secrets.GRAFANA_OPS_AUTH }}
- uses: peter-evans/create-pull-request@v8         # a PR with what changed in Grafana
  with:
    title: Grafana changes
```

### Exit codes

| Code | Description |
|---|---|
| 0 | The files were written |
| 1 | An error occurred |
| 3 | The provider could not read everything |

## Troubleshooting

| Message | What to do |
|---|---|
| `provider grafana isn't installed` | Run `gitopsify provider install grafana`, or use `--install` with a pinned version |
| `token refused` / `Grafana refused the credentials` | Check `GRAFANA_AUTH`. It must be `user:password` or a service account token |
| A token only shows one organization | Use the `user:password` of a server admin to export every organization, or add one instance per organization with its own token |
| `couldn't read ... HTTP 403` | The credentials do not have a required permission. Alerting needs an Admin. Fix the permission or use `--allow-partial` |
| `... is a secret; write it as {env: ...}` | Secrets in the export file must be references. Replace the value with a reference |
| `holds no earlier export; use --force` | The output directory contains other files. Choose an empty directory or use `--force` |
| The first plan updates a contact point | Grafana does not return its secret settings to Terraform. The update writes the same values |
