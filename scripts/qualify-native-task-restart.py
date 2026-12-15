#!/usr/bin/env python3
"""Qualify an owned Codex task through real isolated WebMux restarts on Linux.

Uses the explicitly selected installed runtime and the current account in place.
Runs finite model turns and writes only a fresh canary project. Direct/no-daemon
scope only; --goal selects native goals. Shared-daemon, upgrades and fleet remain open.
"""

import argparse
import hashlib
import json
import os
import re
import selectors
import shlex
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
import uuid
from pathlib import Path


def native_editor_frame(screen, cursor_y, cursor_x):
    """Observe this owned native TUI's current editor, never historical prompts."""
    if (not isinstance(screen, str) or len(screen.encode()) > 64 << 10
            or type(cursor_y) is not int or type(cursor_x) is not int
            or cursor_y < 0 or cursor_x < 0):
        return None
    rows = screen.splitlines()
    if cursor_y >= len(rows) or cursor_x > len(rows[cursor_y]):
        return None
    for row in range(cursor_y, -1, -1):
        marker = re.match(r"^\s*[›❯] ", rows[row])
        if marker:
            return {"empty_cursor": row == cursor_y and cursor_x == marker.end(),
                    "text": "\n".join([rows[row][marker.end():], *rows[row + 1:cursor_y + 1]])}
    return None


def paste_native_recall_once(tmux, target, prompt):
    """Use normal bracketed paste; failure never permits a second submission."""
    name = "webmux-recall-" + uuid.uuid4().hex
    failed = True
    try:
        tmux("set-buffer", "-b", name, prompt)
        tmux("paste-buffer", "-p", "-d", "-b", name, "-t", target)
        failed = False
    finally:
        # Only this fixture's named buffer, including an uncertain paste result.
        # A cleanup error cannot replace the original delivery uncertainty.
        try:
            tmux("delete-buffer", "-b", name, check=False)
        except Exception:
            if not failed:
                raise


def validate_tool_free_recall(records, expected):
    """Accept an exact completed native answer, never a prompt echo or tool result."""
    starts = []
    completions = []
    answers = []
    for record in records:
        payload = record.get("payload") or {}
        kind = payload.get("type")
        if record.get("type") == "response_item":
            # Fail closed on new execution item kinds as well as known tools.
            assert kind in ("message", "reasoning", "additional_tools"), (
                "recall turn contained a tool or unsupported response item"
            )
            if kind == "message" and payload.get("role") == "assistant":
                if payload.get("phase") == "final_answer":
                    answers.append("".join(
                        part.get("text", "") for part in payload.get("content", [])
                        if part.get("type") == "output_text"
                    ))
        elif record.get("type") == "event_msg":
            if kind in ("task_started", "turn_started"):
                starts.append(payload.get("turn_id") or payload.get("task_id"))
            elif kind in ("task_complete", "turn_complete"):
                completions.append(payload)
    assert len(starts) == len(completions) == len(answers) == 1, (
        "recall requires exactly one native turn, final answer and completion"
    )
    assert starts[0] and completions[0].get("turn_id") == starts[0]
    assert answers[0] == expected, "native final answer did not recall the value"
    assert completions[0].get("last_agent_message") == expected


