# Bydlak

A local coding harness with a browser workspace. Running `bydlak` in a checkout starts a loopback-only web server and prints its URL. No Bydlak account or relay is required. Model endpoints are configured separately in Settings.

The server terminal shows warnings and errors by default. Set `BYDLAK_LOG_LEVEL=info` for routine activity or `BYDLAK_LOG_LEVEL=debug` for event tracing. This does not change chat output or the activity feed.

## Read-only inspection

Run `bydlak --workspace . inspect 'Where is the session stored?'` or pipe a question to `bydlak inspect`. This one-shot terminal command starts a fresh in-memory session with only `ls`, `read`, `find`, and native `grep`. It does not start the workspace host, connect MCP servers, run plans, or open a session database. Use an environment API key; inspect does not open the managed vault.

This protects against agent writes, not disclosure: reads can follow symlinks or absolute paths outside the workspace, and results can be sent to the configured model endpoint. Other processes remain unrestricted. Web, serve, and resumed sessions do not inherit inspect mode; asking for inspection in a normal chat does not enable it.

## Install and update

Download the archive for your platform from [GitHub Releases](https://github.com/michalbe/bydlak/releases), verify it against the release's `checksums.txt`, and extract `bydlak` into a directory on your `PATH`. Run `bydlak update` to install the latest stable release. A running instance switches binaries at an idle turn boundary.

To build from source, use the Go version in `go.mod` and the Node version in `web/.nvmrc`, then run `make install`. `bydlak upgrade` in the Bydlak source checkout is the developer rebuild path; `bydlak update` always uses a published release.

## Development and releases

Run `make web` and `go test ./...` before pushing a version tag with `make release`. CI builds and publishes the versioned macOS and Linux downloads. You can run the same workflow from a remote development machine without exposing its coding UI: run Bydlak on loopback and forward the printed port over SSH (for example, `ssh -N -L 8420:127.0.0.1:8420 your-dev-host`).

See the [product roadmap](docs/plans/2026-12-04-2357-feat-bydlak-plan.md) and [maintainer handoff](docs/plans/bydlak-handoff.md) for the current development state.
