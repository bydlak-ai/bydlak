#!/usr/bin/env python3
"""Render the engine-performance and retrieval reports (R29, R35).

Reports state numbers and 95% percentile-bootstrap intervals over tasks,
plus paired intervals for differences against a reference system. They
carry no thresholds and no verdict wording: the maintainer reads them and
decides (R35). ``selftest.py`` checks the wording.

    report.py retrieval --scores S.json [S.json ...] --reference SYSTEM --out-dir DIR
    report.py perf --perf P.json [P.json ...] --out-dir DIR

Each writes ``report.md`` and ``report.json`` into ``--out-dir``. Exit codes:
0 written, 2 bad input.
"""

import argparse
import json
import random
import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import common  # noqa: E402

RESAMPLES = 2000
SEED = 20261212
HEADLINE = ("ndcg@10", "recall@10", "file_recall@10", "budget_recall@2k",
            "budget_recall@4k", "budget_recall@8k")
# Words a report must not use (R35): the numbers speak for themselves.
VERDICT = re.compile(r"\b(pass(es|ed)?|fail(s|ed|ure)?|verdict|winners?|wins?|better|worse|"
                     r"significant(ly)?|recommend\w*|outperform\w*|beats?|superior|inferior)\b", re.I)


def mean(xs):
    return sum(xs) / len(xs) if xs else float("nan")


def percentile(sorted_xs, q):
    if not sorted_xs:
        return float("nan")
    i = (len(sorted_xs) - 1) * q
    lo, hi = int(i), min(int(i) + 1, len(sorted_xs) - 1)
    return sorted_xs[lo] + (sorted_xs[hi] - sorted_xs[lo]) * (i - lo)


_DRAWS = {}


def draws(n, resamples, seed):
    """The resampled index lists for n tasks; fixed by the seed, shared by
    every metric so intervals are reproducible."""
    key = (n, resamples, seed)
    if key not in _DRAWS:
        rng = random.Random(f"{seed}:{n}")
        _DRAWS[key] = [[rng.randrange(n) for _ in range(n)] for _ in range(resamples)]
    return _DRAWS[key]


def bootstrap(values, resamples=RESAMPLES, seed=SEED):
    """Mean and 95% percentile-bootstrap interval over the values."""
    n = len(values)
    if n == 0:
        return {"n": 0, "mean": None, "lo": None, "hi": None}
    means = sorted(sum(values[i] for i in idx) / n for idx in draws(n, resamples, seed))
    return {"n": n, "mean": mean(values), "lo": percentile(means, 0.025), "hi": percentile(means, 0.975)}


def paired(a, b, resamples=RESAMPLES, seed=SEED):
    """Mean of a - b over paired tasks, with a paired bootstrap interval."""
    return bootstrap([x - y for x, y in zip(a, b)], resamples, seed)


def fmt(ci, digits=3):
    if ci["mean"] is None:
        return "n/a"
    return f"{ci['mean']:.{digits}f} [{ci['lo']:.{digits}f}, {ci['hi']:.{digits}f}]"


def groups(rows):
    """Overall, then per dataset, then per slice."""
    out = {"all": rows}
    for r in rows:
        out.setdefault(f"dataset:{r['dataset']}", []).append(r)
        for s in r.get("slices", []):
            out.setdefault(f"slice:{s}", []).append(r)
    return out


def retrieval(scores, reference=None, title="Retrieval quality", meta=None):
    systems = [s["system"] for s in scores]
    if reference is not None and reference not in systems:
        raise common.EvalError(f"reference {reference!r} is not among {systems}")
    reference = reference or systems[0]
    by_system = {s["system"]: s for s in scores}
    data = {"kind": "retrieval", "title": title, "meta": meta or {}, "reference": reference,
            "resamples": RESAMPLES, "seed": SEED, "systems": {}, "differences": {}}
    for s in scores:
        g = groups(s["tasks"])
        entry = {"config": s.get("config", {}), "groups": {}}
        for name, rows in g.items():
            ans = [r for r in rows if r["answerable"]]
            una = [r for r in rows if not r["answerable"]]
            cell = {m: bootstrap([r[m] for r in ans]) for m in s["metrics"]}
            cell["false_abstention"] = bootstrap([1.0 if r["abstained"] else 0.0 for r in ans])
            cell["abstention_on_unanswerable"] = bootstrap([1.0 if r["abstained"] else 0.0 for r in una])
            cell["missing"] = sum(r.get("missing", False) for r in rows)
            lat = sorted(r["latency_ms"] for r in rows if r.get("latency_ms") is not None)
            cell["latency_ms_p50"] = percentile(lat, 0.5) if lat else None
            cell["tasks"] = len(rows)
            entry["groups"][name] = cell
        data["systems"][s["system"]] = entry
    ref_rows = {r["id"]: r for r in by_system[reference]["tasks"] if r["answerable"]}
    for s in scores:
        if s["system"] == reference:
            continue
        rows = [r for r in s["tasks"] if r["answerable"] and r["id"] in ref_rows]
        data["differences"][s["system"]] = {
            m: paired([r[m] for r in rows], [ref_rows[r["id"]][m] for r in rows])
            for m in ("ndcg@10", "recall@10", "budget_recall@4k")}
    return data, render_retrieval(data)


