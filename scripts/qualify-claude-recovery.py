#!/usr/bin/env python3
"""Opt-in Claude recovery check using an official CLI and a private local model.

Creates its own HOME, Claude configuration, WebMux controller and tmux server.
No user credentials, native conversations, services or settings are used.
The model requests one fixture-owned tool effect, then holds the next response
until provider loss. Recovery must reopen that exact conversation without
another model request or tool effect. A fresh user turn must retain its history.
"""

import argparse
import hashlib
import http.server
import json
import os
from pathlib import Path
import platform
import shlex
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request
import uuid


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, type=Path)
    parser.add_argument("--baseline-binary", type=Path, help="start on this prior WebMux build, then upgrade its waiting provider")
    parser.add_argument("--claude", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--browser", type=Path, help="exercise the actual Recover and shell buttons with this Chromium")
    parser.add_argument("--node", type=Path, help="Node 24 executable for --browser")
    parser.add_argument("--idle-seconds", type=float, default=8)
    args = parser.parse_args()
    if args.idle_seconds < 5:
        parser.error("--idle-seconds must observe at least five seconds")
    if bool(args.browser) != bool(args.node):
        parser.error("--browser and --node must be supplied together")
    binary, claude = args.binary.resolve(strict=True), args.claude.resolve(strict=True)
    active_binary = args.baseline_binary.resolve(strict=True) if args.baseline_binary else binary
    root = args.output.resolve()
    root.mkdir(mode=0o700)
    home, project, config, cache = [root / p for p in ("home", "project", "claude", "cache")]
    for directory in (home, project, config, cache):
        directory.mkdir(mode=0o700)
    subprocess.run(["git", "init", "--quiet", str(project)], check=True)
    control = Path(tempfile.mkdtemp(prefix="wm-cr-"))
    tmux = shutil.which("tmux")
    assert tmux, "tmux is required"
    socket_path = control / f"tmux-{os.getuid()}" / "default"
    marker = "WM_CLAUDE_RECOVERY_" + uuid.uuid4().hex
    effect = project / "committed-effect"
    program = project / "owned-tool.py"
    program.write_text("import os\nfrom pathlib import Path\n"
                       f"with Path({str(effect)!r}).open('a') as f:\n"
                       " f.write('committed\\n'); f.flush(); os.fsync(f.fileno())\n"
                       f"print({marker!r})\n")
    tool_command = shlex.join([sys.executable, str(program)])
    settings = {"permissions": {"allow": [f"Bash({tool_command})"]}}
    (config / "settings.json").write_text(json.dumps(settings))
    settings_digest = hashlib.sha256((config / "settings.json").read_bytes()).hexdigest()
    onboarding = {"hasCompletedOnboarding": True, "numStartups": 20, "theme": "dark",
                  "projects": {str(project): {"hasTrustDialogAccepted": True}}}
    for path in (home / ".claude.json", config / ".claude.json"):
        path.write_text(json.dumps(onboarding))
    phase = "initial"
    requests = []
    pending = threading.Event()
    finished = threading.Event()
    lock = threading.Lock()
    tool_id = "toolu_webmux_recovery_fixture"
    model = "claude-sonnet-4-6"

    class Provider(http.server.BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_POST(self):
            length = int(self.headers.get("Content-Length", "0"))
            if not 0 < length <= 4 << 20:
                self.send_error(413)
                return
            body = json.loads(self.rfile.read(length))
            if self.path.split("?")[0] == "/v1/messages/count_tokens":
                self.send_response(200)
                self.end_headers()
                self.wfile.write(b'{"input_tokens":9}')
                return
            if self.path.split("?")[0] != "/v1/messages":
                self.send_error(404)
                return
            with lock:
                current = phase
                requests.append({"phase": current, "body": body})
            results = [block for row in body.get("messages", []) if row.get("role") == "user"
                       for block in row.get("content", []) if isinstance(block, dict)
                       and block.get("type") == "tool_result" and block.get("tool_use_id") == tool_id
                       and marker in json.dumps(block.get("content")) and not block.get("is_error")]
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream" if body.get("stream") else "application/json")
            self.end_headers()
            message = {"id": "msg_" + uuid.uuid4().hex, "type": "message", "role": "assistant",
                       "model": model, "content": [], "stop_reason": None,
                       "usage": {"input_tokens": 9, "output_tokens": 0}}
            try:
                if not body.get("stream"):
                    message.update(content=[{"type": "text", "text": marker}], stop_reason="end_turn")
                    self.wfile.write(json.dumps(message).encode())
                    return

                def event(kind, value):
                    self.wfile.write((f"event: {kind}\ndata: " + json.dumps({"type": kind, **value}) + "\n\n").encode())
                    self.wfile.flush()

                event("message_start", {"message": message})
                if current == "pending" and results:
                    assert len(results) == 1 and effect.read_text().splitlines() == ["committed"]
                    pending.set()
                    finished.wait(90)
                    return
                if current == "pending" and not effect.exists():
                    block = {"type": "tool_use", "id": tool_id, "name": "Bash", "input": {}}
                    delta = {"type": "input_json_delta", "partial_json": json.dumps({
                        "command": tool_command, "description": "Commit one private recovery marker"})}
                    stop = "tool_use"
                else:
                    if current == "recall":
                        assert len(results) == 1, "recovered request lost the original committed result"
                    block = {"type": "text", "text": ""}
                    delta = {"type": "text_delta", "text": marker}
                    stop = "end_turn"
                event("content_block_start", {"index": 0, "content_block": block})
                event("content_block_delta", {"index": 0, "delta": delta})
                event("content_block_stop", {"index": 0})
                event("message_delta", {"delta": {"stop_reason": stop, "stop_sequence": None},
                                        "usage": {"output_tokens": 8}})
                event("message_stop", {})
            except (BrokenPipeError, ConnectionResetError):
                pass

    provider = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Provider)
    threading.Thread(target=provider.serve_forever, daemon=True).start()
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    base = f"http://127.0.0.1:{port}"
    env = {key: os.environ[key] for key in ("USER", "LOGNAME", "LANG") if key in os.environ}
    env.update(HOME=str(home), CLAUDE_CONFIG_DIR=str(config), XDG_CACHE_HOME=str(cache),
               WEBMUX_HOME=str(root / "webmux"), WEBMUX_ROOT="", WEBMUX_COORDINATION_DISABLED="1",
               WEBMUX_RECOVERY_CACHE_HOME=str(cache), TMUX_TMPDIR=str(control), SHELL="/bin/bash",
               PATH=os.pathsep.join([str(claude.parent), str(Path(tmux).parent), "/usr/bin", "/bin"]),
               TERM="xterm-256color", ANTHROPIC_AUTH_TOKEN="webmux-private-fixture-only",
               ANTHROPIC_BASE_URL=f"http://127.0.0.1:{provider.server_port}",
               ANTHROPIC_MODEL=model, DISABLE_AUTOUPDATER="1", CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC="1")
    private_config = root / "webmux/config"
    private_config.mkdir(parents=True, mode=0o700)
    (private_config / "auth.yaml").write_text("auth:\n  mode: none\n  users: []\n")
    controller = None
    target = None
    log = (root / "controller.log").open("ab")
    receipt = {"platform": platform.system().lower(), "architecture": platform.machine(),
               "claude_version": subprocess.check_output([str(claude), "--version"], text=True).strip(),
               "claude_sha256": hashlib.sha256(claude.read_bytes()).hexdigest(), "passed": False}

    def api(path, data=None, method=None):
        request = urllib.request.Request(base + path, method=method,
                                         data=json.dumps(data).encode() if data is not None else None,
                                         headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(request, timeout=35) as response:
            value = response.read()
            return json.loads(value) if value else None

    def tm(*arguments, check=True):
        return subprocess.run([tmux, "-S", str(socket_path), *arguments], env=env,
                              capture_output=True, text=True, timeout=10, check=check)

    def screen():
        return tm("capture-pane", "-p", "-t", target, "-S", "-100", check=False).stdout if target else ""

    def wait(predicate, description, seconds=35):
        deadline = time.monotonic() + seconds
        while time.monotonic() < deadline:
            try:
                value = predicate()
                if value:
                    return value
            except (OSError, ValueError, KeyError, subprocess.SubprocessError):
                pass
            time.sleep(.2)
        (root / "failure-screen.txt").write_text(screen())
        raise RuntimeError("Timed out waiting for " + description)

    def send(text):
        tm("send-keys", "-t", target, "-l", text)
        tm("send-keys", "-t", target, "Enter")

    def start():
        nonlocal controller
        controller = subprocess.Popen([str(active_binary), "-listen", f"127.0.0.1:{port}"], env=env,
                                      stdin=subprocess.DEVNULL, stdout=log, stderr=log, start_new_session=True)
        wait(lambda: api("/api/health")["status"] == "ok", "private controller")

    def stop():
        if controller and controller.poll() is None:
            controller.terminate()
            try:
                controller.wait(timeout=10)
            except subprocess.TimeoutExpired:
                controller.kill()
                controller.wait(timeout=5)

    def browser(mode):
        subprocess.run([str(args.node.resolve(strict=True)), str(Path(__file__).with_name("qualify-claude-recovery-browser.mts")),
                        base + "/", session_id, str(args.browser.resolve(strict=True)), mode, str(root)],
                       check=True, timeout=65)

    try:
        start()
        api("/api/config", {"app": {"session_logging": {"enabled": True}}}, "PUT")
        session_id = api("/api/sessions", {"transport": "local", "cols": 120, "rows": 40})["id"]
        target = "webmux-" + str(uuid.UUID(session_id))
        endpoint = "/api/session-recovery/" + session_id
        view = lambda: api(endpoint + "?view=summary")
        wait(lambda: view()["shell_ready"], "initial shell readiness")
        command = shlex.join(["claude", "--model", model, "--permission-mode", "acceptEdits",
                              "--allowedTools=Bash", "--strict-mcp-config", "--", "Remember the fixture marker."])
        send("cd " + shlex.quote(str(project)) + " && env " + shlex.quote("HOME=" + str(home)) + " " + command)
        def original_activity():
            a = (view().get("state") or {}).get("activity") or {}
            evidence = "launch-selector" if args.baseline_binary else "native-hook"
            return a if a.get("cli") == "claude" and a.get("native_evidence") == evidence and a.get("native_session_id") else None
        activity = wait(original_activity, "original Claude activity")
        wait(lambda: marker in screen(), "original completed reply")
        original = activity["native_session_id"]
        files = wait(lambda: list((config / "projects").glob("*/" + original + ".jsonl")), "original native journal")
        assert len(files) == 1
        state_file = files[0]
        phase = "pending"
        send("Commit one fixture effect, then wait for the next reply.")
        assert pending.wait(35), "the native committed tool result did not reach the held model request"
        wait(lambda: marker in state_file.read_text(), "committed native tool result")
        assert effect.read_text().splitlines() == ["committed"]
        receipt.update(session_id=session_id, native_session_id=original, native_journal=str(state_file),
                       committed_tool_result=True, original_native_hook=activity.get("native_evidence"))
        # Lose the entire original provider, then restore the saved waiting worker.
        old_processes = set()
        if args.baseline_binary:
            old_processes.add(int(tm("display-message", "-p", "-t", target, "#{pane_pid}").stdout.strip()))
            parents = [tuple(map(int, line.split())) for line in
                       subprocess.check_output(["ps", "-axo", "pid=,ppid="], text=True).splitlines()]
            while True:
                children = {pid for pid, parent in parents if parent in old_processes}
                if children <= old_processes:
                    break
                old_processes.update(children)
        tm("kill-session", "-t", "=" + target)
        wait(lambda: not view()["live"], "original provider loss")
        if old_processes:
            # Test upgrade of an established old waiter. The old release has
            # the independently reproduced late-prompt race; finish its exact
            # original process tree before creating that baseline waiter.
            def original_stopped():
                state = subprocess.run(["ps", "-p", ",".join(map(str, old_processes)), "-o", "stat="],
                                       text=True, capture_output=True, check=False)
                return all(line.strip().startswith(("Z", "X")) for line in state.stdout.splitlines())
            wait(original_stopped, "the baseline provider's original processes to stop")
        phase = "review"
        api("/api/sessions/" + session_id + "/reconnect", {}, "POST")
        waiting = wait(lambda: (v if (v := view())["waiting"] else None), "authenticated waiting worker")
        if args.baseline_binary:
            old_instance = waiting["instance"]
            stop()
            active_binary = binary
            start()
            waiting = wait(lambda: (v if (v := view())["waiting"] and v["instance"] != old_instance else None),
                           "upgraded waiting worker")
            receipt["waiting_provider_upgraded"] = True
        baseline = len(requests)
        request = {"id": str(uuid.uuid4()), "kind": "native", "confirm": True,
                   "revision": waiting["state"]["revision"], "host_revision": waiting["host_revision"],
                   "instance": waiting["instance"]}
        if args.browser:
            browser("native")
            request = json.loads((root / "native-browser.json").read_text())["posts"][0]
        else:
            assert api(endpoint, request, "POST")["outcome"] == "consumed"
        def reopened():
            current = view()
            a = (current.get("state") or {}).get("activity") or {}
            return current if (not current["waiting"] and a.get("native_evidence") == "native-hook"
                               and a.get("native_session_id") == original and a.get("shell_instance") != activity.get("shell_instance")) else None
        restored = wait(reopened, "original conversation authenticated by the replacement CLI")
        time.sleep(args.idle_seconds)
        assert len(requests) == baseline, "review silently submitted a model request"
        assert effect.read_text().splitlines() == ["committed"], "review repeated the committed tool effect"
        assert api(endpoint, request, "POST")["outcome"] == "consumed", "duplicate action lost its receipt"
        assert len(requests) == baseline, "duplicate action started work"
        receipt.update(idle_review_seconds=args.idle_seconds, idle_model_requests=0,
                       committed_effect_count=1, exact_conversation_reopened=True, duplicate_consumed_once=True)
        # A controller restart must reattach this live CLI, not create another.
        identity = tm("display-message", "-p", "-t", target, "#{pane_pid}").stdout.strip()
        stop()
        start()
        wait(lambda: view()["live"], "reattachment after controller restart")
        assert tm("display-message", "-p", "-t", target, "#{pane_pid}").stdout.strip() == identity
        assert len(requests) == baseline
        phase = "recall"
        recall_offset = state_file.stat().st_size
        send("Report the original committed marker. Do not use tools.")
        wait(lambda: len(requests) > baseline, "explicit user recall turn")
        def recalled():
            with state_file.open("rb") as stream:
                stream.seek(recall_offset)
                lines = stream.read().splitlines(keepends=True)
            for line in lines:
                if not line.endswith(b"\n"):
                    continue
                row = json.loads(line)
                message = row.get("message") or {}
                if (row.get("type") == "assistant" and row.get("sessionId") == original
                        and message.get("stop_reason") == "end_turn"
                        and any(block.get("type") == "text" and block.get("text") == marker
                                for block in message.get("content", []))):
                    return True
            return False
        wait(recalled, "fresh native assistant record recalling the marker")
        recall_requests = [row["body"] for row in requests if row["phase"] == "recall"]
        assert len(recall_requests) == 1
        results = [block for row in recall_requests[0].get("messages", []) if row.get("role") == "user"
                   for block in row.get("content", []) if isinstance(block, dict)
                   and block.get("type") == "tool_result" and block.get("tool_use_id") == tool_id
                   and marker in json.dumps(block.get("content")) and not block.get("is_error")]
        assert len(results) == 1
        assert effect.read_text().splitlines() == ["committed"]
        assert hashlib.sha256((config / "settings.json").read_bytes()).hexdigest() == settings_digest
        receipt.update(controller_restart_preserved_process=True, explicit_recall_retained_tool_result=True,
                       fresh_native_assistant_record=True, native_settings_unchanged=True)
        # A missing journal is a refusal, never a newly created conversation.
        # The separate explicit shell action must remain usable after refusal.
        tm("kill-session", "-t", "=" + target)
        wait(lambda: not view()["live"], "second provider loss")
        retained = state_file.with_suffix(".retained")
        original_bytes = state_file.read_bytes()
        state_file.rename(retained)
        phase = "missing"
        baseline = len(requests)
        api("/api/sessions/" + session_id + "/reconnect", {}, "POST")
        missing = wait(lambda: (v if (v := view())["waiting"] else None), "missing conversation waiting worker")
        if args.browser:
            browser("shell")
        else:
            failed = {"id": str(uuid.uuid4()), "kind": "native", "confirm": True,
                      "revision": missing["state"]["revision"], "host_revision": missing["host_revision"],
                      "instance": missing["instance"]}
            try:
                api(endpoint, failed, "POST")
                raise AssertionError("missing native conversation was accepted")
            except urllib.error.HTTPError as error:
                assert error.code == 400
                assert json.loads(error.read())["error"] == "the native Claude conversation is missing or belongs to a different project"
            missing = view()
            assert missing["state"]["intent"]["outcome"] == "rejected" and missing["waiting"]
            shell = {"id": str(uuid.uuid4()), "kind": "shell", "confirm": True,
                     "revision": missing["state"]["revision"], "host_revision": missing["host_revision"],
                     "instance": missing["instance"]}
            assert api(endpoint, shell, "POST")["outcome"] == "consumed"
        wait(lambda: view()["shell_ready"], "explicit shell recovery")
        assert len(requests) == baseline
        assert retained.read_bytes() == original_bytes
        retained.rename(state_file)
        receipt.update(missing_conversation_refused=True, explicit_shell_recovery=True,
                       missing_conversation_started_no_model=True, retained_journal_unchanged=True,
                       actual_browser_buttons=bool(args.browser), passed=True)
        print(json.dumps(receipt), flush=True)
    except BaseException as error:
        receipt["error"] = str(error)
        if target and controller and controller.poll() is None:
            try:
                (root / "failure-recovery.json").write_text(json.dumps(view(), indent=2))
            except (OSError, ValueError):
                pass
        (root / "failure-screen.txt").write_text(screen())
        raise
    finally:
        stop()
        tm("kill-server", check=False)
        finished.set()
        provider.shutdown()
        log.close()
        (root / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
        (root / "model-requests.json").write_text(json.dumps(requests, indent=2) + "\n")
        shutil.rmtree(control)


if __name__ == "__main__":
    main()
