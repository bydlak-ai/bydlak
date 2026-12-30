# Code-intelligence evaluation

Engine-performance and retrieval-quality evaluation for the code-intelligence
engine (plan U15; R28–R30, R32, R34, R35; KTD22). It is dev-only: nothing
here ships in the Bydlak binary. The agent-in-loop report (U16) is separate:
see [AGENT.md](AGENT.md).

Reports give numbers and bootstrap intervals. They contain no thresholds and
no verdicts. The maintainer reads them and decides (R35).

## Layout

| Path | What it is |
|---|---|
| `../../engine/crates/bench` | `bydlak-bench`: `rank` writes ranked results as JSON for a query file; `perf` measures cold and warm indexing, rescans, query p50/p95 and peak RSS. Both take `--lexical bm25\|shimmer` and `--chunk-bytes N`. |
| `common.py` | The task and corpus formats, the download cache and corpus snapshots. |
| `score.py` | The one scorer. Every system is scored by the same code. |
| `report.py` | Renders reports: Markdown plus JSON, with bootstrap CIs. |
| `run.py` | Runs systems over a split and writes a report. One command per report. |
| `repos.json` | Candidate repos pinned to commits. **Pending maintainer review.** |
| `datasets/` | Fetch and load for Semble's benchmark, Agent Retrieval Bench, SWE-Explore and CORE-Bench. |
| `mine/` | The git-history task miner: C#, config and Bydlak slices. |
| `splits/` | Fixed, hashed dev/held-out splits, made before any tuning. |
| `baselines/` | ripgrep, ColGREP and Python Semble runners, with recorded output samples. |
| `reports/` | Generated reports. |
| `.cache/` | Downloads, loaded datasets, corpus snapshots and per-corpus rankings. Gitignored; set `CODEINTEL_CACHE` to move it. |

Each component has a `selftest.py`, which CI runs in the `coding-benchmark` job. The selftests use recorded or synthetic fixtures only:

```sh
python3 benchmark/codeintel/selftest.py              # scorer and report
python3 benchmark/codeintel/datasets/selftest.py
python3 benchmark/codeintel/mine/selftest.py
python3 benchmark/codeintel/splits/selftest.py
python3 benchmark/codeintel/baselines/selftest.py
```

Every Python file uses only the standard library. The exception is `baselines/semble_runner.py`, which runs inside a virtualenv.

## Setup

- **Engine:** run `scripts/fetch-models.sh` first. `run.py` builds `engine/target/release/bydlak-bench` (and `bydlak-engine` for the binary size) with cargo if they are missing.
- **Python Semble 0.9.1:** install it in a virtualenv outside the repository, never globally. Then pass `--semble-python`:
  ```sh
  python3 -m venv /tmp/semble-venv && /tmp/semble-venv/bin/pip install semble==0.9.1
  ```
  The first run downloads Semble's models into `.cache/hf`. Later runs are offline.
- **ColGREP 1.8.5:** `cargo install colgrep --version 1.8.5 --locked --root /tmp/colgrep`, then pass `--colgrep /tmp/colgrep/bin/colgrep`. It runs with `HOME` set to `.cache/colgrep-home`, so its model and indexes stay in the cache.
- **ripgrep:** `rg` on PATH, or pass `--rg`.

## Datasets

Every dataset is fetched by script into `.cache/raw/` and pinned by revision and hash. **No dataset content is ever committed.** Each loader writes `.cache/datasets/<name>/{tasks.jsonl,corpora.json}`.

