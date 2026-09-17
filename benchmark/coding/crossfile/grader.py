#!/usr/bin/env python3
import argparse
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parent
PARENT = ROOT.parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(PARENT))
import bench as coding

TASKS = {
    "cart-discounts": ("cart.ts", "voucher.ts"),
    "digest-routing": ("digest.ts", "topics.ts"),
    "reading-progress": ("book.ts", "chapter.ts"),
    "room-bookings": ("calendar.ts", "interval.ts"),
    "stock-transfer": ("stock.ts", "transfer.ts"),
}


def verify_pins(root=ROOT):
    pins = json.loads((root / "pins.json").read_text())
    actual = {
        path.relative_to(root).as_posix(): coding.digest(path.read_bytes())
        for folder in ("fixtures", "checks", "controls")
        for path in (root / folder).rglob("*") if path.is_file()
    }
    if pins != actual:
        mismatched = sorted(name for name in pins.keys() | actual.keys() if pins.get(name) != actual.get(name))
        raise coding.BenchmarkError(f"cross-file pin mismatch: {', '.join(mismatched)}")
    tooling_pins = json.loads((PARENT / "pins.json").read_text())
    for name in ("tooling/package.json", "tooling/package-lock.json"):
        if coding.digest((PARENT / name).read_bytes()) != tooling_pins[name]:
            raise coding.BenchmarkError(f"tooling pin mismatch: {name}")


def prepare(task, checkout):
    shutil.copytree(ROOT / "fixtures" / task, checkout)
    return {"task": task, "checkout": str(checkout)}


def check(task, sources, scratch):
    node = coding.executable("node")
    env = coding.clean_env(scratch / "home")
    coding.trusted_command([node, "--version"], scratch, env, lambda version: version == coding.TOOLS["node"])
    if not coding.TSC.is_file():
        raise coding.BenchmarkError("TypeScript missing; install with npm ci --prefix benchmark/coding/tooling --ignore-scripts")
    coding.trusted_command([node, str(coding.TSC), "--version"], scratch, env,
                           lambda version: version == coding.TOOLS["tsc"])
    work = scratch / "work"
    work.mkdir()
    (work / "no-ambient-types").mkdir()
    for name, data in sources.items():
        (work / name).write_bytes(data)
    test = f"{task}.test.cjs"
    shutil.copyfile(ROOT / "checks" / test, work / test)
    commands = (
        ("tsc", [node, str(coding.TSC), "--strict", "--noEmitOnError", "--target", "ES2022",
                 "--module", "commonjs", "--typeRoots", "./no-ambient-types", "--outDir", "build", *TASKS[task]]),
        ("node-test", [node, "--test", test]),
    )
    steps = []
    for name, cmd in commands:
        result = coding.run(cmd, work, env)
        steps.append({"name": name, "exit_code": result.returncode, "output": result.stdout})
        if result.returncode:
            return "failed", steps
    return "passed", steps


def grade(task, checkout):
    editable = TASKS[task]
    expected, _ = coding.snapshot(ROOT / "fixtures" / task, ())
    actual, sources = coding.snapshot(checkout, editable)
    scope = sorted(name for name in expected.keys() | actual.keys() if (
        actual.get(name) != expected.get(name) if name not in editable
        else name not in sources or actual[name]["executable"]
    ))
    correctness, steps = "not-run", []
    if set(sources) == set(editable):
        temp_root = Path(tempfile.gettempdir()).resolve()
        if temp_root.is_relative_to(checkout):
            raise coding.BenchmarkError("keep the grader temporary directory outside the checkout")
        with tempfile.TemporaryDirectory(prefix="crossfile-grade-", dir=temp_root) as scratch:
            correctness, steps = check(task, sources, Path(scratch))
    return {"task": task, "accepted": correctness == "passed" and not scope,
            "correctness": correctness, "scope_violations": scope, "checks": steps}


def main():
    parser = argparse.ArgumentParser(description="Prepare and grade pinned TypeScript cross-file fixtures.")
    commands = parser.add_subparsers(dest="command", required=True)
    for name in ("prepare", "grade"):
        command = commands.add_parser(name)
        command.add_argument("task", choices=TASKS)
        command.add_argument("checkout", type=Path)
    args = parser.parse_args()
    checkout = args.checkout.resolve()
    try:
        if checkout.is_relative_to(PARENT) or PARENT.is_relative_to(checkout):
            raise coding.BenchmarkError("keep the checkout separate from the trusted benchmark directory")
        verify_pins()
        result = (prepare if args.command == "prepare" else grade)(args.task, checkout)
        print(json.dumps(result, indent=2))
        return 0 if result.get("accepted", True) else 1
    except (coding.BenchmarkError, OSError, ValueError, subprocess.TimeoutExpired) as exc:
        print(json.dumps({"task": args.task, "error": str(exc)}, indent=2))
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
