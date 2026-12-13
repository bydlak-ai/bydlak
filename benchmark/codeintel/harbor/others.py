#!/usr/bin/env python3
"""Other coding-agent harnesses on the same tasks as Bydlak (R33).

Each harness runs one task in the same local checkout copy Bydlak would get,
with the same model and reasoning effort, behind its own metering proxy
(fresh token, the same per-run cap), under the same wall-time limit and in
an allowlisted environment with a fresh HOME: no provider key, config or
cache of the caller's reaches it. The real key stays in the proxy.

Harnesses (installed under ``.cache/tools``, see AGENT.md):

- ``mini-swe-agent``: the minimal bash-only agent loop, ``mini`` with its
  local-environment config, yolo mode, no exit confirmation, no cost limit
  of its own (the proxy caps spend).
- ``opencode``: ``opencode run --auto --format json`` with an
  OpenAI-compatible provider pointed at the proxy.
- ``aider``: ``aider --message`` (one request, edits applied, no commits)
  with the repository map; it does not run a tool loop.

The run record has the same shape as Bydlak's (``run.json``), with
``harness`` in place of ``bydlak`` and a trajectory summary of ``steps``
(model calls) and ``tool_calls`` where the harness's own log gives them.
"""

import json
import os
from pathlib import Path
import subprocess
import sys
import time

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(ROOT))
sys.path.insert(0, str(ROOT / "proxy"))
import bydlak_agent as agent  # noqa: E402
import common  # noqa: E402
import metering  # noqa: E402
import proxy as meter_proxy  # noqa: E402

TOOLS = ROOT / ".cache" / "tools"
HARNESSES = ("mini-swe-agent", "opencode", "aider")


def _version(cmd):
    try:
        p = subprocess.run(cmd, capture_output=True, text=True, timeout=60)
        lines = [ln for ln in (p.stdout + p.stderr).splitlines() if any(c.isdigit() for c in ln)]
        return lines[-1].strip() if lines else None
    except (OSError, subprocess.TimeoutExpired):
        return None


def mini_command(model, base_url, token, reasoning, instruction, traj):
    return [str(TOOLS / "mini-venv" / "bin" / "mini"), "-m", f"openai/{model}", "-t", instruction, "-y",
            "-o", str(traj), "-c", "mini.yaml", "-c", "agent.confirm_exit=false", "-c", "agent.cost_limit=0",
            "-c", f"model.model_kwargs.api_base={base_url}", "-c", f"model.model_kwargs.api_key={token}",
            "-c", f"model.model_kwargs.reasoning_effort={reasoning}", "-c", "model.cost_tracking=ignore_errors"]


def opencode_config(model, base_url, token, reasoning):
    return {"$schema": "https://opencode.ai/config.json", "autoupdate": False, "share": "disabled",
            "model": f"bench/{model}",
            "provider": {"bench": {"npm": "@ai-sdk/openai-compatible", "name": "bench",
                                   "options": {"baseURL": base_url, "apiKey": token},
                                   "models": {model: {"name": model, "options": {"reasoningEffort": reasoning}}}}},
            "permission": {"edit": "allow", "bash": "allow", "webfetch": "deny"}}


def opencode_command(instruction):
    return [str(TOOLS / "opencode" / "node_modules" / ".bin" / "opencode"), "run", "--auto", "--format", "json",
            instruction]


def aider_command(model, base_url, token, reasoning, instruction):
    return [str(TOOLS / "aider-venv" / "bin" / "aider"), "--model", f"openai/{model}",
            "--openai-api-base", base_url, "--openai-api-key", token, "--reasoning-effort", reasoning,
            "--message", instruction, "--yes-always", "--no-auto-commits", "--no-dirty-commits", "--no-gitignore",
            "--no-check-update", "--no-analytics", "--no-show-model-warnings", "--no-pretty", "--no-stream",
            "--no-show-release-notes", "--no-detect-urls", "--chat-history-file", "/dev/null",
            "--input-history-file", "/dev/null"]


