# Writing a provider

A provider adds support for a tool to gitopsify. It reads the tool's API and maps its objects
to the resources of the tool's Terraform provider. gitopsify does the rest:

* The wizard and the flags for CI
* Connection settings
* The directory layout for each partition
* Terraform and Crossplane output, including adoption and references
* Keeping secrets out of Git
* Safe repeated exports
* The report

See [DESIGN-providers.md](DESIGN-providers.md) for the design.

There is an SDK, a template and a reference provider, similar to Terraform and Crossplane:

| | gitopsify | Terraform | Crossplane |
|---|---|---|---|
| SDK | [`github.com/hayone1/gitopsify/sdk`](../sdk) | terraform-plugin-framework | crossplane-runtime, Upjet |
| Template | [gitopsify-provider-template](https://github.com/hayone1/gitopsify-provider-template) | terraform-provider-scaffolding-framework | upjet-provider-template |
| Reference provider | [gitopsify-provider-grafana](https://github.com/hayone1/gitopsify-provider-grafana) | | |

## Start from the template

```sh
gh repo create acme/gitopsify-provider-keycloak --template hayone1/gitopsify-provider-template --public --clone
cd gitopsify-provider-keycloak
go run ./tools/prepare -name keycloak -title Keycloak
make test
```

The template is a working provider for an example notes app. It includes tests, release
workflows and instructions for AI agents (`AGENTS.md`). `prepare` renames it for your tool.

Then replace the notes app with your tool in these files:

| File | Contents |
|---|---|
| `describe.go` | Settings, kinds and upstream providers |
| `client.go` | The API client |
| `provider.go` | `Check` |
| `read.go` | One reader for each kind |

`make upstream` downloads the pinned Terraform schema and Crossplane CRDs that the tests
validate against. `make record` records the responses of your tool for the tests.

The rest of this page describes the contract that the template implements.

## The contract

The repository and the executable must be named `gitopsify-provider-<name>`, like Terraform's
`terraform-provider-<name>`. The name can contain lowercase letters, digits and dashes. Do not
use the name of the upstream Terraform or Crossplane provider, because their repositories
already use those names.

gitopsify runs the executable once for each call:

* `describe` has no input.
* `check` and `discover` read a JSON request from stdin.

The provider writes JSON messages to stdout. The last message is `{"done":{}}` or
`{"error":{...}}`. Progress is logged to stderr as JSON lines. The protocol is
`provider.gitopsify.io/v1alpha1`, and its types are in
[`sdk/protocol.go`](../sdk/protocol.go).

You can write a provider in any language. For Go, the SDK implements the protocol:

```sh
go get github.com/hayone1/gitopsify/sdk
```

The SDK is a separate module and only depends on the standard library.

## In Go

```go
package main

import "github.com/hayone1/gitopsify/sdk"

func main() { sdk.Serve(&provider{}) }

type provider struct{}

func (p *provider) Describe() sdk.Description { /* below */ }

// Check connects with req.Settings and lists the partitions the credentials see.
func (p *provider) Check(ctx context.Context, req sdk.Request) (*sdk.CheckResult, error)

// Discover sends partitions and resources as it finds them.
func (p *provider) Discover(ctx context.Context, req sdk.Request, out sdk.Emitter) error
```

`sdk.Serve` handles the command line, stdin and stdout, cancellation (Ctrl-C and timeouts) and
panics. It also redirects `os.Stdout` to stderr, so that a print statement cannot corrupt the
response.

Use `sdk.Logger(ctx).Info(...)` for logging. gitopsify shows Info messages as progress.

### Describe

```go
sdk.Description{
    Name: "keycloak", Title: "Keycloak", Version: version,
    Settings: []sdk.Setting{
        {Name: "url", Description: "the server URL", Env: "KEYCLOAK_URL", Required: true,
            Terraform: "url", Crossplane: "url"},
        {Name: "client_secret", Description: "...", Env: "KEYCLOAK_CLIENT_SECRET", Secret: true, Required: true,
            Terraform: "client_secret", Crossplane: "client_secret"},
    },
    Partition: sdk.Noun{Singular: "realm", Plural: "realms"},
    Kinds: []sdk.Kind{
        {Name: "Client", Plural: "Clients", Description: "OpenID Connect clients",
            Terraform:  &sdk.TerraformType{Type: "keycloak_openid_client", Blocks: []string{"authentication_flow_binding_overrides"}},
            Crossplane: &sdk.CrossplaneType{APIVersion: "openidclient.keycloak.m.crossplane.io/v1alpha1", Kind: "Client"}},
    },
    Terraform:  &sdk.TerraformProvider{Name: "keycloak", Source: "keycloak/keycloak", Version: "~> 5.0"},
    Crossplane: &sdk.CrossplaneProvider{Name: "provider-keycloak", Package: "xpkg.upbound.io/crossplane-contrib/provider-keycloak:v2.0.0",
        ProviderConfig: sdk.GVK{APIVersion: "keycloak.m.crossplane.io/v1beta1", Kind: "ClusterProviderConfig"}},
}
```

`Settings` are the connection settings. Use the environment variables of the upstream Terraform
provider, so that the same environment works for gitopsify and `terraform plan`. `Terraform` is
the name of the attribute in the provider block. `Crossplane` is the key in the Crossplane
credentials JSON. Upjet providers use the Terraform names.

`Partition` is what the tool uses to divide its objects, such as realms or organizations. Each
partition becomes a workspace. Objects that belong to the whole instance have an empty
partition.

`Kinds` map to a Terraform resource type and a Crossplane GVK:

* `Blocks` lists the attribute paths that are nested blocks in the Terraform schema.
  `sdktest.TerraformBlocks` reads them from a schema dump.
* If the Crossplane resource is not generated by Upjet, set `Crossplane.Explicit` and set
  `Resource.Crossplane` yourself.
* Set `Optional` for kinds that most people do not need.

Set `Version` and `Package` to the versions of the upstream Terraform and Crossplane providers
that you tested your output with.

### Check

`Check` connects to the tool and returns:

* What it is connected to, and as which user
* The partitions
* Whether each kind can be read

If it fails, return `sdk.Errorf(code, ...)` and use `WithHint(...)` to tell the user what to do.
gitopsify shows both. The codes are in [`sdk/errors.go`](../sdk/errors.go), and
`sdk.CodeForHTTPStatus` returns the code for an HTTP status.

### Discover

For each partition in `req.Scope`, send `out.Partition(...)` and then the resources:

```go
out.Resource(sdk.Resource{
    Key:       "client/" + realm + "/" + c.ID,     // stable, unique per instance
    Kind:      "Client",
    Partition: realm,
    Name:      c.ClientID,                          // display name: file and resource names come from it
    ImportID:  realm + "/" + c.ID,                  // what `terraform import` takes
    ExternalName: c.ID,                             // only when Crossplane's external-name differs
    Attributes: map[string]any{                     // the Terraform arguments, by schema name
        "realm_id":  sdk.Ref("realm/"+realm, "id", realm, "realmIdRef"),
        "client_id": c.ClientID,
        "client_secret": sdk.Secret("client_secret", c.Secret, "clientSecretSecretRef", "client secret"),
        "extra_config":  map[string]any{"key": "value"},
    },
})
```

Attribute values are JSON values or one of these markers:

| Marker | Used for |
|---|---|
| `sdk.Ref(key, attr, value, crossplaneRef)` | An attribute that contains the ID of another object. If both objects are in the same workspace, Terraform gets a reference and Crossplane gets the `*Ref` field that you name. Otherwise, the literal value is used. Crossplane also gets the literal value inside blocks, because resolving a reference there would rewrite the list and conflict with server-side apply |
| `sdk.Secret(name, value, crossplaneSecretRef, description)` | Every attribute that is marked as sensitive in the Terraform schema. Set `value` to nil if the tool does not return it. The attribute is then left out and listed in the report |
| `sdk.JSON(v)` | A string attribute that contains JSON. Pass `sdk.RawJSON` to keep the order of the keys |
| `sdk.File(path, content)` | A large document, such as a dashboard. It is written to its own file |

Use `out.Skip(sdk.Skipped{...})` for objects that you leave out on purpose, and include the
reason. For example, an object can be provisioned from files, managed by another system, or
impossible to export without losing data.

Use `out.Warn(sdk.Warning{Partition, Kind, Message})` when something cannot be read. Always set
`Partition` and `Kind`. gitopsify then keeps the files of the previous export for that partition
and kind, and does not treat the objects as deleted. Without them, the whole instance counts as
incomplete, and gitopsify does not detect deleted objects anywhere in it.

Only read what is requested in `req.Scope` (partitions, kinds and keys). If `req.Detail` is
`sdk.DetailSummary`, only send keys, names and `DependsOn`, without attributes. People can
then pick objects without waiting for a full export. `res.Summary()` removes the attributes and
keeps the references.

### Getting a clean first plan

* Send every attribute whose value differs from the default in the schema. Use the types from
  the schema, for example the string `"1"` instead of the number 1.
* Leave out computed-only attributes and values that the tool assigns, such as IDs and
  versions.
* If you cannot map a part of an object and the upstream provider would delete that part, skip
  the whole object. An example is a contact point with an integration that you do not support.
* Check for authoritative attributes, such as member lists, and for singletons that always
  exist, such as a default organization.

## Testing

1. Run the conformance tests against a fake API (`httptest`):
   ```go
   sdktest.Conformance(t, provider.New("test"), sdk.Request{Settings: map[string]string{"url": srv.URL}})
   ```
2. Validate against the upstream schemas. Store the output of `terraform providers schema -json`
   (only the types you use) and the Crossplane CRDs of the pinned versions in `testdata/`.
   `make upstream` downloads both. Then check every resource against them:
   ```go
   sdktest.ValidateTerraform(schema, d, inv)   // names, types, blocks, required, sensitive → Secret
   sdktest.ValidateCrossplane(crds, d, inv)    // derived fields, *Ref / *SecretRef names, types
   ```
3. Test with real responses. Record what the tool returns and replay it in unit tests. In the
   template and the Grafana provider, `make record` does this. The client saves every response
   while `GITOPSIFY_<NAME>_RECORD` is set to a directory.
4. Test against the real tool in Docker:
   * Run `gitopsify export`.
   * Run `terraform plan`, which should only show imports. Run `terraform apply`, and then
     `terraform plan` again, which should show no changes.
   * Check that the Crossplane objects become Ready and Synced, first while observing and then
     while managing, and that the tool does not change.

   `test/live/crossplane.sh` in the Grafana provider does all of this on a throwaway machine.

Always run the live test, because it is the only one that shows that the mapping is correct.

## Using upstream code

You only need the schema of the upstream provider. Pin the versions in `Describe`, store the
schema and CRDs as test data, and validate against them.

Do not add the upstream provider as a Git submodule. Submodules do not work with Go modules or
`go install`, need `--recursive` clones and manual updates, and download a large repository for
a few names. If you want to use the API client of the upstream provider, add it as a Go module
dependency.

## Releasing

Publish GitHub releases with a checksums file and archives named
`gitopsify-provider-<name>_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows). These are the
defaults of GoReleaser with `project_name: gitopsify-provider-<name>`. You can start from the
`.goreleaser.yaml` in the Grafana provider, which is also in the template. Build for linux,
darwin and windows on amd64 and arm64.

Use a tagged version of the SDK (`go get github.com/hayone1/gitopsify/sdk@latest`). `go install`
and the release workflow do not accept `replace` directives.

## Listing it in the index

`gitopsify provider install <name>` and `gitopsify provider search` read
[`providers/index.yaml`](../providers/index.yaml). To list your provider, open a pull request
that adds it to the file. Keep the list sorted by name:

```yaml
  - name: keycloak
    source: acme/keycloak                  # github.com/acme/gitopsify-provider-keycloak
    description: "Keycloak: realms, clients, roles, groups, identity providers"
    homepage: https://github.com/acme/gitopsify-provider-keycloak
    maturity: alpha
    outputs: [terraform, crossplane]
    maintainers: [acme]
    repoId: 123456789                      # gh api repos/acme/gitopsify-provider-keycloak --jq .id
```

A listed provider must have:

* A public repository
* A release with the archives described above
* A passing `sdktest.Conformance` test

The index does not contain versions, because they are read from your releases. `repoId` makes
sure that the name keeps pointing to your repository, even if someone else takes over the
account.

Providers that are not listed can be installed by source, for example
`gitopsify provider install acme/keycloak`. gitopsify also finds any executable named
`gitopsify-provider-*` on your `PATH`. You can use this to test a provider during development:

```sh
go build -o ~/go/bin/gitopsify-provider-keycloak . && gitopsify export keycloak
```
