#!/usr/bin/env python3
"""Bydlak installed-agent adapter and plain runner for the agent-in-loop arms (R31, R33).

One run is one task in one arm. The adapter:

1. installs Bydlak: a pinned published release (``--version vX.Y.Z``,
   downloaded with its ``checksums.txt`` and verified) or, for dry runs
   only, a local binary (``--binary PATH``);
2. makes a fresh HOME for the run and writes the arm's ``code_intel``
   settings to ``$HOME/.config/bydlak/settings.json``; the user's own
   settings, vault and caches are never read;
3. builds the child environment from an allowlist (PATH, HOME, TMPDIR,
   locale) plus the shared model settings: ``BYDLAK_PROVIDER``,
   ``BYDLAK_<PROVIDER>_BASE_URL`` (the metering proxy),
   ``BYDLAK_<PROVIDER>_API_KEY`` (the per-run proxy token, a placeholder
   that is not a provider key), ``BYDLAK_MODEL``, ``BYDLAK_REASONING``,
   ``BYDLAK_LLM_RETRIES``. No provider key from the caller's environment
   reaches Bydlak;
4. for arms with the engine on, waits for the index
   (``bydlak index status --wait``), timed separately;
5. runs ``bydlak -once -db RUN/sessions.db -session ID -query TASK`` in the
   task checkout under the arm's wall-time limit;
6. exports the trajectory (``bydlak -db ... export ID``), summarizes it
   (``trajectory.py``), runs the optional grader command, and writes
   ``run.json`` for ``agent_report.py``.

``run`` starts a per-run metering proxy itself (``proxy/proxy.py``) with a
fresh token and the arm's spend cap; the real provider key is read from
``--upstream-key-env`` in this process only and handed to the proxy.

    bydlak_agent.py run --arm tools-assist --task-id ID --repo CHECKOUT --instruction-file F \\
        --out RUNDIR (--version vX.Y.Z | --binary PATH) [--arms arms.json] \\
        [--upstream URL] [--upstream-key-env ANTHROPIC_API_KEY | --no-upstream-key] \\
        [--prices proxy/prices.json] [--grade-cmd CMD] [--repetition 0] [--model M]
    bydlak_agent.py settings --arm ARM      # print the arm's settings.json and model env

The Harbor adapter (``BydlakInstalledAgent``) is defined when the ``harbor``
package is importable; it runs the same steps inside a Harbor task
environment. Exit codes: 0 run recorded (whatever the agent did), 2 setup
error.
"""

import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import platform
import shlex
import subprocess
import sys
import tarfile
import time
import urllib.request

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
sys.path.insert(0, str(ROOT))
sys.path.insert(0, str(ROOT / "proxy"))
import common  # noqa: E402
import metering  # noqa: E402
import proxy as meter_proxy  # noqa: E402
import trajectory  # noqa: E402

ARMS = HERE / "arms.json"
PROVIDERS = {"anthropic": "ANTHROPIC", "openai": "OPENAI"}
REASONING = ("off", "minimal", "low", "medium", "high")
RELEASE_BASE = "https://github.com/{repo}/releases/download/{version}"


class AdapterError(Exception):
    pass


# ---- configuration ---------------------------------------------------------

def load_arms(path=ARMS):
    cfg = json.loads(Path(path).read_text(encoding="utf-8"))
    m = cfg.get("model") or {}
    if m.get("provider") not in PROVIDERS:
        raise AdapterError(f"model.provider must be one of {sorted(PROVIDERS)}")
    if not m.get("model"):
        raise AdapterError("model.model is required")
    if m.get("reasoning", "") not in REASONING + ("",):
        raise AdapterError(f"model.reasoning must be one of {REASONING}")
    if not isinstance(m.get("spend_cap_usd"), (int, float)) or m["spend_cap_usd"] <= 0:
        raise AdapterError("model.spend_cap_usd must be a positive number")
    for name, arm in (cfg.get("arms") or {}).items():
        ci = arm.get("code_intel") or {}
        if set(ci) != {"enabled", "auto_assist"} or not all(isinstance(v, bool) for v in ci.values()):
            raise AdapterError(f"arm {name}: code_intel needs exactly boolean enabled and auto_assist")
        if set(arm) - {"description", "code_intel"}:
            # Arms may not override model settings: every arm shares cfg["model"] (R33).
            raise AdapterError(f"arm {name}: only description and code_intel may vary between arms")
    if not cfg.get("arms"):
        raise AdapterError("no arms")
    return cfg


