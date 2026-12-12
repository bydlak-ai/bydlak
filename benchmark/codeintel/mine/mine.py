#!/usr/bin/env python3
"""Mine retrieval tasks from a repository's git history (R30, U15).

A commit becomes a task when it is not a merge, touches few files, has a
descriptive subject and changes more than formatting. The subject is the
query; the ground truth is the line ranges the commit changed, on the
parent's side, and the corpus is the repository at the parent commit, so
the answer is what a developer had to find before making the change.

Rules (each skip is counted in the summary):

- merges and root commits are skipped;
- only text files that existed in the parent count; binary, generated and
  lock files are ignored; the rest must be 1..``--max-files`` files;
- the subject needs ``--min-words`` words and must not be a trivial message
  (wip, fixup, typo, formatting, version bumps, reverts, merges);
- a commit whose diff is empty when whitespace and blank lines are ignored
  is formatting-only and skipped.

Slices: every task gets the repo's slices from ``repos.json`` (``bydlak``
for this repository); ``csharp`` when a target is a C# file; ``config`` when
a target is a configuration file.

    mine.py --repo PATH --name NAME [--commit REV] [--max-tasks N] --out-dir DIR
    mine.py --from-repos-json NAME [...]

Writes ``tasks.jsonl`` and ``corpora.json`` (the dataset layout ``run.py``
reads). Exit codes: 0 written, 2 error.
"""

import argparse
import json
import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import common  # noqa: E402

TRIVIAL = re.compile(r"^(wip\b|fixup!|squash!|amend!|merge\b|revert\b|bump\b|release\b|v?\d+(\.\d+)+$)|"
                     r"\b(typos?|formatting|reformat|gofmt|rustfmt|prettier|lint fixes|whitespace)\b", re.I)
SKIP_PATH = re.compile(r"(^|/)(dist|build|vendor|node_modules|third_party)/|"
                       r"(^|/)(package-lock\.json|yarn\.lock|pnpm-lock\.yaml|go\.sum|Cargo\.lock|poetry\.lock|"
                       r"Gemfile\.lock|composer\.lock|uv\.lock)$|\.min\.(js|css)$|\.(svg|png|jpe?g|gif|ico|pdf|woff2?)$")
CONFIG = re.compile(r"\.(ya?ml|json|jsonc|toml|ini|cfg|conf|properties|hcl|tf|tfvars|xml|csproj|props|targets|"
                    r"editorconfig|env)$|(^|/)(Dockerfile|Makefile|\.gitignore|\.gitattributes)$", re.I)
HUNK = re.compile(r"^@@ -(\d+)(?:,(\d+))? \+\d+(?:,\d+)? @@")


def git(repo, *args):
    return common.run(["git", "-C", str(repo), *args]).stdout.decode("utf-8", errors="replace")


def commits(repo, rev):
    """(sha, parents) newest first."""
    out = []
    for line in git(repo, "rev-list", "--parents", rev).splitlines():
        parts = line.split()
        out.append((parts[0], parts[1:]))
    return out


def descriptive(subject, min_words):
    words = re.findall(r"[A-Za-z][A-Za-z0-9_'-]*", subject)
    return len(words) >= min_words and not TRIVIAL.search(subject.strip())


def changed_files(repo, parent, sha):
    """Text files modified or deleted (not added) by the commit."""
    files = []
    numstat = git(repo, "diff", "--numstat", "--no-renames", parent, sha).splitlines()
    status = dict(reversed(line.split("\t", 1)) for line in
                  git(repo, "diff", "--name-status", "--no-renames", parent, sha).splitlines())
    for line in numstat:
        added, deleted, path = line.split("\t", 2)
        if added == "-" or SKIP_PATH.search(path) or status.get(path, "M").startswith("A"):
            continue
        files.append(path)
    return files


def ranges(repo, parent, sha, path):
    """Parent-side line ranges the commit changed, ignoring whitespace."""
    diff = git(repo, "diff", "-U0", "-w", "--ignore-blank-lines", "--no-renames", parent, sha, "--", path)
    out = []
    for line in diff.splitlines():
        m = HUNK.match(line)
        if not m:
            continue
        start, count = int(m.group(1)), int(m.group(2) if m.group(2) is not None else 1)
        if count == 0:
            # Pure insertion after line `start`: the lines around it.
            lo, hi = max(start, 1), start + 1
        else:
            lo, hi = start, start + count - 1
        if out and lo <= out[-1][1] + 1:
            out[-1] = (out[-1][0], max(out[-1][1], hi))
        else:
            out.append((lo, hi))
    if out:
        length = len(git(repo, "show", f"{parent}:{path}").splitlines()) or 1
        out = [(min(lo, length), min(hi, length)) for lo, hi in out]
    return out


