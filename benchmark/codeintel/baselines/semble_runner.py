"""Run Python Semble over one corpus and print ranked results as JSON.

Runs inside a virtualenv with semble==0.9.1 (see README), never the system
Python:

    VENV/bin/python -I semble_runner.py --root DIR --queries FILE [--top-k N] [--content code,docs,config]

Prints ``{"semble_version", "index_ms", "results": [{"id", "hits", ...}]}``.
Semble downloads its models from Hugging Face on first use (into HF_HOME).
"""

import argparse
import json
import sys
import time


def to_hits(results):
    """Semble SearchResults to hits (path relative to the indexed root)."""
    return [{"path": r.chunk.file_path.replace("\\", "/"), "start_line": int(r.chunk.start_line),
             "end_line": int(r.chunk.end_line), "score": float(r.score)} for r in results]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", required=True)
    parser.add_argument("--queries", required=True)
    parser.add_argument("--top-k", type=int, default=50)
    parser.add_argument("--content", default="code,docs,config")
    args = parser.parse_args()
    from importlib.metadata import version

    from semble import SembleIndex
    from semble.types import ContentType

    with open(args.queries, encoding="utf-8") as f:
        queries = json.load(f)["queries"]
    content = [ContentType(c) for c in args.content.split(",") if c]
    t = time.perf_counter()
    index = SembleIndex.from_path(args.root, content=content)
    index_ms = (time.perf_counter() - t) * 1000
    results = []
    for q in queries:
        t = time.perf_counter()
        hits = index.search(q["query"], top_k=args.top_k)
        latency = (time.perf_counter() - t) * 1000
        results.append({"id": q["id"], "hits": to_hits(hits), "abstained": False, "latency_ms": round(latency, 3)})
    json.dump({"semble_version": version("semble"), "index_ms": index_ms, "content": args.content,
               "results": results}, sys.stdout)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
