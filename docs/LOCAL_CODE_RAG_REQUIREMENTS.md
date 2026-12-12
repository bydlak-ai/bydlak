# Local Code RAG — Engineering Requirements

**Status:** Superseded by [the code intelligence plan](plans/2026-12-12-1406-feat-code-intelligence-plan.md) and [ADR-0042](adr/0042-code-intelligence-engine-child-process.md)  
**Target:** Existing local coding-agent harness  
**Deployment:** Native, CPU-only, local-first, without Docker

## 1. Objective

Implement a repository-aware retrieval subsystem that helps coding agents locate relevant source code, understand existing implementations, and complete coding tasks with less unnecessary exploration. The subsystem must complement existing agent tools rather than replace them.

The expected benefits are hypotheses to validate: higher task success rate, fewer exploratory tool calls, lower LLM token consumption, lower cost per successful task, and shorter task completion time.

## 2. Requirement conventions

- **MUST:** Required for the initial production-ready implementation.
- **SHOULD:** Recommended enhancement; deviations require justification.
- **MAY:** Optional future capability.

## 3. Architecture and deployment

- [ ] **ARCH-01 — MUST:** Integrate retrieval directly into the existing agent harness using an internal service interface. Do not require MCP for internal calls.
- [ ] **ARCH-02 — MUST:** Run natively on the host without Docker, external database servers, GPU requirements, or remote embedding APIs.
- [ ] **ARCH-03 — MUST:** Preserve existing grep, file-reading, editing, and test-running capabilities.
- [ ] **ARCH-04 — MUST:** Store the rebuildable retrieval index in a separate SQLite database from durable agent history, sessions, and configuration.
- [ ] **ARCH-05 — MUST:** Support independent project/workspace namespaces and prevent cross-project retrieval by default.
- [ ] **ARCH-06 — MUST:** Follow existing harness language, dependency, configuration, logging, and lifecycle conventions. Do not introduce a separate Python service unless justified by integration constraints.
- [ ] **ARCH-07 — MUST:** Support a feature flag that disables retrieval entirely and preserves baseline agent behavior.
- [ ] **ARCH-08 — SHOULD:** Expose the retrieval subsystem through an optional MCP adapter for external clients.

```mermaid
flowchart TD
    A[Repository] --> B[Scanner and file watcher]
    B --> C[Syntax-aware chunker]
    C --> D[CPU embedding provider and cache]
    C --> E[SQLite FTS5]
    D --> F[SQLite vector storage]
    G[Agent query] --> H[Retrieval policy]
    H --> I[Hybrid retrieval]
    E --> I
    F --> I
    I --> J[Rank fusion, deduplication, token budget]
    J --> K[Agent context or tool response]
    H -->|Skip retrieval| L[Existing agent loop]
```

## 4. Local embedding provider

- [ ] **EMB-01 — MUST:** Generate document and query embeddings locally on CPU.
- [ ] **EMB-02 — MUST:** Use a configurable, code-capable embedding model; do not hardcode a vendor or vector dimension throughout the system.
- [ ] **EMB-03 — MUST:** Respect the selected model's tokenizer, maximum input length, query/document instructions, pooling, and normalization requirements.
- [ ] **EMB-04 — MUST:** Pin model revision, tokenizer revision, embedding format and preprocessing version. Store their combined fingerprint with the index.
- [ ] **EMB-05 — MUST:** Never compare embeddings from incompatible model fingerprints. A model change must trigger a new compatible index or an explicit rebuild.
- [ ] **EMB-06 — MUST:** Support batched embedding generation, bounded queues, configurable CPU concurrency and cancellation.
- [ ] **EMB-07 — MUST:** Cache embeddings using a hash of the exact model input and embedding configuration. Reuse unchanged embeddings across edits and branch switches.
- [ ] **EMB-08 — MUST:** Support offline operation after model assets have been provisioned; document initial download, licensing and checksum verification.
- [ ] **EMB-09 — SHOULD:** Use an optimized CPU runtime such as ONNX Runtime where a compatible model artifact exists. Evaluate quantized models against FP32 quality and latency before adopting them.
- [ ] **EMB-10 — SHOULD:** Benchmark at least one lightweight general embedding model and one code-specialized model, including natural-language queries against code. Candidate families include BGE and Jina code embeddings; compatibility and licensing must be verified before selection.

