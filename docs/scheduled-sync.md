# Scheduled sync

You can run gitopsify on a schedule to keep a repository up to date. When the cluster
no longer matches Git, for example because someone used `kubectl edit`, gitopsify pushes
the changes to a branch and you can open a pull request for them.

gitopsify does not have a controller for this. You run it from a Kubernetes CronJob or
your CI system, with these options:

| Option | Description |
|---|---|
| `generate --push --push-branch gitopsify/sync` | Regenerates the files on top of the branch that Argo CD or Flux follows, and pushes them to a separate branch. It only pushes when something changed |
| `generate --exit-code` | Exits with 2 when files changed and 0 when they did not, so the job knows whether to open a pull request |
| `generate --dry-run --exit-code` | Compares with the current files in the output directory, such as a checkout that you keep, and does not write anything. It shows `+` for new, `~` for changed, `-` for removed and `=` for kept files. In an empty directory, all files are new |
| `GITOPSIFY_PUSH_TOKEN` | A token for pushing over HTTPS without a credential helper. The username is `x-access-token`, unless you set `GITOPSIFY_PUSH_USERNAME`. The token is only sent to the host of the configured repository, so keep the configuration in a place where only trusted people can change it |
| `run start --publish --branch ...` | Does the same on a [gitopsify server](web-ui.md), which has the cluster and Git credentials |

If the cluster did not change, gitopsify generates the same files again. It does not push
anything, and no pull request is opened:

* Objects keep their file names, and apps keep their order.
* Sealed Secrets and SOPS-encrypted Secrets keep their ciphertext as long as the Secret does
  not change.
* The `gitopsify.yaml` in the repository does not contain settings that are specific to one
  machine (kubeconfig paths, `--in-cluster` and the output directory).

Two things change files once, even if the cluster did not change:

* A new gitopsify version, because `gitopsify.yaml` and the README contain the version. Pin
  the version that the job installs.
* A new sealing key. The sealed-secrets controller creates one every 30 days, and gitopsify
  seals with the newest key.

## How the branch is updated

`--push-branch` (and `--branch` on the server) commits the regenerated files on top of
`--revision` and pushes them to a separate branch. What happens next depends on the state of
the branch:

| Situation | Result |
|---|---|
| The files are the same as in `--revision` | Nothing is pushed and the exit code is 0. If the changes of an earlier pull request were merged, or undone in the cluster, that pull request stays open until you close it or delete the branch |
| The files differ from `--revision` | The branch is created. If it already exists, starts with `gitopsify/` and only has unmodified commits by gitopsify, it is replaced |
| Someone pushed or amended a commit on the branch | gitopsify stops and does not overwrite the branch. Merge the pull request or delete the branch |
| The branch already has the same files | Nothing is pushed, and the pull request does not change |

With this, a single pull request follows the cluster, similar to Renovate's pull requests.

Every commit that gitopsify makes ends with `Generated-by: gitopsify`. If someone amends the
commit, its committer changes, and gitopsify no longer treats it as its own.

gitopsify only replaces branches that start with `gitopsify/`. Other branches can only be
moved forward, so a typo cannot overwrite a branch that Argo CD follows.

## A Kubernetes CronJob

This example runs in the source cluster, with a ServiceAccount that can read everything
(see [authentication](authentication.md)). The migration is stored in a ConfigMap. You can
use the `gitopsify.yaml` from your repository as a starting point. Every run starts with an
empty directory, so the branch is always checked out again.

```yaml
apiVersion: v1
kind: ServiceAccount
metadata: {name: gitopsify-reader, namespace: gitopsify}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: gitopsify-reader}
rules:
  - {apiGroups: ["*"], resources: ["*"], verbs: [get, list]}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: {name: gitopsify-reader}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: gitopsify-reader}
subjects: [{kind: ServiceAccount, name: gitopsify-reader, namespace: gitopsify}]
---
apiVersion: batch/v1
kind: CronJob
metadata: {name: gitopsify-sync, namespace: gitopsify}
spec:
  schedule: "0 6 * * 1-5"
  concurrencyPolicy: Forbid
  jobTemplate:
    spec:
      backoffLimit: 0
      template:
        spec:
          serviceAccountName: gitopsify-reader
          restartPolicy: Never
          volumes:
            - {name: work, emptyDir: {}}
            - {name: migration, configMap: {name: gitopsify-migration}}
          initContainers:
            - name: generate
              image: docker.io/hayone/gitopsify:latest   # pin a release in production
              command: [sh, -c]
              args:
                - |
                  gitopsify generate -c /migration/gitopsify.yaml -o /work/gitops --in-cluster --no-input \
                    --push --push-branch gitopsify/sync --message "gitopsify: changes in the test cluster" --exit-code
                  code=$?; echo "$code" > /work/code; [ "$code" = 0 ] || [ "$code" = 2 ]
              env:
                - name: GITOPSIFY_PUSH_TOKEN
                  valueFrom: {secretKeyRef: {name: gitopsify-git, key: token}}
              volumeMounts: [{name: work, mountPath: /work}, {name: migration, mountPath: /migration}]
          containers:
            - name: pull-request
              image: curlimages/curl:8.23.0
              command: [sh, -c]
              args:
                - |
                  [ "$(cat /work/code)" = 2 ] || { echo "no changes"; exit 0; }
                  status=$(curl -sS -o /tmp/out -w '%{http_code}' -X POST \
                    -H "Authorization: Bearer $GITHUB_TOKEN" -H "Accept: application/vnd.github+json" \
                    https://api.github.com/repos/acme/gitops/pulls \
                    -d '{"title":"gitopsify: changes in the test cluster","head":"gitopsify/sync","base":"main"}')
                  # 422: the pull request is already open, and now has the new commit.
                  [ "$status" = 201 ] || [ "$status" = 422 ] || { cat /tmp/out; exit 1; }
              env:
                - name: GITHUB_TOKEN
                  valueFrom: {secretKeyRef: {name: gitopsify-git, key: token}}
              volumeMounts: [{name: work, mountPath: /work}]
```

