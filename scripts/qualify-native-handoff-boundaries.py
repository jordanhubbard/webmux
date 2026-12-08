#!/usr/bin/env python3
"""Opt-in official Codex stop/import boundary probes; no live homes or model keys."""
import argparse
import hashlib
import http.server
import importlib.util
import json
import os
from pathlib import Path
import shlex
import signal
import subprocess
import sys
import threading
import time


WORKER = """import os, pathlib, subprocess, sys, time
root = pathlib.Path(__file__).parent
if '--launcher' in sys.argv:
    subprocess.Popen([sys.executable, __file__, '--child'], stdin=subprocess.DEVNULL,
                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                     start_new_session=True)
    raise SystemExit(0)
kind = 'child' if '--child' in sys.argv else 'main'
(root / (kind + '.pid')).write_text(str(os.getpid()))
if '--detached' in sys.argv:
    subprocess.run([sys.executable, __file__, '--launcher'], stdin=subprocess.DEVNULL,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                   start_new_session=True, check=True)
value = 0
while True:
    value += 1
    temporary = root / (kind + '.tmp')
    temporary.write_text(str(value))
    temporary.replace(root / (kind + '.progress'))
    time.sleep(.05)
"""

CONFIG = """model = "gpt-5.2"
model_provider = "fixture_mock"
approval_policy = "never"
sandbox_mode = "danger-full-access"
cli_auth_credentials_store = "file"
check_for_update_on_startup = false
[model_providers.fixture_mock]
name = "Private handoff boundary qualification"
base_url = "http://127.0.0.1:PORT/v1"
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0
[features]
plugins = false
remote_plugin = false
enable_mcp_apps = false
tool_suggest = false
recommended_plugins = false
[analytics]
enabled = false
"""


class Provider:
    def __init__(self, root, command=None):
        self.requests = []
        self.errors = []
        self.second = threading.Event()
        self.release = threading.Event()
        fixture = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                try:
                    assert self.path == '/v1/responses'
                    size = int(self.headers.get('Content-Length', 0))
                    assert 0 < size < 4 * 1024 * 1024
                    body = json.loads(self.rfile.read(size))
                    fixture.requests.append(body)
                    assert len(fixture.requests) <= 3, 'unexpected autonomous inference'
                    (root / 'synthetic-requests.json').write_text(json.dumps(fixture.requests))
                    if command is not None and len(fixture.requests) == 1:
                        item = {'type': 'function_call', 'id': 'fc_fixture_1',
                                'call_id': 'call_fixture_1', 'name': 'exec_command',
                                'arguments': json.dumps({'cmd': command, 'yield_time_ms': 1000,
                                                        'max_output_tokens': 128,
                                                        'shell': '/bin/sh', 'login': False})}
                    else:
                        if command is not None:
                            fixture.second.set()
                            assert fixture.release.wait(20), 'source control deadline'
                        item = {'type': 'message', 'id': 'msg_fixture', 'role': 'assistant',
                                'content': [{'type': 'output_text',
                                             'text': 'Owned native checkpoint boundary probe.'}]}
                    ident = 'resp_fixture_' + str(len(fixture.requests))
                    events = [{'type': 'response.created', 'response': {'id': ident}},
                              {'type': 'response.output_item.done', 'item': item},
                              {'type': 'response.completed', 'response': {'id': ident, 'usage': {
                                  'input_tokens': 17, 'output_tokens': 5, 'total_tokens': 22}}}]
                    raw = ''.join('event: ' + row['type'] + '\ndata: ' + json.dumps(row) + '\n\n'
                                  for row in events).encode()
                    self.send_response(200)
                    self.send_header('Content-Type', 'text/event-stream')
                    self.send_header('Content-Length', str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)
                except (BrokenPipeError, ConnectionResetError):
                    pass  # Expected when interrupt cancels the pending model request.
                except Exception as error:
                    fixture.errors.append(str(error))
                    self.send_error(500)

        self.server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def configure(self, home):
        (home / 'config.toml').write_text(CONFIG.replace('PORT', str(self.server.server_port)))

    def close(self):
        self.release.set()
        self.server.shutdown()
        self.server.server_close()


def initialize(native):
    native.rpc('initialize', {'clientInfo': {'name': 'webmux-handoff-fixture', 'version': '1'},
                              'capabilities': {'experimentalApi': True}})
    native.process.stdin.write(b'{"method":"initialized"}\n')
    native.process.stdin.flush()


def progress(work):
    return {p.stem: p.read_text() for p in work.glob('*.progress')}


