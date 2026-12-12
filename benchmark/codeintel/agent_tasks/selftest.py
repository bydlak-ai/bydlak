#!/usr/bin/env python3
"""Agent task-set selftest: made-up rows in each source's shape, a stubbed
datasets server, subsets, splits and a checkout from a local git repo. No
downloads, no dataset content committed."""

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(HERE.parent))
import common  # noqa: E402
import tasks  # noqa: E402

ROWS = {
    "contextbench": [{"instance_id": "acme__web-1", "repo": "acme/web", "base_commit": "a" * 40,
                      "problem_statement": "Login fails on empty password", "language": "python",
                      "gold_context": [{"file": "auth.py", "start": 10, "end": 20}], "patch": "big"}],
    "swe-bench-pro": [{"instance_id": "instance_acme__api-2", "repo": "acme/api", "base_commit": "b" * 40,
                       "problem_statement": "Add pagination", "requirements": "Pages of 50",
                       "interface": "def page(n)", "repo_language": "go"}],
    "multi-swe-bench": [{"org": "acme", "repo": "ui", "number": 7, "base": {"sha": "c" * 40, "ref": "main"},
                         "resolved_issues": [{"title": "Crash", "body": "on resize"}, {"title": "", "body": "also"}],
                         "language": "ts"},
                        {"org": "acme", "repo": "ui", "number": 8, "base": {"sha": ""}, "resolved_issues": []}],
    "swe-rebench": [{"instance_id": "acme__cli-3", "repo": "acme/cli", "base_commit": "d" * 40,
                     "problem_statement": "Flag ignored", "created_at": "2026-01-01"}],
}


class TaskSetSelfTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="codeintel-agent-tasks-")
        self.dir = Path(self.tmp.name)
        self.old_cache = common.CACHE
        common.CACHE = self.dir / "cache"

    def tearDown(self):
        common.CACHE = self.old_cache
        self.tmp.cleanup()

    def test_normalize_each_source(self):
        got = {s: [tasks.normalize(s, r) for r in rows] for s, rows in ROWS.items()}
        cb = got["contextbench"][0]
        self.assertEqual(cb["id"], "contextbench/acme__web-1")
        self.assertEqual(cb["repo_url"], "https://github.com/acme/web.git")
        self.assertEqual(cb["gold_context"], [{"file": "auth.py", "start": 10, "end": 20}])
        self.assertEqual(cb["grader"], {"kind": "swe-harness", "dataset": "Contextbench/ContextBench",
                                        "instance_id": "acme__web-1"})
        pro = got["swe-bench-pro"][0]
        self.assertEqual(pro["instruction"], "Add pagination\n\nRequirements:\nPages of 50\n\nInterface:\ndef page(n)")
        self.assertEqual(pro["language"], "go")
        self.assertNotIn("gold_context", pro)
        multi = got["multi-swe-bench"]
        self.assertEqual((multi[0]["id"], multi[0]["repo"], multi[0]["base_commit"]),
                         ("multi-swe-bench/acme__ui-7", "acme/ui", "c" * 40))
        self.assertEqual(multi[0]["instruction"], "Crash\n\non resize\n\n---\n\nalso")
        self.assertIsNone(multi[1])  # no commit, no issue text
        self.assertEqual(got["swe-rebench"][0]["base_commit"], "d" * 40)

    def test_fetch_pages_and_records_revision(self):
        calls = []
        rows = [{"row": {"instance_id": f"x-{i}", "repo": "acme/x", "base_commit": "e" * 40,
                         "problem_statement": "p", "patch": "dropped"}} for i in range(150)]

        def fake(url):
            calls.append(url)
            if "/api/datasets/" in url:
                return {"sha": "f" * 40}
            off = int(url.split("offset=")[1].split("&")[0])
            return {"rows": rows[off:off + 100], "num_rows_total": len(rows)}

        raw = tasks.fetch("swe-rebench", self.dir / "raw", fetch_json=fake)
        self.assertEqual(len(calls), 3)
        self.assertIn("dataset=nebius%2FSWE-rebench", calls[1])
        meta = json.loads((raw / "meta.json").read_text())
        self.assertEqual((meta["revision"], meta["rows"], meta["truncated"]), ("f" * 40, 150, False))
        self.assertNotIn("patch", common.read_jsonl(raw / "rows.jsonl")[0])
        self.assertEqual(len(tasks.load("swe-rebench", raw)), 150)
        tasks.fetch("swe-rebench", self.dir / "raw2", max_rows=20, fetch_json=fake)
        self.assertTrue(json.loads((self.dir / "raw2" / "meta.json").read_text())["truncated"])

    def test_subset_is_stable_and_split_is_fixed(self):
        pool = [{"id": f"s/t{i}", "repo": f"r{i % 3}", "language": "go" if i % 2 else "py"} for i in range(40)]
        a = tasks.subset(pool, 10)
        self.assertEqual(len(a), 10)
        self.assertEqual(a, tasks.subset(list(reversed(pool)), 10))
        grown = pool + [{"id": f"s/u{i}", "repo": "r0", "language": "py"} for i in range(5)]
        kept = {t["id"] for t in tasks.subset(grown, 10)}
        self.assertGreaterEqual(len(kept & {t["id"] for t in a}), 5)  # growth displaces only some picks
        per_lang = tasks.subset(pool, 3, ["go", "py"])
        self.assertEqual(sorted(t["language"] for t in per_lang), ["go"] * 3 + ["py"] * 3)
        s = tasks.splitter.make({"s": pool}, "agent-test", 0.7, tasks.splitter.SEED, ["r1"])
        self.assertTrue(all(t["id"] in s["heldout"] for t in pool if t["repo"] == "r1"))
        self.assertEqual(sorted(s["dev"] + s["heldout"]), sorted(t["id"] for t in pool))
        self.assertEqual(tasks.splitter.verify(s, {"s": pool}), [])
        self.assertTrue(tasks.splitter.verify(s, {"s": pool[1:]}))

    def test_prepare_checks_out_base_commit(self):
        src = self.dir / "upstream"
        src.mkdir()
        git = ["git", "-c", "user.email=t@example.invalid", "-c", "user.name=t", "-C", str(src)]
        subprocess.run(["git", "init", "-q", str(src)], check=True)
        (src / "a.py").write_text("one\n")
        subprocess.run(git + ["add", "."], check=True)
        subprocess.run(git + ["commit", "-qm", "one"], check=True)
        base = subprocess.run(git + ["rev-parse", "HEAD"], capture_output=True, text=True, check=True).stdout.strip()
        (src / "a.py").write_text("two\n")
        subprocess.run(git + ["commit", "-qam", "two"], check=True)
        subprocess.run(git + ["config", "uploadpack.allowReachableSHA1InWant", "true"], check=True)
        task = {"id": "x/1", "repo_url": src.as_uri(), "base_commit": base, "instruction": "Fix a.py"}
        repo = tasks.prepare(task, self.dir / "run")
        self.assertEqual((repo / "a.py").read_text(), "one\n")
        self.assertTrue((repo / ".git").is_dir())
        self.assertEqual((self.dir / "run" / "instruction.txt").read_text(), "Fix a.py")
        with self.assertRaises(common.EvalError):
            tasks.prepare(task, self.dir / "run")


if __name__ == "__main__":
    unittest.main()
