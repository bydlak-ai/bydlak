#!/usr/bin/env python3
"""Run the code-intelligence evaluation and write a report (R29, R34).

One command per report:

    run.py retrieval --split splits/NAME.json [--split ...] --part dev \\
        --systems engine,engine:shimmer:750,semble,colgrep,ripgrep-literal,ripgrep-terms \\
        --out-dir reports/<release>/retrieval-dev
    run.py perf --repo bydlak --split splits/NAME.json --part dev \\
        --configs bm25:750 --out-dir reports/<release>/engine-performance

Systems:
- ``engine[:LEXICAL[:CHUNK_BYTES]]`` (default ``engine:bm25:750``): the engine
  library through ``engine/target/release/bydlak-bench rank`` (built on
  demand with cargo).
- ``semble``: Python Semble 0.9.1 via ``--semble-python`` (a virtualenv).
- ``colgrep``: ColGREP via ``--colgrep`` (default ``colgrep`` on PATH).
- ``ripgrep-literal`` / ``ripgrep-terms``: ripgrep via ``--rg``.

Every system ranks the same tasks; ``score.py`` scores them all; per-corpus
rankings are cached under ``.cache/runs`` so an interrupted run resumes.
Exit codes: 0 report written, 2 error.
"""

import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(HERE / "baselines"))
sys.path.insert(0, str(HERE / "splits"))
import common  # noqa: E402
import report  # noqa: E402
import runners  # noqa: E402
import score  # noqa: E402
import split as splits  # noqa: E402

ENGINE_DIR = common.REPO_ROOT / "engine"
BENCH = ENGINE_DIR / "target" / "release" / "bydlak-bench"
ENGINE_BIN = ENGINE_DIR / "target" / "release" / "bydlak-engine"


def parse_system(spec):
    """``engine:shimmer:500`` -> ("engine", {"lexical": "shimmer", "chunk_bytes": 500})."""
    parts = spec.split(":")
    if parts[0] == "engine":
        lexical = parts[1] if len(parts) > 1 and parts[1] else "bm25"
        chunk = int(parts[2]) if len(parts) > 2 and parts[2] else 750
        if lexical not in ("bm25", "shimmer") or chunk <= 0 or len(parts) > 3:
            raise common.EvalError(f"bad engine system {spec!r}: engine[:bm25|shimmer[:CHUNK_BYTES]]")
        return f"engine:{lexical}:{chunk}", {"lexical": lexical, "chunk_bytes": chunk}
    if spec in ("semble", "colgrep", "ripgrep-literal", "ripgrep-terms"):
        return spec, {}
    raise common.EvalError(f"unknown system {spec!r}")


def ensure_built(binary, package):
    if binary.is_file():
        return binary
    cargo = shutil.which("cargo") or "cargo"
    common.run([cargo, "build", "--release", "--locked", "-p", package], cwd=ENGINE_DIR, timeout=7200)
    return binary


def select(split_paths, part, datasets=None):
    """Tasks and corpora for one part of the given splits, verified."""
    tasks, corpora = [], {}
    for path in split_paths:
        sp = json.loads(Path(path).read_text())
        loaded = {ds: common.load_dataset(ds) for ds in sp["inputs"] if not datasets or ds in datasets}
        problems = [p for p in splits.verify(sp, {ds: v[0] for ds, v in loaded.items()})
                    if not datasets or not p.startswith("dataset ") or p.split()[1] in datasets]
        if problems:
            raise common.EvalError(f"{path}: " + "; ".join(problems))
        ids = set(sp[part])
        for ds, (ts, cs) in loaded.items():
            tasks += [t for t in ts if t["id"] in ids]
            corpora.update(cs)
    return tasks, corpora


def by_corpus(tasks):
    out = {}
    for t in tasks:
        out.setdefault(t["corpus"], []).append(t)
    return out


def run_system(name, cfg, root, queries, args):
    """Ranks ``queries`` over ``root`` with one system: (results, index_ms, config)."""
    if name.startswith("engine:"):
        bench = ensure_built(Path(args.bench) if args.bench else BENCH, "bydlak-bench")
        qfile = common.CACHE / "tmp" / "engine-queries.json"
        out = common.CACHE / "tmp" / "engine-ranked.json"
        common.write_json(qfile, {"queries": queries})
        common.run([str(bench), "rank", "--root", str(root), "--queries", str(qfile), "--out", str(out),
                    "--top-k", str(args.top_k), "--lexical", cfg["lexical"], "--chunk-bytes", str(cfg["chunk_bytes"])],
                   timeout=7200)
        data = json.loads(out.read_text())
        return data["results"], data["index"]["index_ms"], data["config"]
    if name == "semble":
        if not args.semble_python:
            raise common.EvalError("semble needs --semble-python (a virtualenv with semble==0.9.1, see README)")
        results, index_ms = runners.semble(root, queries, args.semble_python, args.top_k)
        return results, index_ms, {"semble_version": runners.SEMBLE_VERSION, "content": "code,docs,config",
                                   "top_k": args.top_k}
    if name == "colgrep":
        results, index_ms = runners.colgrep(root, queries, args.top_k, args.colgrep)
        return results, index_ms, {"colgrep": args.colgrep, "version_pinned": runners.COLGREP_VERSION,
                                   "top_k": args.top_k, "code_only": False}
    mode = name.removeprefix("ripgrep-")
    results = runners.ripgrep(root, queries, mode, args.top_k, args.rg)
    return results, 0.0, {"rg": runners.rg_version(args.rg), "mode": mode, "top_k": args.top_k,
                          "unit": "whole file"}


