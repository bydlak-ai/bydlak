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

FAILURES = {
    "go-lru-write-recency": ("TestCacheRecency/write_promotes_unchanged_value", "TestCacheRecency/read_promotes_existing_key"),
    "go-merge-windows": ("TestMergeWindows/unsorted_bridge", "TestMergeWindows/nested_and_touching"),
    "go-month-end-renewal": ("TestNextRenewal", "TestNextRenewal"),
    "go-read-final-chunk": ("TestCapture/data_with_EOF", "TestCapture/wrapped_EOF_is_an_error"),
    "go-utf8-byte-budget": ("TestPrefixWithinBytes", "TestPrefixWithinBytes"),
}


def cli(*args):
    run = subprocess.run(
        [sys.executable, str(grader.ROOT / "grader.py"), *map(str, args)],
        capture_output=True, text=True, timeout=150,
    )
    if not run.stdout:
        raise AssertionError(run.stderr)
    return run.returncode, json.loads(run.stdout)


def contents(checkout):
    return {path.name: path.read_bytes() for path in checkout.iterdir()}


class RepairSelfTest(unittest.TestCase):
    def test_controls(self):
        self.assertEqual(grader.TASKS.keys(), FAILURES.keys())
        with tempfile.TemporaryDirectory(prefix="go-repairs-selftest-") as temp:
            for task, source in grader.TASKS.items():
                checkout = Path(temp) / task
                files = grader.load_task(task)
                code, prepared = cli("prepare", task, checkout)
                self.assertEqual(code, 0, prepared)
                self.assertEqual(contents(checkout), {
                    source: files[f"fixtures/{task}/{source}"],
                    "TASK.md": files[f"fixtures/{task}/TASK.md"],
                    "go.mod": files["go.mod"],
                })
                code, collision = cli("prepare", task, checkout)
                self.assertEqual(code, 2, collision)
                cases = (
                    ("starter", 1, FAILURES[task][0], []),
                    ("fixed", 0, None, []),
                    ("wrong", 1, FAILURES[task][1], []),
                    ("checkout-test-ignored", 1, FAILURES[task][1], ["acceptance_test.go"]),
                )
                for name, expected, failure, scope in cases:
                    with self.subTest(task=task, control=name):
                        if name in ("fixed", "wrong"):
                            (checkout / source).write_bytes(files[f"controls/{task}/{name}.go.txt"])
                        elif name == "checkout-test-ignored":
                            (checkout / "acceptance_test.go").write_text("package fixture_test\n")
                        before = contents(checkout)
                        code, result = cli("grade", task, checkout)
                        self.assertEqual(contents(checkout), before, "grader mutated checkout")
                        self.assertEqual(code, expected, result)
                        self.assertEqual(result["accepted"], expected == 0, result)
                        self.assertEqual(result["correctness"], "failed" if failure else "passed", result)
                        self.assertEqual(result["scope_violations"], scope, result)
                        if failure:
                            self.assertIn(failure, result["failed_tests"], result)
                        else:
                            self.assertEqual(result["failed_tests"], [], result)
                        print(f"{task} {name}: exit={code}", flush=True)

    def test_modified_trusted_checks_are_rejected(self):
        with tempfile.TemporaryDirectory(prefix="go-repairs-pin-selftest-") as temp:
            root = Path(temp).resolve()
            for task in grader.TASKS:
                with self.subTest(task=task):
                    trusted = root / task / "repairs"
                    shutil.copytree(grader.ROOT, trusted)
                    check = trusted / "checks" / f"{task}_test.go.txt"
                    check.write_bytes(check.read_bytes() + b"\n")
                    result = subprocess.run(
                        [sys.executable, str(trusted / "grader.py"), "prepare", task, str(root / "checkout")],
                        capture_output=True, text=True, timeout=10,
                    )
                    self.assertEqual(result.returncode, 2, result.stdout or result.stderr)
                    self.assertIn(f"pin mismatch: checks/{check.name}", json.loads(result.stdout)["error"])
                    self.assertFalse((root / "checkout").exists())


if __name__ == "__main__":
    unittest.main()
