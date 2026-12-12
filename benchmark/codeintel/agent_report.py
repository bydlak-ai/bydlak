#!/usr/bin/env python3
"""Render the agent-in-loop report (R29, R31, R32, R35).

Input: run records (``run.json``, written by ``harbor/bydlak_agent.py`` for
each task x arm x repetition) found under ``--runs`` directories. A record
holds the arm, the task, the proxy totals (metered tokens and cost, KTD24),
the trajectory summary (tool calls, search share, automatic-help
attachments, KTD23), wall time, the grader's verdict field ``accepted``
(``true``/``false``, or ``null`` when no grader ran) and the path of the raw
trajectory.

Per arm the report gives means over tasks with 95% percentile-bootstrap
intervals (repetitions of a task are averaged first), the solve rate and the
cost per accepted task. Against the reference arm (default ``engine-off``)
it gives paired bootstrap intervals for the continuous metrics over the
tasks both arms ran, and McNemar's exact test on the per-task solve
outcomes (discordant counts and two-sided p). With ``--split`` the dev and
held-out parts are reported in separate sections (R32). The runs table
links every raw trajectory. No thresholds and no verdict wording (R35);
rendering refuses to emit verdict words in its own prose.

    agent_report.py --runs DIR [DIR ...] --out-dir OUT [--reference engine-off]
        [--split splits/NAME.json] [--link-base URL] [--title T]

Writes ``report.md`` and ``report.json``. Exit codes: 0 written, 2 bad input.
"""

import argparse
import json
import math
import os
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import common  # noqa: E402
import report  # noqa: E402

ARM_ORDER = ("engine-off", "tools-only", "tools-assist")
# (key, label, digits) of the continuous per-task metrics.
METRICS = (
    ("cost_usd", "cost USD", 4),
    ("input_tokens", "input tokens", 0),
    ("output_tokens", "output tokens", 0),
    ("turns", "turns", 2),
    ("provider_requests", "provider requests", 2),
    ("wall_seconds", "wall s", 1),
    ("tool_calls", "tool calls", 2),
    ("search_code_share", "search_code share", 3),
    ("assist_attachments", "assist attachments", 2),
)
PAIRED = ("cost_usd", "input_tokens", "output_tokens", "turns", "wall_seconds", "tool_calls")


def load_runs(dirs):
    runs = []
    for d in dirs:
        d = Path(d)
        files = [d] if d.is_file() else sorted(d.rglob("run.json"))
        for f in files:
            r = json.loads(f.read_text(encoding="utf-8"))
            for key in ("task_id", "arm"):
                if not r.get(key):
                    raise common.EvalError(f"{f}: run record without {key}")
            r["_file"] = str(f)
            runs.append(r)
    if not runs:
        raise common.EvalError(f"no run.json under {', '.join(map(str, dirs))}")
    return runs


def run_metrics(r):
    """The per-run values the report aggregates."""
    p = r.get("proxy") or {}
    u = p.get("usage") or {}
    t = r.get("trajectory") or {}
    return {
        "cost_usd": p.get("spent_usd"),
        "input_tokens": (u.get("input_tokens", 0) + u.get("cache_read_tokens", 0) + u.get("cache_write_tokens", 0))
        if u else None,
        "output_tokens": u.get("output_tokens") if u else None,
        "turns": t.get("steps"),
        "provider_requests": p.get("requests"),
        "wall_seconds": r.get("wall_seconds"),
        "tool_calls": t.get("tool_calls"),
        "search_code_share": t.get("search_code_share"),
        "assist_attachments": t.get("assist_attachments"),
        "solved": None if r.get("accepted") is None else (1.0 if r["accepted"] else 0.0),
    }


def per_task(runs):
    """{arm: {task: averaged metrics}}, repetitions averaged; None values skipped."""
    grouped = {}
    for r in runs:
        grouped.setdefault(r["arm"], {}).setdefault(r["task_id"], []).append(run_metrics(r))
    out = {}
    for arm, tasks in grouped.items():
        out[arm] = {}
        for task, rows in tasks.items():
            avg = {}
            for k in rows[0]:
                vals = [x[k] for x in rows if x[k] is not None]
                avg[k] = sum(vals) / len(vals) if vals else None
            avg["repetitions"] = len(rows)
            out[arm][task] = avg
    return out


def mcnemar(a, b):
    """Exact McNemar on paired 0/1 outcomes: ``b01`` = a solved and b not,
    ``b10`` = b solved and a not; two-sided p from Binomial(n, 1/2)."""
    n01 = sum(1 for x, y in zip(a, b) if x and not y)
    n10 = sum(1 for x, y in zip(a, b) if y and not x)
    n = n01 + n10
    if n == 0:
        return {"n": len(a), "a_only": 0, "b_only": 0, "p": 1.0}
    k = min(n01, n10)
    tail = sum(math.comb(n, i) for i in range(k + 1)) / 2 ** n
    return {"n": len(a), "a_only": n01, "b_only": n10, "p": min(1.0, 2 * tail)}