def arm_settings(cfg, arm):
    """The settings.json for the arm's HOME."""
    if arm not in cfg["arms"]:
        raise AdapterError(f"unknown arm {arm!r} (one of {sorted(cfg['arms'])})")
    return {"code_intel": dict(cfg["arms"][arm]["code_intel"])}


def model_env(cfg, base_url, token, model=None):
    """The model settings every arm shares, pointed at the proxy."""
    m = cfg["model"]
    p = PROVIDERS[m["provider"]]
    env = {"BYDLAK_PROVIDER": m["provider"], f"BYDLAK_{p}_BASE_URL": base_url,
           f"BYDLAK_{p}_API_KEY": token, "BYDLAK_MODEL": model or m["model"]}
    if m.get("reasoning"):
        env["BYDLAK_REASONING"] = m["reasoning"]
    if m.get("llm_retries"):
        env["BYDLAK_LLM_RETRIES"] = str(m["llm_retries"])
    return env


def proxy_base_url(provider, proxy_url):
    """Bydlak appends /v1/messages to the Anthropic base and /chat/completions
    to the OpenAI base, so the OpenAI base carries /v1."""
    return proxy_url if provider == "anthropic" else proxy_url.rstrip("/") + "/v1"


def child_env(home, extra, path=None):
    """An allowlisted environment: nothing else from the caller leaks in,
    provider keys included."""
    home = Path(home)
    env = {"PATH": path or os.environ.get("PATH", "/usr/bin:/bin"), "HOME": str(home),
           "TMPDIR": str(home / "tmp"), "LANG": "C.UTF-8", "LC_ALL": "C.UTF-8",
           "XDG_CONFIG_HOME": str(home / ".config"), "XDG_CACHE_HOME": str(home / ".cache"),
           "XDG_DATA_HOME": str(home / ".local" / "share"), "BYDLAK_SKILLS_AUTO_UPDATE": "false",
           "GIT_TERMINAL_PROMPT": "0"}
    env.update(extra)
    return env


def prepare_home(home, settings):
    home = Path(home)
    (home / ".config" / "bydlak").mkdir(parents=True, exist_ok=True)
    (home / "tmp").mkdir(parents=True, exist_ok=True)
    (home / ".config" / "bydlak" / "settings.json").write_text(json.dumps(settings, indent=1) + "\n")
    return home


# ---- install -----------------------------------------------------------------

def release_asset(goos=None, goarch=None):
    goos = goos or {"darwin": "darwin", "linux": "linux"}.get(sys.platform, sys.platform)
    m = (goarch or platform.machine()).lower()
    goarch = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}.get(m, m)
    return f"bydlak_{goos}_{goarch}.tar.gz"


def _fetch(url):
    req = urllib.request.Request(url, headers={"User-Agent": common.USER_AGENT})
    with urllib.request.urlopen(req, timeout=300) as resp:
        return resp.read()


def install_release(version, cache, repo="bydlak-ai/bydlak", fetch=_fetch, asset=None):
    """Downloads release ``version``, checks it against the release's
    checksums.txt and returns the extracted binary (cached per version)."""
    if not version.startswith("v") or "unpinned" in version:
        raise AdapterError(f"pin a published release tag (vX.Y.Z), not {version!r}")
    asset = asset or release_asset()
    dest = Path(cache) / "bydlak-releases" / version / asset.removesuffix(".tar.gz") / "bydlak"
    if dest.is_file():
        return dest
    base = RELEASE_BASE.format(repo=repo, version=version)
    sums = {}
    for line in fetch(f"{base}/checksums.txt").decode().splitlines():
        f = line.split()
        if len(f) == 2:
            sums[f[1]] = f[0]
    if asset not in sums:
        raise AdapterError(f"{version}: no {asset} in checksums.txt")
    data = fetch(f"{base}/{asset}")
    got = hashlib.sha256(data).hexdigest()
    if got != sums[asset]:
        raise AdapterError(f"{version}/{asset}: sha256 {got}, checksums.txt says {sums[asset]}")
    with tarfile.open(fileobj=io.BytesIO(data)) as tar:
        member = next((m for m in tar.getmembers() if Path(m.name).name == "bydlak" and m.isfile()), None)
        if member is None:
            raise AdapterError(f"{asset}: no bydlak binary inside")
        dest.parent.mkdir(parents=True, exist_ok=True)
        part = dest.with_name("bydlak.part")
        part.write_bytes(tar.extractfile(member).read())
        part.chmod(0o755)
        part.replace(dest)
    return dest


