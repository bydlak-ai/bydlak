# Coding quality: what earns a place in Bydlak

Companion to [the product roadmap](2026-12-04-2357-feat-bydlak-plan.md), R2/R3/R8. Optimize for time and cost to a patch the developer can accept, not tools invoked or number of agents spawned.

| Sequence | Experiment or release | Acceptance / decision rule |
|---|---|---|
| Baseline alongside the two daily blockers | 24 pinned tasks: six bug fixes, six cross-file changes, six read-only diagnoses, six dirty-worktree/interruption/concurrency cases. Include real Go and TypeScript work and repos other than this one. | Independent grader outside the agent's writable tree; evaluate regression tests and preservation of user edits. For diagnoses, use expected evidence and verify no mutation. Compare like model/version, reasoning, environment, budgets and repeated runs. Report by task and compare against a minimal Pi setup, oh-my-pi and OpenCode, not just yesterday’s score. |
| Before increased autonomy | Safe discard; enforced inspect mode; task-level patch and evidence visible in UI and batch output. | Show actual before/after for overwrites; show what will be removed; reject conflicts with concurrent human work. Checks identify the exact tested tree; don't upgrade “model finished” to “verified.” Restart/reconnect cannot silently apply a patch twice. |
| After baseline | Lean coding-only prompt, package-scoped repo instructions with provenance, then on-demand symbol map, definitions/references and targeted diagnostics. Start with Go and TypeScript; keep ordinary lexical tools as control. | Measure time to first relevant file, context cost and accepted patches. Native project checks first; add LSP where it beats invoking the build/typechecker. Prefer a simple package lookup to adding a global index by default. |
| Editing experiment | Existing ambiguity- and overlap-aware multi-edit as control vs content-hash line anchors on repeated blocks, long edits and stale reads. | Compare retries, token use, correctness and stale-target rejection by model. No winner assumed. |
| Only after safe integration | Read-only parallel investigation; isolate writers per worktree, integrate deliberately, recheck combined patch. | Neither child can clobber the developer or its sibling. Worktree separation is not shell confinement. Compare against one agent on latency, review burden and total cost. |

### Task completion evidence

On an answered top-level coding turn, Bydlak snapshots the current worktree’s check status before emitting completion. To run a trusted check automatically, set `BYDLAK_COMPLETION_CHECK` in the host environment to a JSON argument array, for example `["go","test","./..."]`. It runs from the Git root with a two-minute deadline. Without a configured command no check is launched. The terminal prints the status; `bydlak evidence --json` reports the latest stored check for the current tree. An interrupted or step-limited turn is not an answered turn.

A passed command is not an independently accepted patch: the agent can edit in-tree tests. The [local grader](../../benchmark/coding/README.md) verifies two pinned fixtures: a Go bug fix and a cross-file TypeScript change. Its controls accept correct patches, reject incorrect ones, and reject otherwise correct fixes that lose seeded user edits. These are harness checks, not model results. The remaining 22 fixtures, including read-only diagnoses and interruption/concurrency scenarios, and the controlled repeated comparison and scorecard below are still outstanding. Overwrite evidence is separate from check status: a successful `write` to an existing text file records the lines removed from its immediate on-disk contents and the lines added. The web transcript and terminal show this diff; binary and oversized changes show an omission notice.

### Scorecard

Report first-attempt independent pass rate, cost per accepted patch including failures, median/p90 elapsed time, human review time and unnecessary changes. False verification claims, lost user work and inspect-mode writes are release blockers. Compare current and proposed behavior on a held-out set before a default change. Public [SWE-bench Multilingual](https://www.swebench.com/multilingual.html) can supplement, not substitute for, the local recovery and review cases.

### Reference points from the audit

- [Aider](https://aider.chat/docs/repomap.html): budgeted repo map; [oh-my-pi](https://github.com/can1357/oh-my-pi): hash anchors and debugger; [OpenCode](https://opencode.ai/docs/lsp/): selective diagnostics; [Pi](https://github.com/earendil-works/pi): minimal baseline.
- [Cline](https://docs.cline.bot/features/checkpoints): distinguish code and conversation recovery; [Codex](https://developers.openai.com/codex/noninteractive.md) and [Factory](https://docs.factory.com/droid-exec/overview.md): structured headless results distinct from task success.
- [Claude Code](https://code.claude.com/docs/en/overview): repo-owned workflow; [Cursor](https://cursor.com/changelog): reviewable handoff; [Hermes](https://hermes-agent.nousresearch.com/docs/): reusable procedures; [Kilo](https://kilo.ai/docs/gateway): visible usage/cost. These are design references, not measured performance rankings.
