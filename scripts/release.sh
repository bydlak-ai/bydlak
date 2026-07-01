#!/usr/bin/env bash
# Push a new stable tag from the published main commit. CI builds that tag.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

stable='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
if (( $# > 1 )) || { (( $# == 1 )) && [[ ! $1 =~ $stable ]]; }; then
  echo "usage: $0 [vMAJOR.MINOR.PATCH]" >&2
  exit 1
fi
if [[ $(git branch --show-current) != main || -n $(git status --porcelain) ]]; then
  echo 'release requires a clean checkout of main' >&2
  exit 1
fi
commit=$(git rev-parse HEAD)
remote=$(git remote get-url --push origin)
main=$(git ls-remote --exit-code "$remote" refs/heads/main)
if [[ ${main%%$'\t'*} != "$commit" ]]; then
  echo 'HEAD does not match the published main commit' >&2
  exit 1
fi
tags=$(git ls-remote --refs --tags --sort=-v:refname "$remote" 'v*')
version=${1:-}
last=v0.0.0
while read -r hash ref; do
  tag=${ref#refs/tags/}
  if [[ $tag =~ $stable ]]; then
    if [[ $tag == "$version" ]]; then echo "tag $version already exists" >&2; exit 1; fi
    if [[ $last == v0.0.0 ]]; then last=$tag; fi
  fi
done <<<"$tags"
if [[ -z $version ]]; then
  version="${last%.*}.$((${last##*.} + 1))"
  [[ $version =~ $stable ]]
fi
git push "$remote" "$commit:refs/tags/$version"
echo "Pushed $version. Follow the build in the release workflow."
