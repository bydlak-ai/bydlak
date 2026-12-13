#!/usr/bin/env python3
"""Agent-in-loop task sets: loaders, subsets, splits and checkouts (R31, R32).

Sources (metadata only, fetched by script from the Hugging Face datasets
server into the gitignored cache; nothing is committed or redistributed):

- **contextbench**: ContextBench (EuniAI, arXiv:2602.05892), 1,136
  instances with human-annotated gold context; ``contextbench_verified`` is
  its 500-instance subset. Gold context is kept on the task for the
  retrieval side of the report; its own evaluator scores trajectories.
- **swe-bench-pro**: ScaleAI/SWE-bench_Pro (public set).
- **multi-swe-bench**: ByteDance-Seed/Multi-SWE-bench (issues in several
  languages; rows carry ``org``, ``repo``, ``number``, ``base.sha`` and
  ``resolved_issues``).
- **swe-rebench**: nebius/SWE-rebench (continuously mined SWE tasks).

Each becomes one task per instance::

    {"id": "<source>/<instance_id>", "dataset", "instance_id", "repo", "repo_url",
     "base_commit", "instruction", "language", "grader": {"kind": "swe-harness",
     "dataset", "instance_id"}, "gold_context"?}

Only subsets are run: ``subset`` keeps the first N tasks in a seeded hash
order (stable when the dataset grows), optionally per language. Splits use
``splits/split.py`` (dev / held-out by task hash and held-out repos), made
once before any tuning. Fetch records the dataset revision it read.

    tasks.py fetch SOURCE [--max-rows N]
    tasks.py load SOURCE [--limit N] [--language L ...] [--seed S] [--with-image]
    tasks.py split SOURCE [SOURCE ...] --name NAME      # writes splits/NAME.json (once)
    tasks.py verify-split splits/NAME.json              # exit 1 when a loaded task set changed
    tasks.py prepare --source SOURCE --task ID --dest DIR   # checkout at base commit + instruction.txt

Exit codes: 0 done, 2 error.
"""

import argparse
import hashlib
import json
from pathlib import Path
import sys
import urllib.error
import urllib.parse

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent))
sys.path.insert(0, str(HERE.parent / "splits"))
import common  # noqa: E402
import split as splitter  # noqa: E402

SEED = "bydlak-codeintel-agent-2026-12-12"
SOURCES = {
    "contextbench": {"dataset": "Contextbench/ContextBench", "config": "default", "split": "train",
                     "license": "see the dataset card", "cite": "ContextBench, arXiv:2602.05892"},
    "swe-bench-pro": {"dataset": "ScaleAI/SWE-bench_Pro", "config": "default", "split": "test",
                      "license": "see the dataset card", "cite": "SWE-bench Pro (Scale AI)"},
    "multi-swe-bench": {"dataset": "ByteDance-Seed/Multi-SWE-bench", "config": "default", "split": "train",
                        "license": "see the dataset card", "cite": "Multi-SWE-bench (ByteDance Seed)"},
    "swe-rebench": {"dataset": "nebius/SWE-rebench", "config": "default", "split": "test",
                    "license": "see the dataset card", "cite": "SWE-rebench (Nebius)"},
}
# Row fields kept in the cache (large fields such as patches and test logs are dropped).
KEEP = ("instance_id", "repo", "org", "number", "base_commit", "base", "problem_statement", "resolved_issues",
        "requirements", "interface", "repo_language", "language", "created_at", "gold_context", "gold_contexts",
        "context", "source", "original_inst_id", "docker_image", "image_name")
GOLD_FIELDS = ("gold_context", "gold_contexts", "context")


def raw_dir(source):
    return common.CACHE / "raw" / "agent" / source


def tasks_path(source):
    return common.CACHE / "agent-tasks" / source / "tasks.jsonl"


# ---- fetch -------------------------------------------------------------------

