# Roadmap acceptance inventory

Baseline: published `main` at `35b4993`. This is a map to evidence, not a claim that the tests were run at a newer revision. The [product contract](2026-12-04-2357-feat-bydlak-plan.md) defines the acceptance examples.

| Requirement | Evidence at baseline | Remaining check or limit |
|---|---|---|
| R1 checkout layout | `cmd/bydlak/workspace_reopen_test.go`, `web/tests/workspace.test.mjs` | Confirm two browser workspaces restore independently with new ports and fresh browser state. |
| R2 continuity | `internal/gateway/ws_reconnect_test.go`; lifecycle and stale-claim handling | Reconnect does not prove restart recovery. Exercise two host processes, pending side effects, persisted stop/budgets, and explicit resume. Productive-step and explicit-mission continuations are branch-only at `ceccbeb`; the mission store, runner, UI and restart fixture in the development checkout are uncommitted. Do not count them as shipped. |
| R3 inspection and discard | Inspect registry (`git log --grep='Enforce one-shot inspect sessions'`); `internal/tool/codingspec/undo_test.go` | Verify staged, unstaged, untracked and concurrent edits together before extending undo. Inspect is not OS confinement. |
| R4 local launch | Local-only routing on main; `cmd/bydlak/workspace_reopen_test.go` | Fresh-clone offline smoke: two repos, loopback listeners, embedded UI, terminal, streaming, jobs and reconnect. Ensure populated legacy stores stay untouched. |
| R5 context | `internal/modelcatalog/context_test.go`, `internal/piwire/catalog_context_test.go`, `web/tests/context.test.mjs` | Demonstrate gauge and compaction agree across endpoint overrides, including absent usage. |
| R6 accounting | `internal/piwire/usage_test.go`, `internal/usageledger/ledger_test.go`, `cmd/bydlak/usage_test.go` | Replay across two workspaces and restart, including retries, delegates, cache fields, unknown prices and no transcript data. |
| R7 skills | `internal/managedskills/store_test.go`, `internal/managedskills/remote_test.go`, `cmd/bydlak/skills_test.go` | Startup-only update, offline fallback, scope precedence, local edits and pins in one lifecycle; no install hooks. Project skills pages are not in this baseline. |
| R8 patch evidence and grading | `cmd/bydlak/evidence_test.go`, `web/tests/patchEvidence.test.mjs`, `benchmark/coding/README.md` | Check invalidation after edits. Four of 24 fixtures exist. Grader controls are not agent results; repeated controlled comparisons and scorecard remain open. |
| R9 clean publication | `git rev-list --max-parents=0 main`; `docs/plans/bydlak-cutover.md` | Audit actual destination refs, parentless subject, attribution and assets. Distinguish the initial snapshot gate from subsequent legitimate development history. No history rewrite. |
| R11 distribution | `scripts/rehearse-update.py` | Local rehearsal is not a live release. Require separately approved Hetzner tag, verified archive, and successful second-machine update that preserves an active turn. |

R10 private phone access is optional and deferred. No paid comparisons, live upgrade, tag or release is implied by this inventory.