For GitLab, use `POST /api/v4/projects/<id>/merge_requests` with `source_branch` and
`target_branch`. It returns 409 when a merge request is already open. Azure DevOps,
Bitbucket and Gitea have equivalent endpoints.

## A scheduled CI job

This example runs in the repository itself and uses GitHub Actions and `gh`. The steps are
the same in other CI systems.

You need to allow GitHub Actions to create pull requests (Settings, Actions, General). Pull
requests that are opened with `GITHUB_TOKEN` do not start other workflows. If checks must run
on them, use a GitHub App or your own token.

```yaml
on:
  schedule: [{cron: "0 6 * * 1-5"}]
  workflow_dispatch:
permissions: {contents: write, pull-requests: write}
jobs:
  sync:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - run: curl -fsSL https://raw.githubusercontent.com/hayone1/gitopsify/main/install.sh | GITOPSIFY_VERSION=v0.3.0-rc.3 sh
      - name: Regenerate
        # actions/checkout left its credentials in the checkout: git pushes with them.
        env:
          KUBECONFIG_DATA: ${{ secrets.TEST_KUBECONFIG }}
          GH_TOKEN: ${{ github.token }}
        run: |
          echo "$KUBECONFIG_DATA" > "$RUNNER_TEMP/kubeconfig"
          set +e
          gitopsify generate -c gitopsify.yaml -o . --kubeconfig "$RUNNER_TEMP/kubeconfig" --no-input \
            --push --push-branch gitopsify/sync --exit-code
          code=$?
          set -e
          [ "$code" = 0 ] && exit 0
          [ "$code" = 2 ] || exit "$code"
          # An open pull request already has the new commit.
          gh pr view gitopsify/sync --json state -q .state 2>/dev/null | grep -qx OPEN && exit 0
          gh pr create --head gitopsify/sync --base main --title "gitopsify: changes in the test cluster" \
            --body "Regenerated from the test cluster by the scheduled job."
        shell: bash
```

`-c gitopsify.yaml -o .` uses the configuration in the repository and writes the files into
the checkout. Files that the job does not generate, such as the workflow itself, are not
changed.

## Through a gitopsify server

The server connects to the cluster and the repository with its own credentials. The job only
needs an API token, which you can create with
`gitopsify server token --role operator --cluster test`:

```sh
set -euo pipefail
export GITOPSIFY_REMOTE=https://gitopsify.acme.io GITOPSIFY_REMOTE_TOKEN="$TOKEN"
# Exits 1 when the run or a push failed.
run=$(gitopsify run start -c gitopsify.yaml --cluster test --publish --branch gitopsify/sync --wait --format json)
if jq -e '.publishes | any(.pushed or .upToDate)' <<<"$run" >/dev/null; then
  gh pr view gitopsify/sync --json state -q .state 2>/dev/null | grep -qx OPEN ||
    gh pr create --head gitopsify/sync --base main --title "gitopsify: changes in test" --body "Run $(jq -r .id <<<"$run")"
fi
```

With `--wait`, `-q` prints only the run's ID, and only if the run succeeded. The run's
`summary.changed` is the number of files that differ from the repository. The run and its log
stay in the server's history, so you can use them for auditing.

## Notes

### Deleted objects

If an object is deleted from the cluster, the pull request removes it from the repository.
This also happens if the job cannot read an object. Give the job's ServiceAccount read access
to everything you migrate, and watch the job's warnings.

### Clusters that Argo CD or Flux already manage

Objects that are managed by Argo CD or Flux are skipped by default
(`already-gitops-managed`). After a takeover, this would empty the repository, so `generate`
stops with an error.

To capture manual changes in such a cluster, generate with `--include-managed`. gitopsify
removes the tracking labels that Argo CD and Flux add, so the pull request only shows the
manual changes. This also exports the objects that other repositories deploy, so leave
them out, for example with `--exclude-app` or `--exclude-namespace`.

### Manual changes in the repository

By default, the job overwrites generated files that you edited and prints a warning with
their names. To keep your edits, set `spec.output.merge.edited` to `keep`, or to `fail` to stop
the job before it writes anything. You can also list paths that the job must not change in
`spec.output.merge.keep`. See
[regenerating](concepts.md#regenerating-into-an-existing-repository).

### Multiple environments and repositories

With `--layout repo-per-env`, the same branch is pushed to the repository of each
environment. Only the files in these repositories count for `--exit-code`.

### A directory in a larger repository

With `--repo-path`, gitopsify does not commit or push. `--push` only prints a warning, and
`--push-branch` returns an error. Commit and push from the job instead.

### Reusing a checkout between runs

If you keep a checkout between runs, fetch and reset it to the remote branch first.
`--push-branch` commits on top of the branch that is checked out, so an outdated checkout
creates an outdated pull request.

### Concurrent jobs

Only run one job at a time. Use `concurrencyPolicy: Forbid`, or a concurrency group in CI. If
two jobs push to the same branch, one of them fails, so that no commits are lost.

### Secrets from files

Secrets that are read from files (`--from-file`) are encrypted again on every run, so their
files always change. Secrets that are read from the cluster are not.
