"""Baseline retrieval systems: ripgrep, ColGREP and Python Semble (R29).

Each runner indexes one corpus directory (if it has an index), answers a
list of ``{"id", "query"}`` and returns ranked results in the shared format
``score.py`` reads: ``{"id", "hits": [{"path", "start_line", "end_line",
"bytes"}], "abstained", "latency_ms"}``. None of the baselines abstains.

The ``parse_*`` functions turn each tool's raw output into hits; the
selftest feeds them recorded samples.

- **ripgrep** (``ripgrep-literal``): Semble's baseline. The whole query as a
  case-insensitive fixed string; files ranked by matching-line count.
  ``ripgrep-terms`` is an OR of the query's words (3+ characters), ranked
  the same way: closer to how an agent greps. Hits are whole files.
- **ColGREP** (``colgrep``): ``colgrep --json -k K``; hits are its code
  units. It runs with ``HOME`` in the cache so its index and model stay
  there.
- **Semble** (``semble``): ``semble_runner.py`` in a virtualenv with
  ``semble==0.9.1`` (see README), ``HF_HOME`` in the cache.
"""

import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import common  # noqa: E402

HERE = Path(__file__).resolve().parent
SEMBLE_VERSION = "0.9.1"
COLGREP_VERSION = "1.8.5"


class Lines:
    """Line counts and span sizes of files under a root, cached."""

    def __init__(self, root):
        self.root = Path(root)
        self.cache = {}

    def lines(self, rel):
        if rel not in self.cache:
            try:
                data = (self.root / rel).read_bytes()
            except OSError:
                data = b""
            self.cache[rel] = data.split(b"\n")
        return self.cache[rel]

    def count(self, rel):
        ls = self.lines(rel)
        return max(len(ls) - (1 if ls and ls[-1] == b"" else 0), 1)

    def span_bytes(self, rel, start, end):
        ls = self.lines(rel)
        return sum(len(x) + 1 for x in ls[start - 1:end])


def relpath(path, root):
    p = Path(path)
    if p.is_absolute():
        try:
            return p.resolve().relative_to(Path(root).resolve()).as_posix()
        except ValueError:
            return common.norm_path(path)
    return common.norm_path(path)


# ---- ripgrep ---------------------------------------------------------------

def parse_rg_count(stdout):
    """``rg --count`` output (``path:count`` per line) to [(path, count)],
    most matches first, then by path."""
    entries = []
    for line in stdout.splitlines():
        line = line.strip()
        if not line:
            continue
        path, _, count = line.rpartition(":")
        try:
            entries.append((common.norm_path(path), int(count)))
        except ValueError:
            continue
    entries.sort(key=lambda e: (-e[1], e[0]))
    return entries


def rg_terms(query):
    words = []
    for w in re.findall(r"[A-Za-z0-9_]{3,}", query):
        if w.lower() not in (x.lower() for x in words):
            words.append(w)
    return words[:32]


def ripgrep(root, queries, mode="literal", top_k=50, rg="rg"):
    lines = Lines(root)
    out = []
    for q in queries:
        cmd = [rg, "--count", "--no-heading", "--ignore-case", "--hidden", "--glob", "!.git", "--no-messages"]
        if mode == "literal":
            if not q["query"].strip():
                out.append({"id": q["id"], "hits": [], "abstained": False, "latency_ms": 0.0})
                continue
            # A multi-line query (issue text, failure output) needs multiline mode.
            cmd += ["--fixed-strings"] + (["--multiline"] if "\n" in q["query"] else []) + ["--", q["query"], "."]
        else:
            terms = rg_terms(q["query"])
            if not terms:
                out.append({"id": q["id"], "hits": [], "abstained": False, "latency_ms": 0.0})
                continue
            cmd += ["--", "|".join(re.escape(t) for t in terms), "."]
        t = time.perf_counter()
        proc = subprocess.run(cmd, cwd=root, capture_output=True, text=True, errors="replace", timeout=300)
        latency = (time.perf_counter() - t) * 1000
        if proc.returncode not in (0, 1):
            raise common.EvalError(f"rg exited {proc.returncode}: {proc.stderr.strip()[:500]}")
        hits = []
        for path, _ in parse_rg_count(proc.stdout)[:top_k]:
            n = lines.count(path)
            hits.append({"path": path, "start_line": 1, "end_line": n, "bytes": lines.span_bytes(path, 1, n)})
        out.append({"id": q["id"], "hits": hits, "abstained": False, "latency_ms": round(latency, 3)})
    return out