def fetch(source, raw=None, max_rows=None, fetch_json=common.fetch_json):
    """Pages the datasets-server rows API into ``raw/rows.jsonl``; records
    the dataset revision in ``raw/meta.json``."""
    spec = SOURCES[source]
    raw = Path(raw or raw_dir(source))
    q = urllib.parse.quote(spec["dataset"], safe="")
    info = fetch_json(f"https://huggingface.co/api/datasets/{spec['dataset']}")
    rows, offset = [], 0
    while max_rows is None or len(rows) < max_rows:
        page = fetch_json(f"https://datasets-server.huggingface.co/rows?dataset={q}&config={spec['config']}"
                          f"&split={spec['split']}&offset={offset}&length=100")
        batch = [{k: r["row"][k] for k in KEEP if k in r["row"]} for r in page.get("rows", [])]
        rows += batch
        offset += len(batch)
        if not batch or offset >= page.get("num_rows_total", 0):
            break
    if max_rows is not None:
        rows = rows[:max_rows]
    common.write_jsonl(raw / "rows.jsonl", rows)
    common.write_json(raw / "meta.json", {"source": source, "dataset": spec["dataset"], "config": spec["config"],
                                          "split": spec["split"], "revision": info.get("sha"), "rows": len(rows),
                                          "truncated": max_rows is not None})
    return raw


# ---- normalize ---------------------------------------------------------------

def _multi_swe_instruction(row):
    parts = []
    for issue in row.get("resolved_issues") or []:
        title, body = issue.get("title") or "", issue.get("body") or ""
        parts.append((f"{title}\n\n{body}" if title else body).strip())
    return "\n\n---\n\n".join(p for p in parts if p)


def normalize(source, row):
    """One task in the shared shape, or None when the row lacks a repo,
    commit or instruction."""
    if source == "multi-swe-bench":
        repo = f"{row.get('org')}/{row.get('repo')}" if row.get("org") else row.get("repo")
        base = (row.get("base") or {}).get("sha") if isinstance(row.get("base"), dict) else row.get("base_commit")
        iid = row.get("instance_id") or f"{row.get('org')}__{row.get('repo')}-{row.get('number')}"
        instruction = _multi_swe_instruction(row) or row.get("problem_statement")
    else:
        repo, base, iid = row.get("repo"), row.get("base_commit"), row.get("instance_id")
        instruction = row.get("problem_statement") or ""
        if source == "swe-bench-pro":
            extra = [f"Requirements:\n{row['requirements']}" if row.get("requirements") else "",
                     f"Interface:\n{row['interface']}" if row.get("interface") else ""]
            instruction = "\n\n".join(p for p in [instruction] + extra if p)
    if not (repo and base and iid and instruction):
        return None
    task = {"id": f"{source}/{iid}", "dataset": source, "instance_id": iid, "repo": repo,
            "repo_url": f"https://github.com/{repo}.git", "base_commit": base, "instruction": instruction,
            "language": row.get("language") or row.get("repo_language") or "",
            "grader": {"kind": "swe-harness", "dataset": SOURCES[source]["dataset"], "instance_id": iid}}
    image = row.get("docker_image") or row.get("image_name")
    if image:
        task["grader"]["image"] = image
    for f in GOLD_FIELDS:
        if row.get(f) is not None and source == "contextbench":
            task["gold_context"] = row[f]
            break
    return task


def load(source, raw=None):
    raw = Path(raw or raw_dir(source))
    path = raw / "rows.jsonl"
    if not path.is_file():
        raise common.EvalError(f"{source}: not fetched; run `tasks.py fetch {source}`")
    tasks, skipped = [], 0
    for row in common.read_jsonl(path):
        t = normalize(source, row)
        if t is None:
            skipped += 1
        else:
            tasks.append(t)
    if skipped:
        print(f"{source}: {skipped} rows without repo, commit or instruction skipped", file=sys.stderr)
    return tasks


def order_key(seed, task_id):
    return hashlib.sha256(f"{seed}\0{task_id}".encode()).hexdigest()


def subset(tasks, limit=None, languages=None, seed=SEED, with_image=False):
    """The first ``limit`` tasks in seeded hash order (per language when
    ``languages`` is given; only tasks whose grader names a prebuilt image
    when ``with_image``), returned sorted by id."""
    pool = [t for t in tasks if (not languages or t.get("language") in languages)
            and (not with_image or t["grader"].get("image"))]
    pool.sort(key=lambda t: order_key(seed, t["id"]))
    if limit is None:
        chosen = pool
    elif languages:
        chosen = []
        for lang in languages:
            chosen += [t for t in pool if t.get("language") == lang][:limit]
    else:
        chosen = pool[:limit]
    return sorted(chosen, key=lambda t: t["id"])


