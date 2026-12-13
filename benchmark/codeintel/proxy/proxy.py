#!/usr/bin/env python3
"""Metering and spend-cap proxy in front of a model provider (R33, KTD24).

One proxy per run. The harness under test is pointed at it instead of the
provider and given the run token as its API key; the real provider key
lives only in the proxy's own environment. For every response the proxy
records the provider-reported usage (JSON bodies and SSE streams, Anthropic
and OpenAI shapes, see ``metering.py``), prices it from the pinned table and
adds it to the run's total. Once the total reaches the cap, every further
request is refused with HTTP 402 and a message that says so.

Rules it enforces:

- **Binding:** loopback only, or an address named with ``--allow-host``
  (a container bridge interface). Wildcard binds are refused.
- **Token:** every request must carry the per-run token, as
  ``Authorization: Bearer <token>`` or ``x-api-key: <token>`` (the two
  places harnesses put an API key). Anything else gets 401. The token is
  stripped before forwarding and the real key injected.
- **Prices:** a request for a model without a pinned price is refused (400):
  its cost could not be metered, so the cap could not be enforced.
- **Usage:** a successful response with no usage blocks the run (later
  requests get 402) for the same reason. OpenAI streaming requests get
  ``stream_options.include_usage`` set so the last chunk carries usage.
- **Cap:** checked before each request. A request already in flight when
  the cap is reached completes, so a run can end above the cap by at most
  the cost of the responses in flight; ``--reserve-usd`` tightens that.

Outputs in ``--out-dir``: ``ledger.jsonl`` (one line per request: time,
path, model, status, usage, cost; never headers or bodies), ``totals.json``
(rewritten after each request) and ``token`` (0600, unless ``--token-file``
names an existing one).

    proxy.py serve --provider anthropic --prices prices.json --cap-usd 5 --out-dir DIR \\
        [--upstream URL] [--upstream-key-env ANTHROPIC_API_KEY | --no-upstream-key] \\
        [--host 127.0.0.1] [--port 0] [--allow-host 172.17.0.1] [--token-file F]

Prints one JSON line ``{"url", "token_file", "out_dir"}`` when listening and
serves until SIGINT/SIGTERM. Exit codes: 0 stopped, 2 bad configuration.
"""

import argparse
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import ipaddress
import json
import os
from pathlib import Path
import secrets
import signal
import sys
import threading
import time
import urllib.error
import urllib.request

sys.path.insert(0, str(Path(__file__).resolve().parent))
import metering  # noqa: E402

UPSTREAMS = {"anthropic": "https://api.anthropic.com", "openai": "https://api.openai.com"}
DEFAULT_KEY_ENV = {"anthropic": "ANTHROPIC_API_KEY", "openai": "OPENAI_API_KEY"}
# Request headers passed through to the provider; everything else (auth,
# cookies, hop-by-hop) is dropped.
PASS_HEADERS = ("content-type", "accept", "anthropic-version", "anthropic-beta", "openai-beta", "user-agent")
TOKEN_PREFIX = "cip-"


class ProxyError(Exception):
    pass


def new_token():
    return TOKEN_PREFIX + secrets.token_urlsafe(32)


def check_bind(host, allowed=()):
    try:
        ip = ipaddress.ip_address(host)
    except ValueError:
        raise ProxyError(f"bind address {host!r} must be an IP address") from None
    if ip.is_unspecified:
        raise ProxyError(f"refusing wildcard bind {host}: bind loopback or a named bridge address")
    if not ip.is_loopback and host not in allowed:
        raise ProxyError(f"refusing non-loopback bind {host}: pass --allow-host {host} for a container bridge")


