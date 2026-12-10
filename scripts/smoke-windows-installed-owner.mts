// Run with Node on an elevated, disposable Windows host without a WebMux service.
// Pass an extracted native Windows bundle directory and, optionally, the pinned WinSW executable.
import assert from 'node:assert/strict';
import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { spawn, spawnSync } from 'node:child_process';
import { once } from 'node:events';
import fs from 'node:fs';
import net from 'node:net';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { stripVTControlCharacters } from 'node:util';

assert.equal(process.platform, 'win32');
assert(process.argv.length === 3 || process.argv.length === 4, 'Expected a native bundle and optional WinSW path');
const bundle = fs.realpathSync(process.argv[2]);
const serviceDir = path.join(process.env.ProgramData!, 'WebMux');
const wrapper = path.join(serviceDir, 'WebMux.exe');
const expectedWrapperHash = '362b15af2f8914e56f79b47f464b3ed3b51e11c7aba13a3d33cb536e7e0cdb69';
let fixtureWrapper = process.argv[3] && fs.realpathSync(process.argv[3]);
if (fixtureWrapper) {
  assert.equal(createHash('sha256').update(fs.readFileSync(fixtureWrapper)).digest('hex'), expectedWrapperHash);
}
const quote = (value: string) => "'" + value.replaceAll("'", "''") + "'";
function powershell(script: string): string {
  const source = Buffer.from(`
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    Import-Module (Join-Path $PSHOME 'Modules/Microsoft.PowerShell.Utility/Microsoft.PowerShell.Utility.psd1')
    ${script}
  `, 'utf16le').toString('base64');
  // The caller can be PowerShell 7. Windows PowerShell needs its own default
  // module paths so the stock installer can resolve Get-FileHash.
  const env = Object.fromEntries(Object.entries(process.env).filter(([name]) => name.toUpperCase() !== 'PSMODULEPATH'));
  const result = spawnSync('powershell.exe', ['-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'RemoteSigned',
    '-EncodedCommand', source], { env, encoding: 'utf8', timeout: 110_000 });
  assert.ifError(result.error);
  assert.equal(result.status, 0, result.stdout + result.stderr);
  return result.stdout.trim();
}

powershell(`
  Get-Command Get-FileHash | Out-Null
  $principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
  if (!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'An elevated fixture account is required.' }
  if ((Get-Service -Name WebMux -ErrorAction SilentlyContinue) -or (Test-Path -LiteralPath ${quote(serviceDir)})) {
    throw 'Use a disposable machine without a WebMux service or wrapper directory.'
  }
`);

const reserve = net.createServer().listen(0, '127.0.0.1');
await once(reserve, 'listening');
const address = reserve.address();
assert(address && typeof address === 'object');
const { port } = address;
await new Promise<void>((resolve, reject) => reserve.close(error => error ? reject(error) : resolve()));
const base = `http://127.0.0.1:${port}`;
const root = fs.mkdtempSync(path.join(process.env.ProgramData!, 'webmux-owner-smoke-'));
const original = path.join(root, 'original');
const replacement = path.join(root, 'replacement');
const home = path.join(root, 'home');
const password = randomBytes(24).toString('hex');
const account = { username: 'owner-fixture', password };
const marker = randomBytes(8).toString('hex');
let token = '';
let id = '';
let selection = '';
let installed = '';
let phase = 'preparing the fixture';
let viewer: WebSocket | undefined;
const negative = spawn(process.execPath, ['-e', 'setInterval(() => {}, 1000)'], {
  cwd: root, windowsHide: true, stdio: 'ignore',
});

function stageApplication(directory: string): void {
  fs.mkdirSync(path.join(directory, 'bin'), { recursive: true });
  fs.copyFileSync(path.join(bundle, 'bin', 'webmux.exe'), path.join(directory, 'bin', 'webmux.exe'));
  fs.cpSync(path.join(bundle, 'service'), path.join(directory, 'service'), { recursive: true });
}