def rg_version(rg="rg"):
    try:
        return subprocess.run([rg, "--version"], capture_output=True, text=True).stdout.splitlines()[0]
    except (OSError, IndexError):
        return None


# ---- ColGREP ---------------------------------------------------------------

def parse_colgrep(stdout, root):
    """``colgrep --json`` output to hits (path relative to root, unit lines)."""
    try:
        items = json.loads(stdout or "[]")
    except json.JSONDecodeError as exc:
        raise common.EvalError(f"colgrep output is not JSON: {exc}") from exc
    hits = []
    for item in items:
        unit = item.get("unit") or {}
        if "file" not in unit:
            continue
        start = int(unit.get("line") or 1)
        end = int(unit.get("end_line") or start)
        hits.append({"path": relpath(unit["file"], root), "start_line": start, "end_line": max(end, start),
                     "score": item.get("score")})
    return hits


def colgrep_env():
    home = common.CACHE / "colgrep-home"
    home.mkdir(parents=True, exist_ok=True)
    return dict(os.environ, HOME=str(home), XDG_DATA_HOME=str(home / "data"), XDG_CACHE_HOME=str(home / "cache"))


def colgrep(root, queries, top_k=50, binary="colgrep"):
    env, lines = colgrep_env(), Lines(root)
    t = time.perf_counter()
    common.run([binary, "init", "--force-cpu", "-y", str(root)], env=env, timeout=7200)
    index_ms = (time.perf_counter() - t) * 1000
    out = []
    for q in queries:
        t = time.perf_counter()
        proc = subprocess.run([binary, "--force-cpu", "--json", "-k", str(top_k), q["query"], str(root)],
                              env=env, capture_output=True, text=True, errors="replace", timeout=600)
        latency = (time.perf_counter() - t) * 1000
        if proc.returncode:
            raise common.EvalError(f"colgrep exited {proc.returncode}: {proc.stderr.strip()[:500]}")
        hits = parse_colgrep(proc.stdout, root)
        for h in hits:
            h["bytes"] = lines.span_bytes(h["path"], h["start_line"], h["end_line"])
        out.append({"id": q["id"], "hits": hits, "abstained": False, "latency_ms": round(latency, 3)})
    subprocess.run([binary, "clear", str(root)], env=env, capture_output=True)
    return out, index_ms


# ---- Semble ----------------------------------------------------------------

def parse_semble(stdout):
    """``semble_runner.py`` output to (results, index_ms)."""
    data = json.loads(stdout)
    if data.get("semble_version") != SEMBLE_VERSION:
        raise common.EvalError(f"semble {data.get('semble_version')} ran; the baseline is pinned to {SEMBLE_VERSION}")
    for r in data["results"]:
        for h in r["hits"]:
            h["path"] = common.norm_path(h["path"])
    return data["results"], data["index_ms"]


def semble(root, queries, python, top_k=50, content="code,docs,config"):
    qfile = common.CACHE / "tmp" / "semble-queries.json"
    common.write_json(qfile, {"queries": queries})
    cmd = [python, "-I", str(HERE / "semble_runner.py"), "--root", str(root), "--queries", str(qfile),
           "--top-k", str(top_k), "--content", content]
    env = dict(os.environ, HF_HOME=str(common.CACHE / "hf"))
    # Once Semble's models are cached, run offline; fetch them only if missing.
    proc = common.run(cmd, env=dict(env, HF_HUB_OFFLINE="1"), check=False, timeout=7200)
    if proc.returncode:
        proc = common.run(cmd, env=env, timeout=7200)
    results, index_ms = parse_semble(proc.stdout.decode())
    lines = Lines(root)
    for r in results:
        for h in r["hits"]:
            h["bytes"] = lines.span_bytes(h["path"], h["start_line"], h["end_line"])
    return results, index_ms
