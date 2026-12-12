#!/usr/bin/env python3
"""Dataset-loader selftest on small synthetic inputs in each source's layout.

The inputs are written by the test (made-up repos and queries in the same
file formats); no dataset content is committed.
"""

import io
import json
from pathlib import Path
import sys
import tarfile
import tempfile
import unittest

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(HERE.parent))
import common  # noqa: E402
import sources  # noqa: E402


def jsonl(path, rows):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text("".join(json.dumps(r) + "\n" for r in rows))


class DatasetSelfTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="codeintel-datasets-")
        self.dir = Path(self.tmp.name)
        self.old_cache = common.CACHE
        common.CACHE = self.dir / "cache"

    def tearDown(self):
        common.CACHE = self.old_cache
        self.tmp.cleanup()

    def test_semble(self):
        raw = self.dir / "semble"
        (raw / "annotations").mkdir(parents=True)
        (raw / "repos.json").write_text(json.dumps([
            {"name": "alpha", "language": "go", "url": "https://example.invalid/alpha.git", "revision": "a" * 40,
             "benchmark_root": None},
            {"name": "beta", "language": "csharp", "url": "https://example.invalid/beta.git", "revision": "b" * 40,
             "benchmark_root": "src/Beta"}]))
        (raw / "annotations" / "alpha.json").write_text(json.dumps([
            {"query": "router tree", "relevant": ["tree.go"], "secondary": ["mux.go"], "category": "semantic"},
            {"query": "Mux", "relevant": [{"path": "mux.go", "start_line": 3, "end_line": 9}], "secondary": []}]))
        (raw / "annotations" / "beta.json").write_text(json.dumps([{"query": "serializer", "relevant": ["Json.cs"]}]))
        tasks, corpora = sources.semble_load(raw)
        self.assertEqual([t["id"] for t in tasks], ["semble/alpha/000", "semble/alpha/001", "semble/beta/000"])
        self.assertEqual(tasks[0]["secondary"], [{"path": "mux.go"}])
        self.assertEqual(tasks[1]["relevant"], [{"path": "mux.go", "start_line": 3, "end_line": 9}])
        self.assertEqual(tasks[2]["slices"], ["csharp"])
        self.assertEqual(corpora[tasks[2]["corpus"]]["root"], "src/Beta")
        self.assertEqual(corpora[tasks[0]["corpus"]], {"kind": "git", "url": "https://example.invalid/alpha.git",
                                                        "commit": "a" * 40, "root": ""})
        self.assertEqual(len(sources.semble_load(raw, {"beta"})[0]), 1)

    def test_arb(self):
        raw = self.dir / "arb"
        commit = "c" * 40
        samples = [
            {"id": "s1", "repo": "o/r", "task_type": "trace2code", "base_commit": commit,
             "candidate_corpus": {"base_commit": commit}, "query": {"command": "go test", "failure_excerpt": "FAIL"},
             "gold": {"root_cause_files": ["a.go"], "related_tests": ["a_test.go"], "supporting_files": ["b.go"]}},
            {"id": "s2", "repo": "o/r", "task_type": "code2test", "base_commit": commit,
             "query": {"pr_title": "t"}, "gold": {"related_tests": ["a_test.go", "a_test.go"], "root_cause_files": []}},
            {"id": "s3", "repo": "o/r", "task_type": "trace2code", "base_commit": commit, "query": {"x": 1},
             "gold": {"no_gold": True, "root_cause_files": ["a.go"]}}]
        jsonl(raw / "data/benchmark/v2_test/samples.jsonl", samples)
        jsonl(raw / f"data/corpus/v2_test/o__r/{commit}.chunks.jsonl", [
            {"kind": "file", "path": "a.go", "text": "package a\n", "start_line": 1, "end_line": 1},
            {"kind": "symbol", "path": "a.go", "text": "package a", "start_line": 1, "end_line": 1},
            {"kind": "file", "path": "dir/a_test.go", "text": "package a\n", "start_line": 1, "end_line": 1}])
        tasks, corpora = sources.arb_load(raw)
        by = {t["id"]: t for t in tasks}
        self.assertEqual(by["arb/v2_test/s1"]["relevant"], [{"path": "a.go"}])
        self.assertEqual(by["arb/v2_test/s1"]["query"], '{"command": "go test", "failure_excerpt": "FAIL"}')
        self.assertEqual(by["arb/v2_test/s2"]["relevant"], [{"path": "a_test.go"}])
        self.assertEqual(by["arb/v2_test/s3"]["relevant"], [])
        self.assertEqual(by["arb/v2_test/s1"]["dataset"], "arb-test")
        root = common.materialize(tasks[0]["corpus"], corpora[tasks[0]["corpus"]])
        self.assertEqual(sorted(p.relative_to(root).as_posix() for p in root.rglob("*") if p.is_file()),
                         ["a.go", "dir/a_test.go"])
        jsonl(raw / f"data/corpus/v2_test/o__r/{commit}.chunks.jsonl",
              [{"kind": "file", "path": "../escape.go", "text": "x"}])
        with self.assertRaises(common.EvalError):
            common.materialize("other", corpora[tasks[0]["corpus"]])

    def test_arb_archive(self):
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w") as tar:
            data = b'{"id": "s"}\n'
            info = tarfile.TarInfo("./benchmark/v2_x/samples.jsonl")
            info.size = len(data)
            tar.addfile(info, io.BytesIO(data))
        try:
            from compression import zstd
        except ImportError:
            self.skipTest("needs Python 3.14 compression.zstd to build the archive")
        archive = self.dir / "x.tar.zst"
        archive.write_bytes(zstd.compress(buf.getvalue()))
        sources.extract_zst(archive, self.dir / "out")
        self.assertEqual((self.dir / "out/benchmark/v2_x/samples.jsonl").read_text(), '{"id": "s"}\n')

    def test_swe_explore(self):
        raw = self.dir / "swe"
        jsonl(raw / sources.SWE_EXPLORE["file"], [
            {"instance_id": "o__r-1", "dataset": "verified", "ground_truth": {"read_core_regions": [
                {"path": "pkg/a.py", "start": 3, "end": 7}, {"path": "pkg/b.py", "start": 1, "end": -1}]}},
            {"instance_id": "o__p-abc-vdef", "dataset": "pro", "ground_truth": {"read_core_regions": [
                {"path": "x.js", "start": 2, "end": 2}]}},
            {"instance_id": "o__gone-9", "dataset": "verified", "ground_truth": {"read_core_regions": []}}])
        jsonl(raw / "meta-verified.jsonl", [{"instance_id": "o__r-1", "repo": "o/r", "base_commit": "1" * 40,
                                             "problem_statement": "Combining datasets loses attrs"}])
        jsonl(raw / "meta-pro.jsonl", [{"instance_id": "instance_o__p-abc-vdef", "repo": "o/p",
                                        "base_commit": "2" * 40, "problem_statement": "Cache is not shared"}])
        tasks, corpora = sources.swe_explore_load(raw)
        self.assertEqual([t["id"] for t in tasks], ["swe-explore/o__r-1", "swe-explore/o__p-abc-vdef"])
        self.assertEqual(tasks[0]["relevant"], [{"path": "pkg/a.py", "start_line": 3, "end_line": 7},
                                                {"path": "pkg/b.py"}])
        self.assertEqual(tasks[1]["query"], "Cache is not shared")
        self.assertEqual(corpora[tasks[1]["corpus"]], {"kind": "git", "url": "https://github.com/o/p.git",
                                                        "commit": "2" * 40})

    def test_core_bench(self):
        raw = self.dir / "core"
        with self.assertRaises(common.EvalError) as ctx:
            sources.core_bench_fetch(raw, ["LEVEL-2/X/o__r"], accept_license=False)
        self.assertIn("CC BY-NC-SA 4.0", str(ctx.exception))
        self.assertFalse(raw.exists())
        d = raw / "data/LEVEL-2/Multi-SWE-bench/o__r"
        jsonl(d / "corpus.jsonl", [{"_id": "d1", "text": "def a(): pass"}, {"_id": "d2", "text": "b = 1"},
                                   {"_id": "d3", "text": "c = 2"}])
        jsonl(d / "queries.jsonl", [{"_id": "o__r-1", "text": "a is broken", "filtered_corpus_id": "['d1', 'd2']"},
                                    {"_id": "o__r-2", "text": "c changed", "filtered_corpus_id": ["d3"]}])
        jsonl(d / "qrels.jsonl", [{"query_id": "o__r-1", "corpus_id": "d1", "score": 1},
                                  {"query_id": "o__r-2", "corpus_id": "d3", "score": 1},
                                  {"query_id": "o__r-2", "corpus_id": "d2", "score": 0}])
        tasks, corpora = sources.core_bench_load(raw)
        self.assertEqual([(t["id"], t["relevant"], t["candidates"]) for t in tasks], [
            ("core-bench/LEVEL-2/Multi-SWE-bench/o__r-1", [{"path": "docs/d1.txt"}], ["docs/d1.txt", "docs/d2.txt"]),
            ("core-bench/LEVEL-2/Multi-SWE-bench/o__r-2", [{"path": "docs/d3.txt"}], ["docs/d3.txt"])])
        self.assertEqual(tasks[0]["dataset"], "core-bench-level-2")
        root = common.materialize(tasks[0]["corpus"], corpora[tasks[0]["corpus"]])
        self.assertEqual((root / "docs/d2.txt").read_text(), "b = 1")

    def test_download_checks_hash(self):
        src = self.dir / "file.bin"
        src.write_bytes(b"payload")
        url = src.as_uri()
        got = common.download(url, self.dir / "dl/file.bin", common.sha256_bytes(b"payload"))
        self.assertEqual(got.read_bytes(), b"payload")
        with self.assertRaises(common.EvalError):
            common.download(url, self.dir / "dl/other.bin", "0" * 64)
        self.assertFalse((self.dir / "dl/other.bin").exists())
        self.assertFalse(any(p.name.endswith(".part") for p in (self.dir / "dl").iterdir()))

    def test_cache_is_gitignored(self):
        ignore = (common.REPO_ROOT / ".gitignore").read_text()
        self.assertIn("/benchmark/codeintel/.cache/", ignore.splitlines())


if __name__ == "__main__":
    unittest.main()
