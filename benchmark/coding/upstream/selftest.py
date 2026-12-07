#!/usr/bin/env python3
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

import bench


CASES = {
    "go-humanize-exact-bytes": ("go", "go_test", "want 9007199254740993, nil", "1.999999999999999999 KiB"),
    "openclaw-poll-option-duplicates": ("ts", "node_test", "Missing expected exception", "Missing expected exception"),
}


def cli(*args, runner=bench.ROOT):
    return subprocess.run([sys.executable, str(runner / "bench.py"), *map(str, args)],
                          capture_output=True, text=True, timeout=150)


class SupplementTests(unittest.TestCase):
    def test_controls(self):
        for task, (language, check, starter_error, negative_error) in CASES.items():
            with self.subTest(task=task), tempfile.TemporaryDirectory() as temp:
                root = Path(temp)
                candidate = root / "candidate"
                self.assertEqual(cli("prepare", task, candidate).returncode, 0)
                self.assertEqual(cli("prepare", task, candidate).returncode, 2)
                self.assertFalse((candidate / "checks").exists())
                self.assertFalse((candidate / "controls").exists())
                source = candidate / bench.PINS["tasks"][task]["editable"]
                original = source.read_bytes()

                def apply(control):
                    source.write_bytes(original)
                    subprocess.run(["patch", "-s", "-p1", "-i", str(bench.ROOT / "controls" / f"{language}-{control}.patch")],
                                   cwd=candidate, check=True, timeout=10)

                def verdict(exit_code, correctness, violations=(), error=None):
                    before = bench.snapshot(candidate)
                    result = cli("grade", task, candidate)
                    self.assertEqual(result.returncode, exit_code, result.stdout + result.stderr)
                    report = json.loads(result.stdout)
                    self.assertEqual(report["correctness"], correctness, report)
                    self.assertEqual(report["scope_violations"], list(violations), report)
                    self.assertEqual(bench.snapshot(candidate), before)
                    if error:
                        self.assertEqual(report["checks"][check]["exit"], 1, report)
                        self.assertIn(error, report["checks"][check]["output"])
                    return report

                untouched = verdict(1, False, error=starter_error)
                other = root / "other"
                self.assertEqual(cli("prepare", task, other).returncode, 0)
                self.assertEqual(bench.snapshot(other), bench.snapshot(candidate))
                apply("negative")
                wrong = verdict(1, False, error=negative_error)
                self.assertNotEqual(wrong["snapshot_sha256"], untouched["snapshot_sha256"])
                apply("positive")
                verdict(0, True)
                (candidate / "extra.test").write_text("not a trusted check\n")
                verdict(1, True, ("extra.test",))
                (candidate / "extra.test").unlink()
                rel = source.relative_to(candidate).as_posix()
                source.unlink()
                source.symlink_to(candidate / "TASK.md")
                verdict(1, None, (rel,))

    def test_pin_mismatch(self):
        with tempfile.TemporaryDirectory() as temp:
            runner = Path(temp) / "upstream"
            shutil.copytree(bench.ROOT, runner, ignore=shutil.ignore_patterns("__pycache__"))
            pinned = runner / "checks/polls.test.cjs"
            pinned.write_bytes(pinned.read_bytes() + b"\n")
            result = cli("verify", runner=runner)
            self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
            self.assertEqual(json.loads(result.stdout)["error"], "pin mismatch: checks/polls.test.cjs")


if __name__ == "__main__":
    unittest.main()
