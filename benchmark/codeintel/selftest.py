#!/usr/bin/env python3
"""Scorer and report selftest: hand-built rankings with known answers."""

import json
import math
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import report  # noqa: E402
import run  # noqa: E402
import score  # noqa: E402


def hit(path, start=1, end=10, size=400):
    return {"path": path, "start_line": start, "end_line": end, "bytes": size}


TASK = {"id": "t1", "dataset": "ds", "repo": "r", "corpus": "c", "query": "q", "slices": ["config"],
        "relevant": [{"path": "a.go", "start_line": 20, "end_line": 30}, {"path": "b.go"}],
        "secondary": [{"path": "c.go", "start_line": 5, "end_line": 5}]}
# Rank 1 b.go (covers b.go), 2 a.go lines 1-10 (misses a.go 20-30), 3 x.go,
# 4 a.go 25-40 (covers a.go), 5 c.go 1-4 (misses), 6 c.go 5-9 (covers c.go).
RANKED = [hit("b.go"), hit("a.go"), hit("x.go"), hit("a.go", 25, 40), hit("c.go", 1, 4), hit("c.go", 5, 9)]


def dcg(ranks):
    return sum(1 / math.log2(r + 1) for r in ranks)


class ScorerSelfTest(unittest.TestCase):
    def test_known_answers(self):
        row = score.score_task(TASK, {"id": "t1", "hits": RANKED, "abstained": False, "latency_ms": 2.0})
        # Files in order: b.go, a.go, x.go, c.go -> relevant at ranks 1, 2, 4 of 3 relevant files.
        self.assertAlmostEqual(row["ndcg@10"], dcg([1, 2, 4]) / dcg([1, 2, 3]))
        self.assertAlmostEqual(row["recall@1"], 1 / 3)
        self.assertAlmostEqual(row["recall@5"], 2 / 3)
        self.assertAlmostEqual(row["recall@10"], 1.0)
        self.assertAlmostEqual(row["recall@20"], 1.0)
        self.assertAlmostEqual(row["file_recall@10"], 1.0)
        # 400 bytes = 100 tokens per hit: everything fits in 2k tokens.
        self.assertAlmostEqual(row["budget_recall@2k"], 1.0)
        self.assertTrue(row["answerable"])
        self.assertFalse(row["abstained"])

    def test_budget_packing(self):
        big = [hit("b.go", 1, 100, 6000), hit("a.go", 1, 100, 4000), hit("c.go", 1, 100, 40000)]
        row = score.score_task(TASK, {"id": "t1", "hits": big})
        # 2k tokens = 8000 bytes: b.go whole, then a.go cut to 50 lines (1-50) covers a.go 20-30.
        self.assertAlmostEqual(row["budget_recall@2k"], 2 / 3)
        # 4k = 16000: b.go, a.go, then c.go cut to 15 lines covers c.go line 5.
        self.assertAlmostEqual(row["budget_recall@4k"], 1.0)
        tight = [hit("a.go", 1, 100, 40000), hit("b.go", 1, 10, 10)]
        row = score.score_task(TASK, {"id": "t1", "hits": tight})
        # a.go cut to lines 1-20 at 2k: line 20 intersects 20-30; packing stops, b.go never read.
        self.assertAlmostEqual(row["budget_recall@2k"], 1 / 3)
        self.assertEqual(score.pack([hit("a.go", 1, 3, 100000)], 2000), [])

    def test_unanswerable_missing_and_candidates(self):
        una = dict(TASK, id="t2", relevant=[], secondary=[])
        row = score.score_task(una, {"id": "t2", "hits": [], "abstained": True})
        self.assertEqual((row["answerable"], row["abstained"]), (False, True))
        self.assertNotIn("ndcg@10", row)
        row = score.score_task(TASK, None)
        self.assertTrue(row["missing"])
        self.assertEqual((row["ndcg@10"], row["recall@10"]), (0.0, 0.0))
        cand = dict(TASK, candidates=["x.go", "c.go"])
        row = score.score_task(cand, {"id": "t1", "hits": RANKED})
        self.assertAlmostEqual(row["recall@10"], 1 / 3)

    def test_path_matching(self):
        self.assertTrue(score.path_matches("./src/a.go", "src/a.go"))
        self.assertTrue(score.path_matches("repo/src/a.go", "src/a.go"))
        self.assertFalse(score.path_matches("src/aa.go", "a.go"))

    def test_cli(self):
        with tempfile.TemporaryDirectory() as d:
            tasks, ranked, out = Path(d) / "t.jsonl", Path(d) / "r.json", Path(d) / "s.json"
            tasks.write_text(json.dumps(TASK) + "\n")
            ranked.write_text(json.dumps({"system": "s", "results": [{"id": "t1", "hits": RANKED}]}))
            proc = subprocess.run([sys.executable, str(HERE / "score.py"), "--tasks", tasks, "--ranked", ranked,
                                   "--out", out], capture_output=True, text=True)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertAlmostEqual(json.loads(out.read_text())["tasks"][0]["recall@5"], 2 / 3)
            ranked.write_text("not json")
            proc = subprocess.run([sys.executable, str(HERE / "score.py"), "--tasks", tasks, "--ranked", ranked],
                                  capture_output=True, text=True)
            self.assertEqual(proc.returncode, 2)

    def test_system_specs(self):
        self.assertEqual(run.parse_system("engine"), ("engine:bm25:750", {"lexical": "bm25", "chunk_bytes": 750}))
        self.assertEqual(run.parse_system("engine:shimmer:500")[1], {"lexical": "shimmer", "chunk_bytes": 500})
        for bad in ("engine:tfidf", "engine:bm25:0", "grep"):
            with self.assertRaises(run.common.EvalError):
                run.parse_system(bad)


