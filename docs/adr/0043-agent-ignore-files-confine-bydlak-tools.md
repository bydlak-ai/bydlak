# ADR-0043 — Agent-ignore files confine Bydlak's own tools

- Status: Proposed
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