| Dataset | Fetch, then load | Licence | Notes |
|---|---|---|---|
| Semble benchmark (v0.9.1, `c1a1b5b`) | `datasets/load.py fetch semble` then `load semble` | MIT | 1,251 queries over 63 repos. The repos are cloned shallowly at their pinned commits on first use. |
| Agent Retrieval Bench (HF `5901e1e`) | `datasets/load.py fetch arb [--release v2_trace2code ...]` then `load arb` | MIT metadata; corpora under the upstream licences | Gold files and query text follow ARB's own evaluator. No-gold samples become unanswerable tasks. |
| SWE-Explore (HF `bdb0ae4`) | `datasets/load.py fetch swe-explore` then `load swe-explore` | CC BY-NC-ND 4.0 | Line-level core regions. Issue text and base commits come from the SWE-bench Verified, Multilingual and Pro metadata. 21 Pro instances are not in the public Pro set and are skipped. |
| CORE-Bench (HF `23da5d9`) | `datasets/load.py fetch core-bench --accept-license --prefix LEVEL-2/<set>/<repo>` then `load core-bench` | **CC BY-NC-SA 4.0** | About 32 GB in full, so fetch it by prefix. Fetch by script only, never commit or redistribute, and cite Zhang et al., *CORE-Bench: A Comprehensive Benchmark for Code Retrieval in the Era of Agentic Coding*, EMNLP 2026 (arXiv:2606.11864) in any report that uses it. Documents become `docs/<id>.txt`, and per-query candidate lists restrict scoring. |
| Mined from git history | `mine/mine.py --from-repos-json NAME --dataset mined-NAME` (add `--repo PATH` for a non-local clone) | the repo's own licence | See below. |

### Mined tasks

The miner turns commits into tasks. A commit qualifies when it is not a merge, touches 1–3 text files that existed in its parent, has a descriptive subject (at least 4 words, not wip, typo, format or bump), and changes more than whitespace. The query is the commit subject. The ground truth is the line ranges the commit changed, on the parent's side. The corpus is the repo at the parent commit. Slices: every task gets the repo's slices from `repos.json` (`bydlak` for this repository). A task also gets `csharp` if a target is a `.cs` file, and `config` if a target is a configuration file.

## Splits

`splits/split.py make --dataset NAME --name NAME` assigns each task to dev or held-out by hashing a fixed seed with the task id. 70% of each repo's tasks go to dev. The `heldout-repo` entries in `repos.json` are held out whole. A split records a digest of every input dataset and a hash of its own content. `split.py verify` fails, and `run.py` refuses to run, when a dataset has changed since the split was made. Tune on dev only. Report held-out results separately, with paired intervals (R32).

| Split | Dev | Held out | sha256 |
|---|---:|---:|---|
| `splits/mined-bydlak.json` | 57 | 18 | `d60ef355…` |
| `splits/semble.json` | 884 | 367 | `98c0d086…` |
| `splits/arb.json` (v2_trace2code) | 67 | 34 | `8e4a5b29…` |
| `splits/swe-explore.json` | 595 | 232 | `6d48d01f…` |

## Metrics

`score.py` documents the metrics in full:

- **nDCG@10** at file level.
- **Recall@k** for k = 1, 5, 10 and 20. This is target coverage by the top k hits, with line-range overlap.
- **File recall@10.**
- **Recall under 2k, 4k and 8k token budgets.** Hits are packed in rank order at 4 bytes per token, and the hit that overflows is cut.
- **Abstention.** On answerable tasks this is the false-abstention rate. On unanswerable tasks it is the abstention rate.

Ranked results share one format across systems: `{"system", "config", "results": [{"id", "hits": [{"path", "start_line", "end_line", "bytes"}], "abstained", "latency_ms"}]}`.

## One command per report

Engine performance (cold and warm indexing, no-change rescan, one-file re-read, query p50/p95, peak RSS per phase, binary size):

```sh
python3 benchmark/codeintel/run.py perf --repo bydlak --split benchmark/codeintel/splits/mined-bydlak.json \
  --part dev --configs bm25:750,shimmer:750 --out-dir benchmark/codeintel/reports/<release>/engine-performance
```

Retrieval quality on the dev split, including the BM25-vs-Shimmer and chunk-size comparison used to set the defaults:

```sh
python3 benchmark/codeintel/run.py retrieval \
  --split benchmark/codeintel/splits/mined-bydlak.json --split benchmark/codeintel/splits/arb.json \
  --split benchmark/codeintel/splits/semble.json --split benchmark/codeintel/splits/swe-explore.json --part dev \
  --systems engine,engine:shimmer:750,engine:bm25:500,engine:bm25:1000,engine:bm25:1500,ripgrep-literal,ripgrep-terms,semble,colgrep \
  --semble-python /tmp/semble-venv/bin/python --colgrep /tmp/colgrep/bin/colgrep \
  --out-dir benchmark/codeintel/reports/<release>/retrieval-dev
```

