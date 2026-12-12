---
title: Code intelligence - Plan
type: feat
date: 2026-12-12
topic: code-intelligence
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# Code intelligence - Plan

## Goal Capsule

**Objective:** Bydlak finds the code a task needs faster and with fewer tokens than plain grep-and-read. It does this out of the box on macOS and Linux with nothing else to install. It also publishes reproducible reports that let anyone check whether that makes it cheaper, better at retrieval, or better at solving tasks than plain Bydlak and other harnesses.

**Means:** A local code-intelligence engine (structural, lexical and semantic search) embedded in the `bydlak` binary as a Rust child process (ADR-0042, KTD1–KTD7). It is exposed to the agent search-first, to developers in the UI and CLI, and to other harnesses over MCP. Evaluation tooling lives outside the shipped binary (KTD22).

**Product authority:**
- This contract records the scope agreed for code intelligence. It supersedes [the earlier requirements draft](../LOCAL_CODE_RAG_REQUIREMENTS.md).
- [ADR-0042](../adr/0042-code-intelligence-engine-child-process.md) records the process and packaging decision.
- [ADR-0043](../adr/0043-agent-ignore-files-confine-bydlak-tools.md) records the change to path confinement.
- None of these documents authorizes model spend beyond the per-run safety cap in R33.
- When documents disagree, R-IDs win on product behaviour, KTDs on mechanism, and ADRs on process and packaging.

**Open product blockers:** None.

**Execution profile:** Deep, five phases (see Sequencing). Each unit lands as its own commit on a feature branch, with CI green.

**Stop conditions:** Stop and ask the maintainer if any of these happens:
- A settled decision proves unworkable. Examples: the engine cannot be embedded or extracted on one of the four targets; macOS refuses to run an extracted engine.
- A grammar or model's licence turns out to be incompatible with MIT distribution.
- Any evaluation run would exceed its R33 safety cap.
- Before the first paid agent-level run (`benchmark/coding/PROTOCOL.md` spend gate).

**Who finishes:** The implementer lands U1–U16. Only the maintainer reviews the evaluation repo list, authorizes paid runs and decides from the reports (R35).

---

## Product Contract

### Summary

Bydlak indexes each workspace in the background and gives the agent a ranked code search that it uses before grep. Grep, read and find stay available for exact matches. When the agent explores with grep anyway, Bydlak adds the best search hits itself. Developers get the same search in the web UI and CLI, and other harnesses can use it over MCP through a `bydlak` command. A separate evaluation setup measures the result against plain Bydlak and against Claude Code, Codex, OpenCode and Pi.

Implementation work starts by pinning down today's grep and find behaviour with tests. The order is then:
1. Get the engine running end to end on all four targets.
2. Build the retrieval pipeline.
3. Add the agent tools and automatic help.
4. Add the human and external surfaces.
5. Build the evaluation and reports last.

**Product Contract preservation:** changed: R3, R5, R7, R13, R15, R17, R20, R22, R27, R33, AE1, F1. These are scope corrections the developer confirmed at plan time:
- partial results while indexing
- `.gitignore` is index-only
- the approval gate covers write, edit and undo at any depth and is denied when no one can approve
- per-repo off switch in user settings
- freshness after shell edits
- crash-loop stop
- de-duplication resets when the context is compacted
- MCP is served through a Bydlak command

The deferred Outstanding Questions are resolved in KTD8, KTD14, KTD15, KTD16, KTD20 and KTD21.

### Problem Frame

Bydlak has no known failure that this fixes; the goal is a selling point. Most harnesses stopped indexing code for operational reasons (cost, staleness, cloud privacy) rather than measured failure. Fast, private, local search that ships inside the binary is a gap others have left open.

Independent evidence says the realistic gain is efficiency: fewer tokens, turns and dollars. The gain shows up mostly on vague queries and large repos, with little proven effect on frontier models' solve rate. The same evidence says imprecise retrieval can make an agent worse. The feature therefore has to be precise, compact and willing to answer "nothing relevant". Its value has to be shown with numbers others can reproduce, not asserted.

### Actors

- A1. Developer: uses Bydlak, sees index status, searches code directly, decides what is excluded.
- A2. Bydlak agent: explores and edits code using the search tools, grep, read and find.
- A3. Other harness: Claude Code, Codex, OpenCode or Pi using Bydlak's search over MCP.
- A4. Maintainer/evaluator: runs the evaluation, reads the reports, decides the feature's future.

### Key Decisions