def ratio_bootstrap(costs, solved, resamples=report.RESAMPLES, seed=report.SEED):
    """Cost per accepted task (sum cost / sum solved) with a bootstrap interval
    over tasks; None where a resample has no accepted task."""
    n = len(costs)
    if n == 0 or sum(solved) == 0:
        return {"n": n, "mean": None, "lo": None, "hi": None}
    vals = []
    for idx in report.draws(n, resamples, seed):
        s = sum(solved[i] for i in idx)
        if s:
            vals.append(sum(costs[i] for i in idx) / s)
    vals.sort()
    return {"n": n, "mean": sum(costs) / sum(solved), "lo": report.percentile(vals, 0.025),
            "hi": report.percentile(vals, 0.975), "resamples_without_accepted": resamples - len(vals)}


def arm_cell(tasks):
    cell = {"tasks": len(tasks), "runs": sum(t["repetitions"] for t in tasks.values())}
    for key, _, _ in METRICS:
        cell[key] = report.bootstrap([t[key] for t in tasks.values() if t[key] is not None])
    graded = [t for t in tasks.values() if t["solved"] is not None]
    cell["graded"] = len(graded)
    cell["solve_rate"] = report.bootstrap([t["solved"] for t in graded])
    with_cost = [t for t in graded if t["cost_usd"] is not None]
    cell["cost_per_accepted"] = ratio_bootstrap([t["cost_usd"] for t in with_cost], [t["solved"] for t in with_cost])
    return cell


def section(runs, reference):
    tasks = per_task(runs)
    arms = sorted(tasks, key=lambda a: (ARM_ORDER.index(a) if a in ARM_ORDER else len(ARM_ORDER), a))
    data = {"arms": {a: arm_cell(tasks[a]) for a in arms}, "differences": {}}
    if reference in tasks:
        ref = tasks[reference]
        for a in arms:
            if a == reference:
                continue
            common_ids = sorted(set(ref) & set(tasks[a]))
            diff = {"tasks": len(common_ids)}
            for key in PAIRED:
                ids = [i for i in common_ids if ref[i][key] is not None and tasks[a][i][key] is not None]
                diff[key] = report.paired([tasks[a][i][key] for i in ids], [ref[i][key] for i in ids])
            ids = [i for i in common_ids if ref[i]["solved"] is not None and tasks[a][i]["solved"] is not None]
            # Averaged repetitions are rounded to a per-task outcome for McNemar.
            diff["mcnemar"] = mcnemar([round(ref[i]["solved"]) for i in ids], [round(tasks[a][i]["solved"]) for i in ids])
            data["differences"][a] = diff
    return data


def fmt(ci, digits):
    return report.fmt(ci, digits)


def render_section(name, data, reference):
    lines = [f"## {name}", "",
             "| arm | tasks | runs | graded | solve rate | cost per accepted task USD | "
             + " | ".join(label for _, label, _ in METRICS) + " |",
             "|---|---:|---:|---:|---:|---:|" + "---:|" * len(METRICS)]
    for arm, c in data["arms"].items():
        lines.append(f"| {arm} | {c['tasks']} | {c['runs']} | {c['graded']} | {fmt(c['solve_rate'], 3)} | "
                     f"{fmt(c['cost_per_accepted'], 4)} | "
                     + " | ".join(fmt(c[k], d) for k, _, d in METRICS) + " |")
    lines.append("")
    if data["differences"]:
        lines += [f"### Paired differences against {reference} (arm minus {reference}, tasks both arms ran)", "",
                  "| arm | tasks | " + " | ".join(dict((k, l) for k, l, _ in METRICS)[k] for k in PAIRED)
                  + " | solved only by " + reference + " | solved only by arm | McNemar exact p |",
                  "|---|---:|" + "---:|" * (len(PAIRED) + 3)]
        digits = {k: d for k, _, d in METRICS}
        for arm, d in data["differences"].items():
            m = d["mcnemar"]
            lines.append(f"| {arm} | {d['tasks']} | " + " | ".join(fmt(d[k], digits[k]) for k in PAIRED)
                         + f" | {m['a_only']} | {m['b_only']} | {m['p']:.3f} |")
        lines.append("")
    return lines


def link_for(r, out_dir, link_base, runs_roots):
    path = r.get("trajectory_path")
    if not path:
        return "n/a"
    p = Path(path)
    if not p.is_absolute():
        p = Path(r["_file"]).parent / p
    if link_base:
        for root in runs_roots:
            try:
                return link_base.rstrip("/") + "/" + p.resolve().relative_to(Path(root).resolve()).as_posix()
            except ValueError:
                continue
    return Path(os.path.relpath(p.resolve(), Path(out_dir).resolve())).as_posix()


