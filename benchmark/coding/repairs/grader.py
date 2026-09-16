#!/usr/bin/env python3
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent
GO_VERSION = "go1.26.4"
TASKS = {
    "go-lru-write-recency": "cache.go",
    "go-merge-windows": "windows.go",
    "go-month-end-renewal": "renewal.go",
    "go-read-final-chunk": "capture.go",
    "go-utf8-byte-budget": "prefix.go",
}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def regular(path):
    return stat.S_ISREG(path.lstat().st_mode)


def load_task(task, root=ROOT):
    source = TASKS[task]
    names = (
        "go.mod",
        f"fixtures/{task}/TASK.md",
        f"fixtures/{task}/{source}",
        f"checks/{task}_test.go.txt",
        f"controls/{task}/fixed.go.txt",
        f"controls/{task}/wrong.go.txt",
    )
    pins = json.loads((root / "pins.json").read_bytes())
    files = {}
    for name in names:
        path = root / name
        if path.resolve() != path or not regular(path):
            raise ValueError(f"not a regular trusted file: {name}")
        data = path.read_bytes()
        if pins.get(name) != digest(data):
            raise ValueError(f"pin mismatch: {name}")
        files[name] = data
    return files


def prepare(task, checkout):
    files = load_task(task)
    checkout.mkdir()
    (checkout / "go.mod").write_bytes(files["go.mod"])
    for name in ("TASK.md", TASKS[task]):
        (checkout / name).write_bytes(files[f"fixtures/{task}/{name}"])
    return {"task": task, "checkout": str(checkout)}


def run_tests(source, data, module, tests):
    go = shutil.which("go")
    if go is None:
        raise ValueError(f"{GO_VERSION} must be on PATH")
    go = os.path.abspath(go)
    with tempfile.TemporaryDirectory(prefix="go-repair-") as temp:
        work = Path(temp)
        for name, content in ((source, data), ("go.mod", module), ("acceptance_test.go", tests)):
            (work / name).write_bytes(content)
        env = {
            "PATH": os.defpath,
            "HOME": str(Path.home()),
            "GOENV": "off",
            "GOPROXY": "off",
            "GOSUMDB": "off",
            "GOTOOLCHAIN": "local",
            "GOWORK": "off",
            "CGO_ENABLED": "0",
        }
        version = subprocess.run([go, "version"], cwd=work, env=env, capture_output=True, text=True, timeout=10)
        if version.returncode or not version.stdout.startswith(f"go version {GO_VERSION} "):
            raise ValueError(f"expected {GO_VERSION}, got {(version.stdout or version.stderr).strip()!r}")
        result = subprocess.run(
            [go, "test", "-json", "-count=1", "-timeout=10s", "."],
            cwd=work, env=env, capture_output=True, text=True, errors="replace", timeout=120,
        )
    events = [json.loads(line) for line in result.stdout.splitlines() if line.startswith("{")]
    failed = [event["Test"] for event in events if event.get("Test") and event["Action"] == "fail"]
    output = "".join(event.get("Output", "") for event in events) + result.stderr
    return result.returncode, failed, output


def grade(task, checkout):
    files = load_task(task)
    source = TASKS[task]
    actual = {path.name: path for path in checkout.iterdir() if path.name != ".git"}
    scope = set(actual) ^ {"TASK.md", "go.mod", source}
    for name, trusted in (("TASK.md", f"fixtures/{task}/TASK.md"), ("go.mod", "go.mod")):
        path = actual.get(name)
        if path is not None and (
            not regular(path) or path.stat().st_mode & 0o111 or path.read_bytes() != files[trusted]
        ):
            scope.add(name)
    correctness, failures, output = "not-run", [], ""
    if source in actual:
        path = actual[source]
        if not regular(path) or path.stat().st_mode & 0o111:
            scope.add(source)
        else:
            code, failures, output = run_tests(source, path.read_bytes(), files["go.mod"], files[f"checks/{task}_test.go.txt"])
            correctness = "failed" if code else "passed"
    return {
        "task": task,
        "accepted": correctness == "passed" and not scope,
        "correctness": correctness,
        "failed_tests": failures,
        "scope_violations": sorted(scope),
        "output": output,
    }


def main():
    parser = argparse.ArgumentParser(description="Prepare and grade pinned Go repair fixtures.")
    commands = parser.add_subparsers(dest="command", required=True)
    for name in ("prepare", "grade"):
        command = commands.add_parser(name)
        command.add_argument("task", choices=TASKS)
        command.add_argument("checkout", type=Path)
    args = parser.parse_args()
    try:
        checkout = args.checkout.resolve()
        if checkout.is_relative_to(ROOT.parent) or ROOT.parent.is_relative_to(checkout):
            raise ValueError("keep the checkout separate from the benchmark directory")
        if args.command == "grade" and Path(tempfile.gettempdir()).resolve().is_relative_to(checkout):
            raise ValueError("keep the grader temporary directory outside the checkout")
        result = (prepare if args.command == "prepare" else grade)(args.task, checkout)
        print(json.dumps(result, indent=2))
        return 0 if result.get("accepted", True) else 1
    except (OSError, ValueError, subprocess.TimeoutExpired) as exc:
        print(json.dumps({"task": args.task, "error": str(exc)}, indent=2))
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