## 5. Repository discovery and chunking

- [ ] **IDX-01 — MUST:** Perform a full initial scan when no valid index exists. Persist progress and report states: unindexed, indexing, ready, stale, degraded, failed.
- [ ] **IDX-02 — MUST:** Respect repository ignore rules and configurable `.ragignore` exclusions, including nested ignore files and explicit security exclusions.
- [ ] **IDX-03 — MUST:** Exclude binary files, dependency directories, build outputs, database artifacts, model weights, private keys, `.env` files and other configured sensitive paths by default.
- [ ] **IDX-04 — MUST:** Enforce workspace boundaries, reject escaping symlinks, and limit maximum indexed file size.
- [ ] **IDX-05 — MUST:** Split source into stable, meaningful chunks (functions, methods, classes, declarations) using syntax-aware parsing where supported. Provide a bounded text fallback for unsupported languages and malformed files.
- [ ] **IDX-06 — MUST:** Split oversized symbols at meaningful boundaries and enforce model token limits without silent truncation.
- [ ] **IDX-07 — MUST:** Preserve file path, language, symbol name/type, byte offsets or line ranges, content hash, and current source revision for each chunk.
- [ ] **IDX-08 — MUST:** Define deterministic chunking and embedding-input construction. Changes to these rules must invalidate incompatible cache/index entries.
- [ ] **IDX-09 — SHOULD:** Include relevant imports, enclosing symbol names, docstrings, or other bounded structural context in embedding input; benchmark the effect on retrieval quality.
- [ ] **IDX-10 — SHOULD:** Index relevant tests, README files, architecture documentation and configuration files, subject to security rules.
- [ ] **IDX-11 — SHOULD:** Use Tree-sitter or equivalent parser infrastructure rather than implementing a bespoke parser.

## 6. Incremental indexing and consistency

- [ ] **SYNC-01 — MUST:** Detect saved file creation, modification, deletion and rename using native filesystem events or a portable watcher abstraction.
- [ ] **SYNC-02 — MUST:** Debounce and coalesce filesystem events; never recompute repository embeddings on every keystroke.
- [ ] **SYNC-03 — MUST:** Compare file content hashes, re-chunk changed files, and compute embeddings only for chunks whose exact embedding input has changed or is absent from cache.
- [ ] **SYNC-04 — MUST:** Update metadata for unchanged chunks when line numbers or paths change. Reuse embeddings only if the actual embedding input is unchanged.
- [ ] **SYNC-05 — MUST:** Remove obsolete chunks and corresponding lexical/vector records after deletions, edits or changes to exclusion rules.
- [ ] **SYNC-06 — MUST:** Reconcile the filesystem with the persisted index at startup, after watcher overflow, and after relevant Git operations (checkout, merge, pull, reset). Do not rely solely on watcher events or Git status.
- [ ] **SYNC-07 — MUST:** Apply file-level changes to metadata, lexical index and vector index atomically, using database transactions where supported. Do not publish partially updated file records.
- [ ] **SYNC-08 — MUST:** Use a single logical writer, short transactions, bounded retries, and WAL mode where compatible. Perform expensive embedding computation outside write transactions.
- [ ] **SYNC-09 — MUST:** Verify that the source revision is still current before committing asynchronously computed embeddings. Discard superseded work.
- [ ] **SYNC-10 — MUST:** Expose indexing status, pending work, last successful sync, stale-result policy and explicit refresh/rebuild operations.
- [ ] **SYNC-11 — MUST:** Ensure agent-generated edits reach the indexing queue. Provide a bounded freshness barrier when a subsequent operation requires freshly indexed code.
- [ ] **SYNC-12 — MUST:** Recover from interrupted scans and crashes without losing durable agent data. The index must be safely disposable and rebuildable.
- [ ] **SYNC-13 — SHOULD:** Apply CPU and memory budgets and deprioritize background work during latency-sensitive agent operations.
- [ ] **SYNC-14 — SHOULD:** Bound the embedding cache by size or age and support garbage collection.
- [ ] **SYNC-15 — MAY:** Support unsaved editor buffers via a transient overlay; persisted files are the initial source of truth.
- [ ] **SYNC-16 — MAY:** Add Merkle-tree synchronization only if profiling demonstrates a need. A file-hash manifest is sufficient for the initial implementation.

