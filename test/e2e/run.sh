#!/usr/bin/env bash
# End-to-end test of gitopsify against real kind clusters. Stages:
#   source    a "ClickOps" source cluster (setup-source.sh)
#   auth      every way of reaching a cluster: kubeconfig contexts and lists,
#             ServiceAccount tokens (flag, file, environment), CA and insecure
#             TLS, impersonation, an exec credential plugin, in-cluster
#   roundtrip the generated manifests, dry-run against the source itself, leave
#             every object unchanged except the deliberate Helm drift
#   artifacthub  chart repositories found on artifacthub.io (no cluster needed)
#   plain     --tool none on a fresh cluster with the generated apply script
#   argocd    generate --push to a local Git server, bootstrap --wait, status
#   applicationset  the same with an ApplicationSet and progressive syncs
#   flux      the same with Flux and Secrets sealed in-process
#   sops      Flux with Secrets encrypted by sops and age
#   upgrade   Argo CD and Flux go from an older version to the default one
#   existing-flux    add the apps to a Flux that already syncs another repository
#   existing-argocd  the same with Argo CD
#   takeover-flux    an existing Flux takes over the source cluster
#   takeover  Argo CD takes over the source cluster; no pod may restart except
#             the drifted Helm release
#
# Needs docker, kind, kubectl, helm, jq, git, curl and go. About 45 minutes.
#   NODE_IMAGE=kindest/node:v1.34.11  another Kubernetes version (default: kind's)
#   STAGES="auth argocd"  run only these stages (source always runs)
#   SKIP="flux sops"      skip these stages
#   KEEP=1                keep the clusters and Git server afterwards
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
work=$(mktemp -d)
src=gitopsify-e2e-src
dst=gitopsify-e2e-dst
registry=gitopsify-e2e-registry
port=${GIT_PORT:-8099}
bin="$work/gitopsify"
export KUBECONFIG="$work/kubeconfig"
# Keep the Helm repository setup-source.sh adds out of the user's Helm config;
# gitopsify reads the same variables to resolve chart repositories.
export HELM_REPOSITORY_CONFIG="$work/helm/repositories.yaml" HELM_REPOSITORY_CACHE="$work/helm/cache"
export PATH="$work/bin:$PATH"
mkdir -p "$work/bin"

log() { printf '\n\033[1m== %s\033[0m\n' "$*"; }
fail() { printf '\033[31mFAIL: %s\033[0m\n' "$*"; exit 1; }
pass() { printf '\033[32mok\033[0m %s\n' "$*"; }

want() {
  local s=$1
  [[ " ${SKIP:-} " == *" $s "* ]] && return 1
  [[ -z "${STAGES:-}" || " $STAGES " == *" $s "* ]]
}

cleanup() {
  [[ -n "${server_pid:-}" ]] && kill "$server_pid" 2>/dev/null || true
  if [[ "${KEEP:-}" != 1 ]]; then
    kind delete cluster --name "$src" >/dev/null 2>&1 || true
    kind delete cluster --name "$dst" >/dev/null 2>&1 || true
    docker rm -f "$registry" >/dev/null 2>&1 || true
    rm -rf "$work"
  else
    echo "kept: KUBECONFIG=$work/kubeconfig, work dir $work"
  fi
}
trap cleanup EXIT

# wait_for <description> <seconds> <command...> retries the command until it succeeds.
wait_for() {
  local what=$1 timeout=$2
  shift 2
  local deadline=$((SECONDS + timeout))
  until "$@" >/dev/null 2>&1; do
    ((SECONDS < deadline)) || fail "timed out waiting for $what"
    sleep 10
  done
}

g() { "$bin" --no-input "$@"; }
apps_of() { jq -r '[.apps[].name] | sort | join(",")' "$1"; }

new_dst() {
  kind delete cluster --name "$dst" >/dev/null 2>&1 || true
  kind create cluster --name "$dst" --wait 180s ${NODE_IMAGE:+--image "$NODE_IMAGE"}
}

# mirror_redis <cluster> <repository>: Argo CD's Redis image is on
# public.ecr.aws, which often answers CI runners with 429 Too Many Requests, and
# its pull policy is Always. Serve the same image from Docker Hub through a local
# registry that the cluster uses as a mirror.
mirror_redis() {
  local url image port node
  url=$(grep -o 'https://.*/install.yaml' "$2/argocd/bootstrap/kustomization.yaml")
  curl -fsSL --retry 5 --retry-all-errors "$url" -o "$work/argocd-install.yaml"
  image=$(sed -n 's|.*image: public.ecr.aws/docker/library/||p' "$work/argocd-install.yaml" | sort -u)
  [[ "$image" == redis:* ]] || fail "unexpected Redis image in $url: $image"
  docker rm -f "$registry" >/dev/null 2>&1 || true
  docker run -d --name "$registry" --network kind -p 127.0.0.1::5000 registry:2 >/dev/null
  port=$(docker port "$registry" 5000/tcp | sed 's/.*://')
  wait_for "the local registry" 60 curl -fsS "http://127.0.0.1:$port/v2/"
  wait_for "$image from Docker Hub" 180 docker pull "$image"
  docker tag "$image" "127.0.0.1:$port/docker/library/$image"
  docker push -q "127.0.0.1:$port/docker/library/$image"
  for node in $(kind get nodes --name "$1"); do
    docker exec -i "$node" sh -c 'mkdir -p /etc/containerd/certs.d/public.ecr.aws && cat > /etc/containerd/certs.d/public.ecr.aws/hosts.toml' <<EOF
server = "https://public.ecr.aws"

[host."http://$registry:5000"]
  capabilities = ["pull", "resolve"]
EOF
  done
}