def render(runs, out_dir, reference="engine-off", split=None, link_base=None, runs_roots=(), title=None, meta=None):
    title = title or "Agent-in-loop evaluation"
    parts = {"all": runs}
    if split is not None:
        dev, held = set(split["dev"]), set(split["heldout"])
        parts = {"dev": [r for r in runs if r["task_id"] in dev], "heldout": [r for r in runs if r["task_id"] in held]}
        outside = [r["task_id"] for r in runs if r["task_id"] not in dev | held]
        if outside:
            raise common.EvalError(f"runs for tasks outside split {split.get('name')}: {sorted(set(outside))[:5]}")
    data = {"kind": "agent-in-loop", "title": title, "reference": reference, "meta": meta or {},
            "resamples": report.RESAMPLES, "seed": report.SEED, "split": (split or {}).get("name"),
            "split_sha256": (split or {}).get("sha256"), "sections": {}, "runs": []}
    lines = [f"# {title}", ""]
    for k, v in sorted((meta or {}).items()):
        lines.append(f"- {k}: {v}")
    configs = {}
    for r in runs:
        configs.setdefault(r["arm"], r.get("config"))
    lines += ["", "Means over tasks with 95% percentile-bootstrap intervals "
              f"({report.RESAMPLES} resamples, seed {report.SEED}); repetitions of a task are averaged first. "
              "Tokens, cost and provider requests are metered by the proxy in front of the provider (they include "
              "the harness's side calls, such as memory curation); turns (model calls of the agent loop), tool counts "
              "and automatic-help attachments come from the exported trajectories. Solve rate counts tasks the grader accepted over "
              "graded tasks; cost per accepted task is total cost over accepted tasks. No thresholds are applied.", ""]
    prose = list(lines)
    for name, rows in parts.items():
        if not rows:
            lines += [f"## {name}", "", "No runs.", ""]
            continue
        sec = section(rows, reference)
        data["sections"][name] = sec
        lines += render_section({"all": "All tasks", "dev": "Dev split", "heldout": "Held-out split"}[name], sec, reference)
    prose += lines[len(prose):]
    lines += ["## Arm configurations", ""]
    for arm, cfg in configs.items():
        lines.append(f"- {arm}: `{json.dumps(cfg, sort_keys=True)}`")
    lines += ["", "## Runs", "", "| task | arm | rep | status | accepted | cost USD | turns | tool calls | trajectory |",
              "|---|---|---:|---|---|---:|---:|---:|---|"]
    for r in sorted(runs, key=lambda r: (r["task_id"], r["arm"], r.get("repetition", 0))):
        m = run_metrics(r)
        acc = "n/a" if r.get("accepted") is None else ("yes" if r["accepted"] else "no")
        link = link_for(r, out_dir, link_base, runs_roots)
        cost = "n/a" if m["cost_usd"] is None else f"{m['cost_usd']:.4f}"
        lines.append(f"| {r['task_id']} | {r['arm']} | {r.get('repetition', 0)} | {r.get('status', 'n/a')} | {acc} | "
                     f"{cost} | {m['turns'] if m['turns'] is not None else 'n/a'} | "
                     f"{m['tool_calls'] if m['tool_calls'] is not None else 'n/a'} | [trajectory]({link}) |")
        data["runs"].append({"task_id": r["task_id"], "arm": r["arm"], "repetition": r.get("repetition", 0),
                             "status": r.get("status"), "accepted": r.get("accepted"), "metrics": m, "trajectory": link})
    md = "\n".join(lines) + "\n"
    # The no-verdict guard covers the report's own prose and tables, not task
    # ids, arm names or paths, which come from the data.
    names = {r["task_id"] for r in runs} | {r["arm"] for r in runs}
    check = "\n".join(prose)
    for n in sorted(names, key=len, reverse=True):
        check = check.replace(n, "<id>")
    hit = report.VERDICT.search(check)
    if hit:
        raise common.EvalError(f"report prose contains verdict wording: {hit.group(0)!r}")
    return data, md


def main():
    parser = argparse.ArgumentParser(description="Render the agent-in-loop report.")
    parser.add_argument("--runs", type=Path, nargs="+", required=True, help="directories holding run.json files")
    parser.add_argument("--out-dir", type=Path, required=True)
    parser.add_argument("--reference", default="engine-off")
    parser.add_argument("--split", type=Path, help="split JSON: report dev and held-out separately")
    parser.add_argument("--link-base", help="URL the runs directories are published under (release assets)")
    parser.add_argument("--title")
    args = parser.parse_args()
    try:
        runs = load_runs(args.runs)
        split = json.loads(args.split.read_text(encoding="utf-8")) if args.split else None
        data, md = render(runs, args.out_dir, args.reference, split, args.link_base, args.runs, args.title)
        args.out_dir.mkdir(parents=True, exist_ok=True)
        report.write(args.out_dir, data, md)
    except (common.EvalError, OSError, ValueError, KeyError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2
    print(json.dumps({"report": str(args.out_dir / "report.md")}))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