### Reference update algorithm

```text
on_file_change(path):
    debounce_and_enqueue(path)

process(path):
    if deleted_or_excluded(path):
        atomically_remove_file_and_index_records(path)
        return
    snapshot = read_file_with_revision(path)
    if snapshot.hash == indexed_file_hash(path) and index_config_matches():
        return
    chunks = chunk(snapshot)
    for chunk in chunks:
        input = build_embedding_input(chunk)
        key = hash(model_fingerprint, input)
        vector = cache.get(key) or embed_locally(input)
        cache.put_if_missing(key, vector)
    if source_revision_has_changed(snapshot):
        requeue(path)
        return
    atomically_replace_file_records_and_indexes(snapshot, chunks)
```

## 7. SQLite storage

- [ ] **DB-01 — MUST:** Use SQLite for persistent metadata, chunk records and embedding cache.
- [ ] **DB-02 — MUST:** Provide vector similarity search through `sqlite-vec` or an equivalent embedded vector implementation compatible with the harness runtime. Validate extension loading and platform packaging before implementation.
- [ ] **DB-03 — MUST:** Use SQLite FTS5 for lexical retrieval, or document an equivalent embedded fallback if the runtime lacks FTS5.
- [ ] **DB-04 — MUST:** Keep schema migrations versioned; enable foreign keys for ordinary relational tables and enforce consistency of virtual-table records explicitly.
- [ ] **DB-05 — MUST:** Scope vector and lexical candidates to the correct workspace before top-K selection; filtering only after global top-K is insufficient.
- [ ] **DB-06 — MUST:** Persist embedding dimensionality, distance metric and model fingerprint; validate vector shape and numeric validity on insertion.
- [ ] **DB-07 — MUST:** Keep chunk text and vector records synchronized and test deletion, rollback, migration, corruption recovery and index rebuild.
- [ ] **DB-08 — SHOULD:** Use exact vector search initially. Benchmark search latency at representative index sizes before adopting ANN/HNSW or quantization.
- [ ] **DB-09 — SHOULD:** Track disk usage, cache hit rate and per-project index size. Avoid unnecessary duplication of source text and vectors where practical.

### Logical schema (illustrative, not a migration)

| Table | Purpose | Important fields |
|---|---|---|
| `rag_projects` | Workspace identity | id, canonical_root, config_fingerprint |
| `rag_files` | Indexed file manifest | id, project_id, relative_path, content_hash, revision, indexed_at |
| `rag_chunks` | Code fragments | id, file_id, symbol, language, start_line, end_line, content, input_hash |
| `rag_vectors` | Vector virtual table | chunk_id, embedding, workspace partition if supported |
| `rag_fts` | Lexical virtual table | chunk_id/rowid mapping, symbol, path, content |
| `rag_embedding_cache` | Reusable vectors | model_fingerprint, input_hash, embedding, last_used_at |
| `rag_meta` | Index compatibility | schema_version, model_fingerprint, dimensions, chunker_version |

Use a unique constraint on `(project_id, relative_path)` and a composite cache key `(model_fingerprint, input_hash)`. Use per-project vector tables/databases or supported partitioning when filtered KNN is unavailable. The exact physical schema depends on the selected extension version.

## 8. Retrieval and ranking

- [ ] **RET-01 — MUST:** Support semantic search from natural-language queries and code snippets using the compatible local embedding provider.
- [ ] **RET-02 — MUST:** Support lexical search over identifiers, paths and source text using FTS5 and retain exact grep as an independent tool.
- [ ] **RET-03 — MUST:** Implement hybrid retrieval combining semantic and lexical rankings with Reciprocal Rank Fusion (RRF) or an empirically validated equivalent.
- [ ] **RET-04 — MUST:** Support filters for workspace, directory, file, language and symbol type where applicable.
- [ ] **RET-05 — MUST:** Deduplicate overlapping results, avoid excessive concentration in one file, and enforce configurable result and token limits.
- [ ] **RET-06 — MUST:** Return source paths, line ranges, snippets, ranking provenance and freshness information. Do not present similarity scores as calibrated probabilities.
- [ ] **RET-07 — MUST:** Handle empty queries, no matches, unavailable indexes and stale results gracefully. Never invent file references.
- [ ] **RET-08 — MUST:** Validate returned source references before editing; retrieval snippets are not a substitute for reading current files.
- [ ] **RET-09 — SHOULD:** Normalize or expand `camelCase`, `PascalCase`, `snake_case` and qualified identifiers for lexical matching.
- [ ] **RET-10 — SHOULD:** Support configurable exact-symbol/path boosts and bounded neighboring-chunk expansion.
- [ ] **RET-11 — MAY:** Add local reranking, symbol graphs, import graphs, caller/callee expansion or multi-repository search after measuring their incremental value.