# mirror_used fails if the cluster pulled Redis from public.ecr.aws after all.
mirror_used() {
  docker logs "$registry" > "$work/registry.log" 2>&1
  grep -q 'redis/manifests.*ns=public.ecr.aws HTTP/[0-9.]*" 200 ' "$work/registry.log" || fail "the cluster didn't use the local registry"
}

# refused <output directory> <expected message>: bootstrap leaves an Argo CD or
# Flux that something else installed alone.
refused() {
  if (cd "$work" && g bootstrap -o "$1" --yes) > "$work/refused.log" 2>&1; then fail "bootstrap didn't refuse the existing installation"; fi
  grep -q "$2" "$work/refused.log" || fail "unexpected error: $(cat "$work/refused.log")"
}

log "building"
(cd "$root" && CGO_ENABLED=0 go build -o "$bin" ./cmd/gitopsify && go build -o "$work/githttp" ./test/e2e/githttp)

if want artifacthub; then
  log "Artifact Hub"
  # With no local Helm repositories, podinfo can only be found on Artifact Hub;
  # the unpublished in-house chart stays vendored.
  mkdir -p "$work/nohelm"
  HELM_REPOSITORY_CONFIG="$work/nohelm/repositories.yaml" HELM_REPOSITORY_CACHE="$work/nohelm/cache" \
    g scan --from-file "$root/testdata/clusters/clickops.yaml" --artifacthub --format json > "$work/ah.json"
  [[ $(jq -r '.helmReleases[] | select(.release == "podinfo/podinfo") | .repository' "$work/ah.json") == https://stefanprodan.github.io/podinfo ]] || fail "podinfo not resolved on Artifact Hub: $(jq -c .helmReleases "$work/ah.json")"
  [[ $(jq -r '.helmReleases[] | select(.release == "tools/inhouse") | .mode' "$work/ah.json") == vendor ]] || fail "inhouse should stay vendored"
  pass "Artifact Hub resolves published charts, vendoring keeps the rest"
fi

new_src() {
  kind create cluster --name "$src" --wait 180s ${NODE_IMAGE:+--image "$NODE_IMAGE"}
  "$here/setup-source.sh" "kind-$src"
}
log "source cluster"
new_src
g scan --context "kind-$src" --format json > "$work/scan.json"
baseline=$(apps_of "$work/scan.json")
echo "apps: $baseline"

if want auth; then
  log "auth"
  g doctor --context "kind-$src" > "$work/doctor.txt" || { cat "$work/doctor.txt"; fail "doctor"; }
  grep -q "client certificate" "$work/doctor.txt" || fail "doctor doesn't describe the client certificate"
  pass "doctor with a kubeconfig context"

  server=$(kubectl config view --raw -o jsonpath="{.clusters[?(@.name=='kind-$src')].cluster.server}")
  kubectl config view --raw -o jsonpath="{.clusters[?(@.name=='kind-$src')].cluster.certificate-authority-data}" | base64 -d > "$work/ca.pem"
  # The least-privilege reader from the gitopsify-cluster-access skill.
  k() { kubectl --context "kind-$src" "$@"; }
  k create serviceaccount gitopsify-reader -n kube-system
  k create clusterrole gitopsify-reader --verb=get,list --resource='*.*'
  k create clusterrolebinding gitopsify-reader --clusterrole=gitopsify-reader --serviceaccount=kube-system:gitopsify-reader
  k -n kube-system create token gitopsify-reader --duration=2h > "$work/reader.token"

  scan_as() { # <name> <args...>: the same apps as with the kubeconfig
    local name=$1
    shift
    g scan --format json "$@" > "$work/scan-$name.json" || fail "scan with $name"
    [[ $(apps_of "$work/scan-$name.json") == "$baseline" ]] || fail "$name: apps $(apps_of "$work/scan-$name.json"), want $baseline"
    pass "scan with $name"
  }
  scan_as token-file --server "$server" --token-file "$work/reader.token" --certificate-authority "$work/ca.pem"
  scan_as token-flag --server "$server" --token "$(cat "$work/reader.token")" --insecure-skip-tls-verify
  GITOPSIFY_TOKEN=$(cat "$work/reader.token") scan_as token-env --server "$server" --certificate-authority "$work/ca.pem" --tls-server-name kubernetes
  printf 'apiVersion: v1\nkind: Config\nclusters: [{name: other, cluster: {server: "https://127.0.0.1:1"}}]\ncontexts: [{name: other, context: {cluster: other, user: other}}]\nusers: [{name: other, user: {token: x}}]\ncurrent-context: other\n' > "$work/other.yaml"
  scan_as kubeconfig-list --kubeconfig "$work/other.yaml:$KUBECONFIG" --context "kind-$src"

  # An exec credential plugin, as EKS, GKE and AKS kubeconfigs use.
  cat > "$work/bin/fake-cred-plugin" <<EOF
#!/bin/sh
printf '{"apiVersion":"client.authentication.k8s.io/v1","kind":"ExecCredential","status":{"token":"%s"}}' "\$(cat $work/reader.token)"
EOF
  chmod +x "$work/bin/fake-cred-plugin"
  cat > "$work/exec.yaml" <<EOF
apiVersion: v1
kind: Config
current-context: exec
clusters: [{name: exec, cluster: {server: "$server", certificate-authority: "$work/ca.pem"}}]
contexts: [{name: exec, context: {cluster: exec, user: exec}}]
users:
- name: exec
  user:
    exec: {apiVersion: client.authentication.k8s.io/v1, command: fake-cred-plugin, interactiveMode: Never}
EOF
  scan_as exec-plugin --kubeconfig "$work/exec.yaml"
  g doctor --kubeconfig "$work/exec.yaml" > "$work/doctor-exec.txt" || true
  grep -q "credential plugin fake-cred-plugin" "$work/doctor-exec.txt" || fail "doctor doesn't name the credential plugin"
  grep -q "system:serviceaccount:kube-system:gitopsify-reader" "$work/doctor-exec.txt" || fail "doctor doesn't show the identity"
  pass "doctor with an exec plugin shows the plugin and the identity"

  # Impersonating a ServiceAccount that may read nothing.
  k create serviceaccount nobody -n kube-system
  g scan --context "kind-$src" --as system:serviceaccount:kube-system:nobody --format json > "$work/scan-nobody.json" || fail "scan as nobody"
  jq -e '[.warnings[] | select(contains("not allowed to list"))] | length > 10' "$work/scan-nobody.json" >/dev/null || fail "impersonation had no effect"
  pass "impersonation"

  # In-cluster: gitopsify inside a pod, with the pod's ServiceAccount.
  k -n kube-system run gitopsify --image=busybox:1.36 --overrides='{"spec":{"serviceAccountName":"gitopsify-reader"}}' --command -- sleep 3600
  k -n kube-system wait --for=condition=Ready pod/gitopsify --timeout=120s
  k -n kube-system cp "$bin" gitopsify:/tmp/gitopsify
  k -n kube-system exec gitopsify -- /tmp/gitopsify scan --no-input --in-cluster --format json > "$work/scan-incluster.json"
  [[ $(apps_of "$work/scan-incluster.json") == "$baseline" ]] || fail "in-cluster: $(apps_of "$work/scan-incluster.json")"
  k -n kube-system exec gitopsify -- /tmp/gitopsify scan --no-input --format json > "$work/scan-default.json"
  [[ $(apps_of "$work/scan-default.json") == "$baseline" ]] || fail "in-cluster without flags"
  k -n kube-system delete pod gitopsify --wait=false
  pass "in-cluster, explicit and automatic"
fi

if want roundtrip; then
  log "round trip against the source"
  g diff --context "kind-$src" --env same="kind-$src" --format json > "$work/roundtrip.json"
  changed=$(jq -r '[.[] | select(.action == "update")] | map(.object) | join(",")' "$work/roundtrip.json")
  errors=$(jq '[.[] | select(.action == "error")] | length' "$work/roundtrip.json")
  unchanged=$(jq '[.[] | select(.action == "unchanged")] | length' "$work/roundtrip.json")
  [[ "$errors" == 0 ]] || fail "round trip errors: $(jq -c '[.[] | select(.action == "error")]' "$work/roundtrip.json")"
  [[ "$changed" == "Deployment.apps/podinfo/podinfo" ]] || fail "round trip changed: $changed (only the Helm drift on podinfo was expected)"
  echo "round trip: $unchanged unchanged, only $changed changes (manual drift on a Helm release)"
fi

log "git server"
gw=$(docker network inspect kind -f '{{range .IPAM.Config}}{{if .Gateway}}{{.Gateway}} {{end}}{{end}}' | tr ' ' '\n' | grep -E '^[0-9.]+$' | head -1)
mkdir -p "$work/git"
"$work/githttp" -root "$work/git" -addr "0.0.0.0:$port" > "$work/githttp.log" 2>&1 &
server_pid=$!
new_repo() {
  git init -q --bare -b main "$work/git/$1.git"
  git -C "$work/git/$1.git" config http.receivepack true
  echo "http://$gw:$port/$1.git"
}

# fleet <cluster> <flux|argocd> sets up a repository that belongs to someone
# else, which deploys team/legacy.
fleet() {
  local url dir="$work/fleet-$2"
  rm -rf "$dir" "$work/git/fleet-$2.git"
  url=$(new_repo "fleet-$2")
  mkdir -p "$dir/apps/cluster" "$dir/clusters/prod"
  cat > "$dir/apps/cluster/legacy.yaml" <<EOF
apiVersion: v1
kind: Namespace
metadata: {name: team}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: legacy, namespace: team}
spec:
  selector: {matchLabels: {app: legacy}}
  template:
    metadata: {labels: {app: legacy}}
    spec:
      containers: [{name: pause, image: "registry.k8s.io/pause:3.10"}]
EOF
  if [[ "$2" == flux ]]; then
    cat > "$dir/clusters/prod/sync.yaml" <<EOF
apiVersion: source.toolkit.fluxcd.io/v1
kind: GitRepository
metadata: {name: flux-system, namespace: flux-system}
spec: {interval: 1m, url: "$url", ref: {branch: main}}
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata: {name: flux-system, namespace: flux-system}
spec: {interval: 1m, path: ./clusters/prod, prune: true, sourceRef: {kind: GitRepository, name: flux-system}}
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata: {name: legacy, namespace: flux-system}
spec: {interval: 1m, path: ./apps/cluster, prune: true, sourceRef: {kind: GitRepository, name: flux-system}}
EOF
  else
    cat > "$dir/clusters/prod/sync.yaml" <<EOF
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: cluster, namespace: argocd}
spec:
  project: default
  source: {repoURL: "$url", targetRevision: main, path: apps/cluster}
  destination: {server: "https://kubernetes.default.svc", namespace: team}
  syncPolicy: {automated: {prune: true, selfHeal: true}}
EOF
  fi
  git -C "$dir" init -q -b main
  git -C "$dir" add -A
  git -C "$dir" -c user.name=e2e -c user.email=e2e@example.com commit -qm fleet
  git -C "$dir" push -q "$url" main
  kubectl --context "kind-$1" apply -f "$dir/clusters/prod/sync.yaml"
  wait_for "the fleet repository's Deployment" 600 kubectl --context "kind-$1" -n team wait --for=condition=Available deploy/legacy --timeout=5s
}
legacy() { kubectl --context "kind-$1" -n team get deploy/legacy -o jsonpath='{.metadata.uid}'; }

