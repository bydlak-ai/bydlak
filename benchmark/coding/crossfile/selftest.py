#!/usr/bin/env python3
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
import grader


def cli(*args):
    result = subprocess.run([sys.executable, str(grader.ROOT / "grader.py"), *map(str, args)],
                            capture_output=True, text=True, timeout=360)
    if not result.stdout:
        raise AssertionError(result.stderr)
    return result.returncode, json.loads(result.stdout)


class CrossFileSelfTest(unittest.TestCase):
    def test_controls(self):
        self.assertEqual(len(grader.TASKS), 5)
        with tempfile.TemporaryDirectory(prefix="crossfile-selftest-") as temp:
            for task, modules in grader.TASKS.items():
                checkout = Path(temp) / task
                status, result = cli("prepare", task, checkout)
                self.assertEqual(status, 0, result)
                starter = grader.ROOT / "fixtures" / task
                correct = grader.ROOT / "controls" / task
                for label, fixed, expected, scope in (
                    ("starter", (), 1, []),
                    (f"only {modules[0]}", modules[:1], 1, []),
                    (f"only {modules[1]}", modules[1:], 1, []),
                    ("correct", modules, 0, []),
                    ("checkout test cannot replace pinned test", (), 1, [f"{task}.test.cjs"]),
                ):
                    with self.subTest(task=task, control=label):
                        for name in modules:
                            shutil.copyfile((correct if name in fixed else starter) / name, checkout / name)
                        if scope:
                            (checkout / scope[0]).write_text("// No assertions.\n")
                        before = grader.coding.snapshot(checkout, ())
                        status, result = cli("grade", task, checkout)
                        self.assertEqual(grader.coding.snapshot(checkout, ()), before)
                        self.assertEqual(status, expected, result)
                        self.assertEqual(result["accepted"], status == 0, result)
                        self.assertEqual(result["correctness"], "passed" if status == 0 else "failed", result)
                        self.assertEqual(result["scope_violations"], scope, result)
                        self.assertEqual([(step["name"], step["exit_code"]) for step in result["checks"]],
                                         [("tsc", 0), ("node-test", expected)], result)
                        if expected:
                            self.assertIn("ERR_ASSERTION", result["checks"][-1]["output"], result)
                print(f"{task}: full fix accepted; starter, both partial fixes and local test rejected", flush=True)

    def test_external_check_pin(self):
        grader.verify_pins()
        with tempfile.TemporaryDirectory(prefix="crossfile-pin-selftest-") as temp:
            root = Path(temp)
            for folder in ("fixtures", "checks", "controls"):
                shutil.copytree(grader.ROOT / folder, root / folder)
            shutil.copyfile(grader.ROOT / "pins.json", root / "pins.json")
            check = root / "checks/cart-discounts.test.cjs"
            check.write_text("// No assertions.\n")
            with self.assertRaisesRegex(grader.coding.BenchmarkError,
                                        r"pin mismatch: checks/cart-discounts\.test\.cjs"):
                grader.verify_pins(root)


if __name__ == "__main__":
    unittest.main()