def cleanup_owned_jobs(work, worker):
    # Native process cleanup is not our stop assertion: detached children are
    # intentionally outside it. Only this new fixture's exact executable path
    # and recorded PID may be cleaned up after the observations are retained.
    cleaned = []
    for file in work.glob('*.pid'):
        pid = int(file.read_text())
        assert pid > 1
        value = subprocess.run(['ps', '-p', str(pid), '-o', 'command='],
                               capture_output=True, text=True, timeout=3)
        if value.returncode == 0 and str(worker) in value.stdout:
            try:
                os.kill(pid, signal.SIGTERM)
            except ProcessLookupError:
                continue
            deadline = time.monotonic() + 2
            while time.monotonic() < deadline:
                check = subprocess.run(['ps', '-p', str(pid), '-o', 'command='],
                                       capture_output=True, text=True, timeout=3)
                if check.returncode or str(worker) not in check.stdout:
                    break
                time.sleep(.02)
            else:
                raise RuntimeError('owned fixture child did not exit after cleanup')
            cleaned.append(pid)
    return cleaned


def tracked_stop(root, binary, module, detached):
    home, work = root / 'source-home', root / 'source-work'
    home.mkdir(mode=0o700)
    work.mkdir(mode=0o700)
    worker = work / 'worker.py'
    worker.write_text(WORKER)
    command = shlex.join([sys.executable, str(worker)] + (['--detached'] if detached else []))
    provider = Provider(root, command)
    provider.configure(home)
    diagnostics = {}
    native = module.Native(binary, work, home, diagnostics=diagnostics)
    result = {}
    try:
        initialize(native)
        result['started'] = native.rpc('thread/start', {'cwd': str(work), 'model': 'gpt-5.2',
                                                        'approvalPolicy': 'never',
                                                        'sandbox': 'danger-full-access'})
        ident = result['started']['thread']['id']
        objective = 'Continue the owned checkpoint work unit without losing its progress.'
        result['original_goal'] = native.rpc('thread/goal/set', {
            'threadId': ident, 'objective': objective, 'status': 'paused', 'origin': 'user'})['goal']
        turn = native.rpc('turn/start', {'threadId': ident, 'input': [
            {'type': 'text', 'text': 'Run the owned checkpoint work unit.'}]})['turn']['id']
        native.rpc('thread/goal/set', {'threadId': ident, 'status': 'active', 'origin': 'user'})
        assert provider.second.wait(15), 'native command did not yield to the next model request'
        before = native.rpc('thread/backgroundTerminals/list', {'threadId': ident})
        assert before['data'] and before['nextCursor'] is None
        assert int((work / 'main.progress').read_text()) > 2
        native.rpc('thread/goal/set', {'threadId': ident, 'status': 'paused', 'origin': 'user'})
        native.rpc('turn/interrupt', {'threadId': ident, 'turnId': turn})
        after_interrupt = native.rpc('thread/backgroundTerminals/list', {'threadId': ident})
        terminations = [native.rpc('thread/backgroundTerminals/terminate', {
            'threadId': ident, 'processId': item['processId']}) for item in after_interrupt['data']]
        empty = native.rpc('thread/backgroundTerminals/list', {'threadId': ident})
        assert empty == {'data': [], 'nextCursor': None}
        goal = native.rpc('thread/goal/get', {'threadId': ident})['goal']
        assert goal['status'] == 'paused'
        assert all(goal[k] == result['original_goal'][k] for k in ['threadId', 'createdAt', 'objective'])
        result['stopped_thread'] = native.rpc('thread/read', {
            'threadId': ident, 'includeTurns': False})['thread']
        first = progress(work)
        time.sleep(.4)
        last = progress(work)
        assert first['main'] == last['main'], 'registered command still changes source progress'
        child_survived = detached and first.get('child') != last.get('child')
        if detached:
            assert child_survived, 'negative control did not establish surviving detached work'
        result.update(registered_before=len(before['data']),
                      registered_after_interrupt=len(after_interrupt['data']),
                      terminations=terminations, native_terminal_list_empty=True,
                      progress_before=first, progress_after=last,
                      registered_work_stopped=True, unmanaged_child_survived=child_survived,
                      stopped_goal=goal, synthetic_provider_requests=len(provider.requests))
    finally:
        provider.release.set()
        try:
            native.close()
        finally:
            result['owned_leftovers_cleaned'] = cleanup_owned_jobs(work, worker)
            provider.close()
            result['native_diagnostics'] = diagnostics
            (root / 'stop-details.json').write_text(json.dumps(result, indent=2))
    module.validate_native_diagnostics([diagnostics])
    assert not provider.errors, provider.errors
    return result


