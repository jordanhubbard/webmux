// Opt-in actual application/UI qualification with isolated protected homes.
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import net from 'node:net';
import { spawn, spawnSync, type ChildProcess } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { parseArgs } from 'node:util';
import { chromium, expect } from '@playwright/test';
import argon2 from 'argon2';
import * as yaml from 'js-yaml';
import { discoveryFixtureFamily, fixtureHostPort } from './discovery-fixture-endpoints.mts';
import { discoveryPeerTarget, ownedPeerAuditPython } from './discovery-fixture-peer.mts';

const { values } = parseArgs({ options: {
  output: { type: 'string' }, peer: { type: 'string' },
  'local-bind': { type: 'string' }, 'remote-bind': { type: 'string' },
  'local-interface': { type: 'string' }, 'remote-interface': { type: 'string' },
  'ip-family': { type: 'string' },
  'peer-platform': { type: 'string' },
  'manual-peer-fallback': { type: 'boolean', default: false },
  'duplicate-host': { type: 'boolean', default: false },
  'spoofed-announcement': { type: 'boolean', default: false },
  'changed-node-proof': { type: 'boolean', default: false },
  'migration-after-refresh': { type: 'boolean', default: false },
  lifecycle: { type: 'boolean', default: false },
} });
const output = values.output, peer = values.peer;
const localBind = values['local-bind'], remoteBind = values['remote-bind'];
if (!output || !path.isAbsolute(output) || !peer || !/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/.test(peer)
  || !localBind || !remoteBind) {
  throw new Error('Require --output FRESH_ABSOLUTE_DIRECTORY --peer AUTHORIZED_NATIVE_ARM64_SSH_HOST --local-bind RECEIVER_LAN_IP --remote-bind CONTROLLER_LAN_IP');
}
const peerTarget = discoveryPeerTarget(values['peer-platform']);
const ipFamily = discoveryFixtureFamily(values['ip-family'], localBind, remoteBind);
const manualPeerFallback = values['manual-peer-fallback'];
const duplicateHost = values['duplicate-host'];
const spoofedAnnouncement = values['spoofed-announcement'];
const migrationAfterRefresh = values['migration-after-refresh'];
if (spoofedAnnouncement && (migrationAfterRefresh || manualPeerFallback || duplicateHost || values.lifecycle || values['changed-node-proof'])) {
  throw new Error('Spoofed-announcement qualification is a separate scenario; do not combine it with other scenario modes');
}
if (migrationAfterRefresh && (!values.lifecycle || manualPeerFallback || duplicateHost || values['changed-node-proof'])) {
  throw new Error('Migration-after-refresh control requires --lifecycle and no other scenario mode');
}
if (duplicateHost && (manualPeerFallback || values.lifecycle || values['changed-node-proof'])) {
  throw new Error('Duplicate-host qualification is a separate scenario; do not combine it with other scenario modes');
}
if (manualPeerFallback && (values.lifecycle || values['changed-node-proof'])) {
  throw new Error('Manual-peer fallback is a separate scenario; do not combine it with lifecycle or changed-node proof');
}
if (!((process.platform === 'darwin' && process.arch === 'arm64') || (process.platform === 'linux' && process.arch === 'x64'))) {
  throw new Error('Native macOS ARM64 or Linux x86_64 primary required');
}
const receiverTarget = { role: 'receiver', goos: process.platform, goarch: process.arch === 'arm64' ? 'arm64' : 'amd64' };
const controllerTarget = { role: 'controller', goos: peerTarget.goos, goarch: peerTarget.goarch };
const receiverLabel = process.platform === 'darwin' ? 'macOS ARM64' : 'Linux x86_64';

process.umask(0o077);
fs.mkdirSync(output, { mode: 0o700 });
const root = path.resolve(import.meta.dirname, '../..');
const quote = (s: string) => `'${s.replaceAll("'", "'\\''")}'`;
const sshArgs = ['-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes', '-o', 'ConnectTimeout=5'];
const sha = (data: string | Buffer) => createHash('sha256').update(data).digest('hex');
function run(program: string, args: string[], input?: string, cwd = root, timeout = 120_000): string {
  const r = spawnSync(program, args, { cwd, input, encoding: 'utf8', timeout, maxBuffer: 8 * 1024 * 1024 });
  if (r.error) throw r.error;
  if (r.status !== 0) throw new Error(`${program} exited ${r.status}: ${r.stderr.slice(-2000)}`);
  return r.stdout.trim();
}
// Python payload indentation is independent of JavaScript block nesting.
const remote = (code: string, input?: unknown) => run('ssh', [...sshArgs, peer!, 'python3 -c '+quote(code)], input === undefined ? undefined : JSON.stringify(input), root, 20_000);
function inventory() {
  return Object.fromEntries(run('git', ['ls-files', '-z']).split('\0').filter(Boolean).map(name => {
    const full = path.join(root, name);
    return [name, sha(fs.lstatSync(full).isSymbolicLink() ? 'symlink:'+fs.readlinkSync(full) : fs.readFileSync(full))];
  }));
}
const revision = run('git', ['rev-parse', 'HEAD']);
if (run('git', ['status', '--porcelain'])) throw new Error('Commit the qualifier before native qualification');
const sourcesBefore = inventory();
const checks: string[] = [];
const receipt: Record<string, unknown> = { passed: false, revision, sourcesBefore, checks,
  changedNodeProof: values['changed-node-proof'],
  lifecycle: values.lifecycle,
  manualPeerFallback,
  duplicateHost,
  spoofedAnnouncement,
  migrationAfterRefresh,
  ipFamily,
  peerPlatform: `${peerTarget.goos}-${peerTarget.goarch}`,
  scope: 'Actual protected cmd/webmux processes and browser enrollment; isolated homes and owned process-local fixture certificate trust. Not installed-service, OS trust or real-agent/MAC acceptance.' };
