#!/usr/bin/env python3
"""Runs the agent pilot: every arm on each of N tasks, behind a total spend cap.

    pilot.py run --source swe-rebench --split splits/NAME.json [--part dev|heldout] --limit 40 \\
        --version vX.Y.Z --upstream URL --cap-total-usd 1000 --jobs 3 --out RUNS [--arm ARM ...]

Tasks are the split's dev tasks from SOURCE, taken in the seeded order
``tasks.py`` uses, so a smaller pilot is a prefix of a larger one. The queue
is task-major: the arms of one task run next to each other, so a pilot cut
short by the cap still leaves whole, paired tasks.

Each run gets its own copy of the task checkout and goes through
``bydlak_agent.run_with_proxy`` (its own proxy, token and per-run cap). The
run's diff is saved as ``patch.diff`` for grading later with the dataset's
own harness, and the checkout is then removed.

**Total cap.** A run starts only while spent + (running runs + 1) x the
per-run cap stays within ``--cap-total-usd``, so the total can be passed only
by what requests already in flight cost when a per-run cap is hit.

A run directory that already has ``run.json`` is skipped, so the same
command resumes a stopped pilot. ``pilot.jsonl`` logs every start and end.
Each run's index cache and temp files (``home/.cache``, ``home/tmp``) are
removed once the run is recorded, and no run starts while the output disk
has less than ``--min-free-gb`` free.

Exit codes: 0 every queued run done, 3 stopped at the total cap, 4 stopped
for low disk space, 2 error.
"""

import argparse
import json
import os
from pathlib import Path
import random
import shutil
import subprocess
import sys
import threading
import time
import uuid

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(ROOT))
sys.path.insert(0, str(ROOT / "agent_tasks"))
sys.path.insert(0, str(ROOT / "proxy"))
import bydlak_agent as agent  # noqa: E402
import common  # noqa: E402
import metering  # noqa: E402
import others  # noqa: E402
import proxy as meter_proxy  # noqa: E402
import tasks as task_sets  # noqa: E402


class PilotError(Exception):
    pass


def pick_tasks(tasks, split=None, limit=None, seed=task_sets.SEED, part="dev"):
    """The split's ``part`` (dev or heldout; all tasks without a split), in
    seeded order, first ``limit``."""
    if split is not None:
        keep = set(split[part])
        tasks = [t for t in tasks if t["id"] in keep]
    tasks = sorted(tasks, key=lambda t: task_sets.order_key(seed, t["id"]))
    return tasks[:limit] if limit else tasks


def queue(tasks, arms, repetitions=1, seed=task_sets.SEED):
    """(task, arm, repetition) in rounds: each round runs one arm of every
    task, so runs of the same task sit a whole round apart and never overlap
    while there are more tasks than jobs (no run can lean on another run of
    its task). The arm order of each task is shuffled by a seed so no arm
    always goes first."""
    orders = {}
    for t in tasks:
        for r in range(repetitions):
            order = list(arms)
            random.Random(task_sets.order_key(seed, f"{t['id']}/{r}")).shuffle(order)
            orders[(t["id"], r)] = order
    out = []
    for r in range(repetitions):
        for i in range(len(arms)):
            out += [(t, orders[(t["id"], r)][i], r) for t in tasks]
    return out


class Budget:
    """Spend so far plus a reservation of the per-run cap for each running run."""

    def __init__(self, total, per_run, spent=0.0):
        self.total, self.per_run, self.spent, self.running = total, per_run, spent, 0
        self.lock = threading.Lock()

    def try_start(self):
        with self.lock:
            if self.spent + (self.running + 1) * self.per_run > self.total + 1e-9:
                return False
            self.running += 1
            return True

    def finish(self, spent):
        with self.lock:
            self.running -= 1
            self.spent += spent


def run_dir(out, task, arm, rep):
    return Path(out) / "runs" / arm / common.safe_key(task["id"]) / f"r{rep}"


# Files a harness keeps for itself in the checkout (Aider's tag cache and
# history), never part of the agent's change.
HARNESS_FILES = (".aider*", ".aider*/**")
# Build output an agent leaves behind while testing; it is never part of a fix,
# and a container that already has it refuses the whole patch.
BUILD_FILES = ("**/__pycache__/**", "**/*.pyc", "**/*.egg-info/**", "**/.coverage", "**/.pytest_cache/**")


def save_patch(repo, path, base="HEAD"):
    """The run's changes against the base commit, new files included (and
    commits the agent made, when ``base`` is the commit the run started at)."""
    subprocess.run(["git", "-C", str(repo), "add", "-A", "-N"], check=False, capture_output=True)
    diff = subprocess.run(["git", "-C", str(repo), "diff", "--binary", base, "--", "."]
                          + [f":(exclude,glob){g}" for g in HARNESS_FILES + BUILD_FILES], capture_output=True)
    Path(path).write_bytes(diff.stdout)


