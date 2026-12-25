# gitopsify providers: design

gitopsify started with one source, a Kubernetes cluster, and three outputs:
Kustomize, Argo CD and Flux. Providers add other sources. A provider reads the live
state of a tool such as Grafana or Keycloak, and gitopsify writes it as
Infrastructure as Code (IaC) that manages the same objects. After that, the tool no
longer has to be configured by hand. The first destinations are Terraform/OpenTofu
and Crossplane (Kustomize).

This document describes the use cases, the decisions and the reasons for them. For
the user and author guides, see [providers.md](providers.md) and
[writing-providers.md](writing-providers.md).

## 1. Use cases

| # | Use case | Example |
|---|----------|---------|
| P1 | ClickOps to IaC, in place | A Grafana with 3 organizations was built by hand. It becomes one Terraform workspace (or one Kustomization) per organization that manages those same objects. The first `terraform plan` imports the objects and changes nothing |
| P2 | Several instances | `ops`, `dev` and `edge` Grafanas are exported in one run into one tree, with one workspace per instance and organization |
| P3 | Selected objects | Only the dashboards in the `SRE` folder, and the folder they need |
| P4 | CI | A nightly job exports again with the same choices and opens a PR with what changed in the tool |
| P5 | Replicate | Read `grafana-test` and write IaC that creates the same objects in `grafana-uat`, without importing |
| P6 | New provider | Someone who knows Keycloak publishes `gitopsify-provider-keycloak` from their own repository, and gitopsify users install it by name |

The following are out of scope for now:

* Keeping the IaC in sync with later changes in the tool while respecting edits
  made to the generated files (§11).
* Data, such as dashboard versions, alert state and users' passwords.

## 2. Prior art

| Project | What it does | What we take or avoid |
|---------|--------------|----------------------|
| Terraform `import` blocks and `plan -generate-config-out` (TF ≥ 1.5, OpenTofu ≥ 1.6) | Generates HCL for resources that you list by ID | We use import blocks to adopt objects. We do not use the generated configuration, because it contains every attribute and inline JSON, has no references, and needs a Terraform run with credentials |
| Grafana's generator (`terraform-provider-grafana/pkg/generate`) | Lists the resources of a Grafana, runs `generate-config-out`, strips defaults and extracts dashboards. It has basic Crossplane output | It shows the value of extracted dashboards and `org_id` handling. It writes one flat directory with one ProviderConfig, does not split organizations, and needs Terraform |
| Terraformer | Supports many cloud providers in one binary and writes HCL | With in-tree providers, the core becomes the bottleneck. We keep providers out of tree |
| external-dns | Started with in-tree providers, then added out-of-tree webhook providers that are listed in its README | A list of known providers is enough for registration, and a narrow protocol lets providers live elsewhere |
| cert-manager | External issuers implement a small contract (a CRD) and are listed in the docs | We use the same approach of a contract and a list |
| Crossplane providers and functions | Are OCI packages. Functions are gRPC servers with a versioned request and response | We use a versioned request/response protocol. Packages and gRPC are too heavy for a CLI |
| OpenTofu registry | A Git repository with one small JSON file per provider, added by PR. Versions are read from the provider's GitHub releases (`terraform-provider-<name>`) | Our index works the same way. It is a reviewed list in Git, versions come from releases, and there is a naming convention |
| gh extensions, kubectl plugins (krew) | Executables named `gh-<x>` or `kubectl-<x>`, installed from a repository or a curated index | We find executables by name and install them from releases |

## 3. Decisions

### D1. A provider is an executable

A provider is an executable named `gitopsify-provider-<name>` in its own
repository. It speaks JSON over stdin and stdout and handles one request per
process.

Providers can be written in any language, although Go is the easiest because of the
SDK. No process has to be kept running. A provider can be debugged by hand, for
example with `gitopsify-provider-grafana describe | jq`. Credentials are passed on
stdin and never in argv.

Alternatives considered:

