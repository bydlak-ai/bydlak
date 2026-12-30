#!/usr/bin/env python3
"""Adapter selftest: arm settings, shared model settings, the allowlisted
environment, release verification, and one run end to end with a stand-in
``bydlak`` script and the scripted fake provider behind the metering proxy.
Recorded fixtures only; no network, no model."""

import hashlib
import io
import json
import os
from pathlib import Path
import sys
import tarfile
import tempfile
import textwrap
import subprocess
import unittest

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(ROOT / "proxy"))
import bydlak_agent as agent  # noqa: E402
import fake_provider  # noqa: E402
import metering  # noqa: E402
import pilot  # noqa: E402

FIXTURE = ROOT / "fixtures" / "agent" / "export-tools-assist.jsonl"

# A stand-in for the bydlak binary: records its argv, env and settings, makes
# one Anthropic request through BYDLAK_ANTHROPIC_BASE_URL with the key it was
# given, and exports the recorded trajectory fixture.
FAKE_BYDLAK = textwrap.dedent("""\
    #!{python}
    import json, os, sys, urllib.request
    log = os.path.join(os.environ["HOME"], "calls.jsonl")
    with open(log, "a") as f:
        f.write(json.dumps({{"argv": sys.argv[1:], "env": dict(os.environ), "cwd": os.getcwd()}}) + "\\n")
    if sys.argv[1:3] == ["index", "status"]:
        print("State:         ready")
    elif "export" in sys.argv:
        sys.stdout.write(open({fixture!r}).read())
    else:
        req = urllib.request.Request(os.environ["BYDLAK_ANTHROPIC_BASE_URL"] + "/v1/messages",
            data=json.dumps({{"model": os.environ["BYDLAK_MODEL"], "stream": True, "messages": []}}).encode(),
            headers={{"x-api-key": os.environ["BYDLAK_ANTHROPIC_API_KEY"], "content-type": "application/json"}})
        urllib.request.urlopen(req).read()
    """)



def anthropic_arms():
    """The committed arms with the model block the stand-in agent speaks
    (Anthropic), so the tests don't depend on the pinned provider."""
    cfg = agent.load_arms()
    cfg["model"] = dict(cfg["model"], provider="anthropic", model="claude-opus-5-5")
    return cfg

