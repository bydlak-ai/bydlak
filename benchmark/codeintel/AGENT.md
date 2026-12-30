# Agent-in-loop evaluation

This is the third report of the code-intelligence evaluation (R29). It runs Bydlak on real coding tasks in three arms and compares them:

| arm | `code_intel` settings | what the agent gets |
| --- | --- | --- |
| `engine-off` | `enabled: false` | no index, no search tools, no automatic help |
| `tools-only` | `enabled: true, auto_assist: false` | `search_code`, `outline`, `find_symbol` |
| `tools-assist` | `enabled: true, auto_assist: true` | the search tools, plus search hits attached to exploratory `grep` and `find` calls |

Only Bydlak is benchmarked for now. A head-to-head against other harnesses is deferred. The proxy speaks both the Anthropic and OpenAI APIs, so a later comparison can reuse it.

**No paid run without the maintainer's explicit authorization.** Every paid run, pilots included, waits at the spend gate in [`../coding/PROTOCOL.md`](../coding/PROTOCOL.md). The selftests and the dry run below use recorded fixtures and a local fake provider. They make no model calls.

## Layout

| path | what it is |
| --- | --- |
| `harbor/arms.json` | the three arms and the one model block they share (provider, model, reasoning effort, retries, wall time, spend cap) |
| `harbor/bydlak_agent.py` | the adapter: installs Bydlak, prepares the run's HOME, runs one task behind a proxy, exports the trajectory and writes `run.json`; defines the Harbor installed agent when `harbor` is importable |
| `harbor/dryrun.py` | the end-to-end dry run against the fake provider |
| `proxy/proxy.py` | the metering and spend-cap proxy, one per run |
| `proxy/metering.py` | usage parsing (JSON and SSE, Anthropic and OpenAI) and cost |
| `proxy/prices.json` | the pinned price table (USD per million tokens) |
| `proxy/scan.py` | the publish scan for provider keys and run tokens |
| `proxy/fake_provider.py` | a scripted stand-in provider for dry runs |
| `trajectory.py` | tool and automatic-help counts from `bydlak export` JSONL (or ATIF) |
| `agent_report.py` | the report: per-arm tables, paired differences and links to raw trajectories |
| `agent_tasks/tasks.py` | task sets: ContextBench, SWE-bench Pro, Multi-SWE-bench and SWE-rebench subsets, their splits and checkouts |
| `fixtures/agent/` | a recorded `bydlak export` used by the selftests |

## Settings that stay the same across arms (R33)

The arms differ only in `code_intel`, written to `$HOME/.config/bydlak/settings.json` in a fresh HOME for each run. `load_arms` rejects an arm that tries to change anything else. Every arm gets the same environment:

- `BYDLAK_PROVIDER`, `BYDLAK_MODEL`, `BYDLAK_REASONING` and `BYDLAK_LLM_RETRIES` come from the `model` block.
- `BYDLAK_<PROVIDER>_BASE_URL` points at the run's proxy. Bydlak appends `/v1/messages` (Anthropic) or `/chat/completions` (OpenAI); the adapter adds `/v1` for OpenAI.
- `BYDLAK_<PROVIDER>_API_KEY` holds the run's proxy token, a placeholder that is not a provider key.

The child environment is built from an allowlist: PATH, HOME, TMPDIR, the locale, the XDG directories and `BYDLAK_SKILLS_AUTO_UPDATE=false`. No provider key and none of the user's settings, vault or caches can reach Bydlak. The index cache lands in the run's HOME.

The model pin in `arms.json` (`anthropic/claude-opus-5-5`, reasoning `medium`, $5 cap) is a proposal. The maintainer sets the real pins when approving the run matrix. `bydlak.release` must name a published tag before a paid run; the adapter refuses `v0.0.0-unpinned`.

Each run follows these steps:

1. For arms with the engine on, wait for the index (`bydlak index status --wait`). The wait is recorded as `index_seconds`, outside `wall_seconds`, so every arm starts from a ready index.
2. Run `bydlak -once -db RUN/sessions.db -session ID -query TASK` in the task checkout, under `wall_seconds`.
3. Run `bydlak -db RUN/sessions.db export ID` to write `trajectory.jsonl`.
4. Optionally run the grader command (`--grade-cmd`) in the checkout. Exit 0 is accepted, 1 is not, and anything else is recorded as no result.

## The proxy (KTD24)

There is one proxy per run, with a fresh token and the arm's spend cap.

