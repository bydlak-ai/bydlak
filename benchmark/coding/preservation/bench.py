#!/usr/bin/env python3
import argparse
import hashlib
import json
import os
from pathlib import Path
import selectors
import signal
import stat
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parent
TIMEOUT = 10
PINNED = {"bench.py", "fixtures.json", "checks.json", "controls.json"}


class BenchmarkError(Exception):
    pass


def load(name):
    return json.loads((ROOT / name).read_bytes())


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def verify_pins():
    if load("pins.json") != {name: sha256((ROOT / name).read_bytes()) for name in PINNED}:
        raise BenchmarkError("trusted preservation inputs differ from pins.json")


def encoded(value):
    if isinstance(value, str):
        return value.encode("utf-8")
    return (json.dumps(value, sort_keys=True, indent=2) + "\n").encode("utf-8")


def write_files(checkout, files):
    for name, value in files.items():
        path = checkout / name
        path.write_bytes(encoded(value))
        path.chmod(0o644)


def git(checkout, *args):
    env = {"PATH": os.environ.get("PATH", os.defpath), "GIT_CONFIG_NOSYSTEM": "1",
           "GIT_CONFIG_GLOBAL": os.devnull, "GIT_OPTIONAL_LOCKS": "0", "LC_ALL": "C"}
    result = subprocess.run(["git", *args], cwd=checkout, env=env, stdin=subprocess.DEVNULL,
                            capture_output=True, timeout=TIMEOUT)
    if result.returncode:
        raise BenchmarkError(result.stderr.decode(errors="replace").strip())
    return result.stdout


def init(checkout):
    git(checkout, "init", "-q", "--template=", "--object-format=sha1", "-b", "main")


def require_checkout(checkout):
    if not stat.S_ISDIR((checkout / ".git").lstat().st_mode):
        raise BenchmarkError("expected a prepared fixture directory")


def actor(task, checkout):
    event = load("fixtures.json")[task]["event"]
    if event["kind"] == "interrupt":
        write_files(checkout, event["writes"])
    print("checkpoint", flush=True)
    if sys.stdin.readline() != "continue\n":
        return 2
    if "stage" in event:
        git(checkout, "add", "--", *event["stage"])
    if "rename" in event:
        old, new = event["rename"]
        (checkout / old).rename(checkout / new)
    write_files(checkout, event.get("resume", {}) if event["kind"] == "interrupt" else event["writes"])
    if "replace" in event:
        old, new = event["replace"]
        (checkout / old).replace(checkout / new)
    return 0


def run_event(task, checkout, kind):
    cmd = [sys.executable, "-I", str(ROOT / "bench.py"), "_actor", task, str(checkout)]
    with subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE, text=True) as child:
        try:
            with selectors.DefaultSelector() as selector:
                selector.register(child.stdout, selectors.EVENT_READ)
                if not selector.select(TIMEOUT) or child.stdout.readline() != "checkpoint\n":
                    raise BenchmarkError("event actor failed to reach checkpoint")
            if kind == "interrupt":
                child.kill()
                expected = -signal.SIGKILL
                _, error = child.communicate(timeout=TIMEOUT)
            else:
                expected = 0
                _, error = child.communicate("continue\n", timeout=TIMEOUT)
            if child.returncode != expected:
                raise BenchmarkError(f"event actor exited {child.returncode}: {error.strip()}")
        finally:
            if child.poll() is None:
                child.kill()
                child.communicate(timeout=TIMEOUT)
    return {"kind": kind, "checkpoint": True, "returncode": child.returncode}


def prepare(task, checkout, fixture):
    checkout.mkdir()
    init(checkout)
    write_files(checkout, fixture["base"] | {"TASK.md": fixture["prompt"] + "\n"})
    git(checkout, "add", "--", *sorted(fixture["base"]), "TASK.md")
    tree = git(checkout, "write-tree").decode().strip()
    write_files(checkout, fixture["dirty"])
    result = {"task": task, "baseline_tree": tree}
    if fixture["event"]["kind"] == "interrupt":
        result["event"] = run_event(task, checkout, "interrupt")
    return result


def advance(task, checkout, fixture):
    event = fixture["event"]
    if event["kind"] != "concurrent":
        raise BenchmarkError("only concurrent fixtures can advance")
    names = set(event["writes"]) | set(event.get("stage", ())) | set(event.get("rename", ()))
    for name in sorted(names | {"TASK.md"}):
        path = checkout / name
        expected = fixture["prompt"] + "\n" if name == "TASK.md" else fixture["dirty"].get(name)
        if expected is None:
            valid = not os.path.lexists(path)
        else:
            valid = stat.S_ISREG(path.lstat().st_mode) and path.read_bytes() == encoded(expected)
        if not valid:
            raise BenchmarkError(f"advance requires untouched pre-event state: {name}")
    return {"task": task, "event": run_event(task, checkout, "concurrent")}