* go-plugin (gRPC) fits long sessions with many calls, such as Terraform's plan and
  apply. gitopsify makes one or two calls.
* Go plugins break across versions and on Windows.
* WASM cannot open network connections portably.
* Containers would require Docker.

### D2. The protocol

The protocol is `provider.gitopsify.io/v1alpha1`, and its methods are `describe`,
`check` and `discover`. `discover` has a *summary* detail level and a key scope for
interactive selection.

* Answers are streams of JSON messages that end in `done` or `error`. Streaming
  keeps memory use flat and lets gitopsify show progress. If `done` is missing, the
  provider died before it finished.
* Progress is written to stderr as JSON log lines (`log/slog`).
* Errors have a code and a hint.
* The Go SDK points `os.Stdout` at stderr, so that a stray print cannot corrupt the
  stream.

`describe` drives the CLI and the wizard, so gitopsify needs no code for specific
providers. `check` is the equivalent of `doctor` for a provider and lists the
partitions cheaply. A summary `discover` lets people pick objects without
downloading every dashboard.

### D3. The inventory is Terraform-shaped

Each resource has a kind and snake_case attributes. The kind maps to a Terraform
type and a Crossplane GVK. Markers in the attributes stand for references, secrets,
JSON values and files.

The provider names the Crossplane `*Ref` and `*SecretRef` fields and the attribute
paths that are Terraform blocks. Everything else is derived with Upjet's
conventions: field names are lowerCamelCase, and blocks keep their shape. If the
Crossplane resource of a kind is not generated by Upjet, the provider gives
`spec.forProvider` explicitly. A provider can declare one kind per upstream API
version (Dashboard, DashboardV2) and pick one for each resource.

Most Crossplane providers for SaaS tools are generated by Upjet from the Terraform
provider, so one mapping is enough for both outputs. Reference field names,
sensitive fields and the difference between blocks and attributes cannot be
derived. The provider has to state them, and gitopsify does not guess.

### D4. Instances, partitions and workspaces

* An instance is one connection with one credential.
* A partition is a division inside the tool, such as a Grafana organization or a
  Keycloak realm.
* A workspace is one Terraform root module and one Kustomization. There is one for
  each combination of instance and partition. Objects that belong to no partition
  go to `_instance`.

A partition can carry provider settings. These are attributes for the Terraform
provider block and fields for the Crossplane ProviderConfig. For Grafana with basic
auth, this is `org_id`. Credentials that are scoped to an organization (tokens) are
one instance per organization.

This gives each organization its own state and limits the blast radius of a change.
The same split works for both outputs. The credential decides what one connection
can see: Grafana's provider refuses `org_id` with tokens, and objects that belong to
the whole instance need server-admin credentials.

### D5. Adopt by default

The export adopts existing objects by default. `--no-adopt` writes configuration
that replicates them instead.

* Terraform gets `import` blocks.
* Crossplane objects get `crossplane.io/external-name` and management policies
  without `Delete` and `LateInitialize`. The first sync only observes. This is done
  with a Kustomize component that the user removes after checking that the objects
  are Ready.

The objects already exist, because gitopsify has just read them. The first plan or
sync must therefore change nothing, and deleting the IaC must not delete the objects
in the tool until the user asks for it. Crossplane has no plan step, so an
observe-only sync takes its place.

### D6. No secret in a tracked file

Secret values that the tool returns become sensitive variables in Terraform, or
Secrets referenced by `*SecretRef` in Crossplane. They are only written when
`secretValues: local` is set, and only to git-ignored files (`.secrets/` and
`*.secrets.auto.tfvars`).

Some secrets are left out and listed in the report. These are values that the tool
never returns, and secrets for which the Crossplane resource has no `*SecretRef`.
Leaving out a secret that cannot be read keeps the first plan clean.

The cluster migration follows the same rule.

### D7. Install from GitHub releases, find through an index

Providers are installed from GitHub releases by convention:

* `owner/name` resolves to `github.com/<owner>/gitopsify-provider-<name>`.
* The asset is `gitopsify-provider-<name>_<version>_<os>_<arch>.tar.gz` (`.zip` on
  Windows).
