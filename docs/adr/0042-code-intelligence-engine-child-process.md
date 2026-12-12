# ADR-0042 — Code-intelligence engine as an embedded child process

- Status: Proposed
- Date: 2026-12-12
- Scope: [code intelligence plan](../plans/2026-12-12-1406-feat-code-intelligence-plan.md) (R1–R4, R27)

## Context

[01-architecture](../01-architecture.md) keeps Bydlak in one Go process and allows subprocesses only "by necessity, not by architecture". The code intelligence plan needs structure-aware parsing for eight full-support languages plus config formats, static-embedding inference, lexical scoring and exact vector search, running locally with nothing else to install.

Three facts make an in-process implementation costly:

- **Tree-sitter is C.** Every mature grammar ships as generated C. Releases are built with `CGO_ENABLED=0` ([ADR-0005](0005-sqlite-modernc-event-store.md), `.github/workflows/release.yml`), so linking it into the Go binary would end CGO-free cross-compilation for all four targets.
- **Indexing wants native threads.** Parsing runs at about 12–16 MB/s per core natively. Whole-repo indexing in seconds depends on using every core.
- **A parser fault must not end a turn.** Grammars are large generated C; a crash or runaway allocation inside the Bydlak process would take down the running agent turn and the web host with it.

Alternatives considered:

| Option | Why rejected |
|---|---|
| Pure-Go tree-sitter port (gotreesitter) | Self-reported about 4.8x slower than C, one maintainer, GPL grammars in its default set |
| Rust compiled to WebAssembly, run in-process with wazero | About 4.7x slower than native in published runtime benchmarks; no wasm threads in practice, so single-threaded indexing |
| Rust static library linked through cgo, or loaded through purego | Ends `CGO_ENABLED=0` (cgo) or still needs an extracted native library (purego); both share Bydlak's crash domain |
| Separate download on first use | Breaks the single-download install and offline use; version skew between binary and engine |
| Python Semble or another external tool | Requires users to install a runtime |

## Decision

Build the engine in Rust and run it as a **child process of Bydlak, shipped inside the Bydlak binary**.

- **Packaging.** CI builds the engine for linux/amd64, linux/arm64, darwin/amd64 and darwin/arm64. Each Go release binary embeds only its own platform's engine, zstd-compressed, selected by build tags. Model weights are embedded the same way.
- **Extraction.** On first use Bydlak writes the engine into the user cache directory (`~/Library/Caches` on macOS, `$XDG_CACHE_HOME` on Linux) under a directory named by engine version and content hash, writing to a temporary file and renaming it. It never overwrites an engine file that has already run (macOS can kill a re-signed file in place) and never extracts to `/tmp`, which may be mounted `noexec`. An override directory covers unusual setups.
- **Protocol.** The engine speaks MCP: newline-delimited JSON-RPC 2.0 over stdio ([ADR-0029](0029-mcp-client-server.md)), with search tools as MCP tools and a small set of versioned lifecycle methods (status and progress, change notification, shutdown). Other harnesses do not talk to the engine directly: a `bydlak mcp` command serves the search tools and applies Bydlak's ignore rules ([ADR-0043](0043-agent-ignore-files-confine-bydlak-tools.md)) before results leave Bydlak.
- **Lifecycle.** The engine exits when its stdin closes, so it cannot outlive Bydlak. Bydlak restarts it after a crash. While it is starting, indexing or down, agent turns continue with grep, read and find.
- **Versioning.** Bydlak and its embedded engine are released together. A protocol version check at startup refuses a mismatched engine.

## Consequences

- Bydlak keeps one download and `CGO_ENABLED=0` for its own code; the engine is a declared exception to the one-process rule, justified by the three facts above.
- CI gains a Rust toolchain and four cross-compiled engine targets. A release fails if any target's engine is missing.
- The binary grows by the compressed engine (measured about 2 MB for twelve grammars) plus the model weights (about 16 MB).
- Engine crashes and memory spikes are contained to the child process.
- Bydlak must carry license notices for the engine's dependencies and every bundled grammar and model in the distributed output; the [distribution audit](../distribution-audit.md) already flags missing third-party notices.
- Windows is not supported by this design: extracted helper executables are a known antivirus problem there.
- Revisit if a pure-Go parser reaches near-native speed with maintained grammars, which would allow returning to one process.
- Moves to Accepted when an engine skeleton is embedded, extracted, started, restarted after a crash and shut down cleanly on macOS and Linux release builds.