def retrieval(args):
    tasks, corpora = select(args.split, args.part, set(args.dataset) if args.dataset else None)
    if args.repo:
        tasks = [t for t in tasks if t.get("repo") in args.repo]
    if args.max_tasks_per_dataset:
        kept, count = [], {}
        for t in sorted(tasks, key=lambda t: t["id"]):
            count[t["dataset"]] = count.get(t["dataset"], 0) + 1
            if count[t["dataset"]] <= args.max_tasks_per_dataset:
                kept.append(t)
        tasks = kept
    if not tasks:
        raise common.EvalError("no tasks selected")
    systems = [parse_system(s) for s in args.systems.split(",") if s]
    groups = by_corpus(tasks)
    all_scores = []
    for name, cfg in systems:
        merged, config, index_ms = [], None, []
        for i, (corpus, ts) in enumerate(sorted(groups.items())):
            queries = [{"id": t["id"], "query": t["query"]} for t in ts]
            cache = common.CACHE / "runs" / common.safe_key(name) / (common.safe_key(corpus) + ".json")
            want = sorted(q["id"] for q in queries)
            if cache.is_file():
                cached = json.loads(cache.read_text())
                if sorted(r["id"] for r in cached["results"]) == want:
                    merged += cached["results"]
                    config = config or cached["config"]
                    index_ms.append(cached["index_ms"])
                    continue
            root = common.materialize(corpus, corpora[corpus])
            print(f"[{name}] {i + 1}/{len(groups)} {corpus}: {len(queries)} queries", file=sys.stderr, flush=True)
            results, ms, config = run_system(name, cfg, root, queries, args)
            common.write_json(cache, {"config": config, "index_ms": ms, "results": results})
            merged += results
            index_ms.append(ms)
        ranked = {"system": name, "config": dict(config or {}, index_ms_total=round(sum(index_ms))),
                  "results": merged}
        scored = score.score(tasks, ranked)
        common.write_json(args.out_dir / "scores" / (common.safe_key(name) + ".json"), scored)
        all_scores.append(scored)
    meta = {"part": args.part, "splits": ", ".join(f"{Path(p).name} ({json.loads(Path(p).read_text())['sha256'][:12]})"
                                                 for p in args.split),
            "tasks": len(tasks), "corpora": len(groups),
            "datasets": ", ".join(f"{d} ({n})" for d, n in sorted(count_by(tasks, "dataset").items())),
            "date": time.strftime("%Y-%m-%d")}
    if args.repo:
        meta["repos"] = ", ".join(sorted(args.repo))
    if args.max_tasks_per_dataset:
        meta["subset"] = f"first {args.max_tasks_per_dataset} tasks per dataset by id"
    data, md = report.retrieval(all_scores, args.reference or systems[0][0], args.title, meta)
    report.write(args.out_dir, data, md)
    return args.out_dir / "report.md"


def count_by(tasks, key):
    out = {}
    for t in tasks:
        out[t[key]] = out.get(t[key], 0) + 1
    return out


def zstd_size(path):
    """Size after zstd level 19, an estimate of the blob the Go binary embeds."""
    try:
        from compression import zstd
        return len(zstd.compress(Path(path).read_bytes(), level=19))
    except ImportError:
        exe = shutil.which("zstd")
        if not exe:
            return None
        return len(subprocess.run([exe, "-19", "-c", str(path)], capture_output=True, check=True).stdout)