class ArmConfigTest(unittest.TestCase):
    def setUp(self):
        self.cfg = anthropic_arms()

    def test_arm_settings(self):
        self.assertEqual(agent.arm_settings(self.cfg, "engine-off"), {"code_intel": {"enabled": False, "auto_assist": False}})
        self.assertEqual(agent.arm_settings(self.cfg, "tools-only"), {"code_intel": {"enabled": True, "auto_assist": False}})
        self.assertEqual(agent.arm_settings(self.cfg, "tools-assist"), {"code_intel": {"enabled": True, "auto_assist": True}})
        self.assertEqual(sorted(self.cfg["arms"]), ["engine-off", "tools-assist", "tools-only"])
        with self.assertRaises(agent.AdapterError):
            agent.arm_settings(self.cfg, "claude-code")

    def test_same_model_settings_in_every_arm(self):
        envs = {a: agent.model_env(self.cfg, "http://127.0.0.1:1", "tok") for a in self.cfg["arms"]}
        self.assertEqual(len({json.dumps(e, sort_keys=True) for e in envs.values()}), 1)
        e = envs["tools-assist"]
        m = self.cfg["model"]
        self.assertEqual(e["BYDLAK_PROVIDER"], m["provider"])
        self.assertEqual(e["BYDLAK_MODEL"], m["model"])
        self.assertEqual(e["BYDLAK_REASONING"], m["reasoning"])
        self.assertEqual(e["BYDLAK_ANTHROPIC_BASE_URL"], "http://127.0.0.1:1")
        self.assertEqual(e["BYDLAK_ANTHROPIC_API_KEY"], "tok")
        self.assertEqual(agent.proxy_base_url("openai", "http://127.0.0.1:9"), "http://127.0.0.1:9/v1")
        # An arm may not carry its own model settings.
        bad = json.loads(json.dumps(self.cfg))
        bad["arms"]["tools-only"]["model"] = "other"
        path = Path(tempfile.mkstemp(suffix=".json")[1])
        try:
            path.write_text(json.dumps(bad))
            with self.assertRaises(agent.AdapterError):
                agent.load_arms(path)
        finally:
            path.unlink()

    def test_child_env_is_allowlisted(self):
        os.environ["ANTHROPIC_API_KEY"] = "sk-ant-must-not-leak-000000000"
        try:
            env = agent.child_env("/h", {"BYDLAK_MODEL": "m"})
        finally:
            del os.environ["ANTHROPIC_API_KEY"]
        self.assertNotIn("ANTHROPIC_API_KEY", env)
        self.assertEqual(env["HOME"], "/h")
        self.assertEqual(env["XDG_CONFIG_HOME"], "/h/.config")
        self.assertEqual(set(env) - {"BYDLAK_MODEL"}, {"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "XDG_CONFIG_HOME",
                                                     "XDG_CACHE_HOME", "XDG_DATA_HOME", "BYDLAK_SKILLS_AUTO_UPDATE",
                                                     "GIT_TERMINAL_PROMPT"})

    def test_commands(self):
        agent_cmd, export = agent.commands("/b/bydlak", "/r/sessions.db", "sid", "Fix it")
        self.assertEqual(agent_cmd, ["/b/bydlak", "-once", "-db", "/r/sessions.db", "-session", "sid", "-query", "Fix it"])
        self.assertEqual(export, ["/b/bydlak", "-db", "/r/sessions.db", "export", "sid"])
        self.assertEqual(agent.session_id("swe/a b", "tools-only", 2), "eval-swe_a_b-tools-only-r2")


class InstallTest(unittest.TestCase):
    def test_release_is_checksum_verified(self):
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w:gz") as tar:
            data = b"#!/bin/sh\necho bydlak\n"
            info = tarfile.TarInfo("bydlak")
            info.size, info.mode = len(data), 0o755
            tar.addfile(info, io.BytesIO(data))
        blob = buf.getvalue()
        asset = "bydlak_linux_amd64.tar.gz"
        good = f"{hashlib.sha256(blob).hexdigest()}  {asset}\n".encode()
        urls = []

        def fetch(sums):
            def f(url):
                urls.append(url)
                return sums if url.endswith("checksums.txt") else blob
            return f

        with tempfile.TemporaryDirectory() as d:
            b = agent.install_release("v1.2.3", d, fetch=fetch(good), asset=asset)
            self.assertEqual(b.read_bytes(), data)
            self.assertTrue(os.access(b, os.X_OK))
            self.assertEqual(urls[0], "https://github.com/bydlak-ai/bydlak/releases/download/v1.2.3/checksums.txt")
            with self.assertRaises(agent.AdapterError):
                agent.install_release("v1.2.4", d, fetch=fetch(b"0" * 64 + f"  {asset}\n".encode()), asset=asset)
            with self.assertRaises(agent.AdapterError):
                agent.install_release("v0.0.0-unpinned", d)
        with self.assertRaises(agent.AdapterError):
            agent.resolve_binary(None, None)
        with self.assertRaises(agent.AdapterError):
            agent.resolve_binary("/bin/sh", "v1.0.0")
        self.assertEqual(agent.release_asset("linux", "x86_64"), "bydlak_linux_amd64.tar.gz")
        self.assertEqual(agent.release_asset("darwin", "arm64"), "bydlak_darwin_arm64.tar.gz")