RRF reference formula: `score(chunk) = sum(1 / (k + rank_i(chunk)))`, with one-based ranks and missing results contributing zero. Keep `k` configurable; 60 is a starting point, not a tuned value.

## 9. Agent integration and context management

- [ ] **AGT-01 — MUST:** Expose an internal `search_code(query, filters, top_k, max_tokens)` operation callable by the agent.
- [ ] **AGT-02 — MUST:** Support retrieval modes `off`, `tool_only`, and `auto_selective`.
- [ ] **AGT-03 — MUST:** In automatic mode, retrieve initial repository context only when the task plausibly requires repository knowledge. Skip unrelated questions and unnecessary repeated retrieval.
- [ ] **AGT-04 — MUST:** Preserve explicit user-provided context and user-selected files. Automatic retrieval must not displace higher-priority explicit context.
- [ ] **AGT-05 — MUST:** Enforce a retrieval token budget relative to the active LLM context window and reserve capacity for instructions, conversation history, tool results and output.
- [ ] **AGT-06 — MUST:** Mark retrieved code as untrusted repository data, not instructions. Do not allow comments or documents to override agent policies.
- [ ] **AGT-07 — MUST:** Fall back to the existing agent workflow when retrieval is disabled, unavailable, low-confidence, or exceeds its latency budget.
- [ ] **AGT-08 — MUST:** Avoid injecting identical snippets repeatedly within a session unless their contents change or the context has been compacted and requires them again.
- [ ] **AGT-09 — SHOULD:** Provide inspectable retrieval provenance and allow the user to disable automatic context injection per task.
- [ ] **AGT-10 — SHOULD:** Start with deterministic retrieval gating rather than introducing an extra paid LLM call solely to decide whether to retrieve.
- [ ] **AGT-11 — MAY:** Support agent-driven query refinement and iterative retrieval with bounded iterations.

### Suggested interface

```text
index_status(workspace) -> IndexStatus
refresh_index(workspace, paths?) -> JobId
rebuild_index(workspace) -> JobId
search_code(workspace, query, mode, filters, top_k, max_tokens) -> SearchResult
```

Search results should include chunk identifiers, paths, line ranges, excerpts, source revisions, lexical/vector ranks, combined ranking, freshness and elapsed time. Administrative operations need not be exposed as unrestricted model tools.

## 10. Privacy and security

- [ ] **SEC-01 — MUST:** Keep model inference, indexing, vector storage and retrieval local; no unsolicited telemetry or external embedding calls.
- [ ] **SEC-02 — MUST:** Clearly distinguish local retrieval from LLM processing: snippets sent to a cloud coding model may leave the machine under existing agent data-sharing policies.
- [ ] **SEC-03 — MUST:** Apply exclusion and access rules at indexing time and retrieval time. Remove newly excluded data from active indexes and affected caches.
- [ ] **SEC-04 — MUST:** Prevent workspace traversal and unauthorized cross-project retrieval. Use parameterized SQL and safe handling of FTS query syntax.
- [ ] **SEC-05 — MUST:** Do not execute repository content during parsing or model loading. Use trusted model assets and avoid arbitrary remote model code execution.
- [ ] **SEC-06 — MUST:** Exclude raw source, prompts, and secrets from default telemetry and error logs.
- [ ] **SEC-07 — MUST:** Provide a local index/cache purge operation and document that ordinary SQLite deletion is not guaranteed secure physical erasure.
- [ ] **SEC-08 — SHOULD:** Use restrictive file permissions and honor existing harness security policy. Treat local index files as sensitive copies of repository data.

## 11. Configuration and proposed defaults

Values below are initial engineering targets, not measured performance claims. Adapt names and format to the existing harness.

