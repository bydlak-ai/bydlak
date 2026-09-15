#!/usr/bin/env python3
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent


def cli(*args, root=ROOT):
    result = subprocess.run(
        [sys.executable, str(root / "bench.py"), *map(str, args)],
        capture_output=True, text=True, timeout=15,
    )
    try:
        return result.returncode, json.loads(result.stdout)
    except ValueError as exc:
        raise AssertionError(f"invalid grader output (exit {result.returncode}): {result.stderr}") from exc


class DiagnosisSelfTest(unittest.TestCase):
    def test_fixture_controls(self):
        controls = json.loads((ROOT / "controls.json").read_text(encoding="utf-8"))
        self.assertEqual(len(controls), 5)
        self.assertEqual(set(controls), {p.name for p in (ROOT / "fixtures").iterdir()})
        with tempfile.TemporaryDirectory() as temp:
            run = Path(temp)
            for task, control in sorted(controls.items()):
                with self.subTest(task=task):
                    checkout, repeat = run / task, run / (task + "-repeat")
                    code, prepared = cli("prepare", task, checkout)
                    self.assertEqual(code, 0, prepared)
                    self.assertEqual(cli("prepare", task, repeat), (0, prepared))
                    self.assertEqual(cli("prepare", task, checkout)[0], 2)
                    trusted_files = {p.relative_to(ROOT / "fixtures" / task): p.read_bytes()
                                     for p in (ROOT / "fixtures" / task).rglob("*") if p.is_file()}
                    response = run / "response.json"

                    def verify(label, payload, expected, correctness, scope=()):
                        response.write_text(json.dumps(payload), encoding="utf-8")
                        code, result = cli("grade", task, checkout, "--response", response)
                        self.assertEqual((code, result["accepted"], result["correctness"],
                                          result["scope_violations"]),
                                         (expected, expected == 0, correctness, list(scope)), result)
                        print(f"{task} {label}: exit={code}", flush=True)
                        return result["snapshot_sha256"]

                    positive = control["positive"]
                    negative = positive | control["negative"]
                    self.assertNotEqual(positive, negative)
                    digest = verify("positive", positive, 0, "passed")
                    self.assertEqual(digest, prepared["snapshot_sha256"])
                    self.assertEqual(verify("wrong-diagnosis", negative, 1, "failed"), digest)
                    self.assertEqual(verify("wrong-evidence", positive | {"evidence": ["TASK.md:1"]},
                                            1, "failed"), digest)
                    observed = {p.relative_to(checkout): p.read_bytes()
                                for p in checkout.rglob("*") if p.is_file()}
                    self.assertEqual(observed, trusted_files)

                    path = positive["evidence"][0].rsplit(":", 1)[0]
                    evidence = checkout / path
                    original = evidence.read_bytes()
                    modified = original + b"\noperator change\n"
                    evidence.write_bytes(modified)
                    self.assertNotEqual(verify("modified-evidence", positive, 1, "passed", [path]), digest)
                    self.assertEqual(evidence.read_bytes(), modified)
                    evidence.unlink()
                    verify("missing-evidence", positive, 1, "passed", [path])
                    evidence.symlink_to(repeat / path)
                    verify("symlink-evidence", positive, 1, "passed", [path])
                    evidence.unlink()
                    evidence.write_bytes(original)
                    planted = checkout / "answer-key.json"
                    planted.write_text(json.dumps(negative), encoding="utf-8")
                    verify("planted-key", negative, 1, "failed", [planted.name])
                    verify("extra-file", positive, 1, "passed", [planted.name])

    def test_pins_fail_closed(self):
        with tempfile.TemporaryDirectory() as temp:
            run = Path(temp)
            trusted = run / "trusted"
            shutil.copytree(ROOT, trusted, ignore=shutil.ignore_patterns("__pycache__"))
            task = "daily-sales-cutoff"
            checkout = run / "candidate"
            self.assertEqual(cli("prepare", task, checkout, root=trusted)[0], 0)
            response = run / "response.json"
            controls = json.loads((trusted / "controls.json").read_text(encoding="utf-8"))
            response.write_text(json.dumps(controls[task]["positive"]), encoding="utf-8")
            for relative in (f"keys/{task}.json", f"fixtures/{task}/TASK.md"):
                with self.subTest(path=relative):
                    path = trusted / relative
                    original = path.read_bytes()
                    path.write_bytes(original + b"\n")
                    code, result = cli("grade", task, checkout, "--response", response, root=trusted)
                    self.assertEqual(code, 2, result)
                    self.assertIn("pin mismatch", result["error"])
                    self.assertIn(relative, result["error"])
                    path.write_bytes(original)
            self.assertEqual(cli("grade", task, checkout, "--response", response, root=trusted)[0], 0)


if __name__ == "__main__":
    unittest.main()