# install_flux <cluster> installs Flux the way a user without gitopsify does.
install_flux() {
  local version
  version=$(sed -n 's/.*DefaultFluxVersion *= "\(.*\)"/\1/p' "$root/pkg/config/defaults.go")
  curl -fsSL --retry 5 --retry-all-errors "https://github.com/fluxcd/flux2/releases/download/$version/install.yaml" -o "$work/flux-existing.yaml"
  kubectl --context "kind-$1" apply --server-side -f "$work/flux-existing.yaml"
  kubectl --context "kind-$1" wait --for=condition=Established crd -l app.kubernetes.io/part-of=flux --timeout=120s
  kubectl --context "kind-$1" -n flux-system rollout status deploy --timeout=900s
}

# pods <cluster> lists those of the apps. Pods that are being deleted don't
# count: they belong to an earlier rollout.
pods() {
  kubectl --context "kind-$1" get pods -A -o json |
    jq -r '.items[] | select(.metadata.deletionTimestamp == null) | "\(.metadata.namespace)/\(.metadata.name)=\(.metadata.uid)"' |
    grep -Ev '^(kube-system|local-path-storage|argocd|flux-system)/|^shop/cleanup-' | sort
}
# same_pods compares pods-before.txt with pods-after.txt.
same_pods() {
  local restarted started
  restarted=$(comm -23 "$work/pods-before.txt" "$work/pods-after.txt" | { grep -v -e '^podinfo/' -e '^shop/debug=' || true; })
  # A new pod is a rollout too, even if the old one is still there.
  started=$(comm -13 "$work/pods-before.txt" "$work/pods-after.txt" | { grep -v '^podinfo/' || true; })
  [[ -z "$restarted$started" ]] || diff "$work/pods-before.txt" "$work/pods-after.txt" || true
  [[ -z "$restarted" ]] || fail "pods restarted or deleted during the takeover: $restarted"
  [[ -z "$started" ]] || fail "pods started during the takeover: $started"
}

