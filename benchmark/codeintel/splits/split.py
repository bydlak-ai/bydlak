#!/usr/bin/env python3
"""Fixed, hashed dev and held-out splits (R32, KTD22).

A split is made once, before any tuning, and committed. Each task goes to
dev or held-out by a hash of the seed and its id (70% dev per repo by
default), so adding tasks never moves existing ones; repos listed as
held-out (``repos.json`` entries with ``"split": "heldout-repo"``, or
``--heldout-repo``) go wholly to held-out. The split records a digest of
each input dataset's tasks and a hash over all of its content: ``verify``
fails when a dataset has changed since the split was made.

    split.py make --dataset NAME [--dataset NAME ...] --name NAME [--dev-share 0.7] [--seed S]
    split.py verify splits/NAME.json

Exit codes: 0 ok, 1 verify found a mismatch, 2 error.
"""

import argparse
import hashlib
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import common  # noqa: E402

HERE = Path(__file__).resolve().parent
SEED = "bydlak-codeintel-2026-12-12"


def bucket(seed, task_id):
    """A stable value in [0, 1) for this task."""
    h = hashlib.sha256(f"{seed}\0{task_id}".encode()).digest()
    return int.from_bytes(h[:8], "big") / 2**64


def heldout_repos_from_config():
    entries = json.loads((common.ROOT / "repos.json").read_text())["repos"]
    return sorted(e["name"] for e in entries if e.get("split") == "heldout-repo")


def make(datasets, name, dev_share=0.7, seed=SEED, heldout_repos=()):
    """``datasets`` maps dataset name to its task list."""
    heldout_repos = sorted(set(heldout_repos))
    dev, held = [], []
    for ds in sorted(datasets):
        for t in datasets[ds]:
            if t.get("repo") in heldout_repos or bucket(seed, t["id"]) >= dev_share:
                held.append(t["id"])
            else:
                dev.append(t["id"])
    body = {"name": name, "seed": seed, "dev_share": dev_share, "heldout_repos": heldout_repos,
            "inputs": {ds: {"tasks": len(ts), "sha256": common.tasks_digest(ts)} for ds, ts in sorted(datasets.items())},
            "dev": sorted(dev), "heldout": sorted(held)}
    return dict(body, sha256=content_hash(body))


def content_hash(split):
    return common.sha256_bytes(common.canonical({k: v for k, v in split.items() if k != "sha256"}).encode())


def verify(split, datasets):
    """Problems with a split against the current datasets; empty when sound."""
    problems = []
    if content_hash(split) != split.get("sha256"):
        problems.append("split content does not match its sha256 (edited after it was made)")
    for ds, info in split["inputs"].items():
        if ds not in datasets:
            problems.append(f"dataset {ds} is not loaded")
        elif common.tasks_digest(datasets[ds]) != info["sha256"]:
            problems.append(f"dataset {ds} changed since the split was made")
    return problems


def main():
    parser = argparse.ArgumentParser(description="Make or verify a fixed dev/held-out split.")
    subs = parser.add_subparsers(dest="command", required=True)
    m = subs.add_parser("make")
    m.add_argument("--dataset", action="append", required=True)
    m.add_argument("--name", required=True)
    m.add_argument("--dev-share", type=float, default=0.7)
    m.add_argument("--seed", default=SEED)
    m.add_argument("--heldout-repo", action="append", help="default: repos.json heldout-repo entries")
    m.add_argument("--force", action="store_true", help="overwrite an existing split (only before any tuning)")
    v = subs.add_parser("verify")
    v.add_argument("split", type=Path)
    args = parser.parse_args()
    try:
        if args.command == "make":
            out = HERE / f"{args.name}.json"
            if out.exists() and not args.force:
                raise common.EvalError(f"{out} exists; splits are fixed once made (--force only before tuning)")
            datasets = {ds: common.load_dataset(ds)[0] for ds in args.dataset}
            held = args.heldout_repo if args.heldout_repo is not None else heldout_repos_from_config()
            split = make(datasets, args.name, args.dev_share, args.seed, held)
            common.write_json(out, split)
            print(json.dumps({"split": str(out), "dev": len(split["dev"]), "heldout": len(split["heldout"]),
                              "sha256": split["sha256"]}))
            return 0
        split = json.loads(args.split.read_text())
        datasets = {}
        for ds in split["inputs"]:
            try:
                datasets[ds] = common.load_dataset(ds)[0]
            except common.EvalError:
                pass
        problems = verify(split, datasets)
        print(json.dumps({"split": str(args.split), "sha256": split["sha256"], "problems": problems}))
        return 1 if problems else 0
    except (common.EvalError, OSError, ValueError, KeyError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
