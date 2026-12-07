"""Rehearse mission downgrade and disable with disposable real web hosts."""

import argparse
from contextlib import closing, contextmanager
from datetime import datetime, timedelta, timezone
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import sqlite3
import subprocess
import tempfile
import threading
import time
from urllib import error, request


OLD = "23e136ca4cfd69b689f3f98a09ae49f17b3448fe"
REPO = Path(__file__).resolve().parents[1]
MISSION = "/api/sessions/operator/mission"
TABLES = ("missions", "mission_revisions", "mission_conventions")
HTTP = request.build_opener(request.ProxyHandler({}))


def require(condition, detail):
    if not condition:
        raise RuntimeError(detail)


def env_for(home, path):
    home.mkdir()
    tmp = home / "tmp"
    tmp.mkdir()
    return {
        "HOME": str(home), "TMPDIR": str(tmp), "XDG_CONFIG_HOME": str(home / "config"),
        "XDG_CACHE_HOME": str(home / "cache"), "XDG_DATA_HOME": str(home / "data"),
        "PATH": path, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
    }


def build(root, go, modules, path):
    env = env_for(root / "build-home", path)
    env.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOSUMDB="off",
               GOPROXY=modules.as_uri(), GOMODCACHE=str(root / "modules"),
               GOCACHE=str(root / "build-cache"), CGO_ENABLED="0")
    old_src = root / "old-source"
    old_src.mkdir()
    archive = root / "old.tar"
    subprocess.run(["git", "-C", REPO, "archive", "--output", archive, OLD], env=env, check=True)
    subprocess.run(["tar", "-xf", archive, "-C", old_src], env=env, check=True)
    head = subprocess.check_output(["git", "-C", REPO, "rev-parse", "HEAD"], env=env, text=True).strip()
    for name, src, revision in [("old", old_src, OLD), ("current", REPO, head)]:
        print(f"Building {name} host from {revision}{' (checkout)' if name == 'current' else ''}", flush=True)
        subprocess.run([go, "build", "-mod=readonly", "-buildvcs=false", "-o", root / name, "./cmd/bydlak"],
                       cwd=src, env=env, check=True, timeout=300)


@contextmanager
def deny_provider():
    requests = []

    class Deny(BaseHTTPRequestHandler):
        def reject(self):
            requests.append((self.command, self.path))
            self.send_error(503, "fixture forbids provider requests")

        do_GET = do_POST = do_HEAD = reject

        def log_message(self, *_):
            pass

    with ThreadingHTTPServer(("127.0.0.1", 0), Deny) as server:
        worker = threading.Thread(target=server.serve_forever)
        worker.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}/v1"
        finally:
            server.shutdown()
            worker.join()
            require(not requests, f"unexpected provider HTTP requests: {requests!r}")


def until(label, probe, timeout=10):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = probe()
        if result:
            return result
        time.sleep(0.05)
    raise RuntimeError(f"timed out waiting for {label}")


@contextmanager
def host(root, label, binary, db, work, endpoint, enabled=False):
    env = env_for(root / f"home-{label}", "/usr/bin:/bin")
    env.update(BYDLAK_PROVIDER="openai", BYDLAK_MODEL="fixture",
               BYDLAK_OPENAI_API_KEY="fixture-not-a-secret", BYDLAK_OPENAI_BASE_URL=endpoint,
               BYDLAK_SERVE_DRAIN_TIMEOUT="3")
    if enabled:
        env["BYDLAK_MISSIONS"] = "1"
    log = root / f"{label}.log"
    with log.open("wb") as out:
        proc = subprocess.Popen([root / binary, "--db", db, "web", "127.0.0.1:0"],
                                cwd=work, env=env, stdout=out, stderr=out)
    try:
        def ready():
            require(proc.poll() is None, f"{label} exited with {proc.returncode}")
            match = re.search(r"^http://127\.0\.0\.1:\d+$", log.read_text(), re.M)
            return match.group(0) if match else None

        yield until(f"{label} web listener", ready)
        require(proc.poll() is None, f"{label} exited with {proc.returncode}")
        proc.terminate()
        require(proc.wait(timeout=10) == 0, f"{label} did not shut down cleanly")
    except BaseException:
        print(f"--- {label} host log ---\n{log.read_text()}", flush=True)
        raise
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()