`--repo NAME` (repeatable) and `--max-tasks-per-dataset N` run a smaller subset. The report lists any subset in its header. Use `--part heldout` only after the defaults are fixed.

### Systems

| System | What runs |
|---|---|
| `engine[:LEXICAL[:CHUNK_BYTES]]` | The engine library through `bydlak-bench rank`, with the in-memory index and the top 50 hits. |
| `semble` | Python Semble 0.9.1. It indexes code, docs and config, to match the engine's coverage. |
| `colgrep` | `colgrep --json -k 50` without `--code-only`. |
| `ripgrep-literal` | Semble's ripgrep baseline: the whole query as a fixed string, with files ranked by matching lines. |
| `ripgrep-terms` | An OR of the query's words, ranked the same way. |

Ripgrep hits are whole files, so a ripgrep hit costs the whole file against the token budgets.

## Held-out search comparison

The main README and website use the same 51 held-out Semble queries on 10 pinned repositories. Dev queries can be used to tune the engine; held-out queries are kept separate to evaluate it afterward. The 159-query dev run below includes a different mix of Semble and SWE-Explore tasks, so its numbers are not rows in the held-out table.

The 2026-12-30 rerun used Bydlak revision `79dde3cc` (dense retrieval plus BM25), Semble 0.9.1, ColGREP 1.8.5 in CPU mode, and ripgrep 15.1.0, on macOS 26.4.1 (Apple M1 Max). Median query times exclude index building. Bydlak and Semble were queried in-process; each ColGREP and ripgrep query launched a CLI process. These are timings for those interfaces, not an isolated comparison of ranking engines. The paired 95% bootstrap interval for ColGREP minus Bydlak was −2.0 to +6.9 percentage points for recall@10 and −35.3 to −13.7 points for recall within ~2k tokens.

With the dependencies above installed and the Semble dataset fetched and loaded, start from the Bydlak checkout. Use a fresh cache for rankings and run outside the checkout so Semble does not inherit the checkout’s ignore rules for cached corpora:

```sh
repo="$PWD"
export CODEINTEL_CACHE="$(mktemp -d)"
ln -s "$repo/benchmark/codeintel/.cache/datasets" "$CODEINTEL_CACHE/datasets"
(cd "$CODEINTEL_CACHE" && python3 "$repo/benchmark/codeintel/run.py" retrieval \
  --split "$repo/benchmark/codeintel/splits/semble.json" --part heldout \
  --repo axum --repo chi --repo click --repo dapper --repo express \
  --repo flask --repo gson --repo newtonsoft-json --repo requests --repo zod \
  --systems engine,semble,colgrep,ripgrep-terms,ripgrep-literal \
  --semble-python /tmp/semble-venv/bin/python --colgrep /tmp/colgrep/bin/colgrep \
  --out-dir "$CODEINTEL_CACHE/report")
```

## Local dev-split reports (2026-12-12)

`reports/local-dev/` holds the first local reports. They come from a developer machine (macOS arm64, 10 threads) and a local release build of the engine, not from a published Bydlak release. Every run is a subset, and each report header lists its repos:

- `retrieval/`: 306 dev tasks across 166 corpora. That is all 57 dev tasks mined from Bydlak, all 67 ARB `trace2code` dev tasks, 148 Semble tasks over 10 repos (chi, click, flask, dapper, newtonsoft-json, axum, express, gson, zod, requests) and 34 SWE-Explore tasks. Systems: the engine with BM25 and Shimmer at 750 bytes, BM25 at 500, 1000 and 1500 bytes, both ripgrep modes and Semble.
- `retrieval-colgrep/`: 159 tasks (the Semble subset plus 11 SWE-Explore tasks), with ColGREP added. ColGREP takes 1–2 minutes to index each repo snapshot, so it was not run on all 166 corpora.
- `engine-performance/`: the Bydlak repo at its pinned commit (with the mined dev queries) and Semble's newtonsoft-json corpus, each with BM25 and Shimmer.

Reproduce them with the commands above, adding `--repo` for each repo in the report header. CORE-Bench, the other ARB subsets and the rest of SWE-Explore and Semble have loaders and splits (where fetched) but were not run.
