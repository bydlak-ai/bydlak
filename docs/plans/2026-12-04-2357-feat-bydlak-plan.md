---
title: Bydlak — a local coding workspace
status: discussion draft
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# Bydlak — a local coding workspace

For the current implementation state and where to resume, see the [maintainer handoff](bydlak-handoff.md). For R2’s unattended-work behavior, see the proposed [mission continuity implementation plan and release gates](mission-continuity.md).

## Goal Capsule

Run `bydlak` in a checkout, without flags or an account. Get that checkout’s workspace back, hand it code work, and know whether it finished, what it changed and what was checked. The operator’s two daily blockers (wrong tabs; work that silently stops) lead the roadmap. This is a requirements draft, not permission to publish, delete data or rewrite refs.

## Product Contract

### Release order and acceptance examples

| Priority | Requirement | How the operator can tell it works |
|---|---|---|
| First: daily use | R1. Restore layout by workspace, not browser origin. One layout per checkout. Launching from a subdirectory or switching branches in place keeps the same layout; a sibling Git worktree has its own layout. Outside Git use the chosen directory. Keep theme/global preferences separate. | Open A and B concurrently, give them different tabs and active panels, stop both, reopen in reverse order with different ports or a fresh browser. Both layouts restore correctly. A fresh repo opens clean. No guessing which repo owns an ambiguous legacy browser snapshot. |
| First: daily use | R2. Never silently abandon an accepted task. Distinguish running, waiting on a job, waiting for user input, explicitly stopped, interrupted/recoverable, failed and complete. Persist the reason and next action. | Disconnect the browser during a command, interrupt a provider stream, restart the host, exhaust the step budget, and simulate a model returning prose while work is pending. Each leaves a visible state. Safe unfinished work continues within retry/time/cost limits without a “continue” ping. Explicit stop stays stopped; uncertain side effects require reconciliation, not blind repetition. |
| First: trust | R3. A read-only task cannot change the checkout. Discarding an implementation patch cannot silently undo someone else’s work. | A fixture containing pre-existing staged, unstaged and untracked work survives rejection of the agent patch. A conflicting human edit produces a preview and conflict, not a whole-tree restore. |
| Foundation for launch | R4. Bare `bydlak` opens the local coding UI in the current workspace. No domain, account, relay, invites, guest sessions or Telegram. | Offline from hosted services, UI starts on loopback; a second repo starts independently. Local terminal, web socket, review, jobs and reconnect still work. Configured model endpoints and explicit skill-source requests remain usable: local-only **serving** does not mean local models only. See [cutover](bydlak-cutover.md). |
| Next: provider parity | R5. Keep the circular composer context gauge, with estimated room left in the active conversation on hover. Use the same endpoint/model context limit for the gauge and automatic compaction. Preserve provenance and support a per-endpoint/model override. | On OpenRouter, OpenAI and a compatible endpoint, the gauge fills as active context grows and drops after compaction. Distinguish estimated headroom from latest response usage; missing limits or usage must not look like zero. The same model name at two endpoints can have different limits. |
| Next: global accounting | R6. Show local lifetime and date-range usage across workspaces, with drill-down by repo, model and endpoint. Include delegate calls and billed retry attempts when known. | Two repos, a restart and an event replay produce one total, without double counting. Keep input/output and supported cache/reasoning breakdowns; avoid summing inclusive subtotals twice. Label missing usage, unknown prices and estimated cost. Don’t move prompts, secrets or transcripts into the global ledger. |
| Next: managed skills | R7. Install from an explicit source globally or for this repo; list effective version, scope, source, last check and last successful update. Only on Bydlak startup, check explicitly installed Git skills in the global scope and the current checkout. Follow each install’s selected branch unless pinned or updates are disabled. Support rollback. Browser refreshes and new tasks do not trigger checks. | If the branch advances during a session, nothing changes until the next startup. A successful update shows the old and new revisions and the update time in the feed. A pinned skill stays put. An offline launch still opens the workspace with the last good revision. Repo-local overrides are visible. Unmanaged files and local edits are not overwritten. Never execute an install hook merely by opening an unfamiliar repo; updated instructions take effect on a new task, not halfway through one. |
| Coding quality | R8. Deliver a patch with check results bound to that exact patch, independently measurable in headless and interactive use. | Overwrites show a real diff; later edits invalidate earlier checks. Display passed/failed/not checked/blocked. A model final answer and a successful process exit are not proof that the issue is solved. See [coding experiments](bydlak-coding-quality.md). |
| Release gate | R9. Publish a cleanly named tree and a single new root named `Initial commit`, retaining required attribution. | Fresh clone passes the inventory, history and smoke checks in the cutover document. No old refs are published alongside the new root. |
| Launch: distribution | R11. Maintain Bydlak from a running instance in the Hetzner container, release from that checkout, and let users install prebuilt binaries and run `bydlak update`. | A release initiated in the container reaches a second machine without Go or Node; updating there preserves an active coding turn and its workspace. See [distribution](bydlak-cutover.md#distribution-at-launch). |
| Later, optional | R10. Same operator can access a running workspace from a phone without restoring public sharing. | Prefer a user-managed private network or authenticated tunnel/proxy to loopback. Off by default; no public discovery, guest roles or app-operated relay. Test authenticated WebSocket reconnect and denial of unauthenticated access before recommending it. |

<!-- ce-section: work-relationships -->
### Work relationships

Milestone 1 is the local-only cutover, rename, and clean root (R4/R9), with the release path prepared (R11). Remove retired code first, then rename, verify and squash. Start R1–R3 and the coding baseline on the clean root. R5 precedes global accounting; skill management can proceed independently. R10 is not a launch dependency. Publishing and the live release/update rehearsal do not block local development.

### Evidence and unknowns

- `web/src/lib/workspace.ts` reads and writes one `bydlak.workspace` key in localStorage. Browser origins include the port. **Adding a repo suffix to this browser key alone does not restore the layout on a different port.** Prefer workspace-owned persistence accessed via the local backend, with an explicit identity handshake before restoring tabs. Fixed ports per repo only mask the issue and complicate multiple instances.
- `internal/engine/engine.go` already emits completion, max-step and termination events. The user-visible stall is real; its cause has not been reproduced. Correlate turn ID, provider finish reason, last durable event, pending job/plan and UI connection before enabling continuation. A stale UI and an idle engine require different fixes.
- Start provider discovery in `internal/modelcatalog/` and `internal/provider/openai/`; distinguish metadata lookup, stream usage parsing, persistence and UI display with fixtures before prescribing a fix. `internal/agent/pi/skills.go` already discovers both scopes (user scope first). Installation, updates, collision policy and change visibility are the missing product, not Markdown discovery.

### Discussion and ownership

**Cutover decision:** Bydlak starts fresh. No legacy data import or deletion. **Commit convention:** use one-sentence subjects and credit the maintainer as author and Bydlak as co-author. The clean root is `Initial commit`. **Engineering responsibility:** reproduce both blockers, build fixtures, preserve data, measure coding outcomes, and demonstrate every release gate. Defer phone transport choice until after local launch.