const passed = (name: string) => { checks.push(name); console.log(`PASS ${name}`); };
const fallbackSnapshots: unknown[] = [];
const fallbackEvidence: Record<string, unknown> = { snapshots: fallbackSnapshots };
if (manualPeerFallback) receipt.manualPeerFallbackEvidence = fallbackEvidence;
const duplicateEvidence: Record<string, unknown> = {};
if (duplicateHost) receipt.duplicateHostEvidence = duplicateEvidence;
const unavailableDiscoveryMessage = 'Network discovery unavailable; manually configured peers remain available';
function child(program: string, args: string[], log: string, env = process.env) {
  const fd = fs.openSync(path.join(output!, log), 'a', 0o600);
  try {
    const p = spawn(program, args, { env, stdio: ['pipe', fd, fd] });
    p.on('error', error => { receipt.spawnError = error.message; });
    return p;
  } finally { fs.closeSync(fd); }
}
async function stop(p: ChildProcess | undefined) {
  if (!p?.pid || p.exitCode !== null || p.signalCode !== null) return;
  const ended = new Promise<void>(resolve => p.once('exit', () => resolve()));
  p.kill('SIGTERM');
  const timer = setTimeout(() => p.kill('SIGKILL'), 5000);
  try { await ended; } finally { clearTimeout(timer); }
}
async function freePort(bind: string) {
  const s = net.createServer();
  await new Promise<void>((resolve, reject) => { s.once('error', reject); s.listen(0, bind, resolve); });
  const port = (s.address() as net.AddressInfo).port;
  await new Promise<void>((resolve, reject) => s.close(error => error ? reject(error) : resolve()));
  return port;
}
type Directory = { servers: Array<{ id: string; url: string; identity?: { node_id: string; owner: string; tls_key_sha256: string } }> };
type Candidate = { claimed_id: string; host: string; address: string; port: number; tls: boolean; last_seen: string; expires: string };
const localHome = path.join(output, 'receiver-home');
const missingMacWorkerName = '.qualification-mac-worker-absent.json';
const missingMacWorkerConfig = (home: string) => path.join(home, 'config', missingMacWorkerName);
const receiverImage = path.join(output, 'receiver-webmux');
const controllerImage = path.join(output, 'controller-webmux');
let remoteRoot = '', localProcess: ChildProcess | undefined, duplicateProcess: ChildProcess | undefined, spoofedProcess: ChildProcess | undefined, remoteProcess: ChildProcess | undefined, tunnel: ChildProcess | undefined;
let browser: Awaited<ReturnType<typeof chromium.launch>> | undefined;
let token = '', controllerURL = '';
const localEnv: NodeJS.ProcessEnv = Object.fromEntries(['PATH','HOME','TMPDIR','LANG','TZ'].flatMap(k => process.env[k] ? [[k, process.env[k]]] : []));
// Node-policy socket assertions must not count the independent MAC browser.
// Explicitly select an absent, owned worker config: the supported worker path
// fails closed without browsing or reading a real worker credential.
localEnv.WEBMUX_MAC_WORKER_CONFIG = missingMacWorkerConfig(localHome);
const macIsolationObservations: unknown[] = [];
receipt.macFixtureIsolation = { mode: 'explicit-missing-owned-worker-config', observations: macIsolationObservations };
const launcher = `import os,sys,json,pathlib,subprocess,hashlib
p=json.load(sys.stdin);r=pathlib.Path(p['root']);b=r/'webmux'
assert hashlib.sha256(b.read_bytes()).hexdigest()==p['sha256']
h=r/'home';(h/'config').mkdir(parents=True,exist_ok=True)
worker=h/'config'/${JSON.stringify(missingMacWorkerName)}
assert p['env']['WEBMUX_MAC_WORKER_CONFIG']==str(worker) and not worker.exists() and not worker.is_symlink()
for n,v in p['files'].items():
 f=h/'config'/n
 if not f.exists():f.write_text(v);f.chmod(0o600)
env={k:v for k,v in os.environ.items() if k in ('PATH','HOME','TMPDIR','LANG','TZ')}
env.update(p['env']);env.update(WEBMUX_HOME=str(h),WEBMUX_ROOT='',SSL_CERT_FILE=str(h/'config'/'fixture-ca.pem'))
with (r/'server.log').open('ab') as log:
 child=subprocess.Popen([str(b)],env=env,stdin=subprocess.DEVNULL,stdout=log,stderr=subprocess.STDOUT)
 (r/'pid').write_text(str(child.pid));sys.exit(child.wait())`;
