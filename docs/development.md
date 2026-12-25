# Development

## Layout

| Path | |
|---|---|
| `cmd/gitopsify` | Entry point |
| `internal/cli` | Commands, flags, `--help` sections, doctor, status, skills, docs generator |
| `internal/ui` | Terminal output and prompts |
| `pkg/pipeline` | Runs the stages: discovery → Helm → filter → dependencies → clean → portability → group → transform → Secrets → order → render |
| `pkg/kube` | Cluster connections (every authentication method), error explanations, server-side apply |
| `pkg/target` | `check`, `diff`, `adopt`, `status` |
| `pkg/bootstrap` | Installs Argo CD or Flux |
| `pkg/render` | Writes the repository from the inventory |
| `sdk/` | The provider protocol and Go SDK: its own module (`github.com/hayone1/gitopsify/sdk`), standard library only; `sdk/sdktest` tests providers |
| `pkg/provider` | Finds, installs (GitHub releases, checksums) and runs providers; the index |
| `pkg/iac` | Turns a provider's inventory into Terraform and Crossplane: workspaces, stable names, adoption, secrets, safe re-exports |
| `providers/index.yaml` | The provider index (embedded in the binary) |
| `skills/` | Agent skills, embedded in the binary; also the Claude Code plugin and Gemini CLI extension content |
| `testdata/clusters/clickops.yaml` | A real cluster dump the golden tests run on |
| `testdata/golden/*` | Expected output of every mode |
| `test/e2e` | kind end-to-end test |
| `test/live/hetzner` | Live test on remote k3s clusters and GitHub |

[DESIGN.md](DESIGN.md) explains why things are the way they are.

## Everyday commands

```sh
make build     # bin/gitopsify
make test      # unit, golden and CLI tests; needs kubectl and helm for the Kustomize build checks
make lint      # go vet and gofmt
scripts/webui-gif.sh   # docs/images/web-ui.gif, from the web UI test's screenshots
make golden    # regenerate the golden trees (migrations and exports) after an intended output change
make docs      # regenerate docs/commands.md after changing a command or flag
make e2e       # kind clusters on this machine: auth, round trip, plain, Argo CD, Flux, SOPS, takeover
make e2e-vm    # the same suite on a throwaway Hetzner machine (needs TF_VAR_hcloud_token)
make live      # Hetzner k3s clusters and a private GitHub repository (~40 min)
```

The golden trees contain generated `.gitignore` files that ignore `.secrets/`;
`make golden` adds those fixtures with `git add -f`. Review golden diffs like
code: they are the product.

`TestGoldenKustomizationsBuild` builds every generated Kustomization.
kustomize's Helm support calls `helm version -c`, which Helm 4 removed, so with
Helm 4 those few builds are skipped; CI pins Helm 3 for them.

## End-to-end tests

`test/e2e/run.sh` needs docker, kind, kubectl, helm, jq, git, curl and go, and
more CPU and memory than a laptop or WSL comfortably gives it (two clusters,
Argo CD, Flux). Prefer `make e2e-vm`, which runs it on a Hetzner `cx33`
created for the run and destroyed afterwards (`LOCATIONS`, `SERVER_TYPE` to
choose; `test/live/hetzner/e2e-on-vm.sh destroy` cleans up after an
interruption). Select stages with `STAGES="auth argocd"` or `SKIP="sops
takeover"`, another Kubernetes version with
`NODE_IMAGE=kindest/node:v1.34.11`; `KEEP=1` keeps the clusters. It downloads `sops` and `age` when
missing. The CI workflow runs it too, on demand and weekly.

`test/live/hetzner/run.sh` needs terraform, gh (with `repo` scope) and
`TF_VAR_hcloud_token` (it reads `.env` at the repository root, which is
git-ignored). It creates three `cx33` servers with k3s, reachable only from
your IP, and a private `<you>/gitopsify-e2e-live` repository with per-run
deploy keys and branches. Everything is destroyed at the end, also on failure;
`./run.sh destroy` cleans up after an interrupted run, including anything
labelled `gitopsify-e2e` that Terraform lost track of. `STAGES="argocd"` runs
some of argocd, flux and takeover on fewer servers; `KEEP=1` keeps them; on
failure, reports, scans and diffs are kept in `.state/last-run`. Its cluster
traffic goes through your connection, so on a slow link prefer `make e2e-vm`.
A run costs a few cents.

## Pull requests and reviews

`main` takes pull requests only; the `test`, `webui` and `image` checks must
pass. Pull requests are squash-merged.