def resolve_binary(binary=None, version=None, cache=None):
    if bool(binary) == bool(version):
        raise AdapterError("give exactly one of --binary (dry runs) or --version (a pinned release)")
    if binary:
        b = Path(binary).resolve()
        if not os.access(b, os.X_OK):
            raise AdapterError(f"{b} is not an executable")
        return b, {"binary": str(b), "sha256": common.sha256_file(b), "release": None}
    b = install_release(version, cache or common.CACHE)
    return b, {"binary": str(b), "sha256": common.sha256_file(b), "release": version}


# ---- one run -------------------------------------------------------------------

def commands(binary, db, session, instruction):
    """(agent command, export command) for one run."""
    agent = [str(binary), "-once", "-db", str(db), "-session", session, "-query", instruction]
    export = [str(binary), "-db", str(db), "export", session]
    return agent, export


def session_id(task_id, arm, repetition):
    return f"eval-{common.safe_key(task_id)}-{arm}-r{repetition}"


def _run(cmd, cwd, env, timeout, stdout_path, stderr_path):
    started = time.monotonic()
    with open(stdout_path, "wb") as out, open(stderr_path, "wb") as err:
        try:
            proc = subprocess.run(cmd, cwd=cwd, env=env, stdout=out, stderr=err, stdin=subprocess.DEVNULL,
                                  timeout=timeout)
            code, timed_out = proc.returncode, False
        except subprocess.TimeoutExpired:
            code, timed_out = None, True
    return code, timed_out, time.monotonic() - started


def run_task(cfg, arm, binary, repo, instruction, out, base_url, token, task_id, repetition=0, model=None,
             grade_cmd=None, home=None):
    """Runs one task in one arm against an already running proxy; returns the
    run record (without proxy totals) and writes the raw outputs to ``out``."""
    out = Path(out)
    out.mkdir(parents=True, exist_ok=True)
    settings = arm_settings(cfg, arm)
    home = prepare_home(home or out / "home", settings)
    m = cfg["model"]
    env = child_env(home, model_env(cfg, proxy_base_url(m["provider"], base_url), token, model))
    db = out / "sessions.db"
    sid = session_id(task_id, arm, repetition)
    record = {"task_id": task_id, "arm": arm, "repetition": repetition, "session_id": sid,
              "config": {"code_intel": settings["code_intel"], "model": dict(m, model=model or m["model"])}}
    if settings["code_intel"]["enabled"]:
        wait = int((cfg.get("setup") or {}).get("index_wait_seconds", 300))
        code, timed_out, secs = _run([str(binary), "index", "status", "--wait", f"{wait}s"], repo, env, wait + 60,
                                     out / "index.stdout.txt", out / "index.stderr.txt")
        record["index_seconds"] = round(secs, 3)
        record["index_ready"] = code == 0 and not timed_out and \
            "State:         ready" in (out / "index.stdout.txt").read_text(errors="replace")
    agent, export = commands(binary, db, sid, instruction)
    code, timed_out, secs = _run(agent, repo, env, int(m.get("wall_seconds", 1800)), out / "agent.stdout.txt",
                                 out / "agent.stderr.txt")
    record.update(wall_seconds=round(secs, 3), exit_code=code,
                  status="timeout" if timed_out else ("completed" if code == 0 else "agent_error"))
    traj = out / "trajectory.jsonl"
    ecode, _, _ = _run(export, repo, env, 120, traj, out / "export.stderr.txt")
    if ecode == 0 and traj.stat().st_size:
        record["trajectory_path"] = traj.name
        record["trajectory"] = {k: v for k, v in trajectory.summarize(traj).items()
                                if k not in ("answer", "turns")}
    else:
        record["trajectory_path"] = None
        record["trajectory"] = None
        record["status"] = record["status"] if record["status"] != "completed" else "export_error"
    record["accepted"] = None
    if grade_cmd:
        gcode, gto, gsecs = _run(["/bin/sh", "-c", grade_cmd], repo, child_env(home, {}), 1800,
                                 out / "grader.stdout.txt", out / "grader.stderr.txt")
        record["grader"] = {"exit_code": gcode, "timed_out": gto, "seconds": round(gsecs, 3)}
        record["accepted"] = {0: True, 1: False}.get(gcode)
    return record