if want plain; then
  log "plain Kustomize with the apply script"
  new_dst
  (cd "$work" && g generate --context "kind-$src" --env uat="kind-$dst" --secrets local -o plain)
  kubectl --context "kind-$dst" create namespace shop
  kubectl --context "kind-$dst" apply -f "$work/plain/.secrets/shop/web-db.yaml"
  "$work/plain/apply-uat.sh" --context "kind-$dst" --dry-run > "$work/plain-dry.log" 2>&1 || { tail -20 "$work/plain-dry.log"; fail "apply script --dry-run"; }
  "$work/plain/apply-uat.sh" --context "kind-$dst" > "$work/plain.log" 2>&1 || { tail -30 "$work/plain.log"; fail "apply script"; }
  helm --kube-context "kind-$dst" status podinfo -n podinfo >/dev/null || fail "podinfo release missing"
  helm --kube-context "kind-$dst" status inhouse -n tools >/dev/null || fail "vendored inhouse release missing"
  kubectl --context "kind-$dst" -n shop get widget blue >/dev/null || fail "custom resource missing"
  kubectl --context "kind-$dst" -n shop rollout status deploy/web --timeout=300s
  kubectl --context "kind-$dst" -n payments rollout status deploy/api --timeout=300s
  pass "apply-uat.sh applied every app, Helm apps with helm"
