#!/usr/bin/env bash
# Download the model weights bydlak-engine embeds (KTD3) into engine/models/.
#
#   scripts/fetch-models.sh
#
# engine/models.lock pins each file to a Hugging Face commit and a sha256.
# Files already present with the right checksum are kept, so the script is
# cheap to rerun. Weights are never committed (engine/models/ is gitignored);
# the engine's build script refuses to build without them. This is the only
# step that touches the network: the engine itself never does (R2).
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
lock="$root/engine/models.lock"
dest="$root/engine/models"

if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$1" | awk '{print $1}'; }
else
  sha256() { shasum -a 256 "$1" | awk '{print $1}'; }
fi

fetched=0
kept=0
while read -r dir repo rev file sum; do
  [[ -z "$dir" || "$dir" == \#* ]] && continue
  out="$dest/$dir/$file"
  if [[ -f "$out" && "$(sha256 "$out")" == "$sum" ]]; then
    kept=$((kept + 1))
    continue
  fi
  mkdir -p "$dest/$dir"
  url="https://huggingface.co/$repo/resolve/$rev/$file"
  tmp="$out.part"
  curl --fail --silent --show-error --location --retry 3 --output "$tmp" "$url"
  got="$(sha256 "$tmp")"
  if [[ "$got" != "$sum" ]]; then
    rm -f "$tmp"
    echo "fetch-models: $repo@$rev/$file has sha256 $got, want $sum" >&2
    exit 1
  fi
  mv "$tmp" "$out"
  fetched=$((fetched + 1))
done <"$lock"
echo "fetch-models: $fetched fetched, $kept already present in engine/models"