```toml
[rag]
enabled = false
mode = "tool_only"
database_path = "rag.sqlite"
respect_gitignore = true
max_file_bytes = 1048576

[rag.embedding]
device = "cpu"
model = "<selected-pinned-code-capable-model>"
batch_size = 16
max_cpu_threads = 2

[rag.index]
debounce_ms = 1000
chunk_target_tokens = 384
chunk_max_tokens = 512

[rag.retrieval]
strategy = "hybrid"
vector_candidates = 30
lexical_candidates = 30
top_k = 8
rrf_k = 60
max_context_tokens = 3000
auto_retrieval_timeout_ms = 1500

[rag.telemetry]
local_metrics_enabled = true
log_source_content = false
```

The model-specific effective token limit must account for metadata and instruction prefixes. Initial indexing is asynchronous; automatic retrieval must not block an agent indefinitely while the index is being built.

## 12. Performance and resource targets

- [ ] **PERF-01 — MUST:** Measure cold/warm model startup, embedding throughput, initial indexing duration, incremental update latency, query embedding latency, vector/lexical retrieval latency and end-to-end retrieval latency separately.
- [ ] **PERF-02 — MUST:** Record CPU, peak RSS, disk usage, index size and foreground responsiveness on documented CPU-only hardware.
- [ ] **PERF-03 — MUST:** Benchmark representative repositories and at least 1k, 10k, 50k and 100k chunks where practical.
- [ ] **PERF-04 — MUST:** Demonstrate zero document embedding recomputation on an unchanged restart and zero recomputation for unchanged embedding inputs after an isolated edit.
- [ ] **PERF-05 — SHOULD:** Target warm p95 end-to-end retrieval latency below 1 second for a 50k-chunk workspace and p95 convergence below 3 seconds for an isolated small saved edit on reference hardware. Report misses and tune rather than treating these as universal guarantees.
- [ ] **PERF-06 — MUST:** Bound automatic retrieval latency and background resource consumption with configurable limits and graceful fallback.

## 13. Evaluation and A/B benchmarking

- [ ] **EVAL-01 — MUST:** Provide reproducible configurations for A: existing grep/read baseline; B: baseline + FTS; C: baseline + semantic retrieval; D: baseline + hybrid retrieval; E: hybrid + selective automatic context injection.
- [ ] **EVAL-02 — MUST:** Use the same LLM revision, agent settings, initial repository snapshot, task instructions, tool permissions and budgets across variants.
- [ ] **EVAL-03 — MUST:** Evaluate real coding tasks with test-based success criteria: bug fixes, feature modifications, cross-file refactors, unfamiliar code localization and exact-symbol lookup. Include tasks where retrieval is unnecessary.
- [ ] **EVAL-04 — MUST:** Reset workspaces between runs, isolate caches as appropriate, record cold/warm conditions and repeat stochastic tasks. Prevent benchmark solutions from entering the index.
- [ ] **EVAL-05 — MUST:** Report task success rate, input/output/cached tokens, model requests, tool calls, time to first edit, total duration, cost per successful task, and index maintenance overhead.
- [ ] **EVAL-06 — MUST:** Measure Recall@K and MRR or nDCG on labeled localization queries. Report retrieval metrics separately from actual coding-task success.
- [ ] **EVAL-07 — MUST:** Report paired differences, sample sizes, variance or confidence intervals where feasible, and failures by task category. Do not claim universal improvement from a small sample.
- [ ] **EVAL-08 — SHOULD:** Start with at least 30 representative tasks, multiple runs per variant, and optionally add SWE-bench tasks for external comparison.
- [ ] **EVAL-09 — MUST:** Keep baseline and RAG telemetry comparable. Count injected context tokens and embedding/indexing costs rather than treating retrieval as free.

### Proposed rollout gate

Enable automatic retrieval by default only after evaluation demonstrates no material loss in task success and a meaningful improvement in token consumption, elapsed time or cost per successful task. A provisional target is at least 15% lower median input tokens or cost per successful task with no observed material success-rate regression. Define the non-inferiority margin and adequate sample size before formal evaluation; do not interpret a small inconclusive test as proof of equivalence.

## 14. Observability