def run_with_proxy(cfg, arm, binary_info, repo, instruction, out, task_id, upstream=None, upstream_key=None,
                   prices=None, repetition=0, model=None, grade_cmd=None, home=None):
    """One run behind its own metering proxy, with a fresh token and the cap."""
    out = Path(out)
    m = cfg["model"]
    prices = prices or metering.load_prices(ROOT / "proxy" / "prices.json")
    token = meter_proxy.read_or_make_token(out / "proxy" / "token")
    srv = meter_proxy.start(m["provider"], prices, m["spend_cap_usd"], out / "proxy", token, upstream=upstream,
                            upstream_key=upstream_key)
    try:
        record = run_task(cfg, arm, binary_info["binary"], repo, instruction, out, srv.url, token, task_id,
                          repetition, model, grade_cmd, home)
    finally:
        srv.shutdown()
        srv.server_close()
    record["proxy"] = srv.run.totals()
    record["bydlak"] = binary_info
    if record["proxy"]["refused"]["cap"]:
        record["status"] = "spend_cap"
    common.write_json(out / "run.json", record)
    return record


# ---- Harbor adapter ------------------------------------------------------------

try:  # Harbor is optional: the plain runner above needs only the stdlib.
    from harbor.agents.installed.base import BaseInstalledAgent, with_prompt_template
    from harbor.environments.base import BaseEnvironment
    from harbor.models.agent.context import AgentContext
except ImportError:  # pragma: no cover - exercised only where Harbor is installed
    BaseInstalledAgent = None

if BaseInstalledAgent is not None:  # pragma: no cover
    class BydlakInstalledAgent(BaseInstalledAgent):
        """Harbor installed agent for one Bydlak arm.

        Agent kwargs: ``arm`` (required), ``version`` (release tag),
        ``proxy_url`` (the host's per-run proxy as the container sees it,
        e.g. ``http://172.17.0.1:PORT``; start it with ``proxy.py serve
        --host 172.17.0.1 --allow-host 172.17.0.1``), ``proxy_token_file``
        (host path of that proxy's token), ``proxy_out_dir`` (its totals),
        ``arms`` (path to arms.json). The token travels as the placeholder
        API key; the real key stays in the proxy.
        """

        LOG_NAME = "trajectory.jsonl"

        def __init__(self, *args, arm, version=None, proxy_url, proxy_token_file, proxy_out_dir=None,
                     arms=str(ARMS), **kwargs):
            super().__init__(*args, **kwargs)
            self._cfg = load_arms(arms)
            arm_settings(self._cfg, arm)
            self._arm = arm
            self._release = version or self._cfg["bydlak"]["release"]
            self._proxy_url = proxy_url
            self._token = Path(proxy_token_file).read_text().strip()
            self._proxy_out = proxy_out_dir

        @staticmethod
        def name() -> str:
            return "bydlak"

        async def install(self, environment: BaseEnvironment) -> None:
            self.ensure_system_dependencies(environment, ("curl", "coreutils", "tar"))
            base = RELEASE_BASE.format(repo=self._cfg["bydlak"]["repo"], version=self._release)
            script = (
                "set -eu; os=$(uname -s | tr A-Z a-z); m=$(uname -m); "
                "case $m in x86_64) m=amd64;; aarch64) m=arm64;; esac; "
                "a=bydlak_${os}_${m}.tar.gz; d=$(mktemp -d); cd $d; "
                f"curl -fsSLO {shlex.quote(base)}/$a; curl -fsSL {shlex.quote(base)}/checksums.txt -o sums; "
                "grep \" $a$\" sums | sha256sum -c -; tar xzf $a bydlak; "
                "mkdir -p $HOME/.local/bin; install -m 0755 bydlak $HOME/.local/bin/bydlak")
            await self.exec_as_agent(environment, command=script)

        @with_prompt_template
        async def run(self, instruction: str, environment: BaseEnvironment, context: AgentContext) -> None:
            settings = json.dumps(arm_settings(self._cfg, self._arm))
            m = self._cfg["model"]
            env = model_env(self._cfg, proxy_base_url(m["provider"], self._proxy_url), self._token)
            env["BYDLAK_SKILLS_AUTO_UPDATE"] = "false"
            sid = session_id("harbor", self._arm, 0)
            b = "$HOME/.local/bin/bydlak"
            agent, export = commands(b, "/logs/agent/sessions.db", sid, instruction)
            steps = ["mkdir -p $HOME/.config/bydlak /logs/agent",
                     f"printf %s {shlex.quote(settings)} > $HOME/.config/bydlak/settings.json"]
            if self._cfg["arms"][self._arm]["code_intel"]["enabled"]:
                wait = int((self._cfg.get("setup") or {}).get("index_wait_seconds", 300))
                steps.append(f"{b} index status --wait {wait}s > /logs/agent/index.txt 2>&1 || true")
            steps.append(" ".join([b] + [shlex.quote(a) for a in agent[1:]])
                         + " > /logs/agent/agent.stdout.txt 2> /logs/agent/agent.stderr.txt || true")
            steps.append(" ".join([b] + [shlex.quote(a) for a in export[1:]]) + f" > /logs/agent/{self.LOG_NAME}")
            await self.exec_as_agent(environment, command="; ".join(steps), env=env)

        def populate_context_post_run(self, context: AgentContext) -> None:
            traj = Path(self.logs_dir) / self.LOG_NAME
            if traj.is_file() and traj.stat().st_size:
                summary = trajectory.summarize(traj)
                (Path(self.logs_dir) / "trajectory-summary.json").write_text(json.dumps(summary, indent=1))
            if self._proxy_out and (Path(self._proxy_out) / "totals.json").is_file():
                t = json.loads((Path(self._proxy_out) / "totals.json").read_text())
                u = t.get("usage") or {}
                for attr, value in (("n_input_tokens", u.get("input_tokens", 0) + u.get("cache_read_tokens", 0)
                                     + u.get("cache_write_tokens", 0)),
                                    ("n_cache_tokens", u.get("cache_read_tokens")),
                                    ("n_output_tokens", u.get("output_tokens")), ("cost_usd", t.get("spent_usd"))):
                    if hasattr(context, attr):
                        setattr(context, attr, value)


