# 10 — Testing & TDD conventions

> Status: scaffold. Built early because test infrastructure benefits every later
> phase. The goal is that adding an adapter (SQLite store, real provider,
> transport agent, …) is test-driven: wire it into the contract suite, watch it
> fail, implement until green.

## The model: contract suites over a ports architecture

bydlak is ports + adapters, so the highest-leverage test scaffold is a
**contract suite per port**: one adapter-agnostic suite that any implementation
must pass. The reference fakes pass them today; every real adapter copies a
one-line entry point.

Suites live in `internal/ports/porttest/`:

| Port | Suite | What it pins |
|---|---|---|
| `SessionStore` | `RunSessionStoreContract` | Seq monotonicity, ID assignment, `Validate` enforcement, ordered + copied reads, update/lookup errors, cross-session concurrency |
| `LLMProvider` | `RunLLMProviderContract` | non-empty `Name`, stream always closes, honored `ctx` cancellation (no leak/hang) |
| `ToolRuntime` | `RunToolRuntimeContract` | well-formed schemas, no panics, error-as-data, `CallID` round-trip |

Usage from an adapter's `*_test.go`:

```go
func TestSQLiteStoreContract(t *testing.T) {
    porttest.RunSessionStoreContract(t, func() ports.SessionStore { return sqlite.New(t.TempDir()) })
}
```

The factory must return a **fresh, empty** instance per call. The reference
wiring is `internal/fake/contract_test.go` — copy it.

## TDD loop for a new adapter

1. Add the contract entry point in the adapter's test file (it won't compile or
   will fail — red).
2. Implement the adapter behind its port until the contract is green.
3. Add adapter-*specific* tests only for behavior the contract can't express
   (e.g. SQLite migrations, a provider's SSE parsing). Keep these few.

## Conventions

- **Hand-written fakes, no mocking framework.** `internal/fake/*` are the
  doubles. Go's idiom is small fakes; a mock framework would close doors.
- **Determinism.** Inject `Clock` (fixed clock in tests); never call
  `time.Now()` in `core`/`engine`. Seed any randomness. This is what makes
  golden/replay tests stable.
- **Purity where it counts.** `core.Project` is a pure function with a fuzz
  target (`FuzzProject`); prefer pure functions for anything fold/transform so it
  is fuzzable with no engine/store.
- **Race always.** Anything touching the session actor or shared state runs
  under `-race`; CI runs the whole suite with it.
- **Behavior, not line counts.** Test edge cases and invariants. There is no
  hard coverage gate (it rewards line-count tests); coverage is reported as an
  informational number only.
- **Golden replays.** Engine scenarios assert the ordered `KernelEvent` stream
  and the resulting event log (see `internal/engine/engine_test.go`), since both
  are deterministic given the fakes.

## CI gates

- `go build ./...`, `go vet ./...`
- `go test -race -cover ./...` (coverage printed, not gated)
- a clean rebuild must match the committed `web/dist`
- `golangci-lint run`
- the engine job: Rust checks, the network check, `make engine`, and the
  tests that run against the real engine (see below)

The dedicated 30-second `FuzzProject` run is nightly at 03:17 UTC and can also
be started manually. Its seed corpus still runs with ordinary Go tests.

## Code intelligence engine

The engine is a Rust workspace in `engine/` ([ADR-0042](./adr/0042-code-intelligence-engine-child-process.md),
user docs in [code-intelligence](./code-intelligence.md)). The untagged Go
build and tests above use a stub and need no Rust. To work on the engine or
the code that drives it, install Rust with `rustup`; `engine/rust-toolchain.toml`
pins the version.

Rust checks, run in `engine/` (CI's `engine` job runs the same):

```
cargo fmt --all --check
cargo clippy --locked --workspace --all-targets -- -D warnings
cargo test --locked --workspace
../scripts/check-engine-deps.sh     # no networking crates in the dependency tree
```

The engine embeds two models. `scripts/fetch-models.sh` downloads them into
`engine/models/` (gitignored) at the revisions and SHA-256s pinned in
`engine/models.lock`, and does nothing once they match. The engine's build
fails without them. `make engine` fetches them, then runs
`scripts/build-engine.sh` for this machine's GOOS/GOARCH, which builds the
engine and packs it into `internal/codeintel/blob/` (also gitignored).

Go tests against the real engine need that blob and the `codeintel` tag:

```
make engine
go vet -tags codeintel ./...
go test -race -tags codeintel ./internal/codeintel/... ./internal/agent/pi/... ./cmd/bydlak/...
go build -tags codeintel ./cmd/bydlak
```

The tagged tests extract the embedded engine, start it, kill it and check the
restart, check that it exits when its stdin closes, and stop its process group.

Tests worth knowing:

- **Ignore conformance.** `testdata/ignore-conformance/` is one fixture tree
  with its expected classes. `internal/codeintel/policy_test.go` (Go, the
  authority) and `engine/crates/engine/tests/conformance.rs` (Rust) both run
  against it, so the two implementations cannot drift apart. Change the
  fixture, not one side.
- **Parity.** `engine/crates/engine/tests/parity.rs` ranks a fixed query set
  over a pinned corpus in `tests/parity/` and compares with Python Semble
  v0.9.1's top 10 (`semble_reference.json`, regenerated by
  `semble_reference.py`). It fails when top-10 overlap or nDCG@10 drops below
  `tests/parity/baseline.json`, or when abstention mistakes exceed it. Raise
  the baseline after an intended improvement.
- **Network.** `engine/crates/engine/tests/network.rs` runs the engine on
  Linux in a network namespace (`unshare -rn`) under
  `strace -e trace=%network`, indexes the parity corpus, searches, and fails
  on any network system call. Without `unshare` or `strace` it is skipped;
  `BYDLAK_NETCHECK=1` turns a skip into a failure, as in CI:
  `BYDLAK_NETCHECK=1 cargo test --locked --test network -- --nocapture`. On
  Ubuntu, unprivileged user namespaces may need
  `sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0`. On macOS
  the test only reports that it was skipped.

## What we deliberately do NOT have yet (avoid premature scaffold)

- E2E against real LLM APIs (flaky; arrives with real providers).
- Gateway/platform integration harnesses, benchmarks, UI snapshot infra — no
  such code exists yet. Add the harness when the code it tests exists.
