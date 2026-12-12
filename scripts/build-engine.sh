#!/usr/bin/env bash
# Build bydlak-engine for one Go target and pack it into internal/codeintel/blob/,
# which `go build -tags codeintel` embeds (KTD2, KTD3).
#
#   scripts/build-engine.sh <goos> <goarch>     e.g. darwin arm64, linux amd64
#
# Linux engines are static musl binaries, so they run on any glibc and on
# Alpine. When cargo-zigbuild is on PATH it links them (CI cross-builds
# linux/arm64 that way); otherwise plain cargo is used.
set -euo pipefail

goos="${1:?usage: $0 <goos> <goarch>}"
goarch="${2:?usage: $0 <goos> <goarch>}"
root="$(cd "$(dirname "$0")/.." && pwd)"
engine="$root/engine"
out="$root/internal/codeintel/blob"
go="${GO:-go}"

case "$goos/$goarch" in
  darwin/arm64) triple=aarch64-apple-darwin ;;
  darwin/amd64) triple=x86_64-apple-darwin ;;
  linux/amd64)  triple=x86_64-unknown-linux-musl ;;
  linux/arm64)  triple=aarch64-unknown-linux-musl ;;
  *) echo "build-engine: unsupported target $goos/$goarch" >&2; exit 2 ;;
esac

# The engine embeds pinned model weights (KTD3); fetch them if missing.
"$root/scripts/fetch-models.sh"

cd "$engine"
# rustup resolves engine/rust-toolchain.toml here, so the target lands on the
# pinned toolchain.
if command -v rustup >/dev/null 2>&1; then
  rustup target add "$triple" >/dev/null
fi

build=(cargo build)
if [[ "$goos" == linux ]] && command -v cargo-zigbuild >/dev/null 2>&1; then
  build=(cargo zigbuild)
fi
"${build[@]}" --release --locked -p bydlak-engine --target "$triple"
bin="$engine/target/$triple/release/bydlak-engine"

if [[ "$goos" == darwin ]]; then
  # Rust's linker ad-hoc signs Mach-O output and the signature travels inside
  # the bytes we embed. Sign here only if a toolchain ever stops doing that, so
  # extraction never has to run codesign.
  if ! codesign --verify "$bin" 2>/dev/null; then
    echo "build-engine: $triple binary is unsigned; ad-hoc signing" >&2
    codesign --force --sign - "$bin"
  fi
fi

version="$(sed -n 's/^version *= *"\(.*\)"/\1/p' "$engine/crates/engine/Cargo.toml" | head -n1)"
[[ -n "$version" ]] || { echo "build-engine: no version in engine Cargo.toml" >&2; exit 1; }

cd "$root"
"$go" run ./internal/codeintel/cmd/pack -bin "$bin" -out "$out" -version "$version" -target "$goos/$goarch"
