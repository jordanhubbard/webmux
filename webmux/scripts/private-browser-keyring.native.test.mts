// Explicit Linux qualification: node --test scripts/private-browser-keyring.native.test.mts
// Requires dbus-daemon, busctl and gnome-keyring-daemon. No simulated provider.
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import { spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { withPrivateBrowserKeyring } from './private-browser-keyring.mts';

test('native encrypted fixture owns its service, isolates parallel buses and removes both on callback failure', async () => {
  assert.equal(process.platform, 'linux', 'Run this native qualification on Linux');
  const roots: string[] = [], pids: number[] = [], addresses: string[] = [];
  const failure = new Error('controlled application failure');
  const originalAddress = process.env.DBUS_SESSION_BUS_ADDRESS;
  await assert.rejects(withPrivateBrowserKeyring(process.env, async first => {
    await withPrivateBrowserKeyring(process.env, async second => {
      for (const env of [first, second]) {
        const root = path.dirname(env.XDG_DATA_HOME!);
        roots.push(root); addresses.push(env.DBUS_SESSION_BUS_ADDRESS!);
        assert.equal(fs.statSync(root).mode & 0o777, 0o700);
        assert.equal(env.HOME, process.env.HOME);
        assert.equal(env.WEBMUX_HOME, process.env.WEBMUX_HOME);
        const query = (...args: string[]) => {
          const result = spawnSync('busctl', ['--address', env.DBUS_SESSION_BUS_ADDRESS!, ...args], { env, encoding: 'utf8', timeout: 2000 });
          assert.equal(result.status, 0, result.stderr);
          return result.stdout.trim();
        };
        pids.push(Number(query('call', 'org.freedesktop.DBus', '/org/freedesktop/DBus', 'org.freedesktop.DBus',
          'GetConnectionUnixProcessID', 's', 'org.freedesktop.secrets').split(' ')[1]));
        assert.equal(query('get-property', 'org.freedesktop.secrets', '/org/freedesktop/secrets/collection/login',
          'org.freedesktop.Secret.Collection', 'Locked'), 'b false');
        const vault = fs.readFileSync(path.join(root, 'data/keyrings/login.keyring'));
        assert.equal(vault.subarray(0, 16).toString(), 'GnomeKeyring\n\r\0\n');
        // Binary encrypted keyring format; a plaintext keyfile starts with '['.
        assert.ok(vault.length > 100);
      }
      assert.notEqual(addresses[0], addresses[1]);
      assert.notEqual(pids[0], pids[1]);
      throw failure;
    });
  }), error => error === failure);
  for (const root of roots) assert.equal(fs.existsSync(root), false);
  for (const pid of pids) assert.throws(() => process.kill(pid, 0), { code: 'ESRCH' });
  assert.equal(process.env.DBUS_SESSION_BUS_ADDRESS, originalAddress);
});

test('real Playwright resolves the same installed engine before and inside the private credential fixture', async () => {
  assert.equal(process.platform, 'linux');
  const require = createRequire(import.meta.url);
  const module = require.resolve('@playwright/test');
  const env = { ...process.env };
  delete env.PLAYWRIGHT_BROWSERS_PATH;
  const executable = (childEnv: NodeJS.ProcessEnv) => {
    const child = spawnSync(process.execPath,
      ['-e', 'console.log(require(process.argv[1]).chromium.executablePath())', module],
      { env: childEnv, encoding: 'utf8', timeout: 5000 });
    assert.equal(child.status, 0, child.stderr);
    return child.stdout.trim();
  };
  const before = executable(env);
  await withPrivateBrowserKeyring(env, async privateEnv => {
    assert.notEqual(privateEnv.XDG_CACHE_HOME, env.XDG_CACHE_HOME);
    assert.equal(executable(privateEnv), before);
  });
});

test('native Go keeps its implicit compiled-package cache across private credential fixtures', async () => {
  assert.equal(process.platform, 'linux');
  const env = { ...process.env };
  delete env.GOCACHE;
  const cache = (childEnv: NodeJS.ProcessEnv) => {
    const child = spawnSync('go', ['env', 'GOCACHE'], { env: childEnv, encoding: 'utf8', timeout: 5000 });
    assert.equal(child.status, 0, child.stderr);
    return child.stdout.trim();
  };
  const before = cache(env);
  await withPrivateBrowserKeyring(env, async privateEnv => {
    assert.notEqual(privateEnv.XDG_CACHE_HOME, env.XDG_CACHE_HOME);
    assert.equal(cache(privateEnv), before);
  });
});

// Fault injection changes only observations on an owned, real private service.
// A later pass is not attribution of an earlier startup failure.
test('private service readiness waits within its original budget and refuses unsafe observations', async () => {
  assert.equal(process.platform, 'linux');
  const busctl = spawnSync('sh', ['-c', 'command -v busctl'], { encoding: 'utf8' }).stdout.trim();
  assert.ok(path.isAbsolute(busctl));
  assert.equal(spawnSync('python3', ['--version']).status, 0, 'Native readiness controls require Python 3');
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'wm-readiness-'));
  const record = path.join(root, 'observations.json');
  // The shim never sees the password or daemon stdin. It first queries the real
  // private bus; only its fixed owner/Locked observations are fault-injected.
  fs.writeFileSync(path.join(root, 'busctl'), `#!/usr/bin/env python3
import os, sys, subprocess, json, signal
real = ${JSON.stringify(busctl)}
record = ${JSON.stringify(record)}
mode = os.environ['WEBMUX_READINESS_CONTROL']
r = subprocess.run([real, *sys.argv[1:]], stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=2)
try:
 with open(record) as f: state = json.load(f)
except FileNotFoundError: state = {'owners': 0, 'collections': 0, 'pid': 0}
owner = 'GetConnectionUnixProcessID' in sys.argv
collection = 'get-property' in sys.argv
if owner and r.returncode == 0:
 state['owners'] += 1
 state['pid'] = int(r.stdout.decode().strip().split()[1])
 if 'busPid' not in state:
  address = sys.argv[sys.argv.index('--address')+1]
  bus = subprocess.run([real, '--address', address, 'call', 'org.freedesktop.DBus', '/org/freedesktop/DBus', 'org.freedesktop.DBus', 'GetConnectionUnixProcessID', 's', 'org.freedesktop.DBus'], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=2)
  assert bus.returncode == 0
  state['busPid'] = int(bus.stdout.decode().strip().split()[1])
  state['root'] = os.path.dirname(os.environ['XDG_DATA_HOME'])
 if mode == 'foreign': r.stdout = ('u '+str(state['pid']+1)+'\\n').encode()
 if mode == 'exit': os.kill(state['pid'], signal.SIGTERM); r.returncode = 1
 if mode == 'interrupt': os.kill(os.getppid(), signal.SIGTERM); r.returncode = 1
if collection:
 state['collections'] += 1
 if mode == 'delayed' and state['collections'] <= 3:
  assert r.returncode == 0 and r.stdout.strip() == b'b false'
  r.returncode = 1
 if mode == 'missing': r.returncode = 1
 if mode == 'invalid': r.stdout = b'private-value-must-not-appear-in-errors'
 if mode == 'locked': r.stdout = b'b true'
with open(record, 'w') as f: json.dump(state, f)
sys.stdout.buffer.write(r.stdout)
sys.stderr.buffer.write(r.stderr)
sys.exit(r.returncode)
`, { mode: 0o700 });
  try {
    for (const mode of ['delayed', 'locked', 'missing', 'invalid', 'foreign', 'exit', 'interrupt'] as const) {
      fs.rmSync(record, { force: true });
      let admitted = false;
      const started = Date.now();
      const env = { ...process.env, PATH: root + path.delimiter + process.env.PATH, WEBMUX_READINESS_CONTROL: mode };
      const operation = withPrivateBrowserKeyring(env, async privateEnv => {
        admitted = true;
        assert.equal(mode, 'delayed');
        const real = spawnSync(busctl, ['--address', privateEnv.DBUS_SESSION_BUS_ADDRESS!, 'get-property',
          'org.freedesktop.secrets', '/org/freedesktop/secrets/collection/login', 'org.freedesktop.Secret.Collection', 'Locked'],
        { env: privateEnv, encoding: 'utf8', timeout: 2000 });
        assert.equal(real.status, 0);
        assert.equal(real.stdout.trim(), 'b false');
        assert.equal(fs.readFileSync(path.join(privateEnv.XDG_DATA_HOME!, 'keyrings/login.keyring')).subarray(0, 16).toString(), 'GnomeKeyring\n\r\0\n');
      }).catch(error => {
        // Retain bounded observations even when the real provider exits before
        // an injected deadline control. Never turn that exit into a passing
        // timeout control or print D-Bus/provider output.
        const state = fs.existsSync(record) ? JSON.parse(fs.readFileSync(record, 'utf8')) : {};
        console.log(JSON.stringify({ readinessControl: mode, admitted, elapsedMs: Date.now() - started,
          owners: state.owners ?? 0, collections: state.collections ?? 0, outcome: 'operation-refused' }));
        throw error;
      });
      if (mode === 'delayed') await operation;
      else await assert.rejects(operation, (error: Error & { cause?: Error }) => {
        const expected = { locked: 'collection-locked', missing: 'collection-unavailable', invalid: 'collection-invalid',
          foreign: 'owner mismatch', exit: 'Secret Service exited', interrupt: 'startup interrupted' }[mode];
        assert.ok(error.cause?.message.includes(expected!), mode + ': ' + error.cause?.message);
        if (mode === 'exit') assert.match(error.cause!.message, /code=0; signal=null|code=null; signal=SIGTERM/);
        assert.ok(!String(error.cause).includes('private-value-must-not-appear-in-errors'));
        return true;
      });
      assert.equal(admitted, mode === 'delayed', mode);
      const state = JSON.parse(fs.readFileSync(record, 'utf8'));
      console.log(JSON.stringify({ readinessControl: mode, admitted, elapsedMs: Date.now() - started, owners: state.owners, collections: state.collections }));
      assert.throws(() => process.kill(state.pid, 0), { code: 'ESRCH' });
      assert.throws(() => process.kill(state.busPid, 0), { code: 'ESRCH' });
      assert.equal(fs.existsSync(state.root), false);
      if (mode === 'delayed') assert.ok(state.collections >= 4);
      if (['locked', 'missing', 'invalid'].includes(mode)) assert.ok(Date.now() - started >= 7900);
      assert.ok(Date.now() - started < 11000, 'Original startup budget must remain bounded');
    }
  } finally { fs.rmSync(root, { recursive: true, force: true }); }
});