def api(base, path=MISSION, body=None, code=200):
    headers = {"Content-Type": "application/json"} if body is not None else {}
    req = request.Request(base + path, headers=headers,
                          data=json.dumps(body).encode() if body is not None else None)
    try:
        response = HTTP.open(req, timeout=5)
    except error.HTTPError as exc:
        response = exc
    with response:
        raw = response.read().decode()
        require(response.code == code, f"{path}: expected HTTP {code}, got {response.code}: {raw}")
        return json.loads(raw) if code == 200 else raw


def query(db, sql, args=()):
    with closing(sqlite3.connect(db.as_uri() + "?mode=ro", uri=True)) as conn:
        return conn.execute(sql, args).fetchall()


def snapshot(db):
    return {table: query(db, f"SELECT * FROM {table} ORDER BY 1, 2") for table in TABLES}


def mission(db):
    rows = query(db, "SELECT root, generation, revision, body FROM missions WHERE owner='operator'")
    require(len(rows) == 1, f"expected one mission, got {len(rows)}")
    root, generation, revision, raw = rows[0]
    return root, generation, revision, json.loads(raw)


def copy_db(source, target):
    with closing(sqlite3.connect(source.as_uri() + "?mode=ro", uri=True)) as src:
        with closing(sqlite3.connect(target)) as dst:
            src.backup(dst)
    require(snapshot(target) == snapshot(source), "backup differs from source mission rows")


def add_legacy(db, stage):
    marker = f"legacy-{stage}.txt"
    message = f"legacy notify: {stage}"
    now = time.time_ns()
    ids = []
    with closing(sqlite3.connect(db)) as conn, conn:
        for command, note in [(f"printf '%s\\n' {shlex.quote(stage)} >> {shlex.quote(marker)}", ""),
                              ("", message)]:
            node_id = conn.execute(
                "INSERT INTO plan_nodes (plan_id, seq, kind, goal, cmd, notify, status, origin, "
                "after_at, created_at, updated_at) VALUES (0, 0, 'achieve', ?, ?, ?, 'pending', "
                "'operator', ?, ?, ?)", (marker, command, note, now - 1, now, now),
            ).lastrowid
            conn.execute("UPDATE plan_nodes SET plan_id=id WHERE id=?", (node_id,))
            ids.append(node_id)
    return ids, marker, message, stage


def check_legacy(db, work, fixture, wait=False):
    (shell_id, notify_id), marker, message, stage = fixture
    args = (shell_id, notify_id)
    expected = [(shell_id, "success", "exit"), (notify_id, "success", "kernel")]
    attempts = "SELECT node_id, verdict, verified_by FROM plan_attempts WHERE node_id IN (?, ?) ORDER BY node_id"
    if wait:
        until(f"{stage} legacy scheduler (30s scan)", lambda: query(db, attempts, args) == expected, 45)
    require(query(db, attempts, args) == expected, f"{stage}: wrong legacy attempts")
    require(query(db, "SELECT status FROM plan_nodes WHERE id IN (?, ?) ORDER BY id", args)
            == [("done",), ("done",)], f"{stage}: legacy nodes did not finish")
    require((work / marker).read_text() == stage + "\n", f"{stage}: shell marker did not run exactly once")
    require(query(db, "SELECT session_id, source FROM outbox WHERE message=?", (message,))
            == [("operator", f"node:{notify_id}")], f"{stage}: expected one routed notification")


def file_criterion(name):
    filename = f"{name}.txt"
    content = f"{name}\n"
    digest = hashlib.sha256(content.encode()).hexdigest()
    return {"ID": name, "Verifier": "create-file-sha256", "Subject": f"{filename}:{digest}",
            "Create": {"Path": filename, "Content": content}}


