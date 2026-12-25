# Design: provider registry website (proposal)

Status: proposal, to be agreed on before building. See also
[DESIGN-providers.md](DESIGN-providers.md), where decision D7 describes the
provider index.

## Goal

The registry is a public site where people can find gitopsify providers and decide
whether to use one, similar to registry.terraform.io or Artifact Hub. For each
provider it shows:

* What the provider reads
* Which Terraform and Crossplane providers it writes configuration for
* Its settings and versions
* How to install it

Provider authors get a "publish your provider" page that leads to the template.

## Data

The registry only uses data that already exists. Nothing else is entered by hand.

| Source | Gives |
|---|---|
| `providers/index.yaml` (reviewed PRs) | Which providers are listed, repository ID, maturity, maintainers |
| Each provider's GitHub releases | Versions, dates, archives, checksums, attestations |
| `gitopsify-provider-<name> describe` of each release | Kinds (Terraform types, Crossplane GVKs), settings and their environment variables, partition noun, upstream provider versions |
| The repository at the release tag | README |

The CLI uses the same `describe` contract, so the registry always matches what the
provider does.

## How it's built

A generator in this repository writes a static site. It is written in Go, in
`cmd/registry` or `internal/registry`, and reuses `pkg/provider` for the index,
downloads, checksum checks and parsing of `describe`. Its output is:

* HTML pages from Go templates
* A JSON API (`/v1/providers.json`, `/v1/providers/<name>.json`), which
  `provider search` in the CLI can use later in place of the embedded index

Search and filters (output, which is Terraform or Crossplane, and maturity) run in
the browser over the JSON, so no server is needed.

The site is hosted on GitHub Pages. A workflow rebuilds it when the index changes,
on an hourly schedule, and when a provider release triggers it with
`repository_dispatch`.

Calling `describe` in CI means running third-party code. The job that does this
takes the following precautions:

* It has no secrets and no write token.
* It verifies the checksum first, and the attestation when there is one.
* It runs the binary without network access (`unshare -n` or
  `docker run --network none`) and with a timeout.

## Pages

* Home: search, filters, and a card for each provider with its title, description,
  outputs, maturity and latest version.
* Provider: install and export commands, a table of kinds (kind, Terraform type,
  Crossplane GVK), a table of settings (name, environment variable, whether it is
  secret), upstream versions, README, list of versions, and links to the
  repository and issues.
* Publish a provider: the template, the rules of the index, and conformance.

## Open questions

1. Which domain should the site use? It needs a DNS zone, and the existing one is
   taken. Until there is one, the site can use
   `hayone1.github.io/gitopsify-registry` or a project page.
2. Where should it live? The recommendation is to keep the generator in this
   repository, because it shares `pkg/provider`, and to publish the site from its
   own repository or Pages branch.
3. Should the same site also host gitopsify's documentation later? The domain
   would then become the home of the project.
