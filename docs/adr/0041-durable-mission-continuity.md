# ADR-0041 — Continue an accepted mission, not a model turn

- Status: Proposed
- Date: 2026-12-05
- Scope: R2 of the [product roadmap](../plans/2026-12-04-2357-feat-bydlak-plan.md); [implementation and release gates](../plans/mission-continuity.md)

## Context

In the roadmap incident, all 49 foreground requests ended `complete / answered`. That was often correct **for the turn**. It was not correct for the host to become idle with local acceptance work outstanding. One publication node even recorded success with “No push”. Separately, a deadline left a dead worker's claim active, and a recovery condition that stayed true spawned 381 sessions. Longer contexts or timeouts cannot distinguish these failures.

## Decision

Represent a user's explicit request to continue to an outcome as a **durable mission contract attached to one plan root**. Keep turn terminal reasons ([ADR-0020](0020-turn-terminal-vocabulary.md)) and plan nodes: a turn answers a message, a node attempts a slice, and a mission tracks what the user actually asked to have verified. These have different completion conditions. Do not infer missions by scanning old plans or treating every coding turn as an unattended request.

The contract names the owner chat and workspace, goal, required/optional criteria, effective constraints and permissions, limits, and source user message. Amendments create immutable revisions. Workers may propose decomposition and submit evidence; they cannot waive required criteria, relax limits, or grant themselves authority. A worker receives the current contract and relevant predecessor evidence ahead of the generic forest, not a copy of the owner's entire transcript. Context injection is for fidelity, not access control.

A host reconciler owns continuation. After an observable state change or restart it must establish one of: verified completion; a live execution or durable next wake; a recorded wait with a resumption event; an explicit stop; or an actionable blocker/failure. An answered turn is not on that list. Select independent ready criteria even if another criterion is blocked. Use one-shot dispatch with durable deduplication, not recurring model-based polling. Scope v1 to one mission worker at a time; ordinary background jobs keep their existing lifecycle.

A claim is not proof of liveness. After an interruption inspect recorded effects before dispatching more work. For a non-idempotent effect we promise **no blind retry**, not exactly-once execution across SQLite and an external system. An indeterminate effect blocks that operation. Enforce stop, budget and permission checks at dispatch, not just in the prompt. Explicit user stop survives restart; permission to continue does not imply permission to publish, spend without limit, or replay a command.

## Alternatives

- **Append “keep going” to the prompt or increase the deadline.** Cheap, but neither establishes a successor after a legitimate final answer nor invalidates a stale instruction.
- **Resume every unfinished plan on startup.** Old plans include exploratory tasks, stopped runs and side effects with unknown outcomes. Their existence is not consent.
- **Treat the last child's success as root success.** Works for a fixed command pipeline, but the children can omit work or verify the wrong outcome. Keep those pipelines unchanged; compare mission evidence against the user's criteria instead.

## Consequences

Mission status can differ from turn status without either being wrong. A blocked release need not interrupt local work. SQLite gains coordination state and the host needs an evidence verifier, fenced dispatch and user-visible controls. Unsupported checks or unsafe execution paths must block rather than present a false green state. No legacy plan is activated by migration. This decision does not introduce global auto-resume, unlimited retries, a new agent backend, or a general-purpose sandbox.