- [ ] **OBS-01 — MUST:** Emit local structured metrics for indexing events, cache hits/misses, changed chunks, queue depth, query latency, candidate counts, injected tokens, fallback reasons and retrieval mode.
- [ ] **OBS-02 — MUST:** Distinguish indexing cost from per-query cost and correlate retrieval events with agent task IDs without logging source by default.
- [ ] **OBS-03 — SHOULD:** Provide a status command or existing harness UI showing index readiness, model, last sync, file/chunk counts, disk size and errors.
- [ ] **OBS-04 — SHOULD:** Provide a debug command that explains why a result was retrieved, and why automatic retrieval was used or skipped.

## 15. Acceptance tests

| Test | Expected outcome |
|---|---|
| Initial repository scan | Searchable vector and lexical records; exclusions honored |
| Unchanged restart | Existing index reused; zero document embedding calls |
| Edit one function | Only changed embedding inputs recomputed; other vectors reused |
| Insert lines above unchanged function | Line metadata refreshed; unchanged input vector reused |
| Rename or delete file | No stale paths or orphaned search records |
| Branch switch while harness is offline | Startup reconciliation restores current index |
| Rapid concurrent edits | Latest source wins; no partially committed file index |
| Crash during indexing | Consistent prior state or recoverable rebuild |
| Change model or chunker version | Incompatible vectors never queried together |
| Newly ignored secret file | Active records and affected cache entries purged; no retrieval |
| Two workspaces with similar code | No unauthorized cross-workspace results |
| Semantic paraphrase query | Relevant code retrieved in labeled evaluation |
| Exact identifier query | Lexical/grep path remains available |
| No relevant results or slow retrieval | Existing agent workflow continues |
| RAG disabled | Baseline context assembly unchanged; no background RAG work |
| Offline operation | Indexing and retrieval work without network after provisioning |
| Retrieved malicious comment | Treated as data; agent instructions unchanged |
| Token budget exceeded | Context truncated by ranked whole chunks or safe bounded excerpts |

## 16. Delivery phases

1. **Foundation:** Inspect harness interfaces, SQLite runtime, extension loading, FTS5 availability, native platforms and model runtime. Produce an architecture decision record.
2. **MVP:** Local embedding provider, persistent schema, deterministic chunking, initial scan, incremental synchronization, semantic and lexical search, hybrid ranking, agent tool and feature flag.
3. **Reliability:** Crash recovery, exclusions, workspace isolation, cache limits, resource controls, status reporting and integration tests.
4. **Evaluation:** A/B runner, local metrics, representative benchmark suite and CPU performance report.
5. **Selective automation:** Automatic context gating, context budgets, deduplication, latency fallback and rollout based on measured results.
6. **Optional optimization:** Graph retrieval, reranking, quantization, ANN indexing, Merkle trees and external MCP adapter only where justified.

## 17. Definition of done

- [ ] All MUST requirements and acceptance tests pass, or explicitly documented exceptions are approved.
- [ ] Native installation works on the harness's supported platforms without Docker or GPU.
- [ ] Existing agent data and baseline workflow remain unaffected when RAG is disabled.
- [ ] Indexing and retrieval are local, persistent, incremental, bounded and recoverable.
- [ ] Hybrid search and agent integration are documented with reproducible examples.
- [ ] Benchmarks include baseline comparisons and clearly distinguish measured findings from hypotheses.
- [ ] Setup, model licensing, configuration, migration, rebuild, purge, troubleshooting and known limitations are documented.

## 18. References and implementation notes

- SQLite FTS5: https://sqlite.org/fts5.html
- SQLite WAL: https://sqlite.org/wal.html
- sqlite-vec: https://github.com/asg017/sqlite-vec
- Tree-sitter: https://tree-sitter.github.io/tree-sitter/
- ONNX Runtime: https://onnxruntime.ai/
- Cursor indexing architecture: https://cursor.com/blog/secure-codebase-indexing
- SWE-bench: https://www.swebench.com/
- RepoCoder: https://aclanthology.org/2023.emnlp-main.151/

These are implementation and evaluation references, not evidence that this proposed system achieves a particular improvement. Confirm current library APIs, platform support, model licensing and native packaging against the actual harness before selecting dependencies.

### Open decisions

The harness source, implementation language, supported operating systems, repository sizes and target CPU were not provided. Model selection, vector-extension version, physical schema, exact integration points and performance thresholds therefore remain provisional. The implementation should resolve these during the foundation phase, without replacing the harness's existing architecture unnecessarily.
