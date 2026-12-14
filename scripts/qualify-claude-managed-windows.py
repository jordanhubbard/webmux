from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import threading
import time
import uuid

root = Path(sys.argv[1]).resolve(strict=True)
assert re.fullmatch(r'wm1333-[0-9a-f]{32}', root.name)
assert sys.argv[2] in ('legacy', 'review', 'hooks-disabled')
native_id = str(uuid.uuid4())
marker = 'WM_ORIGINAL_WORK_' + uuid.uuid4().hex
resume = 'WM_USER_INPUT_AFTER_RECOVER'
model = 'claude-sonnet-4-6'
case = root / sys.argv[2]
case.mkdir()
home, project = case / 'home', case / 'project'
config = home / '.claude'
config.mkdir(parents=True)
project.mkdir()
for onboarding in (home / '.claude.json', config / '.claude.json'):
    onboarding.write_text(json.dumps({'hasCompletedOnboarding':True,'numStartups':20,'projects':{key:{'hasTrustDialogAccepted':True} for key in {str(project),project.as_posix(),str(project).lower(),project.as_posix().lower()}}}))

held = threading.Event()
release = threading.Event()
resumed = threading.Event()
opening = threading.Event()
lock = threading.Lock()
requests = []
def user_strings(messages):
    strings = []
    for message in messages:
        if message.get('role') != 'user':
            continue
        content = message.get('content')
        if isinstance(content, str):
            strings.append(content)
        elif isinstance(content, list):
            strings += [entry.get('text', '') for entry in content if entry.get('type') == 'text']
    return strings

class Provider(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        data = json.loads(self.rfile.read(int(self.headers.get('Content-Length', 0))))
        if self.path.startswith('/v1/messages/count_tokens'):
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b'{"input_tokens":8}')
            return
        if not self.path.startswith('/v1/messages'):
            self.send_error(404)
            return
        messages = data.get('messages', [])
        users = user_strings(messages)
        new_prompt = opening.is_set()
        marker_count = sum(item.count(marker) for item in users)
        stream = data.get('stream') is True
        state = ('resume' if new_prompt else ('original' if marker_count else 'auxiliary')) if stream else 'non-stream'
        with lock:
            requests.append({'phase': state, 'markerCount': marker_count, 'toolSchemas': len(data.get('tools', [])), 'maxTokens': data.get('max_tokens')})
            n = len(requests)
        if not stream:
            self.send_response(200)
            self.send_header('Content-Type','application/json')
            self.end_headers()
            self.wfile.write(json.dumps({'id':f'msg_aux_{n}','type':'message','model':model,'role':'assistant','content':[{'type':'text','text':'Fixture working title'}],'stop_reason':'end_turn','usage':{'input_tokens':8,'output_tokens':3}}).encode())
            return
        def emit(event, **fields):
            payload = json.dumps({'type': event, **fields})
            self.wfile.write(('event: '+event+'\ndata: '+payload+'\n\n').encode())
            self.wfile.flush()
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()
        try:
            emit('message_start', message={'id':f'msg_fixture_{n}','type':'message','model':model,'role':'assistant','content':[],'usage':{'input_tokens':8,'output_tokens':0}})
            if state == 'original':
                held.set()
                release.wait(35)
                return
            emit('content_block_start', index=0, content_block={'type':'text','text':''})
            emit('content_block_delta', index=0, delta={'type':'text_delta','text':'WM_RESUMED_REPLY' if new_prompt else 'WM_AUXILIARY'})
            emit('content_block_stop', index=0)
            emit('message_delta', delta={'stop_reason':'end_turn','stop_sequence':None}, usage={'output_tokens':5})
            emit('message_stop')
            if new_prompt:
                resumed.set()
        except (BrokenPipeError, ConnectionResetError):
            pass