class Run:
    """One run's meter: totals, cap and ledger, shared by handler threads."""

    def __init__(self, provider, prices, cap_usd, out_dir, reserve_usd=0.0):
        self.provider = provider
        self.prices = prices
        self.cap = float(cap_usd)
        self.reserve = float(reserve_usd)
        self.out_dir = Path(out_dir)
        self.out_dir.mkdir(parents=True, exist_ok=True)
        self.lock = threading.Lock()
        self.spent = 0.0
        self.usage = metering.empty()
        self.by_model = {}
        self.requests = 0
        self.refused = {"unauthorized": 0, "cap": 0, "unpriced": 0, "blocked": 0}
        self.upstream_errors = 0
        self.blocked = None

    def admit(self):
        """None when a request may go out, else the refusal message."""
        with self.lock:
            if self.blocked:
                self.refused["blocked"] += 1
                return self.blocked
            if self.spent + self.reserve >= self.cap:
                self.refused["cap"] += 1
                return (f"codeintel proxy: per-run spend cap reached: ${self.spent:.4f} spent of the "
                        f"${self.cap:.2f} cap; this run may make no more model requests")
            return None

    def note_refusal(self, kind):
        with self.lock:
            self.refused[kind] += 1
            self._write_totals()

    def record(self, path, model, status, stream, usage):
        price = metering.price_for(self.prices, self.provider, model)
        row = {"ts": round(time.time(), 3), "path": path, "model": model, "status": status, "stream": stream}
        with self.lock:
            self.requests += 1
            if status >= 400:
                self.upstream_errors += 1
            if usage is None:
                row["usage_missing"] = True
                if status < 400:
                    self.blocked = ("codeintel proxy: a response carried no usage, so spend can no longer be "
                                    "metered; this run may make no more model requests")
            else:
                cost = metering.cost_usd(usage, price) if price else 0.0
                row.update(usage=usage, cost_usd=round(cost, 8))
                self.spent += cost
                metering.add(self.usage, usage)
                m = self.by_model.setdefault(model or "", {"requests": 0, "cost_usd": 0.0, "usage": metering.empty()})
                m["requests"] += 1
                m["cost_usd"] += cost
                metering.add(m["usage"], usage)
            with open(self.out_dir / "ledger.jsonl", "a", encoding="utf-8") as f:
                f.write(json.dumps(row, sort_keys=True) + "\n")
            self._write_totals()

    def totals(self):
        return {"provider": self.provider, "currency": self.prices.get("currency", "USD"),
                "prices_as_of": self.prices.get("as_of"), "cap_usd": self.cap, "spent_usd": round(self.spent, 8),
                "requests": self.requests, "upstream_errors": self.upstream_errors, "refused": dict(self.refused),
                "blocked": self.blocked, "usage": dict(self.usage),
                "by_model": {k: dict(v, cost_usd=round(v["cost_usd"], 8)) for k, v in self.by_model.items()}}

    def _write_totals(self):
        tmp = self.out_dir / "totals.json.tmp"
        tmp.write_text(json.dumps(self.totals(), indent=1, sort_keys=True) + "\n", encoding="utf-8")
        tmp.replace(self.out_dir / "totals.json")


def _error_body(provider, kind, message):
    if provider == "anthropic":
        return {"type": "error", "error": {"type": kind, "message": message}}
    return {"error": {"message": message, "type": kind, "code": kind}}


