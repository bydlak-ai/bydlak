"""Loaders for the external retrieval datasets (R30).

Each source has ``fetch(raw)`` (downloads pinned files into ``raw``, a
gitignored cache dir; nothing is ever committed) and ``load(raw, ...)``
(returns ``(tasks, corpora)`` in the shared task format, see common.py).

- **semble**: Semble v0.9.1's benchmark (MIT): ~1,250 hand-written queries
  over 63 pinned repos, file-level (some line-level) targets. The corpora
  are the pinned repos, cloned at use.
- **arb**: Agent Retrieval Bench (MIT metadata; corpora under upstream
  licences), self-contained subset releases from Hugging Face, each a
  tar.zst with samples and corpus snapshots. Gold files and query text
  follow ARB's own evaluator (``target_gold_files``,
  ``query_text_for_eval``). No-gold samples become unanswerable tasks.
- **swe-explore**: SWE-Explore (CC BY-NC-ND 4.0). Line-level core regions
  per issue; issue text and base commits come from the SWE-bench Verified,
  Multilingual and Pro metadata the instances are drawn from.
- **core-bench**: CORE-Bench Level-2/3 (CC BY-NC-SA 4.0, about 32 GB in
  full): BEIR-style per-repo corpus/queries/qrels. Fetch only by script,
  only after accepting its terms (``--accept-license``), never commit or
  redistribute it, and cite it in any report that uses it.
"""

import ast
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import common  # noqa: E402

# ---- Semble benchmark ----------------------------------------------------

SEMBLE = {"repo": "MinishLab/semble", "tag": "v0.9.1", "commit": "c1a1b5b447831df3f49ea8a6e8661fb61887f893"}


def semble_fetch(raw):
    base = f"https://raw.githubusercontent.com/{SEMBLE['repo']}/{SEMBLE['commit']}/benchmarks"
    common.download(f"{base}/repos.json", raw / "repos.json")
    for spec in json.loads((raw / "repos.json").read_text()):
        common.download(f"{base}/annotations/{spec['name']}.json", raw / "annotations" / f"{spec['name']}.json")


def _semble_target(t):
    if isinstance(t, str):
        return common.target(t)
    return common.target(t["path"], t.get("start_line"), t.get("end_line"))


def semble_load(raw, repos=None):
    specs = {s["name"]: s for s in json.loads((raw / "repos.json").read_text())}
    tasks, corpora = [], {}
    for name in sorted(specs):
        if repos and name not in repos:
            continue
        path = raw / "annotations" / f"{name}.json"
        if not path.is_file():
            continue
        for i, item in enumerate(json.loads(path.read_text())):
            repo = item.get("repo", name)
            spec = specs[repo]
            corpus = f"semble:{repo}@{spec['revision'][:12]}"
            corpora[corpus] = {"kind": "git", "url": spec["url"], "commit": spec["revision"],
                               "root": spec.get("benchmark_root") or ""}
            tasks.append({"id": f"semble/{name}/{i:03d}", "dataset": "semble", "repo": repo, "corpus": corpus,
                          "query": item["query"], "relevant": [_semble_target(t) for t in item.get("relevant", [])],
                          "secondary": [_semble_target(t) for t in item.get("secondary", [])],
                          "slices": ["csharp"] if spec["language"] == "csharp" else [],
                          "category": item.get("category") or "", "language": spec["language"]})
    return tasks, corpora


# ---- Agent Retrieval Bench -----------------------------------------------

ARB = {"dataset": "eyuansu71/agent_retrieval_bench", "revision": "5901e1ee3aff048290db72edf9c63bc498b79ea3",
       "releases": {"v2_trace2code": "19b252e8cfff42107fedc74005dbb6972f2970af33651ce0c1571546819e41c4",
                    "v2_code2test": None, "v2_comment2context": None, "v2_edit2ripple": None,
                    "v2_selective_retrieval_natural": None}}


def arb_fetch(raw, releases=("v2_trace2code",)):
    for rel in releases:
        if rel not in ARB["releases"]:
            raise common.EvalError(f"unknown ARB release {rel!r}; known: {sorted(ARB['releases'])}")
        url = (f"https://huggingface.co/datasets/{ARB['dataset']}/resolve/{ARB['revision']}"
               f"/releases/{rel}/agent_retrieval_bench_{rel}.tar.zst")
        want = ARB["releases"][rel]
        if want is None:
            text = common.fetch_text(url + ".sha256")
            want = text.split()[0]
        archive = common.download(url, raw / "archives" / f"{rel}.tar.zst", want)
        done = raw / f"{rel}.extracted"
        if not done.exists():
            extract_zst(archive, raw / "data")
            done.write_text(want + "\n")