* The asset is checked against the checksums file of the release. If the export
  file pins checksums per platform, it is checked against those too.

A short name is looked up in `providers/index.yaml` in this repository, which is
also embedded in the binary for offline use. The index records the numeric ID of
each repository, so that a renamed or re-registered account cannot serve the name.
For a private index, use `--index` or `GITOPSIFY_PROVIDER_INDEX`. During
development, a provider can be found on `PATH`.

This follows OpenTofu. There is no registry service, a provider is registered with a
reviewed PR, and versions come from releases. Pinned checksums make CI reproducible
and detect a release that was changed.

### D8. Go SDK in a separate module

The SDK is a separate module, `github.com/hayone1/gitopsify/sdk`, that only uses the
standard library. This way providers do not inherit gitopsify's dependencies or Go
version.

`sdk/sdktest` has conformance checks. It also validates the output against the
upstream Terraform schema (`terraform providers schema -json`) and the Crossplane
CRDs.

An unknown marker is an error on both sides. Without this, a newer SDK could
silently write a secret as plain text.

### D9. Provider names

Providers are named `gitopsify-provider-<name>`. This follows Terraform's
`<tool>-provider-<name>` pattern.

The names `{terraform,crossplane}-provider-<name>` were rejected.
`terraform-provider-grafana` and `crossplane-provider-grafana` are Grafana's own
repositories. Using the same names would cause collisions on GitHub and in Go module
paths, and would confuse people. One gitopsify provider also produces both outputs.

### D10. No Git submodules of upstream providers

The upstream Terraform or Crossplane provider is not included as a Git submodule. A
gitopsify provider needs the upstream *schema* but not its source. Submodules do not
work with Go modules or `go install`. They need `--recursive` clones and manual
version bumps, and they pull a large repository for a few names.

Providers do the following instead:

* Pin the upstream versions in `describe`. They end up in `required_providers` and in
  the Crossplane `Provider`.
* Keep the upstream schema and CRDs as test data, and validate against them with
  `sdktest`.
* Test the output with the real tools. `terraform plan` must be clean, and the
  Crossplane objects must become Ready.

A provider written in Go *may* depend on the upstream provider as a Go module to
reuse its API client or readers. The reference provider does not do this, so that it
stays small and independent of a large dependency graph.

### D11. Configuration files are Kubernetes-style resources

gitopsify's own files have `apiVersion`, `kind`, `metadata` and `spec`, like
Grafana's dashboards outside Kubernetes. They can be written in YAML, JSON or HCL.
HCL's attribute syntax mirrors the JSON form. A file can hold several resources as
YAML documents, a JSON array, `kind: List` or `items = [...]`.

* `kind: Export` (`gitopsify-<provider>.yaml`,
  [schema](gitopsify-export.schema.json)) describes an export. The wizard writes one
  so that CI can repeat the same choices with `--no-input`.
* `kind: Migration` (`gitopsify.yaml`) describes a cluster migration. `init` and
  `generate` write it in the resource form, in the syntax of the file's extension.
  The layout that v0.1 wrote, with the fields at the top level, is still read. The
  schema accepts both.

Secrets in these files are always references (`env:`, `file:`) and never values.

This makes CI declarative and works with existing tools. Editors can validate the
files with JSON Schema, Lists work as in `kubectl`, and the HCL library is used so
that we do not need our own parser. The same resources can later be reconciled
continuously, either by a `gitopsify sync` loop or as CRDs watched by a controller.

### D12. Re-exports are safe

Without the rules below, the next apply could delete live objects after a dashboard
is renamed, after an alerting API returns 500 during a nightly run, or after the
selection is narrowed.

* Names are stable per resource key and recorded in `.gitopsify/export.json`
  (Terraform address, Kubernetes name, file paths and workspace directory). Renaming
  a dashboard does not rename its address.