def scores_for(system, values):
    tasks = []
    for i, v in enumerate(values):
        row = {"id": f"t{i}", "dataset": "ds", "slices": ["bydlak"] if i % 2 else [], "answerable": True,
               "abstained": False, "missing": False, "latency_ms": 1.0 + i}
        row.update({m: v for m in score.METRICS})
        tasks.append(row)
    tasks.append({"id": "u", "dataset": "ds", "slices": [], "answerable": False, "abstained": True,
                  "missing": False, "latency_ms": 1.0})
    return {"system": system, "config": {"k": 1}, "metrics": score.METRICS, "tasks": tasks}


class ReportSelfTest(unittest.TestCase):
    def test_bootstrap(self):
        ci = report.bootstrap([0.0, 1.0] * 50)
        self.assertAlmostEqual(ci["mean"], 0.5)
        self.assertLess(ci["lo"], 0.5)
        self.assertGreater(ci["hi"], 0.5)
        self.assertEqual(report.bootstrap([0.7] * 10), {"n": 10, "mean": 0.7, "lo": 0.7, "hi": 0.7})
        self.assertEqual(report.bootstrap([0.1, 0.9, 0.4]), report.bootstrap([0.1, 0.9, 0.4]))
        d = report.paired([1.0, 1.0, 1.0], [0.5, 0.5, 0.5])
        self.assertEqual((d["mean"], d["lo"], d["hi"]), (0.5, 0.5, 0.5))

    def test_retrieval_report_renders_intervals_without_verdicts(self):
        a = scores_for("engine:bm25:750", [0.2, 0.4, 0.6, 0.8, 1.0, 0.0])
        b = scores_for("ripgrep-literal", [0.0, 0.1, 0.2, 0.3, 0.4, 0.0])
        data, md = report.retrieval([a, b], "engine:bm25:750", meta={"part": "dev"})
        self.assertRegex(md, r"\| engine:bm25:750 \| 7 \| 0\.500 \[0\.\d{3}, 0\.\d{3}\]")
        self.assertIn("## slice:bydlak", md)
        self.assertIn("Abstention on unanswerable tasks: engine:bm25:750 1.000 [1.000, 1.000]", md)
        self.assertIn("| ripgrep-literal | 6 | -0.333 [", md)
        self.assertIsNone(report.VERDICT.search(md), report.VERDICT.search(md))
        diff = data["differences"]["ripgrep-literal"]["ndcg@10"]
        self.assertLess(diff["lo"], diff["mean"])
        self.assertLess(diff["mean"], diff["hi"])
        with self.assertRaises(report.common.EvalError):
            report.retrieval([a, b], "colgrep")

    def test_perf_report(self):
        phase = {"index_ms": 1234.5, "files": 10, "chunks": 99, "max_rss_bytes": 104857600, "model_load_ms": 50.0,
                 "embedded": 0}
        warm = dict(phase, rescan_unchanged_ms=12.0, reread_file_ms_p50=1.5, query_p50_ms=0.8, query_p95_ms=2.25,
                    query_samples=50)
        runs = [{"corpus": "/x", "label": "bydlak@abc", "config": {"lexical": "bm25", "chunk_bytes": 750},
                 "cold": dict(phase, embedded=99), "warm": warm,
                 "binaries": {"bydlak-engine": {"path": "/b", "bytes": 52428800}}}]
        _, md = report.perf(runs)
        self.assertIn("| bydlak@abc | bm25/750 | 10 | 99 | 1234 | 100.0 MiB | 1234 | 100.0 MiB | 12 | 1.5 | 0.80 | 2.25 | 50 |", md)
        self.assertIn("| bydlak-engine | 52428800 | 50.0 MiB |", md)
        self.assertIsNone(report.VERDICT.search(md))

    def test_verdict_pattern(self):
        for word in ("PASS", "failed", "better", "Worse", "significantly", "recommended", "outperforms", "wins"):
            self.assertIsNotNone(report.VERDICT.search(f"engine {word} here"), word)
        self.assertIsNone(report.VERDICT.search("passage bypass compass failover"))


if __name__ == "__main__":
    unittest.main()