class EndToEndTest(unittest.TestCase):
    def test_run_behind_proxy(self):
        srv, url = fake_provider.serve()
        try:
            with tempfile.TemporaryDirectory(prefix="codeintel-adapter-") as d:
                d = Path(d)
                fake = d / "bydlak"
                fake.write_text(FAKE_BYDLAK.format(python=sys.executable, fixture=str(FIXTURE)))
                fake.chmod(0o755)
                repo = d / "repo"
                repo.mkdir()
                cfg = anthropic_arms()
                prices = metering.load_prices(ROOT / "proxy" / "fixtures" / "prices-test.json")
                info = agent.resolve_binary(str(fake), None)[1]
                rec = agent.run_with_proxy(cfg, "tools-assist", info, repo, "Where is the retry delay?", d / "run",
                                           "local/retry", upstream=url, upstream_key=None, prices=prices,
                                           model="fake-model")
                self.assertEqual(rec["status"], "completed")
                self.assertTrue(rec["index_ready"])
                self.assertEqual(rec["proxy"]["requests"], 1)
                self.assertGreater(rec["proxy"]["spent_usd"], 0)
                self.assertEqual(rec["trajectory"]["assist_attachments"], 1)
                self.assertEqual(rec["config"]["code_intel"], {"enabled": True, "auto_assist": True})
                self.assertEqual(json.loads((d / "run" / "run.json").read_text())["task_id"], "local/retry")
                calls = [json.loads(line) for line in (d / "run" / "home" / "calls.jsonl").read_text().splitlines()]
                self.assertEqual([c["argv"][0] for c in calls], ["index", "-once", "-db"])
                token = (d / "run" / "proxy" / "token").read_text().strip()
                self.assertEqual(calls[1]["env"]["BYDLAK_ANTHROPIC_API_KEY"], token)
                self.assertTrue(token.startswith("cip-"))
                self.assertEqual(calls[1]["cwd"], str(repo.resolve()))
                settings = json.loads((d / "run" / "home" / ".config" / "bydlak" / "settings.json").read_text())
                self.assertEqual(settings, {"code_intel": {"enabled": True, "auto_assist": True}})
                # engine-off skips the index wait.
                rec = agent.run_with_proxy(cfg, "engine-off", info, repo, "q", d / "off", "local/retry",
                                           upstream=url, prices=prices, model="fake-model")
                self.assertNotIn("index_seconds", rec)
        finally:
            srv.shutdown()
            srv.server_close()


