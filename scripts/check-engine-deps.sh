#!/usr/bin/env bash
# Fail if the engine's dependency tree contains a networking crate. The engine
# runs locally and must never talk to the network (R2). Every target platform
# is checked, not only the one the script runs on.
set -euo pipefail

cd "$(dirname "$0")/../engine"
banned='^(hf-hub|reqwest|hyper|hyper-util|tokio|ureq|curl|curl-sys|h2|h3|rustls|native-tls|openssl|openssl-sys|isahc|surf|attohttpc|socket2)$'
crates="$(cargo tree --locked --workspace --target all --edges normal,build --prefix none --format '{p}' | awk '{print $1}' | sort -u)"
found="$(grep -E "$banned" <<<"$crates" || true)"
if [[ -n "$found" ]]; then
  echo "check-engine-deps: networking crates in the engine dependency tree:" >&2
  echo "$found" >&2
  exit 1
fi
echo "check-engine-deps: $(wc -l <<<"$crates" | tr -d ' ') crates, no networking crates"
