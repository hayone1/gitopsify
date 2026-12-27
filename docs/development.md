# Development

## Layout

| Path | Description |
|---|---|
| `cmd/gitopsify` | Entry point |
| `internal/cli` | Commands, flags, `--help` sections, doctor, status, skills, docs generator |
| `internal/ui` | Terminal output and prompts |
| `pkg/pipeline` | Runs the stages in this order: discovery, Helm, filter, dependencies, clean, portability, group, transform, Secrets, order, render |
| `pkg/kube` | Cluster connections (every authentication method), error explanations, server-side apply |
| `pkg/target` | `check`, `diff`, `adopt`, `status` |
| `pkg/bootstrap` | Installs Argo CD or Flux |
| `pkg/render` | Writes the repository from the inventory |
| `sdk/` | The provider protocol and Go SDK. It is a separate module (`github.com/hayone1/gitopsify/sdk`) that only uses the standard library. `sdk/sdktest` tests providers |
| `pkg/provider` | Finds, installs (GitHub releases, checksums) and runs providers, and reads the index |
| `pkg/iac` | Turns a provider's inventory into Terraform and Crossplane. Handles workspaces, stable names, adoption, secrets and safe re-exports |
| `providers/index.yaml` | The provider index (embedded in the binary) |
| `skills/` | Agent skills, embedded in the binary. They are also the content of the Claude Code plugin and the Gemini CLI extension |
| `testdata/clusters/clickops.yaml` | A dump of a real cluster that the golden tests run on |
| `testdata/golden/*` | Expected output of every mode |
| `test/e2e` | End-to-end test on kind |
| `test/live/hetzner` | Live test on remote k3s clusters and GitHub |

See [DESIGN.md](DESIGN.md) for the design and the reasons behind it.

## Everyday commands

```sh
make build     # bin/gitopsify
make test      # unit, golden and CLI tests (needs kubectl and helm for the Kustomize build checks)
make lint      # go vet and gofmt
scripts/webui-gif.sh   # docs/images/web-ui.gif, from the web UI test's screenshots
make golden    # regenerate the golden trees (migrations and exports) after an intended output change
make docs      # regenerate docs/commands.md after changing a command or flag
make e2e       # auth, round trip, plain, Argo CD, Flux, SOPS, updates and takeover on kind clusters on this machine
make e2e-vm    # the same suite on a throwaway Hetzner machine (needs TF_VAR_hcloud_token)
make live      # Hetzner k3s clusters and a private GitHub repository (~40 min)
```

The golden trees contain generated `.gitignore` files that ignore `.secrets/`.
`make golden` adds those fixtures with `git add -f`. Review changes to the golden
trees as carefully as code, because they show exactly what users will get.

`TestGoldenKustomizationsBuild` builds every generated Kustomization. kustomize's
Helm support calls `helm version -c`, which was removed in Helm 4, so the few builds
that need it are skipped with Helm 4. CI pins Helm 3 for them.

## End-to-end tests

### On kind

`test/e2e/run.sh` needs docker, kind, kubectl, helm, jq, git, curl and go. It
downloads `sops` and `age` when they are missing. It runs two clusters, Argo CD and
Flux, which is more CPU and memory than a laptop or WSL can comfortably provide.

Use `make e2e-vm` where possible. It runs the test on a Hetzner `cx33` that is created
for the run and destroyed afterwards. If a run is interrupted, clean up with
`test/live/hetzner/e2e-on-vm.sh destroy`.

You can configure the tests with these variables:

| Variable | Description |
|---|---|
| `STAGES="auth argocd"` | Run only these stages |
| `SKIP="sops takeover"` | Skip these stages |
| `NODE_IMAGE=kindest/node:v1.34.11` | Use another Kubernetes version |
| `KEEP=1` | Keep the clusters |
| `LOCATIONS`, `SERVER_TYPE` | Location and type of the Hetzner server (`make e2e-vm` only) |

The CI workflow also runs this test, on demand and weekly.

### On remote clusters

`test/live/hetzner/run.sh` needs terraform, gh (with `repo` scope) and
`TF_VAR_hcloud_token`. It reads `.env` at the repository root, which is git-ignored.

The test creates three `cx33` servers with k3s that can only be reached from your IP. It
also creates a private `<you>/gitopsify-e2e-live` repository, with deploy keys and
branches for each run. A run costs a few cents.

Everything is destroyed at the end, also when the test fails. After an interrupted run,
use `./run.sh destroy`. It also removes anything labelled `gitopsify-e2e` that Terraform
lost track of. When the test fails, reports, scans and diffs are kept in
`.state/last-run`.

Use `STAGES` to run only some of the argocd, flux and takeover stages, for example
`STAGES="argocd"`. This needs fewer servers. `KEEP=1` keeps the servers.

The traffic to the clusters goes through your connection. If it is slow, use
`make e2e-vm` instead.

## Pull requests and reviews

`main` only accepts pull requests, and the `test`, `webui` and `image` checks must pass.
Pull requests are squash-merged.