def save(source, tasks):
    common.write_jsonl(tasks_path(source), sorted(tasks, key=lambda t: t["id"]))
    return tasks_path(source)


def read_tasks(source):
    p = tasks_path(source)
    if not p.is_file():
        raise common.EvalError(f"{source}: not loaded; run `tasks.py load {source}`")
    return common.read_jsonl(p)


# ---- checkout ----------------------------------------------------------------

def prepare(task, dest):
    """A git checkout of the task's repo at its base commit (a git repository,
    so the engine indexes it by default) and ``instruction.txt`` beside it."""
    dest = Path(dest)
    repo = dest / "repo"
    if repo.exists():
        raise common.EvalError(f"{repo} exists: every run gets a fresh checkout")
    repo.mkdir(parents=True)
    common.run(["git", "init", "-q", str(repo)])
    common.run(["git", "-C", str(repo), "fetch", "-q", "--depth", "1", task["repo_url"], task["base_commit"]],
               timeout=7200)
    common.run(["git", "-C", str(repo), "checkout", "-q", "--detach", "FETCH_HEAD"])
    (dest / "instruction.txt").write_text(task["instruction"], encoding="utf-8")
    return repo


def main():
    parser = argparse.ArgumentParser(description="Agent-in-loop task sets.")
    subs = parser.add_subparsers(dest="command", required=True)
    f = subs.add_parser("fetch")
    f.add_argument("source", choices=sorted(SOURCES))
    f.add_argument("--max-rows", type=int, help="stop after N rows (smoke tests; a truncated fetch is recorded)")
    lo = subs.add_parser("load")
    lo.add_argument("source", choices=sorted(SOURCES))
    lo.add_argument("--limit", type=int)
    lo.add_argument("--language", action="append")
    lo.add_argument("--seed", default=SEED)
    lo.add_argument("--with-image", action="store_true", help="only tasks with a prebuilt grading image")
    sp = subs.add_parser("split")
    sp.add_argument("sources", nargs="+", choices=sorted(SOURCES))
    sp.add_argument("--name", required=True)
    sp.add_argument("--dev-share", type=float, default=0.7)
    vs = subs.add_parser("verify-split")
    vs.add_argument("split", type=Path)
    pr = subs.add_parser("prepare")
    pr.add_argument("--source", choices=sorted(SOURCES), required=True)
    pr.add_argument("--task", required=True)
    pr.add_argument("--dest", type=Path, required=True)
    args = parser.parse_args()
    try:
        if args.command == "fetch":
            raw = fetch(args.source, max_rows=args.max_rows)
            print(json.dumps({"fetched": args.source, "raw": str(raw)}))
        elif args.command == "load":
            tasks = subset(load(args.source), args.limit, args.language, args.seed, args.with_image)
            print(json.dumps({"loaded": args.source, "tasks": len(tasks), "out": str(save(args.source, tasks))}))
        elif args.command == "split":
            out = splitter.HERE / f"{args.name}.json"
            if out.exists():
                raise common.EvalError(f"{out} exists; splits are fixed once made")
            datasets = {s: read_tasks(s) for s in args.sources}
            s = splitter.make(datasets, args.name, args.dev_share, splitter.SEED,
                              splitter.heldout_repos_from_config())
            common.write_json(out, s)
            print(json.dumps({"split": str(out), "dev": len(s["dev"]), "heldout": len(s["heldout"])}))
        elif args.command == "verify-split":
            sp_doc = json.loads(args.split.read_text(encoding="utf-8"))
            datasets = {}
            for ds in sp_doc["inputs"]:
                try:
                    datasets[ds] = read_tasks(ds)
                except common.EvalError:
                    pass
            problems = splitter.verify(sp_doc, datasets)
            print(json.dumps({"split": str(args.split), "problems": problems}))
            return 1 if problems else 0
        else:
            task = next((t for t in read_tasks(args.source) if t["id"] == args.task), None)
            if task is None:
                raise common.EvalError(f"no task {args.task} in {args.source}")
            print(json.dumps({"repo": str(prepare(task, args.dest))}))
        return 0
    except (common.EvalError, OSError, ValueError, KeyError, urllib.error.URLError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
