"""Regenerate semble_reference.json: Python Semble's top 10 for each parity query.

Run with Semble 0.9.1 installed in a virtualenv outside the repository:

    python3 -m venv /tmp/semble-venv
    /tmp/semble-venv/bin/pip install semble==0.9.1
    /tmp/semble-venv/bin/python -I engine/crates/engine/tests/parity/semble_reference.py

Semble downloads its default models (minishlab/blink-code-16M-int8 and
minishlab/shimmer) from Hugging Face on first use. The Rust parity test
(tests/parity.rs) compares the engine's ranking with this file.
"""

import json
import sys
from importlib.metadata import version
from pathlib import Path

from semble import SembleIndex

HERE = Path(__file__).resolve().parent
WANT = "0.9.1"


def main() -> None:
    got = version("semble")
    if got != WANT:
        sys.exit(f"semble {got} installed; the reference is pinned to {WANT}")
    queries = json.loads((HERE / "queries.json").read_text())
    index = SembleIndex.from_path(HERE / "corpus")
    out = {"semble_version": got, "top_k": 10, "results": {}}
    for q in queries["queries"]:
        hits = index.search(q["query"], top_k=10)
        out["results"][q["query"]] = [
            {"path": h.chunk.file_path.replace("\\", "/"), "start_line": h.chunk.start_line, "end_line": h.chunk.end_line}
            for h in hits
        ]
    (HERE / "semble_reference.json").write_text(json.dumps(out, indent=1) + "\n")
    print(f"wrote {len(out['results'])} queries to semble_reference.json")


if __name__ == "__main__":
    main()
