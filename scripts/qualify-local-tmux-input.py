#!/usr/bin/env python3
"""Exercise early input through an owned Linux WebMux local terminal and tmux.

Requires an explicitly selected backend, tmux and Node. The private tmux wrapper
holds attach before exec and measures queued PTY input, without reading it.
No operator configuration, session, credentials or installed tool is changed.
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
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, required=True)
    parser.add_argument("--tmux", type=Path, required=True)
    parser.add_argument("--tmux-libraries", type=Path)
    parser.add_argument("--node", type=Path, required=True)
    parser.add_argument("--repo", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--expect", choices=["lost", "delivered"], required=True)
    args = parser.parse_args()
    if sys.platform != "linux":
        parser.error(
            "Linux PTY queued-byte control; other native platforms remain separate"
        )
    root = args.output.resolve()
    root.mkdir(parents=True, mode=0o700, exist_ok=False)
    binary = args.binary.resolve(strict=True)
    tmux = args.tmux.resolve(strict=True)
    node = args.node.resolve(strict=True)
    repo = args.repo.resolve(strict=True)
    home = root / "app"
    shutil.copytree(repo / "webmux/config.defaults", home / "config")
    (home / "config/auth.yaml").write_text("auth:\n  mode: none\n  users: []\n")
    user = root / "user"
    user.mkdir()
    (user / ".bashrc").write_text("PS1='owned-canary> '\n")
    tools = root / "bin"
    tools.mkdir()
    private = Path(tempfile.mkdtemp(prefix="wm-input-"))
    tmux_socket = private / "tmux.sock"
    wrapper = tools / "tmux"
    libraries = (
        str(args.tmux_libraries.resolve(strict=True)) if args.tmux_libraries else None
    )
    wrapper.write_text(f"""#!{sys.executable}
import array,fcntl,json,os,sys,termios,time
from pathlib import Path
root=Path({str(root)!r})
if sys.argv[1:2]==['attach-session']:
 (root/'attach-entered').write_text('ready')
 end=time.monotonic()+10
 while not (root/'release-attach').exists():
  if time.monotonic()>end:sys.exit(92)
  time.sleep(.01)
 queued=array.array('i',[0])
 fcntl.ioctl(0,termios.FIONREAD,queued,True)
 (root/'pty-queued-bytes.json').write_text(json.dumps({{'bytes':queued[0]}}))
env=os.environ.copy()
libraries={libraries!r}
if libraries:env['LD_LIBRARY_PATH']=libraries
os.execve({str(tmux)!r},[{str(tmux)!r},'-S',{str(tmux_socket)!r},'-f','/dev/null',*sys.argv[1:]],env)
""")
    wrapper.chmod(0o700)
    env = {
        k: v
        for k, v in os.environ.items()
        if not k.startswith(("WEBMUX_", "MAC_", "CODEX_"))
        and k not in ("TMUX", "TMUX_PANE", "ENV", "BASH_ENV")
    }
    env.update(
        HOME=str(user),
        WEBMUX_HOME=str(home),
        WEBMUX_ROOT=str(repo / "webmux"),
        XDG_CACHE_HOME=str(root / "cache"),
        XDG_CONFIG_HOME=str(root / "config"),
        WEBMUX_COORDINATION_DISABLED="1",
        TMUX_TMPDIR=str(private),
        SHELL="/bin/bash",
        PATH=str(tools) + os.pathsep + env["PATH"],
    )
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    base = "http://127.0.0.1:" + str(port)
    controller = client = None
    session = None
    result = {
        "scope": "Owned Linux actual local launcher, PTY, tmux and public terminal WebSocket. Controlled pre-attach input timing; not full original hosted/browser authentication, other platforms or release acceptance.",
        "expected": args.expect,
        "binarySHA256": hashlib.sha256(binary.read_bytes()).hexdigest(),
        "tmuxSHA256": hashlib.sha256(tmux.read_bytes()).hexdigest(),
        "harnessSHA256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
        "passed": False,
    }
    log = (root / "controller.private.log").open("wb")
    client_log = (root / "viewer.private.log").open("wb")

    def wait(predicate, label, seconds=10):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            if controller and controller.poll() is not None:
                raise RuntimeError("owned controller exited before " + label)
            try:
                value = predicate()
                if value:
                    return value
            except (OSError, ValueError):
                pass
            time.sleep(0.02)
        raise RuntimeError("timed out: " + label)

    def api(path, data=None, method=None):
        request = urllib.request.Request(
            base + path,
            data=None if data is None else json.dumps(data).encode(),
            method=method,
            headers={"Content-Type": "application/json"},
        )
        with urllib.request.urlopen(request, timeout=5) as response:
            raw = response.read()
            return json.loads(raw) if raw else None

    try:
        controller = subprocess.Popen(
            [str(binary), "-listen", "127.0.0.1:" + str(port)],
            env=env,
            stdin=subprocess.DEVNULL,
            stdout=log,
            stderr=log,
        )
        wait(lambda: api("/api/health").get("status") == "ok", "owned server healthy")
        session = api("/api/sessions", {"transport": "local", "cols": 100, "rows": 30})[
            "id"
        ]
        wait(
            lambda: (root / "attach-entered").exists(),
            "actual owned attach reached controlled boundary",
        )
        marker = root / "effect"
        command = "printf qualified > " + shlex.quote(str(marker)) + "\r"
        viewer = root / "viewer.mjs"
        viewer.write_text("""import fs from 'node:fs';
