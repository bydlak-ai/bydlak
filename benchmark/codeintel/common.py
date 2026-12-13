"""Shared helpers for the code-intelligence evaluation (U15, KTD22).

Everything here is stdlib only. The pieces fit together through two files:

- a **task file** (JSONL), one retrieval task per line:
  ``{"id", "dataset", "repo", "corpus", "query", "relevant": [target],
  "secondary": [target], "slices": [str], "category": str}``, where a target
  is ``{"path", "start_line"?, "end_line"?}`` (1-based, inclusive; no lines
  means the whole file). A task with no ``relevant`` targets is
  unanswerable: the right answer is to abstain. ``candidates`` (optional)
  restricts which paths count as returned, for datasets that score each
  query against a subset of a shared corpus.
- a **corpora file** (JSON) beside it, mapping each ``corpus`` key to how
  to materialize it as a directory (see ``materialize``).

Datasets are downloaded into the cache (``CACHE``, gitignored) and never
committed.
"""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import time

ROOT = Path(__file__).resolve().parent
REPO_ROOT = ROOT.parents[1]
CACHE = Path(os.environ.get("CODEINTEL_CACHE", ROOT / ".cache")).resolve()


class EvalError(Exception):
    pass


def sha256_bytes(data):
    return hashlib.sha256(data).hexdigest()


def canonical(value):
    """The canonical JSON encoding hashes are taken over."""
    return json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False)


def read_jsonl(path):
    with open(path, encoding="utf-8") as f:
        return [json.loads(line) for line in f if line.strip()]


def write_jsonl(path, rows):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        for row in rows:
            f.write(canonical(row) + "\n")


def write_json(path, value):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, indent=1, sort_keys=True, ensure_ascii=False) + "\n", encoding="utf-8")


def tasks_digest(tasks):
    """A content hash of a task list, independent of line order."""
    return sha256_bytes("\n".join(sorted(canonical(t) for t in tasks)).encode())


def norm_path(path):
    path = str(path).replace("\\", "/")
    while path.startswith("./"):
        path = path[2:]
    return path.lstrip("/")


def target(path, start=None, end=None):
    t = {"path": norm_path(path)}
    if start is not None and end is not None and start >= 1 and end >= start:
        t["start_line"], t["end_line"] = int(start), int(end)
    return t


def validate_task(task):
    for key in ("id", "dataset", "corpus", "query"):
        if not isinstance(task.get(key), str) or not task[key]:
            raise EvalError(f"task {task.get('id')!r}: missing {key}")
    for key in ("relevant", "secondary"):
        for t in task.get(key, []):
            if not isinstance(t.get("path"), str):
                raise EvalError(f"task {task['id']}: bad target {t!r}")
    return task


def dataset_dir(name):
    return CACHE / "datasets" / name


def load_dataset(name):
    """The tasks and corpora a loader wrote for dataset ``name``."""
    d = dataset_dir(name)
    tasks_path, corpora_path = d / "tasks.jsonl", d / "corpora.json"
    if not tasks_path.is_file():
        raise EvalError(f"dataset {name!r} not loaded: run its loader (see README) to create {tasks_path}")
    tasks = [validate_task(t) for t in read_jsonl(tasks_path)]
    corpora = json.loads(corpora_path.read_text(encoding="utf-8"))
    return tasks, corpora


def save_dataset(name, tasks, corpora):
    for t in tasks:
        validate_task(t)
    d = dataset_dir(name)
    write_jsonl(d / "tasks.jsonl", sorted(tasks, key=lambda t: t["id"]))
    write_json(d / "corpora.json", corpora)
    return d


def run(cmd, cwd=None, env=None, check=True, stdin=None, timeout=3600):
    result = subprocess.run(cmd, cwd=cwd, env=env, input=stdin, capture_output=True, timeout=timeout)
    if check and result.returncode:
        raise EvalError(f"{' '.join(map(str, cmd))} exited {result.returncode}: "
                        f"{result.stderr.decode(errors='replace').strip()[:2000]}")
    return result


def safe_key(key):
    return "".join(c if c.isalnum() or c in "-_." else "_" for c in key)


def _extract_tar(data, dest):
    with tempfile.TemporaryFile() as f:
        f.write(data)
        f.seek(0)
        with tarfile.open(fileobj=f) as tar:
            tar.extractall(dest, filter="data")