class Pilot:
    def __init__(self, cfg, items, out, run_one, budget, jobs, log, min_free_bytes=0, free_bytes=None):
        self.cfg, self.items, self.out, self.run_one, self.budget = cfg, items, Path(out), run_one, budget
        self.jobs, self.log = jobs, log
        self.min_free = min_free_bytes
        self.free_bytes = free_bytes or (lambda: shutil.disk_usage(self.out).free)
        self.next = 0
        self.capped = False
        self.low_disk = False
        self.lock = threading.Lock()
        self.errors = []

    def _take(self):
        with self.lock:
            while self.next < len(self.items):
                item = self.items[self.next]
                if (run_dir(self.out, *item) / "run.json").is_file():
                    self.next += 1
                    continue
                if self.min_free and self.free_bytes() < self.min_free:
                    self.low_disk = True
                    return None
                if not self.budget.try_start():
                    self.capped = True
                    return None
                self.next += 1
                return item
            return None

    def _worker(self):
        while not (self.capped or self.low_disk):
            item = self._take()
            if item is None:
                return
            task, arm, rep = item
            self.log({"event": "start", "task": task["id"], "arm": arm, "repetition": rep})
            spent, rec = 0.0, None
            try:
                rec = self.run_one(task, arm, rep, run_dir(self.out, task, arm, rep))
                spent = float(rec["proxy"]["spent_usd"])
            except Exception as exc:  # noqa: BLE001 - one broken run must not stop the pilot
                self.errors.append(f"{task['id']}/{arm}: {exc}")
                self.log({"event": "error", "task": task["id"], "arm": arm, "repetition": rep, "error": str(exc)})
                spent = read_spent(run_dir(self.out, task, arm, rep))
            finally:
                self.budget.finish(spent)
            if rec is not None:
                t = rec.get("trajectory") or {}
                self.log({"event": "end", "task": task["id"], "arm": arm, "repetition": rep, "status": rec["status"],
                          "spent_usd": spent, "total_spent_usd": round(self.budget.spent, 6),
                          "wall_seconds": rec.get("wall_seconds"), "requests": rec["proxy"]["requests"],
                          "tool_calls": t.get("tool_calls")})

    def run(self):
        threads = [threading.Thread(target=self._worker) for _ in range(self.jobs)]
        for th in threads:
            th.start()
        for th in threads:
            th.join()
        return 3 if self.capped else 4 if self.low_disk else 0


def read_spent(rdir):
    """Spend a run's proxy recorded, even when the run itself failed."""
    p = Path(rdir) / "proxy" / "totals.json"
    try:
        return float(json.loads(p.read_text())["spent_usd"])
    except (OSError, ValueError, KeyError):
        return 0.0


def spent_so_far(out):
    return sum(read_spent(p.parent.parent) for p in (Path(out) / "runs").glob("*/*/r*/proxy/totals.json"))


def make_run_one(cfg, binary_info, out, upstream, key, prices, model=None, grade_cmd=None):
    templates = Path(out) / "checkouts"

    def workroot():
        root = Path(out) / "work"
        root.mkdir(exist_ok=True)
        root.chmod(0o311)  # enter a known folder and make new ones, never list them
        return root
    tlock = threading.Lock()
    task_locks = {}

    def template(task):
        with tlock:
            lock = task_locks.setdefault(task["id"], threading.Lock())
        with lock:
            dest = templates / common.safe_key(task["id"])
            if not (dest / "instruction.txt").is_file():
                if dest.exists():
                    shutil.rmtree(dest)
                task_sets.prepare(task, dest)
            return dest

    def run_one(task, arm, rep, rdir):
        tmpl = template(task)
        rdir = Path(rdir)
        if rdir.exists():
            shutil.rmtree(rdir)  # a run that never wrote run.json starts over
        # The checkout and HOME live in a fresh random folder under a root no
        # agent can list, so no run can find another run's files from its own.
        box = workroot() / uuid.uuid4().hex
        work, home = box / "repo", box / "home"
        shutil.copytree(tmpl / "repo", work, symlinks=True)
        base = subprocess.run(["git", "-C", str(work), "rev-parse", "HEAD"], capture_output=True, text=True,
                              check=True).stdout.strip()
        instruction = (tmpl / "instruction.txt").read_text("utf-8")
        try:
            if arm in others.HARNESSES:
                rec = others.run_with_proxy(arm, cfg, work, instruction, rdir, task["id"], upstream=upstream,
                                            upstream_key=key, prices=prices, repetition=rep, home=home)
            else:
                rec = agent.run_with_proxy(cfg, arm, binary_info, work, instruction, rdir, task["id"],
                                           upstream=upstream, upstream_key=key, prices=prices, repetition=rep,
                                           model=model, grade_cmd=grade_cmd, home=home)
            save_patch(work, rdir / "patch.diff", base)
        finally:
            shutil.rmtree(box, ignore_errors=True)
        return rec

    return run_one


