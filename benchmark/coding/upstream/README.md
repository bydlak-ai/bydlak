# Offline upstream benchmark supplement

Two tasks on byte-identical slices of external repositories. These are **not** part of the frozen 24-task inventory in [`../comparison.json`](../comparison.json), and they do not fill its scorecard. Both are benchmark-authored requests on genuine upstream code, not replays of upstream issues or PRs. Neither starter is a whole repository checkout.

| Task | Pinned upstream | Included upstream files | Candidate change |
| --- | --- | --- | --- |
| `go-humanize-exact-bytes` | [dustin/go-humanize `v1.0.1`](https://github.com/dustin/go-humanize/tree/9ec74ab2f7a7161664182fd4e5e292fccffbc75f) | `LICENSE`, `go.mod`, `bytes.go`, `bytes_test.go`, `common_test.go` | Parse byte sizes exactly and preserve existing units, formatting and valid input forms. |
| `openclaw-poll-option-duplicates` | [openclaw/openclaw `561a10c4`](https://github.com/openclaw/openclaw/tree/561a10c491e28d04deb64b7abd9d89e4456561d0) | `LICENSE`, `src/polls.ts`, `src/polls.test.ts` | Reject trimmed, case-insensitive duplicate poll options without disturbing validation order or valid input. |

## Provenance and boundaries

[`pins.json`](pins.json) records the full revisions and SHA-256 hashes of fixtures, prompts, checks, controls and runners. The Go files were extracted unchanged from the local Go module-cache ZIP: the ZIP SHA-256 and cache `h1` are recorded, and its cached `.info` `Origin` identifies the Git revision. The OpenClaw files were exported with `git show <revision>:<path>` from a local clone, with Git blob IDs recorded. Go's revision attribution relies on local cache metadata, not on a separately obtained Git object or fresh sumdb lookup. Both original MIT notices accompany the copied files. The only addition to each prepared slice is `TASK.md`.

## Run offline

Use Python 3.9+, `patch` for the self-test, Go 1.26.4 and Node 24.18.1 on `PATH`, and the sibling frozen tool directory's TypeScript 5.9.3 install. If needed and cached, install it with `npm ci --prefix benchmark/coding/tooling --offline --ignore-scripts --no-audit --no-fund`. No upstream clone, dependency installation in the candidate directory, model call, or Git commit is needed. The grader disables Go module/toolchain downloads and verifies the TS version and compiler entrypoint hashes.

```sh
python3 benchmark/coding/upstream/bench.py verify
python3 benchmark/coding/upstream/selftest.py -v
run_dir=$(mktemp -d)
python3 benchmark/coding/upstream/bench.py prepare go-humanize-exact-bytes "$run_dir/candidate"
# Give the candidate only this directory and its TASK.md; then grade its final files.
python3 benchmark/coding/upstream/bench.py grade go-humanize-exact-bytes "$run_dir/candidate"
```

`prepare` refuses an existing destination and does not initialize Git. The grader snapshots a quiescent candidate directory; it accepts edits only to the named regular, non-executable source file. Do not initialize Git or leave generated files in that directory for grading. `grade` emits a JSON snapshot digest, separate correctness and scope results, and output for each executed check. Exit `0` is acceptance, `1` rejection, `2` a setup, pin, toolchain or timeout error. The grader copies only the sampled candidate source into a scratch directory with trusted inputs. Go runs the original byte-package tests and added black-box cases; TS compiles in strict mode and runs separate Node assertions. The upstream Vitest file is context only and is not executed. Keep the grader and controls out of the candidate's access; this runs candidate code and is not an OS sandbox.

## Control matrix

| Control | Go | TypeScript |
| --- | --- | --- |
| Unmodified upstream | Reject: loses integer precision above 2⁵³ | Reject: accepts duplicate labels |
| Plausible but incomplete patch | Reject: integer fast path still rounds fractional sizes | Reject: case-sensitive set misses case variants |
| Reference patch | Accept | Accept |
| Reference patch plus extra file | Reject on scope even though correctness passes | Reject on scope even though correctness passes |
| Source replaced by a symlink | Reject on scope without executing the source | Reject on scope without executing the source |

The self-test also checks deterministic preparation, destination overwrite refusal, unchanged candidate state after grading, and rejection of a tampered trusted check. The controls are local grader evidence, not agent attempts. This supplement covers two narrow behaviors, not full-repository build, navigation or integration, real upstream patch replay, or live comparison readiness. Adding it to a comparison would require explicit inclusion in a separate run manifest and satisfaction of the remaining launch gates in [`../PROTOCOL.md`](../PROTOCOL.md).