def extract_zst(archive, dest):
    dest.mkdir(parents=True, exist_ok=True)
    try:
        with tarfile.open(archive, "r:zst") as tar:
            tar.extractall(dest, filter="data")
    except (tarfile.CompressionError, ImportError):
        zstd = shutil.which("zstd")
        if not zstd:
            raise common.EvalError("extracting ARB needs Python 3.14+ or the zstd CLI")
        dec = subprocess.Popen([zstd, "-dc", str(archive)], stdout=subprocess.PIPE)
        with tarfile.open(fileobj=dec.stdout, mode="r|") as tar:
            tar.extractall(dest, filter="data")
        if dec.wait():
            raise common.EvalError(f"zstd failed on {archive}")


def _dedupe(xs):
    out = []
    for x in xs:
        if x and x not in out:
            out.append(x)
    return out


def _paths(values):
    return _dedupe(v if isinstance(v, str) else v.get("path") for v in values if isinstance(v, (str, dict)))


def arb_gold_files(sample):
    """Port of ARB's ``target_gold_files`` (agent_retrieval_bench/baseline.py)."""
    gold = sample.get("gold") or {}
    if gold.get("no_gold") is True:
        return []
    explicit = _paths(gold.get("files") or [])
    if explicit:
        return explicit
    if sample.get("task_type") == "code2test":
        return _dedupe(gold.get("related_tests") or [])
    if sample.get("task_type") == "comment2context":
        ctx = _paths(gold.get("must_context_files") or gold.get("context_files") or [])
        if ctx:
            return ctx
    return _dedupe(gold.get("root_cause_files") or []) or _dedupe(gold.get("related_tests") or [])


def arb_query(sample):
    """ARB's ``query_text_for_eval``: the query object as sorted JSON."""
    return json.dumps(sample.get("query") or {}, ensure_ascii=False, sort_keys=True)


def arb_load(raw, releases=None):
    data = raw / "data"
    chunk_files = {}
    for f in sorted((data / "corpus").glob("*/*/*.chunks.jsonl")):
        chunk_files.setdefault((f.parent.name, f.name.removesuffix(".chunks.jsonl")), f)
    tasks, corpora = [], {}
    for rel_dir in sorted((data / "benchmark").glob("*")):
        rel = rel_dir.name
        if releases and rel not in releases:
            continue
        samples = rel_dir / "samples.jsonl"
        if not samples.is_file():
            continue
        for s in common.read_jsonl(samples):
            commit = (s.get("candidate_corpus") or {}).get("base_commit") or s["base_commit"]
            key = (s["repo"].replace("/", "__"), commit)
            if key not in chunk_files:
                raise common.EvalError(f"ARB {rel}/{s['id']}: no corpus snapshot {key}")
            corpus = f"arb:{s['repo']}@{commit[:12]}"
            corpora[corpus] = {"kind": "files-jsonl", "file": str(chunk_files[key]), "path_key": "path",
                               "text_key": "text", "where": {"kind": "file"}}
            tasks.append({"id": f"arb/{rel}/{s['id']}", "dataset": f"arb-{rel.removeprefix('v2_')}",
                          "repo": s["repo"], "corpus": corpus, "query": arb_query(s),
                          "relevant": [common.target(p) for p in arb_gold_files(s)], "secondary": [],
                          "slices": [], "category": s.get("task_type") or ""})
    return tasks, corpora


# ---- SWE-Explore ---------------------------------------------------------

SWE_EXPLORE = {"dataset": "SWE-Explore-Bench/SWE-Explore-Bench", "revision": "bdb0ae45d7c337d9e1dc3ebfe2a0af6bc7c1fbd9",
               "file": "bench.final.public.jsonl",
               "sha256": "dc4f114ececd0bfb987361c26ae5e2440456e2cccb36adfccb09ea5385aec202",
               "license": "CC BY-NC-ND 4.0"}
# Where each SWE-Explore source's issue text and base commits come from.
SWE_SOURCES = {"verified": "princeton-nlp/SWE-bench_Verified", "multilingual": "SWE-bench/SWE-bench_Multilingual",
               "pro": "ScaleAI/SWE-bench_Pro"}
SWE_FIELDS = ("instance_id", "repo", "base_commit", "problem_statement")


def swe_explore_fetch(raw):
    url = (f"https://huggingface.co/datasets/{SWE_EXPLORE['dataset']}/resolve/{SWE_EXPLORE['revision']}"
           f"/{SWE_EXPLORE['file']}")
    common.download(url, raw / SWE_EXPLORE["file"], SWE_EXPLORE["sha256"])
    for name, ds in SWE_SOURCES.items():
        out = raw / f"meta-{name}.jsonl"
        if out.is_file():
            continue
        rows, offset = [], 0
        while True:
            page = common.fetch_json(f"https://datasets-server.huggingface.co/rows?dataset={ds}&config=default"
                                     f"&split=test&offset={offset}&length=100")
            batch = [{k: r["row"].get(k) for k in SWE_FIELDS} for r in page["rows"]]
            rows += batch
            offset += len(batch)
            if not batch or offset >= page.get("num_rows_total", 0):
                break
        common.write_jsonl(out, rows)


