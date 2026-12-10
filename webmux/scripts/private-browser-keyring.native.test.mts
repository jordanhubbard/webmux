// Explicit Linux qualification: node --test scripts/private-browser-keyring.native.test.mts
// Requires dbus-daemon, busctl and gnome-keyring-daemon. No simulated provider.
import test, { mock } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawnSync, type SpawnSyncOptionsWithStringEncoding } from 'node:child_process';
import { createRequire, syncBuiltinESMExports } from 'node:module';
import { withPrivateBrowserKeyring } from './private-browser-keyring.mts';

const queryScript = path.join(import.meta.dirname, 'private-keyring-query.py');
const queryLocked = (env: NodeJS.ProcessEnv, pid: number) => spawnSync('/usr/bin/python3',
  ['-I', queryScript, env.DBUS_SESSION_BUS_ADDRESS!, String(pid), '2000'],
  { env, encoding: 'utf8', timeout: 2000 });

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
        const locked = queryLocked(env, pids.at(-1)!);
        assert.equal(locked.status, 0);
        assert.equal(locked.stdout.trim(), 'b false');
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

test('a long inherited temporary directory leaves room for the browser socket', async t => {
  assert.equal(process.platform, 'linux');
  const parent = fs.mkdtempSync('/tmp/wm-keyring-long-');
  t.after(() => fs.rmSync(parent, { recursive: true, force: true }));
  const inherited = path.join(parent, 'nested-fixture-directory');
  fs.mkdirSync(inherited, { mode: 0o700 });
  t.mock.method(os, 'tmpdir', () => inherited);

  let directory = '';
  await withPrivateBrowserKeyring(process.env, async env => {
    directory = path.dirname(env.TMPDIR!);
    const socket = path.join(env.TMPDIR!, 'com.google.Chrome.XXXXXX', 'SingletonSocket');
    assert.ok(Buffer.byteLength(socket) < 108, 'Chrome requires room for the Unix socket terminator');
    assert.equal(fs.statSync(directory).mode & 0o777, 0o700);
    assert.equal(path.dirname(env.XDG_DATA_HOME!), directory);
    assert.ok(env.DBUS_SESSION_BUS_ADDRESS!.startsWith(`unix:path=${directory}/bus,`));
  });
  assert.equal(fs.existsSync(directory), false);
  assert.deepEqual(fs.readdirSync(inherited), []);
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
  const telemetry = (childEnv: NodeJS.ProcessEnv) => {
    const child = spawnSync('go', ['env', '-json', 'GOTELEMETRYDIR', 'GOTELEMETRY'],
      { env: childEnv, encoding: 'utf8', timeout: 5000 });
    assert.equal(child.status, 0, child.stderr);
    return JSON.parse(child.stdout) as { GOTELEMETRYDIR: string; GOTELEMETRY: string };
  };
  const before = cache(env);
  const originalTelemetry = telemetry(env);
  let root = '';
  await withPrivateBrowserKeyring(env, async privateEnv => {
    root = path.dirname(privateEnv.XDG_CONFIG_HOME!);
    assert.notEqual(privateEnv.XDG_CACHE_HOME, env.XDG_CACHE_HOME);
    assert.equal(cache(privateEnv), before);
    assert.deepEqual(telemetry(privateEnv), originalTelemetry);
  });
  assert.equal(fs.existsSync(root), false);
});