def _git_snapshot(spec, dest):
    commit = spec["commit"]
    local = spec.get("local")
    if local:
        local = (REPO_ROOT / local).resolve() if not Path(local).is_absolute() else Path(local)
        if run(["git", "-C", str(local), "cat-file", "-e", f"{commit}^{{commit}}"], check=False).returncode == 0:
            _extract_tar(run(["git", "-C", str(local), "archive", "--format=tar", commit]).stdout, dest)
            return
    with tempfile.TemporaryDirectory(prefix="codeintel-git-", dir=CACHE) as work:
        run(["git", "init", "-q", work])
        run(["git", "-C", work, "fetch", "-q", "--depth", "1", spec["url"], commit], timeout=7200)
        _extract_tar(run(["git", "-C", work, "archive", "--format=tar", "FETCH_HEAD"]).stdout, dest)


def _write_files(rows, dest):
    dest = Path(dest).resolve()
    for rel, text in rows:
        path = (dest / norm_path(rel)).resolve()
        if not path.is_relative_to(dest):
            raise EvalError(f"corpus path escapes its root: {rel!r}")
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")


def materialize(key, spec):
    """Returns the directory to index for corpus ``key``, creating it once.

    Kinds:
    - ``git``: ``{"url", "commit", "local"?, "root"?}``; a snapshot of the
      commit (from the local clone when it has the commit, else a shallow
      fetch), without ``.git``.
    - ``files-jsonl``: ``{"file", "path_key", "text_key", "where"?,
      "path_format"?}``; one file per matching JSONL row (Agent Retrieval
      Bench corpora, CORE-Bench documents).
    - ``dir``: ``{"path"}``; an existing directory, used as is.
    ``root`` (optional, any kind) is the subdirectory to index.
    """
    kind = spec["kind"]
    if kind == "dir":
        return Path(spec["path"]).resolve() / spec.get("root", "")
    base = CACHE / "corpora" / safe_key(key)
    done = base.with_name(base.name + ".done")
    if not done.exists():
        if base.exists():
            shutil.rmtree(base)
        base.mkdir(parents=True)
        if kind == "git":
            _git_snapshot(spec, base)
        elif kind == "files-jsonl":
            where = spec.get("where", {})
            fmt = spec.get("path_format", "{}")
            rows = []
            for row in read_jsonl(spec["file"]):
                if all(row.get(k) == v for k, v in where.items()):
                    rows.append((fmt.format(row[spec["path_key"]]), row[spec["text_key"]]))
            _write_files(rows, base)
        else:
            raise EvalError(f"corpus {key}: unknown kind {kind!r}")
        done.write_text(canonical(spec) + "\n")
    return base / spec.get("root", "")


USER_AGENT = "codeintel-eval/1 (benchmark tooling)"


def download(url, dest, sha256=None):
    """Downloads ``url`` to ``dest`` once (atomically), checking ``sha256``."""
    import urllib.request

    dest = Path(dest)
    if dest.is_file() and (sha256 is None or sha256_file(dest) == sha256):
        return dest
    dest.parent.mkdir(parents=True, exist_ok=True)
    part = dest.with_name(dest.name + ".part")
    req = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
    with urllib.request.urlopen(req, timeout=120) as resp, open(part, "wb") as f:
        shutil.copyfileobj(resp, f, 1 << 20)
    got = sha256_file(part)
    if sha256 is not None and got != sha256:
        part.unlink()
        raise EvalError(f"{url}: sha256 {got}, expected {sha256}")
    part.replace(dest)
    return dest


def fetch_json(url, attempts=5, pause=5.0):
    """GETs JSON, retrying timeouts, connection errors and 5xx/429 answers
    with a growing pause; any other HTTP error is raised at once."""
    import urllib.error
    import urllib.request

    for attempt in range(1, attempts + 1):
        req = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
        try:
            with urllib.request.urlopen(req, timeout=120) as resp:
                return json.load(resp)
        except urllib.error.HTTPError as exc:
            if exc.code != 429 and exc.code < 500 or attempt == attempts:
                raise
        except (urllib.error.URLError, TimeoutError, ConnectionError):
            if attempt == attempts:
                raise
        time.sleep(pause * attempt)


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for block in iter(lambda: f.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def fetch_text(url):
    import urllib.request

    req = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
    with urllib.request.urlopen(req, timeout=120) as resp:
        return resp.read().decode("utf-8")