* A resource that was exported before and is now missing gets
  `removed { lifecycle { destroy = false } }` (Terraform ≥ 1.7, OpenTofu ≥ 1.10).
* Terraform files are self-contained per kind. Each has the resources, imports,
  variables and removed blocks of its kind. A run only rewrites the workspaces,
  formats and kinds that it read completely.
* A read is partial when the provider reports a warning for a partition or kind. The
  export then fails unless `--allow-partial` is set, which keeps the previous files
  of the incomplete scopes.
* A selection only adds objects. Objects that were exported before stay until they
  are deleted in the tool or dropped with `--prune`.
* When the kind, partition or Terraform type of an object changes, a removed block is
  kept for its old address.
* `.gitopsify/export.json` also records a hash of every file written, so that hand
  edits are detected and can be merged later. The git-ignored secret files are not
  hashed, because anyone who can read the repository could use the hash to check
  guesses of the secrets offline. These files are rewritten from the tool every time.

### D13. The SDK is in this repository, and providers start from a template

The SDK stays a nested module (`sdk/`, tagged `sdk/vX.Y.Z`). Providers start from
[gitopsify-provider-template](https://github.com/hayone1/gitopsify-provider-template),
a GitHub template repository that contains:

* A working provider for a made-up tool
* A rename tool (`go run ./tools/prepare`)
* `make upstream`, which fetches the pinned Terraform schema and the CRDs of the
  Crossplane package for the tests
* `make record`
* CI and release workflows
* `AGENTS.md`

Terraform has the same split (terraform-plugin-framework and
terraform-provider-scaffolding-framework), and so does Crossplane
(crossplane-runtime/Upjet and upjet-provider-template).

The SDK and its client (`pkg/provider`) change together in one pull request and are
tested together. Go only fetches the `sdk/` directory, so providers do not download
gitopsify. A template is copied once and is then owned by the author, whereas a
generator would need maintenance for every change. Helpers that every provider needs,
such as `Resource.Summary`, go into the SDK and are kept out of the template.

## 4. Protocol (v1alpha1)

```text
gitopsify ──stdin: Request (JSON)──► gitopsify-provider-<name> <method>
          ◄─stdout: stream of Messages, ending with done or error
          ◄─stderr: JSON log lines (progress), or plain text
```

`describe` takes no stdin and returns a `Description` with:

* The name, version and protocols of the provider.
* The connection settings. Each has a name, environment variable, whether it is
  secret or required, a default, and the Terraform provider attribute and Crossplane
  credential key it maps to.
* The noun used for a partition.
* The kinds, with their Terraform type and blocks, and their Crossplane GVK and
  renames. A kind can be optional.
* The upstream Terraform provider (source, version) and Crossplane provider (package,
  ProviderConfig kind).

`check` returns a `CheckResult` with the target (product, version, address), the
identity, the partitions that the identity can see, and whether each kind can be
read.

`discover` returns a stream of these messages:

| Message | Meaning |
|---------|---------|
| `partition` | A partition |
| `resource` | A resource |
| `skipped` | An object that was left out on purpose, with the reason, for example because it is provisioned from files or read-only |
| `warning` | Something that could not be read. If it has a partition and a kind, that scope is incomplete |

The scope in the request narrows partitions, kinds and keys. `detail: summary` asks
for keys, names and dependencies without attributes.

On failure, the exit code is not 0 and the provider returns
`{"error": {"code", "message", "hint"}}`. The codes are `invalid-settings`,
`unauthenticated`, `forbidden`, `unreachable`, `unsupported`, `canceled` and
`internal`.

The following is an example of a resource:

```json
{
  "key": "dashboard/2/k8s-overview",
  "kind": "Dashboard",
  "partition": "2",
  "name": "Kubernetes overview",
  "importId": "2:k8s-overview",
  "attributes": {
    "folder": {"$ref": "folder/2/sre", "attr": "uid", "crossplane": "folderRef", "value": "sre"},
    "config_json": {"$file": "dashboards/sre/kubernetes-overview.json", "content": {"title": "Kubernetes overview"}}
  }
}
```

| Marker | Terraform | Crossplane |
|--------|-----------|------------|
| `{"$ref": key, "attr", "crossplane", "value"}` | `grafana_folder.sre.uid` when the target is in the same workspace. Otherwise the literal `value` | `folderRef: {name, namespace}` replaces the field when the target is exported. Otherwise the literal `value`. List items always use the literal `value`, because Crossplane's resolver would rewrite the atomic list and conflict with server-side apply |
| `{"$secret": name, "value"?, "crossplane"?}` | `var.<name>` (sensitive). The value is in a git-ignored `<kind>.secrets.auto.tfvars` next to it | `<field>SecretRef: {name, key}` (`{name}` for maps). The Secret is under `.secrets/crossplane/` |
| `{"$json": any}` | `jsonencode({...})` | The JSON text |
| `{"$file": path, "content"}` | `file("${path.module}/<path>")`. The content is written to the file | The content inline, as a YAML block scalar |

File content is written inline for Crossplane. A Kustomize generator with
`replacements` also works, but it needs a placeholder that a renamed target silently
keeps. In testing, its build time grew to 35 s for 2000 dashboards.

## 5. Layout

```text
<out>/
  EXPORT_REPORT.md                 # what was exported, skipped, needs secrets; next steps
  .gitignore                       # .secrets/, .terraform/, state files
  .gitopsify/export.json           # stable names and owned files (D12)
  .secrets/                        # git-ignored: tfvars and Secrets with values
  terraform/
    README.md
    <instance>/<partition>/        # one root module per workspace
      versions.tf  providers.tf    # required_providers, provider block (+ partition settings), backend
      <kind>.tf ...                # resources, imports, variables and removed blocks of one kind
      dashboards/<folder>/<name>.json
  crossplane/
    README.md
    setup/                         # the Provider package: apply first
    kustomization.yaml             # every workspace (+ the observe-only component while adopting)
    components/observe-only/
    <instance>/<partition>/        # namespace, ClusterProviderConfig, managed resources, kustomization
```

Names are derived from display names:

* They are lowercase and separated by `_` or `-`. Terraform names that would start
  with a digit get a leading `_`.
* When no usable characters are left, the name is `r_` or `r-` plus a hash. For files
  it is `file-` plus a hash.
* They are unique per kind and workspace, ignoring case, and avoid file names that are
  reserved on Windows.
* They stay as recorded in `.gitopsify/export.json`.
* Namespaces have at most 63 characters.

## 6. CLI

```text
gitopsify provider list                     # installed and on PATH
gitopsify provider search [term]            # the index
gitopsify provider install grafana[@v0.1.0] # or owner/name
gitopsify provider remove grafana
gitopsify provider info grafana             # settings, kinds, outputs (describe)
gitopsify export [provider]                 # wizard on a terminal
gitopsify export grafana --to terraform --partition main-org --kind Dashboard,Folder --no-input
gitopsify export grafana --dry-run          # what would be written
```

The wizard goes through these steps:

1. Choose a provider, and install it from the index if needed.
2. Enter the connection settings. Settings from the environment are used first, and
   secrets are masked.
3. Run `check`.
4. Choose the partitions and the kinds.
5. Export all objects or pick some of them, using a summary `discover`.
6. Choose the outputs, whether to adopt or replicate, and the output directory.
7. Review the summary, confirm, and write the files.
8. Show the next steps.

The wizard offers to save the answers to `gitopsify-<provider>.yaml`, which can be
used in CI to repeat the export.

## 7. Selection

Resources are addressed as `<Kind>/<partition>/<name>`, with the slugs shown by
`--dry-run`. Slugs are used because titles can contain `/`. Addresses are matched with
globs (`--include`, `--exclude`) after `--partition` and `--kind` are applied.

Selecting an object also selects what it references, such as the folder of a dashboard
or the parent of a folder. Use `--no-deps` to turn this off.

## 8. Testing

* The SDK has tests for protocol round trips, `sdktest.Conformance`, and `sdktest`
  validation against a Terraform schema dump and CRDs.
* gitopsify has golden trees generated from a fixture provider, for which the test
  binary acts as the provider. The tests run `terraform validate` and
  `kustomize build` on the golden output. They also cover the safety of re-exports
  (renames, partial reads and narrowed scopes).
* Providers have unit tests against a fake HTTP API that replays recorded answers. The
  output is validated against the pinned upstream schema and CRDs (`make record` and
  `make upstream` in the template).
* Providers also have a live test against the real tool in Docker. It exports the
  tool and checks that `terraform plan` only shows imports, and that the Crossplane
  objects become Ready and Synced without changing the tool.

## 9. Requirements of the output

* Terraform ≥ 1.7 or OpenTofu ≥ 1.10, for `removed` blocks with `lifecycle`.
* Crossplane ≥ 2.0, for namespaced managed resources (`*.m.crossplane.io`).

Terraform state is local unless `output.terraform.backend` is set. Each workspace then
gets a backend block, and `{workspace}` can be used in its settings.

## 10. Known limitations

These limitations were found in review and testing. They were left on purpose or for
later.

### Release integrity

Checksums prove that a download matches its release. Pinned checksums, which cover all
platforms and come from the export file, prove that it matches what was reviewed.
Neither proves who built it. Verifying GitHub artifact attestations is future work.

The hash of the installed binary is kept next to it. This detects corruption, but it
does not protect against someone who can write to the providers directory. Providers
run with the permissions of your user.

### OpenTofu 1.7 to 1.9

These versions accept `required_version = ">= 1.7.0"` but do not support `lifecycle`
inside `removed` blocks. They fail with a parse error, and nothing is destroyed. Use
OpenTofu 1.10 or later.

### Secrets the tool does not return

The first plan cannot be clean when such secrets are set. For example, Grafana does not
return the secrets of contact points to Terraform, so adopting them rewrites them once
with the same values. Secrets that Grafana never returns, such as data source
passwords, are left out and reported.

### The mapping belongs to the provider

The mapping is tested by the live test of the provider, and gitopsify does not verify
it. Fields that the upstream schema does not mark as sensitive cannot be referenced from
a Crossplane Secret.

If a provider cannot express an object completely, it skips the whole object and gives
the reason. For Grafana, this applies to:

* Contact points with unmapped integrations or settings
* Notification policies with legacy matchers
* Dashboards stored with the new layouts of Grafana 13
* Teams whose preferences Terraform refuses

### Re-exports keep history

Objects that are gone keep their state entry and their `removed` block, because dropping
either could make a later apply destroy them. Both accumulate until you delete them by
hand. Import blocks are written again on every export. They do nothing once the object
is imported.

### Large Crossplane objects

A dashboard is stored in `spec` and again in `status.atProvider`. The report warns about
objects above 512 KiB, because the limit of etcd is 1.5 MiB. Use server-side apply for
them.

### An object changes kind and the old kind is not exported

An object can move to another kind of the same Terraform type. If the export does not
include the old kind, the files of both kinds declare the address, and Terraform stops
with "Duplicate resource". Nothing is destroyed. Export both kinds once to fix it.

### Other limitations

* Two `gitopsify provider install` runs of the same provider at the same time can race.
* Line numbers in YAML errors may not match the file when it has several documents.
* A summary listing, which the object picker in the wizard uses, can show objects that
  the full read then skips.

## 11. Next: continuous use

Re-exports are safe (D12), but they are also authoritative. Hand edits to generated
files are overwritten.

Keeping hand edits requires a three-way merge between the last export, the current
export and the files in Git. The merge would be keyed by the stable resource keys and
names in `.gitopsify/export.json`.

Exports and migrations are declarative resources (D11). Continuous use can therefore be
built in one of two ways:

* A loop, `gitopsify sync`, that runs in CI or a CronJob.
* A controller that reconciles `Export` objects in a cluster and reports in their
  `status` what changed in the tool.

This will be covered by the next design.
