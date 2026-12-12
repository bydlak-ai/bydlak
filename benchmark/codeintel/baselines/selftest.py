#!/usr/bin/env python3
"""Baseline-runner selftest: parse each baseline's output from recorded samples.

The samples in fixtures/ were recorded on the engine's parity corpus
(engine/crates/engine/tests/parity/corpus): ``rg --count`` (ripgrep 15),
``colgrep --json`` (ColGREP 1.8.5, paths rewritten to /CORPUS, code
trimmed) and ``semble_runner.py`` (Semble 0.9.1, top 3).
"""

import json
from pathlib import Path
import sys
from types import SimpleNamespace
import unittest

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import runners  # noqa: E402
import semble_runner  # noqa: E402

FIX = HERE / "fixtures"


class BaselineSelfTest(unittest.TestCase):
    def test_ripgrep_count(self):
        entries = runners.parse_rg_count((FIX / "rg-count.txt").read_text())
        self.assertEqual(entries[:3], [("go/server/ratelimit.go", 19), ("rust/src/eval.rs", 18),
                                       ("rust/src/tokenizer.rs", 11)])
        self.assertEqual(len(entries), 10)
        self.assertEqual(runners.parse_rg_count("a:b/c:d.go:4\nnot-a-count\n\n"), [("a:b/c:d.go", 4)])
        self.assertEqual(runners.rg_terms("Find the RateLimiter in go/server, find it"),
                         ["Find", "the", "RateLimiter", "server"])

    def test_colgrep_json(self):
        hits = runners.parse_colgrep((FIX / "colgrep.json").read_text(), "/CORPUS")
        self.assertEqual([(h["path"], h["start_line"], h["end_line"]) for h in hits], [
            ("go/server/ratelimit.go", 1, 54), ("rust/src/tokenizer.rs", 1, 48), ("ts/src/featureFlags.ts", 1, 23)])
        self.assertEqual(runners.parse_colgrep("[]", "/CORPUS"), [])
        with self.assertRaises(runners.common.EvalError):
            runners.parse_colgrep("Error: no index", "/CORPUS")

    def test_semble_output(self):
        results, index_ms = runners.parse_semble((FIX / "semble.json").read_text())
        self.assertGreater(index_ms, 0)
        self.assertEqual([r["id"] for r in results], ["q1", "q2"])
        self.assertEqual(results[0]["hits"][0], {"path": "go/server/ratelimit.go", "start_line": 1, "end_line": 34,
                                                 "score": results[0]["hits"][0]["score"]})
        self.assertTrue(all(len(r["hits"]) == 3 and r["abstained"] is False for r in results))
        bad = json.loads((FIX / "semble.json").read_text()) | {"semble_version": "0.8.0"}
        with self.assertRaises(runners.common.EvalError):
            runners.parse_semble(json.dumps(bad))

    def test_semble_result_conversion(self):
        fake = [SimpleNamespace(chunk=SimpleNamespace(file_path="py\\harbor\\inventory.py", start_line=3,
                                                      end_line=9), score=0.5)]
        self.assertEqual(semble_runner.to_hits(fake),
                         [{"path": "py/harbor/inventory.py", "start_line": 3, "end_line": 9, "score": 0.5}])

    def test_span_bytes(self):
        import tempfile
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / "a.txt").write_text("one\ntwo\nthree\n")
            lines = runners.Lines(d)
            self.assertEqual(lines.count("a.txt"), 3)
            self.assertEqual(lines.span_bytes("a.txt", 2, 3), len("two\nthree\n"))
            self.assertEqual(runners.relpath(str(Path(d) / "a.txt"), d), "a.txt")


if __name__ == "__main__":
    unittest.main()
