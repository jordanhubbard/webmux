from pathlib import Path
import hashlib,json,os,re,signal,subprocess,tempfile,time,urllib.request,shutil
repo=Path('/home/jkh/Src/webmux/.worktrees/816-tmux-binding')
output=repo/'.build/464/browser-formatted';output.mkdir(exist_ok=False)
root=Path(tempfile.mkdtemp(prefix='wmx464-ui-',dir='/tmp'));home=root/'home';(home/'config').mkdir(parents=True);(home/'data/sessions').mkdir(parents=True)
socket=root/'native.sock'
def tmux(*args):return subprocess.check_output(['tmux','-N','-S',str(socket),*args],text=True).strip()
subprocess.run(['tmux','-S',str(socket),'-f','/dev/null','new-session','-d','-s','kept','cat'],check=True)
server=tmux('display-message','-p','#{pid}');provider=tmux('display-message','-p','-t','kept:0.0','#{pane_pid}')
(home/'config/auth.yaml').write_text('auth:\n  mode: none\n  users: []\n')
(home/'config/app.yaml').write_text('app:\n  name: private external review\n  listen_host: 127.0.0.1\n  http_port: 0\n  https_port: 0\n  secure_mode: false\n  trusted_http_allowed: true\n  session_logging: {enabled: true}\n')
saved={'id':'6df50473-7bd9-40e5-ab9b-54152dfe1842','kind':'terminal','owner':'anonymous','transport':'exec','hostname':'localhost','username':'fixture','port':22,'cols':80,'rows':24,'row':0,'col':0,'state':'disconnected','title':'External review fixture','persistent':True,'exec_argv':['/bin/tmux','-S',str(socket),'attach-session','-t','kept'],'rig':{'provider':'rig','target':'kept','name':'kept','host':'localhost','runtime':'shell','project':'fixture'}}
(home/'data/sessions/sessions.yaml').write_text(json.dumps({'sessions':[saved]}))
# JSON is a YAML subset; data stays within this owned disposable application home.
process=None;streams=[];controllers=[];result={'serverPID':server,'providerPID':provider,'stages':[]}
def start(stage):
 global process
 log=output/(stage+'-server.log');stream=log.open('w');streams.append(stream)
 env=dict(os.environ);env.pop('WEBMUX_RECOVERY_SESSION',None);env.pop('WEBMUX_COORDINATION_EXPECTED_SESSION',None)
 process=subprocess.Popen([str(repo/'.build/464/webmux'),'--root',str(repo/'webmux'),'--home',str(home),'--listen','127.0.0.1:0'],stdout=stream,stderr=stream,env=env,start_new_session=True)
 controllers.append(process.pid)
 deadline=time.monotonic()+20
 while time.monotonic()<deadline:
  if process.poll() is not None:raise RuntimeError('fixture server exited: '+log.read_text()[-4000:])
  m=re.search(r'url=http://127\.0\.0\.1:([0-9]+)',log.read_text())
  if m:
   url='http://127.0.0.1:'+m[1]
   try:
    with urllib.request.urlopen(url+'/api/health',timeout=1) as response:
     if response.status==200:return url
   except Exception:pass
  time.sleep(.02)
 raise RuntimeError('owned live fixture server did not become healthy')
def stop():
 global process
 if process and process.poll() is None:
  process.send_signal(signal.SIGTERM)
  try:process.wait(timeout=12)
  except subprocess.TimeoutExpired:process.kill();process.wait(timeout=5);raise RuntimeError('fixture needed forced shutdown')
try:
 for stage in ['initial','restored']:
  url=start(stage)
  subprocess.run(['/home/jkh/Src/webmux/.build/toolchains/node/bin/node',str(repo/'.build/464/browser-check.mjs'),url,str(socket),str(output),stage],check=True,timeout=60)
  assert tmux('display-message','-p','#{pid}')==server
  assert tmux('display-message','-p','-t','kept:0.0','#{pane_pid}')==provider
  result['stages'].append(stage)
  stop()
 assert controllers[0]!=controllers[1]
 result.update(passed=True,controllers=controllers,sourceBinarySHA256=hashlib.sha256((repo/'.build/464/webmux').read_bytes()).hexdigest())
finally:
 try:stop()
 finally:
  for s in streams:s.close()
  current=tmux('display-message','-p','#{pid}')
  if current!=server:raise RuntimeError('fixture server ownership changed; retain root')
  subprocess.run(['tmux','-N','-S',str(socket),'kill-server'],check=True)
  shutil.rmtree(root)
  (output/'receipt.json').write_text(json.dumps(result,indent=2)+'\n')
print(json.dumps(result))