server = ThreadingHTTPServer(('127.0.0.1', 0), Provider)
threading.Thread(target=server.serve_forever, daemon=True).start()
env = {k:v for k,v in os.environ.items() if not k.startswith(('CLAUDE_', 'ANTHROPIC_')) and k not in ('TMUX', 'TMUX_PANE')}
env.update(HOME=str(home), USERPROFILE=str(home), APPDATA=str(home/'AppData'/'Roaming'), LOCALAPPDATA=str(home/'AppData'/'Local'), CLAUDE_CONFIG_DIR=str(config), ANTHROPIC_AUTH_TOKEN='private-loopback-only',
           ANTHROPIC_BASE_URL=f'http://127.0.0.1:{server.server_port}', ANTHROPIC_MODEL=model,
           DISABLE_AUTOUPDATER='1', CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1')

cli = root / 'package' / 'claude.exe'
helper = root / 'qualify-claude-review.exe'
env.update(WEBMUX_RECOVERY_SESSION=str(uuid.uuid4()), WEBMUX_RECOVERY_KEY=uuid.uuid4().hex,
           WEBMUX_RECOVERY_INSTANCE=uuid.uuid4().hex, WEBMUX_RECOVERY_CACHE_HOME=str(case/'host-state'))
env['PATH'] = str(cli.parent) + os.pathsep + env['PATH']
proc = None

def start(args):
    global proc
    command = [*map(str, (helper, 'pty', project)), *args]
    proc = subprocess.Popen(command, cwd=project, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    output = []
    current = proc
    trust_sent.clear()
    def read():
        import codecs
        decoder = codecs.getincrementaldecoder('utf-8')(errors='replace')
        while data := current.stdout.read1(4096):
            output.append(decoder.decode(data))
        output.append(decoder.decode(b'', final=True))
    threading.Thread(target=read,daemon=True).start()
    return output

def terminal_text(output):
    content = re.sub(r'\x1b\][^\x07]*(?:\x07|\x1b\\)', '', ''.join(output))
    return re.sub(r'\x1b\[[0-?]*[ -/]*[@-~]', '', content)

def wait(predicate, label, output, seconds=24):
    deadline = time.monotonic()+seconds
    while time.monotonic()<deadline:
        if predicate():
            return
        time.sleep(.1)
    display = terminal_text(output)
    compact = ''.join(display.split())
    with lock:
        phases = {label: sum(row['phase']==label for row in requests) for label in ('original', 'resume', 'non-stream')}
    print(json.dumps({'fixtureFailure': label, 'terminalExit': proc.poll(), 'ownedTrustPrompt': 'Yes,Itrustthisfolder' in compact,
                      'readyMarker': '/effort' in compact, 'originalVisible': marker in compact,
                      'noMatch': 'not found' in display or 'No session' in display, 'requestCounts': phases}))
    raise RuntimeError(label)

def stop():
    if proc is not None and proc.poll() is None:
        proc.stdin.close()
        try:
            proc.wait(timeout=8)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=5)
            raise RuntimeError('the owned terminal did not stop')

def write(text):
    proc.stdin.write(text.encode('utf-8'))
    proc.stdin.flush()

def ready(output):
    text = terminal_text(output)
    compact = ''.join(text.split())
    if 'Yes,Itrustthisfolder' in compact and not trust_sent.is_set():
        trust_sent.set()
        if '>No,exit' in compact or '❯No,exit' in compact:
            write('\x1b[40;80;0;1;0;1_')
            time.sleep(.25)
        write('\x1b[13;28;13;1;0;1_')
        return False
    return any(token in compact for token in ('/effort','Try"','modeon(shift+tabtocycle)'))

trust_sent=threading.Event()
def send(text):
    for char in text:
        write(f'\x1b[0;0;{ord(char)};1;0;1_')
    write('\x1b[13;28;13;1;0;1_')

extra=['--permission-mode','plan','--tools','','--strict-mcp-config']
try:
    initial = case/'initial-receipt'
    command = {'type':'command','command':str(helper),'args':['initial-receipt',native_id,str(initial)],'timeout':10}
    settings = {'hooks':{'SessionStart':[{'matcher':'startup','hooks':[command]}]}}
    output = start([str(cli),'--settings',json.dumps(settings),'--session-id',native_id,*extra])
    def initial_ready():
        visible_prompt = ready(output)
        return initial.exists() and (visible_prompt or time.time()-initial.stat().st_mtime>=1)
    wait(initial_ready,'initial conversation did not acknowledge SessionStart',output,seconds=28)
    send(marker)
    assert held.wait(20), 'original Windows model request did not start'
    exact_journal=lambda: next(config.glob('projects/*/'+native_id+'.jsonl'),None)
    wait(lambda:exact_journal() and marker in exact_journal().read_text(encoding='utf-8'),'original Windows prompt missing',output)
    journal=exact_journal()
    time.sleep(.75)
    stop()
    release.set()
    opening.set()
    action = sys.argv[2]
    if action == 'hooks-disabled':
        assert os.environ.get('RUNNER_ENVIRONMENT') == 'github-hosted'
        policy = Path(os.environ['WEBMUX_CLAUDE_TEST_POLICY'])
        assert policy == Path(os.environ['ProgramFiles'])/'ClaudeCode'/'managed-settings.json'
        settings = json.loads(policy.read_text(encoding='utf-8-sig'))
        assert settings == {'env':{'CLAUDE_CODE_RESUME_INTERRUPTED_TURN':'1'}}
        settings['disableAllHooks'] = True
        policy.write_text(json.dumps(settings),encoding='utf-8')
    launch = [str(helper), 'review', native_id]
    if action == 'legacy':
        launch = [str(cli), '--settings', json.dumps({'env':{'CLAUDE_CODE_RESUME_INTERRUPTED_TURN':'0'}}), '--resume', native_id, *extra]
    output = start(launch)
    def expected_activity(predicate):
        ready(output)
        return predicate()

    def verified():
        receipt = subprocess.run([str(helper),'review-receipt',native_id],env=env,
                                 capture_output=True,text=True,timeout=3,check=True)
        return receipt.stdout.strip()=='verified'

    result = {'architecture': env['PROCESSOR_ARCHITECTURE'], 'mode': action}
    if action == 'legacy':
        wait(lambda:expected_activity(resumed.is_set),
             'managed native launch never reached the model', output, seconds=24)
        with lock:
            result['automaticRequests'] = sum(item['phase']=='resume' for item in requests)
            assert any(row['phase']=='resume' and row['markerCount']==1 for row in requests), result
        assert result['automaticRequests'] == 1, result
    elif action == 'hooks-disabled':
        # Interactive recovery allows two minutes for a native startup prompt.
        # With all hooks disabled, WebMux cannot authenticate either startup or resume.
        def refused():
            display = ''.join(terminal_text(output).split())
            return proc.poll() is not None and (
                'Claudedidnotfinishstarting' in display
                or 'Claudedidnotreopentheoriginalconversation' in display
            )

        wait(lambda:expected_activity(refused),
             'helper did not decline unconfirmed recovery', output, seconds=145)
        assert not verified(), 'hooks-disabled recovery published a signed native receipt'
        with lock:
            result['automaticRequests'] = sum(item['phase']=='resume' for item in requests)
        assert result['automaticRequests'] == 0, result
        result['refusedWithoutReceipt'] = True
    else:
        wait(lambda:expected_activity(verified),'the authenticated native resume receipt did not arrive',output,seconds=28)
        time.sleep(32)
        with lock:
            result['automaticRequests'] = sum(item['phase']=='resume' for item in requests)
        assert result['automaticRequests'] == 0 and proc.poll() is None, result
        send(resume)
        wait(lambda:resume in journal.read_text(encoding='utf-8'),
             'explicit input did not reach the original journal', output)
        assert resumed.wait(12), 'explicit input never reached the loopback model'
        result['originalJournalAcceptedExplicitInput'] = True
    (case/'result.json').write_text(json.dumps(result))
    print(json.dumps(result))
finally:
    release.set()
    stop()
    server.shutdown()
    server.server_close()