def summarize_mini(traj):
    try:
        doc = json.loads(Path(traj).read_text())
    except (OSError, ValueError):
        return None
    msgs = doc.get("messages") or []
    steps = sum(1 for m in msgs if m.get("role") == "assistant")
    return {"steps": steps, "tool_calls": steps, "format": "mini-swe-agent",
            "exit_status": (doc.get("info") or {}).get("exit_status")}


def summarize_opencode(stdout):
    steps = calls = 0
    try:
        lines = Path(stdout).read_text(errors="replace").splitlines()
    except OSError:
        return None
    for ln in lines:
        try:
            e = json.loads(ln)
        except ValueError:
            continue
        if e.get("type") == "step_start":
            steps += 1
        elif e.get("type") in ("tool_use", "tool"):
            calls += 1
    return {"steps": steps, "tool_calls": calls, "format": "opencode-json"}


def run_task(harness, cfg, repo, instruction, out, base_url, token, task_id, repetition=0, home=None):
    out = Path(out)
    out.mkdir(parents=True, exist_ok=True)
    home = Path(home or out / "home")
    (home / "tmp").mkdir(parents=True, exist_ok=True)
    m = cfg["model"]
    model, reasoning = m["model"], m.get("reasoning") or "medium"
    api = agent.proxy_base_url(m["provider"], base_url)
    env = agent.child_env(home, {"MSWEA_COST_TRACKING": "ignore_errors", "MSWEA_SILENT_STARTUP": "1",
                                  "MSWEA_CONFIGURED": "true"})
    if harness == "mini-swe-agent":
        traj = out / "mini.traj.json"
        cmd = mini_command(model, api, token, reasoning, instruction, traj)
        version = _version([cmd[0], "--help"])
    elif harness == "opencode":
        conf = out / "opencode.json"
        conf.write_text(json.dumps(opencode_config(model, api, token, reasoning), indent=1))
        env["OPENCODE_CONFIG"] = str(conf)
        # One shared cache for the provider package opencode installs on first
        # use, so no run's wall time includes that download.
        env["XDG_CACHE_HOME"] = str(TOOLS / "opencode-cache")
        cmd = opencode_command(instruction)
        version = _version([cmd[0], "--version"])
    elif harness == "aider":
        cmd = aider_command(model, api, token, reasoning, instruction)
        version = _version([cmd[0], "--version"])
    else:
        raise agent.AdapterError(f"unknown harness {harness!r}")
    record = {"task_id": task_id, "arm": harness, "repetition": repetition,
              "config": {"harness": harness, "model": dict(m)},
              "harness": {"name": harness, "version": version}}
    code, timed_out, secs = agent._run(cmd, repo, env, int(m.get("wall_seconds", 1800)), out / "agent.stdout.txt",
                                       out / "agent.stderr.txt")
    record.update(wall_seconds=round(secs, 3), exit_code=code,
                  status="timeout" if timed_out else ("completed" if code == 0 else "agent_error"))
    if harness == "mini-swe-agent":
        record["trajectory"] = summarize_mini(out / "mini.traj.json")
    elif harness == "opencode":
        record["trajectory"] = summarize_opencode(out / "agent.stdout.txt")
    else:
        record["trajectory"] = None
    record["accepted"] = None
    return record


def run_with_proxy(harness, cfg, repo, instruction, out, task_id, upstream=None, upstream_key=None, prices=None,
                   repetition=0, home=None):
    out = Path(out)
    m = cfg["model"]
    prices = prices or metering.load_prices(ROOT / "proxy" / "prices.json")
    token = meter_proxy.read_or_make_token(out / "proxy" / "token")
    srv = meter_proxy.start(m["provider"], prices, m["spend_cap_usd"], out / "proxy", token, upstream=upstream,
                            upstream_key=upstream_key)
    try:
        record = run_task(harness, cfg, repo, instruction, out, srv.url, token, task_id, repetition, home)
    finally:
        srv.shutdown()
        srv.server_close()
    record["proxy"] = srv.run.totals()
    t = record.get("trajectory") or {}
    if not t.get("steps"):
        record["trajectory"] = dict(t, steps=record["proxy"]["requests"], steps_from="proxy requests")
    if record["proxy"]["refused"]["cap"]:
        record["status"] = "spend_cap"
    common.write_json(out / "run.json", record)
    return record
