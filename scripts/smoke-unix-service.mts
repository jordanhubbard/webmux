#!/usr/bin/env node
// Exercise shipped native Unix service templates under a private, temporary label.
import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import { readFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import net from 'node:net';
import { once } from 'node:events';
import { randomBytes } from 'node:crypto';
import { spawnSync } from 'node:child_process';
import { renderService } from './render-service.mts';

assert(process.platform === 'darwin' || process.platform === 'linux', 'Unix service smoke requires macOS or Linux');
const darwin = process.platform === 'darwin';
const installAll = process.argv.includes('--make-all');
const makeMode = installAll || process.argv.includes('--make');
const sourceRoot = path.resolve(import.meta.dirname, '../webmux');
await fs.access(path.join(sourceRoot, 'bin/webmux'));
const temporary = await fs.mkdtemp(path.join(os.tmpdir(), 'webmux-unix-service-'));
const root = makeMode ? path.join(temporary, darwin ? 'application' : 'application %h') : sourceRoot;
const home = path.join(temporary, 'state & config');
const installRoot = path.join(temporary, 'installed %h');
const releaseEnvironment = path.join(temporary, 'release.env');
const oldRoot = path.join(temporary, 'releases/v1.0.0');
const oldBinary = path.join(oldRoot, 'bin/webmux');
const appFile = path.join(home, 'config/app.yaml');
const authFile = path.join(home, 'config/auth.yaml');
const nonce = `${process.pid}-${randomBytes(6).toString('hex')}`;
const label = darwin ? `com.webmux.smoke.${nonce}` : `webmux-smoke-${nonce}.service`;
const uid = process.getuid!();
function launch(args: string[], required = true): string {
  const result = spawnSync('launchctl', args, { encoding: 'utf8', timeout: 15000 });
  if (result.error) throw result.error;
  if (required) assert.equal(result.status, 0, `launchctl ${args.join(' ')}: ${result.stderr}`);
  return result.status === 0 ? result.stdout : '';
}
// Template mode uses the system manager with an unprivileged service identity;
// Make mode exercises the actual user manager and requires its bus to be available.
function systemctl(args: string[], required = true): string {
  const result = spawnSync(makeMode ? 'systemctl' : 'sudo',
    [...(makeMode ? ['--user'] : ['-n', 'systemctl']), '--no-pager', ...args], { encoding: 'utf8', timeout: 45000 });
  if (result.error) throw result.error;
  if (required) assert.equal(result.status, 0, `systemctl ${args.join(' ')}: ${result.stderr}`);
  return result.stdout;
}
function property(name: string): string {
  // A missing unit can produce a nonzero status; still require its explicit
  // not-found value at the call site, rather than treating any failure as absence.
  return systemctl(['show', label, `--property=${name}`, '--value'], name !== 'LoadState').trim();
}
const domain = darwin ? (launch(['print', `gui/${uid}`], false) ? `gui/${uid}` : `user/${uid}`) : 'system';
const target = `${domain}/${label}`;
const definition = !darwin && makeMode ? path.join(os.homedir(), '.config/systemd/user', label)
  : path.join(temporary, darwin ? 'fixture.plist' : label);
const dropIns = `${definition}.d`;
const releaseOverride = path.join(dropIns, '99-release.conf');
const managedOverride = path.join(dropIns, '~webmux-install.conf');
const releasePolicy = `[Service]\nExecStart=\nExecStart="${oldBinary}"\nWorkingDirectory=${oldRoot}\nEnvironment="WEBMUX_ROOT=${oldRoot}"\nEnvironmentFile=${releaseEnvironment}\nTimeoutStopSec=17s\nRestartSec=17s\n`;
const releaseVariables = `WEBMUX_ROOT=${oldRoot}\nWEBMUX_SMOKE_LEGACY=preserved\n`;
function makeControl(action: 'install-server' | 'install-all' | 'start' | 'stop' | 'restart' | 'uninstall-server' | 'uninstall-all', expectSuccess = true): string {
  assert(makeMode && (!darwin || [`gui/${uid}`, `user/${uid}`].includes(domain)), 'Make fixture requires an isolated service');
  const result = spawnSync('make', ['--no-print-directory', '-o', 'build-server', '-o', 'build-client', action,
    'MAKE=make -o build-server -o build-client', `NODE=${process.execPath}`, `WEBMUX_DIR=${root}`, `WEBMUX_HOME=${home}`,
    `CLIENT_BINDIR=${path.join(temporary, 'client bin')}`, `SERVER_INSTALL_ROOT=${installRoot}`,
    ...(darwin ? [`PLIST=${definition}`, `LAUNCHD_SVC=${target}`, `MACOS_APP=${path.join(temporary, 'WebMux.app')}`] : [`UNIT=${definition}`])], {
    cwd: path.dirname(sourceRoot), encoding: 'utf8', timeout: 30000,
    env: { ...process.env, JWT_SECRET: '', WEBMUX_SLAVE_HOST: '', WEBMUX_SLAVE_PORT: '' },
  });
  if (result.error) throw result.error;
  const output = result.stdout + result.stderr;
  if (!expectSuccess) {
    assert.notEqual(result.status, 0, output);
    return output;
  }
  if (result.status !== 0) {
    // Preserve the native failure before fixture cleanup removes its log.
    try { console.error(readFileSync(path.join(home, 'logs/webmux.log'), 'utf8')); } catch { /* No log yet. */ }
  }
  assert.equal(result.status, 0, output);
  return output;
}
let registered = false;
let definitionCreated = false;
let socket: WebSocket | undefined;
let installed: string | undefined;
let retainedConfiguration: [string, string] | undefined;
async function waitFor(check: () => Promise<boolean>, description: string): Promise<void> {
  const until = Date.now() + 15000;
  while (!await check()) {
    assert(Date.now() < until, `Timed out: ${description}`);
    await new Promise(resolve => setTimeout(resolve, 50));
  }
}
try {
  if (makeMode) {
    if (!darwin) systemctl(['show-environment']);
    await fs.mkdir(path.join(root, 'service'), { recursive: true });
    for (const entry of ['bin', 'web', 'config.defaults']) await fs.symlink(path.join(sourceRoot, entry), path.join(root, entry));
  }
  if (darwin) assert.equal(launch(['print', target], false), '', 'Fixture service label already exists');
  else {
    assert(uid > 0, 'Run the Linux fixture as an unprivileged user with noninteractive sudo');
    assert.equal(property('LoadState'), 'not-found', 'Fixture unit already exists');
    await assert.rejects(fs.lstat(definition), { code: 'ENOENT' });
    await fs.mkdir(path.dirname(definition), { recursive: true });
  }
  await fs.cp(path.join(sourceRoot, 'config.defaults'), path.join(home, 'config'), { recursive: true });
  assert((await fs.lstat(path.join(home, 'config'))).isDirectory(), 'Fixture configuration must be a private directory, not a symlink');
  await fs.mkdir(path.join(home, 'logs'), { recursive: true });
  const listener = net.createServer(); listener.listen(0, '127.0.0.1'); await once(listener, 'listening');
  const address = listener.address(); assert(address && typeof address === 'object');
  await new Promise<void>((resolve, reject) => listener.close(error => error ? reject(error) : resolve()));
  const app = (await fs.readFile(appFile, 'utf8')).replace('name: webmux', `name: ${label}`)
    .replace('listen_host: 0.0.0.0', 'listen_host: 127.0.0.1')
    .replace('http_port: 8080', `http_port: ${address.port}`).replace('https_port: 8443', 'https_port: 0')
    .replace('session_logging:\n    enabled: false', 'session_logging:\n    enabled: true');
  await fs.writeFile(appFile, app);
  await fs.writeFile(authFile, 'auth:\n  mode: none\n  users: []\n');
  const environment = { HTTP_PORT: String(address.port), HTTPS_PORT: '0', JWT_SECRET: '', WEBMUX_SLAVE_HOST: '', WEBMUX_SLAVE_PORT: '' };
  const templateName = darwin ? 'com.webmux.server.plist.native.template' : 'webmux.service.native.template';
  let template = renderService(await fs.readFile(path.join(sourceRoot, 'service', templateName), 'utf8'), darwin ? 'darwin' : 'linux', {
    root, home, searchPath: process.env.PATH ?? '/usr/bin:/bin',
    executable: darwin && makeMode ? path.join(temporary, 'WebMux.app/Contents/MacOS/webmux') : undefined,
  });
  if (darwin) {
    template = template.replace('<string>com.webmux.server</string>', `<string>${label}</string>`)
      .replace('<key>EnvironmentVariables</key>\n    <dict>', '<key>EnvironmentVariables</key>\n    <dict>\n' +
        Object.entries(environment).map(([key, value]) => `<key>${key}</key><string>${value}</string>`).join('\n'));
    await fs.writeFile(definition, template);
    const lint = spawnSync('plutil', ['-lint', definition], { encoding: 'utf8' });
    assert.equal(lint.status, 0, lint.stdout + lint.stderr);
    // Fail before registration if a template edit stopped any isolation rewrite.
    for (const [key, expected] of Object.entries({ Label: label, 'EnvironmentVariables.WEBMUX_HOME': home,
      'EnvironmentVariables.HTTP_PORT': String(address.port), 'EnvironmentVariables.WEBMUX_SLAVE_HOST': '' })) {
      const extracted = spawnSync('plutil', ['-extract', key, 'raw', '-o', '-', definition], { encoding: 'utf8' });
      assert.equal(extracted.status, 0, extracted.stderr); assert.equal(extracted.stdout.trim(), expected);
    }
  } else {
    // Appending a Service section overrides inherited manager environment.
    // Identity overrides adapt the user-service template to the system manager.
    if (makeMode) template = await fs.readFile(path.join(sourceRoot, 'service', templateName), 'utf8');
    template += '\n[Unit]\nStartLimitIntervalSec=0\n[Service]\n' + (makeMode ? '' : `User=${uid}\nGroup=${process.getgid!()}\n`) +
      Object.entries(environment).map(([key, value]) => `Environment="${key}=${value}"`).join('\n') + '\n';
    await fs.writeFile(definition, template, { mode: 0o600, flag: 'wx' });
    definitionCreated = true;
  }
  const base = `http://127.0.0.1:${address.port}`;
  async function healthy(): Promise<boolean> {
    try {
      const response = await fetch(`${base}/api/health`, { signal: AbortSignal.timeout(1000) });
      const value: unknown = await response.json();
      return response.ok && typeof value === 'object' && value !== null && 'name' in value && value.name === label;
    } catch { return false; }
  }
  registered = true;
  if (makeMode) {
    // Supply the same validated template with only fixture identity/environment
    // substitutions. Make still invokes the real serializer and service commands.
    await fs.writeFile(path.join(root, 'service', templateName), template);
    await fs.unlink(definition);
    makeControl(installAll ? 'install-all' : 'install-server');
    if (installAll) await fs.access(path.join(temporary, 'client bin/webmux-client'));
    if (!darwin) {
      await fs.mkdir(path.dirname(oldBinary), { recursive: true });
      await fs.copyFile(path.join(root, 'bin/webmux'), oldBinary);
      await fs.mkdir(dropIns, { recursive: true });
      await fs.rm(managedOverride);
      await fs.writeFile(releaseOverride, releasePolicy);
      await fs.writeFile(releaseEnvironment, releaseVariables);
      systemctl(['daemon-reload']);
      systemctl(['restart', label]);
      await waitFor(healthy, 'startup under the versioned override');
      const oldPID = property('MainPID');
      assert.equal(await fs.readlink(`/proc/${oldPID}/exe`), oldBinary);
      const migration = makeControl('install-server');
      await waitFor(healthy, 'startup after migrating the stale override');
      assert.equal(await fs.readFile(releaseOverride, 'utf8'), releasePolicy);
      assert.equal(await fs.readFile(releaseEnvironment, 'utf8'), releaseVariables);
      const pid = property('MainPID');
      assert.notEqual(pid, oldPID);
      installed = await fs.readlink(`/proc/${pid}/exe`);
      assert.match(path.relative(installRoot, installed), /^releases\/source-[0-9a-f]{64}\/bin\/webmux$/);
      const runtime = path.dirname(path.dirname(installed));
      assert.equal(await fs.readlink(`/proc/${pid}/cwd`), runtime);
      assert((await fs.readFile(`/proc/${pid}/environ`, 'utf8')).split('\0').includes(`WEBMUX_ROOT=${runtime}`));
      assert.equal(property('TimeoutStopUSec'), '17s');
      assert.equal(property('RestartUSec'), '17s');
      const inode = await fs.stat(installed, { bigint: true });
      const blockedOverride = path.join(dropIns, '~~unsupported-launch.conf');
      const runningPID = property('MainPID');
      try {
        await fs.writeFile(blockedOverride, `[Service]\nExecStart=\nExecStart="${oldBinary}"\n`);
        const refused = makeControl('install-server', false);
        assert.match(refused, /effective ExecStart must launch/);
        assert(refused.includes(blockedOverride));
        assert.equal(property('MainPID'), runningPID, 'unsupported override interrupted the running service');
        await waitFor(healthy, 'service preserved after a refused installation');
      } finally {
        await fs.rm(blockedOverride, { force: true });
        systemctl(['daemon-reload']);
      }
      // Removing the build location must not affect service restart or UI.
      await fs.rename(root, `${root}.hidden`);
      try {
        systemctl(['restart', label]);
        await waitFor(healthy, 'startup without the build location');
        const proc = `/proc/${property('MainPID')}`;
        assert.equal(await fs.readlink(`${proc}/exe`), installed);
        assert.equal(await fs.readlink(`${proc}/cwd`), runtime);
        const variables = (await fs.readFile(`${proc}/environ`, 'utf8')).split('\0');
        assert(variables.includes(`WEBMUX_ROOT=${runtime}`));
        assert(variables.includes('WEBMUX_SMOKE_LEGACY=preserved'));
        const ui = await fetch(base, { signal: AbortSignal.timeout(5000) });
        assert(ui.ok);
        assert.match(await ui.text(), /<html/i);
      } finally { await fs.rename(`${root}.hidden`, root); }
      assert.match(migration, /Verified .*source revision:/);
      const upgraded = makeControl('install-server');
      await waitFor(healthy, 'repeat installation');
      const repeated = await fs.stat(`/proc/${property('MainPID')}/exe`, { bigint: true });
      assert.equal(repeated.dev, inode.dev);
      assert.equal(repeated.ino, inode.ino);
      const candidate = spawnSync(path.join(root, 'bin/webmux'), ['--build-info'], { encoding: 'utf8', timeout: 5000 });
      assert.equal(candidate.status, 0, candidate.stderr);
      const build = JSON.parse(candidate.stdout);
      assert(upgraded.includes(`source revision: ${build.revision ?? 'unavailable'}`), upgraded);
      const response = await fetch(`${base}/api/server-info`, { signal: AbortSignal.timeout(5000) });
      assert.equal(response.status, 200);
      assert.deepEqual((await response.json()).build, build);
    }
  } else if (darwin) launch(['bootstrap', domain, definition]);
  else {
    systemctl(['link', '--runtime', definition]);
    systemctl(['daemon-reload']);
  }
  let auth = '';
  let previousPID = '';
  for (let round = 0; round < 2; round++) {
    if (makeMode) { if (round) makeControl('start'); }
    else if (darwin) { if (round) launch(['kickstart', target]); }
    else systemctl(['start', label]);
    await waitFor(healthy, 'native service startup');
    let pid: string | undefined;
    if (darwin) {
      const service = launch(['print', target]);
      assert.match(service, /state = running/);
      pid = service.match(/\bpid = ([1-9][0-9]*)/)?.[1];
    } else {
      assert.equal(property('ActiveState'), 'active');
      if (!makeMode) assert.equal(property('User'), String(uid));
      assert.equal(property('KillMode'), 'mixed');
      pid = property('MainPID');
      assert.match(pid, /^[1-9][0-9]*$/);
    }
    assert(pid); assert.notEqual(pid, previousPID, 'Restart reused the prior process'); previousPID = pid;
    const response = await fetch(base, { signal: AbortSignal.timeout(5000) });
    assert(response.ok); assert.match(await response.text(), /<html/i);
    assert.equal(await fs.readFile(appFile, 'utf8'), app, 'Service rewrote application configuration');
    const current = await fs.readFile(authFile, 'utf8');
    assert.match(current, /jwt_secret:/);
    if (round) assert.equal(current, auth, 'Signing secret changed across service restart');
    auth = current;
    if (darwin && round === 1) {
      const before = await (await fetch(`${base}/api/setup/macos`)).json() as { skipped: boolean; status: { supported: boolean; instance: string; permission_target: string } };
      assert(before.status.supported);
      if (makeMode) assert(before.status.permission_target.endsWith('/WebMux.app'));
      const setupAction = async (action: string, transport?: string) => {
        const response = await fetch(`${base}/api/setup/macos`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ action, transport }), signal: AbortSignal.timeout(10000) });
        assert(response.ok, await response.clone().text());
        return response;
      };
      await setupAction('skip');
      if (process.env.WEBMUX_TEST_MACOS_PERMISSIONS === '1') {
        for (const transport of ['local', 'ssh']) {
          const checked = await (await setupAction('check', transport)).json() as { state: string };
          assert(['allowed', 'denied', 'waiting', 'unavailable'].includes(checked.state));
          console.log(`macOS ${transport} permission check: ${checked.state}`);
        }
      }
      assert.equal((await setupAction('restart')).status, 202);
      await waitFor(async () => {
        try {
          const response = await fetch(`${base}/api/setup/macos`, { signal: AbortSignal.timeout(1000) });
          const next = await response.json() as typeof before;
          return response.ok && next.skipped && next.status.instance !== before.status.instance;
        } catch { return false; }
      }, 'guided restart and persisted setup preference');
      console.log('macOS app identity, guided restart, and persisted skip verified');
    }
    const created = await fetch(`${base}/api/sessions`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, signal: AbortSignal.timeout(5000),
      body: JSON.stringify({ hostname: 'localhost', username: 'fixture', transport: 'exec', exec_command: '/bin/sh' }),
    });
    assert(created.ok, `Session creation: ${created.status}`);
    const session: unknown = await created.json();
    assert(session && typeof session === 'object' && 'id' in session && typeof session.id === 'string');
    let output = '';
    let socketError = false;
    socket = new WebSocket(`ws://127.0.0.1:${address.port}/api/term/${session.id}`);
    socket.addEventListener('error', () => { socketError = true; });
    socket.addEventListener('message', event => {
      const value: unknown = JSON.parse(String(event.data));
      if (value && typeof value === 'object' && 'type' in value && value.type === 'output'
        && 'data' in value && typeof value.data === 'string') output += value.data;
    });
    await waitFor(async () => { assert(!socketError); return socket?.readyState === WebSocket.OPEN; }, 'terminal connection');
    // The resulting marker and PID are absent from input, so input echo cannot satisfy the check.
    const marker = `service-${round}-${randomBytes(8).toString('hex')}`;
    socket.send(JSON.stringify({ type: 'input', data: `printf 'child:%s\\n' "$$"; i=0; while [ "$i" -lt 128 ]; do printf '%s:%s\\n' '${marker}' "$i"; i=$((i+1)); done\r` }));
    const expected = Array.from({ length: 128 }, (_, index) => `${marker}:${index}\n`).join('');
    await waitFor(async () => output.replaceAll('\r', '').includes(expected), 'complete terminal output');
    const childPID = Number(output.match(/child:([1-9][0-9]*)/)?.[1]);
    assert(Number.isSafeInteger(childPID) && childPID > 1);
    process.kill(childPID, 0);
    const restarting = makeMode && round === 1;
    if (makeMode) makeControl(restarting ? 'restart' : 'stop');
    else if (darwin) launch(['kill', 'SIGTERM', target]);
    else systemctl(['stop', label]);
    if (restarting) {
      await waitFor(healthy, 'Make restart startup');
      let nextPID: string | undefined;
      if (darwin) {
        const restarted = launch(['print', target]);
        assert.match(restarted, /state = running/);
        nextPID = restarted.match(/\bpid = ([1-9][0-9]*)/)?.[1];
      } else {
        assert.equal(property('ActiveState'), 'active');
        nextPID = property('MainPID'); assert.match(nextPID, /^[1-9][0-9]*$/);
      }
      assert(nextPID && nextPID !== pid, 'Make restart did not replace the backend');
      assert.equal(await fs.readFile(appFile, 'utf8'), app);
      assert.equal(await fs.readFile(authFile, 'utf8'), auth);
      await waitFor(async () => {
        const restored = await fetch(`${base}/api/sessions/${session.id}`, { signal: AbortSignal.timeout(1000) });
        const value: unknown = await restored.json();
        return restored.ok && value !== null && typeof value === 'object' && 'id' in value && value.id === session.id
          && 'state' in value && value.state === 'connected';
      }, 'persistent terminal restoration after Make restart');
    } else {
      await waitFor(async () => !await healthy(), 'service listener shutdown');
      await waitFor(async () => {
        if (!darwin) return property('ActiveState') === 'inactive' && property('MainPID') === '0' &&
          property('Result') === 'success' && property('ExecMainStatus') === '0';
        const stopped = launch(['print', target]);
        return /last exit code = 0/.test(stopped) && !/\bpid = [1-9]/.test(stopped) && !/state = running/.test(stopped);
      }, 'graceful native exit');
    }
    await waitFor(async () => socket?.readyState === WebSocket.CLOSED, 'terminal socket shutdown');
    socket = undefined;
    await waitFor(async () => {
      try { process.kill(childPID, 0); return false; }
      catch (error) { assert(error instanceof Error && 'code' in error && error.code === 'ESRCH'); return true; }
    }, 'PTY child exit');
    const directory = path.join(home, 'logs/sessions');
    const files = (await fs.readdir(directory)).filter(name => name.startsWith(`session-${session.id}-`));
    if (!restarting) assert.equal(files.length, 1);
    // Restart restores persistent terminals and opens a new transcript. Check
    // the generation which actually produced this round's acknowledged output.
    const transcripts = await Promise.all(files.map(file => fs.readFile(path.join(directory, file), 'utf8')));
    const matching = transcripts.filter(text => text.replaceAll('\r', '').includes(expected));
    assert.equal(matching.length, 1, 'Expected one transcript containing this generation’s output');
    const transcript = matching[0]!;
    assert(transcript.replaceAll('\r', '').includes(expected), 'Shutdown lost acknowledged terminal output');
    assert.match(transcript, /\[webmux transcript stopped .* reason=shutdown\]\r?\n$/);
  }
  retainedConfiguration = [app, auth];
} finally {
  socket?.close();
  if (!registered && definitionCreated) await fs.rm(definition, { force: true });
  if (registered && makeMode) {
    try {
      makeControl(installAll ? 'uninstall-all' : 'uninstall-server');
      await waitFor(async () => darwin ? launch(['print', target], false) === '' : property('LoadState') === 'not-found', 'Make uninstall registration cleanup');
      await assert.rejects(fs.access(definition), { code: 'ENOENT' });
      if (installAll) await assert.rejects(fs.access(path.join(temporary, 'client bin/webmux-client')), { code: 'ENOENT' });
      if (installed && retainedConfiguration) {
        await assert.rejects(fs.access(managedOverride), { code: 'ENOENT' });
        assert.equal(await fs.readFile(releaseOverride, 'utf8'), releasePolicy);
        assert.equal(await fs.readFile(releaseEnvironment, 'utf8'), releaseVariables);
        await fs.access(oldBinary, fs.constants.X_OK);
        await fs.access(installed, fs.constants.X_OK);
        assert.deepEqual(await Promise.all([appFile, authFile].map(file => fs.readFile(file, 'utf8'))), retainedConfiguration);
        console.log('Linux runtime migration, repeat installation and uninstall preservation verified');
      }
    } finally {
      if (!darwin) await fs.rm(dropIns, { recursive: true, force: true });
      await fs.rm(temporary, { recursive: true, force: true });
    }
  }
  if (registered && !darwin && !makeMode) {
    systemctl(['stop', label]);
    systemctl(['disable', '--runtime', label]);
    systemctl(['daemon-reload']);
    assert.equal(property('LoadState'), 'not-found', 'Fixture unit remains registered');
  }
  if (registered && darwin && launch(['print', target], false)) {
    launch(['bootout', target]);
    assert.equal(launch(['print', target], false), '', 'Fixture service remains registered');
  }
  if (!registered || !makeMode) await fs.rm(temporary, { recursive: true, force: true });
}
console.log(`Native Unix ${makeMode ? 'Make installer' : 'service template'} passed startup, UI, active PTY shutdown, transcript drain and restart in ${darwin ? domain : makeMode ? 'systemd user manager' : 'systemd (unprivileged service)'}`);