def swe_explore_load(raw):
    meta = {}
    for name in SWE_SOURCES:
        path = raw / f"meta-{name}.jsonl"
        for row in common.read_jsonl(path) if path.is_file() else []:
            meta[row["instance_id"]] = row
            meta[row["instance_id"].removeprefix("instance_")] = row
    tasks, corpora, missing = [], {}, []
    for item in common.read_jsonl(raw / SWE_EXPLORE["file"]):
        m = meta.get(item["instance_id"])
        if not m:
            missing.append(item["instance_id"])
            continue
        relevant = []
        for r in item["ground_truth"].get("read_core_regions", []):
            start, end = r.get("start"), r.get("end")
            relevant.append(common.target(r["path"], start, end if end and end > 0 else None))
        corpus = f"swe:{m['repo']}@{m['base_commit'][:12]}"
        corpora[corpus] = {"kind": "git", "url": f"https://github.com/{m['repo']}.git", "commit": m["base_commit"]}
        tasks.append({"id": f"swe-explore/{item['instance_id']}", "dataset": "swe-explore", "repo": m["repo"],
                      "corpus": corpus, "query": m["problem_statement"], "relevant": relevant, "secondary": [],
                      "slices": [], "category": item.get("dataset", "")})
    if missing:
        print(f"swe-explore: {len(missing)} instances without SWE-bench metadata, skipped", file=sys.stderr)
    return tasks, corpora


# ---- CORE-Bench -----------------------------------------------------------

CORE_BENCH = {"dataset": "zhangfw123/CORE-Bench", "revision": "23da5d97a8a4495d4bd6d5616aa86d5a12a60699",
              "license": "CC BY-NC-SA 4.0",
              "citation": "Zhang et al., CORE-Bench: A Comprehensive Benchmark for Code Retrieval in the Era of "
                          "Agentic Coding, EMNLP 2026 (arXiv:2606.11864)"}
CORE_FILES = ("corpus.jsonl", "queries.jsonl", "qrels.jsonl")
CORE_TERMS = (f"CORE-Bench is licensed {CORE_BENCH['license']} (non-commercial, share-alike, attribution). "
              f"It is fetched by this script into the gitignored cache only; never commit or redistribute it. "
              f"Cite: {CORE_BENCH['citation']}.")


def core_bench_repo_dirs(prefix):
    """Repo directories under ``data/<prefix>`` at the pinned revision."""
    url = (f"https://huggingface.co/api/datasets/{CORE_BENCH['dataset']}/tree/{CORE_BENCH['revision']}/"
           f"data/{prefix}")
    return [e["path"] for e in common.fetch_json(url) if e.get("type") == "directory"]


def core_bench_fetch(raw, prefixes, accept_license=False):
    """``prefixes`` like ``LEVEL-2/Multi-SWE-bench/expressjs__express`` or a
    whole ``LEVEL-2/Multi-SWE-bench``."""
    if not accept_license:
        raise common.EvalError(CORE_TERMS + " Re-run with --accept-license to fetch.")
    for prefix in prefixes:
        dirs = [f"data/{prefix}"] if prefix.count("/") >= 2 else core_bench_repo_dirs(prefix)
        for d in dirs:
            for f in CORE_FILES:
                url = f"https://huggingface.co/datasets/{CORE_BENCH['dataset']}/resolve/{CORE_BENCH['revision']}/{d}/{f}"
                common.download(url, raw / d / f)
    (raw / "TERMS.txt").write_text(CORE_TERMS + "\n")


def _ids(value):
    if isinstance(value, list):
        return value
    if isinstance(value, str) and value.startswith("["):
        return ast.literal_eval(value)
    return []


def core_bench_load(raw):
    tasks, corpora = [], {}
    for qfile in sorted((raw / "data").glob("*/*/*/queries.jsonl")):
        d = qfile.parent
        level, ds, repo = d.parts[-3:]
        corpus = f"core:{level}/{ds}/{repo}"
        corpora[corpus] = {"kind": "files-jsonl", "file": str(d / "corpus.jsonl"), "path_key": "_id",
                           "text_key": "text", "path_format": "docs/{}.txt"}
        qrels = {}
        for r in common.read_jsonl(d / "qrels.jsonl"):
            if r.get("score", 1) > 0:
                qrels.setdefault(r["query_id"], []).append(r["corpus_id"])
        for q in common.read_jsonl(qfile):
            task = {"id": f"core-bench/{level}/{ds}/{q['_id']}", "dataset": f"core-bench-{level.lower()}",
                    "repo": repo, "corpus": corpus, "query": q["text"],
                    "relevant": [common.target(f"docs/{c}.txt") for c in qrels.get(q["_id"], [])],
                    "secondary": [], "slices": [], "category": ds}
            cands = _ids(q.get("filtered_corpus_id"))
            if cands:
                task["candidates"] = [f"docs/{c}.txt" for c in cands]
            tasks.append(task)
    return tasks, corpora


SOURCES = {
    "semble": (semble_fetch, semble_load),
    "arb": (arb_fetch, arb_load),
    "swe-explore": (swe_explore_fetch, swe_explore_load),
    "core-bench": (core_bench_fetch, core_bench_load),
}
