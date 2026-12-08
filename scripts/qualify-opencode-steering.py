#!/usr/bin/env python3
"""Qualify official OpenCode 2.4.1 inbox steering with a loopback model.

This exercises the native API only. It does not qualify the WebMux adapter,
terminal rendering, recovery, or production enrollment. No user credentials
are loaded and no paid model request is made.
"""

import argparse
import base64
import hashlib
import http.server
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
import tempfile
import threading
import time
import urllib.error
import urllib.request


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def qualify(binary, evidence):
    version = subprocess.check_output([binary, '--version'], text=True, timeout=10).strip()
    require(version == 'opencode v2.4.1', 'This control is qualified for OpenCode 2.4.1 only')
    requests = []
    first_request = threading.Event()
    release_first = threading.Event()

    class Model(http.server.BaseHTTPRequestHandler):
        def log_message(self, *_args):
            pass

        def do_POST(self):
            length = int(self.headers['Content-Length'])
            require(length <= 2 * 1024 * 1024, 'Fixture request exceeded limit')
            body = json.loads(self.rfile.read(length))
            requests.append({'path': self.path, 'body': body})
            if len(requests) == 1:
                first_request.set()
                require(release_first.wait(timeout=15), 'Steering admission deadline')
            require(body.get('stream'), 'Expected native streaming model request')
            self.send_response(200)
            self.send_header('Content-Type', 'text/event-stream')
            self.end_headers()
            for delta, finish in [({'role': 'assistant', 'content': 'fixture response'}, None), ({}, 'stop')]:
                chunk = {
                    'id': 'chatcmpl-fixture', 'object': 'chat.completion.chunk',
                    'created': 1, 'model': 'fixture',
                    'choices': [{'index': 0, 'delta': delta, 'finish_reason': finish}],
                }
                self.wfile.write(('data: ' + json.dumps(chunk) + '\n\n').encode())
            self.wfile.write(b'data: [DONE]\n\n')
            self.wfile.flush()

    model = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Model)
    model_thread = threading.Thread(target=model.serve_forever, daemon=True)
    model_thread.start()
    process = None
    try:
        with tempfile.TemporaryDirectory(prefix='wm-opencode-steer-') as directory:
            home = Path(directory)
            home.chmod(0o700)
            password = secrets.token_hex(32)
            with socket.socket() as probe:
                probe.bind(('127.0.0.1', 0))
                port = probe.getsockname()[1]
            # An allowlist prevents inherited provider credentials or agent
            # configuration from reaching this disposable native server.
            env = {
                'PATH': os.path.dirname(binary) + ':/usr/bin:/bin',
                'HOME': str(home), 'XDG_CONFIG_HOME': str(home / 'config'),
                'XDG_DATA_HOME': str(home / 'data'),
                'XDG_CACHE_HOME': str(home / 'cache'),
                'XDG_STATE_HOME': str(home / 'state'),
                'OPENCODE_CONFIG_DIR': str(home / 'config/opencode'),
                'OPENCODE_PASSWORD': password,
                'OPENCODE_SERVER_PASSWORD': password,
                'OPENCODE_DISABLE_MODELS_FETCH': 'true',
                'NO_PROXY': '127.0.0.1,localhost', 'TERM': 'dumb',
            }
            config = {
                'model': 'fixture/coder',
                'providers': {'fixture': {
                    'name': 'WebMux isolated fixture',
                    'package': '@opencode/ai/providers/openai-compatible',
                    'settings': {'baseURL': f'http://127.0.0.1:{model.server_port}/v1'},
                    'models': {'coder': {
                        'modelID': 'fixture',
                        'capabilities': {'tools': False, 'input': ['text'], 'output': ['text']},
                        'limit': {'context': 32768, 'output': 1024},
                    }},
                }},
            }
            (home / 'opencode.json').write_text(json.dumps(config))
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

            def request(path, method='GET', data=None, authenticated=True):
                headers = {'Content-Type': 'application/json'}
                if authenticated:
                    headers['Authorization'] = 'Basic ' + base64.b64encode(
                        ('opencode:' + password).encode()).decode()
                req = urllib.request.Request(
                    f'http://127.0.0.1:{port}{path}', headers=headers, method=method,
                    data=json.dumps(data).encode() if data is not None else None,
                )
                try:
                    with opener.open(req, timeout=4) as response:
                        return response.status, json.loads(response.read() or b'null')
                except urllib.error.HTTPError as error:
                    return error.code, json.loads(error.read() or b'null')

            def post(path, data):
                status, response = request(path, 'POST', data)
                require(status == 200, f'Native operation refused: {path} ({status})')
                return response['data']

            with (home / 'server.log').open('wb') as log:
                process = subprocess.Popen(
                    [binary, 'serve', '--hostname', '127.0.0.1', '--port', str(port)],
                    env=env, cwd=home, stdin=subprocess.DEVNULL,
                    stdout=log, stderr=log, start_new_session=True,
                )
                try:
                    for _ in range(150):
                        require(process.poll() is None, 'Official server exited before readiness')
                        try:
                            if request('/api/info')[0] == 200:
                                break
                        except (OSError, ValueError):
                            pass
                        time.sleep(0.1)
                    else:
                        raise RuntimeError('Native server readiness deadline')
                    require(request('/api/info', authenticated=False)[0] == 401,
                            'Unauthenticated request was admitted')
                    session = post('/api/session', {'title': 'WebMux inbox controls'})
                    sid = session['id']
                    path = f'/api/session/{sid}/synthetic'
                    payload = {
                        'text': 'WebMux isolated advice control',
                        'description': 'WebMux evaluator', 'delivery': 'steer',
                        'resume': False, 'metadata': {'source': 'webmux-1094'},
                    }
                    item = post(path, payload)
                    require(post(path, {**payload, 'id': item['id']}) == item,
                            'Duplicate native operation changed its receipt')
                    other = post('/api/session', {'title': 'Unrelated negative control'})
                    cross_status, _ = request(f"/api/session/{other['id']}/synthetic", 'POST',
                                              {**payload, 'id': item['id']})
                    require(cross_status == 409, 'Cross-session message ID accepted')
                    kind_status, _ = request(f'/api/session/{sid}/prompt', 'POST',
                                             {'id': item['id'], 'text': payload['text'], 'resume': False})
                    require(kind_status == 409, 'Cross-kind message ID accepted')
                    status, inbox = request(f'/api/session/{sid}/inbox')
                    require(status == 200 and inbox['data'] == [item], 'Inbox readback differs')
                    require(not requests, 'Non-resuming admission unexpectedly called a model')
                    active = post('/api/session', {'title': 'WebMux model consumption control'})
                    active_id = active['id']
                    post(f'/api/session/{active_id}/prompt', {'text': 'Initial fixture task. Respond briefly.'})
                    require(first_request.wait(timeout=10), 'Initial native model request missing')
                    marker = 'WEBMUX_NATIVE_STEER_' + secrets.token_hex(8)
                    require(marker not in json.dumps(requests[0]), 'Advice appeared before admission')
                    admitted = post(f'/api/session/{active_id}/synthetic', {
                        'text': marker, 'description': 'WebMux independent evaluator', 'delivery': 'steer',
                    })
                    release_first.set()
                    for _ in range(100):
                        if any(marker in json.dumps(row) for row in requests[1:]):
                            break
                        time.sleep(0.1)
                    else:
                        raise RuntimeError('Native steering absent from subsequent model request')
                    result = {
                        'official_version': version,
                        'binary_sha256': hashlib.sha256(Path(binary).read_bytes()).hexdigest(),
                        'unauthenticated_refused': True, 'duplicate_same_receipt': True,
                        'cross_session_refused': cross_status, 'cross_kind_refused': kind_status,
                        'inbox_readback_verified': True, 'non_resuming_admission_model_calls': 0,
                        'active_session_preserved': admitted['sessionID'] == active_id,
                        'original_request_has_advice': False, 'subsequent_request_has_advice': True,
                        'model_requests_observed': len(requests), 'webmux_adapter_qualified': False,
                        'tui_rendering_qualified': False,
                    }
                finally:
                    release_first.set()
                    if process.poll() is None:
                        process.terminate()
                        try:
                            process.wait(timeout=10)
                        except subprocess.TimeoutExpired:
                            process.kill()
                            process.wait(timeout=5)
            if evidence:
                with open(evidence, 'x', encoding='utf-8') as output:
                    os.chmod(evidence, 0o600)
                    json.dump(result, output, indent=2)
                    output.write('\n')
            return result
    finally:
        release_first.set()
        model.shutdown()
        model.server_close()
        model_thread.join(timeout=5)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', default=shutil.which('opencode'))
    parser.add_argument('--evidence', type=Path, help='Create a new private JSON receipt; never overwrite')
    args = parser.parse_args()
    require(args.binary is not None, 'Install the official OpenCode 2.4.1 binary first')
    print(json.dumps(qualify(os.path.abspath(args.binary), args.evidence), indent=2))


if __name__ == '__main__':
    main()
