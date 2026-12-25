#!/bin/sh
# Prints the section of CHANGELOG.md for a tag, for the GitHub release:
# scripts/release-notes.sh v0.3.0. A pre-release (v0.3.0-rc.1) without its own
# section uses the one of the version it leads to. Fails when there is none.
set -eu
v=${1:?usage: release-notes.sh vX.Y.Z}
v=${v#v}
cd "$(dirname "$0")/.."
section() {
  awk -v v="$1" '
    /^## / { on = (index($0, "## [" v "]") == 1); next }
    /^\[[^]]*\]: / { next }
    on { print }' CHANGELOG.md
}
notes=$(section "$v")
if [ -z "$notes" ] && [ "${v%%-*}" != "$v" ]; then
  notes=$(section "${v%%-*}")
fi
[ -n "$notes" ] || { echo "CHANGELOG.md has no section for $v" >&2; exit 1; }
printf '%s\n' "$notes"
