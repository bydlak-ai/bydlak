#!/usr/bin/env python3
"""Agent-in-loop selftest: trajectory counts on a recorded ``bydlak export``,
the paired statistics on small known tables, and the report renderer.

``fixtures/agent/export-tools-assist.jsonl`` is a real export from the
tagged binary driven by ``proxy/fake_provider.py`` (tools-assist arm, warm
index), with the system prompt and tool descriptions trimmed and the
checkout path replaced by /work/repo.
"""

import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import agent_report  # noqa: E402
import report  # noqa: E402
import trajectory  # noqa: E402

FIXTURE = HERE / "fixtures" / "agent" / "export-tools-assist.jsonl"


def ev(seq, turn, kind, payload):
    return {"session_id": "s", "seq": seq, "turn_id": turn, "kind": kind, "version": 1, "payload": payload}


def call(name, i):
    return {"ID": f"c{i}", "Name": name, "Args": {}}


# Two user turns: turn 1 greps twice (one attachment) and reads; turn 2 calls
# search_code and outline, then answers.
MULTI = [
    ev(0, 1, "user_message", {"Message": {"Role": "user", "Content": "q1"}}),
    ev(1, 1, "assistant_message", {"Message": {"Content": "", "ToolCalls": [call("grep", 1), call("grep", 2)]}}),
    ev(2, 1, "tool_result", {"Result": {"CallID": "c1", "Content": "x", "Details": {
        "codeintel_assist": {"tool": "grep", "query": "a b", "hits": ["a.go:1-5"], "tokens": 90}}}}),
    ev(3, 1, "tool_result", {"Result": {"CallID": "c2", "Content": "y", "IsError": True}}),
    ev(4, 1, "assistant_message", {"Message": {"Content": "", "ToolCalls": [call("read", 3)]}}),
    ev(5, 1, "tool_result", {"Result": {"CallID": "c3", "Content": "z", "Details": {"truncated": True}}}),
    ev(6, 1, "assistant_message", {"Message": {"Content": "first"}}),
    ev(7, 2, "user_message", {"Message": {"Role": "user", "Content": "q2"}}),
    ev(8, 2, "assistant_message", {"Message": {"Content": "", "ToolCalls": [call("search_code", 4),
                                                                              call("outline", 5)]}}),
    ev(9, 2, "usage", {"Usage": {"PromptTokens": 100, "CompletionTokens": 7, "CachedPromptTokens": 40}}),
    ev(10, 2, "assistant_message", {"Message": {"Content": "second"}}),
    ev(11, 2, "turn_state", {"State": "complete", "Reason": "answered"}),
]


class TrajectorySelfTest(unittest.TestCase):
    def test_recorded_export(self):
        s = trajectory.summarize(FIXTURE)
        self.assertEqual(s["format"], "bydlak-export")
        self.assertEqual(s["by_tool"], {"grep": 1, "search_code": 1})
        self.assertEqual((s["tool_calls"], s["steps"]), (2, 3))
        self.assertEqual(s["search_code_share"], 0.5)
        self.assertEqual((s["assist_attachments"], s["assist_tokens"]), (1, 135))
        self.assertEqual(s["assists"][0]["tool"], "grep")
        self.assertEqual(s["assists"][0]["hits"], ["retry.py:1-14"])
        self.assertEqual(s["turns"]["1"]["tool_calls"], 2)
        self.assertEqual(s["final"], {"state": "complete", "reason": "answered"})
        self.assertGreater(s["harness_usage"]["prompt_tokens"], 0)

    def test_per_turn_counts(self):
        s = trajectory.summarize_export(MULTI)
        self.assertEqual(s["tool_calls"], 5)
        self.assertEqual(s["search_code_share"], 1 / 5)
        self.assertEqual(s["search_tools_share"], 2 / 5)
        self.assertEqual(s["tool_errors"], 1)
        t1, t2 = s["turns"]["1"], s["turns"]["2"]
        self.assertEqual((t1["tool_calls"], t1["by_tool"], t1["assist_attachments"], t1["search_code_share"]),
                         (3, {"grep": 2, "read": 1}, 1, 0.0))
        self.assertEqual((t2["tool_calls"], t2["search_code"], t2["assist_attachments"], t2["steps"]), (2, 1, 0, 2))
        self.assertEqual(s["harness_usage"], {"prompt_tokens": 100, "completion_tokens": 7, "cached_prompt_tokens": 40})
        self.assertEqual(s["answer"], "second")
        none = trajectory.summarize_export(MULTI[:1])
        self.assertIsNone(none["search_code_share"])

    def test_atif_round_trip_keeps_counts(self):
        doc = trajectory.to_atif(MULTI, "v9")
        self.assertEqual(doc["agent"]["name"], "bydlak")
        s = trajectory.summarize_atif(doc)
        self.assertEqual((s["tool_calls"], s["search_code"], s["assist_attachments"], s["assist_tokens"]), (5, 1, 1, 90))
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "t.json"
            p.write_text(json.dumps(doc, indent=1))
            self.assertEqual(trajectory.summarize(p)["format"], "atif")

    def test_bad_input_and_cli(self):
        with tempfile.TemporaryDirectory() as d:
            bad = Path(d) / "bad.jsonl"
            bad.write_text('{"x": 1}\n{"y": 2}\n')
            with self.assertRaises(trajectory.TrajectoryError):
                trajectory.summarize(bad)
            proc = subprocess.run([sys.executable, str(HERE / "trajectory.py"), "summarize", str(FIXTURE)],
                                  capture_output=True, text=True)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(json.loads(proc.stdout)[str(FIXTURE)]["assist_attachments"], 1)
            proc = subprocess.run([sys.executable, str(HERE / "trajectory.py"), "summarize", str(bad)],
                                  capture_output=True, text=True)
            self.assertEqual(proc.returncode, 2)


