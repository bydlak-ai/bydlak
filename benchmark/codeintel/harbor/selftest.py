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
import unittest

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(ROOT / "proxy"))
import bydlak_agent as agent  # noqa: E402
import fake_provider  # noqa: E402
import metering  # noqa: E402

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
            self.assertEqual(urls[0], "https://github.com/michalbe/bydlak/releases/download/v1.2.3/checksums.txt")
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


if __name__ == "__main__":
    unittest.main()