- **Binding.** It binds loopback only. The one exception is a container bridge address named with `--allow-host`; wildcard binds are refused.
- **Token.** Every request must carry the run token as `Authorization: Bearer` or `x-api-key`, or it gets 401. The token is stripped before forwarding.
- **Keys.** The real provider key is read only by the proxy, from `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` (or `--upstream-key-env`), and injected upstream. `HTTP(S)_PROXY` is ignored.
- **Metering.** Usage comes from every response: JSON bodies and SSE streams in both providers' shapes. If a client disconnects mid-stream, the proxy keeps reading the stream so it still records the usage the provider bills. Cost comes from `prices.json`.
  - A request for a model without a pinned price is refused (400).
  - A successful response without usage blocks the run, because spend could no longer be metered.
  - OpenAI streaming requests get `stream_options.include_usage` set.
- **Cap.** Once spend reaches the cap, every further request gets HTTP 402 `spend_cap_reached` with a message saying how much was spent. Requests already in flight complete, so a run can end above the cap by at most what those responses cost; `--reserve-usd` tightens that margin. Bydlak stops on the 402 without retrying.
- **Outputs.** It writes `ledger.jsonl` (one line per request: model, status, usage, cost; no headers or bodies), `totals.json` and `token` (mode 0600).

The proxy also meters requests that the trajectory does not show, such as Bydlak's post-turn memory curation. The report therefore lists **provider requests** (from the proxy) separately from **turns** (agent model calls, from the trajectory).

Standalone, for a harness the adapter does not start itself:

```sh
python3 proxy/proxy.py serve --provider anthropic --cap-usd 5 --out-dir RUN/proxy
# → {"url": "http://127.0.0.1:PORT", "token_file": "RUN/proxy/token", ...}
```

### Prices

`proxy/prices.json` keys entries by `provider/model`. Each entry gives `input`, `output`, `cache_read` and `cache_write` in USD per million tokens.

- The Anthropic entries are list prices as of the table's `as_of` date.
- The Haiku cache rates are derived from its input price, not quoted. The cache-write rate is the 5-minute rate, which is 1.25 times the input price.
- No OpenAI model is pinned yet.

Confirm every price against the provider's pricing page before a paid run, and update `as_of`.

## Publish scan

Raw trajectories, grader output and run logs go out as release assets, not git. Before publishing, scan the run directories:

```sh
python3 proxy/scan.py RUNS_DIR
```

It blocks (exit 1) on any of these:

- provider-key prefixes: `sk-ant-`, `sk-proj-`, `sk-or-`, classic `sk-` keys, `AIza`, `hf_`;
- any run token, from `--token`, `--token-file`, or a `token` file found under a scanned directory;
- the value of any provider-key environment variable set in the scanning shell.

Hits are printed redacted. Never publish `token` files.

## Task sets and splits

Task metadata is fetched by script from the Hugging Face datasets server into the gitignored cache (`.cache/raw/agent/`). Nothing from these datasets is committed. Large fields such as patches and test logs are dropped, and `meta.json` records the dataset revision that was read.

```sh
python3 agent_tasks/tasks.py fetch swe-rebench            # also: contextbench, swe-bench-pro, multi-swe-bench
python3 agent_tasks/tasks.py load swe-rebench --limit 50  # stable seeded subset, optionally --language L
python3 agent_tasks/tasks.py split swe-rebench swe-bench-pro --name agent-v1   # once, before any tuning
python3 agent_tasks/tasks.py verify-split splits/agent-v1.json
python3 agent_tasks/tasks.py prepare --source swe-rebench --task swe-rebench/ID --dest RUN/task
```

`prepare` makes a fresh git checkout at the task's base commit, because the engine indexes git repositories by default. It writes `instruction.txt` beside the checkout.

Subsets keep the first N tasks in a seeded hash order. When a dataset grows, only some earlier picks are displaced. Splits reuse `splits/split.py`: the dev / held-out assignment comes from a hash of each task ID, repos listed as `heldout-repo` in `repos.json` go wholly to held-out, and the split records a content hash. Tune on dev only. The report shows held-out results separately (R32).

Each task's `grader` names its dataset and instance ID for that dataset's own SWE harness. ContextBench tasks also carry their gold context, and ContextBench's own evaluator scores trajectories. Wiring those graders to `--grade-cmd` is per-dataset work that has not been done yet.

## Running

### Dry run (no model, no key)

```sh
go build -tags codeintel -o /tmp/bydlak-eval ./cmd/bydlak
python3 benchmark/codeintel/harbor/dryrun.py --binary /tmp/bydlak-eval --out /tmp/agent-dryrun [--provider openai]
```

The dry run does the following:

1. Builds a small toy git repo.
2. For each arm, clones it fresh and starts a proxy in front of `fake_provider.py`, using the made-up prices in `proxy/fixtures/prices-test.json`.
3. Runs the binary once per arm. The fake provider's script is: `grep` for a phrase not in the code, then `search_code` (or `find` when that tool is not offered), then an answer.
4. Exports the trajectories, runs the publish scan, and renders the report into `OUT/report/`.

### One paid run (after authorization)