class StatisticsSelfTest(unittest.TestCase):
    def test_mcnemar_exact(self):
        # 1 task solved only by the reference, 8 only by the arm: p = 2 * (C(9,0) + C(9,1)) / 2^9.
        a = [1] * 1 + [0] * 8 + [1] * 5 + [0] * 6
        b = [0] * 1 + [1] * 8 + [1] * 5 + [0] * 6
        m = agent_report.mcnemar(a, b)
        self.assertEqual((m["n"], m["a_only"], m["b_only"]), (20, 1, 8))
        self.assertAlmostEqual(m["p"], 20 / 512)
        self.assertEqual(agent_report.mcnemar([1, 0], [1, 0])["p"], 1.0)
        self.assertEqual(agent_report.mcnemar([1, 1, 1, 0, 0, 0], [0, 0, 0, 1, 1, 1])["p"], 1.0)  # 2 * 42/64 capped
        self.assertAlmostEqual(agent_report.mcnemar([0] * 6, [1] * 6)["p"], 2 / 64)

    def test_paired_bootstrap(self):
        d = report.paired([2.0, 4.0, 6.0], [1.0, 1.0, 1.0])
        self.assertAlmostEqual(d["mean"], 3.0)
        self.assertTrue(1.0 <= d["lo"] <= d["mean"] <= d["hi"] <= 5.0)
        self.assertEqual(report.paired([2.0] * 4, [1.5] * 4), {"n": 4, "mean": 0.5, "lo": 0.5, "hi": 0.5})
        self.assertEqual(d, report.paired([2.0, 4.0, 6.0], [1.0, 1.0, 1.0]))  # seeded, reproducible

    def test_cost_per_accepted(self):
        r = agent_report.ratio_bootstrap([1.0, 1.0, 1.0, 1.0], [1, 0, 1, 0])
        self.assertAlmostEqual(r["mean"], 2.0)
        self.assertTrue(r["lo"] <= 2.0 <= r["hi"])
        self.assertIsNone(agent_report.ratio_bootstrap([1.0], [0])["mean"])


def run_record(task, arm, cost, solved, calls, search, assists, rep=0):
    return {"task_id": task, "arm": arm, "repetition": rep, "status": "completed", "accepted": solved,
            "wall_seconds": 10.0 + cost, "trajectory_path": "trajectory.jsonl",
            "config": {"code_intel": {"enabled": arm != "engine-off", "auto_assist": arm == "tools-assist"}},
            "proxy": {"spent_usd": cost, "requests": calls, "usage": {"input_tokens": int(cost * 1000),
                      "cache_read_tokens": 100, "cache_write_tokens": 0, "output_tokens": 50, "reasoning_tokens": 0}},
            "trajectory": {"tool_calls": calls, "steps": calls + 1, "search_code_share": (search / calls) if calls else None,
                           "assist_attachments": assists}}


