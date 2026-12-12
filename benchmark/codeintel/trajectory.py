#!/usr/bin/env python3
"""Tool-usage counts from exported Bydlak trajectories (R29, KTD23).

Input is ``bydlak export <session>`` JSONL (one event per line: ``seq``,
``turn_id``, ``kind``, ``payload``; ``.gz`` accepted) or an ATIF trajectory
(Harbor's Agent Trajectory Interchange Format, JSON with ``steps``). Nothing
is counted inside the product: everything here is derived from the export.

From an export it reads:

- ``assistant_message`` events: one model call each (a *step*); their
  ``ToolCalls`` are the tool calls, counted per tool and per turn;
- ``tool_result`` events: errors, and the automatic-help marker
  ``Details["codeintel_assist"]`` (``{"tool", "query", "hits", "tokens"}``,
  internal/codeintel/assist.go) that records one attachment;
- ``usage`` events: the harness's own token counts, kept for cross-checking
  the proxy's (the proxy is the metered source, KTD24);
- ``turn_state``: how the run ended.

``search_code_share`` is search_code calls over all tool calls;
``search_tools_share`` counts every engine tool (search_code, outline,
find_symbol). Both are None when no tool was called.

    trajectory.py summarize FILE [FILE ...]     # JSON summary per file
    trajectory.py atif EXPORT.jsonl --out F     # convert an export to ATIF

Exit codes: 0 done, 2 bad input.
"""

import argparse
import gzip
import json
from pathlib import Path
import sys

SEARCH_TOOLS = ("search_code", "outline", "find_symbol")
ASSIST_KEY = "codeintel_assist"
ATIF_VERSION = "ATIF-v1.4"


class TrajectoryError(Exception):
    pass


def read_text(path):
    path = Path(path)
    data = path.read_bytes()
    if path.suffix == ".gz":
        data = gzip.decompress(data)
    return data.decode("utf-8")


def load(path):
    """``("export", [event])`` or ``("atif", doc)``."""
    text = read_text(path).strip()
    if not text:
        raise TrajectoryError(f"{path}: empty trajectory")
    try:
        doc = json.loads(text)
    except ValueError:
        doc = None  # several lines: an export
    if isinstance(doc, dict) and "steps" in doc:
        return "atif", doc
    try:
        events = [json.loads(line) for line in text.splitlines() if line.strip()]
    except ValueError as exc:
        raise TrajectoryError(f"{path}: not JSONL: {exc}") from None
    for e in events:
        if not isinstance(e, dict) or "kind" not in e or "payload" not in e:
            raise TrajectoryError(f"{path}: not a bydlak export (event without kind/payload)")
    return "export", events


def _new_counts():
    return {"tool_calls": 0, "by_tool": {}, "search_code": 0, "search_tools": 0, "assist_attachments": 0,
            "assist_tokens": 0, "steps": 0}


def _count_call(c, name):
    c["tool_calls"] += 1
    c["by_tool"][name] = c["by_tool"].get(name, 0) + 1
    if name == "search_code":
        c["search_code"] += 1
    if name in SEARCH_TOOLS:
        c["search_tools"] += 1


def _count_assist(c, marker):
    c["assist_attachments"] += 1
    c["assist_tokens"] += int(marker.get("tokens") or 0)


def _shares(c):
    n = c["tool_calls"]
    c["search_code_share"] = c["search_code"] / n if n else None
    c["search_tools_share"] = c["search_tools"] / n if n else None
    return c


def summarize_export(events):
    events = sorted(events, key=lambda e: (e.get("session_id", ""), e.get("seq", 0)))
    total = _new_counts()
    turns = {}
    assists, errors, sessions = [], 0, []
    usage = {"prompt_tokens": 0, "completion_tokens": 0, "cached_prompt_tokens": 0}
    final, answer = None, None
    for e in events:
        sid = e.get("session_id")
        if sid not in sessions:
            sessions.append(sid)
        p = e["payload"] or {}
        turn = turns.setdefault(str(e.get("turn_id", 0)), _new_counts())
        kind = e["kind"]
        if kind == "assistant_message":
            msg = p.get("Message") or {}
            for c in (total, turn):
                c["steps"] += 1
            for call in msg.get("ToolCalls") or []:
                for c in (total, turn):
                    _count_call(c, call.get("Name", ""))
            if msg.get("Content"):
                answer = msg["Content"]
        elif kind == "tool_result":
            res = p.get("Result") or {}
            if res.get("IsError"):
                errors += 1
            details = res.get("Details")
            if isinstance(details, dict) and isinstance(details.get(ASSIST_KEY), dict):
                marker = details[ASSIST_KEY]
                for c in (total, turn):
                    _count_assist(c, marker)
                assists.append({"turn_id": e.get("turn_id"), "call_id": res.get("CallID"), **marker})
        elif kind == "usage":
            u = p.get("Usage") or {}
            usage["prompt_tokens"] += int(u.get("PromptTokens") or 0)
            usage["completion_tokens"] += int(u.get("CompletionTokens") or 0)
            usage["cached_prompt_tokens"] += int(u.get("CachedPromptTokens") or 0)
        elif kind == "turn_state":
            final = {"state": p.get("State"), "reason": p.get("Reason")}
    out = _shares(total)
    out.update(format="bydlak-export", sessions=sessions, turns={k: _shares(v) for k, v in turns.items()},
               tool_errors=errors, assists=assists, harness_usage=usage, final=final, answer=answer)
    return out


