---
title: Close the remaining Bydlak roadmap gates
status: parked — awaiting explicit start
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
plan_root: 155
---

# Goal Capsule

An operator can leave a coding task running, come back after an interruption, and tell what finished and why. A maintainer can measure the quality of the resulting patches and demonstrate that a released update preserves a running workspace. This plan records future work only.

## Product contract

Use the [product roadmap](2026-12-04-2357-feat-bydlak-plan.md) as the requirements contract. Prefer closing observable gaps in existing features to rebuilding them. Keep three verdicts distinct: a task continued, a patch was independently accepted, and a published release worked on a second machine. None implies another. Optional private phone access (R10) is deferred; it does not gate local launch.

## Implementation and verification

1. **#156 — Establish the baseline.** Inventory the current commit, branch-only work and dirty changes separately. Map each R1–R9/R11 acceptance example to a test or manual receipt, its tested revision, and any missing scenario. Reconcile stale statements in the handoff against the source. Preserve existing edits; do not reset or stage the whole checkout. Output: a checklist distinguishing implemented, demonstrated and unverified behavior.
2. **#157 — Finish R2 first.** Reuse the [mission implementation plan](2026-12-05-1513-feat-mission-continuity-plan.md), not a second scheduler. Trace an explicit chat mission from admission through worker dispatch, durable state, evidence and operator status; identify where the chat path and experimental mission service diverge. Inspect the uncommitted restart fixture before adding another. Close missing paths in order: persist intent and budgets; reconcile the worker and any uncertain effect before another dispatch; surface the reason and next action after reconnect. Exercise two real host processes sharing a temporary DB, a fake provider and a disposable remote. Interrupt before launch and after an effect but before its receipt; assert actual launch/ref-update counts, persistent stop, stale-worker rejection and no implicit enrollment of ordinary chats. Follow the [release gates](mission-continuity.md#release-gates); leave unsupported execution disabled.
3. **#158 — Complete the R8 grader.** Classify the [four existing fixtures](../../benchmark/coding/README.md) against the six-per-category target in the [coding-quality plan](bydlak-coding-quality.md). Add the remaining 20 in reviewable batches, including non-project Go and TypeScript tasks and interruption/concurrent-edit cases. Keep expected outcomes outside writable checkouts. For each fixture, demonstrate acceptance of a correct answer and rejection of incorrect answers, lost user edits or forbidden changes as applicable. Exit: 24 pinned tasks with independent controls in CI.
4. **#159 — Measure agent results, not grader controls.** Freeze fixture revisions, agent versions, model, tools, retry policy and budgets before running Bydlak, minimal Pi, oh-my-pi and OpenCode. Predeclare repetitions and held-out cases. Report first-attempt acceptance, total cost per accepted patch including failures, median/p90 time, review effort and safety failures. Separate missing results from zero scores. Protocol and offline preparation can proceed without paid calls; leave live comparisons unrun unless the budget and endpoints are approved.
5. **#160 — Verify R9/R11 distribution.** Follow the [cutover checklist](bydlak-cutover.md). Reuse the local active-turn rehearsal; check license notices, intended root and refs, clean embedded assets, corrupt-update rejection and repeat-update behavior. Record the expected tag, tested revision and recovery path before any live action. With separate approval only: audit a fresh destination clone, initiate the release on Hetzner, install/update on a second machine without Go or Node, and record versions, integrity checks, turn completion and restored workspace. If access or authorization is missing, record the external gate as pending, not passed. Do not rewrite history to satisfy a check.

## Handoff

No implementation, timed jobs, dispatch or publication is authorized by creating this plan. R2 is first; benchmark and distribution preparation do not depend on paid comparisons. An external gate must not stall unrelated offline work. Keep R10 and post-baseline tool experiments outside this root.
