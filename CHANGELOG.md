# Changelog

This project follows [semantic versioning](https://semver.org). Before 1.0, minor
releases can contain breaking changes. These are listed under "Changed".

## [Unreleased]

## [0.3.0]

### Added

- Web UI (alpha). Run `gitopsify ui` to scan a cluster, select apps, and generate
  and push a repository from the browser ([docs](https://github.com/hayone1/gitopsify/blob/main/docs/web-ui.md)).
- Server for teams (alpha). `gitopsify server` and a Helm chart, with single
  sign-on, roles per cluster and tool, impersonation, audit logs, session
  management and support for multiple replicas with PostgreSQL.
- `gitopsify login` and `gitopsify run` to use the server from the CLI (alpha).
- Scheduled sync (alpha). Run gitopsify from a CronJob or CI and open a pull request
  when the cluster has changed. Adds `--push-branch`, `--exit-code` and `--dry-run`
  to `generate` ([docs](https://github.com/hayone1/gitopsify/blob/main/docs/scheduled-sync.md)).
- `output.merge` to choose whether edited and unmanaged files are overwritten, kept
  or cause an error.
- `adopt.existing` (`--existing`) to skip objects that another tool already manages
  in the target cluster.
- OpenTelemetry traces, metrics and logs. Disabled by default.
- Build attestations for archives, packages, the image and the Helm chart, and SBOMs
  for archives and packages.
- Homebrew and Scoop packages.

### Changed

- `bootstrap` installs Argo CD v3.6.7 and Flux v2.10.2 by default. It also waits for
  Argo CD's Redis, and retries when the install manifests cannot be downloaded.
- Overlays are now strategic merge patches. Items removed from a list for one
  environment stay removed.
- gitopsify no longer regenerates an output directory from a different cluster
  unless you pass `--force`.
- `migrate --env` no longer changes the files of other environments.
- The next steps that `generate` prints now include `-c <output>/gitopsify.yaml` when
  you used flags that are not in your `gitopsify.yaml`. Without it, the commands did
  not use those options. They also repeat `--from-file` and say when connection
  flags have to be passed again.

### Security

- Fixed a path traversal in `generate`. A crafted Helm release in the source cluster
  could write files outside the output directory or into `.git`. Please upgrade if
  you read clusters where other people can install Helm releases.
- Updated dependencies, including Go 1.27.5 and `golang.org/x/net`.

## [0.2.0] - 2026-11-08

### Added

- Providers and `gitopsify export`, to export other tools to Terraform or Crossplane.
  The first provider is Grafana.

### Changed

- Configuration files are now Kubernetes-style resources in YAML, JSON or HCL. Files
  from v0.1 still work.

## [0.1.1] - 2026-10-22

- Added a Docker image, examples and terminal recordings.

## [0.1.0] - 2026-10-22

- First release.

[Unreleased]: https://github.com/hayone1/gitopsify/compare/v0.2.0...HEAD
[0.3.0]: https://github.com/hayone1/gitopsify/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/hayone1/gitopsify/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/hayone1/gitopsify/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/hayone1/gitopsify/releases/tag/v0.1.0