const [url,command,root]=process.argv.slice(2);
const ws=new WebSocket(url);
const phases=[];
ws.onopen=()=>{ws.send(JSON.stringify({type:'input',data:command}));fs.writeFileSync(root+'/input-sent','sent');};
ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.type==='status')phases.push({type:m.type,state:m.state});};
ws.onclose=()=>{fs.writeFileSync(root+'/viewer-phases.json',JSON.stringify(phases));process.exit(0);};
const timer=setInterval(()=>{if(fs.existsSync(root+'/close-viewer')){clearInterval(timer);ws.close();}},20);
setTimeout(()=>{console.error('owned viewer deadline');process.exit(93);},15000).unref();
""")
        client = subprocess.Popen(
            [
                str(node),
                str(viewer),
                base.replace("http:", "ws:") + "/api/term/" + session,
                command,
                str(root),
            ],
            env=env,
            stdout=client_log,
            stderr=client_log,
        )
        wait(lambda: (root / "input-sent").exists(), "owned viewer sent input")
        # Let the existing bounded writer reach the controlled native boundary.
        time.sleep(0.2)
        (root / "release-attach").write_text("release")
        queued = wait(
            lambda: json.loads((root / "pty-queued-bytes.json").read_text()),
            "queued-byte measurement",
        )
        result["preAttachPTYBytes"] = queued["bytes"]
        end = time.monotonic() + 5
        while time.monotonic() < end and not marker.exists():
            time.sleep(0.02)
        result["effectDelivered"] = (
            marker.exists() and marker.read_text() == "qualified"
        )
        if args.expect == "lost":
            assert queued["bytes"] > 0 and not result["effectDelivered"], result
        else:
            assert queued["bytes"] == 0 and result["effectDelivered"], result
        result["passed"] = True
    except Exception as error:
        result["error"] = type(error).__name__ + ": " + str(error)
        raise
    finally:
        (root / "release-attach").write_text("cleanup-release")
        (root / "close-viewer").write_text("close")
        if client:
            try:
                client.wait(timeout=5)
            except subprocess.TimeoutExpired:
                client.kill()
                client.wait()
            result["viewerTerminal"] = client.poll() is not None
        if session and controller and controller.poll() is None:
            try:
                api("/api/sessions/" + session, method="DELETE")
            except OSError as error:
                result["sessionCleanupError"] = type(error).__name__
        if controller:
            controller.terminate()
            try:
                controller.wait(timeout=15)
            except subprocess.TimeoutExpired:
                controller.kill()
                controller.wait()
                result["controllerCleanupForced"] = True
            result["controllerTerminal"] = controller.poll() is not None
        cleanup = subprocess.run(
            [str(wrapper), "kill-server"],
            check=False,
            env=env,
            capture_output=True,
            timeout=5,
        )
        result["ownedTmuxCleanupExit"] = cleanup.returncode
        log.close()
        client_log.close()
        (root / "result.json").write_text(json.dumps(result, indent=2) + "\n")
        print(json.dumps(result))


if __name__ == "__main__":
    main()