def rehearse(root, endpoint):
    work = root / "work"
    work.mkdir()
    source = root / "upgraded.sqlite"
    with host(root, "seed-old", "old", source, work, endpoint) as base:
        require(api(base, "/api/sessions")["sessions"] == [], "legacy seed database was not fresh")
    require(not query(source, "SELECT name FROM sqlite_master WHERE name LIKE 'mission%'"),
            "the old host already created mission tables")
    with closing(sqlite3.connect(source)) as conn, conn:
        now = time.time_ns()
        conn.execute("INSERT INTO sessions (id, status, origin, created_at, updated_at) "
                     "VALUES ('operator', 'active', 'user', ?, ?)", (now, now))
        payload = json.dumps({"Message": {"Role": "user", "Content": "Existing operator transcript"}}).encode()
        conn.execute("INSERT INTO events (session_id, seq, kind, version, created_at, payload) "
                     "VALUES ('operator', 1, 'user_message', 1, ?, ?)", (now, payload))
    transcript = query(source, "SELECT * FROM events")
    first, second = file_criterion("completed"), file_criterion("queued")
    second["Requires"] = [first["ID"]]
    contract = {"Goal": "downgrade fixture", "Criteria": [first, second], "Conventions": ["Keep receipts"],
                "MaxAttempts": 2, "Deadline": (datetime.now(timezone.utc) + timedelta(hours=1)).isoformat()}

    def queued():
        state = mission(source)[3]
        work_item = state["Snapshot"]["Work"]
        return work_item and work_item["Criterion"] == "queued" and work_item["State"] == "queued"

    with host(root, "upgrade", "current", source, work, endpoint, enabled=True) as base:
        require(api(base, body={"Operation": "start", "Contract": contract})["Enabled"], "missions not enabled")
        until("real queued checkpoint after completed file receipt", queued)
    require(queued() and not (work / "queued.txt").exists(), "missed the queued checkpoint")
    mission_id, generation, revision, initial = mission(source)
    evidence = initial["Snapshot"]["Evidence"]
    require(len(evidence) == 1 and evidence[0]["Receipt"] == first["Subject"] and evidence[0]["Passed"]
            and initial["Attempts"] == {"completed": 1}, "completed fixture lacks its real receipt")
    completed = work / "completed.txt"
    require(completed.read_text() == "completed\n", "completed fixture file differs")
    first_stamp = completed.stat().st_mtime_ns
    baseline = snapshot(source)
    downgrade = root / "downgrade.sqlite"
    copy_db(source, downgrade)
    old_legacy = add_legacy(downgrade, "downgrade")
    require(mission_id == old_legacy[0][0], "fixture did not exercise overlapping mission/plan IDs")
    with host(root, "downgrade", "old", downgrade, work, endpoint, enabled=True) as base:
        require([s["id"] for s in api(base, "/api/sessions")["sessions"]] == ["operator"],
                "old host did not load the upgraded database's operator session")
        events = api(base, "/api/sessions/operator/events")["events"]
        require(len(events) == 1 and events[0]["text"] == "Existing operator transcript",
                "old host did not replay the operator transcript")
        api(base, code=404)
        check_legacy(downgrade, work, old_legacy, wait=True)
    require(snapshot(downgrade) == baseline and not (work / "queued.txt").exists()
            and completed.stat().st_mtime_ns == first_stamp and completed.read_text() == "completed\n",
            "old host changed mission rows or effects")
    print("PASS downgrade: old host read the copied DB; shell and notify ran once; mission rows/effects unchanged", flush=True)

    candidate = root / "disable.sqlite"
    copy_db(downgrade, candidate)
    disabled_legacy = add_legacy(candidate, "disable")
    with host(root, "disable", "current", candidate, work, endpoint) as base:
        status = until("durable disabled stop", lambda: (st if (st := api(base))["Decision"]["State"] == "stopped" else None))
        require(status["Enabled"] is False, "disabled host reported missions enabled")
        for operation in ("start", "amend", "resume"):
            require("missions are disabled on this host" in api(base, body={"Operation": operation,
                    "Contract": contract, "Generation": status["Generation"]}, code=400),
                    f"disabled host did not gate {operation}")
        check_legacy(candidate, work, disabled_legacy, wait=True)
    mid = snapshot(candidate)
    _, stopped_generation, stopped_revision, stopped = mission(candidate)
    initial.update(Generation=generation + 1)
    initial["Snapshot"].update(Stopped=True, Work=None)
    require(stopped == initial and stopped_generation == generation + 1 and stopped_revision == revision
            and all(mid[t] == baseline[t] for t in TABLES[1:]) and not (work / "queued.txt").exists()
            and completed.stat().st_mtime_ns == first_stamp and completed.read_text() == "completed\n",
            "disable did more than persist stop and clear queued work")
    print("PASS disable: persisted stop, cleared queue, denied start/amend/resume; legacy scheduler still ran", flush=True)

    # Removing a completed effect makes an accidental re-create observable.
    completed.unlink()
    enabled_legacy = add_legacy(candidate, "reenable")
    with host(root, "reenable", "current", candidate, work, endpoint, enabled=True) as base:
        check_legacy(candidate, work, enabled_legacy, wait=True)
        status = api(base)
        require(status["Enabled"] is True and status["Decision"]["State"] == "stopped"
                and snapshot(candidate) == mid and not completed.exists() and not (work / "queued.txt").exists(),
                "re-enable automatically resumed or replayed mission work")
        api(base, body={"Operation": "resume", "Generation": status["Generation"]})
        until("explicit resume completes remaining work", lambda: api(base)["Decision"]["State"] == "complete")
    after = mission(candidate)[3]
    receipts = after["Snapshot"]["Evidence"]
    require(after["Attempts"] == {"completed": 1, "queued": 1} and after["Calls"] == 0
            and receipts[:1] == evidence and len(receipts) == 2 and receipts[1]["Passed"]
            and receipts[1]["Receipt"] == second["Subject"] and not completed.exists()
            and (work / "queued.txt").read_text() == "queued\n",
            "explicit resume replayed completed work or failed to finish pending work once")
    for fixture in (old_legacy, disabled_legacy, enabled_legacy):
        check_legacy(candidate, work, fixture)
    require(query(candidate, "SELECT id FROM sessions") == [("operator",)]
            and query(candidate, "SELECT * FROM events") == transcript,
            "unexpected session or turn activity in the fixture")
    for db in (source, downgrade, candidate):
        require(query(db, "PRAGMA integrity_check") == [("ok",)]
                and not query(db, "PRAGMA foreign_key_check"), f"integrity check failed for {db.name}")
    require(snapshot(source) == baseline and snapshot(downgrade) == baseline,
            "running the candidate mutated another database")
    print("PASS re-enable: no auto-resume; explicit resume ran only remaining work; no model turns; SQLite integrity OK", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--go", default="go", help="Go binary (1.26.4 or newer)")
    parser.add_argument("--module-cache", type=Path, default=Path.home() / "go/pkg/mod",
                        help="existing Go module cache to read as an offline proxy")
    args = parser.parse_args()
    go = shutil.which(args.go)
    require(go, f"Go executable not found: {args.go}; pass --go /path/to/go")
    modules = (args.module_cache / "cache/download").resolve()
    require(modules.is_dir(), f"missing module archive cache: {modules}")
    with tempfile.TemporaryDirectory(prefix="bydlak-mission-downgrade-") as temp:
        root = Path(temp).resolve()
        build(root, Path(go).absolute(), modules, os.environ.get("PATH", os.defpath))
        with deny_provider() as endpoint:
            rehearse(root, endpoint)
    print("PASS zero provider HTTP requests", flush=True)


if __name__ == "__main__":
    main()