fi

if want argocd; then
  log "Argo CD"
  new_dst
  url=$(new_repo argocd)
  (cd "$work" && g generate --context "kind-$src" --tool argocd --env uat="kind-$dst" \
    --repo-url "$url" --secrets local -o argocd --push)
  (cd "$work" && g check -c argocd/gitopsify.yaml)
  kubectl --context "kind-$dst" create namespace shop
  kubectl --context "kind-$dst" apply -f "$work/argocd/.secrets/shop/web-db.yaml"
  # kind has no ingress controller or metrics server: Ingresses and the HPA
  # can't become healthy, so wait for the sync and check the explanations.
  # An Argo CD that something else installed (its repo server is enough) stays.
  kubectl --context "kind-$dst" create namespace argocd
  kubectl --context "kind-$dst" -n argocd create deployment argocd-repo-server --image=registry.k8s.io/pause:3.10 --replicas=0
  refused argocd "already has Argo CD in namespace argocd"
  [[ -z $(kubectl --context "kind-$dst" get crd applications.argoproj.io --ignore-not-found) ]] || fail "bootstrap changed the cluster"
  kubectl --context "kind-$dst" delete namespace argocd --wait=true
  mirror_redis "$dst" "$work/argocd"
  (cd "$work" && g bootstrap -o argocd --yes --timeout 25m --wait --wait-for synced --wait-timeout 20m) || fail "bootstrap --wait"
  mirror_used
  (cd "$work" && g status -o argocd --format json) > "$work/argocd-status.json" || true
  [[ $(jq 'length' "$work/argocd-status.json") -ge 8 ]] || fail "too few applications"
  jq -e 'all(.[]; .sync == "Synced")' "$work/argocd-status.json" >/dev/null || fail "not every application synced"
  unexplained=$(jq -r '.[] | select(.ready | not) | select((.message // "") == "") | .name' "$work/argocd-status.json")
  [[ -z "$unexplained" ]] || fail "unhealthy applications without an explanation: $unexplained"
  jq -r '.[] | select(.ready | not) | "  \(.name): \(.message)"' "$work/argocd-status.json"
  kubectl --context "kind-$dst" -n shop get widget blue >/dev/null || fail "custom resource missing"
  kubectl --context "kind-$dst" -n shop rollout status deploy/web --timeout=300s
  pass "Argo CD: every application synced and healthy"
fi

if want applicationset; then
  log "Argo CD ApplicationSet"
  new_dst
  url=$(new_repo applicationset)
  (cd "$work" && g generate --context "kind-$src" --tool argocd --pattern applicationset --env uat="kind-$dst" \
    --repo-url "$url" --secrets local -o applicationset --push)
  kubectl --context "kind-$dst" create namespace shop
  kubectl --context "kind-$dst" apply -f "$work/applicationset/.secrets/shop/web-db.yaml"
  mirror_redis "$dst" "$work/applicationset"
  (cd "$work" && g bootstrap -o applicationset --yes --timeout 25m --wait --wait-for synced --wait-timeout 20m) || fail "bootstrap --wait"
  mirror_used
  kubectl --context "kind-$dst" -n shop get widget blue >/dev/null || fail "custom resource missing"
  pass "Argo CD ApplicationSet: every application synced"
fi