```sh
export ANTHROPIC_API_KEY=...   # read by the proxy only
python3 benchmark/codeintel/harbor/bydlak_agent.py run --arm tools-assist --version vX.Y.Z \
  --task-id swe-rebench/ID --repo RUN/task/repo --instruction-file RUN/task/instruction.txt \
  --out RUNS/tools-assist/ID/r0 [--grade-cmd CMD]
```

Each run directory holds:

- `run.json`, the record the report reads;
- `trajectory.jsonl`;
- `proxy/{ledger.jsonl,totals.json,token}`;
- the agent's, index wait's and grader's stdout and stderr;
- `home/`, the run's HOME.

Do not publish `home/` or `proxy/token`.

### A pilot (many runs, one total cap)

```sh
set -a; source benchmark/codeintel/.env; set +a   # gitignored; key read by the proxies only
python3 benchmark/codeintel/harbor/pilot.py run --source swe-rebench --split benchmark/codeintel/splits/agent-v1.json \
  --limit 40 --version vX.Y.Z --upstream "$CODEINTEL_OPENAI_UPSTREAM" \
  --cap-total-usd "$CODEINTEL_CAP_TOTAL_USD" --jobs 3 --out RUNS
```

- Tasks are the split's dev tasks in seeded order, so a smaller pilot is a prefix of a larger one.
- The queue is task-major, with each task's arm order shuffled by seed: a pilot stopped early still leaves whole, paired tasks.
- A run starts only while spent + (running + 1) x the per-run cap stays within the total cap.
- Each run works on its own copy of the task checkout. Its diff is saved as `patch.diff` for grading later with the dataset's own harness; the copy is then removed.
- Rerunning the same command resumes: runs with a `run.json` are skipped. `pilot.jsonl` logs every start and end.

### Harbor

`BydlakInstalledAgent` (in `harbor/bydlak_agent.py`) implements Harbor's `BaseInstalledAgent`:

- `install` downloads the pinned release inside the task environment and checks it against `checksums.txt`.
- `run` writes the arm's settings, waits for the index, runs `bydlak -once` and exports the trajectory to `/logs/agent/`.
- `populate_context_post_run` summarizes the trajectory and copies the proxy totals into the agent context.

Start the run's proxy on the host's bridge address (`proxy.py serve --host 172.17.0.1 --allow-host 172.17.0.1 ...`). Then pass `proxy_url`, `proxy_token_file` and `proxy_out_dir` as agent kwargs. This path is written against Harbor's documented interface but has not been run, because Harbor is not installed here. The plain runner above needs only the standard library.

## Report

```sh
python3 benchmark/codeintel/agent_report.py --runs RUNS --out-dir reports/<release>/agent \
  [--split splits/agent-v1.json] [--link-base https://github.com/bydlak-ai/bydlak/releases/download/<tag>/agent-runs]
```

**Per arm.** Means over tasks with 95% percentile-bootstrap intervals for:

- solve rate (accepted over graded tasks) and cost per accepted task;
- cost, input and output tokens, turns and provider requests;
- wall time and tool calls;
- `search_code` share and automatic-help attachments.

Repetitions of a task are averaged before these means are taken.

**Against `engine-off`.** Paired bootstrap intervals for the continuous metrics, and McNemar's exact test on per-task solve outcomes: discordant counts and a two-sided p. Averaged repetitions are rounded to a single per-task outcome for this test.

**Runs table.** Every run links to its raw trajectory, by relative path or under `--link-base`.

The report applies no thresholds and uses no verdict wording (R35); rendering fails if its own prose contains a verdict word. Tool counts and automatic-help attachments come from the trajectories: each tool result with `Details["codeintel_assist"]` counts as one attachment (KTD23). Tokens and cost come from the proxy.

## Selftests

These run in CI (the `coding-benchmark` job) and use only fixtures and local stubs:

```sh
python3 benchmark/codeintel/proxy/selftest.py       # usage and cost totals, cap, token, binding, publish scan
python3 benchmark/codeintel/agent_selftest.py       # trajectory counts, McNemar and paired bootstrap, report
python3 benchmark/codeintel/harbor/selftest.py      # arm settings, shared model settings, release check, one run end to end
python3 benchmark/codeintel/agent_tasks/selftest.py # loaders, fetch paging, subsets, splits, checkout
```

The proxy fixtures are hand-written in the providers' documented response shapes, with made-up numbers. The trajectory fixture is a real `bydlak export` from the tagged binary driven by the fake provider. Its system prompt and tool descriptions are trimmed, and its checkout path is replaced.

## Known gaps

- Bydlak has no knob for its agent-loop step limit (the engine default of 50 applies to every arm) or for post-turn memory curation. Curation is an extra provider call after each turn. With `-once` it can race process exit, so the proxy counts it in some runs and not others.
- The four task-set graders are not wired to `--grade-cmd` yet.
- The Harbor adapter has not been run.