def main():
    parser = argparse.ArgumentParser(description="Run the agent pilot behind a total spend cap.")
    subs = parser.add_subparsers(dest="command", required=True)
    r = subs.add_parser("run")
    r.add_argument("--source", choices=sorted(task_sets.SOURCES), required=True)
    r.add_argument("--split", type=Path, help="splits/NAME.json; only its --part tasks run")
    r.add_argument("--part", choices=("dev", "heldout"), default="dev")
    r.add_argument("--arm", action="append", dest="only_arms", help="run only this arm (repeatable)")
    r.add_argument("--harness", action="append", default=[], choices=others.HARNESSES,
                   help="also run this other harness as an arm (repeatable)")
    r.add_argument("--limit", type=int, required=True)
    r.add_argument("--repetitions", type=int, default=1)
    r.add_argument("--arms", type=Path, default=agent.ARMS)
    r.add_argument("--version", help="published release tag")
    r.add_argument("--binary", help="local binary (dry runs against a fake provider only)")
    r.add_argument("--model", help="model override (dry runs only)")
    r.add_argument("--upstream", help="provider base URL")
    r.add_argument("--upstream-key-env")
    r.add_argument("--no-upstream-key", action="store_true")
    r.add_argument("--prices", type=Path, default=ROOT / "proxy" / "prices.json")
    r.add_argument("--cap-total-usd", type=float, required=True)
    r.add_argument("--jobs", type=int, default=3)
    r.add_argument("--min-free-gb", type=float, default=5.0, help="start no run below this much free disk")
    r.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    try:
        cfg = agent.load_arms(args.arms)
        if (args.model or args.no_upstream_key) and not args.binary:
            raise PilotError("--model and --no-upstream-key are for dry runs with --binary only")
        key = None
        if not args.no_upstream_key:
            env = args.upstream_key_env or meter_proxy.DEFAULT_KEY_ENV[cfg["model"]["provider"]]
            key = os.environ.get(env)
            if not key:
                raise PilotError(f"{env} is not set")
        per_run = float(cfg["model"]["spend_cap_usd"])
        if args.cap_total_usd < per_run:
            raise PilotError("--cap-total-usd is below the per-run cap")
        info = agent.resolve_binary(args.binary, args.version)[1]
        split = json.loads(args.split.read_text("utf-8")) if args.split else None
        tasks = pick_tasks(task_sets.read_tasks(args.source), split, args.limit, part=args.part)
        if not tasks:
            raise PilotError("no tasks selected")
        arms = list(cfg["arms"])
        if args.only_arms:
            unknown = sorted(set(args.only_arms) - set(arms) - {"none"})  # "none": other harnesses only
            if unknown:
                raise PilotError(f"unknown arm(s) {unknown}")
            arms = [a for a in arms if a in args.only_arms]
        arms += [h for h in args.harness if h not in arms]
        items = queue(tasks, arms, args.repetitions)
        out = args.out.resolve()
        out.mkdir(parents=True, exist_ok=True)
        common.write_json(out / "pilot.json", {"source": args.source, "split": str(args.split) if args.split else None,
                                               "part": args.part,
                                               "tasks": [t["id"] for t in tasks], "arms": arms,
                                               "repetitions": args.repetitions, "model": cfg["model"],
                                               "cap_total_usd": args.cap_total_usd, "bydlak": info})
        loglock = threading.Lock()

        def log(event):
            event = dict(event, ts=round(time.time(), 3))
            with loglock, open(out / "pilot.jsonl", "a", encoding="utf-8") as f:
                f.write(json.dumps(event) + "\n")
            print(json.dumps(event), flush=True)

        budget = Budget(args.cap_total_usd, per_run, spent_so_far(out))
        run_one = make_run_one(cfg, info, out, args.upstream, key, metering.load_prices(args.prices), args.model)
        pilot = Pilot(cfg, items, out, run_one, budget, args.jobs, log, int(args.min_free_gb * 2**30))
        code = pilot.run()
        log({"event": "done", "capped": pilot.capped, "low_disk": pilot.low_disk,
             "total_spent_usd": round(budget.spent, 6),
             "errors": len(pilot.errors)})
        return code
    except (PilotError, agent.AdapterError, meter_proxy.ProxyError, common.EvalError, OSError, ValueError,
            KeyError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