// Inject observations after real queries, never replace the private provider.
// Restoring the builtin after every case keeps the seam out of application code.
test('private service readiness waits within its original budget and refuses unsafe observations', async () => {
  assert.equal(process.platform, 'linux');
  const childProcess = createRequire(import.meta.url)('node:child_process') as typeof import('node:child_process');
  const realSpawnSync = spawnSync;
  for (const mode of ['delayed', 'locked', 'missing', 'invalid', 'foreign', 'exit', 'interrupt', 'interrupt-ready'] as const) {
    const state = { owners: 0, collections: 0, injected: 0, pid: 0, busPid: 0, root: '' };
    let admitted = false;
    const started = Date.now();
    const controlled = mock.method(childProcess, 'spawnSync', ((file: string, args: string[], options: SpawnSyncOptionsWithStringEncoding) => {
      let result = realSpawnSync(file, args, options);
      const owner = file === 'busctl' && args.includes('GetConnectionUnixProcessID') && args.at(-1) === 'org.freedesktop.secrets';
      const collection = file === '/usr/bin/python3' && args.includes(queryScript);
      if (owner && result.status === 0) {
        state.owners++;
        state.pid = Number(result.stdout.trim().split(' ')[1]);
        if (!state.busPid) {
          const address = args[args.indexOf('--address') + 1]!;
          const bus = realSpawnSync('busctl', ['--address', address, 'call', 'org.freedesktop.DBus', '/org/freedesktop/DBus',
            'org.freedesktop.DBus', 'GetConnectionUnixProcessID', 's', 'org.freedesktop.DBus'], options);
          assert.equal(bus.status, 0);
          state.busPid = Number(bus.stdout.trim().split(' ')[1]);
          state.root = path.dirname(options.env!.XDG_DATA_HOME!);
        }
        if (mode === 'foreign') result = { ...result, stdout: `u ${state.pid + 1}\n` };
        if (mode === 'exit') { process.kill(state.pid, 'SIGTERM'); result = { ...result, status: 1 }; }
        if (mode === 'interrupt') { process.kill(process.pid, 'SIGTERM'); result = { ...result, status: 1 }; }
      }
      if (collection) {
        state.collections++;
        // First require a real unlocked observation; provider failure must not
        // masquerade as an injected missing/locked/invalid state.
        if (result.status === 0) {
          assert.equal(result.stdout.trim(), 'b false');
          if (mode === 'interrupt-ready') process.kill(process.pid, 'SIGTERM');
          if (mode === 'delayed' && state.injected < 3) {
            state.injected++; result = { ...result, status: 1 };
          }
          if (mode === 'missing') { state.injected++; result = { ...result, status: 1 }; }
          if (mode === 'locked') { state.injected++; result = { ...result, stdout: 'b true\n' }; }
          if (mode === 'invalid') { state.injected++; result = { ...result, stdout: 'private-value-must-not-appear-in-errors' }; }
        }
      }
      return result;
    }) as typeof spawnSync);
    syncBuiltinESMExports();
    try {
      const operation = withPrivateBrowserKeyring(process.env, async privateEnv => {
        admitted = true;
        assert.equal(mode, 'delayed');
        const actual = queryLocked(privateEnv, state.pid);
        assert.equal(actual.status, 0);
        assert.equal(actual.stdout.trim(), 'b false');
        assert.equal(fs.readFileSync(path.join(privateEnv.XDG_DATA_HOME!, 'keyrings/login.keyring')).subarray(0, 16).toString(), 'GnomeKeyring\n\r\0\n');
      });
      if (mode === 'delayed') await operation;
      else await assert.rejects(operation, (error: Error & { cause?: Error }) => {
        const expected = { locked: 'collection-locked', missing: 'collection-unavailable', invalid: 'collection-invalid',
          foreign: 'owner mismatch', exit: 'Secret Service exited', interrupt: 'startup interrupted',
          'interrupt-ready': 'startup interrupted' }[mode];
        assert.ok(error.cause?.message.includes(expected!), mode + ': ' + error.cause?.message);
        if (mode === 'exit') assert.match(error.cause!.message, /code=0; signal=null|code=null; signal=SIGTERM/);
        assert.ok(!String(error.cause).includes('private-value-must-not-appear-in-errors'));
        return true;
      });
      assert.equal(admitted, mode === 'delayed', mode);
      if (mode === 'delayed') assert.equal(state.injected, 3);
      if (['locked', 'missing', 'invalid'].includes(mode)) {
        assert.ok(state.injected > 0);
        assert.ok(Date.now() - started >= 7900);
      }
      assert.ok(Date.now() - started < 11000, 'Original startup budget must remain bounded');
    } finally {
      controlled.mock.restore();
      syncBuiltinESMExports();
      console.log(JSON.stringify({ readinessControl: mode, admitted, elapsedMs: Date.now() - started,
        owners: state.owners, collections: state.collections, injected: state.injected }));
      if (state.pid) assert.throws(() => process.kill(state.pid, 0), { code: 'ESRCH' });
      if (state.busPid) assert.throws(() => process.kill(state.busPid, 0), { code: 'ESRCH' });
      if (state.root) assert.equal(fs.existsSync(state.root), false);
    }
  }
});