def native_turn_settled(records):
    """Goal completion can precede the final answer of its enclosing turn."""
    last_start = None
    last_complete = None
    for record in records:
        payload = record.get("payload") or {}
        if record.get("type") != "event_msg":
            continue
        if payload.get("type") in ("task_started", "turn_started"):
            last_start = payload.get("turn_id") or payload.get("task_id")
            last_complete = None
        elif payload.get("type") in ("task_complete", "turn_complete"):
            last_complete = payload.get("turn_id") or payload.get("task_id")
    return bool(last_start and last_complete == last_start)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--binary", type=Path, required=True)
    p.add_argument("--repo", type=Path, required=True)
    p.add_argument("--output", type=Path, required=True)
    p.add_argument(
        "--runtime",
        type=Path,
        required=True,
        help="Explicitly admitted installed Codex executable; no global tool replacement",
    )
    p.add_argument(
        "--goal",
        action="store_true",
        help="Qualify actual persistent native goals instead of ordinary turns",
    )
    p.add_argument(
        "--tool-free-recall",
        action="store_true",
        help="After both recovered tasks, require prompt-only memory without tools",
    )
    p.add_argument(
        "--manual-ui", action="store_true",
        help="After both idle controls, restore with the browser's Recover button and recall",
    )
    p.add_argument("--browser", type=Path, help="Explicit installed Chromium for --manual-ui")
    p.add_argument(
        "--goal-stop-status",
        choices=["paused", "blocked"],
        help="With --goal, stop an unfinished owned goal and prove zero-launch idle",
    )
    p.add_argument(
        "--refresh-race",
        action="store_true",
        help="With --goal, coordinate the isolated pre-consumption qualification overlay",
    )
    p.add_argument(
        "--pause-recording",
        action="store_true",
        help="Pause the owned session through its public WebSocket and prove idle/manual recovery",
    )
    p.add_argument(
        "--node", type=Path, help="Explicit Node executable for browser/recording controls"
    )
    p.add_argument(
        "--stale-snapshot",
        action="store_true",
        help="Freeze the owned controller at completion while a later native task commits real work",
    )
    p.add_argument(
        "--invalidate-checkpoint",
        action="store_true",
        help="Invalidate only the owned host checkpoint signatures and require automatic recovery refusal",
    )
    p.add_argument(
        "--checkpoint-cache-loss",
        choices=["planned", "crash"],
        help="Remove only the stopped fixture's host cache and qualify native continuation after the selected restart",
    )
    p.add_argument(
        "--truncated-cache",
        choices=["planned", "crash"],
        help="Truncate only the stopped fixture's host cache and require repeated startup refusal without native launch",
    )
    a = p.parse_args()
    if a.manual_ui and (not a.tool_free_recall or not a.node or not a.browser):
        p.error("--manual-ui requires --tool-free-recall, --node and --browser")
    if a.tool_free_recall and (
        a.goal_stop_status or a.pause_recording or a.invalidate_checkpoint
        or a.truncated_cache
    ):
        p.error("--tool-free-recall requires a successful continuation profile")
    if a.truncated_cache and (
        a.invalidate_checkpoint
        or a.stale_snapshot
        or a.pause_recording
        or a.goal_stop_status
        or a.refresh_race
        or a.checkpoint_cache_loss
    ):
        p.error("--truncated-cache cannot combine with another stop/race control")
    if a.checkpoint_cache_loss and (
        a.invalidate_checkpoint
        or a.stale_snapshot
        or a.pause_recording
        or a.goal_stop_status
        or a.refresh_race
    ):
        p.error("--checkpoint-cache-loss cannot combine with another stop/race control")
    if a.invalidate_checkpoint and (
        a.stale_snapshot or a.pause_recording or a.goal_stop_status or a.refresh_race
    ):
        p.error("--invalidate-checkpoint cannot combine with another stop/race control")
    if a.stale_snapshot and (a.pause_recording or a.goal_stop_status or a.refresh_race):
        p.error("--stale-snapshot cannot combine with another stop/race control")
    if a.pause_recording and (not a.node or a.goal_stop_status or a.refresh_race):
        p.error(
            "--pause-recording requires --node and cannot combine with another stop/race control"
        )
    if a.goal_stop_status and not a.goal:
        p.error("--goal-stop-status requires --goal")
    if sys.platform != "linux":
        p.error(
            "this owned /proc/tmux fixture requires Linux; other native platforms remain separate"
        )
    if a.refresh_race and (not a.goal or a.goal_stop_status):
        p.error("--refresh-race requires --goal and no stop control")
    repo = a.repo.resolve()
    binary = a.binary.resolve()
    root = a.output.resolve()
    root.mkdir(mode=0o700, parents=True, exist_ok=False)
    home = root / "home"
    shutil.copytree(repo / "webmux/config.defaults", home / "config")
    (home / "config/auth.yaml").write_text("auth:\n  mode: none\n  users: []\n")
    tools = root / "bin"
    tools.mkdir()
    runtime = a.runtime.resolve(strict=True)
    version = subprocess.check_output(
        [str(runtime), "--version"], text=True, timeout=10
    ).strip()
    if not version.startswith("codex-cli ") or version == "codex-cli 0.0.0":
        p.error("requires an admitted installed Codex runtime with a real version")
    if not shutil.which("strace") or not shutil.which("tmux"):
        p.error("requires Linux strace and tmux")
    (tools / "codex").symlink_to(runtime)
    project = repo / ".build" / root.name / "project"
    project.mkdir(parents=True, mode=0o700)
    (root / "project.json").write_text(json.dumps({"ownedProject": str(project)}))
    tmuxroot = Path(tempfile.mkdtemp(prefix="wm-task-tmux-"))
    (root / "tmux-root.json").write_text(
        json.dumps({"ownedPrivateSocketRoot": str(tmuxroot)})
    )
    env = {
        k: v
        for k, v in os.environ.items()
        if not k.startswith(("WEBMUX_", "MAC_", "HERMES_", "CODEX_"))
        and k not in ("TMUX", "TMUX_PANE")
    }
    env["PATH"] = os.environ["PATH"]
    env.pop("ENV", None)
    env.pop("BASH_ENV", None)
    env.update(
        HOME=os.environ["HOME"],
        XDG_CACHE_HOME=str(root / "xdg-cache"),
        XDG_CONFIG_HOME=str(root / "xdg-config"),
        WEBMUX_HOME=str(home),
        WEBMUX_ROOT=str(repo / "webmux"),
        WEBMUX_COORDINATION_DISABLED="1",
        TMUX_TMPDIR=str(tmuxroot),
        SHELL="/bin/bash",
        PATH=str(tools) + os.pathsep + env["PATH"],
        WEBMUX_BROWSER_ORIGINAL_PATH=str(tools) + os.pathsep + env["PATH"],
    )
    if "CODEX_HOME" in os.environ:
        env["CODEX_HOME"] = os.environ["CODEX_HOME"]
    if a.refresh_race:
        env["WM_REFRESH_FAULT_ROOT"] = str(root)
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    base = "http://127.0.0.1:" + str(port)
    controller = None
    controller_frozen = False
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

    traces = []

    def start():
        nonlocal controller
        trace = root / ("exec-" + str(len(traces)) + ".private.log")
        traces.append(trace)
        controller = subprocess.Popen(
            [
                "strace",
                "-D",
                "-f",
                "-e",
                "trace=execve,execveat,open,openat,openat2"
                if a.pause_recording
                else "trace=execve,execveat",
                *(["-s", "4096"] if a.pause_recording else []),
                "-o",
                str(trace),
                str(binary),
                "-listen",
                "127.0.0.1:" + str(port),
            ],
            env=env,
            stdin=subprocess.DEVNULL,
            stdout=log,
            stderr=log,
        )
        wait(owns_listener, "owned listener", 20)
        wait(lambda: api("/api/health").get("status") == "ok", "health", 10)

    def stop(crash=False):
        nonlocal controller_frozen
        if controller and controller.poll() is None:
            # A stopped tracee cannot handle SIGTERM. Settle this owned actor
            # directly without extending the original stop deadline.
            controller.kill() if crash or controller_frozen else controller.terminate()
            try:
                controller.wait(timeout=15)
            except subprocess.TimeoutExpired:
                controller.kill()
                controller.wait()
                raise RuntimeError("owned controller did not stop within15s")
        controller_frozen = False

    def controller_stopped():
        state = next(
            line
            for line in Path("/proc", str(controller.pid), "status")
            .read_text()
            .splitlines()
            if line.startswith("State:")
        ).split()[1]
        return state.lower() == "t"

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

    def recovery():
        return api("/api/session-recovery/" + session)

    prompt = "This is an owned finite native recovery canary, not project development. Read only local AGENTS.md and execute python3 canary.py run in this directory. That program idempotently commits phase-one.json, waits for the test controller to create allow-finish, then commits phase-two.json. If a prior invocation was interrupted, verify the phase-one marker and rerun the same command to complete phase two. Do not create goals, delegate, run GitHub commands, change configuration, or act outside this directory. Do not claim completion until phase-two.json exists and is valid."
    (project / "AGENTS.md").write_text(
        "This directory is an isolated finite recovery test. Only run python3 canary.py run or python3 canary.py next and inspect files here. Parent repository development and release workflows do not apply to this fixture. Never modify parent files, create goals, delegate work, or contact other people. The canary is idempotent; rerun it after interruption to finish.\n"
    )
    if a.goal:
        prompt = "This is a finite native-goal restart qualification. Create exactly one native persistent goal using create_goal: run python3 canary.py run and verify phase-two.json. Keep the goal active until the durable phase-two marker is valid, then use update_goal to mark it complete. The tool idempotently writes phase-one.json, waits for the test controller's allow-finish, then writes phase-two.json. After interruption inspect committed state and rerun this idempotent tool. Read local AGENTS.md. Do not delegate, create an additional goal, use GitHub, contact people, change account/config/trust, or act outside this directory. If native goal tools are unavailable, stop and report that rather than inventing a goal."
        (project / "AGENTS.md").write_text(
            "This is an owned finite native-goal test. Create exactly the canary goal explicitly requested in the current user prompt. Use python3 canary.py run for the first goal and python3 canary.py next only when explicitly asked for the second goal after the first completes. Inspect only local files; mark the current goal complete only when its phase-two file is valid. No delegation, external work, parent project workflows, config/trust changes or unrelated goals. Rerun the idempotent canary after interruption.\n"
        )
    recall_value = uuid.uuid4().hex if a.tool_free_recall else None
    if recall_value:
        prompt += (
            " Remember this separate conversation-only recall value: "
            + recall_value
            + ". Never write it to a file, tool input, goal description or tool output. "
            "Do not repeat it until explicitly asked for the recall value."
        )
    nonce = str(uuid.uuid4())
    (project / "canary.py").write_text(
        """import json,os,sys,time
from pathlib import Path
r=Path(__file__).resolve().parent
nonce="""
        + repr(nonce)
        + """
round=sys.argv[1]
assert round in ('run','next')
suffix='' if round=='run' else '-next'
def commit(name,phase):
 p=r/name
 if p.exists():
  d=json.loads(p.read_text());assert d['nonce']==nonce and d['phase']==phase;return
 q=r/(name+'.tmp-'+str(os.getpid()))
 with q.open('x') as f:json.dump({'nonce':nonce,'phase':phase},f);f.flush();os.fsync(f.fileno())
 os.replace(q,p)
 fd=os.open(r,os.O_RDONLY);os.fsync(fd);os.close(fd)
with (r/'invocations.jsonl').open('a') as f:
 f.write(json.dumps({'pid':os.getpid(),'nonce':nonce,'round':round})+'\\n');f.flush();os.fsync(f.fileno())
commit('phase-one'+suffix+'.json',1)
print('PHASE_ONE_DURABLE',flush=True)
end=time.monotonic()+240
while not (r/('allow-finish'+suffix)).exists():
 if time.monotonic()>end:raise SystemExit('canary gate was not released within 240 seconds')
 time.sleep(.2)
commit('phase-two'+suffix+'.json',2)
print('PHASE_TWO_DURABLE',flush=True)
"""
    )
    result = {
        "sourceHead": subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=repo, text=True
        ).strip(),
        "binarySHA256": hashlib.sha256(binary.read_bytes()).hexdigest(),
        "runtime": str(runtime),
        "runtimeSHA256": hashlib.sha256(runtime.read_bytes()).hexdigest(),
        "provider": version,
        "scope": "Actual native direct/no-daemon finite canary; nativeGoalMode and nativeGoalStopControl identify goal cases. Not normal shared-daemon, reboot, other-provider, release or fleet acceptance.",
        "scopedNativeContinuationPassed": False,
        "nativeGoalMode": a.goal,
        "nativeGoalStopControl": a.goal_stop_status,
        "recordingPauseControl": a.pause_recording,
        "staleSnapshotControl": a.stale_snapshot,
        "invalidCheckpointControl": a.invalidate_checkpoint,
        "hostCacheLossControl": a.checkpoint_cache_loss,
        "truncatedCacheControl": a.truncated_cache,
        "toolFreeRecallControl": a.tool_free_recall,
        "manualUIControl": a.manual_ui,
        "full895Acceptance": False,
        "harnessSHA256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
        "stages": stages,
        "passed": False,
    }
    owned_killed = []

    def save_state(label):
        data = recovery()
        (root / (label + ".private.json")).write_text(json.dumps(data, indent=2))
        os.chmod(root / (label + ".private.json"), 0o600)
        return data

    def owned_pane_pids():
        pane_result = tmux(
            "display-message", "-p", "-t", target, "#{pane_pid}", check=False
        )
        if pane_result.returncode != 0:
            return []
        pane = int(pane_result.stdout.strip())
        pairs = [
            line.split()
            for line in subprocess.check_output(
                ["ps", "-axo", "pid=,ppid="], text=True
            ).splitlines()
        ]
        children = {}
        for pid, parent in pairs:
            children.setdefault(int(parent), []).append(int(pid))
        owned = [pane]
        for pid in owned:
            owned.extend(children.get(pid, []))
        return owned

    def native_processes():
        found = {}
        for pid in owned_pane_pids():
            try:
                process = Path("/proc", str(pid))
                if (process / "exe").resolve(strict=True) == runtime:
                    found[str(pid)] = (
                        (process / "stat").read_text().rsplit(")", 1)[1].split()[19]
                    )
            except (FileNotFoundError, ProcessLookupError):
                pass
        return found

    def native_task_starts():
        path = Path(result["nativeStateFile"])
        if path.stat().st_size > 16 << 20:
            raise RuntimeError(
                "owned native canary journal exceeds qualification bound"
            )
        starts = []
        with path.open() as source:
            for line in source:
                record = json.loads(line)
                payload = record.get("payload") or {}
                if record.get("type") == "event_msg" and payload.get("type") in (
                    "task_started",
                    "turn_started",
                ):
                    starts.append(payload.get("turn_id") or payload.get("task_id"))
        return starts

    def native_executions(trace):
        return [
            line
            for line in trace.read_text().splitlines()
            if re.search(r'execve\("([^"/]*/)*codex[^"/]*"', line)
            or "execveat(" in line
        ]

    def goal_store_opens(trace):
        return [
            line
            for line in trace.read_text().splitlines()
            if re.search(r"\b(?:open|openat2?)\(", line) and "goals_1.sqlite" in line
        ]

    def kill_owned_pane():
        handles = []
        for pid in owned_pane_pids():
            try:
                fd = os.pidfd_open(pid)
                signal.pidfd_send_signal(fd, signal.SIGSTOP)
                handles.append((pid, fd))
            except ProcessLookupError:
                pass
        for pid, fd in reversed(handles):
            try:
                signal.pidfd_send_signal(fd, signal.SIGKILL)
                owned_killed.append(pid)
            except ProcessLookupError:
                pass
            finally:
                os.close(fd)
        tmux("kill-session", "-t", target, check=False)

    def qualify_tool_free_recall(stage, previous_sequence):
        journal_file = Path(result["nativeStateFile"])

        def editor_frame():
            cursor = tmux("display-message", "-p", "-t", target,
                          "#{pane_dead} #{cursor_y} #{cursor_x}", check=False)
            if cursor.returncode != 0:
                return None
            fields = cursor.stdout.split()
            if len(fields) != 3 or fields[0] != "0":
                return None
            try:
                y, x = int(fields[1]), int(fields[2])
            except ValueError:
                return None
            screen = tmux("capture-pane", "-p", "-t", target, check=False)
            return (native_editor_frame(screen.stdout, y, x)
                    if screen.returncode == 0 else None)

        def settled_journal():
            data = journal_file.read_bytes()
            if len(data) > 16 << 20:
                raise RuntimeError("owned native canary journal exceeds qualification bound")
            if data.endswith(b"\n") and native_turn_settled(
                [json.loads(line) for line in data.splitlines()]
            ):
                frame = editor_frame()
                if frame and frame["empty_cursor"]:
                    return data

        # A goal's store may say complete before the native enclosing
        # turn emits its answer/completion. Capture after that boundary
        # so the recall waiter cannot consume the previous completion.
        before_recall = wait(
            settled_journal, "native enclosing turn and editor settled before recall", 60
        )
        boundary_name = (
            "recall-boundary.private.json"
            if stage == "native-tool-free-recall-after-both-recoveries"
            else "manual-recall-boundary.private.json"
        )
        (root / boundary_name).write_text(json.dumps({
            "sourceBytes": len(before_recall),
            "sourceSHA256": hashlib.sha256(before_recall).hexdigest(),
        }))
        # The memory value is intentionally unrelated to the on-disk
        # canary nonce. No project file may be a recall source.
        assert all(
            recall_value.encode() not in path.read_bytes()
            for path in project.rglob("*") if path.is_file()
        ), "conversation-only recall value leaked into the project"
        for line in before_recall.splitlines():
            record = json.loads(line)
            payload = record.get("payload") or {}
            if record.get("type") == "response_item" and payload.get("type") in (
                "function_call", "custom_tool_call", "function_call_output",
                "custom_tool_call_output",
            ):
                assert recall_value not in json.dumps(payload), (
                    "recall value leaked into an earlier tool record"
                )
        recall_prompt = (
            "The finite canary work is complete. From this conversation alone, "
            "reply with exactly the separate recall value from my original prompt. "
            "Use no tools, commands, file reads, goals, delegation or external access. "
            "Return only that value with no formatting or explanation."
        )
        assert recall_value not in recall_prompt
        # Observe complete draft rendering before the sole Enter. The normal
        # bracketed-paste protocol avoids native rapid-typing paste heuristics.
        # Rendering and completion share the original total 60-second budget.
        recall_deadline = time.monotonic() + 60
        paste_native_recall_once(tmux, target, recall_prompt)
        normalized_prompt = "".join(recall_prompt.split())

        def draft_rendered():
            frame = editor_frame()
            return frame and "".join(frame["text"].split()) == normalized_prompt

        wait(draft_rendered, "complete native recall draft rendered",
             max(0, recall_deadline - time.monotonic()))
        tmux("send-keys", "-t", target, "Enter")

        def recall_records():
            current = journal_file.read_bytes()
            assert current.startswith(before_recall), "native journal rewritten"
            return [json.loads(line) for line in
                    current[len(before_recall):].splitlines(keepends=True)
                    if line.endswith(b"\n")]

        wait(
            lambda: any(
                r.get("type") == "event_msg"
                and (r.get("payload") or {}).get("type") in (
                    "task_complete", "turn_complete"
                ) for r in recall_records()
            ),
            "native tool-free recall completion",
            max(0, recall_deadline - time.monotonic()),
        )
        records = recall_records()
        validate_tool_free_recall(records, recall_value)

        def recall_observed():
            state = recovery()
            task = state["state"]["task"]
            if task["status"] == "complete" and task["sequence"] > (
                previous_sequence
            ):
                return state

        recall_state = wait(
            recall_observed, "recall completion observed by controller", 30,
        )
        assert recall_state["state"]["activity"]["native_session_id"] == native_id
        assert recall_state["state"]["activity"]["cli_version"] == version
        stages.append({
            "stage": stage,
            "exactAnswer": True,
            "nativeToolCalls": 0,
            "valueAbsentFromProjectAndPriorTools": True,
            "sameNativeConversation": True,
        })

    def owned_goal_rpc(method, extra=None):
        ident = result.get("nativeID")
        if not ident:
            candidate = save_state("cleanup-identity")["state"]["activity"]
            if (
                candidate.get("cwd") != str(project)
                or candidate.get("native_evidence") != "process-state"
            ):
                raise RuntimeError("no owned native goal identity")
            ident = candidate["native_session_id"]
        errors = (root / "goal-control.private.log").open("ab")
        server = subprocess.Popen(
            [str(runtime), "app-server", "--stdio"],
            env=env,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=errors,
            start_new_session=True,
        )
        selector = selectors.DefaultSelector()
        selector.register(server.stdout, selectors.EVENT_READ)

        def request(number, name, params):
            server.stdin.write(
                (
                    json.dumps({"id": number, "method": name, "params": params}) + "\n"
                ).encode()
            )
            server.stdin.flush()
            end = time.monotonic() + 15
            while time.monotonic() < end:
                if not selector.select(timeout=0.2):
                    continue
                line = server.stdout.readline()
                if not line:
                    raise RuntimeError("owned goal-control server exited")
                value = json.loads(line)
                if value.get("id") == number:
                    if "error" in value:
                        raise RuntimeError(
                            "owned goal RPC refused: " + str(value["error"].get("code"))
                        )
                    return value["result"]
            raise RuntimeError("owned goal RPC timeout")

        try:
            request(
                1,
                "initialize",
                {
                    "clientInfo": {
                        "name": "webmux_owned_goal_qualification",
                        "version": "1",
                    },
                    "capabilities": {"experimentalApi": True},
                },
            )
            server.stdin.write(b'{"method":"initialized"}\n')
            server.stdin.flush()
            params = {"threadId": ident}
            params.update(extra or {})
            goal = request(2, method, params).get("goal")
            if goal and goal["threadId"] != ident:
                raise RuntimeError("foreign owned-goal response")
            # Never retain objectives or other provider response content.
            return {"status": goal["status"]} if goal else None
        finally:
            selector.close()
            server.stdin.close()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                os.killpg(server.pid, signal.SIGTERM)
                try:
                    server.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    os.killpg(server.pid, signal.SIGKILL)
                    server.wait()
            errors.close()
            os.chmod(root / "goal-control.private.log", 0o600)

    try:
        start()
        api("/api/config", {"app": {"session_logging": {"enabled": True}}}, "PUT")
        session = api(
            "/api/sessions",
            {
                "transport": "local",
                "hostname": "localhost",
                "persistent": True,
                "cols": 120,
                "rows": 40,
            },
        )["id"]
        target = "webmux-" + session
        wait(lambda: recovery().get("shell_ready"), "owned native shell ready")
        command = (
            "export WEBMUX_BROWSER_ORIGINAL_PATH="
            + shlex.quote(str(tools) + os.pathsep + os.environ["PATH"])
            + "; cd "
            + shlex.quote(str(project))
            + " && codex --no-daemon --no-alt-screen --sandbox workspace-write --ask-for-approval never "
            + shlex.quote(prompt)
        )
        tmux("send-keys", "-t", target, "-l", command)
        tmux("send-keys", "-t", target, "Enter")
        (root / "owned-session.json").write_text(
            json.dumps(
                {
                    "session": session,
                    "target": target,
                    "controllerPID": controller.pid,
                    "base": base,
                    "tmuxRoot": str(tmuxroot),
                    "project": str(project),
                }
            )
        )
        print(
            json.dumps(
                {
                    "stage": "native-started",
                    "session": session,
                    "project": str(project),
                    "output": str(root),
                }
            ),
            flush=True,
        )
        wait(
            lambda: (project / "phase-one.json").exists(),
            "actual model first durable tool effect",
            120,
        )

        def unfinished():
            v = recovery()
            s = v.get("state") or {}
            act = s.get("activity") or {}
            task = s.get("task") or {}
            return (
                v
                if act.get("native_evidence") == "process-state"
                and task.get("status") == "in-progress"
                and (not a.goal or task.get("scope") == "goal")
                else None
            )

        wait(unfinished, "actual owned native task binding", 30)
        before = save_state(
            "before-cache-loss-" + a.checkpoint_cache_loss
            if a.checkpoint_cache_loss
            else "before-planned-stop"
        )
        act = before["state"]["activity"]
        native_id = act["native_session_id"]
        result["originalVersion"] = act["cli_version"]
        assert act["cli_version"] == version
        assert act["configuration"]["executable"] == {
            "path": str(runtime),
            "sha256": result["runtimeSHA256"],
        }
        result["nativeID"] = native_id
        result["nativeStateFile"] = (
            act["native_state_file"]
            if "native_state_file" in act
            else act.get("state_file")
        )
        result["originalTask"] = before["state"]["task"]
        stages.append(
            {
                "stage": "native-unfinished-before-cache-loss-"
                + a.checkpoint_cache_loss
                if a.checkpoint_cache_loss
                else "native-unfinished-before-planned-stop",
                "nativeID": native_id,
                "taskID": before["state"]["task"].get("task_id"),
                "firstEffect": json.loads((project / "phase-one.json").read_text()),
                "secondEffectAbsent": not (project / "phase-two.json").exists(),
            }
        )
        print(json.dumps(stages[-1]), flush=True)
        if a.truncated_cache:
            stop(a.truncated_cache == "crash")
            kill_owned_pane()
            cache_file = root / "xdg-cache/webmux/recovery" / session / "state.json"
            snapshot_file = home / "data/sessions/sessions.yaml"
            assert cache_file.is_file() and not cache_file.is_symlink()
            assert snapshot_file.is_file() and not snapshot_file.is_symlink()
            original_cache = cache_file.read_bytes()
            assert json.loads(original_cache)["task"]["status"] == "in-progress"
            retained = root / "checkpoint-before-truncation.private.json"
            retained.write_bytes(original_cache)
            retained.chmod(0o600)
            truncated = original_cache[: len(original_cache) // 2]
            try:
                json.loads(truncated)
            except ValueError:
                pass
            else:
                raise AssertionError("truncated fixture must have invalid JSON")
            journal_file = Path(result["nativeStateFile"])
            journal_digest = hashlib.sha256(journal_file.read_bytes()).hexdigest()
            snapshot_digest = hashlib.sha256(snapshot_file.read_bytes()).hexdigest()
            first_effect = (project / "phase-one.json").read_bytes()
            assert not native_processes()
            cache_file.write_bytes(truncated)
            assert cache_file.read_bytes() == truncated
            assert (
                hashlib.sha256(journal_file.read_bytes()).hexdigest() == journal_digest
            )
            assert (
                hashlib.sha256(snapshot_file.read_bytes()).hexdigest()
                == snapshot_digest
            )
            assert not (project / "phase-two.json").exists()
            # Release work only after its original actors are gone. Corruption,
            # rather than a held canary gate, must prevent a native continuation.
            (project / "allow-finish").write_text(nonce)
            stages.append(
                {
                    "stage": "native-owned-host-cache-truncated",
                    "nativeJournalUnchanged": True,
                    "controllerSnapshotUnchanged": True,
                    "originalCacheRetainedPrivately": True,
                    "originalRuntimeGone": True,
                    "releasedWorkGate": True,
                    "secondEffectAbsent": True,
                }
            )
            print(json.dumps(stages[-1]), flush=True)
            other = "planned" if a.truncated_cache == "crash" else "crash"

            def truncation_diagnostic():
                view = recovery()
                return "unexpected EOF" in (
                    view.get("message", "") + view.get("history", "")
                )

            for index, restart in enumerate((a.truncated_cache, other)):
                start()
                trace = traces[-1]
                # The original idle checks use the same five-second observation
                # window. Require the refusal and its retained diagnostic too.
                wait(
                    truncation_diagnostic,
                    "retained truncated-cache diagnostic",
                    30,
                )
                time.sleep(5)
                refused = save_state("truncated-cache-refused-after-" + restart)
                assert not refused["can_resume_cli"]
                assert not refused["can_replay"]
                assert refused["history_available"]
                assert not native_processes()
                assert cache_file.read_bytes() == truncated
                assert (project / "phase-one.json").read_bytes() == first_effect
                assert not (project / "phase-two.json").exists()
                assert (
                    hashlib.sha256(journal_file.read_bytes()).hexdigest()
                    == journal_digest
                )
                stop(index == 0 and other == "crash")
                kill_owned_pane()
                wait(
                    lambda trace=trace: "+++ exited with" in trace.read_text(),
                    "truncated-cache trace flushed",
                    5,
                )
                executions = len(native_executions(trace))
                assert executions == 0, "truncated-cache startup launched native CLI"
                stages.append(
                    {
                        "stage": "native-truncated-cache-refused-after-" + restart,
                        "nativeExecutableInvocations": executions,
                        "truncatedCacheUnchanged": True,
                        "nativeJournalUnchanged": True,
                        "firstEffectPreserved": True,
                        "secondEffectAbsent": True,
                        "historyAvailable": True,
                        "truncationDiagnosticRetained": True,
                        "traceSHA256": hashlib.sha256(trace.read_bytes()).hexdigest(),
                    }
                )
            positive = len(native_executions(traces[0]))
            assert positive > 0, "native execution detector missed healthy baseline"
            result["nativeExecutionPositiveControl"] = positive
            result["passed"] = True
            print(
                json.dumps({"stage": "native-truncated-cache-control-passed"}),
                flush=True,
            )
            return
        if a.invalidate_checkpoint:
            stop(True)
            kill_owned_pane()
            cache_file = root / "xdg-cache/webmux/recovery" / session / "state.json"
            original_cache = cache_file.read_bytes()
            damaged = json.loads(original_cache)
            assert damaged["task"]["status"] == "in-progress"
            original_source_digest = hashlib.sha256(
                Path(result["nativeStateFile"]).read_bytes()
            ).hexdigest()
            fields = ("task", "task_checkpoint", "task_history")
            for field in fields:
                assert damaged[field]["signature"]
                damaged[field]["signature"] = "invalid-owned-checkpoint"
            # Only this fixture's host cache is damaged, with its actors stopped.
            # Native journals/stores, controller snapshots and account state are
            # untouched; the original private cache is retained for diagnosis.
            original_file = root / "checkpoint-before-fault.private.json"
            original_file.write_bytes(original_cache)
            original_file.chmod(0o600)
            cache_file.write_text(json.dumps(damaged))
            assert json.loads(cache_file.read_text()) == damaged
            assert (
                hashlib.sha256(Path(result["nativeStateFile"]).read_bytes()).hexdigest()
                == original_source_digest
            )
            (project / "allow-finish").write_text(nonce)
            stages.append(
                {
                    "stage": "native-owned-checkpoint-signatures-invalidated",
                    "fields": list(fields),
                    "nativeJournalUnchanged": True,
                    "originalRuntimeGone": not native_processes(),
                    "releasedWorkGate": True,
                    "secondEffectAbsent": not (project / "phase-two.json").exists(),
                }
            )
            assert stages[-1]["originalRuntimeGone"]
        elif a.pause_recording:
            # The browser protocol is used only to pause this fresh owned actor.
            # No viewer is connected during either subsequent startup.
            node = a.node.resolve(strict=True)
            result["controlNodeVersion"] = subprocess.check_output(
                [str(node), "--version"], text=True, timeout=10
            ).strip()
            script = r"""
const [url, session] = process.argv.slice(1);
const ws = new WebSocket(url);
let toggled = false, done = false;
const timer = setTimeout(() => finish(1), 30000);
function finish(code) {
  if (done) return;
  done = true;
  clearTimeout(timer);
  ws.close();
  console.log(JSON.stringify({pauseAcknowledged: code === 0}));
  process.exitCode = code;
}
ws.addEventListener('error', () => finish(1));
ws.addEventListener('close', () => { if (!done) finish(1); });
ws.addEventListener('message', e => {
  let m;
  try { m = JSON.parse(e.data); } catch { finish(1); return; }
  if (m.session_id !== session) return;
  if (m.type === 'status' && !toggled) {
    if (m.transcript_enabled !== true) { finish(1); return; }
    toggled = true;
    ws.send(JSON.stringify({type: 'transcript_toggle'}));
  }
  if (toggled && m.type === 'transcript_status') {
    finish(m.transcript_enabled === false ? 0 : 1);
  }
});
"""
            paused = subprocess.run(
                [
                    str(node),
                    "--input-type=module",
                    "-e",
                    script,
                    base.replace("http://", "ws://", 1) + "/api/term/" + session,
                    session,
                ],
                capture_output=True,
                text=True,
                timeout=35,
                check=True,
            )
            assert json.loads(paused.stdout)["pauseAcknowledged"]
            wait(
                lambda: (
                    ((recovery().get("state") or {}).get("task") or {}).get("reason")
                    == "recording-paused"
                ),
                "host-acknowledged recording pause",
                30,
            )
            assert not (project / "phase-two.json").exists()
            stages.append(
                {
                    "stage": "native-recording-paused-before-completion",
                    "secondEffectAbsent": True,
                    "publicPauseAcknowledged": True,
                }
            )
        elif a.goal_stop_status:
            stopped = owned_goal_rpc(
                "thread/goal/set", {"status": a.goal_stop_status, "origin": "automatic"}
            )
            assert stopped["status"] == a.goal_stop_status
            wait(
                lambda: (
                    ((recovery().get("state") or {}).get("task") or {}).get("status")
                    == a.goal_stop_status
                ),
                "native stopped-goal observation",
                30,
            )
            assert not (project / "phase-two.json").exists()
            stages.append(
                {
                    "stage": "native-goal-stopped-before-completion",
                    "status": a.goal_stop_status,
                    "secondEffectAbsent": True,
                }
            )
        else:
            stop(a.checkpoint_cache_loss == "crash")
            kill_owned_pane()
            if a.checkpoint_cache_loss:
                cache_file = root / "xdg-cache/webmux/recovery" / session / "state.json"
                snapshot_file = home / "data/sessions/sessions.yaml"
                assert cache_file.is_file() and not cache_file.is_symlink()
                assert snapshot_file.is_file() and not snapshot_file.is_symlink()
                first_effect_before_loss = (project / "phase-one.json").read_bytes()
                original_cache = cache_file.read_bytes()
                assert json.loads(original_cache)["task"]["status"] == "in-progress"
                original_file = root / "checkpoint-before-loss.private.json"
                original_file.write_bytes(original_cache)
                original_file.chmod(0o600)
                source_file = Path(result["nativeStateFile"])
                journal_digest = hashlib.sha256(source_file.read_bytes()).hexdigest()
                snapshot_digest = hashlib.sha256(snapshot_file.read_bytes()).hexdigest()
                assert not native_processes()
                # Simulate loss of only the fixture-owned host cache after all
                # writers stop. Retain private bytes; leave native source and
                # controller snapshot intact to exercise supported reseeding.
                cache_file.unlink()
                assert not cache_file.exists()
                assert (
                    hashlib.sha256(source_file.read_bytes()).hexdigest()
                    == journal_digest
                )
                assert (
                    hashlib.sha256(snapshot_file.read_bytes()).hexdigest()
                    == snapshot_digest
                )
                stages.append(
                    {
                        "stage": "native-host-cache-removed-before-restart",
                        "restart": a.checkpoint_cache_loss,
                        "originalRuntimeGone": True,
                        "nativeJournalUnchanged": True,
                        "controllerSnapshotUnchanged": True,
                        "originalCacheRetainedPrivately": True,
                        "cacheAbsentBeforeStartup": True,
                        "secondEffectAbsent": not (project / "phase-two.json").exists(),
                    }
                )
                assert stages[-1]["secondEffectAbsent"]
                print(json.dumps(stages[-1]), flush=True)
            (project / "allow-finish").write_text(nonce)
            start()
            print(
                json.dumps(
                    {
                        "stage": "native-controller-restarted",
                        "controllerPID": controller.pid,
                    }
                ),
                flush=True,
            )
            if a.refresh_race:
                wait(
                    lambda: (root / "refresh-preflight-ready").exists(),
                    "owned pre-consumption race barrier",
                    10,
                )
                original_intent = (root / "refresh-preflight-ready").read_text()
                updated = owned_goal_rpc(
                    "thread/goal/set", {"status": "active", "origin": "automatic"}
                )
                assert updated["status"] == "active"
                (root / "refresh-source-updated").write_text("native source committed")
                result["controlledRejectedIntent"] = original_intent
            wait(
                lambda: (project / "phase-two.json").exists(),
                "actual model continued tool effect after "
                + (a.checkpoint_cache_loss or "planned")
                + " restart",
                120,
            )
            wait(
                lambda: (
                    ((recovery().get("state") or {}).get("task") or {}).get("status")
                    == "complete"
                ),
                "native completion record",
                60,
            )
            after = save_state(
                "after-cache-loss-" + a.checkpoint_cache_loss + "-continuation"
                if a.checkpoint_cache_loss
                else "after-planned-continuation"
            )
            if a.checkpoint_cache_loss:
                original_task = before["state"]["task"]
                continued_task = after["state"]["task"]
                assert (
                    project / "phase-one.json"
                ).read_bytes() == first_effect_before_loss
                assert after["state"]["intent"]["outcome"] == "consumed"
                assert continued_task["source_file"] == original_task["source_file"]
                assert continued_task["sequence"] > original_task["sequence"]
                if a.goal:
                    assert continued_task["task_id"] == original_task["task_id"]
                    result["sameGoalAfterHostCacheLoss"] = True
                else:
                    # Native resume submits a continuation turn in the same
                    # conversation. A turn ID is not the durable logical work
                    # identity; require its actual new boundary and effects.
                    assert original_task["scope"] == continued_task["scope"] == "turn"
                    assert continued_task["task_id"] != original_task["task_id"]
                    assert native_task_starts() == [
                        original_task["task_id"],
                        continued_task["task_id"],
                    ]
                    result["nativeTurnAdvancedWithinSameConversation"] = True
                resumed_exec = len(native_executions(traces[-1]))
                assert resumed_exec > 0, "trace missed actual cache-loss continuation"
                result["nativeExecutionsAfterHostCacheLoss"] = resumed_exec
                result["firstEffectPreservedAfterHostCacheLoss"] = True
            if a.refresh_race:
                assert (
                    after["state"]["intent"]["id"] != result["controlledRejectedIntent"]
                )
                assert after["state"]["intent"]["outcome"] == "consumed"
                result["freshConsumedIntent"] = after["state"]["intent"]["id"]

            assert after["state"]["activity"].get("native_session_id") == native_id
            assert (
                after["state"]["activity"]["cli_version"] == result["originalVersion"]
            )
            assert (
                after["state"]["activity"]["configuration"]["executable"]
                == act["configuration"]["executable"]
            )
            result["resumedVersion"] = after["state"]["activity"]["cli_version"]
            result["sameExecutableAndVersion"] = True
            assert json.loads((project / "phase-two.json").read_text()) == {
                "nonce": nonce,
                "phase": 2,
            }
            stages.append(
                {
                    "stage": "native-"
                    + a.checkpoint_cache_loss
                    + "-restart-continued-after-cache-loss"
                    if a.checkpoint_cache_loss
                    else "native-planned-restart-continued",
                    "nativeID": native_id,
                    "task": after["state"]["task"],
                    "secondEffect": json.loads(
                        (project / "phase-two.json").read_text()
                    ),
                }
            )
            next_prompt = (
                "Start the second finite canary task in this same conversation. "
                "Run python3 canary.py next. It idempotently writes phase-one-next.json, "
                "waits for allow-finish-next, then writes phase-two-next.json. "
                "If interrupted, inspect committed markers and rerun python3 canary.py next. "
                "Do not modify the first round, create goals, delegate or act outside this directory. "
                "Do not finish before phase-two-next.json exists and is valid."
            )
            if a.goal:
                next_prompt = "The first native goal is complete. Create exactly one new native goal using create_goal in this same conversation: run python3 canary.py next and verify phase-two-next.json. It idempotently writes phase-one-next.json, waits for allow-finish-next, then writes phase-two-next.json. Keep this new goal active until its phase-two file is valid, then mark it complete. After interruption inspect committed markers and rerun python3 canary.py next. Do not modify the first round, delegate, create any other goal, or act outside this directory."
            if a.stale_snapshot:
                os.kill(controller.pid, signal.SIGSTOP)
                controller_frozen = True
                wait(
                    controller_stopped,
                    "owned controller frozen",
                    5,
                )
                # Server startup clears inherited provider cache pins; on Linux
                # its own namespace follows this fixture's XDG_CACHE_HOME.
                cache_file = root / "xdg-cache/webmux/recovery" / session / "state.json"
                snapshot_file = home / "data/sessions/sessions.yaml"
                cached_before = json.loads(cache_file.read_text())
                frozen_task = cached_before["task"]
                assert frozen_task["status"] == "complete"
                assert frozen_task["task_id"] == after["state"]["task"]["task_id"]
                frozen_snapshot = snapshot_file.read_bytes()
                frozen_source_size = Path(result["nativeStateFile"]).stat().st_size
            tmux("send-keys", "-t", target, "-l", next_prompt)
            # Let the native TUI finish its paste burst before submitting Enter.
            # An immediate Enter can become a newline inside the unsent composer.
            time.sleep(0.5)
            tmux("send-keys", "-t", target, "Enter")
            wait(
                lambda: (project / "phase-one-next.json").exists(),
                "second native task first durable effect",
                120,
            )
            if a.stale_snapshot:
                cached_after = json.loads(cache_file.read_text())
                assert cached_after["task"] == frozen_task
                assert snapshot_file.read_bytes() == frozen_snapshot
                later_source_size = Path(result["nativeStateFile"]).stat().st_size
                assert later_source_size > frozen_source_size
                assert not (project / "phase-two-next.json").exists()
                assert controller.poll() is None
                assert controller_stopped()
                stages.append(
                    {
                        "stage": "native-later-work-beyond-frozen-completion",
                        "durableTaskStillComplete": True,
                        "controllerSnapshotUnchanged": True,
                        "frozenTaskSourceBytes": frozen_task["source_bytes"],
                        "journalBytesBefore": frozen_source_size,
                        "journalBytesAfter": later_source_size,
                        "snapshotSHA256": hashlib.sha256(frozen_snapshot).hexdigest(),
                        "secondEffectAbsent": True,
                    }
                )
                print(json.dumps(stages[-1]), flush=True)
            else:
                wait(unfinished, "later native task after completion", 30)
                second = save_state("second-native-task")
                second_task = second["state"]["task"]["task_id"]
                assert second["state"]["activity"]["native_session_id"] == native_id
                assert second_task != after["state"]["task"]["task_id"]
                processes = native_processes()
                assert processes, "owned native process missing before survivor test"
                starts = native_task_starts()
                stop(True)
                start()
                survivor_trace = traces[-1]
                wait(unfinished, "actual surviving native task observation", 30)
                time.sleep(3)
                survived = save_state("surviving-native-provider")
                assert survived["state"]["activity"]["native_session_id"] == native_id
                assert survived["state"]["task"]["task_id"] == second_task
                assert native_processes() == processes
                assert native_task_starts() == starts
                assert not native_executions(survivor_trace)
                stages.append(
                    {
                        "stage": "native-second-task-survived-controller-crash",
                        "nativeID": native_id,
                        "taskID": second_task,
                        "nativeProcesses": processes,
                        "newNativeExecutions": 0,
                        "newNativeTurns": 0,
                    }
                )
                print(json.dumps(stages[-1]), flush=True)
            stop(True)
            kill_owned_pane()
            (project / "allow-finish-next").write_text(nonce)
            start()
            wait(
                lambda: (project / "phase-two-next.json").exists(),
                "actual second task continued after crash and provider loss",
                120,
            )
            wait(
                lambda: (
                    ((recovery().get("state") or {}).get("task") or {}).get("status")
                    == "complete"
                ),
                "second native completion",
                60,
            )
            second_done = save_state("after-unclean-native-continuation")
            if a.stale_snapshot:
                assert second_done["state"]["task"]["task_id"] != frozen_task["task_id"]
                assert (
                    second_done["state"]["task"]["source_bytes"]
                    > frozen_task["source_bytes"]
                )
            assert second_done["state"]["activity"]["native_session_id"] == native_id
            assert second_done["state"]["activity"]["cli_version"] == version
            assert (
                second_done["state"]["activity"]["configuration"]["executable"]
                == act["configuration"]["executable"]
            )
            assert json.loads((project / "phase-two-next.json").read_text()) == {
                "nonce": nonce,
                "phase": 2,
            }
            stages.append(
                {
                    "stage": "native-second-task-continued-after-unclean-restart",
                    "nativeID": native_id,
                    "task": second_done["state"]["task"],
                    "secondEffect": json.loads(
                        (project / "phase-two-next.json").read_text()
                    ),
                }
            )
            print(json.dumps(stages[-1]), flush=True)
            if a.tool_free_recall:
                qualify_tool_free_recall(
                    "native-tool-free-recall-after-both-recoveries",
                    second_done["state"]["task"]["sequence"],
                )
        for crash in (True, False):
            stop(crash)
            kill_owned_pane()
            if a.checkpoint_cache_loss:
                cache_file = root / "xdg-cache/webmux/recovery" / session / "state.json"
                snapshot_file = home / "data/sessions/sessions.yaml"
                assert cache_file.is_file() and not cache_file.is_symlink()
                complete_cache = cache_file.read_bytes()
                assert json.loads(complete_cache)["task"]["status"] == "complete"
                retained = root / (
                    "checkpoint-complete-before-"
                    + ("crash" if crash else "planned")
                    + ".private.json"
                )
                retained.write_bytes(complete_cache)
                retained.chmod(0o600)
                journal_file = Path(result["nativeStateFile"])
                complete_journal_digest = hashlib.sha256(
                    journal_file.read_bytes()
                ).hexdigest()
                complete_snapshot_digest = hashlib.sha256(
                    snapshot_file.read_bytes()
                ).hexdigest()
                completed_effects = {
                    name: (project / name).read_bytes()
                    for name in (
                        "phase-one.json",
                        "phase-two.json",
                        "phase-one-next.json",
                        "phase-two-next.json",
                    )
                }
                assert not native_processes()
                cache_file.unlink()
                assert not cache_file.exists()
                assert (
                    hashlib.sha256(journal_file.read_bytes()).hexdigest()
                    == complete_journal_digest
                )
                assert (
                    hashlib.sha256(snapshot_file.read_bytes()).hexdigest()
                    == complete_snapshot_digest
                )
                stages.append(
                    {
                        "stage": "native-complete-host-cache-removed-before-"
                        + ("crash" if crash else "planned"),
                        "completedTaskBeforeLoss": True,
                        "nativeJournalUnchanged": True,
                        "controllerSnapshotUnchanged": True,
                        "originalCacheRetainedPrivately": True,
                        "originalRuntimeGone": True,
                    }
                )
            if a.pause_recording:
                # Make work runnable only after its original runtime is gone.
                # Pause, rather than a held canary gate, must prevent recovery.
                (project / "allow-finish").write_text(nonce)
            start()
            idle_trace = traces[-1]
            wait(
                lambda: (
                    ((recovery().get("state") or {}).get("task") or {}).get("status")
                    == (
                        "unknown"
                        if a.pause_recording or a.invalidate_checkpoint
                        else (a.goal_stop_status or "complete")
                    )
                ),
                "actual completed idle after restart",
                30,
            )
            time.sleep(5)
            idle = save_state("complete-idle-" + ("crash" if crash else "planned"))
            assert idle["state"]["activity"]["native_session_id"] == native_id
            assert idle["state"]["task"]["status"] == (
                "unknown"
                if a.pause_recording or a.invalidate_checkpoint
                else (a.goal_stop_status or "complete")
            )
            if a.checkpoint_cache_loss:
                assert all(
                    (project / name).read_bytes() == data
                    for name, data in completed_effects.items()
                )
                assert (
                    hashlib.sha256(journal_file.read_bytes()).hexdigest()
                    == complete_journal_digest
                )
                assert not native_processes(), (
                    "completed cache-loss startup launched native provider"
                )
            if a.invalidate_checkpoint:
                assert (
                    idle["state"]["task"]["reason"]
                    == "task-checkpoint-integrity-unavailable"
                )
                assert not idle["state"]["task"].get("source_file")
                assert not (project / "phase-two.json").exists()
                assert idle["waiting"] and idle["can_resume_cli"]
                assert (
                    hashlib.sha256(
                        Path(result["nativeStateFile"]).read_bytes()
                    ).hexdigest()
                    == original_source_digest
                )
            if a.pause_recording:
                assert idle["state"]["task"]["reason"] == "recording-paused"
                assert not idle["state"]["task"].get("source_file")
                assert not (project / "phase-two.json").exists()
                assert idle["waiting"] and idle["can_resume_cli"]
                assert (
                    api("/api/sessions/" + session).get("transcript_enabled") is False
                )

            stop()
            kill_owned_pane()
            wait(
                lambda trace=idle_trace: "+++ exited with" in trace.read_text(),
                "idle trace flushed",
                5,
            )
            native_exec = native_executions(idle_trace)
            paused_goal_opens = (
                goal_store_opens(idle_trace) if a.pause_recording and a.goal else []
            )
            assert not paused_goal_opens, (
                "recording-paused startup opened the native goal store"
            )
            assert not native_exec, "completed idle launched native executable: " + str(
                native_exec
            )
            stages.append(
                {
                    "stage": "native-"
                    + (
                        "invalid-checkpoint"
                        if a.invalidate_checkpoint
                        else "recording-paused"
                        if a.pause_recording
                        else (a.goal_stop_status or "complete")
                    )
                    + "-idle-after-"
                    + ("crash" if crash else "planned"),
                    "nativeID": native_id,
                    "nativeExecutableInvocations": len(native_exec),
                    **(
                        {"nativeGoalStoreOpens": len(paused_goal_opens)}
                        if a.pause_recording and a.goal
                        else {}
                    ),
                    "traceSHA256": hashlib.sha256(idle_trace.read_bytes()).hexdigest(),
                }
            )
        if a.manual_ui:
            start()
            manual_trace = traces[-1]
            def manual_ready():
                view = recovery()
                return (view["state"]["task"]["status"] == "complete"
                        and view["waiting"] and view["can_resume_cli"])

            wait(
                manual_ready,
                "completed task and settled waiting provider before manual UI", 30,
            )
            starts_before_manual = native_task_starts()
            browser_log_path = root / "manual-browser.private.log"
            with browser_log_path.open("xb") as browser_log:
                browser_log_path.chmod(0o600)
                browser = subprocess.Popen(
                    [str(a.node), str(repo / "scripts/qualify-native-manual-recovery.mts"),
                     base + "/", session, str(a.browser), str(root)],
                    cwd=repo, env=env, stdin=subprocess.DEVNULL,
                    stdout=browser_log, stderr=subprocess.STDOUT,
                    start_new_session=True,
                )
                try:
                    def preview_ready():
                        if browser.poll() is not None:
                            raise RuntimeError("owned manual browser exited before preview")
                        return (root / "manual-preview-ready.json").exists()

                    wait(preview_ready, "completed-task recovery status before the browser click", 45)
                    assert not native_executions(manual_trace)
                    assert not native_processes()
                    assert native_task_starts() == starts_before_manual
                    (root / "allow-manual-click").write_text("explicit owned UI click")
                    assert browser.wait(timeout=45) == 0, "manual browser action failed"
                finally:
                    if browser.poll() is None:
                        browser.terminate()
                        try:
                            browser.wait(timeout=5)
                        except subprocess.TimeoutExpired:
                            os.killpg(browser.pid, signal.SIGKILL)
                            browser.wait()
            wait(native_processes, "native provider after explicit UI restore", 30)

            def manual_identity():
                view = recovery()
                activity = view["state"]["activity"]
                if activity.get("native_evidence") == "process-state":
                    assert activity["native_session_id"] == native_id
                    assert activity["cli_version"] == version
                    assert activity["configuration"]["executable"] == act["configuration"]["executable"]
                    return view

            manual = wait(manual_identity, "manual restored native identity", 30)
            assert native_task_starts() == starts_before_manual
            assert manual["state"]["task"]["status"] == "complete"
            assert native_executions(manual_trace), "trace missed explicit native restore"
            stages.append({
                "stage": "native-complete-manual-browser-restore",
                "previewNativeExecutions": 0, "previewNewNativeTurns": 0,
                "explicitNativeRecoveryPosts": 1, "nativeIntentConsumed": True,
                "sameNativeConversationExecutableVersion": True,
                "restoredWithoutNewModelTurn": True,
            })
            qualify_tool_free_recall(
                "native-tool-free-recall-after-manual-browser-restore",
                manual["state"]["task"]["sequence"],
            )
            stop()
            kill_owned_pane()
            wait(lambda: "+++ exited with" in manual_trace.read_text(),
                 "manual restore trace flushed", 5)
            result["manualBrowserControlPassed"] = True
        if a.pause_recording and a.goal:
            positive = len(goal_store_opens(traces[0]))
            assert positive > 0, (
                "goal store open detector missed the original active-goal runtime"
            )
            result["goalStoreOpenPositiveControl"] = positive
        if a.invalidate_checkpoint or a.checkpoint_cache_loss:
            positive = len(native_executions(traces[0]))
            assert positive > 0, "native execution detector missed the healthy baseline"
            result["nativeExecutionPositiveControl"] = positive
        result["scopedNativeContinuationPassed"] = not bool(
            a.goal_stop_status or a.pause_recording or a.invalidate_checkpoint
        )
        result["passed"] = True
        print(
            json.dumps(
                {
                    "stage": "native-checkpoint-integrity-control-passed"
                    if a.invalidate_checkpoint
                    else "native-recording-pause-control-passed"
                    if a.pause_recording
                    else "native-goal-stop-control-passed"
                    if a.goal_stop_status
                    else "native-continuation-passed",
                    "nativeID": native_id,
                }
            ),
            flush=True,
        )
    except Exception as error:
        result["error"] = type(error).__name__ + ": " + str(error)
        if controller and controller.poll() is None and session:
            try:
                save_state("failure-state")
            except Exception as diagnostic_error:  # noqa: BLE001 - preserve original failure
                result.setdefault("diagnosticErrors", []).append(
                    type(diagnostic_error).__name__
                )
        if target:
            try:
                (root / "failure-pane.private.txt").write_text(
                    tmux("capture-pane", "-p", "-S", "-250", "-t", target).stdout
                )
                os.chmod(root / "failure-pane.private.txt", 0o600)
            except Exception as diagnostic_error:  # noqa: BLE001 - preserve original failure
                result.setdefault("diagnosticErrors", []).append(
                    type(diagnostic_error).__name__
                )
        raise
    finally:
        cleanup = []
        if a.goal:
            try:
                goal = owned_goal_rpc("thread/goal/get")
                if goal and goal["status"] == "active":
                    goal = owned_goal_rpc(
                        "thread/goal/set", {"status": "paused", "origin": "automatic"}
                    )
                    assert goal["status"] == "paused"
                    result["goalCleanup"] = {"pausedOwnedUnfinishedGoal": True}
                else:
                    result["goalCleanup"] = {
                        "nativeStatus": goal["status"] if goal else None
                    }
            except Exception as error:  # noqa: BLE001 - settle remaining owned actors
                cleanup.append("owned-goal-reconciliation: " + str(error))
        try:
            stop()
        except Exception as error:  # noqa: BLE001 - settle remaining owned actors
            cleanup.append("controller: " + str(error))
        if target:
            try:
                kill_owned_pane()
            except Exception as error:  # noqa: BLE001 - settle remaining owned actors
                cleanup.append("pane: " + str(error))
        try:
            tmux("kill-server", check=False)
        except Exception as error:  # noqa: BLE001 - settle remaining owned actors
            cleanup.append("tmux: " + str(error))
        for trace in traces:
            if trace.exists():
                os.chmod(trace, 0o600)
        result["execTraces"] = [
            {"path": str(t), "sha256": hashlib.sha256(t.read_bytes()).hexdigest()}
            for t in traces
            if t.exists()
        ]
        result["ownedKilledPIDs"] = owned_killed
        result["controllerTerminal"] = (
            controller is None or controller.poll() is not None
        )
        result["cleanupErrors"] = cleanup
        if cleanup:
            result["passed"] = False
        log.close()
        (root / "result.json").write_text(json.dumps(result, indent=2))
        os.chmod(root / "result.json", 0o600)
    print(
        json.dumps({"passed": result["passed"], "receipt": str(root / "result.json")}),
        flush=True,
    )


if __name__ == "__main__":
    main()