const tlsDiagnostic = String.raw`package main
import("context";"crypto/tls";"encoding/json";"net";"os";"runtime";"time")
func probe(host,address string) (string,string) {
 ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
 d:=tls.Dialer{NetDialer:&net.Dialer{},Config:&tls.Config{MinVersion:tls.VersionTLS12,ServerName:host,NextProtos:[]string{"http/1.1"}}}
 c,e:=d.DialContext(ctx,"tcp",address);if e!=nil{return e.Error(),""};remote:=c.RemoteAddr().String();c.Close();return "ok",remote
}
func main(){
 host,ip,port:=os.Args[1],os.Args[2],os.Args[3]
 ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
 addresses,e:=net.DefaultResolver.LookupIPAddr(ctx,host)
 hostStatus,_:=probe(host,net.JoinHostPort(host,port));directStatus,directRemote:=probe(host,net.JoinHostPort(ip,port))
 result:=map[string]any{"os":runtime.GOOS,"arch":runtime.GOARCH,"lookup_addresses":addresses,"hostname_tls":hostStatus,"direct_address_tls":directStatus,"direct_remote_address":directRemote}
 if e!=nil{result["lookup_error"]=e.Error()};json.NewEncoder(os.Stdout).Encode(result)
}
`;
async function stopRemote() {
  if (!remoteProcess || !remoteRoot) return;
  remote(`import signal,time
${ownedPeerAuditPython}
r=pathlib.Path(json.load(sys.stdin)['root']);pid=int((r/'pid').read_text());exe=(r/'webmux').resolve(strict=True)
for sig in (signal.SIGTERM,signal.SIGKILL):
 try:
  actual=peer_executable(pid)
  if actual is None:break
  if actual!=exe:raise RuntimeError('owned executable mismatch')
  os.kill(pid,sig)
 except (ProcessLookupError,FileNotFoundError):break
 for _ in range(50):
  if peer_executable(pid) is None:break
  time.sleep(.1)
 else:continue
 break`, { root: remoteRoot });
  await stop(remoteProcess);
  remoteProcess = undefined;
}
async function api(endpoint: string, method = 'GET', body?: unknown) {
  return fetch(controllerURL+'/api'+endpoint, { method, headers: { Authorization: 'Bearer '+token, 'Content-Type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(5000) });
}
async function requireMacFixtureIsolation(phase: string) {
  let state: { connection?: string; discovered?: boolean } = {};
  await expect.poll(async () => {
    const response = await api('/mac/bridge'); expect(response.status).toBe(200);
    state = await response.json() as { connection?: string; discovered?: boolean };
    return state.connection;
  }, { timeout: 5000 }).toBe('configuration_invalid');
  expect(state.discovered).toBe(false);
  macIsolationObservations.push({ phase, state });
}
async function directory() {
  const r = await api('/server-directory'); expect(r.status).toBe(200); return await r.json() as Directory;
}
async function unavailableDiscovery(phase: string) {
  const response = await api('/discovered-nodes'); expect(response.status).toBe(200);
  const view = await response.json() as { policy: { browse: boolean; advertise: boolean }; started: boolean; error: string; candidates: Candidate[] };
  expect(view.policy).toMatchObject({ browse: true, advertise: false });
  expect(view.started).toBe(false);
  expect(view.error).toBe(unavailableDiscoveryMessage);
  expect(view.candidates).toEqual([]);
  const udpSockets = JSON.parse(remote(`${ownedPeerAuditPython}
r=pathlib.Path(json.load(sys.stdin)['root'])
print(json.dumps(owned_peer_udp(r)))`, { root: remoteRoot }));
  expect(udpSockets).toEqual([]);
  fallbackSnapshots.push({ phase, view, udpSockets });
  return true;
}
try {
  const native = JSON.parse(remote(`import os,json;print(json.dumps({'kernel':os.uname().sysname,'machine':os.uname().machine}))`));
  expect(native).toEqual({ kernel: peerTarget.kernel, machine: peerTarget.machine });
  receipt.remoteRuntime = native;
  const unavailableInterface = manualPeerFallback ? 'wm-no-' + randomBytes(3).toString('hex') : '';
  if (manualPeerFallback) {
    const absent = JSON.parse(remote(`import json,socket,sys
p=json.load(sys.stdin);print(json.dumps(not any(name==p['name'] for _,name in socket.if_nameindex())))`, { name: unavailableInterface }));
    expect(absent).toBe(true);
    fallbackEvidence.generatedInterfaceVerifiedAbsent = true;
  }
  run('npm', ['run', 'build', '--workspace=frontend'], undefined, path.join(root, 'webmux'));
  receipt.localRuntime = { kernel: os.type(), machine: os.machine(), arch: process.arch };
  receipt.binaryTargets = { receiver: receiverTarget, controller: controllerTarget };
  for (const target of [receiverTarget, controllerTarget]) {
    run('go', ['run', './cmd/build', '-goos', target.goos, '-goarch', target.goarch, '-o', path.join(output, target.role+'-webmux')], undefined, path.join(root, 'webmux/server'));
  }
  receipt.binarySHA256 = { receiver: sha(fs.readFileSync(receiverImage)), controller: sha(fs.readFileSync(controllerImage)) };
  const spoofedImage = path.join(output, 'spoofed-endpoint');
  if (spoofedAnnouncement) {
    run('go', ['test', '-c', '-o', spoofedImage, './internal/discovery'], undefined, path.join(root, 'webmux/server'));
    receipt.spoofedEndpointSHA256 = sha(fs.readFileSync(spoofedImage));
  }
  fs.writeFileSync(path.join(output,'tls-diagnostic.go'),tlsDiagnostic);
  const diagnosticBuild=spawnSync('go',['build','-trimpath','-o',path.join(output,'tls-diagnostic'),path.join(output,'tls-diagnostic.go')],{env:{...process.env,GOOS:peerTarget.goos,GOARCH:peerTarget.goarch,CGO_ENABLED:'0'},encoding:'utf8',timeout:120_000});
  fs.writeFileSync(path.join(output,'tls-diagnostic-build.log'),diagnosticBuild.stdout+diagnosticBuild.stderr);
  if(diagnosticBuild.error)throw diagnosticBuild.error;
  if(diagnosticBuild.status!==0)throw new Error('Native TLS diagnostic build failed; retain private log');
  const diagnosticHash=sha(fs.readFileSync(path.join(output,'tls-diagnostic')));receipt.diagnosticSHA256=diagnosticHash;
  const prepared = JSON.parse(remote(`import os,tempfile,json,pathlib,socket
base=pathlib.Path.home()/'.cache'/'webmux';base.mkdir(exist_ok=True)
r=tempfile.mkdtemp(prefix='discovered-app-',dir=base);os.chmod(r,0o700)
s=socket.socket(socket.AF_INET6 if ${ipFamily}==6 else socket.AF_INET,socket.SOCK_STREAM);s.bind((${JSON.stringify(remoteBind)},0));port=s.getsockname()[1]
tls_port=8443
if ${peerTarget.goos === 'darwin' ? 'True' : 'False'}:
 other=socket.socket(socket.AF_INET6 if ${ipFamily}==6 else socket.AF_INET,socket.SOCK_STREAM);other.bind((${JSON.stringify(remoteBind)},0));tls_port=other.getsockname()[1];other.close()
s.close()
print(json.dumps({'root':r,'port':port,'tls_port':tls_port}))`)) as { root: string; port: number; tls_port: number };
  remoteRoot = prepared.root;
  if (!/^\/[A-Za-z0-9_./-]+\/discovered-app-[A-Za-z0-9_]+$/.test(remoteRoot)) throw new Error('Unexpected owned remote path');
  receipt.remoteRoot = remoteRoot;
  run('scp', ['-B', ...sshArgs, controllerImage, `${peer}:${remoteRoot}/webmux`]);
  run('scp', ['-B', ...sshArgs, path.join(output, 'tls-diagnostic'), `${peer}:${remoteRoot}/tls-diagnostic`]);
  const httpPort = await freePort(localBind), tlsPort = await freePort(localBind), movedPort = await freePort(localBind), forward = await freePort('127.0.0.1');
  const password = randomBytes(24).toString('hex'), grant = randomBytes(32).toString('hex');
  const nodeID = randomBytes(16).toString('hex'), controllerID = randomBytes(16).toString('hex');
  const duplicateID = duplicateHost ? randomBytes(16).toString('hex') : '';
  expect(new Set([nodeID, controllerID, ...(duplicateHost ? [duplicateID] : [])]).size).toBe(duplicateHost ? 3 : 2);
  let duplicatePort = 0, duplicateHTTP = 0;
  const auth = yaml.dump({ auth: { mode: 'local', users: [{ username: 'qualifier', password_hash: await argon2.hash(password), admin: true }] } });
  const defaults = Object.fromEntries(fs.readdirSync(path.join(root, 'webmux/config.defaults'), { withFileTypes: true }).filter(e => e.isFile()).map(e => [e.name,fs.readFileSync(path.join(root,'webmux/config.defaults',e.name),'utf8')]));
  const app = (bind: string, http: number, tls: number) => {
    const data = yaml.load(defaults['app.yaml']) as { app: Record<string, unknown> };
    Object.assign(data.app, { listen_host: bind, http_port: http, https_port: tls }); return yaml.dump(data);
  };
  fs.mkdirSync(path.join(localHome,'config/tls'), { recursive: true, mode: 0o700 });
  const hostname = os.hostname().replace(/\.local$/, '')+'.local';
  const certConfig = path.join(output,'certificate.cnf');
  fs.writeFileSync(certConfig, `[req]\nprompt=no\ndistinguished_name=dn\nx509_extensions=extensions\n[dn]\nCN=WebMux isolated native application\n[extensions]\nbasicConstraints=critical,CA:TRUE\nkeyUsage=critical,digitalSignature,keyCertSign\nextendedKeyUsage=serverAuth\nsubjectAltName=IP:${localBind},DNS:${hostname}\n`);
  run('openssl', ['req','-x509','-newkey','rsa:2048','-nodes','-days','1','-config',certConfig,'-keyout',path.join(localHome,'config/tls/key.pem'),'-out',path.join(localHome,'config/tls/cert.pem')]);
  let fixtureCA = fs.readFileSync(path.join(localHome,'config/tls/cert.pem'),'utf8');
  if (spoofedAnnouncement) {
    run('openssl', ['req','-x509','-newkey','rsa:2048','-nodes','-days','1','-config',certConfig,
      '-keyout',path.join(output,'spoofed-key.pem'),'-out',path.join(output,'spoofed-cert.pem')]);
    expect(sha(fs.readFileSync(path.join(output,'spoofed-key.pem'))))
      .not.toBe(sha(fs.readFileSync(path.join(localHome,'config/tls/key.pem'))));
    // Trust only these disposable fixture certificates in the controller
    // process. The adversary is valid for the hostname but lacks the pinned key.
    fixtureCA += fs.readFileSync(path.join(output,'spoofed-cert.pem'),'utf8');
  }
  const receiverFiles = { ...defaults, 'auth.yaml': auth, 'app.yaml': app(localBind,httpPort,tlsPort), 'macos-setup.yaml':'skipped: true\n',
    'node-discovery.yaml':yaml.dump({version:1,id:nodeID,browse:false,advertise:true,interfaces:values['local-interface']?[values['local-interface']]:[]}),
    'servers.yaml':yaml.dump({version:1,servers:[],grants:[{id:'native-application',owner:'qualifier',token_env:'NATIVE_APP_GRANT'}]}) };
  for (const [name,text] of Object.entries(receiverFiles)) fs.writeFileSync(path.join(localHome,'config',name),text,{mode:0o600});
  Object.assign(localEnv,{WEBMUX_HOME:localHome,WEBMUX_ROOT:'',NATIVE_APP_GRANT:grant});
  const payload = { root:remoteRoot,sha256:sha(fs.readFileSync(controllerImage)),files:{...defaults,...(peerTarget.goos === 'darwin' ? { 'macos-setup.yaml': 'skipped: true\n' } : {}),'auth.yaml':auth,'app.yaml':app(remoteBind,prepared.port,prepared.tls_port),'fixture-ca.pem':fixtureCA,
    'node-discovery.yaml':yaml.dump({version:1,id:controllerID,browse:true,advertise:false,interfaces:manualPeerFallback?[unavailableInterface]:values['remote-interface']?[values['remote-interface']]:[]}),
    'servers.yaml':yaml.dump({version:1,servers:[],grants:[]})},env:{WEBMUX_MAC_WORKER_CONFIG:missingMacWorkerConfig(path.join(remoteRoot,'home'))} };
  const launchRemote = () => { const p=child('ssh',[...sshArgs,peer,'python3 -c '+quote(launcher)],'controller-ssh.log');p.stdin!.end(JSON.stringify(payload));return p; };
  if (duplicateHost) {
    const duplicateHome = path.join(output, 'duplicate-home');
    duplicateHTTP = await freePort(localBind); duplicatePort = await freePort(localBind);
    fs.mkdirSync(path.join(duplicateHome, 'config/tls'), { recursive: true, mode: 0o700 });
    // Independent TLS key and node ID. Only the hostname/display hint is shared.
    run('openssl', ['req','-x509','-newkey','rsa:2048','-nodes','-days','1','-config',certConfig,
      '-keyout',path.join(duplicateHome,'config/tls/key.pem'),'-out',path.join(duplicateHome,'config/tls/cert.pem')]);
    const files = { ...receiverFiles, 'app.yaml': app(localBind,duplicateHTTP,duplicatePort),
      'node-discovery.yaml':yaml.dump({version:1,id:duplicateID,browse:false,advertise:true,interfaces:values['local-interface']?[values['local-interface']]:[]}),
      'servers.yaml':yaml.dump({version:1,servers:[],grants:[]}) };
    for (const [name,text] of Object.entries(files)) fs.writeFileSync(path.join(duplicateHome,'config',name),text,{mode:0o600});
    const duplicateEnv: NodeJS.ProcessEnv = { ...localEnv, WEBMUX_HOME: duplicateHome, WEBMUX_MAC_WORKER_CONFIG: missingMacWorkerConfig(duplicateHome) };
    expect(fs.lstatSync(duplicateEnv.WEBMUX_MAC_WORKER_CONFIG!, { throwIfNoEntry: false })).toBeUndefined();
    delete duplicateEnv.NATIVE_APP_GRANT;
    duplicateProcess = child(receiverImage, [], 'duplicate-receiver.log', duplicateEnv);
    duplicateEvidence.claimedIDs = [nodeID, duplicateID];
    duplicateEvidence.distinctTLSCertificates = sha(fs.readFileSync(path.join(localHome,'config/tls/cert.pem')))
      !== sha(fs.readFileSync(path.join(duplicateHome,'config/tls/cert.pem')));
    expect(duplicateEvidence.distinctTLSCertificates).toBe(true);
  }
  expect(fs.lstatSync(localEnv.WEBMUX_MAC_WORKER_CONFIG!, { throwIfNoEntry: false })).toBeUndefined();
  localProcess=child(receiverImage,[],'receiver.log',localEnv);
  remoteProcess=launchRemote();
  controllerURL=`http://127.0.0.1:${forward}`;
  tunnel=child('ssh',[...sshArgs,'-o','ExitOnForwardFailure=yes','-N','-L',`127.0.0.1:${forward}:${fixtureHostPort(remoteBind,prepared.port)}`,peer],'tunnel.log');
  await expect.poll(async()=>{try{return(await fetch(controllerURL+'/api/health',{signal:AbortSignal.timeout(1000)})).status;}catch{return 0;}},{timeout:20_000}).toBe(200);
  const login=await fetch(controllerURL+'/api/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({username:'qualifier',password})});
  expect(login.status).toBe(200);token=(await login.json() as {token:string}).token;
  await requireMacFixtureIsolation('initialization');
  expect((await fetch(controllerURL+'/api/discovered-nodes')).status).toBe(401);
  let observed: Candidate | undefined;
  const initialCandidates: { observedAt: string; candidates: Candidate[] }[] = [];
  receipt.initialCandidates = initialCandidates;
  if (manualPeerFallback) {
    await expect.poll(async () => {
      const response = await api('/discovered-nodes'); expect(response.status).toBe(200);
      const view = await response.json() as { policy: { browse: boolean; advertise: boolean }; started: boolean; error: string; candidates: Candidate[] };
      return view.policy.browse && !view.policy.advertise && !view.started
        && view.error === unavailableDiscoveryMessage && view.candidates.length === 0;
    }, { timeout: 8000, intervals: [100, 200, 500] }).toBe(true);
    await unavailableDiscovery('initialization-failure');
    expect((await directory()).servers).toEqual([]);
    passed('requested discovery fails explicitly without candidates or owned UDP sockets; manual configuration stays available');
  } else {
    await expect.poll(async()=>{const r=await api('/discovered-nodes');expect(r.status).toBe(200);const view=await r.json() as {candidates:Candidate[]};initialCandidates.push({observedAt:new Date().toISOString(),candidates:view.candidates.filter(c=>c.claimed_id===nodeID)});observed=view.candidates.find(c=>c.claimed_id===nodeID&&c.port===tlsPort&&c.address===localBind&&c.tls);return !!observed;},{timeout:8000,intervals:[100,200,500]}).toBe(true);
    expect((await directory()).servers).toEqual([]);
    passed(`actual ${peerTarget.label} application discovers ${receiverLabel} HTTPS application without enrolling it`);
  }
  const diagnostic=remote(`import os,sys,json,pathlib,subprocess,hashlib
p=json.load(sys.stdin);r=pathlib.Path(p['root']);b=r/'tls-diagnostic';assert hashlib.sha256(b.read_bytes()).hexdigest()==p['sha256']
env=dict(os.environ,SSL_CERT_FILE=str(r/'home'/'config'/'fixture-ca.pem'))
result=subprocess.run([str(b),p['host'],p['address'],str(p['port'])],env=env,capture_output=True,text=True,timeout=12)
sys.stdout.write(result.stdout);sys.stderr.write(result.stderr);sys.exit(result.returncode)`,{root:remoteRoot,sha256:diagnosticHash,host:manualPeerFallback?hostname:observed!.host,address:localBind,port:tlsPort});
  fs.writeFileSync(path.join(output,'transport-diagnostic.json'),diagnostic+'\n');receipt.transportDiagnostic=JSON.parse(diagnostic);
  const transport = receipt.transportDiagnostic as { direct_address_tls: string; direct_remote_address: string };
  expect(transport.direct_address_tls).toBe('ok');
  expect(new URL('https://'+transport.direct_remote_address).host).toBe(new URL('https://'+fixtureHostPort(localBind,tlsPort)).host);
  receipt.directTLSFamilyConfirmed = ipFamily;
  passed(`native direct TLS connection reaches the selected IPv${ipFamily} receiver endpoint`);
  browser=await chromium.launch({headless:true,...(process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH?{executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH}:{})});
  const context=await browser.newContext({viewport:{width:1440,height:1000}});
  await context.addInitScript(token=>localStorage.setItem('webmux_token',token),token);
  const page=await context.newPage();await page.goto(controllerURL);
  await page.getByRole('group',{name:'WebMux cluster'}).getByRole('button',{name:'Manage servers',exact:true}).click();
  const manager=page.getByRole('dialog',{name:'Manage servers'});
  const manualURL = 'https://' + fixtureHostPort(localBind, tlsPort);
  if (duplicateHost) {
    let pair: Candidate[] = [];
    await expect.poll(async () => {
      const response = await api('/discovered-nodes'); expect(response.status).toBe(200);
      const view = await response.json() as { candidates: Candidate[] };
      pair = view.candidates.filter(c => c.address === localBind && c.tls
        && ((c.claimed_id === nodeID && c.port === tlsPort) || (c.claimed_id === duplicateID && c.port === duplicatePort)));
      return pair.length;
    }, { timeout: 8000, intervals: [100,200,500] }).toBe(2);
    expect(pair[0].host).toBe(pair[1].host);
    expect(new Set(pair.map(c => c.claimed_id)).size).toBe(2);
    expect((await directory()).servers).toEqual([]);
    duplicateEvidence.initialPair = pair;
    duplicateEvidence.noAutomaticEnrollment = true;
    for (const port of [httpPort, duplicateHTTP]) {
      const response = await fetch('http://' + fixtureHostPort(localBind,port) + '/api/sessions', { signal: AbortSignal.timeout(5000) });
      expect(response.status).toBe(401);
    }
    duplicateEvidence.unauthenticatedSessionStatuses = [401,401];
    const duplicateCandidate = manager.locator('section').filter({hasText:duplicateID}).filter({hasText:`${localBind}:${duplicatePort}`});
    await expect(duplicateCandidate).toHaveCount(1);
    await duplicateCandidate.getByRole('button',{name:`Configure connection to ${pair[0].host}`,exact:true}).click();
    await expect(manager.getByLabel('Server URL',{exact:true})).toHaveValue(`https://${pair[0].host}:${duplicatePort}`);
    await expect(manager.getByLabel('Credential',{exact:true})).toHaveValue('');
    expect((await directory()).servers).toEqual([]);
    await manager.getByRole('button',{name:'Cancel',exact:true}).click();
    duplicateEvidence.configurePrefillDoesNotEnrollOrSupplyCredential = true;
    passed('two real receivers sharing one hostname stay distinct and untrusted; discovery prefill supplies no credential or enrollment');
  }
  if (manualPeerFallback) {
    await expect(manager.getByRole('status').filter({ hasText: unavailableDiscoveryMessage })).toBeVisible();
    await manager.getByRole('button', { name: 'Add server', exact: true }).click();
    await manager.getByLabel('Server URL', { exact: true }).fill(manualURL);
    await expect(manager.getByLabel('Server URL', { exact: true })).toHaveValue(manualURL);
  } else {
    const candidate=manager.locator('section').filter({hasText:nodeID}).filter({hasText:`${localBind}:${tlsPort}`});
    await expect(candidate).toHaveCount(1);
    await candidate.getByRole('button',{name:`Configure connection to ${observed!.host}`,exact:true}).click();
    await expect(manager.getByLabel('Server URL',{exact:true})).toHaveValue(`https://${observed!.host}:${tlsPort}`);
  }
  expect((await directory()).servers).toEqual([]);
  const peerName = manualPeerFallback ? 'Native manual peer' : 'Native discovered peer';
  await manager.getByLabel('Name (optional)',{exact:true}).fill(peerName);
  await manager.getByLabel('Credential',{exact:true}).fill(grant);
  await manager.getByRole('button',{name:'Save server',exact:true}).click();
  await expect(manager.getByRole('status',{name:'Server directory status'})).toContainText('Saved');
  const saved=await directory();expect(saved.servers).toHaveLength(1);
  const peerEntry=saved.servers[0];expect(peerEntry.identity?.node_id).toBeFalsy();
  if (manualPeerFallback) expect(peerEntry.url).toBe(manualURL);
  if(values['changed-node-proof']) {
    const changed={...yaml.load(receiverFiles['node-discovery.yaml']) as object,id:randomBytes(16).toString('hex')};
    // The running advertiser still announces its startup identity. The actual
    // receiving API now proves a different identity from this owned fixture.
    fs.writeFileSync(path.join(localHome,'config/node-discovery.yaml'),yaml.dump(changed));
  }
  const verification=page.waitForResponse(r=>new URL(r.url()).pathname===`/api/servers/${peerEntry.id}/verify-identity`,{timeout:10_000});
  await manager.getByRole('button',{name:'Verify identity of '+peerName,exact:true}).click();
  const verificationStatus=(await verification).status();receipt.verificationStatus=verificationStatus;
  if(values['changed-node-proof']) {
    expect(verificationStatus).toBe(502);
    const refused=await directory();expect(refused.servers).toHaveLength(1);expect(refused.servers[0].identity?.node_id).toBeFalsy();
    receipt.changedNodeRefusedWithoutPin=true;
    throw new Error('Expected changed-node-proof refusal observed; this negative command must fail');
  }
  expect(verificationStatus).toBe(204);
  await expect(manager.getByRole('status',{name:'Server directory status'})).toContainText('identity verified',{timeout:10_000});
  const enrolled=(await directory()).servers[0];expect(enrolled.identity).toMatchObject({node_id:nodeID,owner:'qualifier'});
  receipt.enrolledIdentity=enrolled.identity;
  expect((await api(`/servers/${enrolled.id}/sessions`)).status).toBe(200);
  passed(manualPeerFallback ? 'human browser manually configures the HTTPS endpoint with unavailable discovery and verifies node/account identity' : 'human browser configures the discovered HTTPS endpoint and explicitly verifies node/account identity');
  await page.screenshot({path:path.join(output,'enrolled.png'),fullPage:true});await browser.close();browser=undefined;
  if (spoofedAnnouncement) {
    const spoofedPort = await freePort(localBind);
    const spoofedOutput = path.join(output, 'spoofed-observations');
    const spoofedEnv: NodeJS.ProcessEnv = { ...localEnv,
      WEBMUX_TEST_SPOOF_OUTPUT: spoofedOutput,
      WEBMUX_TEST_SPOOF_ID: nodeID,
      WEBMUX_TEST_SPOOF_HOST: hostname,
      WEBMUX_TEST_SPOOF_BIND: localBind,
      WEBMUX_TEST_SPOOF_CONTROLLER: remoteBind,
      WEBMUX_TEST_SPOOF_PORT: String(spoofedPort),
      WEBMUX_TEST_SPOOF_INTERFACE: values['local-interface'] ?? '',
    };
    delete spoofedEnv.NATIVE_APP_GRANT;
    type SpoofedObservation = { ready:boolean; announcementPackets:number; controllerCertificateRequests:number; requests:number;
      certificateRequestsBySource:Record<string,number>;
      authorizationHeaders:number; proxyAuthorizationHeaders:number; cookies:number; closed:boolean };
    const observation = () => JSON.parse(fs.readFileSync(path.join(spoofedOutput,'observation.json'),'utf8')) as SpoofedObservation;
    const evidence: Record<string, unknown> = { independentKey:true, grantSupplied:false, samples:[] };
    receipt.spoofedAnnouncementEvidence = evidence;
    await stop(localProcess); localProcess = undefined;
    expect((await api(`/servers/${enrolled.id}/sessions`)).status).toBe(502);
    spoofedProcess = child(spoofedImage, ['-test.run=^TestNodeNativeSpoofedEndpoint$', '-test.v', '-test.timeout=70s'], 'spoofed-endpoint.log', spoofedEnv);
    await expect.poll(() => {
      try { return observation().ready; } catch { return false; }
    }, { timeout:8000, intervals:[100,200,500] }).toBe(true);
    await expect.poll(async () => {
      const response = await api('/discovered-nodes'); expect(response.status).toBe(200);
      const view = await response.json() as { candidates:Candidate[] };
      return view.candidates.some(c => c.claimed_id === nodeID && c.port === spoofedPort && c.address === localBind && c.tls);
    }, { timeout:8000, intervals:[100,200,500] }).toBe(true);
    evidence.forgedClaimActuallyDiscovered = true;
    // A native remote TLS-only positive control proves this independent fixture
    // certificate is trusted for the real hostname. It sends no HTTP/grant.
    const diagnostic = JSON.parse(remote(`import os,sys,json,pathlib,subprocess,hashlib
p=json.load(sys.stdin);r=pathlib.Path(p['root']);b=r/'tls-diagnostic';assert hashlib.sha256(b.read_bytes()).hexdigest()==p['sha256']
env=dict(os.environ,SSL_CERT_FILE=str(r/'home'/'config'/'fixture-ca.pem'))
result=subprocess.run([str(b),p['host'],p['address'],str(p['port'])],env=env,capture_output=True,text=True,timeout=12)
sys.stdout.write(result.stdout);sys.stderr.write(result.stderr);sys.exit(result.returncode)`,
      { root:remoteRoot, sha256:diagnosticHash, host:hostname, address:localBind, port:spoofedPort }));
    expect(diagnostic.direct_address_tls).toBe('ok');
    evidence.independentCertificateTrustedForHostname = true;
    const before = observation();
    expect(before.announcementPackets).toBeGreaterThan(0);
    expect(Object.values(before.certificateRequestsBySource).reduce((sum,count) => sum+count,0)).toBeGreaterThan(0);
    evidence.afterTLSOnlyControl = before;
    const unchanged = async () => {
      expect((await directory()).servers).toEqual([enrolled]);
      expect((await api(`/servers/${enrolled.id}/sessions`)).status).toBe(502);
      const current = observation();
      expect(current.requests).toBe(0);
      expect(current.authorizationHeaders).toBe(0);
      expect(current.proxyAuthorizationHeaders).toBe(0);
      expect(current.cookies).toBe(0);
      (evidence.samples as unknown[]).push({ observedAt:new Date().toISOString(), ...current });
      return current;
    };
    // An actual attempt after the diagnostic baseline is required. Merely
    // advertising an unreachable endpoint cannot satisfy the refusal control.
    // Preserve every failed observation: expect.poll otherwise retries it.
    const failures: string[] = []; evidence.continuityFailures = failures;
    const sample = async () => {
      try { return await unchanged(); }
      catch (error) { failures.push(error instanceof Error ? error.message : String(error)); throw error; }
    };
    await expect.poll(async () => {
      const current = await sample();
      return Object.entries(before.certificateRequestsBySource).some(([source,count]) =>
        (current.certificateRequestsBySource[source] ?? 0) > count);
    }, { timeout:20_000, intervals:[500,1000] }).toBe(true);
    const until = Date.now() + 10_000;
    while (Date.now() < until) {
      await sample();
      await new Promise(resolve => setTimeout(resolve, 500));
    }
    expect(failures).toEqual([]);
    await stop(spoofedProcess);
    expect(spoofedProcess.exitCode).toBe(0);
    spoofedProcess = undefined;
    const final = observation();
    expect(final.closed).toBe(true);
    expect(final.requests).toBe(0);
    evidence.final = final;
    evidence.originalPinAndURLUnchanged = true;
    passed('actual forged node claim is discovered and attempted but its independently trusted TLS key receives no HTTP, bearer or cookie and cannot change the enrolled peer');
  }
  if (duplicateHost) {
    expect((await directory()).servers).toEqual([enrolled]);
    duplicateEvidence.onlyExplicitPrimaryEnrolled = true;
    duplicateEvidence.departedAt = new Date().toISOString();
    await stop(duplicateProcess); duplicateProcess = undefined;
    const snapshots: unknown[] = []; duplicateEvidence.departureSnapshots = snapshots;
    const continuityFailures: string[] = []; duplicateEvidence.continuityFailures = continuityFailures;
    // Same departure bound: a cache can refresh the 90-second candidate lifetime.
    await expect.poll(async () => {
      try {
        const response = await api('/discovered-nodes'); expect(response.status).toBe(200);
        const view = await response.json() as { started:boolean; error:string; candidates:Candidate[] };
        expect(view.started).toBe(true); expect(view.error).toBe('');
        const owned = view.candidates.filter(c => c.claimed_id === nodeID || c.claimed_id === duplicateID);
        expect(owned.some(c => c.claimed_id === nodeID && c.port === tlsPort)).toBe(true);
        expect((await directory()).servers).toEqual([enrolled]);
        expect((await api(`/servers/${enrolled.id}/sessions`)).status).toBe(200);
        snapshots.push({ observedAt:new Date().toISOString(), candidates:owned });
        return owned.filter(c => c.claimed_id === duplicateID).length;
      } catch (error) {
        continuityFailures.push(error instanceof Error ? error.message : String(error));
        throw error;
      }
    }, { timeout:185_000, intervals:[1000] }).toBe(0);
    // Polling retries thrown assertions; expiry must not conceal an outage.
    expect(continuityFailures).toEqual([]);
    duplicateEvidence.expiredAt = new Date().toISOString();
    duplicateEvidence.primaryStayedDiscoveredAndAuthorized = true;
    passed('departed duplicate expires independently while the live primary stays discovered, uniquely enrolled and authorized');
  }
  if (!manualPeerFallback) {
    if (migrationAfterRefresh) {
      // Restart just after a fresh service observation, rather than allowing
      // unrelated startup/UI time to choose a favorable refresh boundary.
      // This additional precondition does not change the migration deadline.
      const samples: unknown[] = [];
      const phase: Record<string, unknown> = { startedAt: new Date().toISOString(), observations: samples };
      receipt.migrationRefreshBoundary = phase;
      const observe = async () => {
        const response = await api('/discovered-nodes'); expect(response.status).toBe(200);
        const view = await response.json() as { candidates: Candidate[] };
        const candidate = view.candidates.find(c => c.claimed_id === nodeID && c.port === tlsPort && c.address === localBind && c.tls);
        if (samples.length < 64) samples.push({ observedAt: new Date().toISOString(), candidate });
        return candidate;
      };
      const initial = await observe(); expect(initial).toBeDefined();
      let lastSeen = initial!.last_seen;
      const settledAt = Date.now() + 5000;
      await expect.poll(async () => {
        const candidate = await observe();
        const fresh = candidate !== undefined && candidate.last_seen !== lastSeen;
        if (candidate) lastSeen = candidate.last_seen;
        return Date.now() >= settledAt && fresh;
      }, { timeout: 38_000, intervals: [500, 1000] }).toBe(true);
      phase.freshLastSeen = lastSeen;
      phase.receiverRestartRequestedAt = new Date().toISOString();
    }
    await stop(localProcess);localProcess=undefined;
    fs.writeFileSync(path.join(localHome,'config/app.yaml'),app(localBind,httpPort,movedPort));
    localProcess=child(receiverImage,[],'receiver.log',localEnv);
    try {
      await expect.poll(async()=>{const entry=(await directory()).servers.find(s=>s.id===enrolled.id);return entry?.url.endsWith(':'+movedPort);},{timeout:20_000,intervals:[200,500,1000]}).toBe(true);
    } catch (error) {
      // Failure-only observations never retry or change the original predicate,
      // deadline or result. Keep network records inside the private receipt.
      const failure: Record<string, unknown> = { observedAt: new Date().toISOString(), expectedPort: movedPort };
      receipt.portMigrationFailure = failure;
      try {
        const response = await api('/discovered-nodes');
        failure.discoveryStatus = response.status;
        if (response.status === 200) failure.discovery = await response.json();
        failure.directory = await directory();
        const raw = remote(`import os,sys,json,pathlib,subprocess,hashlib
p=json.load(sys.stdin);r=pathlib.Path(p['root']);b=r/'tls-diagnostic';assert hashlib.sha256(b.read_bytes()).hexdigest()==p['sha256']
env=dict(os.environ,SSL_CERT_FILE=str(r/'home'/'config'/'fixture-ca.pem'))
result=subprocess.run([str(b),p['host'],p['address'],str(p['port'])],env=env,capture_output=True,text=True,timeout=12)
sys.stdout.write(result.stdout);sys.stderr.write(result.stderr);sys.exit(result.returncode)`,
          { root: remoteRoot, sha256: diagnosticHash, host: observed!.host, address: localBind, port: movedPort });
        failure.transportDiagnostic = JSON.parse(raw);
        failure.afterDiagnosticAt = new Date().toISOString();
        failure.afterDiagnosticDirectory = await directory();
      } catch (probeError) {
        failure.observationError = (probeError instanceof Error ? probeError.message : String(probeError)).slice(-2000);
      }
      throw error;
    }
    const migrated=(await directory()).servers[0];expect(migrated.identity).toEqual(enrolled.identity);
    receipt.migratedIdentity=migrated.identity;
    expect((await api(`/servers/${enrolled.id}/sessions`)).status).toBe(200);
    passed('actual receiver restart and changed port migrate in the controller background without an open browser');
    await stopRemote();remoteProcess=launchRemote();
    await expect.poll(async()=>{try{return(await api(`/servers/${enrolled.id}/sessions`)).status;}catch{return 0;}},{timeout:20_000}).toBe(200);
    expect((await directory()).servers[0]).toMatchObject({id:enrolled.id,url:migrated.url,identity:enrolled.identity});
    receipt.controllerRestartRetainedIdentity=true;
    await requireMacFixtureIsolation('controller-restart');
    passed('actual controller restart retains verified peer identity and migrated endpoint');
    if (values.lifecycle) {
      const lifecycle: Record<string, unknown> = {};
      receipt.lifecycleEvidence = lifecycle;
      const snapshots: unknown[] = [];
      lifecycle.departureSnapshots = snapshots;
      const discovery = async () => {
        const r = await api('/discovered-nodes'); expect(r.status).toBe(200);
        return await r.json() as { policy: { browse: boolean; advertise: boolean }; started: boolean; error: string; candidates: Candidate[] };
      };
      // Require a live observation after controller restart before testing absence.
      await expect.poll(async () => (await discovery()).candidates.some(c => c.claimed_id === nodeID && c.port === movedPort),
        { timeout: 38_000, intervals: [500, 1000] }).toBe(true);
      lifecycle.departedAt = new Date().toISOString();
      await stop(localProcess); localProcess = undefined;
      // Two candidate lifetimes plus scheduling allowance: a cached DNS-SD answer
      // may refresh the 90-second application lifetime after the receiver stops.
      await expect.poll(async () => {
        const view = await discovery();
        expect(view.started).toBe(true);
        expect(view.policy.browse).toBe(true);
        expect(view.error).toBe('');
        const matching = view.candidates.filter(c => c.claimed_id === nodeID);
        snapshots.push({ observedAt: new Date().toISOString(), candidates: matching });
        return matching.length;
      }, { timeout: 185_000, intervals: [1000] }).toBe(0);
      lifecycle.expiredAt = new Date().toISOString();
      expect((await directory()).servers).toEqual([migrated]);
      expect((await api(`/servers/${enrolled.id}/sessions`)).status).toBe(502);
      passed('departed receiver expires from discovery while its verified configured peer remains retained and unreachable');
      localProcess = child(receiverImage, [], 'receiver.log', localEnv);
      await expect.poll(async () => (await discovery()).candidates.some(c => c.claimed_id === nodeID && c.port === movedPort),
        { timeout: 38_000, intervals: [500, 1000] }).toBe(true);
      await expect.poll(async () => (await api(`/servers/${enrolled.id}/sessions`)).status,
        { timeout: 8000, intervals: [500, 1000] }).toBe(200);
      expect((await directory()).servers).toEqual([migrated]);
      lifecycle.rejoinedAt = new Date().toISOString();
      passed('same receiver rejoins discovery with its retained identity and no duplicate enrollment');
      await stopRemote();
      const disabledPolicy = yaml.dump({ ...yaml.load(payload.files['node-discovery.yaml']) as object, browse: false });
      remote(`import json,pathlib,sys
p=json.load(sys.stdin);r=pathlib.Path(p['root']);f=r/'home'/'config'/'node-discovery.yaml'
assert r.name.startswith('discovered-app-') and f.is_file() and not f.is_symlink()
f.write_text(p['policy']);f.chmod(0o600)`, { root: remoteRoot, policy: disabledPolicy });
      payload.files['node-discovery.yaml'] = disabledPolicy;
      remoteProcess = launchRemote();
      await expect.poll(async () => { try { return (await api('/health')).status; } catch { return 0; } },
        { timeout: 20_000 }).toBe(200);
      const disabled = await discovery();
      expect(disabled.policy.browse).toBe(false);
      expect(disabled.policy.advertise).toBe(false);
      expect(disabled.error).toBe('');
      expect(disabled.candidates).toEqual([]);
      await requireMacFixtureIsolation('discovery-disabled');
      // `started` means the discovery object initialized, including disabled
      // objects. Independently inspect this owned native process's actual sockets.
      const udpSockets = JSON.parse(remote(`${ownedPeerAuditPython}
r=pathlib.Path(json.load(sys.stdin)['root'])
print(json.dumps(owned_peer_udp(r)))`, { root: remoteRoot }));
      lifecycle.disabledControllerUDPSockets = udpSockets;
      expect(udpSockets).toEqual([]);
      expect((await directory()).servers).toEqual([migrated]);
      expect((await api(`/servers/${enrolled.id}/sessions`)).status).toBe(200);
      lifecycle.disabledDiscovery = disabled;
      lifecycle.retainedPeer = (await directory()).servers[0];
      passed('normal policy restart disables browsing while the verified configured peer remains accessible');
    }
  } else {
    await stopRemote(); remoteProcess = launchRemote();
    await expect.poll(async () => { try { return (await api(`/servers/${enrolled.id}/sessions`)).status; } catch { return 0; } },
      { timeout: 20_000 }).toBe(200);
    expect((await directory()).servers).toEqual([enrolled]);
    await requireMacFixtureIsolation('manual-fallback-controller-restart');
    await unavailableDiscovery('controller-restart');
    fallbackEvidence.controllerRestartRetainedIdentity = true;
    passed('controller restart retains the manually configured peer while discovery remains unavailable');
    await stop(localProcess); localProcess = undefined;
    expect((await api(`/servers/${enrolled.id}/sessions`)).status).toBe(502);
    expect((await directory()).servers).toEqual([enrolled]);
    localProcess = child(receiverImage, [], 'receiver.log', localEnv);
    await expect.poll(async () => (await api(`/servers/${enrolled.id}/sessions`)).status,
      { timeout: 8000, intervals: [500, 1000] }).toBe(200);
    expect((await directory()).servers).toEqual([enrolled]);
    await unavailableDiscovery('receiver-restart');
    fallbackEvidence.receiverRestartRetainedIdentity = true;
    passed('manual HTTPS peer rejoins with its original identity and one configured entry without discovery');
  }
  receipt.passed=true;
} catch(error) {
  receipt.error=error instanceof Error?error.message:String(error);
  if(browser)try{await browser.contexts()[0]?.pages()[0]?.screenshot({path:path.join(output,'failure.png'),fullPage:true});}catch{receipt.failureScreenshotUnavailable=true;}
  throw error;
} finally {
  const cleanup=await Promise.allSettled([browser?.close(),stop(localProcess),stopRemote(),...(duplicateHost ? [stop(duplicateProcess)] : []),...(spoofedAnnouncement ? [stop(spoofedProcess)] : [])]);
  receipt.cleanup=cleanup.map(r=>r.status==='fulfilled'?'completed':String(r.reason));
  await stop(tunnel);
  if(remoteRoot)try{fs.writeFileSync(path.join(output,'controller.log'),remote(`import pathlib,sys,json;print((pathlib.Path(json.load(sys.stdin)['root'])/'server.log').read_text())`,{root:remoteRoot}));}catch{receipt.remoteLogUnavailable=true;}
  const sourcesAfter=inventory();receipt.sourcesUnchanged=JSON.stringify(sourcesBefore)===JSON.stringify(sourcesAfter);
  if(!receipt.sourcesUnchanged||cleanup.some(r=>r.status==='rejected'))receipt.passed=false;
  fs.writeFileSync(path.join(output,'receipt.json'),JSON.stringify(receipt,null,2)+'\n',{mode:0o600});
}
if(!receipt.passed)process.exitCode=1;