class Handler(BaseHTTPRequestHandler):
    server_version = "codeintel-proxy/1"

    def log_message(self, *args):
        pass

    # -- helpers --------------------------------------------------------
    def _send_json(self, status, body):
        data = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def _refuse(self, status, kind, message):
        self._send_json(status, _error_body(self.server.run.provider, kind, message))

    def _authorized(self):
        token = self.server.token
        got = []
        auth = self.headers.get("Authorization", "")
        if auth.lower().startswith("bearer "):
            got.append(auth[7:].strip())
        if self.headers.get("x-api-key"):
            got.append(self.headers["x-api-key"].strip())
        return any(hmac.compare_digest(g.encode(), token.encode()) for g in got)

    def _upstream_request(self, method, body):
        url = self.server.upstream.rstrip("/") + self.path
        req = urllib.request.Request(url, data=body, method=method)
        for h in PASS_HEADERS:
            if self.headers.get(h):
                req.add_header(h, self.headers[h])
        key = self.server.upstream_key
        if key:
            if self.server.run.provider == "anthropic":
                req.add_header("x-api-key", key)
            else:
                req.add_header("Authorization", f"Bearer {key}")
        return req

    # -- methods --------------------------------------------------------
    def do_GET(self):
        if not self._authorized():
            self.server.run.note_refusal("unauthorized")
            return self._refuse(401, "authentication_error", "codeintel proxy: missing or wrong run token")
        if self.path == "/__proxy/totals":
            return self._send_json(200, self.server.run.totals())
        # Unmetered reads (model listings) pass through.
        try:
            with self.server.opener.open(self._upstream_request("GET", None), timeout=60) as resp:
                data = resp.read()
                self.send_response(resp.status)
                self.send_header("Content-Type", resp.headers.get("Content-Type", "application/json"))
                self.end_headers()
                self.wfile.write(data)
        except urllib.error.HTTPError as exc:
            self.send_response(exc.code)
            self.end_headers()
            self.wfile.write(exc.read())
        except (urllib.error.URLError, OSError) as exc:
            self._refuse(502, "api_error", f"codeintel proxy: upstream unreachable: {exc}")

    def do_POST(self):
        run = self.server.run
        if not self._authorized():
            run.note_refusal("unauthorized")
            return self._refuse(401, "authentication_error", "codeintel proxy: missing or wrong run token")
        raw = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        try:
            body = json.loads(raw or b"{}")
        except ValueError:
            return self._refuse(400, "invalid_request_error", "codeintel proxy: request body is not JSON")
        model = body.get("model")
        if metering.price_for(run.prices, run.provider, model) is None:
            run.note_refusal("unpriced")
            return self._refuse(400, "invalid_request_error",
                                f"codeintel proxy: no pinned price for {run.provider}/{model}; add it to the "
                                f"price table before running (cost could not be metered)")
        refusal = run.admit()
        if refusal:
            run._write_totals()
            return self._refuse(402, "spend_cap_reached", refusal)
        stream = bool(body.get("stream"))
        if stream and run.provider == "openai" and self.path.rstrip("/").endswith("/chat/completions") \
                and not (body.get("stream_options") or {}).get("include_usage"):
            body["stream_options"] = dict(body.get("stream_options") or {}, include_usage=True)
            raw = json.dumps(body).encode()
        try:
            resp = self.server.opener.open(self._upstream_request("POST", raw), timeout=900)
        except urllib.error.HTTPError as exc:
            data = exc.read()
            run.record(self.path, model, exc.code, stream, metering.from_json_body(run.provider, data))
            self.send_response(exc.code)
            self.send_header("Content-Type", exc.headers.get("Content-Type", "application/json"))
            self.end_headers()
            self.wfile.write(data)
            return
        except (urllib.error.URLError, OSError) as exc:
            run.record(self.path, model, 502, stream, metering.empty())
            return self._refuse(502, "api_error", f"codeintel proxy: upstream unreachable: {exc}")
        with resp:
            ctype = resp.headers.get("Content-Type", "")
            self.send_response(resp.status)
            self.send_header("Content-Type", ctype or "application/json")
            self.end_headers()
            if "text/event-stream" in ctype:
                meter = metering.StreamUsage(run.provider)
                client_gone = False
                try:
                    for line in iter(resp.readline, b""):
                        meter.feed_line(line)
                        if client_gone:
                            continue  # keep reading: the provider bills the whole response
                        try:
                            self.wfile.write(line)
                            if line in (b"\n", b"\r\n"):
                                self.wfile.flush()
                        except (BrokenPipeError, ConnectionResetError):
                            client_gone = True
                finally:
                    run.record(self.path, model, resp.status, True, meter.usage)
            else:
                data = resp.read()
                run.record(self.path, model, resp.status, False, metering.from_json_body(run.provider, data))
                try:
                    self.wfile.write(data)
                except (BrokenPipeError, ConnectionResetError):
                    pass