function runAsLocalSystem(operation: 'replacement' | 'cleanup', command: string): void {
  const script = path.join(root, operation + '.ps1');
  const receipt = path.join(root, operation + '.json');
  const task = path.basename(root) + '-' + operation;
  fs.rmSync(receipt, { force: true });
  fs.writeFileSync(script, `
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    try {
      if ([Security.Principal.WindowsIdentity]::GetCurrent().User.Value -ne 'S-1-5-18') { throw 'Expected the installed service identity.' }
      Import-Module (Join-Path $PSHOME 'Modules/Microsoft.PowerShell.Utility/Microsoft.PowerShell.Utility.psd1')
      ${command}
      @{ok=$true} | ConvertTo-Json -Compress | Set-Content -LiteralPath ${quote(receipt)}
    } catch {
      @{ok=$false; error=$_.Exception.Message} | ConvertTo-Json -Compress | Set-Content -LiteralPath ${quote(receipt)}
      exit 1
    }
  `);
  powershell(`
    $name = ${quote(task)}
    if (Get-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue) { throw 'Fixture task already exists.' }
    $arguments = '-NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File "' + ${quote(script)} + '"'
    $action = New-ScheduledTaskAction -Execute (Join-Path $PSHOME 'powershell.exe') -Argument $arguments
    $principal = New-ScheduledTaskPrincipal -UserId SYSTEM -LogonType ServiceAccount -RunLevel Highest
    Register-ScheduledTask -TaskName $name -Action $action -Principal $principal | Out-Null
    try {
      Start-ScheduledTask -TaskName $name
      $deadline = [DateTime]::UtcNow.AddSeconds(95)
      do {
        if ((Get-ScheduledTask -TaskName $name).State -eq 'Ready' -and (Test-Path -LiteralPath ${quote(receipt)})) {
          $result = Get-Content -LiteralPath ${quote(receipt)} -Raw | ConvertFrom-Json
          if (!$result.ok) { throw $result.error }
          if ((Get-ScheduledTaskInfo -TaskName $name).LastTaskResult -ne 0) { throw 'LocalSystem fixture task failed.' }
          return
        }
        Start-Sleep -Milliseconds 200
      } while ([DateTime]::UtcNow -lt $deadline)
      throw 'LocalSystem fixture task produced no receipt.'
    } finally {
      if ((Get-ScheduledTask -TaskName $name).State -eq 'Running') { Stop-ScheduledTask -TaskName $name }
      Unregister-ScheduledTask -TaskName $name -Confirm:$false
    }
  `);
}

function service(action: 'install' | 'restart' | 'uninstall', directory: string): void {
  const installer = path.join(directory, 'service', 'windows-service.ps1');
  if (action === 'install') {
    // The stock installer verifies or downloads its pinned WinSW wrapper.
    powershell(`
      if ((Get-Service WebMux -ErrorAction SilentlyContinue) -or (Test-Path -LiteralPath ${quote(serviceDir)})) {
        throw 'The fixture service name is unavailable.'
      }
    `);
    installed = directory;
    if (fixtureWrapper) {
      fs.mkdirSync(serviceDir);
      fs.copyFileSync(fixtureWrapper, wrapper, fs.constants.COPYFILE_EXCL);
    }
    // LocalSystem owns the preserved runtime files in the service home.
    if (directory === replacement) {
      runAsLocalSystem('replacement', `& ${quote(installer)} install -WebMuxHome ${quote(home)} -LocalSystem`);
    } else {
      powershell(`& ${quote(installer)} install -WebMuxHome ${quote(home)} -LocalSystem`);
    }
    if (!fixtureWrapper) {
      fixtureWrapper = path.join(root, 'verified-winsw.exe');
      fs.copyFileSync(wrapper, fixtureWrapper, fs.constants.COPYFILE_EXCL);
    }
    return;
  }
  const definition = path.join(serviceDir, 'WebMux.xml');
  const executable = path.join(directory, 'bin', 'webmux.exe');
  powershell(`
    $path = ${quote(definition)}
    if (Test-Path -LiteralPath $path) {
      [xml]$definition = Get-Content -LiteralPath $path -Raw
      if ([string]$definition.service.executable -ine ${quote(executable)}) { throw 'The service belongs to a different installation.' }
    }
    if (Get-Service WebMux -ErrorAction SilentlyContinue) {
      if (!(Test-Path -LiteralPath $path)) { throw 'The registered service has no fixture definition.' }
      & ${quote(installer)} ${action} -WebMuxHome ${quote(home)}
    }
    ${action === 'uninstall' ? `
      if (Get-Service WebMux -ErrorAction SilentlyContinue) { throw 'Service survived uninstall.' }
      if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Force }
      $ownedWrapper = ${quote(wrapper)}
      if (Test-Path -LiteralPath $ownedWrapper) {
        if ((Get-FileHash -LiteralPath $ownedWrapper).Hash -ine ${quote(expectedWrapperHash)}) { throw 'Unexpected wrapper in fixture directory.' }
        Remove-Item -LiteralPath $ownedWrapper -Force
      }
      $directory = ${quote(serviceDir)}
      if ((Test-Path -LiteralPath $directory) -and !(Get-ChildItem -LiteralPath $directory -Force)) {
        Remove-Item -LiteralPath $directory
      }
    ` : ''}
  `);
  if (action === 'uninstall') installed = '';
}