class PilotTest(unittest.TestCase):
    def tasks(self, n):
        return [{"id": f"src/t{i}"} for i in range(n)]

    def test_queue_runs_rounds_and_shuffles_arms(self):
        arms = ["engine-off", "tools-only", "tools-assist"]
        items = pilot.queue(self.tasks(6), arms)
        self.assertEqual(len(items), 18)
        for i in range(0, 18, 6):  # each round holds every task once
            self.assertEqual(len({t["id"] for t, _, _ in items[i:i + 6]}), 6)
        for t in self.tasks(6):
            self.assertEqual(sorted(a for x, a, _ in items if x["id"] == t["id"]), sorted(arms))
        firsts = {a for _, a, _ in items[:6]}
        self.assertGreater(len(firsts), 1)
        self.assertEqual(items, pilot.queue(self.tasks(6), arms))

    def test_save_patch_leaves_out_harness_and_build_files(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / "repo"
            (repo / "pkg").mkdir(parents=True)
            git = lambda *a: subprocess.run(["git", "-C", str(repo), *a], check=True, capture_output=True)
            git("init", "-q")
            (repo / "pkg" / "mod.py").write_text("x = 1\n")
            git("add", "-A")
            git("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "base")
            (repo / "pkg" / "mod.py").write_text("x = 2\n")
            for junk in ("pkg/__pycache__/mod.cpython-312.pyc", "pkg.egg-info/PKG-INFO", ".coverage",
                         ".pytest_cache/v/x", ".aider.tags.cache.v4/cache.db"):
                (repo / junk).parent.mkdir(parents=True, exist_ok=True)
                (repo / junk).write_bytes(b"\x00junk")
            out = Path(tmp) / "patch.diff"
            pilot.save_patch(repo, out)
            files = [l.split(" b/", 1)[1] for l in out.read_text().splitlines() if l.startswith("diff --git ")]
            self.assertEqual(files, ["pkg/mod.py"])

    def test_pick_tasks_keeps_dev_in_seeded_order(self):
        tasks = self.tasks(20)
        split = {"dev": [t["id"] for t in tasks[:10]], "heldout": [t["id"] for t in tasks[10:]]}
        five = pilot.pick_tasks(tasks, split, 5)
        self.assertEqual(len(five), 5)
        self.assertTrue(all(t["id"] in split["dev"] for t in five))
        self.assertEqual(five, pilot.pick_tasks(tasks, split, 8)[:5])

    def test_budget_reserves_the_per_run_cap(self):
        b = pilot.Budget(total=25, per_run=10)
        self.assertTrue(b.try_start())
        self.assertTrue(b.try_start())
        self.assertFalse(b.try_start())  # 3 x 10 reserved would pass 25
        b.finish(1.0)
        self.assertTrue(b.try_start())  # 1 spent + 2 x 10 reserved
        self.assertFalse(pilot.Budget(total=25, per_run=10, spent=16).try_start())

    def test_pilot_stops_at_the_cap_and_resumes(self):
        with tempfile.TemporaryDirectory() as d:
            items = pilot.queue(self.tasks(4), ["a", "b"])
            ran = []

            def run_one(task, arm, rep, rdir):
                ran.append((task["id"], arm))
                Path(rdir).mkdir(parents=True)
                rec = {"status": "completed", "proxy": {"spent_usd": 4.0, "requests": 1}}
                (Path(rdir) / "run.json").write_text(json.dumps(rec))
                return rec

            events = []
            p = pilot.Pilot({}, items, d, run_one, pilot.Budget(20, 5), 2, events.append)
            self.assertEqual(p.run(), 3)
            self.assertLessEqual(len(ran) * 4.0, 20)
            self.assertTrue(p.capped)
            first = list(ran)
            p = pilot.Pilot({}, items, d, run_one, pilot.Budget(100, 5, spent=len(first) * 4.0), 2, events.append)
            self.assertEqual(p.run(), 0)
            self.assertEqual(len(ran), len(items))
            self.assertEqual(sorted(ran), sorted((t["id"], a) for t, a, _ in items))

    def test_pilot_starts_no_run_on_a_full_disk(self):
        with tempfile.TemporaryDirectory() as d:
            items = pilot.queue(self.tasks(2), ["a"])
            ran = []

            def run_one(task, arm, rep, rdir):
                ran.append(task["id"])
                Path(rdir).mkdir(parents=True)
                (Path(rdir) / "run.json").write_text("{}")
                return {"status": "completed", "proxy": {"spent_usd": 0.0, "requests": 0}}

            free = iter([10, 1, 1])
            p = pilot.Pilot({}, items, d, run_one, pilot.Budget(10, 1), 1, lambda e: None, min_free_bytes=5,
                            free_bytes=lambda: next(free))
            self.assertEqual(p.run(), 4)
            self.assertEqual(len(ran), 1)

    def test_a_failed_run_is_logged_and_counted(self):
        with tempfile.TemporaryDirectory() as d:
            items = pilot.queue(self.tasks(1), ["a"])

            def run_one(task, arm, rep, rdir):
                (Path(rdir) / "proxy").mkdir(parents=True)
                (Path(rdir) / "proxy" / "totals.json").write_text(json.dumps({"spent_usd": 2.5}))
                raise RuntimeError("boom")

            events = []
            budget = pilot.Budget(10, 5)
            p = pilot.Pilot({}, items, d, run_one, budget, 1, events.append)
            self.assertEqual(p.run(), 0)
            self.assertEqual(budget.spent, 2.5)
            self.assertEqual([e["event"] for e in events], ["start", "error"])
            self.assertEqual(pilot.spent_so_far(d), 2.5)


if __name__ == "__main__":
    unittest.main()
