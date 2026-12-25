# TODO

This is the longer-term list. gitopsify is released but not announced yet. The user will
announce it after extensive work on the registry and the web UI.

[HANDOFF.md](HANDOFF.md) has the state of the current work and its next steps. Move items
there when work on them starts.

## New

- [ ] Registry website ([design proposal](docs/DESIGN-registry.md), waiting for the user's
  answers). This is a public site that lists providers, like the Terraform Registry or
  Artifact Hub.
  - It has search and a page per provider. The page shows the README, the kinds with their
    Terraform and Crossplane types, settings, versions from the provider's GitHub releases,
    the install command and the maturity.
  - It is built from `providers/index.yaml` and the releases of the providers.
  - It is static, generated in CI and hosted on GitHub Pages, unless something needs a
    server.
  - It needs a domain. Ask the user for a DNS zone, because the existing one is taken.
- [x] Web UI (merged, first in v0.3.0-rc.1). See [docs/web-ui.md](docs/web-ui.md) and the
  [design](docs/DESIGN-webui.md). Next steps:
  - [ ] Diff against the target, and bootstrap and status, from the UI. These change
    clusters, which runs never do yet.
  - [x] Revocable sessions (profile page, with records in the store).
  - [ ] Editing clusters, tools and bindings in the UI. Today they are set in the Server
    resource, from Git.
  - [x] A JSON Schema for the Server resource (docs/gitopsify-server.schema.json).
  - [ ] Scheduled scans (drift reports).
  - [ ] Helm values with secrets. Write them as encrypted values files, or as a Secret for
    Flux `valuesFrom`, instead of redacting them by key name.
  - [ ] Batched writes of run logs, and runs that survive a rolling update.

## Providers

- [ ] Continuous use. This needs a three-way merge of re-exports with hand edits, and then a
  `gitopsify sync` loop or a controller that reconciles `Export` resources
  (docs/DESIGN-providers.md §11).
- [ ] Grafana provider: more contact point integrations, Grafana 13 v2 dashboards, users and
  SSO.
- [ ] More providers from the template (Keycloak, Vault and others).
- [ ] Verify the signatures of provider releases (artifact attestations).

## Distribution

- [x] Homebrew tap, Scoop bucket and mise.
- [ ] winget. The first version is submitted in
  [microsoft/winget-pkgs#517488](https://github.com/microsoft/winget-pkgs/pull/517488). Add
  winget to the README and docs/install.md once it is merged, and set `WINGET_TOKEN`.
- [ ] AUR. It is configured in `.goreleaser.yaml` and needs an AUR account
  (docs/development.md, "Package managers").
- [ ] Krew, homebrew-core, nixpkgs, Chocolatey, and apt and yum repositories.
- [ ] CI workflow for `make live` (needs an HCLOUD token secret).