[CodeRabbit](https://coderabbit.ai) reviews every pull request that isn't a
draft, and each push to it, with the settings and per-directory guidance in
`.coderabbit.yaml`. Its comments are advice, not a required check: fix what is
right and say why where it isn't. In a comment, `@coderabbitai review` asks for
another review and `@coderabbitai pause` stops them. Generated files (golden
trees, schemas, lock files) are left out. The free plan skips pull requests
with more than 100 files after that: split them, or have a fresh-context
reviewer read them.

The weekly CI run (or `gh workflow run ci.yml --ref <branch>`) adds what takes
longer: `make e2e` on the newest Kubernetes, reading, generating and applying
on the older versions README.md names, and the web UI from the image and chart.

## Releasing

1. If `sdk/` changed since its last tag, tag it first (below).
2. Describe the version in `CHANGELOG.md`: its section becomes the release
   notes. A pre-release (`v0.3.0-rc.1`) uses the section of `0.3.0`.
3. `scripts/set-version.sh v0.3.0` (the Claude Code plugin, the Gemini CLI
   extension, the chart and the installation docs), then a pull request,
   merged. With a final release, remove the release candidate notes from
   README.md and docs/install.md.
4. `git tag v0.3.0 && git push origin v0.3.0` on `main`.

The release workflow runs GoReleaser: archives for Linux, macOS and Windows on
amd64 and arm64, `.deb`/`.rpm`/`.apk`/Arch packages, shell completions, SBOMs
and `checksums.txt`, which `install.sh` and `install.ps1` verify. It installs
the release on every platform, pushes the Helm chart, and the Docker workflow
publishes the image; all of them get GitHub build attestations. Pre-releases
are marked as such: the installers' default, Homebrew and the image's `0.3` tag
don't move to them. Try a release locally with
`goreleaser release --snapshot --clean`.

### Package managers

GoReleaser publishes to these for final releases, if the secret is set in this
repository:

| Package manager | Published to | Secret |
|---|---|---|
| Homebrew | [hayone1/homebrew-tap](https://github.com/hayone1/homebrew-tap) | `HOMEBREW_TAP_KEY`, a deploy key with write access to the tap |
| Scoop | [hayone1/scoop-bucket](https://github.com/hayone1/scoop-bucket) | `SCOOP_BUCKET_KEY`, a deploy key with write access to the bucket |
| winget | A pull request to `microsoft/winget-pkgs` | `WINGET_TOKEN`, a token that can push to the fork `hayone1/winget-pkgs` and open pull requests (not set up yet) |
| AUR | `gitopsify-bin` | `AUR_KEY`, the SSH key of an AUR account (not set up yet) |

mise installs from the GitHub releases and does not need any setup. The `Packages`
workflow and the tests in the tap and bucket install the latest release every week.

## Pinned versions

Argo CD v3.5.6 and Flux v2.9.6 are the defaults `bootstrap` installs
(`pkg/config/defaults.go`). After bumping them, run the e2e test.

## The UI's npm packages

`pnpm.overrides` in `ui/package.json` holds packages that Nuxt pulls in at
versions with known vulnerabilities; almost all are build tools that don't ship.
Drop an entry when Nuxt asks for a fixed version itself. After a change, run
`pnpm install --no-frozen-lockfile` and `pnpm audit` in `ui/`, and keep `vite`
on a line whose `rolldown` Nuxt accepts (pnpm warns about the peer).

## The SDK module

`sdk/` is a separate Go module (tags `sdk/vX.Y.Z`) so providers don't inherit
gitopsify's dependencies. The main `go.mod` requires a tagged SDK, and the
committed `go.work` (`use . ./sdk`) makes development, `make test lint` and CI
use the SDK in `sdk/` instead, so a change to the protocol and to the CLI is
one pull request. `go install ...@vX.Y.Z` ignores `go.work` and builds with
the tagged SDK; releases (`GOWORK=off` in GoReleaser and the Dockerfile) build
the same, and the release workflow refuses a release whose `sdk/` changed since
the SDK tag `go.mod` requires. When `sdk/` changed, before tagging the CLI:

```sh
git tag -a sdk/v0.2.0 -m "SDK v0.2.0" && git push origin sdk/v0.2.0   # on main
GOWORK=off go get github.com/hayone1/gitopsify/sdk@v0.2.0 && GOWORK=off go mod tidy
git commit -am "Require sdk v0.2.0"                     # in a pull request; then release as usual
```

Never move or delete an `sdk/v*` tag once pushed: the Go checksum database
remembers it, and a changed tag breaks every build that fetches it.

Protocol changes are additive within `v1alpha1`; anything else needs a new
protocol version that gitopsify and providers both list.
