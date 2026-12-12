#!/usr/bin/env python3
"""The one retrieval scorer every system goes through (R29, KTD22).

Input: a task file and a ranked-results file. A ranked-results file is
``{"system", "config", "results": [{"id", "hits": [hit], "abstained",
"latency_ms"}]}`` with ``hit = {"path", "start_line", "end_line", "bytes"}``,
paths relative to the indexed root. The engine (``bydlak-bench rank``) and
every baseline runner write this format.

Metrics per answerable task (relevant targets = ``relevant`` + ``secondary``):

- ``ndcg@10``: file level. The ranking is reduced to distinct files in
  first-seen order; a file is relevant when it holds a target; binary gain,
  ideal DCG over ``min(10, relevant files)``. File level, so systems that
  return whole files and systems that return chunks are scored alike.
- ``recall@k`` (k = 1, 5, 10, 20): the share of targets covered by the top
  k hits. A hit covers a target when the paths match and, if the target
  has lines, the line ranges intersect.
- ``file_recall@10``: the share of relevant files among the first 10
  distinct files.
- ``budget_recall@2k/4k/8k``: target coverage of the hits that fit in a
  token budget, packed in rank order. Tokens are estimated as bytes / 4. The
  hit that overflows is cut to the lines that fit (a reader stops part-way
  through a file) and packing stops there.
- ``abstained``: whether the system abstained. Unanswerable tasks (no
  targets) score only ``abstained``; for answerable ones it is a false
  abstention. Rankings are scored as returned even when a system abstains.

Exit codes: 0 scored, 2 bad input.
"""

import argparse
import json
import math
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import common  # noqa: E402

K_VALUES = (1, 5, 10, 20)
BUDGETS = {"2k": 2000, "4k": 4000, "8k": 8000}
BYTES_PER_TOKEN = 4
NDCG_K = 10


def path_matches(hit_path, target_path):
    """Equal, or one a suffix of the other at a path boundary (Semble's rule)."""
    a, b = common.norm_path(hit_path), common.norm_path(target_path)
    return a == b or a.endswith("/" + b) or b.endswith("/" + a)


def covers(hit, tgt):
    if not path_matches(hit["path"], tgt["path"]):
        return False
    if "start_line" not in tgt:
        return True
    return not (hit["end_line"] < tgt["start_line"] or hit["start_line"] > tgt["end_line"])


def coverage(hits, targets):
    if not targets:
        return 0.0
    return sum(any(covers(h, t) for h in hits) for t in targets) / len(targets)


def distinct_files(hits):
    seen = []
    for h in hits:
        p = common.norm_path(h["path"])
        if p not in seen:
            seen.append(p)
    return seen


def relevant_files(targets):
    files = []
    for t in targets:
        p = common.norm_path(t["path"])
        if p not in files:
            files.append(p)
    return files


def ndcg(hits, targets, k=NDCG_K):
    rel = relevant_files(targets)
    if not rel:
        return 0.0
    dcg = 0.0
    for i, f in enumerate(distinct_files(hits)[:k]):
        if any(path_matches(f, r) for r in rel):
            dcg += 1.0 / math.log2(i + 2)
    ideal = sum(1.0 / math.log2(i + 2) for i in range(min(k, len(rel))))
    return dcg / ideal


def file_recall(hits, targets, k=10):
    rel = relevant_files(targets)
    if not rel:
        return 0.0
    top = distinct_files(hits)[:k]
    return sum(any(path_matches(f, r) for f in top) for r in rel) / len(rel)


def pack(hits, budget_tokens):
    """The hits a reader gets through within the budget, the last one cut."""
    left = budget_tokens * BYTES_PER_TOKEN
    out = []
    for h in hits:
        size = max(int(h.get("bytes", 0)), 1)
        if size <= left:
            out.append(h)
            left -= size
            continue
        lines = h["end_line"] - h["start_line"] + 1
        keep = int(lines * left / size)
        if keep >= 1:
            out.append(dict(h, end_line=h["start_line"] + keep - 1))
        break
    return out


def score_task(task, result):
    targets = task.get("relevant", []) + task.get("secondary", [])
    hits = list(result.get("hits", [])) if result else []
    cands = task.get("candidates")
    if cands is not None:
        allowed = {common.norm_path(c) for c in cands}
        hits = [h for h in hits if common.norm_path(h["path"]) in allowed]
    row = {"id": task["id"], "dataset": task["dataset"], "repo": task.get("repo", ""),
           "slices": task.get("slices", []), "answerable": bool(targets),
           "abstained": bool(result.get("abstained")) if result else False,
           "missing": result is None,
           "latency_ms": result.get("latency_ms") if result else None}
    if not targets:
        return row
    row["ndcg@10"] = ndcg(hits, targets)
    for k in K_VALUES:
        row[f"recall@{k}"] = coverage(hits[:k], targets)
    row["file_recall@10"] = file_recall(hits, targets)
    for name, budget in BUDGETS.items():
        row[f"budget_recall@{name}"] = coverage(pack(hits, budget), targets)
    return row


METRICS = (["ndcg@10"] + [f"recall@{k}" for k in K_VALUES] + ["file_recall@10"]
           + [f"budget_recall@{n}" for n in BUDGETS])


def score(tasks, ranked, ids=None):
    by_id = {r["id"]: r for r in ranked.get("results", [])}
    wanted = [t for t in tasks if ids is None or t["id"] in ids]
    rows = [score_task(t, by_id.get(t["id"])) for t in wanted]
    return {"system": ranked.get("system"), "config": ranked.get("config", {}),
            "metrics": METRICS, "tasks": rows}


def main():
    parser = argparse.ArgumentParser(description="Score ranked retrieval results against a task file.")
    parser.add_argument("--tasks", type=Path, required=True, help="task JSONL")
    parser.add_argument("--ranked", type=Path, required=True, help="ranked-results JSON")
    parser.add_argument("--split", type=Path, help="split JSON; with --part, score only those tasks")
    parser.add_argument("--part", choices=("dev", "heldout"), default="dev")
    parser.add_argument("--out", type=Path, help="write scores JSON here (default stdout)")
    args = parser.parse_args()
    try:
        tasks = [common.validate_task(t) for t in common.read_jsonl(args.tasks)]
        ranked = json.loads(args.ranked.read_text(encoding="utf-8"))
        ids = None
        if args.split:
            ids = set(json.loads(args.split.read_text(encoding="utf-8"))[args.part])
        result = score(tasks, ranked, ids)
    except (common.EvalError, OSError, ValueError, KeyError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2
    text = json.dumps(result, indent=1, sort_keys=True) + "\n"
    if args.out:
        args.out.write_text(text, encoding="utf-8")
    else:
        sys.stdout.write(text)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
