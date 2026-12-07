# TypeScript cross-file fixtures

Five standalone tasks supplement the original `ts-tag-counts` fixture. Each task has two editable TypeScript modules and a `TASK.md` prompt. The external tests, starters and reference fixes are SHA-256 pinned in `pins.json` and are not exposed in the prepared candidate directory.

| Task | Change |
| --- | --- |
| `cart-discounts` | Normalize voucher codes and discount only the eligible subtotal. |
| `digest-routing` | Canonicalize topics and deduplicate matching, unpaused subscriptions in order. |
| `reading-progress` | Clamp chapter counts and report page-weighted book progress. |
| `room-bookings` | Handle half-open intervals and filter conflicting bookings. |
| `stock-transfer` | Subtract reservations and allocate from eligible bins in priority order. |

From the repository root, using Python 3.9+ and Node.js 24.18.1:

```sh
npm ci --prefix benchmark/coding/tooling --ignore-scripts --no-audit --no-fund
python3 benchmark/coding/crossfile/selftest.py
```

The self-test rejects the starter and both one-file fixes for each task after successful compilation, accepts the full fix, rejects a candidate-supplied test, and detects tampering with a pinned external test. It also checks that grading does not mutate the candidate files.

To prepare and grade one task separately:

```sh
run_dir=$(mktemp -d)
python3 benchmark/coding/crossfile/grader.py prepare cart-discounts "$run_dir/candidate"
# Give the candidate only this directory and its TASK.md. Apply candidate edits there.
python3 benchmark/coding/crossfile/grader.py grade cart-discounts "$run_dir/candidate"
```

`prepare` does not overwrite an existing directory. `grade` reports JSON and returns 0 for accepted changes, 1 for rejected changes, and 2 for harness errors. It copies only the designated TypeScript sources to a scratch directory, compiles them in strict mode with the existing locked TypeScript 5.9.3 install, and runs its own Node tests there. Scratch execution is not a security sandbox; isolate untrusted submissions at the OS or container level.
