#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "Usage: $0 [--check | <upstream commit SHA>]" >&2
  exit 2
}

[[ $# -le 1 ]] || usage
root=$(cd "$(dirname "$0")/.." && pwd)
dest="$root/internal/agent/pi/_bundled/compound-engineering"
upstream=https://github.com/EveryInc/compound-engineering-plugin.git
ref=${1:-refs/heads/main}
if [[ $ref == --check ]]; then
  ref=$(<"$dest/REVISION")
fi
if [[ $# -ne 0 && ! $ref =~ ^[0-9a-f]{40}$ ]]; then
  usage
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
repo="$work/upstream"
staged="$work/snapshot"
git init --bare --quiet "$repo"
git -C "$repo" fetch --quiet --depth=1 --no-tags "$upstream" "$ref"
revision=$(git -C "$repo" rev-parse 'FETCH_HEAD^{commit}')
git -C "$repo" ls-tree -r "$revision" -- LICENSE skills >"$work/tree"
if grep -qvE '^100(644|755) blob ' "$work/tree"; then
  echo 'Only regular upstream files can be bundled.' >&2
  exit 1
fi
mkdir "$staged"
git -C "$repo" archive "$revision" LICENSE skills | tar -xf - -C "$staged"
test -s "$staged/LICENSE"
test -n "$(find "$staged/skills" -mindepth 2 -maxdepth 2 -name SKILL.md -print)"
printf '%s\n' "$revision" >"$staged/REVISION"
awk -F '\t' '/^100755 blob / { print $2 }' "$work/tree" >"$staged/EXECUTABLES"
while IFS= read -r path; do
  test -f "$staged/$path"
done <"$staged/EXECUTABLES"

if [[ ${1:-} == --check ]]; then
  diff -ru "$dest" "$staged"
else
  mkdir -p "$dest"
  rsync -rpt --delete "$staged/" "$dest/"
  printf 'Compound Engineering snapshot: %s\n' "$revision"
fi