if want flux; then
  log "Flux with sealed-secrets"
  new_dst
  kubectl --context "kind-$dst" apply -f https://github.com/bitnami-labs/sealed-secrets/releases/download/v0.40.0/controller.yaml
  kubectl --context "kind-$dst" -n kube-system rollout status deploy/sealed-secrets-controller --timeout=300s
  url=$(new_repo flux)
  (cd "$work" && g generate --context "kind-$src" --tool flux --env uat="kind-$dst" \
    --repo-url "$url" --secrets sealed-secrets -o flux --push)

  # A Flux that something else installed is left alone, with and without the root
  # objects of "flux bootstrap".
  install=$(grep -o 'https://.*/install.yaml' "$work/flux/clusters/uat/flux-system/kustomization.yaml")
  curl -fsSL --retry 5 --retry-all-errors "$install" -o "$work/other-flux.yaml"
  kubectl --context "kind-$dst" apply --server-side -f "$work/other-flux.yaml"
  refused flux "already has Flux in namespace flux-system"
  kubectl --context "kind-$dst" wait --for=condition=Established crd --all --timeout=120s
  sed -e 's|url: .*|url: https://example.com/other.git|' "$work/flux/clusters/uat/flux-system/gotk-sync.yaml" > "$work/other-sync.yaml"
  kubectl --context "kind-$dst" apply -f "$work/other-sync.yaml"
  refused flux "already syncs https://example.com/other.git"
  [[ $(kubectl --context "kind-$dst" -n flux-system get gitrepository flux-system -o jsonpath='{.spec.url}') == https://example.com/other.git ]] || fail "bootstrap changed the existing Flux"
  kubectl --context "kind-$dst" delete -f "$work/other-sync.yaml" --wait=true
  kubectl --context "kind-$dst" delete -f "$work/other-flux.yaml" --wait=true --timeout=300s
  pass "bootstrap refuses an existing Flux"

  (cd "$work" && g bootstrap -o flux --yes --timeout 25m --wait --wait-timeout 20m) || fail "bootstrap --wait"
  [[ $(kubectl --context "kind-$dst" get helmreleases.helm.toolkit.fluxcd.io -A -o jsonpath='{range .items[*]}{.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}' | grep -c '^True$') == 2 ]] || fail "HelmReleases not ready"
  password=$(kubectl --context "kind-$dst" -n shop get secret web-db -o jsonpath='{.data.password}' | base64 -d)
  [[ "$password" == "s3cr3t" ]] || fail "unsealed password is '$password'"
  pass "Flux: every Kustomization and HelmRelease ready; SealedSecret unsealed"
fi

# latest_tag owner/repo prints the tag of the latest release. It follows the
# github.com redirect instead of calling api.github.com, whose unauthenticated
# rate limit (60 requests an hour per IP) runners share and hit (HTTP 403).
latest_tag() {
  curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$1/releases/latest" | sed 's#.*/tag/##'
}

if want sops; then
  log "Flux with sops and age"
  os=$(uname -s | tr '[:upper:]' '[:lower:]')
  arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
  if ! command -v sops >/dev/null; then
    v=$(latest_tag getsops/sops)
    curl -fsSL -o "$work/bin/sops" "https://github.com/getsops/sops/releases/download/$v/sops-$v.$os.$arch" && chmod +x "$work/bin/sops"
  fi
  if ! command -v age-keygen >/dev/null; then
    v=$(latest_tag FiloSottile/age)
    curl -fsSL "https://github.com/FiloSottile/age/releases/download/$v/age-$v-$os-$arch.tar.gz" | tar -xz -C "$work" && cp "$work/age/age" "$work/age/age-keygen" "$work/bin/"
  fi
  age-keygen -o "$work/age.key" 2>/dev/null
  new_dst
  url=$(new_repo sops)
  (cd "$work" && g generate --context "kind-$src" --tool flux --env uat="kind-$dst" \
    --repo-url "$url" --secrets sops --sops-age "$(age-keygen -y "$work/age.key")" -o sops --push)
  ! grep -rq "s3cr3t" "$work/sops/apps" || fail "plain-text secret in the repository"
  grep -rq "ENC\[AES256_GCM" "$work/sops/apps/shop" || fail "no encrypted Secret"
  (cd "$work" && g bootstrap -o sops --yes --timeout 25m --sops-age-key "$work/age.key" --wait --wait-timeout 20m) || fail "bootstrap --wait"
  password=$(kubectl --context "kind-$dst" -n shop get secret web-db -o jsonpath='{.data.password}' | base64 -d)
  [[ "$password" == "s3cr3t" ]] || fail "decrypted password is '$password'"
  pass "Flux decrypted the sops Secret"
fi

if want upgrade; then
  # upgrade_repo <tool> <args...> generates and pushes the same repository again.
  upgrade_repo() {
    local tool=$1
    shift
    (cd "$work" && g generate --context "kind-$src" --tool "$tool" --env uat="kind-$dst" \
      --repo-url "$url" --secrets local -o "upgrade-$tool" --push "$@")
  }
  upgrade_dst() {
    new_dst
    kubectl --context "kind-$dst" create namespace shop
  }
  # The version in the URL of the install manifests.
  pinned() { sed -n 's|.*/\(v[0-9.]*\)/.*install.yaml$|\1|p' "$1"; }

  log "update Argo CD"
  from=${ARGOCD_FROM:-v3.5.6}
  upgrade_dst
  url=$(new_repo upgrade-argocd)
  argocd_image() { kubectl --context "kind-$dst" -n argocd get deploy argocd-server -o jsonpath='{.spec.template.spec.containers[0].image}'; }
  upgrade_repo argocd --argocd-version "$from"
  kubectl --context "kind-$dst" apply -f "$work/upgrade-argocd/.secrets/shop/web-db.yaml"
  mirror_redis "$dst" "$work/upgrade-argocd"
  (cd "$work" && g bootstrap -o upgrade-argocd --yes --timeout 25m --wait --wait-for synced --wait-timeout 20m) || fail "bootstrap $from"
  mirror_used
  [[ $(argocd_image) == *":$from" ]] || fail "installed $(argocd_image), want $from"
  upgrade_repo argocd
  to=$(pinned "$work/upgrade-argocd/argocd/bootstrap/kustomization.yaml")
  [[ -n "$to" && "$to" != "$from" ]] || fail "the repository still has $from"
  mirror_redis "$dst" "$work/upgrade-argocd"
  (cd "$work" && g bootstrap -o upgrade-argocd --yes --timeout 25m --wait --wait-for synced --wait-timeout 20m) || fail "bootstrap $to over $from"
  mirror_used
  [[ $(argocd_image) == *":$to" ]] || fail "installed $(argocd_image), want $to"
  # The applications were synced before the update. Only an Argo CD that can still
  # read the repository and render it puts back what is deleted (self-heal).
  kubectl --context "kind-$dst" -n shop delete deploy web
  wait_for "Argo CD $to to restore a deleted Deployment" 600 kubectl --context "kind-$dst" -n shop get deploy web
  pass "Argo CD: $from to $to with bootstrap"

  log "update Flux"
  from=${FLUX_FROM:-v2.9.6}
  upgrade_dst
  url=$(new_repo upgrade-flux)
  flux_images() { kubectl --context "kind-$dst" -n flux-system get deploy -o jsonpath='{range .items[*]}{.spec.template.spec.containers[0].image}{"\n"}{end}' | sort; }
  release_images() { # <version>: the controllers in that release's manifests
    curl -fsSL --retry 5 --retry-all-errors "https://github.com/fluxcd/flux2/releases/download/$1/install.yaml" -o "$work/flux-install.yaml" || return 1
    sed -n 's/^ *image: //p' "$work/flux-install.yaml" | sort
  }
  flux_is() { [[ -n "$want_images" && $(flux_images) == "$want_images" ]]; }
  upgrade_repo flux --flux-version "$from"
  kubectl --context "kind-$dst" apply -f "$work/upgrade-flux/.secrets/shop/web-db.yaml"
  (cd "$work" && g bootstrap -o upgrade-flux --yes --timeout 25m --wait --wait-timeout 20m) || fail "bootstrap $from"
  want_images=$(release_images "$from")
  flux_is || fail "installed $(flux_images), want $from"
  upgrade_repo flux
  to=$(pinned "$work/upgrade-flux/clusters/uat/flux-system/kustomization.yaml")
  [[ -n "$to" && "$to" != "$from" ]] || fail "the repository still has $from"
  want_images=$(release_images "$to")
  wait_for "Flux to update itself to $to" 600 flux_is
  kubectl --context "kind-$dst" -n flux-system rollout status deploy --timeout=600s
  (cd "$work" && g status -o upgrade-flux --wait --timeout 15m) || fail "status after the update"
  # It is still recognized as gitopsify's own without its root Kustomization.
  # Deleting a suspended Kustomization doesn't prune.
  kubectl --context "kind-$dst" -n flux-system patch kustomization flux-system --type merge -p '{"spec":{"suspend":true}}'
  kubectl --context "kind-$dst" -n flux-system delete kustomization flux-system --wait=true
  (cd "$work" && g bootstrap -o upgrade-flux --yes --timeout 25m) || fail "bootstrap again after the update"
  pass "Flux: $from to $to from Git"
fi
if want existing-flux; then
  log "add the apps to an existing Flux"
  new_dst
  install_flux "$dst"
  fleet "$dst" flux
  uid=$(legacy "$dst")
  url=$(new_repo existing-flux)
  (cd "$work" && g generate --context "kind-$src" --tool flux --existing-flux --env uat="kind-$dst" \
    --repo-url "$url" --secrets local -o existing-flux --push)
  kubectl --context "kind-$dst" create namespace shop
  kubectl --context "kind-$dst" apply -f "$work/existing-flux/.secrets/shop/web-db.yaml"
  # An object that the other repository also deploys stops the bootstrap.
  kubectl --context "kind-$dst" -n shop create configmap web-config
  kubectl --context "kind-$dst" -n shop label configmap web-config kustomize.toolkit.fluxcd.io/name=legacy kustomize.toolkit.fluxcd.io/namespace=flux-system
  refused existing-flux "ConfigMap shop/web-config (Kustomization flux-system/legacy)"
  [[ -z $(kubectl --context "kind-$dst" -n flux-system get gitrepository gitopsify --ignore-not-found) ]] || fail "bootstrap changed the cluster"
  kubectl --context "kind-$dst" -n shop delete configmap web-config
  controllers() { kubectl --context "kind-$dst" -n flux-system get deploy -o json | jq -c '[.items[] | [.metadata.name, .metadata.generation]]'; }
  before=$(controllers)
  (cd "$work" && g bootstrap -o existing-flux --yes --wait --wait-timeout 20m) || fail "bootstrap --wait"
  (cd "$work" && g bootstrap -o existing-flux --yes --wait --wait-timeout 5m) || fail "bootstrap again"
  sleep 130 # two more reconciliations of the other repository
  [[ $(legacy "$dst") == "$uid" ]] || fail "the other repository's Deployment was replaced"
  [[ $(kubectl --context "kind-$dst" -n flux-system get gitrepository flux-system -o jsonpath='{.spec.url}') == */fleet-flux.git ]] || fail "the existing GitRepository changed"
  [[ $(kubectl --context "kind-$dst" -n flux-system get kustomization legacy -o jsonpath='{.spec.path}') == ./apps/cluster ]] || fail "the existing Kustomization changed"
  kubectl --context "kind-$dst" -n flux-system wait --for=condition=Ready kustomization --all --timeout=300s
  [[ $(controllers) == "$before" ]] || fail "bootstrap changed the Flux controllers"
  pass "existing Flux: every app ready, the other repository untouched"
fi

if want existing-argocd; then
  log "add the apps to an existing Argo CD"
  new_dst
  url=$(new_repo existing-argocd)
  (cd "$work" && g generate --context "kind-$src" --tool argocd --env uat="kind-$dst" \
    --repo-url "$url" --secrets local -o existing-argocd --push)
  mirror_redis "$dst" "$work/existing-argocd"
  kubectl --context "kind-$dst" create namespace argocd
  kubectl --context "kind-$dst" -n argocd apply --server-side -f "$work/argocd-install.yaml"
  kubectl --context "kind-$dst" -n argocd rollout status deploy --timeout=900s
  mirror_used
  fleet "$dst" argocd
  uid=$(legacy "$dst")
  refused existing-argocd "already has Argo CD in namespace argocd"
  kubectl --context "kind-$dst" create namespace shop
  kubectl --context "kind-$dst" apply -f "$work/existing-argocd/.secrets/shop/web-db.yaml"
  # The steps of docs/gitops-tools.md.
  kubectl --context "kind-$dst" -n argocd patch configmap argocd-cm --patch-file "$work/existing-argocd/argocd/bootstrap/argocd-cm.yaml"
  kubectl --context "kind-$dst" apply -f "$work/existing-argocd/argocd/uat/root.yaml"
  all_synced() {
    (cd "$work" && g status -o existing-argocd --format json) > "$work/existing-status.json" || true
    jq -e 'length >= 8 and all(.[]; .sync == "Synced")' "$work/existing-status.json"
  }
  wait_for "every application to sync" 1200 all_synced
  [[ $(legacy "$dst") == "$uid" ]] || fail "the other repository's Deployment was replaced"
  [[ $(kubectl --context "kind-$dst" -n argocd get application cluster -o jsonpath='{.status.sync.status}') == Synced ]] || fail "the existing Application is no longer synced"
  pass "existing Argo CD: every app synced, the other repository untouched"
fi
kind delete cluster --name "$dst" >/dev/null 2>&1 || true

if want takeover-flux; then
  log "an existing Flux takes over the source cluster"
  install_flux "$src"
  fleet "$src" flux
  url=$(new_repo takeover-flux)
  (cd "$work" && g generate --context "kind-$src" --tool flux --existing-flux --adopt --env prod="kind-$src" \
    --exclude-namespace team --repo-url "$url" -o takeover-flux --push)
  pods "$src" > "$work/pods-before.txt"
  (cd "$work" && g bootstrap -o takeover-flux --yes --wait --wait-timeout 20m) || fail "bootstrap --wait"
  sleep 60 # rollouts that the last upgrade started
  pods "$src" > "$work/pods-after.txt"
  same_pods
  # Generating again would leave out everything that Flux manages now.
  if (cd "$work" && g generate -c takeover-flux/gitopsify.yaml -o takeover-flux) > "$work/again.log" 2>&1; then fail "generate removed the apps"; fi
  grep -q -e "--include-managed" "$work/again.log" || fail "unexpected error: $(cat "$work/again.log")"
  pass "takeover with Flux: no pod restarted except the drifted podinfo release"
  if want takeover; then
    kind delete cluster --name "$src"
    new_src
  fi
fi

if want takeover; then
  log "Argo CD takes over the source cluster"
  url=$(new_repo takeover)
  (cd "$work" && g generate --context "kind-$src" --tool argocd --adopt --env prod="kind-$src" \
    --repo-url "$url" -o takeover --push)
  (cd "$work" && g diff -c takeover/gitopsify.yaml --format json) > "$work/takeover-diff.json"
  changed=$(jq -r '[.[] | select(.action == "update")] | map(.object) | join(",")' "$work/takeover-diff.json")
  [[ "$changed" == "Deployment.apps/podinfo/podinfo" ]] || fail "takeover diff changed: $changed"
  pods "$src" > "$work/pods-before.txt"
  (cd "$work" && g adopt -c takeover/gitopsify.yaml --helm-records backup-delete --yes --backup-dir helm-backup)
  ls "$work/helm-backup"/*/sh.helm.release.v1.* >/dev/null || fail "no Helm record backups"
  mirror_redis "$src" "$work/takeover"
  (cd "$work" && g bootstrap -o takeover --yes --timeout 25m --wait --wait-for synced --wait-timeout 20m) || fail "bootstrap --wait"
  mirror_used
  pods "$src" > "$work/pods-after.txt"
  same_pods
  pass "takeover: no pod restarted except the drifted podinfo release"
fi

log "PASS"