[CodeRabbit](https://coderabbit.ai) reviews every pull request that isn't a draft, and
each push to it. Its settings and the guidance per directory are in `.coderabbit.yaml`.
Its comments are advice and not a required check. Fix the ones that are right, and reply
with the reason when one is not.

You can control it with comments. `@coderabbitai review` asks for another review, and
`@coderabbitai pause` stops the reviews.

Generated files (golden trees, schemas and lock files) are left out. The free plan skips
pull requests that still have more than 100 files after that. Split such a pull request,
or ask a reviewer who has not worked on the change to read it.

The weekly CI run adds the tests that take longer. You can also start it with
`gh workflow run ci.yml --ref <branch>`. It covers:

* `make e2e` on the two newest Kubernetes versions, with the stages in parallel
* Reading, generating and applying on the older versions that README.md names
* The web UI from the image and the chart

## Releasing

1. If `sdk/` changed since its last tag, tag it first. See
   [The SDK module](#the-sdk-module).
2. Describe the version in `CHANGELOG.md`. Its section becomes the release notes. A
   pre-release such as `v0.3.0-rc.1` uses the section of `0.3.0`.
3. Run `scripts/set-version.sh v0.3.0`. It updates the Claude Code plugin, the Gemini CLI
   extension, the chart and the installation docs. Open a pull request with the result and
   merge it. For a final release, also remove the release candidate notes from README.md
   and docs/install.md.
4. Run `git tag v0.3.0 && git push origin v0.3.0` on `main`.

The release workflow runs GoReleaser, which builds:

* Archives for Linux, macOS and Windows on amd64 and arm64
* `.deb`, `.rpm`, `.apk` and Arch packages
* Shell completions
* SBOMs
* `checksums.txt`, which `install.sh` and `install.ps1` verify

The workflow then installs the release on every platform and pushes the Helm chart. The
Docker workflow publishes the image. All of them get GitHub build attestations.

Pre-releases are marked as such. The default version of the installers, Homebrew and the
`0.3` tag of the image do not move to them.

To try a release locally, run `goreleaser release --snapshot --clean`.

### Package managers

GoReleaser publishes final releases to the following package managers. Each one is only
published if its secret is set in this repository.

| Package manager | Published to | Secret |
|---|---|---|
| Homebrew | [hayone1/homebrew-tap](https://github.com/hayone1/homebrew-tap) | `HOMEBREW_TAP_KEY`, a deploy key with write access to the tap |
| Scoop | [hayone1/scoop-bucket](https://github.com/hayone1/scoop-bucket) | `SCOOP_BUCKET_KEY`, a deploy key with write access to the bucket |
| winget | A pull request to [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs) from the fork [hayone1/winget-pkgs](https://github.com/hayone1/winget-pkgs) | `WINGET_TOKEN`, a classic personal access token with the `public_repo` scope (not set up yet) |
| AUR | `gitopsify-bin` | `AUR_KEY`, the SSH key of an AUR account (not set up yet) |

mise installs from the GitHub releases and does not need any setup. The `Packages`
workflow and the tests in the tap and bucket install the latest release every week.

## Pinned versions

`bootstrap` installs Argo CD v3.6.7 and Flux v2.10.2 by default. The versions are set in
`pkg/config/defaults.go`. Run the e2e test after changing them.

## The UI's npm packages

Nuxt pulls in some packages at versions with known vulnerabilities. `pnpm.overrides` in
`ui/package.json` sets newer versions for them. Almost all of them are build tools that
are not shipped. Remove an entry when Nuxt itself asks for a fixed version.

After a change, run `pnpm install --no-frozen-lockfile` and `pnpm audit` in `ui/`. Keep
`vite` on a release line whose `rolldown` version Nuxt accepts. pnpm prints a warning about
the peer dependency otherwise.

## The SDK module

`sdk/` is a separate Go module with its own tags (`sdk/vX.Y.Z`), so that providers do not
inherit gitopsify's dependencies.

The main `go.mod` requires a tagged SDK. The committed `go.work` (`use . ./sdk`) makes
development, `make test lint` and CI use the SDK in `sdk/` instead. This way, one pull
request can change both the protocol and the CLI.

`go install ...@vX.Y.Z` ignores `go.work` and builds with the tagged SDK. Releases build the
same way, because the release workflow and the Dockerfile set `GOWORK=off`. The release workflow
refuses a release if `sdk/` changed since the SDK tag that `go.mod` requires.

If `sdk/` changed, run the following before tagging the CLI:

```sh
git tag -a sdk/v0.2.0 -m "SDK v0.2.0" && git push origin sdk/v0.2.0   # on main
GOWORK=off go get github.com/hayone1/gitopsify/sdk@v0.2.0 && GOWORK=off go mod tidy
git commit -am "Require sdk v0.2.0"                     # in a pull request, then release as usual
```

Never move or delete an `sdk/v*` tag after it is pushed. The Go checksum database remembers
it, and a changed tag breaks every build that fetches it.

Protocol changes within `v1alpha1` must be additive. Any other change needs a new protocol
version that both gitopsify and the providers list.
