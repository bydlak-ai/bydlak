#!/usr/bin/env python3
"""Grade saved agent patches with SWE-rebench's own harness (R33).

SWE-rebench tasks are graded by the dataset's fork of the SWE-bench harness
(https://github.com/SWE-rebench/SWE-bench-fork) inside the prebuilt task
images it publishes on Docker Hub (namespace ``swerebench``). Only tasks
with such an image can be graded here; the rest stay ungraded (``accepted``
null) rather than being built locally.

    grade.py rows --ids FILE --out ROWS.jsonl
        Full dataset rows (tests, test patch, install config) for the ids
        in FILE, one per line, keeping only tasks whose image exists.
    grade.py run --runs RUNS --rows ROWS.jsonl --harness DIR [--workers N] [--gold]
        Grades every RUNS/<arm>/<task>/r<N>/patch.diff whose task is in
        ROWS and writes the verdict into that run's run.json (``accepted``
        and ``grade``). ``--gold`` grades the dataset's own patches instead,
        as a check of the harness, and writes nothing into the runs.

The harness runs from its own virtualenv (``DIR/.venv``); its logs go to
RUNS/../grading/. Exit codes: 0 done, 2 error.
"""

import argparse
import json
from pathlib import Path
import subprocess
import sys
import time
import urllib.error
import urllib.parse

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent))
import common  # noqa: E402

DATASET = "nebius/SWE-rebench"
NAMESPACE = "swerebench"
PREFIX = "swe-rebench_"


def image_name(iid):
    """The harness's name for a task's prebuilt image."""
    return f"{NAMESPACE}/sweb.eval.x86_64.{iid.lower()}".replace("__", "_1776_")


def image_exists(iid, fetch_json=common.fetch_json):
    repo = image_name(iid).split("/", 1)[1]
    try:
        fetch_json(f"https://hub.docker.com/v2/repositories/{NAMESPACE}/{repo}/", attempts=2)
        return True
    except (common.EvalError, urllib.error.HTTPError):
        return False


def fetch_row(iid, fetch_json=common.fetch_json):
    where = urllib.parse.quote(f"\"instance_id\"='{iid}'")
    q = urllib.parse.quote(DATASET, safe="")
    page = fetch_json(f"https://datasets-server.huggingface.co/filter?dataset={q}&config=default&split=test"
                      f"&where={where}")
    rows = page.get("rows") or []
    if len(rows) != 1:
        raise common.EvalError(f"{iid}: {len(rows)} rows in {DATASET}")
    return rows[0]["row"]


def rows(ids, out, fetch_json=common.fetch_json):
    kept, skipped = [], []
    for iid in ids:
        if not image_exists(iid, fetch_json):
            skipped.append(iid)
            continue
        kept.append(fetch_row(iid, fetch_json))
    common.write_jsonl(out, kept)
    return kept, skipped


def runs_by_group(runs):
    """{(arm, rep): {instance_id: run_dir}} for every run with a run.json."""
    groups = {}
    for rj in sorted(Path(runs).glob("*/*/r*/run.json")):
        run = rj.parent
        arm, slug, rep = run.parent.parent.name, run.parent.name, run.name
        if not slug.startswith(PREFIX):
            continue
        groups.setdefault((arm, rep), {})[slug[len(PREFIX):]] = run
    return groups


# With a prebuilt image the harness drops the task's install command, trusting
# the image's own install. In many SWE-rebench images that install points at
# /<repo> while the code sits in /testbed, so the package cannot be imported
# and even the dataset's own fix fails. Keeping the install command reinstalls
# it from /testbed before the tests run.
KEEP_INSTALL = (
    "import runpy, swebench.harness.test_spec.test_spec as t; "
    "keep = t._make_remote_eval_compatible; "
    "t._make_remote_eval_compatible = lambda script, install: keep(script, None); "
    "runpy.run_module('swebench.harness.run_evaluation', run_name='__main__')"
)


def harness_cmd(harness, dataset, preds, run_id, workers, report_dir):
    return [str(Path(harness) / ".venv" / "bin" / "python"), "-c", KEEP_INSTALL,
            "--dataset_name", str(dataset), "--split", "test", "--predictions_path", str(preds),
            "--max_workers", str(workers), "--run_id", run_id, "--namespace", NAMESPACE,
            "--timeout", "1800", "--report_dir", str(report_dir), "--cache_level", "instance"]


def row_image(row):
    return row.get("image_name") or row.get("docker_image") or image_name(row["instance_id"])


