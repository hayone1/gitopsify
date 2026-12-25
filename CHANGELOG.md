# Changelog

What users notice, newest first. Versions follow [semantic
versioning](https://semver.org); before 1.0, a minor version may change
behaviour, and says so here. The README lists what is beta and what is alpha.

## [Unreleased]

## [0.3.0]

### New

- **Web UI** (alpha). `gitopsify ui` opens it on your machine: scan, pick apps,
  configure, generate and push in the browser ([guide](https://github.com/hayone1/gitopsify/blob/main/docs/web-ui.md)).
- **Team server** (alpha). `gitopsify server` and a Helm chart, with single
  sign-on, roles per cluster and tool, impersonation, an audit log, revocable
  sessions, and PostgreSQL for several replicas.
- **The CLI talks to a server** (alpha). `gitopsify login`, then `gitopsify run
  start`, `logs`, `publish` and more.
- **Scheduled sync** (alpha). Run gitopsify from a CronJob or CI and open a pull
  request when the cluster changed: `generate --push --push-branch`,
  `--exit-code`, `--dry-run`, and output that stays the same when nothing did
  ([guide](https://github.com/hayone1/gitopsify/blob/main/docs/scheduled-sync.md)).
- **Rules for existing repositories.** `output.merge` decides what happens to
  files you edited or added: overwrite, keep, or stop.
- **Objects already on the target.** `adopt.existing` (`--existing`) leaves out
  what another tool there owns.
- **OpenTelemetry** traces, metrics and logs, off unless you set an endpoint.
- **Signed builds.** Archives, packages, the image and the chart have GitHub
  attestations, and archives and packages an SBOM.

### Changed

- Overlays are strategic merge patches, so an item removed from a list for one
  environment stays removed.
- gitopsify refuses to regenerate an output directory from a different cluster
  unless you pass `--force`.
- `migrate --env` leaves the files of other environments alone.

### Security

- A crafted Helm release in a cluster could make `generate` write outside the
  output directory, or into `.git`. Update if you read clusters other people
  can install releases in.
- Dependency updates, including Go 1.27.5 and `golang.org/x/net`.

## [0.2.0] - 2026-11-08

- **Providers**: `gitopsify export` turns another tool's live state into
  Terraform or Crossplane, starting with Grafana.
- Configuration files are Kubernetes-style resources in YAML, JSON or HCL.
  v0.1's layout is still read.

## [0.1.1] - 2026-10-22

- A Docker image, an examples guide and terminal recordings.

## [0.1.0] - 2026-10-22

- First release: scan, generate, check, diff, bootstrap, migrate and take over
  clusters with Argo CD, Flux or plain Kustomize.

[Unreleased]: https://github.com/hayone1/gitopsify/compare/v0.2.0...HEAD
[0.3.0]: https://github.com/hayone1/gitopsify/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/hayone1/gitopsify/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/hayone1/gitopsify/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/hayone1/gitopsify/releases/tag/v0.1.0
