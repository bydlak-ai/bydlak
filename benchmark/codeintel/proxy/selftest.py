#!/usr/bin/env python3
"""Metering proxy and publish-scan selftest, on recorded response fixtures.

The fixtures in ``fixtures/`` are provider responses in the documented
Anthropic Messages and OpenAI Chat Completions shapes (JSON and SSE), with
made-up content and token counts; ``prices-test.json`` holds made-up prices.
A local replay server stands in for the provider: nothing leaves the machine.
"""

import gzip
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import unittest
import urllib.error
import urllib.request

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import metering  # noqa: E402
import proxy  # noqa: E402
import scan  # noqa: E402

FIX = HERE / "fixtures"
PRICES = metering.load_prices(FIX / "prices-test.json")
TOKEN = "cip-selftest-token-0123456789abcdef"
REAL_KEY = "sk-ant-api03-REALKEYFORTESTSONLY000000"

# Expected per-fixture usage and cost at the test prices (USD per million).
EXPECT = {
    "anthropic-stream.sse": ({"input_tokens": 1200, "cache_read_tokens": 4000, "cache_write_tokens": 800,
                              "output_tokens": 250, "reasoning_tokens": 0},
                             (1200 * 3 + 4000 * 0.3 + 800 * 3.75 + 250 * 15) / 1e6),
    "anthropic.json": ({"input_tokens": 500, "cache_read_tokens": 6000, "cache_write_tokens": 0,
                        "output_tokens": 40, "reasoning_tokens": 0}, (500 * 3 + 6000 * 0.3 + 40 * 15) / 1e6),
    "openai-stream.sse": ({"input_tokens": 2000, "cache_read_tokens": 1000, "cache_write_tokens": 0,
                           "output_tokens": 300, "reasoning_tokens": 200}, (2000 * 2 + 1000 * 0.5 + 300 * 8) / 1e6),
    "openai.json": ({"input_tokens": 2000, "cache_read_tokens": 0, "cache_write_tokens": 0,
                     "output_tokens": 100, "reasoning_tokens": 0}, (2000 * 2 + 100 * 8) / 1e6),
}


class Replay(BaseHTTPRequestHandler):
    """Serves the fixture for the provider path and stream flag; records requests."""

    def log_message(self, *args):
        pass

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length") or 0)))
        self.server.seen.append({"path": self.path, "headers": {k.lower(): v for k, v in self.headers.items()}, "body": body})
        provider = "anthropic" if self.path == "/v1/messages" else "openai"
        name = self.server.override or f"{provider}{'-stream.sse' if body.get('stream') else '.json'}"
        data = (FIX / name).read_bytes() if (FIX / name).exists() else name.encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream" if name.endswith(".sse") else "application/json")
        self.end_headers()
        self.wfile.write(data)


def post(url, path, body, headers):
    req = urllib.request.Request(url + path, data=json.dumps(body).encode(), method="POST",
                                 headers=dict({"Content-Type": "application/json"}, **headers))
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            return resp.status, resp.read()
    except urllib.error.HTTPError as exc:
        with exc:
            return exc.code, exc.read()


class MeteringTest(unittest.TestCase):
    def test_fixture_usage_and_cost(self):
        for name, (usage, cost) in EXPECT.items():
            provider = name.split("-")[0].split(".")[0]
            text = (FIX / name).read_text()
            got = (metering.StreamUsage(provider).feed(text).usage if name.endswith(".sse")
                   else metering.from_json_body(provider, text.encode()))
            self.assertEqual(got, usage, name)
            price = metering.price_for(PRICES, provider, "fake-model")
            self.assertAlmostEqual(metering.cost_usd(got, price), cost, places=12, msg=name)

    def test_unknown_model_has_no_price(self):
        self.assertIsNone(metering.price_for(PRICES, "anthropic", "claude-unknown"))
        self.assertIsNone(metering.price_for(PRICES, "anthropic", None))

    def test_committed_price_table_loads(self):
        table = metering.load_prices(HERE / "prices.json")
        self.assertTrue(all(k.split("/")[0] in proxy.UPSTREAMS for k in table["models"]))


class ProxyTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="codeintel-proxy-")
        self.up = ThreadingHTTPServer(("127.0.0.1", 0), Replay)
        self.up.seen, self.up.override = [], None
        threading.Thread(target=self.up.serve_forever, daemon=True).start()
        self.servers = []

    def tearDown(self):
        for s in self.servers + [self.up]:
            s.shutdown()
            s.server_close()
        self.tmp.cleanup()

    def proxy(self, provider, cap=1.0):
        srv = proxy.start(provider, PRICES, cap, Path(self.tmp.name) / provider, TOKEN,
                          upstream=f"http://127.0.0.1:{self.up.server_address[1]}", upstream_key=REAL_KEY)
        self.servers.append(srv)
        return srv

    def test_totals_for_recorded_responses(self):
        a = self.proxy("anthropic")
        status, body = post(a.url, "/v1/messages", {"model": "fake-model", "stream": True}, {"x-api-key": TOKEN})
        self.assertEqual(status, 200)
        self.assertEqual(body, (FIX / "anthropic-stream.sse").read_bytes())  # relayed unchanged
        status, _ = post(a.url, "/v1/messages", {"model": "fake-model"}, {"x-api-key": TOKEN})
        self.assertEqual(status, 200)
        t = a.run.totals()
        self.assertEqual(t["requests"], 2)
        self.assertEqual(t["usage"]["cache_read_tokens"], 10000)
        self.assertAlmostEqual(t["spent_usd"], EXPECT["anthropic-stream.sse"][1] + EXPECT["anthropic.json"][1], 8)
        # The real key went upstream; the run token did not.
        h = self.up.seen[0]["headers"]
        self.assertEqual(h.get("x-api-key"), REAL_KEY)
        self.assertNotIn(TOKEN, json.dumps(self.up.seen))
        o = self.proxy("openai")
        for stream in (True, False):
            status, _ = post(o.url, "/v1/chat/completions", {"model": "fake-model", "stream": stream},
                             {"Authorization": f"Bearer {TOKEN}"})
            self.assertEqual(status, 200)
        self.assertEqual(self.up.seen[2]["body"]["stream_options"], {"include_usage": True})
        self.assertEqual(self.up.seen[2]["headers"].get("authorization"), f"Bearer {REAL_KEY}")
        t = o.run.totals()
        self.assertEqual(t["usage"]["reasoning_tokens"], 200)
        self.assertAlmostEqual(t["spent_usd"], EXPECT["openai-stream.sse"][1] + EXPECT["openai.json"][1], 8)
        on_disk = json.loads((Path(self.tmp.name) / "openai" / "totals.json").read_text())
        self.assertEqual(on_disk["spent_usd"], t["spent_usd"])
        ledger = (Path(self.tmp.name) / "openai" / "ledger.jsonl").read_text().splitlines()
        self.assertEqual(len(ledger), 2)
        self.assertNotIn(TOKEN, (Path(self.tmp.name) / "openai" / "ledger.jsonl").read_text())

    def test_cap_refuses_further_requests(self):
        # Each streamed Anthropic response costs 0.01155; a 0.02 cap admits two.
        a = self.proxy("anthropic", cap=0.02)
        for _ in range(2):
            self.assertEqual(post(a.url, "/v1/messages", {"model": "fake-model", "stream": True},
                                  {"x-api-key": TOKEN})[0], 200)
        status, body = post(a.url, "/v1/messages", {"model": "fake-model", "stream": True}, {"x-api-key": TOKEN})
        self.assertEqual(status, 402)
        err = json.loads(body)
        self.assertEqual(err["type"], "error")
        self.assertEqual(err["error"]["type"], "spend_cap_reached")
        self.assertIn("spend cap reached", err["error"]["message"])
        self.assertIn("$0.02 cap", err["error"]["message"])
        self.assertEqual(len(self.up.seen), 2)  # the refused request never reached the provider
        self.assertEqual(a.run.totals()["refused"]["cap"], 1)

    def test_token_required(self):
        a = self.proxy("anthropic")
        for headers in ({}, {"x-api-key": "wrong-token-wrong-token"}, {"Authorization": "Bearer nope"},
                        {"Authorization": TOKEN}):
            status, body = post(a.url, "/v1/messages", {"model": "fake-model"}, headers)
            self.assertEqual(status, 401, headers)
            self.assertIn("run token", json.loads(body)["error"]["message"])
        self.assertEqual(self.up.seen, [])
        req = urllib.request.Request(a.url + "/__proxy/totals", headers={"Authorization": f"Bearer {TOKEN}"})
        with urllib.request.urlopen(req, timeout=10) as resp:
            self.assertEqual(json.loads(resp.read())["refused"]["unauthorized"], 4)

    def test_unpriced_model_and_missing_usage(self):
        a = self.proxy("anthropic")
        status, body = post(a.url, "/v1/messages", {"model": "claude-unpinned"}, {"x-api-key": TOKEN})
        self.assertEqual(status, 400)
        self.assertIn("no pinned price", json.loads(body)["error"]["message"])
        self.up.override = '{"id": "x", "content": []}'
        self.assertEqual(post(a.url, "/v1/messages", {"model": "fake-model"}, {"x-api-key": TOKEN})[0], 200)
        status, body = post(a.url, "/v1/messages", {"model": "fake-model"}, {"x-api-key": TOKEN})
        self.assertEqual(status, 402)
        self.assertIn("no usage", json.loads(body)["error"]["message"])

    def test_binding(self):
        proxy.check_bind("127.0.0.1")
        proxy.check_bind("::1")
        for host in ("0.0.0.0", "::", "10.1.2.3", "localhost"):
            with self.assertRaises(proxy.ProxyError):
                proxy.check_bind(host)
        proxy.check_bind("172.17.0.1", ["172.17.0.1"])
        with self.assertRaises(proxy.ProxyError):
            proxy.start("anthropic", PRICES, 1.0, self.tmp.name, "short")

    def test_cli_needs_a_real_key_or_explicit_opt_out(self):
        env = {"PATH": "/usr/bin:/bin"}
        proc = subprocess.run([sys.executable, str(HERE / "proxy.py"), "serve", "--provider", "anthropic",
                               "--cap-usd", "1", "--out-dir", self.tmp.name], capture_output=True, text=True, env=env)
        self.assertEqual(proc.returncode, 2)
        self.assertIn("ANTHROPIC_API_KEY is not set", proc.stderr)


class ScanTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="codeintel-scan-")
        self.dir = Path(self.tmp.name)

    def tearDown(self):
        self.tmp.cleanup()

    def traj(self, name, content):
        line = {"kind": "tool_result", "payload": {"Result": {"Content": content}}}
        (self.dir / name).write_text(json.dumps(line) + "\n")

    def test_blocks_provider_key_prefixes(self):
        self.traj("clean.jsonl", "No matches found; see sk-learn docs and the task-ant- file")
        self.assertEqual(scan.scan([self.dir], environ={}), [])
        self.traj("leak.jsonl", "export ANTHROPIC_API_KEY=" + REAL_KEY)
        hits = scan.scan([self.dir], environ={})
        self.assertEqual([(Path(h["path"]).name, h["kind"]) for h in hits], [("leak.jsonl", "anthropic-key")])
        self.assertNotIn(REAL_KEY, json.dumps(hits))  # reported redacted
        for key, kind in (("sk-proj-abcdefghijklmnop123", "openai-key"), ("sk-or-v1-abcdef0123456789", "openrouter-key"),
                          ("AIza" + "x" * 35, "google-key")):
            self.assertEqual([k for _, k, _ in scan.scan_text(f"key {key} here")], [kind])

    def test_blocks_run_token_and_env_key_values(self):
        run = self.dir / "run"
        run.mkdir()
        (run / "token").write_text(TOKEN + "\n")
        (run / "grader.json").write_text(json.dumps({"stderr": "auth " + TOKEN}))
        hits = scan.scan([run], environ={})
        self.assertEqual([h["kind"] for h in hits], ["run-token"])
        (run / "grader.json").write_text("{}")
        with gzip.open(run / "traj.jsonl.gz", "wt") as f:
            f.write("key=custom-secret-value-123\n")
        self.assertEqual(scan.scan([run], environ={}), [])
        hits = scan.scan([run], environ={"OPENAI_API_KEY": "custom-secret-value-123"})
        self.assertEqual([h["kind"] for h in hits], ["env:OPENAI_API_KEY"])

    def test_cli_exit_codes(self):
        self.traj("t.jsonl", "fine")
        cmd = [sys.executable, str(HERE / "scan.py"), str(self.dir)]
        env = {"PATH": "/usr/bin:/bin"}
        self.assertEqual(subprocess.run(cmd, capture_output=True, env=env).returncode, 0)
        self.traj("t.jsonl", "oops " + REAL_KEY)
        proc = subprocess.run(cmd, capture_output=True, text=True, env=env)
        self.assertEqual(proc.returncode, 1)
        self.assertIn("anthropic-key", proc.stderr)
        self.assertEqual(subprocess.run(cmd + ["--token", "x"], capture_output=True, env=env).returncode, 1)
        self.assertEqual(subprocess.run([sys.executable, str(HERE / "scan.py"), str(self.dir / "missing")],
                                        capture_output=True, env=env).returncode, 2)


if __name__ == "__main__":
    unittest.main()
