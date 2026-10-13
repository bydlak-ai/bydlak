---
title: Mission continuity
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
status: implementation planned
---

# Mission continuity

## Goal Capsule

**Objective:** An operator can leave Bydlak with a task and return to verified results or an actionable explanation, without sending another “continue.”

**Product authority:** This contract records the approved scope for roadmap R2. [ADR-0041](../adr/0041-durable-mission-continuity.md) proposes the architecture; the [implementation plan](mission-continuity.md) describes delivery and release tests. Neither grants permission to run or publish.

**Open product blockers:** None.

## Product Contract

### Summary

An explicit instruction to keep working applies to the outcome, not just the next reply. A worker can finish its part while the mission continues. The operator should not have to repeat either the goal or an instruction that still applies.

### Requirements

- **R1 — Start deliberately.** Accept an explicit request to continue to an outcome. Ordinary questions, status checks and old incomplete plans do not start or resume unattended work.
- **R2 — Account for unfinished work.** For every accepted mission, show whether work is running, queued, waiting for a named event, blocked, failed, stopped or verified complete. A status check observes that state; progress must not depend on it.
- **R3 — Continue independent work.** A worker finishing, disconnecting or handing off does not end the mission. Continue authorized, unblocked work within the agreed limits. If no such work remains, report what is missing and who or what can unblock it.
- **R4 — Preserve scope across handoffs.** Carry the current goal, acceptance criteria, applicable repo conventions and still-valid task or session permissions to replacement workers. An amendment changes only the instruction it supersedes. A fresh chat inherits repo conventions, not a previous chat’s authority to act.
- **R5 — Recover without blind repetition.** After interruption, check what actually happened before retrying an action with external effects. Where the result cannot be established, block that action and continue independent work.
- **R6 — Verify the outcome.** Completion requires evidence for each required outcome. An explanation, a green test for a different change, or a worker saying “done” is not a substitute. When all requirements are verified, retire continuation work.
- **R7 — Respect stop and limits.** Show an operator stop immediately, prevent new actions and identify anything already in flight. Restart does not clear a stop or reset a limit. Report exhaustion rather than silently abandoning work or retrying indefinitely.

### Key decision

Remember **how** this repo is maintained separately from **whether** an action is authorized. (session-settled: user-directed — chosen over standing repo permissions or forgetting all conventions between chats: a new task should know the attribution rule without inheriting yesterday’s permission to push.)

### Acceptance examples

| Situation | What the operator can verify |
|---|---|
| A worker reports its batch complete. Three local items and a release that needs another machine remain. | Without another prompt, all three local items finish. Only the release remains blocked; its missing prerequisite is named. |
| The operator changes the publication rule to separate verified pushes. The worker is replaced. | The replacement follows the amended publication rule and unchanged attribution rule. Tomorrow’s new chat still knows the attribution rule but cannot use the old push grant. |
| The host restarts after a push and before recording success. | The replacement checks the remote. A matching update is recorded once without pushing again; an ambiguous result does not trigger a retry. |
| A required publication step ends with “No push.” | The mission cannot show publication as verified. Once every required outcome really is verified, an unchanged recovery condition starts no further workers. |
| The operator stops the mission and restarts Bydlak. | No new action starts. Checking status reveals any unfinished effect without resuming the mission. |

### Scope boundaries

This work does not resurrect legacy tasks, introduce general memory across repositories, grant standing publication permissions, or guarantee that an unavailable external prerequisite can be supplied. A blocker on one action is not permission to bypass it.

## Planning Contract

The existing [technical design](mission-continuity.md) defines the durable records, operator controls, rollout and restart fixtures. Use existing plan scheduling and SQLite ownership seams. Keep ordinary turn and scheduler behavior unchanged until explicit mission admission is wired. The initial local work request covers **U1 only**; subsequent units are the path to product acceptance, not optional substitutes for it.

### Key Technical Decisions