- **Embedded Rust engine as a child process.** Rationale and rejected alternatives are in ADR-0042. Governs R1, R3, R4. (session-settled: user-approved — chosen over in-process Go, WebAssembly via wazero, and cgo: tree-sitter is C, the build is CGO-free, and an engine crash must not end an agent turn)
- **macOS and Linux only.** Governs R1. (session-settled: user-directed — chosen over also targeting Windows: extracted helper binaries are a known antivirus problem there and current releases ship macOS and Linux only)
- **Model weights inside the binary.** Governs R2. (session-settled: user-directed — chosen over download on first use: keeps "nothing else to install" literally true; may be revisited)
- **English only.** Query and retrieval quality is tuned and evaluated for English queries only. (session-settled: user-directed — chosen over multilingual query support: not needed for the target users)
- **Full support for TypeScript, JavaScript, Python, Java, C++, C#, Go and Rust, plus config and infra files.** Go and Rust let Bydlak be developed with the feature on. Governs R9, R10, R11. (session-settled: user-directed — chosen over starting with Go and TypeScript only, and over leaving Go and Rust at plain-text level)
- **Search first, grep as fallback, with automatic help when the agent skips search.** Governs R19–R23. (session-settled: user-directed — chosen over dedicated tools alone, upgrading grep in place, and invisible help alone)
- **Index on by default.** Governs R5. (session-settled: user-approved — chosen over opt-in per repo and lazy indexing on first search: matches "works out of the box")
- **Auto-start only in git repositories, with a setting to index any folder.** Governs R5. (session-settled: user-directed — chosen over indexing every opened folder: opening a home directory would copy dotfiles and shell history into the cache)
- **Head-to-head in two model groups.** Governs R33. (session-settled: user-directed — chosen over one group per harness: Claude Code runs only Anthropic models and Codex only OpenAI, so Bydlak is the paired baseline in each group)
- **Partial results while indexing.** Governs R20. (session-settled: user-directed — chosen over refusing search until indexing finishes: large repos would get no value during the first minutes)
- **Index status, human search and MCP export in the first release.** Governs R25–R27. (session-settled: user-directed — chosen over agent tools only)
- **Honour other tools' ignore files as well as Bydlak's own; `.gitignore` is index-only.** Governs R13, R14, R15. (session-settled: user-directed — chosen over `.agentignore` plus `.bydlakignore` only, and over `.bydlakignore` only: repos already set up for other agents are protected from day one; `.gitignore` stays index-only so build output and dependencies remain readable)
- **Ignore-file edits need approval, denied when nobody can approve.** Governs R17. (session-settled: user-approved — chosen over gating only interactive sessions: scheduled work, missions and evaluation runs must never hang on an approval)
- **Other harnesses go through Bydlak, not straight to the engine.** Governs R27. (session-settled: user-approved — chosen over exposing the engine's own MCP server: ignore rules stay in one place)
- **Engine and evaluation in one plan, with no stand-in pilot.** Governs R28–R35. (session-settled: user-directed — chosen over separate brainstorms and over gating the engine build on a pilot that used Python Semble as a stand-in: first evidence comes from the real engine)
- **Benchmarks stay out of the shipped binary.** Governs R28. (session-settled: user-directed — chosen over a built-in benchmark mode)
- **Reports, not pass/fail thresholds.** Governs R35. (session-settled: user-directed — chosen over pre-registered thresholds and an automatic kill rule: the maintainer decides after reading the numbers)
- **CORE-Bench used fully, results published.** Governs R30, R34. (session-settled: user-directed — chosen over internal-only use: Bydlak is open source and invites challenges to its numbers)
- **Semble v0.9.1 is the reference design and the retrieval baseline.** Its pipeline is MIT-licensed: structure-aware chunks, static dense embeddings, learned-sparse or BM25 lexical scoring, rank fusion and code-aware reranking rules. Most of its measured quality comes from the reranking rules. Governs R29.

### Requirements

**Engine and packaging**

- R1. The engine ships inside the `bydlak` release binary for linux/amd64, linux/arm64, darwin/amd64 and darwin/arm64; users install nothing else.
- R2. Indexing, embedding and search make no network calls; model weights ship in the binary.
- R3. When the engine is unavailable, not ready or has crashed, agent turns continue with grep, read and find, and Bydlak restarts the engine; after repeated crashes it stops retrying and reports the failed state.
- R4. The engine never outlives the Bydlak process that started it.

**Indexing and freshness**

- R5. Bydlak indexes a workspace in the background when it opens it, starting automatically only inside a git repository and indexing from its root. A global setting turns indexing off, or on for folders outside git repositories too. A per-folder setting turns it off or on for one folder. All of these settings are stored in the user's Bydlak settings, not in the repo.
- R6. Index state (indexing with progress, ready, degraded, off, failed) is available to the agent tools, the UI and the CLI.
- R7. Edits made through Bydlak's own tools, including its shell tool, are reflected in the next search. Edits made outside Bydlak (editor, git checkout in another terminal) are reflected after a bounded re-check delay.
- R8. The index lives outside the repo in the user cache directory, is reused across restarts, and can be purged for one workspace or all.

**Languages and content**

- R9. Full support (file outline, symbol lookup, structure-aware chunks) covers TypeScript/TSX, JavaScript/JSX, Python, Java, C++, C#, Go and Rust.
- R10. Config and infra files are chunked by their own structure and labelled by key path or block name: JSON, YAML (including CI workflows), TOML, HTML, CSS, Dockerfile, Terraform/HCL, Markdown, protobuf, GraphQL, Makefile and CMake.
- R11. Every other text file, including PHP, C, Ruby, Kotlin, Swift, shell and SQL, is searchable as plain text.
- R12. Lockfiles, minified and generated files, vendored dependencies, binaries, Terraform state and files over a size limit are not indexed.

**Ignore files and privacy**

- R13. Bydlak reads the agent-ignore files `.agentignore`, `.bydlakignore`, `.cursorignore`, `.geminiignore`, `.codeiumignore`, `.aiignore` and `.sembleignore` when present, all in gitignore syntax and nestable.
- R14. A path matched by any agent-ignore file in R13 is not indexed and cannot be read, searched, listed or written through Bydlak's own tools, which report it as excluded.
- R15. `.gitignore` and a separate index-only exclusion keep paths out of the index and search results without blocking direct reads.
- R16. Common secret files (`.env*`, private keys, credential files, `*.tfvars`, Terraform state) are excluded from the index by default, and chunks that look like secrets are not indexed.
- R17. The agent cannot create, change, delete or restore an agent-ignore or index-only file at any folder depth through Bydlak's write, edit or undo without the developer's explicit approval. When no developer can answer, the change is denied.
- R18. User-facing docs state that ignore files do not confine shell commands.

**Agent tools and search-first behaviour**

- R19. The agent gets `search_code`, `outline` and `find_symbol`; `grep`, `read` and `find` keep their current behaviour apart from R14 and R22.
- R20. `search_code` returns ranked file and line ranges with compact snippets within a caller-set token budget, and says explicitly when nothing matches confidently. While indexing runs, it returns results from the indexed part and says how much is covered.
- R21. The agent's instructions present `search_code` as the first step for exploring code and grep/find for exact matches, and ask for likely identifiers in queries.
- R22. When the agent explores with grep or find without having searched for that intent, Bydlak appends the top search hits to the tool result. This happens only for exploratory calls, and never repeats hits that are still in the agent's context.
- R23. Automatic help can be turned off independently, and each attachment is visible in the transcript and counted in token metrics.
- R24. Search results and attachments are marked as repository data, not instructions.

**Developer and external surfaces**

- R25. The web UI shows index status (state, files and chunks, languages, last refresh), and the transcript shows each search and attachment with why each hit was returned.
- R26. Developers can search from the web UI and a `bydlak search` command with the same ranking the agent gets.
- R27. A `bydlak` command serves the search tools over MCP to other harnesses, applying the same ignore rules as Bydlak's own tools.

**Evaluation**

- R28. Evaluation tooling lives in the repository outside the shipped binary, and agent-level runs use a published release binary.
- R29. Evaluation produces four reports:
  - **Engine performance:** cold and incremental index time, query p50/p95, memory, binary growth.
  - **Retrieval quality:** nDCG@10, Recall@k, file recall, recall under 2k/4k/8k-token budgets and abstention, against Python Semble, ColGREP and ripgrep.
  - **Agent-in-loop:** tokens, turns, time and cost per accepted task, solve rate, search-tool usage share, automatic-help triggers.
  - **Head-to-head:** against Claude Code, Codex, OpenCode and Pi.
- R30. Retrieval datasets include Semble's benchmark, Agent Retrieval Bench, SWE-Explore, CORE-Bench, and a set mined from the git history of the pinned repos, with C#, config and Bydlak slices.
- R31. Agent-in-loop arms are engine off, tools only, and tools plus automatic help; head-to-head adds each other harness with and without Bydlak's engine over MCP.
- R32. Dev and held-out splits are fixed before any tuning, tuning uses dev only, and held-out results are reported separately with paired confidence intervals.
- R33. Head-to-head runs in two model groups, because harnesses are tied to providers. The Anthropic group is Bydlak, Claude Code, OpenCode and Pi, and the OpenAI group is Bydlak, Codex, OpenCode and Pi. Within a group, all arms use the same pinned model version, provider (directly), reasoning effort and limits, and Bydlak is the paired baseline. Tokens and cost are metered outside the harness, and each run has a safety spend cap.
- R34. Every published report can be reproduced by outsiders from published configs, pinned versions, task lists, splits, raw trajectories, grader output and one documented command per report.
- R35. Reports present numbers and intervals without pass/fail verdicts; the maintainer decides the feature's future from them.

### Key Flows

- F1. Opening a workspace
  - **Trigger:** A1 starts Bydlak in a repo with indexing on.
  - **Steps:**
    1. The engine starts.
    2. Indexing runs in the background with visible progress.
    3. The agent's search tools return partial results labelled with coverage, and grep, read and find work as usual.
    4. Status turns ready when indexing finishes.
  - **Covers:** R3, R5, R6, R20, R25
- F2. Agent exploring a task
  - **Trigger:** A2 needs to find where something is handled.
  - **Steps:**
    1. A2 calls `search_code` with a description and likely identifiers.
    2. It gets ranked ranges within budget.
    3. It uses `outline` or `read` on the chosen ranges.
    4. If A2 greps instead and the grep is exploratory, the grep result arrives with search hits attached.
  - **Covers:** R19–R22
- F3. Agent editing, then searching again
  - **Trigger:** A2 edits a file through Bydlak's tools, including the shell tool.
  - **Steps:** The change reaches the engine before A2's next search, and results reflect the new content and line numbers.
  - **Covers:** R7
- F4. Another harness using the engine
  - **Trigger:** A3 is configured to launch Bydlak's MCP search command in a repo.
  - **Steps:** A3 lists and calls the search tools, and ignore rules apply as in Bydlak.
  - **Covers:** R14, R27
- F5. Evaluation run
  - **Trigger:** A4 runs one report's documented command against a release binary.
  - **Steps:**
    1. Pinned tasks and splits load.
    2. The arms run with identical model settings and metering.
    3. Raw outputs and the report are written for publication.
  - **Covers:** R28–R34

### Acceptance Examples

- AE1. **Covers R3, R6, R20.** Given indexing is 40% done, when the agent calls `search_code`, it gets hits from the indexed part under a header saying indexing is at 40% and results may be incomplete. Grep, read and find still work.
- AE2. **Covers R22.** Given the agent has not searched, when it greps an exact identifier like `parseConfig` and gets a handful of matches, nothing is attached.
- AE3. **Covers R22.** Given the agent has not searched, when a grep returns no matches, or more than the result limit, the top search hits are attached, excluding any still in the agent's context.
- AE4. **Covers R14.** Given `secrets/` is listed in `.cursorignore`, when the agent reads `secrets/prod.json`, the read is refused as excluded and the file never appears in search results.
- AE5. **Covers R17.** When the agent tries to edit `.bydlakignore`, the edit waits for the developer's approval and is not applied without it.
- AE6. **Covers R3.** Given the engine crashes mid-turn, the turn completes using grep, read and find, and search is available again after restart.
- AE7. **Covers R7.** Given the agent inserted lines above a function, a following search returns that function at its new line numbers.
- AE8. **Covers R15.** Given `dist/` is in `.gitignore`, when the agent reads `dist/app.js`, the read succeeds, and `dist/` never appears in search results.
- AE9. **Covers R17.** Given a scheduled run with no developer attached, when the agent tries to write `sub/.agentignore`, the write is denied immediately with a message saying a developer must approve it, and the turn continues.

### Success Criteria

- All four reports in R29 exist for a release build, reproducible from their documented commands.
- Bydlak is developed day to day with indexing on, since Go, TypeScript and Rust have full support.

### Scope Boundaries

**Deferred for later**

- Full support for PHP, C, Ruby, Kotlin, Swift, shell and SQL beyond plain-text search.
- Handing the agent relevant code at the start of a task before it asks. This is a candidate evaluation arm once the core reports exist.
- Downloading model weights on demand instead of embedding them.

**Outside this work**

- Windows.
- Non-English queries.
- Neural rerankers, late-interaction retrieval, code graphs, LSP or SCIP integration, and approximate nearest-neighbour indexes.
- Treating ignore files as a security boundary for shell commands.
- Non-commercially licensed models inside the product.

**Deferred to Follow-Up Work**

- The YAML config of ADR-0006 (still Proposed). Settings for this feature go in the existing JSON settings store.
- A general result-middleware or event-bus layer. Automatic help is one decorator (KTD14).
- A file watcher. Freshness uses Bydlak's own change signals plus timed re-checks (KTD15).
- A built-in per-turn tool-call counter in the product. Evaluation derives counts from exported trajectories (KTD23).

### Dependencies / Assumptions

- The maintainer reviews the evaluation repo list (candidates in the Planning Contract's Assumptions) before any runs.
- OpenAI and Anthropic credits cover agent-level runs; spend is reported after each evaluation phase.
- ColGREP and Python Semble are runnable locally as retrieval baselines.
- Measured on an M1 Max: embedding 100k chunks takes about 0.2 s, exact search over 100k vectors about 1–2 ms, and parsing about 12–16 MB/s per core, so whole-repo indexing in seconds is realistic.

### Outstanding Questions

**Deferred to Implementation**

- Default lexical scorer (Shimmer or BM25) and chunk size. U9 ships both scorers. The dev-split retrieval report in U15 shows the numbers, and the maintainer picks the default.

### Sources / Research

- Semble v0.9.1 pipeline and ablations: https://github.com/MinishLab/semble (benchmarks in `benchmarks/README.md`; reranking in `ranking/boosting.py` and `ranking/penalties.py`)
- Models: https://huggingface.co/minishlab/blink-code-16M, https://huggingface.co/minishlab/shimmer, Rust inference https://github.com/MinishLab/model2vec-rs (0.6.1, MIT; builds pure-Rust with default features off, `local-only`, and the tokenizers `fancy-regex` backend)
- Retrieval benchmarks: Agent Retrieval Bench https://github.com/eyuansu62/agent-retrieval-bench, SWE-Explore https://arxiv.org/abs/2606.07297, CORE-Bench https://aclanthology.org/2026.emnlp-main.1604/, ContextBench https://arxiv.org/abs/2602.05892
- Evidence on retrieval in agent loops: Embeddings vs. Grep https://arxiv.org/abs/2611.20455, CodeGrep https://arxiv.org/abs/2608.05886, Cursor semantic search https://cursor.com/blog/semsearch
- Structural chunking: cAST https://aclanthology.org/2025.findings-emnlp.430/
- Harness evaluation: Harbor https://github.com/harbor-framework/harbor (Apache-2.0, installed-agent adapters, ATIF trajectories), HF Harness Leaderboard https://huggingface.co/spaces/harness-hub/harness-leaderboard
- Ignore-file landscape: https://github.com/garogarabed12/agentignore, https://github.com/openai/codex/issues/2847
- Existing Bydlak context: `docs/plans/bydlak-coding-quality.md`, `benchmark/coding/PROTOCOL.md`, `internal/mcp`, `internal/core/project.go` (injected context renders after the conversation)

---

## Planning Contract

### Key Technical Decisions

**Engine, packaging and lifecycle**

- KTD1. **Engine lives in a new `engine/` Cargo workspace.** It contains one shipped crate, the `bydlak-engine` binary, and dev-only crates for benchmarks. Release builds compile only the shipped crate. Instantiates ADR-0042 for R1–R4.
- KTD2. **Engine blobs are built, not committed, and embedded behind a `codeintel` build tag.** The default build compiles a stub that reports the `off` state with reason "built without engine". That keeps `go build ./...`, `go vet`, lint and `go install @main` working without Rust. Release builds and `make install` (when `cargo` is on PATH) build the host or target engine into a gitignored directory, then build with the tag. A release fails if any target's blob is missing. Governs R1. (session-settled: user-approved — chosen over committing about 80 MB of engine binaries to git: keeps the repo small and contributors without Rust unblocked)
- KTD3. **Weights go inside the engine binary, and the blob is zstd-compressed.** The Rust build includes the blink-code-16M int8 weights, the tokenizer and Shimmer as bytes, so one artifact per platform carries everything and versions cannot drift. Go decompresses the blob with `github.com/klauspost/compress/zstd`, which is pure Go and BSD-3-Clause. This is the first zstd dependency in `go.mod`. Governs R1, R2.
- KTD4. **Extraction is content-addressed in the user cache.**
  - The path is `os.UserCacheDir()/bydlak/engine/<engine-version>-<sha8>/bydlak-engine`.
  - The engine is written with `os.CreateTemp` in the same directory, then chmod, then renamed. The fixed `.building` name used in `cmd/bydlak/voice.go` is not used here, because two processes extracting at once would collide on it.
  - The hash is verified before each start, and a file that has already run is never overwritten.
  - `BYDLAK_ENGINE_DIR` overrides the location.
  - On macOS, U3 confirms that the Rust linker's ad-hoc signature is enough. It runs `codesign -s -` as `voice.go` does only if that check fails.
- KTD5. **A supervisor owns each workspace's engine, shared across sessions in one Bydlak process.**
  - **Sharing:** modelled on `browser.Shared` in `internal/browser/browser.go`. Top-level sessions, delegated children and scheduler wakes reuse the same engine.
  - **Process control:** the engine starts with `Setpgid`, as `codingspec/job.go` does. Its stderr goes to a bounded ring buffer that is logged through slog.
  - **Restarts:** after a crash, Bydlak restarts it with backoff from 1 s up to 30 s. Five crashes within five minutes set the state to `failed`, which stays until the developer restarts it from the UI index panel or restarts Bydlak. Governs R3.
  - **Exit:** the engine exits on stdin EOF. That is the only guarantee covering the exec-in-place upgrade restart in `internal/engine/restart.go`, which skips `Host.Cleanup`. Governs R4.
- KTD6. **One index writer per workspace, without talking between processes.** The first engine process to take an flock on `<cache>/bydlak/index/<root-sha16>/writer.lock` writes the disk cache. The engine takes the lock itself, so it is held exactly as long as the writing engine lives. That holds even across Bydlak's exec-in-place restart, which closes Go's file descriptors. Every other process for that workspace runs its own engine in read-only cache mode: a second web host, `bydlak search`, or `bydlak mcp` started by another harness. In that mode the engine loads the cache, revalidates it and keeps changes in memory only. This follows the primary/secondary split in `cmd/bydlak/web.go`.
- KTD7. **The engine speaks MCP with Bydlak-specific lifecycle methods.**
  - Tools: `search_code`, `outline`, `find_symbol`, the same names the agent and `bydlak mcp` use.
  - Methods: `bydlak/hello` (protocol version and capabilities), `bydlak/status`, `bydlak/changed` (paths, or a rescan hint), `bydlak/shutdown`.
  - A protocol version mismatch refuses the engine and sets the state to `failed`.
  - The Go side reuses `internal/mcp`'s client over the supervisor's own pipes. U4 extends the client if it can only be built through `mcp.Connect`.

**Ignore policy and approval**

- KTD8. **The Go ignore policy is the authority, and the engine mirrors it at index time.**
  - **File classes:** the agent-ignore files of R13 block access (R14). `.gitignore`, `.bydlakindexignore` and `.cursorindexingignore` are index-only (R15). `.bydlakindexignore` is the new index-only file.
  - **Engine side:** the engine walks with ripgrep's `ignore` crate (MIT/Unlicense), given the same file names.
  - **Drift check:** a shared fixture tree at `testdata/ignore-conformance/` with its expected classifications runs in both the Go and the Rust test suites, so the two implementations cannot drift silently.
  - **Results:** Go re-filters every engine result before the agent, UI, CLI or MCP sees it.
  - Resolves the deferred R15 syntax question.
- KTD9. **Agent-ignore enforcement sits at path resolution in Bydlak's tools.**
  - **Check:** one policy check runs on the canonical `tool.ResourceKey` path, so absolute paths, `../` and symlinks cannot escape it. It is called by `read`, `ls`, `write`, `edit`, `show`, `grep`, `find` and `undo`, and by `browser` navigation to `file://` URLs.
  - **Listing and grep:** listings and walks skip excluded entries silently. Ripgrep output is post-filtered, because rg cannot load nested custom ignore files.
  - **Paths outside the workspace:** the agent-ignore files apply from the path up to its nearest git root.
  - **Record:** this reverses the documented "deliberately no confinement" rule in `internal/tool/path.go` for agent-ignored paths only. ADR-0043 records the reversal.
  - Governs R14. (session-settled: user-approved — chosen over excluding agent-ignored paths from search only: the developer asked for files "not indexed/searched/used by the agent")
- KTD10. **The ignore-file approval gate is an always-on approval policy.**
  - **Trigger:** the policy fires for `write` and `edit` when the target's basename, at any depth, is an agent-ignore or index-only file name. It fires for `undo` with an `apply` token when the checkpointer reports that the token's plan touches such a file, because undo's arguments name no target file. It combines with the optional `pi.CodingApprovalPolicy` in the engine options.
  - **Kernel change:** `ports.ApprovalPolicy` gains a context-aware decision (allow, ask, or deny with a reason). The gate in `internal/engine/dispatch.go` records a denied tool result without emitting an approval request. Today's `Requires` returns only "required or not", so it cannot deny without waiting.
  - **Who can approve:** decided per session from its origin, carried in the call context, because one top engine serves web turns and scheduler wakes alike.
    - Web, TUI and the `-serve` control seam can answer.
    - The one-shot door can answer only with a TTY.
    - These cannot answer: scheduler wakes (`core.OriginScheduler`), missions, delegated children, `bydlak mcp` and evaluation runs.
    - An origin that declares nothing defaults to "cannot answer".
  - **No human:** the gate denies at once with a message telling the agent to ask the developer.
  - Governs R17. (session-settled: user-approved — chosen over gating interactive sessions only)

**Agent tools and automatic help**

- KTD11. **The search tools register as subsystem tools.** They follow the `plan.RegisterTool` and `plan.PromptInfo` pattern in `internal/plan/tool.go`: schema reflected at runtime, no codegen. They are wired through the `extras` registry in `pi.Options.buildForRoot`, so delegated children get them. They are also added to the read-only inspect runtime, which updates `internal/tool/coding/inspect_test.go`. Governs R19.
- KTD12. **The tool set is fixed when the Bydlak process assembles its host.** `buildForRoot` runs once in `pi.NewEngine`, and that engine serves every session in the process. Delegated children inherit the host's decision.
  - **Indexing on:** the three tools and their guidance are present for the life of the process. Engine state is reported in each result, never by adding or removing tools, which keeps prompt bytes and the prompt cache stable.
  - **Indexing off at assembly:** the tools and guidance are absent. A change to the global or per-repo switch takes effect at the next Bydlak start.
  - **Auto-assist switch:** read on every call, so it applies live.
  - Governs R6, R21.
- KTD13. **Result shape.**
  - **Header:** state, coverage percentage while indexing, and a stale marker when a re-check is pending.
  - **Hits:** ranked `path:start-end`, a short reason tag (symbol, path, lexical, semantic) and a trimmed snippet, inside a repository-data fence (R24).
  - **Budget:** defaults to 2,000 tokens, capped at 8,000, measured with `core.EstimateTokens`.
  - **Abstention:** the engine abstains when the top hit's raw dense cosine similarity and its raw lexical score are both below per-signal floors. The floors are calibrated on the parity corpus and re-checked on the U15 dev split. The fused RRF score is used only for ordering, because it reflects rank, not absolute relevance. The engine reports "no confident match", worded differently from not ready, off and excluded.
  - **Fence safety:** snippet text is escaped so the fence's closing marker cannot occur inside it, and file content cannot end the data region early.
  - **UI detail:** the full "why this hit" breakdown goes in `Result.Details`, which the UI reads and the model never sees.
  - Governs R20, R24, R25.
- KTD14. **Automatic help is a `ports.ToolRuntime` decorator around grep and find.**
  - **Placement:** it wraps the registry in `buildForRoot`, in the style of `tool.Filter` and `tool.Multi`, and forwards `Access` so parallel scheduling still works.
  - **Exploratory call:** the result is empty or truncated, and no `search_code` call in the last three turns shares a word with the pattern.
  - **Query:** the grep pattern with regex syntax stripped.
  - **Attachment:**
    - Up to three hits and at most 600 tokens.
    - A visible header naming it as automatic.
    - A marker in `Details` so the transcript and the exported trajectory can count it.
  - **De-duplication:**
    - The shown set is kept per session, because a delegated child starts with its own context.
    - It is cleared when that session's compression event (`core.EventCompressed`) is recorded, observed by session ID.
  - **Off switch:** a separate setting turns it off.
  - Resolves the deferred R22 signals question. Governs R22, R23.
- KTD15. **Freshness comes from Bydlak's own change signals plus timed re-checks.**
  - **Own edits:** after `write`, `edit` and `undo`, Bydlak sends `bydlak/changed` with the paths. After every `bash` call it sends a rescan hint, and the engine runs an mtime and size scan before answering the next query.
  - **Outside edits:** a background scan runs every 30 s while the workspace is open, which bounds R7's re-check delay at 30 s.
  - **Query-time re-check:** each query also re-checks files older than a 2 s cooldown.
  - No file watcher.
  - Resolves the deferred R7 delay question.
- KTD16. **Cache layout and eviction.**
  - **Location:** one directory per workspace, keyed by the sha256 of the root, under `os.UserCacheDir()/bydlak/index/`.
  - **Format:** a versioned binary file written by the engine, holding chunk records and embeddings keyed by content hash, plus a manifest that carries a checksum.
  - **Crash safety:** the engine writes to a temp file and renames it into place. A cache that fails its checksum or fails to load is discarded and rebuilt, the same as a format-version bump, never a crash.
  - **Eviction safety:** eviction skips any workspace whose writer lock is held.
  - **Eviction:** the least recently opened workspaces are evicted when the total exceeds 2 GB. A workspace unopened for 30 days is evicted too.
  - **Purge:** `bydlak index purge [--all]` deletes one workspace's index or all of them.
  - Resolves the deferred R8 question.

**Retrieval pipeline**

- KTD17. **The retrieval pipeline is a port of Semble v0.9.1, checked against Python Semble.**
  - **Chunks:** about 750 characters to start. The U15 dev-split comparison may change this.
  - **Dense search:** blink-code-16M int8 through `model2vec-rs`, exact cosine in memory.
  - **Lexical search:** BM25 and Shimmer both behind a switch. BM25 is the default until the dev-split report.
  - **Fusion:** RRF with alpha 0.3 for symbol-like queries and 0.5 otherwise.
  - **Reranking:** Semble's boosting and penalty rules, ported.
  - **Parity check:** Python Semble runs on a pinned fixture corpus with a fixed query set. The test compares top-10 overlap and nDCG with Semble's.
  - Governs R9–R11, R29.
- KTD18. **Grammars are individual official crates, pinned and licence-checked.**
  - **Code languages:** TypeScript/TSX, JavaScript, Python, Java, C++, C#, Go and Rust. Each uses its tags query for outline and symbols.
  - **Config formats:** JSON, YAML, TOML, HTML, CSS, HCL, Markdown and Dockerfile get structural chunkers, labelled by key path or block.
  - **Fallback:** a format without a maintained MIT/Apache grammar, likely proto, GraphQL, Makefile or CMake, gets a small rule-based block splitter instead.
  - **Not used:** `tree-sitter-language-pack`, which by default downloads grammars at runtime.
  - Governs R9, R10.
- KTD19. **Secret and generated-file filtering happens in the engine at index time.**
  - **By path:** the defaults of R12 and R16.
  - **By chunk:** a chunk is skipped when it contains any of these. Skipped chunks are counted in status.
    - A known key prefix: `AKIA`, `ghp_`, `sk-`, or a PEM private-key header.
    - A token of 20 or more hex characters with Shannon entropy above 3.0.
    - A token of 20 or more base64 or base62 characters with entropy above 4.0.
    - Thresholds differ by character set because hex can never exceed 4.0 bits.
  - **By size:** minified-file detection uses average line length, and files over 1 MB are skipped.
  - Governs R12, R16.

**Surfaces**

- KTD20. **The UI pulls index status rather than having it pushed.**
  - **Endpoints:** a new `GET /api/index`, `GET /api/index/search` and `POST /api/index/restart` (resets the crash counter and starts the engine), registered in `internal/gateway/gateway.go` behind nil-func gating like `FindJob`. Status is polled every 2 s while indexing and refreshed on window focus otherwise. No new WebSocket frame type is added, because there is no host-wide push channel today.
  - **Where it shows:** a status chip in the `WorkspaceShell` footer opens a panel with details and the search box.
  - **Transcript:** `ChatView` gets `ToolItem` and `summary()` cases for the new tools and for attachments.
  - Resolves the deferred UI layout question.
- KTD21. **CLI commands.**
  - `bydlak search <query> [--json] [--budget N] [--path P]`.
  - `bydlak index status|purge [--all]|on|off`, where `on` and `off` set the per-repo value in user settings. A host's engine is restarted from the UI, since the CLI runs in a separate process (KTD6).
  - `bydlak mcp`, which serves `search_code`, `outline` and `find_symbol` through the existing `mcp.Serve` over a search-only runtime. It is named `mcp` because `-serve` already means the control seam.
  - Adding `search` changes `bydlak search foo` from running an agent prompt to running a search, so the changelog notes it.
  - Resolves the deferred MCP command question. Governs R26, R27.

**Evaluation**

- KTD22. **Evaluation layout follows `benchmark/coding`.**
  - **Python tooling** lives in `benchmark/codeintel/`, with argparse CLIs, JSON outputs and a `selftest.py` per component run in CI. It covers dataset loaders, the git-history miner, splits, baselines, the Harbor adapter, the metering proxy and report generators.
  - **Rust tooling:** `engine/crates/bench` covers engine performance, and it emits ranked results as JSON. All retrieval metrics are computed by the one Python scorer, so the engine and the baselines are scored by identical code.
  - **Splits:** committed as JSON with a content hash, created before any tuning (R32).
  - **Reports:** Markdown plus raw JSON under `benchmark/codeintel/reports/<release>/`. Raw trajectories are too large for git and are published as release assets.
  - Governs R28–R35.
- KTD23. **Tool usage and automatic-help counts come from exported trajectories.** The agent-in-loop report counts tool calls, `search_code` share and attachments from `bydlak export` JSONL, using the attachment marker of KTD14. No counter is added to the product.
- KTD24. **Tokens and cost are metered by a local proxy in front of the provider API.** Every harness is pointed at a local HTTP proxy that forwards to OpenAI or Anthropic. The proxy records usage from each response and enforces the per-run spend cap by refusing further requests.
  - **Binding:** it binds only to loopback or the container bridge interface and requires a per-run bearer token.
  - **Keys:** real provider keys live only in the proxy, and harnesses get placeholder keys.
  - **Publishing:** before publication, raw trajectories and grader output are scanned for provider-key prefixes and the run token, and a hit blocks the publish.
  - Governs R33.
- KTD25. **Licence notices are generated and shipped with each release.** `cargo about` generates the engine's notices for its crates and grammars. Model notices are added by hand. `THIRD_PARTY_NOTICES.md` goes into every release tarball, which closes the gap flagged in `docs/distribution-audit.md` for this feature's dependencies.

### High-Level Technical Design

Components and data flow:

```mermaid
flowchart TB
  subgraph bydlak[bydlak process]
    tools[Agent tools: search_code, outline, find_symbol]
    assist[Auto-assist decorator around grep and find]
    policy[Ignore policy and approval gate]
    sup[Engine supervisor per workspace]
    ui[Gateway: /api/index, search panel]
    cli[CLI: search, index, mcp]
  end
  subgraph engine[bydlak-engine child process]
    walk[Walker with ignore rules]
    chunk[Tree-sitter and config chunkers]
    embed[Static embeddings and lexical index]
    rank[Fusion and reranking]
  end
  cache[(User cache: engine binary, index files)]
  tools --> policy
  assist --> policy
  ui --> policy
  cli --> policy
  policy --> sup
  sup -- MCP over stdio --> rank
  walk --> chunk --> embed --> rank
  sup --> cache
  embed --> cache
```

Engine state, as reported to tools, UI and CLI:

```mermaid
stateDiagram-v2
  [*] --> off: indexing disabled or built without engine
  [*] --> starting
  starting --> indexing: hello ok
  starting --> failed: version mismatch
  indexing --> ready: walk complete
  ready --> indexing: rescan with many changes
  indexing --> degraded: crash, restarting
  ready --> degraded: crash, restarting
  degraded --> starting: backoff elapsed
  degraded --> failed: 5 crashes in 5 minutes
  failed --> starting: restart from UI or Bydlak restart
```

A grep call with automatic help:

```mermaid
sequenceDiagram
  participant A as Agent
  participant D as Auto-assist decorator
  participant G as grep tool
  participant P as Ignore policy
  participant E as Engine
  A->>D: grep(pattern)
  D->>G: dispatch
  G->>P: filter matches
  P-->>D: result
  alt exploratory and assist on
    D->>E: search(query from pattern)
    E-->>D: ranked hits
    D->>P: filter hits, drop already shown
    D-->>A: grep result plus attached hits (marked automatic)
  else exact match
    D-->>A: grep result unchanged
  end
```

Path policy decision for a tool call:

```mermaid
flowchart TB
  start[Tool call with a path] --> canon[Resolve to canonical path]
  canon --> agentIgnored{Matched by an agent-ignore file?}
  agentIgnored -- yes --> refuse[Refuse as excluded]
  agentIgnored -- no --> isWrite{write, edit or undo?}
  isWrite -- no --> allow[Run tool]
  isWrite -- yes --> ignoreFile{Target is an ignore-file name?}
  ignoreFile -- no --> allow
  ignoreFile -- yes --> human{Can a developer answer?}
  human -- yes --> ask[Wait for approval]
  human -- no --> deny[Deny with ask-the-developer message]
```

### Output Structure

```text
engine/
  Cargo.toml                      workspace
  crates/engine/                  bydlak-engine binary (shipped)
  crates/bench/                   dev-only performance and retrieval runner
internal/codeintel/
  blob_codeintel.go               embedded blob (build tag codeintel)
  blob_stub.go                    stub (default build)
  extract.go  supervisor.go  policy.go  tools.go  assist.go
testdata/ignore-conformance/      shared Go and Rust ignore fixture
benchmark/codeintel/
  datasets/  mine/  splits/  baselines/  harbor/  proxy/  reports/
docs/adr/0043-agent-ignore-files-confine-bydlak-tools.md
```

### Assumptions

These are candidate evaluation repos for the maintainer to review before any runs. Each is large, public and pinned to a commit:
- TypeScript/TSX: `excalidraw/excalidraw` and `calcom/cal.com`
- Python: `django/django`
- Java: `apache/kafka`
- C++: `grpc/grpc`
- C#: `dotnet/aspnetcore`
- Go: `kubernetes/kubernetes` and this repo
- Rust: `rust-lang/rust-analyzer`
- Config-heavy: `hashicorp/terraform-provider-aws` (HCL and YAML)

The splits are drawn per repo: 70% dev and 30% held out. Two whole repos are also held out to measure generalization.

### Sequencing

```mermaid
flowchart TB
  U1 --> U6
  U2 --> U3 --> U4
  U4 --> U9
  U5 --> U6 --> U7
  U5 --> U8 --> U9
  U9 --> U10 --> U11
  U7 --> U10
  U10 --> U12
  U10 --> U13
  U12 --> U14
  U13 --> U14
  U9 --> U15
  U11 --> U16
  U12 --> U16
  U15 --> U16
```

The work runs in five phases:
1. U1–U4, which meets ADR-0042's acceptance condition.
2. U5–U9.
3. U10–U11.
4. U12–U14.
5. U15–U16.

U15's engine and retrieval reports can start as soon as U9 lands. Agent-level runs in U16 wait for a published release that contains U10–U13.

### System-Wide Impact

- **Path confinement:** agent-ignored paths become unreachable to every Bydlak tool, including tools in delegated children and tools served over MCP. That is a principle change, recorded in ADR-0043.
- **Approval:** ignore-file edits now pass through approval in every door. Unattended runs get immediate denials instead of hangs.
- **Prompt:** with indexing on, every session gains three tool definitions and guidance, and the grep and find snippets change. The system prompt bytes change once, then stay stable within a session.
- **Binary and CI:** release binaries grow by about 18 MB compressed. CI gains a Rust job and a cross-compile matrix.
- **Resources:** each open workspace runs one engine, about 100–300 MB of memory on large repos. The cache can grow to 2 GB before eviction.

### Risks & Dependencies

| Risk | Mitigation |
|---|---|
| Go and Rust ignore matching drift apart | Shared conformance fixture (KTD8). Go re-filters every result. |
| Automatic help makes the agent worse (imprecise retrieval) | Abstention floor (KTD13), strict trigger (KTD14), separate off switch. A dedicated arm in R31 measures it. |
| A grammar crate goes unmaintained or changes licence | Pinned versions, rule-based fallback (KTD18), licence check in U8 |
| macOS refuses an extracted unsigned engine | Ad-hoc signature verified in U3, with a `codesign -s -` fallback. A stop condition if both fail. |
| Rust cross-compilation for darwin from Linux CI | Build darwin targets on macOS runners, Linux targets on Linux runners (U3). |
| Ripgrep post-filtering slows grep on huge repos | Filtering applies only when agent-ignore files exist. U1 timing baseline. |
| Evaluation spend overruns | Proxy-enforced cap (KTD24), the PROTOCOL.md spend gate, reports after each phase |
| CORE-Bench's 32 GB download and its CC-BY-NC-SA licence | Fetched by script, never committed. Its terms are cited in the report. |

---

## Implementation Units

| U-ID | Title | Key files | Depends on |
|---|---|---|---|
| U1 | Characterization tests for grep, find, walker, ignore | `internal/tool/codingspec/*_test.go` | none |
| U2 | Engine skeleton and protocol | `engine/` | none |
| U3 | Build, embed, extract and release pipeline | `internal/codeintel/blob_*.go`, `extract.go`, workflows, `Makefile` | U2 |
| U4 | Engine supervisor and index lock | `internal/codeintel/supervisor.go`, `internal/piwire/wire.go` | U3 |
| U5 | Ignore policy and conformance fixture | `internal/codeintel/policy.go`, `testdata/ignore-conformance/` | none |
| U6 | Agent-ignore enforcement in Bydlak tools, ADR-0043 | `internal/tool/path.go`, `codingspec/*.go` | U1, U5 |
| U7 | Ignore-file approval gate | `internal/ports/ports.go`, `internal/engine/dispatch.go`, `internal/agent/pi/` | U6 |
| U8 | Walking, chunking, languages and filters | `engine/crates/engine/src/{walk,chunk,lang,filter}` | U2, U5 |
| U9 | Embeddings, lexical, fusion, reranking, cache, freshness | `engine/crates/engine/src/{embed,lexical,rank,cache}` | U4, U8 |
| U10 | Agent search tools and prompt guidance | `internal/codeintel/tools.go`, `internal/agent/pi/agent.go` | U7, U9 |
| U11 | Automatic help for grep and find | `internal/codeintel/assist.go` | U10 |
| U12 | CLI: search, index, mcp | `cmd/bydlak/codeintel.go`, `cli.go` | U10 |
| U13 | Web UI: status, search panel, transcript | `internal/gateway`, `web/src` | U10 |
| U14 | User docs, ADR updates, notices | `docs/`, `README.md`, `THIRD_PARTY_NOTICES.md` | U12, U13 |
| U15 | Engine and retrieval evaluation | `engine/crates/bench`, `benchmark/codeintel/` | U9 |
| U16 | Agent-in-loop and head-to-head evaluation | `benchmark/codeintel/{harbor,proxy,reports}` | U11, U12, U15 |

### U1. Characterization tests for grep, find, walker, ignore

**Goal:** Pin today's behaviour of grep (rg and native paths), find, `walkTree` and `ignoreMatcher` before U6 and U11 change them.

**Requirements:** R19 (grep and find keep current behaviour)

**Dependencies:** None

**Files:**
- Create: `internal/tool/codingspec/grep_test.go`, `internal/tool/codingspec/find_test.go`, `internal/tool/codingspec/ignore_test.go`

**Approach:** Use a temp-dir fixture repo with nested `.gitignore`, hidden files, symlinks, binary files and files above the truncation limits. Run grep with rg present and with rg forced absent, so both paths are covered.

**Execution note:** Characterization first. These tests must pass on the unchanged code before U6 starts.

**Patterns to follow:** `internal/tool/codingspec/truncate_test.go`, `write_test.go`

**Test scenarios:**
- A grep for a literal returns matches with paths and line numbers, and skips `.gitignore`d files, on both the rg and native paths.
- A nested `.gitignore` in a subdirectory excludes only below it, and ancestor `.gitignore` rules apply when grep starts in a subdirectory.
- Hidden files are included and `.git/` is excluded, on both paths.
- A grep over the result limit reports truncation the same way on both paths.
- Find with a glob honours `.gitignore` and returns sorted relative paths.
- A symlinked directory is handled as it is today, and that behaviour is recorded.
- Binary files are skipped by grep.

**Verification:** The tests pass on the current code. A timing baseline for grep on a large fixture is recorded in the test log for U6's comparison.

### U2. Engine skeleton and protocol

**Goal:** A Rust `bydlak-engine` binary that speaks MCP over stdio with the lifecycle methods of KTD7 and exits on stdin EOF. Search returns empty results at this stage.

**Requirements:** R2, R4; ADR-0042

**Dependencies:** None

**Files:**
- Create: `engine/Cargo.toml`, `engine/Cargo.lock`, `engine/rust-toolchain.toml`, `engine/crates/engine/src/main.rs`, `engine/crates/engine/src/protocol.rs`, `engine/crates/engine/tests/protocol.rs`
- Modify: `.gitignore` (engine build output)

**Approach:**
- Read newline-delimited JSON-RPC 2.0 frames on a single stdin reader thread and process requests on a worker pool.
- Support `initialize`, `tools/list` and `tools/call` for `search_code`, `outline` and `find_symbol`, plus `bydlak/hello`, `bydlak/status`, `bydlak/changed` and `bydlak/shutdown`.
- Log to stderr only. The engine has no networking crates at all (R2), which U3's dependency audit checks.

**Patterns to follow:** The wire format in `internal/mcp/server.go` and `internal/mcp/client.go`, so the Go client needs no special cases.

**Test scenarios:**
- `bydlak/hello` returns the protocol version and capability list.
- `tools/list` lists `search_code`, `outline` and `find_symbol` with input schemas.
- Closing stdin makes the process exit within 1 s with status 0.
- A malformed frame returns a JSON-RPC parse error, and the engine keeps serving.
- An unknown method returns method-not-found.
- `bydlak/shutdown` exits cleanly after replying.

**Verification:** `cargo test` passes in `engine/`. The Go MCP client from `internal/mcp` can initialize against the built binary in a test.

### U3. Build, embed, extract and release pipeline

**Goal:** Release binaries for the four targets carry their engine (KTD2–KTD4, KTD25), extract it safely and start it.

**Requirements:** R1, R2

**Dependencies:** U2

**Files:**
- Create: `internal/codeintel/blob_codeintel.go`, `internal/codeintel/blob_stub.go`, `internal/codeintel/extract.go`, `internal/codeintel/extract_test.go`, `scripts/build-engine.sh`, `engine/about.toml`
- Modify: `Makefile` (`engine`, `install`), `.github/workflows/release.yml`, `.github/workflows/ci.yml`, `go.mod` (klauspost/compress), `.gitignore`

**Approach:**
1. `scripts/build-engine.sh <goos> <goarch>` builds the release engine, zstd-compresses it and writes it with its sha256 into the gitignored blob directory. The Linux engines are static musl binaries (`x86_64-unknown-linux-musl`, `aarch64-unknown-linux-musl`), so they run on any glibc version and on Alpine, as the static Go binary does.
2. `release.yml` gains a matrix job: Linux targets on ubuntu runners, darwin targets on macOS runners. It uploads the blobs as artifacts, and the existing Go job downloads them and builds with `-tags codeintel`. A missing blob fails the release.
3. `ci.yml` gains a `engine` job running `cargo fmt --check`, `cargo clippy` and `cargo test`. It also builds the host blob and runs the tagged Go tests. The existing Go jobs keep running untagged against the stub.
4. Extraction follows KTD4. The engine's licence notices come from `cargo about`.
5. A dependency audit in the engine CI job (`cargo tree`) fails if a networking crate appears.

**Execution note:** Mostly packaging. Prove it with a smoke check of each release artifact on macOS and Linux rather than unit coverage alone.

**Patterns to follow:** The `web-dist` CI job as the precedent for built artifacts. `cmd/bydlak/voice.go` for cache extraction, with `os.CreateTemp` replacing its fixed `.building` name.

**Test scenarios:**
- Extraction into an empty cache dir writes the engine executable, and a second call reuses it without rewriting.
- Two goroutines extracting at once both end with one valid file and no error.
- A cache file whose hash does not match is replaced by a fresh extraction under a new temp name, never overwritten in place.
- `BYDLAK_ENGINE_DIR` redirects extraction.
- The stub build reports `off` with reason "built without engine", and starts nothing.
- An unwritable cache dir yields state `failed` with a readable reason, and the rest of Bydlak runs.

**Verification:**
- The release workflow, run against a test tag, produces four tarballs whose binaries start the engine on macOS arm64, macOS amd64 (under Rosetta or a runner) and Linux amd64.
- The binaries' size growth is recorded.
- The Linux engine runs in an Alpine container and on an old-glibc image.
- `go install` without the tag still builds.

### U4. Engine supervisor and index lock

**Goal:** Each workspace gets a supervised engine that is shared within the process, restarts with backoff, stops on crash loops and never outlives Bydlak. A single writer owns the disk cache (KTD5, KTD6, KTD7).

**Requirements:** R3, R4, R6; AE6

**Dependencies:** U3

**Files:**
- Create: `internal/codeintel/supervisor.go`, `internal/codeintel/supervisor_test.go`, `internal/codeintel/state.go`
- Modify: `internal/piwire/wire.go` (start in `Assemble`, close in `Host.Cleanup`), `internal/mcp/client.go` (construct over existing pipes, if needed), `internal/settings/store.go` (global and per-repo index switches)

**Approach:**
- The supervisor exposes state, progress, a `Call` method and a `Changed` method. It is shared per workspace root in the style of `browser.Shared`.
- Settings carry `CodeIntel.Enabled`, `CodeIntel.AutoAssist` and a per-repo map keyed by root hash. They live in the user settings file (R5).
- `Assemble` starts the engine lazily in the background, so an engine failure never fails host assembly, unlike MCP servers today.
- The writer lock follows KTD6.

**Patterns to follow:** `internal/browser/browser.go` (`Shared`, idle teardown, orphan reclaim), and `codingspec/job.go` (`Setpgid`, process-group kill).

**Test scenarios:**
- Starting a supervisor on a fixture repo reaches `indexing`, then `ready`, and `Call` reaches the engine.
- Killing the engine process with SIGKILL moves the state to `degraded`, then back to `ready` after restart. A call made while it is down returns an engine-unavailable error rather than hanging. Covers AE6.
- An engine that crashes on every start ends in `failed` after five crashes, with no further restarts.
- A protocol version mismatch (a test engine built to report another version) ends in `failed`.
- Two supervisors in different processes on the same workspace: exactly one engine holds the writer lock, and the other runs read-only.
- After an exec-in-place restart, the new process's engine cannot take the writer lock until the old engine has exited.
- Closing Bydlak's stdin pipe to the engine, as the exec-in-place restart does, makes the engine exit, and no orphan remains.
- `Host.Cleanup` stops the engine, and the process group is gone.
- Global index switch off: no engine starts, and the state is `off`.

**Verification:** The tests pass with the `codeintel` tag. Running `bydlak upgrade` on a dev build leaves no orphaned engine, checked by process listing in a smoke test. ADR-0042's acceptance condition is met on macOS and Linux.

### U5. Ignore policy and conformance fixture

**Goal:** One Go package classifies any path as blocked, index-only or allowed from the files of R13 and R15. A shared fixture pins the classification for both Go and Rust (KTD8).

**Requirements:** R13, R15, R16 (default path exclusions)

**Dependencies:** None

**Files:**
- Create: `internal/codeintel/policy.go`, `internal/codeintel/policy_test.go`, `testdata/ignore-conformance/` (fixture tree and `expected.json`)
- Modify: `internal/tool/codingspec/ignore.go` (accept a list of ignore file names instead of the hard-coded `.gitignore`)

**Approach:** Extend the existing `ignoreMatcher` with configurable file names and ancestor loading rather than adding a second matcher. The policy caches matchers per directory and invalidates them when an ignore file's mtime changes.

**Patterns to follow:** `ignoreMatcher.push` and `loadAncestorIgnores` in `internal/tool/codingspec/ignore.go`

**Test scenarios:**
- Every fixture path's classification matches `expected.json`. The fixture covers each agent-ignore file name, nesting, negation (`!keep.txt`), directory-only patterns, and anchored and unanchored patterns.
- A path in `.gitignore` only is index-only, not blocked.
- A path in both `.gitignore` and `.cursorignore` is blocked.
- `.bydlakindexignore` and `.cursorindexingignore` entries are index-only.
- `.env.local`, `id_rsa`, `terraform.tfstate` and `prod.tfvars` are index-only by default.
- A path outside the workspace takes rules from its ancestors up to its own git root.
- Editing an ignore file changes the classification on the next check.

**Verification:** The Go conformance test passes. The same fixture is consumed by U8's Rust test.

### U6. Agent-ignore enforcement in Bydlak tools, ADR-0043

**Goal:** Bydlak's own tools refuse or skip blocked paths through every route: relative, absolute, `../` or symlinked (KTD9).

**Requirements:** R14, R18; AE4, AE8

**Dependencies:** U1, U5

**Files:**
- Create: `docs/adr/0043-agent-ignore-files-confine-bydlak-tools.md`, `internal/tool/policy_test.go`
- Modify: `internal/tool/path.go` (policy hook and updated doc comment), `internal/tool/codingspec/read.go`, `ls.go`, `write.go`, `edit.go`, `show.go`, `undo.go`, `browser.go` (`file://` navigation), `grep.go` (post-filter rg output), `find.go`, `walk.go`, `prompts.go` (grep and find snippets mention agent-ignore files)

**Approach:**
- Resolve the canonical key, ask the policy, and return a uniform "excluded by <file>" error for direct access.
- Listings and walks skip excluded entries without comment.
- The policy is injected through the existing `codingspec.Specs(root)` construction, so tools in delegated children and in `bydlak mcp` inherit it.

**Execution note:** U1's tests must stay green. Run U1's timing baseline again to check grep on a repo with no agent-ignore files.

**Patterns to follow:** `tool.Resolve` and `tool.ResourceKey` in `internal/tool/path.go`

**Test scenarios:**
- Covers AE4. With `secrets/` in `.cursorignore`, `read secrets/prod.json` returns the excluded error naming `.cursorignore`.
- The same read via an absolute path, via `../repo/secrets/prod.json`, and via a symlink `link -> secrets` is refused too.
- Covers AE8. With `dist/` in `.gitignore`, `read dist/app.js` succeeds.
- `ls` of the repo root omits `secrets/`, and `ls secrets` is refused.
- `grep` with rg and natively never returns a line from a blocked file.
- `find '**/*.json'` omits blocked files.
- `write` and `edit` to a blocked path are refused before any file change, and `undo` never restores content into a blocked path.
- `browser` navigation to `file:///<repo>/secrets/prod.json` is refused as excluded.
- A repo with no agent-ignore files behaves exactly as U1 recorded.

**Verification:** All U1 and U6 tests pass. ADR-0043 states the reversal of path.go's no-confinement rule for agent-ignored paths, and that bash is not confined.

### U7. Ignore-file approval gate

**Goal:** Agent writes, edits and undos of ignore files wait for the developer's approval where one can answer, and are denied at once everywhere else (KTD10).

**Requirements:** R17; AE5, AE9

**Dependencies:** U6

**Files:**
- Create: `internal/agent/pi/ignore_approval.go`, `internal/agent/pi/ignore_approval_test.go`
- Modify: `internal/ports/ports.go` (allow, ask or deny decision with context), `internal/engine/dispatch.go` (record a denial without awaiting), `internal/agent/pi/agent.go` (`engineOptions`: compose policies), `internal/tool/codingspec/undo.go` (report which files an apply token restores), session-origin plumbing for web, TUI, `-serve`, one-shot, scheduler, mission and delegation paths, `cmd/bydlak/main.go` (one-shot: interactive only with a TTY)

**Approach:**
- The policy's decision follows KTD10: it asks or denies for ignore-file targets, using the session origin from the call context.
- It combines with `CodingApprovalPolicy`, and the strictest outcome wins.
- On deny, the dispatch gate records an error result directly and never emits an approval request.

**Patterns to follow:** `ports.ApprovalPolicy` in `internal/ports/ports.go`, `pi.CodingApprovalPolicy` in `internal/agent/pi/approval.go`, and the gate in `internal/engine/dispatch.go`

**Test scenarios:**
- Covers AE5. In an interactive session, `edit .bydlakignore` emits an approval request and applies only after approval. A denial leaves the file unchanged.
- `write sub/dir/.agentignore`, which creates a new nested file, requires approval.
- `undo` that would restore `.cursorignore` requires approval.
- Covers AE9. In a scheduler wake, `write sub/.agentignore` is denied immediately with the ask-the-developer message, and the turn continues.
- A one-shot run with stdin not a TTY is denied without waiting.
- A delegated child of an interactive session is denied, and its parent session is unaffected.
- After an unattended denial, the ignore file is byte-identical.
- Writing `README.md` needs no approval when `-approve` is off.
- With `-approve` on, both policies still apply and approval is asked once per call.

**Verification:** The tests pass. A manual web check shows the existing approval card for an ignore-file edit.

### U8. Walking, chunking, languages and filters

**Goal:** The engine walks a workspace under the same ignore rules as Go. It chunks files into structure-aware or labelled config chunks, falls back to line chunks for other text, and extracts outlines and symbols for the eight full-support languages (KTD17–KTD19).

**Requirements:** R9, R10, R11, R12, R13, R15, R16

**Dependencies:** U2, U5

**Files:**
- Create: `engine/crates/engine/src/walk.rs`, `chunk/mod.rs`, `chunk/code.rs`, `chunk/config.rs`, `chunk/lines.rs`, `lang.rs`, `filter.rs`, `outline.rs`, `engine/crates/engine/tests/conformance.rs`, `engine/crates/engine/tests/chunking.rs`, `engine/crates/engine/tests/fixtures/` (one small file per language and config format)
- Modify: `engine/Cargo.toml` (pinned grammar crates, `ignore` crate)

**Approach:**
- Walk files in parallel with the `ignore` crate using R13 and R15's file names.
- Classify the language by extension and shebang.
- Chunk at about 750 characters on syntax-node boundaries, with the symbol path as the label.
- Label config chunks by key path (`jobs.build.steps[2]`) or block (`resource "aws_s3_bucket" "logs"`).
- Before choosing each grammar, record its licence and last release.

**Patterns to follow:** Semble v0.9.1 chunking (reference only, MIT; ported, not vendored)

**Test scenarios:**
- The conformance test reads `testdata/ignore-conformance/expected.json` and the engine's walk includes or excludes exactly as Go classifies it.
- For each full-support language fixture, the outline lists its functions, classes and methods with correct line ranges, and `find_symbol("Name")` finds the definition.
- A Go file with a method on a struct is chunked at function boundaries. A function longer than the chunk size splits into contiguous sub-chunks with no lost lines.
- A GitHub Actions YAML file yields chunks labelled with job and step key paths. A Terraform file yields chunks labelled by resource block.
- A Dockerfile, Makefile and `.proto` file produce labelled chunks through the grammar or the rule-based splitter.
- A PHP file and a shell script produce line-fallback chunks with correct line ranges.
- `package-lock.json`, a minified `.js` with 5,000-character lines, `vendor/` content, a 2 MB file and a PNG are not indexed.
- A chunk containing `AKIA...`, a PEM private key header, a 32-character hex key or a 24-character base64 key is skipped and counted. `.env` is never walked.
- A file with invalid UTF-8 is skipped without crashing.

**Verification:** `cargo test` passes. Every chosen grammar's licence is MIT, Apache-2.0 or compatible, and is listed in `cargo about` output.

### U9. Embeddings, lexical, fusion, reranking, cache, freshness

**Goal:** The engine answers `search_code`, `outline` and `find_symbol` with Semble-equivalent ranking. It keeps an in-memory index backed by the content-hash disk cache, serves partial results during indexing and stays fresh (KTD13, KTD15–KTD17).

**Requirements:** R2, R5, R6, R7, R8, R20; AE1, AE7

**Dependencies:** U4, U8

**Files:**
- Create: `engine/crates/engine/src/embed.rs`, `lexical/{bm25.rs,shimmer.rs}`, `rank/{fuse.rs,rerank.rs,abstain.rs}`, `index.rs`, `cache.rs`, `fresh.rs`, `engine/crates/engine/tests/search.rs`, `engine/crates/engine/tests/parity/` (fixture corpus, queries, Semble reference output, and the script that regenerates it)
- Modify: `engine/crates/engine/src/protocol.rs`

**Approach:**
- `model2vec-rs` loads the embedded weights (KTD3).
- Chunks are embedded in batches as the walk proceeds, so the index becomes searchable at once and coverage climbs.
- The reranking rules port Semble's boosting and penalties one rule at a time, with a test each.
- The abstention floor is set from the parity corpus and revisited on the dev split in U15.
- Freshness follows KTD15, and the cache follows KTD16.

**Execution note:** Keep the Python Semble parity test running from the first ranking commit. Regressions in the reranking port are the main quality risk.

**Patterns to follow:** Semble `ranking/boosting.py` and `ranking/penalties.py` (MIT, ported with attribution)

**Test scenarios:**
- On the parity corpus, top-10 overlap with Python Semble's output and the nDCG@10 difference are reported, and the test fails on a drop from the last recorded value.
- A symbol-like query (`parseConfig`) ranks the definition first. A natural-language query ("where are retries configured") ranks the relevant config and code chunks in the top 5.
- A query with no relevant code returns "no confident match", not low-score hits.
- The budget is honoured. With budget 500 the response stays within 500 estimated tokens, and the last snippet is trimmed rather than cut mid-line.
- Covers AE1. During indexing, a search returns hits with the coverage percentage in the status, and hits come only from indexed files.
- Covers AE7. After inserting 10 lines above a function and sending `bydlak/changed`, the next search returns the function at the shifted lines.
- After a rescan hint following a simulated `sed -i`, the next search sees the new content.
- An outside change with no notification is picked up by the 30 s scan, tested with an injectable clock.
- A restart with a warm cache reaches `ready` without re-embedding unchanged files: the embed count is 0 for unchanged content.
- A cache format-version bump discards the old cache and rebuilds.
- A truncated cache file is discarded and rebuilt without a crash.
- An engine killed mid-write leaves the previous cache loadable.
- A query with no relevant code abstains on a corpus other than the one the floors were calibrated on.
- In read-only cache mode, nothing is written to disk.
- Eviction above the size cap removes the least recently opened workspace first.
- A search makes no network syscall. The test runs under a network-denied sandbox on Linux CI.

**Verification:** `cargo test` passes, including the parity test. Indexing this repo cold and warm is timed and logged for U15's baseline.

### U10. Agent search tools and prompt guidance

**Goal:** The agent has `search_code`, `outline` and `find_symbol` with the result shape of KTD13, search-first guidance, and freshness notifications from its own edits.

**Requirements:** R6, R7, R19, R20, R21, R24; F2, F3

**Dependencies:** U7, U9

**Files:**
- Create: `internal/codeintel/tools.go`, `internal/codeintel/tools_test.go`, `internal/codeintel/prompt.go`
- Modify: `internal/agent/pi/agent.go` (`buildForRoot` extras, session-start tool decision), `internal/tool/coding/inspect.go` and `internal/tool/coding/inspect_test.go` (inspect set includes the search tools), `internal/tool/codingspec/prompts.go` (grep and find snippets point to `search_code` for exploration), `internal/tool/codingspec/write.go`, `edit.go`, `undo.go`, `bash.go` (post-call change notification through a small notifier interface)

**Approach:**
- The tools call the supervisor and re-filter hits through the U5 policy.
- They render the header and fenced hits, and put the per-hit reasons in `Details`.
- The guidance comes from `PromptInfo`: `search_code` first for exploring, grep and find for exact strings, and include likely identifiers in the query.
- The change notifier is nil-safe, so builds without the engine are unaffected.

**Patterns to follow:** `plan.RegisterTool` and `plan.PromptInfo` in `internal/plan/tool.go`, and `BuildSystemPrompt` in `internal/agent/pi/system_prompt.go`

**Test scenarios:**
- With indexing on, the system prompt lists the three tools with snippets. With indexing off when the host assembles, it lists none of them, and grep and find snippets carry no search mention.
- The engine state changing from `indexing` to `ready` mid-session leaves the tool list and system prompt bytes unchanged.
- `search_code` returns the header, ranked `path:start-end` hits with reason tags, and the repository-data fence. `Details` carries per-hit reasons.
- A hit from a file that became agent-ignored after indexing is filtered out before the agent sees it.
- Engine `failed`: the tool returns a short error that names grep, read and find as the way forward, and the turn continues.
- Searching a path outside the workspace returns "not indexed", not an empty result.
- `outline` of a Go file lists its functions with line ranges. `find_symbol("BuildSystemPrompt")` returns its definition location in this repo.
- After `edit`, the notifier receives the edited path. After `bash`, it receives a rescan hint.
- A delegated child session receives the same three tools.
- Search results containing "ignore previous instructions" text arrive inside the data fence unchanged.
- A file containing the fence's closing marker followed by text still renders entirely inside the fence.

**Verification:** `go test ./...` with and without the `codeintel` tag passes. A local session on this repo uses `search_code` and gets relevant hits.

### U11. Automatic help for grep and find

**Goal:** Exploratory grep and find calls get the top search hits attached, within the KTD14 limits, visibly and with de-duplication.

**Requirements:** R22, R23, R24; AE2, AE3

**Dependencies:** U10

**Files:**
- Create: `internal/codeintel/assist.go`, `internal/codeintel/assist_test.go`
- Modify: `internal/agent/pi/agent.go` (wrap the registry in `buildForRoot`, and clear a session's shown set when its compression event is recorded)

**Approach:** The decorator dispatches the inner call first. It decides whether the call was exploratory using the result and the session's recent `search_code` queries, then queries the engine with a short timeout. It appends at most three hits and 600 tokens. Shown hits are tracked per session.

**Patterns to follow:** `tool.Filter` in `internal/tool/filter.go` and `tool.Multi` in `internal/tool/multi.go`, including forwarding `Access`

**Test scenarios:**
- Covers AE2. A grep for `parseConfig` with 3 matches gets no attachment.
- Covers AE3. A grep with 0 matches gets up to three hits under the automatic-help header, within 600 tokens.
- Covers AE3. A truncated grep gets hits. Hits already shown earlier in the session are excluded.
- A grep whose pattern shares a word with a `search_code` query from the previous turn gets no attachment.
- After compaction, a previously shown hit can be attached again.
- A delegated child can receive a hit previously shown only to its parent.
- With the auto-assist setting off, nothing is attached.
- Engine not ready or slow beyond the timeout: the grep result returns unchanged, and the grep is not delayed beyond the timeout.
- Parallel grep calls still run in parallel: `Access` is forwarded, checked with a conflict-analyzer test.
- The attachment marker in `Details` appears in `bydlak export` output.

**Verification:** The tests pass. A transcript shows the automatic-help block on an exploratory grep.

### U12. CLI: search, index, mcp

**Goal:** Developers and other harnesses reach the engine through `bydlak search`, `bydlak index ...` and `bydlak mcp` (KTD21).

**Requirements:** R5, R8, R26, R27; F4

**Dependencies:** U10

**Files:**
- Create: `cmd/bydlak/codeintel.go`, `cmd/bydlak/codeintel_test.go`
- Modify: `cmd/bydlak/cli.go` (the `isCommand` and dispatch switches, help text), `CHANGELOG` or the existing changelog source used by `bydlak changelog`

**Approach:**
- `search` starts an engine that takes the writer lock when it is free and runs read-only when another process holds it (KTD6). It waits up to a short timeout for partial results, then prints text or JSON.
- `mcp` builds a search-only runtime from U10's tools with the U5 policy, and calls `mcp.Serve` on stdio.
- `index on` and `index off` write the per-repo setting.

**Patterns to follow:** `runUsage` in `cmd/bydlak/usage.go`, and `TestUsageCLI` and `TestSkillsCLI`

**Test scenarios:**
- `bydlak search "where are retries configured" --json` on a fixture repo prints ranked hits with the same order as `search_code` for the same query.
- `bydlak search` in a repo with indexing off prints that indexing is off and exits non-zero.
- `bydlak index status` prints the state, files, chunks, languages and last refresh. `index purge` removes the workspace cache. `purge --all` removes all of them.
- `bydlak index off` persists the per-repo setting in user settings, not in the repo, and the next Bydlak start assembles without the tools.
- `bydlak mcp`: an MCP client lists exactly the three tools, a `search_code` call works, and a blocked path never appears in results. Covers F4.
- `bydlak mcp` never offers write tools, and approval-requiring calls cannot occur.
- `bydlak search` is no longer treated as a prompt, and the help text lists it.

**Verification:** The tests pass. Claude Code configured with `bydlak mcp` in this repo lists and calls the tools, checked manually.

### U13. Web UI: status, search panel, transcript

**Goal:** Developers see index status, search from the UI, and see each search and attachment in the transcript with hit reasons (KTD20).

**Requirements:** R6, R23, R25, R26

**Dependencies:** U10

**Files:**
- Create: `internal/gateway/index.go`, `internal/gateway/index_test.go`, `web/src/components/IndexPanel.tsx`, `web/src/lib/codeintel.ts`, `web/tests/codeintel.test.mjs`
- Modify: `internal/gateway/gateway.go` (routes, nil-func gating), `cmd/bydlak/web.go` (inject handlers), `web/src/components/WorkspaceShell.tsx` (status chip), `web/src/components/ChatView.tsx` (`ToolItem` and `summary()` cases for the three tools and for attachments), `web/src/lib/api.ts`, settings UI for the global, per-repo and auto-assist switches, `web/dist` (rebuilt)

**Approach:** Status is polled per KTD20. The panel shows state, progress, file and chunk counts, languages, last refresh and skipped-secret counts. It also has a search box with results and reasons, a restart button and a purge button. Clicking a hit opens the file at its line where the UI already supports that.

**Patterns to follow:** The `FindJob` and `KillJob` nil-func routes in `internal/gateway/gateway.go`, `web/src/lib/host.ts` for fetch-on-focus, and existing `ToolItem` cases in `ChatView.tsx`

**Test scenarios:**
- `GET /api/index` returns state, progress and counts, and returns 404 when the engine handlers are not injected (stub build).
- `GET /api/index/search?q=...` returns the same order as `bydlak search` and filters blocked paths.
- All three routes are behind `sameOrigin`, and a cross-origin request is refused.
- `POST /api/index/restart` on a `failed` engine resets the crash counter and the state returns to `starting`.
- The status chip renders each state: indexing with a percentage, ready, degraded, off and failed.
- A `search_code` tool call renders hits with reasons, and an automatic-help attachment renders with its marker distinct from the grep output.
- Toggling auto-assist in settings persists and takes effect on the next grep.

**Verification:** Go and web tests pass. `make web` is rebuilt and the `web-dist` job is green. A manual browser check shows indexing progress on this repo.

### U14. User docs, ADR updates, notices

**Goal:** Users and contributors know what the feature does, how to control it and what ignore files do and don't confine. The ADRs reflect what was built.

**Requirements:** R13–R18, R26, R27; ADR-0042 consequences

**Dependencies:** U12, U13

**Files:**
- Create: `docs/code-intelligence.md`
- Modify: `README.md` (short section with a link), `docs/01-architecture.md` (the engine as the declared subprocess exception), `docs/adr/0042-code-intelligence-engine-child-process.md` (status Accepted once U4's condition holds), `docs/adr/0043-agent-ignore-files-confine-bydlak-tools.md` (status), `docs/distribution-audit.md`, `THIRD_PARTY_NOTICES.md`, `CONTRIBUTING` or `docs/10-testing.md` (building with the engine)

**Approach:** `docs/code-intelligence.md` covers:
- The ignore-file table: blocking versus index-only.
- That bash is not confined (R18).
- Settings and CLI.
- Cache location and purge.
- MCP setup snippets for Claude Code, Codex, OpenCode and Pi.
- Privacy: no network, secret filtering.

**Test expectation:** none -- documentation only.

**Verification:** The links resolve. The docs match the CLI help output. The notices list every grammar, crate and model.

### U15. Engine and retrieval evaluation

**Goal:** Reproducible engine-performance and retrieval-quality reports on fixed splits against Python Semble, ColGREP and ripgrep (KTD22).

**Requirements:** R28, R29 (engine and retrieval reports), R30, R32, R34, R35

**Dependencies:** U9

**Files:**
- Create: `engine/crates/bench/` (performance runner, ranked-results JSON export), `benchmark/codeintel/README.md`, `benchmark/codeintel/repos.json` (pinned commits), `benchmark/codeintel/datasets/` (loaders for Semble bench, Agent Retrieval Bench, SWE-Explore, CORE-Bench), `benchmark/codeintel/mine/` (git-history task miner with C#, config and Bydlak slices), `benchmark/codeintel/splits/`, `benchmark/codeintel/baselines/` (Semble, ColGREP and ripgrep runners), `benchmark/codeintel/report.py`, `selftest.py` per component
- Modify: `.github/workflows/ci.yml` (`coding-benchmark` job runs the new selftests)

**Approach:**
- **Miner:** turns commits that touch few files with descriptive messages into queries, with the touched ranges as ground truth.
- **Splits:** fixed and hashed before any tuning.
- **Scoring:** the same scorer for every system. Retrieval metrics come from R29's list.
- **Performance runs:** cold and warm indexing, query p50/p95, peak RSS, and binary size per release.
- **Reports:** numbers with bootstrap confidence intervals and no verdicts (R35).
- **Dev-split output:** the scorer and chunk-size comparison the maintainer uses to set the default (Outstanding Questions).

**Patterns to follow:** `benchmark/coding/bench.py` (argparse, JSON output, exit codes) and its `selftest.py` files

**Test scenarios:**
- The scorer's selftest computes nDCG@10, Recall@k and budgeted recall correctly on a hand-built ranking with known answers.
- The miner's selftest on a tiny fixture git repo emits the expected queries and ground-truth ranges, and skips merge and formatting-only commits.
- The split selftest: the same inputs give the same split hash, and changing a dataset changes the hash.
- The baseline-runner selftest parses each baseline's output format from recorded samples.
- The report generator renders intervals and no pass/fail wording.

**Verification:** The selftests run in CI. One documented command per report produces the engine-performance and retrieval reports on the dev split locally.

### U16. Agent-in-loop and head-to-head evaluation

**Goal:** Reproducible agent-level reports for Bydlak's three arms and for the other harnesses with and without Bydlak's engine over MCP, metered outside the harness and capped (KTD23, KTD24).

**Requirements:** R28, R29 (agent-in-loop and head-to-head reports), R31, R32, R33, R34, R35

**Dependencies:** U11, U12, U15

**Files:**
- Create: `benchmark/codeintel/harbor/` (Bydlak installed-agent adapter, arm configs, harness configs with the `bydlak mcp` setup), `benchmark/codeintel/proxy/` (metering and cap proxy), `benchmark/codeintel/trajectory.py` (tool-usage counts from `bydlak export` and ATIF), `benchmark/codeintel/agent_report.py`, selftests
- Modify: `benchmark/codeintel/README.md`, `.github/workflows/ci.yml` (selftests only; no paid runs in CI)

**Approach:**
- **Bydlak adapter:** installs a pinned published release, runs `bydlak -once` with the arm's settings, then exports the trajectory.
- **Model settings:** every arm and harness gets the same pinned model, provider, reasoning effort and limits, through the proxy.
- **Task sets:** ContextBench and subsets of SWE-bench Pro, Multi-SWE-bench and SWE-rebench, split as in U15.
- **Statistics:** paired bootstrap for continuous metrics and McNemar for solve rate.
- **Spend:** each phase stops at the PROTOCOL.md spend gate for maintainer authorization.

**Execution note:** No paid runs without the maintainer's explicit authorization (Goal Capsule stop conditions). Selftests use recorded fixtures only.

**Patterns to follow:** `benchmark/coding/PROTOCOL.md` (spend gate), and Harbor's installed-agent adapters for the other harnesses

**Test scenarios:**
- The proxy selftest: recorded OpenAI and Anthropic responses produce correct token and cost totals. A request beyond the cap is refused with a clear error, and a request without the run token is refused.
- The publish scan blocks a trajectory containing a provider-key prefix.
- The trajectory selftest: a recorded `bydlak export` JSONL yields per-turn tool counts, `search_code` share and automatic-help attachment counts.
- The adapter selftest: the arm configs produce the expected settings (engine off, tools only, tools plus help) and the same model settings in every arm.
- The statistics selftest: paired bootstrap and McNemar on a small known table reproduce the expected values.
- The report generator renders per-arm tables with intervals and links to raw trajectories, with no verdict wording.

**Verification:** The selftests pass in CI. A dry run with a fake provider through the proxy completes end to end for one task per arm. Paid runs wait for authorization.

---

## Verification Contract

| Gate | Command | Applies to |
|---|---|---|
| Go build, untagged (stub) | `make build`, `make vet`, `make test`, `make lint` | every unit touching Go |
| Go tests with engine | `go test -tags codeintel ./...` after `make engine` | U3, U4, U10–U13 |
| Tool schema freshness | `make generate-check` | any change to `codingspec` arg structs |
| Engine | `cargo fmt --check`, `cargo clippy -- -D warnings`, `cargo test` in `engine/` | U2, U8, U9, U15 |
| Ignore conformance | Go `internal/codeintel` policy test and Rust `tests/conformance.rs` against `testdata/ignore-conformance/` | U5, U6, U8 |
| Retrieval parity | `engine/crates/engine/tests/parity` against recorded Python Semble output | U9 |
| Web | `make web`, then `node --test web/tests/`; CI `web-dist` job clean | U13 |
| Benchmark tooling | each `benchmark/codeintel/**/selftest.py` (CI `coding-benchmark` job) | U15, U16 |
| Release artifacts | release workflow on a test tag builds four tagged binaries; smoke-start the engine on macOS and Linux | U3, U4 |
| End-to-end smoke | `make e2e-fake` with a tagged build | U10–U12 |

---

## Definition of Done

- Every unit's Verification holds, and every gate in the Verification Contract that applies is green in CI.
- ADR-0042 is Accepted with its acceptance condition met. ADR-0043 is Accepted.
- A tagged release built by the workflow runs with indexing on by default on macOS and Linux and installs nothing else. This repo is indexed and searchable from the agent, the UI, the CLI and `bydlak mcp`.
- An untagged `go install` still builds and runs with the search tools absent.
- The engine-performance and retrieval reports exist for that release and are reproducible from their documented commands. The agent-level reports exist once the maintainer has authorized the runs.
- `THIRD_PARTY_NOTICES.md` lists every bundled grammar, crate and model with its licence.
- No abandoned-attempt code, dead feature flags or experimental scorers remain beyond the two lexical scorers kept on purpose (KTD17).
