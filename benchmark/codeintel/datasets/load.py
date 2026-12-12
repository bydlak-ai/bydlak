#!/usr/bin/env python3
"""Fetch and load the external retrieval datasets into the cache (R30).

    load.py fetch semble
    load.py fetch arb [--release v2_trace2code ...]
    load.py fetch swe-explore
    load.py fetch core-bench --accept-license --prefix LEVEL-2/Multi-SWE-bench/expressjs__express
    load.py load semble [--repo NAME ...]       # writes .cache/datasets/semble/{tasks.jsonl,corpora.json}
    load.py load arb [--release ...]
    load.py load swe-explore
    load.py load core-bench

Raw downloads go to ``.cache/raw/<source>/``; loaded datasets to
``.cache/datasets/<source>/``. Both are gitignored: dataset content is
never committed. Exit codes: 0 done, 2 error.
"""

import argparse
import json
from pathlib import Path
import sys
import urllib.error

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
sys.path.insert(0, str(Path(__file__).resolve().parent))
import common  # noqa: E402
import sources  # noqa: E402


def raw_dir(source):
    return common.CACHE / "raw" / source


def main():
    parser = argparse.ArgumentParser(description="Fetch or load an evaluation dataset.")
    parser.add_argument("command", choices=("fetch", "load"))
    parser.add_argument("source", choices=sorted(sources.SOURCES))
    parser.add_argument("--release", action="append", help="arb: release(s), default v2_trace2code")
    parser.add_argument("--repo", action="append", help="semble: only these repos")
    parser.add_argument("--prefix", action="append", help="core-bench: data/<prefix> directories to fetch")
    parser.add_argument("--accept-license", action="store_true", help="core-bench: accept CC BY-NC-SA 4.0 terms")
    args = parser.parse_args()
    raw = raw_dir(args.source)
    try:
        if args.command == "fetch":
            if args.source == "arb":
                sources.arb_fetch(raw, args.release or ("v2_trace2code",))
            elif args.source == "core-bench":
                if not args.prefix:
                    raise common.EvalError("core-bench: give --prefix (the full set is about 32 GB)")
                sources.core_bench_fetch(raw, args.prefix, args.accept_license)
            else:
                sources.SOURCES[args.source][0](raw)
            print(json.dumps({"fetched": args.source, "raw": str(raw)}))
            return 0
        if args.source == "semble":
            tasks, corpora = sources.semble_load(raw, set(args.repo) if args.repo else None)
        elif args.source == "arb":
            tasks, corpora = sources.arb_load(raw, set(args.release) if args.release else None)
        else:
            tasks, corpora = sources.SOURCES[args.source][1](raw)
        out = common.save_dataset(args.source, tasks, corpora)
        print(json.dumps({"loaded": args.source, "tasks": len(tasks), "corpora": len(corpora), "out": str(out)}))
        return 0
    except (common.EvalError, OSError, ValueError, KeyError, urllib.error.URLError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
