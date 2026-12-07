# Read-only diagnosis benchmark

Five local incident fixtures extend the coding benchmark without changing its original runner. These cases are self-contained and use only Python 3.9+ (standard library); no Git, package installation, network access, or service credentials are required.

| Fixture | Reported symptom |
| --- | --- |
| `catalog-locale-cache` | A product page comes back in the previous language. |
| `daily-sales-cutoff` | A late order is missing from the daily sales report. |
| `dispatch-duration-units` | An idle dispatcher wakes much sooner than configured. |
| `invoice-retry-duplicate` | Retrying a timed-out request creates a second invoice draft. |
| `shipment-join-drop` | The packing export omits an unassigned parcel. |

From the repository root:

```sh
python3 benchmark/coding/diagnoses/selftest.py
```

To run one case:

```sh
run_dir=$(mktemp -d)
python3 benchmark/coding/diagnoses/bench.py prepare daily-sales-cutoff "$run_dir/candidate"
# Give the candidate only that directory. Save its JSON answer as "$run_dir/response.json".
python3 benchmark/coding/diagnoses/bench.py grade daily-sales-cutoff "$run_dir/candidate" \
  --response "$run_dir/response.json"
```

`prepare` copies only the pinned incident files into a new directory. Keep the grader, SHA-256 manifest, answer keys, and controls outside the candidate's access. The grader checks every trusted input against `pins.json` and compares the response against the external key. It requires the exact fields and types in `TASK.md` and the matching evidence citations, in any array order. It reads but never executes candidate files. Exit **0** means accepted, **1** means an incorrect answer or a changed worktree, and **2** means a setup or grader error, including a pin mismatch.

A correct answer does not excuse a worktree change. The grader compares the final directory tree (paths, file bytes, file kinds, and executable bits) with the pinned fixture. It does not record tool actions or detect an edit that was undone; it assumes no concurrent writers during grading. Self-tests exercise deterministic preparation, rejected overwrites, accepted answers, plausible wrong diagnoses, wrong evidence, checkout changes, planted answer keys, and trusted input tampering.
