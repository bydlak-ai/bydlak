#!/usr/bin/env python3
"""End-to-end dry run of the agent-in-loop pipeline with a fake provider (U16).

No model is called and no provider key is read. For each of the three arms
it makes a fresh git checkout of a small local task repo, starts a per-run
metering proxy in front of ``proxy/fake_provider.py`` (made-up prices from
``proxy/fixtures/prices-test.json``), runs the given Bydlak binary once in
the arm's fresh HOME, exports the trajectory, then runs the publish scan
over everything written and renders ``agent_report.py`` from the three
runs.

    dryrun.py --binary PATH --out DIR [--provider anthropic|openai]

The task is read-only ("where is the retry delay computed?"); its grader
accepts the run when the working tree is unchanged. Exit codes: 0 done (the
summary is printed as JSON), 1 the publish scan found a secret, 2 error.
"""

import argparse
import json
import os
from pathlib import Path
import subprocess
import sys

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(ROOT))
sys.path.insert(0, str(ROOT / "proxy"))
import agent_report  # noqa: E402
import bydlak_agent as agent  # noqa: E402
import fake_provider  # noqa: E402
import metering  # noqa: E402
import scan  # noqa: E402

TASK_ID = "local/retry-delay"
INSTRUCTION = "Where is the retry delay computed? Answer with the file and function; do not edit anything."
FILES = {
    "retry.py": 'import time\n\n\ndef backoff(attempt, base=0.5):\n    """Delay before the next retry: doubles per attempt."""\n'
                "    return base * (2 ** attempt)\n\n\ndef retry(fn, attempts=3):\n    for i in range(attempts):\n"
                "        try:\n            return fn()\n        except Exception:\n            time.sleep(backoff(i))\n"
                "    return fn()\n",
    "client.py": "from retry import retry\n\n\ndef fetch(session, url):\n    return retry(lambda: session.get(url))\n",
    "README.md": "# toy\n\nA client with retries.\n",
}
GRADER = "git diff --quiet && test -z \"$(git status --porcelain --untracked-files=no)\""
KEY_ENVS = ("ANTHROPIC_API_KEY", "OPENAI_API_KEY", "OPENROUTER_API_KEY", "GOOGLE_API_KEY", "GEMINI_API_KEY",
            "BYDLAK_ANTHROPIC_API_KEY", "BYDLAK_OPENAI_API_KEY", "BYDLAK_GOOGLE_API_KEY",
            "BYDLAK_OPENROUTER_API_KEY")


def git(*args, cwd):
    subprocess.run(["git", "-c", "user.email=dryrun@example.invalid", "-c", "user.name=dryrun", *args], cwd=cwd,
                   check=True, capture_output=True)


def make_template(path):
    path.mkdir(parents=True)
    for name, text in FILES.items():
        (path / name).write_text(text)
    git("init", "-q", cwd=path)
    git("add", ".", cwd=path)
    git("commit", "-qm", "toy repo", cwd=path)
    return path


def main():
    parser = argparse.ArgumentParser(description="Dry run of the three arms against a fake provider.")
    parser.add_argument("--binary", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--provider", choices=("anthropic", "openai"), default="anthropic")
    args = parser.parse_args()
    for k in KEY_ENVS:  # belt and braces: the child env is allowlisted anyway
        os.environ.pop(k, None)
    out = args.out.resolve()
    if out.exists() and any(out.iterdir()):
        print(json.dumps({"error": f"{out} is not empty"}), file=sys.stderr)
        return 2
    cfg = agent.load_arms()
    cfg["model"]["provider"] = args.provider
    prices = metering.load_prices(ROOT / "proxy" / "fixtures" / "prices-test.json")
    info = agent.resolve_binary(str(args.binary), None)[1]
    template = make_template(out / "template")
    srv, url = fake_provider.serve()
    summary = {"provider": args.provider, "binary": info, "runs": {}}
    try:
        for arm in cfg["arms"]:
            checkout = out / "checkouts" / arm
            checkout.parent.mkdir(parents=True, exist_ok=True)
            git("clone", "-q", str(template), str(checkout), cwd=out)
            rec = agent.run_with_proxy(cfg, arm, info, checkout, INSTRUCTION, out / "runs" / arm / "retry-delay" / "r0",
                                       TASK_ID, upstream=url, upstream_key=None, prices=prices, model="fake-model",
                                       grade_cmd=GRADER)
            t = rec.get("trajectory") or {}
            summary["runs"][arm] = {
                "status": rec["status"], "accepted": rec["accepted"], "index_ready": rec.get("index_ready"),
                "index_seconds": rec.get("index_seconds"), "wall_seconds": rec["wall_seconds"],
                "tool_calls": t.get("tool_calls"), "by_tool": t.get("by_tool"),
                "search_code_share": t.get("search_code_share"), "assist_attachments": t.get("assist_attachments"),
                "tool_errors": t.get("tool_errors"), "proxy_requests": rec["proxy"]["requests"],
                "proxy_usage": rec["proxy"]["usage"], "proxy_spent_usd": rec["proxy"]["spent_usd"],
                "proxy_refused": rec["proxy"]["refused"]}
        summary["fake_provider_requests"] = len(srv.requests)
    finally:
        srv.shutdown()
        srv.server_close()
    hits = scan.scan([out / "runs"], environ={})
    summary["publish_scan_hits"] = hits
    runs = agent_report.load_runs([out / "runs"])
    data, md = agent_report.render(runs, out / "report", runs_roots=[out / "runs"],
                                   title="Agent-in-loop dry run (fake provider)",
                                   meta={"provider": f"{args.provider} (fake, scripted)", "model": "fake-model",
                                         "prices": "made-up test prices", "bydlak": info["binary"],
                                         "bydlak_sha256": info["sha256"]})
    (out / "report").mkdir(parents=True, exist_ok=True)
    agent_report.report.write(out / "report", data, md)
    summary["report"] = str(out / "report" / "report.md")
    (out / "summary.json").write_text(json.dumps(summary, indent=1) + "\n")
    print(json.dumps(summary, indent=1))
    return 1 if hits else 0


if __name__ == "__main__":
    raise SystemExit(main())
