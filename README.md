# gitopsify

[![CI](https://github.com/hayone1/gitopsify/actions/workflows/ci.yml/badge.svg)](https://github.com/hayone1/gitopsify/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/hayone1/gitopsify)](https://github.com/hayone1/gitopsify/releases)
[![License](https://img.shields.io/github/license/hayone1/gitopsify)](LICENSE)

`gitopsify` is a CLI tool that generates GitOps repositories and Terraform from
infrastructure that is already running.

Point it at a Kubernetes cluster and it writes a Git repository for Argo CD,
Flux or plain Kustomize. Point it at a tool like Grafana and it writes Terraform
or Crossplane configuration that imports the existing resources.

You can use it to:

* Rebuild a cluster that was set up by hand as a new `uat` or `prod` cluster.
* Move an existing cluster to Argo CD or Flux without redeploying everything.
* Manage an existing Grafana (folders, dashboards, alerts, teams) with Terraform or Crossplane.
* Open a pull request from CI when somebody changes a cluster by hand.

![gitopsify scan](docs/images/scan.gif)

## Features

* Removes status, runtime metadata, defaults and cluster-assigned values from manifests
* Skips system objects, objects created by controllers and platform add-ons, and lists everything it skipped with the reason
* Keeps Helm releases as charts with their version and values
* Orders CRDs, operators and workloads using Argo CD sync waves or Flux `dependsOn`
* Handles Secrets with Sealed Secrets, SOPS or External Secrets, or keeps them out of the repository
* Generates multiple environments, with transforms for hostnames, registries, storage classes and more
* Checks the target cluster, shows a diff of the first sync, and can install Argo CD or Flux for you
* Exports other tools to Terraform or Crossplane through [providers](docs/providers.md)
* Includes a [web UI](docs/web-ui.md) that runs locally or as a server for a team

## Project status

gitopsify is a young project. Try it on a test cluster first, and review the
generated files before you push them.

| Component | Status |
|---|---|
| `scan`, `generate`, `check`, `diff`, `bootstrap`, `migrate` | Beta. Changes to the configuration format are listed in the changelog. |
| Web UI, server, `login`, `run`, scheduled sync, `export`, provider protocol | Alpha. May change in any minor release. |

> **Note:** v0.3.0 is currently a release candidate. The commands below install
> v0.2.0, which does not include the web UI, the server, `login`, `run` or
> scheduled sync. See the [installation docs](docs/install.md) to install a
> release candidate. For the Helm chart, pass `--version`.

gitopsify is tested weekly on Kubernetes 1.34 to 1.38. The Argo CD (3.6) and Flux
(2.10) tests run on 1.37 and 1.38. Older versions may work but are not tested. Argo CD
and Flux have their own [supported Kubernetes versions](docs/gitops-tools.md#bootstrapping).

## Installation

Homebrew (macOS and Linux):

```sh
brew install hayone1/tap/gitopsify
```

Scoop (Windows):

```powershell
scoop bucket add hayone1 https://github.com/hayone1/scoop-bucket
scoop install gitopsify
```

mise (macOS, Linux and Windows):

```sh
mise use -g github:hayone1/gitopsify
```

Install script (macOS and Linux):

```sh
curl -fsSL https://raw.githubusercontent.com/hayone1/gitopsify/main/install.sh | sh
```

Docker:

```sh
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/ -v ~/.kube:/.kube:ro hayone/gitopsify scan
```

There are also `.deb`, `.rpm`, `.apk` and Arch Linux packages, a PowerShell
install script and `go install`. See [Installation](docs/install.md).

## Quick start

Check that gitopsify can reach your cluster, then see what it would export:

```sh
gitopsify doctor
gitopsify scan
```

Generate a repository for Argo CD:

```sh
gitopsify generate --tool argocd --env uat=uat-cluster \
  --repo-url https://github.com/acme/platform-gitops.git
```

The files are written to `gitops/`, together with a `gitopsify.yaml` that holds the
options you used. Read `gitops/MIGRATION_REPORT.md`, push the repository, and then roll
it out to the new cluster:

```sh
gitopsify check -c gitops/gitopsify.yaml               # check the target cluster
gitopsify diff -c gitops/gitopsify.yaml                # show what the first sync will change
gitopsify bootstrap -c gitops/gitopsify.yaml --wait    # install Argo CD and wait for the apps
```

The [getting started guide](docs/getting-started.md) goes through a full
migration. See [examples](docs/examples.md) for other setups.

### Export Grafana to Terraform or Crossplane

```sh
gitopsify provider install grafana
gitopsify export
```

Every organization gets its own Terraform root module or Kustomization. The
generated Terraform contains `import` blocks, so the first plan imports the
existing resources instead of creating new ones. Support for other tools is added
through [providers](docs/providers.md), and you can
[write your own](docs/writing-providers.md).

### Web UI

![Migrating a namespace in the web UI](docs/images/web-ui.gif)

Run it on your machine:

```sh
gitopsify ui
```

Or install it for a team with Helm:

```sh
helm install gitopsify oci://ghcr.io/hayone1/charts/gitopsify -f values.yaml
```

The server supports single sign-on (OIDC), roles per cluster and tool, audit logs
and high availability with PostgreSQL. You can also use it from the CLI with
`gitopsify login` and `gitopsify run`. See the [web UI docs](docs/web-ui.md).

### AI coding agents

gitopsify comes with skills for Claude Code, Codex, Gemini CLI, Cursor and GitHub
Copilot:

```sh
gitopsify skills install
```

See [AI agents](docs/ai-agents.md) for details and for the Claude Code and Gemini
CLI plugins.

## Documentation

| | |
|---|---|
| [Getting started](docs/getting-started.md) | Migrate a cluster step by step |
| [Installation](docs/install.md) | All installation methods, and how to verify a download |
| [Examples](docs/examples.md) | Common setups and options |
| [Concepts](docs/concepts.md) | How objects are cleaned, filtered, grouped and ordered |
| [Cluster access](docs/authentication.md) | EKS, GKE, AKS, OpenShift, k3s, tokens and CI |
| [Helm releases](docs/helm.md) | How Helm releases are exported |
| [Secrets](docs/secrets.md) | Sealed Secrets, SOPS, External Secrets and others |
| [Environments](docs/environments.md) | Multiple environments and transforms |
| [GitOps tools](docs/gitops-tools.md) | Output for Argo CD, Flux and Kustomize |
| [Takeover](docs/takeover.md) | Use GitOps for a cluster you already have |
| [Scheduled sync](docs/scheduled-sync.md) | Open pull requests from a CronJob or CI |
| [Providers](docs/providers.md) | Export Grafana and other tools |
| [Writing a provider](docs/writing-providers.md) | Add support for another tool |
| [Web UI](docs/web-ui.md) | Run the web UI locally or for a team |
| [Observability](docs/observability.md) | OpenTelemetry traces, metrics and logs |
| [AI agents](docs/ai-agents.md) | Agent skills and plugins |
| [Troubleshooting](docs/troubleshooting.md) | Common problems and questions |
| [Configuration](docs/configuration.md) | `gitopsify.yaml` reference |
| [Commands](docs/commands.md) | CLI reference |

[testdata/golden](testdata/golden) has example output for each mode, generated
from [this cluster](testdata/clusters/clickops.yaml).

## Limitations

gitopsify does not copy volume data or container images. To migrate persistent
volumes, use [pv-migrate](https://github.com/utkuozdemir/pv-migrate),
[`crane transfer-pvc`](https://github.com/migtools/crane) or
[Velero](https://velero.io). For images, use your registry's replication.

Objects that are already managed by Argo CD, Flux or Config Sync are skipped by
default.

The generated repository can be added to an existing Argo CD, but not yet to an
[existing Flux](docs/gitops-tools.md#clusters-that-already-have-argo-cd-or-flux).

## Contributing

Bug reports, feature requests and pull requests are welcome. If you tried
gitopsify on a real cluster, please
[tell us how it went](https://github.com/hayone1/gitopsify/issues/new/choose).

See [CONTRIBUTING.md](CONTRIBUTING.md) for how to build and test, and
[docs/development.md](docs/development.md) and [docs/DESIGN.md](docs/DESIGN.md)
for how the project is organized. Please report security issues
[privately](SECURITY.md).

## License

[Apache License 2.0](LICENSE)