def perf(args):
    entries = {e["name"]: e for e in json.loads((HERE / "repos.json").read_text())["repos"]}
    bench = ensure_built(Path(args.bench) if args.bench else BENCH, "bydlak-bench")
    engine = ensure_built(ENGINE_BIN, "bydlak-engine")
    tasks = select(args.split, args.part)[0] if args.split else []
    runs = []
    targets = [("repo", r) for r in args.repo or []] + [("corpus", c) for c in args.corpus or []]
    if not targets:
        raise common.EvalError("give --repo NAME or --corpus KEY")
    corpora = {}
    for p in args.split or []:
        for ds in json.loads(Path(p).read_text())["inputs"]:
            corpora.update(common.load_dataset(ds)[1])
    for kind, name in targets:
        if kind == "repo":
            if name not in entries:
                raise common.EvalError(f"{name!r} is not in repos.json")
            e = entries[name]
            spec = {"kind": "git", "url": e["url"], "commit": e["commit"], **({"local": e["local"]} if "local" in e else {})}
            root = common.materialize(f"repo:{name}@{e['commit'][:12]}", spec)
            qs = [t for t in tasks if t.get("repo") == name]
            label = f"{name}@{e['commit'][:12]}"
        else:
            root = common.materialize(name, corpora[name])
            qs = [t for t in tasks if t["corpus"] == name]
            label = name
        if not qs:
            raise common.EvalError(f"no {args.part} queries for {name} in the given splits")
        qfile = common.CACHE / "tmp" / "perf-queries.json"
        common.write_json(qfile, {"queries": [{"id": t["id"], "query": t["query"]} for t in qs]})
        for conf in args.configs.split(","):
            lexical, _, chunk = conf.partition(":")
            out = common.CACHE / "tmp" / "perf.json"
            common.run([str(bench), "perf", "--root", str(root), "--queries", str(qfile),
                        "--work", str(common.CACHE / "perf-work"), "--out", str(out), "--lexical", lexical,
                        "--chunk-bytes", chunk or "750", "--repeat", str(args.repeat),
                        "--binary", f"bydlak-engine (release)={engine}"], timeout=7200)
            run = json.loads(out.read_text())
            run["label"] = run["corpus"] = label
            for b in run["binaries"].values():
                b["path"] = os.path.relpath(b["path"], common.REPO_ROOT)
            compressed = zstd_size(engine)
            if compressed:
                run["binaries"]["bydlak-engine zstd -19 (embedded blob estimate)"] = {"path": os.path.relpath(engine, common.REPO_ROOT),
                                                                                     "bytes": compressed}
            runs.append(run)
            print(f"[perf] {label} {conf}: cold {run['cold']['index_ms']:.0f} ms, warm {run['warm']['index_ms']:.0f} ms",
                  file=sys.stderr, flush=True)
    meta = {"date": time.strftime("%Y-%m-%d"), "part": args.part,
            "host": f"{runs[0]['host']['os']}/{runs[0]['host']['arch']}, {runs[0]['host']['threads']} threads"}
    data, md = report.perf(runs, args.title, meta)
    report.write(args.out_dir, data, md)
    return args.out_dir / "report.md"


def main():
    parser = argparse.ArgumentParser(description="Run an evaluation and write its report.")
    subs = parser.add_subparsers(dest="command", required=True)
    r = subs.add_parser("retrieval", help="retrieval-quality report")
    r.add_argument("--split", action="append", required=True, type=Path)
    r.add_argument("--part", choices=("dev", "heldout"), default="dev")
    r.add_argument("--dataset", action="append", help="only these datasets of the splits")
    r.add_argument("--repo", action="append", help="only tasks of these repos (a smaller run)")
    r.add_argument("--systems", default="engine,semble,colgrep,ripgrep-literal,ripgrep-terms")
    r.add_argument("--reference", help="system for paired differences (default: the first)")
    r.add_argument("--max-tasks-per-dataset", type=int, help="a smaller run: first N tasks per dataset by id")
    r.add_argument("--title", default="Retrieval quality")
    p = subs.add_parser("perf", help="engine-performance report")
    p.add_argument("--repo", action="append", help="repos.json entry, indexed at its pinned commit")
    p.add_argument("--corpus", action="append", help="a corpus key from a dataset of the splits")
    p.add_argument("--split", action="append", type=Path, help="queries come from these splits")
    p.add_argument("--part", choices=("dev", "heldout"), default="dev")
    p.add_argument("--configs", default="bm25:750", help="LEXICAL:CHUNK_BYTES list")
    p.add_argument("--repeat", type=int, default=5)
    p.add_argument("--title", default="Engine performance")
    for s in (r, p):
        s.add_argument("--out-dir", type=Path, required=True)
        s.add_argument("--bench", help="bydlak-bench binary (default: build engine/target/release/bydlak-bench)")
        s.add_argument("--top-k", type=int, default=50)
        s.add_argument("--semble-python", help="python of a virtualenv with semble==0.9.1")
        s.add_argument("--colgrep", default="colgrep")
        s.add_argument("--rg", default="rg")
    args = parser.parse_args()
    try:
        out = retrieval(args) if args.command == "retrieval" else perf(args)
    except (common.EvalError, OSError, ValueError, KeyError, subprocess.SubprocessError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2
    print(json.dumps({"report": str(out)}))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
