#!/usr/bin/env python3
"""Miner selftest on a tiny fixture repository built in a temp dir."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import mine  # noqa: E402

ENV = {"PATH": os.defpath + ":" + os.environ.get("PATH", ""), "HOME": "/nonexistent", "LC_ALL": "C",
       "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null",
       "GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@benchmark.invalid",
       "GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@benchmark.invalid",
       "GIT_AUTHOR_DATE": "2000-01-01T00:00:00Z", "GIT_COMMITTER_DATE": "2000-01-01T00:00:00Z"}

APP = "".join(f"def f{i}():\n    return {i}\n\n" for i in range(1, 7))  # 18 lines


def git(repo, *args):
    subprocess.run(["git", "-C", str(repo), *args], env=ENV, check=True, capture_output=True)


def commit(repo, message, files):
    for name, text in files.items():
        path = repo / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
    git(repo, "add", "-A")
    git(repo, "commit", "-qm", message)


class MinerSelfTest(unittest.TestCase):
    def test_fixture_history(self):
        with tempfile.TemporaryDirectory(prefix="codeintel-mine-") as temp:
            repo = Path(temp) / "repo"
            repo.mkdir()
            git(repo, "init", "-q", "-b", "main")
            commit(repo, "Add the initial application files", {
                "app.py": APP, "Server.cs": "class Server {\n  int Port = 80;\n}\n",
                "config.yml": "port: 80\nhost: localhost\n", "logo.png": "binary-ish\n"})
            # 1. A descriptive single-file change: lines 5-6 of app.py.
            commit(repo, "Return the doubled value from f2", {"app.py": APP.replace("return 2", "return 4")})
            # 2. Formatting only: trailing whitespace and a blank line.
            commit(repo, "Tidy up the application module layout",
                   {"app.py": (repo / "app.py").read_text().replace("def f3():", "def f3():   ") + "\n\n"})
            # 3. Too short a message.
            commit(repo, "wip", {"app.py": (repo / "app.py").read_text().replace("return 5", "return 50")})
            # 4. A merge with a descriptive message: the merge is skipped, the
            # branch commit under it is mined.
            git(repo, "checkout", "-q", "-b", "side")
            commit(repo, "Change the server port to the TLS default",
                   {"Server.cs": "class Server {\n  int Port = 443;\n}\n", "config.yml": "port: 443\nhost: localhost\n"})
            git(repo, "checkout", "-q", "main")
            commit(repo, "Make function six return a larger number",
                   {"app.py": (repo / "app.py").read_text().replace("return 6", "return 60")})
            git(repo, "merge", "-q", "--no-ff", "side", "-m", "Merge the server port change into main")
            # 5. An insertion only, after line 2 of app.py.
            text = (repo / "app.py").read_text().split("\n")
            text.insert(2, "    # f1 is the identity on one")
            commit(repo, "Document what the first function returns", {"app.py": "\n".join(text)})
            # 6. A new file only: no parent-side ground truth.
            commit(repo, "Add a separate module for helper functions", {"helpers.py": "x = 1\n"})

            tasks, corpora, skipped = mine.mine(repo, "fixture", repo_slices=["bydlak"])
            got = {t["query"]: (t["relevant"], t["slices"]) for t in tasks}
            self.assertEqual(got, {
                "Document what the first function returns": (
                    [{"path": "app.py", "start_line": 2, "end_line": 3}], ["bydlak"]),
                "Make function six return a larger number": (
                    [{"path": "app.py", "start_line": 17, "end_line": 17}], ["bydlak"]),
                "Change the server port to the TLS default": (
                    [{"path": "Server.cs", "start_line": 2, "end_line": 2},
                     {"path": "config.yml", "start_line": 1, "end_line": 1}], ["bydlak", "csharp", "config"]),
                "Return the doubled value from f2": (
                    [{"path": "app.py", "start_line": 5, "end_line": 5}], ["bydlak"]),
            }, json.dumps(tasks, indent=1))
            self.assertEqual(skipped, {"merge_or_root": 2, "message": 1, "files": 1, "formatting_only": 1})
            for t in tasks:
                self.assertIn(t["corpus"], corpora)
                parent = corpora[t["corpus"]]["commit"]
                head = subprocess.run(["git", "-C", str(repo), "rev-parse", f"{t['commit']}^"], env=ENV,
                                      capture_output=True, text=True, check=True).stdout.strip()
                self.assertEqual(parent, head)
                self.assertEqual(t["dataset"], "mined")
            again, _, _ = mine.mine(repo, "fixture", repo_slices=["bydlak"])
            self.assertEqual(again, tasks)
            print(f"mined {len(tasks)} tasks; skipped {skipped}", flush=True)

    def test_message_filter(self):
        self.assertTrue(mine.descriptive("Search code with embeddings and BM25", 4))
        for subject in ("wip", "Fix typo in README file", "fixup! Add the thing here", "Bump version to 1.2.3",
                        "Revert the last change to config", "Run gofmt over the whole tree"):
            self.assertFalse(mine.descriptive(subject, 4), subject)


if __name__ == "__main__":
    unittest.main()
