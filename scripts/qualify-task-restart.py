#!/usr/bin/env python3
"""Exercise real isolated WebMux restarts with an explicitly synthetic Codex provider.

No model/account/provider-native acceptance is implied. Owns one controller,
private tmux server, journal, project and cache; never controls operator services.
"""

import argparse
import hashlib
import json
import os
import shlex
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
import uuid
from pathlib import Path

FAKE = r"""#!/usr/bin/python3
import json,os,sys,time,uuid
from pathlib import Path
root=Path(os.environ['WM_TASK_FIXTURE'])
def append(path,value):
 with path.open('a') as f: f.write(json.dumps(value)+'\n');f.flush();os.fsync(f.fileno())
append(root/'calls.jsonl',{'args':sys.argv[1:],'pid':os.getpid()})
if '--version' in sys.argv:print('codex-cli synthetic-task-fixture');sys.exit(0)
if '--help' in sys.argv:print('Codex resume SESSION_ID PROMPT');sys.exit(0)
ident=sys.argv[sys.argv.index('resume')+1]
state=Path(os.environ['CODEX_HOME'])/'sessions'/('rollout-owned-'+ident+'.jsonl')
state.parent.mkdir(parents=True,exist_ok=True)
if not state.exists():append(state,{'type':'session_meta','payload':{'id':ident,'cwd':os.getcwd()}})
f=state.open('a')
continuing=any(x.startswith('Continue the interrupted task in this native conversation') for x in sys.argv)
if continuing:
 records=[json.loads(x) for x in state.read_text().splitlines()]
 task=[x['payload']['turn_id'] for x in records if x.get('type')=='event_msg' and x['payload'].get('type')=='task_started'][-1]
 append(root/'continuations.jsonl',{'native_id':ident,'task_id':task,'pid':os.getpid()})
 append(state,{'type':'event_msg','payload':{'type':'task_complete','turn_id':task}})
 print('synthetic task continuation completed',flush=True)
else:
 task='owned-'+str(uuid.uuid4())
 append(state,{'type':'event_msg','payload':{'type':'task_started','turn_id':task}})
 append(root/'starts.jsonl',{'native_id':ident,'task_id':task,'pid':os.getpid()})
 print('synthetic task unfinished',flush=True)
 while True:time.sleep(1)
"""


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--binary", type=Path, required=True)
    p.add_argument("--repo", type=Path, required=True)
    p.add_argument("--output", type=Path, required=True)
    a = p.parse_args()
    if sys.platform != "linux":
        p.error(
            "this owned /proc/tmux fixture requires Linux; other native platforms remain separate"
        )
    repo = a.repo.resolve()
    binary = a.binary.resolve()
    root = a.output.resolve()
    root.mkdir(mode=0o700, parents=True, exist_ok=False)
    shellhome = root / "shell-home"
    shellhome.mkdir(mode=0o700)
    (shellhome / ".bashrc").write_text("\n")
    (root / "codex-home").mkdir(mode=0o700)
    home = root / "home"
    shutil.copytree(repo / "webmux/config.defaults", home / "config")
    (home / "config/auth.yaml").write_text("auth:\n  mode: none\n  users: []\n")
    tools = root / "bin"
    tools.mkdir()
    fake = tools / "codex"
    fake.write_text(FAKE)
    fake.chmod(0o700)
    project = root / "project"
    project.mkdir()
    tmuxroot = Path(tempfile.mkdtemp(prefix="wm-task-tmux-"))
    (root / "tmux-root.json").write_text(
        json.dumps({"ownedPrivateSocketRoot": str(tmuxroot)})
    )
    env = {
        k: v
        for k, v in os.environ.items()
        if not k.startswith(
            ("WEBMUX_", "MAC_", "HERMES_", "CODEX_", "OPENAI_", "ANTHROPIC_")
        )
        and not any(
            secret in k.upper() for secret in ("TOKEN", "SECRET", "PASSWORD", "API_KEY")
        )
        and k not in ("TMUX", "TMUX_PANE", "SSH_AUTH_SOCK")
    }
    env["PATH"] = os.defpath
    env.update(
        HOME=str(shellhome),
        XDG_CACHE_HOME=str(root / "xdg-cache"),
        XDG_CONFIG_HOME=str(root / "xdg-config"),
        WEBMUX_HOME=str(home),
        WEBMUX_ROOT=str(repo / "webmux"),
        WEBMUX_RECOVERY_CACHE_HOME=str(root / "cache"),
        WEBMUX_COORDINATION_DISABLED="1",
        WM_TASK_FIXTURE=str(root),
        CODEX_HOME=str(root / "codex-home"),
        TMUX_TMPDIR=str(tmuxroot),
        SHELL="/bin/bash",
        PATH=str(tools) + os.pathsep + env["PATH"],
        WEBMUX_BROWSER_ORIGINAL_PATH=str(tools) + os.pathsep + env["PATH"],
    )
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    base = "http://127.0.0.1:" + str(port)
    controller = None
    session = None
    target = None
    stages = []
    log = (root / "controller.log").open("ab")

    def api(path, data=None, method=None):
        r = urllib.request.Request(
            base + path,
            data=None if data is None else json.dumps(data).encode(),
            method=method,
            headers={"Content-Type": "application/json"},
        )
        with urllib.request.urlopen(r, timeout=5) as response:
            raw = response.read()
            return json.loads(raw) if raw else None

    def wait(predicate, label, seconds=30):
        deadline = time.monotonic() + seconds
        last = None
        while time.monotonic() < deadline:
            try:
                value = predicate()
                if value:
                    return value
            except (OSError, ValueError, KeyError, subprocess.SubprocessError) as e:
                last = type(e).__name__ + ": " + str(e)
            time.sleep(0.2)
        raise RuntimeError("timed out: " + label + "; " + str(last))

    def owns_listener():
        if controller.poll() is not None:
            raise RuntimeError("owned controller exited " + str(controller.returncode))
        sockets = {
            os.readlink(x)
            for x in Path("/proc", str(controller.pid), "fd").iterdir()
            if x.exists() and x.is_symlink()
        }
        for line in Path("/proc/net/tcp").read_text().splitlines()[1:]:
            fields = line.split()
            if (
                fields[1].endswith(":" + format(port, "04X"))
                and fields[3] == "0A"
                and "socket:[" + fields[9] + "]" in sockets
            ):
                return True
        return False

    def start():
        nonlocal controller
        controller = subprocess.Popen(
            [str(binary), "-listen", "127.0.0.1:" + str(port)],
            env=env,
            stdin=subprocess.DEVNULL,
            stdout=log,
            stderr=log,
        )
        wait(owns_listener, "owned listener", 20)
        wait(lambda: api("/api/health").get("status") == "ok", "health", 10)

    def stop(crash=False):
        if controller and controller.poll() is None:
            controller.kill() if crash else controller.terminate()
            try:
                controller.wait(timeout=15)
            except subprocess.TimeoutExpired:
                controller.kill()
                controller.wait()
                raise RuntimeError("owned controller did not stop within15s")

    def tmux(*args, check=True):
        return subprocess.run(
            ["tmux", *args],
            env=env,
            stdin=subprocess.DEVNULL,
            capture_output=True,
            text=True,
            timeout=5,
            check=check,
        )

    def count(name):
        f = root / (name + ".jsonl")
        return len(f.read_text().splitlines()) if f.exists() else 0

    def recovery():
        return api("/api/session-recovery/" + session)

    def summary(label):
        v = recovery()
        state = v.get("state") or {}
        activity = state.get("activity") or {}
        task = state.get("task") or {}
        record = {
            "label": label,
            "controllerPID": controller.pid,
            "calls": count("calls"),
            "starts": count("starts"),
            "continuations": count("continuations"),
            "nativeEvidence": activity.get("native_evidence"),
            "nativeSessionID": activity.get("native_session_id"),
            "taskStatus": task.get("status"),
            "taskID": task.get("task_id"),
            "disposition": state.get("disposition"),
            "waiting": v.get("waiting"),
        }
        stages.append(record)
        print(json.dumps(record), flush=True)
        return record

    def begin():
        native = str(uuid.uuid4())
        command = (
            "cd "
            + shlex.quote(str(project))
            + " && CODEX_HOME="
            + shlex.quote(str(root / "codex-home"))
            + " codex resume "
            + native
        )
        tmux("send-keys", "-t", target, "-l", command)
        tmux("send-keys", "-t", target, "Enter")

        def observed():
            v = recovery()
            state = v.get("state") or {}
            act = state.get("activity") or {}
            task = state.get("task") or {}
            return (
                v
                if act.get("native_session_id") == native
                and act.get("native_evidence") == "process-state"
                and task.get("status") == "in-progress"
                else None
            )

        wait(observed, "synthetic native process/journal evidence")
        return native

    result = {
        "provider": "synthetic-codex",
        "nativeModelAcceptance": False,
        "binarySHA256": hashlib.sha256(binary.read_bytes()).hexdigest(),
        "sourceHead": subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=repo, text=True
        ).strip(),
        "scope": "Real private controller/tmux/worker/cache restart path with synthetic CLI and journal. No real model, original account, production service, shared-daemon or supported-platform acceptance.",
        "passed": False,
        "stages": stages,
    }
    try:
        start()
        api("/api/config", {"app": {"session_logging": {"enabled": True}}}, "PUT")
        v = api(
            "/api/sessions",
            {
                "transport": "local",
                "hostname": "localhost",
                "persistent": True,
                "cols": 100,
                "rows": 30,
            },
        )
        session = v["id"]
        target = "webmux-" + session
        wait(lambda: recovery().get("shell_ready"), "first shell ready")
        begin()
        summary("unfinished-before-planned-stop")
        stop()
        tmux("kill-session", "-t", target)
        before = count("continuations")
        start()
        wait(
            lambda: count("continuations") == before + 1,
            "automatic planned continuation without browser",
        )
        wait(
            lambda: (
                (recovery().get("state") or {}).get("task", {}).get("status")
                == "complete"
            ),
            "task completion",
        )
        summary("planned-restart-continued")
        second = begin()
        live = json.loads((root / "starts.jsonl").read_text().splitlines()[-1])["pid"]
        calls = count("calls")
        pane = tmux("display-message", "-p", "-t", target, "#{pane_pid}").stdout.strip()
        identity = (
            Path("/proc", str(live), "stat").read_text().rsplit(")", 1)[1].split()[19]
        )
        stop(True)
        start()

        def survived():
            v = recovery()
            state = v.get("state") or {}
            act = state.get("activity") or {}
            task = state.get("task") or {}
            cache = root / "xdg-cache/webmux/recovery" / session / "state.json"
            provider = json.loads(cache.read_text()).get("provider", {})
            return (
                v.get("live")
                and not v.get("waiting")
                and act.get("native_session_id") == second
                and task.get("status") == "in-progress"
                and provider.get("survived") is True
            )

        wait(survived, "surviving provider identity and unfinished task")
        time.sleep(3)
        assert (
            tmux("display-message", "-p", "-t", target, "#{pane_pid}").stdout.strip()
            == pane
        )
        assert (
            Path("/proc", str(live), "stat").read_text().rsplit(")", 1)[1].split()[19]
            == identity
            and count("calls") == calls
        )
        stage = summary("surviving-provider-not-duplicated")
        stage.update(
            {
                "nativePID": live,
                "nativeProcessStart": identity,
                "panePID": pane,
                "sameProcessAndPane": True,
            }
        )
        stop(True)
        tmux("kill-session", "-t", target)
        before = count("continuations")
        start()
        wait(
            lambda: count("continuations") == before + 1,
            "automatic unclean continuation without browser",
        )
        wait(
            lambda: (
                (recovery().get("state") or {}).get("task", {}).get("status")
                == "complete"
            ),
            "second task completion",
        )
        summary("unclean-restart-continued-new-task")
        for crash in [True, False]:
            stop(crash)
            tmux("kill-session", "-t", target)
            calls = count("calls")
            start()
            wait(
                lambda: (
                    (recovery().get("state") or {}).get("task", {}).get("status")
                    == "complete"
                ),
                "idle complete state",
            )
            time.sleep(5)
            assert count("calls") == calls
            summary("complete-idle-after-" + ("crash" if crash else "planned-restart"))
        assert count("starts") == 2 and count("continuations") == 2
        result["passed"] = True
    except Exception as error:
        result["error"] = type(error).__name__ + ": " + str(error)
        if controller is not None and controller.poll() is None and session is not None:
            try:
                summary("failure-state")
            except Exception:
                pass
        raise
    finally:
        cleanup = []
        try:
            stop()
        except Exception as error:
            cleanup.append("controller: " + str(error))
        try:
            tmux("kill-server", check=False)
        except Exception as error:
            cleanup.append("tmux: " + str(error))
        log.close()
        result["controllerTerminal"] = (
            controller is None or controller.poll() is not None
        )
        result["cleanupErrors"] = cleanup
        if cleanup:
            result["passed"] = False
        try:
            shutil.rmtree(tmuxroot)
        except OSError:
            pass
        (root / "result.json").write_text(json.dumps(result, indent=2))
        os.chmod(root / "result.json", 0o600)
    if not result["passed"]:
        raise RuntimeError("owned fixture cleanup failed")
    print(
        json.dumps({"passed": result["passed"], "receipt": str(root / "result.json")}),
        flush=True,
    )


if __name__ == "__main__":
    main()