- **KTD1 — Separate decision from effect.** A pure reducer in `internal/plan` consumes a scoped snapshot and emits an action; SQLite later applies it under a generation guard. A reducer decision does not itself launch or cancel anything.
- **KTD2 — Check evidence identity.** Require positive evidence for the current criterion, verifier, subject and revision. Start with exact revision matches; later reuse requires explicit revalidation. A plan-node verdict or final reply alone is not evidence.
- **KTD3 — Separate conventions from authority.** Repo conventions may populate future contracts. Grants must be resolved only within their originating task or session; worker prompt text cannot grant authority. (session-settled: user-directed — chosen over standing repo permissions or forgetting all conventions between chats.)

## Implementation Units

### U1. Define deterministic reconciliation

**Requirements:** R1, R2, R3, R5, R6, R7. **Dependencies:** none. **Files:** `internal/plan/mission.go`, `internal/plan/mission_test.go`.

Define a snapshot for explicit admission, criteria and evidence, observed work and limits. Emit stable reasons for queue, wait, recovery, blocker, stop and completion. Validate criteria IDs and dependency edges before selecting work. Make the roadmap regression executable at the pure-decision boundary: retain the live attempt, recover an uncertain effect, then choose the next independent criterion rather than waiting on an unrelated release. No storage, wiring or runtime activation in this slice.

**Verification:** table-driven invalid/safe state cases and multi-step incident fixture; `go test -race ./internal/plan`.

### U2. Persist mission revisions and dispatch intents

**Requirements:** R1, R2, R4, R7. **Depends on:** U1. **Files:** `internal/sqlite` store migrations and mission methods; `internal/plan` ports.

Atomically persist admission, revision, generation and dispatch intent. Model a pending intent distinctly from a launched session. Admit through a scoped operator event; leave legacy plans alone. Persist stopped state and budgets. **Verification:** migrate an existing fixture twice, reopen SQLite, race two transactions; one active dispatch and no automatic legacy activation.

### U3. Trigger and hand off scoped work

**Requirements:** R1–R4, R7. **Depends on:** U2. **Files:** `internal/piwire/plansched.go`, `internal/plan/scheduler.go`, host context and control seams.

Wire explicit start/amend/stop/resume, mission-only dispatch, terminal-event reconciliation and restart adoption. Project the pinned work slice and effective revisions without relying on the global forest. Keep dispatch default-off until U4. **Verification:** fake-provider test with a prose final answer, amended contract, duplicate wake and unchanged legacy controls.

### U4. Reconcile and fence effects

**Requirements:** R4–R7. **Depends on:** U3. **Files:** host dispatch and tool policy boundaries, receipt/verifier adapters in `internal/plan` and `internal/sqlite`.

Verify exact subjects, isolate worker effects, check current authorization at dispatch, persist operation receipts and recover without blind replay. Do not offer capabilities the execution environment cannot mediate. **Verification:** restart before launch, after session start and after an update to a disposable remote; assert actual side-effect counts and that revocation blocks stale dispatch.

### U5. Expose status and verify rollout

**Requirements:** R1–R7. **Depends on:** U4. **Files:** `internal/control`, `internal/gateway`, `web/src`, operator docs.

Expose durable state and explicit controls, deduplicate notices and prove disable/restart behavior. **Verification:** reconnect test; complete golden scenario across two successive host processes; offline suite; documented downgrade check against a copied DB.

## Verification Contract

- **V1 (U1):** Test with synthetic snapshots only. Missing evidence, obsolete evidence, ambiguous effects, invalid dependencies and stopped work do not dispatch incorrectly. A blocked release never starves an independent local criterion.
- **V2 (U2–U4):** Temporary SQLite, fake clock/provider and disposable bare remote; verify both state and effect counts. No real credentials or hosted services.
- **V3 (U5):** Run repository Go checks and frontend tests/build, then the [release gates](mission-continuity.md#release-gates). No activation or publishing is part of the current implementation request.

## Definition of Done

- U1 is locally complete when its scenario and race tests pass without changing live scheduler behavior.
- The feature is complete only when U1–U5 pass their exit tests and the release gates reproduce the operator outcome without a “continue” prompt. Do not report the first slice as closing R2.