def slices_for(paths, repo_slices):
    s = list(repo_slices)
    if any(p.endswith(".cs") for p in paths) and "csharp" not in s:
        s.append("csharp")
    if any(CONFIG.search(p) for p in paths) and "config" not in s:
        s.append("config")
    return s


def mine(repo, name, rev="HEAD", max_files=3, min_words=4, max_tasks=None, repo_slices=(), url=None, local=None):
    repo = Path(repo).resolve()
    tasks, corpora = [], {}
    skipped = {"merge_or_root": 0, "message": 0, "files": 0, "formatting_only": 0}
    for sha, parents in commits(repo, rev):
        if max_tasks is not None and len(tasks) >= max_tasks:
            break
        if len(parents) != 1:
            skipped["merge_or_root"] += 1
            continue
        parent = parents[0]
        subject = git(repo, "show", "-s", "--format=%s", sha).strip()
        if not descriptive(subject, min_words):
            skipped["message"] += 1
            continue
        files = changed_files(repo, parent, sha)
        if not 1 <= len(files) <= max_files:
            skipped["files"] += 1
            continue
        relevant = []
        for f in files:
            relevant += [common.target(f, lo, hi) for lo, hi in ranges(repo, parent, sha, f)]
        if not relevant:
            skipped["formatting_only"] += 1
            continue
        corpus = f"mined:{name}@{parent}"
        corpora[corpus] = {"kind": "git", "url": url or str(repo), "commit": parent,
                           **({"local": local} if local else {"local": str(repo)})}
        tasks.append({"id": f"mined/{name}/{sha[:12]}", "dataset": "mined", "repo": name, "corpus": corpus,
                      "query": subject, "relevant": relevant, "secondary": [],
                      "slices": slices_for([t["path"] for t in relevant], repo_slices),
                      "category": "commit", "commit": sha})
    return tasks, corpora, skipped


def main():
    parser = argparse.ArgumentParser(description="Mine retrieval tasks from git history.")
    parser.add_argument("--repo", type=Path, help="local clone to mine")
    parser.add_argument("--name", help="repo name (tasks are mined/<name>/<sha>)")
    parser.add_argument("--from-repos-json", metavar="NAME",
                        help="take repo, commit, url and slices from repos.json (needs a local clone via --repo "
                             "unless the entry has `local`)")
    parser.add_argument("--commit", default="HEAD", help="mine history up to this revision")
    parser.add_argument("--max-files", type=int, default=3)
    parser.add_argument("--min-words", type=int, default=4)
    parser.add_argument("--max-tasks", type=int)
    parser.add_argument("--slice", action="append", default=[], help="extra slice for every task")
    parser.add_argument("--dataset", default="mined", help="cache dataset name to write (default: mined)")
    parser.add_argument("--out-dir", type=Path, help="write here instead of the cache dataset dir")
    args = parser.parse_args()
    try:
        url, local, slices, rev, repo, name = None, None, list(args.slice), args.commit, args.repo, args.name
        if args.from_repos_json:
            entries = json.loads((common.ROOT / "repos.json").read_text())["repos"]
            entry = next((e for e in entries if e["name"] == args.from_repos_json), None)
            if entry is None:
                raise common.EvalError(f"{args.from_repos_json!r} is not in repos.json")
            name, url, rev = entry["name"], entry["url"], entry["commit"]
            slices += entry.get("slices", [])
            local = entry.get("local")
            if repo is None and local:
                repo = (common.REPO_ROOT / local).resolve()
        if repo is None or not name:
            raise common.EvalError("give --repo and --name, or --from-repos-json")
        tasks, corpora, skipped = mine(repo, name, rev, args.max_files, args.min_words, args.max_tasks,
                                       slices, url, local)
        out = args.out_dir or common.dataset_dir(args.dataset)
        existing_tasks, existing_corpora = [], {}
        if (out / "tasks.jsonl").is_file() and not args.out_dir:
            existing_tasks = [t for t in common.read_jsonl(out / "tasks.jsonl") if t["repo"] != name]
            existing_corpora = {k: v for k, v in json.loads((out / "corpora.json").read_text()).items()
                                if not k.startswith(f"mined:{name}@")}
        common.write_jsonl(out / "tasks.jsonl", sorted(existing_tasks + tasks, key=lambda t: t["id"]))
        common.write_json(out / "corpora.json", existing_corpora | corpora)
    except (common.EvalError, OSError, ValueError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2
    print(json.dumps({"repo": name, "tasks": len(tasks), "skipped": skipped, "out": str(out)}, indent=1))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