def render_retrieval(data):
    lines = [f"# {data['title']}", ""]
    for k, v in sorted(data["meta"].items()):
        lines.append(f"- {k}: {v}")
    lines += ["", f"Means over tasks with 95% percentile-bootstrap intervals ({data['resamples']} resamples, "
              f"seed {data['seed']}). No thresholds are applied; see README for metric definitions.", ""]
    systems = list(data["systems"])
    group_names = []
    for s in systems:
        for g in data["systems"][s]["groups"]:
            if g not in group_names:
                group_names.append(g)
    for g in group_names:
        lines += [f"## {g}", "", "| system | tasks | " + " | ".join(HEADLINE) + " | false abstention | p50 ms |",
                  "|---|---:|" + "---:|" * (len(HEADLINE) + 2)]
        for s in systems:
            cell = data["systems"][s]["groups"].get(g)
            if not cell:
                continue
            lat = cell["latency_ms_p50"]
            lines.append(f"| {s} | {cell['tasks']} | " + " | ".join(fmt(cell[m]) for m in HEADLINE)
                         + f" | {fmt(cell['false_abstention'])} | {'n/a' if lat is None else f'{lat:.1f}'} |")
        una = [(s, data["systems"][s]["groups"][g]["abstention_on_unanswerable"]) for s in systems
               if g in data["systems"][s]["groups"]]
        if any(c["n"] for _, c in una):
            lines += ["", "Abstention on unanswerable tasks: "
                      + "; ".join(f"{s} {fmt(c)}" for s, c in una)]
        lines.append("")
    if data["differences"]:
        lines += [f"## Paired differences against {data['reference']} (system minus reference, all answerable tasks)",
                  "", "| system | n | ndcg@10 | recall@10 | budget_recall@4k |", "|---|---:|---:|---:|---:|"]
        for s, d in data["differences"].items():
            lines.append(f"| {s} | {d['ndcg@10']['n']} | {fmt(d['ndcg@10'])} | {fmt(d['recall@10'])} | "
                         f"{fmt(d['budget_recall@4k'])} |")
        lines.append("")
    lines += ["## Configurations", ""]
    for s in systems:
        lines.append(f"- {s}: `{json.dumps(data['systems'][s]['config'], sort_keys=True)}`")
    return "\n".join(lines) + "\n"


def mib(n):
    return f"{n / 1048576:.1f} MiB"


def perf(runs, title="Engine performance", meta=None):
    data = {"kind": "engine-performance", "title": title, "meta": meta or {}, "runs": runs}
    lines = [f"# {title}", ""]
    for k, v in sorted((meta or {}).items()):
        lines.append(f"- {k}: {v}")
    lines += ["", "Single runs per corpus; times in milliseconds. Query latency is the ranking call "
              "(`search_outcome`, top 10, no rendering), nearest-rank over every repeated query after one "
              "untimed warm-up round; peak RSS is per phase process. The one-file re-read reuses cached embeddings "
              "of unchanged chunks.", "",
              "| corpus | config | files | chunks | cold index | cold RSS | warm index | warm RSS | rescan (no change) "
              "| one-file re-read p50 | query p50 | query p95 | queries x repeats |",
              "|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|"]
    for r in runs:
        c, w, cfg = r["cold"], r["warm"], r["config"]
        lines.append(
            f"| {r.get('label', r['corpus'])} | {cfg['lexical']}/{cfg['chunk_bytes']} | {c['files']} | {c['chunks']} "
            f"| {c['index_ms']:.0f} | {mib(c['max_rss_bytes'])} | {w['index_ms']:.0f} | {mib(w['max_rss_bytes'])} "
            f"| {w['rescan_unchanged_ms']:.0f} | {w['reread_file_ms_p50']:.1f} | {w['query_p50_ms']:.2f} "
            f"| {w['query_p95_ms']:.2f} | {w['query_samples']} |")
    lines.append("")
    sizes = {}
    for r in runs:
        sizes.update(r.get("binaries", {}))
    if sizes:
        lines += ["## Binary size", "", "| binary | bytes | size |", "|---|---:|---:|"]
        for label, b in sorted(sizes.items()):
            lines.append(f"| {label} | {b['bytes']} | {mib(b['bytes'])} |")
        lines.append("")
    lines += ["Cold: empty disk cache, every chunk embedded (model load timed separately: "
              + ", ".join(f"{r['cold']['model_load_ms']:.0f} ms" for r in runs)
              + "). Warm: the same cache reopened, nothing re-embedded "
              + "(embedded: " + ", ".join(str(r["warm"]["embedded"]) for r in runs) + ").", ""]
    return data, "\n".join(lines)


def write(out_dir, data, markdown):
    out_dir = Path(out_dir)
    common.write_json(out_dir / "report.json", data)
    (out_dir / "report.md").write_text(markdown, encoding="utf-8")


def main():
    parser = argparse.ArgumentParser(description="Render a code-intelligence evaluation report.")
    subs = parser.add_subparsers(dest="command", required=True)
    r = subs.add_parser("retrieval")
    r.add_argument("--scores", type=Path, nargs="+", required=True)
    r.add_argument("--reference", help="system the paired differences are taken against (default: first)")
    r.add_argument("--title", default="Retrieval quality")
    r.add_argument("--out-dir", type=Path, required=True)
    p = subs.add_parser("perf")
    p.add_argument("--perf", type=Path, nargs="+", required=True)
    p.add_argument("--title", default="Engine performance")
    p.add_argument("--out-dir", type=Path, required=True)
    args = parser.parse_args()
    try:
        if args.command == "retrieval":
            scores = [json.loads(f.read_text(encoding="utf-8")) for f in args.scores]
            data, md = retrieval(scores, args.reference, args.title)
        else:
            runs = [json.loads(f.read_text(encoding="utf-8")) for f in args.perf]
            data, md = perf(runs, args.title)
        write(args.out_dir, data, md)
    except (common.EvalError, OSError, ValueError, KeyError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2
    print(json.dumps({"report": str(args.out_dir / "report.md")}))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
