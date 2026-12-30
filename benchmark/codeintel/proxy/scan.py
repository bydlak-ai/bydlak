#!/usr/bin/env python3
"""Publish scan: block raw trajectories and grader output that hold secrets (KTD24).

Run before anything from a run directory is published (report assets,
release uploads). It reads every file under the given paths (``.gz`` files
decompressed) and looks for:

- provider-key prefixes: Anthropic ``sk-ant-``, OpenAI ``sk-proj-`` /
  ``sk-svcacct-`` / ``sk-admin-`` / classic ``sk-`` keys, OpenRouter
  ``sk-or-``, Google ``AIza``, Hugging Face ``hf_``;
- every run token (``--token``, ``--token-file``, and any ``token`` file
  found under a scanned run directory);
- the values of provider-key environment variables set in the scanning
  shell (``--key-env``, default the usual names), matched literally.

A hit prints ``path:line: kind`` with the match redacted and exits 1; the
publish must not go ahead. Exit codes: 0 clean, 1 hits, 2 error.

    scan.py PATH [PATH ...] [--token T] [--token-file F] [--key-env NAME ...]
"""

import argparse
import gzip
import json
import os
from pathlib import Path
import re
import sys

KEY_PATTERNS = [
    ("anthropic-key", re.compile(r"sk-ant-[A-Za-z0-9_\-]{8,}")),
    ("openrouter-key", re.compile(r"sk-or-[A-Za-z0-9_\-]{8,}")),
    ("openai-key", re.compile(r"sk-(?:proj|svcacct|admin)-[A-Za-z0-9_\-]{8,}")),
    ("openai-key", re.compile(r"\bsk-[A-Za-z0-9]{20,}")),
    ("google-key", re.compile(r"\bAIza[0-9A-Za-z_\-]{30,}")),
    ("huggingface-token", re.compile(r"\bhf_[A-Za-z0-9]{20,}")),
]
DEFAULT_KEY_ENVS = ("ANTHROPIC_API_KEY", "OPENAI_API_KEY", "OPENROUTER_API_KEY", "GOOGLE_API_KEY",
                    "GEMINI_API_KEY", "BYDLAK_ANTHROPIC_API_KEY", "BYDLAK_OPENAI_API_KEY", "BYDLAK_GOOGLE_API_KEY",
                    "BYDLAK_OPENROUTER_API_KEY")
MIN_SECRET = 12  # literal secrets shorter than this are not matched (too many false hits)


def redact(s):
    return s[:6] + "…" if len(s) > 6 else "…"


def files_under(paths):
    for p in paths:
        p = Path(p)
        if p.is_dir():
            yield from sorted(x for x in p.rglob("*") if x.is_file())
        elif p.is_file():
            yield p
        else:
            raise FileNotFoundError(str(p))


def read_text(path):
    data = path.read_bytes()
    if path.suffix == ".gz":
        data = gzip.decompress(data)
    return data.decode("utf-8", "replace")


def scan_text(text, secrets_=()):
    """Hits in text as (line, kind, redacted match)."""
    hits = []
    for n, line in enumerate(text.splitlines(), 1):
        for kind, pat in KEY_PATTERNS:
            for m in pat.finditer(line):
                hits.append((n, kind, redact(m.group(0))))
        for kind, value in secrets_:
            if value and value in line:
                hits.append((n, kind, redact(value)))
    return hits


def run_tokens(paths):
    """Tokens in ``token`` files under the scanned directories: a run
    directory's own token must not appear in its published files."""
    out = []
    for p in paths:
        p = Path(p)
        if p.is_dir():
            out += [t.read_text().strip() for t in p.rglob("token") if t.is_file()]
    return out


def scan(paths, tokens=(), key_envs=DEFAULT_KEY_ENVS, environ=None):
    environ = os.environ if environ is None else environ
    secrets_ = [("run-token", t) for t in list(tokens) + run_tokens(paths) if len(t) >= MIN_SECRET]
    secrets_ += [(f"env:{k}", environ[k]) for k in key_envs if len(environ.get(k, "")) >= MIN_SECRET]
    hits = []
    for f in files_under(paths):
        if f.name == "token":
            continue  # the token file itself is never published
        for line, kind, match in scan_text(read_text(f), secrets_):
            hits.append({"path": str(f), "line": line, "kind": kind, "match": match})
    return hits


def main():
    parser = argparse.ArgumentParser(description="Block publishing files that contain provider keys or run tokens.")
    parser.add_argument("paths", nargs="+", type=Path)
    parser.add_argument("--token", action="append", default=[])
    parser.add_argument("--token-file", action="append", default=[], type=Path)
    parser.add_argument("--key-env", action="append", help="env var whose value must not appear (default: common key vars)")
    args = parser.parse_args()
    try:
        tokens = args.token + [f.read_text().strip() for f in args.token_file]
        hits = scan(args.paths, tokens, args.key_env or DEFAULT_KEY_ENVS)
    except (OSError, ValueError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2
    for h in hits:
        print(f"{h['path']}:{h['line']}: {h['kind']} ({h['match']})", file=sys.stderr)
    print(json.dumps({"files_clean": not hits, "hits": len(hits)}))
    return 1 if hits else 0


if __name__ == "__main__":
    raise SystemExit(main())
