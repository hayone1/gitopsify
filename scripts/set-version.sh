#!/bin/sh
# Sets the version of the Claude Code plugin, the Gemini CLI extension, the
# Helm chart and the installation docs, before tagging a release: scripts/set-version.sh v0.2.0
set -eu
v=${1:?usage: set-version.sh vX.Y.Z}
v=${v#v}
cd "$(dirname "$0")/.."
for f in .claude-plugin/plugin.json gemini-extension.json; do
  sed -i.bak "s/\"version\": *\"[^\"]*\"/\"version\": \"$v\"/" "$f" && rm -f "$f.bak"
done
chart=charts/gitopsify/Chart.yaml
sed -i.bak -e "s/^version: .*/version: $v/" -e "s/^appVersion: .*/appVersion: \"$v\"/" \
  -e "s|image: docker.io/hayone/gitopsify:.*|image: docker.io/hayone/gitopsify:$v|" "$chart" && rm -f "$chart.bak"
# The versions the installation docs name.
sed -i.bak -E -e "s/GITOPSIFY_VERSION=v[0-9][^ ]*/GITOPSIFY_VERSION=v$v/" docs/install.md docs/scheduled-sync.md
sed -i.bak -E -e "s#releases/download/v[^/]*/#releases/download/v$v/#" -e "s/gitopsify_[0-9].*_linux_amd64/gitopsify_${v}_linux_amd64/" \
  -e "s#(oci://ghcr.io/hayone1/[a-z/]*gitopsify):[^ ]*#\1:$v#" docs/install.md
rm -f docs/install.md.bak docs/scheduled-sync.md.bak
scripts/release-notes.sh "v$v" >/dev/null
echo "plugin, extension, chart and docs set to $v; open a pull request, merge it, then tag main: git tag v$v && git push origin v$v"