test('final collection query budget exhaustion retains the last readiness diagnostic', async () => {
  assert.equal(process.platform, 'linux');
  const childProcess = createRequire(import.meta.url)('node:child_process') as typeof import('node:child_process');
  const realSpawnSync = spawnSync;
  const wall = Date.now();
  const started = performance.now();
  let clock = wall, observedInvalid = false, timedOut = false, admitted = false;
  let pid = 0, busPid = 0, root = '';
  // Move only the clock to the last millisecond after an actual encrypted
  // collection observation. A real-time fallback preserves the original bound
  // if the provider never becomes ready; this is not an eight-second soak.
  const controlledClock = mock.method(Date, 'now', () =>
    performance.now() - started >= 8000 ? wall + 8000 : clock);
  const controlledSpawn = mock.method(childProcess, 'spawnSync', ((file: string, args: string[], options: SpawnSyncOptionsWithStringEncoding) => {
    let result = realSpawnSync(file, args, options);
    if (file === 'busctl' && args.at(-1) === 'org.freedesktop.secrets' && result.status === 0) {
      pid = Number(result.stdout.trim().split(' ')[1]);
      root = path.dirname(options.env!.XDG_DATA_HOME!);
      if (!busPid) {
        const bus = realSpawnSync('busctl', ['--address', options.env!.DBUS_SESSION_BUS_ADDRESS!, 'call',
          'org.freedesktop.DBus', '/org/freedesktop/DBus', 'org.freedesktop.DBus',
          'GetConnectionUnixProcessID', 's', 'org.freedesktop.DBus'], options);
        assert.equal(bus.status, 0);
        busPid = Number(bus.stdout.trim().split(' ')[1]);
      }
      if (observedInvalid) clock = wall + 7999;
    }
    if (file === '/usr/bin/python3' && args.includes(queryScript)) {
      if (!observedInvalid && result.status === 0) {
        assert.equal(result.stdout.trim(), 'b false');
        assert.equal(fs.readFileSync(path.join(root, 'data/keyrings/login.keyring')).subarray(0, 16).toString(),
          'GnomeKeyring\n\r\0\n');
        observedInvalid = true;
        result = { ...result, stdout: 'private-value-must-not-appear-in-errors' };
      } else if (observedInvalid) {
        assert.equal(args.at(-1), '1');
        assert.equal(options.timeout, 1);
        assert.ok(result.error && 'code' in result.error);
        assert.equal(result.error.code, 'ETIMEDOUT', 'Require an actual truncated Python query timeout');
        timedOut = true;
      }
    }
    return result;
  }) as typeof spawnSync);
  syncBuiltinESMExports();
  try {
    await assert.rejects(withPrivateBrowserKeyring(process.env, async () => { admitted = true; }),
      (error: Error & { cause?: Error }) => {
        assert.match(error.cause?.message ?? '', /startup timed out \(collection-invalid\)/);
        assert.ok(!String(error.cause).includes('private-value-must-not-appear-in-errors'));
        return true;
      });
    assert.ok(observedInvalid);
    assert.ok(timedOut);
    assert.equal(admitted, false);
  } finally {
    controlledSpawn.mock.restore();
    controlledClock.mock.restore();
    syncBuiltinESMExports();
    console.log(JSON.stringify({ readinessControl: 'final-query-budget', admitted, observedInvalid, timedOut,
      actualElapsedMs: Math.round(performance.now() - started), controlledElapsedMs: clock - wall }));
    if (pid) assert.throws(() => process.kill(pid, 0), { code: 'ESRCH' });
    if (busPid) assert.throws(() => process.kill(busPid, 0), { code: 'ESRCH' });
    if (root) assert.equal(fs.existsSync(root), false);
  }
});

test('early collection transport timeout remains the original error', async () => {
  assert.equal(process.platform, 'linux');
  const childProcess = createRequire(import.meta.url)('node:child_process') as typeof import('node:child_process');
  const realSpawnSync = spawnSync;
  let transportError: Error | undefined, admitted = false, root = '', pid = 0;
  const controlled = mock.method(childProcess, 'spawnSync', ((file: string, args: string[], options: SpawnSyncOptionsWithStringEncoding) => {
    if (file !== '/usr/bin/python3' || !args.includes(queryScript)) return realSpawnSync(file, args, options);
    assert.equal(options.timeout, 2000, 'This query still has its full per-query budget');
    const ready = realSpawnSync(file, args, options);
    assert.equal(ready.status, 0);
    assert.equal(ready.stdout.trim(), 'b false');
    root = path.dirname(options.env!.XDG_DATA_HOME!);
    pid = Number(args[3]);
    // Inject a genuine transport timeout from the same owned GIO query, while
    // leaving the fixture's full startup/per-query budget untouched.
    const failed = realSpawnSync(file, args, { ...options, timeout: 1 });
    assert.ok(failed.error && 'code' in failed.error);
    assert.equal(failed.error.code, 'ETIMEDOUT');
    transportError = failed.error;
    return failed;
  }) as typeof spawnSync);
  syncBuiltinESMExports();
  try {
    await assert.rejects(withPrivateBrowserKeyring(process.env, async () => { admitted = true; }),
      (error: Error & { cause?: Error }) => error.cause === transportError && transportError !== undefined);
    assert.equal(admitted, false);
  } finally {
    controlled.mock.restore();
    syncBuiltinESMExports();
    if (pid) assert.throws(() => process.kill(pid, 0), { code: 'ESRCH' });
    if (root) assert.equal(fs.existsSync(root), false);
  }
});
