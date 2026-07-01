# Bydlak

A local coding harness with a browser workspace. Running `bydlak` in a checkout starts a loopback-only web server and prints its URL. No Bydlak account or relay is required. Model endpoints are configured separately in Settings.

## Install and update

Download the archive for your platform from [GitHub Releases](https://github.com/michalbe/bydlak/releases), verify it against the release's `checksums.txt`, and extract `bydlak` into a directory on your `PATH`. Run `bydlak update` to install the latest stable release. A running instance switches binaries at an idle turn boundary.

To build from source, use the Go version in `go.mod` and the Node version in `web/.nvmrc`, then run `make install`. `bydlak upgrade` in the Bydlak source checkout is the developer rebuild path; `bydlak update` always uses a published release.

## Development and releases

Run `make web` and `go test ./...` before pushing a version tag with `make release`. CI builds and publishes the versioned macOS and Linux downloads. You can run the same workflow from a remote development machine without exposing its coding UI: run Bydlak on loopback and forward the printed port over SSH (for example, `ssh -N -L 8420:127.0.0.1:8420 your-dev-host`).

See the [product roadmap](docs/plans/2026-12-04-2357-feat-bydlak-plan.md).
