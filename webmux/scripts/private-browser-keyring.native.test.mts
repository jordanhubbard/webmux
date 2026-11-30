// Explicit Linux qualification: node --test scripts/private-browser-keyring.native.test.mts
// Requires dbus-daemon, busctl and gnome-keyring-daemon. No simulated provider.
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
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
