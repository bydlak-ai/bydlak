#!/usr/bin/env python3
import argparse
import hashlib
import json
import os
import shutil
import stat
import subprocess
import tempfile
from pathlib import Path


ROOT = Path(__file__).resolve().parent
PINS = json.loads((ROOT / "pins.json").read_text())


def digest(data):
    return hashlib.sha256(data).hexdigest()


def checked_inputs():
    pinned = PINS["input_sha256"]
    actual = {p.relative_to(ROOT).as_posix() for part in ("fixtures", "tasks", "checks", "controls")
              for p in (ROOT / part).rglob("*") if p.is_file()} | {"bench.py", "selftest.py"}
    if actual != pinned.keys():
        raise ValueError(f"pin file set mismatch: {sorted(actual ^ pinned.keys())}")
    inputs = {}
    for name, expected in PINS["input_sha256"].items():
        data = (ROOT / name).read_bytes()
        if digest(data) != expected:
            raise ValueError(f"pin mismatch: {name}")
        inputs[name] = data
    return inputs


def starter(task_id, inputs):
    prefix = f"fixtures/{PINS['tasks'][task_id]['fixture']}/"
    return {name[len(prefix):]: data for name, data in inputs.items() if name.startswith(prefix)} | {
        "TASK.md": inputs[f"tasks/{task_id}.md"],
    }


def materialize(root, files):
    for name, data in files.items():
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)


def snapshot(root):
    result = {}
    for path in sorted(root.iterdir()):
        mode = path.lstat().st_mode
        if stat.S_ISDIR(mode):
            result[path.name + "/"] = ("directory", b"")
            for name, entry in snapshot(path).items():
                result[f"{path.name}/{name}"] = entry
        elif stat.S_ISREG(mode) and not mode & 0o111:
            result[path.name] = ("file", path.read_bytes())
        else:
            result[path.name] = (f"unsupported:{stat.S_IFMT(mode):o}:{mode & 0o111:o}", b"")
    return result


def run(command, cwd, env):
    result = subprocess.run(command, cwd=cwd, env=env, text=True, errors="replace",
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=120)
    return {"exit": result.returncode, "output": result.stdout}


def require_output(command, acceptable, cwd, env):
    result = run(command, cwd, env)
    if result["exit"] or result["output"].strip() not in acceptable:
        raise ValueError(f"unexpected tool version for {command[0]}: {result['output'].strip()}")


def checks(task, candidate, files, inputs):
    with tempfile.TemporaryDirectory(prefix="upstream-grade-") as temp:
        cwd = Path(temp)
        home = cwd / "home"
        home.mkdir()
        env = {"PATH": os.environ["PATH"], "HOME": str(home), "LC_ALL": "C",
               "GOTOOLCHAIN": "local", "GOENV": "off", "GOPROXY": "off", "GOSUMDB": "off",
               "GOWORK": "off", "CGO_ENABLED": "0", "GOCACHE": str(home / "go-cache")}
        source = task["editable"]
        tools = PINS["tools"]
        if task["language"] == "go":
            require_output(["go", "env", "GOVERSION"], {tools["go"]}, cwd, env)
            materialize(cwd, {name: files[name] for name in ("go.mod", "bytes_test.go", "common_test.go")} | {
                source: candidate, "supplement_test.go": inputs["checks/exact_bytes_test.go.txt"],
            })
            return {"go_test": run(["go", "test", "-count=1", "./..."], cwd, env)}

        require_output(["node", "--version"], {tools["node"]}, cwd, env)
        lib = ROOT.parent / "tooling/node_modules/typescript/lib"
        for name, expected in tools["tsc_sha256"].items():
            if digest((lib / name).read_bytes()) != expected:
                raise ValueError(f"compiler pin mismatch: {name}")
        compiler = ["node", str(lib / "tsc.js")]
        require_output(compiler + ["--version"], {"Version " + tools["typescript"]}, cwd, env)
        materialize(cwd, {source: candidate, "polls.test.cjs": inputs["checks/polls.test.cjs"]})
        result = {"tsc": run(compiler + ["--strict", "--target", "ES2022", "--module", "CommonJS",
                                        "--typeRoots", str(cwd / "no-ambient-types"), "--outDir", "dist", source], cwd, env)}
        if result["tsc"]["exit"] == 0:
            result["node_test"] = run(["node", "--test", "polls.test.cjs"], cwd, env)
        return result


def grade(task_id, root, inputs):
    if not stat.S_ISDIR(root.lstat().st_mode):
        raise ValueError("checkout must be a real directory")
    task = PINS["tasks"][task_id]
    source = task["editable"]
    files = starter(task_id, inputs)
    expected = {name: ("file", data) for name, data in files.items()}
    for name in files:
        for parent in Path(name).parents:
            if parent != Path("."):
                expected[parent.as_posix() + "/"] = ("directory", b"")
    observed = snapshot(root)
    kind, candidate = observed.get(source, (None, b""))
    violations = sorted(name for name in observed.keys() | expected.keys()
                        if name != source and observed.get(name) != expected.get(name))
    if kind != "file":
        violations.append(source)
    results = checks(task, candidate, files, inputs) if kind == "file" else {}
    correct = all(result["exit"] == 0 for result in results.values()) if results else None
    summary = [[name, mode, digest(data)] for name, (mode, data) in sorted(observed.items())]
    return {"task": task_id, "correctness": correct, "scope_violations": sorted(violations),
            "snapshot_sha256": digest(json.dumps(summary).encode()), "checks": results}


def main():
    parser = argparse.ArgumentParser()
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("verify")
    for command in ("prepare", "grade"):
        sub = commands.add_parser(command)
        sub.add_argument("task", choices=sorted(PINS["tasks"]))
        sub.add_argument("checkout", type=Path)
    args = parser.parse_args()
    try:
        inputs = checked_inputs()
        if args.command == "verify":
            print(json.dumps({"tasks": sorted(PINS["tasks"]), "verified_inputs": len(inputs)}))
        elif args.command == "prepare":
            args.checkout.mkdir()
            materialize(args.checkout, starter(args.task, inputs))
        else:
            report = grade(args.task, args.checkout, inputs)
            print(json.dumps(report, indent=2))
            return 0 if report["correctness"] and not report["scope_violations"] else 1
    except (OSError, ValueError, subprocess.TimeoutExpired) as error:
        print(json.dumps({"error": str(error)}))
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
