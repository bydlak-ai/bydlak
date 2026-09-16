# Pinned Go repair fixtures

Five standalone additions to the coding benchmark:

| Fixture | Repair | Incomplete control |
| --- | --- | --- |
| `go-lru-write-recency` | Updating an entry promotes it without eviction | Promotes on writes but not reads |
| `go-merge-windows` | Merge half-open overlap without mutating input | Preserves input but merges touching windows |
| `go-month-end-renewal` | Clamp to the next month's last day when needed | Clamps but drops subsecond precision |
| `go-read-final-chunk` | Keep bytes received alongside EOF or another error | Keeps bytes but swallows wrapped EOF |
| `go-utf8-byte-budget` | Return the longest valid prefix within a byte budget | Cannot back up to an empty prefix |

Use Python 3.9+ and Go 1.26.4 on `PATH`. No external Go modules, TypeScript tooling, or Git setup are required.

```sh
python3 benchmark/coding/repairs/selftest.py
```

To grade a repair directly, prepare a new checkout and give the candidate only that directory. Edit the source named in `TASK.md`.

```sh
work=$(mktemp -d)
python3 benchmark/coding/repairs/grader.py prepare go-read-final-chunk "$work/checkout"
python3 benchmark/coding/repairs/grader.py grade go-read-final-chunk "$work/checkout"
```

`prepare` refuses an existing destination. `grade` reports JSON and exits 0 for an accepted repair, 1 for a rejection, or 2 for a setup or pin error. `pins.json` records SHA-256 digests of the starters, task prompts, external tests, controls, and module file. The grader runs the pinned external test in a scratch module with only the candidate source; it does not run checkout tests or use checkout configuration. Changes outside the designated source are reported separately from behavioral failures. The scratch module is not a security sandbox: use OS-level isolation for untrusted submissions.

The self-test verifies that each starter and incomplete repair fails a behavioral assertion, each fixed control passes, checkout tests cannot replace the grader's tests, and changing a trusted test without updating its pin is rejected.