def pull_images(rows, attempts=4, pause=120, run=subprocess.run, sleep=time.sleep):
    """Pulls each task image once, one at a time, retrying Docker Hub errors
    (anonymous pulls are rate limited); images stay for later gradings.
    Returns the ids whose image could not be pulled."""
    failed = []
    for row in rows:
        img = row_image(row)
        if run(["docker", "image", "inspect", img], capture_output=True).returncode == 0:
            continue
        for i in range(attempts):
            if run(["docker", "pull", "-q", "--platform", "linux/amd64", img], capture_output=True).returncode == 0:
                break
            if i + 1 < attempts:
                sleep(pause * (i + 1))
        else:
            failed.append(row["instance_id"])
    return failed


def verdict(work, run_id, model, iid):
    """True/False from the harness's per-instance report, None when it has none."""
    p = work / "logs" / "run_evaluation" / run_id / model / iid / "report.json"
    if not p.is_file():
        return None, None
    rep = json.loads(p.read_text()).get(iid) or {}
    return bool(rep.get("resolved")), str(p)


def grade(runs, rows_path, harness, workers=4, gold=False, run=subprocess.run, force=False, retries=2):
    runs, harness = Path(runs).resolve(), Path(harness).resolve()
    work = runs.parent / "grading"
    work.mkdir(parents=True, exist_ok=True)
    rows_by_id = {r["instance_id"]: r for r in common.read_jsonl(rows_path)}
    summary = {}
    pull_failed = pull_images(list(rows_by_id.values()))
    if pull_failed:
        print(json.dumps({"event": "pull_failed", "tasks": pull_failed}), flush=True)
    if gold:
        groups = {("gold", "r0"): {iid: None for iid in rows_by_id}}
    else:
        groups = runs_by_group(runs)
    for (arm, rep), tasks in sorted(groups.items()):
        ids = sorted(i for i in tasks if i in rows_by_id and i not in pull_failed
                     and (gold or force or json.loads((tasks[i] / "run.json").read_text()).get("accepted") is None))
        if not ids:
            continue
        run_id = f"{arm}-{rep}"
        preds = work / f"{run_id}.predictions.jsonl"
        lines = []
        for iid in ids:
            patch = rows_by_id[iid]["patch"] if gold else (tasks[iid] / "patch.diff").read_text(errors="replace") \
                if (tasks[iid] / "patch.diff").is_file() else ""
            lines.append({"instance_id": iid, "model_name_or_path": arm, "model_patch": patch})
        common.write_jsonl(preds, [ln for ln in lines if ln["model_patch"].strip()])
        cmd = harness_cmd(harness, Path(rows_path).resolve(), preds, run_id, workers, work)
        for _ in range(1 + retries):  # a rerun grades only the instances still without a report
            with open(work / f"{run_id}.log", "a") as log:
                run(cmd, cwd=work, stdout=log, stderr=subprocess.STDOUT, check=False)
            if all(verdict(work, run_id, arm, ln["instance_id"])[0] is not None
                   for ln in lines if ln["model_patch"].strip()):
                break
        results = {}
        for line in lines:
            iid = line["instance_id"]
            ok, report = verdict(work, run_id, arm, iid)
            if not line["model_patch"].strip():
                ok, report = False, None  # nothing to apply: not solved
            results[iid] = ok
            if not gold:
                rj = tasks[iid] / "run.json"
                rec = json.loads(rj.read_text())
                rec["accepted"] = ok
                rec["grade"] = {"harness": "SWE-rebench/SWE-bench-fork", "image": row_image(rows_by_id[iid]),
                                "run_id": run_id, "report": report}
                rj.write_text(json.dumps(rec, indent=1, sort_keys=True) + "\n")
        summary[run_id] = {"graded": sum(v is not None for v in results.values()),
                           "accepted": sum(bool(v) for v in results.values()), "tasks": len(results),
                           "no_result": sorted(i for i, v in results.items() if v is None)}
        print(json.dumps({"event": "graded", "group": run_id, **summary[run_id]}), flush=True)
    return summary


def main():
    parser = argparse.ArgumentParser(description="Grade agent patches with SWE-rebench's harness.")
    subs = parser.add_subparsers(dest="command", required=True)
    r = subs.add_parser("rows")
    r.add_argument("--ids", type=Path, required=True)
    r.add_argument("--out", type=Path, required=True)
    g = subs.add_parser("run")
    g.add_argument("--runs", type=Path, required=True)
    g.add_argument("--rows", type=Path, required=True)
    g.add_argument("--harness", type=Path, required=True)
    g.add_argument("--workers", type=int, default=4)
    g.add_argument("--gold", action="store_true")
    g.add_argument("--force", action="store_true", help="grade runs that already have a verdict again")
    args = parser.parse_args()
    try:
        if args.command == "rows":
            ids = [line.strip() for line in args.ids.read_text().splitlines() if line.strip()]
            kept, skipped = rows(ids, args.out)
            print(json.dumps({"rows": len(kept), "without_image": skipped, "out": str(args.out)}))
        else:
            grade(args.runs, args.rows, args.harness, args.workers, args.gold, force=args.force)
    except common.EvalError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