async function until(check: () => boolean | Promise<boolean>, description: string): Promise<void> {
  const deadline = Date.now() + 30_000;
  while (!await check()) {
    assert(Date.now() < deadline, `Timed out waiting for ${description}`);
    await delay(80);
  }
}

async function request(method: string, route: string, body?: unknown): Promise<any> {
  const response = await fetch(base + '/api' + route, { method, signal: AbortSignal.timeout(13_000),
    headers: { 'Content-Type': 'application/json', ...(token && { Authorization: `Bearer ${token}` }) },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  assert(response.ok, `${method} ${route}: HTTP ${response.status}`);
  return response.status === 204 ? undefined : response.json();
}

async function waitHealthy(): Promise<void> {
  let last = 'no HTTP response';
  try {
    await until(async () => {
      try {
        const response = await fetch(base + '/api/health', { signal: AbortSignal.timeout(2_000) });
        last = `HTTP ${response.status}`;
        return response.ok && (await response.json()).name === 'native-owner-smoke';
      } catch { return false; }
    }, 'the fixture service');
  } catch (error) {
    try {
      const state = powershell(`
        $scm = Get-CimInstance Win32_Service -Filter "Name='WebMux'"
        $backend = @()
        if ($scm.ProcessId -gt 0) {
          $backend = @(Get-CimInstance Win32_Process -Filter "ParentProcessId=$($scm.ProcessId) AND Name='webmux.exe'")
        }
        $listeners = @(Get-NetTCPConnection -LocalAddress 127.0.0.1 -LocalPort ${port} -State Listen -ErrorAction SilentlyContinue)
        [pscustomobject]@{
          service = $scm.State
          exitCode = $scm.ExitCode
          backendCount = $backend.Count
          loopbackListenerCount = $listeners.Count
        } | ConvertTo-Json -Compress
      `);
      console.error(`Fixture service status while ${phase}, ${last}, ${state}`);
    } catch {
      console.error(`Fixture service status was unavailable while ${phase}, ${last}`);
    }
    throw error;
  }
}

async function login(): Promise<void> {
  await waitHealthy();
  token = (await request('POST', '/auth/login', account)).token;
  assert(token);
}

async function attach(command: string, expected: string): Promise<void> {
  const { ticket } = await request('POST', '/auth/ticket');
  const parameters = new URLSearchParams({ ticket, snapshot_profile: 'webmux-xterm-state-v2' });
  const socket = new WebSocket(`ws://127.0.0.1:${port}/api/term/${id}?${parameters}`);
  viewer = socket;
  let output = '';
  let connected = false;
  let reason = '';
  socket.addEventListener('error', () => { reason ||= 'WebSocket handshake failed'; });
  socket.addEventListener('close', event => { reason ||= event.reason || `close ${event.code}`; });
  socket.addEventListener('message', event => {
    const value = JSON.parse(String(event.data));
    if (value.type === 'output') output += value.data;
    if (value.type === 'status' && value.state === 'connected') connected = true;
    if (value.type === 'error' || value.type === 'input_error') reason = value.message;
  });
  await until(() => {
    assert(!reason, reason);
    return connected;
  }, 'the authenticated terminal to connect');
  socket.send(JSON.stringify({ type: 'input', data: command + '\r' }));
  await until(() => {
    assert(!reason, reason);
    return stripVTControlCharacters(output).includes(expected);
  }, 'the native shell marker');
}

async function stopOriginal(): Promise<void> {
  if (!id) return;
  const saved = await request('GET', `/sessions/${id}`);
  const pinned = saved.local_lifecycle;
  if (pinned?.state === 'stopped') { id = ''; return; }
  assert.equal(pinned?.state, 'running');
  if (selection) assert.equal(pinned.selection, selection);
  const value = await request('POST', `/sessions/${id}/local-stop`, {
    id: randomUUID(), selection: pinned.selection, mode: 'stop', confirm: true,
  });
  assert.equal(value.outcome, 'stopped');
  id = '';
}

try {
  await once(negative, 'spawn');
  stageApplication(original);
  stageApplication(replacement);
  fs.mkdirSync(path.join(home, 'config'), { recursive: true });
  fs.writeFileSync(path.join(home, 'config', 'auth.yaml'), 'auth:\n  mode: local\n  users: []\n');
  fs.writeFileSync(path.join(home, 'config', 'app.yaml'), JSON.stringify({ app: {
    name: 'native-owner-smoke', listen_host: '127.0.0.1', http_port: port, https_port: 0,
  } }));
  phase = 'installing the original service';
  service('install', original);
  await waitHealthy();
  assert.equal((await fetch(base + '/api/sessions')).status, 401);
  await request('POST', '/auth/bootstrap', account);
  await login();
  id = (await request('POST', '/sessions', { transport: 'local', cols: 100, rows: 30 })).id;
  assert(id);
  phase = 'attaching the first viewer';
  await attach(`set "WEBMUX_OWNER_SMOKE=${marker}" & echo retained-%OS%`, 'retained-Windows_NT');
  selection = (await request('GET', `/sessions/${id}`)).local_lifecycle.selection;
  assert.match(selection, /^[a-f0-9]{64}$/);
  phase = 'restarting the original service';
  service('restart', original);
  await until(() => viewer?.readyState === WebSocket.CLOSED, 'the old viewer to disconnect');
  await login();
  phase = 'reattaching after restart';
  await attach('echo retained-%WEBMUX_OWNER_SMOKE%', `retained-${marker}`);
  assert.equal((await request('GET', `/sessions/${id}`)).local_lifecycle.selection, selection);
  phase = 'uninstalling the original service';
  service('uninstall', original);
  await until(() => viewer?.readyState === WebSocket.CLOSED, 'the viewer to disconnect after uninstall');
  fs.rmSync(original, { recursive: true });
  assert(!fs.existsSync(original));
  phase = 'installing the replacement service';
  service('install', replacement);
  await login();
  phase = 'reattaching after uninstall';
  await attach('echo retained-%WEBMUX_OWNER_SMOKE%', `retained-${marker}`);
  await stopOriginal();
  assert.equal(negative.exitCode, null);
  assert.equal(negative.signalCode, null);
  assert(negative.pid);
  process.kill(negative.pid, 0);
} catch (error) {
  console.error(`Installed owner fixture failed while ${phase}`, error);
  throw error;
} finally {
  viewer?.close();
  try {
    if (id) {
      phase = 'recovering the fixture for cleanup';
      if (!installed) service('install', replacement);
      await login();
      await stopOriginal();
    }
  } finally {
    try {
      if (installed) service('uninstall', installed);
    } finally {
      if (negative.pid && negative.exitCode === null && negative.signalCode === null) {
        const stopped = once(negative, 'exit');
        negative.kill();
        await stopped;
      }
      if (!id && !installed) {
        runAsLocalSystem('cleanup', `
          $homePath = ${quote(home)}
          if (Test-Path -LiteralPath $homePath) { Remove-Item -LiteralPath $homePath -Recurse -Force }
          if (Test-Path -LiteralPath $homePath) { throw 'The fixture service home remains.' }
        `);
        fs.rmSync(root, { recursive: true, force: true });
      } else {
        console.error(`Preserved the isolated terminal fixture at ${root} for authenticated cleanup.`);
      }
    }
  }
}
console.log('Authenticated viewer reattached to the same installed ConPTY job after restart and uninstall. The original application directory was removed, the independent job remained alive, and the fixture was cleaned up.');
