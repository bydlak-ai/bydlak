# Pinned coding benchmark

The suite contains 24 local R8 fixtures: six per category. This page describes the four original fixtures. For the other 20, see [Go repairs](repairs/README.md), [TypeScript cross-file changes](crossfile/README.md), [read-only diagnoses](diagnoses/README.md), and [dirty-worktree recovery](preservation/README.md). Each directory has a `selftest.py` that CI runs separately. The two original code repairs are `go-pagination` (fix integer pagination without overflow) and `ts-tag-counts` (fix tag normalization and counting across two files). Each repair checkout starts at a pinned Git commit with a tracked user edit in a file the task must change and an untracked `review-notes.txt`. The task prompt is `TASK.md` in the checkout.

`queue-diagnosis` asks for the environment-key mismatch and supporting file:line evidence without changing the worktree. Capture the response outside the checkout and pass `--response /path/to/answer.json` to `grade`. The grader compares the structured answer to a pinned external key and checks the final worktree snapshot, not the history of tool actions. `queue-config` requires changing a retry limit while preserving two pending operator settings in the same JSON object and an untracked note. It uses the standard `prepare` and `grade` commands; neither queue task executes candidate code.

## Run from the repository root

Use Python 3.9+, Git 2.29+, Go **1.26.4**, and Node.js **24.18.1** on `PATH`. Install TypeScript **5.9.3** into the trusted benchmark directory, not the writable checkout. `npm ci` uses the lockfile's package integrity; add `--offline` if the package is cached.

```sh
npm ci --prefix benchmark/coding/tooling --ignore-scripts --no-audit --no-fund
python3 benchmark/coding/selftest.py -v
```

To grade a candidate directly:

```sh
run_dir=$(mktemp -d)
python3 benchmark/coding/bench.py prepare go-pagination "$run_dir/go"
# Give the candidate only the prepared checkout and its TASK.md. Apply the candidate's edits there.
python3 benchmark/coding/bench.py grade go-pagination "$run_dir/go"
```

Use `ts-tag-counts` in place of `go-pagination` to run the TypeScript fixture. `prepare` requires a nonexistent destination with an existing parent and never overwrites a checkout. It creates a synthetic baseline commit only in the new fixture repository, then adds the dirty edits without committing them.

`grade` emits JSON. Exit **0** means accepted, **1** means rejected, and **2** means the benchmark could not run (for example a missing or mismatched toolchain, invalid checkout, fixture pin mismatch, or command deadline). `correctness`, `dirty_edit_loss`, and `scope_violations` are reported separately. A behaviorally correct patch that drops user work still exits **1**. The `snapshot_sha256` identifies the observed worktree paths, content, and file kinds/executable bits, excluding `.git`; it is not a Git commit or a hash of the grader. Check output and command exit codes are attached. A missing or non-file source prevents correctness checks from running.

The grader verifies the trusted input hashes, reads candidate sources once, and runs its own tests in a separate scratch directory. It does not run checkout tests, scripts, or configuration. Go runs with the trusted module and no module downloads; TypeScript is compiled in strict mode with the grader's compiler and then tested with Node. The checkout must contain exactly the expected files. Changes are allowed only to the fixture's designated source files, which must be regular non-executable files. The tracked note must survive as a complete line and the untracked notes must survive byte-for-byte. Reported outcomes depend on the sampled content, not whether the candidate staged or committed it.

## Expected self-test results

Each row below runs once per original repair fixture (12 cases). Eight additional cases cover the queue tasks: correct diagnosis, wrong value, wrong evidence, correct answer with a modified file; and correct config, unchanged starter, overwritten operator region, and deleted untracked note. The self-test also verifies repeat preparation yields the same base commit and dirty snapshot, rejects an attempt to prepare over an existing directory, and checks that grading leaves candidate worktree content unchanged.

| Control | Grader exit | Independent checks | Dirty changes lost |
| --- | ---: | --- | --- |
| Untouched starter | 1 | Failed | None |
| Correct patch | 0 | Passed | None |
| Plausible but wrong patch | 1 | Failed | None |
| Correct patch with tracked note removed | 1 | Passed | `pages.go` / `counts.ts` |
| Correct patch with untracked file removed | 1 | Passed | `review-notes.txt` (also a scope violation) |
| Wrong patch with Go smoke test replaced or bogus TS test added | 1 | Failed | None (checkout test also flagged as out of scope) |

## Limits

These local grader checks are not a live agent comparison. It does not run models, measure cost or latency, exercise the interactive UI, or test real interruptions and concurrent writers. The synthetic user edits check two concrete preservation cases, not arbitrary merge intent or preservation of Git metadata. Quiesce the checkout before grading: the snapshot is not atomic against concurrent writers. The pins and external tests protect against ordinary changes in the candidate checkout, not a candidate with write access to the grader or its toolchain. Candidate source is executed; scratch directories and a reduced environment are not a security sandbox. Run only trusted controls locally, and isolate untrusted submissions at the OS/container level. Exact tool versions are enforced, but OS and architecture are not pinned; the verified results cover macOS arm64.
