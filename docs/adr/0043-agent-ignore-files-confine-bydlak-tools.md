# ADR-0043 — Agent-ignore files confine Bydlak's own tools

- Status: Accepted (2026-12-12)
- Date: 2026-12-12
- Scope: [code intelligence plan](../plans/2026-12-12-1406-feat-code-intelligence-plan.md) (R13–R18)

## Context

`internal/tool/path.go` states that path resolution has "deliberately no confinement": the working directory is a starting point, not a boundary, and every tool can reach any path the user can.

The code intelligence plan adds an index of the workspace and makes it searchable by the agent, the UI, the CLI and other harnesses. Developers need a way to keep files away from all of that: not only out of the index, but out of the agent's reach through Bydlak's tools. There is no standard file for this. Several tools have their own: `.cursorignore`, `.geminiignore`, `.codeiumignore`, `.aiignore`, `.sembleignore`, and the proposed `.agentignore`. Repos already set up for those tools expect them to be honoured.

`.gitignore` is different. It lists build output, dependencies and generated code, which the agent often needs to read.

## Decision

- **Agent-ignore files block access.** A path matched by `.agentignore`, `.bydlakignore`, `.cursorignore`, `.geminiignore`, `.codeiumignore`, `.aiignore` or `.sembleignore` cannot be read, listed, searched or written through Bydlak's tools. They report it as excluded. The rules use gitignore syntax and nest.
- **Index-only files only keep paths out of search.** `.gitignore`, `.bydlakindexignore` and `.cursorindexingignore` keep paths out of the index and search results and do not block direct reads.
- **The check runs on the canonical path.** Relative, absolute, `../` and symlinked routes reach the same decision. For paths outside the workspace, agent-ignore files apply from the path up to its git root.
- **One implementation.** The Go policy is the authority. The engine applies the same rules at index time and is held to them by a shared conformance fixture. Results are filtered again in Go before the agent, UI, CLI or MCP sees them.
- **Changing an ignore file needs the developer.** Agent `write`, `edit` and `undo` of an agent-ignore or index-only file, at any depth, require approval. When no developer can answer, the change is denied.
- **Shell commands are not confined.** `bash` can read and change anything the user can, including ignore files. The docs say so.

## Consequences

- This reverses the no-confinement rule for agent-ignored paths only. `path.go`'s doc comment changes to say so.
- Delegated children and tools served over `bydlak mcp` inherit the same policy.
- Ignore files are a convenience and a guard against accidents, not a security boundary. A model that wants a blocked file can still use the shell.
- Grep through ripgrep needs its output post-filtered, because ripgrep cannot load nested custom ignore files. Repos without agent-ignore files pay nothing.
- Moves to Accepted when enforcement, the approval gate and the conformance fixture ship.

## As built

Accepted on 2026-12-12: enforcement, the approval gate and the conformance fixture (`testdata/ignore-conformance/`, run by `internal/codeintel/policy_test.go` and the engine's `tests/conformance.rs`) have shipped. User documentation is in [code intelligence](../code-intelligence.md).

Details the text above leaves open, or where the build differs:

- **Which tools enforce it.** `read`, `write`, `edit`, `show` and `browser` (for `file://` URLs) refuse a blocked path with an "excluded by" error naming the file and rule. `ls`, `find` and `grep` skip blocked entries silently. `undo` refuses to restore a blocked file and keeps it in its plan. The search tools filter hits again in Go. The web UI's file routes refuse and hide blocked files too.
- **Each ignore file name is judged on its own.** A negation in one file cannot re-include a path another file excludes. Blocked wins over index-only.
- **Default secret patterns.** `.env`, `.env.*`, private-key and certificate files, `credentials.json`, `.aws/credentials`, `.netrc`, `*.tfvars` and Terraform state are index-only by default and cannot be re-included. They are not blocked: the agent can still read them unless an agent-ignore file lists them.
- **`.git/info/exclude` and the global git excludes are not read.**
- **The approval gate** covers `write`, `edit` and `undo` of any file whose base name, compared without case, is an agent-ignore or index-only file name. For `undo` it checks the files the undo plan would restore. It asks when the session's front end has declared that a person can answer: the web UI, `--serve` clients, and terminal runs whose standard input is a terminal. Everywhere else it denies at once, without waiting: scheduled wakes, `/mission` turns, delegated children, piped runs and sessions that declared nothing.
- **Still unconfined:** `bash` and background jobs; the files of other programs and MCP servers; and checkpoints. Checkpoint snapshots stage the whole git working tree (`.gitignore` respected) into a ref under `refs/bydlak/checkpoints/`, so blocked files that git does not ignore are copied into the repository's local object store. The `changes` tool can list their names and change counts from that snapshot, though not their contents.
