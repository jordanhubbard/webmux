import base64
import hashlib
import platform
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request

results = Path(sys.argv[1])
source = Path(sys.argv[2])
opencode = shutil.which("opencode")
tmux = shutil.which("tmux")
assert opencode and tmux
state = Path(tempfile.mkdtemp(prefix="wmoc-svc-", dir="/tmp"))
home = state / "home"
home.mkdir()
tmux_root = Path(tempfile.mkdtemp(prefix="wmoc-sock-", dir="/tmp"))
config = home / "config"
shutil.copytree(source / "webmux/config.defaults", config)
with socket.socket() as reserved:
    reserved.bind(("127.0.0.1", 0))
    port = reserved.getsockname()[1]
base = f"http://127.0.0.1:{port}"
(config / "app.yaml").write_text(
    (config / "app.yaml").read_text().replace("listen_host: 0.0.0.0", "listen_host: 127.0.0.1")
    .replace("http_port: 8080", f"http_port: {port}").replace("https_port: 8443", "https_port: 0"),
)
(config / "auth.yaml").write_text("auth:\n  mode: none\n  users: []\n")
(config / "node-discovery.yaml").write_text("node_discovery:\n  browse: false\n  advertise: false\n")
password = secrets.token_hex(24)
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
env = {
    "PATH": os.environ["PATH"], "HOME": str(home), "SHELL": "/bin/bash", "TERM": "xterm-256color",
    "TMUX_TMPDIR": str(tmux_root), "WEBMUX_COORDINATION_DISABLED": "1",
    "XDG_CONFIG_HOME": str(state / "config"), "XDG_DATA_HOME": str(state / "data"),
    "XDG_CACHE_HOME": str(state / "cache"), "XDG_STATE_HOME": str(state / "state"),
    "OPENCODE_DISABLE_MODELS_FETCH": "true", "OPENCODE_SERVER_PASSWORD": password,
}

def api(path, value=None, url=base, auth=None):
    headers = {"Content-Type": "application/json"}
    if auth:
        headers["Authorization"] = "Basic " + base64.b64encode(("opencode:" + auth).encode()).decode()
    req = urllib.request.Request(url + path, None if value is None else json.dumps(value).encode(), headers)
    with opener.open(req, timeout=2) as response:
        return json.load(response)

def run_tmux(*args):
    return subprocess.check_output([tmux, *args], env=env, text=True, stderr=subprocess.PIPE, timeout=3).strip()

def poll(name, predicate, seconds=15):
    end = time.monotonic() + seconds
    last = None
    while time.monotonic() < end:
        try:
            result = predicate()
            if result:
                return result
        except (OSError, subprocess.CalledProcessError) as failure:
            last = failure
        time.sleep(.05)
    raise AssertionError(f"{name}: {last}")

def start(label):
    with (results / f"restart-{label}.log").open("xb") as log:
        process = subprocess.Popen([str(results / "webmux"), "-root", str(source / "webmux"), "-home", str(home),
                                    "-listen", f"127.0.0.1:{port}"],
                                   env=env, cwd=state, stdout=log, stderr=subprocess.STDOUT)
    controllers.append(process)
    poll("production WebMux ready", lambda: api("/api/health").get("status") == "ok" if process.poll() is None else (_ for _ in ()).throw(RuntimeError(f"controller exited {process.returncode}; see {log.name}")))
    return process

def stop(process):
    process.send_signal(signal.SIGTERM)
    assert process.wait(timeout=12) == 0

controllers = []
try:
    controller = start("before")
    session = api("/api/sessions", {"transport": "local", "hostname": "localhost",
                                    "persistent": True, "cols": 120, "rows": 28})["id"]
    target = "webmux-" + session
    pane_pid = lambda: run_tmux("display-message", "-p", "-t", target, "#{pane_pid}")
    original_pane = poll("durable shell pane ready", pane_pid)
    poll("shell startup complete", lambda: api("/api/session-recovery/" + session).get("shell_ready"))
    invocation = shlex.join([str(results/"recovery.test"), "--test-opencode-owner", opencode])
    run_tmux("send-keys", "-t", target, invocation, "Enter")

    def observe():
        text = run_tmux("capture-pane", "-p", "-t", target)
        match = re.search(r"server listening on (http://127\.0\.0\.1:\d+)", text)
        if not match:
            return None
        endpoint = match[1]
        api("/api/session", url=endpoint, auth=password)
        return endpoint

    def listener_identity(endpoint):
        listener_port = endpoint.rsplit(":", 1)[-1]
        matches = subprocess.check_output(
            ["lsof", "-t", "-nP", "-sTCP:LISTEN", "-iTCP:" + listener_port],
            text=True, stderr=subprocess.DEVNULL, timeout=3,
        ).splitlines()
        assert len(matches) == 1, "expected one process listening on the owned endpoint"
        pid = matches[0]
        birth = subprocess.check_output(["ps", "-p", pid, "-o", "lstart="], text=True, timeout=3).strip()
        assert birth
        return (pid, birth)

    original_endpoint = poll("private official backend authenticated", observe)
    original_identity = listener_identity(original_endpoint)
    stop(controller)
    api("/api/session", url=original_endpoint, auth=password)
    assert pane_pid() == original_pane, "stopping WebMux replaced the durable pane"
    replacement = start("after")
    assert replacement.pid != controller.pid
    poll("existing session restored", lambda: api("/api/sessions/" + session).get("state") == "connected")
    assert observe() == original_endpoint and pane_pid() == original_pane, "controller restart replaced backend or pane"
    assert listener_identity(original_endpoint) == original_identity, "controller restart replaced native listener process"
    run_tmux("kill-session", "-t", target)

    def stopped():
        try:
            api("/api/session", url=original_endpoint, auth=password)
        except urllib.error.URLError as error:
            return isinstance(error.reason, ConnectionRefusedError)
        return False

    poll("terminal teardown ended the official listener", stopped)
    stop(replacement)
    digest = lambda path: hashlib.sha256(Path(path).read_bytes()).hexdigest()
    print(json.dumps({
        "os": platform.system(), "architecture": platform.machine(),
        "source": subprocess.check_output(["git", "-C", str(source), "rev-parse", "HEAD"], text=True).strip(),
        "controller_sha256": digest(results / "webmux"), "owner_harness_sha256": digest(results / "recovery.test"),
        "opencode_sha256": digest(opencode),
        "controller_pid_changed": True, "durable_pane_preserved": True, "listener_pid_and_birth_preserved": True,
        "authenticated_after_controller_restart": True, "teardown_listener_refused": True,
    }))
finally:
    for process in controllers:
        if process.poll() is None:
            process.kill()
            process.wait(timeout=5)
    subprocess.run([tmux, "kill-server"], env=env, capture_output=True, timeout=4)
    shutil.rmtree(tmux_root)
    shutil.rmtree(state)