def write_runs(root):
    rows = []
    for i in range(6):
        t = f"swe/task-{i}"
        rows += [run_record(t, "engine-off", 1.0 + i / 10, i % 2 == 0, 10, 0, 0),
                 run_record(t, "tools-only", 0.8 + i / 10, i % 3 != 2, 8, 2, 0),
                 run_record(t, "tools-assist", 0.7 + i / 10, True, 7, 2, 1)]
    rows.append(run_record("swe/task-0", "tools-assist", 0.9, False, 9, 3, 2, rep=1))
    for r in rows:
        d = root / r["arm"] / r["task_id"].replace("/", "_") / f"r{r['repetition']}"
        d.mkdir(parents=True)
        (d / "run.json").write_text(json.dumps(r))
        (d / "trajectory.jsonl").write_text("")
    return rows


class ReportSelfTest(unittest.TestCase):
    def test_per_arm_tables_intervals_links_no_verdicts(self):
        with tempfile.TemporaryDirectory() as d:
            root, out = Path(d) / "runs", Path(d) / "report"
            write_runs(root)
            runs = agent_report.load_runs([root])
            data, md = agent_report.render(runs, out, runs_roots=[root], meta={"model": "fake-model"})
            self.assertIsNone(report.VERDICT.search(md), report.VERDICT.search(md))
            self.assertIn("## All tasks", md)
            row = re.search(r"^\| tools-assist \| 6 \| 7 \| 6 \| (\S+) \[(\S+), (\S+)\] \|", md, re.M)
            self.assertIsNotNone(row, md)
            # task-0 is averaged over two repetitions (accepted once): solve rate (5 + 0.5) / 6.
            self.assertAlmostEqual(float(row.group(1)), 5.5 / 6, places=3)
            self.assertRegex(md, r"\| engine-off \| 6 \| 6 \| 6 \| 0\.500 \[\d\.\d{3}, \d\.\d{3}\] \|")
            self.assertIn("### Paired differences against engine-off", md)
            self.assertRegex(md, r"\| tools-only \| 6 \| -0\.2000 \[-0\.2000, -0\.2000\] \|")
            diff = data["sections"]["all"]["differences"]["tools-assist"]
            # Rounded per-task outcomes: engine-off solves 0, 2, 4; tools-assist all but task-0 (0.5 rounds to 0).
            self.assertEqual((diff["mcnemar"]["a_only"], diff["mcnemar"]["b_only"]), (1, 3))
            self.assertIn("[trajectory](../runs/tools-assist/swe_task-0/r1/trajectory.jsonl)", md)
            linked = agent_report.render(runs, out, link_base="https://example.invalid/assets",
                                         runs_roots=[root])[1]
            self.assertIn("(https://example.invalid/assets/engine-off/swe_task-3/r0/trajectory.jsonl)", linked)
            self.assertIn("## Arm configurations", md)

    def test_split_sections_and_guard(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d) / "runs"
            write_runs(root)
            runs = agent_report.load_runs([root])
            split = {"name": "agent-test", "sha256": "x", "dev": [f"swe/task-{i}" for i in range(4)],
                     "heldout": ["swe/task-4", "swe/task-5"]}
            data, md = agent_report.render(runs, d, split=split)
            self.assertIn("## Dev split", md)
            self.assertIn("## Held-out split", md)
            self.assertEqual(data["sections"]["heldout"]["arms"]["engine-off"]["tasks"], 2)
            with self.assertRaises(agent_report.common.EvalError):
                agent_report.render(runs, d, split=dict(split, heldout=["swe/task-4"]))
            with self.assertRaises(agent_report.common.EvalError):
                agent_report.render(runs, d, title="Which arm is better")
            # Verdict-like words in task ids are data, not wording.
            odd = [dict(r, task_id=r["task_id"].replace("task", "fix-failing")) for r in runs]
            agent_report.render(odd, d)

    def test_cli(self):
        with tempfile.TemporaryDirectory() as d:
            root, out = Path(d) / "runs", Path(d) / "out"
            write_runs(root)
            proc = subprocess.run([sys.executable, str(HERE / "agent_report.py"), "--runs", str(root),
                                   "--out-dir", str(out)], capture_output=True, text=True)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertTrue((out / "report.md").is_file())
            self.assertEqual(json.loads((out / "report.json").read_text())["kind"], "agent-in-loop")
            proc = subprocess.run([sys.executable, str(HERE / "agent_report.py"), "--runs", str(Path(d) / "none"),
                                   "--out-dir", str(out)], capture_output=True, text=True)
            self.assertEqual(proc.returncode, 2)


if __name__ == "__main__":
    unittest.main()
