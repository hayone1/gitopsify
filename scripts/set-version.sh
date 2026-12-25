#!/bin/sh
# Sets the version of the Claude Code plugin, the Gemini CLI extension and the
# Helm chart, before tagging a release: scripts/set-version.sh v0.2.0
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
scripts/release-notes.sh "v$v" >/dev/null
echo "plugin, extension and chart set to $v; open a pull request, merge it, then tag main: git tag v$v && git push origin v$v"