def summarize_atif(doc):
    total = _new_counts()
    assists = []
    for step in doc.get("steps", []):
        if step.get("source") == "agent":
            total["steps"] += 1
        for call in step.get("tool_calls") or []:
            _count_call(total, call.get("function_name", ""))
        for r in (step.get("observation") or {}).get("results") or []:
            marker = (r.get("extra") or {}).get(ASSIST_KEY)
            if isinstance(marker, dict):
                _count_assist(total, marker)
                assists.append({"call_id": r.get("source_call_id"), **marker})
    out = _shares(total)
    out.update(format="atif", sessions=[doc.get("session_id")], turns={}, tool_errors=None, assists=assists,
               harness_usage=None, final=None, answer=None)
    return out


def summarize(path):
    fmt, data = load(path)
    return summarize_export(data) if fmt == "export" else summarize_atif(data)


def to_atif(events, agent_version=None):
    """An ATIF document for an export: one step per user message, model call
    and tool result batch. The assist marker rides in each observation
    result's ``extra`` so ATIF consumers can still count it."""
    events = sorted(events, key=lambda e: e.get("seq", 0))
    steps, model, pending = [], None, None
    sid = events[0].get("session_id") if events else None
    for e in events:
        p = e["payload"] or {}
        if e["kind"] == "config":
            model = p.get("Model") or model
        elif e["kind"] == "user_message":
            steps.append({"step_id": len(steps) + 1, "timestamp": e.get("created_at"), "source": "user",
                          "message": (p.get("Message") or {}).get("Content", "")})
        elif e["kind"] == "assistant_message":
            msg = p.get("Message") or {}
            step = {"step_id": len(steps) + 1, "timestamp": e.get("created_at"), "source": "agent",
                    "message": msg.get("Content", ""), "model_name": model}
            if msg.get("Reasoning"):
                step["reasoning_content"] = msg["Reasoning"]
            calls = msg.get("ToolCalls") or []
            if calls:
                step["tool_calls"] = [{"tool_call_id": c.get("ID"), "function_name": c.get("Name"),
                                       "arguments": c.get("Args") or {}} for c in calls]
                step["observation"] = {"results": []}
            steps.append(step)
            pending = step if calls else None
        elif e["kind"] == "usage" and steps and steps[-1]["source"] == "agent":
            u = p.get("Usage") or {}
            steps[-1]["metrics"] = {"prompt_tokens": u.get("PromptTokens"), "completion_tokens": u.get("CompletionTokens"),
                                    "cached_tokens": u.get("CachedPromptTokens")}
        elif e["kind"] == "tool_result" and pending is not None:
            res = p.get("Result") or {}
            r = {"source_call_id": res.get("CallID"), "content": res.get("Content", "")}
            details = res.get("Details")
            if isinstance(details, dict) and ASSIST_KEY in details:
                r["extra"] = {ASSIST_KEY: details[ASSIST_KEY]}
            pending["observation"]["results"].append(r)
    return {"schema_version": ATIF_VERSION, "session_id": sid,
            "agent": {"name": "bydlak", "version": agent_version or "unknown", "model_name": model},
            "steps": steps}


def main():
    parser = argparse.ArgumentParser(description="Tool-usage counts from Bydlak trajectories.")
    subs = parser.add_subparsers(dest="command", required=True)
    s = subs.add_parser("summarize")
    s.add_argument("files", nargs="+", type=Path)
    a = subs.add_parser("atif")
    a.add_argument("file", type=Path)
    a.add_argument("--out", type=Path, required=True)
    a.add_argument("--agent-version")
    args = parser.parse_args()
    try:
        if args.command == "summarize":
            out = {str(f): summarize(f) for f in args.files}
            print(json.dumps(out, indent=1, sort_keys=True))
            return 0
        fmt, data = load(args.file)
        if fmt != "export":
            raise TrajectoryError(f"{args.file} is already ATIF")
        args.out.write_text(json.dumps(to_atif(data, args.agent_version), indent=1) + "\n", encoding="utf-8")
        print(json.dumps({"atif": str(args.out)}))
        return 0
    except (TrajectoryError, OSError, ValueError, KeyError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