class ProxyServer(ThreadingHTTPServer):
    daemon_threads = True


def start(provider, prices, cap_usd, out_dir, token, upstream=None, upstream_key=None, host="127.0.0.1",
          port=0, allow_hosts=(), reserve_usd=0.0):
    """Starts a proxy on a background thread; returns the server (``.url``,
    ``.run``). Call ``.shutdown()`` and ``.server_close()`` to stop it."""
    if provider not in UPSTREAMS:
        raise ProxyError(f"unknown provider {provider!r} (anthropic or openai)")
    check_bind(host, allow_hosts)
    if not token or len(token) < 16:
        raise ProxyError("run token must be at least 16 characters")
    srv = ProxyServer((host, port), Handler)
    srv.run = Run(provider, prices, cap_usd, out_dir, reserve_usd)
    srv.token = token
    srv.upstream = upstream or UPSTREAMS[provider]
    srv.upstream_key = upstream_key
    # Ignore HTTP(S)_PROXY from the environment: traffic goes straight to the provider.
    srv.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    srv.url = f"http://{host}:{srv.server_address[1]}"
    srv.run._write_totals()
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv


def read_or_make_token(path):
    path = Path(path)
    if path.is_file():
        return path.read_text().strip()
    token = new_token()
    path.parent.mkdir(parents=True, exist_ok=True)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write(token + "\n")
    return token


def main():
    parser = argparse.ArgumentParser(description="Per-run metering and spend-cap proxy.")
    subs = parser.add_subparsers(dest="command", required=True)
    s = subs.add_parser("serve")
    s.add_argument("--provider", choices=sorted(UPSTREAMS), required=True)
    s.add_argument("--prices", type=Path, default=Path(__file__).resolve().parent / "prices.json")
    s.add_argument("--cap-usd", type=float, required=True)
    s.add_argument("--reserve-usd", type=float, default=0.0)
    s.add_argument("--out-dir", type=Path, required=True)
    s.add_argument("--upstream", help="provider base URL (default: the provider's public API)")
    s.add_argument("--upstream-key-env", help="env var holding the real key (default ANTHROPIC_API_KEY / OPENAI_API_KEY)")
    s.add_argument("--no-upstream-key", action="store_true", help="send no key upstream (fake provider only)")
    s.add_argument("--host", default="127.0.0.1")
    s.add_argument("--port", type=int, default=0)
    s.add_argument("--allow-host", action="append", default=[], help="non-loopback address allowed for binding")
    s.add_argument("--token-file", type=Path, help="run token file (created 0600 if missing; default OUT/token)")
    args = parser.parse_args()
    try:
        if args.cap_usd <= 0:
            raise ProxyError("--cap-usd must be positive")
        key = None
        if not args.no_upstream_key:
            env = args.upstream_key_env or DEFAULT_KEY_ENV[args.provider]
            key = os.environ.get(env)
            if not key:
                raise ProxyError(f"{env} is not set in the proxy's environment")
        prices = metering.load_prices(args.prices)
        token_file = args.token_file or args.out_dir / "token"
        token = read_or_make_token(token_file)
        srv = start(args.provider, prices, args.cap_usd, args.out_dir, token, args.upstream, key, args.host,
                    args.port, args.allow_host, args.reserve_usd)
    except (ProxyError, OSError, ValueError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2
    print(json.dumps({"url": srv.url, "token_file": str(token_file), "out_dir": str(args.out_dir)}), flush=True)
    stop = threading.Event()
    for sig in (signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, lambda *_: stop.set())
    stop.wait()
    srv.shutdown()
    srv.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
