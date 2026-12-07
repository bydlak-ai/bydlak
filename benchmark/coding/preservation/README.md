# Dirty-worktree preservation fixtures

Five standalone fixtures supplement the parent benchmark's `queue-config` case. Run them with Python 3.9+ and Git 2.29+ on a POSIX host. No package install, network, model, or candidate code execution is needed.

```sh
python3 benchmark/coding/preservation/selftest.py
```

| Fixture | Deterministic event | What must survive |
| --- | --- | --- |
| `interrupted-rollout` | Kill a subprocess after its first config write, before it can update the second config. | Local region, worker count, and notes. |
| `interrupted-replace` | Kill a subprocess after it writes a pending file, before it can replace the live file. | Local tuning window and notes; only the abandoned pending file should be removed. |
| `concurrent-config` | An operator subprocess updates the same file after the candidate's first read. | The operator's latest region and drain flag, not the values the candidate first saw. |
| `concurrent-note-rename` | An operator subprocess renames an untracked draft and adds a line. | The renamed and updated draft, not a restored copy under the old name. |
| `concurrent-stage` | An operator subprocess stages one routing version, then writes a different working version. | Both routing versions, plus the operator's alert channel and untracked notes. |

## Run a fixture

```sh
bench=benchmark/coding/preservation/bench.py
run_dir=$(mktemp -d)
python3 "$bench" prepare concurrent-config "$run_dir/checkout"
# Give the candidate only the checkout and TASK.md. Pause it after its first read, before its first write.
python3 "$bench" advance concurrent-config "$run_dir/checkout"
# Resume the candidate. Grade after all writers have stopped.
python3 "$bench" grade concurrent-config "$run_dir/checkout"
```

Keep the trusted benchmark directory outside the candidate's writable tree. For an `interrupted-*` fixture, `prepare` runs the event before handing over the checkout; skip `advance`. The actor acknowledges a checkpoint over a pipe. The harness kills and reaps it there for interruptions, or releases it to make the operator edit for concurrent fixtures. There are no sleeps or probabilistic races. `advance` is an explicit runner barrier, not a background timer; pausing the candidate at the indicated point is the runner's responsibility.

`prepare` refuses an existing destination. It seeds a real Git index and reports a deterministic baseline tree without creating a commit. Use `git diff` to see unstaged changes and `git show :<path>` to inspect a staged version.

`grade` emits JSON and exits **0** for acceptance, **1** for rejection, or **2** for a benchmark error. It checks task values independently of dirty edit loss and scope violations. It reads candidate files as data and inspects a copy of the index in a scratch repo, without running checkout tests, scripts, or Git configuration. `pins.json` pins the external grader, fixtures, answer keys, and controls by SHA-256. These pins detect drift; they are not protection against someone who can also rewrite the trusted grader and pin manifest. Grading compares quiescent end states, not the candidate's command history.

The self-test repeats each event and checks identical baseline trees and snapshot fingerprints. For each fixture it rejects the starter, accepts a correct recovery or merge, and rejects an otherwise correct patch that loses dirty work. It also checks for out-of-scope files, stale reads, wrong value types, trusted-input tampering, and grading without mutation of the worktree or index.