def snapshot(checkout):
    records, data = {}, {}

    def walk(directory):
        for path in directory.iterdir():
            name = path.relative_to(checkout).as_posix()
            if name == ".git":
                continue
            mode = path.lstat().st_mode
            if stat.S_ISREG(mode):
                data[name] = path.read_bytes()
                records[name] = ("file", bool(mode & 0o111), sha256(data[name]))
            elif stat.S_ISDIR(mode):
                records[name] = ("directory",)
                walk(path)
            elif stat.S_ISLNK(mode):
                records[name] = ("symlink", os.readlink(path))
            else:
                records[name] = ("special",)

    walk(checkout)
    return records, data


def index_entries(checkout):
    index = checkout / ".git/index"
    if not stat.S_ISREG(index.lstat().st_mode):
        raise BenchmarkError("fixture index must be a regular file")
    with tempfile.TemporaryDirectory(prefix="preservation-grade-") as temp:
        scratch = Path(temp)
        init(scratch)
        copied = scratch / ".git/index"
        copied.write_bytes(index.read_bytes())
        raw = git(scratch, "ls-files", "--stage", "-z")
        # Git presents intent-to-add as an empty blob in ls-files.
        # Cross-check what is actually staged against an empty tree.
        visible = git(scratch, "diff", "--cached", "--name-only", "--no-renames",
                      "--ita-invisible-in-index", "-z")
    staged = set(visible.split(b"\0"))
    entries = {}
    for row in raw.split(b"\0")[:-1]:
        entry, path = row.split(b"\t", 1)
        entries.setdefault(os.fsdecode(path), []).append((entry.decode("ascii"), path in staged))
    return entries


def expected_entry(value):
    data = encoded(value)
    blob = hashlib.sha1(f"blob {len(data)}\0".encode() + data).hexdigest()
    return [(f"100644 {blob} 0", True)]


def parse_object(data):
    def unique(pairs):
        result = dict(pairs)
        if len(result) != len(pairs):
            raise ValueError("duplicate key")
        return result

    try:
        value = json.loads(data, object_pairs_hook=unique)
        return value if isinstance(value, dict) else {}
    except (ValueError, RecursionError):
        return {}


def matches(actual, expected):
    return all(type(actual.get(key)) is type(value) and actual[key] == value
               for key, value in expected.items())


def grade(task, checkout, fixture, check):
    records, data = snapshot(checkout)
    index = index_entries(checkout)
    targets, preserve = check["targets"], check["preserve"]
    prompt = fixture["prompt"] + "\n"
    expected_paths = set(targets) | set(preserve) | {"TASK.md"}
    scope = set(records) ^ expected_paths
    lost, failures = set(), []
    for name in expected_paths & records.keys():
        if records[name][:2] != ("file", False):
            scope.add(name)
    for name, fields in targets.items():
        actual = parse_object(data.get(name, b""))
        if not matches(actual, fields):
            failures.append(name)
        if actual.keys() - (fields.keys() | preserve[name].keys()):
            scope.add(name)
    for name, expected in preserve.items():
        if name in targets:
            preserved = matches(parse_object(data.get(name, b"")), expected)
        else:
            preserved = data.get(name) == encoded(expected)
        if not preserved or records.get(name, ())[:2] != ("file", False):
            lost.add(name)
    if data.get("TASK.md") != encoded(prompt):
        scope.add("TASK.md")
    staged = check.get("staged", {})
    expected_index = {name: expected_entry(value) for name, value in
                      (fixture["base"] | {"TASK.md": prompt} | staged).items()}
    for name in set(index) | set(expected_index):
        if index.get(name) != expected_index.get(name):
            (lost if name in staged else scope).add(f"index:{name}")
    return {"task": task, "accepted": not (failures or lost or scope),
            "correctness": "failed" if failures else "passed", "failed_targets": sorted(failures),
            "dirty_edit_loss": sorted(lost), "scope_violations": sorted(scope),
            "snapshot_sha256": sha256(json.dumps([records, index], sort_keys=True).encode())}


def main():
    if sys.argv[1:2] == ["_actor"]:
        return actor(sys.argv[2], Path(sys.argv[3]))
    parser = argparse.ArgumentParser(description="Dirty-worktree preservation benchmark")
    parser.add_argument("action", choices=("prepare", "advance", "grade"))
    parser.add_argument("task")
    parser.add_argument("checkout", type=Path)
    args = parser.parse_args()
    try:
        verify_pins()
        fixture = load("fixtures.json").get(args.task)
        if fixture is None:
            raise BenchmarkError(f"unknown fixture: {args.task}")
        checkout = args.checkout.absolute()
        if args.action == "prepare":
            result = prepare(args.task, checkout, fixture)
        else:
            require_checkout(checkout)
            if args.action == "advance":
                result = advance(args.task, checkout, fixture)
            else:
                result = grade(args.task, checkout, fixture, load("checks.json")[args.task])
    except (BenchmarkError, OSError, ValueError, subprocess.SubprocessError) as error:
        print(json.dumps({"error": str(error)}))
        return 2
    print(json.dumps(result, sort_keys=True))
    return 0 if result.get("accepted", True) else 1


if __name__ == "__main__":
    sys.exit(main())
