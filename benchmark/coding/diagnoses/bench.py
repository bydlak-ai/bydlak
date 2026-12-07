#!/usr/bin/env python3
import argparse
import hashlib
import json
from pathlib import Path
import stat

ROOT = Path(__file__).resolve().parent


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":"), allow_nan=False).encode()


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def file_digest(path):
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(65536), b""):
            digest.update(chunk)
    return digest.hexdigest()


def snapshot(root):
    if not stat.S_ISDIR(root.lstat().st_mode):
        raise ValueError(f"not a checkout directory: {root}")
    result = {}
    pending = [root]
    while pending:
        for path in pending.pop().iterdir():
            mode = path.lstat().st_mode
            name = path.relative_to(root).as_posix()
            if stat.S_ISDIR(mode):
                result[name] = ("directory",)
                pending.append(path)
            elif stat.S_ISREG(mode):
                result[name] = ("file", mode & 0o111, file_digest(path))
            elif stat.S_ISLNK(mode):
                result[name] = ("symlink", str(path.readlink()))
            else:
                result[name] = ("special", stat.S_IFMT(mode))
    return result


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(f"duplicate JSON key: {key}")
        result[key] = value
    return result


def parse_json(data):
    return json.loads(data.decode("utf-8"), object_pairs_hook=unique_object)


def load_task(task):
    pins = parse_json((ROOT / "pins.json").read_bytes())
    if task not in pins:
        raise ValueError(f"unknown diagnosis: {task}")
    starter = ROOT / "fixtures" / task
    files = {}
    expected = {}
    key_path = f"keys/{task}.json"
    if key_path not in pins[task]:
        raise ValueError(f"missing pin: {key_path}")
    for relative, digest in pins[task].items():
        path = ROOT / relative
        if path.resolve() != path or not path.is_file():
            raise ValueError(f"pin mismatch: {relative} (not a regular trusted file)")
        data = path.read_bytes()
        if sha256(data) != digest:
            raise ValueError(f"pin mismatch: {relative}")
        if relative == key_path:
            answer = parse_json(data)
            continue
        name = path.relative_to(starter).as_posix()
        files[name] = data
        expected[name] = ("file", 0, digest)
        for parent in Path(name).parents:
            if parent != Path("."):
                expected[parent.as_posix()] = ("directory",)
    if snapshot(starter) != expected:
        raise ValueError(f"pin mismatch: fixture tree for {task}")
    return files, expected, answer


def inside(path, directory):
    return path == directory or directory in path.parents


def check_answer(response, answer):
    try:
        if not stat.S_ISREG(response.lstat().st_mode):
            raise ValueError("response must be a regular file")
        payload = parse_json(response.read_bytes())
        if not isinstance(payload, dict) or payload.keys() != answer.keys():
            return False, "response fields do not match the task schema"
        evidence = payload["evidence"]
        if not isinstance(evidence, list) or not all(isinstance(item, str) for item in evidence):
            return False, "evidence must be a list of file:line strings"
        payload["evidence"] = sorted(evidence)
        expected = answer | {"evidence": sorted(answer["evidence"])}
        if canonical(payload) != canonical(expected):
            return False, "diagnosis or evidence does not match the pinned key"
        return True, None
    except (OSError, ValueError, RecursionError) as exc:
        return False, str(exc)


def run(args):
    files, expected, answer = load_task(args.task)
    checkout = args.checkout.resolve()
    if inside(checkout, ROOT) or inside(ROOT, checkout) or args.checkout.is_symlink():
        raise ValueError("checkout must be separate from the trusted grader and not a symlink")
    if args.command == "prepare":
        checkout.mkdir()
        for name, data in files.items():
            path = checkout / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
            path.chmod(0o644)
        return 0, {"task": args.task, "snapshot_sha256": sha256(canonical(expected))}

    if inside(args.response.resolve(), checkout):
        raise ValueError("response must be outside the checkout")
    observed = snapshot(checkout)
    scope = sorted(name for name in expected.keys() | observed.keys()
                   if expected.get(name) != observed.get(name))
    correct, reason = check_answer(args.response, answer)
    accepted = correct and not scope
    return (0 if accepted else 1), {
        "task": args.task,
        "accepted": accepted,
        "correctness": "passed" if correct else "failed",
        "answer_error": reason,
        "scope_violations": scope,
        "snapshot_sha256": sha256(canonical(observed)),
    }


def main():
    parser = argparse.ArgumentParser(description="Pinned read-only diagnosis benchmark")
    commands = parser.add_subparsers(dest="command", required=True)
    for name in ("prepare", "grade"):
        command = commands.add_parser(name)
        command.add_argument("task")
        command.add_argument("checkout", type=Path)
        if name == "grade":
            command.add_argument("--response", type=Path, required=True)
    args = parser.parse_args()
    try:
        code, result = run(args)
    except (OSError, ValueError, KeyError, TypeError, RuntimeError) as exc:
        code, result = 2, {"error": str(exc)}
    print(json.dumps(result, sort_keys=True))
    return code


if __name__ == "__main__":
    raise SystemExit(main())