def restored_context(root, binary, module, source):
    home, work = root / 'destination-home', root / 'destination-work'
    home.mkdir(mode=0o700)
    work.mkdir(mode=0o700)
    original = source['stopped_thread']
    source_path = Path(original['path'])
    blob = source_path.read_bytes()
    assert len(blob) < 8 * 1024 * 1024
    # Keep the sealed checkpoint apart from the native working rollout: native
    # resume can append to its working copy. Never pass the shared blob to it.
    (root / 'sealed-checkpoint.jsonl').write_bytes(blob)
    relative = source_path.relative_to(root / 'source-home' / 'sessions')
    assert len(relative.parts) == 4 and all(p.isdigit() for p in relative.parts[:3])
    imported = home / 'sessions' / relative
    imported.parent.mkdir(parents=True, mode=0o700)
    imported.write_bytes(blob)
    checkpoint_progress = (root / 'source-work/main.progress').read_bytes()
    (work / 'main.progress').write_bytes(checkpoint_progress)
    provider = Provider(root)
    provider.configure(home)
    diagnostics = {}
    native = module.Native(binary, work, home, diagnostics=diagnostics)
    result = {}
    try:
        initialize(native)
        resumed = native.rpc('thread/resume', {'threadId': original['id'], 'path': str(imported),
                                              'cwd': str(work), 'model': 'gpt-5.2',
                                              'modelProvider': 'fixture_mock',
                                              'approvalPolicy': 'never',
                                              'sandbox': 'danger-full-access'})['thread']
        assert resumed['id'] == original['id'] and resumed['createdAt'] == original['createdAt']
        assert resumed['cwd'] == str(work)
        goal = native.rpc('thread/goal/get', {'threadId': resumed['id']})['goal']
        # This version keeps goal/accounting in a separate store. A rollout
        # import alone cannot claim to preserve them or reset the original goal.
        assert goal is None, 'requalify native goal import semantics'
        assert not provider.requests, 'import unexpectedly started native inference'
        assert native.rpc('thread/backgroundTerminals/list', {
            'threadId': resumed['id']}) == {'data': [], 'nextCursor': None}
        native.rpc('turn/start', {'threadId': resumed['id'], 'input': [{
            'type': 'text', 'text': 'Imported checkpoint fixture; return the fixed acknowledgement.'}]})
        end = time.monotonic() + 15
        while time.monotonic() < end:
            current = native.rpc('thread/read', {'threadId': resumed['id'], 'includeTurns': False})
            if provider.requests and current['thread']['status']['type'] == 'idle':
                break
            time.sleep(.1)
        assert len(provider.requests) == 1, 'expected one explicit native continuation request'
        assert 'Run the owned checkpoint work unit.' in json.dumps(provider.requests[0].get('input', []))
        assert source_path.read_bytes() == blob, 'destination wrote original source checkpoint'
        assert (root / 'source-work/main.progress').read_bytes() == checkpoint_progress
        result.update(thread_id_preserved=True, thread_created_at_preserved=True,
                      destination_cwd_applied=True, imported_goal_absent=True,
                      original_input_in_native_request=True, source_bytes_preserved=True,
                      checkpoint_sha256=hashlib.sha256(blob).hexdigest(),
                      synthetic_provider_requests=len(provider.requests))
    finally:
        native.close()
        provider.close()
        result['native_diagnostics'] = diagnostics
        (root / 'restore-details.json').write_text(json.dumps(result, indent=2))
    module.validate_native_diagnostics([diagnostics])
    assert not provider.errors, provider.errors
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--owner-fixture', required=True, action='store_true')
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--evidence', type=Path, required=True)
    parser.add_argument('--mode', choices=['tracked', 'detached', 'restore'], required=True)
    args = parser.parse_args()
    assert sys.platform in ['darwin', 'linux']
    assert args.binary.is_absolute() and args.binary.is_file()
    assert args.evidence.is_absolute() and not args.evidence.exists()
    binary = args.binary.resolve()
    version = subprocess.check_output([str(binary), '--version'], text=True, timeout=5).strip()
    assert version == 'codex-cli 0.174.0', 'requalify other native versions'
    os.umask(0o077)
    args.evidence.mkdir(mode=0o700)
    spec = importlib.util.spec_from_file_location('native_diagnostics',
                                                 Path(__file__).with_name('native-process-diagnostics.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    report = {'version': version, 'binary_sha256': hashlib.sha256(binary.read_bytes()).hexdigest(),
              'mode': args.mode, 'real_provider_calls': 0, 'production_sessions_modified': False,
              'scope': 'Native stop and copied-rollout boundary probes, not complete migration acceptance.'}
    try:
        source = tracked_stop(args.evidence, str(binary), module, args.mode == 'detached')
        report['stop'] = {k: source[k] for k in ['registered_before', 'registered_after_interrupt',
                                               'terminations', 'native_terminal_list_empty',
                                               'registered_work_stopped', 'unmanaged_child_survived']}
        if args.mode == 'restore':
            restored = restored_context(args.evidence, str(binary), module, source)
            report['restore'] = {k: v for k, v in restored.items() if k != 'native_diagnostics'}
        report['passed'] = True
    except Exception as error:
        report.update(passed=False, error=str(error))
        raise
    finally:
        (args.evidence / 'receipt.json').write_text(json.dumps(report, indent=2) + '\n')
        print(json.dumps(report))


if __name__ == '__main__':
    main()