# ---- CLI -------------------------------------------------------------------------

def main():
    parser = argparse.ArgumentParser(description="Run one Bydlak arm on one task behind the metering proxy.")
    subs = parser.add_subparsers(dest="command", required=True)
    r = subs.add_parser("run")
    r.add_argument("--arm", required=True)
    r.add_argument("--arms", type=Path, default=ARMS)
    r.add_argument("--task-id", required=True)
    r.add_argument("--repo", type=Path, required=True, help="the task checkout, fresh for this run")
    r.add_argument("--instruction-file", type=Path, required=True)
    r.add_argument("--out", type=Path, required=True)
    r.add_argument("--binary", help="local bydlak binary (dry runs only)")
    r.add_argument("--version", help="published release tag")
    r.add_argument("--upstream", help="provider base URL (default: the provider's public API)")
    r.add_argument("--upstream-key-env", help="env var holding the real provider key (read by the proxy only)")
    r.add_argument("--no-upstream-key", action="store_true", help="fake provider: send no key upstream")
    r.add_argument("--prices", type=Path, default=ROOT / "proxy" / "prices.json")
    r.add_argument("--model", help="override the pinned model (dry runs against a fake provider)")
    r.add_argument("--grade-cmd", help="shell command run in the checkout after the agent: exit 0 accepted, 1 not")
    r.add_argument("--repetition", type=int, default=0)
    s = subs.add_parser("settings")
    s.add_argument("--arm", required=True)
    s.add_argument("--arms", type=Path, default=ARMS)
    args = parser.parse_args()
    try:
        cfg = load_arms(args.arms)
        if args.command == "settings":
            print(json.dumps({"settings": arm_settings(cfg, args.arm),
                              "env": model_env(cfg, "<proxy-url>", "<run-token>")}, indent=1))
            return 0
        if args.model and not args.binary:
            raise AdapterError("--model overrides are for dry runs with --binary only")
        key = None
        if not args.no_upstream_key:
            env_name = args.upstream_key_env or meter_proxy.DEFAULT_KEY_ENV[cfg["model"]["provider"]]
            key = os.environ.get(env_name)
            if not key:
                raise AdapterError(f"{env_name} is not set (or pass --no-upstream-key for a fake provider)")
        if args.out.exists() and any(args.out.iterdir()):
            raise AdapterError(f"{args.out} is not empty: every run gets a fresh directory")
        binary_info = resolve_binary(args.binary, args.version)[1]
        record = run_with_proxy(cfg, args.arm, binary_info, args.repo.resolve(),
                                args.instruction_file.read_text(encoding="utf-8"), args.out.resolve(), args.task_id,
                                args.upstream, key, metering.load_prices(args.prices), args.repetition, args.model,
                                args.grade_cmd)
    except (AdapterError, meter_proxy.ProxyError, common.EvalError, OSError, ValueError, KeyError) as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2
    t = record.get("trajectory") or {}
    print(json.dumps({"run": str(args.out / "run.json"), "status": record["status"],
                      "spent_usd": record["proxy"]["spent_usd"], "requests": record["proxy"]["requests"],
                      "tool_calls": t.get("tool_calls"), "assist_attachments": t.get("assist_attachments")}))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
