#!/usr/bin/env python3
"""Opt-in disposable native Claude peer qualification; never uses user auth/jobs."""
import argparse
import hashlib
import http.server
import json
import os
import pathlib
import socket
import stat
import struct
import sys
import subprocess
import tempfile
import threading
import time
import uuid


def qualify(binary, mode, client_binary=None, interactive=False, state='busy'):
    with tempfile.TemporaryDirectory(prefix='wm-claude-peer-') as directory:
        root = pathlib.Path(directory)
        home, config, work, runtime = [root / name for name in ('home', 'config', 'work', 'run')]
        for path in (home, config, work, runtime):
            path.mkdir(mode=0o700)
        release, reached = threading.Event(), threading.Event()
        bodies, receipts, output = [], [], []
        lock = threading.Lock()
        marker = 'WEBMUX_PEER_' + uuid.uuid4().hex
        session_id = str(uuid.uuid4())

        class Provider(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                size = int(self.headers.get('Content-Length', 0))
                if size < 0 or size > 2 * 1024 * 1024:
                    self.send_error(413)
                    return
                body = json.loads(self.rfile.read(size))
                if self.path.split('?')[0] == '/v1/messages/count_tokens':
                    raw = b'{"input_tokens":8}'
                    self.send_response(200)
                    self.send_header('Content-Type', 'application/json')
                    self.end_headers()
                    self.wfile.write(raw)
                    return
                if self.path.split('?')[0] != '/v1/messages':
                    self.send_error(404)
                    return
                with lock:
                    bodies.append(body)
                    first_request = len(bodies) == 1
                reached.set()
                if not release.wait(25):
                    self.send_error(504)
                    return
                message = {'id': 'msg_fixture', 'type': 'message', 'role': 'assistant',
                           'model': 'fixture-model', 'content': [], 'stop_reason': None,
                           'stop_sequence': None, 'usage': {'input_tokens': 8, 'output_tokens': 0}}
                events = [
                    ('message_start', {'type': 'message_start', 'message': message}),
                    ('content_block_start', {'type': 'content_block_start', 'index': 0,
                                             'content_block': {'type': 'text', 'text': ''}}),
                    ('content_block_delta', {'type': 'content_block_delta', 'index': 0,
                                             'delta': {'type': 'text_delta', 'text': 'FIXTURE_DONE'}}),
                    ('content_block_stop', {'type': 'content_block_stop', 'index': 0}),
                    ('message_delta', {'type': 'message_delta', 'delta': {'stop_reason': 'end_turn',
                                      'stop_sequence': None}, 'usage': {'output_tokens': 3}}),
                    ('message_stop', {'type': 'message_stop'}),
                ]
                if state == 'shell' and first_request:
                    # A bounded background Bash job produces Claude's actual
                    # shell state. No user shell command or live job is used.
                    events = [
                        ('message_start', {'type': 'message_start', 'message': message}),
                        ('content_block_start', {'type': 'content_block_start', 'index': 0,
                            'content_block': {'type': 'tool_use', 'id': 'toolu_fixture', 'name': 'Bash', 'input': {}}}),
                        ('content_block_delta', {'type': 'content_block_delta', 'index': 0,
                            'delta': {'type': 'input_json_delta', 'partial_json': json.dumps({
                                'command': 'sleep 4', 'run_in_background': True,
                                'description': 'Disposable bounded native-state fixture'})}}),
                        ('content_block_stop', {'type': 'content_block_stop', 'index': 0}),
                        ('message_delta', {'type': 'message_delta', 'delta': {'stop_reason': 'tool_use',
                            'stop_sequence': None}, 'usage': {'output_tokens': 20}}),
                        ('message_stop', {'type': 'message_stop'}),
                    ]
                self.send_response(200)
                self.send_header('Content-Type', 'text/event-stream')
                self.end_headers()
                try:
                    for event, data in events:
                        self.wfile.write(('event: ' + event + '\ndata: ' + json.dumps(data) + '\n\n').encode())
                    self.wfile.flush()
                except (BrokenPipeError, ConnectionResetError):
                    pass

        provider = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Provider)
        threading.Thread(target=provider.serve_forever, daemon=True).start()
        env = {key: os.environ[key] for key in ('PATH', 'USER', 'LOGNAME', 'LANG', 'TERM') if key in os.environ}
        env.update(HOME=str(home), CLAUDE_CONFIG_DIR=str(config), XDG_RUNTIME_DIR=str(runtime),
                   ANTHROPIC_API_KEY='webmux-disposable-provider-only',
                   ANTHROPIC_BASE_URL='http://127.0.0.1:' + str(provider.server_port),
                   CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1',
                   CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY='1', CLAUDE_CODE_DISABLE_TERMINAL_TITLE='1')
        args = [binary]
        if not interactive:
            args += ['--print', '--verbose', '--input-format', 'stream-json', '--output-format', 'stream-json']
        args += ['--model', 'fixture-model', '--tools', 'Bash' if state == 'shell' else '', '--strict-mcp-config',
                 '--mcp-config', '{"mcpServers":{}}', '--setting-sources', '', '--session-id', session_id,
                 '--settings', json.dumps({'crossSessionInbound': mode})]
        if state == 'shell':
            args += ['--allowedTools', 'Bash(sleep 4)']
        master = None
        if interactive:
            import errno
            import fcntl
            import pty
            import termios
            # Only this disposable workspace is trusted. No live Claude home,
            # permission bypass, model credential or tool access is inherited.
            setup = {'hasCompletedOnboarding': True, 'theme': 'dark',
                     'projects': {str(work): {'hasTrustDialogAccepted': True}}}
            for parent in (home, config):
                (parent / '.claude.json').write_text(json.dumps(setup))
            env['TERM'] = 'xterm-256color'
            args += ['--', 'Disposable protocol fixture. Reply with FIXTURE_DONE.']
            master, slave = pty.openpty()
            fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack('HHHH', 40, 140, 0, 0))
            try:
                process = subprocess.Popen(args, cwd=work, env=env, stdin=slave, stdout=slave,
                                           stderr=slave, umask=0o077, start_new_session=True)
            except BaseException:
                os.close(master)
                raise
            finally:
                os.close(slave)

            def drain():
                while True:
                    try:
                        chunk = os.read(master, 65536)
                    except OSError as error:
                        if error.errno == errno.EIO:
                            return  # Linux PTYs signal EOF after the child exits.
                        raise
                    if not chunk:
                        return
                    output.append(chunk.decode(errors='replace'))
        else:
            process = subprocess.Popen(args, cwd=work, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                       stderr=subprocess.STDOUT, text=True, umask=0o077)

            def drain():
                output.extend(process.stdout)

        reader = threading.Thread(target=drain, daemon=True)
        reader.start()
        inbox = None
        client_process = None
        try:
            if not interactive:
                process.stdin.write(json.dumps({'type': 'user', 'message': {'role': 'user',
                                    'content': 'Disposable protocol fixture. Reply with FIXTURE_DONE.'}}) + '\n')
                process.stdin.flush()
            approved_fixture_key = False
            deadline = time.monotonic() + 20
            while not reached.wait(0.1) and time.monotonic() < deadline:
                if interactive and not approved_fixture_key and 'ANTHROPIC_API_KEY' in ''.join(output):
                    # Approve only the synthetic key in this isolated PTY.
                    os.write(master, b'\x1b[A\r')
                    approved_fixture_key = True
            if not reached.is_set():
                raise RuntimeError('isolated worker did not reach provider; exit=' + str(process.poll()) +
                                   '; output=' + ''.join(output)[-2500:])
            entry = config / 'sessions' / (str(process.pid) + '.json')
            for _ in range(50):
                if entry.exists():
                    break
                time.sleep(0.05)
            metadata = json.loads(entry.read_text())
            if state != 'busy':
                release.set()
                deadline = time.monotonic() + 8
                while time.monotonic() < deadline:
                    metadata = json.loads(entry.read_text())
                    if metadata.get('status') == state:
                        break
                    time.sleep(0.05)
                if metadata.get('status') != state:
                    raise RuntimeError('Disposable conversation did not reach requested state ' + state +
                                       '; actual=' + str(metadata.get('status')))
            assert metadata['pid'] == process.pid and metadata['sessionId'] == session_id
            target = pathlib.Path(metadata['messagingSocketPath'])
            info = target.stat()
            assert info.st_uid == os.geteuid() and stat.S_ISSOCK(info.st_mode)
            assert stat.S_IMODE(info.st_mode) == 0o600
            key_hash = hashlib.sha256(str(target.resolve()).encode()).hexdigest()
            key_file = config / 'sessions' / (str(process.pid) + '.' + key_hash + '.key')
            key = json.loads(key_file.read_text())
            assert key['procStart'] == metadata['procStart']
            assert stat.S_IMODE(key_file.stat().st_mode) == 0o600
            reply = target.parent / ('wm-' + uuid.uuid4().hex[:10] + '.sock')
            inbox = socket.socket(socket.AF_UNIX)
            inbox.bind(str(reply))
            os.chmod(reply, 0o600)
            inbox.listen(4)
            inbox.settimeout(0.25)
            msg_id = 'cc-msg-' + uuid.uuid4().hex
            frame = {'msgV': 1, 'msg_id': msg_id, 'type': 'user', 'session_id': session_id,
                     'priority': 'next', 'from': 'uds:' + str(reply), 'message': {'role': 'user',
                     'content': '<cross-session-message from-name="WebMux qualification">' + marker +
                                ': preserve the disposable task scope.</cross-session-message>'}}
            if client_binary:
                client_env = {key: env[key] for key in ('PATH', 'USER', 'LOGNAME', 'LANG') if key in env}
                client_env.update(WEBMUX_CLAUDE_FIXTURE='owner-fixture', WEBMUX_CLAUDE_FIXTURE_ROOT=str(root),
                                  WEBMUX_CLAUDE_CONFIG_DIR=str(config), WEBMUX_CLAUDE_SESSION_ID=session_id,
                                  WEBMUX_CLAUDE_MARKER=marker)
                if os.environ.get('WEBMUX_NATIVE_NO_REPOSITORY') == '1':
                    client_env['WEBMUX_NATIVE_NO_REPOSITORY'] = '1'
                if os.environ.get('WEBMUX_NATIVE_PENDING_ADVICE') == '1':
                    client_env['WEBMUX_NATIVE_PENDING_ADVICE'] = '1'
                client_process = subprocess.Popen([client_binary, '-test.run', '^TestNativePeerIsolatedExecutable$',
                                                   '-test.v', '-test.timeout', '20s'], env=client_env,
                                                  stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
                deadline = time.monotonic() + 8
                while not (root / 'go-send-ready.json').exists():
                    if client_process.poll() is not None or time.monotonic() > deadline:
                        raise RuntimeError('Go native sender did not admit input: ' + client_process.communicate(timeout=2)[0] + '; native metadata=' + json.dumps({k: metadata.get(k) for k in ('kind', 'entrypoint', 'version', 'peerProtocol', 'status', 'procStart', 'pidDomain')}))
                    time.sleep(0.05)
                ready = json.loads((root / 'go-send-ready.json').read_text())
                marker = ready.get('marker', marker)
            else:
                with socket.socket(socket.AF_UNIX) as connection:
                    connection.settimeout(2)
                    connection.connect(str(target))
                    connection.sendall((json.dumps({'type': 'auth', 'token': key['peerToken']}) + '\n' +
                                        json.dumps(frame) + '\n').encode())
                    connection.shutdown(socket.SHUT_WR)
            release.set()
            seen, journal = False, []
            deadline = time.monotonic() + 8
            while time.monotonic() < deadline:
                try:
                    client, _ = inbox.accept()
                    with client:
                        credentials = client.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, struct.calcsize('3i'))
                        peer_pid, peer_uid, _ = struct.unpack('3i', credentials)
                        if peer_pid != process.pid or peer_uid != os.geteuid():
                            raise RuntimeError('receipt source differs from isolated native worker')
                        client.settimeout(1)
                        raw = client.recv(65536)
                        for line in raw.splitlines():
                            value = json.loads(line)
                            if value.get('type') != 'auth':
                                receipts.append({k: v for k, v in value.items() if k not in ('token', 'key', 'auth')})
                except socket.timeout:
                    pass
                with lock:
                    seen = any(marker in json.dumps(body.get('messages', [])) for body in bodies)
                for path in (config / 'projects').rglob(session_id + '.jsonl'):
                    journal = [json.loads(line) for line in path.read_text().splitlines() if marker in line]
                if mode == 'accept' and seen and journal:
                    break
                if mode != 'accept' and any(r.get('action') == 'peer_message_status' for r in receipts):
                    break
            result = {'mode': mode, 'interactive': interactive, 'state_before_input': metadata.get('status'),
                      'requested_state': state, 'kind': metadata.get('kind'),
                      'entrypoint': metadata.get('entrypoint'), 'version': metadata.get('version'), 'protocol': metadata.get('peerProtocol'),
                      'provider_calls': len(bodies), 'native_provider_saw_input': seen,
                      'native_journal_matches': len(journal), 'journal_fields': [list(row) for row in journal],
                      'journal_records': journal, 'receipts': receipts, 'socket_write_only_is_ack': False}
            if client_process:
                client_output, _ = client_process.communicate(timeout=15)
                result.update(client_returncode=client_process.returncode, client_output=client_output)
            return result
        finally:
            release.set()
            if client_process and client_process.poll() is None:
                client_process.terminate()
                try:
                    client_process.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    client_process.kill()
                    client_process.wait(timeout=3)
            process.terminate()
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=5)
            if inbox:
                inbox.close()
            provider.shutdown()
            provider.server_close()
            reader.join(timeout=2)
            if master is not None:
                os.close(master)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True)
    parser.add_argument('--owner-fixture', action='store_true', required=True)
    parser.add_argument('--client-binary', help='absolute opt-in Go test executable')
    parser.add_argument('--interactive', action='store_true', help='qualify a real interactive PTY instead of print mode')
    parser.add_argument('--mode', choices=('accept', 'hold', 'refuse'), default='accept')
    parser.add_argument('--state', choices=('busy', 'idle', 'shell'), default='busy',
                        help='native phase to establish before sending session-bound advice')
    args = parser.parse_args()
    if not sys.platform.startswith('linux'):
        parser.error('this qualification currently supports Linux only')
    binary = pathlib.Path(args.binary)
    if not binary.is_absolute() or not binary.is_file():
        parser.error('pin an absolute native executable')
    if args.client_binary and (args.mode != 'accept' or not pathlib.Path(args.client_binary).is_absolute()):
        parser.error('Go transport qualification requires accept and an absolute test executable')
    if args.state != 'busy' and (not args.interactive or args.mode != 'accept'):
        parser.error('idle/shell qualification requires an interactive accepting disposable conversation')
    result = qualify(str(binary), args.mode, args.client_binary, args.interactive, args.state)
    consumed_records = [row for row in result['journal_records']
                        if row.get('type') in (('user', 'attachment') if args.interactive else ('user',))]
    if args.mode == 'accept':
        passed = result['native_provider_saw_input'] and len(consumed_records) == 1 and result.get('client_returncode', 0) == 0
    else:
        statuses = {row.get('status') for row in result['receipts']}
        expected = {'held'} if args.mode == 'hold' else {'denied', 'expired'}
        passed = not result['native_provider_saw_input'] and not consumed_records and bool(statuses & expected)
    result['passed'] = passed
    print(json.dumps(result))
    return 0 if passed else 1


if __name__ == '__main__':
    raise SystemExit(main())
