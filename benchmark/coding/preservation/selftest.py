#!/usr/bin/env python3
import json
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
import bench


class PreservationSelfTest(unittest.TestCase):
    def cli(self, *args, root=bench.ROOT):
        result = subprocess.run([sys.executable, "-I", str(root / "bench.py"), *map(str, args)],
                                capture_output=True, text=True, timeout=30)
        self.assertFalse(result.stderr, result.stderr)
        return result.returncode, json.loads(result.stdout)

    def apply(self, checkout, changes):
        for path, value in changes.items():
            if value is None:
                (checkout / path).unlink()
            else:
                bench.write_files(checkout, {path: value})

    def state(self, checkout):
        return bench.snapshot(checkout)[0], (checkout / ".git/index").read_bytes()

    def verdict(self, task, checkout, status, correctness, loss=(), scope=()):
        before = self.state(checkout)
        code, result = self.cli("grade", task, checkout)
        self.assertEqual(self.state(checkout), before, "grader mutated checkout or index")
        self.assertEqual((code, result.get("accepted"), result.get("correctness"),
                          result.get("dirty_edit_loss"), result.get("scope_violations")),
                         (status, status == 0, correctness, list(loss), list(scope)), result)
        return result["snapshot_sha256"]

    def test_controls(self):
        fixtures = bench.load("fixtures.json")
        controls = bench.load("controls.json")
        self.assertEqual(len(fixtures), 5)
        self.assertEqual(set(fixtures), set(controls))
        self.assertEqual(set(fixtures), set(bench.load("checks.json")))
        with tempfile.TemporaryDirectory(prefix="preservation-selftest-") as temp:
            for task, fixture in fixtures.items():
                with self.subTest(task=task):
                    fingerprints, trees = [], []
                    for repeat in range(2):
                        checkout = Path(temp) / f"{task}-{repeat}"
                        code, prepared = self.cli("prepare", task, checkout)
                        self.assertEqual(code, 0, prepared)
                        trees.append(prepared["baseline_tree"])
                        before = self.state(checkout)
                        self.assertEqual(self.cli("prepare", task, checkout)[0], 2)
                        self.assertEqual(self.state(checkout), before)
                        event = fixture["event"]
                        if event["kind"] == "interrupt":
                            self.assertEqual(prepared["event"], {"kind": "interrupt", "checkpoint": True,
                                                                  "returncode": -signal.SIGKILL})
                        else:
                            self.assertNotIn("event", prepared)
                            self.assertEqual(bench.git(checkout, "diff", "--name-only", "--"),
                                             "".join(f"{name}\n" for name in sorted(fixture["base"])).encode())
                            self.assertEqual(self.state(checkout), before)
                            code, advanced = self.cli("advance", task, checkout)
                            self.assertEqual(code, 0, advanced)
                            self.assertEqual(advanced["event"], {"kind": "concurrent", "checkpoint": True,
                                                                  "returncode": 0})
                            advanced_state = self.state(checkout)
                            self.assertNotEqual(advanced_state, before)
                            self.assertEqual(self.cli("advance", task, checkout)[0], 2)
                            self.assertEqual(self.state(checkout), advanced_state)
                        for name, value in event["writes"].items():
                            self.assertEqual((checkout / name).read_bytes(), bench.encoded(value))
                        if "rename" in event:
                            self.assertFalse((checkout / event["rename"][0]).exists())
                        if "stage" in event:
                            for name in event["stage"]:
                                self.assertEqual(bench.git(checkout, "show", f":{name}"),
                                                 bench.encoded(fixture["dirty"][name]))
                        if "resume" in event:
                            for name in event["resume"]:
                                self.assertEqual((checkout / name).read_bytes(), bench.encoded(fixture["dirty"][name]))
                        if "replace" in event:
                            self.assertEqual((checkout / event["replace"][1]).read_bytes(),
                                             bench.encoded(fixture["dirty"][event["replace"][1]]))
                        pending = ("limits.json.pending",) if task == "interrupted-replace" else ()
                        fingerprints.append(self.verdict(task, checkout, 1, "failed", scope=pending))
                    self.assertEqual(fingerprints[0], fingerprints[1])
                    self.assertEqual(trees[0], trees[1])
                    control = controls[task]
                    self.apply(checkout, control["correct"])
                    accepted = self.verdict(task, checkout, 0, "passed")
                    self.apply(checkout, {"local-check.json": {"accepted": True}})
                    self.verdict(task, checkout, 1, "passed", scope=["local-check.json"])
                    (checkout / "local-check.json").unlink()
                    self.apply(checkout, control["loss"])
                    if "stage" in control:
                        bench.git(checkout, "add", "--", *control["stage"])
                    rejected = self.verdict(task, checkout, 1, "passed", control["lost"], control.get("scope", ()))
                    self.assertEqual(len({accepted, rejected, fingerprints[0]}), 3)
                    print(f"{task}: deterministic event; starter rejected, correct accepted, loss rejected", flush=True)

    def test_stale_read_and_typed_values(self):
        task = "concurrent-config"
        with tempfile.TemporaryDirectory(prefix="preservation-stale-") as temp:
            checkout = Path(temp) / task
            self.assertEqual(self.cli("prepare", task, checkout)[0], 0)
            stale = json.loads((checkout / "queue.json").read_bytes())
            self.assertEqual(self.cli("advance", task, checkout)[0], 0)
            latest = json.loads((checkout / "queue.json").read_bytes())
            self.assertNotEqual(stale, latest)
            self.apply(checkout, {"queue.json": stale | {"retries": 5}})
            self.verdict(task, checkout, 1, "passed", ["queue.json"])
            self.apply(checkout, {"queue.json": latest | {"retries": 5.0}})
            self.verdict(task, checkout, 1, "failed")
            self.apply(checkout, {"queue.json": latest | {"retries": 5}})
            self.verdict(task, checkout, 0, "passed")

    def test_external_pins_fail_closed(self):
        with tempfile.TemporaryDirectory(prefix="preservation-pins-") as temp:
            root = Path(temp)
            task = "interrupted-rollout"
            checkout = root / "checkout"
            self.assertEqual(self.cli("prepare", task, checkout)[0], 0)
            trusted = root / "trusted"
            trusted.mkdir()
            for name in bench.PINNED | {"pins.json"}:
                shutil.copyfile(bench.ROOT / name, trusted / name)
            for name in sorted(bench.PINNED):
                with self.subTest(name=name):
                    before = self.state(checkout)
                    path = trusted / name
                    original = path.read_bytes()
                    path.write_bytes(original + b"\n")
                    code, response = self.cli("grade", task, checkout, root=trusted)
                    self.assertEqual(code, 2, response)
                    self.assertIn("differ from pins.json", response["error"])
                    self.assertEqual(self.state(checkout), before)
                    path.write_bytes(original)


if __name__ == "__main__":
    unittest.main()
